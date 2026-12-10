# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class Unibox < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.13"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13/unibox_0.13_darwin_arm64.tar.gz"
      sha256 "09b924d0f75a41b065fca55d8dcbb70a12a08f42749db1945d38747c35bef381"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13/unibox_0.13_darwin_amd64.tar.gz"
      sha256 "9fa489389f9d915efd1f5fe3e822e4e533ab559cbf9581720e782a9f86b18b25"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13/unibox_0.13_linux_arm64.tar.gz"
      sha256 "d2e10a75876c091fa4c09518849e298a6a78ad7874dacd588f14f5cff6f3a795"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13/unibox_0.13_linux_amd64.tar.gz"
      sha256 "052d84173c42999ea21e8210f8f635aaf58a4c1d61f68aa7c71f635c355c08c7"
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
