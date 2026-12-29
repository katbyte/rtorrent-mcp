# Connecting to rTorrent

rTorrent answers XML-RPC over SCGI, on a port or a socket of its own. Most setups put a web server in front of that, as ruTorrent and Flood use it. `rtorrent-mcp info` checks a setting works before a client is pointed at it.

## The address

| `--server` | reaches |
|---|---|
| `https://seedbox.example.net/RPC2` | the web server in front of rTorrent, at the path it serves rTorrent on; `http://` works too |
| `scgi://127.0.0.1:5000` | rTorrent's own port, set by `network.scgi.open_port` |
| `/run/rtorrent/rpc.socket` | rTorrent's own socket, set by `network.scgi.open_local`; `unix://` or `scgi://` before the path is the same |

rTorrent's own port has no login, and anyone who can reach it can run any command, programs included. Keep it on `127.0.0.1` or a socket, and put a web server with a login in front of anything else.

## The login

`--username` and `--password` are the web server's login, sent with every request. `--password-file` reads the password from a file, as a secret is handed to a container. A login given for rTorrent's own port is refused, since it has none to check.

## The certificate

A web server with a certificate the system trusts needs nothing more. For one it does not:

- `--fingerprint` takes only the certificate with that SHA-256 fingerprint.
- `--ca-file` takes a certificate signed by the authority in that PEM file.
- `--skip-certificate-check` takes any certificate. Nothing then says it is your server that answers, and the password is sent all the same.

## Callers rTorrent does not trust

`--untrusted` asks rTorrent, over its own port or socket, to run only the commands it marks safe: none that runs a program or makes other commands. `server_info` then says which of its reads rTorrent would not answer, and answers the rest. Over HTTP the web server decides, if anything does.

## Logging

`--log debug` (`RTORRENT_LOG=debug`) logs each call, and `trace` each request and answer, with the password taken out.
