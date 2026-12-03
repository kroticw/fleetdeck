package domains

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	home := t.TempDir()
	s, err := Open(filepath.Join(t.TempDir(), "domains.json"), home)
	if err != nil {
		t.Fatal(err)
	}
	return s, home
}

func names(list []Domain) []string {
	out := []string{}
	for _, d := range list {
		out = append(out, d.Name)
	}
	return out
}

func TestOpenWithNoFileHasNoDomains(t *testing.T) {
	s, _ := newStore(t)
	if got := s.List(); len(got) != 0 {
		t.Fatalf("a panel nobody made a domain on has none, got %v", got)
	}
}

func TestCreateNormalizesAndPersists(t *testing.T) {
	s, home := newStore(t)
	if err := s.Create(Domain{Name: " VPN ", Dir: "~/vpn/", Repos: []string{"~/vpn/ksh-client", "vpn/ksh-client", "vpn/docs"}}); err != nil {
		t.Fatal(err)
	}
	want := []Domain{{Name: "VPN", Dir: "vpn", Repos: []string{"vpn/docs", "vpn/ksh-client"}}}
	if got := s.List(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	again, err := Open(s.path, home)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.List(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the file must hold what was created: got %+v", got)
	}
}

func TestCreateRefusesWhatCannotBeToldApart(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Create(Domain{Name: "VPN", Repos: []string{"vpn/a"}}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []Domain{
		{Name: ""},
		{Name: "vpn"},
		{Name: "two\nlines"},
		{Name: "Other", Repos: []string{"vpn/a"}},
		{Name: "Other", Repos: []string{"/etc"}},
		{Name: "Other", Dir: "../out"},
	} {
		if err := s.Create(d); err == nil {
			t.Errorf("created %+v; it must be refused", d)
		}
	}
	if got := names(s.List()); !reflect.DeepEqual(got, []string{"VPN"}) {
		t.Fatalf("a refused domain must leave the list as it was, got %v", got)
	}
}

func TestAddRepoMovesItFromAnotherDomain(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Create(Domain{Name: "Homelab", Repos: []string{"homelab/infra", "freshman/k8s"}})
	_ = s.Create(Domain{Name: "Freshman"})
	if err := s.AddRepo("Freshman", "freshman/k8s"); err != nil {
		t.Fatal(err)
	}
	got := s.List()
	if !reflect.DeepEqual(got[0].Repos, []string{"freshman/k8s"}) || !reflect.DeepEqual(got[1].Repos, []string{"homelab/infra"}) {
		t.Fatalf("a repository is in one domain at a time: %+v", got)
	}
	if err := s.AddRepo("Nope", "x/y"); err == nil {
		t.Fatal("no domain by that name: refused")
	}
}

func TestRemoveRepoAndDelete(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Create(Domain{Name: "VPN", Repos: []string{"vpn/a", "vpn/b"}})
	if err := s.RemoveRepo("VPN", "vpn/a"); err != nil {
		t.Fatal(err)
	}
	if got := s.List()[0].Repos; !reflect.DeepEqual(got, []string{"vpn/b"}) {
		t.Fatalf("got %v", got)
	}
	if err := s.Delete("VPN"); err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != 0 {
		t.Fatal("deleted")
	}
	if err := s.Delete("VPN"); err == nil {
		t.Fatal("deleting what is not there is refused")
	}
}

func TestRenameKeepsTheDomainsRepositories(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Create(Domain{Name: "VPN", Dir: "vpn", Repos: []string{"vpn/a"}})
	_ = s.Create(Domain{Name: "Home"})
	if err := s.Rename("VPN", " Сеть "); err != nil {
		t.Fatal(err)
	}
	want := []Domain{{Name: "Home"}, {Name: "Сеть", Dir: "vpn", Repos: []string{"vpn/a"}}}
	if got := s.List(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if err := s.Rename("Сеть", "home"); err == nil {
		t.Fatal("a name another domain has is refused")
	}
	if err := s.Rename("Nope", "x"); err == nil {
		t.Fatal("no domain by that name: refused")
	}
}

func TestListIsACopy(t *testing.T) {
	s, _ := newStore(t)
	_ = s.Create(Domain{Name: "VPN", Repos: []string{"vpn/a"}})
	s.List()[0].Repos[0] = "changed"
	if s.List()[0].Repos[0] != "vpn/a" {
		t.Fatal("a caller must not reach into the store")
	}
}

func TestReposIn(t *testing.T) {
	s, home := newStore(t)
	for _, d := range []string{"vpn/a/.git", "vpn/b/.git", "vpn/notes", "solo/.git", "vpn/.hidden/.git"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "vpn/notes/.git"), []byte("gitdir: x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReposIn("~/vpn")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"vpn/a", "vpn/b", "vpn/notes"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got, _ := s.ReposIn("solo"); !reflect.DeepEqual(got, []string{"solo"}) {
		t.Fatalf("a directory that is a repository offers itself: %v", got)
	}
	if _, err := s.ReposIn("../etc"); err == nil || !strings.Contains(err.Error(), "home") {
		t.Fatalf("outside home is refused, got %v", err)
	}
}
