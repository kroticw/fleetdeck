package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransferOwnerKeepsReviewAndRejectsLateWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "T-123.md")
	raw := "---\nid: T-123\nstage: review\nprogress: 80\nsession: a1111111\nworktree: /tree\n---\n# Work\n\n## Log\nkeep this\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	prev, err := ReadOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	next := Owner{"codex", "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"}
	if err = TransferOwner(path, prev, next); err != nil {
		t.Fatal(err)
	}
	c, err := ParseCard(path)
	if err != nil || c.Stage != "review" || c.Progress != 80 || c.Worktree != "/tree" || c.Session != next.Session || c.Executor != "codex" || !strings.Contains(c.Body, "keep this") {
		t.Fatalf("%+v %v", c, err)
	}
	if !errors.Is(TransferOwner(path, prev, next), ErrStale) {
		t.Fatal("stale transfer succeeded")
	}
	now, err := ReadOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = TransferOwner(path, now, Owner{"claude", "b2222222"}); err != nil {
		t.Fatal(err)
	}
}

func TestTransferOwnerHandlesQuotedAndSpacedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "T-123.md")
	raw := "---\nid: T-123\nstage: review\n\"executor\": claude\nsession : a1111111\n---\n# Work\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	prev, err := ReadOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	next := Owner{"codex", "codex:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"}
	if err := TransferOwner(path, prev, next); err != nil {
		t.Fatal(err)
	}
	got, err := ReadOwner(path)
	if err != nil || got.Owner != next {
		t.Fatalf("read transferred card: %+v %v", got.Owner, err)
	}
}

func TestTransferOwnerRefusesUnwritableYAMLWithoutChangingCard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "T-123.md")
	raw := "---\n{id: T-123, stage: new, executor: claude}\n---\n# Work\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	prev, err := ReadOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := TransferOwner(path, prev, Owner{Executor: "codex"}); err == nil {
		t.Error("accepted a transfer that would break the YAML mapping")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != raw {
		t.Fatalf("original card changed: %q %v", got, err)
	}
}
