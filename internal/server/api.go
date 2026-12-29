package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
)

const (
	// maxBodyBytes bounds every request body. A prompt typed into a session is the
	// largest thing that legitimately arrives here, and 1 MiB is far more than a
	// human types in one go while still being small enough that a runaway client
	// cannot make the panel buffer anything interesting.
	maxBodyBytes = 1 << 20
	// maxCardBytes bounds a new card with its attachments, base64 in JSON:
	// a few screenshots and documents, not a file store.
	maxCardBytes = 32 << 20
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	// The status line and headers are already on the wire by now, so a failed
	// encode has nowhere to be reported to the client. Logging is the caller's
	// concern; this package writes to no log of its own.
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// unavailable answers a route whose dependency is nil. A panel wired without a
// capability says so with 503; it must never panic and must never pretend the
// route does not exist.
func unavailable(w http.ResponseWriter, what string) {
	fail(w, http.StatusServiceUnavailable, "this panel is not wired to "+what)
}

// decodeBody reads exactly one JSON value from the request body into v, and
// writes the failure itself when there is one — a handler only has to stop.
//
// Three rules, all deliberate: the body is bounded (an oversized one is 413),
// unknown fields are refused rather than dropped, so a typo fails loudly, and a
// second JSON value after the first is refused rather than ignored.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeBodyLimit(w, r, v, maxBodyBytes)
}

// decodeBodyLimit is decodeBody with the ceiling named by the caller. It exists
// because maxBodyBytes is sized for a typed prompt, and a new card carries its
// attachments instead (maxCardBytes). The limit is a parameter rather than a second
// copy of this function so the three rules above cannot drift apart between
// them, and it is applied here rather than by the caller because
// http.MaxBytesReader replaces the body: a wrapper applied outside would be
// silently overwritten by the one this function sets.
func decodeBodyLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return decodeFailed(w, err)
	}
	var trailing json.RawMessage
	switch err := dec.Decode(&trailing); {
	case errors.Is(err, io.EOF):
		return true
	case err != nil:
		return decodeFailed(w, err)
	default:
		fail(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return false
	}
}

func decodeFailed(w http.ResponseWriter, err error) bool {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		// The limit comes from the error, not from maxBodyBytes: routes no longer
		// share one ceiling, and a message naming a limit other than the one that
		// actually refused the request sends the reader to the wrong constant.
		fail(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("request body must not exceed %d bytes", tooLarge.Limit))
		return false
	}
	fail(w, http.StatusBadRequest, "malformed body: "+err.Error())
	return false
}

func (d Deps) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if d.Snapshot == nil {
		unavailable(w, "a snapshot source")
		return
	}
	view, err := d.fleetView(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// fleetView is the snapshot of the fleet the request names in its fleet
// query parameter, the first fleet when it names none. The fleet lives in the
// tab's address, not in the server: two tabs on two fleets are served side by
// side, and switching one of them changes nothing for the other. The only
// error is a fleet no configuration has, which the caller answers with 404.
//
// CanStartWork is stamped here rather than in the collect cycle: whether this
// panel can start a worker for the fleet is a fact about what it is wired
// with, asked of the fleet by the same name forFleet asks every write route.
func (d Deps) fleetView(r *http.Request) (state.Snapshot, error) {
	name := r.URL.Query().Get(fleetParam)
	view, err := state.ForFleet(d.Snapshot(), name)
	if err != nil {
		return view, err
	}
	start, boardDir := d.StartWork, d.BoardDir
	if d.Fleet != nil {
		f, err := d.Fleet(name)
		if err != nil {
			return view, nil // a fleet the snapshot accepted and the configuration does not: nothing to start
		}
		start, boardDir = f.StartWork, f.BoardDir
	}
	view.CanStartWork = start != nil
	participant := r.URL.Query().Get("participant")
	if d.TeamView != nil && (r.URL.Query().Get("teams") == "1" || participant != "") {
		view.Teams = map[string]team.Reply{}
		for _, card := range view.Cards {
			row := d.TeamView(boardDir, card.ID)
			if participant != "" {
				for _, job := range row.Jobs {
					if job.Session == participant {
						link := team.Reply{Jobs: []team.Job{job}}
						if slices.Contains(row.Allowed, job.Provider) {
							link.Allowed = []string{job.Provider}
						}
						view.Teams[card.ID] = link
						break
					}
				}
			} else if len(row.Allowed)+len(row.Jobs) > 0 {
				view.Teams[card.ID] = row
			}
		}
	}
	view.Starting = d.startsIn(view)
	if r.URL.Query().Get(cardsParam) == cardsHeads {
		view.Cards = cardHeads(view.Cards)
	}
	if d.CommitState != nil {
		if q := d.CommitState(boardDir); q != (board.CommitState{}) {
			view.BoardCommits = &q
		}
	}
	return view, nil
}

// cards=heads asks for every card without its body and links: a client that
// only names cards (the native session list) is spared most of a snapshot.
const (
	cardsParam = "cards"
	cardsHeads = "heads"
)

// cardHeads copies cards without their bodies and links; the snapshot the
// slice came from is shared by every client and keeps them.
func cardHeads(cards []board.Card) []board.Card {
	out := make([]board.Card, len(cards))
	for i, c := range cards {
		// Links stay: they are short, and the native card sheet lists the
		// cards linking to the one it shows from every card's links.
		c.Body = ""
		out[i] = c
	}
	return out
}

// handleCardBody answers one card's body, for a client streaming card heads
// alone (the native card sheet). Only a card of the fleet's board is read,
// from the snapshot: the path is a name, never a file to open.
func (d Deps) handleCardBody(w http.ResponseWriter, r *http.Request) {
	if d.Snapshot == nil {
		unavailable(w, "a snapshot source")
		return
	}
	view, err := d.fleetView(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	path := r.URL.Query().Get("path")
	for _, c := range view.Cards {
		if c.Path == path {
			writeJSON(w, http.StatusOK, map[string]string{"body": c.Body})
			return
		}
	}
	fail(w, http.StatusNotFound, "no card at "+path+" on this board")
}

// handleRetryCommits tries the failed commits of the fleet's board again: the
// operator pressing Retry, there to answer a PIN prompt.
func (d Deps) handleRetryCommits(w http.ResponseWriter, r *http.Request) {
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.RetryCommits == nil || d.BoardDir == "" {
		unavailable(w, "a board commit queue")
		return
	}
	d.RetryCommits(d.BoardDir)
	w.WriteHeader(http.StatusNoContent)
}

// changed tells the panel a write happened.
func (d Deps) changed() {
	if d.Changed != nil {
		d.Changed()
	}
}

// startsIn is the starts under way for the cards view shows.
func (d Deps) startsIn(view state.Snapshot) []state.Start {
	if d.starts == nil {
		return nil
	}
	paths := make([]string, len(view.Cards))
	for i, c := range view.Cards {
		paths[i] = c.Path
	}
	return d.starts.of(paths)
}

// handleResume brings a stopped session back.
//
// It takes no body at all — the short id in the path is the whole request, and
// everything else is read from the job store on the far side of Deps.
// ResumeSession. The route is a POST regardless, because it starts a process;
// the guard requires application/json on every POST, so the page sends an empty
// object rather than nothing (internal/server/guard.go says why that
// requirement is not negotiable).
//
// It answers only once the resume has finished one way or the other, which can
// take the better part of a minute for a session with a long history to replay.
// That is deliberate: the operator pressed a button, and the alternative —
// answering "accepted" at once — leaves a failed resume showing as a row that
// simply never changed, which is the silence this route exists to end.
func (d Deps) handleResume(w http.ResponseWriter, r *http.Request) {
	if d.ResumeSession == nil {
		unavailable(w, "a daemon")
		return
	}
	key := r.PathValue("id")
	if d.HelperAssignment != nil {
		if root, id, job, ok := d.HelperAssignment(key); ok {
			if d.OperatorPID <= 0 || d.callerPID(r) != d.OperatorPID {
				fail(w, http.StatusForbidden, "only the owning window can resume a helper")
				return
			}
			if d.Fleet != nil && d.Snapshot != nil {
				for _, b := range d.Snapshot().Boards {
					if b.Fleet.BoardPath != root {
						continue
					}
					fd, e := d.Fleet(b.Fleet.Name)
					if e != nil || fd.BoardDir != root || fd.Team == nil {
						break
					}
					if _, e = fd.Team(context.WithoutCancel(r.Context()), team.Request{Action: "resume", Owner: job.Owner, Card: id, ID: job.ID}); e != nil {
						fail(w, http.StatusConflict, e.Error())
						return
					}
					d.changed()
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			fail(w, http.StatusConflict, "helper board is unavailable")
			return
		}
	}
	err := d.ResumeSession(key)
	switch {
	case err == nil:
		d.changed()
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrSessionNotResumable):
		// Not a bad gateway: nothing upstream failed. This session cannot
		// come back, and pressing again will not change that.
		fail(w, http.StatusConflict, err.Error())
	default:
		fail(w, http.StatusBadGateway, err.Error())
	}
}

func (d Deps) handlePatchCard(w http.ResponseWriter, r *http.Request) {
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.SetCardField == nil {
		unavailable(w, "a board")
		return
	}
	if d.BoardDir == "" {
		// A panel that was never told where its board is cannot confine a write,
		// and must not guess: the path in the request would then be free to name
		// any file on the disk that has frontmatter.
		unavailable(w, "a board directory")
		return
	}
	var body struct {
		Path  string `json:"path"`
		Field string `json:"field"`
		Value string `json:"value"`
		// Expect is a pointer because an empty session is a value a caller may
		// legitimately expect, and because a request that names no expectation
		// has to go on meaning "write it whatever the card holds".
		Expect *string `json:"expect"`
		// Lang is the page's language: a stage set by hand is announced to the
		// session keeping the card in it (stagebyhand.go).
		Lang string `json:"lang"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Path == "" {
		fail(w, http.StatusBadRequest, "path is required: a card write must name the card it writes")
		return
	}
	path, err := confineToBoard(d.BoardDir, body.Path)
	switch {
	case errors.Is(err, errOutsideBoard):
		fail(w, http.StatusForbidden, "card writes are confined to the board directory")
		return
	case err != nil:
		// The board directory itself could not be resolved, so nothing can be
		// checked against it. That is the panel's configuration being wrong, not
		// the request.
		unavailable(w, "a readable board directory")
		return
	}
	// Read before the write, not after: what the operator moved the card away
	// from, and who is keeping it, are both gone from the file the moment the
	// write lands (stagebyhand.go).
	if body.Field == "repo" && d.refuseRepo(w, body.Value) {
		return
	}
	if body.Field == "depends_on" {
		deps, pErr := board.ParseDependsOn(body.Value)
		if pErr != nil {
			fail(w, http.StatusBadRequest, pErr.Error())
			return
		}
		if cards, sErr := board.Scan(d.BoardDir); sErr == nil {
			for i := range cards {
				if cards[i].Path == path {
					cards[i].DependsOn = deps
				}
			}
			if dagErr := board.ValidateDAG(cards); dagErr != nil {
				fail(w, http.StatusConflict, dagErr.Error())
				return
			}
		}
	}
	if d.BeginEdit != nil {
		ctx, end, e := d.BeginEdit(r.Context(), path)
		if e != nil {
			fail(w, http.StatusConflict, e.Error())
			return
		}
		defer end()
		r = r.WithContext(ctx)
	}
	before := cardBefore(path)
	switch err := d.SetCardField(path, body.Field, body.Value, body.Expect); {
	case err == nil:
		d.changed()
		d.answerCardWrite(w, d.stageByHand(r, before, body.Field, body.Value, body.Lang), true, "")
	case errors.Is(err, board.ErrStale):
		// Nothing was written and nothing about the request was wrong: the card
		// moved on between the snapshot the caller acted on and this write.
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, board.ErrNothingToCommit):
		// The card already held this value, so the write changed no bytes and
		// there was no history to record. Nothing happened and nothing is
		// missing: an ordinary success, checked before the case below because an
		// error can carry both sentinels and this is the more specific one.
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, ErrFieldWrittenNotCommitted):
		// A success status for a partial outcome, deliberately. The status code
		// answers one question — did the operator's edit take effect? — and here
		// it did: the field is in the card file. What failed is the commit, and
		// the panel cannot ask for that to be retried by redoing the edit, which
		// on a progress field would apply it twice. So the outcome goes out as a
		// success carrying the part that did not happen and why, for the panel to
		// show as it likes.
		d.changed()
		d.answerCardWrite(w, d.stageByHand(r, before, body.Field, body.Value, body.Lang), false, err.Error())
	default:
		var rule *board.RuleRefusal
		if errors.As(err, &rule) {
			// The code beside the words: the page translates the rule by it
			// and says the way out, which the words from the board do not.
			writeJSON(w, cardWriteStatus(err), map[string]string{"error": err.Error(), "code": rule.Code})
			return
		}
		fail(w, cardWriteStatus(err), err.Error())
	}
}

// refuseRepo answers 400 with the rule's code when repo names no folder under
// Home, and says whether it did. Checked here rather than in internal/board,
// which knows the board and not the home directory: T-132 reached the board
// with its task in the repo field, and a repo that is no folder is only found
// out at the dispatch, long after the person who typed it has gone.
func (d Deps) refuseRepo(w http.ResponseWriter, repo string) bool {
	if d.Home == "" {
		return false
	}
	_, err := board.RepoDir(d.Home, repo)
	var rule *board.RuleRefusal
	switch {
	case err == nil:
		return false
	case errors.As(err, &rule):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "code": rule.Code})
	default:
		fail(w, http.StatusBadRequest, err.Error())
	}
	return true
}

// handleCreateCard starts a card from a title, a zone and, optionally, the
// repository its worker is started in and a description of the task. The body
// carries those fields and
// nothing else: a card is started here and written by whoever takes the task
// on, so anything more is refused rather than half obeyed.
func (d Deps) handleCreateCard(w http.ResponseWriter, r *http.Request) {
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.CreateCard == nil {
		unavailable(w, "a board")
		return
	}
	var body struct {
		Title       string             `json:"title"`
		Zone        string             `json:"zone"`
		Repo        string             `json:"repo"`
		Description string             `json:"description"`
		Executor    string             `json:"executor"`
		DependsOn   []string           `json:"dependsOn,omitempty"`
		Attachments []board.Attachment `json:"attachments"`
	}
	if !decodeBodyLimit(w, r, &body, maxCardBytes) {
		return
	}
	if d.refuseRepo(w, body.Repo) {
		return
	}
	path, err := d.CreateCard(board.NewCard{Title: body.Title, Zone: body.Zone, Repo: body.Repo, Description: body.Description, Executor: body.Executor, DependsOn: body.DependsOn, Attachments: body.Attachments})
	switch {
	case err == nil && d.QueuedCommits:
		d.changed()
		writeJSON(w, http.StatusCreated, map[string]any{"path": path, "committed": false, "queued": true})
	case err == nil:
		d.changed()
		writeJSON(w, http.StatusCreated, map[string]any{"path": path, "committed": true})
	case errors.Is(err, ErrCardWrittenNotCommitted):
		d.changed()
		// Created, deliberately: the card is on the board, and a failure here
		// would invite the operator to make a second one.
		writeJSON(w, http.StatusCreated, map[string]any{"path": path, "committed": false, "reason": err.Error()})
	case errors.Is(err, board.ErrInvalidCard):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, board.ErrNoCardsDir):
		fail(w, http.StatusServiceUnavailable, err.Error())
	default:
		fail(w, http.StatusInternalServerError, err.Error())
	}
}

// cardWriteStatus maps what internal/board can actually return onto a status. It
// sees only the failures where nothing was written: the two outcomes where the
// field did reach the card are answered by the caller above.
//
// board.SetField distinguishes exactly one failure with a sentinel
// (ErrUnknownField, for a field the panel does not own) and reaches the disk only
// after its own validation has passed. So: the sentinel is the caller asking for
// something the panel will never do (400); a wrapped fs.ErrNotExist is a card that
// is not there (404); any other filesystem error is the write itself failing
// (500); and everything left is board refusing the value — an unknown stage, a
// progress step off the ladder, a cross-field rule — which is the caller's mistake
// (400).
//
// One family of refusals is not about the request at all: a card whose own
// content cannot accept the write — no frontmatter block, frontmatter that will
// not parse, no line for the field, a substitution that would change the file's
// line count. The request was well formed and the card is not, so it answers 422
// rather than telling the operator they asked wrongly.
//
// The last branch is a default rather than a test, because board returns those
// refusals as plain errors with no sentinel to match on. Filesystem failures are
// recognised structurally instead of by message, which is why the default can be
// the caller's mistake rather than ours.
func cardWriteStatus(err error) int {
	switch {
	case errors.Is(err, board.ErrUnknownField):
		return http.StatusBadRequest
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case isFilesystemError(err):
		return http.StatusInternalServerError
	case isUnwritableCard(err):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusBadRequest
	}
}

// unwritableCard lists board.SetField's own wording for the failures that are
// the card's fault rather than the request's.
//
// Matching on message text is a seam: a reworded message in internal/board
// turns a 422 silently back into a 400, which no test in this package would
// notice. The family's one common case — a card with no line for the field —
// has a sentinel of its own (board.ErrNoSuchField) and is matched by it; these
// three are what is left without one.
var unwritableCard = []string{
	"has no frontmatter to write into",
	"has malformed frontmatter",
	"line count would change",
}

func isUnwritableCard(err error) bool {
	if errors.Is(err, board.ErrNoSuchField) {
		return true
	}
	msg := err.Error()
	for _, phrase := range unwritableCard {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return false
}

func isFilesystemError(err error) bool {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	return errors.As(err, &pathErr) || errors.As(err, &linkErr)
}

// handleStatus receives what cmd/fleetdeck-status posts. The four fields below are
// that reporter's wire format, field for field: the model display name, cost and
// context percentage are the three values Claude Code hands its statusline command
// and that nothing outside the session can obtain any other way (spec section 3.2).
func (d Deps) handleStatus(w http.ResponseWriter, r *http.Request) {
	if d.PutStatus == nil {
		unavailable(w, "a store for statusline reports")
		return
	}
	var body struct {
		SessionID      string  `json:"sessionId"`
		Model          string  `json:"model"`
		CostUSD        float64 `json:"costUSD"`
		ContextPercent float64 `json:"contextPercent"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.SessionID == "" {
		// A report with no session cannot be attached to anything. Storing it
		// under an empty key would make every unattributable report overwrite the
		// last one, which is worse than losing it loudly.
		fail(w, http.StatusBadRequest, "sessionId is required: a report that names no session cannot be attributed")
		return
	}
	d.PutStatus(body.SessionID, body.Model, body.ContextPercent, body.CostUSD)
	w.WriteHeader(http.StatusNoContent)
}

// handlePatchConfig writes the one setting spec section 11 has this panel
// write: which session is pinned to the orchestrator column. The field is a
// pointer because an absent key (400: nothing was asked for) and an explicit
// empty string (204: unpin, a legal request) are different outcomes.
func (d Deps) handlePatchConfig(w http.ResponseWriter, r *http.Request) {
	d, ok := d.forFleet(w, r)
	if !ok {
		return
	}
	if d.SetOrchestratorSession == nil {
		unavailable(w, "a configuration store")
		return
	}
	var body struct {
		OrchestratorSession *string `json:"orchestratorSession"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.OrchestratorSession == nil {
		fail(w, http.StatusBadRequest, "orchestratorSession is required")
		return
	}
	if err := d.SetOrchestratorSession(*body.OrchestratorSession); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, ErrOrchestratorTaken) {
			code = http.StatusConflict
		}
		fail(w, code, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetSessionLabel writes the operator's own name for one session, id
// is the session's transcript UUID (never
// the daemon's short id). No frontend calls this route yet; see
// Deps.SetSessionLabel's own comment for why.
//
// The field is a pointer for the same reason handlePatchConfig's is: an
// absent key (400) and an explicit empty string are different requests. But
// unlike orchestratorSession, an explicit empty label here is not an error
// answered with 204 by coincidence — it is the one input this route treats
// as a deletion: internal/config.SetSessionLabel removes the session's
// entry entirely rather than persisting an empty string, so a config that
// only ever gained hand-written names never accumulates ones for sessions
// nobody remembers.
func (d Deps) handleSetSessionLabel(w http.ResponseWriter, r *http.Request) {
	if d.SetSessionLabel == nil {
		unavailable(w, "a configuration store")
		return
	}
	var body struct {
		Label *string `json:"label"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Label == nil {
		fail(w, http.StatusBadRequest, "label is required")
		return
	}
	if err := d.SetSessionLabel(r.PathValue("id"), *body.Label); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
