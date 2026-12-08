//go:build darwin

package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/supervisor"
)

const testURL = "http://127.0.0.1:7777/"

func TestThePanelIsLookedForBesideTheWindow(t *testing.T) {
	for exe, want := range map[string]string{
		// Inside the app bundle.
		"/Users/op/claude/fleetdeck/bin/fleetdeck.app/Contents/MacOS/fleetdeck-window": "/Users/op/claude/fleetdeck/bin/fleetdeck.app/Contents/MacOS/fleetdeck",
		// A plain `make build`, where both land in bin/.
		"/Users/op/claude/fleetdeck/bin/fleetdeck-window": "/Users/op/claude/fleetdeck/bin/fleetdeck",
	} {
		if got := panelBinary(exe); got != want {
			t.Errorf("panelBinary(%q) = %q, want %q", exe, got, want)
		}
	}
}

// Where the Makefile puts the panel and where the window looks for it are two
// halves of one agreement, in two languages. The bundle is built the way the
// operator builds it, and the panel must be exactly where panelBinary says.
func TestTheAppBundleCarriesThePanelWhereTheWindowLooksForIt(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the whole app bundle")
	}
	const probe = "bundle-probe"
	bindir := t.TempDir()
	// Under the stand identifier: a bundle a test builds is never one
	// LaunchServices could open as the app (supervisor.StandBundleID).
	cmd := exec.Command("make", "window-app", "BINDIR="+bindir, "VERSION="+probe, "BUNDLE_ID="+supervisor.StandBundleID)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make window-app: %v\n%s", err, out)
	}
	app := filepath.Join(bindir, "fleetdeck.app")
	forgetBundle(t, app)
	if id := plistKeys(t, filepath.Join(app, "Contents", "Info.plist"))["CFBundleIdentifier"]; id != supervisor.StandBundleID {
		t.Fatalf("make window-app BUNDLE_ID=%s built a bundle called %v", supervisor.StandBundleID, id)
	}
	window := filepath.Join(bindir, "fleetdeck.app", "Contents", "MacOS", "fleetdeck-window")
	for _, bin := range []string{window, panelBinary(window)} {
		info, err := os.Stat(bin)
		if err != nil {
			t.Fatalf("the bundle lacks %s: %v", bin, err)
		}
		if info.Mode()&0o111 == 0 {
			t.Fatalf("%s is not executable", bin)
		}
	}
	// The panel in the bundle is the panel, not a second copy of the window.
	// Checked by its links before it is run: a window started here would open
	// on whatever screen runs the tests.
	if webkit, err := hasWebKitDylib(panelBinary(window)); err != nil || webkit {
		t.Fatalf("%s links WebKit (%v, %v): it is a window, not the panel", panelBinary(window), webkit, err)
	}
	out, err := exec.Command(panelBinary(window), "version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != probe {
		t.Fatalf("%s version = %q (%v), want %q from this build", panelBinary(window), out, err, probe)
	}

	// The window knows the tree it was built from and the tools that built it
	// -- the update button's half of the same agreement. Read from the binary's
	// own build record, not by running it.
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	info, err := exec.Command("go", "version", "-m", window).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m: %v\n%s", err, info)
	}
	for _, want := range []string{"main.treeDir=" + root, "main.gitPath=/", "main.goPath=/", "main.makePath=/"} {
		if !strings.Contains(string(info), want) {
			t.Errorf("the window was not built with %s; its build record:\n%s", want, info)
		}
	}
}

func TestTheScreenOpensThePanelOnceItAnswers(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	navigate, html := s.on(supervisor.Event{State: supervisor.Answering})
	if !navigate || html != nil {
		t.Fatalf("on(Answering) = %v, %q; want to navigate to the panel", navigate, html)
	}
	// Once the page says it has loaded, a second Answering -- the keeper taking
	// a panel after a restart -- does not reload the page under the person.
	s.pageSays(pagePanel, testURL)
	if navigate, html := s.on(supervisor.Event{State: supervisor.Answering, Ours: true}); navigate || html != nil {
		t.Fatalf("second on(Answering) = %v, %q; want nothing", navigate, html)
	}
}

func TestTheScreenSaysThePanelIsStartingWhenNothingShowsYet(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	navigate, html := s.on(supervisor.Event{State: supervisor.Starting, PID: 42})
	if navigate || html.String() != ownStarting || html.URL != testURL {
		t.Fatalf("on(Starting) = %v, %q; want the starting page", navigate, html)
	}
}

// A panel that died and is being started again is not covered over: its own
// page already says it is offline and reconnects by itself, keeping whatever
// the person had open.
func TestTheScreenLeavesThePanelsPageAloneDuringARestart(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	s.on(supervisor.Event{State: supervisor.Answering})
	s.pageSays(pagePanel, testURL)
	if navigate, html := s.on(supervisor.Event{State: supervisor.Starting, PID: 43}); navigate || html != nil {
		t.Fatalf("on(Starting) over the panel = %v, %q; want nothing", navigate, html)
	}
}

func TestTheScreenShowsAFailureEvenOverThePanelAndOpensThePanelAgainAfter(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	s.on(supervisor.Event{State: supervisor.Answering})

	_, html := s.on(supervisor.Event{State: supervisor.Failed, Err: errors.New("the panel ended: signal: killed")})
	if html.String() != ownFailed {
		t.Fatalf("on(Failed) html = %q; want the failure page", html)
	}
	s.on(supervisor.Event{State: supervisor.Starting, PID: 44})
	if navigate, _ := s.on(supervisor.Event{State: supervisor.Answering, Ours: true}); !navigate {
		t.Fatal("after a failure, a panel that answers again is not opened")
	}
}

func TestTheStartingPageShowsAWaitLongerThanTwoSeconds(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	_, page := s.on(supervisor.Event{State: supervisor.Starting, PID: 42})
	if waitShownAfter.Milliseconds() != 2000 {
		t.Fatalf("waitShownAfter = %s, the agreed threshold is 2 s", waitShownAfter)
	}
	if page == nil || page.URL != testURL || page.ShownAfterMs != waitShownAfter.Milliseconds() {
		t.Fatalf("the starting page = %+v; want it to name the address and count past %s", page, waitShownAfter)
	}
}

func TestTheFailurePageSaysWhyShowsTheLogAndOffersToStartAgain(t *testing.T) {
	page := failedPage(testURL, supervisor.Event{
		State:   supervisor.Failed,
		Err:     errors.New("the panel (pid 7) ended: exit status 1"),
		LogTail: "fleetdeck: load config: yaml: line 3: bad indentation",
	}, "/Users/op/Library/Logs/fleetdeck.log")
	want := &ownPage{State: ownFailed, URL: testURL, Detail: "the panel (pid 7) ended: exit status 1",
		LogTail: "fleetdeck: load config: yaml: line 3: bad indentation", LogPath: "/Users/op/Library/Logs/fleetdeck.log"}
	if !reflect.DeepEqual(page, want) {
		t.Fatalf("the failure page = %+v, want %+v", page, want)
	}
	// The button and its words are the native screen's (panelstate_darwin_test.go).
	if page := failedPage(testURL, supervisor.Event{State: supervisor.Failed}, "/log"); page.Detail != "" {
		t.Fatalf("a failure with no error says why: %q", page.Detail)
	}
}

// What the native screens read: the JSON names are a contract with
// macos/Sources/FleetdeckCore/PanelScreens.swift, whose tests decode the same.
func TestTheWindowsPagesReachTheSwiftLayerByTheirJSONNames(t *testing.T) {
	raw, err := json.Marshal(&ownPage{State: ownFailed, URL: "u", Detail: "d", Asked: true, LogTail: "t", LogPath: "p",
		WaitedMs: 1, ShownAfterMs: 2, Language: "ru"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"state":"failed","url":"u","detail":"d","asked":true,"logTail":"t","logPath":"p","waitedMs":1,"shownAfterMs":2,"language":"ru"}`
	if string(raw) != want {
		t.Fatalf("an ownPage as JSON = %s, want %s", raw, want)
	}
}

// The window's own pages speak the operator's ui.language; a config that does
// not name one, or that the panel would refuse, leaves it to the system.
func TestTheWindowsPagesSpeakTheConfiguredLanguage(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if got := uiLanguage(write("ru.yaml", "ui:\n  language: ru\n")); got != "ru" {
		t.Errorf("ui.language ru -> %q", got)
	}
	if got := uiLanguage(write("none.yaml", "server:\n  port: 7777\n")); got != "" {
		t.Errorf("no ui.language -> %q, want the system's", got)
	}
	if got := uiLanguage(write("bad.yaml", "nonsense: [\n")); got != "" {
		t.Errorf("a config that does not parse -> %q, want the system's", got)
	}
	if got := uiLanguage(filepath.Join(dir, "missing.yaml")); got != "" {
		t.Errorf("no config -> %q, want the system's", got)
	}
}

// The window names itself as the panel's owner in the panel's own flag: two
// halves of one agreement, in two programs. Checked against the real panel:
// told that PID 1 started it -- which never does -- the panel must refuse,
// naming the flag. A panel that did not know the flag would fail differently;
// one that ignored it would start.
func TestThePanelUnderstandsHowTheWindowNamesItsOwner(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the panel")
	}
	panel := filepath.Join(t.TempDir(), "fleetdeck")
	build := exec.Command("go", "build", "-o", panel, "./cmd/fleetdeck")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/fleetdeck: %v\n%s", err, out)
	}
	// Refused before anything is read, but kept off the machine's config,
	// board and fleet daemon anyway: HOME of its own, and a -stand-socket
	// nothing listens on (the daemon is found by uid, not by HOME).
	dir := t.TempDir()
	// The stand socket goes the way a stand's window hands it on, in panelArgs.
	cmd := exec.Command(panel, panelArgs(1, filepath.Join(dir, "no-daemon.sock"), 0, "")...)
	cmd.Env = append(os.Environ(), "HOME="+dir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the panel started though PID 1 is not its parent:\n%s", out)
	}
	if !strings.Contains(string(out), "started with --owner-pid 1, but this panel's parent is") {
		t.Fatalf("the panel failed, but not by refusing the owner: %v\n%s", err, out)
	}
}

func TestThePanelIsToldWhichWindowItBelongsTo(t *testing.T) {
	got := panelArgs(4242, "", 0, "")
	if want := []string{"--owner-pid", "4242"}; strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("panelArgs(4242) = %q, want %q", got, want)
	}
}

// A panel an earlier window left behind is being stopped: the window says so,
// over the panel's page too -- the page belongs to the panel being stopped --
// and opens the new panel once it answers.
func TestTheScreenSaysALeftBehindPanelIsBeingReplacedAndOpensTheNewOne(t *testing.T) {
	s := &screen{url: testURL, logPath: "/log"}
	s.on(supervisor.Event{State: supervisor.Answering})
	const whose = "its window (pid 777) is gone"
	navigate, html := s.on(supervisor.Event{State: supervisor.Replacing, Detail: whose})
	if navigate || html.String() != ownReplacing || html.Detail != whose {
		t.Fatalf("on(Replacing) = %v, %q; want the replacing page naming whose panel it was", navigate, html)
	}
	s.on(supervisor.Event{State: supervisor.Starting, PID: 45})
	if navigate, _ := s.on(supervisor.Event{State: supervisor.Answering, Ours: true}); !navigate {
		t.Fatal("after a replacement, the new panel is not opened")
	}
}

func TestTheLogSaysWhosePanelIsBeingReplaced(t *testing.T) {
	const whose = "its window (pid 777) is gone"
	if got := describeEvent(supervisor.Event{State: supervisor.Replacing, Detail: whose}); !strings.Contains(got, whose) {
		t.Fatalf("describeEvent(Replacing) = %q, want it to say %q", got, whose)
	}
}

// The worst start measured with the keeper logging it, on the macos-26 runner
// right as the window's tests ended (run 34852671968). The 330 ms before it was
// missed three runs of three there; the ceiling must stay well past this, and
// short enough that a panel which will not start is said so soon.
const worstStartMeasured = 254 * time.Millisecond

func TestTheStartCeilingIsWellPastEveryStartMeasured(t *testing.T) {
	if panelStartTimeout < 10*worstStartMeasured {
		t.Fatalf("panelStartTimeout = %s, want at least ten times the worst start measured, %s", panelStartTimeout, worstStartMeasured)
	}
	if panelStartTimeout > 5*time.Second {
		t.Fatalf("panelStartTimeout = %s: a panel that will not start would be waited on for too long", panelStartTimeout)
	}
}
