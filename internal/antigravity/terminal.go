package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// A terminal owns the whole lifetime of one launch. Only a stopped session
// can choose a new transport. Views borrow the runtime's single input lease.
type interactive struct {
	life       context.Context
	cli        string
	process    *codexruntime.Interactive
	models     []executor.ChatModel
	started    chan struct{}
	verified   chan struct{}
	confirming bool
	exited     chan struct{}
	delivered  chan struct{}
	failure    error
	seen       time.Time
	hasTurn    bool
}

const statusLifetime = 6 * time.Second

func (d *dialog) expireStatus(now time.Time) {
	if h := d.terminal; h != nil && !d.stopping && now.Sub(d.Session.ObservedAt) > statusLifetime {
		d.Session.Activity, d.Session.NeedsHuman, d.Session.Reason = "unknown", executor.Unknown, ""
	}
}

func (m *Manager) reserveTerminal(ctx context.Context, d *dialog, cli, model string) (executor.Session, error) {
	life, cancel := context.WithCancel(m.ctx)
	d.cancel = cancel
	h := &interactive{life: life, cli: cli, started: make(chan struct{}), verified: make(chan struct{}), delivered: make(chan struct{})}
	d.terminal = h
	s := &d.Session
	s.ModelID = model
	s.Lifecycle, s.Activity, s.NeedsHuman, s.PID = "live", "unknown", executor.Unknown, 0
	s.Capabilities = executor.Capabilities{Terminal: true, Stop: true, History: true, Resume: s.NativeID != ""}
	if s.NativeID == "" {
		if err := d.save(); err != nil {
			cancel()
			m.release(d)
			return *s, err
		}
		go func() {
			select {
			case <-life.Done():
			case <-h.started:
				return
			}
			d.mu.Lock()
			if h.process == nil {
				d.stopping = true
				d.finish(nil)
				m.release(d)
			}
			d.mu.Unlock()
		}()
		return *s, nil
	}
	h.confirming = true
	h.exited = make(chan struct{})
	h.hasTurn = true // An explicit resume never queues the first task.
	if err := m.begin(ctx, d, ""); err != nil {
		cancel()
		return *s, err
	}
	d.mu.Unlock()
	select {
	case <-h.verified:
	case <-ctx.Done():
	case <-time.After(8 * time.Second):
	case <-h.exited:
	}
	d.mu.Lock()
	if h.failure != nil {
		return *s, h.failure
	}
	if h.seen.IsZero() || d.stopping || h.life.Err() != nil {
		cancel()
		return *s, executor.ErrTerminalUnconfirmed
	}
	h.confirming = false
	return *s, nil
}

func (m *Manager) openTerminal(ctx context.Context, k executor.Key, cols, rows int) (executor.Terminal, error) {
	d := m.lookup(k)
	if d == nil {
		return nil, executor.ErrNotResumable
	}
	d.mu.Lock()
	h := d.terminal
	d.mu.Unlock()
	if h == nil {
		return nil, executor.ErrUnsupported
	}
	select {
	case <-h.started:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.done:
		return nil, executor.ErrUnavailable
	}
	d.mu.Lock()
	p, err := h.process, h.failure
	blocked := d.stopping || (d.Session.NativeID != "" && h.seen.IsZero())
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if blocked || p == nil {
		return nil, executor.ErrTerminalUnconfirmed
	}
	return p.View(ctx, cols, rows)
}

func (m *Manager) sendTerminal(ctx context.Context, d *dialog, msg executor.Message) (executor.Receipt, error) {
	receipt := executor.Receipt{State: executor.Failed, OperationID: msg.OperationID}
	d.mu.Lock()
	h := d.terminal
	if d.stopping || msg.OperationID == "" || msg.Text == "" || strings.ContainsRune(msg.Text, 0) || strings.HasPrefix(strings.TrimSpace(msg.Text), "/") || slices.Contains(d.Operations, msg.OperationID) {
		d.mu.Unlock()
		return receipt, executor.ErrConflict
	}
	if !msg.First {
		defer d.mu.Unlock()
		d.expireStatus(time.Now())
		if h.process == nil || d.Session.NativeID == "" || d.Session.Activity != "idle" || d.Session.NeedsHuman != executor.No {
			return receipt, executor.ErrConflict
		}
		d.Operations = append(d.Operations, msg.OperationID)
		d.Session.Activity = "unknown"
		h.hasTurn = false
		if err := d.save(); err != nil {
			return receipt, err
		}
		if err := h.process.Paste(msg.Text); err != nil {
			receipt.State = executor.DeliveryUnknown
			return receipt, errors.Join(err, executor.ErrDeliveryUnknown)
		}
		receipt.State = executor.Accepted
		return receipt, nil
	}
	if h.process != nil || len(d.Operations) != 0 || d.Session.NativeID != "" {
		d.mu.Unlock()
		return receipt, executor.ErrConflict
	}
	d.Operations = append(d.Operations, msg.OperationID)
	if err := d.save(); err != nil {
		d.mu.Unlock()
		return receipt, err
	}
	err := m.begin(ctx, d, msg.Text)
	if err != nil {
		d.cancel()
		d.mu.Unlock()
		return receipt, err
	}
	d.mu.Unlock()
	// A process or an idle prompt is not evidence of a submitted turn.
	select {
	case <-h.delivered:
		receipt.State = executor.Accepted
		return receipt, nil
	case <-d.done:
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}
	receipt.State = executor.DeliveryUnknown
	return receipt, executor.ErrDeliveryUnknown
}

func (m *Manager) lookupModels(ctx context.Context, cli string) []executor.ChatModel {
	m.mu.Lock()
	if len(m.cachedModels) > 0 && time.Since(m.modelsFetched) < 5*time.Minute {
		cached := slices.Clone(m.cachedModels)
		m.mu.Unlock()
		return cached
	}
	m.mu.Unlock()

	lookup, done := context.WithTimeout(ctx, 12*time.Second)
	defer done()
	models, err := Models(lookup, cli)
	if err != nil {
		m.mu.Lock()
		cached := slices.Clone(m.cachedModels)
		m.mu.Unlock()
		return cached
	}
	out := make([]executor.ChatModel, 0, len(models))
	for _, model := range models {
		out = append(out, executor.ChatModel{ModelID: model.ID, Name: model.Name})
	}
	m.mu.Lock()
	m.cachedModels = slices.Clone(out)
	m.modelsFetched = time.Now()
	m.mu.Unlock()
	return out
}

// The CLI accepts the initial prompt in argv. Only a fixed instruction and
// an opaque path go there. Never type into a startup or trust dialog.
func (m *Manager) begin(ctx context.Context, d *dialog, task string) error {
	h, s := d.terminal, d.Session
	h.models = m.lookupModels(ctx, h.cli)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dir, err := os.MkdirTemp("/tmp", "fd-agy-")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "status")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.Remove(dir)
		return err
	}
	prompt := filepath.Join(dir, "task.md")
	cleanup := func() {
		_ = listener.Close()
		_ = os.Remove(prompt)
		_ = os.Remove(dir)
	}
	const report = `exec /usr/bin/nc -U "$FLEETDECK_AGY_STATUS"`
	settings, err := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": report, "stack_with_default": true, "enabled": true}})
	if err != nil {
		cleanup()
		return err
	}
	args := []string{h.cli, "--no-server", "--settings", string(settings)}
	if s.ModelID != "" {
		modelArg := s.ModelID
		if s.Effort != "" && !hasKnownEffortSuffix(modelArg) {
			candidate := modelArg + "-" + s.Effort
			hasCandidate := slices.ContainsFunc(h.models, func(m executor.ChatModel) bool { return m.ModelID == candidate })
			hasExact := slices.ContainsFunc(h.models, func(m executor.ChatModel) bool { return m.ModelID == modelArg })
			if hasCandidate && !hasExact {
				modelArg = candidate
			}
		}
		args = append(args, "--model", modelArg)
	}
	if s.NativeID != "" {
		args = append(args, "--conversation", s.NativeID)
	} else {
		if task == "" {
			cleanup()
			return executor.ErrNotResumable
		}
		if err := os.WriteFile(prompt, []byte(task), 0600); err != nil {
			cleanup()
			return err
		}
		args = append(args, "--prompt-interactive", "Read and follow the complete Fleetdeck task in this private file: "+prompt)
	}
	env := append(userenv.Environ(), "FLEETDECK_AGY_STATUS="+path)
	p, err := codexruntime.StartInteractive(h.life, args, env, s.CWD)
	if err != nil {
		cleanup()
		return err
	}
	h.process = p
	d.Session.PID = p.PID()
	if err = d.save(); err != nil {
		p.Close()
		h.process = nil
		cleanup()
		return err
	}
	close(h.started)
	go m.watchTerminal(d, h, listener, prompt, cleanup)
	return nil
}

func (m *Manager) watchTerminal(d *dialog, h *interactive, listener *net.UnixListener, prompt string, cleanup func()) {
	timer := time.AfterFunc(15*time.Minute, func() { _ = os.Remove(prompt) })
	defer timer.Stop()
	go func() { <-h.process.Done(); _ = listener.Close() }()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			break
		}
		var status terminalStatus
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		err = json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&status)
		if err == nil {
			d.mu.Lock()
			if d.terminal != h {
				d.mu.Unlock()
				_ = conn.Close()
				break
			}
			err = d.observe(status, time.Now())
			if err != nil {
				h.failure = err
				d.cancel()
			}
			d.mu.Unlock()
		}
		_ = conn.Close()
	}
	h.process.Close()
	cleanup()
	d.mu.Lock()
	if h.confirming {
		// The caller owns the dialog until this terminal has confirmed its ID.
		// A failed switch may still restart ACP under the same file lock.
		close(h.exited)
		d.mu.Unlock()
		return
	}
	if d.terminal != h {
		// Transport was switched to ACP under d.owner lock; keep the dialog live.
		d.mu.Unlock()
		return
	}
	d.cancel()
	if h.failure == nil {
		d.stopping = true
	}
	d.finish(h.failure)
	d.mu.Unlock()
	m.release(d)
}

func (d *dialog) observe(st terminalStatus, now time.Time) error {
	h, s := d.terminal, &d.Session
	if st.ID == "" {
		if st.Pending || st.State == "authenticating" || st.State == "reviewing" {
			s.Activity, s.NeedsHuman, s.Reason = "waiting", executor.Yes, "Antigravity"
			s.ObservedAt = now
		}
		return nil
	}
	if s.NativeID != "" && s.NativeID != st.ID {
		return executor.ErrTerminalMismatch
	}
	if _, _, err := executor.ParseKey("antigravity:" + st.ID); err != nil {
		return executor.ErrTerminalMismatch
	}
	if st.Model.ID == "" {
		return nil
	}
	first := h.seen.IsZero()
	changed := false
	if !st.matches(*s, h.models) {
		// Only a launch is pinned to the requested model. A subsequent /model
		// belongs to the same verified process and conversation.
		if first && s.ModelID != "" {
			return executor.ErrTerminalMismatch
		}
		next := *s
		next.ModelID = ""
		next.Effort = ""
		for _, model := range h.models {
			if model.ModelID != st.Model.ID && model.Name != st.Model.ID {
				continue
			}
			if next.ModelID != "" {
				next.ModelID = ""
				break
			}
			next.ModelID = model.ModelID
		}
		if next.ModelID == "" && st.Model.ID != "" && (st.Model.Name == "" || st.Model.ID != st.Model.Name) {
			next.ModelID = st.Model.ID
		}
		if !st.matches(next, h.models) {
			if first {
				return executor.ErrTerminalMismatch
			}
			// Never cancel a live turn because the catalogue changed. Prevent
			// transfers and automated input until the model can be identified.
			s.Activity, s.NeedsHuman, s.Reason = "unknown", executor.Unknown, ""
			return nil
		}
		s.ModelID = next.ModelID
		changed = true
	}
	old, needs := s.Activity, s.NeedsHuman
	h.seen = now
	s.NativeID, s.ObservedAt = st.ID, now
	s.Model = &executor.Metric[string]{Value: st.Model.ID, ObservedAt: now, Source: "agy"}
	s.Capabilities.Resume = true
	s.Activity, s.NeedsHuman, s.Reason = "unknown", executor.Unknown, ""
	switch {
	case st.Pending || st.State == "reviewing" || st.State == "authenticating":
		s.Activity, s.NeedsHuman, s.Reason = "waiting", executor.Yes, "Antigravity"
	case st.State == "working" || st.State == "tool_use" || st.Queued > 0:
		s.Activity, s.NeedsHuman = "working", executor.No
	case st.State == "idle" && h.hasTurn:
		s.Activity, s.NeedsHuman = "idle", executor.No
	case st.State == "error":
		s.Activity, s.NeedsHuman = "error", executor.No
	}
	if st.ContextWindow.Size > 0 {
		tokens := st.ContextWindow.InputTokens + st.ContextWindow.OutputTokens
		s.Context = &executor.Metric[executor.ContextUse]{
			Value:      executor.ContextUse{Tokens: tokens, Window: st.ContextWindow.Size},
			ObservedAt: now,
			Source:     "agy",
		}
	}
	if changed || first || old != s.Activity || needs != s.NeedsHuman {
		if err := d.save(); err != nil {
			return err
		}
	}
	if first {
		close(h.verified)
	}
	if st.State == "working" || st.State == "tool_use" {
		h.hasTurn = true
		select {
		case <-h.delivered:
		default:
			close(h.delivered)
		}
	}
	return nil
}

// The CLI may report the display name in both model fields. A label is
// usable only when the ACP catalogue maps it to exactly one model.
type terminalStatus struct {
	State   string `json:"agent_state"`
	Pending bool   `json:"tool_confirmation_pending"`
	Queued  int    `json:"pending_input_count"`
	ID      string `json:"conversation_id"`
	Model   struct {
		ID     string `json:"id"`
		Name   string `json:"display_name"`
		Effort string `json:"effort"`
	}
	ContextWindow struct {
		InputTokens  int64 `json:"total_input_tokens"`
		OutputTokens int64 `json:"total_output_tokens"`
		Size         int64 `json:"context_window_size"`
	} `json:"context_window"`
}

func hasKnownEffortSuffix(modelID string) bool {
	for _, suffix := range []string{"-low", "-medium", "-high", "-xhigh"} {
		if strings.HasSuffix(modelID, suffix) {
			return true
		}
	}
	return false
}

func (st terminalStatus) matches(s executor.Session, models []executor.ChatModel) bool {
	if s.ModelID == "" {
		return false
	}
	if e := st.Model.Effort; e != "" {
		if s.Effort != "" && s.Effort != e {
			return false
		}
		if s.Effort == "" && hasKnownEffortSuffix(s.ModelID) && !strings.HasSuffix(s.ModelID, "-"+e) {
			return false
		}
	}
	if st.Model.ID == s.ModelID {
		return true
	}
	if st.Model.Effort != "" && st.Model.ID == s.ModelID+"-"+st.Model.Effort {
		return true
	}
	if s.Effort != "" && s.ModelID == st.Model.ID+"-"+s.Effort {
		return true
	}
	if st.Model.ID == "" || st.Model.Name != st.Model.ID {
		return false
	}
	found := false
	for _, m := range models {
		if m.Name != st.Model.Name {
			continue
		}
		if found || m.ModelID != s.ModelID {
			return false
		}
		found = true
	}
	return found
}
