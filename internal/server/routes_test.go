package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The panel serves the app and nothing else: "/" says so in one line, and a
// path that is not a route -- the browser mode's pages and files among them --
// is the mux's plain 404.
func TestThePanelServesNoPages(t *testing.T) {
	d, _ := testDeps()
	h := New(d)
	for _, target := range []string{"/", "/?fleet=work"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != panelRootNote {
			t.Errorf("%s: want 200 %q, got %d %q", target, panelRootNote, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("%s: Content-Type = %q, want text/plain", target, ct)
		}
	}
	for _, target := range []string{"/index.html", "/start.html", "/setup.html", "/app.css", "/js/main.js", "/vendor/xterm.js", "/nope"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: want 404, got %d", target, rec.Code)
		}
	}
}

// appRoutes is every request the app makes of a set-up panel: macos/ (the
// Swift client, PanelAPI.swift and its neighbours) and cmd/fleetdeck-window.
// Path parameters are stand-ins. TestTheAppsRoutesAreRegistered keeps the
// panel from losing one; TestTheSwiftClientCallsNoUnlistedRoute keeps this
// list from falling behind the client.
var appRoutes = []struct{ method, path string }{
	{"GET", "/api/snapshot"},
	{"POST", "/api/team"},
	{"GET", "/api/codex/external"},
	{"GET", "/api/codex/external/r/history"},
	{"POST", "/api/codex/external/r/connect"},
	{"POST", "/api/transfers/preview"},
	{"POST", "/api/transfers/t/actions"},
	{"GET", "/api/transfers/t"},
	{"GET", "/ws"},
	{"GET", "/ws/sessions/s/chat"},
	{"GET", "/ws/cards/c/team"},
	{"GET", "/api/terminal-token"},
	{"POST", "/api/sessions"},
	{"POST", "/api/sessions/s/resume"},
	{"PATCH", "/api/sessions/s/label"},
	{"GET", "/api/sessions/s/cards"},
	{"GET", "/api/sessions/s/conversation"},
	{"POST", "/api/sessions/s/conversation"},
	{"GET", "/api/sessions/s/conversation/items/i/output"},
	{"POST", "/api/sessions/s/view"},
	{"POST", "/api/sessions/s/queue"},
	{"GET", "/api/sessions/s/files"},
	{"GET", "/api/sessions/s/requests"},
	{"POST", "/api/sessions/s/requests/respond"},
	{"GET", "/api/sessions/s/pty"},
	{"POST", "/api/cards"},
	{"PATCH", "/api/cards"},
	{"GET", "/api/cards/body"},
	{"POST", "/api/board/commits/retry"},
	{"GET", "/api/review"},
	{"GET", "/api/review/lines"},
	{"POST", "/api/review/comments"},
	{"PATCH", "/api/review/comments"},
	{"DELETE", "/api/review/comments"},
	{"POST", "/api/review/resolve"},
	{"POST", "/api/review/send"},
	{"POST", "/api/review/notify"},
	{"POST", "/api/pick-directory"},
	{"GET", "/api/repos"},
	{"POST", "/api/domains"},
	{"PATCH", "/api/domains/d"},
	{"DELETE", "/api/domains/d"},
	{"POST", "/api/domains/d/repos"},
	{"DELETE", "/api/domains/d/repos"},
	{"GET", "/api/attachments"},
	{"POST", "/api/fleets"},
	{"DELETE", "/api/fleets/f"},
	{"GET", "/api/docs"},
	{"GET", "/api/docs/content"},
	{"GET", "/api/settings"},
	{"PATCH", "/api/settings"},
	{"GET", "/api/orchestrator"},
	{"POST", "/api/orchestrator"},
	{"POST", "/api/handover"},
}

func TestTheAppsRoutesAreRegistered(t *testing.T) {
	d, _ := testDeps()
	mux := d.routes()
	for _, r := range appRoutes {
		if _, pattern := mux.Handler(httptest.NewRequest(r.method, r.path, nil)); pattern == "" {
			t.Errorf("%s %s: the app calls it and the panel has no such route", r.method, r.path)
		}
	}
}

// The setup wizard's two calls, on a panel that is not set up yet.
func TestTheSetupWizardsRoutesAreRegistered(t *testing.T) {
	sd, _ := setupDeps()
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		code, _ := serveSetup(sd, setupDo(sd, method, "/api/setup", `{"path":"/srv/fleet"}`))
		if code == http.StatusNotFound || code == http.StatusMethodNotAllowed {
			t.Errorf("%s /api/setup: got %d", method, code)
		}
	}
}

// Every "/api/..." or "/ws" path written out in the Swift client must be the
// start of a route in appRoutes (or the setup wizard's /api/setup), so a call
// added to the client without a line here fails instead of passing unchecked.
// A path built from parts (SessionList.swift's session(_:_:)) is listed above
// by hand.
func TestTheSwiftClientCallsNoUnlistedRoute(t *testing.T) {
	root := filepath.Join("..", "..", "macos", "Sources")
	literal := regexp.MustCompile(`/(?:api/[a-z][a-z0-9/-]*|ws\b)`)
	seen := 0
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".swift") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range literal.FindAllString(string(src), -1) {
			seen++
			if !listed(m) {
				t.Errorf("%s names %s, which appRoutes does not list", path, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Fatalf("no API path found under %s: this check would pass vacuously", root)
	}
}

func listed(prefix string) bool {
	if prefix == "/api/setup" {
		return true
	}
	for _, r := range appRoutes {
		if strings.HasPrefix(r.path, prefix) {
			return true
		}
	}
	return false
}
