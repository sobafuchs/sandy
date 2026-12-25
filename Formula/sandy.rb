class Sandy < Formula
  desc "Stupidly simple microsandbox environment for AI agents"
  homepage "https://github.com/sobafuchs/sandy"
  version "0.1.0"
  license "MIT"

  # Prebuilt release tarballs (see .github/workflows/release.yaml).
  # Manual bump per release: update version and each url/sha256 from the
  # release's checksums.txt.
  on_macos do
    on_arm do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.1.0/sandy_0.1.0_darwin_arm64.tar.gz"
      sha256 "84dc396e57b3befe2d85d21493331d0d5b640aa56c9f450ffb435f15b8476e9f"
    end
  end

  on_linux do
    on_intel do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.1.0/sandy_0.1.0_linux_amd64.tar.gz"
      sha256 "2c4aa420a83c8479b5c402a2c463aba01ff86d1dfb8baeb4b98195a13a4fac07"
    end

    on_arm do
      url "https://github.com/sobafuchs/sandy/releases/download/v0.1.0/sandy_0.1.0_linux_arm64.tar.gz"
      sha256 "ed7fef144dc2958c8a26ede44b1db9fa1b38b82bb7dd03d1894c0e6f94f631ac"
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
    # Re-add a `sandy version` assertion at the next release bump:
    # v0.1.0 predates the version command.
  end
end
