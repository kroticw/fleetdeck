// Package antigravity connects Fleetdeck workers to interactive agy or the ACP server.
// Each dialog owns one process. Only the Fleetdeck key is exposed to the board.
package antigravity

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

type Manager struct {
	// TerminalMode is sampled once, on Start or Resume.
	TerminalMode  func() bool
	MCPServers    func(executor.Key, executor.Role) []acp.MCPServer
	ReadOnly      func(executor.Key) bool
	OnChange      func(executor.Key)
	ctx           context.Context
	dir           string
	cli           func() string
	options       func(executor.Role) (bool, string)
	mu            sync.Mutex
	live          map[executor.Key]*dialog
	cachedModels  []executor.ChatModel
	modelsFetched time.Time
}

func New(ctx context.Context, dir string, cli func() string, options func(executor.Role) (bool, string)) *Manager {
	return &Manager{ctx: ctx, dir: dir, cli: cli, options: options, live: make(map[executor.Key]*dialog)}
}

// Installed checks the same executable lookup as launch without starting a session.
func (m *Manager) Installed() bool {
	return m != nil && m.cli != nil && m.cli() != ""
}

func (m *Manager) Adapter() executor.Adapter {
	return executor.Adapter{
		ID:           executor.Antigravity,
		OpenTerminal: m.openTerminal,
		Start:        m.start,
		Resume:       m.resume,
		List:         m.list,
		History:      m.history,
		HistoryPage:  m.chatPage,
		Send:         m.send,
		Chat:         m.Chat,
		SwitchView:   m.SwitchView,
		ViewMode:     m.ViewMode,
		ToolOutput:   m.ToolOutput,
		LastWords:    m.words,
		Stop:         m.stop,
		Interrupt:    m.interrupt,
		Requests:     m.requests,
		Respond:      m.respond,
	}
}

type record struct {
	Session    executor.Session
	Entries    []executor.Entry
	Operations []string
	// Pending contains display-only notices. Native request IDs, tokens and
	// raw tool arguments never leave the live process.
	Pending       []executor.Entry
	Interruptions []interruption
}

type interruption struct {
	AfterUsers int
	Notices    []executor.Entry
}

func (r *record) expire() {
	if len(r.Pending) == 0 {
		return
	}
	count := 0
	for _, entry := range r.Entries {
		if entry.Role == "user" {
			count++
		}
	}
	r.Interruptions = append(r.Interruptions, interruption{AfterUsers: count, Notices: r.Pending})
	r.Pending = nil
}

// ACP replays native history on each load. Merge local notices only when
// reading it, so a second load cannot multiply an interrupted question.
func (r record) history() []executor.Entry {
	if len(r.Interruptions) == 0 {
		return r.Entries
	}
	var out []executor.Entry
	users := 0
	i := 0
	for _, entry := range r.Entries {
		if entry.Role == "user" {
			for i < len(r.Interruptions) && r.Interruptions[i].AfterUsers <= users {
				out = append(out, r.Interruptions[i].Notices...)
				i++
			}
			users++
		}
		out = append(out, entry)
	}
	for _, item := range r.Interruptions[i:] {
		out = append(out, item.Notices...)
	}
	return out
}

type dialog struct {
	controls      executor.ChatControls
	change        *modelChange
	earlyCommands map[string][]executor.ChatCommand
	toolRows      map[string]*acp.TrackedTool // Native call IDs are scoped to a turn and never persisted.
	toolOutputs   map[string]string
	mcpServers    []acp.MCPServer
	readOnly      bool
	hasConfigOpts bool
	notify        func()
	mu            sync.Mutex
	record
	path        string
	output      *bufio.Scanner
	input       io.WriteCloser
	cancel      context.CancelFunc
	procDone    chan struct{}
	done        chan struct{}
	turn        string
	turnDone    chan struct{}
	liveThought string
	pending     map[string]request
	stopping    bool
	owner       *os.File
	terminal    *interactive
}

func (m *Manager) path(k executor.Key) string {
	return filepath.Join(m.dir, strings.TrimPrefix(string(k), "antigravity:")+".json")
}

func (m *Manager) lookup(k executor.Key) *dialog {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.live[k]
}

func (m *Manager) read(k executor.Key) (record, error) {
	id, key, err := executor.ParseKey(string(k))
	if err != nil || id != executor.Antigravity || key != k {
		return record{}, executor.ErrInvalidKey
	}
	if d := m.lookup(k); d != nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.expireStatus(time.Now())
		r := d.record
		r.Entries = slices.Clone(r.Entries)
		return r, nil
	}
	var r record
	data, err := os.ReadFile(m.path(k))
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	s := &r.Session
	if s.Key != k || (s.NativeID == "" && !s.Capabilities.Terminal) || s.Executor != id || !filepath.IsAbs(s.CWD) {
		return record{}, executor.ErrNotResumable
	}
	if len(r.Pending) > 0 {
		r.expire()
	} else if s.Activity == "working" {
		r.Entries = append(r.Entries, executor.Entry{ID: rand.Text(), Role: "error", Text: "Antigravity disconnected during a turn. Check history before continuing."})
	}
	s.Lifecycle, s.Activity, s.NeedsHuman, s.PID = "stopped", "idle", executor.No, 0
	return r, nil
}

func (d *dialog) save() error {
	data, err := json.Marshal(d.record)
	if err != nil {
		return err
	}
	if err = os.WriteFile(d.path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(d.path+".tmp", d.path)
}

func (m *Manager) list(_ context.Context) ([]executor.Session, error) {
	files, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sessions []executor.Session
	for _, file := range files {
		uuid, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok {
			continue
		}
		k := executor.Key("antigravity:" + uuid)
		if d := m.lookup(k); d != nil {
			d.mu.Lock()
			d.expireStatus(time.Now())
			sessions = append(sessions, d.Session)
			d.mu.Unlock()
			continue
		}
		r, e := m.read(k)
		if e != nil {
			return nil, e
		}
		sessions = append(sessions, r.Session)
	}
	return sessions, nil
}

func (m *Manager) history(_ context.Context, k executor.Key) ([]executor.Entry, error) {
	r, err := m.read(k)
	if err == nil {
		r.refreshTranscript()
	}
	return r.history(), err
}

func (m *Manager) words(_ context.Context, k executor.Key) (executor.Said, error) {
	r, err := m.read(k)
	if err == nil {
		r.refreshTranscript()
	}
	w := executor.Said{Name: r.Session.Name, NoFinalAnswer: true}
	if err == nil && r.Session.Activity == "idle" && len(r.Entries) > 0 {
		if e := r.Entries[len(r.Entries)-1]; e.Role == "assistant" {
			w.Words = e.Text
			w.NoFinalAnswer = false
		}
	}
	return w, err
}

func (m *Manager) start(ctx context.Context, q executor.StartRequest) (executor.Session, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return executor.Session{}, err
	}
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	k := executor.Key(fmt.Sprintf("antigravity:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]))
	s, err := m.launch(ctx, record{Session: executor.Session{Executor: executor.Antigravity, Key: k, CWD: q.CWD, Role: string(q.Role), Name: q.Name}})
	// launch reaps failed processes. Returning a key would make the team
	// journal treat a failed start as a live session with uncertain delivery.
	if err != nil {
		return executor.Session{}, err
	}
	return s, nil
}

func (m *Manager) resume(ctx context.Context, k executor.Key) (executor.Session, error) {
	r, err := m.read(k)
	if err != nil {
		return executor.Session{}, err
	}
	if r.Session.Lifecycle != "stopped" {
		return executor.Session{}, executor.ErrConflict
	}
	if r.Session.NativeID == "" {
		if !r.Session.Capabilities.Terminal {
			return executor.Session{}, executor.ErrNotResumable
		}
		// Recover a terminal reservation that failed before receiving a native conversation ID.
		r.Operations = nil
		r.Session.Capabilities = executor.Capabilities{}
	}
	return m.launch(ctx, r)
}

func (m *Manager) launch(ctx context.Context, r record) (executor.Session, error) {
	s := r.Session
	role := executor.Role(s.Role)
	if role != executor.Worker && role != executor.Helper && role != executor.Orchestrator {
		return s, executor.ErrUnsupported
	}
	enabled, model := m.options(role)
	if !enabled {
		return s, fmt.Errorf("%w: enable Antigravity in Settings", executor.ErrUnavailable)
	}
	cli := m.cli()
	if cli == "" {
		return s, fmt.Errorf("%w: agy not found in PATH", executor.ErrUnavailable)
	}
	if !filepath.IsAbs(s.CWD) {
		return s, errors.New("agy needs an absolute working directory")
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return s, err
	}

	var mcps []acp.MCPServer
	if m.MCPServers != nil {
		mcps = m.MCPServers(s.Key, role)
	}
	ro := m.ReadOnly != nil && m.ReadOnly(s.Key)
	d := &dialog{
		record:      r,
		path:        m.path(s.Key),
		stopping:    true,
		done:        make(chan struct{}),
		pending:     make(map[string]request),
		toolOutputs: make(map[string]string),
		mcpServers:  mcps,
		readOnly:    ro,
		notify: func() {
			if m.OnChange != nil {
				m.OnChange(s.Key)
			}
		},
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	m.mu.Lock()
	if m.live[s.Key] != nil {
		m.mu.Unlock()
		return s, executor.ErrConflict
	}
	m.live[s.Key] = d
	m.mu.Unlock()

	owner, err := os.OpenFile(d.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		m.release(d)
		return s, err
	}
	d.owner = owner
	if err = unix.Flock(int(owner.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		m.release(d)
		return s, executor.ErrConflict
	}
	if (role == executor.Worker || role == executor.Orchestrator) && m.TerminalMode != nil && m.TerminalMode() {
		if s.NativeID != "" {
			model = s.ModelID
		}
		d.stopping = false
		session, err := m.reserveTerminal(ctx, d, cli, model)
		if err != nil {
			m.release(d)
		}
		return session, err
	}
	cmd, err := m.startACP(ctx, d, cli, model)
	if err != nil {
		m.release(d)
		return s, err
	}
	d.stopping = false
	procDone := make(chan struct{})
	d.procDone = procDone
	go m.run(d, cmd, procDone)
	return d.Session, nil
}

// The dialog stays registered and locked across transport changes.
func (m *Manager) startACP(ctx context.Context, d *dialog, cli, model string) (*exec.Cmd, error) {
	life, cancel := context.WithCancel(m.ctx)
	d.cancel = cancel
	cmd := exec.CommandContext(life, cli, "acp")
	cmd.Dir = d.Session.CWD
	cmd.Env = userenv.Environ()
	var err error
	ready := false
	defer func() {
		if !ready {
			cancel()
			if cmd.Process != nil {
				_ = cmd.Wait()
			}
		}
	}()
	d.input, err = cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	d.output = bufio.NewScanner(out)
	d.output.Buffer(nil, 16<<20)
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	wait, finish := context.WithTimeout(ctx, 40*time.Second)
	defer finish()
	stop := context.AfterFunc(wait, cancel)
	err = d.initialize(model)
	if !stop() {
		return nil, wait.Err()
	}
	if err != nil {
		return nil, err
	}
	d.Session.PID = cmd.Process.Pid
	d.Session.Lifecycle = "live"
	d.Session.Activity = "idle"
	d.Session.NeedsHuman = executor.No
	d.Session.Reason = ""
	d.Session.ObservedAt = time.Now()
	d.Session.Capabilities = executor.Capabilities{
		Chat:          true,
		SwitchView:    true,
		Send:          true,
		Queue:         true,
		Images:        d.controls.Images,
		Models:        len(d.controls.Models) > 0,
		Efforts:       len(d.controls.Efforts) > 0,
		SlashCommands: true,
		ToolDiffs:     true,
		Interrupt:     true,
		Stop:          true,
		Resume:        true,
		History:       true,
	}
	if err = d.save(); err != nil {
		return nil, err
	}
	ready = true
	return cmd, nil
}

func (m *Manager) release(d *dialog) {
	m.mu.Lock()
	if d.owner != nil {
		_ = d.owner.Close()
	}
	delete(m.live, d.Session.Key)
	m.mu.Unlock()
	close(d.done)
}

func (m *Manager) run(d *dialog, cmd *exec.Cmd, procDone chan struct{}) {
	err := readACP(d, cmd)
	close(procDone)
	d.mu.Lock()
	if d.procDone != procDone {
		// Transport was switched under d.owner lock; do not tear down the dialog.
		d.mu.Unlock()
		return
	}
	d.finish(err)
	d.mu.Unlock()
	m.release(d)
	if d.notify != nil {
		d.notify()
	}
}

func readACP(d *dialog, cmd *exec.Cmd) error {
	var err error
	for d.output.Scan() {
		d.mu.Lock()
		err = d.receive()
		notify := d.notify
		d.mu.Unlock()
		if notify != nil {
			notify()
		}
		if err != nil {
			break
		}
	}
	d.cancel()
	_ = d.input.Close()
	_ = cmd.Wait()
	return err
}

func (d *dialog) finish(err error) {
	if !d.stopping && len(d.Pending) == 0 {
		if err == nil {
			err = errors.New("agy disconnected. Check history before resuming")
		}
		d.appendEntry("error", err.Error())
	}
	d.stopping = true
	d.Session.Lifecycle = "stopped"
	d.Session.Activity = "idle"
	d.Session.NeedsHuman = executor.No
	d.Session.PID = 0
	d.expire()
	clear(d.pending)
	if err = d.save(); err != nil {
		d.Session.Reason = err.Error()
	}
}

func (m *Manager) stop(ctx context.Context, k executor.Key) error {
	d := m.lookup(k)
	if d == nil {
		return executor.ErrNotResumable
	}
	d.mu.Lock()
	if d.cancel == nil {
		d.mu.Unlock()
		return executor.ErrUnavailable
	}
	d.stopping = true
	if d.turn != "" {
		d.appendEntry("error", "Turn stopped by operator")
	}
	d.cancel()
	d.mu.Unlock()
	select {
	case <-d.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) interrupt(_ context.Context, k executor.Key) error {
	d := m.lookup(k)
	if d == nil {
		return executor.ErrUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.turn == "" || d.stopping {
		return executor.ErrConflict
	}
	if err := d.write(frame{Method: "session/cancel", Params: params{SessionID: d.Session.NativeID}}); err != nil {
		return err
	}
	d.expire()
	clear(d.pending)
	d.waiting()
	return d.save()
}

func (m *Manager) send(ctx context.Context, k executor.Key, msg executor.Message) (executor.Receipt, error) {
	if d := m.lookup(k); d != nil {
		d.mu.Lock()
		tui := d.terminal != nil
		d.mu.Unlock()
		if tui {
			return m.sendTerminal(ctx, d, msg)
		}
	}
	return m.submit(k, msg, nil, false)
}

func (m *Manager) submit(k executor.Key, msg executor.Message, images []executor.ChatImage, chat bool) (executor.Receipt, error) {
	r := executor.Receipt{State: executor.Failed, OperationID: msg.OperationID}
	d := m.lookup(k)
	if d == nil {
		return r, executor.ErrUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminal != nil || d.stopping || d.change != nil || len(d.pending) != 0 || d.turn != "" || msg.OperationID == "" || slices.Contains(d.Operations, msg.OperationID) || (msg.First && len(d.Operations) > 0) {
		return r, executor.ErrConflict
	}
	if chat && !d.supports(msg.Text, images) {
		return r, executor.ErrUnsupported
	}
	blocks := make([]any, 0, 1+len(images))
	if msg.Text != "" {
		blocks = append(blocks, params{Type: "text", Text: msg.Text})
	}
	for _, pic := range images {
		blocks = append(blocks, map[string]any{"type": "image", "mimeType": pic.MIME, "data": pic.Data})
	}
	d.Operations = append(d.Operations, msg.OperationID)
	d.turn = rand.Text()
	d.turnDone = make(chan struct{})
	d.Session.Activity = "working"
	d.Session.Reason = ""
	d.appendEntry("user", msg.Text)
	if chat {
		d.Entries[len(d.Entries)-1].ID = msg.OperationID
		d.Entries[len(d.Entries)-1].ImageCount = len(images)
	}
	d.controls.Started = time.Now().UnixMilli()
	// Journal before writing. A failed pipe must never cause an automatic retry.
	if err := d.save(); err != nil {
		d.cancel()
		return r, err
	}
	err := d.write(frame{ID: d.turn, Method: "session/prompt", Params: params{SessionID: d.Session.NativeID, Prompt: blocks}})
	if err != nil {
		d.cancel()
		r.State = executor.DeliveryUnknown
		return r, errors.Join(executor.ErrDeliveryUnknown, err)
	}
	r.State = executor.Accepted
	return r, nil
}
