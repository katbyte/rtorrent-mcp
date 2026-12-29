package tools

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"path"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// filterKinds are what rTorrent's IP filter marks a range as: peers in an unwanted one are not taken, and those in a preferred one are sent to first.
var filterKinds = []string{"unwanted", "preferred"}

// filtered is one range of addresses in rTorrent's IP filter.
type filtered struct {
	From string `json:"from" jsonschema:"the first address of the range"`
	To   string `json:"to"   jsonschema:"the last address of the range"`
	Kind string `json:"kind" jsonschema:"unwanted: peers there are not taken; preferred: peers there are sent to first"`
}

// filterOf is every range in rTorrent's IP filter, as it lists them: lowest first.
func (r *registry) filterOf(ctx context.Context) ([]filtered, error) {
	var lines []string
	if err := r.conn.Call(ctx, "ipv4_filter.dump", []any{""}, &lines); err != nil {
		return nil, err
	}

	out := make([]filtered, 0, len(lines))
	for _, l := range lines {
		span, kind, _ := strings.Cut(l, " ")
		from, to, _ := strings.Cut(span, "-")
		out = append(out, filtered{From: from, To: to, Kind: kind})
	}

	return out, nil
}

// within says whether an address is in a range of the filter.
func (f filtered) within(a netip.Addr) bool {
	from, errFrom := netip.ParseAddr(f.From)
	to, errTo := netip.ParseAddr(f.To)

	return errFrom == nil && errTo == nil && from.Compare(a) <= 0 && a.Compare(to) <= 0
}

// filterAddress refuses what rTorrent would not read as IPv4 addresses: one, a range of two joined by -, or one and a prefix length.
func filterAddress(given string) error {
	given = strings.TrimSpace(given)
	var ok bool
	switch from, to, isRange := strings.Cut(given, "-"); {
	case isRange:
		a, errA := netip.ParseAddr(strings.TrimSpace(from))
		b, errB := netip.ParseAddr(strings.TrimSpace(to))
		ok = errA == nil && errB == nil && a.Is4() && b.Is4() && a.Compare(b) <= 0
	case strings.Contains(given, "/"):
		p, err := netip.ParsePrefix(given)
		ok = err == nil && p.Addr().Is4()
	default:
		a, err := netip.ParseAddr(given)
		ok = err == nil && a.Is4()
	}
	if !ok {
		return fmt.Errorf("%q is not an address rTorrent filters: give an IPv4 address, a range such as 10.0.0.1-10.0.0.9, or one such as 10.0.0.0/8", given)
	}

	return nil
}

func registerIPFilterTools(r *registry) {
	type ipfilterListIn struct {
		Address string `json:"address,omitempty" jsonschema:"only the ranges an IPv4 address is in, to see whether rTorrent takes peers from it"`
		mcpregistry.PageIn
	}
	type ipfilterListOut struct {
		Ranges []filtered `json:"ranges" jsonschema:"the ranges, lowest first"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "ipfilter_list",
		Description: "List rTorrent's IP filter: the ranges of addresses whose peers it does not take, and those it sends to first. address lists only the ranges one is in. ipfilter_add adds to it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ipfilterListIn) (*mcp.CallToolResult, ipfilterListOut, error) {
		out := ipfilterListOut{}
		all, err := r.filterOf(ctx)
		if err != nil {
			return nil, out, err
		}
		if in.Address != "" {
			a, err := netip.ParseAddr(strings.TrimSpace(in.Address))
			if err != nil || !a.Is4() {
				return nil, out, fmt.Errorf("%q is not an IPv4 address, which is all rTorrent filters", in.Address)
			}
			var in4 []filtered
			for _, f := range all {
				if f.within(a) {
					in4 = append(in4, f)
				}
			}
			all = in4
		}
		out.Ranges, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type ipfilterAddIn struct {
		Address string `json:"address,omitempty" jsonschema:"an IPv4 address, a range such as 10.0.0.1-10.0.0.9, or one such as 10.0.0.0/8"`
		File    string `json:"file,omitempty"    jsonschema:"a blocklist file on rTorrent's machine instead: a range a line, as address or name:range, # for a comment"`
		Kind    string `json:"kind,omitempty"    jsonschema:"unwanted: peers there are not taken; preferred: peers there are sent to first. unwanted unless given"`
		DryRun  bool   `json:"dry_run,omitempty" jsonschema:"say what would be added, and add nothing"`
	}
	type ipfilterAddOut struct {
		changed
		Ranges int `json:"ranges,omitempty" jsonschema:"how many ranges the filter holds after"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "ipfilter_add",
		Description: "Add to rTorrent's IP filter: an address or range, or a blocklist file of them on its machine, whose peers it does not take, or sends to first. Nothing can be taken off until rTorrent restarts. dry_run says what would be added.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ipfilterAddIn) (*mcp.CallToolResult, ipfilterAddOut, error) {
		out := ipfilterAddOut{Changes: []string{}, DryRun: in.DryRun}
		kind := in.Kind
		if kind == "" {
			kind = filterKinds[0]
		}
		if !slices.Contains(filterKinds, kind) {
			return nil, out, fmt.Errorf("%q is no kind of range: unwanted or preferred", in.Kind)
		}

		command, what := "ipv4_filter.add_address", strings.TrimSpace(in.Address)
		switch {
		case (in.Address == "") == (in.File == ""):
			return nil, out, errors.New("give address or file: the range to add, or a blocklist file of them on rTorrent's machine")
		case in.File != "":
			if !path.IsAbs(in.File) {
				return nil, out, fmt.Errorf("file %q is not a file on rTorrent's machine: give its whole path, from /", in.File)
			}
			command, what = "ipv4_filter.load", in.File
			out.did("would add every range in %s as %s", "added every range in %s as %s", in.File, kind)
		default:
			if err := filterAddress(in.Address); err != nil {
				return nil, out, err
			}
			out.did("would add %s as %s", "added %s as %s", what, kind)
		}
		if in.DryRun {
			return nil, out, nil
		}

		if err := r.conn.Call(ctx, command, []any{"", what, kind}, nil); err != nil {
			return nil, ipfilterAddOut{}, fmt.Errorf("nothing was added: %w", err)
		}
		all, err := r.filterOf(ctx)
		if err != nil {
			return nil, ipfilterAddOut{}, fmt.Errorf("it was added, and the filter could not be read back: %w", err)
		}
		out.Ranges = len(all)

		return nil, out, nil
	})
}
