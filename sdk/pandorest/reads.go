package main

// reads.go says which commands change nothing, which the list marks with the role "read" for the sweep and for a caller that only reads. A
// command reads when its slot answers a value and is given nothing past what it is run on; the source says no more than that, so the commands
// that look like it and act are named, as are the reads that take an argument.

// readRole is the role the list gives a command that changes nothing.
const readRole = "read"

// actsLikeARead are the commands the rule would call reads that do something, each with what.
var actsLikeARead = map[string]string{
	"choke_group.all.down.update_balance": "balances the download slots of every choke group",
	"choke_group.all.up.update_balance":   "balances the upload slots of every choke group",
	"close_untied":                        "closes every download whose .torrent file is gone",
	"remove_untied":                       "removes every download whose .torrent file is gone",
	"start_tied":                          "starts every download whose .torrent file is back",
	"stop_untied":                         "stops every download whose .torrent file is gone",
	"d.delete_tied":                       "deletes the .torrent file a download was loaded from",
	"scheduler.simple.added":              "runs the scheduler on a download just added",
	"scheduler.simple.removed":            "runs the scheduler on a download just removed",
	"scheduler.simple.update":             "runs the scheduler",
	"ui.unfocus_download":                 "moves the screen's focus off a download",
	"network.scgi.open_systemd":           "opens the SCGI socket systemd hands over",
	"print":                               "writes to rTorrent's log",
	"try":                                 "runs the commands it is given, which may be anything",
	"and":                                 "runs the commands it is given, which may be anything",
	"or":                                  "runs the commands it is given, which may be anything",
	"not":                                 "runs the command it is given, which may be anything",
}

// readsWithArgument are the commands that change nothing though they are given an argument, by what they are given.
var readsWithArgument = map[string]string{
	"d.custom":                       "the name of the custom field to read",
	"d.custom.items":                 "nothing, though it takes any number of arguments",
	"d.custom.keys":                  "nothing, though it takes any number of arguments",
	"throttle.down.max":              "a throttle's name",
	"throttle.up.max":                "a throttle's name",
	"throttle.down.rate":             "a throttle's name",
	"throttle.up.rate":               "a throttle's name",
	"d.views.has":                    "the name of a view",
	"view.list":                      "nothing",
	"view.size":                      "the name of a view",
	"view.size_not_visible":          "the name of a view",
	"system.env":                     "the name of an environment variable",
	"cat":                            "the values to join into text",
	"choke_group.index_of":           "the name of a choke group",
	"choke_group.general.size":       "a choke group's name or index",
	"choke_group.tracker.mode":       "a choke group's name or index",
	"choke_group.up.rate":            "a choke group's name or index",
	"choke_group.down.rate":          "a choke group's name or index",
	"choke_group.up.max":             "a choke group's name or index",
	"choke_group.up.max.unlimited":   "a choke group's name or index",
	"choke_group.up.total":           "a choke group's name or index",
	"choke_group.up.queued":          "a choke group's name or index",
	"choke_group.up.unchoked":        "a choke group's name or index",
	"choke_group.up.heuristics":      "a choke group's name or index",
	"choke_group.down.max":           "a choke group's name or index",
	"choke_group.down.max.unlimited": "a choke group's name or index",
	"choke_group.down.total":         "a choke group's name or index",
	"choke_group.down.queued":        "a choke group's name or index",
	"choke_group.down.unchoked":      "a choke group's name or index",
	"choke_group.down.heuristics":    "a choke group's name or index",
	"convert.kb":                     "a number of bytes",
	"convert.mb":                     "a number of bytes",
	"convert.xb":                     "a number of bytes",
	"convert.date":                   "a time",
	"convert.time":                   "a time",
	"convert.gm_date":                "a time",
	"convert.gm_time":                "a time",
	"convert.elapsed_time":           "a time",
	"convert.throttle":               "a rate",
}

// isRead reports whether a command changes nothing.
func isRead(c *command) bool {
	if _, acts := actsLikeARead[c.Name]; acts {
		return false
	}
	if _, ok := readsWithArgument[c.Name]; ok {
		return true
	}

	return c.Takes == takesObject && c.Ignores && !c.Void
}
