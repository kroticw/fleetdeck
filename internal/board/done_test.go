package board

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// Count actual processes so a rev-parse on every unchanged poll is a regression too.
func TestDoneHistorySkipsGitOnlyForAProvenUnchangedHead(t *testing.T) {
	isolateReplayGit(t)
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	trace := filepath.Join(bin, "calls")
	t.Setenv("FD_REAL_GIT", gitPath)
	t.Setenv("FD_TRACE", trace)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"$1\" >> \"$FD_TRACE\"\nexec \"$FD_REAL_GIT\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if _, err := run(root, args...); err != nil {
			t.Fatal(err)
		}
	}
	var h DoneHistory
	check := func(label string, launch bool) []Card {
		t.Helper()
		if err := os.WriteFile(trace, nil, 0600); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		got := doneScan(t, root, &h)
		elapsed := time.Since(start)
		calls, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %v git=%v", label, elapsed, strings.Fields(string(calls)))
		if label == "first" && len(strings.Fields(string(calls))) > 2 {
			t.Errorf("unexpected extra Git process on startup: %s", calls)
		}
		if (len(calls) > 0) != launch {
			t.Errorf("%s: git invocations %q", label, calls)
		}
		return got
	}
	check("first", true)
	check("unchanged", false)
	writeCard(t, dir, "a.md", "---\nid: first\nstage: active\n---\n")
	if got := check("uncommitted", false); got[0].DoneOrder != 0 {
		t.Fatal("lost live movement")
	}
	saveDoneStage(t, root, "a.md", "first", "active", "new")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	if got := check("two transitions", true); got[0].DoneOrder <= got[1].DoneOrder {
		t.Fatal("missed reclosure")
	}
	git("checkout", "--detach", "HEAD")
	check("detached", false)
	git("checkout", "main")
	git("pack-refs", "--all")
	check("packed", true)
	other := filepath.Join(t.TempDir(), "linked")
	git("worktree", "add", "--detach", other, "HEAD")
	root = other
	check("linked", true)
	check("linked again", true)
}

func TestDoneHistoryRebuildsWhenSwitchingToAnOlderTip(t *testing.T) {
	root, _ := doneRepo(t)
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	if _, err := run(root, "branch", "earlier"); err != nil {
		t.Fatal(err)
	}
	saveDoneStage(t, root, "a.md", "first", "active", "")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	var h DoneHistory
	later := doneScan(t, root, &h)
	if later[0].DoneOrder <= later[1].DoneOrder {
		t.Fatal("fixture order")
	}
	if _, err := run(root, "checkout", "earlier"); err != nil {
		t.Fatal(err)
	}
	earlier := doneScan(t, root, &h)
	if earlier[0].DoneOrder >= earlier[1].DoneOrder {
		t.Fatal("carried order across a history rewrite")
	}
}

func TestDoneHistoryFollowsOnlyFirstParentsAcrossAMerge(t *testing.T) {
	root, _ := doneRepo(t)
	git := func(args ...string) {
		t.Helper()
		if _, err := run(root, args...); err != nil {
			t.Fatal(err)
		}
	}
	saveDoneStage(t, root, "a.md", "first", "active", "")
	saveDoneStage(t, root, "b.md", "second", "active", "")
	git("branch", "side")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	git("checkout", "side")
	saveDoneStage(t, root, "b.md", "second", "done", "")
	saveDoneStage(t, root, "a.md", "first", "done", "")
	var h DoneHistory
	side := doneScan(t, root, &h)
	if side[0].DoneOrder <= side[1].DoneOrder {
		t.Fatal("fixture order")
	}
	git("checkout", "main")
	git("merge", "--no-ff", "--no-edit", "side")
	merged := doneScan(t, root, &h)
	if merged[0].DoneOrder >= merged[1].DoneOrder {
		t.Fatal("kept the second parent's completion order")
	}
}

func TestDoneHistoryKeepsLiveRanksAfterAGitFailure(t *testing.T) {
	root, dir := doneRepo(t)
	for _, name := range []string{"a", "b", "c"} {
		saveDoneStage(t, root, name+".md", name, "active", "")
	}
	var h DoneHistory
	doneScan(t, root, &h)
	for _, name := range []string{"a", "b"} {
		writeCard(t, dir, name+".md", "---\nid: "+name+"\nstage: done\n---\n")
		doneScan(t, root, &h)
	}
	old := h.boards[root].head
	saveDoneStage(t, root, "c.md", "c", "active", "unrelated edit")
	saveDoneStage(t, root, "c.md", "c", "active", "second edit")
	t.Run("failure", func(t *testing.T) {
		gitPath, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		t.Setenv("FD_REAL_GIT", gitPath)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		script := "#!/bin/sh\nif [ \"$1 $2 $3\" = \"rev-list --first-parent --parents\" ]; then exit 128; fi\nexec \"$FD_REAL_GIT\" \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		got := doneScan(t, root, &h)
		if got[0].DoneOrder >= got[1].DoneOrder || h.boards[root].head != old {
			t.Fatal("failed ancestry check reset the live order or advanced the cursor")
		}
	})
	got := doneScan(t, root, &h)
	if got[0].DoneOrder >= got[1].DoneOrder || h.boards[root].head == old {
		t.Fatal("failed to recover on the following scan")
	}
}

func TestRewritingOnlyDocsPreservesLocalDoneOrder(t *testing.T) {
	root, dir := doneRepo(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		saveDoneStage(t, root, id+".md", id, "active", "")
	}
	saveDoneStage(t, root, "old.md", "old", "done", "")
	finish := func(id string) {
		writeCard(t, dir, id+".md", "---\nid: "+id+"\nstage: done\n---\n")
	}
	finish("a") // Already on disk at startup, with no observed completion.
	var history DoneHistory
	doneScan(t, root, &history)
	finish("b")
	doneScan(t, root, &history)
	finish("c")
	before := doneScan(t, root, &history)
	if before[0].DoneOrder != 0 || before[1].DoneOrder <= before[4].DoneOrder || before[2].DoneOrder <= before[1].DoneOrder {
		t.Fatalf("unexpected initial order: %v", before)
	}
	writeCard(t, root, "notes.md", "# Updated notes\n")
	if _, err := run(root, "add", "--", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "commit", "--amend", "--no-edit"); err != nil {
		t.Fatal(err)
	}
	after := doneScan(t, root, &history)
	for i, card := range before {
		if after[i].DoneOrder != card.DoneOrder {
			t.Errorf("%s rank changed from %d to %d without a transition", card.ID, card.DoneOrder, after[i].DoneOrder)
		}
	}
	finish("d")
	final := doneScan(t, root, &history)
	if final[3].DoneOrder <= final[2].DoneOrder {
		t.Error("next local completion did not follow earlier moves")
	}
}

func TestRewriteKeepsLateAcknowledgementsInOrder(t *testing.T) {
	for _, addCard := range []bool{false, true} {
		t.Run(map[bool]string{false: "docs", true: "new completion"}[addCard], func(t *testing.T) {
			root, dir := doneRepo(t)
			for _, id := range []string{"a", "b"} {
				saveDoneStage(t, root, id+".md", id, "active", "")
			}
			var history DoneHistory
			doneScan(t, root, &history)
			for _, id := range []string{"a", "b"} {
				writeCard(t, dir, id+".md", "---\nid: "+id+"\nstage: done\n---\n")
				doneScan(t, root, &history)
			}
			if err := CommitCard(root, filepath.Join(dir, "b.md"), "test: acknowledge second"); err != nil {
				t.Fatal(err)
			}
			before := doneScan(t, root, &history)
			if before[0].DoneOrder >= before[1].DoneOrder {
				t.Fatal("fixture lost local order")
			}
			if addCard {
				writeCard(t, dir, "c.md", "---\nid: c\nstage: done\n---\n")
				if _, err := run(root, "add", "--", "cards/c.md"); err != nil {
					t.Fatal(err)
				}
			}
			writeCard(t, root, "notes.md", "# Notes\n")
			if _, err := run(root, "add", "--", "notes.md"); err != nil {
				t.Fatal(err)
			}
			if _, err := run(root, "commit", "--amend", "--no-edit"); err != nil {
				t.Fatal(err)
			}
			got := doneScan(t, root, &history)
			if got[0].DoneOrder >= got[1].DoneOrder {
				t.Fatal("history rewrite reversed an observed move")
			}
			if addCard && got[1].DoneOrder != got[2].DoneOrder {
				t.Error("one commit lost its tie")
			}
		})
	}
}

func TestRewritePreservesAReclosureSeenOnlyOnDisk(t *testing.T) {
	root, dir := doneRepo(t)
	saveDoneStage(t, root, "a.md", "a", "done", "")
	saveDoneStage(t, root, "b.md", "b", "done", "")
	var history DoneHistory
	doneScan(t, root, &history)
	for _, stage := range []string{"active", "done"} {
		writeCard(t, dir, "a.md", "---\nid: a\nstage: "+stage+"\n---\n")
		doneScan(t, root, &history)
	}
	for _, id := range []string{"c", "d"} {
		writeCard(t, dir, id+".md", "---\nid: "+id+"\nstage: done\n---\n")
		if _, err := run(root, "add", "--", "cards/"+id+".md"); err != nil {
			t.Fatal(err)
		}
		if _, err := run(root, "commit", "--amend", "--no-edit"); err != nil {
			t.Fatal(err)
		}
		got := doneScan(t, root, &history)
		if got[0].DoneOrder <= got[1].DoneOrder || got[1].DoneOrder != got[len(got)-1].DoneOrder {
			t.Fatalf("lost a local reclosure or split a tie after adding %s", id)
		}
	}
}

func TestRewriteKeepsPollOrderAfterOutOfOrderAcknowledgements(t *testing.T) {
	root, dir := doneRepo(t)
	for _, id := range []string{"a", "b"} {
		saveDoneStage(t, root, id+".md", id, "active", "")
	}
	var history DoneHistory
	doneScan(t, root, &history)
	for _, id := range []string{"a", "b"} {
		writeCard(t, dir, id+".md", "---\nid: "+id+"\nstage: done\n---\n")
		doneScan(t, root, &history)
	}
	for _, id := range []string{"b", "a"} {
		if err := CommitCard(root, filepath.Join(dir, id+".md"), "test: flush "+id); err != nil {
			t.Fatal(err)
		}
	}
	note := writeCard(t, root, "notes.md", "# Notes\n")
	if err := CommitCard(root, note, "test: add notes"); err != nil {
		t.Fatal(err)
	}
	before := doneScan(t, root, &history)
	if before[0].DoneOrder >= before[1].DoneOrder {
		t.Fatal("fixture lost poll order")
	}
	writeCard(t, dir, "c.md", "---\nid: c\nstage: done\n---\n")
	if _, err := run(root, "add", "--", "cards/c.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "commit", "--amend", "--no-edit"); err != nil {
		t.Fatal(err)
	}
	after := doneScan(t, root, &history)
	if after[0].DoneOrder >= after[1].DoneOrder || after[1].DoneOrder >= after[2].DoneOrder {
		t.Fatalf("want A < B < C, got %d %d %d", after[0].DoneOrder, after[1].DoneOrder, after[2].DoneOrder)
	}

	// Rebuild the same Git order B, A, C with D in B's commit. The
	// preceding replay must not turn a late acknowledgement into a
	// second, local closure of B.
	if _, err := run(root, "checkout", "-b", "tie", "HEAD~2"); err != nil {
		t.Fatal(err)
	}
	writeCard(t, dir, "d.md", "---\nid: d\nstage: done\n---\n")
	if _, err := run(root, "add", "--", "cards/d.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(root, "commit", "--amend", "--no-edit"); err != nil {
		t.Fatal(err)
	}
	saveDoneStage(t, root, "a.md", "a", "done", "")
	saveDoneStage(t, root, "c.md", "c", "done", "")
	got := doneScan(t, root, &history)
	if got[0].DoneOrder >= got[1].DoneOrder || got[1].DoneOrder != got[3].DoneOrder || got[1].DoneOrder >= got[2].DoneOrder {
		t.Fatalf("want A < B = D < C, got %d %d %d %d", got[0].DoneOrder, got[1].DoneOrder, got[3].DoneOrder, got[2].DoneOrder)
	}
}

func TestRewriteInsertsNewCommitBetweenConfirmedMoves(t *testing.T) {
	for _, separate := range []bool{false, true} {
		t.Run(map[bool]string{true: "separate polls", false: "one poll"}[separate], func(t *testing.T) {
			root, dir := doneRepo(t)
			for _, id := range []string{"a", "b"} {
				saveDoneStage(t, root, id+".md", id, "active", "")
			}
			var history DoneHistory
			doneScan(t, root, &history)
			for _, id := range []string{"a", "b"} {
				writeCard(t, dir, id+".md", "---\nid: "+id+"\nstage: done\n---\n")
				if separate {
					doneScan(t, root, &history)
				}
			}
			doneScan(t, root, &history)
			for _, id := range []string{"a", "b"} {
				if err := CommitCard(root, filepath.Join(dir, id+".md"), "test: acknowledge "+id); err != nil {
					t.Fatal(err)
				}
			}
			doneScan(t, root, &history)
			if _, err := run(root, "checkout", "-b", "insert", "HEAD^"); err != nil {
				t.Fatal(err)
			}
			saveDoneStage(t, root, "c.md", "c", "done", "")
			saveDoneStage(t, root, "b.md", "b", "done", "")
			for range 2 {
				got := doneScan(t, root, &history)
				if got[0].DoneOrder >= got[2].DoneOrder || got[2].DoneOrder >= got[1].DoneOrder {
					t.Fatalf("want A < C < B, got %d %d %d", got[0].DoneOrder, got[2].DoneOrder, got[1].DoneOrder)
				}
				if _, err := run(root, "commit", "--amend", "--message", "test: rewrite last commit"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
