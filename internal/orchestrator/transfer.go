package orchestrator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
)

type TransferRequest struct {
	ConfirmedDirectory string `json:"confirmedDirectory,omitempty"`
	StoppedSession     string `json:"stoppedSession,omitempty"`
	Kind               string `json:"kind"`
	Card               string `json:"card"`
	ExpectedSession    string `json:"expectedSession"`
	Executor           string `json:"executor"`
	TargetSession      string `json:"targetSession"`
	Lang               string `json:"lang"`
	Action             string `json:"action"`
	Revision           string `json:"revision"`
	Summary            string `json:"summary"`
}

type TransferView struct {
	Directory       string   `json:"directory,omitempty"`
	Recovery        string   `json:"recovery,omitempty"`
	WorktreeBlocked bool     `json:"worktreeBlocked,omitempty"`
	Source          string   `json:"source,omitempty"`
	Executor        string   `json:"executor,omitempty"`
	History         []string `json:"history,omitempty"`
	ID              string   `json:"operationId"`
	State           string   `json:"state"`
	Revision        string   `json:"revision"`
	Target          string   `json:"target"`
	Summary         string   `json:"summary"`
	Warning         string   `json:"warning"`
	CanInterrupt    bool     `json:"canInterrupt"`
}

type Draft struct {
	Directory                                                 string
	Recovery                                                  string
	WorktreeBlocked                                           bool
	History                                                   []string
	Revision, Summary, Activity, CWD, Warning, Checkout, Turn string
	Owner                                                     board.OwnerRevision
	CanInterrupt                                              bool
}

type TransferOps struct {
	Current   func(TransferRequest) (string, error)
	Validate  func(context.Context, TransferRequest, Draft, string) error
	Inspect   func(context.Context, TransferRequest) (Draft, error)
	Prepare   func(context.Context, TransferRequest, Draft) (string, error)
	Interrupt func(context.Context, string, string) error
	Stop      func(context.Context, string) error
	Bind      func(TransferRequest, Draft, string) error
	Send      func(context.Context, string, string, string, bool) error
	Reconcile func(context.Context, string, string) (executor.DeliveryState, error)
}

type transferRecord struct {
	Fleet   string
	Request TransferRequest
	View    TransferView
	Digest  string
	Turn    string
}

// Transfers serializes transitions, never the operator's thinking time.
// The file is the durable point of reference when the window reconnects.
type Transfers struct {
	// Gate excludes concurrent changes to an assignment during a handoff.
	Gate    sync.RWMutex
	mu      sync.Mutex
	dir     string
	records map[string]transferRecord
	loadErr error
}

func NewTransfers(dir string) *Transfers {
	t := &Transfers{dir: dir, records: map[string]transferRecord{}}
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.loadErr = err
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		var row transferRecord
		raw, e := os.ReadFile(filepath.Join(dir, f.Name()))
		if e != nil || json.Unmarshal(raw, &row) != nil || row.View.ID+".json" != f.Name() {
			t.loadErr = errors.New("invalid transfer journal")
			break
		}
		t.records[row.View.ID] = row
	}
	return t
}

func (t *Transfers) save(r transferRecord) error {
	safe := r
	safe.View.Summary = ""
	safe.View.History = nil
	safe.View.Warning = ""
	data, err := json.Marshal(safe)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(t.dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(t.dir, ".transfer-")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp.Name(), filepath.Join(t.dir, r.View.ID+".json")); err != nil {
		return err
	}
	t.records[r.View.ID] = r
	return nil
}

func pendingState(state string) bool {
	switch state {
	case "starting", "prepared", "stopping", "source_stopped", "binding", "bound", "unknown":
		return true
	}
	return false
}

// CheckSession reads the other panel's journal at the time of the request.
// A snapshot taken at dev startup misses subsequent handoffs.
func CheckSession(dir, key string) error {
	t := NewTransfers(dir)
	if t.loadErr != nil || t.Reserved(key) || t.Retired(key) {
		return executor.ErrConflict
	}
	return nil
}

// Request resolves an action by the original preview. The action body does
// not carry a trustworthy card or transfer kind.
func (t *Transfers) Request(fleet, id string) (TransferRequest, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r, ok := t.records[id]
	if !ok || t.loadErr != nil || r.Fleet != fleet {
		return TransferRequest{}, false
	}
	return r.Request, true
}

func (t *Transfers) Reserved(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.records {
		if pendingState(r.View.State) && (r.Request.ExpectedSession == key || r.View.Target == key) {
			return true
		}
	}
	return false
}

// Retired sessions keep their history. Old wakeups and queued messages must
// never reopen them after their assignment has moved.
func (t *Transfers) Retired(key string) bool {
	if key == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.records {
		if r.Request.ExpectedSession == key && (r.View.State == "sent" || r.View.State == "reviewed") {
			return true
		}
	}
	return false
}

func (t *Transfers) Previous(fleet, key string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var paths []string
	for _, r := range t.records {
		if r.Fleet == fleet && r.Request.Card != "" && r.Request.ExpectedSession == key && (r.View.State == "sent" || r.View.State == "reviewed" || r.View.State == "unknown" || r.View.State == "bound") {
			paths = append(paths, r.Request.Card)
		}
	}
	return paths
}

func (t *Transfers) Do(ctx context.Context, fleet, id string, in TransferRequest, ops TransferOps) (TransferView, error) {
	if in.Action == "confirm" || in.Action == "interrupt" || in.Action == "reconcile" || in.Action == "reviewed" {
		t.Gate.Lock()
		defer t.Gate.Unlock()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.loadErr != nil {
		return TransferView{}, t.loadErr
	}
	r, ok := t.records[id]
	if id == "" {
		if (in.Kind != "card" && in.Kind != "orchestrator") || in.Executor == "" || in.ConfirmedDirectory != "" || in.StoppedSession != "" || in.Action != "" || in.Summary != "" || in.Revision != "" {
			return TransferView{}, ErrBadRequest
		}
		if provider, err := executor.ParseID(in.Executor); err != nil || (in.Kind == "orchestrator" && (provider == executor.Junie || provider == executor.Antigravity)) {
			return TransferView{}, ErrBadRequest
		}
		for _, old := range t.records {
			if old.Fleet == fleet && old.Request.Kind == in.Kind && old.Request.Card == in.Card && pendingState(old.View.State) {
				return old.View, nil
			}
		}
		r = transferRecord{Fleet: fleet, Request: in, View: TransferView{ID: rand.Text(), Source: in.ExpectedSession, Executor: in.Executor, Target: in.TargetSession}}
	} else if !ok || r.Fleet != fleet {
		return TransferView{}, ErrBadRequest
	}
	v := &r.View
	req := r.Request
	save := func(state string) error {
		if state != "preview" {
			v.History = nil
			v.Summary = ""
		}
		v.State = state
		return t.save(r)
	}
	finish := func(state string, issue error) (TransferView, error) {
		if issue != nil {
			v.Warning = issue.Error()
		}
		if err := save(state); err != nil {
			return *v, err
		}
		return *v, nil
	}
	if id != "" && in.Action == "" {
		return *v, nil
	}
	if pendingState(v.State) && (in.Action == "reconcile" || in.Action == "reviewed") && ops.Current != nil {
		owner, err := ops.Current(req)
		if err != nil {
			return *v, err
		}
		switch {
		case owner == req.ExpectedSession && v.State != "bound" && v.State != "unknown":
			return finish("rejected", errors.New("assignment unchanged. Check the prepared session before starting a new transfer"))
		case owner != v.Target || owner == "":
			return *v, executor.ErrConflict
		case v.State == "binding":
			return finish("reviewed", errors.New("assignment saved before shutdown. No message was sent. Continue manually in the target session"))
		case in.Action == "reviewed" && (v.State == "unknown" || v.State == "bound"):
			v.Warning = ""
			return finish("reviewed", nil)
		}
	}
	if pendingState(v.State) || v.State == "reviewed" || v.State == "sent" || v.State == "cancelled" || v.State == "rejected" {
		if in.Action == "reconcile" && (v.State == "unknown" || v.State == "bound") && ops.Reconcile != nil {
			state, err := ops.Reconcile(ctx, v.ID, v.Target)
			if err != nil {
				return *v, err
			}
			if state == executor.Accepted {
				v.Warning = ""
				return finish("sent", nil)
			}
		}
		return *v, nil
	}
	if in.Action == "cancel" {
		v.Summary = ""
		return finish("cancelled", nil)
	}
	if in.Action == "interrupt" {
		if v.State != "waiting" || !v.CanInterrupt || ops.Interrupt == nil {
			return *v, executor.ErrUnsupported
		}
		before, e := ops.Inspect(ctx, req)
		if e != nil {
			return *v, e
		}
		if before.Activity == "working" && before.Turn == r.Turn && before.CanInterrupt && in.Revision == v.Revision {
			if err := ops.Interrupt(ctx, req.ExpectedSession, r.Turn); err != nil {
				return *v, err
			}
		}
	}
	d, err := ops.Inspect(ctx, req)
	if err != nil {
		return *v, err
	}
	v.Directory, v.Recovery, v.WorktreeBlocked = d.Directory, d.Recovery, d.WorktreeBlocked
	v.Revision, v.Warning, v.CanInterrupt = d.Revision, d.Warning, d.CanInterrupt
	r.Turn = d.Turn
	if d.Activity != "idle" {
		v.Summary = ""
		return finish("waiting", nil)
	}
	v.Summary = d.Summary
	v.History = d.History
	if in.Action != "confirm" || in.Revision != d.Revision || v.State != "preview" {
		if err := save("preview"); err != nil {
			return *v, err
		}
		if in.Action == "confirm" {
			return *v, executor.ErrConflict
		}
		return *v, nil
	}
	if d.Directory != "" && (d.Recovery == "" || d.CWD != d.Directory || in.ConfirmedDirectory != d.Directory) {
		return *v, executor.ErrConflict
	}
	if d.WorktreeBlocked || (d.Recovery != "" && (req.Kind != "card" || req.ExpectedSession == "" || d.CWD == "" || d.Checkout == "" ||
		(d.Recovery == "unknown" && in.StoppedSession != req.ExpectedSession))) {
		return *v, executor.ErrConflict
	}
	if req.ExpectedSession == "" {
		if req.Kind != "card" {
			return *v, ErrBadRequest
		}
		if err := ops.Bind(req, d, ""); err != nil {
			return *v, err
		}
		return finish("sent", nil)
	}
	if req.Executor == "claude" && strings.ContainsAny(in.Summary, "\r\n") {
		return *v, errors.New("use a single line for the Claude Code terminal")
	}
	if strings.TrimSpace(in.Summary) == "" || len(in.Summary) > 48000 {
		return *v, ErrBadRequest
	}
	for _, other := range t.records {
		if pendingState(other.View.State) && (other.Request.ExpectedSession == req.ExpectedSession || other.View.Target == req.ExpectedSession || other.Fleet == fleet && other.Request.Kind == req.Kind && other.Request.Card == req.Card) {
			return *v, executor.ErrConflict
		}
	}
	r.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(in.Summary)))
	v.Summary = ""
	if err := save("starting"); err != nil {
		return *v, err
	}
	v.Target, err = ops.Prepare(ctx, req, d)
	if err != nil {
		if errors.Is(err, executor.ErrStarting) {
			return finish("starting", err)
		}
		return finish("rejected", err)
	}
	if err = save("prepared"); err != nil {
		return *v, err
	}
	if ops.Validate != nil {
		if err = ops.Validate(ctx, req, d, v.Target); err != nil {
			return finish("rejected", err)
		}
	}
	check, err := ops.Inspect(ctx, req)
	if err != nil {
		return finish("rejected", err)
	}
	if check.Revision != d.Revision || check.Activity != "idle" || check.WorktreeBlocked || check.Recovery != d.Recovery || check.Directory != d.Directory {
		return finish("rejected", executor.ErrConflict)
	}
	if err = save("stopping"); err != nil {
		return *v, err
	}
	// Inspect rechecked the source after preparing the target. An unavailable
	// source was explicitly attested by the operator for this revision.
	if d.Recovery != "dead" && d.Recovery != "unknown" {
		if err = ops.Stop(ctx, req.ExpectedSession); err != nil {
			return finish("stopping", err)
		}
	}
	if err = save("source_stopped"); err != nil {
		return *v, err
	}
	if ops.Validate != nil {
		if err = ops.Validate(ctx, req, d, v.Target); err != nil {
			return finish("rejected", err)
		}
	}
	if err = save("binding"); err != nil {
		return *v, err
	}
	if err = ops.Bind(req, d, v.Target); err != nil {
		return finish("rejected", err)
	}
	if err = save("bound"); err != nil {
		return *v, err
	}
	if ops.Current != nil {
		owner, e := ops.Current(req)
		if e != nil || owner != v.Target {
			return finish("rejected", executor.ErrConflict)
		}
	}
	if err = ops.Send(ctx, v.ID, v.Target, in.Summary, req.TargetSession == ""); err != nil {
		return finish("unknown", err)
	}
	return finish("sent", nil)
}
