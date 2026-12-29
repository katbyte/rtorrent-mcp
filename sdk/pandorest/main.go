// Command pandorest generates sdk/rtorrent with github.com/katbyte/pandorest from the list of commands under api-defs, which spec writes by
// reading rTorrent's own source, because rTorrent publishes no document of its API.
//
// It is run from the repository root, as the make targets do:
//
//	go run ./sdk/pandorest spec ../rtorrent ../libtorrent   # checkouts of the release -> api-defs/rtorrent-methods-<release>.json
//	go run ./sdk/pandorest import             # the list -> api-defs/rtorrent-<release>/
//	go run ./sdk/pandorest generate           # the definitions -> sdk/rtorrent
//	go run ./sdk/pandorest check              # the definitions match the list, and every command has a method
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/katbyte/pandorest"
	"github.com/katbyte/rtorrent-mcp/sdk/pandorest/workarounds"
)

func main() {
	// the list is read from the rTorrent source, which pandorest has no part in (source.go)
	if len(os.Args) > 1 && os.Args[1] == "spec" {
		if err := spec(os.Args[2:], "api-defs", os.Stdout); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "spec:", err)
			os.Exit(1)
		}

		return
	}

	pandorest.Main(pandorest.Config{Services: workarounds.Services, Workarounds: workarounds.All})
}

// spec reads checkouts of rTorrent and of the libtorrent it is released with, writes the commands rTorrent offers over RPC under dir as the
// list of methods pandorest reads, and says what it found.
func spec(args []string, dir string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("name the checkouts of rTorrent and libtorrent to read: spec ../rtorrent ../libtorrent")
	}

	version, err := release(args[0], "rtorrent")
	if err != nil {
		return err
	}
	// rTorrent and libtorrent are released together, under one number
	lib, err := release(args[1], "libtorrent")
	if err != nil {
		return err
	}
	if lib != version {
		return fmt.Errorf("the checkout of rTorrent is %s and libtorrent's is %s: name the libtorrent released with it", version, lib)
	}
	cmds, err := readSource(args[0], args[1])
	if err != nil {
		return err
	}
	list := listOf(cmds)

	// every command the two lists of exceptions name must be one the list has, or the exception is stale
	for _, names := range []map[string]string{actsLikeARead, readsWithArgument} {
		for name := range names {
			if _, ok := list[name]; !ok {
				return fmt.Errorf("reads.go names %s, which is no command rTorrent offers over RPC: take it out", name)
			}
		}
	}

	safe, reads := 0, 0
	for _, m := range list {
		if m.Safe {
			safe++
		}
		if len(m.Roles) > 0 {
			reads++
		}
	}
	_, _ = fmt.Fprintf(out, "rTorrent %s: %d commands, %d offered over RPC, %d of those change nothing and %d are safe for a caller it does not trust\n", version, len(cmds), len(list), reads, safe)

	file, err := writeList(dir, version, list)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "wrote %s\n", file)

	return nil
}
