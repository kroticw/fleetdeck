package codex

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func replayRollouts(t testing.TB, n int, valid bool) (string, []string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "2026", "01", "01")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	line := []byte("{\"type\":\"output\",\"text\":\"" + string(bytes.Repeat([]byte("x"), 960)) + "\"}\n")
	record := []byte(`{"payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":321},"model_context_window":8192}}}` + "\n")
	// A truncated tail must not mask the last complete event.
	tail := []byte(`{"payload":{"type":"token_count"`)
	if valid {
		tail = append(record, tail...)
	}
	nbytes := rolloutTail - len(tail)
	body := bytes.Repeat(line, nbytes/len(line))
	body = append(body, bytes.Repeat([]byte(" "), nbytes-len(body))...)
	body = append(body, tail...)
	files := make([]string, n)
	for i := range files {
		files[i] = filepath.Join(dir, fmt.Sprintf("rollout-fixture-thread%d.jsonl", i))
		if err := os.WriteFile(files[i], body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return home, files
}

func TestReplayRollout(t *testing.T) {
	for _, valid := range []bool{false, true} {
		home, files := replayRollouts(t, 1, valid)
		info, err := os.Stat(files[0])
		if err != nil || info.Size() != rolloutTail {
			t.Fatalf("fixture size: %v", err)
		}
		r, ok := ReadRollout(home, "thread0")
		if ok != valid || (valid && (r.Tokens != 321 || r.Window != 8192)) {
			t.Fatalf("fixture read: %+v %v", r, ok)
		}
	}
}

func BenchmarkRolloutTail(b *testing.B) {
	for _, valid := range []bool{true, false} {
		name := "changed"
		if !valid {
			name = "no-count"
		}
		b.Run(name, func(b *testing.B) {
			home, files := replayRollouts(b, 1, valid)
			stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				stamp = stamp.Add(time.Second)
				if err := os.Chtimes(files[0], stamp, stamp); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				r, ok := ReadRollout(home, "thread0")
				if !r.WrittenAt.Equal(stamp) || ok != valid || (ok && r.Tokens != 321) {
					b.Fatal("wrong token count")
				}
			}
		})
	}
	b.Run("cached", func(b *testing.B) {
		home, _ := replayRollouts(b, 1, true)
		if _, ok := ReadRollout(home, "thread0"); !ok {
			b.Fatal("warm up failed")
		}
		b.ReportAllocs()
		for b.Loop() {
			if r, ok := ReadRollout(home, "thread0"); !ok || r.Tokens != 321 {
				b.Fatal("cache miss or wrong result")
			}
		}
	})
	b.Run("ten-changed", func(b *testing.B) {
		home, files := replayRollouts(b, 10, true)
		stamp := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			stamp = stamp.Add(time.Second)
			for _, path := range files {
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					b.Fatal(err)
				}
			}
			b.StartTimer()
			var wg sync.WaitGroup
			for i := range files {
				wg.Go(func() {
					r, ok := ReadRollout(home, fmt.Sprintf("thread%d", i))
					if !ok || r.Tokens != 321 || !r.WrittenAt.Equal(stamp) {
						b.Errorf("stale or invalid read for session %d", i)
					}
				})
			}
			wg.Wait()
		}
		b.ReportMetric(float64(len(files)), "journals/op")
	})
}
