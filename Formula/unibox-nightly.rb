# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.14-pre.4"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.4/unibox_0.14-pre.4_darwin_arm64.tar.gz"
      sha256 "4f7810e209a1a52db0faeb5cd1b49fcaea951382afd48ac1727928fb1382d75f"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.4/unibox_0.14-pre.4_darwin_amd64.tar.gz"
      sha256 "ea4f7c574c88c90b06bdf6b7b77b3adcff9d9573d6f9b9fbdd7625fe3d3688b5"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.4/unibox_0.14-pre.4_linux_arm64.tar.gz"
      sha256 "4739351ad830e0cbcf16ff80bfac93944528189938e8a995b499fda38e2cda50"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.4/unibox_0.14-pre.4_linux_amd64.tar.gz"
      sha256 "f403bdfd6a63c01a801632c54f55b8a953b34ddadc63d7f3de7e6b9e6d12d32c"
    end
  end

  head do
    url "https://github.com/bitbyone/unibox.git", branch: "main"
    depends_on "go" => :build
  end

  def install
    if build.head?
      system "go", "build", *std_go_args(ldflags: "-X github.com/tobola/unibox/internal/version.Version=HEAD"), "./cmd/unibox"
    else
      bin.install "unibox"
    end
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/unibox --version")
  end
end
