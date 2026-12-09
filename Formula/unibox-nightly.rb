# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.12-pre.7"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.7/unibox_0.12-pre.7_darwin_arm64.tar.gz"
      sha256 "41d3671ec30d8e2dd3245603e475e601af5fcaf6245bce6336da9ec485c03e9b"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.7/unibox_0.12-pre.7_darwin_amd64.tar.gz"
      sha256 "b6144100728058871d096eda9ff823a7796d468cb32a6044364cc574e48ee95e"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.7/unibox_0.12-pre.7_linux_arm64.tar.gz"
      sha256 "5d5c7f33c230b696df905092d4efd587ecb0154b7072679fe1949135dfe74672"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.12-pre.7/unibox_0.12-pre.7_linux_amd64.tar.gz"
      sha256 "6cadf8de5454573028d73c8bf2784781c0dd0ea0eff44c9b36568d86e860e6f6"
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
