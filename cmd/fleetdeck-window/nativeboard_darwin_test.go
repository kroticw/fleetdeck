package main

// The native board is run once, on the main thread, inside
// probeSurfacesForTest (surface_darwin.go); the tests below only read what it
// found.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type boardTileState struct {
	Path     string `json:"path"`
	Status   string `json:"status"`
	Badge    string `json:"badge"`
	Orphan   bool   `json:"orphan"`
	Stopped  bool   `json:"stopped"`
	Broken   bool   `json:"broken"`
	Progress int    `json:"progress"`
}

type boardColumnState struct {
	RecentCount   int              `json:"recentCount"`
	OlderExpanded bool             `json:"olderExpanded"`
	Width         float64          `json:"width"`
	Stage         string           `json:"stage"`
	Count         int              `json:"count"`
	Folded        bool             `json:"folded"`
	Empty         bool             `json:"empty"`
	Tiles         []boardTileState `json:"tiles"`
	Ghosts        []string         `json:"ghosts"`
	Verdict       string           `json:"verdict"`
}

type boardState struct {
	LayerHidden bool               `json:"layerHidden"`
	DrawnTop    float64            `json:"drawnTop"`
	Section     string             `json:"section"`
	Query       string             `json:"query"`
	Columns     []boardColumnState `json:"columns"`
	Error       string             `json:"error"`
	Form        struct {
		Title           string   `json:"title"`
		Error           string   `json:"error"`
		Open            bool     `json:"open"`
		ExecutorOffered bool     `json:"executorOffered"`
		Repos           []string `json:"repos"`
	} `json:"form"`
	Docs []struct {
		Card  string   `json:"card"`
		Items []string `json:"items"`
	} `json:"docs"`
	Domain struct {
		Kind       string   `json:"kind"`
		Name       string   `json:"name"`
		Dir        string   `json:"dir"`
		Rows       []string `json:"rows"`
		Checked    []string `json:"checked"`
		Error      string   `json:"error"`
		Confirming bool     `json:"confirming"`
		Offered    []struct {
			Title string   `json:"title"`
			Rows  []string `json:"rows"`
		} `json:"offered"`
	} `json:"domain"`
}

func boardStep(t *testing.T, step string) boardState {
	t.Helper()
	text := surfaceResult.board.states[step]
	var s boardState
	if err := json.Unmarshal([]byte(text), &s); err != nil {
		t.Fatalf("%s: %v in %q", step, err, text)
	}
	return s
}

func (s boardState) column(stage string) boardColumnState {
	for _, c := range s.Columns {
		if c.Stage == stage {
			return c
		}
	}
	return boardColumnState{}
}

func (c boardColumnState) tile(path string) (boardTileState, bool) {
	for _, t := range c.Tiles {
		if t.Path == path {
			return t, true
		}
	}
	return boardTileState{}, false
}

// The layer is over the board's page and under the scrim, so a sheet dims it.
func TestTheBoardLayerLiesBetweenThePageAndTheScrim(t *testing.T) {
	p := surfaceResult.board
	if p.boardIndex >= p.layerIndex || p.layerIndex >= p.scrimIndex {
		t.Fatalf("root order: page %d, board layer %d, scrim %d; want rising", p.boardIndex, p.layerIndex, p.scrimIndex)
	}
}

// The layer lies under the window's toolbar band, whose safe area SwiftUI
// would push the board down by: then the island and its tab row start below
// the page's, and the page's tab row shows through the strip left above them.
func TestTheBoardIgnoresTheTitleBarsSafeArea(t *testing.T) {
	for _, step := range []string{"made", "listed", "form"} {
		if s := boardStep(t, step); s.DrawnTop != 0 {
			t.Errorf("%s: the board's island begins %v pt down its layer, want 0", step, s.DrawnTop)
		}
	}
}

func TestDraggingTheBoardColumnEdgeOnlyWidensThatStage(t *testing.T) {
	s := boardStep(t, "resized")
	if got := s.column("active").Width; got != 264 {
		t.Fatalf("active width after a 50 pt drag = %v, want 264", got)
	}
	if got := s.column("review").Width; got != 214 {
		t.Fatalf("neighbour changed width to %v", got)
	}
}

// The columns in their order with their counts, done folded until opened, and
// every tile in the state the snapshot gives it.
func TestTheBoardDrawsItsColumnsAndTiles(t *testing.T) {
	s := boardStep(t, "listed")
	var stages []string
	for _, c := range s.Columns {
		stages = append(stages, c.Stage)
	}
	if want := []string{"new", "active", "review", "blocked", "done", "other"}; !reflect.DeepEqual(stages, want) {
		t.Fatalf("columns %v, want %v", stages, want)
	}
	if c := s.column("done"); !c.Folded || c.Count != 24 {
		t.Errorf("done: %+v, want folded with its 24 cards counted", c)
	}
	checks := []struct {
		stage, path string
		want        boardTileState
	}{
		{"active", "/b/active/T-2.md", boardTileState{Badge: "dock_state_working", Progress: 40}},
		{"review", "/b/review/T-3.md", boardTileState{Badge: "dock_state_waiting", Progress: 80}},
		{"blocked", "/b/blocked/T-4.md", boardTileState{Badge: "session_dead", Orphan: true, Progress: 10}},
		{"active", "/b/active/T-6.md", boardTileState{Badge: "dock_state_stopped", Stopped: true, Progress: 20}},
		{"other", "/b/new/broken.md", boardTileState{Broken: true}},
	}
	for _, c := range checks {
		got, ok := s.column(c.stage).tile(c.path)
		c.want.Path = c.path
		if !ok || got != c.want {
			t.Errorf("%s in %s: %+v (drawn %v), want %+v", c.path, c.stage, got, ok, c.want)
		}
	}
}

func TestFindCardKeepsTheCardsItFindsAndFoldingOpensDone(t *testing.T) {
	s := boardStep(t, "found")
	n := 0
	for _, c := range s.Columns {
		n += c.Count
	}
	if s.Query != "draw" || n != 1 || s.column("active").Count != 1 {
		t.Errorf("found %d cards for %q, want T-2 alone", n, s.Query)
	}
	// The columns with nothing found are still drawn, empty, and still drop targets.
	if len(s.Columns) != 6 || !s.column("new").Empty || !s.column("other").Empty {
		t.Errorf("columns while finding: %+v, want all six, the empty ones drawn empty", s.Columns)
	}
	if c := boardStep(t, "unfolded").column("done"); c.Folded || len(c.Tiles) != 24 {
		t.Errorf("done unfolded: folded %v with %d tiles", c.Folded, len(c.Tiles))
	}
}

func TestDoneShowsFifteenAndTemporarilyRevealsOldSearchResults(t *testing.T) {
	for _, step := range []string{"unfolded", "older", "recent", "cleared"} {
		c := boardStep(t, step).column("done")
		if c.Count != 24 || c.RecentCount != 15 || c.OlderExpanded != (step == "older") {
			t.Fatalf("%s: count=%d recent=%d expanded=%v", step, c.Count, c.RecentCount, c.OlderExpanded)
		}
	}
	c := boardStep(t, "found old").column("done")
	if c.Folded || !c.OlderExpanded || c.Count != 1 || c.RecentCount != 0 {
		t.Fatalf("old match is not visible: %+v", c)
	}
}

// A dragged card lights where it may go: its own column is the source, a
// stage the board refuses a card with no session fades, the rest are open.
func TestADraggedCardLightsItsDropTargets(t *testing.T) {
	verdicts := func(step string) map[string]string {
		out := map[string]string{}
		for _, c := range boardStep(t, step).Columns {
			out[c.Stage] = c.Verdict
		}
		return out
	}
	want := map[string]string{"new": "source", "active": "open", "review": "refused", "blocked": "refused", "done": "refused", "other": "refused"}
	if got := verdicts("drag new"); !reflect.DeepEqual(got, want) {
		t.Errorf("a card with no session: %v, want %v", got, want)
	}
	want = map[string]string{"new": "open", "active": "source", "review": "open", "blocked": "open", "done": "open", "other": "refused"}
	if got := verdicts("drag live"); !reflect.DeepEqual(got, want) {
		t.Errorf("a card with a session: %v, want %v", got, want)
	}
}

// A move with nothing left to ask is drawn in its new column at once, saying it is saving.
func TestAMoveBegunIsDrawnInItsNewColumn(t *testing.T) {
	s := boardStep(t, "pending")
	if _, still := s.column("new").tile("/b/new/T-1.md"); still {
		t.Error("the card moved is still drawn in new")
	}
	if got, ok := s.column("active").tile("/b/new/T-1.md"); !ok || got.Status != "card_saving" {
		t.Errorf("in active: %+v (drawn %v), want it saving", got, ok)
	}
}

func TestBoardSubmissionsSurviveReload(t *testing.T) {
	for _, outcome := range []string{"success", "failure"} {
		if before := boardStep(t, "submitted "+outcome); len(before.column("new").Ghosts) != 1 {
			t.Fatalf("%s: no creation in progress", outcome)
		}
		after := boardStep(t, "reloaded "+outcome)
		if got := after.column("new").Ghosts; len(got) != 0 {
			t.Errorf("%s: stale creation after reload: %v", outcome, got)
		}
		if outcome == "success" && after.Form.Open {
			t.Error("reopened a successful submission")
		}
		if outcome == "failure" && (!after.Form.Open || after.Form.Title != "Draft" || after.Form.Error != "fixture refused") {
			t.Errorf("lost failed draft: %+v", after.Form)
		}
	}
}

func TestTheNewCardFormOffersWhatTheSnapshotHas(t *testing.T) {
	s := boardStep(t, "form")
	if !s.Form.Open || !s.Form.ExecutorOffered || !reflect.DeepEqual(s.Form.Repos, []string{"src/fleetdeck"}) {
		t.Errorf("form %+v, want it open with the executor and the board's repo offered", s.Form)
	}
}

func TestTheDocsTabGroupsTheDocumentsByCard(t *testing.T) {
	if s := boardStep(t, "docs"); s.Section != "docs" || s.LayerHidden {
		t.Errorf("docs: section %q layer hidden %v", s.Section, s.LayerHidden)
	}
	s := boardStep(t, "docs listed")
	want := []string{"T-2:/d/report.md", ":/d/notes.md"}
	var got []string
	for _, g := range s.Docs {
		got = append(got, g.Card+":"+strings.Join(g.Items, ","))
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups %v, want %v (the card's document first, no task last)", got, want)
	}
}

// Settings are no section of the board's: their own window's, not a tab, and
// the board stays on what it showed, never hidden. The window is told nothing
// of a tab: there is no page under the board to follow it.
// The board's page opened these on a stand before the window stopped loading
// it (FLEETDECK_STAND_OPEN): the native board asks for the first session that
// is not the orchestrator's, and the first card naming a session and linking
// anything on its first link's tab, once each however many snapshots come.
func TestAStandsBoardOpensWhatTheStandAsked(t *testing.T) {
	want := []map[string]string{
		{"kind": "session", "short": "cd34ef56"},
		{"kind": "card", "path": "/b/active/T-2.md", "doc": "report"},
	}
	var got []map[string]string
	for _, text := range surfaceResult.board.standOpens {
		var open map[string]string
		if err := json.Unmarshal([]byte(text), &open); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		got = append(got, open)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("asked to open %v, want %v", got, want)
	}
}

func TestTheBoardKeepsItsSectionForSettings(t *testing.T) {
	for step, section := range map[string]string{"settings": "docs", "board again": "board"} {
		if s := boardStep(t, step); s.Section != section || s.LayerHidden {
			t.Errorf("%s: section %q, layer hidden %v; want %q shown", step, s.Section, s.LayerHidden, section)
		}
	}
	if calls := surfaceResult.board.boardCalls("fleetdeckSection"); len(calls) != 0 {
		t.Errorf("the board told the window of sections: %s", calls)
	}
}

// The domain windows are the native board's, opened as the sessions list asks:
// "New domain" lists a chosen folder's repositories, those no domain holds
// checked; a refusal is said in the window; a domain's window offers the
// folder's repositories not yet in it and the recent ones; delete asks twice;
// Esc closes; a domain gone opens nothing.
func TestTheBoardDrawsTheDomainWindows(t *testing.T) {
	if s := boardStep(t, "domain new"); s.Domain.Kind != "new" || s.Domain.Name != "" || s.LayerHidden {
		t.Errorf("new: %+v hidden %v", s.Domain, s.LayerHidden)
	}
	s := boardStep(t, "domain found")
	if s.Domain.Name != "vpn" || s.Domain.Dir != "src/vpn" || !reflect.DeepEqual(s.Domain.Checked, []string{"vpn/b"}) ||
		!reflect.DeepEqual(s.Domain.Rows, []string{"vpn/a|in domain VPN", "vpn/b|"}) {
		t.Errorf("found: %+v", s.Domain)
	}
	if s := boardStep(t, "domain refused"); s.Domain.Kind != "new" || s.Domain.Error == "" {
		t.Errorf("refused: %+v, want the window kept with the refusal said", s.Domain)
	}
	if s := boardStep(t, "domain repos"); s.Domain.Kind != "repos" || s.Domain.Name != "VPN" || !reflect.DeepEqual(s.Domain.Rows, []string{"vpn/a"}) {
		t.Errorf("repos: %+v", s.Domain)
	}
	s = boardStep(t, "domain offered")
	var offered []string
	for _, o := range s.Domain.Offered {
		offered = append(offered, o.Title+": "+strings.Join(o.Rows, ", "))
	}
	if want := []string{"In the folder ~/vpn: vpn/b|", "Recent: src/fleetdeck|cards: 1"}; !reflect.DeepEqual(offered, want) {
		t.Errorf("offered %q, want %q", offered, want)
	}
	if s := boardStep(t, "domain confirm"); !s.Domain.Confirming || s.Domain.Kind != "repos" {
		t.Errorf("delete pressed once: %+v, want it asking again", s.Domain)
	}
	if s := boardStep(t, "domain esc"); s.Domain.Kind != "" {
		t.Errorf("Esc: %+v, want the window closed", s.Domain)
	}
	if s := boardStep(t, "domain gone"); s.Domain.Kind != "" {
		t.Errorf("a domain gone: %+v, want nothing opened", s.Domain)
	}
}

func TestABoardThatFailedToLoadSaysWhy(t *testing.T) {
	if s := boardStep(t, "error"); s.Error != "the board's directory is gone" {
		t.Errorf("error %q", s.Error)
	}
}

// The bar's model and the band come from the native board now.
func TestTheBoardPublishesTheBarAndTheBand(t *testing.T) {
	p := surfaceResult.board
	models := p.boardCalls("fleetdeckCapsules")
	if len(models) == 0 {
		t.Fatal("no capsule model published")
	}
	var model struct {
		Version int `json:"version"`
		Fleet   struct {
			Label string `json:"label"`
		} `json:"fleet"`
		Counters []struct {
			Text string `json:"text"`
		} `json:"counters"`
	}
	if err := json.Unmarshal(models[0], &model); err != nil || model.Version != 1 || len(model.Counters) != 2 {
		t.Errorf("model %s: %+v (%v)", models[0], model, err)
	}
	if !strings.HasPrefix(model.Counters[0].Text, "1 ") {
		t.Errorf("waiting counter %q, want one waiting", model.Counters[0].Text)
	}
	bands := p.boardCalls("fleetdeckTopBand")
	if len(bands) == 0 || string(bands[len(bands)-1]) != "52" {
		t.Errorf("bands %s, want the board's top inset", bands)
	}
}

// The board's stand reports, in the board page's shapes.
func TestTheBoardReportsWhatTheBoardPageReportedOnAStand(t *testing.T) {
	p := surfaceResult.board
	var scroll struct {
		OverflowY             string   `json:"overflowY"`
		ScrollbarWidth        *int     `json:"scrollbarWidth"`
		ColumnScrollbarWidth  *int     `json:"columnScrollbarWidth"`
		ContentTallerThanRoom bool     `json:"contentTallerThanRoom"`
		BoardLeft             float64  `json:"boardLeft"`
		BoardRight            float64  `json:"boardRight"`
		LastColumnRightAtEnd  *float64 `json:"lastColumnRightAtEnd"`
	}
	if err := json.Unmarshal([]byte(p.reports["scrolling"]), &scroll); err != nil {
		t.Fatalf("scrolling %q: %v", p.reports["scrolling"], err)
	}
	// layoutFor(1512, 982): the orchestrator panel ends at 378, the sessions panel starts at 1154.
	if scroll.OverflowY != "hidden" || scroll.ScrollbarWidth == nil || *scroll.ScrollbarWidth > 8 ||
		scroll.ColumnScrollbarWidth == nil || *scroll.ColumnScrollbarWidth > 8 || !scroll.ContentTallerThanRoom {
		t.Errorf("scrolling %s: want the board not scrolling down, thin bars, and the done column taller than its room", p.reports["scrolling"])
	}
	if scroll.BoardLeft < 377 || scroll.BoardLeft > 397 || scroll.BoardRight < 1153 || scroll.BoardRight > 1155 {
		t.Errorf("the board's box %v-%v, want from past the orchestrator's 378 to the sessions panel's 1154", scroll.BoardLeft, scroll.BoardRight)
	}
	if scroll.LastColumnRightAtEnd == nil || *scroll.LastColumnRightAtEnd > 1155 {
		t.Errorf("the last column at the end of the scroll: %v, want clear of the sessions panel", scroll.LastColumnRightAtEnd)
	}
	var band struct {
		Report string  `json:"report"`
		Height float64 `json:"height"`
	}
	if err := json.Unmarshal([]byte(p.reports["topband"]), &band); err != nil || band.Report != "topband" || band.Height != 52 {
		t.Errorf("top band %q (%v), want 52", p.reports["topband"], err)
	}
	var controls struct {
		Surface  string `json:"surface"`
		Report   string `json:"report"`
		Glass    string `json:"glass"`
		Controls []struct {
			Name     string  `json:"name"`
			Contrast float64 `json:"contrast"`
		} `json:"controls"`
	}
	if err := json.Unmarshal([]byte(p.reports["controls"]), &controls); err != nil {
		t.Fatalf("controls %q: %v", p.reports["controls"], err)
	}
	var names []string
	for _, c := range controls.Controls {
		names = append(names, c.Name)
		if c.Contrast < 4.5 {
			t.Errorf("%s reads at %v:1", c.Name, c.Contrast)
		}
	}
	if want := []string{"newCard", "newCardTitle", "newCardZone", "newCardCreate", "newCardClose"}; controls.Surface != "board" ||
		controls.Report != "controls" || controls.Glass != "glass" || !reflect.DeepEqual(names, want) {
		t.Errorf("controls %s, want the form's %v on glass", p.reports["controls"], want)
	}
}

// The stand's column scroll: scrolled to 120 and kept there across snapshots,
// and said under the board's report once two had come.
func TestAScrolledColumnKeepsItsPlaceAcrossSnapshots(t *testing.T) {
	p := surfaceResult.board
	if want := []string{"120", "120", "120"}; !reflect.DeepEqual(p.scrollTops, want) {
		t.Errorf("the done column's scroll %v, want %v", p.scrollTops, want)
	}
	var said []string
	for _, args := range p.boardCalls("fleetdeckStandReport") {
		if strings.Contains(string(args), `"columnScroll"`) {
			said = append(said, string(args))
		}
	}
	if len(said) != 1 || !strings.Contains(said[0], `"scrollTop":120`) || !strings.Contains(said[0], `"renders":2`) {
		t.Errorf("column scroll reports %q, want one at 120 after two snapshots", said)
	}
}

func TestEveryBoardIsLetGo(t *testing.T) {
	p := surfaceResult.board
	for step, left := range p.leftBy {
		if left != 0 {
			t.Errorf("%s: %d boards left alive", step, left)
		}
	}
	if p.left != 0 {
		t.Errorf("%d boards left alive after the churn", p.left)
	}
}
