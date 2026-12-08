//go:build darwin

package main

import (
	"strings"
	"testing"
)

func TestTheHostScriptNamesTheSurfaceAndGlassAtVersionOne(t *testing.T) {
	js := hostScript(glassModeGlass)
	for _, want := range []string{`version:1`, `surface:"board"`, `glass:"glass"`, `nativeBoard:true`, `receive:function`} {
		if !strings.Contains(js, want) {
			t.Fatalf("script lacks %s:\n%s", want, js)
		}
	}
}

func TestTheHostScriptLeavesAnExistingHostAlone(t *testing.T) {
	if !strings.HasPrefix(hostScript(glassModeGlass), "(function(){if(window.fleetdeckHost)return;") {
		t.Fatal("a second injection must not replace the host a page already wired")
	}
}

// A stand's frame with the new card form open is taken without a press: the
// host object says so on a stand, and never in a person's window.
func TestTheHostScriptAsksForTheNewCardFormOnlyOnAStandThatOpensIt(t *testing.T) {
	defer func(stand bool, open string) { hostOnStand, hostStandOpen = stand, open }(hostOnStand, hostStandOpen)
	for _, c := range []struct {
		stand bool
		open  string
		want  bool
	}{
		{stand: true, open: "newcard", want: true},
		{stand: true, open: "", want: false},
		{stand: false, open: "newcard", want: false},
	} {
		hostOnStand, hostStandOpen = c.stand, c.open
		got := strings.Contains(hostScript(glassModeGlass), `host.standOpen="newcard";`)
		if got != c.want {
			t.Errorf("stand %v, open %q: the script asks for the form: %v, want %v", c.stand, c.open, got, c.want)
		}
	}
}
