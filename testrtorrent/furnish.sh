#!/bin/sh
# Makes the made-up torrents the live tests load, random bytes each with a .torrent, and starts a second rTorrent that seeds one of them
# slowly, so the test rTorrent has a peer to download from for as long as a run lasts. Nothing is loaded into the test rTorrent here; the
# tests load what they need, as a caller would. It prints where everything is as KEY=VALUE lines, and what mktorrent says to stderr.
set -eu

data=/data
torrents=/fixtures
# nginx answers announces here with the seeder as the one peer; nobody answers at port 1, so a tracker there fails as one that is down does
tracker=http://127.0.0.1:8000/announce
down=http://127.0.0.1:1/announce

su rtorrent -s /bin/sh -c "
	set -eu
	mkdir -p $data/seed/bravo $data/leech $data/seeder $torrents /tmp/gone

	# one file, all of it here
	head -c 1048576 /dev/urandom > $data/seed/alpha.bin
	mktorrent -l 16 -a $tracker -o $torrents/alpha.torrent $data/seed/alpha.bin

	# a folder of three files, private, all of it here
	head -c 262144 /dev/urandom > $data/seed/bravo/one.bin
	head -c 131072 /dev/urandom > $data/seed/bravo/two.bin
	head -c 65536 /dev/urandom > $data/seed/bravo/three.txt
	mktorrent -p -l 15 -a $tracker -o $torrents/bravo.torrent $data/seed/bravo

	# one file that is nowhere, its tracker down: a download that never gets anywhere
	head -c 524288 /dev/urandom > /tmp/gone/charlie.bin
	mktorrent -l 16 -a $down -o $torrents/charlie.torrent /tmp/gone/charlie.bin
	rm -rf /tmp/gone

	# one file, all of it here, for a test to load and leave stopped
	head -c 196608 /dev/urandom > $data/seed/delta.bin
	mktorrent -l 15 -a $tracker -o $torrents/delta.torrent $data/seed/delta.bin

	# one file only the seeder has, which it hands out at 4 KB a second: 32 MB lasts hours
	head -c 33554432 /dev/urandom > $data/seeder/echo.bin
	mktorrent -l 18 -a $tracker -o $torrents/echo.torrent $data/seeder/echo.bin

	nohup rtorrent -n -o import=/etc/rtorrent-seeder.rc > /tmp/seeder.log 2>&1 &
" >&2

echo "RTORRENT_TEST_DATA=$data"
echo "RTORRENT_TEST_TORRENTS=$torrents"
