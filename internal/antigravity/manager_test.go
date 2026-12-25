package antigravity

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestConversation(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import json,sys
def emit(**d):
 print(json.dumps(dict(jsonrpc='2.0',**d)), flush=True)
def chunk(role,text):
 emit(method='session/update',params=dict(sessionId='native',update=dict(sessionUpdate=role+'_message_chunk',content=dict(type='text',text=text))))
for line in sys.stdin:
 d=json.loads(line)
 m=d.get('method')
 if m=='initialize': emit(id=d['id'],result=dict(protocolVersion=1))
 elif m in ['session/new','session/load']:
  if m=='session/load':
   assert d['params']['sessionId']=='native'
   chunk('user','choose')
   chunk('agent','Blue')
  emit(id=d['id'],result=dict(sessionId='native',models=dict(currentModelId='model')))
 elif m=='session/prompt':
  turn=d['id']
  emit(id='q',method='elicitation/create',params=dict(sessionId='native',mode='form',requestedSchema=dict(properties=dict(q1=dict(type='string',title='Color?',oneOf=[{'const':'1','title':'Blue'}])))))
 elif m=='session/cancel':
  emit(id=turn,result=dict(stopReason='cancelled'))
 elif d['id']=='q':
  assert d['result']=={'action':'accept','content':{'q1':'1'}}
  chunk('agent','Bl')
  chunk('agent','ue')
  emit(id=turn,result=dict(stopReason='end_turn'))
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	makeAdapter := func() executor.Adapter {
		return New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" }).Adapter()
	}
	a := makeAdapter()
	if _, err := a.Start(ctx, executor.StartRequest{Role: executor.Standalone, CWD: dir}); !errors.Is(err, executor.ErrUnsupported) {
		t.Fatal(err)
	}
	s, err := a.Start(ctx, executor.StartRequest{Role: executor.Worker, CWD: dir})
	if err != nil {
		t.Fatal(err)
	}
	k := s.Key
	msg := executor.Message{Text: "choose", OperationID: "first", First: true}
	if _, err = a.Send(ctx, k, msg); err != nil {
		t.Fatal(err)
	}
	wait := func(ready func() bool) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for !ready() {
			if time.Now().After(until) {
				t.Fatal("no ACP response")
			}
			time.Sleep(time.Millisecond)
		}
	}
	pending := func() bool { r, _ := a.Requests(ctx, k); return len(r) == 1 }
	wait(pending)
	if _, err = a.OpenTerminal(ctx, k, 80, 24); err == nil {
		t.Fatal("took writer from pending question")
	}
	if _, err = a.Send(ctx, k, executor.Message{Text: "next", OperationID: "second"}); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
	r, _ := a.Requests(ctx, k)
	answer := executor.Answer{Token: r[0].Token, Answers: map[string][]string{"q1": {"Blue"}}}
	if err = a.Respond(ctx, k, answer); err != nil {
		t.Fatal(err)
	}
	if err = a.Respond(ctx, k, answer); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
	wait(func() bool { w, _ := a.LastWords(ctx, k); return w.Words == "Blue" })
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	a = makeAdapter()
	s, err = a.Resume(ctx, k)
	if err != nil || s.NativeID != "native" || s.Key != k {
		t.Fatal(s, err)
	}
	if _, err = a.Send(ctx, k, msg); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
	h, err := a.History(ctx, k)
	if err != nil || len(h) != 2 || h[1].Text != "Blue" {
		t.Fatal(h, err)
	}
	if _, err = a.Send(ctx, k, executor.Message{Text: "again", OperationID: "next"}); err != nil {
		t.Fatal(err)
	}
	wait(pending)
	if err = a.Respond(ctx, k, answer); !errors.Is(err, executor.ErrConflict) {
		t.Fatal("accepted an old token on a reused RPC id", err)
	}
	if err = a.Interrupt(ctx, k); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { rows, _ := a.List(ctx); return len(rows) == 1 && rows[0].Activity == "idle" && !pending() })
	if _, err = a.Send(ctx, k, executor.Message{Text: "one more", OperationID: "lost"}); err != nil {
		t.Fatal(err)
	}
	wait(pending)
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	a = makeAdapter()
	if _, err = a.Resume(ctx, k); err != nil {
		t.Fatal(err)
	}
	history, err := a.History(ctx, k)
	if err != nil || len(history) == 0 || !strings.Contains(history[len(history)-1].Text, "Color?") || pending() {
		t.Fatal("interrupted question lost or live grant replayed", history, err)
	}
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
}

func TestPermissionRepliesAreScopedToOneAction(t *testing.T) {
	r := request{grants: map[string]string{"accept": "once", "decline": "reject"}}
	for decision, want := range map[string]string{"accept": "once", "decline": "reject", "cancel": ""} {
		value, err := r.reply(executor.Answer{Decision: decision})
		if err != nil {
			t.Fatal(err)
		}
		result := value.(map[string]any)["outcome"].(map[string]string)
		if result["optionId"] != want || (decision == "cancel" && result["outcome"] != "cancelled") {
			t.Fatalf("%s: %v", decision, result)
		}
	}
	delete(r.grants, "accept")
	if _, err := r.reply(executor.Answer{Decision: "accept"}); err == nil {
		t.Fatal("accepted without a one-shot grant")
	}
}

func TestAntigravityUnavailable(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		a := New(t.Context(), t.TempDir(), func() string { return "" }, func(executor.Role) (bool, string) { return enabled, "" }).Adapter()
		s, err := a.Start(t.Context(), executor.StartRequest{Role: executor.Helper, CWD: t.TempDir()})
		if s.Key != "" {
			t.Fatal("failed launch reported a session")
		}
		if !errors.Is(err, executor.ErrUnavailable) {
			t.Fatal(err)
		}
	}
}

func TestLostProcessPersistsNoLiveApproval(t *testing.T) {
	const key = "antigravity:01a1a6d4-90a4-70f3-9130-a59ec873d0ba"
	m := New(t.Context(), t.TempDir(), nil, nil)
	d := dialog{path: m.path(key), pending: map[string]request{}, turn: "turn"}
	d.Session = executor.Session{Key: key, Executor: executor.Antigravity, NativeID: "native", CWD: t.TempDir(), Activity: "working"}
	var p packet
	if err := json.Unmarshal([]byte(`{"id":"rpc-id","method":"session/request_permission","params":{"sessionId":"native","toolCall":{"kind":"execute","title":"private-title","rawInput":{"cmd":"private-command"}},"options":[{"kind":"allow_always","optionId":"always"},{"kind":"reject_once","optionId":"no"}]}}`), &p); err != nil {
		t.Fatal(err)
	}
	if err := d.ask(p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(d.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.pending) != 1 {
		t.Fatal(d.pending)
	}
	for token, r := range d.pending {
		for _, forbidden := range []string{token, "rpc-id", "private-command", "private-title"} {
			if strings.Contains(string(data), forbidden) {
				t.Fatal("persisted live request data")
			}
		}
		if _, err := r.reply(executor.Answer{Decision: "accept"}); err == nil {
			t.Fatal("granted permanent approval")
		}
	}
	// Read the journal without a graceful stop, as after a crashed panel.
	h, err := m.Adapter().History(t.Context(), key)
	if err != nil || len(h) != 1 || h[0].Role != "expiredPermission" {
		t.Fatal(h, err)
	}
}

// A declined edit can end an agy turn without an assistant message.
// A team waiter must see a failure instead of polling idle forever.
func TestHelperEndingWithoutAnswer(t *testing.T) {
	d := dialog{turn: "job", path: filepath.Join(t.TempDir(), "journal")}
	d.Session.Role = string(executor.Helper)
	d.appendEntry("user", "test")
	d.appendEntry("tool", "edit failed")
	d.output = bufio.NewScanner(strings.NewReader(`{"id":"job","result":{"stopReason":"end_turn"}}`))
	if !d.output.Scan() {
		t.Fatal("no reply")
	}
	if err := d.receive(); err != nil {
		t.Fatal(err)
	}
	if d.Session.Activity != "error" {
		t.Fatal(d.Session.Activity)
	}
}
