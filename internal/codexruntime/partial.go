package codexruntime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// A separate private file keeps interrupted answers out of the size-limited
// launch and delivery journal. Provider IDs are never used as path components.
func partialName(key executor.Key, thread, turn string) string {
	return fmt.Sprintf("partial-%x.reply", sha256.Sum256([]byte(string(key)+"\x00"+thread+"\x00"+turn)))
}

type partialReply struct{ ID, Text string }

func (o *Owner) savePartial(thread, turn string, entry executor.Entry) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || thread == "" || turn == "" || entry.Role != "assistant" || entry.ID == "" {
		return ErrInvalidRecord
	}
	data, err := json.Marshal(partialReply{entry.ID, executor.RedactSecrets(entry.Text)})
	if err != nil || len(data)+1 > maxRecordSize {
		return ErrInvalidRecord
	}
	return o.store.writePrivate(partialName(o.key, thread, turn), data)
}

// Partial returns only visible assistant text for the exact session and turn.
// Missing or corrupt supplemental data must not block the provider's history.
func (s *Store) Partial(r Record, turn string) (executor.Entry, bool) {
	var empty executor.Entry
	if s == nil || turn == "" || r.ThreadID == "" || r.Key == "" {
		return empty, false
	}
	f, err := s.openPrivate(partialName(r.Key, r.ThreadID, turn), os.O_RDONLY)
	if err != nil {
		return empty, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxRecordSize+1))
	var p partialReply
	if err != nil || len(data) > maxRecordSize || json.Unmarshal(data, &p) != nil || p.ID == "" || p.Text == "" {
		return empty, false
	}
	return executor.Entry{ID: p.ID, Text: p.Text, Role: "assistant", Delivery: "interrupted"}, true
}

func mergePartial(entries []executor.Entry, from int, partial executor.Entry) []executor.Entry {
	for i := len(entries) - 1; i >= from; i-- {
		e := entries[i]
		if e.Role != "assistant" {
			continue
		}
		if e.ID == partial.ID {
			if strings.HasPrefix(partial.Text, e.Text) {
				entries[i] = partial
			}
			return entries
		}
		if strings.HasPrefix(e.Text, partial.Text) {
			return entries
		}
	}
	return append(entries, partial)
}
