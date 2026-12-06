//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestASurfaceCallCarriesItsIDBindingAndArgument(t *testing.T) {
	call, err := parseSurfaceCall(`{"id":7,"name":"fleetdeckOpen","args":{"kind":"card","path":"a.md"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if call.ID != 7 || call.Name != "fleetdeckOpen" || string(call.Args) != `{"kind":"card","path":"a.md"}` {
		t.Fatalf("call = %+v", call)
	}
}

func TestAMessageThatIsNotACallIsRefused(t *testing.T) {
	for _, message := range []string{`not json`, `{"name":"fleetdeckOpen"}`, `{"id":3}`, `{"id":-1,"name":"x"}`} {
		if _, err := parseSurfaceCall(message); !errors.Is(err, errNotACall) {
			t.Fatalf("%s: err = %v, want errNotACall", message, err)
		}
	}
}

func TestAMessageForThePageIsHandedToItsHost(t *testing.T) {
	got := receiveScript(map[string]any{"type": "folded", "folded": true})
	want := `window.fleetdeckHost&&window.fleetdeckHost.receive({"folded":true,"type":"folded"})`
	if got != want {
		t.Fatalf("script = %s", got)
	}
	var back map[string]any
	if err := json.Unmarshal([]byte(got[len("window.fleetdeckHost&&window.fleetdeckHost.receive("):len(got)-1]), &back); err != nil {
		t.Fatalf("the message is not JSON: %v", err)
	}
}

// A call with an answer is answered with a reply message naming the call, and
// one with nothing to say is not answered at all.
func TestANativePanelIsRepliedToOnlyWhenThereIsAnAnswer(t *testing.T) {
	b := newBridge()
	b.handle("known", func(string, json.RawMessage) (any, error) { return report{Step: "available", Detail: "v1"}, nil })
	b.handle("quiet", func(string, json.RawMessage) (any, error) { return nil, nil })
	got := answerNativeCall(b, "orchestrator@1", `{"id":3,"name":"known","args":null}`)
	if got["type"] != "reply" || got["id"] != int64(3) || got["ok"] != true || got["value"] != (report{Step: "available", Detail: "v1"}) {
		t.Fatalf("the answer = %v", got)
	}
	if got := answerNativeCall(b, "orchestrator@1", `{"id":4,"name":"quiet","args":null}`); got != nil {
		t.Fatalf("a call with nothing to say was answered: %v", got)
	}
	if got := answerNativeCall(b, "orchestrator@1", `{"id":5,"name":"nobody","args":null}`); got["ok"] != false || got["error"] == "" {
		t.Fatalf("an unknown binding = %v, want a refusal", got)
	}
	if got := answerNativeCall(b, "orchestrator@1", `not a call`); got != nil {
		t.Fatalf("a message that is no call was answered: %v", got)
	}
}
