package antigravity

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
)

type property struct {
	Type, Title, Description string
	Enum                     []string
	OneOf                    []struct{ Const, Title string }
}

type request struct {
	view    executor.PendingRequest
	id      json.RawMessage
	choices map[string]map[string]string
	grants  map[string]string
}

func (d *dialog) waiting() {
	d.Pending = nil
	for _, token := range slices.Sorted(maps.Keys(d.pending)) {
		v := d.pending[token].view
		if v.Kind != "userInput" {
			d.Pending = append(d.Pending, executor.Entry{ID: rand.Text(), Role: "expiredPermission", Text: "Permission expired. Wait for a new request."})
			continue
		}
		for _, q := range v.Questions {
			if q.IsSecret {
				continue
			}
			text := q.Question
			if len(q.Options) > 0 {
				text += "\n" + strings.Join(q.Options, " · ")
			}
			d.Pending = append(d.Pending, executor.Entry{ID: rand.Text(), Role: "interruptedQuestion", Text: text})
		}
	}
	d.Session.NeedsHuman = executor.No
	d.Session.Reason = ""
	if len(d.pending) > 0 {
		d.Session.NeedsHuman = executor.Yes
		d.Session.Reason = "Antigravity"
	}
}

func (d *dialog) ask(a packet) error {
	p := a.Params
	r := request{id: a.ID, view: executor.PendingRequest{Method: a.Method, Token: rand.Text(), CWD: d.Session.CWD}, choices: make(map[string]map[string]string), grants: make(map[string]string)}
	refuse := func() error {
		d.appendEntry("error", "Unsupported Antigravity request: "+a.Method)
		return d.write(frame{ID: a.ID, Error: map[string]any{"code": -32601, "message": "Unsupported request"}})
	}
	if p.SessionID != d.Session.NativeID || d.turn == "" {
		return refuse()
	}
	switch a.Method {
	case "session/request_permission":
		if d.readOnly && acp.IsMutatingPermission(p.ToolCall.Kind, p.ToolCall.Title) {
			for _, o := range p.Options {
				if o.Kind == "reject_once" {
					return d.write(frame{ID: a.ID, Result: map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": o.OptionID}}})
				}
			}
			return d.write(frame{ID: a.ID, Result: map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}})
		}
		r.view.Kind = "command"
		if p.ToolCall.Kind == "edit" {
			r.view.Kind = "fileChange"
		}
		r.view.Command = p.ToolCall.Title
		r.view.Reason = string(p.ToolCall.RawInput)
		// Never translate a single approval into a persistent grant.
		for _, o := range p.Options {
			if o.Kind == "allow_once" {
				r.grants["accept"] = o.OptionID
			}
			if o.Kind == "reject_once" {
				r.grants["decline"] = o.OptionID
			}
		}
	case "elicitation/create":
		props := p.RequestedSchema.Properties
		if (p.Mode != "" && p.Mode != "form") || len(props) == 0 {
			return refuse()
		}
		r.view.Kind = "userInput"
		for _, id := range slices.Sorted(maps.Keys(props)) {
			v := props[id]
			if v.Type != "string" {
				return refuse()
			}
			if root, ok := strings.CutSuffix(id, "_other"); ok && props[root].Type != "" {
				continue
			}
			q := executor.Question{ID: id, Header: p.Message, Question: cmp.Or(v.Title, v.Description, id), IsOther: props[id+"_other"].Type == "string"}
			choices := map[string]string{}
			for _, o := range v.OneOf {
				title := cmp.Or(o.Title, o.Const)
				if _, dup := choices[title]; dup {
					return refuse()
				}
				choices[title] = o.Const
				q.Options = append(q.Options, title)
			}
			for _, s := range v.Enum {
				choices[s] = s
				q.Options = append(q.Options, s)
			}
			r.choices[id] = choices
			r.view.Questions = append(r.view.Questions, q)
		}
	default:
		return refuse()
	}
	for token, old := range d.pending {
		if string(old.id) == string(a.ID) {
			delete(d.pending, token)
		}
	}
	d.pending[r.view.Token] = r
	d.waiting()
	return d.save()
}

func (m *Manager) requests(_ context.Context, k executor.Key) ([]executor.PendingRequest, error) {
	out := []executor.PendingRequest{}
	d := m.lookup(k)
	if d == nil {
		return out, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.pending {
		out = append(out, r.view)
	}
	slices.SortFunc(out, func(a, b executor.PendingRequest) int { return strings.Compare(a.Token, b.Token) })
	return out, nil
}

func (r request) reply(a executor.Answer) (any, error) {
	if r.view.Kind != "userInput" {
		outcome := map[string]string{"outcome": "cancelled"}
		if id := r.grants[a.Decision]; id != "" {
			outcome = map[string]string{"outcome": "selected", "optionId": id}
		} else if a.Decision != "cancel" && a.Decision != "decline" {
			return nil, executor.ErrConflict
		}
		return map[string]any{"outcome": outcome}, nil
	}
	if a.Decision == "cancel" {
		return map[string]string{"action": "cancel"}, nil
	}
	values := map[string]string{}
	for _, q := range r.view.Questions {
		v := a.Answers[q.ID]
		if len(v) != 1 || strings.TrimSpace(v[0]) == "" {
			return nil, executor.ErrConflict
		}
		if raw, ok := r.choices[q.ID][v[0]]; ok {
			values[q.ID] = raw
		} else if len(q.Options) == 0 {
			values[q.ID] = v[0]
		} else if q.IsOther {
			values[q.ID+"_other"] = v[0]
		} else {
			return nil, executor.ErrConflict
		}
	}
	return map[string]any{"action": "accept", "content": values}, nil
}

func (m *Manager) respond(_ context.Context, k executor.Key, a executor.Answer) error {
	d := m.lookup(k)
	if d == nil {
		return executor.ErrConflict
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.pending[a.Token]
	if !ok || d.stopping {
		return executor.ErrConflict
	}
	value, err := r.reply(a)
	if err != nil {
		return err
	}
	delete(d.pending, a.Token)
	d.waiting()
	if err = d.save(); err != nil {
		d.cancel()
		return err
	}
	if err = d.write(frame{ID: r.id, Result: value}); err != nil {
		d.cancel()
		return executor.ErrDeliveryUnknown
	}
	return nil
}
