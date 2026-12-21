package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/transcript"
)

// Rollout is what a thread's rollout file says about it: the context of its
// last model response, the account limits Codex saw with it and when, and
// when Codex last wrote to the file.
type Rollout struct {
	Tokens, Window int64
	Limits         []executor.Limit
	LimitsAt       time.Time
	WrittenAt      time.Time
}

// rolloutTail bounds how much of a rollout is read: its token counts are
// written after every response, so the last one is near the end.
const rolloutTail = 4 << 20

var rolloutCache = struct {
	sync.Mutex
	paths    map[string]string
	readings map[string]*rolloutRead
}{paths: map[string]string{}, readings: map[string]*rolloutRead{}}

type rolloutRead struct {
	mu   sync.Mutex
	info os.FileInfo
	r    Rollout
	ok   bool
}

// ReadRollout reads the rollout Codex keeps for threadID under home
// (CODEX_HOME). Its format is Codex's own and not an API: the app-server
// reports context only as turns run, and this is the reading for a runtime
// that has not seen one yet. ok is false when there is no reading.
func ReadRollout(home, threadID string) (Rollout, bool) {
	if home == "" || threadID == "" || strings.ContainsAny(threadID, `*?[]\/`) {
		return Rollout{}, false
	}
	path := rolloutPath(home, threadID)
	if path == "" {
		return Rollout{}, false
	}
	rolloutCache.Lock()
	entry := rolloutCache.readings[path]
	if entry == nil {
		entry = &rolloutRead{}
		rolloutCache.readings[path] = entry
	}
	rolloutCache.Unlock()
	return entry.read(path)
}

func (c *rolloutRead) read(path string) (Rollout, bool) {
	// Serialize reads of one journal only. Stat after taking the lock so an
	// earlier caller cannot publish an old revision over a newer reading.
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return Rollout{}, false
	}
	if sameRollout(c.info, info) {
		return c.r, c.ok
	}
	f, err := os.Open(path)
	if err != nil {
		return Rollout{WrittenAt: info.ModTime()}, false
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return Rollout{WrittenAt: info.ModTime()}, false
	}
	return c.readFile(path, f, opened)
}

func (c *rolloutRead) readFile(path string, f io.ReaderAt, opened os.FileInfo) (Rollout, bool) {
	r, ok, readErr := lastTokenCount(f, opened.Size())
	// A writer may have replaced the journal or changed it between blocks.
	// Never return a count assembled from two revisions, even uncached.
	current, err := os.Stat(path)
	if err != nil {
		return Rollout{WrittenAt: opened.ModTime()}, false
	}
	if readErr != nil || !sameRollout(opened, current) {
		return Rollout{WrittenAt: current.ModTime()}, false
	}
	r.WrittenAt = opened.ModTime()
	c.info, c.r, c.ok = opened, r, ok
	return r, ok
}

func sameRollout(a, b os.FileInfo) bool {
	return a != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// rolloutPath finds a thread's rollout once; Codex files it under the day
// the thread started, which nothing else here knows.
func rolloutPath(home, threadID string) string {
	rolloutCache.Lock()
	path, hit := rolloutCache.paths[home+"\x00"+threadID]
	rolloutCache.Unlock()
	if hit {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	matches, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+threadID+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	rolloutCache.Lock()
	rolloutCache.paths[home+"\x00"+threadID] = matches[len(matches)-1]
	rolloutCache.Unlock()
	return matches[len(matches)-1]
}

const rolloutBlock = 64 << 10

// Read disjoint blocks, newest first. Only the unfinished line at the
// beginning of a block needs to be joined to the next one. Doubling keeps
// the total copying linear even for a single multi-megabyte line.
func lastTokenCount(f io.ReaderAt, size int64) (Rollout, bool, error) {
	start := max(size-rolloutTail, 0)
	var suffix []byte
	for block := int64(rolloutBlock); size > start; block *= 2 {
		n := min(size-start, block)
		size -= n
		data := make([]byte, int(n)+len(suffix))
		read, err := f.ReadAt(data[:n], size)
		if err != nil && !errors.Is(err, io.EOF) {
			return Rollout{}, false, err
		}
		if int64(read) != n {
			return Rollout{}, false, io.ErrUnexpectedEOF
		}
		copy(data[n:], suffix)
		for {
			i := bytes.LastIndexByte(data, '\n')
			if i < 0 && size > start {
				break
			}
			if r, ok := tokenCount(data[i+1:]); ok {
				return r, true, nil
			}
			if i < 0 {
				return Rollout{}, false, nil
			}
			data = data[:i]
		}
		suffix = data
	}
	return Rollout{}, false, nil
}

func tokenCount(line []byte) (Rollout, bool) {
	if !bytes.Contains(line, []byte(`"token_count"`)) {
		return Rollout{}, false
	}
	var event struct {
		Timestamp time.Time `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
			Info *struct {
				Last struct {
					Total int64 `json:"total_tokens"`
				} `json:"last_token_usage"`
				Window int64 `json:"model_context_window"`
			} `json:"info"`
			RateLimits *struct {
				Primary, Secondary *rolloutLimit
			} `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &event) != nil || event.Payload.Type != "token_count" || event.Payload.Info == nil || event.Payload.Info.Window <= 0 {
		return Rollout{}, false
	}
	r := Rollout{Tokens: event.Payload.Info.Last.Total, Window: event.Payload.Info.Window}
	if l := event.Payload.RateLimits; l != nil {
		for _, w := range []*rolloutLimit{l.Primary, l.Secondary} {
			if w != nil && w.Minutes > 0 {
				r.Limits = append(r.Limits, w.limit())
			}
		}
		r.LimitsAt = event.Timestamp
	}
	return r, true
}

type rolloutLimit struct {
	UsedPercent float64 `json:"used_percent"`
	Minutes     int64   `json:"window_minutes"`
	ResetsAt    int64   `json:"resets_at"`
}

func (l rolloutLimit) limit() executor.Limit {
	out := executor.Limit{Name: windowName(l.Minutes), Minutes: l.Minutes, UsedPercent: l.UsedPercent}
	if l.ResetsAt > 0 {
		at := time.Unix(l.ResetsAt, 0)
		out.ResetsAt = &at
	}
	return out
}

// RecoveryDialogue reads only the known thread's local rollout, never resuming it.
func RecoveryDialogue(home, threadID string) []string {
	if _, _, err := executor.ParseKey("codex:" + threadID); err != nil || home == "" {
		return nil
	}
	path := rolloutPath(home, threadID)
	if path == "" {
		return nil
	}
	lines, _ := transcript.RecentDialogue(path, 8, 1400)
	return lines
}
