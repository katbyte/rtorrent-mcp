// Package main implements rtorrent-mcp, an MCP server and CLI for looking after an rTorrent.
package main

import (
	"os"

	"github.com/gookit/color"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/rtorrent-mcp/cli"
)

func main() {
	if err := cli.Make().Execute(); err != nil {
		clog.Log.Error(color.Sprintf("<red>rtorrent-mcp:</> %v", err))

		os.Exit(1)
	}

	os.Exit(0)
}
