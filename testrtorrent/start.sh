#!/bin/sh
# Starts the test rTorrent: nginx in front, with the login the tests use, then rTorrent itself, as the user it runs as.
set -eu

user=${RTORRENT_TEST_USER:-tester}
password=${RTORRENT_TEST_PASSWORD:-tester}
printf '%s:%s\n' "$user" "$(openssl passwd -apr1 "$password")" > /etc/nginx/rtorrent.htpasswd

# the tracker names the seeder at the container's own address, since libtorrent takes no peer at 127.0.0.1 from a tracker
ip=$(hostname -i | cut -d' ' -f1)
printf "return 200 'd8:completei1e10:incompletei1e8:intervali60e12:min intervali30e5:peersld2:ip%d:%s4:porti50001eeee';\n" "${#ip}" "$ip" > /etc/nginx/announce.conf
nginx

# -n reads no ~/.rtorrent.rc; the settings are the image's own
exec su rtorrent -s /bin/sh -c 'exec rtorrent -n -o import=/etc/rtorrent.rc'
