package orchestrator

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
)

var (
	// ErrCardTaken is a card whose session field already names one. Nothing was
	// done.
	ErrCardTaken = errors.New("the card already names a session")
	// ErrNoCard is a dispatch for a card that cannot be read. Nothing was done.
	ErrNoCard = errors.New("the card cannot be read")
	// ErrNoRepo is a card that names no repository a worker could start in.
	// Nothing was done.
	ErrNoRepo = errors.New("the card names no repository to work in")
)

// Work is one card handed to a session of its own: the card's path, and the
// language the session is spoken to in (see Lang), which is the page's.
type Work struct {
	Card string
	Lang string
}

// Dispatcher starts a session for a card and hands the card to it.
//
// The order it does that in is the whole of why this exists, and it is not
// free to change: the session is started with no prompt, its short id is
// written into the card, and the task is sent last. A session told to work a
// card before its own id is on it starts by writing the field itself, and from
// then on the panel's copy of the card and the agent's diverge — silently,
// because both writes succeed.
//
// Every reach outside is a function, as the Appointer's are, and for the same
// reason: which runtime is behind them is the fleet's business.
type Dispatcher struct {
	TeamBrief func(card, session string) string
	// Executors start and task the sessions; a card's executor field picks
	// one. An executor that cannot start or send refuses its cards rather
	// than another executor starting them.
	Executors *executor.Registry
	// SetFields writes frontmatter fields in one write, refusing them all when
	// the card no longer holds a value a write was made against
	// (board.SetFields). An error wrapping board.ErrWrittenNotCommitted is a
	// write that reached the card without its commit, and the dispatch goes on
	// past it.
	SetFields func(path string, writes []board.FieldWrite) error
	// Home is the directory a card's repo field is read from: a worker starts
	// in Home/<repo>, the checkout its card names, and a card naming none that
	// exists is refused rather than started somewhere else (Workdir).
	Home string
	// MaxConcurrent bounds parallel dispatches of distinct cards on one fleet.
	// Zero defaults to 4. Dispatching the same card twice concurrently still
	// immediately returns ErrBusy.
	MaxConcurrent int

	mu       sync.Mutex
	inFlight map[string]bool
	active   int
}

func (d *Dispatcher) acquireCard(cardPath string) bool {
	clean := filepath.Clean(cardPath)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inFlight == nil {
		d.inFlight = make(map[string]bool)
	}
	limit := d.MaxConcurrent
	if limit <= 0 {
		limit = 4
	}
	if d.inFlight[clean] || d.active >= limit {
		return false
	}
	d.inFlight[clean] = true
	d.active++
	return true
}

func (d *Dispatcher) releaseCard(cardPath string) {
	clean := filepath.Clean(cardPath)
	d.mu.Lock()
	delete(d.inFlight, clean)
	if d.active > 0 {
		d.active--
	}
	d.mu.Unlock()
}

// Dispatch hands one card to a session. An error means the request was refused
// and nothing was done; everything attempted is in the Result, in order: the
// session, the card's session field, its stage, the task. The first step that
// fails ends it, and a session already started is named in the Result whatever
// happened after — it is running, and nothing on the board points at it.
func (d *Dispatcher) Dispatch(ctx context.Context, w Work) (Result, error) {
	if w.Card == "" {
		return Result{}, fmt.Errorf("%w: a dispatch must name the card it hands over", ErrBadRequest)
	}
	card, err := board.ParseCard(w.Card)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrNoCard, err)
	}
	if card.ParseError != "" {
		return Result{}, fmt.Errorf("%w: %s", ErrNoCard, card.ParseError)
	}
	if card.Session != "" {
		return Result{}, fmt.Errorf("%w: %s", ErrCardTaken, card.Session)
	}
	if err := board.CheckCardUnblocked(card); err != nil {
		return Result{}, err
	}
	var adapter executor.Adapter
	if d.Executors != nil {
		adapter, err = d.Executors.ForID(executor.ID(card.Executor))
	}
	if d.Executors == nil || err != nil || adapter.Start == nil || adapter.Send == nil {
		return Result{}, fmt.Errorf("%w: executor %s is not configured", ErrCannotStart, card.Executor)
	}
	cwd, err := Workdir(d.Home, card.Repo)
	if err != nil {
		return Result{}, err
	}
	if !d.acquireCard(w.Card) {
		return Result{}, ErrBusy
	}
	defer d.releaseCard(w.Card)

	var res Result
	refuse := func(name string, err error) (Result, error) {
		res.Steps = append(res.Steps, Step{Name: name, Error: err.Error()})
		return res, nil
	}
	done := func(name, note string) {
		res.Steps = append(res.Steps, Step{Name: name, Note: note})
	}

	lang := Lang(w.Lang)
	name := sessionName(lang, card.ID, card.Title)
	// Start returns once the session is up; a key returned with an error is
	// a session that may still come up, and is named in the Result.
	session, err := adapter.Start(ctx, executor.StartRequest{Role: executor.Worker, Card: w.Card, CWD: cwd, Name: name})
	short := string(session.Key)
	res.Session = short
	if err != nil {
		return refuse("session", err)
	}
	done("session", fmt.Sprintf("started %s in %s", short, cwd))

	// Both writes carry what the card held when it was read: between the read
	// and here the card may have been moved by a hand or by its own agent, and
	// writing over that is the thing the precondition exists to stop.
	//
	// stage is written by the panel rather than left to the agent because the
	// card was moved into the column by a hand, and the board refuses a started
	// stage while the session field is empty -- so the session goes first, in
	// the same write: one write, and one commit naming both. Written apart, a
	// slow machine committed the stage under the session's message.
	empty := ""
	note, err := written(d.SetFields(w.Card, []board.FieldWrite{
		{Field: "session", Value: short, Expect: &empty},
		{Field: "stage", Value: "active", Expect: &card.Stage},
	}))
	if err != nil {
		if (adapter.ID == executor.Junie || adapter.ID == executor.Antigravity) && adapter.Stop != nil {
			releaseErr := adapter.Stop(context.WithoutCancel(ctx), session.Key)
			return refuse("card", errors.Join(err, releaseErr))
		}
		var fe *board.FieldError
		if errors.As(err, &fe) && fe.Field == "stage" {
			return refuse("stage", err)
		}
		return refuse("card", fmt.Errorf("%s is running, and the card does not name it: %w", short, err))
	}
	done("card", "session -> "+short+note)
	done("stage", "stage -> active"+note)

	// The refusal carries the task itself: the card names the session and the
	// session runs, so what is left for a hand to do is send this line into it.
	task := Task(lang, w.Card)
	if adapter.ID != executor.Claude {
		task = CodexTask(lang, w.Card)
	}
	if d.TeamBrief != nil {
		task += d.TeamBrief(card.ID, short)
	}
	return d.task(ctx, res, adapter, short, task)
}

// task sends the task once. Only an accepted receipt is delivery; an
// unconfirmed one is never sent again, since a second copy is a second task.
func (d *Dispatcher) task(ctx context.Context, res Result, adapter executor.Adapter, key, task string) (Result, error) {
	op := rand.Text()
	receipt, err := adapter.Send(ctx, executor.Key(key), executor.Message{OperationID: op, Text: task, First: true})
	switch {
	case err == nil && receipt.State == executor.Accepted:
		res.Steps = append(res.Steps, Step{Name: "task", Note: "delivered to " + key})
		res.OK = true
	case adapter.ID == executor.Antigravity && (receipt.State == executor.DeliveryUnknown || receipt.State == executor.Queued || errors.Is(err, executor.ErrDeliveryUnknown)):
		res.Steps = append(res.Steps, Step{Name: "task", Error: "Antigravity delivery is unconfirmed. Open the session to check pending requests and history. Do not resend the task."})
	case adapter.ID == executor.Antigravity:
		res.Steps = append(res.Steps, Step{Name: "task", Error: "Antigravity could not start the task. Check the session and its history."})
	case receipt.State == executor.DeliveryUnknown || receipt.State == executor.Queued || errors.Is(err, executor.ErrDeliveryUnknown):
		res.Steps = append(res.Steps, Step{Name: "task", Error: fmt.Sprintf("delivery to %s is not confirmed (operation %s); check the session before sending the task again: %s", key, op, task)})
	default:
		if err == nil {
			err = errors.New("the session rejected the task")
		}
		res.Steps = append(res.Steps, Step{Name: "task", Error: fmt.Sprintf("%v — %s is running and the card names it; send the task by hand: %s", err, key, task)})
	}
	return res, nil
}

// Workdir is the checkout a card's repo field names under home
// (board.RepoDir), and home itself for a card with no repo: the operator's
// rule is that work with no repo is done in ~ (T-134). It must be a
// directory; anything else is ErrNoRepo with the reason.
func Workdir(home, repo string) (string, error) {
	dir, err := board.RepoDir(home, repo)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoRepo, err)
	}
	return dir, nil
}

// written reads a SetField's error the way the server reads it: a field that
// reached the card and whose commit did not happen is a write that happened.
// Refused as a failure, the dispatch would stop with the card naming a session
// that never gets its task. What it returns is the note the step carries then —
// the commit is missing and why — and the error for any other failure.
func written(err error) (string, error) {
	if !errors.Is(err, board.ErrWrittenNotCommitted) {
		return "", err
	}
	why := strings.TrimPrefix(err.Error(), board.ErrWrittenNotCommitted.Error()+": ")
	return " (written, not committed: " + why + ")", nil
}

// Task is what a worker session is sent, in lang: one line naming its card,
// the same whichever card it is. One line for the reason Message is one — a
// multi-line reply can be left sitting in the prompt unsent.
func Task(lang, cardPath string) string {
	return fmt.Sprintf(words[Lang(lang)].task, "`"+cardPath+"`")
}

// CodexTask is Task for a Codex session. Codex has no card-keeping skill -- it
// is a Claude Code plugin, and Codex picks a skill up only when it matches the
// task, from a place that varies with its version and CODEX_HOME -- so the
// rules the skill gives are in the line itself.
func CodexTask(lang, cardPath string) string {
	return fmt.Sprintf(words[Lang(lang)].codexTask, "`"+cardPath+"`")
}

// maxSessionNameRunes bounds a session's name: a row of `claude agents` and of
// the panel's session list, not a place for the whole title.
const maxSessionNameRunes = 60

// sessionName is the name a card's session is started under: the card's number
// and title, because the session list shows no card and the name is what says
// what the session is busy with. A card with no number gets the worker's name,
// in lang.
func sessionName(lang, id, title string) string {
	if id == "" {
		return words[Lang(lang)].workerName
	}
	name := strings.TrimSpace(id + " " + title)
	if r := []rune(name); len(r) > maxSessionNameRunes {
		name = strings.TrimSpace(string(r[:maxSessionNameRunes-1])) + "…"
	}
	return name
}
