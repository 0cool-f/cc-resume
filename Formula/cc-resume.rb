# Written by scripts/packages.sh for each release; do not edit by hand.
class CcResume < Formula
  desc "Fast TUI to browse, resume, export and clean up Claude Code sessions"
  homepage "https://github.com/0cool-f/cc-resume"
  version "0.1.0"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_arm64"
      sha256 "5327d87c2818fbb88abff8f3c6e6e0354d4a358195bd86d2298ba5515978808a"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_darwin_amd64"
      sha256 "0a195bf06baebf7b1dd4a3025524d461913cc1358b2886ac45da6d647bcf804f"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_arm64"
      sha256 "ec9a5716481e50089192ff3a5fbec34dfc1dd7a3b3f2aed77e37682a6b878a9d"
    end
    on_intel do
      url "https://github.com/0cool-f/cc-resume/releases/download/v0.1.0/cc-resume_linux_amd64"
      sha256 "1b9bbdc2b98a9a2c8f81fda85ccb5c45cb8b65d9ec2d7cab99de6e178a17c880"
    end
  end

  def install
    bin.install Dir["cc-resume_*"].first => "cc-resume"
  end

  test do
    assert_match "cc-resume v#{version}", shell_output("#{bin}/cc-resume --version")
  end
end
