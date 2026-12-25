class Sandy < Formula
  desc "Stupidly simple microsandbox environment for AI agents"
  homepage "https://github.com/sobafuchs/sandy"
  url "https://github.com/sobafuchs/sandy.git",
      tag:      "v0.1.0",
      revision: "7ec8b4bef7ba8acae45aa2112ebca957b17185e5"
  version "0.1.0"
  license "MIT"
  head "https://github.com/sobafuchs/sandy.git", branch: "main"

  depends_on "go" => :build

  on_macos do
    depends_on arch: :arm64
  end

  def install
    ENV["CGO_ENABLED"] = "1"
    system "go", "build", "-trimpath", "-ldflags", "-s -w", "-o", bin/"sandy", "."
  end

  test do
    assert_match "usage: sandy", shell_output("#{bin}/sandy help")
  end
end
