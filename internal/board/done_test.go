package board

import (
	"os"
	"testing"
)

func TestDoneOrderFollowsTransitionsNotFileEdits(t *testing.T) {
	root := initRepo(t)
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	save := func(name, stage, note string) {
		p := writeCard(t, dir, name, "---\nstage: "+stage+"\n---\n# "+note+"\n")
		if err := CommitCard(root, p, "test: update card"); err != nil {
			t.Fatal(err)
		}
	}
	save("a.md", "review", "start")
	save("b.md", "done", "first")
	save("a.md", "done", "second")
	save("b.md", "done", "only a note")
	var h DoneHistory
	read := func() []Card {
		cards, err := Scan(root)
		if err != nil {
			t.Fatal(err)
		}
		h.Apply(root, cards)
		return cards
	}
	first := read()
	if first[0].DoneOrder <= first[1].DoneOrder || first[1].DoneOrder == 0 {
		t.Fatalf("wrong history: %+v", first)
	}
	writeCard(t, dir, "b.md", "---\nstage: active\n---\n")
	if read()[1].DoneOrder != 0 {
		t.Fatal("reopened card retained done order")
	}
	writeCard(t, dir, "b.md", "---\nstage: done\n---\n")
	next := read()
	if next[1].DoneOrder <= next[0].DoneOrder || read()[1].DoneOrder != next[1].DoneOrder {
		t.Fatal("live completion lost or moved between polls")
	}
}

func TestDoneOrderDoesNotPromoteAnUndatedEditAtStartup(t *testing.T) {
	root := initRepo(t)
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := writeCard(t, dir, "pending.md", "---\nstage: new\n---\n")
	if err := CommitCard(root, path, "test: start a card"); err != nil {
		t.Fatal(err)
	}
	writeCard(t, dir, "pending.md", "---\nstage: done\n---\n")
	cards, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	var h DoneHistory
	h.Apply(root, cards)
	if cards[0].DoneOrder != 0 {
		t.Fatal("uncommitted at launch does not mean just finished")
	}
}
