package chathub

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestBrokerReplayAndLiveDelivery(t *testing.T) {
	b := NewBroker()
	topic := SessionTopic("codex:123")
	s1 := b.Publish(topic, Event{Kind: "text_delta", ItemID: "m1", Delta: "hel"})
	s2 := b.Publish(topic, Event{Kind: "text_delta", ItemID: "m1", Delta: "lo"})
	if s1 != 1 || s2 != 2 {
		t.Fatalf("unexpected seqs %d %d", s1, s2)
	}

	// Reconnecting from seq=1 replays seq=2 without needing a full snapshot.
	replay, curSeq, needSnap, stream, cancel := b.Subscribe(topic, 1)
	defer cancel()
	if needSnap || curSeq != 2 || len(replay) != 1 || replay[0].Delta != "lo" {
		t.Fatalf("unexpected replay: needSnap=%v curSeq=%d replay=%+v", needSnap, curSeq, replay)
	}

	b.Publish(topic, Event{Kind: "entry_upsert", Entry: &executor.Entry{ID: "m1", Role: "assistant", Text: "hello"}})
	live := <-stream
	if live.Seq != 3 || live.Entry == nil || live.Entry.Text != "hello" {
		t.Fatalf("unexpected live event: %+v", live)
	}

	// Subscribing from 0 requests an initial snapshot.
	_, _, needSnap0, _, cancel0 := b.Subscribe(topic, 0)
	defer cancel0()
	if !needSnap0 {
		t.Fatal("expected initial subscription to request snapshot")
	}
}

func TestQueuePausesOnErrorOrPendingRequestAndDrainsOnCleanIdle(t *testing.T) {
	qm := NewQueueManager()
	sess := "claude:abcdef12"
	item1, err := qm.Enqueue(sess, executor.ChatAction{Text: "step 1"})
	if err != nil {
		t.Fatal(err)
	}
	item2, err := qm.Enqueue(sess, executor.ChatAction{Text: "step 2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := qm.Edit(sess, item2.ID, "step 2 edited"); err != nil {
		t.Fatal(err)
	}

	// Pending human request pauses auto-drain!
	if _, ok := qm.PopNextIfReady(sess, true, true, false); ok {
		t.Fatal("drained queue while pending request was active")
	}
	items, paused := qm.Snapshot(sess)
	if !paused || len(items) != 2 {
		t.Fatalf("expected paused queue of 2, got paused=%v len=%d", paused, len(items))
	}

	// Stays paused even after request clears until operator explicitly resumes.
	if _, ok := qm.PopNextIfReady(sess, true, false, false); ok {
		t.Fatal("drained paused queue without explicit resume")
	}
	qm.Resume(sess)

	// Clean idle drains item1.
	next, ok := qm.PopNextIfReady(sess, true, false, false)
	if !ok || next.ClientID != item1.ID || next.Text != "step 1" {
		t.Fatalf("expected item1, got ok=%v next=%+v", ok, next)
	}

	// Turn error pauses remaining item2.
	if _, ok := qm.PopNextIfReady(sess, true, false, true); ok {
		t.Fatal("drained after turn error")
	}
	_, paused = qm.Snapshot(sess)
	if !paused {
		t.Fatal("expected pause on turn error")
	}

	if err := qm.Remove(sess, item2.ID); err != nil {
		t.Fatal(err)
	}
	items, paused = qm.Snapshot(sess)
	if len(items) != 0 || paused {
		t.Fatalf("expected empty unpaused queue after removing last item: %v %v", items, paused)
	}
}

func TestFileIndexSearchPrefersBasenameAndExcludesDotfiles(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{filepath.Join("internal", "server"), filepath.Join("internal", "chat"), ".git"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{
		"README.md",
		"internal/server/chat_routes.go",
		"internal/chat/model.go",
		".git/config",
	} {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte("ok"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	fi := NewFileIndex()
	hits, err := fi.Search(t.Context(), dir, "chat")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0] != "internal/server/chat_routes.go" {
		t.Fatalf("expected basename prefix match first, got %v", hits)
	}
	all, err := fi.Search(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(all, ".git/config") {
		t.Fatalf("leaked .git file: %v", all)
	}
}

func TestFileIndexSkipsMacOSProtectedFoldersInHomeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, sub := range []string{"Desktop", "Documents", "Downloads", "Library", "Pictures", "work"} {
		if err := os.MkdirAll(filepath.Join(home, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{
		"notes.md",
		"work/plan.md",
		"Desktop/screen.png",
		"Documents/private.pdf",
		"Downloads/archive.zip",
		"Library/Preferences.plist",
		"Pictures/photo.jpg",
	} {
		if err := os.WriteFile(filepath.Join(home, rel), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	fi := NewFileIndex()
	hits, err := fi.Search(t.Context(), home, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(hits, "notes.md") || !slices.Contains(hits, "work/plan.md") {
		t.Fatalf("missing safe home files: %v", hits)
	}
	for _, forbidden := range []string{"Desktop/screen.png", "Documents/private.pdf", "Downloads/archive.zip", "Library/Preferences.plist", "Pictures/photo.jpg"} {
		if slices.Contains(hits, forbidden) {
			t.Fatalf("indexed TCC-protected home path %s: %v", forbidden, hits)
		}
	}
}

func TestTimelineFramesAreReplayableAcrossProviders(t *testing.T) {
	for _, id := range []string{"ab12cd34", "codex:one", "junie:two", "antigravity:three"} {
		t.Run(id, func(t *testing.T) {
			b := NewBroker()
			var feed Timeline
			page := executor.HistoryPage{Controls: &executor.ChatControls{Working: true}, Entries: []executor.Entry{{ID: "a", Role: "assistant", Text: "Пр", Streaming: true}}}
			topic := SessionTopic(id)
			first, changed := feed.Advance(id, page)
			if !changed || len(first.Entries) != 1 {
				t.Fatal("first row missing")
			}
			seq := b.Publish(topic, first)
			page.Entries[0].Text += "ивет"
			page.Entries = append(page.Entries, executor.Entry{ID: "op", Role: "tool", Text: "execute in_progress", Tool: &executor.ToolDetail{Category: "execute", Status: "in_progress"}})
			next, changed := feed.Advance(id, page)
			if !changed || len(next.Entries) != 1 || len(next.Updates) != 2 || next.Updates[0].Offset != len("Пр") {
				t.Fatalf("invalid delta %+v", next)
			}
			b.Publish(topic, next)
			page.Entries[1].Tool.Status = "completed"
			if _, changed := feed.Advance(id, page); !changed {
				t.Fatal("in-place tool change lost")
			}
			if _, changed := feed.Advance(id, page); changed {
				t.Fatal("identical frame repeated")
			}
			events, _, reset, _, cancel := b.Subscribe(topic, seq)
			defer cancel()
			if reset || len(events) != 1 || events[0].Entries[0].Tool.Status != "in_progress" {
				t.Fatal("mutated replay")
			}
		})
	}
}

func TestWatchSharesOneProducerAndCancelsTheLastReader(t *testing.T) {
	b := NewBroker()
	topic := SessionTopic("abc123")
	ready := make(chan struct{})
	stopped := make(chan struct{})
	seen := make(chan struct{})
	first := b.Watch(topic, func(ctx context.Context, wake <-chan struct{}) {
		defer close(stopped)
		close(ready)
		select {
		case <-ctx.Done():
			return
		case <-wake:
			close(seen)
		}
		<-ctx.Done()
	})
	defer first()
	<-ready
	second := b.Watch(topic, func(context.Context, <-chan struct{}) { t.Error("two producers") })
	defer second()
	first()
	first()
	if !b.Signal(topic) {
		t.Fatal("lost second reader")
	}
	select {
	case <-seen:
	case <-time.After(time.Second):
		t.Fatal("observer did not wake")
	}
	second()
	if b.Signal(topic) {
		t.Fatal("orphan producer")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("producer survived last reader")
	}
}

func TestReplayFallsBackToSnapshotAfterEviction(t *testing.T) {
	b := NewBroker()
	for range ringCapacity + 2 {
		b.Publish("one", Event{Kind: "live"})
	}
	replay, _, snapshot, _, cancel := b.Subscribe("one", 1)
	defer cancel()
	if !snapshot || len(replay) != 0 {
		t.Fatal("partial replay after eviction")
	}
}
