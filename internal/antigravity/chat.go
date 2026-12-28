package antigravity

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	_ "image/jpeg" // Accepted ACP images.
	_ "image/png"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

type modelChange struct {
	id     string
	model  executor.ChatModel
	effort string
	result chan error
}

func (m *Manager) chatPage(ctx context.Context, k executor.Key, cursor string) (executor.HistoryPage, error) {
	if cursor != "" {
		return executor.HistoryPage{}, executor.ErrUnsupported
	}
	d := m.lookup(k)
	if d == nil {
		rows, e := m.history(ctx, k)
		return executor.HistoryPage{Entries: rows}, e
	}
	d.mu.Lock()
	if d.terminal != nil {
		d.mu.Unlock()
		rows, e := m.history(ctx, k)
		ctrl := executor.ChatControls{ViewMode: "terminal", CanSwitchView: d.Session.NativeID != ""}
		return executor.HistoryPage{Controls: &ctrl, Entries: rows}, e
	}
	defer d.mu.Unlock()
	c := d.controls
	c.Model = d.Session.ModelID
	c.Effort = d.Session.Effort
	c.ViewMode = "chat"
	c.CanSwitchView = d.Session.NativeID != ""
	c.Working = d.turn != ""
	c.Changing = d.change != nil
	meta := &executor.SessionMeta{
		NativeID:  d.Session.NativeID,
		CWD:       d.Session.CWD,
		GitBranch: executor.ReadGitBranch(d.Session.CWD),
	}
	if d.readOnly {
		meta.Sandbox = "read-only"
	}
	if d.Session.Context != nil && d.Session.Context.Value.Window > 0 {
		tok := d.Session.Context.Value.Tokens
		win := d.Session.Context.Value.Window
		meta.ContextTokens = tok
		meta.ContextWindow = win
		meta.ContextPercent = int((tok*100 + win/2) / win)
	}
	for _, srv := range d.mcpServers {
		if srv.Name != "" {
			meta.MCPServers = append(meta.MCPServers, executor.MCPServerInfo{Name: srv.Name, Status: "connected"})
		}
	}
	c.Session = meta
	entries := slices.Clone(d.history())
	if d.turn != "" && d.liveThought != "" {
		entries = append(entries, executor.Entry{
			ID:        "thought:" + d.turn + ":" + strconv.Itoa(len(entries)),
			Role:      "thinking",
			Text:      executor.RedactSecrets(d.liveThought),
			Streaming: true,
		})
	}
	return executor.HistoryPage{Controls: &c, Entries: entries}, nil
}

func (d *dialog) supports(text string, pics []executor.ChatImage) bool {
	if len(pics) > 0 && !d.controls.Images {
		return false
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return true
	}
	name := strings.Fields(text)[0][1:]
	return name != "" && slices.ContainsFunc(d.controls.Commands, func(c executor.ChatCommand) bool { return c.Name == name })
}

var errImage = errors.New("use up to four PNG or JPEG images, 6 MiB total, 16 megapixels each")

func validateImages(pics []executor.ChatImage) error {
	remaining := 6 << 20
	for _, pic := range pics {
		remaining -= len(pic.Data)
		cfg, format, err := image.DecodeConfig(bytes.NewReader(pic.Data))
		if len(pics) > 4 || remaining < 0 || err != nil || ("image/"+format) != pic.MIME || (format != "jpeg" && format != "png") || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > 16_000_000/cfg.Height {
			return errImage
		}
		if _, _, err := image.Decode(bytes.NewReader(pic.Data)); err != nil {
			return errImage
		}
	}
	return nil
}

// Chat never falls back to a text turn when the requested capability is absent.
func (m *Manager) Chat(ctx context.Context, k executor.Key, q executor.ChatAction) error {
	if q.Interrupt {
		return m.interrupt(ctx, k)
	}
	if len(q.Text) > 128<<10 {
		return executor.ErrUnsupported
	}
	if q.Effort != "" && q.Model == "" {
		if q.Text != "" || len(q.Images) > 0 {
			return executor.ErrConflict
		}
		return m.selectEffort(ctx, k, q.Effort)
	}
	if q.Model != "" {
		if q.Text != "" || len(q.Images) > 0 {
			return executor.ErrConflict
		}
		return m.selectModel(ctx, k, q.Model)
	}
	if len(q.Images) == 0 && strings.TrimSpace(q.Text) == "" {
		return executor.ErrUnsupported
	}
	if err := validateImages(q.Images); err != nil {
		return err
	}
	operation := rand.Text()
	if q.ClientID != "" {
		if _, _, e := executor.ParseKey("antigravity:" + q.ClientID); e != nil {
			return executor.ErrInvalidKey
		}
		operation = "chat:" + strings.ToLower(q.ClientID)
	}
	if q.Mode == "steer" {
		m.cancelActiveTurnForSteer(ctx, k)
	}
	_, err := m.submit(k, executor.Message{OperationID: operation, Text: q.Text}, q.Images, true)
	return err
}

func (m *Manager) cancelActiveTurnForSteer(ctx context.Context, k executor.Key) {
	d := m.lookup(k)
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.terminal != nil || d.stopping || d.turn == "" {
		d.mu.Unlock()
		return
	}
	waitCh := d.turnDone
	_ = d.write(frame{Method: "session/cancel", Params: params{SessionID: d.Session.NativeID}})
	clear(d.pending)
	d.waiting()
	d.mu.Unlock()
	if waitCh != nil {
		select {
		case <-waitCh:
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (m *Manager) selectModel(ctx context.Context, k executor.Key, id string) error {
	d := m.lookup(k)
	if d == nil {
		return executor.ErrUnavailable
	}
	d.mu.Lock()
	if d.terminal != nil || d.stopping || d.turn != "" || d.change != nil || len(d.pending) > 0 {
		d.mu.Unlock()
		return executor.ErrConflict
	}
	index := slices.IndexFunc(d.controls.Models, func(model executor.ChatModel) bool { return model.ModelID == id })
	if index < 0 {
		d.mu.Unlock()
		return executor.ErrUnsupported
	}
	if d.Session.ModelID == id {
		d.mu.Unlock()
		return nil
	}
	change := &modelChange{id: rand.Text(), model: d.controls.Models[index], result: make(chan error, 1)}
	d.change = change
	method := "session/set_model"
	var reqParams any = map[string]string{"sessionId": d.Session.NativeID, "modelId": id}
	if d.hasConfigOpts {
		method = "session/set_config_option"
		reqParams = map[string]string{"sessionId": d.Session.NativeID, "configId": "model", "value": id}
	}
	err := d.write(frame{ID: change.id, Method: method, Params: reqParams})
	if err != nil {
		d.change = nil
		d.cancel()
	}
	d.mu.Unlock()
	if err != nil {
		return executor.ErrDeliveryUnknown
	}
	// Only run reads stdout. A late response can still settle an uncertain change.
	select {
	case err := <-change.result:
		return err
	case <-d.done:
		return executor.ErrUnavailable
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(15 * time.Second):
		return executor.ErrDeliveryUnknown
	}
}

func (d *dialog) confirmModel(a packet) error {
	change := d.change
	d.change = nil
	if a.Error != nil {
		change.result <- errors.New("model change rejected by Antigravity")
		return nil
	}
	if change.effort != "" {
		d.Session.Effort = change.effort
		d.controls.Effort = change.effort
	} else {
		d.Session.ModelID = change.model.ModelID
		d.Session.Model = &executor.Metric[string]{Value: change.model.Name, Source: "ACP", ObservedAt: time.Now()}
	}
	err := d.save()
	change.result <- err
	return err
}

func (m *Manager) selectEffort(ctx context.Context, k executor.Key, effort string) error {
	d := m.lookup(k)
	if d == nil {
		return executor.ErrUnavailable
	}
	d.mu.Lock()
	if d.terminal != nil || d.stopping || d.turn != "" || d.change != nil || len(d.pending) > 0 || !d.hasConfigOpts {
		d.mu.Unlock()
		return executor.ErrConflict
	}
	if len(d.controls.Efforts) > 0 && !slices.Contains(d.controls.Efforts, effort) {
		d.mu.Unlock()
		return executor.ErrUnsupported
	}
	if d.Session.Effort == effort {
		d.mu.Unlock()
		return nil
	}
	change := &modelChange{id: rand.Text(), effort: effort, result: make(chan error, 1)}
	d.change = change
	err := d.write(frame{ID: change.id, Method: "session/set_config_option", Params: map[string]string{"sessionId": d.Session.NativeID, "configId": "effort", "value": effort}})
	if err != nil {
		d.change = nil
		d.cancel()
		d.mu.Unlock()
		return executor.ErrDeliveryUnknown
	}
	d.mu.Unlock()
	select {
	case err := <-change.result:
		return err
	case <-d.done:
		return executor.ErrUnavailable
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(15 * time.Second):
		return executor.ErrDeliveryUnknown
	}
}

func (m *Manager) ViewMode(k executor.Key) string {
	d := m.lookup(k)
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminal != nil {
		return "terminal"
	}
	return "chat"
}

func (m *Manager) ToolOutput(_ context.Context, k executor.Key, itemID string) (string, error) {
	d := m.lookup(k)
	if d == nil {
		return "", executor.ErrUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out, ok := d.toolOutputs[itemID]
	if !ok {
		return "", executor.ErrUnsupported
	}
	return out, nil
}

// SwitchView transitions a live Antigravity conversation between ACP chat mode
// and interactive terminal mode while holding its flock and preserving its key.
func (m *Manager) SwitchView(ctx context.Context, k executor.Key, mode string, interrupt bool) error {
	if mode != "chat" && mode != "terminal" {
		return executor.ErrUnsupported
	}
	d := m.lookup(k)
	if d == nil {
		return executor.ErrUnavailable
	}
	cli := m.cli()
	if cli == "" {
		return executor.ErrUnavailable
	}

	d.mu.Lock()
	if d.stopping || d.Session.NativeID == "" {
		d.mu.Unlock()
		return executor.ErrNotResumable
	}
	curMode := "chat"
	if d.terminal != nil {
		curMode = "terminal"
	}
	if curMode == mode {
		d.mu.Unlock()
		return nil
	}
	if curMode == "chat" {
		if (d.turn != "" || len(d.pending) > 0) && !interrupt {
			d.mu.Unlock()
			return executor.ErrConflict
		}
		if d.turn != "" {
			_ = d.write(frame{Method: "session/cancel", Params: params{SessionID: d.Session.NativeID}})
		}
		oldProc := d.procDone
		d.procDone = nil
		d.turn = ""
		d.liveThought = ""
		if d.turnDone != nil {
			close(d.turnDone)
			d.turnDone = nil
		}
		clear(d.pending)
		d.expire()
		d.cancel()
		if d.input != nil {
			_ = d.input.Close()
		}
		d.mu.Unlock()
		if oldProc != nil {
			select {
			case <-oldProc:
			case <-time.After(5 * time.Second):
				d.mu.Lock()
				select {
				case <-oldProc:
					d.finish(executor.ErrUnavailable)
					m.release(d)
				default:
					d.procDone = oldProc
				}
				d.mu.Unlock()
				return executor.ErrUnavailable
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.stopping {
			d.finish(nil)
			m.release(d)
			return executor.ErrUnavailable
		}
		_, err := m.reserveTerminal(ctx, d, cli, d.Session.ModelID)
		if err != nil {
			d.terminal = nil
			if d.stopping {
				d.finish(nil)
				m.release(d)
				return err
			}
			if restartErr := m.restoreChat(m.ctx, d, cli); restartErr != nil {
				return errors.Join(err, restartErr)
			}
			return err
		}
		if d.notify != nil {
			go d.notify()
		}
		return err
	}

	// Switching terminal -> chat.
	if d.Session.Activity == "working" && !interrupt {
		d.mu.Unlock()
		return executor.ErrConflict
	}
	d.refreshTranscript()
	oldTerm := d.terminal
	d.terminal = nil
	if d.cancel != nil {
		d.cancel()
	}
	d.mu.Unlock()
	if oldTerm != nil && oldTerm.process != nil {
		oldTerm.process.Close()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopping {
		d.finish(nil)
		m.release(d)
		return executor.ErrUnavailable
	}
	return m.restoreChat(ctx, d, cli)
}

// restoreChat transfers ownership to the new reader, or retires the dialog
// if neither transport survived. The caller holds d.mu.
func (m *Manager) restoreChat(ctx context.Context, d *dialog, cli string) error {
	cmd, err := m.startACP(ctx, d, cli, d.Session.ModelID)
	if err != nil {
		d.finish(err)
		m.release(d)
		return err
	}
	procDone := make(chan struct{})
	d.procDone = procDone
	go m.run(d, cmd, procDone)
	if d.notify != nil {
		go d.notify()
	}
	return nil
}
