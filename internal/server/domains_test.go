package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/domains"
)

func domainDeps(t *testing.T) (Deps, *domains.Store, string) {
	t.Helper()
	home := t.TempDir()
	store, err := domains.Open(filepath.Join(t.TempDir(), "domains.json"), home)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := testDeps()
	d.Domains = store
	return d, store, home
}

func TestDomainRoutesMakeAndChangeADomain(t *testing.T) {
	t.Parallel()
	d, store, _ := domainDeps(t)
	changed := 0
	d.Changed = func() { changed++ }

	steps := []struct{ method, path, body string }{
		{http.MethodPost, "/api/domains", `{"name":"VPN","dir":"vpn","repos":["vpn/a"]}`},
		{http.MethodPost, "/api/domains/VPN/repos", `{"repo":"vpn/b"}`},
		{http.MethodDelete, "/api/domains/VPN/repos?repo=vpn%2Fa", ``},
		{http.MethodPatch, "/api/domains/VPN", `{"name":"Network"}`},
		{http.MethodPatch, "/api/domains/Network", `{"name":"VPN"}`},
	}
	for _, s := range steps {
		if rec := do(d, s.method, s.path, s.body); rec.Code != http.StatusNoContent {
			t.Fatalf("%s %s: got %d: %s", s.method, s.path, rec.Code, rec.Body.String())
		}
	}
	got := store.List()
	if len(got) != 1 || got[0].Dir != "vpn" || strings.Join(got[0].Repos, ",") != "vpn/b" {
		t.Fatalf("got %+v", got)
	}
	if changed != len(steps) {
		t.Fatalf("every write refreshes the panel: %d of %d", changed, len(steps))
	}
	if rec := do(d, http.MethodDelete, "/api/domains/VPN", ``); rec.Code != http.StatusNoContent || len(store.List()) != 0 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainRoutesSayWhyARequestIsRefused(t *testing.T) {
	t.Parallel()
	d, _, _ := domainDeps(t)
	_ = do(d, http.MethodPost, "/api/domains", `{"name":"VPN"}`)
	rec := do(d, http.MethodPost, "/api/domains", `{"name":"vpn"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "already") {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestReposRouteListsTheReposInADirectory(t *testing.T) {
	t.Parallel()
	d, _, home := domainDeps(t)
	if err := os.MkdirAll(filepath.Join(home, "vpn/a/.git"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := do(d, http.MethodGet, "/api/repos?dir=vpn", ``)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"repos":["vpn/a"]`) {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDomainRoutesWithoutAStoreAreUnavailable(t *testing.T) {
	t.Parallel()
	d, _ := testDeps()
	if rec := do(d, http.MethodPost, "/api/domains", `{"name":"x"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
}
