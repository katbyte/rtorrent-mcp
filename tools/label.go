package tools

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerLabelTools(r *registry) {
	type label struct {
		Label       string         `json:"label"          jsonschema:"the label as it is written; empty for the downloads with none"`
		Downloads   int            `json:"downloads"      jsonschema:"how many downloads have it"`
		ByState     map[string]int `json:"by_state"       jsonschema:"how many of those are in each state"`
		SizeBytes   int64          `json:"size_bytes"     jsonschema:"the size of all of them together"`
		UpTotal     int64          `json:"uploaded_bytes" jsonschema:"bytes they have sent to peers since rTorrent loaded them"`
		PercentDone int            `json:"percent_done"   jsonschema:"how much of them is here, in hundredths, rounded down"`
	}
	type labelListOut struct {
		Labels []label `json:"labels" jsonschema:"every label in use, by name, with the downloads that have none last"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "label_list",
		Description: "List the labels the downloads have, as ruTorrent and most other tools keep them: how many downloads have each, in which states, their size and how much is here. download_list with label lists one's downloads; download_edit sets one.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, labelListOut, error) {
		out := labelListOut{}
		all, err := r.listed(ctx, "main")
		if err != nil {
			return nil, out, err
		}

		byName := map[string]label{}
		done := map[string]int64{}
		for _, d := range all {
			l, seen := byName[d.Label]
			if !seen {
				l = label{Label: d.Label, ByState: map[string]int{}}
			}
			l.Downloads++
			l.ByState[d.State]++
			l.SizeBytes += d.SizeBytes
			l.UpTotal += d.UpTotal
			byName[d.Label] = l
			done[d.Label] += d.DoneBytes
		}
		for name, l := range byName {
			l.PercentDone = percent(done[name], l.SizeBytes)
			out.Labels = append(out.Labels, l)
		}
		slices.SortFunc(out.Labels, func(a, b label) int {
			if (a.Label == "") != (b.Label == "") {
				return cmp.Compare(b.Label, a.Label)
			}

			return cmp.Or(strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)), strings.Compare(a.Label, b.Label))
		})

		return nil, out, nil
	})
}
