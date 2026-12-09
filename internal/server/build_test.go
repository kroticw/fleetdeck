package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kroticw/fleetdeck/internal/buildinfo"
)

// The app learns which panel answers it from the build stamped on every
// snapshot, on the HTTP route and on the socket alike.

const testRevision = "24d0c7a657ebdf751972b6963b7039d5f4c10eb5"

func TestSnapshotCarriesTheBuild(t *testing.T) {
	d, _ := testDeps()
	d.Build = &buildinfo.Fingerprint{Revision: testRevision}
	rec := httptest.NewRecorder()
	New(d).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/snapshot", nil))
	var snap struct {
		Build *buildinfo.Fingerprint `json:"build"`
		Cards []json.RawMessage      `json:"cards"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Build == nil || snap.Build.Revision != testRevision {
		t.Fatalf("snapshot build = %+v, want revision %s", snap.Build, testRevision)
	}
	// Stamping the build must not cost the snapshot what it already carried.
	if len(snap.Cards) != 1 {
		t.Fatalf("the snapshot lost its cards: %s", rec.Body.String())
	}
}

// The socket is where an app open for hours learns that the panel under it
// has changed; the HTTP route is only its first load.
func TestWebSocketPushCarriesTheBuild(t *testing.T) {
	d := wsDeps()
	d.Build = &buildinfo.Fingerprint{Revision: testRevision}
	d.interval = 10 * time.Second
	url, _ := wsServer(t, d)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url+"/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()

	snap := readSnapshot(ctx, t, conn)
	if snap.Build == nil || snap.Build.Revision != testRevision {
		t.Fatalf("pushed build = %+v, want revision %s", snap.Build, testRevision)
	}
}
