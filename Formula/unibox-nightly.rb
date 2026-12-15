# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.14-pre.3"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.3/unibox_0.14-pre.3_darwin_arm64.tar.gz"
      sha256 "e37d35f8cfdeaf50a1267fc90b826e64abaad67abeb1787f45e779241c1f8e4c"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.3/unibox_0.14-pre.3_darwin_amd64.tar.gz"
      sha256 "1dde1742283002d031f67a40a006858ad9103280b5f7d0fad6fe474ba0343a1f"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.3/unibox_0.14-pre.3_linux_arm64.tar.gz"
      sha256 "a82289486e7b77200e7855439f73492c3f66e43d63b03bce8deb66457d24416b"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.3/unibox_0.14-pre.3_linux_amd64.tar.gz"
      sha256 "1f6f4368811fad5a1f9fb9c9c740288ecec42dce1a15decc425be2e22d32cb53"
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
