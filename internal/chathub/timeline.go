package chathub

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/kroticw/fleetdeck/internal/executor"
)

// Offset is the number of UTF-8 bytes already published for this message.
// A snapshot fetched while the frame was in flight can overlap that prefix.
type Update struct {
	Offset int          `json:"offset"`
	Event  events.Event `json:"event"`
}

func (u *Update) UnmarshalJSON(raw []byte) error {
	var payload struct {
		Offset int
		Event  json.RawMessage
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	e, err := events.EventFromJSON(payload.Event)
	if err != nil {
		return err
	}
	*u = Update{Offset: payload.Offset, Event: e}
	return nil
}

// Timeline belongs to a single reader of a session. Structured Fleetdeck
// rows carry tool details, while AG-UI deltas carry only new text.
type Timeline struct {
	last     map[string]executor.Entry
	controls *executor.ChatControls
}

func (t *Timeline) Advance(id string, page executor.HistoryPage) (Event, bool) {
	ev := Event{Kind: "live", Session: id}
	if !reflect.DeepEqual(page.Controls, t.controls) {
		t.controls = page.Controls
		ev.Controls = page.Controls
	}
	next := make(map[string]executor.Entry, len(page.Entries))
	for _, row := range page.Entries {
		if row.ID == "" {
			continue
		}
		old, seen := t.last[row.ID]
		if seen && reflect.DeepEqual(row, old) {
			next[row.ID] = old
			continue
		}
		if row.Tool != nil {
			tool := *row.Tool
			row.Tool = &tool
			row.ToolSteps = append([]string(nil), row.ToolSteps...)
		}
		next[row.ID] = row
		if seen && old.Role == "assistant" && row.Role == "assistant" && row.Streaming && strings.HasPrefix(row.Text, old.Text) && row.Text != old.Text {
			ev.Updates = append(ev.Updates, Update{Offset: len(old.Text), Event: events.NewTextMessageContentEvent(row.ID, row.Text[len(old.Text):])})
			continue
		}
		if row.Tool != nil {
			if !seen {
				ev.Updates = append(ev.Updates, Update{Event: events.NewToolCallStartEvent(row.ID, row.Tool.Category)})
			}
			if row.Tool.Status == "completed" || row.Tool.Status == "failed" {
				ev.Updates = append(ev.Updates, Update{Event: events.NewToolCallResultEvent(row.ID+"-result", row.ID, row.Tool.Status)})
			}
		}
		ev.Entries = append(ev.Entries, row)
	}
	t.last = next
	return ev, len(ev.Entries) > 0 || len(ev.Updates) > 0 || ev.Controls != nil
}

type sharedFeed struct {
	refs   int
	cancel context.CancelFunc
	wake   chan struct{}
}

// Watch shares a producer across the orchestrator, card, session and review
// windows. Its lifetime ends when the last reader leaves.
func (b *Broker) Watch(topic string, run func(context.Context, <-chan struct{})) func() {
	b.mu.Lock()
	t := b.getOrCreate(topic)
	if t.feed == nil {
		ctx, cancel := context.WithCancel(context.Background())
		t.feed = &sharedFeed{cancel: cancel, wake: make(chan struct{}, 1)}
		go run(ctx, t.feed.wake)
	}
	f := t.feed
	f.refs++
	b.mu.Unlock()
	return sync.OnceFunc(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		f.refs--
		if f.refs == 0 {
			f.cancel()
			t.feed = nil
		}
	})
}

// Signal coalesces provider notifications rather than rebuilding history for
// each token. A periodic read also covers external terminal activity.
func (b *Broker) Signal(topic string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.topics[topic]
	if t == nil || t.feed == nil {
		return false
	}
	select {
	case t.feed.wake <- struct{}{}:
	default:
	}
	return true
}
