package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/orchestrator"
)

func TestTransferPreviewIsConfinedToTheActiveCardsDirectory(t *testing.T) {
	d, _ := testDeps()
	d.BoardDir = t.TempDir()
	called := 0
	d.Transfer = func(_ context.Context, id string, r orchestrator.TransferRequest) (orchestrator.TransferView, error) {
		called++
		if id != "" || filepath.Base(r.Card) != "T-001.md" {
			t.Fatal("wrong preview")
		}
		return orchestrator.TransferView{ID: "fresh", State: "preview"}, nil
	}
	for _, path := range []string{"../cards/T-001.md", "README.md", "archive/T-001.md", "cards/a.txt", "cards/sub/T-001.md", "cards/T-001.md"} {
		rec := do(d, http.MethodPost, "/api/transfers/preview", `{"kind":"card","card":"`+path+`","executor":"codex"}`)
		if path == "cards/T-001.md" {
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "fresh") {
				t.Fatal(rec.Code, rec.Body.String())
			}
		} else if rec.Code != 403 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	if called != 1 {
		t.Fatal(called)
	}
}

func TestExternalBrowsingCannotTurnIntoConnect(t *testing.T) {
	d, _ := testDeps()
	visits := 0
	d.External = func(_ context.Context, ref, cursor string) (any, error) {
		visits++
		if ref != "opaque" || cursor != "older" {
			t.Fatal("missing cursor")
		}
		return []string{}, nil
	}
	got := do(d, http.MethodGet, "/api/codex/external/opaque/history?cursor=older", "")
	if got.Code != 200 || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(got.Code)
	}
	got = do(d, http.MethodPost, "/api/codex/external/opaque/connect", "{}")
	if got.Code != 409 || !strings.Contains(got.Body.String(), "ownership_unverified") || visits != 1 {
		t.Fatal(got.Code, visits)
	}
}

func TestCodexLibraryIsOptInAndStillReadOnly(t *testing.T) {
	d, _ := testDeps()
	d.External = func(context.Context, string, string) (any, error) { return []string{"external"}, nil }
	d.CodexLibrary = func(context.Context, string, string) (any, error) { return []string{"both"}, nil }
	for path, want := range map[string]string{"": "external", "?scope=all": "both", "/opaque/history?scope=all": "both"} {
		rec := do(d, http.MethodGet, "/api/codex/external"+path, "")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Fatal(path, rec.Code, rec.Body.String())
		}
	}
	if got := do(d, http.MethodPost, "/api/codex/external/opaque/connect?scope=all", "{}"); got.Code != 409 {
		t.Fatal(got.Code)
	}
}
