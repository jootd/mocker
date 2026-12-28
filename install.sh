#!/bin/sh
# Installs Mocker on macOS and Linux:
#   curl -fsSL https://raw.githubusercontent.com/jootd/mocker/main/install.sh | sh
#
# MOCKER_VERSION      a release such as v1.2.0 (default: the latest)
# MOCKER_INSTALL_DIR  where to put it (default: ~/.local/bin)
set -eu

# In a function, so a download that is cut off runs nothing.
main() {
	repo=https://github.com/jootd/mocker
	dir=${MOCKER_INSTALL_DIR:-$HOME/.local/bin}

	case $(uname -s) in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "This script is for macOS and Linux. For Windows, download the zip from $repo/releases" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "There is no build for $(uname -m). See $repo#build-from-source" ;;
	esac

	if [ -n "${MOCKER_VERSION:-}" ]; then
		from=$repo/releases/download/$MOCKER_VERSION
	else
		from=$repo/releases/latest/download
	fi
	from=${MOCKER_DOWNLOAD_URL:-$from} # for testing

	file=mocker_${os}_$arch.tar.gz
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' INT TERM

	echo "Downloading $file"
	fetch "$from/$file" "$tmp/$file" || fail "Could not download $from/$file"
	fetch "$from/checksums.txt" "$tmp/checksums.txt" || fail "Could not download the checksums."
	want=$(awk -v f="$file" '$2 == f { print $1 }' "$tmp/checksums.txt")
	if command -v sha256sum >/dev/null; then
		got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
	else
		got=$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1)
	fi
	[ -n "$want" ] && [ "$want" = "$got" ] || fail "The download doesn't match its checksum. Nothing was installed."

	tar -xzf "$tmp/$file" -C "$tmp"
	mkdir -p "$dir"
	# Moved into place, so a running Mocker isn't overwritten.
	cp "$tmp/mocker" "$dir/.mocker.new"
	chmod 755 "$dir/.mocker.new"
	mv -f "$dir/.mocker.new" "$dir/mocker"

	echo "Installed $("$dir/mocker" version) in $dir"
	case ":$PATH:" in
	*":$dir:"*) echo "Start it with: mocker" ;;
	*)
		echo "Start it with: $dir/mocker"
		echo "To type just 'mocker', add this to your shell profile: export PATH=\"$dir:\$PATH\""
		;;
	esac
}

fetch() {
	if command -v curl >/dev/null; then
		curl -fsSL -o "$2" "$1"
	elif command -v wget >/dev/null; then
		wget -qO "$2" "$1"
	else
		fail "curl or wget is needed."
	fi
}

fail() {
	echo "mocker: $1" >&2
	exit 1
}

main
