//go:build acceptance

// Package rtorrent_test runs the client against a real rTorrent, the throwaway one .scripts/testenv.sh starts.
package rtorrent_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/katbyte/rtorrent-mcp/lib/testenv"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrent"
)

// env is the throwaway rTorrent every test here runs against, and downloads the made-up downloads loaded in it.
var (
	env       *testenv.Env
	downloads *testenv.Downloads
)

func TestMain(m *testing.M) {
	var err error
	if env, err = testenv.FromEnv(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := furnish(); err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)
		os.Exit(1)
	}

	code := m.Run()
	if err := env.Save(); err != nil {
		fmt.Fprintln(os.Stderr, "noting what the commands answered:", err)
		code = 1
	}

	os.Exit(code)
}

// furnish loads the made-up downloads before any test looks for them.
func furnish() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	c, err := env.Client()
	if err != nil {
		return err
	}
	downloads, err = env.Furnish(ctx, c)

	return err
}

// live is the generated client over the rTorrent's login.
func live(t *testing.T) *rtorrent.Client {
	t.Helper()

	c, err := env.Client()
	if err != nil {
		t.Fatal(err)
	}

	return c
}
