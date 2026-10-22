#!/bin/sh
# release.sh builds the static release binaries into dist/ and writes
# dist/SHA256SUMS. It is the only release build: `make release` runs it in the
# Go container and the release workflow runs it on the runner, so both produce
# the same files. VERSION is embedded and printed by --version; TARGETS lists
# GOOS/GOARCH pairs.
set -eu

VERSION=${VERSION:-dev}
TARGETS=${TARGETS:-"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64"}

# CGO_ENABLED=0 makes every binary static; -trimpath and an empty build id
# keep the output independent of the build machine, so the same commit and Go
# version give the same bytes.
export CGO_ENABLED=0
ldflags="-s -w -buildid= -X main.version=$VERSION"

rm -rf dist
mkdir -p dist
for t in $TARGETS; do
	os=${t%/*}
	arch=${t#*/}
	ext=
	[ "$os" = windows ] && ext=.exe
	out=dist/cc-resume_${os}_${arch}${ext}
	echo "build $out ($VERSION)"
	GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o "$out" .
done
cp install.sh dist/install.sh
(cd dist && sha256sum cc-resume_* install.sh > SHA256SUMS)
cat dist/SHA256SUMS
