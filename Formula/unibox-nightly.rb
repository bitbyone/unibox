# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.4"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.4/unibox_0.12-pre.4_darwin_arm64.tar.gz"
      sha256 "2be4226216ef4a84b1f7341604b0b1f7949196380ccb7b7ca394850ad08baaf8"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.4/unibox_0.12-pre.4_darwin_amd64.tar.gz"
      sha256 "5375e0370ab3bc104cb764b3fe6d841e066696069316dff7c07334d1ec346944"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.4/unibox_0.12-pre.4_linux_arm64.tar.gz"
      sha256 "070cd7d08a4b721980e67fa815c9b6f79cdbbdf67b517d613ec958b246792483"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.4/unibox_0.12-pre.4_linux_amd64.tar.gz"
      sha256 "7ba797634097dce4619f70f51dd0bb30abe987ba202b93da8dc692eb1d717efd"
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
