// Package chathub provides sequenced WebSocket event fan-out with ring-buffered
// replay, per-session follow-up message queues, and bounded worktree file search.
package chathub

import (
	"slices"
	"sync"

	"github.com/kroticw/fleetdeck/internal/executor"
)

const ringCapacity = 256

// Event is one sequenced frame streamed over /ws/sessions/{id}/chat or /ws/cards/{cardId}/team.
type Event struct {
	Updates  []Update                  `json:"updates,omitempty"`
	Next     string                    `json:"next,omitempty"`
	Seq      uint64                    `json:"seq"`
	Kind     string                    `json:"kind"`
	Session  string                    `json:"session,omitempty"`
	CardID   string                    `json:"cardId,omitempty"`
	Entry    *executor.Entry           `json:"entry,omitempty"`
	ItemID   string                    `json:"itemId,omitempty"`
	Delta    string                    `json:"delta,omitempty"`
	Entries  []executor.Entry          `json:"entries,omitempty"`
	Controls *executor.ChatControls    `json:"controls,omitempty"`
	Requests []executor.PendingRequest `json:"requests,omitempty"`
	Queue    []executor.QueuedItem     `json:"queue,omitempty"`
	Paused   bool                      `json:"queuePaused,omitempty"`
	ViewMode string                    `json:"viewMode,omitempty"`
	Team     any                       `json:"team,omitempty"`
}

type subscriber struct {
	ch chan Event
}

type topicState struct {
	feed *sharedFeed
	seq  uint64
	ring []Event
	subs map[*subscriber]struct{}
}

// Broker fans out sequenced events per topic with a 256-event replay buffer.
type Broker struct {
	mu     sync.Mutex
	topics map[string]*topicState
}

func NewBroker() *Broker {
	return &Broker{
		topics: make(map[string]*topicState),
	}
}

func SessionTopic(key string) string {
	return "session:" + key
}

func TeamTopic(fleet, cardID string) string {
	return "team:" + fleet + ":" + cardID
}

func (b *Broker) getOrCreate(topic string) *topicState {
	ts := b.topics[topic]
	if ts == nil {
		ts = &topicState{
			ring: make([]Event, 0, ringCapacity),
			subs: make(map[*subscriber]struct{}),
		}
		b.topics[topic] = ts
	}
	return ts
}

// CurrentSeq returns the latest sequence number published on topic.
func (b *Broker) CurrentSeq(topic string) uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ts := b.topics[topic]; ts != nil {
		return ts.seq
	}
	return 0
}

// Publish stamps the next monotonic sequence number onto ev, appends it to the
// topic ring buffer, and pushes it to active subscribers without blocking.
func (b *Broker) Publish(topic string, ev Event) uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	ts := b.getOrCreate(topic)
	ts.seq++
	ev.Seq = ts.seq
	if len(ts.ring) >= ringCapacity {
		copy(ts.ring, ts.ring[1:])
		ts.ring[len(ts.ring)-1] = ev
	} else {
		ts.ring = append(ts.ring, ev)
	}
	// Sequence assignment and non-blocking delivery must remain ordered
	// across concurrent producers.
	defer b.mu.Unlock()
	for sub := range ts.subs {
		select {
		case sub.ch <- ev:
		default:
			// Slow reader falls behind; drop oldest buffered item so it notices a seq gap or stays live.
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- ev:
			default:
			}
		}
	}
	return ev.Seq
}

// Subscribe registers a live stream for topic. When afterSeq > 0 and all events
// newer than afterSeq remain in the ring buffer, replay holds them and needSnapshot
// is false; otherwise needSnapshot is true and curSeq reports the current head seq.
func (b *Broker) Subscribe(topic string, afterSeq uint64) (replay []Event, curSeq uint64, needSnapshot bool, stream <-chan Event, cancel func()) {
	b.mu.Lock()
	ts := b.getOrCreate(topic)
	curSeq = ts.seq
	sub := &subscriber{ch: make(chan Event, 128)}
	ts.subs[sub] = struct{}{}

	switch {
	case afterSeq == 0:
		needSnapshot = true
	case afterSeq > ts.seq:
		needSnapshot = true
	case afterSeq == ts.seq:
		needSnapshot = false
	default:
		if len(ts.ring) == 0 || ts.ring[0].Seq > afterSeq+1 {
			needSnapshot = true
		} else {
			idx := slices.IndexFunc(ts.ring, func(e Event) bool { return e.Seq > afterSeq })
			if idx >= 0 {
				replay = slices.Clone(ts.ring[idx:])
			}
		}
	}
	b.mu.Unlock()

	var once sync.Once
	cancel = func() {
		once.Do(func() {
			b.mu.Lock()
			if t := b.topics[topic]; t != nil {
				delete(t.subs, sub)
			}
			b.mu.Unlock()
		})
	}
	return replay, curSeq, needSnapshot, sub.ch, cancel
}
