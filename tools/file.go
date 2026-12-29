package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// filePriorities are rTorrent's priorities of a file by number: off is not fetched.
var filePriorities = []string{"off", "normal", "high"}

// file is one of a download's files, as the tools answer one.
type file struct {
	Index       int    `json:"index"        jsonschema:"its place in the download, from 0, which file_edit takes"`
	Path        string `json:"path"         jsonschema:"where it is within the download"`
	SizeBytes   int64  `json:"size_bytes"   jsonschema:"its size"`
	PercentDone int    `json:"percent_done" jsonschema:"how much of it is here, in hundredths, rounded down"`
	Priority    string `json:"priority"     jsonschema:"off for a file not fetched, normal or high"`
}

// files is every file of a download, in the order the torrent lists them.
func (r *registry) files(ctx context.Context, hash string) ([]file, error) {
	got, err := r.rt.FMulticall(ctx, hash, []any{"", "f.path=", "f.size_bytes=", "f.completed_chunks=", "f.size_chunks=", "f.priority="})
	if err != nil {
		if isNotFound(err) {
			return nil, noSuch(hash)
		}

		return nil, err
	}

	all := make([]file, 0, len(got.Answer))
	for i, row := range got.Answer {
		if len(row) < 5 {
			continue
		}
		all = append(all, file{Index: i, Path: text(row[0]), SizeBytes: number(row[1]), PercentDone: percent(number(row[2]), number(row[3])), Priority: filePriorities[min(max(number(row[4]), 0), 2)]})
	}

	return all, nil
}

func registerFileTools(r *registry) {
	type fileListIn struct {
		Hash string `json:"hash"           jsonschema:"the download's info hash, as download_list gives it"`
		Path string `json:"path,omitempty" jsonschema:"only the files whose path holds this, in any case"`
		mcpregistry.PageIn
	}
	type fileListOut struct {
		Files []file `json:"files" jsonschema:"its files, in the order the torrent lists them"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "file_list",
		Description: "List a download's files: each one's place, path within it, size, how much of it is here, and whether it is fetched. Part of a path narrows the list.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in fileListIn) (*mcp.CallToolResult, fileListOut, error) {
		out := fileListOut{}
		hash := strings.ToUpper(strings.TrimSpace(in.Hash))
		all, err := r.files(ctx, hash)
		if err != nil {
			return nil, out, err
		}

		all = slices.DeleteFunc(all, func(f file) bool {
			return in.Path != "" && !strings.Contains(strings.ToLower(f.Path), strings.ToLower(in.Path))
		})
		out.Files, out.PageOut = mcpregistry.Page(all, in.PageIn)

		return nil, out, nil
	})

	type fileEditIn struct {
		Hash     string `json:"hash"              jsonschema:"the download's info hash, as download_list gives it"`
		Files    []int  `json:"files,omitempty"   jsonschema:"the files to change, by their place as file_list gives it"`
		Path     string `json:"path,omitempty"    jsonschema:"or every file whose path holds this, in any case"`
		Priority string `json:"priority"          jsonschema:"off to stop fetching them, normal, or high to fetch them first"`
		DryRun   bool   `json:"dry_run,omitempty" jsonschema:"say what would change, and change nothing"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "file_edit",
		Description: "Choose which of a download's files are fetched, and which first: off stops fetching a file, high fetches it before the rest. The files are named by place, from file_list, or by part of a path. What is already here is kept. dry_run says what would change.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in fileEditIn) (*mcp.CallToolResult, changed, error) {
		out := changed{Changes: []string{}, DryRun: in.DryRun}
		level := slices.Index(filePriorities, in.Priority)
		if level < 0 {
			return nil, out, fmt.Errorf("%q is no file priority: it is off, normal or high", in.Priority)
		}
		if len(in.Files) == 0 && in.Path == "" {
			return nil, out, errors.New("no file was named: files takes their places, as file_list gives them, or path part of their path")
		}
		hash := strings.ToUpper(strings.TrimSpace(in.Hash))
		all, err := r.files(ctx, hash)
		if err != nil {
			return nil, out, err
		}

		// each file once, whether it is named by place, by path or both
		var chosen []file
		choose := func(f file) {
			if !slices.ContainsFunc(chosen, func(c file) bool { return c.Index == f.Index }) {
				chosen = append(chosen, f)
			}
		}
		for _, i := range in.Files {
			if i < 0 || i >= len(all) {
				return nil, out, fmt.Errorf("the download has no file %d: it has %d, from 0", i, len(all))
			}
			choose(all[i])
		}
		if in.Path != "" {
			for _, f := range all {
				if strings.Contains(strings.ToLower(f.Path), strings.ToLower(in.Path)) {
					choose(f)
				}
			}
			if len(chosen) == 0 {
				return nil, out, fmt.Errorf("no file of the download has %q in its path", in.Path)
			}
		}

		var changing []file
		for _, f := range chosen {
			if f.Priority != in.Priority {
				changing = append(changing, f)
				out.did("would set %s to %s", "set %s to %s", f.Path, in.Priority)
			}
		}
		if len(changing) == 0 || in.DryRun {
			return nil, out, nil
		}

		for _, f := range changing {
			if err := r.conn.Call(ctx, "f.priority.set", []any{hash + ":f" + strconv.Itoa(f.Index), level}, nil); err != nil {
				return nil, changed{}, fmt.Errorf("%s was not set to %s: %w", f.Path, in.Priority, err)
			}
		}
		// rTorrent takes a file's new priority only once the download's are worked out again
		if err := r.conn.Call(ctx, "d.update_priorities", []any{hash}, nil); err != nil {
			return nil, changed{}, fmt.Errorf("the files' priorities were set, and rTorrent did not take them up: %w", err)
		}

		return nil, out, nil
	})
}
