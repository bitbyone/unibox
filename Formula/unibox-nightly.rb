# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.14-pre.1"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.1/unibox_0.14-pre.1_darwin_arm64.tar.gz"
      sha256 "eb460cf08dfe937c31c8ab7dc5fe786a6b465d2f97250238182a06cca40ccb43"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.1/unibox_0.14-pre.1_darwin_amd64.tar.gz"
      sha256 "277d84d98eb96f39bcab88b29872e03264876a2a7150920a846a657e4b07b06d"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.1/unibox_0.14-pre.1_linux_arm64.tar.gz"
      sha256 "bef4b6ef6be18c6ef902b7c39784cbf9c7310c81437dc541b47f11ef6472248e"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.14-pre.1/unibox_0.14-pre.1_linux_amd64.tar.gz"
      sha256 "2d2596dfcf41dd220f7f90c10e5351a916b993244de873d2fc3426ad7c981c6d"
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
