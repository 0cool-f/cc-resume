# Written by scripts/packages.sh for each release; do not edit by hand.
class CcResume < Formula
  desc "Fast TUI to browse, resume, export and clean up Claude Code sessions"
  homepage "https://github.com/0cool-f/cc-resume"
  version "0.1.0"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_arm64"
      sha256 "937681d79fa3e3d175d113ba87e0b559942d708d1326372258fc75584154f922"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_amd64"
      sha256 "460ae7025e0156c8c37cdeddd323d5d1a1e03a59dbfaf1c397e666766a82cd23"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_arm64"
      sha256 "082a7a0d57bae345d4df2b2a63b1711b491a42a2c536382c52770a89bd796630"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_amd64"
      sha256 "470f7f85407278511914e3ef523bc6d9dd6452525952b38022584eb234f85e3a"
    end
  end

  def install
    bin.install Dir["cc-resume_*"].first => "cc-resume"
  end

  test do
    assert_match "cc-resume v#{version}", shell_output("#{bin}/cc-resume --version")
  end
end
