# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class Unibox < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12/unibox_0.12_darwin_arm64.tar.gz"
      sha256 "bb2bd1f10df0b5901900a3159ad82a86cafb6c32e450f94a66d9ced71a839845"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12/unibox_0.12_darwin_amd64.tar.gz"
      sha256 "e234a7db0ba71d28a139a385cea7011e24fc71e63b4a2f6f156a6978f365411f"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12/unibox_0.12_linux_arm64.tar.gz"
      sha256 "de6315b3cbe2b154c00f0d19fc04d27b4150e35b76df4afd37034274a8ff8bb3"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12/unibox_0.12_linux_amd64.tar.gz"
      sha256 "47b5bf18ebf5b5ccf79d40912c8b9081b16b668a62be71a99d33eeb1be08bf92"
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
