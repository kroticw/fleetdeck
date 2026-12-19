package board

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/userenv"
	"gopkg.in/yaml.v3"
)

// DoneHistory keeps live moves ahead of the commit queue. Git supplies the
// initial order and distinguishes multiple completions between two scans.
type DoneHistory struct {
	mu     sync.Mutex
	boards map[string]*doneBoard
}

type doneBoard struct {
	order map[string]int
	last  int
}

func doneKey(id, path string) string {
	if id != "" {
		return id
	}
	return filepath.Base(path)
}

func (h *DoneHistory) Apply(root string, cards []Card) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.boards == nil {
		h.boards = make(map[string]*doneBoard)
	}
	b := h.boards[root]
	first := b == nil
	if first {
		b = &doneBoard{order: make(map[string]int)}
		h.boards[root] = b
	}
	// Only a successfully parsed stage can establish that a card left done.
	// Editors can remove a file briefly, or expose an incomplete YAML block.
	var incoming []int
	for i, card := range cards {
		cards[i].DoneOrder = 0
		if card.ParseError != "" || card.Stage == "" {
			continue
		}
		key := doneKey(card.ID, card.Path)
		if card.Stage != "done" {
			delete(b.order, key)
		} else if rank, ok := b.order[key]; ok {
			cards[i].DoneOrder = rank
		} else {
			incoming = append(incoming, i)
		}
	}
	if len(incoming) == 0 {
		return
	}
	keyAt := func(i int) string { return doneKey(cards[i].ID, cards[i].Path) }
	var history map[string]int
	if first || len(incoming) > 1 {
		history = doneRanks(root)
	}
	if !first {
		// Missing commits are still in flight. Leave simultaneous unknown
		// moves tied so the board's numeric tie-breaker applies.
		slices.SortStableFunc(incoming, func(i, j int) int {
			return history[keyAt(i)] - history[keyAt(j)]
		})
	}
	previous := -1
	for _, i := range incoming {
		key := keyAt(i)
		rank := history[key]
		if first {
			b.last = max(b.last, rank)
		} else {
			if rank != previous {
				b.last++
			}
			previous = rank
			rank = b.last
		}
		b.order[key] = rank
		cards[i].DoneOrder = rank
	}
}

// Read the committed versions in order, not the text of their diffs. A code
// example in the body or different YAML quoting is not a stage transition.
// With rename detection off, a new path supplies the same permanent card ID.
func doneRanks(root string) map[string]int {
	out, err := run(root, "log", "--first-parent", "--reverse", "--no-renames", "--no-abbrev", "--raw", "--relative", "--format=rev:%H", "-z", "--diff-filter=AM", "--", "cards/")
	if err != nil {
		return nil
	}
	fields := strings.Split(out, "\x00")
	var versions []doneVersion
	rank := 0
	var input strings.Builder
	for i := 0; i+1 < len(fields); {
		// There is no transition order within one commit. Preserve the tie
		// for the numeric fallback instead of using Git's path ordering.
		if strings.HasPrefix(fields[i], "rev:") {
			rank++
			i++
			continue
		}
		meta, path := strings.Fields(fields[i]), fields[i+1]
		i += 2
		if len(meta) != 5 || filepath.Dir(path) != "cards" || filepath.Ext(path) != ".md" || !strings.HasPrefix(meta[1], "100") {
			continue
		}
		input.WriteString(meta[3])
		input.WriteByte('\n')
		versions = append(versions, doneVersion{path, rank})
	}
	if len(versions) == 0 {
		return nil
	}
	// Stream blobs from one process, retaining only the current header.
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch")
	cmd.Dir = root
	cmd.Env = append(userenv.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(input.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	order, err := readDoneRanks(bufio.NewReader(stdout), versions)
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); err != nil || waitErr != nil {
		return nil
	}
	return order
}

type doneVersion struct {
	path string
	rank int
}

func readDoneRanks(r *bufio.Reader, versions []doneVersion) (map[string]int, error) {
	order := make(map[string]int)
	for _, version := range versions {
		path := version.path
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		var oid string
		var size int64
		if _, err := fmt.Sscanf(header, "%s blob %d", &oid, &size); err != nil || size < 0 {
			return nil, fmt.Errorf("invalid Git blob header for %s", path)
		}
		content := &io.LimitedReader{R: r, N: size}
		fm, ok := doneHeader(content)
		if _, err := io.Copy(io.Discard, content); err != nil {
			return nil, err
		}
		if sep, err := r.ReadByte(); err != nil || sep != '\n' {
			return nil, fmt.Errorf("incomplete Git blob for %s", path)
		}
		if !ok {
			continue
		}
		key := doneKey(fm.ID, path)
		if fm.Stage != "done" {
			delete(order, key)
		} else if order[key] == 0 {
			order[key] = version.rank
		}
	}
	return order, nil
}

func doneHeader(content io.Reader) (frontmatter, bool) {
	var fm frontmatter
	lines := bufio.NewScanner(content)
	if !lines.Scan() || lines.Text() != "---" {
		return fm, false
	}
	var header strings.Builder
	for lines.Scan() {
		if lines.Text() == "---" {
			err := yaml.Unmarshal([]byte(header.String()), &fm)
			return fm, err == nil && fm.Stage != ""
		}
		header.WriteString(lines.Text())
		header.WriteByte('\n')
	}
	return fm, false
}
