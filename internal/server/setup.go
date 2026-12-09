package server

import "net/http"

// SetupStep is one step of setting a panel up, as the setup wizard shows it: what
// it did, or — Error set — what it refused to do and why.
type SetupStep struct {
	Name   string `json:"name"`
	Note   string `json:"note,omitempty"`
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
}

// SetupDeps is what a panel with no configuration file serves from: the
// workspace it proposes, and the one write it performs.
type SetupDeps struct {
	// DefaultWorkspace is the directory the setup wizard proposes.
	DefaultWorkspace string
	// Setup makes the workspace at path and the configuration naming it, and
	// reports every step. ok says whether the panel can now run on what was
	// made; an error means path itself was refused and nothing was done.
	Setup func(path string) (steps []SetupStep, ok bool, err error)
}

// NewSetup is the HTTP surface of a panel that has no configuration yet: the
// route the app's setup wizard reads and performs the setup through. The
// panel's own routes answer 503 until it is set up, saying so -- which is how
// the app tells a panel to set up from one that is running.
//
// The same guard as the panel's: setup writes into the person's home
// directory, and a page on another site must not be able to trigger that.
func NewSetup(sd SetupDeps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"default": sd.DefaultWorkspace})
	})
	mux.HandleFunc("POST /api/setup", sd.handleSetup)
	mux.HandleFunc("/api/", notSetUp)
	mux.HandleFunc("/ws", notSetUp)
	mux.HandleFunc("GET /{$}", panelRoot)
	return guard(mux)
}

func (sd SetupDeps) handleSetup(w http.ResponseWriter, r *http.Request) {
	if sd.Setup == nil {
		unavailable(w, "a setup")
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	steps, ok, err := sd.Setup(body.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "steps": steps})
}

func notSetUp(w http.ResponseWriter, _ *http.Request) {
	fail(w, http.StatusServiceUnavailable, "this panel is not set up yet: open the fleetdeck app to choose the folder for its board and docs")
}
