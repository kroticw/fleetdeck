package main

import (
	"strings"
	"testing"
)

func TestTheWizardIsHeldToItsFolderStep(t *testing.T) {
	good := `{"step":"folder","title":"Set up fleetdeck","path":"/Users/runner/fleetdeck","chooseButton":"Choose…","createButton":"Create","error":"","shown":true,"width":1000,"height":700}`
	log := "x\n" + wizardPrefix + `{"step":"loading","shown":true,"width":1,"height":1}` + "\n" + wizardPrefix + good + "\n"
	if p := wizardCheck(log, "folder"); len(p) != 0 {
		t.Fatalf("a good wizard: %q", p)
	}
	if p := wizardCheck("nothing\n", "folder"); len(p) != 1 || !strings.Contains(p[0], "never reported") {
		t.Fatalf("no report: %q", p)
	}
	bad := wizardPrefix + `{"step":"loading","title":"","path":"","chooseButton":"","createButton":"Create","error":"boom","shown":false}`
	p := strings.Join(wizardCheck(bad, "folder"), "\n")
	for _, want := range []string{"not on screen", `"loading" step`, "no title", `says "boom"`, "proposes no folder", "want both a chooser"} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q in:\n%s", want, p)
		}
	}
}
