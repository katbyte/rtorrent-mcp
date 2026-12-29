//go:build acceptance

package rtorrent_test

import (
	"testing"
	"time"

	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/definitions"
	"github.com/katbyte/pandorest/sweep"
	"github.com/katbyte/rtorrent-mcp/sdk/pandorest/workarounds"
)

// loadDefinitions reads the definitions sdk/rtorrent was generated from.
func loadDefinitions(t *testing.T) *definitions.Service {
	t.Helper()

	svc, _ := config.Find(workarounds.Services, workarounds.Service)
	svc, err := svc.In("../..").Resolve()
	if err != nil {
		t.Fatal(err)
	}
	defs, err := definitions.Load(svc.Path(svc.Definitions))
	if err != nil {
		t.Fatal(err)
	}

	return defs
}

// Every command that changes nothing is called against the server, run on the download that is seeding, its first file and its first tracker,
// and each answers with something that lands in its type, or has a case that says why not.
func TestReadSweep(t *testing.T) {
	c := live(t)
	hash := downloads.Seeding.Hash

	sweep.Sweep{
		Definitions: loadDefinitions(t),
		Client:      *c,
		StatusCode:  client.StatusCode,
		Fixtures:    sweep.Fixtures{Always: map[string]string{"target": "", "download": hash, "file": hash + ":f0", "tracker": hash + ":t0", "peer": downloads.Peer}},
		Cases:       sweepCases(t, downloads),
		Notes:       env.Notes(),
		// a read is answered at once; one that is not would otherwise hold the suite for minutes
		Timeout: 20 * time.Second,
	}.Run(t)
}
