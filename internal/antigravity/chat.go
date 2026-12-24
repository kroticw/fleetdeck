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
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

type modelChange struct {
	id     string
	model  executor.ChatModel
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
		return executor.HistoryPage{Entries: rows}, e
	}
	defer d.mu.Unlock()
	c := d.controls
	c.Model = d.Session.ModelID
	c.Working = d.turn != ""
	c.Changing = d.change != nil
	return executor.HistoryPage{Controls: &c, Entries: slices.Clone(d.history())}, nil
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
	if q.Interrupt || len(q.Text) > 128<<10 {
		return executor.ErrUnsupported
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
	_, err := m.submit(k, executor.Message{OperationID: operation, Text: q.Text}, q.Images, true)
	return err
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
	err := d.write(frame{ID: change.id, Method: "session/set_model", Params: map[string]string{"sessionId": d.Session.NativeID, "modelId": id}})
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
	d.Session.ModelID = change.model.ModelID
	d.Session.Model = &executor.Metric[string]{Value: change.model.Name, Source: "ACP", ObservedAt: time.Now()}
	err := d.save()
	change.result <- err
	return err
}
