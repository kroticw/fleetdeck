package codexruntime

import (
	"bufio"
	"context"
	"net"
	"time"
)

// A watch only invalidates cached state. It has no terminal lease, never
// answers provider requests and carries no conversation content.
type chatWatch struct {
	owner   *observer
	changed chan struct{}
}

func (o *observer) watchChat() *chatWatch {
	w := &chatWatch{owner: o, changed: make(chan struct{}, 1)}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.chatWatchers == nil {
		o.chatWatchers = make(map[*chatWatch]struct{})
	}
	o.chatWatchers[w] = struct{}{}
	return w
}

func (o *observer) signalChat() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for w := range o.chatWatchers {
		select {
		case w.changed <- struct{}{}:
		default:
		}
	}
}

func (w *chatWatch) Close() error {
	w.owner.mu.Lock()
	defer w.owner.mu.Unlock()
	delete(w.owner.chatWatchers, w)
	return nil
}

func (w *chatWatch) stream(ctx context.Context, conn net.Conn, r *bufio.Reader) error {
	defer func() { _ = w.Close() }()
	gone := make(chan struct{})
	go func() { _, _ = r.ReadByte(); close(gone) }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-gone:
			return nil
		case <-w.changed:
			if err := conn.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
				return err
			}
			if err := writeFrame(conn, struct{}{}); err != nil {
				return err
			}
		}
	}
}

// WatchChat notifies the panel on provider changes until the caller leaves.
// The first notification also closes the gap between snapshot and subscribe.
func (c Client) WatchChat(ctx context.Context, changed func()) error {
	conn, r, err := c.open(ctx, "chat.watch", nil, nil)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	changed()
	for {
		var signal struct{}
		if err = readFrame(r, &signal); err != nil {
			return err
		}
		changed()
	}
}
