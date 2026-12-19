package board

import (
	"path/filepath"
	"strings"
	"sync"
)

// DoneHistory reads Git once per board. Subsequent scans observe transitions
// immediately, including writes that have not yet reached the commit queue.
type DoneHistory struct {
	mu     sync.Mutex
	boards map[string]*doneBoard
}

type doneBoard struct {
	order map[string]int
	last  int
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
		b = &doneBoard{}
		h.boards[root] = b
	}
	var history map[string]int
	next := make(map[string]int)
	for i, card := range cards {
		cards[i].DoneOrder = 0
		if card.Stage != "done" {
			continue
		}
		key := card.ID
		if key == "" {
			key = card.Path
		}
		rank, known := b.order[key]
		switch {
		case first:
			if history == nil {
				history = b.load(root)
			}
			rank = history[filepath.Base(card.Path)]
		case !known:
			b.last++
			rank = b.last
		}
		next[key] = rank
		cards[i].DoneOrder = rank
	}
	b.order = next
}

// A change to the stage line distinguishes completion from a later log edit.
// For a card still in done the latest such change is the entry, not the exit.
// Unversioned boards keep zero ranks and use the UI's numeric fallback.
func (b *doneBoard) load(root string) map[string]int {
	order := make(map[string]int)
	const stage = "^stage:[[:space:]]*['\"]?done['\"]?[[:space:]]*$"
	args := []string{"--no-ext-diff", "--no-textconv", "--relative", "--name-only", "-z", "--diff-filter=AM", "-G", stage, "--", "cards/"}
	out, err := run(root, append([]string{"log", "--format="}, args...)...)
	if err != nil {
		return order
	}
	paths := strings.Split(out, "\x00")
	for i := len(paths) - 1; i >= 0; i-- {
		if filepath.Dir(paths[i]) == "cards" {
			b.last++
			order[filepath.Base(paths[i])] = b.last
		}
	}
	// A transition already pending when the panel starts could be days old.
	// Its previous committed transition may even have been a reopening.
	if diff, err := run(root, append([]string{"diff", "HEAD"}, args...)...); err == nil {
		for path := range strings.SplitSeq(diff, "\x00") {
			delete(order, filepath.Base(path))
		}
	}
	return order
}
