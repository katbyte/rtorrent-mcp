// Package cli implements the rtorrent-mcp command line interface: the commands, and the settings each takes.
package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/go-kt/text"
	"github.com/katbyte/rtorrent-mcp/sdk/rtorrentrpc"
	"github.com/katbyte/rtorrent-mcp/tools"
	"github.com/spf13/cobra"
)

func Make() *cobra.Command {
	root := &cobra.Command{
		Use:   "rtorrent-mcp [command]",
		Short: "rtorrent-mcp is an MCP server and CLI for looking after an rTorrent",
		Long: `An MCP server (and CLI) for looking after an rTorrent from an AI client such as Claude Code.
Complete documentation is available at https://github.com/katbyte/rtorrent-mcp`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Run \"rtorrent-mcp help\" for more information about available rtorrent-mcp commands.")

			return nil
		},
	}

	root.AddCommand(&cobra.Command{
		Use:           "version",
		Short:         "Print the version number of rtorrent-mcp",
		Long:          `Print the version number of rtorrent-mcp`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "rtorrent-mcp "+versionLine())
		},
	})

	f := configureFlags(root)

	root.AddCommand(serveCmd(f))
	root.AddCommand(toolsCmd(f))

	root.AddCommand(&cobra.Command{
		Use:           "info",
		Short:         "Check the connection and the login, and print the rTorrent it reaches",
		Long:          `Connects to the configured rTorrent and prints the version it runs: the way to find out that the address, the certificate and the login are right.`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.connection(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			conn, err := f.Connect()
			if err != nil {
				return err
			}
			// both in one request, as Multicall sends them
			var client, library string
			errs, err := conn.Multicall(cmd.Context(), []rtorrentrpc.Request{{Method: "system.client_version", Params: []any{""}}, {Method: "system.library_version", Params: []any{""}}}, []any{&client, &library})
			if err != nil {
				return hinted(err)
			}
			if err := errors.Join(errs...); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "rTorrent %s (libtorrent %s) at %s\n", client, library, conn.Address)

			return nil
		},
	})

	return root
}

// kindWidth is how wide the kind column is: wide enough for "delete, asks" when a tool asks, and for "delete" when none does.
func kindWidth(asks int) int {
	if asks > 0 {
		return len("delete, asks")
	}

	return len("delete")
}

func toolsCmd(f *FlagData) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tools",
		Short: "List the tools and toolsets, and what the current flags would register",
		Long: `Lists every tool rtorrent-mcp would register with the current flags, grouped by toolset, with its kind (read, write or delete) and what it does.

Needs no rTorrent: it reports what would be registered, not what one accepts.

  rtorrent-mcp tools                                     # the default set (core and audit), reads only
  rtorrent-mcp tools --toolsets all                      # every tool that only reads
  rtorrent-mcp tools --toolsets all --enable-write       # and the ones that change something
  rtorrent-mcp tools --toolsets all --enable-write --ask # those that change asking first
  rtorrent-mcp tools -q                                  # names only`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.load(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()
			quiet, _ := cmd.Flags().GetBool("quiet")

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			list, err := tools.Describe(opts)
			if err != nil {
				return err
			}

			if quiet {
				for _, t := range list {
					_, _ = fmt.Fprintln(out, t.Name)
				}

				return nil
			}

			byset := map[string][]tools.ToolInfo{}
			counts := map[string]int{}
			asks := 0
			for _, t := range list {
				byset[t.Toolset] = append(byset[t.Toolset], t)
				counts[t.Kind]++
				if t.Asks {
					asks++
				}
			}

			for _, set := range tools.ToolsetOrder {
				in := byset[set]
				if len(in) == 0 {
					continue
				}
				_, _ = fmt.Fprintf(out, "\n%s (%d)\n", set, len(in))
				for _, t := range in {
					kind := t.Kind
					if t.Asks {
						kind += ", asks"
					}
					_, _ = fmt.Fprintf(out, "  %-32s %-*s %s\n", t.Name, kindWidth(asks), kind, text.FirstSentence(t.Description))
				}
			}
			_, _ = fmt.Fprintf(out, "\n%d tools: %d read, %d write, %d delete\n", len(list), counts["read"], counts["write"], counts["delete"])
			if asks > 0 {
				_, _ = fmt.Fprintf(out, "%d of them ask the person at the client before each call\n", asks)
			}
			switch {
			case !opts.EnableWrite:
				_, _ = fmt.Fprintln(out, "only tools that read are listed; --enable-write registers the ones that change something, and --enable-delete beside it the ones that delete; --ask beside them asks the person at the client before each call")
			case !opts.EnableDelete:
				_, _ = fmt.Fprintln(out, "delete tools are hidden; --enable-delete registers them")
			default:
			}
			_, _ = fmt.Fprintf(out, "\ntoolsets: all, %s\n", strings.Join(tools.ToolsetNames(), ", "))
			_, _ = fmt.Fprintf(out, "families: %s\n", strings.Join(tools.FamilyNames(), ", "))
			_, _ = fmt.Fprintf(out, "select with --toolsets / RTORRENT_TOOLSETS; core is always included. Default is %s - use --toolsets all for every tool. --allow-tools adds tools to the sets by name, and with no --toolsets registers only the tools it names; --deny-tools takes tools away.\n", strings.Join(DefaultToolsets, ","))

			return nil
		},
	}
	cmd.Flags().BoolP("quiet", "q", false, "print tool names only")

	return cmd
}
