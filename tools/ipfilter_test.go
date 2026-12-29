package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// The filter is listed as rTorrent writes it and looked up by address, and what rTorrent would not read as an address is refused before it is asked.
func TestTheIPFilterIsReadAndAddedTo(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("ipv4_filter.dump", []string{"10.0.0.0-10.0.0.255 unwanted", "10.0.0.128-10.0.0.130 preferred"})
	rt.Answer("ipv4_filter.add_address", 0)

	if rows := acctest.Rows(t, s.Call(t, "ipfilter_list", map[string]any{"address": "10.0.0.129"})["ranges"], "ranges"); len(rows) != 2 || rows[1]["kind"] != "preferred" || rows[1]["to"] != "10.0.0.130" {
		t.Errorf("ipfilter_list of an address in two ranges = %v", rows)
	}
	for _, address := range []string{"10.0.0.1-10.0.0.9", "10.0.0.0/8", " 192.0.2.7 "} {
		if sent, got := sends(t, rt, s, "ipfilter_add", map[string]any{"address": address, "kind": "preferred"}); strings.Join(sent, "; ") != "ipv4_filter.add_address  "+strings.TrimSpace(address)+" preferred; ipv4_filter.dump " || got["ranges"] != float64(2) {
			t.Errorf("ipfilter_add %s sent %v and answered %v", address, sent, got)
		}
	}
	if sent, got := sends(t, rt, s, "ipfilter_add", map[string]any{"file": "/lists/level1", "dry_run": true}); len(sent) != 0 || strings.Join(acctest.Strs(t, got["changes"], "changes"), "") != "would add every range in /lists/level1 as unwanted" {
		t.Errorf("a dry run of a file sent %v and answered %v", sent, got)
	}

	for want, args := range map[string]map[string]any{
		`"10.0.0.9-10.0.0.1" is not an address`: {"address": "10.0.0.9-10.0.0.1"},
		`"::1" is not an address`:               {"address": "::1"},
		`"2001:db8::/32" is not an address`:     {"address": "2001:db8::/32"},
		`"once" is no kind of range`:            {"address": "10.0.0.1", "kind": "once"},
		"give address or file":                  {"address": "10.0.0.1", "file": "/lists/level1"},
		`file "level1" is not a file`:           {"file": "level1"},
	} {
		if msg := s.CallErr(t, "ipfilter_add", args); !strings.Contains(msg, want) {
			t.Errorf("ipfilter_add %v = %q, want %q", args, msg, want)
		}
	}
	if msg := s.CallErr(t, "ipfilter_list", map[string]any{"address": "10.0.0"}); !strings.Contains(msg, "is not an IPv4 address") {
		t.Errorf("ipfilter_list of what is not an address = %q", msg)
	}

	rt.Refuse("ipv4_filter.dump", &rtorrenttest.Fault{Code: -500, Message: "unread"})
	if msg := s.CallErr(t, "ipfilter_add", map[string]any{"address": "10.0.0.1"}); !strings.Contains(msg, "it was added, and the filter could not be read back") {
		t.Errorf("ipfilter_add with the filter unread after = %q", msg)
	}
	if msg := s.CallErr(t, "ipfilter_list", nil); !strings.Contains(msg, "unread") {
		t.Errorf("ipfilter_list unread = %q", msg)
	}
	rt.Refuse("ipv4_filter.add_address", &rtorrenttest.Fault{Code: -500, Message: "no"})
	if msg := s.CallErr(t, "ipfilter_add", map[string]any{"address": "10.0.0.1"}); !strings.Contains(msg, "nothing was added") {
		t.Errorf("ipfilter_add refused = %q", msg)
	}
}
