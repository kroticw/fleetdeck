package codexruntime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// Interactive exposes the bounded PTY and single input lease to other local
// adapters without exposing Codex RPCs or the underlying process handles.
type Interactive struct{ *terminal }

func StartInteractive(ctx context.Context, argv, env []string, cwd string) (*Interactive, error) {
	t, err := startTerminal(ctx, argv, env, cwd, 110, 32, 4<<20)
	if err != nil {
		return nil, err
	}
	return &Interactive{t}, nil
}

func (t *Interactive) PID() int { return t.cmd.Process.Pid }

func (t *Interactive) Done() <-chan struct{} { return t.done }

func (t *Interactive) View(ctx context.Context, cols, rows int) (executor.Terminal, error) {
	_, _, lost, _ := t.output(0)
	var off uint64
	if lost {
		point, err := t.repaint(ctx)
		if err != nil {
			return nil, err
		}
		off = point.offset
	}
	v := t.attach(off)
	if v.Writable() {
		if err := v.Resize(ctx, cols, rows); err != nil {
			_ = v.Close()
			return nil, err
		}
	}
	return v, nil
}

// Paste serializes a single bracketed paste with human keystrokes. Never
// accept control sequences from a card or a transfer summary.
func (t *Interactive) Paste(text string) error {
	if len(text) > 60<<10 || strings.IndexFunc(text, func(r rune) bool { return r < 32 && r != '\n' && r != '\t' || r >= 127 && r <= 159 }) >= 0 {
		return errors.New("unsafe or oversized terminal input")
	}
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if t.closing || isDone(t.done) {
		return executor.ErrUnavailable
	}
	if err := t.master.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	_, err := t.master.WriteString("\x1b[200~" + text + "\x1b[201~\r")
	return err
}

// ReadyForPaste refuses startup dialogs. A later full repaint invalidates
// the previous prompt, including after a trust or permission question.
func (t *Interactive) ReadyForPaste(model, dialog string, prompts ...string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := string(t.tail)
	if i := strings.LastIndex(s, "\x1b[2J"); i >= 0 {
		s = s[i:]
	}
	latest := -1
	for _, prompt := range prompts {
		latest = max(latest, strings.LastIndex(s, prompt))
	}
	return latest > strings.LastIndex(s, dialog) && strings.LastIndex(s, model) > latest
}
