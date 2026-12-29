package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/transcript"
)

// A Desktop profile can have persisted conversations but no control socket.
// Read metadata and visible dialogue only. Never start a server for this profile.
func LocalThreads(ctx context.Context, home string) ([]codexruntime.ExternalThread, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	names := localNames(root)
	paths, err := fs.Glob(root.FS(), "sessions/*/*/*/rollout-*.jsonl")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	rows := []codexruntime.ExternalThread{}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, f, err := localThread(root, path)
		if err != nil {
			continue
		}
		row.Preview = transcript.CodexPreview(f)
		_ = f.Close()
		if seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		row.Name = names[row.ID]
		rows = append(rows, row)
	}
	return rows, nil
}

func localNames(root *os.Root) map[string]string {
	names := map[string]string{}
	f, err := root.Open("session_index.jsonl")
	if err != nil {
		return names
	}
	defer func() { _ = f.Close() }()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var item struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(scan.Bytes(), &item) == nil && item.Name != "" {
			names[item.ID] = item.Name
		}
	}
	return names
}

func localThread(root *os.Root, path string) (codexruntime.ExternalThread, *os.File, error) {
	var row codexruntime.ExternalThread
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return row, nil, executor.ErrUnavailable
	}
	f, err := root.Open(path)
	if err != nil {
		return row, nil, err
	}
	var meta struct {
		Type    string
		Payload struct{ ID, CWD, Source string }
	}
	err = json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&meta)
	id := meta.Payload.ID
	_, _, invalid := executor.ParseKey("codex:" + id)
	// Subagent sources are objects, not strings.
	if err != nil || invalid != nil || meta.Type != "session_meta" || !strings.HasSuffix(path, "-"+id+".jsonl") {
		_ = f.Close()
		return row, nil, executor.ErrUnavailable
	}
	row.ID, row.CWD, row.Updated = id, meta.Payload.CWD, info.ModTime().Unix()
	row.Status.Type = "unknown"
	return row, f, nil
}

func LocalHistory(ctx context.Context, home, id, cursor string) (codexruntime.History, error) {
	return LocalHistoryWithPartials(ctx, home, id, cursor, nil)
}

func LocalHistoryWithPartials(ctx context.Context, home, id, cursor string, partial func(string) (executor.Entry, bool)) (codexruntime.History, error) {
	var h codexruntime.History
	if _, _, err := executor.ParseKey("codex:" + id); err != nil {
		return h, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return h, err
	}
	defer func() { _ = root.Close() }()
	path, err := filepath.Rel(home, rolloutPath(home, id))
	if err != nil || !filepath.IsLocal(path) {
		return h, executor.ErrUnavailable
	}
	row, f, err := localThread(root, path)
	if err != nil {
		return h, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || row.ID != id {
		return h, executor.ErrUnavailable
	}
	end := info.Size()
	if cursor != "" {
		end, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || end <= 0 || end > info.Size() {
			return h, executor.ErrConflict
		}
	}
	entries, next, err := transcript.CodexPageWithPartials(ctx, f, end, partial)
	h.Entries = entries
	if next > 0 {
		h.Next = strconv.FormatInt(next, 10)
	}
	return h, err
}
