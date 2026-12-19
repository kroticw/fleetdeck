package board

import (
	"os"
	"path/filepath"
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

func TestDoneOrderUsesStageAndStableIdentity(t *testing.T) {
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	for _, edit := range []struct{ stage, body string }{
		{"done", "\x60\x60\x60yaml\nstage: done\n\x60\x60\x60\n"},
		{`"done"`, ""},
	} {
		saveDoneStage(t, root, "a.md", "first", edit.stage, edit.body)
		cards := doneScan(t, root, new(DoneHistory))
		if cards[0].DoneOrder == 0 || cards[0].DoneOrder >= cards[1].DoneOrder {
			t.Errorf("non-transition promoted first: %d vs %d", cards[0].DoneOrder, cards[1].DoneOrder)
		}
	}
	if err := os.Rename(filepath.Join(dir, "a.md"), filepath.Join(dir, "renamed.md")); err != nil {
		t.Fatal(err)
	}
	if err := commitPaths(root, "test: rename card", "cards/a.md", "cards/renamed.md"); err != nil {
		t.Fatal(err)
	}
	cards := doneScan(t, root, new(DoneHistory))
	if cards[1].DoneOrder == 0 || cards[1].DoneOrder >= cards[0].DoneOrder {
		t.Errorf("renamed order: %d vs %d", cards[1].DoneOrder, cards[0].DoneOrder)
	}
}

func TestDoneOrderKeepsRankThroughInvalidOrMissingCard(t *testing.T) {
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	var h DoneHistory
	rank := doneScan(t, root, &h)[0].DoneOrder
	writeCard(t, dir, "a.md", "---\nstage: [")
	doneScan(t, root, &h)
	h.Apply(root, nil)
	writeCard(t, dir, "a.md", "---\nid: first\nstage: done\n---\n# back\n")
	if got := doneScan(t, root, &h)[0].DoneOrder; got != rank {
		t.Fatalf("rank after recovery %d, want %d", got, rank)
	}
}

func TestDoneOrderUsesGitForTransitionsBetweenPolls(t *testing.T) {
	root, _ := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "active", "")
	saveDoneStage(t, root, "b.md", "second", "active", "")
	var h DoneHistory
	doneScan(t, root, &h)
	saveDoneStage(t, root, "b.md", "second", "done", "")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	cards := doneScan(t, root, &h)
	if cards[0].DoneOrder <= cards[1].DoneOrder {
		t.Fatalf("last commit lost: %d vs %d", cards[0].DoneOrder, cards[1].DoneOrder)
	}
}

func doneRepo(t *testing.T) (string, string) {
	t.Helper()
	root := initRepo(t)
	dir := CardsDir(root)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return root, dir
}

func saveDoneStage(t *testing.T, root, name, id, stage, body string) {
	t.Helper()
	p := writeCard(t, CardsDir(root), name, "---\nid: "+id+"\nstage: "+stage+"\n---\n# card\n"+body)
	if err := CommitCard(root, p, "test: update stage"); err != nil {
		t.Fatal(err)
	}
}

func doneScan(t *testing.T, root string, h *DoneHistory) []Card {
	t.Helper()
	cards, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	h.Apply(root, cards)
	return cards
}

func TestDoneOrderTiesCardsFromOneCommit(t *testing.T) {
	root, dir := doneRepo(t)
	for _, name := range []string{"a.md", "b.md"} {
		writeCard(t, dir, name, "---\nstage: done\n---\n# done\n")
	}
	if err := commitPaths(root, "test: batch", "cards/a.md", "cards/b.md"); err != nil {
		t.Fatal(err)
	}
	cards := doneScan(t, root, new(DoneHistory))
	if cards[0].DoneOrder == 0 || cards[0].DoneOrder != cards[1].DoneOrder {
		t.Fatal("same commit received different ranks")
	}
}

func TestDoneOrderTreatsMissingHistoryAsUnknownUntilALiveTransition(t *testing.T) {
	root := t.TempDir()
	var history DoneHistory
	cards := []Card{{ID: "a", Stage: "done"}, {ID: "b", Stage: "active"}}
	history.Apply(root, cards)
	if cards[0].DoneOrder != 0 {
		t.Fatal("unversioned card was assigned a completion")
	}
	cards[1].Stage = "done"
	history.Apply(root, cards)
	if cards[1].DoneOrder == 0 {
		t.Fatal("missed live transition without Git")
	}
}

func TestDoneOrderReloadsAReclosureBetweenScans(t *testing.T) {
	root, _ := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	var h DoneHistory
	doneScan(t, root, &h)
	saveDoneStage(t, root, "a.md", "first", "active", "")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	cards := doneScan(t, root, &h)
	if cards[0].DoneOrder <= cards[1].DoneOrder {
		t.Fatal("committed reclosure missed between scans")
	}
}

func TestDoneOrderRecoversFromInvalidFirstScan(t *testing.T) {
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	writeCard(t, dir, "a.md", "---\nstage: [")
	var h DoneHistory
	doneScan(t, root, &h)
	writeCard(t, dir, "a.md", "---\nid: first\nstage: done\n---\n# restored\n")
	cards := doneScan(t, root, &h)
	if cards[0].DoneOrder == 0 || cards[0].DoneOrder >= cards[1].DoneOrder {
		t.Fatal("initial parse error lost history")
	}
}

func TestDoneOrderKeepsRankWhenIDsAreBackfilled(t *testing.T) {
	for _, rename := range []bool{false, true} {
		root, dir := doneRepo(t)
		saveDoneStage(t, root, "a.md", "", "done", "")
		saveDoneStage(t, root, "b.md", "", "done", "")
		var h DoneHistory
		doneScan(t, root, &h)
		name := "a.md"
		paths := []string{"cards/a.md"}
		if rename {
			name = "first-a.md"
			if err := os.Rename(filepath.Join(dir, "a.md"), filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, "cards/"+name)
		}
		writeCard(t, dir, name, "---\nid: first\nstage: done\n---\n# backfilled\n")
		if err := commitPaths(root, "test: backfill", paths...); err != nil {
			t.Fatal(err)
		}
		for _, history := range []*DoneHistory{&h, new(DoneHistory)} {
			cards := doneScan(t, root, history)
			old, newer := cards[0], cards[1]
			if rename {
				old, newer = newer, old
			}
			if old.DoneOrder == 0 || old.DoneOrder >= newer.DoneOrder {
				t.Errorf("backfill (rename %v) changed rank", rename)
			}
		}
	}
}

func TestCommitsOrderMovesFirstSeenInOnePoll(t *testing.T) {
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "active", "")
	saveDoneStage(t, root, "b.md", "second", "active", "")
	var h DoneHistory
	doneScan(t, root, &h)
	writeCard(t, dir, "a.md", "---\nid: first\nstage: done\n---\n")
	writeCard(t, dir, "b.md", "---\nid: second\nstage: done\n---\n")
	pending := doneScan(t, root, &h)
	if pending[0].DoneOrder != pending[1].DoneOrder {
		t.Fatal("unobserved order guessed")
	}
	for _, name := range []string{"b.md", "a.md"} {
		if err := CommitCard(root, filepath.Join(dir, name), "test: flush queued move"); err != nil {
			t.Fatal(err)
		}
	}
	cards := doneScan(t, root, &h)
	if cards[0].DoneOrder <= cards[1].DoneOrder {
		t.Fatal("queued commits did not refine the tie")
	}
}

func TestLateCommitKeepsObservedCompletionOrder(t *testing.T) {
	root, dir := doneRepo(t)
	var h DoneHistory
	for _, name := range []string{"a", "b", "c"} {
		saveDoneStage(t, root, name+".md", name, "active", "")
	}
	doneScan(t, root, &h)
	for _, name := range []string{"a", "b", "c"} {
		writeCard(t, dir, name+".md", "---\nid: "+name+"\nstage: done\n---\n")
		doneScan(t, root, &h)
	}
	for _, name := range []string{"a.md", "b.md"} {
		if err := CommitCard(root, filepath.Join(dir, name), "test: flush previous completion"); err != nil {
			t.Fatal(err)
		}
		cards := doneScan(t, root, &h)
		if cards[0].DoneOrder >= cards[1].DoneOrder || cards[1].DoneOrder >= cards[2].DoneOrder {
			t.Fatalf("late commit changed observed order: %d %d %d", cards[0].DoneOrder, cards[1].DoneOrder, cards[2].DoneOrder)
		}
	}
}
