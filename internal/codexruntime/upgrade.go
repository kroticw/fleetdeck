package codexruntime

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// The store and normal RPC frames are still v1. Old servers ignore the
// additional hello field and old replies decode to zero.
const chatVersion = 1

type helloReply struct {
	ChatWatch   bool `json:"chatWatch,omitempty"`
	Version     int  `json:"version"`
	ChatVersion int  `json:"chatVersion"`
}

var ErrLegacyChat = errors.New("legacy Codex runtime supports text only")

// Chat chooses the method before sending. Never retry an ambiguous write.
func (c Client) Chat(ctx context.Context, q executor.ChatAction) error {
	if c.ChatVersion >= chatVersion {
		return c.Call(ctx, "chat.action", q, nil)
	}
	if q.Interrupt || q.Mode != "" || q.Model != "" || q.Effort != "" || q.Permission != "" || len(q.Images) != 0 || len(q.Mentions) != 0 || q.Target != "" || strings.HasPrefix(strings.TrimSpace(q.Text), "/") {
		return ErrLegacyChat
	}
	if q.ClientID == "" {
		q.ClientID = rand.Text()
	}
	var receipt executor.Receipt
	err := c.Call(ctx, "send", map[string]string{"text": q.Text, "operationId": q.ClientID}, &receipt)
	if err != nil {
		return err
	}
	switch receipt.State {
	case executor.Accepted:
		return nil
	case executor.Failed:
		return executor.ErrConflict
	default:
		return executor.ErrDeliveryUnknown
	}
}

// An old runtime cannot atomically hand off an active terminal. Check the
// observed state, unanswered requests and native turns before retiring just
// the transport. Unlike stop and transfer.stop, shutdown never interrupts a
// turn or cleans background processes.
func (c Client) retireIfIdle(ctx context.Context) (bool, error) {
	if c.ChatVersion != 0 || c.Record.ThreadID == "" || c.Record.Lifecycle != "live" {
		return false, nil
	}
	for pass := 0; pass < 2; pass++ {
		var s Status
		if err := c.Call(ctx, "status", nil, &s); err != nil {
			return false, err
		}
		if s.ThreadID != c.Record.ThreadID || s.Lifecycle != "live" || !s.Native || !s.Terminal || s.Activity != "idle" || s.NeedsHuman != executor.No {
			return false, nil
		}
		if pass == 1 {
			break
		}
		var requests []PendingRequest
		if err := c.Call(ctx, "requests", nil, &requests); err != nil || len(requests) != 0 {
			return false, err
		}
		var turns []string
		if err := c.Call(ctx, "transfer.turn", nil, &turns); err != nil || len(turns) != 0 {
			return false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err := c.Call(ctx, "shutdown", nil, nil)
	if err != nil && !errors.Is(err, ErrReplyUnknown) {
		return false, err
	}
	return true, nil
}

// UpgradeIdle keeps the saved key, thread ID, settings and operation journal.
// A lost shutdown acknowledgement is resolved by the owner's final record,
// never by killing a PID or sending the last prompt again.
func (c Client) UpgradeIdle(ctx context.Context, spec StartSpec) (Client, error) {
	if len(spec.Command) == 0 || c.ChatVersion != 0 {
		return Client{}, executor.ErrConflict
	}
	store, err := OpenStore(spec.StateDir)
	if err != nil {
		return Client{}, err
	}
	defer func() { _ = store.Close() }()
	key := c.Record.Key
	saved, err := store.Read(string(key))
	if err != nil {
		return Client{}, err
	}
	if !identityOf(saved).matches(identityOf(c.Record)) || saved.ThreadID != c.Record.ThreadID {
		return Client{}, ErrIdentity
	}
	ready, err := c.retireIfIdle(ctx)
	if err != nil {
		return Client{}, err
	}
	if !ready {
		return Client{}, executor.ErrConflict
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	for {
		current, err := store.Read(string(key))
		if err != nil {
			return Client{}, err
		}
		if current.ThreadID != saved.ThreadID {
			return Client{}, ErrIdentity
		}
		if current.Lifecycle == "stopped" {
			break
		}
		if !identityOf(current).matches(identityOf(saved)) {
			return Client{}, executor.ErrConflict
		}
		select {
		case <-ctx.Done():
			return Client{}, ctx.Err()
		case <-timeout.C:
			return Client{}, executor.ErrUnavailable
		case <-ticker.C:
		}
	}
	next, err := launch(ctx, spec, key, func(r *Record) (Record, error) {
		if r == nil || r.ThreadID != saved.ThreadID || r.Lifecycle != "stopped" || !identityOf(*r).matches(identityOf(saved)) {
			return Record{}, executor.ErrConflict
		}
		return *r, nil
	})
	if err != nil {
		return Client{}, err
	}
	if next.Record.ThreadID != saved.ThreadID || next.ChatVersion == 0 {
		return Client{}, ErrIdentity
	}
	return next, nil
}
