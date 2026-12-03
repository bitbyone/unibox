# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.2"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.2/unibox_0.12-pre.2_darwin_arm64.tar.gz"
      sha256 "d2b8b2aa49485f09184327ad404c4360288456253bba5adc6efe72eba874f6e1"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.2/unibox_0.12-pre.2_darwin_amd64.tar.gz"
      sha256 "a791b83744c72066d541331957ba9750244130ef78a7d89ab6f576fa02cf2de4"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.2/unibox_0.12-pre.2_linux_arm64.tar.gz"
      sha256 "b3ed60b68dc87d4806625e9f6e6fe191258b32e9f59b2ded85ff560f07a4c414"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.2/unibox_0.12-pre.2_linux_amd64.tar.gz"
      sha256 "a60f273474e0e51ac71f2027a0559e02c90cd5238482f94866d0b4b481f944ca"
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
