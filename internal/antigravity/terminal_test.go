package antigravity

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestTerminalHandoff(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import json,sys,os,subprocess,socket
native="01234567-89ab-4def-8123-456789abcdef"
def log(word):
 with open("events","a") as f: print(word,file=f)
def emit(**d): print(json.dumps(d),flush=True)
if sys.argv[1]=="acp":
 for line in sys.stdin:
  d=json.loads(line)
  method=d.get("method")
  if method=="initialize": emit(id=d["id"],result=dict(protocolVersion=1))
  elif method in ("session/new","session/load"):
   if method=="session/load": assert d["params"]["sessionId"]==native
   log(method)
   current="chosen-medium" if method=="session/new" else "default-high"
   emit(id=d["id"],result=dict(sessionId=native,models=dict(currentModelId=current,availableModels=[dict(modelId="chosen-medium",name="Chosen (Medium)")])))
  elif method=="session/set_model":
   assert d["params"]==dict(sessionId=native,modelId="chosen-medium")
   log("restored model")
   emit(id=d["id"],result={})
  elif method=="session/prompt":
   log("prompt")
   emit(id=d["id"],result=dict(stopReason="end_turn"))
else:
 assert os.isatty(0) and "--no-server" in sys.argv and "--continue" not in sys.argv
 assert sys.argv[sys.argv.index("--conversation")+1]==native
 assert sys.argv[sys.argv.index("--model")+1]=="chosen-medium"
 log("terminal")
 command=json.loads(sys.argv[sys.argv.index("--settings")+1])["statusLine"]["command"]
 def report(data):
  if os.path.exists("/usr/bin/nc"):
   subprocess.run(command,shell=True,input=json.dumps(data).encode(),check=True)
  else:
   with socket.socket(socket.AF_UNIX) as sock:
    sock.connect(os.environ["FLEETDECK_AGY_STATUS"])
    sock.sendall(json.dumps(data).encode())
 report(dict(conversation_id=native))
 data=dict(conversation_id="foreign" if os.path.exists("wrong") else native,model=dict(id="Chosen (Medium)",display_name="Chosen (Medium)",effort="medium"))
 report(data)
 print("ready",flush=True)
 for line in sys.stdin:
  subprocess.run(command,shell=True,input=json.dumps(data).encode(),check=True)
  log("key "+line.strip())
  if line.strip()=="exit": break
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	manager := New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	a := manager.Adapter()
	if a.OpenTerminal == nil {
		t.Fatal("no interactive Antigravity adapter")
	}
	s, err := a.Start(ctx, executor.StartRequest{Role: executor.Worker, CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	k := s.Key
	peer := New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	if _, e := peer.Adapter().Resume(ctx, k); !errors.Is(e, executor.ErrConflict) {
		t.Fatalf("second panel obtained writer: %v", e)
	}
	attach := func() (executor.Terminal, error) { return a.OpenTerminal(ctx, k, 80, 24) }
	if _, err := attach(); err == nil {
		t.Fatal("replaced ACP before first delivery")
	}
	msg := executor.Message{OperationID: "card", Text: "once", First: true}
	if _, err := a.Send(ctx, k, msg); err != nil {
		t.Fatal(err)
	}
	waitFor := func(ready func() bool) {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for !ready() {
			if time.Now().After(end) {
				t.Fatal("timeout waiting for transport")
			}
			time.Sleep(time.Millisecond * 10)
		}
	}
	idle := func() bool {
		p, e := a.HistoryPage(ctx, k, "")
		return e == nil && p.Controls != nil && !p.Controls.Working && p.Controls.Model == "chosen-medium"
	}
	waitFor(idle)
	wrong := filepath.Join(dir, "wrong")
	if err := os.WriteFile(wrong, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := attach(); err == nil || !strings.Contains(err.Error(), "conversation") {
		t.Fatalf("wrong ID: %v", err)
	}
	waitFor(idle)
	if err := os.Rename(wrong, wrong+".disabled"); err != nil {
		t.Fatal(err)
	}
	v, err := attach()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = v.Close() }()
	line, err := bufio.NewReader(v).ReadString('\n')
	if err != nil || !strings.Contains(line, "ready") || !v.Writable() {
		t.Fatal(line, err)
	}
	if _, err := a.Send(ctx, k, executor.Message{OperationID: "other", Text: "unsafe"}); err == nil {
		t.Fatal("parallel ACP writer")
	}
	if err := v.Resize(ctx, 90, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Write([]byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := attach()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Close() }()
	if _, err := next.Write([]byte("exit\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(idle)
	if _, err := a.Send(ctx, k, msg); !errors.Is(err, executor.ErrConflict) {
		t.Fatal("duplicate first task", err)
	}
	list, err := a.List(ctx)
	if err != nil || len(list) != 1 || list[0].Key != k || list[0].NativeID != s.NativeID {
		t.Fatal(list, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "events"))
	if err != nil || string(data) != "session/new\nprompt\nterminal\nsession/load\nrestored model\nterminal\nkey hello\nkey exit\nsession/load\nrestored model\n" {
		t.Fatalf("events %q: %v", data, err)
	}
	if err := a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	restarted := peer.Adapter()
	resumed, err := restarted.Resume(ctx, k)
	if err != nil || resumed.Key != k || resumed.NativeID != s.NativeID || resumed.ModelID != s.ModelID {
		t.Fatal(resumed, err)
	}
	if _, err := restarted.Send(ctx, k, msg); !errors.Is(err, executor.ErrConflict) {
		t.Fatal("replayed after restart", err)
	}
	if err := restarted.Stop(ctx, k); err != nil {
		t.Fatal(err)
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
