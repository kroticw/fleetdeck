package board

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCardDependenciesDAGAndBlockedByResolution(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(CardsDir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	p1, err := CreateCard(dir, NewCard{Title: "Base API", Zone: "planned", Executor: "claude"}, day)
	if err != nil {
		t.Fatal(err)
	}
	c1, err := ParseCard(p1)
	if err != nil {
		t.Fatal(err)
	}

	p2, err := CreateCard(dir, NewCard{Title: "Consumer UI", Zone: "planned", Executor: "codex", DependsOn: []string{c1.ID}}, day)
	if err != nil {
		t.Fatal(err)
	}

	// While T-001 is in stage "new", T-002 is blocked by T-001.
	cards, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 2 || len(cards[1].BlockedBy) != 1 || cards[1].BlockedBy[0] != c1.ID {
		t.Fatalf("expected T-002 blocked by %s, got %+v", c1.ID, cards[1])
	}
	if err := CheckCardUnblocked(cards[1]); !errors.Is(err, ErrCardBlockedByDeps) {
		t.Fatalf("expected ErrCardBlockedByDeps, got %v", err)
	}

	// Cycle T-001 -> T-002 -> T-001 must be rejected without modifying T-001.
	if err := SetDependencies(dir, p1, []string{cards[1].ID}, nil); !errors.Is(err, ErrDependencyCycle) {
		t.Fatalf("expected cycle rejection, got %v", err)
	}

	// Moving T-001 to active then done unblocks T-002.
	if err := SetFields(p1, []FieldWrite{{Field: "session", Value: "abcdef12"}, {Field: "stage", Value: "done"}}); err != nil {
		t.Fatal(err)
	}
	cards, err = Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards[1].BlockedBy) != 0 {
		t.Fatalf("expected T-002 unblocked once T-001 is done, got %v", cards[1].BlockedBy)
	}
	if err := CheckCardUnblocked(cards[1]); err != nil {
		t.Fatalf("expected CheckCardUnblocked nil, got %v", err)
	}

	// Unknown dependency is rejected on create.
	if _, err := CreateCard(dir, NewCard{Title: "Bad", Zone: "planned", Executor: "claude", DependsOn: []string{"T-999"}}, day); !errors.Is(err, ErrUnknownDependency) {
		t.Fatalf("expected ErrUnknownDependency, got %v", err)
	}
	_ = filepath.Base(p2)
}
