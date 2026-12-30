# Audits

Each audit only reports. Nothing in rTorrent is changed by one. Every finding has a severity, a one-word check that `by_check` counts, the download, folder or setting it is about, and a sentence saying what it means and which tool fixes it.

- **critical**: a download is lost or will not finish.
- **warning**: it will not, if left.
- **notice**: worth knowing, and harming nothing yet.

`checked` says how many downloads an audit looked at, or settings for `audit_settings`. No findings beside nothing checked means there was nothing to look at, not that all is well.

## audit_all

Runs every audit below at its usual limits and answers one list, the gravest first. Each finding names the audit that found it, and each audit is counted by severity. Start here, then run an audit with a count above none for its own limits.

An audit that could not run is named in `failed`, with why beside its counts, and the rest answer as usual.

## audit_downloads

Looks at every download.

| check | severity | found when |
|---|---|---|
| `check_failed` | critical | rTorrent holds it back until it is checked again: its data did not match its torrent, or it was stopped as space ran low |
| `data_error` | critical | rTorrent says something went wrong with its data, such as files gone since it was finished |
| `magnet_stuck` | warning | it is a magnet link whose torrent has not come in `stuck_days`, 7 unless given |
| `stuck_part_way` | warning | it was started `stuck_days` ago or more, is not finished, and nothing is coming in |
| `nothing_to_fetch_from` | warning | it is fetching, with no peer and nothing coming in; for a magnet link, its torrent has not come |
| `stopped_part_way` | notice | it is stopped and not finished |
| `paused_part_way` | notice | it is paused and not finished |
| `magnet_waiting` | notice | it is a magnet link with peers connected, and none has handed over its torrent yet |
| `no_whole_copy` | notice | it is fetching, and none of the peers it has has all of it |

How long is counted from when it was last started or stopped, the nearest rTorrent keeps to when it last got anywhere. A magnet link is named by the name its link gives, where it gives one.

## audit_trackers

Looks at the downloads that are started; a stopped one asks no tracker.

| check | severity | found when |
|---|---|---|
| `unregistered` | critical | a tracker says it does not know the torrent, as when it was removed there |
| `trackers_failing` | warning | none of its trackers answered the last time it was asked |
| `no_tracker` | warning | it is private and has no tracker turned on, so it finds no peers |
| `no_tracker` | notice | it is public and has no tracker turned on |

## audit_space

Looks at the downloads whose files are open, as rTorrent sees free space only there. Downloads that see about the same free space are taken to share a disk.

| check | severity | found when |
|---|---|---|
| `will_not_fit` | critical | what it still has to fetch is more than is free where it is kept |
| `stopped_low_space` | critical | rTorrent stopped it as space ran low, and still says so; `download_check` goes on with it once there is room |
| `fetching_will_not_fit` | warning | the downloads fetching on one disk have more to fetch together than is free there |
| `low_space` | warning | a disk has less free than `min_free_bytes`, 1 GiB unless given |

## audit_seeding

Looks at the downloads that are complete.

| check | severity | found when |
|---|---|---|
| `stopped_below_ratio` | warning | it is private, not seeding, and has sent less than it fetched |
| `stopped_below_ratio` | notice | it is public, not seeding, and has sent less than it fetched |
| `sent_nothing` | notice | it is seeding and has sent nothing in `idle_days`, 30 unless given |

## audit_paths

Looks at every download, by where its data is.

| check | severity | found when |
|---|---|---|
| `shared_data` | critical | another download keeps data of another size at the same place, so each writes over the other's |
| `inside_another` | warning | its data is inside another download's folder, so removing that one with `delete_data` takes it too |

Two downloads of one size at one place are one copy of the data, as a cross-seed keeps it, and are fine.

## audit_orphans

Looks at what is in rTorrent's download folder, or in the `folders` given, and never below them. rTorrent lists no folder itself, so a program on its machine does: a caller it does not trust is refused.

| check | severity | found when |
|---|---|---|
| `data_missing` | critical | rTorrent holds part of it as fetched, and nothing is where it keeps it |
| `no_such_folder` | warning | a folder to look in is not there |
| `no_download` | notice | a file or folder where downloads are fetched to is no download's data, as one removed part way leaves |
| `no_download_finished` | notice | the same in a folder `finished_folders` names, where a download removed with its data kept leaves it |

**Two kinds of folder.** Where downloads are fetched to, data no download owns is most likely junk. Where finished downloads are moved to, it is often meant: data waiting to be copied elsewhere. So that folder is looked in only when `finished_folders` names it, and what is found there is counted apart, in `finished_bytes`.

`looked_in` says where it looked. `kept_elsewhere` and `moved_to` name the folders downloads keep data in, and the ones rTorrent's own actions move finished downloads to, that were not looked in.

A folder with a download somewhere inside it is owned, and so is the `.meta` file rTorrent keeps for a download that began as a magnet link. Each finding has its `size_bytes`; sizes are measured for ten seconds at most, and rTorrent does nothing else meanwhile.

`orphan_remove` deletes what is named, and only what this audit finds. It needs `--enable-delete` and `confirm`, and `finished` as well for anything in a finished folder. A large folder takes longer to delete than the answer waits: `still_deleting` names what is still going, and it finishes by itself.

## audit_duplicates

Looks at every download's name. The title is what comes before the year, the episode or the first word about how it was made, so it is a guess.

| check | severity | found when |
|---|---|---|
| `same_title` | notice | another download has the same title; the finding says which is the furthest along |

Two downloads of one name and size are one copy, as a cross-seed keeps it, and are fine.

A magnet link goes by the name its link gives. When those names could not be read, `note` says so, as the audit then finds fewer.

## audit_settings

Looks at rTorrent's settings, and at how this server reaches it.

| check | severity | found when |
|---|---|---|
| `no_session` | warning | rTorrent keeps no session folder, so a restart forgets every download |
| `open_rpc_port` | warning | this server reaches rTorrent's own port across the network, which asks no login |
| `plain_http` | warning | this server reaches rTorrent over plain http across the network |
| `not_saved_when_done` | notice | a download's state is not saved when it finishes |
| `not_checked_when_done` | notice | a download's data is not checked when it finishes |
| `no_download_folder` | notice | rTorrent has no folder for a download given none |
