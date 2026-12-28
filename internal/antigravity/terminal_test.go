package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestInteractiveFromFirstTask(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import os,sys,json,subprocess,socket
args=sys.argv[1:]
if args==["models"]:
 print("chosen-medium\tChosen (Medium)")
 sys.exit(0)
assert os.isatty(0) and "--no-server" in args and "--continue" not in args
assert "private-first" not in str(args) and "--dangerously-skip-permissions" not in args
native="01234567-89ab-4def-8123-456789abcdef"
assert args[args.index("--model")+1]=="chosen-medium"
if "--conversation" in args:
 assert args[args.index("--conversation")+1]==native and "--prompt-interactive" not in args
else:
 prompt=args[args.index("--prompt-interactive")+1]
 path=prompt.split()[-1]
 assert os.path.isabs(path) and os.stat(path).st_mode&0o777==0o600
 assert open(path).read()=="private-first"
 with open("launch","a") as f: print("first",file=f)
def report(state,grant=False):
 info=dict(conversation_id="foreign" if os.path.exists("wrong") else native,model=dict(id="Chosen (Medium)",display_name="Chosen (Medium)",effort="medium"),agent_state=state,tool_confirmation_pending=grant)
 with socket.socket(socket.AF_UNIX) as sock:
  sock.connect(os.environ["FLEETDECK_AGY_STATUS"])
  sock.sendall(json.dumps(info).encode())
  sock.shutdown(socket.SHUT_WR)
  sock.recv(1)
report("working")
print("first frame",flush=True)
for line in sys.stdin:
 op=line.strip()
 if op=="quit": break
 report("idle" if op!="unknown" else "not-reported",op=="grant")
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	m := New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "chosen-medium" })
	m.TerminalMode = func() bool { return true }
	a := m.Adapter()
	session, err := a.Start(ctx, executor.StartRequest{CWD: dir, Role: executor.Worker})
	if err != nil {
		t.Fatal(err)
	}
	k := session.Key
	m.TerminalMode = func() bool { return false }
	msg := executor.Message{First: true, Text: "private-first", OperationID: "dispatch"}
	if _, err = a.Send(ctx, k, msg); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Send(ctx, k, msg); err == nil {
		t.Fatal("replayed task")
	}
	wait := func(activity string, human executor.Verdict) executor.Session {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for {
			list, err := a.List(ctx)
			if err != nil || len(list) != 1 {
				t.Fatal(list, err)
			}
			s := list[0]
			if s.Activity == activity && s.NeedsHuman == human && s.NativeID != "" {
				return s
			}
			if time.Now().After(until) {
				t.Fatalf("wanted %s %v, got %s %v", activity, human, s.Activity, s.NeedsHuman)
			}
			time.Sleep(time.Millisecond * 10)
		}
	}
	v, err := a.OpenTerminal(ctx, k, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(v).ReadString('\n')
	if err != nil || !strings.Contains(line, "first frame") {
		t.Fatal(line, err)
	}
	active := wait("working", executor.No)
	if err = v.Close(); err != nil {
		t.Fatal(err)
	}
	v, err = a.OpenTerminal(ctx, k, 90, 28)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = v.Close() }()
	for _, op := range []string{"grant", "idle", "unknown"} {
		if _, err = v.Write([]byte(op + "\r")); err != nil {
			t.Fatal(err)
		}
		switch op {
		case "grant":
			wait("waiting", executor.Yes)
		case "idle":
			wait("idle", executor.No)
		default:
			wait("unknown", executor.Unknown)
		}
	}
	if _, err = a.Send(ctx, k, executor.Message{OperationID: "late", Text: "unsafe"}); err == nil {
		t.Fatal("sent into unknown state")
	}
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	m.TerminalMode = func() bool { return true }
	resumed, err := a.Resume(ctx, k)
	if err != nil || resumed.NativeID != active.NativeID || resumed.Key != k {
		t.Fatal(resumed, err)
	}
	if _, err = a.Send(ctx, k, msg); err == nil {
		t.Fatal("repeated first on resume")
	}
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "wrong"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Resume(ctx, k); !errors.Is(err, executor.ErrTerminalMismatch) {
		t.Fatal("wrong conversation", err)
	}
	launches, err := os.ReadFile(filepath.Join(dir, "launch"))
	if err != nil || string(launches) != "first\n" {
		t.Fatalf("%q %v", launches, err)
	}
}

func TestStatusModelIdentity(t *testing.T) {
	var state terminalStatus
	state.Model.ID = "Neon (Medium)"
	state.Model.Name = state.Model.ID
	state.Model.Effort = "medium"
	s := executor.Session{ModelID: "neon-medium"}
	models := []executor.ChatModel{{ModelID: s.ModelID, Name: state.Model.ID}}
	if !state.matches(s, models) {
		t.Fatal("unique label")
	}
	if state.matches(s, append(models, executor.ChatModel{ModelID: "other", Name: state.Model.ID})) {
		t.Fatal("ambiguous label")
	}
	if state.matches(s, nil) {
		t.Fatal("unknown label")
	}
	state.Model.Effort = "high"
	if state.matches(s, models) {
		t.Fatal("conflicting effort")
	}
}

func TestStatusAfterIdentityConfirmation(t *testing.T) {
	dir := t.TempDir()
	const id = "01234567-89ab-4def-8123-456789abcdef"
	d := &dialog{path: filepath.Join(dir, "state"), record: record{Session: executor.Session{ModelID: "a-medium", NativeID: id}}, terminal: &interactive{
		verified: make(chan struct{}), delivered: make(chan struct{}), models: []executor.ChatModel{{ModelID: "a-medium", Name: "A"}, {ModelID: "b-high", Name: "B"}},
	}}
	var st terminalStatus
	st.ID = id
	now := time.Now()
	if err := d.observe(st, now); err != nil || !d.terminal.seen.IsZero() {
		t.Fatal("premature verification")
	}
	st.Model.ID, st.Model.Name, st.Model.Effort = "A", "A", "medium"
	st.State = "working"
	if err := d.observe(st, now); err != nil {
		t.Fatal(err)
	}
	st.Model.ID, st.Model.Name, st.Model.Effort = "B", "B", "high"
	st.State = "idle"
	if err := d.observe(st, now); err != nil || d.Session.ModelID != "b-high" {
		t.Fatal("model command lost", d.Session, err)
	}
	d.expireStatus(now.Add(statusLifetime + time.Second))
	if d.Session.Activity != "unknown" || d.Session.NeedsHuman != executor.Unknown {
		t.Fatal("stale status", d.Session)
	}
	st.ID = "foreign"
	if !errors.Is(d.observe(st, now), executor.ErrTerminalMismatch) {
		t.Fatal("foreign conversation accepted")
	}
}

func TestTranscriptIsScopedToTheTerminal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const id = "01234567-89ab-4def-8123-456789abcdef"
	folder := filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "logs")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "transcript.jsonl"), []byte(`{"type":"USER_INPUT","content":"Only once"}
{"type":"PLANNER_RESPONSE","content":"Answer","thinking":"internal"}
{"type":"TOOL","content":"private"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	r := record{Session: executor.Session{NativeID: id, Capabilities: executor.Capabilities{Terminal: true}}}
	r.refreshTranscript()
	r.refreshTranscript()
	if len(r.Entries) != 2 || r.Entries[0].Text != "Only once" || r.Entries[1].Text != "Answer" {
		t.Fatal("unexpected transcript")
	}
}

func TestInitialIdleDoesNotConfirmTask(t *testing.T) {
	const id = "01234567-89ab-4def-8123-456789abcdef"
	d := &dialog{path: filepath.Join(t.TempDir(), "state"), record: record{Session: executor.Session{ModelID: "chosen"}}, terminal: &interactive{verified: make(chan struct{}), delivered: make(chan struct{})}}
	var st terminalStatus
	st.ID = id
	st.Model.ID = "chosen"
	st.State = "idle"
	if err := d.observe(st, time.Now()); err != nil {
		t.Fatal(err)
	}
	if d.Session.Activity == "idle" || d.Session.Activity == "working" {
		t.Fatal("initial idle unlocked the pending dispatch")
	}
	select {
	case <-d.terminal.delivered:
		t.Fatal("confirmed without a turn")
	default:
	}
}

func TestHelpersKeepACPWhenWorkerUsesTerminal(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import json,sys
assert sys.argv[1:]==["acp"]
for line in sys.stdin:
 d=json.loads(line)
 print(json.dumps(dict(id=d["id"],result=dict(protocolVersion=1,sessionId="helper"))),flush=True)
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	m.TerminalMode = func() bool { return true }
	a := m.Adapter()
	s, err := a.Start(t.Context(), executor.StartRequest{CWD: dir, Role: executor.Helper})
	if err != nil || s.NativeID != "helper" || s.Capabilities.Terminal {
		t.Fatal(s, err)
	}
	if err = a.Stop(t.Context(), s.Key); err != nil {
		t.Fatal(err)
	}
}

func TestUnpinnedTerminalSurvivesSlowModelsAndNonSuffixedEffort(t *testing.T) {
	// 1. Even if h.models is empty (e.g. agy models timed out) and the session
	// was started unpinned (ModelID == ""), a real model slug reported by agy
	// (st.Model.ID != st.Model.Name) with an effort on a non-suffixed model ID
	// must verify cleanly instead of failing with ErrTerminalMismatch.
	const convID = "01234567-89ab-4def-8123-456789abcdef"
	d := &dialog{
		path:   filepath.Join(t.TempDir(), "state.json"),
		record: record{Session: executor.Session{Executor: executor.Antigravity, Key: "antigravity:" + convID, CWD: t.TempDir()}},
		terminal: &interactive{
			verified:  make(chan struct{}),
			delivered: make(chan struct{}),
		},
	}
	var st terminalStatus
	st.ID = convID
	st.State = "working"
	st.Model.ID = "gemini-pro-orchestrator"
	st.Model.Name = "Orchestrator (Carbon)"
	st.Model.Effort = "high"
	if err := d.observe(st, time.Now()); err != nil {
		t.Fatalf("unpinned terminal rejected valid agy status frame: %v", err)
	}
	if d.Session.NativeID != convID || d.Session.ModelID != "gemini-pro-orchestrator" {
		t.Fatalf("unexpected session after verification: %+v", d.Session)
	}

	// 2. A session that crashed in terminal mode before NativeID was recorded
	// can still be recovered via Resume into ACP chat mode under the same key.
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	if err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import json,sys
for line in sys.stdin:
 d=json.loads(line)
 m=d.get("method")
 if m=="initialize":
  print(json.dumps(dict(jsonrpc="2.0",id=d["id"],result=dict(protocolVersion=1))),flush=True)
 elif m=="session/new":
  print(json.dumps(dict(jsonrpc="2.0",id=d["id"],result=dict(sessionId="recovered-native",models=dict(currentModelId="gemini-4-neon-high")))),flush=True)
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	brokenKey := executor.Key("antigravity:" + convID)
	brokenRec := record{
		Session: executor.Session{
			Key:          brokenKey,
			Executor:     executor.Antigravity,
			CWD:          dir,
			Role:         string(executor.Worker),
			Lifecycle:    "stopped",
			Capabilities: executor.Capabilities{Terminal: true, Stop: true, History: true},
		},
		Operations: []string{"failed-op"},
	}
	raw, _ := json.Marshal(brokenRec)
	if err := os.WriteFile(m.path(brokenKey), raw, 0600); err != nil {
		t.Fatal(err)
	}
	resumed, err := m.Adapter().Resume(t.Context(), brokenKey)
	if err != nil || resumed.NativeID != "recovered-native" || resumed.Capabilities.Terminal {
		t.Fatalf("expected crashed terminal record to recover into ACP chat, got session=%+v err=%v", resumed, err)
	}
	_ = m.Adapter().Stop(t.Context(), brokenKey)
}

func TestBaseModelMatchesEffortSuffixedTUIAndCleansTranscriptTags(t *testing.T) {
	// ACP stores base model ID "gemini-4-neon" + separate Effort "high", while
	// agy TUI statusLine reports combined ID "gemini-4-neon-high" with effort "high".
	var st terminalStatus
	st.ID = "01234567-89ab-4def-8123-456789abcdef"
	st.Model.ID = "gemini-4-neon-high"
	st.Model.Name = "Gemini Neon (High)"
	st.Model.Effort = "high"
	s := executor.Session{ModelID: "gemini-4-neon", Effort: "high"}
	if !st.matches(s, nil) {
		t.Fatal("base ACP model ID with effort failed to match TUI combined model-effort ID")
	}
	if !st.matches(executor.Session{ModelID: "gemini-4-neon"}, nil) {
		t.Fatal("base ACP model ID without pinned effort failed to match TUI default-effort ID")
	}

	// Transcript reader must strip internal <USER_REQUEST> / <ADDITIONAL_METADATA> wrappers.
	home := t.TempDir()
	t.Setenv("HOME", home)
	folder := filepath.Join(home, ".gemini", "antigravity-cli", "brain", st.ID, ".system_generated", "logs")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	wrapped := "<USER_REQUEST>\naaaa\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-12-28.\n</ADDITIONAL_METADATA>"
	line, _ := json.Marshal(map[string]string{"type": "USER_INPUT", "content": wrapped})
	if err := os.WriteFile(filepath.Join(folder, "transcript.jsonl"), append(line, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	rec := record{Session: executor.Session{NativeID: st.ID, Capabilities: executor.Capabilities{Terminal: true}}}
	rec.refreshTranscript()
	if len(rec.Entries) != 1 || rec.Entries[0].Text != "aaaa" {
		t.Fatalf("expected stripped user text 'aaaa', got %+v", rec.Entries)
	}
}

func TestFailedTerminalSwitchKeepsChatRegistered(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte(`#!/usr/bin/env python3
import sys,json
if sys.argv[1]=="models":
 print("test\tTest")
 sys.exit(0)
if sys.argv[1]!="acp": sys.exit(2)
for line in sys.stdin:
 q=json.loads(line)
 ans={"protocolVersion":1} if q["method"]=="initialize" else {"sessionId":"00000000-0000-4000-8000-000000000111","models":{"currentModelId":"test"}}
 print(json.dumps({"jsonrpc":"2.0","id":q.get("id"),"result":ans}),flush=True)
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(ctx, dir, func() string { return bin }, func(executor.Role) (bool, string) { return true, "" })
	a := m.Adapter()
	s, err := a.Start(ctx, executor.StartRequest{CWD: dir, Role: executor.Worker})
	if err != nil {
		t.Fatal(err)
	}
	if m.lookup(s.Key) == nil {
		t.Fatal("initial chat missing")
	}
	err = m.SwitchView(ctx, s.Key, "terminal", false)
	if err == nil {
		t.Fatal("failed terminal reported success")
	}
	if m.lookup(s.Key) == nil {
		t.Fatal("chat no longer registered after terminal failure")
	}
	page, err := m.chatPage(ctx, s.Key, "")
	if err != nil || page.Controls == nil || page.Controls.ViewMode != "chat" {
		t.Fatalf("missing chat: %v %v", page.Controls, err)
	}
	if err := a.Stop(ctx, s.Key); err != nil {
		t.Fatal(err)
	}
}
