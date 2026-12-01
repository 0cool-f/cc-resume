#!/bin/sh
# packages.sh writes the Homebrew formula (Formula/cc-resume.rb) and the Scoop
# manifest (bucket/cc-resume.json) of a release from its SHA256SUMS:
#
#   scripts/packages.sh v0.1.0 dist/SHA256SUMS
#
# The release workflow runs it after publishing a stable release and commits
# the two files, so `brew upgrade` and `scoop update` find the new version.
# OUT is the directory written into (default .), BASE_URL where the formula
# and manifest download from (default the release on GitHub).
set -eu

tag=${1:?usage: packages.sh vX.Y.Z SHA256SUMS}
sums=${2:?usage: packages.sh vX.Y.Z SHA256SUMS}
case $tag in
*-* | *+*)
	echo "packages: $tag is a pre-release; packages follow stable releases only" >&2
	exit 1
	;;
v[0-9]*.[0-9]*.[0-9]*) ;;
*)
	echo "packages: $tag is not a release tag vX.Y.Z" >&2
	exit 1
	;;
esac
version=${tag#v}
repo=0cool-f/cc-resume
base=${BASE_URL:-https://github.com/$repo/releases/download/$tag}
out=${OUT:-.}
desc="Fast TUI to browse, resume, export and clean up Claude Code sessions"

hash() {
	h=$(awk -v f="$1" '$2 == f { print $1 }' "$sums")
	if [ ${#h} -ne 64 ]; then
		echo "packages: $sums has no checksum for $1" >&2
		exit 1
	fi
	printf '%s' "$h"
}
# Each is computed on its own, so a missing checksum stops the script.
darwin_arm64=$(hash cc-resume_darwin_arm64)
darwin_amd64=$(hash cc-resume_darwin_amd64)
linux_arm64=$(hash cc-resume_linux_arm64)
linux_amd64=$(hash cc-resume_linux_amd64)
windows_amd64=$(hash cc-resume_windows_amd64.exe)
windows_arm64=$(hash cc-resume_windows_arm64.exe)

mkdir -p "$out/Formula" "$out/bucket"

cat >"$out/Formula/cc-resume.rb" <<EOF
# Written by scripts/packages.sh for each release; do not edit by hand.
class CcResume < Formula
  desc "$desc"
  homepage "https://github.com/$repo"
  version "$version"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "$base/cc-resume_darwin_arm64"
      sha256 "$darwin_arm64"
    end
    on_intel do
      url "$base/cc-resume_darwin_amd64"
      sha256 "$darwin_amd64"
    end
  end

  on_linux do
    on_arm do
      url "$base/cc-resume_linux_arm64"
      sha256 "$linux_arm64"
    end
    on_intel do
      url "$base/cc-resume_linux_amd64"
      sha256 "$linux_amd64"
    end
  end

  def install
    bin.install Dir["cc-resume_*"].first => "cc-resume"
  end

  test do
    assert_match "cc-resume v#{version}", shell_output("#{bin}/cc-resume --version")
  end
end
EOF

cat >"$out/bucket/cc-resume.json" <<EOF
{
    "version": "$version",
    "description": "$desc, with secret scanning and redaction.",
    "homepage": "https://github.com/$repo",
    "license": "AGPL-3.0-only",
    "architecture": {
        "64bit": {
            "url": "$base/cc-resume_windows_amd64.exe#/cc-resume.exe",
            "hash": "$windows_amd64"
        },
        "arm64": {
            "url": "$base/cc-resume_windows_arm64.exe#/cc-resume.exe",
            "hash": "$windows_arm64"
        }
    },
    "bin": "cc-resume.exe"
}
EOF

echo "packages: wrote $out/Formula/cc-resume.rb and $out/bucket/cc-resume.json for $tag"
