package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/state"
)

// A client that only names cards — the native session list — asks for their
// heads alone: the bodies are most of a snapshot's weight, and it is pushed
// every second. The snapshot the panel shares with every other client keeps
// its bodies.
func TestCardHeadsLeaveTheBodiesOut(t *testing.T) {
	shared := state.Snapshot{Cards: []board.Card{{Path: "/b/c.md", ID: "T-1", Title: "A card", Body: "a long body", Links: []string{"x"}}}}
	d, _ := testDeps()
	d.Snapshot = func() state.Snapshot { return shared }

	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/snapshot?cards=heads", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got state.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	c := got.Cards[0]
	if c.Path != "/b/c.md" || c.ID != "T-1" || c.Title != "A card" {
		t.Errorf("the head lost its path, id or title: %+v", c)
	}
	if c.Body != "" {
		t.Errorf("cards=heads still carries the body: %+v", c)
	}
	// Links stay: they are short, and a native card sheet lists the cards
	// that link to the one it shows from every card's links.
	if len(c.Links) != 1 || c.Links[0] != "x" {
		t.Errorf("cards=heads lost the links: %+v", c)
	}
	if shared.Cards[0].Body != "a long body" {
		t.Error("cards=heads emptied the snapshot every client shares")
	}

	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/snapshot", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Cards[0].Body != "a long body" {
		t.Error("a snapshot asked for without cards=heads lost its bodies")
	}
}

// The native card sheet reads its card's body on its own, from the board the
// fleet's snapshot holds: the snapshot it streams carries heads alone.
func TestACardsBodyIsReadFromTheFleetsBoard(t *testing.T) {
	d, _ := testDeps()
	d.Snapshot = func() state.Snapshot {
		return state.Snapshot{Cards: []board.Card{{Path: "/b/cards/c.md", Body: "the body"}}}
	}
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/cards/body?path=/b/cards/c.md", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got struct{ Body string }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Body != "the body" {
		t.Fatalf("body %q (%v)", got.Body, err)
	}
	// A path that is not a card of this board is not read, whatever the file.
	rec = httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/cards/body?path=/etc/passwd", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a path that is no card: status %d, want 404", rec.Code)
	}
}
