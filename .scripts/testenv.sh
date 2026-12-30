#!/usr/bin/env bash
# A throwaway rTorrent for the live tests, in Docker.
#
#   eval "$(.scripts/testenv.sh up)"   # build it, start it, make the made-up torrents, and print the live tests' settings as export lines
#   .scripts/testenv.sh logs           # what rTorrent and nginx said
#   .scripts/testenv.sh down           # remove it
#
# Each suite gets an rTorrent of its own, so what one changes never meets the other's: RTORRENT_TEST_CONTAINER names it and RTORRENT_TEST_PORT
# is where nginx answers, with rTorrent's own SCGI port one above it. RTORRENT_TEST_VERSION builds an older release in place of the one
# testrtorrent/Dockerfile names, one of those in testrtorrent/older-releases.
set -euo pipefail

name=${RTORRENT_TEST_CONTAINER:-rtorrent-mcp-test}
port=${RTORRENT_TEST_PORT:-18580}
scgi=$((port + 1))
user=tester
password=$(LC_ALL=C tr -dc 'a-z0-9' < /dev/urandom | head -c 20 || true)
here=$(cd "$(dirname "$0")/.." && pwd)
version=${RTORRENT_TEST_VERSION:-}
image=rtorrent-mcp-testrtorrent

up() {
	local build=()
	if [ -n "$version" ]; then
		local sums
		sums=$(awk -v v="$version" '$1 == v { print $2, $3 }' "$here/testrtorrent/older-releases")
		if [ -z "$sums" ]; then
			echo "testenv: testrtorrent/older-releases names no rTorrent $version" >&2
			exit 1
		fi
		image="$image:$version"
		build=(--build-arg "RTORRENT_VERSION=$version" --build-arg "RTORRENT_SHA256=${sums%% *}" --build-arg "LIBTORRENT_SHA256=${sums##* }")
	fi

	echo "testenv: building rTorrent ${version:-as testrtorrent/Dockerfile names it}" >&2
	docker build -q -t "$image" ${build[@]+"${build[@]}"} "$here/testrtorrent" > /dev/null
	docker rm -f "$name" > /dev/null 2>&1 || true

	echo "testenv: starting $name on 127.0.0.1:$port, and its SCGI port on 127.0.0.1:$scgi" >&2
	docker run -d --name "$name" -e RTORRENT_TEST_USER="$user" -e RTORRENT_TEST_PASSWORD="$password" \
		-p "127.0.0.1:$port:8000" -p "127.0.0.1:$scgi:5000" "$image" > /dev/null

	# it is up once it answers a call through nginx
	local status=""
	for _ in $(seq 1 60); do
		status=$(curl -s --max-time 5 -o /dev/null -w '%{http_code}' -u "$user:$password" -H 'Content-Type: text/xml' \
			--data '<?xml version="1.0"?><methodCall><methodName>system.client_version</methodName><params><param><value><string></string></value></param></params></methodCall>' \
			"http://127.0.0.1:$port/RPC2" || true)
		[ "$status" = 200 ] && break
		sleep 1
	done
	if [ "$status" != 200 ]; then
		echo "testenv: rTorrent did not come up: it last answered $status" >&2
		docker logs "$name" 2>&1 | tail -20 >&2
		exit 1
	fi

	echo "testenv: making the made-up torrents" >&2
	echo "export RTORRENT_TEST_SERVER='http://127.0.0.1:$port/RPC2'"
	echo "export RTORRENT_TEST_SCGI='scgi://127.0.0.1:$scgi'"
	echo "export RTORRENT_TEST_USER='$user'"
	echo "export RTORRENT_TEST_PASSWORD='$password'"
	echo "export RTORRENT_TEST_CONTAINER='$name'"
	docker exec "$name" furnish.sh | while IFS='=' read -r key value; do
		printf "export %s='%s'\n" "$key" "$value"
	done
}

case "${1:-}" in
	up) up ;;
	logs) docker logs "$name" 2>&1 | tail -200 ;;
	down) docker rm -f "$name" > /dev/null 2>&1 || true ;;
	*)
		echo "usage: $0 up|logs|down" >&2
		exit 2
		;;
esac
