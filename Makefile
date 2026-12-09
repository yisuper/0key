SHELL := /usr/bin/env bash

GO ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
DIST_DIR := dist

GOOS := $(shell $(GO) env GOOS)
GOARCH := $(shell $(GO) env GOARCH)
EXE := $(if $(filter windows,$(GOOS)),.exe,)

# Reproducible build flags (especially deterministic for CGO_ENABLED=0 nogui builds).
LDFLAGS := -s -w -buildid= -X main.version=$(VERSION)
BUILD_FLAGS := -trimpath -buildvcs=false -ldflags "$(LDFLAGS)"

# Auto-detect Linux GTK/WebKit version for Wails v3 (gtk4 default, fallback to gtk3).
GUI_TAGS :=
GUI_ENV :=
ifeq ($(GOOS),linux)
  ifneq ($(shell pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null && echo ok),ok)
    ifeq ($(shell pkg-config --exists gtk+-3.0 webkit2gtk-4.1 2>/dev/null && echo ok),ok)
      GUI_TAGS := -tags gtk3
    endif
  endif
endif
ifeq ($(GOOS),darwin)
  GUI_ENV := MACOSX_DEPLOYMENT_TARGET=13.0 CGO_CFLAGS="-mmacosx-version-min=13.0" CGO_CXXFLAGS="-mmacosx-version-min=13.0" CGO_LDFLAGS="-mmacosx-version-min=13.0"
endif

OUT_GUI := $(DIST_DIR)/0key-$(GOOS)-$(GOARCH)$(EXE)
OUT_NOGUI := $(DIST_DIR)/0key-$(GOOS)-$(GOARCH)-nogui$(EXE)
OUT_APP := $(DIST_DIR)/0key-$(GOOS)-$(GOARCH).app
WIN_ARCH ?= amd64
OUT_WIN_APP := $(DIST_DIR)/0key-windows-$(WIN_ARCH)-gui.exe

.PHONY: help ui build build-nogui cross-nogui macos-app windows-app test install clean

help:
	@echo "Targets:"
	@echo "  make ui           Build shared React/Vite frontend into internal/uiassets/dist"
	@echo "  make build        Build full binary (CLI/TUI/Gateway/WebUI/GUI) -> $(OUT_GUI)"
	@echo "  make macos-app    Build double-clickable macOS .app bundle      -> $(OUT_APP)"
	@echo "  make windows-app  Build double-clickable Windows GUI exe        -> $(OUT_WIN_APP) (WIN_ARCH=amd64|arm64)"
	@echo "  make build-nogui  Build pure-Go headless binary (no CGO)       -> $(OUT_NOGUI)"
	@echo "  make cross-nogui  Cross-compile nogui binaries for macOS/Linux/Windows into $(DIST_DIR)/"
	@echo "  make test         Run Go test suite (both GUI and nogui builds)"
	@echo "  make install      Build current platform and install to ~/.local/bin/0key"
	@echo "  make clean        Remove $(DIST_DIR)/"

ui:
	cd ui && npm ci --no-audit --no-fund && npm run build

build:
	@mkdir -p $(DIST_DIR)
	$(GUI_ENV) $(GO) build $(GUI_TAGS) $(BUILD_FLAGS) -o $(OUT_GUI) ./cmd/0key
	@echo "Built $(OUT_GUI)"

macos-app: build
	@if [ "$(GOOS)" != "darwin" ]; then echo "macos-app must be run on macOS (current GOOS=$(GOOS))"; exit 1; fi
	@rm -rf $(OUT_APP)
	@mkdir -p $(OUT_APP)/Contents/MacOS $(OUT_APP)/Contents/Resources
	@cp $(OUT_GUI) $(OUT_APP)/Contents/MacOS/0key
	@chmod +x $(OUT_APP)/Contents/MacOS/0key
	@if [ -d design/0key.icon ] && command -v xcrun >/dev/null 2>&1; then \
		ACTOOL_OUT="$(DIST_DIR)/actool"; \
		rm -rf "$$ACTOOL_OUT"; mkdir -p "$$ACTOOL_OUT"; \
		if xcrun actool design/0key.icon --compile "$$ACTOOL_OUT" \
			--platform macosx --minimum-deployment-target 13.0 \
			--app-icon 0key \
			--output-partial-info-plist "$$ACTOOL_OUT/partial.plist" >/dev/null 2>&1 \
			&& [ -f "$$ACTOOL_OUT/Assets.car" ]; then \
			cp "$$ACTOOL_OUT/Assets.car" "$(OUT_APP)/Contents/Resources/Assets.car"; \
			if [ -f "$$ACTOOL_OUT/0key.icns" ]; then \
				cp "$$ACTOOL_OUT/0key.icns" "$(OUT_APP)/Contents/Resources/0key.icns"; \
			fi; \
		fi; \
		rm -rf "$$ACTOOL_OUT"; \
	fi
	@if [ ! -f "$(OUT_APP)/Contents/Resources/0key.icns" ] && command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then \
		ICONSET="$(DIST_DIR)/0key.iconset"; \
		rm -rf "$$ICONSET"; mkdir -p "$$ICONSET"; \
		for sz in 16 32 128 256 512; do \
			sips -z $$sz $$sz internal/gui/icon.png --out "$$ICONSET/icon_$${sz}x$${sz}.png" >/dev/null; \
			sz2=$$((sz * 2)); \
			sips -z $$sz2 $$sz2 internal/gui/icon.png --out "$$ICONSET/icon_$${sz}x$${sz}@2x.png" >/dev/null; \
		done; \
		iconutil -c icns "$$ICONSET" -o "$(OUT_APP)/Contents/Resources/0key.icns"; \
		rm -rf "$$ICONSET"; \
	fi
	@printf '%s\n' \
		'<?xml version="1.0" encoding="UTF-8"?>' \
		'<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
		'<plist version="1.0">' \
		'<dict>' \
		'  <key>CFBundleName</key><string>0key</string>' \
		'  <key>CFBundleDisplayName</key><string>0key</string>' \
		'  <key>CFBundleIdentifier</key><string>dev.zerokey.app</string>' \
		'  <key>CFBundleVersion</key><string>$(VERSION)</string>' \
		'  <key>CFBundleShortVersionString</key><string>$(VERSION)</string>' \
		'  <key>CFBundleExecutable</key><string>0key</string>' \
		'  <key>CFBundleIconName</key><string>0key</string>' \
		'  <key>CFBundleIconFile</key><string>0key.icns</string>' \
		'  <key>CFBundlePackageType</key><string>APPL</string>' \
		'  <key>LSMinimumSystemVersion</key><string>13.0</string>' \
		'  <key>NSHighResolutionCapable</key><true/>' \
		'</dict>' \
		'</plist>' > $(OUT_APP)/Contents/Info.plist
	@if command -v codesign >/dev/null 2>&1; then codesign --force --deep --sign - "$(OUT_APP)" 2>/dev/null || true; fi
	@touch "$(OUT_APP)"
	@if [ -x /System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister ]; then \
		/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$(OUT_APP)" 2>/dev/null || true; \
	fi
	@echo "Built $(OUT_APP) (double-click in Finder to launch GUI without Terminal)"

windows-app:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=windows GOARCH=$(WIN_ARCH) $(GO) build -trimpath -buildvcs=false -ldflags "-H=windowsgui $(LDFLAGS)" -o $(OUT_WIN_APP) ./cmd/0key
	@echo "Built $(OUT_WIN_APP) (double-click in Explorer to launch GUI without Console)"

build-nogui:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 $(GO) build -tags nogui $(BUILD_FLAGS) -o $(OUT_NOGUI) ./cmd/0key
	@echo "Built $(OUT_NOGUI)"

cross-nogui:
	@mkdir -p $(DIST_DIR)
	@for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64; do \
		os=$${target%/*}; arch=$${target#*/}; ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		out="$(DIST_DIR)/0key-$$os-$$arch-nogui$$ext"; \
		echo "Building $$out ..."; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -tags nogui $(BUILD_FLAGS) -o "$$out" ./cmd/0key || exit 1; \
	done

test:
	$(GO) test $(GUI_TAGS) ./...
	$(GO) test -tags nogui ./...

install: build
	@mkdir -p $(HOME)/.local/bin
	cp $(OUT_GUI) $(HOME)/.local/bin/0key$(EXE)
	@echo "Installed $(HOME)/.local/bin/0key$(EXE)"

clean:
	rm -rf $(DIST_DIR)
