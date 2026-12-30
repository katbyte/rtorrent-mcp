package tools

import (
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrenttest"
)

// A release's name is read for what it is of: the words before its year, its episode or how it was made, so two releases of one thing read the same.
func TestATitleIsReadFromAReleasesName(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"The.Hunt.With.John.Walsh.S04E13.720p.HDTV.x264-GRP": "the hunt with john walsh s04e13",
		"The Hunt With John Walsh S04E13 480p":               "the hunt with john walsh s04e13",
		"the_hunt_with_john_walsh_4x13":                      "the hunt with john walsh 4x13",
		"The.Film.2019.1080p.BluRay.x264-GRP.mkv":            "the film 2019",
		"The Film (2019) [2160p]":                            "the film 2019",
		"The.Film.2160p.UHD.BluRay":                          "the film",
		"2001.A.Space.Odyssey.1968.REMUX":                    "2001 a space odyssey 1968",
		"A.Show.S02.COMPLETE.1080p":                          "a show s02",
		"It's.A.Complete.Unknown.2024.WEB-DL":                "its a complete unknown 2024",
		"ubuntu-24.04-desktop-amd64.iso":                     "ubuntu 24 04 desktop amd64",
		"0123456789ABCDEF0123456789ABCDEF01234567.meta":      "0123456789abcdef0123456789abcdef01234567",
		"...": "",
	} {
		if got := titleOf(name); got != want {
			t.Errorf("titleOf(%q) = %q, want %q", name, got, want)
		}
	}
}

// audit_duplicates finds downloads whose names say they are of one thing, and says which is furthest along; two of one name and size are one copy.
func TestAuditDuplicatesFindsOneThingFetchedMoreThanOnce(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	part := func(done int) map[string]any {
		return map[string]any{"d.complete": 0, "d.size_bytes": 100, "d.completed_bytes": done, "d.left_bytes": 100 - done}
	}
	for _, d := range []rtorrenttest.Download{
		auditMade(1, "A.Show.S04E13.720p.HDTV-GRP", part(0)),
		auditMade(2, "A Show S04E13 480p", part(40)),
		auditMade(3, "a.show.s04e13.sd.xvid", part(0)),
		auditMade(4, "A.Show.S04E14.720p", part(0)),
		auditMade(5, "The.Film.2019.1080p.BluRay.mkv", nil),
		auditMade(6, "The Film (2019) [2160p]", part(10)),
		auditMade(7, "The.Film.2018.1080p", nil),
		auditMade(8, "Cross.Seed.2020.1080p", nil),
		auditMade(9, "Cross.Seed.2020.1080p", nil),
	} {
		rt.Add(d)
	}

	got, out := found(t, s, "audit_duplicates", nil)
	want := "notice same_title A Show S04E13 480p; notice same_title A.Show.S04E13.720p.HDTV-GRP; notice same_title a.show.s04e13.sd.xvid; notice same_title The Film (2019) [2160p]; notice same_title The.Film.2019.1080p.BluRay.mkv"
	if strings.Join(got, "; ") != want || out["checked"] != float64(9) {
		t.Errorf("audit_duplicates found\n%s\nwant\n%s\n(%v)", strings.Join(got, "; "), want, out)
	}
	for _, f := range acctest.Rows(t, out["findings"], "findings") {
		detail := acctest.Str(f["detail"])
		switch f["name"] {
		case "A Show S04E13 480p":
			if !strings.Contains(detail, `one of 3 downloads of "a show s04e13"`) || !strings.Contains(detail, "this one is the furthest along, at 40%, so it is the one to keep") {
				t.Errorf("the one furthest along is said as %q", detail)
			}
		case "The Film (2019) [2160p]":
			if !strings.Contains(detail, "The.Film.2019.1080p.BluRay.mkv (0000000000000000000000000000000000000005) is the furthest along, at 100%") {
				t.Errorf("the one behind is said as %q", detail)
			}
		}
	}
}

// Magnet links whose names could not be read are compared by their hashes, and the audit says so; a read that fails is tried once more.
func TestAuditDuplicatesSaysWhenMagnetNamesCouldNotBeRead(t *testing.T) {
	t.Parallel()

	rt, s := standIn(t)
	rt.Answer("session.path", "/session")
	const link = "10:magnet-uri46:magnet:?xt=urn:btih:1&dn=A.Show.S04E13.1080p22:rtorrent_meta_download"
	var runs int
	rt.Handle("execute.capture_nothrow", func([]any) (any, error) {
		runs++
		if runs%2 == 1 {
			return nil, &rtorrenttest.Fault{Code: -500, Message: "busy"}
		}

		return link + "\n\nrc=0", nil
	})
	rt.Add(auditMade(1, "0000000000000000000000000000000000000001.meta", map[string]any{"d.is_meta": 1, "d.complete": 0}))
	rt.Add(auditMade(2, "A.Show.S04E13.720p", nil))

	// the first read fails and the second names the link
	if got, out := found(t, s, "audit_duplicates", nil); len(got) != 2 || out["note"] != nil || runs != 2 {
		t.Errorf("audit_duplicates with a read that failed once found %v after %d reads (%v)", got, runs, out["note"])
	}

	rt2, s2 := standIn(t)
	rt2.Answer("session.path", "/session")
	rt2.Refuse("execute.capture_nothrow", &rtorrenttest.Fault{Code: -500, Message: "busy"})
	rt2.Add(auditMade(1, "0000000000000000000000000000000000000001.meta", map[string]any{"d.is_meta": 1, "d.complete": 0}))
	rt2.Add(auditMade(2, "A.Show.S04E13.720p", nil))
	if got, out := found(t, s2, "audit_duplicates", nil); len(got) != 0 || !strings.Contains(acctest.Str(out["note"]), "the names of 1 magnet links could not all be read") || !strings.Contains(acctest.Str(out["note"]), "busy") || ran(rt2, "execute.capture_nothrow") != 2 {
		t.Errorf("audit_duplicates with links that could not be read found %v and says %q", got, out["note"])
	}
}
