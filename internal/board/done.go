package board

import (
	"bufio"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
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
	// A move observed after a working-tree reopen while Git still
	// shows the previous closure. Rank comparisons alone cannot tell
	// this apart from a late acknowledgement after a history rewrite.
	reclosed map[string]bool
	head     string
	last     int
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
			delete(b.reclosed, key)
			continue
		}
		if _, known := b.order[key]; !known {
			// Uncommitted moves seen in the same poll have no known order.
			if first {
				b.order[key] = 0
			} else {
				if b.committed[key] != 0 {
					b.markReclosed(key)
				}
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

func (b *doneBoard) markReclosed(key string) {
	if b.reclosed == nil {
		b.reclosed = make(map[string]bool)
	}
	b.reclosed[key] = true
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

// A loose ref is only a fast equality check against a commit Git has
// already resolved and read successfully. Let Git handle other layouts.
func unchangedHead(root, expected string) bool {
	for _, key := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_REPLACE_REF_BASE", "GIT_NAMESPACE"} {
		if _, set := os.LookupEnv(key); set {
			return false
		}
	}
	dir := filepath.Join(root, ".git")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	repo, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = repo.Close() }()
	for _, special := range []string{"commondir", "reftable", "refs/replace", "info/grafts"} {
		if _, err := repo.Lstat(special); !os.IsNotExist(err) {
			return false
		}
	}
	head := readLooseRef(repo, "HEAD")
	if strings.HasPrefix(head, "ref: refs/heads/") {
		ref := strings.TrimPrefix(head, "ref: ")
		if !filepath.IsLocal(ref) || filepath.Clean(ref) != ref {
			return false
		}
		head = readLooseRef(repo, ref)
	}
	return head != "" && head == expected
}

func readLooseRef(repo *os.Root, name string) string {
	info, err := repo.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return ""
	}
	data, err := repo.ReadFile(name)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(data), "\n")
}

func (b *doneBoard) refresh(root string) {
	if b.head == "" {
		// The initial log already identifies the last card commit.
		b.replay(root, "")
		return
	}
	if unchangedHead(root, b.head) {
		return
	}
	// Pin the revision passed to log. A commit made during the read must
	// still be visible to the following poll, even for a docs-only change.
	raw, err := run(root, "rev-list", "--first-parent", "--max-count=2", "HEAD")
	revisions := strings.Fields(raw)
	if err != nil || len(revisions) == 0 {
		return
	}
	tip := revisions[0]
	if tip == b.head || (len(tip) != 40 && len(tip) != 64) {
		return
	}
	if _, err := hex.DecodeString(tip); err != nil {
		return
	}
	if len(revisions) < 2 || revisions[1] != b.head {
		continues, err := firstParentRange(root, b.head, tip)
		if err != nil {
			return
		}
		if !continues {
			// A rewind can have no changes in old..new. Replace the old
			// order only when a full replay of the new history succeeds.
			fresh := doneBoard{order: make(map[string]int), committed: make(map[string]int)}
			fresh.replay(root, tip)
			if fresh.head == tip {
				compatible := keepsDoneGroups(b.committed, fresh.committed)
				if compatible && len(b.committed) == len(fresh.committed) {
					// Only the cursor changed. Keep the timeline on which
					// live moves and their later acknowledgements were seen.
					b.head = tip
					return
				}
				fresh.restoreLocalOrder(b, compatible)
				*b = fresh
			}
			return
		}
	}
	b.replay(root, tip)
}

// Replaying Git alone removes gaps left by local moves. Compare the
// ordering and ties of existing completions, allowing new cards in next.
func keepsDoneGroups(old, next map[string]int) bool {
	if len(old) > len(next) {
		return false
	}
	keys := slices.SortedFunc(maps.Keys(old), func(a, b string) int {
		return cmp.Compare(old[a], old[b])
	})
	for i, key := range keys {
		if _, ok := next[key]; !ok {
			return false
		}
		if i > 0 {
			prev := keys[i-1]
			if cmp.Compare(old[prev], old[key]) != cmp.Compare(next[prev], next[key]) {
				return false
			}
		}
	}
	return true
}

// The two histories have different rank scales. Insert local completions
// after the last committed group already seen at the time of their poll.
// Never promote an undated card, or split a tie in the rebuilt Git order.
func (b *doneBoard) restoreLocalOrder(old *doneBoard, keepAcknowledged bool) {
	keys := slices.SortedFunc(maps.Keys(old.order), func(a, c string) int {
		if d := cmp.Compare(old.order[a], old.order[c]); d != 0 {
			return d
		}
		// Keep the same tie breaker as Apply: confirmed moves in
		// Git order, then any that are still waiting for a commit.
		left, right := b.committed[a], b.committed[c]
		if left == 0 {
			left = b.last + 1
		}
		if right == 0 {
			right = b.last + 1
		}
		return cmp.Compare(left, right)
	})
	type group struct{ git, poll int }
	live := make(map[string]group)
	acknowledged := make(map[int]group)
	after, anchorPoll := 0, 0
	for _, key := range keys {
		observed, committed := old.order[key], old.committed[key]
		current := b.committed[key]
		switch {
		case observed == 0 && current == 0:
			b.order[key] = 0
		case old.reclosed[key]:
			live[key] = group{after, observed}
			if current != 0 {
				b.markReclosed(key)
			}
		case keepAcknowledged && observed > 0 && current != 0 &&
			(current < after || (current == after && observed > anchorPoll)):
			// Move a late acknowledgement only if the commit order
			// contradicts the polls. Other commits may be inserted
			// between two confirmations that already agree.
			g := group{after, observed}
			live[key] = g
			if prev, ok := acknowledged[current]; !ok || prev.poll < observed {
				acknowledged[current] = g
			}
		case committed == 0 && current == 0:
			live[key] = group{after, observed}
		default:
			if current > after {
				after, anchorPoll = current, observed
			}
		}
	}
	// A new member of an acknowledged batch shares its place unless
	// the panel had already observed that card in another poll.
	for key, rank := range b.committed {
		if g, ok := acknowledged[rank]; ok && old.order[key] == 0 {
			live[key] = g
		}
	}
	if len(live) == 0 {
		return
	}
	// Use the same scale for the displayed order and Git tie breaker.
	groups := make(map[group]int)
	for _, r := range b.committed {
		groups[group{git: r}] = 0
	}
	for _, g := range live {
		groups[g] = 0
	}
	sorted := slices.SortedFunc(maps.Keys(groups), func(a, b group) int {
		if d := cmp.Compare(a.git, b.git); d != 0 {
			return d
		}
		return cmp.Compare(a.poll, b.poll)
	})
	for i, g := range sorted {
		groups[g] = i + 1
	}
	for k, r := range b.committed {
		rank := groups[group{git: r}]
		b.committed[k], b.order[k] = rank, rank
	}
	for k, g := range live {
		b.order[k] = groups[g]
	}
	b.last = len(groups)
}

// A merge may contain old as a second parent. The oldest new commit
// must have old as its first parent for the incremental replay to apply.
func firstParentRange(root, old, tip string) (bool, error) {
	raw, err := run(root, "rev-list", "--first-parent", "--parents", old+".."+tip)
	if err != nil {
		// A pruned commit also requires a fresh replay. Other failures
		// should leave the previous cursor and live order intact for retry.
		_, check := run(root, "rev-parse", "--verify", "--quiet", old+"^{commit}")
		var exit *exec.ExitError
		if errors.As(check, &exit) && exit.ExitCode() == 1 {
			return false, nil
		}
		return false, err
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	last := strings.Fields(lines[len(lines)-1])
	return len(last) > 1 && last[1] == old, nil
}

// Read committed versions in order. Examples in the body and changes to
// YAML quoting are not stage transitions. The permanent ID survives a rename.
func (b *doneBoard) replay(root, tip string) {
	args := []string{"log", "--first-parent", "--reverse", "--no-renames", "--no-abbrev", "--raw", "--relative", "--format=rev:%H", "-z", "--diff-filter=AM"}
	initial := tip == ""
	if b.head != "" {
		args = append(args, b.head+".."+tip)
	} else if !initial {
		args = append(args, tip)
	}
	out, err := run(root, append(args, "--", "cards/")...)
	if err != nil {
		return
	}
	fields := strings.Split(out, "\x00")
	var versions []doneVersion
	rank := b.last
	var input strings.Builder
	for i := 0; i+1 < len(fields); {
		// There is no transition order within one commit. Preserve the tie
		// for the numeric fallback instead of using Git's path ordering.
		if strings.HasPrefix(fields[i], "rev:") {
			if initial {
				tip = strings.TrimPrefix(fields[i], "rev:")
			}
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
		b.head = tip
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
		if order[key] != b.committed[key] {
			delete(b.reclosed, key)
		}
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
	b.committed, b.head, b.last = order, tip, rank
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
