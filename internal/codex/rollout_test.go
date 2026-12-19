package codex

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A runtime that reconnected, or one of an older build, reports no context
// until the next turn; the rollout Codex writes has the last reading (T-216).
func TestTheRolloutGivesTheLastContextReading(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "11", "05")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"session_meta","payload":{"id":"01a1"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":1000},"model_context_window":475000}}}`,
		`{"timestamp":"2026-11-05T07:19:27.919Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":171829},"model_context_window":475000},"rate_limits":{"primary":{"used_percent":22.0,"window_minutes":300,"resets_at":1793879154},"secondary":{"used_percent":19.0,"window_minutes":10080,"resets_at":1794408872}}}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":null}}`,
		`{"type":"response_item","payload":{"type":"message","content":"` + strings.Repeat("x", 300000) + `"}}`,
	}
	path := filepath.Join(dir, "rollout-2026-11-05T11-45-43-01a1.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, ok := ReadRollout(home, "01a1")
	if !ok || r.Tokens != 171829 || r.Window != 475000 || r.WrittenAt.IsZero() {
		t.Fatalf("reading = %+v, %v", r, ok)
	}
	if len(r.Limits) != 2 || r.Limits[0].Minutes != 300 || r.Limits[0].UsedPercent != 22 || r.Limits[1].Minutes != 10080 ||
		r.Limits[1].ResetsAt == nil || r.Limits[1].ResetsAt.Unix() != 1794408872 || r.LimitsAt.Format(time.RFC3339) != "2026-11-05T07:19:27Z" {
		t.Fatalf("limits = %+v at %v", r.Limits, r.LimitsAt)
	}
	if _, ok := ReadRollout(home, "other"); ok {
		t.Fatal("a thread with no rollout has a reading")
	}
	if _, ok := ReadRollout(home, "*"); ok {
		t.Fatal("a pattern for a thread id reads some rollout")
	}
}

func TestRolloutReplacementWithUnchangedSizeAndTimestamp(t *testing.T) {
	home, files := replayRollouts(t, 1, true)
	path := files[0]
	first, ok := ReadRollout(home, "thread0")
	if !ok || first.Tokens != 321 {
		t.Fatal("missing first reading")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := path + ".new"
	if err := os.WriteFile(next, bytes.Replace(data, []byte("321"), []byte("987"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(next, first.WrittenAt, first.WrittenAt); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadRollout(home, "thread0"); !ok || got.Tokens != 987 || !got.WrittenAt.Equal(first.WrittenAt) {
		t.Fatalf("stale replacement: %+v, %v", got, ok)
	}
	if err := os.WriteFile(path, []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadRollout(home, "thread0"); ok || got.Tokens != 0 || got.WrittenAt.IsZero() {
		t.Fatalf("truncated: %+v, %v", got, ok)
	}
}

type countedRollout struct {
	*strings.Reader
	bytes int
}

func (r *countedRollout) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.bytes += n
	return n, err
}

func TestRolloutReadsOnlyTheBlocksNeededForTheLastCompleteCount(t *testing.T) {
	const record = `{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":31},"model_context_window":1234}}}`
	const partial = `{"payload":{"type":"token_count"`
	old := strings.Replace(record, "31", "25", 1) + "\n"
	prefix := strings.Repeat("x", rolloutTail) + "\n"
	for _, tc := range []struct {
		name, data string
		tokens     int64
		limit      int
	}{
		{"empty", "", 0, 0},
		{"no newline", record, 31, len(record)},
		{"partial", prefix + old + record + "\n" + partial, 31, rolloutBlock},
		{"split marker", prefix + old + record + "\n" + strings.Repeat("x", rolloutBlock-len(record)+25), 31, 3 * rolloutBlock},
		{"long record", prefix + strings.Replace(record, `"info"`, `"extra":"`+strings.Repeat("y", 3*rolloutBlock)+`","info"`, 1), 31, 7 * rolloutBlock},
		{"invalid latest", prefix + old + strings.Replace(record, "1234", "0", 1) + "\n", 25, rolloutBlock},
		{"outside", record + "\n" + strings.Repeat("x", rolloutTail), 0, rolloutTail},
		{"exactly at limit", prefix + record + "\n" + strings.Repeat("x", rolloutTail-len(record)-1), 31, rolloutTail},
		{"false suffix", prefix + "bad" + record + "\n" + strings.Repeat("x", rolloutBlock-len(record)-1), 0, rolloutTail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &countedRollout{Reader: strings.NewReader(tc.data)}
			got, ok, err := lastTokenCount(r, int64(len(tc.data)))
			if err != nil || ok != (tc.tokens != 0) || got.Tokens != tc.tokens || r.bytes > tc.limit {
				t.Fatalf("tokens=%d ok=%t err=%v read=%d, want %d at most %d bytes", got.Tokens, ok, err, r.bytes, tc.tokens, tc.limit)
			}
			t.Logf("read %d of %d bytes", r.bytes, len(tc.data))
		})
	}
	if _, _, err := lastTokenCount(strings.NewReader(record), int64(len(record)+1)); err == nil {
		t.Fatal("short read accepted")
	}
}

func TestRolloutReadsAreIndependentAcrossThreads(t *testing.T) {
	home, files := replayRollouts(t, 2, true)
	if _, ok := ReadRollout(home, "thread0"); !ok {
		t.Fatal("missing initial reading")
	}
	rolloutCache.Lock()
	first := rolloutCache.readings[files[0]]
	rolloutCache.Unlock()
	// Hold one journal as if its disk read were blocked. A cache miss on
	// another journal must still finish before the first is released.
	first.mu.Lock()
	defer first.mu.Unlock()
	done := make(chan bool, 1)
	go func() { r, ok := ReadRollout(home, "thread1"); done <- ok && r.Tokens == 321 }()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("missing independent reading")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a blocked journal stalled an unrelated read")
	}
}

func TestRolloutReadErrorKeepsTheKnownTimestamp(t *testing.T) {
	path := t.TempDir()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var c rolloutRead
	if got, ok := c.read(path); ok || !got.WrittenAt.Equal(info.ModTime()) || c.info != nil {
		t.Fatalf("read error: %+v ok=%t cached=%t", got, ok, c.info != nil)
	}
}

type changingRollout struct {
	*os.File
	next []byte
}

func (r *changingRollout) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.File.ReadAt(p, offset)
	if r.next != nil {
		if _, writeErr := r.WriteAt(r.next, 0); writeErr != nil {
			return n, writeErr
		}
		r.next = nil
	}
	return n, err
}

func TestRolloutRejectsMixedRevisions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	data := `{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":31},"padding":"` + strings.Repeat("x", rolloutBlock) + `","model_context_window":1234}}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	before, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	next := strings.NewReplacer("31", "42", "1234", "5555").Replace(data) + "\n"
	var c rolloutRead
	got, ok := c.readFile(path, &changingRollout{File: file, next: []byte(next)}, before)
	after, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if ok || !got.WrittenAt.Equal(after.ModTime()) || c.info != nil {
		t.Fatalf("mixed revision: %+v, ok=%t", got, ok)
	}
	if r, ok := c.read(path); !ok || r.Tokens != 42 || r.Window != 5555 {
		t.Fatalf("fresh reading: %+v, ok=%t", r, ok)
	}
}
