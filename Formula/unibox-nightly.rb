# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.13-pre.4"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.4/unibox_0.13-pre.4_darwin_arm64.tar.gz"
      sha256 "60d811befcd6a6a468860a3b4e30dad43175354c9eac9d6bb8e9b2723a8b4c9b"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.4/unibox_0.13-pre.4_darwin_amd64.tar.gz"
      sha256 "3a995bdea6248821b99296a63e8664b076053bea0f5651b6125ddac8e802d966"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.4/unibox_0.13-pre.4_linux_arm64.tar.gz"
      sha256 "ae0cf9a0a3ea4ef623ea6ae84fb028123828d47d30c48890796fcb5e11f5ea4e"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.4/unibox_0.13-pre.4_linux_amd64.tar.gz"
      sha256 "680f6ef378613408021d260c552e52276ab601bd184a31a4cf5daf3af376f44b"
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
