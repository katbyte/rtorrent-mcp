# Tools

rtorrent-mcp has 48 tools: 21 that read, 23 that write and 4 that delete. Each is named for what it acts on, then what it does: `download_list`, `server_info`.

A session only reads until it is told it may do more. Tools that write load with `--enable-write`, and tools that delete only with `--enable-delete` as well. `--ask` beside them has each call of one wait for the person at the client to say yes. A delete still removes nothing without `confirm: true`, and answers what would go. Every write takes `dry_run`.

`rtorrent-mcp tools` lists what the flags given would load, and needs no rTorrent. This page is written from the tools themselves by `go test ./cli/ -run TestTheToolsPageIsWhatIsRegistered -update`, and that test fails while it is out of date.

## Toolsets

**The default is `core` and `audit`: 14 tools that read, about 2,400 tokens.** Every tool's description takes room in a client's context before anyone asks a question, so `--toolsets` loads only the sets a session needs, and `core` always comes along.

| toolset | tools | with core | ~tokens with core |
|---|---|---|---|
| [`core`](#core) | 5 | 5 | 700 |
| [`audit`](#audit) | 9 | 14 | 2,400 |
| [`downloads`](#downloads) | 11 | 16 | 3,200 |
| [`trackers`](#trackers) | 8 | 13 | 2,100 |
| [`settings`](#settings) | 7 | 12 | 1,900 |
| [`automation`](#automation) | 5 | 10 | 1,800 |
| [`commands`](#commands) | 3 | 8 | 1,300 |
| `all` | 48 | 48 | 9,100 |

Tokens are what the model sees: each tool's name, description and inputs, measured over a real `tools/list` at four bytes a token, with every tool in the set loaded. A session that only reads loads fewer.

`--toolsets` also takes a family, every tool whose name starts with it: `audit`, `command`, `download`, `event`, `file`, `ipfilter`, `label`, `orphan`, `peer`, `ratio`, `schedule`, `server`, `session`, `setting`, `throttle`, `tracker`, `view`. `--allow-tools` adds single tools by name and `--deny-tools` takes them away.

## core

| tool | needs | what it does |
|---|---|---|
| `server_info` | nothing | Check rTorrent answers and say what it is: its version and libtorrent's, the machine it runs on, where it keeps downloads, how many it holds, and how fast it is fetching and sending. |
| `download_list` | nothing | List the downloads rTorrent holds, by name: each one's hash, state, size and how much is here, its rates and ratio, its label and folder, and what last went wrong with it. |
| `download_get` | nothing | Show one download: what download_list says of it, and its path, how many files it has, the views it is in, its throttle, its trackers and how each last answered, and the peers it is connected to. |
| `file_list` | nothing | List a download's files: each one's place, path within it, size, how much of it is here, and whether it is fetched. |
| `label_list` | nothing | List the labels the downloads have, as ruTorrent and most other tools keep them: how many downloads have each, in which states, their size and how much is here. |

## audit

| tool | needs | what it does |
|---|---|---|
| `audit_all` | nothing | Run every audit at its usual limits and say what is wrong with rTorrent's downloads, the gravest first: each finding names the audit that found it, and each audit is counted by severity. |
| `audit_downloads` | nothing | Find downloads that cannot get on: data rTorrent found missing or not matching its torrent, one with nothing to fetch from or no peer with all of it, a magnet link whose torrent has not come, those left stopped or paused part way, and those started stuck_days ago or more with nothing coming in, the magnet links whose torrents never came among them. |
| `audit_trackers` | nothing | Find started downloads their trackers do not serve: a tracker that no longer knows the torrent, as when it was removed there, every tracker failing, or none to ask. |
| `audit_space` | nothing | Find where the downloads still fetching will not fit, one by one and together, and where little space is left, by the free space rTorrent sees where each is kept. |
| `audit_seeding` | nothing | Find complete downloads not seeding at a ratio below 1, which a private tracker may hold against you, and those seeding that have sent nothing in idle_days, whose space download_remove would free. |
| `audit_paths` | nothing | Find downloads whose data meets another's: two kept at one place with different sizes, which write over each other, and one kept inside another's folder, whose data goes when that one is removed with delete_data. |
| `audit_orphans` | nothing | Find what is on disk where downloads are fetched to that no download rTorrent holds owns, with its size, as a download removed part way leaves (no_download); and downloads with data fetched that is not where rTorrent keeps it. |
| `audit_duplicates` | nothing | Find downloads that look to be of one thing, going by their names: two releases of one film or one episode, as when it was added more than once. |
| `audit_settings` | nothing | Find what in rTorrent's settings, and in how this server reaches it, puts downloads or its machine at risk: no session folder, a download's data not checked or its state not saved when it finishes, no download folder, and rTorrent's own port or plain http open across the network. |

## downloads

| tool | needs | what it does |
|---|---|---|
| `download_add` | `--enable-write` | Add a torrent to rTorrent: from a web address or a magnet link, a .torrent file on rTorrent's machine or on this one, or the file itself in base64. |
| `download_start` | `--enable-write` | Start downloads: a stopped one opens its files and goes on fetching or seeding, and a paused one goes on where it was. |
| `download_stop` | `--enable-write` | Stop downloads: each stops fetching and seeding and closes its files, so its data can be moved or checked. |
| `download_pause` | `--enable-write` | Pause downloads: each stops fetching and seeding for now and keeps its files open, so it goes on at once with download_resume. |
| `download_resume` | `--enable-write` | Go on with paused downloads where they were; a stopped one is started. |
| `download_check` | `--enable-write` | Check downloads' data against their torrents, as after data was moved or copied in by hand: what is found good is kept, what is not is fetched again. |
| `download_edit` | `--enable-write` | Change downloads: their label, priority, throttle, the views they are in, and what other programs keep on them. |
| `download_move` | `--enable-write` | Move downloads' data to another folder on rTorrent's machine, and have rTorrent use it there: each is stopped, moved, and started again if it was going. |
| `download_remove` | `--enable-delete` | Remove downloads from rTorrent, and with delete_data their data from its machine too, which cannot be undone; without it the data is left where it is. |
| `orphan_remove` | `--enable-delete` | Delete files and folders that no download owns from rTorrent's machine, which cannot be undone: only what audit_orphans finds, by the paths it names, and nothing a download keeps. |
| `file_edit` | `--enable-write` | Choose which of a download's files are fetched, and which first: off stops fetching a file, high fetches it before the rest. |

## trackers

| tool | needs | what it does |
|---|---|---|
| `tracker_list` | nothing | List the trackers the downloads have, by host: how many downloads each serves, in which states, their size, what they have sent and their ratio together, and how many it is not answering for. |
| `tracker_add` | `--enable-write` | Add a tracker to downloads, asked after the ones they have. |
| `tracker_edit` | `--enable-write` | Turn one of a download's trackers off or on: rTorrent stops asking one that is off, and keeps it, as rTorrent removes none. |
| `tracker_announce` | `--enable-write` | Have downloads ask their trackers for peers now, rather than when rTorrent next would, as after a tracker was added or a tracker said it was busy. |
| `peer_add` | `--enable-write` | Have a download connect to a peer it was not given by a tracker, such as one's own seedbox. |
| `peer_edit` | `--enable-write` | Act on a peer a download is connected to: disconnect it, snub it so nothing more is sent to it, or ban it, which disconnects it and takes it no more for that download. |
| `ipfilter_list` | nothing | List rTorrent's IP filter: the ranges of addresses whose peers it does not take, and those it sends to first. |
| `ipfilter_add` | `--enable-write` | Add to rTorrent's IP filter: an address or range, or a blocklist file of them on its machine, whose peers it does not take, or sends to first. |

## settings

| tool | needs | what it does |
|---|---|---|
| `setting_list` | nothing | List rTorrent's settings and what each is set to, as its config file writes them: limits on peers and uploads, ports, folders, encryption, DHT, ratios and the rest. |
| `setting_set` | `--enable-write` | Change one of rTorrent's settings, as setting_list names it, until rTorrent restarts: its config file is what it starts with. |
| `throttle_set` | `--enable-write` | Limit how fast rTorrent fetches and sends, in bytes a second: all of it together, or a named throttle that download_edit puts downloads under, which is made when it is not there. |
| `ratio_set` | `--enable-write` | Have rTorrent stop downloads seeding once they have sent enough: at min_ratio once they have sent min_upload_bytes, or at max_ratio whatever they have sent. |
| `view_list` | nothing | List rTorrent's views, the named lists of downloads it keeps: main, which holds every one, those it keeps by state, and those its config or view_add made. |
| `view_add` | `--enable-write` | Make a view: a named list of downloads, holding what download_edit puts in it, or with a filter what rTorrent keeps there itself. |
| `session_save` | `--enable-write` | Have rTorrent save each download's state to its session folder now, rather than when it next would, so that a restart or a crash loses nothing done since. |

## automation

| tool | needs | what it does |
|---|---|---|
| `event_list` | nothing | List what rTorrent runs by itself when something happens to a download, such as moving its data when it finishes, and when rTorrent starts or stops: each event's actions, by name. |
| `event_set` | `--enable-delete` | Have rTorrent run a command by itself each time an event happens, such as d.custom1.set=done when a download finishes, until it restarts. |
| `event_remove` | `--enable-write` | Have rTorrent stop running one action on an event, as event_list names it, until it restarts: its config sets it again then. |
| `schedule_add` | `--enable-write` | Have rTorrent run a job of its own on a timer, until it restarts: watch loads each .torrent put in a folder, with a label and data folder if given, and low_space stops downloads fetching where free space runs low. |
| `schedule_remove` | `--enable-write` | Have rTorrent stop running a job on its timer, by name, until it restarts: one schedule_add added, or one its config runs, such as low_diskspace. |

## commands

| tool | needs | what it does |
|---|---|---|
| `command_list` | nothing | List the commands rTorrent offers over RPC, as read from its source, by name: which change nothing, for command_read, and which change something, for command_run. |
| `command_read` | nothing | Run any rTorrent command that changes nothing, as command_list names it, on what target names and with the arguments given, and answer what rTorrent says. |
| `command_run` | `--enable-delete` | Run any rTorrent command, as command_list names it, on what target names and with the arguments given, and answer what rTorrent says. |
