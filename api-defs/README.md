# What rTorrent's source says of its commands, and what it leaves out

rTorrent publishes no description of its commands. `sdk/pandorest` reads them from the C++ source of a release, rTorrent's and libtorrent's, without building or running anything. The test server is built from the same release.

| | |
|---|---|
| `rtorrent-methods-0.16.31.json` | rTorrent 0.16.31: 937 commands offered over RPC, 463 of them changing nothing |
| `rtorrent-0.16.31/` | the same, imported into pandorest's definitions, which `sdk/rtorrent` is generated from |
| `rtorrent-answers-0.16.31.json` | what a real rTorrent was heard to answer: kinds only |

None holds anything of a server it was taken from: no names, addresses or settings.

## What the source says

For each command: its name, what it is run on (nothing, a download, or one of its files, peers or trackers), what it takes after that, whether it is offered over RPC, and whether rTorrent runs it for a caller it does not trust. The reader expands rTorrent's registration macros as the compiler would. A macro or a name it cannot follow fails the read, so a release that changes how commands are made is noticed, not passed over.

## What it leaves out

**What a command answers.** The source never says. The live sweep calls every read and notes what each answered, and the import types it from that. For a new release, run `make answers`.

**Which commands only read.** A command that answers something and takes nothing past its target is taken to read. `sdk/pandorest/reads.go` names the ones that look like that and act, and the reads that take an argument.

## What a real rTorrent does

Each is held by a live test in `acceptance/rtorrent` unless the table says otherwise. The stand-in in `sdk/rtorrenttest` answers the same way.

| what rTorrent does | held by |
|---|---|
| It lists 965 commands. The client has 937; 25 more are listed but refused over RPC, and `fi.` commands take a place in a file tree no caller can name. | `TestTheClientHasEveryCommandTheServerLists` |
| It reads no fractions. A whole number is sent as one, and a value with a fraction is refused before it is sent. | `sdk/rtorrentrpc` unit tests |
| Every refusal of its own is the same fault, -500, told apart only by its words: `info-hash not found`, `invalid target`, `Could not find view.` | `TestMulticallAnswersEachCommandOnItsOwn`, and `TestDownloadListShowsEachDownloadAsItIs` in `acceptance/tools` |
| A multicall's command without `=` is refused, and no view is `main`, which holds every download. | `TestEachMulticallAnswersARowForEach` |
| `d.mode` is refused for every download: 0.16 never sets one. | `TestReadSweep` |
| A choke group's counts are always empty in 0.16. | `TestReadSweep` |
| `d.directory_base.set`, an old name kept for `d.directory.base.set`, makes the same Go name. The workaround `rtorrent-legacy-names` names it `DDirectoryBaseSetLegacy`. | `sdk/pandorest/workarounds` unit tests |
