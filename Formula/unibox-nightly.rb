# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.6"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.6/unibox_0.12-pre.6_darwin_arm64.tar.gz"
      sha256 "32391a822b9face5584541be390f8e516298c040e6faddcee091e5d0e7e8b1e4"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.6/unibox_0.12-pre.6_darwin_amd64.tar.gz"
      sha256 "924562193b001d91141e04063e0c8ee8869fc3498970fce0d8bdc54070995d98"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.6/unibox_0.12-pre.6_linux_arm64.tar.gz"
      sha256 "a16a1a6fec566e49d4611addb61f2373561168146364fab9eeac8779bbde3ffe"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.6/unibox_0.12-pre.6_linux_amd64.tar.gz"
      sha256 "0b079e0e3ff4b1950703cbcc513140c722e04708014508aa76a73c2d2ef42b93"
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
