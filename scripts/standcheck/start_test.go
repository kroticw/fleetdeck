package main

import (
	"strings"
	"testing"
)

func TestTheStartScreenIsHeldToItsFleetsAndCounts(t *testing.T) {
	good := `{"fleets":[{"name":"stand","sessions":7,"waiting":1,"deletable":false},{"name":"other","sessions":5,"waiting":0,"deletable":true}],"newButton":"Start a fleet","offline":false,"shown":true,"width":1000,"height":700}`
	log := "x\n" + startPrefix + `{"fleets":[],"shown":true,"width":1,"height":1}` + "\n" + startPrefix + good + "\n"
	if p := startCheck(log, []string{"stand", "other"}); len(p) != 0 {
		t.Fatalf("a good screen: %q", p)
	}
	if p := startCheck("nothing\n", []string{"stand"}); len(p) != 1 || !strings.Contains(p[0], "never reported") {
		t.Fatalf("no report: %q", p)
	}
	bad := startPrefix + `{"fleets":[{"name":"other","sessions":0,"deletable":false},{"name":"stand","sessions":3,"deletable":false}],"newButton":"","offline":true,"shown":false}`
	p := strings.Join(startCheck(bad, []string{"stand", "other"}), "\n")
	for _, want := range []string{"not on screen", "not answering", "no new fleet", "offers stand for deletion: false", "counts 0 sessions", `lists ["other" "stand"]`} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q in:\n%s", want, p)
		}
	}
}
