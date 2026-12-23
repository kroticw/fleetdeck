package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// Only the dialog's reader may start a writer. It reaps the previous process
// before changing transport. A view owns an input lease, never the process.
type handoff struct {
	cli     string
	ready   chan error
	ctx     context.Context
	process *codexruntime.Interactive
}

func (d *dialog) canOpenTerminal() bool {
	return !d.stopping && d.terminal == nil && d.turn == "" && d.change == nil && len(d.pending) == 0 && len(d.Pending) == 0 &&
		d.Session.Activity == "idle" && d.Session.NativeID != "" && len(d.Operations) > 0
}

func (m *Manager) openTerminal(ctx context.Context, k executor.Key, cols, rows int) (executor.Terminal, error) {
	d := m.lookup(k)
	if d == nil {
		return nil, executor.ErrNotResumable
	}
	d.mu.Lock()
	if h := d.terminal; h != nil {
		p := h.process
		d.mu.Unlock()
		if p == nil {
			return nil, executor.ErrConflict
		}
		return p.View(ctx, cols, rows)
	}
	if !d.canOpenTerminal() || ctx.Err() != nil {
		d.mu.Unlock()
		return nil, errors.New("wait for Antigravity delivery, turn and requests to finish")
	}
	cli := m.cli()
	if enabled, _ := m.options(executor.Role(d.Session.Role)); !enabled || cli == "" {
		d.mu.Unlock()
		return nil, executor.ErrUnavailable
	}
	h := &handoff{cli: cli, ctx: ctx, ready: make(chan error, 1)}
	d.terminal = h
	d.cancel()
	d.mu.Unlock()
	select {
	case err := <-h.ready:
		if err != nil {
			return nil, err
		}
		return h.process.View(ctx, cols, rows)
	case <-d.done:
		return nil, executor.ErrUnavailable
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Called with d.mu held, after the ACP reader and process have both exited.
// There is no trusted "idle" indication for an interactive turn. Only a
// process exit (including an explicit /exit) allows ACP to load history again.
func (m *Manager) serveTerminal(d *dialog) (*exec.Cmd, error) {
	h, s := d.terminal, d.Session
	life, cancel := context.WithCancel(m.ctx)
	d.cancel = cancel
	d.Session.Activity = "working"
	d.Session.PID = 0
	d.Session.Capabilities.Send = false
	d.Session.Capabilities.Interrupt = false
	cli := h.cli
	models := d.controls.Models
	d.mu.Unlock()
	p, err := startVerified(life, h.ctx, cli, s, models)
	d.mu.Lock()
	if err == nil {
		d.Session.PID = p.PID()
		if err = d.save(); err == nil {
			h.process = p
		}
	}
	h.ready <- err
	d.mu.Unlock()
	if p != nil && err == nil {
		<-p.Done()
	}
	cancel()
	if p != nil {
		p.Close()
	}
	d.mu.Lock()
	d.terminal = nil
	if d.stopping || m.ctx.Err() != nil {
		return nil, executor.ErrUnavailable
	}
	old := d.Entries
	d.controls = executor.ChatControls{}
	cmd, reloadErr := m.startACP(m.ctx, d, cli, s.ModelID)
	if reloadErr != nil {
		d.Entries = old
	}
	return cmd, reloadErr
}

// agy may warn about a missing ID and continue into a new conversation.
// Require positive confirmation from the CLI's documented status line, never
// a title, screen text or the last conversation. Keep the payload off disk.
func startVerified(life, attach context.Context, cli string, s executor.Session, models []executor.ChatModel) (*codexruntime.Interactive, error) {
	dir, err := os.MkdirTemp("/tmp", "fd-agy-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(dir) }()
	path := dir + "/status"
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer func() { _ = listener.Close() }()
	// After confirmation agy still calls this command. Drain its input
	// without opening a connection to a socket that no longer exists.
	const report = `if [ -S "$FLEETDECK_AGY_STATUS" ]; then
    exec /usr/bin/nc -U "$FLEETDECK_AGY_STATUS"
fi
exec /bin/cat >/dev/null`
	settings, err := json.Marshal(map[string]any{"statusLine": map[string]any{
		"type": "command", "command": report, "stack_with_default": true, "enabled": true,
	}})
	if err != nil {
		return nil, err
	}
	argv := []string{cli, "--no-server", "--conversation", s.NativeID, "--settings", string(settings)}
	if s.ModelID != "" {
		argv = append(argv, "--model", s.ModelID)
	}
	env := append(userenv.Environ(), "FLEETDECK_AGY_STATUS="+path)
	p, err := codexruntime.StartInteractive(life, argv, env, s.CWD)
	if err != nil {
		return nil, err
	}
	wait, cancel := context.WithTimeout(attach, 7*time.Second)
	defer cancel()
	go func() {
		select {
		case <-wait.Done():
		case <-p.Done():
		}
		_ = listener.Close()
	}()
	for {
		conn, e := listener.AcceptUnix()
		if e != nil {
			p.Close()
			return nil, executor.ErrTerminalUnconfirmed
		}
		var state terminalStatus
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		e = json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&state)
		_ = conn.Close()
		if e != nil || state.ID == "" {
			continue
		}
		if state.ID == s.NativeID && state.Model.ID == "" && s.ModelID != "" {
			continue
		}
		if state.ID != s.NativeID || !state.matches(s, models) {
			p.Close()
			return nil, executor.ErrTerminalMismatch
		}
		return p, nil
	}
}

// The CLI may report the display name in both model fields. A label is
// usable only when the ACP catalogue maps it to exactly one model.
type terminalStatus struct {
	ID    string `json:"conversation_id"`
	Model struct {
		ID     string `json:"id"`
		Name   string `json:"display_name"`
		Effort string `json:"effort"`
	}
}

func (st terminalStatus) matches(s executor.Session, models []executor.ChatModel) bool {
	if s.ModelID == "" {
		return false
	}
	if e := st.Model.Effort; e != "" {
		if s.Effort != "" && s.Effort != e {
			return false
		}
		if s.Effort == "" && !strings.HasSuffix(s.ModelID, "-"+e) {
			return false
		}
	}
	if st.Model.ID == s.ModelID {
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
