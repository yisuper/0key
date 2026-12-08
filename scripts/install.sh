#!/usr/bin/env sh
# 0key installer for Linux and macOS.
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/yisuper/0key/main/scripts/install.sh | sh
#
# Environment overrides:
#   ZEROKEY_VERSION      Release tag to install (default: latest release)
#   ZEROKEY_VARIANT      "gui" or "nogui" (default: gui on macOS / Linux desktop, nogui on headless Linux)
#   ZEROKEY_INSTALL_DIR  Destination directory (default: $XDG_BIN_HOME or ~/.local/bin)
#   ZEROKEY_REPO         GitHub repo slug (default: yisuper/0key)

set -eu

REPO="${ZEROKEY_REPO:-yisuper/0key}"
INSTALL_DIR="${ZEROKEY_INSTALL_DIR:-${XDG_BIN_HOME:-$HOME/.local/bin}}"
# Normalize trailing slashes (keep "/" intact).
case "$INSTALL_DIR" in
  /) ;;
  *) INSTALL_DIR="${INSTALL_DIR%/}" ;;
esac

need_cmd() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "error: required command '$1' not found" >&2
    exit 1
  fi
}

need_cmd curl
need_cmd uname

OS_RAW="$(uname -s)"
case "$OS_RAW" in
  Linux)  OS="linux" ;;
  Darwin) OS="darwin" ;;
  *)
    echo "error: unsupported OS '$OS_RAW' (use Scoop on Windows)" >&2
    exit 1
    ;;
esac

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64)   ARCH="amd64" ;;
  arm64|aarch64)  ARCH="arm64" ;;
  *)
    echo "error: unsupported architecture '$ARCH_RAW'" >&2
    exit 1
    ;;
esac

VARIANT="${ZEROKEY_VARIANT:-}"
if [ -z "$VARIANT" ]; then
  if [ "$OS" = "darwin" ]; then
    VARIANT="gui"
  elif [ -n "${DISPLAY:-}" ] || [ -n "${WAYLAND_DISPLAY:-}" ]; then
    VARIANT="gui"
  else
    VARIANT="nogui"
  fi
fi

case "$VARIANT" in
  gui|nogui) ;;
  *)
    echo "error: invalid ZEROKEY_VARIANT '$VARIANT' (expected gui or nogui)" >&2
    exit 1
    ;;
esac

VERSION="${ZEROKEY_VERSION:-}"
if [ -z "$VERSION" ]; then
  VERSION="$( (curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null || true) \
    | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
    | head -n 1)"
  if [ -z "$VERSION" ]; then
    # Fallback to most recent tag/prerelease when no stable release is published yet.
    VERSION="$( (curl -fsSL "https://api.github.com/repos/${REPO}/releases?per_page=1" 2>/dev/null || true) \
      | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' \
      | head -n 1)"
  fi
fi

if [ -z "$VERSION" ]; then
  echo "error: could not determine latest release version for ${REPO}" >&2
  exit 1
fi

ASSET="0key-${OS}-${ARCH}-${VARIANT}"
BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

echo "Installing 0key ${VERSION} (${OS}/${ARCH}, ${VARIANT}) -> ${INSTALL_DIR}/0key"
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"

if curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMP_DIR}/checksums.txt" 2>/dev/null; then
  EXPECTED="$(grep "  ${ASSET}\$" "${TMP_DIR}/checksums.txt" | awk '{print $1}' | head -n 1 || true)"
  if [ -n "$EXPECTED" ]; then
    if command -v sha256sum >/dev/null 2>&1; then
      ACTUAL="$(sha256sum "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
    elif command -v shasum >/dev/null 2>&1; then
      ACTUAL="$(shasum -a 256 "${TMP_DIR}/${ASSET}" | awk '{print $1}')"
    else
      ACTUAL=""
    fi
    if [ -n "$ACTUAL" ] && [ "$ACTUAL" != "$EXPECTED" ]; then
      echo "error: SHA-256 checksum mismatch for ${ASSET}" >&2
      echo "  expected: ${EXPECTED}" >&2
      echo "  actual:   ${ACTUAL}" >&2
      exit 1
    fi
  fi
fi

mkdir -p "$INSTALL_DIR"
chmod 0755 "${TMP_DIR}/${ASSET}"
mv "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/0key"

if [ "$OS" = "darwin" ] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "${INSTALL_DIR}/0key" 2>/dev/null || true
fi

echo "Installed 0key to ${INSTALL_DIR}/0key"

detect_shell_rc() {
  shell_name="$(basename "${SHELL:-sh}")"
  case "$shell_name" in
    zsh)
      zdot="${ZDOTDIR:-}"
      if [ -z "$zdot" ] && command -v zsh >/dev/null 2>&1; then
        # Respect ZDOTDIR defined in /etc/zshenv or ~/.zshenv even when not exported.
        zdot="$(zsh -c 'printf %s "${ZDOTDIR:-}"' 2>/dev/null || true)"
      fi
      echo "${zdot:-$HOME}/.zshrc"
      ;;
    bash)
      if [ "$OS" = "darwin" ] && [ ! -f "$HOME/.bashrc" ]; then
        echo "$HOME/.bash_profile"
      else
        echo "$HOME/.bashrc"
      fi
      ;;
    fish)
      echo "${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish"
      ;;
    *)
      echo "$HOME/.profile"
      ;;
  esac
}

in_path() {
  target="$1"
  old_ifs="$IFS"
  IFS=":"
  for entry in ${PATH:-}; do
    case "$entry" in
      /) norm="/" ;;
      *) norm="${entry%/}" ;;
    esac
    if [ "$norm" = "$target" ]; then
      IFS="$old_ifs"
      return 0
    fi
  done
  IFS="$old_ifs"
  return 1
}

if ! in_path "$INSTALL_DIR"; then
    SHELL_NAME="$(basename "${SHELL:-sh}")"
    RC_FILE="$(detect_shell_rc)"
    if [ "$SHELL_NAME" = "fish" ]; then
      PATH_LINE="fish_add_path \"${INSTALL_DIR}\""
    else
      PATH_LINE="export PATH=\"${INSTALL_DIR}:\$PATH\""
    fi

    echo ""
    echo "Note: ${INSTALL_DIR} is not currently in your PATH."

    if [ -f "$RC_FILE" ] && grep -F "$INSTALL_DIR" "$RC_FILE" >/dev/null 2>&1; then
      echo "It is already configured in ${RC_FILE}. Run: source \"${RC_FILE}\" (or open a new terminal)."
    else
      SHOULD_ADD=""
      if [ "${ZEROKEY_MODIFY_PATH:-}" = "1" ] || [ "${ZEROKEY_MODIFY_PATH:-}" = "true" ]; then
        SHOULD_ADD="yes"
      elif [ "${ZEROKEY_MODIFY_PATH:-}" = "0" ] || [ "${ZEROKEY_MODIFY_PATH:-}" = "false" ]; then
        SHOULD_ADD="no"
      elif [ -r /dev/tty ]; then
        printf "Add %s to PATH in %s automatically? [Y/n] " "$INSTALL_DIR" "$RC_FILE" > /dev/tty
        read -r REPLY < /dev/tty || REPLY=""
        case "$REPLY" in
          ""|[Yy]|[Yy][Ee][Ss]) SHOULD_ADD="yes" ;;
          *) SHOULD_ADD="no" ;;
        esac
      else
        SHOULD_ADD="no"
      fi

      if [ "$SHOULD_ADD" = "yes" ]; then
        mkdir -p "$(dirname "$RC_FILE")"
        {
          echo ""
          echo "# Added by 0key installer"
          echo "$PATH_LINE"
        } >> "$RC_FILE"
        echo "Updated ${RC_FILE}. Run the following to apply immediately:"
        echo "  source \"${RC_FILE}\""
      else
        echo "To add it manually, append this line to ${RC_FILE}:"
        echo "  ${PATH_LINE}"
      fi
    fi
fi
