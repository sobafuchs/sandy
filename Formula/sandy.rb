class Sandy < Formula
  desc "Stupidly simple microsandbox environment for AI agents"
  homepage "https://github.com/sobafuchs/sandy"
  version "0.3.0"
  license "MIT"

  # Prebuilt release tarballs (see .github/workflows/release.yaml).
  # Manual bump per release: update version and each url/sha256 from the
  # release's checksums.txt.
  on_macos do
    on_arm do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.3.0/sandy_0.3.0_darwin_arm64.tar.gz"
      sha256 "2e059f2c19235b7aa6d6ca93be3392bafe5f52cc4315d148ebfc91be0bf0d4cf"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.3.0/sandy_0.3.0_linux_amd64.tar.gz"
      sha256 "1a8525a0c0e0467ed13b5711f67b30af6528ace21737211d3b33f5c90c18000a"
    end

    on_arm do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.3.0/sandy_0.3.0_linux_arm64.tar.gz"
      sha256 "a0d7cab75344e2a3101c94404e75da2fd345588e58470f118a12230030debb57"
    end
  end

  head "https://github.com/sobafuchs/sandy.git", branch: "main" do
    depends_on "go" => :build

    on_macos do
      depends_on arch: :arm64
    end
  end

  def install
    if build.head?
      ENV["CGO_ENABLED"] = "1"
      system "go", "build", "-trimpath", "-ldflags", "-s -w", "-o", bin/"sandy", "."
    else
      bin.install "sandy"
    end
  end

  test do
    assert_match "usage: sandy", shell_output("#{bin}/sandy help")
    assert_match version.to_s, shell_output("#{bin}/sandy version")
  end
end
