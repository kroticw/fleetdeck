package antigravity

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestChatControlsAndImages(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import sys,json,base64
def emit(**fields):
 print(json.dumps(dict(jsonrpc='2.0',**fields)),flush=True)
def update(**data):
 emit(method='session/update',params=dict(sessionId='s',update=data))
for line in sys.stdin:
 req=json.loads(line)
 p=req['params']; method=req['method']; i=req.get('id')
 if method=='initialize':
  emit(id=i,result=dict(protocolVersion=1,agentCapabilities=dict(promptCapabilities=dict(image=True))))
 elif method in ('session/new','session/load'):
  update(sessionUpdate="available_commands_update",availableCommands=[dict(name="help",description="Available commands")])
  emit(id=i,result=dict(sessionId='s',models=dict(currentModelId='a',availableModels=[dict(modelId=x,name=x.upper()) for x in 'abc'])))
 elif method=='session/set_model':
  if p['modelId']=='c':emit(id=i,error=dict(code=-32000,message="private error"))
  else:emit(id=i,result={})
 elif method=='session/prompt':
  items=p['prompt']
  if items[0]['type']=='text' and items[0]['text']=='/help':
   update(sessionUpdate="available_commands_update",availableCommands=[])
  else:
   assert items[-1]['type']=='image' and items[-1]['mimeType']=='image/png'
   assert base64.b64decode(items[-1]['data']).startswith(b'\x89PNG')
  update(sessionUpdate="agent_thought_chunk",content=dict(type='text',text='private'))
  update(sessionUpdate="agent_message_chunk",content=dict(type='text',text='ok'))
  emit(id=i,result=dict(stopReason='end_turn'))
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	m := New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	a := m.Adapter()
	s, err := a.Start(ctx, executor.StartRequest{CWD: dir, Role: executor.Worker})
	if err != nil {
		t.Fatal(err)
	}
	k := s.Key
	defer func() { _ = a.Stop(ctx, k) }()
	page := func() executor.HistoryPage {
		p, e := a.HistoryPage(ctx, k, "")
		if e != nil || p.Controls == nil {
			t.Fatal(e)
		}
		return p
	}
	if c := page().Controls; !c.Images || c.Model != "a" || len(c.Commands) != 1 || len(c.Models) != 3 {
		t.Fatal(c)
	}
	if err = m.Chat(ctx, k, executor.ChatAction{Model: "b"}); err != nil {
		t.Fatal(err)
	}
	if err = m.Chat(ctx, k, executor.ChatAction{Model: "c"}); err == nil || page().Controls.Model != "b" {
		t.Fatal("unconfirmed change")
	}
	send := func(action executor.ChatAction) {
		if e := m.Chat(ctx, k, action); e != nil {
			t.Fatal(e)
		}
		for page().Controls.Working {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Millisecond):
			}
		}
	}
	send(executor.ChatAction{Text: "/help"})
	if err = m.Chat(ctx, k, executor.ChatAction{Text: "/help"}); !errors.Is(err, executor.ErrUnsupported) {
		t.Fatal("stale command accepted", err)
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	images := []executor.ChatImage{{MIME: "image/png", Data: buf.Bytes()}}
	const id = "25c89c60-a1e3-4519-98bc-5efa46564866"
	send(executor.ChatAction{Images: images, ClientID: id})
	if page().Entries[2].ID != "chat:"+id {
		t.Fatal("missing preview binding")
	}
	if e := m.Chat(ctx, k, executor.ChatAction{Images: images, ClientID: id}); !errors.Is(e, executor.ErrConflict) {
		t.Fatal("duplicate delivery", e)
	}
	send(executor.ChatAction{Text: "look", Images: images})
	p := page()
	if len(p.Entries) != 6 || p.Entries[2].ImageCount != 1 || p.Entries[4].Text != "look" {
		t.Fatal("image history missing")
	}
	data, err := os.ReadFile(m.path(k))
	if err != nil || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(buf.Bytes()))) || strings.Contains(string(data), "private") || !json.Valid(data) {
		t.Fatal("journal leak or corruption")
	}
	if err = a.Stop(ctx, k); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Resume(ctx, k); err != nil || page().Controls.Model != "b" {
		t.Fatal("model not restored", err)
	}
}

func TestRejectInvalidChatPictures(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	pic := executor.ChatImage{MIME: "image/png", Data: b.Bytes()}
	for _, pics := range [][]executor.ChatImage{{pic, pic, pic, pic, pic}, {{MIME: "image/jpeg", Data: b.Bytes()}}, {{MIME: "image/png", Data: make([]byte, 7<<20)}}, {{MIME: "image/png", Data: b.Bytes()[:33]}}} {
		if validateImages(pics) == nil {
			t.Fatal("invalid image accepted")
		}
	}
}

func TestOrchestratorToolDiffsAndReadOnlyGuard(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "agy")
	err := os.WriteFile(cli, []byte(`#!/usr/bin/env python3
import sys, json
def emit(**fields):
 print(json.dumps(dict(jsonrpc='2.0', **fields)), flush=True)
def update(**data):
 emit(method='session/update', params=dict(sessionId='orch', update=data))
for line in sys.stdin:
 req = json.loads(line)
 method = req.get('method')
 i = req.get('id')
 if method == 'initialize':
  emit(id=i, result=dict(protocolVersion=1))
 elif method == 'session/new':
  assert len(req['params']['mcpServers']) == 1
  emit(id=i, result=dict(sessionId='orch', configOptions=[
   dict(id='model', currentValue='m1', options=[dict(value='m1', name='M1')]),
   dict(id='effort', currentValue='medium', options=[dict(value='low', name='Low'), dict(value='high', name='High')]),
  ]))
 elif method == 'session/set_config_option':
  assert req['params']['configId'] == 'effort' and req['params']['value'] == 'high'
  emit(id=i, result={})
 elif method == 'session/prompt':
  turn = i
  update(sessionUpdate='tool_call', toolCallId='tc-1', kind='edit', title='Edit main.go', status='in_progress', locations=[dict(path=req['params']['sessionId'])])
  update(sessionUpdate='tool_call_update', toolCallId='tc-1', status='completed', content=[
   dict(type='diff', path='main.go', oldText='old\n', newText='new\n'),
   dict(type='content', content=dict(type='text', text='full tool log token=secret123')),
  ])
  emit(id='perm1', method='session/request_permission', params=dict(
   sessionId='orch',
   toolCall=dict(kind='edit', title='Write secret.txt'),
   options=[dict(kind='allow_once', optionId='allow'), dict(kind='reject_once', optionId='deny')],
  ))
 elif i == 'perm1':
  assert req['result']['outcome']['optionId'] == 'deny'
  update(sessionUpdate='agent_message_chunk', content=dict(type='text', text='reviewed'))
  emit(id=turn, result=dict(stopReason='end_turn'))
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	m := New(ctx, dir, func() string { return cli }, func(executor.Role) (bool, string) { return true, "" })
	m.ReadOnly = func(executor.Key) bool { return true }
	m.MCPServers = func(_ executor.Key, r executor.Role) []acp.MCPServer {
		if r != executor.Orchestrator {
			t.Fatalf("unexpected role %s", r)
		}
		return []acp.MCPServer{{Name: "fleetdeck", Command: "/bin/true"}}
	}
	a := m.Adapter()
	s, err := a.Start(ctx, executor.StartRequest{CWD: dir, Role: executor.Orchestrator, Name: "orchestrator"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Stop(ctx, s.Key) }()
	if err := a.Chat(ctx, s.Key, executor.ChatAction{Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Chat(ctx, s.Key, executor.ChatAction{Text: "audit"}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(5 * time.Second)
	for {
		p, err := a.HistoryPage(ctx, s.Key, "")
		if err != nil {
			t.Fatal(err)
		}
		if !p.Controls.Working && len(p.Entries) >= 3 {
			var toolRow *executor.Entry
			for i := range p.Entries {
				if p.Entries[i].Role == "tool" {
					toolRow = &p.Entries[i]
				}
			}
			if toolRow == nil || toolRow.Tool == nil || toolRow.Tool.Additions != 1 || toolRow.Tool.Deletions != 1 || !toolRow.Tool.HasFullOutput {
				t.Fatalf("unexpected tool row: %+v", toolRow)
			}
			full, err := a.ToolOutput(ctx, s.Key, toolRow.ID)
			if err != nil || strings.Contains(full, "secret123") || !strings.Contains(full, "[redacted]") {
				t.Fatalf("tool output redaction failed: %q err=%v", full, err)
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("timed out waiting for turn")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
