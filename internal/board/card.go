// Package board reads and writes the fleet board: markdown cards with YAML
// frontmatter. The panel owns three fields — stage, progress and session.
// Everything else belongs to the agents.
//
// session is the panel's only because of the order a card is handed to an
// agent in: the session is started without a prompt, its short id is written
// here, and the task is sent after that. An agent told to work a card before
// the id is on it writes its own copy of the field and the two diverge.
package board

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
	"gopkg.in/yaml.v3"
)

var (
	// ErrNoCardsDir means the board directory has no cards subdirectory: the
	// board.path names the wrong directory. A board whose cards subdirectory is
	// empty is not an error at all (see Scan).
	ErrNoCardsDir = errors.New("board directory has no cards subdirectory")
	// ErrUnknownField means a write targeted a field the panel does not own.
	ErrUnknownField = errors.New("field is not writable")
	// ErrNoSuchField means the card's frontmatter carries no line for the field
	// being written. The request was well formed; the card cannot take it.
	ErrNoSuchField = errors.New("has no line for the field")
	// ErrStale means the card no longer holds the value the write was made
	// against. Nothing was written, and the caller is looking at a card that
	// has moved on.
	ErrStale = errors.New("the card has moved on since this write was made")
	// ErrNothingToCommit means Commit found nothing staged for the given file.
	ErrNothingToCommit = errors.New("nothing to commit")
	// ErrWrittenNotCommitted is what a card write wraps when the field reached
	// the card file and only the commit after it did not happen. The edit is
	// applied; only the git history is missing it. It lives here rather than
	// with the server because the dispatcher reads it too, and the server
	// imports the dispatcher.
	ErrWrittenNotCommitted = errors.New("field written but not committed")

	frontmatterRe = regexp.MustCompile(`(?s)\A---\r?\n(.*?)\r?\n---\r?\n`)
	linkRe        = regexp.MustCompile(`\[\[([^\[\]\r\n]+?)\]\]`)
	titleRe       = regexp.MustCompile(`(?m)^#\s+(.+)$`)
	fenceRe       = regexp.MustCompile("^(`{3,}|~{3,})")
	// A code span as web/js/markdown.js reads one, kept to a single line: a
	// stray backtick must not pair with one paragraphs away and hide a real
	// link between them.
	codeSpanRe = regexp.MustCompile("`[^`\n]+`")
)

type Card struct {
	// DoneOrder is a snapshot-only rank, higher for more recent transitions.
	// Zero means no transition was observed or found in the board's history.
	DoneOrder int    `json:"doneOrder,omitempty"`
	Path      string `json:"path"`
	// ID is the card's permanent identifier, "T-NNN" as the board's
	// new_card.py writes it: the one thing about a card that a person can
	// read off the screen, say out loud, and hand to card_path.py to get
	// back to the same file. It is empty for a card written around that
	// script, which is a card with no number rather than a broken one —
	// see ParseCard.
	ID       string `json:"id"`
	Zone     string `json:"zone"`
	Stage    string `json:"stage"`
	Progress int    `json:"progress"`
	Session  string `json:"session"`
	Executor string `json:"executor"`
	Repo     string `json:"repo"`
	// Worktree is the working tree the agent keeping the card said it works
	// in. The review's diff is read there; the agent writes it, the panel
	// never does.
	Worktree   string   `json:"worktree"`
	DependsOn  []string `json:"dependsOn,omitempty"`
	BlockedBy  []string `json:"blockedBy,omitempty"`
	Created    string   `json:"created"`
	Title      string   `json:"title"`
	Body       string   `json:"body"`
	Links      []string `json:"links"`
	ParseError string   `json:"parseError,omitempty"`
}

type frontmatter struct {
	ID        string       `yaml:"id"`
	Zone      string       `yaml:"zone"`
	Stage     string       `yaml:"stage"`
	Progress  int          `yaml:"progress"`
	Session   string       `yaml:"session"`
	Executor  string       `yaml:"executor"`
	Repo      string       `yaml:"repo"`
	Worktree  string       `yaml:"worktree"`
	DependsOn dependsField `yaml:"depends_on"`
	Created   string       `yaml:"created"`
}

// ParseCard reads one card. A malformed card comes back with ParseError set:
// one bad card must not blind the board to the others.
func ParseCard(path string) (Card, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Card{}, fmt.Errorf("read card: %w", err)
	}
	c := Card{Path: path}
	m := frontmatterRe.FindSubmatch(raw)
	if m == nil {
		c.ParseError = "no frontmatter block"
		return c, nil
	}
	var fm frontmatter
	if err := yaml.Unmarshal(m[1], &fm); err != nil {
		c.ParseError = "frontmatter: " + err.Error()
		return c, nil
	}
	c.ID, c.Zone, c.Stage, c.Progress = fm.ID, fm.Zone, fm.Stage, fm.Progress
	c.Session, c.Repo, c.Created = fm.Session, fm.Repo, fm.Created
	c.Worktree = fm.Worktree
	c.DependsOn = []string(fm.DependsOn)
	for _, dep := range c.DependsOn {
		if dep == c.ID && c.ID != "" {
			c.ParseError = "depends_on cannot reference the card itself"
			return c, nil
		}
	}
	provider, err := executor.ParseID(fm.Executor)
	if err != nil {
		c.ParseError = "executor: " + err.Error()
		return c, nil
	}
	c.Executor = string(provider)
	if fm.Session != "" {
		owner, _, err := executor.ParseKey(fm.Session)
		if err != nil || owner != provider {
			c.ParseError = "session does not match executor"
			return c, nil
		}
	}
	c.Body = string(raw[len(m[0]):])

	// Title and links are pulled from the body with fenced code regions
	// blanked out first, so a fenced snippet's "# comment" or "[[link]]"
	// never leaks into the card's kanban title or link list. Card.Body
	// itself stays the untouched original.
	stripped := stripFencedCode(c.Body)
	if t := titleRe.FindStringSubmatch(stripped); t != nil {
		c.Title = strings.TrimSpace(t[1])
	}
	// Links also skip code spans: "`[[имя]]`" is a card explaining the
	// syntax, and the panel renders it as code. Each link is listed once,
	// where it first appears: a card that names its report three times has
	// one report.
	seen := make(map[string]bool)
	for _, l := range linkRe.FindAllStringSubmatch(codeSpanRe.ReplaceAllString(stripped, " "), -1) {
		name := trimLinkTarget(l[1])
		if seen[name] {
			continue
		}
		seen[name] = true
		c.Links = append(c.Links, name)
	}
	return c, nil
}

// stripFencedCode returns body with every fenced code region replaced by
// nothing, so title and link extraction never look inside a fence. A fence
// opens on a line whose trimmed form starts with three or more ` or ~, and
// closes only on a line made of the same character, at least as many of them
// and nothing else — so a ``` shown inside a ```` fence, or inside a ~~~ one,
// is part of the code. An unterminated fence drops everything from its
// opening marker to the end of the body.
func stripFencedCode(body string) string {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	fence := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fence == "" {
			if open := fenceRe.FindString(trimmed); open != "" {
				fence = open
				continue
			}
			out = append(out, line)
			continue
		}
		if len(trimmed) >= len(fence) && strings.Trim(trimmed, fence[:1]) == "" {
			fence = ""
		}
	}
	return strings.Join(out, "\n")
}

// trimLinkTarget turns a raw [[...]] capture into the note name: everything
// up to the first "#" (heading) or "|" (alias) is dropped, so
// "[[note#heading]]" and "[[note|alias]]" both yield "note".
func trimLinkTarget(raw string) string {
	if i := strings.IndexAny(raw, "#|"); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(raw)
}
