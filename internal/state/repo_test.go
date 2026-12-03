package state

import (
	"testing"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/daemon"
)

// TestLinkCarriesTheCardsRepo pins that a session takes its repository from
// the card that names it: the operator wrote it there, and it is the only
// source that knows where a session started in the home directory works.
func TestLinkCarriesTheCardsRepo(t *testing.T) {
	sessions := []daemon.Session{{Short: "aaaa0001"}, {Short: "aaaa0002"}, {Short: "aaaa0003"}, {Short: "aaaa0004"}}
	cards := []board.Card{
		{Path: "/board/one.md", Session: "aaaa0001", Repo: "~/vpn/ksh-client/"},
		{Path: "/board/two.md", Session: "aaaa0002", Repo: "~"},
		{Path: "/board/three.md", Session: "aaaa0003", Repo: "/etc"},
	}
	views := Link(sessions, cards)
	want := []string{"vpn/ksh-client", "", "", ""}
	for i, v := range views {
		if v.Repo != want[i] {
			t.Errorf("session %s: repo = %q, want %q", v.Short, v.Repo, want[i])
		}
	}
}
