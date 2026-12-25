// Package junie runs interactive workers with explicit model selection. The CLI owns conversations.
// A private hook journal binds each Fleetdeck key to its native session.
package junie

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

type Options struct {
	Trust         string
	Model, Effort string
	Disabled      bool
}
type Model struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Efforts     []string `json:"efforts"`
}
type Manager struct {
	Options    func(executor.Role) Options
	ChatMode   func() bool
	MCPServers func(executor.Key, executor.Role) []acp.MCPServer
	ReadOnly   func(executor.Key) bool
	OnChange   func(executor.Key)
	ctx        context.Context
	dir, cli   string
	mu         sync.Mutex
	live       map[executor.Key]*worker
	acpLive    map[executor.Key]*acpWorker
}
type worker struct {
	role     executor.Role
	resume   bool
	terminal *codexruntime.Interactive
	args     []string
	cwd      string
	started  chan struct{}
	offset   int64
	sending  bool
	initial  string
	model    string
}

func New(ctx context.Context, dir, cli string) *Manager {
	return &Manager{
		ctx:     ctx,
		dir:     dir,
		cli:     cli,
		live:    make(map[executor.Key]*worker),
		acpLive: make(map[executor.Key]*acpWorker),
	}
}

func (m *Manager) path(k executor.Key, suffix string) string {
	return filepath.Join(m.dir, strings.TrimPrefix(string(k), "junie:")+"."+suffix)
}

func (m *Manager) save(s executor.Session) error {
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(m.path(s.Key, "json"), b, 0600)
}

func Models(ctx context.Context, cli, cwd string) ([]Model, error) {
	if cli == "" {
		return nil, fmt.Errorf("%w: junie not found in PATH", executor.ErrUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, "list-models")
	cmd.Env = userenv.Environ()
	cmd.Dir = cwd
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: junie list-models: %v", executor.ErrUnavailable, err)
	}
	var catalog struct{ Models []Model }
	if err = json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("%w: invalid Junie model list", executor.ErrUnavailable)
	}
	return catalog.Models, nil
}

func (m *Manager) selectModel(ctx context.Context, s *executor.Session) error {
	opts := Options{}
	if m.Options != nil {
		opts = m.Options(executor.Role(s.Role))
	}
	if opts.Disabled {
		return fmt.Errorf("%w: Junie is disabled", executor.ErrUnavailable)
	}
	if s.NativeID == "" {
		s.ModelID, s.Effort = opts.Model, opts.Effort
	}
	// Records from before model selection was introduced always used Lite.
	s.ModelID = cmp.Or(s.ModelID, "junie-lite")
	models, err := Models(ctx, m.cli, s.CWD)
	if err != nil {
		return err
	}
	for _, model := range models {
		if model.ID != s.ModelID {
			continue
		}
		if s.Effort != "" && !slices.Contains(model.Efforts, s.Effort) {
			return fmt.Errorf("%w: %s does not support effort %s", executor.ErrUnavailable, s.ModelID, s.Effort)
		}
		s.Model = &executor.Metric[string]{Value: cmp.Or(model.DisplayName, model.ID), Source: "launch"}
		return nil
	}
	return fmt.Errorf("%w: %s missing from junie list-models; check JetBrains account access", executor.ErrUnavailable, s.ModelID)
}

func (m *Manager) Adapter() executor.Adapter {
	return executor.Adapter{
		ID:           executor.Junie,
		Start:        m.start,
		List:         m.list,
		Stop:         m.stop,
		Resume:       m.resume,
		Send:         m.send,
		Chat:         m.Chat,
		Interrupt:    m.Interrupt,
		Requests:     m.Requests,
		Respond:      m.Respond,
		SwitchView:   m.SwitchView,
		ViewMode:     m.ViewMode,
		ToolOutput:   m.ToolOutput,
		OpenTerminal: m.view,
		History:      m.history,
		HistoryPage:  m.HistoryPage,
		LastWords:    m.words,
	}
}

func (m *Manager) start(ctx context.Context, r executor.StartRequest) (executor.Session, error) {
	if r.Role != executor.Worker && r.Role != executor.Helper && r.Role != executor.Orchestrator {
		return executor.Session{}, executor.ErrUnsupported
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return executor.Session{}, err
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	k := executor.Key(fmt.Sprintf("junie:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]))
	sess := executor.Session{Key: k, Executor: executor.Junie, Role: string(r.Role), CWD: r.CWD, Name: r.Name}
	if m.ChatMode != nil && m.ChatMode() {
		return m.launchACP(ctx, sess)
	}
	return m.launch(ctx, sess)
}

func (m *Manager) resume(ctx context.Context, k executor.Key) (executor.Session, error) {
	s, _, err := m.read(k)
	if err != nil || s.NativeID == "" {
		return executor.Session{}, executor.ErrNotResumable
	}
	if m.ChatMode != nil && m.ChatMode() {
		return m.launchACP(ctx, s)
	}
	return m.launch(ctx, s)
}

func (m *Manager) launch(ctx context.Context, s executor.Session) (executor.Session, error) {
	if err := m.selectModel(ctx, &s); err != nil {
		return executor.Session{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	k := s.Key
	if m.live[k] != nil {
		return executor.Session{}, executor.ErrConflict
	}
	if s.NativeID == "" {
		if err := m.save(s); err != nil {
			return executor.Session{}, err
		}
	}
	path := m.path(k, "events")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return executor.Session{}, err
	}
	info, err := file.Stat()
	_ = file.Close()
	if err != nil {
		return executor.Session{}, err
	}
	hooks := map[string]any{}
	command := "/bin/cat >> '" + strings.ReplaceAll(path, "'", "'\\''") + "'"
	for _, name := range []string{"SessionStart", "UserPromptSubmit", "Stop", "StopFailure", "PermissionRequest"} {
		hooks[name] = []any{map[string]any{"hooks": []any{map[string]string{"type": "command", "command": command}}}}
	}
	hooks["ModelResolve"] = []any{map[string]any{"hooks": []any{map[string]string{"type": "model", "model": s.ModelID}}}}
	settings, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		return executor.Session{}, err
	}
	config := m.path(k, "config")
	if err = os.WriteFile(config, settings, 0600); err != nil {
		return executor.Session{}, err
	}
	args := []string{m.cli, "--skip-update-check", "--model", s.ModelID}
	if s.Effort != "" {
		args = append(args, "--effort", s.Effort)
	}
	args = append(args, "--config-location", config)
	if m.MCPServers != nil {
		if mcps := m.MCPServers(k, executor.Role(s.Role)); len(mcps) > 0 {
			if mcpDir, mcpErr := m.writeMCPLocation(k, mcps); mcpErr == nil {
				args = append(args, "--mcp-location", mcpDir)
			}
		}
	}
	if s.NativeID != "" {
		args = append(args, "--resume", "--session-id", s.NativeID)
	}
	// Reserve an empty Fleetdeck session first. Only after binding the card
	// does Send start Junie's UI with --prompt, which waits for onboarding.
	w := &worker{role: executor.Role(s.Role), resume: s.NativeID != "", model: s.Model.Value, args: args, cwd: s.CWD, offset: info.Size(), started: make(chan struct{})}
	m.live[k] = w
	if s.NativeID != "" {
		if err := m.open(k, w, ""); err != nil {
			return executor.Session{}, err
		}
	}
	s.Lifecycle = "live"
	return s, nil
}

// Evaluate immediately before exec. A helper can be reserved well before
// delivery, and an empty directory can acquire project configuration meanwhile.
func (m *Manager) trustProject(mode string, role executor.Role, resume bool, dir string) bool {
	if role != executor.Helper || mode == "ask" || !filepath.IsAbs(dir) {
		return false
	}
	root := filepath.Join(filepath.Dir(m.dir), "participants", "trees")
	if filepath.Dir(dir) != root || filepath.Clean(dir) != dir {
		return false
	}
	for _, p := range []string{filepath.Dir(root), root, dir} {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return false
		}
	}
	if mode == "all" {
		return true
	}
	if resume || (mode != "" && mode != "empty") {
		return false
	}
	items, err := os.ReadDir(dir)
	return err == nil && len(items) == 0
}

func (m *Manager) open(k executor.Key, w *worker, prompt string) error {
	defer close(w.started)
	args := w.args
	if prompt != "" {
		args = append(args, "--prompt", prompt)
	}
	env := userenv.Environ()
	if w.role == executor.Helper {
		mode := ""
		if m.Options != nil {
			mode = m.Options(w.role).Trust
		}
		env = slices.DeleteFunc(env, func(v string) bool { return strings.HasPrefix(v, "JUNIE_TRUST_PROJECT=") })
		if m.trustProject(mode, w.role, w.resume, w.cwd) {
			args = append(args, "--trust-project")
		}
	}
	term, err := codexruntime.StartInteractive(m.ctx, args, env, w.cwd)
	if err != nil {
		delete(m.live, k)
		return err
	}
	w.terminal = term
	w.initial = prompt
	go func() {
		<-term.Done()
		term.Close()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.live[k] == w {
			delete(m.live, k)
		}
	}()
	return nil
}

func (m *Manager) get(k executor.Key) *worker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[k]
}

func (m *Manager) view(ctx context.Context, k executor.Key, cols, rows int) (executor.Terminal, error) {
	if w := m.get(k); w != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w.started:
			if w.terminal != nil {
				return w.terminal.View(ctx, cols, rows)
			}
		}
	}
	return nil, executor.ErrUnavailable
}

func (m *Manager) stop(ctx context.Context, k executor.Key) error {
	if aw := m.getACP(k); aw != nil {
		return m.stopACP(ctx, aw)
	}
	m.mu.Lock()
	w := m.live[k]
	if w != nil && w.terminal == nil {
		delete(m.live, k)
		close(w.started)
	}
	m.mu.Unlock()
	if w != nil {
		if w.terminal != nil {
			w.terminal.Close()
			m.mu.Lock()
			if m.live[k] == w {
				delete(m.live, k)
			}
			m.mu.Unlock()
		}
		return nil
	}
	return executor.ErrUnavailable
}

type event struct {
	Kind    string `json:"hook_event_name"`
	Source  string `json:"source"`
	Session string `json:"session_id"`
	Prompt  string `json:"prompt"`
	Answer  string `json:"last_assistant_message"`
}

func (m *Manager) events(k executor.Key, offset int64, visit func(event)) error {
	f, err := os.Open(m.path(k, "events"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err = f.Seek(offset, 0); err != nil {
		return err
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 4<<20)
	for scan.Scan() {
		var e event
		if json.Unmarshal(scan.Bytes(), &e) == nil {
			visit(e)
		}
	}
	return scan.Err()
}

func (m *Manager) read(k executor.Key) (executor.Session, []executor.Entry, error) {
	if s, entries, ok := m.readACPState(k); ok {
		return s, entries, nil
	}
	var s executor.Session
	if id, _, err := executor.ParseKey(string(k)); err != nil || id != executor.Junie {
		return s, nil, executor.ErrInvalidKey
	}
	raw, err := os.ReadFile(m.path(k, "json"))
	if err != nil {
		return s, nil, err
	}
	if json.Unmarshal(raw, &s) != nil || s.Key != k || s.Executor != executor.Junie {
		return s, nil, executor.ErrInvalidKey
	}
	s.Lifecycle, s.Activity, s.NeedsHuman = "stopped", "idle", executor.No
	if s.Model == nil {
		s.Model = &executor.Metric[string]{Value: "Junie Lite", Source: "launch"}
	}
	var entries []executor.Entry
	err = m.events(k, 0, func(e event) {
		// Changing project trust can rebind the CLI before --prompt is submitted.
		if e.Kind == "SessionStart" && e.Session != "" && (s.NativeID == "" || e.Source == "clear" || e.Source == "resume") {
			if s.NativeID != "" && s.NativeID != e.Session {
				entries = nil
			}
			s.NativeID = e.Session
		}
		if e.Session != s.NativeID {
			return
		}
		switch e.Kind {
		case "SessionStart":
			s.Activity, s.NeedsHuman = "idle", executor.No
		case "UserPromptSubmit":
			entries = append(entries, executor.Entry{Role: "user", Text: e.Prompt})
			s.Activity, s.NeedsHuman = "working", executor.No
		case "Stop":
			entries = append(entries, executor.Entry{Role: "assistant", Text: e.Answer})
			s.Activity, s.NeedsHuman = "idle", executor.No
		case "PermissionRequest", "StopFailure":
			s.NeedsHuman, s.Reason = executor.Yes, e.Kind
		}
	})
	if w := m.get(k); w != nil {
		s.Lifecycle = "live"
		select {
		case <-w.started:
		default:
			return s, entries, err
		}
		if w.terminal != nil {
			s.PID = w.terminal.PID()
		}
		if s.NativeID == "" {
			s.NeedsHuman, s.Reason = executor.Yes, "Check Junie startup and project trust in the terminal"
		}
	} else if s.NativeID == "" {
		s.Lifecycle = "dead"
	} else {
		s.Activity, s.NeedsHuman = "idle", executor.No
	}
	return s, entries, err
}

func (m *Manager) list(ctx context.Context) ([]executor.Session, error) {
	files, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []executor.Session
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name, ok := strings.CutSuffix(file.Name(), ".json"); ok {
			s, _, err := m.read(executor.Key("junie:" + name))
			if err != nil {
				// A crash between metadata and journal creation must not hide
				// other sessions or make their lookup fail.
				id, key, parseErr := executor.ParseKey("junie:" + name)
				if parseErr != nil || id != executor.Junie {
					continue
				}
				s = executor.Session{Key: key, Executor: executor.Junie, Lifecycle: "dead", Activity: "error", Reason: err.Error()}
				if w := m.get(key); w != nil {
					select {
					case <-w.started:
						if w.terminal != nil {
							s.Lifecycle, s.Activity, s.NeedsHuman = "live", "unknown", executor.Yes
							s.PID, s.CWD, s.Role = w.terminal.PID(), w.cwd, string(w.role)
						}
					default:
						s.Lifecycle, s.Activity, s.NeedsHuman = "live", "unknown", executor.Yes
					}
				}
			}
			rows = append(rows, s)
		}
	}
	return rows, nil
}

func (m *Manager) history(_ context.Context, k executor.Key) ([]executor.Entry, error) {
	_, entries, err := m.read(k)
	return entries, err
}

func (m *Manager) words(_ context.Context, k executor.Key) (executor.Said, error) {
	s, entries, err := m.read(k)
	if err != nil {
		return executor.Said{}, err
	}
	if s.Activity == "working" {
		return executor.Said{}, executor.ErrConflict
	}
	out := executor.Said{Name: s.Name, Transcript: m.path(k, "events"), NoFinalAnswer: true}
	if len(entries) > 0 && entries[len(entries)-1].Role == "assistant" {
		out.Words = entries[len(entries)-1].Text
		out.NoFinalAnswer = out.Words == ""
	}
	return out, nil
}

// The first prompt travels through native onboarding. Later deliveries need
// a ready input field. Only a matching submission hook confirms delivery.
func (m *Manager) send(ctx context.Context, k executor.Key, msg executor.Message) (executor.Receipt, error) {
	if aw := m.getACP(k); aw != nil {
		return m.sendACP(aw, msg, nil, nil, false)
	}
	return m.deliver(ctx, k, msg, false)
}

// Resend is operator initiated. Only the exact first message of the live
// process can be retried, and only before any submission has been observed.
func (m *Manager) Resend(ctx context.Context, k executor.Key) error {
	_, err := m.deliver(ctx, k, executor.Message{}, true)
	return err
}

func (m *Manager) deliver(ctx context.Context, k executor.Key, msg executor.Message, retry bool) (executor.Receipt, error) {
	r := executor.Receipt{OperationID: msg.OperationID, State: executor.Failed}
	m.mu.Lock()
	w := m.live[k]
	if w == nil || w.sending || (retry && (w.initial == "" || w.terminal == nil)) {
		m.mu.Unlock()
		return r, executor.ErrConflict
	}
	if w.terminal == nil {
		if msg.Text == "" {
			m.mu.Unlock()
			return r, errors.New("empty initial message")
		}
		if err := m.open(k, w, msg.Text); err != nil {
			m.mu.Unlock()
			return r, err
		}
		r.State = executor.DeliveryUnknown
	}
	if retry {
		msg.Text = w.initial
	}
	w.sending = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); w.sending = false; m.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	offset := w.offset
	var target string
	for {
		select {
		case <-ctx.Done():
			if r.State == executor.DeliveryUnknown {
				return r, executor.ErrDeliveryUnknown
			}
			return r, errors.New("check Junie login and project trust in the terminal before sending")
		case <-w.terminal.Done():
			if r.State == executor.DeliveryUnknown {
				return r, executor.ErrDeliveryUnknown
			}
			return r, executor.ErrUnavailable
		case <-tick.C:
		}
		active := target
		var submitted, rebound, anySubmit bool
		err := m.events(k, offset, func(e event) {
			if e.Kind == "SessionStart" && e.Session != "" && (active == "" || e.Source == "clear" || e.Source == "resume") {
				if active != e.Session {
					active = e.Session
					submitted, anySubmit = false, false
				}
				if e.Source == "clear" {
					rebound = true
				}
			}
			if active != "" && e.Session == active && e.Kind == "UserPromptSubmit" {
				anySubmit = true
				if e.Prompt == msg.Text {
					submitted = true
				}
			}
		})
		if err != nil {
			return r, err
		}
		if r.State == executor.DeliveryUnknown {
			if submitted {
				m.mu.Lock()
				w.initial = ""
				m.mu.Unlock()
				r.State = executor.Accepted
				return r, nil
			}
			if rebound && msg.First {
				return r, executor.ErrDeliveryUnknown
			}
			continue
		}
		if retry && anySubmit {
			return r, executor.ErrConflict
		}
		if active == "" || !w.terminal.ReadyForPaste(w.model, "Keep untrusted", "Type your prompt", "Create a new project for me") {
			continue
		}
		s, entries, err := m.read(k)
		if retry && len(entries) > 0 {
			return r, executor.ErrConflict
		}
		if err != nil {
			return r, err
		}
		if s.NeedsHuman == executor.Yes || s.Activity != "idle" {
			return r, executor.ErrConflict
		}
		info, err := os.Stat(m.path(k, "events"))
		if err != nil {
			return r, err
		}
		target = s.NativeID
		offset = info.Size()
		r.State = executor.DeliveryUnknown
		if retry {
			// Do not offer another paste even if the terminal write has an unknown outcome.
			m.mu.Lock()
			w.initial = ""
			m.mu.Unlock()
		}
		if err = w.terminal.Paste(msg.Text); err != nil {
			return r, err
		}
	}
}

// Executable resolves Junie in the login PATH of a Finder-launched panel.
func Executable() string {
	for _, entry := range userenv.Environ() {
		if path, ok := strings.CutPrefix(entry, "PATH="); ok {
			for _, dir := range filepath.SplitList(path) {
				if !filepath.IsAbs(dir) {
					continue
				}
				file := filepath.Join(dir, "junie")
				if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
					return file
				}
			}
		}
	}
	return ""
}
