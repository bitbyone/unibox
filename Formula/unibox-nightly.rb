# The release workflow (.github/workflows/release.yml) writes this file
# whole when a vX.Y tag is pushed, from the release's archives and their
# SHA-256 sums; change it there. brew installs the archive's binary, so
# it needs no Go; --HEAD builds main from source.
class UniboxNightly < Formula
  desc "Wrapper over Docker Sandboxes for running coding agents locally"
  homepage "https://bitbyone.github.io/unibox/"
  version "0.13-pre.2"
  license "MIT"

  conflicts_with "unibox", because: "both install the unibox command"

  on_macos do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.2/unibox_0.13-pre.2_darwin_arm64.tar.gz"
      sha256 "55ed79880234bfae0b1e42883c330b59aa09207c0f5781ad0976f67f894138de"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.2/unibox_0.13-pre.2_darwin_amd64.tar.gz"
      sha256 "a08f0816c68b2e11ac3b72cd2e91c2e2673fdf9b49818308b5a1fb82fd3f99c0"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.2/unibox_0.13-pre.2_linux_arm64.tar.gz"
      sha256 "e867010f1a0ec24887b71a96d93e8bcde8ae249fe749cf373032b739c4fc5528"
    end
    on_intel do
      url "https://github.com/bitbyone/unibox/releases/download/v0.13-pre.2/unibox_0.13-pre.2_linux_amd64.tar.gz"
      sha256 "d537f057a59699f5eb6696b4837fcddda0b265d525582979362b5ae0338705b6"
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
