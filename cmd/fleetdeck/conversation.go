package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/transcript"
)

// Resolve the live daemon binding on every read. Never accept a path or
// transcript UUID from the window, or resume a session just to read it.
func claudeHistory(projects string, list func(context.Context) ([]daemon.Session, error)) func(context.Context, executor.Key) ([]executor.Entry, error) {
	cache := journalCache{read: transcript.ClaudeConversation}
	return func(ctx context.Context, key executor.Key) ([]executor.Entry, error) {
		sessions, err := list(ctx)
		if err == nil {
			for _, s := range sessions {
				if s.Short != string(key) {
					continue
				}
				if s.SessionID == "" {
					return nil, nil
				}
				path, lErr := transcript.Locate(projects, s.SessionID)
				if errors.Is(lErr, transcript.ErrNoTranscript) {
					return nil, nil
				}
				if lErr != nil {
					return nil, lErr
				}
				return cache.history(ctx, path)
			}
		}
		// Stopped or clauderaw-hosted Claude sessions resolve their transcript via the job store.
		if jobStoreDir != "" {
			if rec, rErr := findRecord(jobStoreDir, string(key)); rErr == nil && rec.ResumeID() != "" {
				path := locateTranscript(projects, rec, rec.ResumeID())
				if path == "" {
					return nil, nil
				}
				return cache.history(ctx, path)
			}
		}
		if err != nil {
			return nil, err
		}
		return nil, executor.ErrUnavailable
	}
}

// Match the complete dispatch template, including the quoted card path.
// Only the first user message can be an assignment.
func prepareConversation(rows []executor.Entry) {
	first := true
	seen := make(map[string]bool, len(rows))
	for i := range rows {
		e := &rows[i]
		if e.Role == "assistant" {
			const marker = "<oai-mem-citation>"
			if offset := strings.LastIndex(e.Text, marker); offset >= 0 && strings.HasPrefix(strings.TrimSpace(e.Text[offset+len(marker):]), "<citation_entries>") && (e.Streaming || strings.HasSuffix(strings.TrimSpace(e.Text), "</oai-mem-citation>")) {
				e.Text = strings.TrimRight(e.Text[:offset], " \t\r\n")
			}
		}
		if e.ID == "" || seen[e.ID] {
			e.ID = "row-" + strconv.Itoa(i)
			for seen[e.ID] {
				e.ID += "-"
			}
		}
		seen[e.ID] = true
		if first && e.Role == "user" {
			first = false
			if isAssignment(e.Text) {
				e.Role = "assignment"
			}
		}
	}
}

func isAssignment(text string) bool {
	_, rest, ok := strings.Cut(text, "`")
	if !ok {
		return false
	}
	path, _, ok := strings.Cut(rest, "`")
	if !ok || !strings.HasSuffix(path, ".md") {
		return false
	}
	for _, lang := range []string{"en", "ru"} {
		for _, base := range []string{orchestrator.Task(lang, path), orchestrator.CodexTask(lang, path)} {
			if tail, ok := strings.CutPrefix(text, base); ok && validTeamBrief(tail) {
				return true
			}
		}
	}
	return false
}

// teamPrefix quotes four arguments and escapes embedded single quotes.
// Validate the complete generated command without evaluating any of it.
const quotedArg = "'(?:[^'\\r\\n]|'\\\\'')*'"

var teamCommandPattern = regexp.MustCompile("^" + quotedArg + " team [0-9]{1,5}(?: " + quotedArg + "){3}$")

func validTeamBrief(tail string) bool {
	if tail == "" || tail == codexTeamBrief {
		return true
	}
	parts := strings.Split(workerTeamBrief, "%[1]s")
	body, ok := strings.CutPrefix(tail, parts[0])
	if !ok {
		return false
	}
	command, rest, ok := strings.Cut(body, parts[1])
	return ok && teamCommandPattern.MatchString(command) && rest == command+parts[2]
}

// Bound memory to one live journal. Recheck the daemon binding before every
// lookup and clone the rows before the chat assigns presentation roles.
type journalCache struct {
	mu      sync.Mutex
	info    os.FileInfo
	entries []executor.Entry
	read    func(context.Context, string) ([]executor.Entry, error)
}

func (c *journalCache) history(ctx context.Context, path string) ([]executor.Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if c.info == nil || !os.SameFile(info, c.info) || info.Size() != c.info.Size() || !info.ModTime().Equal(c.info.ModTime()) {
		rows, err := c.read(ctx, path)
		if err != nil {
			return nil, err
		}
		c.info, c.entries = info, rows
	}
	return slices.Clone(c.entries), nil
}

func conversationPage(ctx context.Context, a executor.Adapter, k executor.Key, cursor string) (executor.HistoryPage, error) {
	var page executor.HistoryPage
	var err error
	switch {
	case a.HistoryPage != nil:
		page, err = a.HistoryPage(ctx, k, cursor)
	case cursor == "" && a.History != nil:
		page.Entries, err = a.History(ctx, k)
	default:
		return page, executor.ErrUnsupported
	}
	if err != nil {
		return executor.HistoryPage{}, err
	}
	prepareConversation(page.Entries)
	return page, nil
}
