package antigravity

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kroticw/fleetdeck/internal/acp"
	"github.com/kroticw/fleetdeck/internal/executor"
)

type frame struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method,omitempty"`
	Params  any    `json:"params,omitempty"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
}

type params struct {
	SessionID string `json:"sessionId,omitempty"`
	Prompt    []any  `json:"prompt,omitempty"`
	Type      string `json:"type,omitempty"`
	Text      string `json:"text,omitempty"`
}

type packet struct {
	ID     json.RawMessage
	Method string
	Params struct {
		SessionID string
		Update    struct {
			SessionUpdate, Title, Status, Kind, ToolCallID string
			AvailableCommands                              []executor.ChatCommand
			Content                                        json.RawMessage
			RawInput                                       json.RawMessage
			RawOutput                                      json.RawMessage
			Locations                                      []struct {
				Path string `json:"path"`
			}
		}
		Mode, Message   string
		RequestedSchema struct{ Properties map[string]property }
		Options         []struct{ Kind, OptionID, Name string }
		ToolCall        struct {
			Title, Kind string
			RawInput    json.RawMessage
		}
	}
	Error *struct {
		Code    int
		Message string
	}
	Result struct {
		ProtocolVersion       int
		AgentCapabilities     struct{ PromptCapabilities struct{ Image bool } }
		StopReason, SessionID string
		Models                struct {
			CurrentModelID  string
			AvailableModels []executor.ChatModel
		}
		ConfigOptions []acp.ConfigOption `json:"configOptions"`
	}
}

func (d *dialog) write(f frame) error {
	f.JSONRPC = "2.0"
	return json.NewEncoder(d.input).Encode(f)
}

func (d *dialog) call(method string, p any) (packet, error) {
	id := rand.Text()
	if err := d.write(frame{ID: id, Method: method, Params: p}); err != nil {
		return packet{}, err
	}
	for d.output.Scan() {
		var a packet
		if err := json.Unmarshal(d.output.Bytes(), &a); err != nil {
			return a, err
		}
		if a.Method != "" {
			if len(a.ID) > 0 {
				return a, fmt.Errorf("during startup Antigravity requests %s. Check workspace trust and login in agy", a.Method)
			}
			d.update(a)
			continue
		}
		if string(a.ID) != fmt.Sprintf("%q", id) {
			return a, errors.New("unexpected ACP startup response")
		}
		if a.Error != nil {
			return a, fmt.Errorf("agy %s: %s (%d). Check agy login and workspace access", method, a.Error.Message, a.Error.Code)
		}
		return a, nil
	}
	return packet{}, errors.New("agy acp stopped during startup. Check agy login and ACP support")
}

func (d *dialog) initialize(model string) error {
	a, err := d.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"elicitation": map[string]any{"form": struct{}{}}}})
	if err != nil {
		return err
	}
	if a.Result.ProtocolVersion != 1 {
		return errors.New("unsupported Antigravity ACP version")
	}
	d.controls.Images = a.Result.AgentCapabilities.PromptCapabilities.Image
	d.controls.ViewMode = "chat"
	d.controls.CanSwitchView = true
	d.controls.CanInterrupt = true
	d.controls.CanSteer = true
	d.controls.CanQueue = true
	s := &d.Session
	mcps := make([]any, 0, len(d.mcpServers))
	for _, srv := range d.mcpServers {
		mcps = append(mcps, srv)
	}
	p := map[string]any{"cwd": s.CWD, "mcpServers": mcps}
	method := "session/new"
	old := d.Entries
	if s.NativeID != "" {
		method = "session/load"
		p["sessionId"] = s.NativeID
		d.Entries = nil
		model = s.ModelID
	}
	a, err = d.call(method, p)
	if err != nil {
		return err
	}
	if s.NativeID != "" {
		if a.Result.SessionID != "" && s.NativeID != a.Result.SessionID {
			return executor.ErrNotResumable
		}
		if len(d.Entries) == 0 {
			d.Entries = old
		}
	} else {
		s.NativeID = a.Result.SessionID
		if s.NativeID == "" {
			return executor.ErrNotResumable
		}
	}
	if cmds, ok := d.earlyCommands[s.NativeID]; ok {
		d.controls.Commands = cmds
	}
	d.earlyCommands = nil
	models := a.Result.Models
	d.controls.Models = models.AvailableModels
	curModel := models.CurrentModelID
	if cfgModels, cfgCur, efforts, curEffort, hasCfg := acp.ParseConfigModels(a.Result.ConfigOptions); hasCfg {
		d.hasConfigOpts = true
		d.controls.Models = cfgModels
		d.controls.Efforts = efforts
		d.controls.Effort = cmp.Or(s.Effort, curEffort)
		curModel = cfgCur
	}
	s.ModelID = cmp.Or(model, curModel)
	label := s.ModelID
	if model != "" && model != curModel {
		found := false
		for _, v := range d.controls.Models {
			if v.ModelID == model {
				found = true
				label = v.Name
				break
			}
		}
		if !found {
			return fmt.Errorf("selected Antigravity model %q unavailable for this account", model)
		}
		method := "session/set_model"
		params := map[string]string{"sessionId": s.NativeID, "modelId": model}
		if d.hasConfigOpts {
			method = "session/set_config_option"
			params = map[string]string{"sessionId": s.NativeID, "configId": "model", "value": model}
		}
		if _, err = d.call(method, params); err != nil {
			return err
		}
	}
	s.Model = &executor.Metric[string]{Value: label, Source: "ACP", ObservedAt: time.Now()}
	return nil
}

func (d *dialog) appendEntry(role, text string) {
	now := time.Now()
	if role == "user" {
		clear(d.toolRows)
	}
	d.Entries = append(d.Entries, executor.Entry{ID: rand.Text(), Role: role, Text: text, At: &now})
}

func (d *dialog) update(a packet) {
	if a.Method != "session/update" || a.Params.SessionID == "" {
		return
	}
	if d.Session.NativeID == "" && a.Params.Update.SessionUpdate == "available_commands_update" {
		if d.earlyCommands == nil {
			d.earlyCommands = make(map[string][]executor.ChatCommand)
		}
		d.earlyCommands[a.Params.SessionID] = a.Params.Update.AvailableCommands
		return
	}
	if a.Params.SessionID != d.Session.NativeID {
		return
	}
	u := a.Params.Update
	switch u.SessionUpdate {
	case "available_commands_update":
		d.controls.Commands = u.AvailableCommands
	case "agent_thought_chunk":
		var c struct{ Type, Text string }
		if json.Unmarshal(u.Content, &c) != nil || c.Type != "text" || c.Text == "" || d.turn == "" {
			return
		}
		d.liveThought += c.Text
	case "user_message_chunk", "agent_message_chunk":
		var c struct{ Type, Text string }
		if json.Unmarshal(u.Content, &c) != nil {
			return
		}
		if u.SessionUpdate == "agent_message_chunk" {
			d.liveThought = ""
		}
		if c.Type == "image" && u.SessionUpdate == "user_message_chunk" {
			if n := len(d.Entries); n == 0 || d.Entries[n-1].Role != "user" {
				d.appendEntry("user", "")
			}
			d.Entries[len(d.Entries)-1].ImageCount++
			return
		}
		if c.Type != "text" || c.Text == "" {
			return
		}
		role := "assistant"
		if u.SessionUpdate == "user_message_chunk" {
			role = "user"
		}
		if n := len(d.Entries); n > 0 && d.Entries[n-1].Role == role {
			d.Entries[n-1].Text += c.Text
			if role == "assistant" && d.turn != "" {
				d.Entries[n-1].Streaming = true
			}
			return
		}
		d.appendEntry(role, c.Text)
		if role == "assistant" && d.turn != "" {
			d.Entries[len(d.Entries)-1].Streaming = true
		}
	case "tool_call", "tool_call_update":
		d.liveThought = ""
		d.updateTool(u.ToolCallID, u.Kind, u.Title, u.Status, u.RawInput, u.RawOutput, u.Locations, u.Content)
	}
}

func (d *dialog) receive() error {
	var a packet
	if err := json.Unmarshal(d.output.Bytes(), &a); err != nil {
		return err
	}
	if a.Method != "" {
		if len(a.ID) > 0 {
			return d.ask(a)
		}
		d.update(a)
		return nil
	}
	if change := d.change; change != nil && string(a.ID) == fmt.Sprintf("%q", change.id) {
		return d.confirmModel(a)
	}
	if d.turn == "" || string(a.ID) != fmt.Sprintf("%q", d.turn) {
		return errors.New("unexpected ACP turn response")
	}
	for i := range d.Entries {
		d.Entries[i].Streaming = false
	}
	d.expire()
	clear(d.pending)
	d.waiting()
	d.liveThought = ""
	d.turn = ""
	if d.turnDone != nil {
		close(d.turnDone)
		d.turnDone = nil
	}
	d.Session.Activity = "idle"
	switch {
	case a.Error != nil:
		d.Session.Activity = "error"
		d.appendEntry("error", "Antigravity could not complete the turn.")
	case a.Result.StopReason == "cancelled":
		d.appendEntry("cancelled", "")
	case a.Result.StopReason != "end_turn":
		d.appendEntry("error", "Antigravity ended the turn without a final answer.")
	}
	// A helper can finish on a denied tool call with no reply. Mark this
	// terminal for team waiters, which otherwise keep polling an idle job.
	if d.Session.Role == string(executor.Helper) && (len(d.Entries) == 0 || d.Entries[len(d.Entries)-1].Role != "assistant") {
		d.Session.Activity = "error"
	}
	return d.save()
}

func (d *dialog) updateTool(id, kind, title, status string, rawIn, rawOut json.RawMessage, locs []struct {
	Path string `json:"path"`
}, content json.RawMessage) {
	if d.toolRows == nil {
		d.toolRows = make(map[string]*acp.TrackedTool)
	}
	if d.toolOutputs == nil {
		d.toolOutputs = make(map[string]string)
	}
	var contentSlice []json.RawMessage
	if len(content) > 0 {
		if json.Unmarshal(content, &contentSlice) != nil {
			contentSlice = []json.RawMessage{content}
		}
	}
	idx, out := acp.ApplyToolUpdate(d.Session.CWD, &d.Entries, d.toolRows, acp.ToolUpdate{
		ToolCallID: id,
		Kind:       kind,
		Title:      title,
		Status:     status,
		RawInput:   rawIn,
		RawOutput:  rawOut,
		Locations:  locs,
		Content:    contentSlice,
	}, time.Now())
	if out != "" && idx >= 0 && idx < len(d.Entries) {
		d.toolOutputs[d.Entries[idx].ID] = out
	}
}
