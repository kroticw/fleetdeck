package board

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/replaytest"
)

func TestScanCacheReusesOnlyUnchangedCards(t *testing.T) {
	var c ScanCache
	parsed := 0
	parse := func(path string) (Card, error) { parsed++; return ParseCard(path) }
	check := func(root string, n int) []Card {
		t.Helper()
		parsed = 0
		got, err := c.scan(root, parse)
		want, werr := Scan(root)
		if err != nil || werr != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("scan mismatch: %v %v: %#v != %#v", err, werr, got, want)
		}
		if parsed != n {
			t.Errorf("parsed %d cards, want %d", parsed, n)
		}
		return got
	}
	a, b := t.TempDir(), t.TempDir()
	for _, root := range []string{a, b} {
		if err := os.Mkdir(CardsDir(root), 0700); err != nil {
			t.Fatal(err)
		}
		writeCard(t, CardsDir(root), "a.md", sample)
		writeCard(t, CardsDir(root), "b.md", sample)
	}
	orig := check(a, 2)
	orig[0].Links[0] = "mutated"
	orig[0].DoneOrder = 77
	check(b, 2)
	check(a, 0)
	dir := CardsDir(a)
	path := filepath.Join(dir, "a.md")
	changed := strings.Replace(sample, "stage: review", "stage: active", 1)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	temp := writeCard(t, dir, "temp", changed)
	if err := os.Chtimes(temp, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
	old := check(a, 1)
	check(b, 0)
	writeCard(t, dir, "a.md", sample)
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(a, 1)
	if old[0].Stage != "active" {
		t.Fatal("later scan changed earlier snapshot")
	}
	c.invalidate(a, path)
	check(a, 1)
	c.invalidate(a, "")
	check(a, 2)
	check(b, 0)
	if err := os.Rename(path, filepath.Join(dir, "z.md")); err != nil {
		t.Fatal(err)
	}
	check(a, 1)
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.scan(a, parse); err == nil {
		t.Fatal("missing directory returned cached board")
	}
	if err := os.Rename(dir+".old", dir); err != nil {
		t.Fatal(err)
	}
	check(a, 2)
}

func TestScanCacheRetriesUnreadableCards(t *testing.T) {
	root := t.TempDir()
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.Symlink(target, filepath.Join(dir, "card.md")); err != nil {
		t.Fatal(err)
	}
	var c ScanCache
	for i := 0; i < 4; i++ {
		if i == 1 {
			writeCard(t, root, "target", sample)
		}
		if i == 3 {
			if err := os.Rename(target, target+".moved"); err != nil {
				t.Fatal(err)
			}
		}
		got, err := c.scan(root, ParseCard)
		want, werr := Scan(root)
		if err != nil || werr != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("pass %d: %v %v vs %v %v", i, got, err, want, werr)
		}
	}
}

func BenchmarkCachedBoardScan(b *testing.B) {
	for _, size := range replaytest.Boards() {
		b.Run(size.Name, func(b *testing.B) {
			root := b.TempDir()
			replaytest.WriteCards(b, root, size)
			var c ScanCache
			if _, err := c.scan(root, ParseCard); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				got, err := c.scan(root, ParseCard)
				if err != nil || len(got) != size.Cards || got[0].ID != replaytest.ID(0) {
					b.Fatal("bad cached snapshot")
				}
			}
		})
	}
}

func TestScanCacheSkipsAnUnstableRead(t *testing.T) {
	root := t.TempDir()
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeCard(t, dir, "a.md", sample)
	var c ScanCache
	_, err := c.scan(root, func(path string) (Card, error) {
		got, err := ParseCard(path)
		writeCard(t, dir, "a.md", sample+"more")
		return got, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.boards[root].files) != 0 {
		t.Fatal("cached a file changed during parsing")
	}
	got, err := c.Scan(root)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Body, "more") {
		t.Fatalf("fresh scan: %+v, %v", got, err)
	}
}

func TestScanCacheReconcilesAndRetriesParseErrors(t *testing.T) {
	root := t.TempDir()
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeCard(t, dir, "good.md", sample)
	writeCard(t, dir, "bad.md", "---\nid: [\n---\n")
	var c ScanCache
	start := time.Now()
	check := func(elapsed time.Duration, want int) {
		t.Helper()
		n := 0
		cards, err := c.scanAt(root, start.Add(elapsed), func(path string) (Card, error) { n++; return ParseCard(path) })
		if err != nil || len(cards) != 2 || cards[0].ParseError == "" || n != want {
			t.Errorf("after %s: %v, parsed %d want %d", elapsed, err, n, want)
		}
	}
	check(0, 2)
	check(29*time.Second, 1)
	check(30*time.Second, 2)
	check(31*time.Second, 1)
	writeCard(t, dir, "bad.md", sample)
	got, err := c.Scan(root)
	if err != nil || len(got) != 2 || got[0].ParseError != "" {
		t.Fatalf("failure did not recover: %+v, %v", got, err)
	}
}

func TestScanCachePreservesInvalidationsDuringParsing(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		root := t.TempDir()
		dir := CardsDir(root)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		a := writeCard(t, dir, "a.md", sample)
		writeCard(t, dir, "b.md", sample)
		var c ScanCache
		_, err := c.scan(root, func(path string) (Card, error) {
			if path == a {
				if overflow {
					c.Forget(root)
				} else {
					c.invalidate(root, path)
				}
			}
			return ParseCard(path)
		})
		if err != nil {
			t.Fatal(err)
		}
		parsed := 0
		_, err = c.scan(root, func(path string) (Card, error) {
			parsed++
			return ParseCard(path)
		})
		want := 1
		if overflow {
			want = 2
		}
		if err != nil || parsed != want {
			t.Fatalf("overflow=%v: parsed %d, want %d, error %v", overflow, parsed, want, err)
		}
	}
}
