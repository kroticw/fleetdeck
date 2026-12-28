package codexruntime

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
)

// observer keeps the latest thread status Codex reported and when. Without a
// live connection nothing is known: activity and NeedsHuman become unknown.
type observer struct {
	savePartial  func(string, string, executor.Entry) error
	chatWatchers map[*chatWatch]struct{}
	mu           sync.Mutex
	cwd          string
	connected    bool
	status       string
	flags        []string
	at           time.Time
	context      *ContextUse
	// primary and secondary are the account's limit windows; limitsAt is
	// when either was last reported.
	primary, secondary *LimitWindow
	limitsAt           time.Time

	activeTurn     string
	turnStarted    int64
	liveItems      []executor.Entry
	outputs        map[string]string
	models         []executor.ChatModel
	skills         []executor.ChatCommand
	mcpServers     []executor.MCPServerInfo
	threadID       string
	sandbox        string
	approvalPolicy string
	model          string
	effort         string
}

// ContextUse is the context the thread's last turn filled, as Codex
// reported it, against the model's window.
type ContextUse struct {
	Tokens     int64     `json:"tokens"`
	Window     int64     `json:"window"`
	ObservedAt time.Time `json:"observedAt"`
}

// AccountLimits are the Codex account's rate-limit windows as last reported,
// in Codex's order (primary first). They are the account's, not the
// thread's, and never mixed with another provider's.
type AccountLimits struct {
	Windows    []LimitWindow `json:"windows"`
	ObservedAt time.Time     `json:"observedAt"`
}

type LimitWindow struct {
	Minutes     int64      `json:"minutes,omitempty"`
	UsedPercent float64    `json:"usedPercent"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
}

type nativeLimitWindow struct {
	UsedPercent float64 `json:"usedPercent"`
	Minutes     *int64  `json:"windowDurationMins"`
	ResetsAt    *int64  `json:"resetsAt"`
}

type nativeLimits struct {
	Primary   *nativeLimitWindow `json:"primary"`
	Secondary *nativeLimitWindow `json:"secondary"`
}

func (w *nativeLimitWindow) window() *LimitWindow {
	if w == nil {
		return nil
	}
	out := &LimitWindow{UsedPercent: w.UsedPercent}
	if w.Minutes != nil {
		out.Minutes = *w.Minutes
	}
	if w.ResetsAt != nil {
		at := time.Unix(*w.ResetsAt, 0).UTC()
		out.ResetsAt = &at
	}
	return out
}

// mergeLimits applies a snapshot, which may be sparse: a window it leaves
// out keeps its last value.
func (o *observer) mergeLimits(l nativeLimits) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if w := l.Primary.window(); w != nil {
		o.primary = w
	}
	if w := l.Secondary.window(); w != nil {
		o.secondary = w
	}
	if l.Primary != nil || l.Secondary != nil {
		o.limitsAt = time.Now().UTC()
	}
}

// usage is the last observed context and account limits; nil is unmeasured.
func (o *observer) usage() (*ContextUse, *AccountLimits) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var c *ContextUse
	if o.context != nil {
		copied := *o.context
		c = &copied
	}
	var l *AccountLimits
	for _, w := range []*LimitWindow{o.primary, o.secondary} {
		if w == nil {
			continue
		}
		if l == nil {
			l = &AccountLimits{ObservedAt: o.limitsAt}
		}
		l.Windows = append(l.Windows, *w)
	}
	return c, l
}

type threadStatus struct {
	Type        string   `json:"type"`
	ActiveFlags []string `json:"activeFlags"`
}

// handle runs on the native reader; dispatch has already dropped other
// threads' events, including a subagent's.
func (o *observer) handle(m nativeMessage) {
	switch m.Method {
	case "turn/started", "turn/completed", "thread/status/changed", "item/started", "item/completed", "item/agentMessage/delta", "item/reasoning/summaryTextDelta":
		defer o.signalChat()
	}
	switch m.Method {
	case "thread/tokenUsage/updated":
		var p struct {
			TokenUsage struct {
				Last struct {
					TotalTokens int64 `json:"totalTokens"`
				} `json:"last"`
				Window *int64 `json:"modelContextWindow"`
			} `json:"tokenUsage"`
		}
		// Without the model's window there is no fill to report.
		if json.Unmarshal(m.Params, &p) == nil && p.TokenUsage.Window != nil && *p.TokenUsage.Window > 0 {
			o.mu.Lock()
			o.context = &ContextUse{Tokens: p.TokenUsage.Last.TotalTokens, Window: *p.TokenUsage.Window, ObservedAt: time.Now().UTC()}
			o.mu.Unlock()
		}
		return
	case "account/rateLimits/updated":
		var p struct {
			RateLimits nativeLimits `json:"rateLimits"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			o.mergeLimits(p.RateLimits)
		}
		return
	case "turn/started":
		var p struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			o.mu.Lock()
			o.activeTurn = p.Turn.ID
			o.turnStarted = time.Now().UnixMilli()
			// Preserve any user message already recorded for this turn so the
			// bubble never disappears while Codex is thinking.
			kept := o.liveItems[:0]
			for _, it := range o.liveItems {
				if it.Role == "user" {
					kept = append(kept, it)
				}
			}
			o.liveItems = slices.Clone(kept)
			o.mu.Unlock()
		}
		return
	case "turn/completed":
		var p struct{ Turn struct{ ID, Status string } }
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		o.mu.Lock()
		if p.Turn.ID != "" && p.Turn.ID != o.activeTurn {
			o.mu.Unlock()
			return
		}
		if (p.Turn.Status == "interrupted" || p.Turn.Status == "failed") && o.savePartial != nil {
			for _, e := range slices.Backward(o.liveItems) {
				if e.Role == "assistant" && e.Streaming && e.Text != "" {
					if err := o.savePartial(o.threadID, o.activeTurn, e); err != nil {
						slog.Warn("cannot save interrupted assistant reply", "error", err)
					}
					break
				}
			}
		}
		o.activeTurn = ""
		o.turnStarted = 0
		o.liveItems = nil
		o.mu.Unlock()
		return
	case "item/reasoning/summaryTextDelta":
		var p struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.Delta != "" {
			o.mu.Lock()
			now := time.Now()
			thinkID := "think:" + p.ItemID
			idx := slices.IndexFunc(o.liveItems, func(e executor.Entry) bool { return e.ID == thinkID })
			chunk := executor.RedactSecrets(p.Delta)
			if idx >= 0 {
				o.liveItems[idx].Text += chunk
				o.liveItems[idx].Streaming = true
			} else {
				o.liveItems = append(o.liveItems, executor.Entry{
					ID:        thinkID,
					Role:      "thinking",
					Text:      chunk,
					Streaming: true,
					At:        &now,
				})
			}
			o.mu.Unlock()
		}
		return
	case "item/agentMessage/delta":
		var p struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.Delta != "" {
			o.mu.Lock()
			for i := range o.liveItems {
				if o.liveItems[i].Role == "thinking" {
					o.liveItems[i].Streaming = false
				}
			}
			now := time.Now()
			idx := slices.IndexFunc(o.liveItems, func(e executor.Entry) bool { return e.ID == p.ItemID })
			if idx >= 0 {
				o.liveItems[idx].Text += p.Delta
				o.liveItems[idx].Streaming = true
			} else {
				o.liveItems = append(o.liveItems, executor.Entry{
					ID:        p.ItemID,
					Role:      "assistant",
					Text:      p.Delta,
					Streaming: true,
					At:        &now,
				})
			}
			o.mu.Unlock()
		}
		return
	case "item/started", "item/completed":
		var p struct {
			Item json.RawMessage `json:"item"`
		}
		if json.Unmarshal(m.Params, &p) == nil && len(p.Item) > 0 {
			o.mu.Lock()
			if e, out, ok := entry(o.cwd, p.Item); ok {
				if e.Role != "thinking" && e.Role != "user" {
					for i := range o.liveItems {
						if o.liveItems[i].Role == "thinking" {
							o.liveItems[i].Streaming = false
						}
					}
				}
				if m.Method == "item/completed" {
					e.Streaming = false
				}
				idx := slices.IndexFunc(o.liveItems, func(old executor.Entry) bool {
					return old.ID == e.ID && e.ID != ""
				})
				if idx >= 0 {
					old := o.liveItems[idx]
					if old.Role == "assistant" && old.Streaming && e.Text == "" {
						e = old
					}
					o.liveItems[idx] = e
				} else {
					o.liveItems = append(o.liveItems, e)
				}
				if out != "" && e.ID != "" {
					if o.outputs == nil {
						o.outputs = map[string]string{}
					}
					o.outputs[e.ID] = out
				}
			}
			o.mu.Unlock()
		}
		return
	case "thread/status/changed":
	default:
		return
	}
	var p struct {
		Status threadStatus `json:"status"`
	}
	if json.Unmarshal(m.Params, &p) == nil && p.Status.Type != "" {
		o.set(p.Status)
	}
}

func (o *observer) set(s threadStatus) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// A fresh read after a disconnect can be the only evidence that the
	// old turn ended while notifications were unavailable.
	if !o.connected && s.Type != "active" {
		o.activeTurn = ""
		o.turnStarted = 0
	}
	o.connected, o.status, o.flags, o.at = true, s.Type, s.ActiveFlags, time.Now().UTC()
	// Idle can arrive before turn/completed, which still needs the text.
	if s.Type != "active" && o.activeTurn == "" {
		o.liveItems = nil
	}
}

func (o *observer) lost() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.connected = false
}

// view reports activity, whether a human is needed, and the observation
// time. pending counts requests the runtime holds unanswered.
func (o *observer) view(pending int) (string, executor.Verdict, time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.connected || o.status == "" {
		return "unknown", executor.Unknown, o.at
	}
	activity := map[string]string{"active": "working", "idle": "idle", "notLoaded": "idle", "systemError": "error"}[o.status]
	if activity == "" {
		activity = "unknown"
	}
	needs := executor.No
	if pending > 0 || len(o.flags) > 0 {
		needs = executor.Yes
	}
	return activity, needs, o.at
}

// nativeLink keeps one control connection for the owned thread, replacing
// a lost one. Resuming on the new connection replays pending requests under
// fresh tokens; the old tokens die with the old connection.
type nativeLink struct {
	mu      sync.Mutex
	current *nativeControl
	socket  string
	thread  string
	resume  map[string]any
	obs     *observer
}

func (l *nativeLink) get() (*nativeControl, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.current == nil || isDone(l.current.done) {
		return nil, executor.ErrUnavailable
	}
	return l.current, nil
}

// reconcile reads the thread status after (re)connecting rather than waiting
// for the next event.
func (l *nativeLink) reconcile(ctx context.Context, c *nativeControl) error {
	var read struct {
		Thread struct {
			Status threadStatus `json:"status"`
		} `json:"thread"`
	}
	if err := c.call(ctx, "thread/read", map[string]any{"threadId": l.thread, "includeTurns": false}, &read); err != nil {
		return err
	}
	l.obs.set(read.Thread.Status)
	// The account's limits, read now and again every limitsPollEvery while
	// this connection lasts: Codex sends updates only as turns run, so an
	// idle fleet's limits would otherwise go stale. A Codex that cannot say
	// leaves them unmeasured.
	l.readLimits(ctx, c)
	l.readCatalog(ctx, c)
	go l.pollLimits(ctx, c)
	return nil
}

func (l *nativeLink) readCatalog(ctx context.Context, c *nativeControl) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var page struct {
		Data []struct {
			ID            string `json:"id"`
			DisplayName   string `json:"displayName"`
			Hidden        bool   `json:"hidden"`
			IsDefault     bool   `json:"isDefault"`
			DefaultEffort string `json:"defaultReasoningEffort"`
			Efforts       []struct {
				Effort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if c.call(ctx, "model/list", map[string]any{}, &page) == nil {
		var models []executor.ChatModel
		defModel := ""
		for _, m := range page.Data {
			if m.Hidden || m.ID == "" {
				continue
			}
			var effs []string
			for _, e := range m.Efforts {
				if e.Effort != "" {
					effs = append(effs, e.Effort)
				}
			}
			name := m.DisplayName
			if name == "" {
				name = m.ID
			}
			models = append(models, executor.ChatModel{
				ModelID:       m.ID,
				Name:          name,
				Efforts:       effs,
				DefaultEffort: m.DefaultEffort,
			})
			if m.IsDefault && defModel == "" {
				defModel = m.ID
			}
		}
		l.obs.mu.Lock()
		if len(models) > 0 {
			l.obs.models = models
			if l.obs.model == "" && defModel != "" {
				l.obs.model = defModel
			}
		}
		l.obs.mu.Unlock()
	}

	l.readSkills(ctx, c)
	l.refreshMCP(ctx, c)
}

func (l *nativeLink) readSkills(ctx context.Context, c *nativeControl) {
	var page struct {
		Data []struct {
			Skills []struct {
				Name             string `json:"name"`
				Description      string `json:"description"`
				ShortDescription string `json:"shortDescription"`
				Enabled          bool   `json:"enabled"`
			} `json:"skills"`
		} `json:"data"`
	}
	params := map[string]any{}
	if l.obs.cwd != "" {
		params["cwds"] = []string{l.obs.cwd}
	}
	if c.call(ctx, "skills/list", params, &page) != nil {
		return
	}
	var cmds []executor.ChatCommand
	for _, entry := range page.Data {
		for _, sk := range entry.Skills {
			if !sk.Enabled || sk.Name == "" {
				continue
			}
			desc := sk.ShortDescription
			if desc == "" {
				desc = sk.Description
			}
			cmds = append(cmds, executor.ChatCommand{
				Name:        sk.Name,
				Description: desc,
			})
		}
	}
	l.obs.mu.Lock()
	l.obs.skills = cmds
	l.obs.mu.Unlock()
}

func (l *nativeLink) refreshMCP(ctx context.Context, c *nativeControl) {
	mCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var page struct {
		Data []struct {
			Name          string                     `json:"name"`
			AuthStatus    string                     `json:"authStatus"`
			RuntimeStatus string                     `json:"runtimeStatus"`
			Tools         map[string]json.RawMessage `json:"tools"`
			ToolsError    string                     `json:"toolsError"`
		} `json:"data"`
	}
	params := map[string]any{"detail": "toolsAndAuthOnly"}
	if l.thread != "" {
		params["threadId"] = l.thread
	}
	if c.call(mCtx, "mcpServerStatus/list", params, &page) != nil {
		return
	}
	servers := make([]executor.MCPServerInfo, 0, len(page.Data))
	for _, s := range page.Data {
		if s.Name == "" {
			continue
		}
		status := "connected"
		switch {
		case s.RuntimeStatus == "disabled":
			status = "disabled"
		case s.AuthStatus == "notLoggedIn" || s.RuntimeStatus == "authenticationRequired":
			status = "not_logged_in"
		case s.RuntimeStatus == "failed" || s.ToolsError != "":
			status = "failed"
		case s.AuthStatus == "oAuth":
			status = "oauth"
		case s.AuthStatus == "bearerToken":
			status = "bearer"
		}
		servers = append(servers, executor.MCPServerInfo{
			Name:   s.Name,
			Status: status,
			Tools:  len(s.Tools),
		})
	}
	l.obs.mu.Lock()
	l.obs.mcpServers = servers
	l.obs.mu.Unlock()
}

func (o *observer) recordUserTurn(op, text string, images int) {
	if strings.TrimSpace(text) == "" && images == 0 {
		return
	}
	id := "chat:" + strings.TrimPrefix(strings.ToLower(op), "chat:")
	now := time.Now()
	o.mu.Lock()
	defer o.mu.Unlock()
	if slices.ContainsFunc(o.liveItems, func(e executor.Entry) bool { return e.ID == id }) {
		return
	}
	o.liveItems = append(o.liveItems, executor.Entry{
		ID:         id,
		Role:       "user",
		Text:       text,
		ImageCount: images,
		At:         &now,
	})
}

func (o *observer) setSessionConfig(threadID, sandbox, approvalPolicy string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if threadID != "" {
		o.threadID = threadID
	}
	if sandbox != "" {
		o.sandbox = sandbox
	}
	if approvalPolicy != "" {
		o.approvalPolicy = approvalPolicy
	}
}

func (o *observer) chatState() (controls executor.ChatControls, live []executor.Entry, activeTurn string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	working := o.connected && (o.status == "active" || o.activeTurn != "")
	var efforts []string
	for _, m := range o.models {
		if m.ModelID == o.model && len(m.Efforts) > 0 {
			efforts = slices.Clone(m.Efforts)
			break
		}
	}
	if len(efforts) == 0 && len(o.models) > 0 {
		efforts = slices.Clone(o.models[0].Efforts)
	}
	builtins := executor.BuiltinChatCommands(len(o.models) > 0, len(efforts) > 0, true, true)
	meta := &executor.SessionMeta{
		NativeID:             o.threadID,
		CWD:                  o.cwd,
		GitBranch:            executor.ReadGitBranch(o.cwd),
		Sandbox:              o.sandbox,
		PermissionMode:       o.approvalPolicy,
		AvailablePermissions: []string{"never", "on-request", "untrusted"},
		MCPServers:           slices.Clone(o.mcpServers),
	}
	if o.context != nil && o.context.Window > 0 {
		meta.ContextTokens = o.context.Tokens
		meta.ContextWindow = o.context.Window
		meta.ContextPercent = int((o.context.Tokens*100 + o.context.Window/2) / o.context.Window)
	}
	controls = executor.ChatControls{
		Model:         o.model,
		Effort:        o.effort,
		Efforts:       efforts,
		Models:        slices.Clone(o.models),
		Commands:      executor.MergeCommands(builtins, o.skills),
		Images:        true,
		Working:       working,
		Started:       o.turnStarted,
		CanSwitchView: true,
		CanInterrupt:  true,
		CanSteer:      true,
		CanQueue:      true,
		Session:       meta,
	}
	return controls, slices.Clone(o.liveItems), o.activeTurn
}

func (o *observer) setChoice(model, effort string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if model != "" {
		o.model = model
	}
	if effort != "" {
		o.effort = effort
	}
}

func (o *observer) recordOutput(id, out string) {
	if id == "" || out == "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.outputs == nil {
		o.outputs = map[string]string{}
	}
	o.outputs[id] = out
}

func (o *observer) toolOutput(id string) (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out, ok := o.outputs[id]
	return out, ok
}

// limitsPollEvery is how often a connected runtime asks for the account's
// limits; the panel calls a reading older than two minutes stale.
var limitsPollEvery = time.Minute

func (l *nativeLink) readLimits(ctx context.Context, c *nativeControl) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var limits struct {
		RateLimits nativeLimits `json:"rateLimits"`
	}
	if c.call(ctx, "account/rateLimits/read", map[string]any{"excludeResetCreditDetails": true}, &limits) == nil {
		l.obs.mergeLimits(limits.RateLimits)
	}
}

func (l *nativeLink) pollLimits(ctx context.Context, c *nativeControl) {
	tick := time.NewTicker(limitsPollEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case <-tick.C:
			l.readLimits(ctx, c)
		}
	}
}

func (l *nativeLink) connect(ctx context.Context) error {
	c, err := openNativeControl(ctx, l.socket, l.obs.handle)
	if err != nil {
		return err
	}
	c.historySocket = l.socket
	c.own(l.thread)
	if err := c.call(ctx, "thread/resume", l.resume, nil); err != nil {
		c.Close()
		return err
	}
	if err := l.reconcile(ctx, c); err != nil {
		c.Close()
		return err
	}
	l.mu.Lock()
	l.current = c
	l.mu.Unlock()
	return nil
}

// maintain reconnects until ctx ends, backing off up to 30 s.
func (l *nativeLink) maintain(ctx context.Context) {
	for {
		l.mu.Lock()
		current := l.current
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-current.done:
		}
		l.obs.lost()
		for delay := 250 * time.Millisecond; ; delay = min(delay*2, 30*time.Second) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if l.connect(ctx) == nil {
				break
			}
		}
	}
}

func (l *nativeLink) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.current != nil {
		l.current.Close()
	}
}
