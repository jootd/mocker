#!/bin/sh
# Prints the changelog entry of a version, for the release notes.
set -eu
version=${1:?usage: scripts/notes.sh VERSION}
cd "$(dirname "$0")/.."
notes=$(awk -v v="## ${version#v}" '/^## /{on = $0 == v; next} on' CHANGELOG.md)
[ -n "$notes" ] || { echo "CHANGELOG.md has no entry for ${version#v}" >&2; exit 1; }
echo "$notes"
