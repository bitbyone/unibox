# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.13-pre.3"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.3/unibox_0.13-pre.3_darwin_arm64.tar.gz"
      sha256 "55a6359dc0b9213500529380825c2bf1a5c5dbf7f0c34503463945ec3a69c966"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.3/unibox_0.13-pre.3_darwin_amd64.tar.gz"
      sha256 "3ba24f1fe637b6e7a6202669e97ac72119e3fe229f25b6efc965520b5add5beb"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.3/unibox_0.13-pre.3_linux_arm64.tar.gz"
      sha256 "e64073f0ee9cd0214cc8c0459adf8130e6ff7796bd69b8235e11c675a0d05a97"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.3/unibox_0.13-pre.3_linux_amd64.tar.gz"
      sha256 "7c068da0d29142df077a0d5ea8bd92073c511162829efa9725ba66f948ae0dd5"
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
