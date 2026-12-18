# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.14-pre.5"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.5/unibox_0.14-pre.5_darwin_arm64.tar.gz"
      sha256 "0f2be950bd0f0b0c40619a7275448bc915553d6247ad76216f4afc6c2ac325ba"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.5/unibox_0.14-pre.5_darwin_amd64.tar.gz"
      sha256 "218ec00c6e7423204c8a63dd1335fdee48fc06c41ed47809bfcd945f09cbc956"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.5/unibox_0.14-pre.5_linux_arm64.tar.gz"
      sha256 "334873f2d3b7331af35db6aba64a03ab1efcff98900b715d8b1cff2ecf6b3bf6"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.5/unibox_0.14-pre.5_linux_amd64.tar.gz"
      sha256 "7f5b1763dcad2150e518cd1d8710428c57d929f188e005aabc093a1f4a7718c2"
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
