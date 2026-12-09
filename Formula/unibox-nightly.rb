# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.5"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.5/unibox_0.12-pre.5_darwin_arm64.tar.gz"
      sha256 "e193931e38c7a1f60729d0d640dfe768c2bd396ec98e15f18456c05d08f2c1fa"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.5/unibox_0.12-pre.5_darwin_amd64.tar.gz"
      sha256 "9006628456b5db9f959a2d248aaa1c44ce4d3823a58fbeaa5a8d4917a1c785df"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.5/unibox_0.12-pre.5_linux_arm64.tar.gz"
      sha256 "fca5347ab4f84c353757aceba07334afd17ef61d0a7dd767fc08c918b0a0d94e"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.5/unibox_0.12-pre.5_linux_amd64.tar.gz"
      sha256 "e4a8831282524d56bc773cb533aba4ad210c961d87f1aefe0d17fefc0184de23"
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
