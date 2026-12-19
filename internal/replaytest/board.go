// Package replaytest generates the synthetic inputs shared by board and server tests.
package replaytest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type Board struct {
	Name                        string
	Cards, Done, Sessions, Live int
}

func Boards() []Board {
	return []Board{
		{Name: "regular", Cards: 312, Done: 280, Sessions: 91, Live: 2},
		{Name: "large", Cards: 1000, Done: 968, Sessions: 91, Live: 10},
	}
}

func ID(i int) string    { return fmt.Sprintf("T-%d", 10000+i) }
func Short(i int) string { return fmt.Sprintf("%08x", i+1) }

func WriteCards(t testing.TB, root string, size Board) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(root, "cards"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range size.Cards {
		switch {
		case i < size.Done:
			size.WriteCard(t, root, i, "done")
		case i < size.Done+size.Live:
			size.WriteCard(t, root, i, "active")
		default:
			size.WriteCard(t, root, i, "new")
		}
	}
}

// Keep a realistic log volume without reading a board or storing transcripts.
var logBody = strings.Repeat("- 2026-01-01 — Replayed a deterministic row of terminal output. The snapshot arrived before the next frame.\n", 108)

func (size Board) WriteCard(t testing.TB, root string, i int, stage string) {
	t.Helper()
	progress, session := 0, ""
	switch stage {
	case "done":
		progress, session = 100, Short(i+size.Live)
	case "active":
		progress, session = 20, Short(i-size.Done)
	case "review":
		progress, session = 80, Short(i+size.Live)
		if i >= size.Done {
			session = Short(i - size.Done)
		}
	case "new":
	default:
		t.Fatalf("invalid replay stage: %s", stage)
	}
	body := fmt.Sprintf("---\nid: %s\nzone: planned\nstage: %s\nprogress: %d\nsession: %q\nexecutor: claude\ncreated: 2026-01-01\n---\n\n# Synthetic card %d\n\nSee [[design]].\n\n## Log\n\n%s", ID(i), stage, progress, session, i, logBody)
	if err := os.WriteFile(filepath.Join(root, "cards", ID(i)+".md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
