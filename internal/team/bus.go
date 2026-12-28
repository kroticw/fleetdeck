package team

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMaxParallel       = 3
	DefaultMaxAutonomousHops = 6
	MaxBusMessagesPerCard    = 200
)

var (
	ErrParallelBudgetExceeded = errors.New("parallel helper limit reached for this card")
	ErrHopBudgetExceeded      = errors.New("autonomous team hop budget reached; waiting for operator")
	ErrInvalidRole            = errors.New("invalid participant role")
	ErrInvalidHandle          = errors.New("invalid participant handle")
	ErrReadOnlyParticipant    = errors.New("read-only participant has no changes to integrate")

	handlePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)
)

// BusMessage is one multi-turn event on a card's shared Team Bus.
type BusMessage struct {
	ID        string   `json:"id"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	Kind      string   `json:"kind"`
	Text      string   `json:"text"`
	Mentions  []string `json:"mentions,omitempty"`
	CreatedAt string   `json:"createdAt"`
}

// NormalizeRole validates and defaults a Card Team participant role.
func NormalizeRole(raw string) (string, error) {
	role := strings.ToLower(strings.TrimSpace(raw))
	if role == "" {
		return "implementer", nil
	}
	switch role {
	case "implementer", "tester", "reviewer", "researcher":
		return role, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidRole, raw)
	}
}

// IsReadOnlyRole reports whether a participant role must run without file-write tools.
func IsReadOnlyRole(role string) bool {
	return role == "reviewer" || role == "researcher"
}

func roleHandlePrefix(role string) string {
	switch role {
	case "reviewer":
		return "rev"
	case "researcher":
		return "res"
	case "tester":
		return "test"
	default:
		return "impl"
	}
}

// AssignHandle validates a requested handle or generates the next unique handle
// (such as impl-1, rev-1, test-1, res-1) among existing jobs on the card.
func AssignHandle(requested, role string, jobs []Job) (string, error) {
	taken := make(map[string]bool, len(jobs)+3)
	taken["lead"] = true
	taken["team"] = true
	taken["operator"] = true
	for _, j := range jobs {
		if j.Handle != "" {
			taken[j.Handle] = true
		}
	}
	clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(requested)), "@")
	if clean != "" {
		if !handlePattern.MatchString(clean) || taken[clean] {
			return "", fmt.Errorf("%w: %q", ErrInvalidHandle, requested)
		}
		return clean, nil
	}
	prefix := roleHandlePrefix(role)
	for n := 1; n < 1000; n++ {
		candidate := prefix + "-" + strconv.Itoa(n)
		if !taken[candidate] {
			return candidate, nil
		}
	}
	return "", ErrInvalidHandle
}

func normalizeTargetHandle(raw string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "@team"
	}
	if !strings.HasPrefix(clean, "@") {
		clean = "@" + clean
	}
	return clean
}

func newBusMessage(from, to, kind, text string) BusMessage {
	return BusMessage{
		ID:        rand.Text(),
		From:      normalizeTargetHandle(from),
		To:        normalizeTargetHandle(to),
		Kind:      kind,
		Text:      text,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func appendBusMessage(msgs []BusMessage, msg BusMessage) []BusMessage {
	msgs = append(msgs, msg)
	if len(msgs) > MaxBusMessagesPerCard {
		msgs = slices.Clone(msgs[len(msgs)-MaxBusMessagesPerCard:])
	}
	return msgs
}

// FindJob resolves a participant job by either exact Job.ID or @handle.
func FindJob(jobs []Job, idOrHandle string) (int, bool) {
	needle := strings.TrimSpace(idOrHandle)
	if needle == "" {
		return -1, false
	}
	handle := strings.TrimPrefix(strings.ToLower(needle), "@")
	for i, j := range jobs {
		if j.ID == needle || (j.Handle != "" && j.Handle == handle) {
			return i, true
		}
	}
	return -1, false
}

func (r Reply) maxParallel() int {
	if r.MaxParallel > 0 {
		return r.MaxParallel
	}
	return DefaultMaxParallel
}

func (r Reply) maxHops() int {
	if r.MaxAutonomousHops > 0 {
		return r.MaxAutonomousHops
	}
	return DefaultMaxAutonomousHops
}

func countActiveJobs(jobs []Job) int {
	n := 0
	for _, j := range jobs {
		if j.State == "starting" || j.State == "running" || j.State == "waiting" {
			n++
		}
	}
	return n
}
