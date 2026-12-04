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
	if c.Body != "" || len(c.Links) != 0 {
		t.Errorf("cards=heads still carries the body: %+v", c)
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
