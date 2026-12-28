package chathub

import (
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

const MaxQueuedPerSession = 32

var (
	ErrQueueFull     = errors.New("session queue is full")
	ErrQueueItemGone = errors.New("queued item not found")
)

type queuedEntry struct {
	item   executor.QueuedItem
	action executor.ChatAction
}

type sessionQueue struct {
	paused bool
	items  []queuedEntry
}

// QueueManager manages per-session follow-up queues with automatic pause on
// turn failures, interruptions, or pending human approvals/questions.
type QueueManager struct {
	mu     sync.Mutex
	queues map[string]*sessionQueue
}

func NewQueueManager() *QueueManager {
	return &QueueManager{
		queues: make(map[string]*sessionQueue),
	}
}

func (qm *QueueManager) get(session string) *sessionQueue {
	q := qm.queues[session]
	if q == nil {
		q = &sessionQueue{}
		qm.queues[session] = q
	}
	return q
}

func (qm *QueueManager) Enqueue(session string, action executor.ChatAction) (executor.QueuedItem, error) {
	if strings.TrimSpace(action.Text) == "" && len(action.Images) == 0 {
		return executor.QueuedItem{}, executor.ErrUnsupported
	}
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.get(session)
	if len(q.items) >= MaxQueuedPerSession {
		return executor.QueuedItem{}, ErrQueueFull
	}
	id := action.ClientID
	if id == "" {
		id = rand.Text()
	}
	qi := executor.QueuedItem{
		ID:         id,
		Text:       action.Text,
		Target:     action.Target,
		Mentions:   slices.Clone(action.Mentions),
		ImageCount: len(action.Images),
		CreatedAt:  time.Now().UTC(),
	}
	action.ClientID = id
	q.items = append(q.items, queuedEntry{item: qi, action: action})
	return qi, nil
}

func (qm *QueueManager) Remove(session, itemID string) error {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.queues[session]
	if q == nil {
		return ErrQueueItemGone
	}
	idx := slices.IndexFunc(q.items, func(e queuedEntry) bool { return e.item.ID == itemID })
	if idx < 0 {
		return ErrQueueItemGone
	}
	q.items = slices.Delete(q.items, idx, idx+1)
	if len(q.items) == 0 {
		q.paused = false
	}
	return nil
}

func (qm *QueueManager) Edit(session, itemID, text string) (executor.QueuedItem, error) {
	if strings.TrimSpace(text) == "" {
		return executor.QueuedItem{}, executor.ErrUnsupported
	}
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.queues[session]
	if q == nil {
		return executor.QueuedItem{}, ErrQueueItemGone
	}
	idx := slices.IndexFunc(q.items, func(e queuedEntry) bool { return e.item.ID == itemID })
	if idx < 0 {
		return executor.QueuedItem{}, ErrQueueItemGone
	}
	q.items[idx].item.Text = text
	q.items[idx].action.Text = text
	return q.items[idx].item, nil
}

func (qm *QueueManager) Pause(session string) {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.queues[session]
	if q != nil && len(q.items) > 0 {
		q.paused = true
	}
}

func (qm *QueueManager) Resume(session string) {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	if q := qm.queues[session]; q != nil {
		q.paused = false
	}
}

func (qm *QueueManager) Clear(session string) {
	qm.mu.Lock()
	defer qm.mu.Unlock()
	delete(qm.queues, session)
}

func (qm *QueueManager) Snapshot(session string) ([]executor.QueuedItem, bool) {
	if qm == nil {
		return nil, false
	}
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.queues[session]
	if q == nil || len(q.items) == 0 {
		return nil, false
	}
	out := make([]executor.QueuedItem, len(q.items))
	for i, e := range q.items {
		out[i] = e.item
	}
	return out, q.paused
}

// PopNextIfReady enforces queue safety rules: if the session has pending human
// requests or ended its previous turn with an error/interruption, any non-empty
// queue pauses instead of auto-sending. When idle, unpaused, and free of pending
// requests, it pops and returns the oldest queued action.
func (qm *QueueManager) PopNextIfReady(session string, isIdle, hasPendingRequests, hadTurnError bool) (executor.ChatAction, bool) {
	if qm == nil {
		return executor.ChatAction{}, false
	}
	qm.mu.Lock()
	defer qm.mu.Unlock()
	q := qm.queues[session]
	if q == nil || len(q.items) == 0 {
		return executor.ChatAction{}, false
	}
	if hasPendingRequests || hadTurnError {
		q.paused = true
		return executor.ChatAction{}, false
	}
	if !isIdle || q.paused {
		return executor.ChatAction{}, false
	}
	head := q.items[0]
	q.items = q.items[1:]
	return head.action, true
}
