#!/usr/bin/env bash
# Fetches the release of rTorrent and libtorrent that testrtorrent/ builds, checks it against the sums there, and prints the two folders it
# unpacks to, for make spec to read. It is kept in ~/.cache/rtorrent-mcp/source, or RTORRENT_SOURCE_CACHE.
set -euo pipefail

here=$(cd "$(dirname "$0")/.." && pwd)
arg() { sed -n "s/^ARG $1=//p" "$here/testrtorrent/Dockerfile"; }
version=$(arg RTORRENT_VERSION)
cache=${RTORRENT_SOURCE_CACHE:-$HOME/.cache/rtorrent-mcp/source}/$version
mkdir -p "$cache"

sha256() {
	if command -v sha256sum > /dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

for project in libtorrent rtorrent; do
	folder="$cache/$project-$version"
	if [ ! -f "$folder/configure.ac" ]; then
		tarball="$cache/$project.tar.gz"
		want=$(arg "$(echo "$project" | tr '[:lower:]' '[:upper:]')_SHA256")
		echo "source: fetching $project $version" >&2
		curl -sSfL -o "$tarball" "https://github.com/rakshasa/rtorrent/releases/download/v$version/$project-$version.tar.gz"
		got=$(sha256 "$tarball")
		if [ "$got" != "$want" ]; then
			rm -f "$tarball"
			echo "source: $project-$version.tar.gz has the sum $got, and testrtorrent/Dockerfile says $want" >&2
			exit 1
		fi
		tar -xzf "$tarball" -C "$cache"
		rm -f "$tarball"
	fi
done

echo "$cache/rtorrent-$version $cache/libtorrent-$version"
