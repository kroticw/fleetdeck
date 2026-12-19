package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/replaytest"
)

func TestReplayBoard(t *testing.T) {
	for _, size := range replaytest.Boards() {
		t.Run(size.Name, func(t *testing.T) {
			root := t.TempDir()
			replaytest.WriteCards(t, root, size)
			cards, err := Scan(root)
			if err != nil || len(cards) != size.Cards {
				t.Fatalf("scan: %d cards, %v", len(cards), err)
			}
			done := 0
			for i, c := range cards {
				if c.ParseError != "" || c.Title == "" || c.ID != replaytest.ID(i) || len(c.Links) != 1 || c.Links[0] != "design" {
					t.Fatalf("card %d: id=%q, links=%v, error=%q", i, c.ID, c.Links, c.ParseError)
				}
				if c.Stage == "done" {
					if c.Progress != 100 || c.Session == "" {
						t.Fatalf("incomplete done card %d", i)
					}
					done++
				}
			}
			if done != size.Done {
				t.Fatalf("got %d done cards, want %d", done, size.Done)
			}
		})
	}
}

func BenchmarkBoardScan(b *testing.B) {
	for _, size := range replaytest.Boards() {
		b.Run(size.Name, func(b *testing.B) {
			root := b.TempDir()
			replaytest.WriteCards(b, root, size)
			b.ReportAllocs()
			for b.Loop() {
				cards, err := Scan(root)
				if err != nil || len(cards) != size.Cards || cards[0].Title == "" || len(cards[len(cards)-1].Links) != 1 {
					b.Fatalf("incomplete scan: %v", err)
				}
			}
			b.ReportMetric(float64(size.Cards), "cards/op")
		})
	}
	b.Run("missing", func(b *testing.B) {
		root := b.TempDir()
		b.ReportAllocs()
		for b.Loop() {
			if _, err := Scan(root); !errors.Is(err, ErrNoCardsDir) {
				b.Fatalf("missing cards: %v", err)
			}
		}
	})
}

func TestReplayGitIsolation(t *testing.T) {
	// An inherited repository or hook must not become the benchmark's target.
	other := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(other, "git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, "index"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", other)
	root, cards := replayHistory(t, replaytest.Boards()[0])
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatalf("changed inherited directory: %v, %v", entries, err)
	}
	var history DoneHistory
	history.Apply(root, cards)
	if cards[0].DoneOrder <= cards[15].DoneOrder || cards[15].DoneOrder <= 0 {
		t.Fatal("expected two distinct committed batches")
	}
}

func isolateReplayGit(t testing.TB) {
	t.Helper()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "GIT_") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_TEMPLATE_DIR", t.TempDir())
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-01T00:00:00Z")
}

// The newest batch closes low-numbered cards so that ordering by name alone fails.
func replayHistory(t testing.TB, size replaytest.Board) (string, []Card) {
	t.Helper()
	isolateReplayGit(t)
	root := initRepo(t)
	replaytest.WriteCards(t, root, size)
	paths := make([]string, 15)
	for i := range paths {
		paths[i] = filepath.Join("cards", replaytest.ID(i)+".md")
		size.WriteCard(t, root, i, "review")
	}
	if err := commitPaths(root, "test: seed board", "cards"); err != nil {
		t.Fatal(err)
	}
	for i := range paths {
		size.WriteCard(t, root, i, "done")
	}
	if err := commitPaths(root, "test: complete recent cards", paths...); err != nil {
		t.Fatal(err)
	}
	cards, err := Scan(root)
	if err != nil || len(cards) != size.Cards {
		t.Fatalf("fixture: %v", err)
	}
	return root, cards
}

func BenchmarkDoneHistory(b *testing.B) {
	for _, size := range replaytest.Boards() {
		b.Run(size.Name, func(b *testing.B) {
			root, cards := replayHistory(b, size)
			for _, cold := range []bool{true, false} {
				b.Run(fmt.Sprintf("cold=%t", cold), func(b *testing.B) {
					var h DoneHistory
					if !cold {
						h.Apply(root, cards)
					}
					b.ReportAllocs()
					for b.Loop() {
						if cold {
							h = DoneHistory{}
						}
						h.Apply(root, cards)
						if cards[15].DoneOrder <= 0 || cards[0].DoneOrder <= cards[15].DoneOrder || cards[0].DoneOrder != cards[14].DoneOrder {
							b.Fatal("missing or stale Git history")
						}
					}
				})
			}
		})
	}
	b.Run("unversioned", func(b *testing.B) {
		isolateReplayGit(b)
		dir := b.TempDir()
		b.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
		cards := []Card{{Path: filepath.Join(dir, "cards", "sample.md"), Stage: "done"}}
		var h DoneHistory
		b.ReportAllocs()
		for b.Loop() {
			h.Apply(dir, cards)
			if cards[0].DoneOrder != 0 {
				b.Fatal("unexpected order without history")
			}
		}
	})
}
