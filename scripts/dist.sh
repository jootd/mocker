#!/bin/sh
# Builds the release archives into ./dist. The UI must be built already.
set -eu
version=${1:?usage: scripts/dist.sh VERSION}
cd "$(dirname "$0")/.."
[ -f ui/dist/index.html ] || { echo "Build the UI first: make ui" >&2; exit 1; }

rm -rf dist
mkdir dist
for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
	os=${target%/*} arch=${target#*/}
	bin=mocker
	[ "$os" = windows ] && bin=mocker.exe
	dir=dist/build/${os}_$arch
	mkdir -p "$dir"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/$bin" .
	cp -R README.md docs LICENSE THIRD_PARTY_LICENSES "$dir/"
	# No version in the names, so "latest" links never change.
	if [ "$os" = windows ]; then
		(cd "$dir" && zip -qr "../../mocker_${os}_$arch.zip" ./*)
	else
		tar -czf "dist/mocker_${os}_$arch.tar.gz" -C "$dir" .
	fi
	echo "built $target"
done
rm -rf dist/build
cd dist
if command -v sha256sum >/dev/null; then sha256sum mocker_* >checksums.txt; else shasum -a 256 mocker_* >checksums.txt; fi
