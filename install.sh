#!/bin/sh
# install.sh installs the cc-resume release build for Linux or macOS (amd64 or
# arm64) into ~/.local/bin, after checking it against the release's SHA256SUMS.
# Windows uses install.ps1:
#
#   curl -fsSL https://raw.githubusercontent.com/0cool-f/cc-resume/main/install.sh | sh
#
# Run it again to update. It needs curl or wget and sha256sum (or shasum), and
# never needs root.
#
# Environment:
#   CC_RESUME_VERSION      a release tag to install instead of the latest, e.g. v0.1.0
#   CC_RESUME_INSTALL_DIR  the directory to install into (default ~/.local/bin)
#   CC_RESUME_BASE_URL     the directory the files are downloaded from (mirrors, tests)
#
# The whole script is the function main, called on the last line, so a download
# that the network cuts short never runs a partial script.
set -eu

repo=0cool-f/cc-resume

say() { printf 'cc-resume install: %s\n' "$*" >&2; }
die() {
	say "error: $*"
	exit 1
}

# fetch downloads $1 to $2; with the default base URL curl accepts HTTPS only.
fetch() {
	if command -v curl >/dev/null 2>&1; then
		if [ -n "${CC_RESUME_BASE_URL:-}" ]; then
			curl -fsSL --retry 3 -o "$2" "$1"
		else
			curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$2" "$1"
		fi
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is needed"
	fi || die "could not download $1"
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	else
		die "sha256sum or shasum is needed to verify the download"
	fi
}

main() {
	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "this installs the Linux and macOS builds; on Windows use install.ps1 (https://github.com/$repo#download)" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "there is no release build for $(uname -m)" ;;
	esac

	version=${CC_RESUME_VERSION:-latest}
	if [ -n "${CC_RESUME_BASE_URL:-}" ]; then
		base=${CC_RESUME_BASE_URL%/}
	elif [ "$version" = latest ]; then
		base=https://github.com/$repo/releases/latest/download
	else
		base=https://github.com/$repo/releases/download/$version
	fi
	dir=${CC_RESUME_INSTALL_DIR:-${HOME:?HOME is not set}/.local/bin}
	[ "$dir" = / ] || dir=${dir%/}
	file=cc-resume_${os}_$arch

	tmp=$(mktemp -d)
	staged=
	trap 'rm -rf "$tmp"; [ -z "$staged" ] || rm -f "$staged"' EXIT
	trap 'exit 1' HUP INT TERM

	say "downloading $file ($version)"
	fetch "$base/$file" "$tmp/$file"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS"
	want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
	[ -n "$want" ] || die "SHA256SUMS lists no $file"
	[ "$(sha256 "$tmp/$file")" = "$want" ] || die "checksum mismatch for $file: the download is damaged or was altered"
	chmod 755 "$tmp/$file"
	"$tmp/$file" --version >/dev/null 2>&1 || die "the downloaded binary does not run on this system"

	# Copied next to the target and renamed over it, so neither a running
	# cc-resume nor an interrupted install ever sees a partial binary; the mode
	# is set after the copy because cp applies the umask.
	mkdir -p "$dir"
	staged=$dir/.cc-resume.new.$$
	cp "$tmp/$file" "$staged"
	chmod 755 "$staged"
	mv -f "$staged" "$dir/cc-resume"
	staged=
	say "installed $("$dir/cc-resume" --version) as $dir/cc-resume"

	case ":${PATH:-}:" in
	*":$dir:"*) ;;
	*)
		case ${SHELL:-} in
		*/zsh) profile=.zshrc ;;
		*) profile=.profile ;;
		esac
		say "$dir is not in PATH; add it, for example: echo 'export PATH=\"$dir:\$PATH\"' >> ~/$profile"
		;;
	esac
}

main "$@"
