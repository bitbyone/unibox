# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.13-pre.1"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.1/unibox_0.13-pre.1_darwin_arm64.tar.gz"
      sha256 "8fb46c348368160c07c02f600bd8b8556d5ba206ccc30d0f2098cd71dc5e3649"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.1/unibox_0.13-pre.1_darwin_amd64.tar.gz"
      sha256 "6d187933c04632af11b61d2a49cec2016b77249a533ad8f01ec1e24ddd39a742"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.1/unibox_0.13-pre.1_linux_arm64.tar.gz"
      sha256 "de040846c61704e6c78727b6dd690e1903773afe82c951e3fe4b9c1d93a52dca"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.1/unibox_0.13-pre.1_linux_amd64.tar.gz"
      sha256 "e158aac8eadf40be15d417e42c1f0228952212c44c5013718f77243fa9e18b77"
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
