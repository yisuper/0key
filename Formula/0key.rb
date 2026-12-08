class ZeroKey < Formula
  desc "Manage LLM API keys behind a local gateway and configure coding agents"
  homepage "https://github.com/agent-0key/agent-0key"
  license "MIT"
  head "https://github.com/agent-0key/agent-0key.git", branch: "main"

  # Update version and sha256 entries when cutting a stable release.
  version "0.0.1-test.8"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/agent-0key/agent-0key/releases/download/v#{version}/0key-darwin-arm64-gui"
    else
      url "https://github.com/agent-0key/agent-0key/releases/download/v#{version}/0key-darwin-amd64-gui"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/agent-0key/agent-0key/releases/download/v#{version}/0key-linux-arm64-nogui"
    else
      url "https://github.com/agent-0key/agent-0key/releases/download/v#{version}/0key-linux-amd64-nogui"
    end
  end

  depends_on "go" => :build if build.head?

  def install
    if build.head?
      ldflags = "-s -w -buildid= -X main.version=#{version}"
      if OS.mac?
        system "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", bin/"0key", "./cmd/0key"
      else
        system "go", "build", "-tags", "nogui", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", bin/"0key", "./cmd/0key"
      end
    else
      binary = Dir["0key-*"].first
      bin.install binary => "0key"
    end
  end

  test do
    assert_match "0key", shell_output("#{bin}/0key --help")
  end
end
