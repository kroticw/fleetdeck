package board

import (
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// ScanCache is for periodic snapshots only. Writes, ownership checks and
// history lookups continue to read the files directly.
type ScanCache struct {
	scans  sync.Mutex // serializes scans, never held by the watcher
	mu     sync.Mutex // protects boards and pending invalidations only
	boards map[string]*cachedBoard
}

type cachedBoard struct {
	files   map[string]cachedCard
	checked time.Time
	dirty   map[string]bool
}

// A lost event and coarse timestamps must not hide an edit indefinitely.
const reconcileAfter = 30 * time.Second

type cachedCard struct {
	stamp unix.Stat_t
	card  Card
}

// The change time catches writes that restore both length and mtime.
// Recheck identity and permissions even when the watcher missed an event.
func sameCardStamp(a, b *unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode &&
		a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func stampOf(path string) (unix.Stat_t, bool) {
	var st unix.Stat_t
	err := unix.Stat(path, &st)
	return st, err == nil && st.Mode&unix.S_IFMT == unix.S_IFREG
}

// Scan checks membership and every file's metadata on each pass. Only
// successful, stable reads survive into the next pass.
func (c *ScanCache) Scan(root string) ([]Card, error) { return c.scan(root, ParseCard) }

func (c *ScanCache) scan(root string, parse func(string) (Card, error)) ([]Card, error) {
	return c.scanAt(root, time.Now(), parse)
}

func (c *ScanCache) scanAt(root string, now time.Time, parse func(string) (Card, error)) ([]Card, error) {
	c.scans.Lock()
	defer c.scans.Unlock()

	c.mu.Lock()
	if c.boards == nil {
		c.boards = make(map[string]*cachedBoard)
	}
	b := c.boards[root]
	if b == nil {
		b = &cachedBoard{}
		c.boards[root] = b
	}
	dirty := b.dirty
	b.dirty = nil
	c.mu.Unlock()

	prev := b.files
	if b.checked.IsZero() || now.Sub(b.checked) >= reconcileAfter {
		prev = nil
		b.checked = now
	}
	next := make(map[string]cachedCard, len(prev))
	cards, err := scan(root, func(path string) (Card, error) {
		before, ok := stampOf(path)
		if prior, hit := prev[path]; ok && hit && !dirty[path] && sameCardStamp(&prior.stamp, &before) {
			next[path] = prior
			card := prior.card
			card.Links = slices.Clone(card.Links)
			return card, nil
		}
		card, err := parse(path)
		if ok && err == nil && card.ParseError == "" {
			if after, valid := stampOf(path); valid && sameCardStamp(&after, &before) {
				saved := card
				saved.Links = slices.Clone(card.Links)
				next[path] = cachedCard{stamp: before, card: saved}
			}
		}
		return card, err
	})
	if err != nil {
		b.files = nil
		return nil, err
	}
	b.files = next
	return cards, nil
}

// Forget drops all readings when the fleet or its watch goes away.
func (c *ScanCache) Forget(root string) { c.invalidate(root, "") }

func (c *ScanCache) invalidate(root, path string) {
	// Events received during a scan belong to the next pass. Dropping the
	// entire board also discards a scan of that board still in progress.
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == "" {
		delete(c.boards, root)
	} else if b := c.boards[root]; b != nil {
		if b.dirty == nil {
			b.dirty = make(map[string]bool)
		}
		b.dirty[path] = true
	}
}
