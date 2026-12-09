# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.3"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.3/unibox_0.12-pre.3_darwin_arm64.tar.gz"
      sha256 "7ccf4160fea978b2f1ad258b77fd3183adeaede4c6137843160413b05b4eed9a"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.3/unibox_0.12-pre.3_darwin_amd64.tar.gz"
      sha256 "2b97146269ac4de7a9f5a12cf87b59a81e517274ab683af40e0bc5485db41d41"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.3/unibox_0.12-pre.3_linux_arm64.tar.gz"
      sha256 "5a1b1f594c459ba40444126abb63fa0796b1d73c870a87c4c6f25949de46e009"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.3/unibox_0.12-pre.3_linux_amd64.tar.gz"
      sha256 "be7f66f72b5ebe73c1df928abfcd9101056f8596cd4149431697046654336bd0"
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
