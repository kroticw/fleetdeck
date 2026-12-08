//go:build darwin

package main

// A panel the window did not start is used as it is (internal/supervisor's
// Keeper): one from a terminal is somebody's on purpose, one of another
// window still open is that window's. Until 2026-09-14 it was also used in
// silence. That day the operator installed v0.9.0 and the window opened on a
// panel built from source three days earlier, which a launch agent written
// by an earlier `fleetdeck init` kept on 127.0.0.1:7777. The header -- drawn
// by the panel's page, from the panel's build -- showed that panel's commit
// and its old Update button, nothing said the panel was not the app's build,
// and the operator went looking for a defect in a release that had none.
//
// So the window now compares the build a panel it did not start reports with
// its own, and when they differ says so over the panel's page: which build
// the panel is, which the app is, where the panel's binary is, and what keeps
// it there. The panel is still shown, and still used: a developer who started
// one from a terminal on purpose loses nothing but a strip of screen.
//
// The notice is drawn by the window, not by the page. The page is the other
// build's -- the operator's was from before any of this existed -- so nothing
// in it can be relied on to say anything. It is a native strip across the
// bottom of the window (panelstate_darwin.h), over whatever is up: the start
// page, the wizard, the native board.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/supervisor"
	"github.com/kroticw/fleetdeck/internal/version"
)

// launchAgentLabel is the label of the launch agent `fleetdeck init` wrote
// before 2026-09-11 (launchAgentLabel in cmd/fleetdeck, which still recognises
// such a file and prints how to remove it).
const launchAgentLabel = "dev.fleetdeck.panel"

// build is what a window knows of its own build.
type build struct {
	Version  string
	Revision string
	Modified bool
}

func ownBuild() build {
	info, _ := debug.ReadBuildInfo()
	return buildFrom(version.String(), info)
}

func buildFrom(version string, info *debug.BuildInfo) build {
	b := build{Version: version}
	if info == nil {
		return b
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Revision = s.Value
		case "vcs.modified":
			b.Modified = s.Value == "true"
		}
	}
	return b
}

// sameBuild says whether panel is the window's own build, as far as either
// can tell. The commit decides: a release and a build from a checkout of the
// same commit are the same code, whatever version each was stamped with. A
// window that knows no commit of its own -- built without version control
// information -- can compare release versions and nothing else, and says
// nothing about what it cannot tell.
func sameBuild(own build, panel supervisor.PanelBuild) bool {
	if own.Revision != "" {
		return own.Revision == panel.Revision && own.Modified == panel.Modified
	}
	if released(own.Version) && released(panel.Version) {
		return own.Version == panel.Version
	}
	return true
}

func released(version string) bool {
	return version != "" && version != "dev"
}

// buildLabel names a build the way the panel's header does
// (web/js/buildcheck.js, brandHTML): a release's version; "dev" and the short
// commit for a build from a checkout; the short commit alone for a panel from
// before the version was reported; a star for uncommitted edits.
func buildLabel(version, revision string, modified bool) string {
	short := revision
	if len(short) > 7 {
		short = short[:7]
	}
	label := short
	switch {
	case version == "dev" && short != "":
		label = "dev " + short
	case version == "dev":
		label = "dev"
	case version != "":
		label = version
	}
	if modified && label != "" {
		label += "*"
	}
	return label
}

// launchAgent is the launch agent an earlier `fleetdeck init` wrote.
type launchAgent struct {
	Path string
	// Program is the binary the agent starts, "" when the file could not be
	// read as a property list.
	Program string
	// Holds: Program is the panel answering. launchd starts it at login, and
	// again whenever it stops (KeepAlive). Known to miss an agent that starts
	// the panel through a wrapper: the paths must be the same file.
	Holds bool
}

// findLaunchAgent is the agent in home, or nil when there is none, or when the
// file at its path is not one init wrote.
func findLaunchAgent(home, executable string) *launchAgent {
	path := filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	a := &launchAgent{Path: path}
	var p struct {
		Label            string
		Program          string
		ProgramArguments []string
	}
	// plutil by absolute path: an app started from the Dock has only the
	// system's directories as PATH. It reads every plist format launchd does.
	out, err := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
	switch {
	case err == nil && json.Unmarshal(out, &p) == nil:
		if p.Label != launchAgentLabel {
			return nil
		}
		a.Program = p.Program
		if a.Program == "" && len(p.ProgramArguments) > 0 {
			a.Program = p.ProgramArguments[0]
		}
	case !bytes.Contains(raw, []byte(launchAgentLabel)):
		return nil
	}
	a.Holds = a.Program != "" && samePath(a.Program, executable)
	return a
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// notice is what the window says about the panel it shows.
type notice struct {
	URL    string
	Panel  string // the panel's build, as buildLabel names it
	Window string // this window's build
	// Holder is the panel as the keeper reported it, PID included: what a
	// press on the notice's button asks to replace.
	Holder *supervisor.PanelBuild
	// Executable is where the panel's binary is.
	Executable string
	// NotAPanel: what answers is not a fleetdeck panel at all.
	NotAPanel bool
	// OtherWindow is the PID of the window, still open, whose panel it is.
	OtherWindow int
	Agent       *launchAgent
	// CanReplace: the notice offers to replace the panel with the window's
	// own. Not for another window's panel, not for one a launch agent would
	// start again at once, and not for one whose process was not found, since
	// a press could not be checked against the port.
	CanReplace bool
}

// noticeFor is what the window says about e, or nil for nothing: e is not a
// panel the window did not start, or it is one of the window's own build.
func noticeFor(own build, url string, e supervisor.Event, home string) *notice {
	if e.State != supervisor.Answering || e.Ours {
		return nil
	}
	n := &notice{URL: url, Window: buildLabel(own.Version, own.Revision, own.Modified)}
	if e.Holder == nil {
		n.NotAPanel = true
		return n
	}
	h := *e.Holder
	if sameBuild(own, h) {
		return nil
	}
	n.Holder = &h
	n.Panel = buildLabel(h.Version, h.Revision, h.Modified)
	n.Executable = h.Executable
	n.OtherWindow = h.Owner
	n.Agent = findLaunchAgent(home, h.Executable)
	n.CanReplace = h.PID != 0 && n.OtherWindow == 0 && (n.Agent == nil || !n.Agent.Holds)
	return n
}

// replaceRequest is what a press naming pid asks the keeper to replace, and
// whether it is taken: only for the notice shown now, only where that notice
// offers a replacement, and only for the process it names.
func replaceRequest(n *notice, pid int) (supervisor.PanelBuild, bool) {
	if n == nil || !n.CanReplace || n.Holder == nil || n.Holder.PID != pid {
		return supervisor.PanelBuild{}, false
	}
	return *n.Holder, true
}

// mayReplace is the keeper's MayReplace: whether the panel on the port at a
// press is one the notice would offer to replace.
func mayReplace(own build, url, home string) func(supervisor.PanelBuild) bool {
	return func(b supervisor.PanelBuild) bool {
		n := noticeFor(own, url, supervisor.Event{State: supervisor.Answering, Holder: &b}, home)
		return n != nil && n.CanReplace
	}
}

// String is the notice as the window's log says it. What the panel says of
// itself is quoted: a line break in it would forge lines of the log.
func (n *notice) String() string {
	if n == nil {
		return ""
	}
	if n.NotAPanel {
		return fmt.Sprintf("what answers at %q is not a fleetdeck panel; it is shown as it is", n.URL)
	}
	s := fmt.Sprintf("the panel at %q is not this app's build: panel %q (%q), app %q", n.URL, orUnknown(n.Panel), n.Executable, orUnknown(n.Window))
	switch {
	case n.OtherWindow != 0:
		s += fmt.Sprintf("; it is the panel of another window, pid %d, still open", n.OtherWindow)
	case n.Agent != nil && n.Agent.Holds:
		s += fmt.Sprintf("; launch agent %s (%q) keeps it running", launchAgentLabel, n.Agent.Path)
	}
	if n.Agent != nil && !n.Agent.Holds {
		s += fmt.Sprintf("; launch agent %s (%q) starts %q at login", launchAgentLabel, n.Agent.Path, orUnknown(n.Agent.Program))
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// shellQuote quotes s for a POSIX shell: a command in the notice is copied
// into a terminal as it is.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// noticeView is the notice as the native strip draws it
// (macos/Sources/FleetdeckCore/PanelScreens.swift): the words are the Swift
// layer's, and everything a panel says of itself is drawn as text, never
// read as markup -- it is another program's word.
type noticeView struct {
	NotAPanel   bool   `json:"notAPanel,omitempty"`
	URL         string `json:"url"`
	Panel       string `json:"panel,omitempty"`
	Window      string `json:"window,omitempty"`
	Executable  string `json:"executable,omitempty"`
	OtherWindow int    `json:"otherWindow,omitempty"`
	// AgentLabel names the launch agent an earlier init wrote, "" for none;
	// AgentHolds says it keeps this panel running, AgentProgram what it
	// starts at login otherwise. RemoveAgent is the commands that take it
	// away, quoted for the shell: the person copies them into a terminal.
	AgentLabel   string `json:"agentLabel,omitempty"`
	AgentHolds   bool   `json:"agentHolds,omitempty"`
	AgentProgram string `json:"agentProgram,omitempty"`
	RemoveAgent  string `json:"removeAgent,omitempty"`
	// PID is the panel a press on the replace button names, 0 when the notice
	// offers none (CanReplace).
	PID int `json:"pid,omitempty"`
	// Language is the window's, as for its own pages (ownPage).
	Language string `json:"language,omitempty"`
}

// view is n as the native strip draws it, nil for none.
func (n *notice) view() *noticeView {
	if n == nil {
		return nil
	}
	v := &noticeView{NotAPanel: n.NotAPanel, URL: n.URL, Panel: n.Panel, Window: n.Window, Executable: n.Executable, OtherWindow: n.OtherWindow}
	if a := n.Agent; a != nil {
		v.AgentLabel, v.AgentHolds, v.AgentProgram = launchAgentLabel, a.Holds, orUnknown(a.Program)
		v.RemoveAgent = "launchctl bootout gui/$(id -u)/" + launchAgentLabel + "\nrm " + shellQuote(a.Path)
	}
	if n.CanReplace && n.Holder != nil {
		v.PID = n.Holder.PID
	}
	return v
}

// panelNotice is the notice the window shows now, shared between the keeper's
// events, the page's questions and the button's press.
type panelNotice struct {
	mu    sync.Mutex
	shown *notice
	// drawn is what the strip shows of it, compared to tell a change.
	drawn noticeView
}

// set makes n the notice, and says whether that changed what is shown.
func (p *panelNotice) set(n *notice) bool {
	var drawn noticeView
	if v := n.view(); v != nil {
		drawn = *v
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := drawn != p.drawn
	p.shown, p.drawn = n, drawn
	return changed
}

func (p *panelNotice) current() *notice {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.shown
}
