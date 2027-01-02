# rtorrent-mcp - an rTorrent MCP server, CLI and Go SDK

[![GitHub release](https://img.shields.io/github/v/release/katbyte/rtorrent-mcp?color=blueviolet)](https://github.com/katbyte/rtorrent-mcp/releases/latest)
[![Go Version](https://img.shields.io/github/go-mod/go-version/katbyte/rtorrent-mcp?color=00ADD8)](https://github.com/katbyte/rtorrent-mcp/blob/main/go.mod)
![build](https://github.com/katbyte/rtorrent-mcp/actions/workflows/build.yaml/badge.svg)
![tests](https://github.com/katbyte/rtorrent-mcp/actions/workflows/pr-tests.yaml/badge.svg)
![acceptance](https://github.com/katbyte/rtorrent-mcp/actions/workflows/pr-acceptance.yaml/badge.svg)
![lint](https://github.com/katbyte/rtorrent-mcp/actions/workflows/pr-golangci-lint.yaml/badge.svg)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/katbyte/rtorrent-mcp/badges/coverage.json)](https://github.com/katbyte/rtorrent-mcp/actions/workflows/coverage.yaml)

An [MCP](https://modelcontextprotocol.io) server, CLI and Go SDK for looking after an [rTorrent](https://github.com/rakshasa/rtorrent) from Claude Code, Claude Desktop, or any other MCP client.

## Install

Take a binary from [the releases](https://github.com/katbyte/rtorrent-mcp/releases), run the image `ghcr.io/katbyte/rtorrent-mcp`, or build it with `make install`. It is built for rTorrent 0.16.31, and tested against 0.16.28 and 0.16.5 as well.

Every release is signed with cosign and carries a record of how it was built. To check a download, or the image:

```bash
gh attestation verify rtorrent-mcp_*_linux_amd64.tar.gz --repo katbyte/rtorrent-mcp
gh attestation verify oci://ghcr.io/katbyte/rtorrent-mcp:latest --repo katbyte/rtorrent-mcp
```

## Quick start

Point it at the web server in front of rTorrent, as ruTorrent and Flood reach it, or at rTorrent's own SCGI port or socket. [Connecting](docs/connecting.md) has the ways in.

```bash
export RTORRENT_SERVER=https://seedbox.example.net/RPC2
export RTORRENT_USERNAME=... RTORRENT_PASSWORD=...   # the web server's login, if it has one
rtorrent-mcp info
```

Register it with Claude Code. It only reads unless `--enable-write` is given, and `--ask` beside it asks you before each change.

```bash
claude mcp add rtorrent -e RTORRENT_SERVER=https://seedbox.example.net/RPC2 -e RTORRENT_USERNAME=... -e RTORRENT_PASSWORD=... -- rtorrent-mcp serve
```

## What is here

| | |
|---|---|
| `sdk/rtorrent` | a typed client with a method for every command rTorrent offers, generated from its source |
| `sdk/rtorrentrpc` | the connection: XML-RPC over HTTP, SCGI or a socket |
| `sdk/rtorrenttest` | a stand-in rTorrent for tests |
| `tools` | the MCP tools, and which of them a session gets |
| `rtorrent-mcp serve` | the MCP server, over stdio or HTTP |
| `rtorrent-mcp tools` | lists the tools the flags would load, with no rTorrent |
| `rtorrent-mcp info` | checks an address and a login |

## Toolsets

A session loads `core` and `audit` unless `--toolsets` names others, or `all`. It only reads until `--enable-write` is given, and removes nothing until `--enable-delete` is given as well. [Tools](docs/tools.md) lists every tool and what each set costs a client.

| toolset | what it covers |
|---|---|
| `core` | which rTorrent this is, its downloads, and each one's files, trackers, peers and labels |
| `audit` | what is wrong, from every audit below |
| `downloads` | downloads added, started, stopped, paused, checked, changed, moved and removed, and which files are fetched |
| `trackers` | trackers listed by host, added, turned off and asked; peers added, snubbed or sent away; the IP filter |
| `settings` | rTorrent's settings, encryption and DHT among them, speed limits, the ratio it stops seeding at, views, and its session saved |
| `automation` | what rTorrent does by itself: actions on a download's events, watch folders, and stopping when space runs low |
| `commands` | any rTorrent command, listed, read, or run when nothing else does it |

## Audits

Each audit only reports, and changes nothing. [Audits](docs/audits.md) has every rule.

| audit | what it catches |
|---|---|
| `audit_all` | every audit below at once, counted by audit and severity: where to start |
| `audit_downloads` | data missing or damaged, nothing to fetch from, downloads left stopped or paused part way, and those stuck for days |
| `audit_trackers` | a tracker that no longer knows a torrent, every tracker failing, none to ask |
| `audit_space` | downloads that will not fit where they are kept, disks low on space, and downloads rTorrent stopped for it |
| `audit_seeding` | complete downloads not seeding below a ratio of 1, and those seeding that have sent nothing for a month |
| `audit_paths` | two downloads writing over each other's data, and one inside another's folder |
| `audit_orphans` | data in the download folder that no download owns, with its size, and downloads whose data is gone; `orphan_remove` deletes what you name |
| `audit_duplicates` | two releases of one film or episode, going by their names |
| `audit_settings` | no session folder, data not checked or saved when done, and rTorrent's port or plain http open across the network |

## Settings

| flag | environment | what it is |
|---|---|---|
| `--server` | `RTORRENT_SERVER` | where rTorrent is reached: `https://host/RPC2`, `scgi://host:port`, or a socket's path |
| `--username`, `--password` | `RTORRENT_USERNAME`, `RTORRENT_PASSWORD` | the web server's login |
| `--password-file` | `RTORRENT_PASSWORD_FILE` | a file holding the password, in place of `--password` |
| `--fingerprint` | `RTORRENT_FINGERPRINT` | the web server's certificate fingerprint |
| `--ca-file` | `RTORRENT_CA_FILE` | the authority that signed the web server's certificate |
| `--skip-certificate-check` | `RTORRENT_SKIP_CERTIFICATE_CHECK` | take whatever certificate the web server shows |
| `--untrusted` | `RTORRENT_UNTRUSTED` | over SCGI, have rTorrent run only what it marks safe |
| `--enable-write` | `RTORRENT_ENABLE_WRITE` | load the tools that change something |
| `--enable-delete` | `RTORRENT_ENABLE_DELETE` | load the tools that delete too; needs `--enable-write` |
| `--ask` | `RTORRENT_ASK` | ask you before each call of a tool the two above load; needs `--enable-write` |
| `--toolsets` | `RTORRENT_TOOLSETS` | which groups of tools to load; `core,audit` by default, `all` for every one |
| `--allow-tools`, `--deny-tools` | `RTORRENT_ALLOW_TOOLS`, `RTORRENT_DENY_TOOLS` | add or take away tools by name |
| `--listen` | `RTORRENT_LISTEN` | serve over HTTP on this address, in place of stdio |
| `--auth-token` | `RTORRENT_AUTH_TOKEN` | the token an HTTP client must send |
| `--allow-no-auth` | `RTORRENT_ALLOW_NO_AUTH` | serve over HTTP with no token, for anyone who can reach the port |
| `--config` | `RTORRENT_CONFIG` | read settings from this file, in place of `~/.rtorrent-mcp` |
| `--log` | `RTORRENT_LOG` | how much to log: `info`, `debug` or `trace` |

The same settings can go in a `.rtorrent-mcp` file in your home directory, as `SERVER=...` or `PASSWORD_FILE=...` lines. No file in the current directory is read, and a name in the file that is no setting stops the start.

## Use it from Go

```go
conn, err := rtorrentrpc.Dial("https://seedbox.example.net/RPC2", rtorrentrpc.Options{Username: user, Password: password})
if err != nil {
	return err
}
c, err := rtorrent.New(conn)
if err != nil {
	return err
}

name, err := c.DName(ctx, hash) // name.Answer is the download's name
```

`conn.Multicall` sends many commands in one request, each answered or refused on its own.

## How this is built

- I set the design, the scope and the rules, and decide what stays.
- The client is generated with [pandorest](https://github.com/katbyte/pandorest) from a list of commands read out of rTorrent's own source, since rTorrent describes none of them.
- The SDK and the tools are each tested against a real rTorrent in Docker, built from the same release, started clean for every run and filled with made-up torrents: seeding, private, stopped, one whose tracker is gone, and one fetching from a second rTorrent. Every command that only reads is called, and every tool must answer in that run or it fails.
- CI runs build, unit tests with the race detector, the live tests, golangci-lint, CodeQL, govulncheck, a Trivy scan of the binary, zizmor, actionlint, yamllint, shellcheck, typos, markdownlint, and a check of the vendored dependencies.

## More

- [Tools](docs/tools.md): every tool by toolset, and what each set costs a client
- [Audits](docs/audits.md): every check each audit makes
- [Connecting](docs/connecting.md): the ways in, logins, certificates, and callers rTorrent does not trust
- [Development](docs/development.md): the checks, and the live tests against a real rTorrent
- [What rTorrent's source says of its commands, and what it leaves out](api-defs/README.md)
- [Contributing](CONTRIBUTING.md) and [the changelog](CHANGELOG.md)
