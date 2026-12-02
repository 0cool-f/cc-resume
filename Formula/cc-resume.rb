# Written by scripts/packages.sh for each release; do not edit by hand.
class CcResume < Formula
  desc "Fast TUI to browse, resume, export and clean up Claude Code sessions"
  homepage "https://github.com/0cool-f/cc-resume"
  version "0.1.0"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_arm64"
      sha256 "8b624f59b44fd61e29bf0028abf51e259f57593ad096bfd9b49e8a847394cbfb"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_amd64"
      sha256 "54027ac586a68997cc1692f4a05a2e95c720406bd4274af38dd365faedffef99"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_arm64"
      sha256 "e616bcca5782d2490d0593e06512e4dcabcebfb83847adaad28d2e8b20409fff"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_amd64"
      sha256 "74ea1b39920e53856e48207f3b5e96c9a86640bacd8038a9bb3f9df03d9f189a"
    end
  end

  def install
    bin.install Dir["cc-resume_*"].first => "cc-resume"
  end

  test do
    assert_match "cc-resume v#{version}", shell_output("#{bin}/cc-resume --version")
  end
end
