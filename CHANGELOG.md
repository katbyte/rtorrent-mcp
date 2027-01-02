# Changelog

## Unreleased

### Added

- **An MCP server for rTorrent.** 48 tools that add, run, move and remove downloads, and set rTorrent up, with eight audits.
- **rTorrent's own jobs.** Watch folders, a low-space stop, seeding ratios, actions on download events, and an IP filter.
- **Every change says what it would do first.** Each write takes `dry_run`; removing anything needs `confirm`.
- **Changes can wait for your yes.** With `--ask` beside `--enable-write`, each change or delete asks you first.
- **Any command at all.** `command_read` and `command_run` reach what no other tool does.
- **A Go SDK for every command.** A typed method for each, read from rTorrent's own source, and a stand-in rTorrent for tests.
- **Older rTorrent works too.** Tested against 0.16.28 and 0.16.5 as well as 0.16.31.
- **Any way in.** A web server in front with a login, rTorrent's own SCGI port, or its socket.
- **Signed releases**, each with a record of how it was built. `gh attestation verify` checks a download.
