//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"fmt"
)

// surfaceCall is one binding call a native panel posted (PanelFeed.swift): the
// call's id, the binding, its argument.
type surfaceCall struct {
	ID   int64           `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

var errNotACall = errors.New("not a binding call")

func parseSurfaceCall(message string) (surfaceCall, error) {
	var call surfaceCall
	if err := json.Unmarshal([]byte(message), &call); err != nil {
		return surfaceCall{}, fmt.Errorf("%w: %v", errNotACall, err)
	}
	if call.ID <= 0 || call.Name == "" {
		return surfaceCall{}, fmt.Errorf("%w: %q", errNotACall, message)
	}
	return call, nil
}

// navigateBindingName is the native orchestrator panel's way to an address,
// its wizard button (navigationDecision).
const navigateBindingName = "fleetdeckNavigate"

// answerNativeCall runs the binding call in message for a native panel, and
// answers with the "reply" message the panel takes: nil for a message that is
// no call, and for a call with nothing to say, which most of a panel's calls are.
func answerNativeCall(b *bridge, surface, message string) map[string]any {
	call, err := parseSurfaceCall(message)
	if err != nil {
		return nil
	}
	value, err := b.call(surface, call.Name, call.Args)
	switch {
	case err != nil:
		return map[string]any{"type": "reply", "id": call.ID, "ok": false, "error": err.Error()}
	case value == nil:
		return nil
	}
	return map[string]any{"type": "reply", "id": call.ID, "ok": true, "value": value}
}

// receiveScript hands the window's message to the page (web/js/host.js).
func receiveScript(message map[string]any) string {
	text, _ := json.Marshal(message)
	return "window.fleetdeckHost&&window.fleetdeckHost.receive(" + string(text) + ")"
}
