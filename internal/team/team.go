// Package team keeps card permissions, multi-turn Team Bus messages, and
// participant worktrees separate from the single board assignment. External
// operations never hold the store lock.
package team

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
)

type Job struct {
	HistoryPending  bool   `json:"historyPending,omitempty"`
	PendingDelivery bool   `json:"pendingDelivery,omitempty"`
	Integrated      bool   `json:"integrated,omitempty"`
	Pruned          bool   `json:"pruned,omitempty"`
	Additions       int    `json:"additions,omitempty"`
	Deletions       int    `json:"deletions,omitempty"`
	ID              string `json:"id"`
	Handle          string `json:"handle,omitempty"`
	Role            string `json:"role,omitempty"`
	Owner           string `json:"owner"`
	Provider        string `json:"provider"`
	Task            string `json:"task"`
	State           string `json:"state"`
	Session         string `json:"session"`
	Worktree        string `json:"worktree"`
	Base            string `json:"base"`
	Result          string `json:"result"`
	RetriedBy       string `json:"retriedBy,omitempty"`
	IntegratedAt    string `json:"integratedAt,omitempty"`
}

type Reply struct {
	Allowed           []string     `json:"allowed,omitempty"`
	Jobs              []Job        `json:"jobs,omitempty"`
	Messages          []BusMessage `json:"messages,omitempty"`
	Diff              *DiffSummary `json:"diff,omitempty"`
	Text              string       `json:"text,omitempty"`
	MaxParallel       int          `json:"maxParallel,omitempty"`
	MaxAutonomousHops int          `json:"maxAutonomousHops,omitempty"`
	AutonomousHops    int          `json:"autonomousHops,omitempty"`
	Paused            bool         `json:"paused,omitempty"`
}

type Request struct {
	Action   string `json:"action"`
	Card     string `json:"card"`
	Owner    string `json:"owner"`
	Provider string `json:"provider"`
	Role     string `json:"role,omitempty"`
	Handle   string `json:"handle,omitempty"`
	ID       string `json:"id"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Text     string `json:"text"`
	Status   string `json:"status,omitempty"`
	Strategy string `json:"strategy,omitempty"`
	Path     string `json:"path,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

type Services struct {
	Resume      func(context.Context, string) error
	Resend      func(context.Context, string) error
	Submitted   func(context.Context, string) (bool, error)
	Card        func() (board.Card, error)
	LeadWorkdir func(context.Context, board.Card) (string, error)
	Checkout    func(context.Context, board.Card, string) (string, string, error)
	Start       func(ctx context.Context, provider, dir, task string) (string, error)
	Send        func(ctx context.Context, session, id, task string) error
	Deliver     func(ctx context.Context, session, text string) error
	Stop        func(context.Context, string) error
	Context     func(board.Card) string
	Status      func(context.Context, string) (string, error)
	Answer      func(context.Context, string) (string, error)
	OnChange    func(cardID string, view Reply)
}

type Manager struct {
	mu   sync.Mutex
	path string
	rows map[string]Reply
}

func cloneReply(r Reply) Reply {
	r.Allowed = slices.Clone(r.Allowed)
	r.Jobs = slices.Clone(r.Jobs)
	r.Messages = slices.Clone(r.Messages)
	return r
}

func Open(dir string) (*Manager, error) {
	m := &Manager{path: filepath.Join(dir, "participants.json"), rows: map[string]Reply{}}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &m.rows); err != nil || m.rows == nil {
		return nil, errors.New("invalid participant journal")
	}
	for key, r := range m.rows {
		for i, j := range r.Jobs {
			if j.State == "starting" || j.State == "stopping" {
				r.Jobs[i].State = "unknown"
				r.Jobs[i].Result = "Panel closed during a pending action. Inspect the session before retrying."
			}
		}
		m.rows[key] = r
	}
	return m, nil
}

func (m *Manager) save(key string, r Reply) error {
	old, exists := m.rows[key]
	m.rows[key] = r
	err := m.write()
	if err != nil {
		if exists {
			m.rows[key] = old
		} else {
			delete(m.rows, key)
		}
	}
	return err
}

func (m *Manager) write() error {
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".participants-")
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(m.rows)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), m.path)
}

func teamKey(fleet, id string) string { return fleet + "\x00" + id }

func (m *Manager) IsHelper(key string) bool {
	_, _, _, ok := m.Assignment(key)
	return ok
}

// IsReadOnlySession reports whether sessionKey belongs to a read-only reviewer
// or researcher participant.
func (m *Manager) IsReadOnlySession(sessionKey string) bool {
	_, _, job, ok := m.Assignment(sessionKey)
	return ok && IsReadOnlyRole(job.Role)
}

func (m *Manager) Assignment(key string) (string, string, Job, bool) {
	if key != "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		for scope, row := range m.rows {
			for _, j := range row.Jobs {
				if j.Session == key {
					root, id, _ := strings.Cut(scope, "\x00")
					return root, id, j, true
				}
			}
		}
	}
	return "", "", Job{}, false
}

func (m *Manager) View(fleet, id string) Reply {
	return m.view(teamKey(fleet, id))
}

func (m *Manager) view(key string) Reply {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneReply(m.rows[key])
}

func (m *Manager) change(key string, fn func(*Reply) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := cloneReply(m.rows[key])
	if err := fn(&r); err != nil {
		return err
	}
	return m.save(key, r)
}

func (m *Manager) update(key, id string, fn func(*Job) error) error {
	return m.change(key, func(r *Reply) error {
		idx, ok := FindJob(r.Jobs, id)
		if !ok {
			return executor.ErrConflict
		}
		return fn(&r.Jobs[idx])
	})
}

func notifyTeamChange(s Services, cardID string, view Reply) {
	if s.OnChange != nil && cardID != "" {
		s.OnChange(cardID, view)
	}
}

func (m *Manager) Do(ctx context.Context, fleet string, s Services, q Request) (Reply, error) {
	c, err := s.Card()
	if err != nil {
		return Reply{}, err
	}
	if c.ParseError != "" || c.ID == "" {
		return Reply{}, board.ErrStale
	}
	key := teamKey(fleet, c.ID)
	view := m.View(fleet, c.ID)
	if q.Action == "context" {
		idx, ok := FindJob(view.Jobs, q.ID)
		if ok {
			j := view.Jobs[idx]
			if j.Owner == c.Session && (j.State == "running" || j.State == "waiting") && c.Stage != "done" {
				text := c.Body
				if s.Context != nil {
					text = s.Context(c)
				}
				busTail := formatBusForParticipant(view.Messages, j.Handle)
				if busTail != "" {
					text += "\n\n## Card Team Bus\n" + busTail
				}
				return Reply{Text: text, Messages: view.Messages}, nil
			}
		}
		return Reply{}, executor.ErrConflict
	}
	if q.Action == "report" {
		return m.handleParticipantReport(ctx, fleet, key, c, s, q)
	}
	if q.Action == "ask" {
		return m.handleParticipantAsk(ctx, fleet, key, c, s, q)
	}
	if q.Owner != c.Session {
		return Reply{}, board.ErrStale
	}
	switch q.Action {
	case "stopWorker":
		provider, _, pErr := executor.ParseKey(c.Session)
		if pErr != nil || (provider != executor.Junie && provider != executor.Antigravity) || c.Executor != string(provider) || c.Stage == "done" || s.Stop == nil {
			return Reply{}, executor.ErrConflict
		}
		return Reply{}, s.Stop(ctx, c.Session)
	case "show":
		return view, nil
	case "resumeTeam":
		err = m.change(key, func(r *Reply) error {
			r.AutonomousHops = 0
			r.Paused = false
			r.Messages = appendBusMessage(r.Messages, newBusMessage("@operator", "@team", "system", "Team hop budget reset by operator."))
			return nil
		})
		updated := m.View(fleet, c.ID)
		notifyTeamChange(s, c.ID, updated)
		return updated, err
	case "send":
		return m.handleBusSend(ctx, fleet, key, c, s, q)
	case "diff":
		idx, ok := FindJob(view.Jobs, q.ID)
		if !ok {
			return Reply{}, executor.ErrConflict
		}
		j := view.Jobs[idx]
		summary, dErr := InspectWorktreeDiff(ctx, j.Worktree, j.Base, q.Path)
		if dErr != nil {
			return Reply{}, dErr
		}
		_ = m.update(key, j.ID, func(row *Job) error {
			row.Additions = summary.Additions
			row.Deletions = summary.Deletions
			return nil
		})
		out := m.View(fleet, c.ID)
		out.Diff = &summary
		return out, nil
	case "integrate":
		return m.handleIntegrate(ctx, fleet, key, c, s, q)
	case "prune":
		return m.PruneCardWorktrees(ctx, fleet, c.ID, q.Force)
	}

	if q.Action == "allow" || q.Action == "deny" || q.Action == "delegate" || q.Action == "spawn" {
		if _, e := executor.ParseID(q.Provider); e != nil || q.Provider == "" || c.Stage == "done" {
			return Reply{}, executor.ErrUnknownExecutor
		}
		if q.Action == "allow" || q.Action == "deny" {
			err = m.change(key, func(r *Reply) error {
				r.Allowed = slices.DeleteFunc(r.Allowed, func(p string) bool { return p == q.Provider })
				if q.Action == "allow" {
					r.Allowed = append(r.Allowed, q.Provider)
				}
				return nil
			})
			updated := m.View(fleet, c.ID)
			notifyTeamChange(s, c.ID, updated)
			return updated, err
		}
		return m.delegate(ctx, fleet, key, c, s, q)
	}

	idx, found := FindJob(view.Jobs, q.ID)
	if !found {
		return Reply{}, executor.ErrConflict
	}
	j := view.Jobs[idx]
	switch q.Action {
	case "resume":
		if j.Session == "" || j.Owner != c.Session || c.Stage == "done" || !slices.Contains(view.Allowed, j.Provider) || s.Resume == nil {
			return Reply{}, executor.ErrConflict
		}
		if j.State == "stopping" || j.State == "starting" {
			return Reply{}, executor.ErrConflict
		}
		if err = s.Resume(ctx, j.Session); err != nil {
			return Reply{}, err
		}
		err = m.update(key, j.ID, func(row *Job) error {
			if row.State == "stopped" || row.State == "unknown" {
				row.State, row.Result, row.PendingDelivery, row.HistoryPending = "running", "", false, false
			}
			return nil
		})
		notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
		return Reply{}, err
	case "resend":
		if j.Provider != "junie" || j.Owner != c.Session || j.Session == "" || c.Stage == "done" || s.Resend == nil || !slices.Contains(view.Allowed, j.Provider) {
			return Reply{}, executor.ErrConflict
		}
		err = m.update(key, j.ID, func(row *Job) error {
			if row.State != "running" || !row.PendingDelivery {
				return executor.ErrConflict
			}
			row.PendingDelivery = false
			return nil
		})
		if err != nil {
			return Reply{}, err
		}
		err = s.Resend(ctx, j.Session)
		if err != nil {
			e := m.update(key, j.ID, func(row *Job) error {
				if row.State != "running" {
					return nil
				}
				if errors.Is(err, executor.ErrDeliveryUnknown) {
					row.State, row.Result = "unknown", err.Error()
				} else {
					row.PendingDelivery = true
				}
				return nil
			})
			return Reply{}, errors.Join(err, e)
		}
		return Reply{}, nil
	case "retry":
		if j.Owner != c.Session || j.Session != "" || j.State != "failed" || j.RetriedBy != "" {
			return Reply{}, executor.ErrConflict
		}
		q.Text, q.Provider, q.Role = j.Task, j.Provider, j.Role
		return m.delegate(ctx, fleet, key, c, s, q)
	case "stop":
		if j.Session == "" || s.Stop == nil {
			return Reply{}, executor.ErrUnavailable
		}
		var saved Job
		err = m.update(key, j.ID, func(j *Job) error {
			if j.State != "running" && j.State != "unknown" && j.State != "completed" && j.State != "failed" {
				return executor.ErrConflict
			}
			saved = *j
			if j.State != "completed" && j.State != "failed" {
				j.State = "stopping"
			}
			return nil
		})
		if err != nil {
			return Reply{}, err
		}
		e := s.Stop(ctx, saved.Session)
		err = m.update(key, j.ID, func(j *Job) error {
			// A completed result outlives a terminal opened to inspect its history.
			if saved.State == "completed" || saved.State == "failed" {
				*j = saved
				return nil
			}
			if e != nil {
				j.State, j.Result = "unknown", e.Error()
			} else {
				j.State = "stopped"
			}
			return nil
		})
		notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
		return Reply{}, errors.Join(err, e)
	case "wait":
		if (j.State == "running" || j.HistoryPending) && s.Status != nil {
			state, e := s.Status(ctx, j.Session)
			if e != nil {
				return Reply{}, e
			}
			if j.PendingDelivery && state != "stopped" && state != "dead" && state != "error" {
				accepted := false
				if s.Submitted != nil {
					accepted, e = s.Submitted(ctx, j.Session)
					if e != nil {
						return Reply{}, e
					}
				}
				if !accepted {
					j.State = "waiting"
					return Reply{Jobs: []Job{j}}, nil
				}
				if err = m.update(key, j.ID, func(row *Job) error { row.PendingDelivery = false; j = *row; return nil }); err != nil {
					return Reply{}, err
				}
			}
			closed := state == "stopped" || state == "dead" || state == "error"
			if state == "waiting" {
				j.State = state
			}
			if closed || state == "idle" {
				var final, body string
				if s.Answer != nil {
					text, readErr := s.Answer(ctx, j.Session)
					if readErr != nil {
						if !closed {
							return Reply{}, readErr
						}
						if !j.HistoryPending {
							err = m.update(key, j.ID, func(row *Job) error {
								if row.State == "running" {
									row.State, row.HistoryPending, row.Result = "stopped", true, "Session stopped. History is unavailable."
								}
								j = *row
								return nil
							})
						}
						return Reply{Jobs: []Job{j}}, err
					}
					final, body = FinalAnswer(text)
				}
				if final == "" && closed {
					final, body = "stopped", "Participant stopped before reporting a result"
					if state == "error" {
						final, body = "failed", "Participant reported an error"
					}
				}
				if final != "" {
					var diffAdd, diffDel int
					if j.Worktree != "" && j.Base != "" {
						if ds, dErr := InspectWorktreeDiff(ctx, j.Worktree, j.Base, ""); dErr == nil {
							diffAdd, diffDel = ds.Additions, ds.Deletions
						}
					}
					err = m.update(key, j.ID, func(job *Job) error {
						if job.State == "running" || job.HistoryPending {
							job.HistoryPending = false
							job.State, job.Result, job.PendingDelivery = final, body, false
							job.Additions, job.Deletions = diffAdd, diffDel
						}
						j = *job
						return nil
					})
					notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
				}
			}
		}
		return Reply{Jobs: []Job{j}, Messages: view.Messages}, err
	}
	return Reply{}, executor.ErrConflict
}

func (m *Manager) delegate(ctx context.Context, fleet, key string, c board.Card, s Services, q Request) (Reply, error) {
	role, err := NormalizeRole(q.Role)
	if err != nil {
		return Reply{}, err
	}
	allowedStage := c.Stage == "active" || (role == "reviewer" && (c.Stage == "review" || c.Stage == "blocked"))
	if c.Session == "" || !allowedStage || strings.TrimSpace(q.Text) == "" || len(q.Text) > 8192 || s.Start == nil || s.Checkout == nil {
		return Reply{}, executor.ErrConflict
	}
	j := Job{ID: rand.Text(), Role: role, Owner: c.Session, Provider: q.Provider, Task: q.Text, State: "starting"}
	err = m.change(key, func(r *Reply) error {
		if !slices.Contains(r.Allowed, q.Provider) {
			return fmt.Errorf("%w: operator has not enabled %s for this card", executor.ErrUnavailable, q.Provider)
		}
		if r.Paused {
			return ErrHopBudgetExceeded
		}
		if countActiveJobs(r.Jobs) >= r.maxParallel() {
			return ErrParallelBudgetExceeded
		}
		for _, rows := range m.rows {
			for _, old := range rows.Jobs {
				if old.Session == c.Session {
					return errors.New("helpers cannot delegate")
				}
			}
		}
		handle, hErr := AssignHandle(q.Handle, role, r.Jobs)
		if hErr != nil {
			return hErr
		}
		j.Handle = handle
		if q.Action == "retry" {
			index, ok := FindJob(r.Jobs, q.ID)
			if !ok || r.Jobs[index].RetriedBy != "" {
				return executor.ErrConflict
			}
			r.Jobs[index].RetriedBy = j.ID
		}
		r.Jobs = append(r.Jobs, j)
		r.Messages = appendBusMessage(r.Messages, newBusMessage("@lead", "@"+j.Handle, "task", q.Text))
		return nil
	})
	if err != nil {
		return Reply{}, err
	}
	save := func() error {
		return m.update(key, j.ID, func(row *Job) error {
			if row.State != "starting" {
				return executor.ErrConflict
			}
			*row = j
			return nil
		})
	}
	j.Worktree, j.Base, err = s.Checkout(ctx, c, j.ID)
	stillAllowed := func() bool {
		current, e := s.Card()
		stageOK := current.Stage == "active" || (role == "reviewer" && (current.Stage == "review" || current.Stage == "blocked"))
		return e == nil && current.ID == c.ID && current.Session == c.Session && stageOK && current.Worktree == c.Worktree && slices.Contains(m.view(key).Allowed, q.Provider)
	}
	if err == nil && !stillAllowed() {
		err = board.ErrStale
	}
	if err == nil {
		err = save()
	}
	if err == nil {
		j.Session, err = s.Start(ctx, q.Provider, j.Worktree, q.Text)
	}
	if err != nil {
		j.State, j.Result = "failed", err.Error()
		if j.Session != "" {
			j.State = "unknown"
		}
		return Reply{}, errors.Join(err, save())
	}
	if !stillAllowed() {
		j.State, j.Result = "unknown", board.ErrStale.Error()
		if s.Stop != nil {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			err = s.Stop(stop, j.Session)
			if err == nil {
				j.State = "stopped"
			}
		}
		return Reply{}, errors.Join(board.ErrStale, err, save())
	}
	j.State = "running"
	if err = save(); err != nil {
		if s.Stop != nil {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			e := s.Stop(stop, j.Session)
			if e == nil {
				return Reply{}, err
			}
			err = errors.Join(err, e)
		}
		return Reply{}, fmt.Errorf("helper %s started without a saved assignment: %w", j.Session, err)
	}
	if s.Send != nil {
		if err = s.Send(ctx, j.Session, j.ID, q.Text); err != nil {
			if errors.Is(err, executor.ErrDeliveryUnknown) && q.Provider == "junie" {
				e := m.update(key, j.ID, func(row *Job) error {
					if row.State == "running" {
						row.PendingDelivery = true
					}
					j = *row
					return nil
				})
				notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
				return Reply{Jobs: []Job{j}}, e
			}
			e := m.update(key, j.ID, func(row *Job) error {
				if row.State == "running" {
					row.State, row.Result = "unknown", err.Error()
				}
				return nil
			})
			notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
			return Reply{Jobs: []Job{j}}, errors.Join(err, e)
		}
	}
	notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
	return Reply{Jobs: []Job{j}}, nil
}

func (m *Manager) handleBusSend(ctx context.Context, fleet, key string, c board.Card, s Services, q Request) (Reply, error) {
	text := strings.TrimSpace(q.Text)
	if text == "" || len(text) > 16384 {
		return Reply{}, executor.ErrUnsupported
	}
	from := normalizeTargetHandle(q.From)
	if q.From == "" {
		from = "@lead"
	}
	to := normalizeTargetHandle(q.To)
	var recipients []string

	err := m.change(key, func(r *Reply) error {
		if from == "@operator" {
			r.AutonomousHops = 0
			r.Paused = false
		} else if to != "@operator" {
			if r.Paused || r.AutonomousHops >= r.maxHops() {
				r.Paused = true
				_ = m.save(key, *r)
				return ErrHopBudgetExceeded
			}
			r.AutonomousHops++
			if r.AutonomousHops >= r.maxHops() {
				r.Paused = true
			}
		}
		switch to {
		case "@operator":
			// Stored on the bus for the operator UI; no agent delivery needed.
		case "@lead":
			if c.Session != "" {
				recipients = append(recipients, c.Session)
			}
		case "@team":
			if from != "@lead" && c.Session != "" {
				recipients = append(recipients, c.Session)
			}
			for _, j := range r.Jobs {
				if j.Session != "" && (j.State == "running" || j.State == "waiting" || j.State == "completed") && "@"+j.Handle != from {
					recipients = append(recipients, j.Session)
				}
			}
		default:
			idx, ok := FindJob(r.Jobs, to)
			if !ok || r.Jobs[idx].Session == "" {
				return executor.ErrConflict
			}
			recipients = append(recipients, r.Jobs[idx].Session)
		}
		r.Messages = appendBusMessage(r.Messages, newBusMessage(from, to, "message", text))
		return nil
	})
	if err != nil {
		notifyTeamChange(s, c.ID, m.View(fleet, c.ID))
		return Reply{}, err
	}
	if s.Deliver != nil {
		wire := fmt.Sprintf("[Card Team %s · %s -> %s]: %s", c.ID, from, to, text)
		for _, targetSession := range recipients {
			_ = s.Deliver(ctx, targetSession, wire)
		}
	}
	updated := m.View(fleet, c.ID)
	notifyTeamChange(s, c.ID, updated)
	return updated, nil
}

func (m *Manager) handleParticipantAsk(ctx context.Context, fleet, key string, c board.Card, s Services, q Request) (Reply, error) {
	view := m.View(fleet, c.ID)
	idx, ok := FindJob(view.Jobs, q.ID)
	if !ok || view.Jobs[idx].Owner != c.Session || c.Stage == "done" {
		return Reply{}, executor.ErrConflict
	}
	j := view.Jobs[idx]
	to := normalizeTargetHandle(q.To)
	if to != "@lead" && to != "@operator" {
		return Reply{}, executor.ErrUnsupported
	}
	from := "@" + j.Handle
	if j.Handle == "" {
		from = "@" + j.ID
	}
	return m.handleBusSend(ctx, fleet, key, c, s, Request{
		Card:  c.ID,
		Owner: c.Session,
		From:  from,
		To:    to,
		Text:  q.Text,
	})
}

func (m *Manager) handleParticipantReport(ctx context.Context, fleet, key string, c board.Card, s Services, q Request) (Reply, error) {
	status := strings.ToLower(strings.TrimSpace(q.Status))
	if status != "completed" && status != "failed" {
		return Reply{}, executor.ErrUnsupported
	}
	summary := strings.TrimSpace(q.Text)
	if summary == "" {
		return Reply{}, executor.ErrUnsupported
	}
	view := m.View(fleet, c.ID)
	idx, ok := FindJob(view.Jobs, q.ID)
	if !ok || view.Jobs[idx].Owner != c.Session {
		return Reply{}, executor.ErrConflict
	}
	j := view.Jobs[idx]
	var diffAdd, diffDel int
	if j.Worktree != "" && j.Base != "" {
		if ds, dErr := InspectWorktreeDiff(ctx, j.Worktree, j.Base, ""); dErr == nil {
			diffAdd, diffDel = ds.Additions, ds.Deletions
		}
	}
	from := "@" + j.Handle
	if j.Handle == "" {
		from = "@" + j.ID
	}
	err := m.change(key, func(r *Reply) error {
		pos, found := FindJob(r.Jobs, j.ID)
		if !found {
			return executor.ErrConflict
		}
		r.Jobs[pos].State = status
		r.Jobs[pos].Result = summary
		r.Jobs[pos].PendingDelivery = false
		r.Jobs[pos].HistoryPending = false
		r.Jobs[pos].Additions = diffAdd
		r.Jobs[pos].Deletions = diffDel
		// A reviewer completes the job on the card. Only the operator can
		// forward a review round, so don't address a report to the lead.
		if j.Role != "reviewer" {
			r.Messages = appendBusMessage(r.Messages, newBusMessage(from, "@lead", "report", fmt.Sprintf("[%s] %s", status, summary)))
		}
		return nil
	})
	if err != nil {
		return Reply{}, err
	}
	if j.Role != "reviewer" && s.Deliver != nil && c.Session != "" {
		_ = s.Deliver(ctx, c.Session, fmt.Sprintf("[Card Team %s · %s report (%s)]: %s", c.ID, from, status, summary))
	}
	updated := m.View(fleet, c.ID)
	notifyTeamChange(s, c.ID, updated)
	return updated, nil
}

func (m *Manager) handleIntegrate(ctx context.Context, fleet, key string, c board.Card, s Services, q Request) (Reply, error) {
	if s.LeadWorkdir == nil {
		return Reply{}, executor.ErrUnavailable
	}
	view := m.View(fleet, c.ID)
	idx, ok := FindJob(view.Jobs, q.ID)
	if !ok {
		return Reply{}, executor.ErrConflict
	}
	j := view.Jobs[idx]
	if IsReadOnlyRole(j.Role) {
		return Reply{}, ErrReadOnlyParticipant
	}
	leadDir, err := s.LeadWorkdir(ctx, c)
	if err != nil {
		return Reply{}, err
	}
	summary, err := IntegrateWorktree(ctx, leadDir, j.Worktree, j.Base, q.Strategy)
	if err != nil {
		return Reply{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	err = m.change(key, func(r *Reply) error {
		pos, found := FindJob(r.Jobs, j.ID)
		if !found {
			return executor.ErrConflict
		}
		r.Jobs[pos].Integrated = true
		r.Jobs[pos].IntegratedAt = now
		r.Jobs[pos].Additions = summary.Additions
		r.Jobs[pos].Deletions = summary.Deletions
		label := "@" + j.Handle
		if j.Handle == "" {
			label = j.ID
		}
		r.Messages = appendBusMessage(r.Messages, newBusMessage("@lead", "@team", "system", fmt.Sprintf("Integrated changes from %s (+%d -%d).", label, summary.Additions, summary.Deletions)))
		return nil
	})
	updated := m.View(fleet, c.ID)
	updated.Diff = &summary
	notifyTeamChange(s, c.ID, updated)
	return updated, err
}

// PruneCardWorktrees removes clean and integrated participant worktrees for
// cardID while preserving dirty unintegrated worktrees unless force is true.
func (m *Manager) PruneCardWorktrees(ctx context.Context, fleet, cardID string, force bool) (Reply, error) {
	key := teamKey(fleet, cardID)
	view := m.View(fleet, cardID)
	var kept []string
	var errs []error
	for _, j := range view.Jobs {
		if j.Pruned || j.Worktree == "" {
			continue
		}
		pruned, dirty, err := PruneWorktree(ctx, j, force)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if dirty {
			kept = append(kept, j.Worktree)
			continue
		}
		if pruned {
			_ = m.update(key, j.ID, func(row *Job) error {
				row.Pruned = true
				return nil
			})
		}
	}
	out := m.View(fleet, cardID)
	if len(kept) > 0 {
		out.Text = "Preserved unintegrated participant worktrees: " + strings.Join(kept, ", ")
	}
	return out, errors.Join(errs...)
}

func formatBusForParticipant(msgs []BusMessage, handle string) string {
	target := "@" + handle
	var lines []string
	start := max(0, len(msgs)-20)
	for _, m := range msgs[start:] {
		if m.Kind == "task" {
			continue
		}
		if m.To == "@team" || m.To == target || m.From == target || m.From == "@operator" {
			lines = append(lines, fmt.Sprintf("- %s → %s: %s", m.From, m.To, m.Text))
		}
	}
	return strings.Join(lines, "\n")
}

// Initialize snapshots the defaults once, at creation. Reopening or changing
// settings never grants a previously created card new permissions.
func (m *Manager) Initialize(fleet, id string, allowed []string) error {
	if id == "" {
		return board.ErrStale
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := teamKey(fleet, id)
	if _, exists := m.rows[key]; exists {
		return nil
	}
	return m.save(key, Reply{
		Allowed:           slices.Clone(allowed),
		MaxParallel:       DefaultMaxParallel,
		MaxAutonomousHops: DefaultMaxAutonomousHops,
	})
}

func FinalAnswer(text string) (string, string) {
	text = strings.TrimSpace(text)
	i := strings.IndexAny(text, ": \t\r\n")
	if i < 0 {
		return "", ""
	}
	body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text[i:]), ":"))
	if body == "" {
		return "", ""
	}
	switch text[:i] {
	case "FLEETDECK_RESULT":
		return "completed", body
	case "FLEETDECK_FAILED":
		return "failed", body
	}
	return "", ""
}
