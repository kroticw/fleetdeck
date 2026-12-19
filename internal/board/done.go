package board

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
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
	order     map[string]int
	committed map[string]int
	head      string
	last      int
}

// The backfill script inserts the ID and may prefix the old filename in
// the same commit. Migrate its path key without recording a new completion.
func doneKey(order map[string]int, id, path string) string {
	name := filepath.Base(path)
	if id == "" {
		return name
	}
	if _, known := order[id]; !known {
		for _, old := range []string{name, strings.TrimPrefix(name, id+"-")} {
			if rank, ok := order[old]; ok {
				order[id] = rank
				delete(order, old)
				break
			}
		}
	}
	return id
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
		b = &doneBoard{order: make(map[string]int), committed: make(map[string]int)}
		h.boards[root] = b
	}
	// A card may have left and re-entered done without changing the final
	// snapshot. Replay the intervening commits before overlaying live moves.
	b.refresh(root)
	pending := b.last + 1
	var ranked []int
	for i, card := range cards {
		cards[i].DoneOrder = 0
		if card.ParseError != "" || card.Stage == "" {
			continue
		}
		key := doneKey(b.order, card.ID, card.Path)
		if card.Stage != "done" {
			delete(b.order, key)
			continue
		}
		if _, known := b.order[key]; !known {
			// Uncommitted moves seen in the same poll have no known order.
			if first {
				b.order[key] = 0
			} else {
				b.order[key] = pending
				b.last = pending
			}
		}
		cards[i].DoneOrder = b.order[key]
		if cards[i].DoneOrder > 0 {
			ranked = append(ranked, i)
		}
	}
	// Commits refine a tie within one poll, never the order between polls.
	// Keep equal commit ranks tied for the board's numeric fallback.
	earlier := func(i, j int) int {
		if c := cmp.Compare(cards[i].DoneOrder, cards[j].DoneOrder); c != 0 {
			return c
		}
		return cmp.Compare(b.commitRank(cards[i]), b.commitRank(cards[j]))
	}
	slices.SortFunc(ranked, earlier)
	for end := len(ranked); end > 0; {
		start := end - 1
		for start > 0 && earlier(ranked[start-1], ranked[start]) == 0 {
			start--
		}
		for _, i := range ranked[start:end] {
			cards[i].DoneOrder = end
		}
		end = start
	}
}

func (b *doneBoard) commitRank(c Card) int {
	key := c.ID
	if key == "" {
		key = filepath.Base(c.Path)
	}
	if rank := b.committed[key]; rank > 0 {
		return rank
	}
	return b.last + 1
}

// Read the committed versions in order, not the text of their diffs. A code
// example in the body or different YAML quoting is not a stage transition.
// With rename detection off, a new path supplies the same permanent card ID.
func (b *doneBoard) refresh(root string) {
	args := []string{"log", "--first-parent", "--reverse", "--no-renames", "--no-abbrev", "--raw", "--relative", "--format=rev:%H", "-z", "--diff-filter=AM"}
	if b.head != "" {
		args = append(args, b.head+"..HEAD")
	}
	out, err := run(root, append(args, "--", "cards/")...)
	if err != nil {
		return
	}
	fields := strings.Split(out, "\x00")
	var versions []doneVersion
	rank := b.last
	head := b.head
	var input strings.Builder
	for i := 0; i+1 < len(fields); {
		// There is no transition order within one commit. Preserve the tie
		// for the numeric fallback instead of using Git's path ordering.
		if strings.HasPrefix(fields[i], "rev:") {
			head = strings.TrimPrefix(fields[i], "rev:")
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
		b.head = head
		return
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
		return
	}
	order, err := readDoneRanks(bufio.NewReader(stdout), versions, maps.Clone(b.committed))
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); err != nil || waitErr != nil {
		return
	}
	// A poll can see several uncommitted moves before the queue flushes.
	// Resolve only their actual transitions, leaving other live ranks intact.
	for key := range b.committed {
		if _, ok := order[key]; !ok {
			delete(b.order, key)
		}
	}
	for key, current := range order {
		// The first commit of a move already seen live is an acknowledgement.
		// A changed nonzero rank means Git saw a reopening between scans.
		if b.order[key] == 0 || (b.committed[key] != 0 && b.committed[key] != current) {
			b.order[key] = current
		}
	}
	b.committed, b.head, b.last = order, head, rank
}

type doneVersion struct {
	path string
	rank int
}

func readDoneRanks(r *bufio.Reader, versions []doneVersion, order map[string]int) (map[string]int, error) {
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
		key := doneKey(order, fm.ID, path)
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
