# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.14-pre.2"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.2/unibox_0.14-pre.2_darwin_arm64.tar.gz"
      sha256 "f230d755ee3c158d7c60c62bee606fc75fa40112ff5d76e5437d586a74eb441e"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.2/unibox_0.14-pre.2_darwin_amd64.tar.gz"
      sha256 "28c65d7738bac54dca88d8103918bb4e3cdd707389565c5236e97f94154e8297"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.2/unibox_0.14-pre.2_linux_arm64.tar.gz"
      sha256 "35f6126d6d1397aca3b262f14d1c1916f0fc1eaa27b0693336afc4bbaf164007"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.2/unibox_0.14-pre.2_linux_amd64.tar.gz"
      sha256 "bc2d558ad968961ded4c6cc8faa85cfd3a90db9159b7d94ee6d778f5d053a88b"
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
