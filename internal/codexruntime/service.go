package codexruntime

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

const defaultTerminalBuffer = 1 << 20

// maxSocketPath leaves room for the terminating NUL in macOS sun_path.
const maxSocketPath = 103

// ServiceSpec is what one runtime process needs besides its saved record.
type ServiceSpec struct {
	SaveLaunch func(*Record)
	StateDir   string
	Key        executor.Key
	// NativeSocket is CODEX_HOME's app-server control entry.
	NativeSocket string
	// EnsureNative starts Codex's own local daemon when it is not running;
	// nil assumes it is.
	EnsureNative func(context.Context) error
	// Thread holds thread/start parameters besides cwd, e.g. model.
	Thread map[string]any
	// Launch builds the ordinary `codex resume <thread>` command.
	Launch      func(threadID string) (argv, env []string, err error)
	Cols, Rows  int
	BufferLimit int
}

// Status is the runtime's own view; it reports facts it holds, nothing parsed
// from the TUI.
type Status struct {
	Lifecycle string `json:"lifecycle"`
	ThreadID  string `json:"threadId"`
	Native    bool   `json:"native"`
	Terminal  bool   `json:"terminal"`
	// Activity is working, idle, error or unknown, as last observed at
	// ObservedAt; a lost connection makes it and NeedsHuman unknown.
	Activity   string           `json:"activity"`
	NeedsHuman executor.Verdict `json:"needsHuman"`
	ObservedAt time.Time        `json:"observedAt"`
	// Context and Limits are what Codex last reported; absent is unmeasured.
	Context *ContextUse    `json:"context,omitempty"`
	Limits  *AccountLimits `json:"limits,omitempty"`
}

// SocketPath is the runtime's private IPC endpoint inside stateDir.
func SocketPath(stateDir string, raw executor.Key) (string, error) {
	_, name, err := recordName(string(raw))
	if err != nil {
		return "", err
	}
	path := filepath.Join(stateDir, strings.ReplaceAll(name, "-", "")+".sock")
	if len(path) > maxSocketPath {
		return "", fmt.Errorf("runtime socket path %s exceeds the Unix socket limit", path)
	}
	return path, nil
}

// Serve owns one Codex session until its context ends, a client asks it to
// shut down, or the TUI exits. It refuses a key another process holds, and
// saves the native thread before any TUI or card can use it.
func Serve(ctx context.Context, spec ServiceSpec) (err error) {
	if spec.Launch == nil || !validGeometry(spec.Cols, spec.Rows) {
		return errors.New("runtime service needs a launcher and a valid geometry")
	}
	limit := spec.BufferLimit
	if limit == 0 {
		limit = defaultTerminalBuffer
	}
	store, err := OpenStore(spec.StateDir)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	owner, err := store.Acquire(spec.Key)
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	record, err := store.Read(string(spec.Key))
	if err != nil {
		return err
	}
	socket, err := SocketPath(spec.StateDir, spec.Key)
	if err != nil {
		return err
	}
	if record.ThreadID == "" && spec.SaveLaunch != nil {
		spec.SaveLaunch(&record)
	}
	record.PID = os.Getpid()
	record.ProcessStartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	record.Nonce = rand.Text() + rand.Text()
	record.Lifecycle = "starting"

	// The key lock is held, so a socket left at this path is a previous
	// owner's. Remove drops a symlink itself, never its target.
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close(); _ = os.Remove(socket) }()
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	if err := owner.Save(record); err != nil {
		return err
	}
	state := &runtimeState{owner: owner, record: record}
	// Every exit leaves a final lifecycle: stopped when the native thread can
	// be resumed, dead when none was registered.
	final := ""
	defer func() {
		saveErr := state.update(func(r *Record) error {
			r.Lifecycle = final
			if r.ThreadID == "" {
				r.Lifecycle = "dead"
			} else if final == "" {
				r.Lifecycle = "stopped"
			}
			return nil
		})
		if err == nil {
			err = saveErr
		}
	}()

	if spec.EnsureNative != nil {
		if err := spec.EnsureNative(ctx); err != nil {
			return fmt.Errorf("start Codex app-server: %w", err)
		}
	}
	obs := &observer{cwd: record.CWD, savePartial: owner.savePartial}
	if m, ok := spec.Thread["model"].(string); ok {
		obs.model = m
	}
	sbx, _ := spec.Thread["sandbox"].(string)
	appr, _ := spec.Thread["approvalPolicy"].(string)
	obs.setSessionConfig(record.ThreadID, cmp.Or(record.Sandbox, sbx), cmp.Or(record.ApprovalPolicy, appr))
	if cfgMap, ok := spec.Thread["config"].(map[string]any); ok {
		if eff, ok := cfgMap["model_reasoning_effort"].(string); ok {
			obs.effort = eff
		}
	}
	native, err := openNativeControl(ctx, spec.NativeSocket, obs.handle)
	if err != nil {
		return fmt.Errorf("connect to Codex app-server: %w", err)
	}
	native.historySocket = spec.NativeSocket
	link := &nativeLink{current: native, socket: spec.NativeSocket, obs: obs}
	defer link.Close()
	if err := registerThread(ctx, native, state, spec.Thread); err != nil {
		return err
	}
	record = state.snapshot()
	obs.setSessionConfig(record.ThreadID, cmp.Or(record.Sandbox, sbx), cmp.Or(record.ApprovalPolicy, appr))
	link.thread = record.ThreadID
	link.resume = resumeParams(record, spec.Thread)
	if err := link.reconcile(ctx, native); err != nil {
		return err
	}

	argv, env, err := spec.Launch(record.ThreadID)
	if err != nil {
		return err
	}
	term, err := startTerminal(ctx, argv, env, record.CWD, spec.Cols, spec.Rows, limit)
	if err != nil {
		return err
	}
	defer term.Close()
	if err := state.update(func(r *Record) error { r.Lifecycle = "live"; return nil }); err != nil {
		return err
	}

	shutdown := make(chan struct{})
	var shutdownOnce sync.Once
	// Recorded before answering, so nobody joins a runtime on its way out.
	beginShutdown := func() error {
		err := state.update(func(r *Record) error { r.Lifecycle = "stopping"; return nil })
		shutdownOnce.Do(func() { close(shutdown) })
		return err
	}
	handle := func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "status":
			current := state.snapshot()
			native, nerr := link.get()
			pending := 0
			if nerr == nil {
				pending = len(pendingRequests(native))
			}
			activity, needs, at := obs.view(pending)
			// Without a connection nothing is observed, but the observer is
			// left alone: a reconnect in progress has already read the
			// thread, and marking it lost here would keep it unknown until
			// Codex next says something (maintain marks a real loss).
			if nerr != nil {
				activity, needs = "unknown", executor.Unknown
			}
			context, limits := obs.usage()
			return Status{Lifecycle: current.Lifecycle, ThreadID: current.ThreadID, Native: nerr == nil, Terminal: !isDone(term.done), Activity: activity, NeedsHuman: needs, ObservedAt: at, Context: context, Limits: limits}, nil
		case "chat.watch":
			return obs.watchChat(), nil
		case "terminal.attach":
			var req struct {
				Offset *uint64 `json:"offset"`
			}
			if len(params) > 0 && json.Unmarshal(params, &req) != nil {
				return nil, ErrInvalidFrame
			}
			// A typed nil in `any` would pass as a streamer.
			attached, err := term.attachStream(ctx, req.Offset)
			if err != nil {
				return nil, err
			}
			return attached, nil
		}
		// Everything below needs the native connection.
		native, err := link.get()
		if err != nil {
			return nil, err
		}
		switch method {
		case "fleet.claim":
			return claimFleet(native, state)
		case "fleet.reply":
			var reply FleetReply
			if json.Unmarshal(params, &reply) != nil {
				return nil, ErrInvalidFrame
			}
			return struct{}{}, replyFleet(ctx, native, reply)
		case "requests":
			return pendingRequests(native), nil
		case "requests.respond":
			var a Answer
			if json.Unmarshal(params, &a) != nil {
				return nil, ErrInvalidFrame
			}
			return struct{}{}, respondRequest(ctx, native, a)
		case "send":
			var req struct {
				OperationID string `json:"operationId"`
				Text        string `json:"text"`
			}
			if json.Unmarshal(params, &req) != nil {
				return nil, ErrInvalidFrame
			}
			ctrl, _, _ := obs.chatState()
			rec, err := deliverRich(ctx, native, state, req.OperationID, req.Text, nil, ctrl.Model, ctrl.Effort)
			if err == nil && rec.State == executor.Accepted {
				obs.recordUserTurn(req.OperationID, req.Text, 0)
			}
			return rec, err
		case "steer":
			var req struct {
				OperationID string               `json:"operationId"`
				Text        string               `json:"text"`
				Images      []executor.ChatImage `json:"images,omitempty"`
			}
			if json.Unmarshal(params, &req) != nil {
				return nil, ErrInvalidFrame
			}
			_, _, activeTurn := obs.chatState()
			if err := executor.ValidateChatImages(req.Images); err != nil {
				return nil, err
			}
			rec, err := steer(ctx, native, record.ThreadID, activeTurn, req.OperationID, req.Text, req.Images)
			if err == nil {
				obs.recordUserTurn(req.OperationID, req.Text, len(req.Images))
			}
			return rec, err
		case "chat.action":
			var q executor.ChatAction
			if json.Unmarshal(params, &q) != nil {
				return nil, ErrInvalidFrame
			}
			if err := executor.ValidateChatImages(q.Images); err != nil {
				return nil, err
			}
			if q.Interrupt {
				active, err := activeTurns(ctx, native, record.ThreadID)
				for _, turn := range active {
					if err == nil {
						err = native.call(ctx, "turn/interrupt", map[string]string{"threadId": record.ThreadID, "turnId": turn}, nil)
					}
				}
				return struct{}{}, err
			}
			if q.Model != "" || q.Effort != "" {
				if q.Text != "" || len(q.Images) > 0 {
					return nil, executor.ErrConflict
				}
				obs.setChoice(q.Model, q.Effort)
				if q.Model != "" {
					_ = state.update(func(r *Record) error { r.Model = q.Model; return nil })
				}
				return struct{}{}, nil
			}
			if q.Permission != "" {
				if !slices.Contains([]string{"never", "on-request", "untrusted"}, q.Permission) {
					return nil, executor.ErrUnsupported
				}
				_ = state.update(func(r *Record) error { r.ApprovalPolicy = q.Permission; return nil })
				obs.setSessionConfig("", "", q.Permission)
				_ = native.call(ctx, "thread/resume", map[string]any{
					"threadId":       record.ThreadID,
					"excludeTurns":   true,
					"cwd":            record.CWD,
					"approvalPolicy": q.Permission,
				}, nil)
				return struct{}{}, nil
			}
			switch strings.TrimSpace(q.Text) {
			case "/mcp":
				link.refreshMCP(ctx, native)
				return struct{}{}, nil
			case "/compact":
				return struct{}{}, native.call(ctx, "thread/compact/start", map[string]any{"threadId": record.ThreadID}, nil)
			}
			op := q.ClientID
			if op == "" {
				op = rand.Text()
			}
			ctrl, _, activeTurn := obs.chatState()
			if q.Mode == "steer" {
				if !ctrl.Working || activeTurn == "" {
					return nil, executor.ErrConflict
				}
				_, err := steer(ctx, native, record.ThreadID, activeTurn, op, q.Text, q.Images)
				if err == nil {
					obs.recordUserTurn(op, q.Text, len(q.Images))
				}
				return struct{}{}, err
			}
			receipt, err := deliverRich(ctx, native, state, op, q.Text, q.Images, ctrl.Model, ctrl.Effort)
			if err != nil {
				return nil, err
			}
			if receipt.State == executor.Failed {
				return nil, executor.ErrConflict
			}
			if receipt.State != executor.Accepted {
				return nil, executor.ErrDeliveryUnknown
			}
			obs.recordUserTurn(op, q.Text, len(q.Images))
			return struct{}{}, nil
		case "tool.output":
			var itemID string
			if json.Unmarshal(params, &itemID) != nil || itemID == "" {
				return nil, ErrInvalidFrame
			}
			out, ok := obs.toolOutput(itemID)
			if !ok {
				return nil, executor.ErrUnsupported
			}
			return out, nil
		case "chat.live":
			ctrl, entries, _ := obs.chatState()
			return History{Controls: &ctrl, Entries: entries}, nil
		case "history":
			var req struct {
				Cursor string `json:"cursor"`
				Limit  int    `json:"limit"`
			}
			if len(params) > 0 && json.Unmarshal(params, &req) != nil {
				return nil, ErrInvalidFrame
			}
			outs := map[string]string{}
			h, herr := readStoredHistory(ctx, native, store, state.snapshot(), req.Cursor, min(req.Limit, 10), outs)
			if herr != nil {
				return h, herr
			}
			for id, out := range outs {
				obs.recordOutput(id, out)
			}
			if req.Cursor == "" {
				ctrl, live, _ := obs.chatState()
				if ctrl.Working {
					seen := make(map[string]int, len(h.Entries))
					for i, e := range h.Entries {
						if e.ID != "" {
							seen[e.ID] = i
						}
					}
					for _, le := range live {
						if i, ok := seen[le.ID]; ok {
							// Reopening mid-turn may read a shorter snapshot
							// than the fragments already received on the watch.
							if le.Role == "assistant" && le.Streaming && strings.HasPrefix(le.Text, h.Entries[i].Text) {
								h.Entries[i] = le
							}
							continue
						}
						h.Entries = append(h.Entries, le)
					}
				}
				h.Controls = &ctrl
			}
			return h, nil
		case "lastWords":
			return lastWords(ctx, native, record.ThreadID)
		case "transfer.turn":
			return activeTurns(ctx, native, record.ThreadID)
		case "transfer.interrupt":
			var turn string
			if json.Unmarshal(params, &turn) != nil {
				return nil, ErrInvalidFrame
			}
			return struct{}{}, interruptTurn(ctx, native, record.ThreadID, turn)
		case "interrupt":
			active, err := activeTurns(ctx, native, record.ThreadID)
			for _, turn := range active {
				if err == nil {
					err = native.call(ctx, "turn/interrupt", map[string]string{"threadId": record.ThreadID, "turnId": turn}, nil)
				}
			}
			return struct{}{}, err
		case "stop", "transfer.stop":
			// Work is proven stopped before the TUI closes; on failure the
			// session keeps running and the caller sees why.
			if err := settleWork(ctx, native, record.ThreadID, method == "stop"); err != nil {
				return nil, err
			}
			return struct{}{}, beginShutdown()
		case "shutdown":
			return struct{}{}, beginShutdown()
		}
		return nil, executor.ErrUnsupported
	}
	identity := state.snapshot()
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	go link.maintain(serveCtx)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { _ = serveConn(serveCtx, conn, identity, handle) }()
		}
	}()

	select {
	case <-ctx.Done():
	case <-shutdown:
	case <-term.done:
	}
	term.Close()
	final = "unknown"
	if native, err := link.get(); err == nil {
		final = settledLifecycle(native, record.ThreadID)
	}
	return nil
}

// settledLifecycle is what ending the TUI leaves behind. Closing the TUI
// does not stop native work, so only an idle thread counts as stopped; a
// busy or unobservable one is unknown until stop/resume reconciles it.
func settledLifecycle(native *nativeControl, thread string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var state struct {
		Thread struct {
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
		} `json:"thread"`
	}
	if native.call(ctx, "thread/read", map[string]any{"threadId": thread, "includeTurns": false}, &state) != nil {
		return "unknown"
	}
	switch state.Thread.Status.Type {
	case "idle", "notLoaded":
		return "stopped"
	}
	return "unknown"
}

// Only forward settings accepted on resume. Dynamic tools and serviceName
// belong to thread creation. The config includes the currently allowed board.
func resumeParams(record Record, settings map[string]any) map[string]any {
	params := map[string]any{"threadId": record.ThreadID, "excludeTurns": true, "cwd": record.CWD}
	for _, key := range []string{"model", "sandbox", "approvalPolicy", "config"} {
		if value, ok := settings[key]; ok {
			params[key] = value
		}
	}
	return params
}

// registerThread creates and names a new thread, saving its ID before the
// name or any TUI can use it, or rejoins the saved one. Ownership is taken
// before resume so that its replayed requests are kept.
func registerThread(ctx context.Context, native *nativeControl, state *runtimeState, extra map[string]any) error {
	record := state.snapshot()
	if record.ThreadID != "" {
		native.own(record.ThreadID)
		return native.call(ctx, "thread/resume", resumeParams(record, extra), nil)
	}
	params := maps.Clone(extra)
	if params == nil {
		params = map[string]any{}
	}
	if tools := toolsFor(record.Role, record.Reviewer); len(tools) > 0 {
		params["dynamicTools"] = tools
	}
	params["cwd"] = record.CWD
	params["serviceName"] = "fleetdeck"
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := native.call(ctx, "thread/start", params, &started); err != nil {
		return fmt.Errorf("start Codex thread: %w", err)
	}
	if _, _, err := executor.ParseKey("codex:" + started.Thread.ID); err != nil {
		return fmt.Errorf("codex returned an invalid thread ID: %w", err)
	}
	record.ThreadID = started.Thread.ID
	if err := state.update(func(r *Record) error { r.ThreadID = record.ThreadID; return nil }); err != nil {
		return err
	}
	native.own(record.ThreadID)
	// A name persists the still-empty rollout so ordinary resume can open it
	// without a model turn.
	name := record.Name
	if record.Card != "" {
		name = strings.TrimSuffix(filepath.Base(record.Card), ".md")
	}
	return native.call(ctx, "thread/name/set", map[string]string{"threadId": record.ThreadID, "name": name}, nil)
}
