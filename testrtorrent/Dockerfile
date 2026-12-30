# A throwaway rTorrent for the live tests: make testacc builds it, fills it with made-up torrents and throws it away.
#
# It is the release sdk/rtorrent is generated from, built from the release's own tarballs, so what the tests find is what the client was made
# for. RTORRENT_VERSION moves it, with the list of commands in api-defs (see api-defs/README.md).
#
# rTorrent takes calls on its own SCGI port, 5000, and through nginx on 8000 behind a login, as a seedbox puts it: the suites talk to both.
FROM mirror.gcr.io/library/alpine:3.23 AS build

ARG RTORRENT_VERSION=0.16.31
ARG RTORRENT_SHA256=77b0f5dbc7a3b34ad1cd8054607f41930604c814696b7ae2dc50486772c565fa
ARG LIBTORRENT_SHA256=5afb92262207c8e47de64c54960d996c82477b44bd53b91a94fd8002d3b15c79

RUN apk add --no-cache build-base linux-headers pkgconf curl-dev openssl-dev zlib-dev ncurses-dev

ADD https://github.com/rakshasa/rtorrent/releases/download/v${RTORRENT_VERSION}/libtorrent-${RTORRENT_VERSION}.tar.gz /src/libtorrent.tar.gz
ADD https://github.com/rakshasa/rtorrent/releases/download/v${RTORRENT_VERSION}/rtorrent-${RTORRENT_VERSION}.tar.gz /src/rtorrent.tar.gz

# XML-RPC through the tinyxml2 rTorrent carries, as its release builds do; the rest as the release's configure has it
RUN cd /src \
    && echo "${LIBTORRENT_SHA256}  libtorrent.tar.gz" | sha256sum -c - \
    && echo "${RTORRENT_SHA256}  rtorrent.tar.gz" | sha256sum -c - \
    && tar -xzf libtorrent.tar.gz && tar -xzf rtorrent.tar.gz \
    && cd /src/libtorrent-${RTORRENT_VERSION} && ./configure --prefix=/usr --disable-debug && make -j"$(nproc)" && make install && make install DESTDIR=/out \
    && cd /src/rtorrent-${RTORRENT_VERSION} && ./configure --prefix=/usr --disable-debug --with-xmlrpc-tinyxml2 && make -j"$(nproc)" && make install DESTDIR=/out

FROM mirror.gcr.io/library/alpine:3.23

# nginx is the web server in front, mktorrent makes the made-up torrents, openssl writes the login nginx checks
RUN apk add --no-cache libcurl libstdc++ ncurses-libs zlib nginx mktorrent openssl \
    && adduser -D -h /home/rtorrent -u 1000 rtorrent \
    && mkdir -p /data /session /session-seeder /fixtures && chown rtorrent:rtorrent /data /session /session-seeder /fixtures

COPY --from=build /out/usr/ /usr/
COPY rtorrent.rc rtorrent-seeder.rc /etc/
# an older release names the port settings as they were once named
RUN grep -q 'network.listen.port.range.set' /usr/bin/rtorrent || sed -i -e 's/network\.listen\.port\.range\.set/network.port_range.set/' -e 's/network\.listen\.port\.random\.set = 0/network.port_random.set = no/' /etc/rtorrent.rc /etc/rtorrent-seeder.rc
COPY nginx.conf /etc/nginx/http.d/default.conf
COPY start.sh furnish.sh /usr/local/bin/

EXPOSE 5000 8000
CMD ["/usr/local/bin/start.sh"]
