package main

import (
	"bytes"
	"context"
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
	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/chathub"
	"github.com/kroticw/fleetdeck/internal/clauderaw"
	"github.com/kroticw/fleetdeck/internal/codex"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/mcpbridge"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/review"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/state"
	"github.com/kroticw/fleetdeck/internal/team"
	"github.com/kroticw/fleetdeck/internal/userenv"
)

// chatBridge coordinates WebSocket event fan-out, SessionQueue auto-draining,
// Claude stream-json <-> daemon PTY view transitions, @file search, and live
// role-scoped MCP tool execution across all four engines.
type chatBridge struct {
	broker    *chathub.Broker
	queues    *chathub.QueueManager
	files     *chathub.FileIndex
	clauderaw *clauderaw.Manager
	mcp       *mcpbridge.Hub

	mu            sync.Mutex
	knownUnblocks map[string]bool
	lastActivity  map[string]string
}

func newChatBridge(ctx context.Context, o runOpts) *chatBridge {
	b := &chatBridge{
		broker:        chathub.NewBroker(),
		queues:        chathub.NewQueueManager(),
		files:         chathub.NewFileIndex(),
		knownUnblocks: make(map[string]bool),
		lastActivity:  make(map[string]string),
	}
	if o.standSocket == "" && !o.shareSessions {
		b.clauderaw = clauderaw.New(ctx, func() []string {
			cfg := config.Default()
			if o.live != nil {
				cfg = o.live()
			}
			if len(cfg.Agent.Command) > 0 {
				return cfg.Agent.Command
			}
			home, _ := os.UserHomeDir()
			bin, err := orchestrator.FindClaude(home, exec.LookPath, claudePlaces)
			if err != nil {
				return nil
			}
			return []string{bin}
		})
	}
	return b
}

func (b *chatBridge) notifySessionChanged(key executor.Key) {
	if b == nil || b.broker == nil {
		return
	}
	id := string(key)
	b.broker.Publish(chathub.SessionTopic(id), chathub.Event{
		Kind:    "refresh",
		Session: id,
	})
}

func (b *chatBridge) notifyTeamChanged(boardDir, cardID string, view team.Reply) {
	if b == nil || b.broker == nil || boardDir == "" || cardID == "" {
		return
	}
	b.broker.Publish(chathub.TeamTopic(boardDir, cardID), chathub.Event{
		Kind:   "team_updated",
		CardID: cardID,
		Team:   view,
	})
}

// mcpServersFor issues or refreshes a role-scoped MCP grant for a starting or
// resuming session on Antigravity or Junie.
func (b *chatBridge) mcpServersFor(collector *Collector, teams *team.Manager, key executor.Key, role executor.Role) []acp.MCPServer {
	if b == nil || b.mcp == nil {
		return nil
	}
	g := b.resolveGrant(collector, teams, string(key), role)
	binding, _, err := b.mcp.Issue(g)
	if err != nil {
		return nil
	}
	return []acp.MCPServer{binding.ACPServer()}
}

func (b *chatBridge) claudeMCPConfigFor(collector *Collector, teams *team.Manager, key executor.Key, role executor.Role) string {
	if b == nil || b.mcp == nil {
		return ""
	}
	g := b.resolveGrant(collector, teams, string(key), role)
	binding, _, err := b.mcp.Issue(g)
	if err != nil {
		return ""
	}
	cfgJSON, err := binding.ClaudeConfigJSON()
	if err != nil {
		return ""
	}
	return cfgJSON
}

func (b *chatBridge) resolveGrant(collector *Collector, teams *team.Manager, sessionKey string, role executor.Role) mcpbridge.Grant {
	g := mcpbridge.Grant{
		SessionKey: sessionKey,
		Role:       role,
	}
	cfg := collector.Config()
	fleets := cfg.FleetList()
	if len(fleets) > 0 {
		g.Fleet = fleets[0].Name
		g.BoardDir = fleets[0].BoardPath
	}
	if teams != nil {
		if root, cardID, job, ok := teams.Assignment(sessionKey); ok {
			g.Role = executor.Helper
			g.BoardDir = root
			g.CardID = cardID
			g.JobID = job.ID
			g.Handle = job.Handle
			g.AgentRole = job.Role
			for _, f := range fleets {
				if f.BoardPath == root {
					g.Fleet = f.Name
					break
				}
			}
			return g
		}
	}
	for _, f := range fleets {
		if f.Orchestrator == sessionKey {
			g.Role = executor.Orchestrator
			g.Fleet = f.Name
			g.BoardDir = f.BoardPath
			return g
		}
		if f.BoardPath == "" {
			continue
		}
		cards, err := board.Scan(f.BoardPath)
		if err != nil {
			continue
		}
		for _, c := range cards {
			if c.Session == sessionKey {
				g.Role = executor.Worker
				g.Fleet = f.Name
				g.BoardDir = f.BoardPath
				g.CardID = c.ID
				return g
			}
		}
	}
	return g
}

// observeSnapshot publishes session/team changes, drains eligible session queues,
// and notifies fleet orchestrators when depends_on cards become newly unblocked.
func (b *chatBridge) observeSnapshot(ctx context.Context, snap state.Snapshot, d server.Deps) {
	if b == nil {
		return
	}
	for _, s := range snap.Sessions {
		id := s.Short
		act := s.State
		if s.Lifecycle != state.LifecycleLive {
			act = s.Lifecycle
		}
		b.mu.Lock()
		prev := b.lastActivity[id]
		changed := prev != act
		b.lastActivity[id] = act
		b.mu.Unlock()

		if changed && prev != "" {
			b.broker.Publish(chathub.SessionTopic(id), chathub.Event{
				Kind:    "refresh",
				Session: id,
			})
		}
		if s.Lifecycle == state.LifecycleLive && (s.State == "idle" || s.Needs != nil && *s.Needs != "" || s.State == "blocked") {
			b.tryDrainQueue(ctx, id, s, d)
		}
	}

	// Track newly unblocked cards (`depends_on` satisfied) and notify fleet orchestrator.
	for _, fb := range snap.Boards {
		for _, c := range fb.Cards {
			if c.ParseError != "" || c.ID == "" || len(c.DependsOn) == 0 || c.Stage != "new" || c.Session != "" {
				continue
			}
			uKey := fb.Fleet.Name + ":" + c.ID
			unblocked := len(c.BlockedBy) == 0
			b.mu.Lock()
			wasKnown := b.knownUnblocks[uKey]
			if unblocked && !wasKnown {
				b.knownUnblocks[uKey] = true
			} else if !unblocked {
				delete(b.knownUnblocks, uKey)
			}
			b.mu.Unlock()

			if unblocked && !wasKnown && fb.Fleet.Orchestrator != "" && d.Fleet != nil {
				if fd, err := d.Fleet(fb.Fleet.Name); err == nil && fd.SendToSession != nil {
					notice := fmt.Sprintf("[Fleetdeck]: Card %s (%s) is now unblocked (all depends_on completed: %s) and ready for dispatch.", c.ID, c.Title, strings.Join(c.DependsOn, ", "))
					go func(send func(context.Context, string, string) error, lead, msg string) {
						sCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						_ = send(sCtx, lead, msg)
					}(fd.SendToSession, fb.Fleet.Orchestrator, notice)
				}
			}
		}
	}
}

func (b *chatBridge) tryDrainQueue(ctx context.Context, sessionID string, s state.SessionView, d server.Deps) {
	if b == nil || b.queues == nil || d.SessionChat == nil {
		return
	}
	hasPending := s.Needs != nil && *s.Needs != ""
	if d.SessionRequests != nil && !hasPending {
		if reqs, err := d.SessionRequests(ctx, sessionID); err == nil && len(reqs) > 0 {
			hasPending = true
		}
	}
	hadErr := s.State == "blocked"
	isIdle := s.Lifecycle == state.LifecycleLive && s.State == "idle" && !hasPending
	next, ok := b.queues.PopNextIfReady(sessionID, isIdle, hasPending, hadErr)
	if !ok {
		if hasPending || hadErr {
			items, paused := b.queues.Snapshot(sessionID)
			if len(items) > 0 && paused {
				b.broker.Publish(chathub.SessionTopic(sessionID), chathub.Event{
					Kind:    "queue_updated",
					Session: sessionID,
					Queue:   items,
					Paused:  true,
				})
			}
		}
		return
	}
	items, paused := b.queues.Snapshot(sessionID)
	if items == nil {
		items = []executor.QueuedItem{}
	}
	b.broker.Publish(chathub.SessionTopic(sessionID), chathub.Event{
		Kind:    "queue_updated",
		Session: sessionID,
		Queue:   items,
		Paused:  paused,
	})
	_, key, err := executor.ParseKey(sessionID)
	if err != nil {
		return
	}
	go func() {
		dCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := d.SessionChat(dCtx, "", key, next); err != nil {
			b.queues.Pause(sessionID)
		}
	}()
}

// wireChatDeps attaches unified SessionChat, SwitchSessionView, ToolOutput,
// SessionFiles, DrainSessionQueue, Conversation enhancements, and MCP bridge
// handlers onto server.Deps.
func wireChatDeps(ctx context.Context, o runOpts, dc *daemon.Client, collector *Collector, reg *executor.Registry, d *server.Deps) {
	b := o.bridge
	if b == nil {
		return
	}
	d.ChatBroker = b.broker
	d.SessionQueue = b.queues

	prevConv := d.Conversation
	d.Conversation = func(cCtx context.Context, session, cursor string) (executor.HistoryPage, error) {
		provider, key, err := executor.ParseKey(session)
		if err != nil {
			return executor.HistoryPage{}, err
		}
		if provider == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			var base []executor.Entry
			if a, _, fErr := reg.ForKey(session); fErr == nil && a.History != nil {
				base, _ = a.History(cCtx, key)
			}
			if page, ok := b.clauderaw.Page(key, base); ok {
				prepareConversation(page.Entries)
				return page, nil
			}
		}
		page, err := prevConv(cCtx, session, cursor)
		if err != nil && provider == executor.Codex {
			// Fall back to on-disk Codex rollout history for stopped sessions.
			cfg := collector.Config()
			if a, _, fErr := reg.ForKey(session); fErr == nil {
				if row, sErr := findSession(cCtx, a, session); sErr == nil && row.NativeID != "" {
					if home, hErr := codexHome(cfg.Codex, userenv.Environ()); hErr == nil {
						if localPage, lErr := codex.LocalHistory(cCtx, home, row.NativeID, cursor); lErr == nil {
							prepareConversation(localPage.Entries)
							ctrl := &executor.ChatControls{
								ViewMode:      "chat",
								CanSwitchView: true,
								CanQueue:      true,
							}
							localPage.Controls = ctrl
							return localPage, nil
						}
					}
				}
			}
		}
		if err != nil {
			return executor.HistoryPage{}, err
		}
		if page.Controls == nil {
			mode := "chat"
			if o.views != nil {
				if exp := o.views.explicit(session); exp != "" {
					mode = exp
				}
			}
			page.Controls = &executor.ChatControls{
				ViewMode:      mode,
				CanSwitchView: true,
				CanInterrupt:  true,
				CanQueue:      true,
			}
		}
		return page, nil
	}

	prevReqs := d.SessionRequests
	d.SessionRequests = func(rCtx context.Context, session string) ([]executor.PendingRequest, error) {
		if provider, key, err := executor.ParseKey(session); err == nil && provider == executor.Claude && b.clauderaw != nil {
			if reqs, ok := b.clauderaw.Requests(key); ok {
				return reqs, nil
			}
		}
		return prevReqs(rCtx, session)
	}

	prevResp := d.RespondRequest
	d.RespondRequest = func(rCtx context.Context, session string, ans executor.Answer) error {
		if provider, key, err := executor.ParseKey(session); err == nil && provider == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			err := b.clauderaw.Respond(key, ans)
			b.notifySessionChanged(key)
			return err
		}
		err := prevResp(rCtx, session, ans)
		if _, key, pErr := executor.ParseKey(session); pErr == nil {
			b.notifySessionChanged(key)
		}
		return err
	}

	prevInterrupt := d.InterruptTurn
	d.InterruptTurn = func(iCtx context.Context, session string) error {
		b.queues.Pause(session)
		if provider, key, err := executor.ParseKey(session); err == nil && provider == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			return b.clauderaw.Interrupt(iCtx, key)
		}
		return prevInterrupt(iCtx, session)
	}

	d.ToolOutput = func(tCtx context.Context, session, itemID string) (string, error) {
		a, key, err := reg.ForKey(session)
		if err != nil {
			return "", err
		}
		if a.ID == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			if out, ok := b.clauderaw.ToolOutput(key, itemID); ok {
				return out, nil
			}
			return "", executor.ErrUnsupported
		}
		if a.ToolOutput == nil {
			return "", executor.ErrUnsupported
		}
		return a.ToolOutput(tCtx, key, itemID)
	}

	d.SessionFiles = func(fCtx context.Context, session, query string) ([]string, error) {
		a, key, err := reg.ForKey(session)
		if err != nil {
			return nil, err
		}
		cwd := ""
		if a.ID == executor.Claude && b.clauderaw != nil {
			if s, ok := b.clauderaw.Session(key); ok {
				cwd = s.CWD
			}
		}
		if cwd == "" {
			if s, sErr := findSession(fCtx, a, string(key)); sErr == nil {
				cwd = s.CWD
			}
		}
		if a.ID == executor.Claude && jobStoreDir != "" {
			if rec, rErr := jobRecord(jobStoreDir, string(key)); rErr == nil && rec.WorktreePath != "" {
				cwd = rec.WorktreePath
			}
		}
		if cwd == "" {
			return nil, executor.ErrUnavailable
		}
		return b.files.Search(fCtx, cwd, query)
	}

	d.SwitchSessionView = func(vCtx context.Context, session, mode string, interrupt bool) error {
		if o.transfers != nil {
			if !o.transfers.Gate.TryRLock() {
				return executor.ErrConflict
			}
			defer o.transfers.Gate.RUnlock()
		}
		if o.transferBlocks(session) {
			return executor.ErrConflict
		}
		a, key, err := reg.ForKey(session)
		if err != nil {
			return err
		}
		switch a.ID {
		case executor.Antigravity, executor.Junie, executor.Codex:
			if a.SwitchView == nil {
				return executor.ErrUnsupported
			}
			if err := a.SwitchView(vCtx, key, mode, interrupt); err != nil {
				return err
			}
			if o.views != nil {
				o.views.pin(key, mode)
			}
			return nil
		case executor.Claude:
			if err := b.switchClaudeView(vCtx, o, collector, dc, d.ResumeSession, key, mode, interrupt); err != nil {
				return err
			}
			if o.views != nil {
				o.views.pin(key, mode)
			}
			return nil
		default:
			return executor.ErrUnsupported
		}
	}

	d.SessionChat = func(cCtx context.Context, fleetName string, key executor.Key, q executor.ChatAction) error {
		session := string(key)
		if o.transfers != nil {
			if !o.transfers.Gate.TryRLock() {
				return executor.ErrConflict
			}
			defer o.transfers.Gate.RUnlock()
		}
		if o.transferBlocks(session) {
			return executor.ErrConflict
		}
		// Route explicit @team / @handle / @lead target messages through Card Team Bus.
		if q.Target != "" && d.Fleet != nil && o.teams != nil {
			if fd, fErr := d.Fleet(fleetName); fErr == nil && fd.Team != nil && fd.BoardDir != "" {
				cardID, ownerKey := resolveTeamCardForSession(fd.BoardDir, o.teams, session)
				if cardID != "" && ownerKey != "" {
					_, tErr := fd.Team(cCtx, team.Request{
						Action: "send",
						Card:   cardID,
						Owner:  ownerKey,
						From:   "@operator",
						To:     q.Target,
						Text:   q.Text,
					})
					return tErr
				}
			}
		}

		a, _, err := reg.ForKey(session)
		if err != nil {
			return err
		}

		// Auto-resume stopped sessions when operator sends a message or attachment!
		isLive := true
		if a.ID == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			isLive = true
		} else if s, fErr := findSession(cCtx, a, session); fErr == nil && s.Lifecycle == "stopped" {
			isLive = false
		}
		if !isLive && (strings.TrimSpace(q.Text) != "" || len(q.Images) > 0) {
			if a.ID == executor.Claude && b.clauderaw != nil && (o.views == nil || o.views.explicit(session) != "terminal") {
				if rErr := b.adoptStoppedClaudeIntoChat(cCtx, o, collector, key); rErr != nil && d.ResumeSession != nil {
					if err := d.ResumeSession(session); err != nil {
						return err
					}
				}
			} else if d.ResumeSession != nil {
				if err := d.ResumeSession(session); err != nil {
					return err
				}
			}
		}

		if a.ID == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key) {
			err := b.clauderaw.Chat(cCtx, key, q)
			b.notifySessionChanged(key)
			return err
		}

		if q.Mode == "steer" {
			if a.Steer != nil && len(q.Images) == 0 {
				rec, sErr := a.Steer(cCtx, key, executor.Message{OperationID: q.ClientID, Text: q.Text})
				if sErr != nil {
					return sErr
				}
				if rec.State != executor.Accepted {
					return executor.ErrConflict
				}
				b.notifySessionChanged(key)
				return nil
			}
			if a.Chat != nil {
				err := a.Chat(cCtx, key, q)
				b.notifySessionChanged(key)
				return err
			}
			return executor.ErrUnsupported
		}

		if a.Chat != nil {
			err := a.Chat(cCtx, key, q)
			b.notifySessionChanged(key)
			return err
		}

		if q.Model != "" || q.Effort != "" || len(q.Images) > 0 {
			// Lazily transition a live Claude daemon session to clauderaw when rich chat features are invoked!
			if a.ID == executor.Claude && b.clauderaw != nil {
				if sErr := b.switchClaudeView(cCtx, o, collector, dc, d.ResumeSession, key, "chat", false); sErr == nil {
					if o.views != nil {
						o.views.pin(key, "chat")
					}
					err := b.clauderaw.Chat(cCtx, key, q)
					b.notifySessionChanged(key)
					return err
				}
			}
			return executor.ErrUnsupported
		}

		if d.Fleet != nil {
			fd, fErr := d.Fleet(fleetName)
			if fErr != nil {
				return fErr
			}
			if fd.SendToSession == nil {
				return executor.ErrUnavailable
			}
			err := fd.SendToSession(cCtx, session, q.Text)
			b.notifySessionChanged(key)
			return err
		}
		if d.SendToSession != nil {
			return d.SendToSession(cCtx, session, q.Text)
		}
		return executor.ErrUnavailable
	}

	d.DrainSessionQueue = func(qCtx context.Context, session string) {
		snap := d.Snapshot()
		for _, s := range snap.Sessions {
			if s.Short == session {
				b.tryDrainQueue(qCtx, session, s, *d)
				return
			}
		}
	}

	if o.standSocket == "" && !o.shareSessions && o.teamExe != "" {
		hub, err := mcpbridge.Listen(o.runtimeDir(), o.teamExe, func(mCtx context.Context, g mcpbridge.Grant, tool string, args json.RawMessage) (any, error) {
			return b.handleMCPTool(mCtx, o, collector, *d, reg, g, tool, args)
		})
		if err == nil {
			b.mcp = hub
			go func() {
				<-ctx.Done()
				_ = hub.Close()
			}()
		}
	}
}

func (b *chatBridge) adoptStoppedClaudeIntoChat(ctx context.Context, o runOpts, collector *Collector, key executor.Key) error {
	if b.clauderaw == nil || jobStoreDir == "" {
		return executor.ErrUnavailable
	}
	rec, err := findRecord(jobStoreDir, string(key))
	if err != nil || !rec.Resumable || rec.ResumeID() == "" {
		return executor.ErrNotResumable
	}
	cwd := rec.CWD
	if rec.WorktreePath != "" {
		if info, sErr := os.Stat(rec.WorktreePath); sErr == nil && info.IsDir() {
			cwd = rec.WorktreePath
		}
	}
	cfg := collector.Config()
	role := executor.Worker
	for _, f := range cfg.FleetList() {
		if f.Orchestrator == string(key) {
			role = executor.Orchestrator
			break
		}
	}
	ro := o.teams != nil && o.teams.IsReadOnlySession(string(key))
	if o.teams != nil && o.teams.IsHelper(string(key)) {
		role = executor.Helper
	}
	_, err = b.clauderaw.Start(ctx, clauderaw.LaunchOptions{
		Key:            key,
		SessionID:      rec.ResumeID(),
		Resume:         true,
		Role:           role,
		ReadOnly:       ro,
		CWD:            cwd,
		Name:           rec.Name,
		Model:          cfg.Workers.Model,
		Effort:         cfg.Workers.Effort,
		PermissionMode: cfg.Workers.PermissionMode,
		MCPConfig:      b.claudeMCPConfigFor(collector, o.teams, key, role),
	})
	return err
}

func (b *chatBridge) switchClaudeView(ctx context.Context, o runOpts, collector *Collector, dc *daemon.Client, resumeDaemon func(string) error, key executor.Key, mode string, interrupt bool) error {
	short := string(key)
	if mode == "terminal" {
		if b.clauderaw == nil || !b.clauderaw.Has(key) {
			return nil
		}
		if s, ok := b.clauderaw.Session(key); ok && (s.Activity == "working" || s.NeedsHuman == executor.Yes) && !interrupt {
			return executor.ErrConflict
		}
		if err := b.clauderaw.Stop(ctx, key); err != nil {
			return err
		}
		if resumeDaemon != nil {
			return resumeDaemon(short)
		}
		return nil
	}

	// Switching terminal -> chat.
	if b.clauderaw == nil {
		return nil
	}
	if b.clauderaw.Has(key) {
		return nil
	}
	if dc != nil {
		if sessions, err := dc.ListSessions(ctx); err == nil {
			for _, s := range sessions {
				if s.Short == short && !s.Dying {
					if (s.State == "working" || (s.Needs != nil && *s.Needs != "")) && !interrupt {
						return executor.ErrConflict
					}
					stopper := claudeStopper(o, collector.Config().Agent)
					if stopper == nil {
						return executor.ErrUnavailable
					}
					if err := stopper(ctx, short); err != nil {
						return err
					}
					break
				}
			}
		}
	}
	return b.adoptStoppedClaudeIntoChat(ctx, o, collector, key)
}

func resolveTeamCardForSession(boardDir string, teams *team.Manager, session string) (cardID, ownerKey string) {
	if root, cid, job, ok := teams.Assignment(session); ok && root == boardDir {
		return cid, job.Owner
	}
	cards, err := board.Scan(boardDir)
	if err != nil {
		return "", ""
	}
	for _, c := range cards {
		if c.Session == session {
			return c.ID, c.Session
		}
	}
	return "", ""
}

func (b *chatBridge) handleMCPTool(ctx context.Context, o runOpts, collector *Collector, d server.Deps, reg *executor.Registry, g mcpbridge.Grant, tool string, args json.RawMessage) (any, error) {
	cfg := collector.Config()
	f, err := fleet.Select(cfg.FleetList(), g.Fleet)
	if err != nil {
		return nil, err
	}
	fd, err := d.Fleet(f.Name)
	if err != nil {
		return nil, err
	}
	decode := func(v any) error {
		dec := json.NewDecoder(bytes.NewReader(args))
		return dec.Decode(v)
	}

	switch g.Role {
	case executor.Orchestrator:
		if g.SessionKey == "" || g.SessionKey != f.Orchestrator {
			return nil, executor.ErrConflict
		}
		switch tool {
		case "fleet_status":
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			type row struct {
				ID        string   `json:"id"`
				Title     string   `json:"title"`
				Stage     string   `json:"stage"`
				Zone      string   `json:"zone"`
				Executor  string   `json:"executor"`
				Session   string   `json:"session,omitempty"`
				DependsOn []string `json:"dependsOn,omitempty"`
				BlockedBy []string `json:"blockedBy,omitempty"`
			}
			out := make([]row, 0, len(cards))
			for _, c := range cards {
				if c.ParseError != "" {
					continue
				}
				out = append(out, row{
					ID: c.ID, Title: c.Title, Stage: c.Stage, Zone: c.Zone,
					Executor: c.Executor, Session: c.Session,
					DependsOn: c.DependsOn, BlockedBy: c.BlockedBy,
				})
			}
			return out, nil
		case "fleet_read_card":
			var in struct {
				ID string `json:"id"`
			}
			if err := decode(&in); err != nil || in.ID == "" {
				return nil, orchestrator.ErrBadRequest
			}
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			for _, c := range cards {
				if c.ID == in.ID {
					var teamSnap any
					if o.teams != nil {
						teamSnap = o.teams.View(fd.BoardDir, c.ID)
					}
					return map[string]any{"card": c, "team": teamSnap}, nil
				}
			}
			return nil, orchestrator.ErrNoCard
		case "fleet_create_card":
			var in struct {
				Title       string   `json:"title"`
				Zone        string   `json:"zone"`
				Repo        string   `json:"repo"`
				Description string   `json:"description"`
				Executor    string   `json:"executor"`
				DependsOn   []string `json:"depends_on"`
			}
			if err := decode(&in); err != nil || fd.CreateCard == nil {
				return nil, orchestrator.ErrBadRequest
			}
			path, cErr := fd.CreateCard(board.NewCard{
				Title: in.Title, Zone: in.Zone, Repo: in.Repo,
				Description: in.Description, Executor: in.Executor, DependsOn: in.DependsOn,
			})
			if cErr != nil && !errors.Is(cErr, server.ErrCardWrittenNotCommitted) {
				return nil, cErr
			}
			if d.Changed != nil {
				d.Changed()
			}
			return map[string]string{"file": filepath.Base(path)}, nil
		case "fleet_set_dependencies":
			var in struct {
				ID        string   `json:"id"`
				DependsOn []string `json:"depends_on"`
			}
			if err := decode(&in); err != nil || in.ID == "" {
				return nil, orchestrator.ErrBadRequest
			}
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			for _, c := range cards {
				if c.ID == in.ID {
					if err := board.SetDependencies(fd.BoardDir, c.Path, in.DependsOn, nil); err != nil {
						return nil, err
					}
					if d.Changed != nil {
						d.Changed()
					}
					return map[string]any{"id": c.ID, "dependsOn": in.DependsOn}, nil
				}
			}
			return nil, orchestrator.ErrNoCard
		case "fleet_dispatch":
			var in struct {
				ID  string   `json:"id"`
				IDs []string `json:"ids"`
			}
			if err := decode(&in); err != nil || fd.StartWork == nil {
				return nil, orchestrator.ErrBadRequest
			}
			targets := slices.Clone(in.IDs)
			if in.ID != "" && !slices.Contains(targets, in.ID) {
				targets = append([]string{in.ID}, targets...)
			}
			if len(targets) == 0 {
				return nil, orchestrator.ErrBadRequest
			}
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			byID := map[string]board.Card{}
			for _, c := range cards {
				if c.ParseError == "" && c.ID != "" {
					byID[c.ID] = c
				}
			}
			type outcome struct {
				ID     string              `json:"id"`
				Result orchestrator.Result `json:"result,omitempty"`
				Error  string              `json:"error,omitempty"`
			}
			results := make([]outcome, len(targets))
			var wg sync.WaitGroup
			for i, tid := range targets {
				wg.Add(1)
				go func(idx int, cardID string) {
					defer wg.Done()
					c, ok := byID[cardID]
					if !ok {
						results[idx] = outcome{ID: cardID, Error: orchestrator.ErrNoCard.Error()}
						return
					}
					res, dErr := fd.StartWork(ctx, orchestrator.Work{Card: c.Path})
					if dErr != nil {
						results[idx] = outcome{ID: cardID, Error: dErr.Error()}
						return
					}
					results[idx] = outcome{ID: cardID, Result: res}
				}(i, tid)
			}
			wg.Wait()
			if d.Changed != nil {
				d.Changed()
			}
			return results, nil
		case "fleet_message_worker":
			var in struct {
				CardID string `json:"card_id"`
				Text   string `json:"text"`
			}
			if err := decode(&in); err != nil || in.CardID == "" || strings.TrimSpace(in.Text) == "" {
				return nil, orchestrator.ErrBadRequest
			}
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			for _, c := range cards {
				if c.ID == in.CardID && c.Session != "" {
					if fd.SendToSession == nil {
						return nil, executor.ErrUnavailable
					}
					if err := fd.SendToSession(ctx, c.Session, in.Text); err != nil {
						return nil, err
					}
					return map[string]string{"deliveredTo": c.Session}, nil
				}
			}
			return nil, orchestrator.ErrNoCard
		case "fleet_request_review":
			var in struct {
				CardID   string `json:"card_id"`
				Provider string `json:"provider"`
				Focus    string `json:"focus"`
			}
			if err := decode(&in); err != nil || in.CardID == "" || in.Provider == "" || fd.Team == nil {
				return nil, orchestrator.ErrBadRequest
			}
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			for _, c := range cards {
				if c.ID == in.CardID && c.Session != "" {
					focus := strings.TrimSpace(in.Focus)
					if focus == "" {
						focus = "Perform a thorough code review of the current diff and submit structured findings via review_submit_findings."
					}
					return fd.Team(ctx, team.Request{
						Action:   "spawn",
						Card:     c.ID,
						Owner:    c.Session,
						Provider: in.Provider,
						Role:     "reviewer",
						Text:     focus,
					})
				}
			}
			return nil, orchestrator.ErrNoCard
		}

	case executor.Worker:
		if fd.Team == nil || g.CardID == "" {
			return nil, executor.ErrUnavailable
		}
		switch tool {
		case "team_spawn", "team_delegate":
			var in struct {
				Provider string `json:"provider"`
				Role     string `json:"role"`
				Handle   string `json:"handle"`
				Task     string `json:"task"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action:   "spawn",
				Card:     g.CardID,
				Owner:    g.SessionKey,
				Provider: in.Provider,
				Role:     in.Role,
				Handle:   in.Handle,
				Text:     in.Task,
			})
		case "team_send":
			var in struct {
				To   string `json:"to"`
				Text string `json:"text"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action: "send",
				Card:   g.CardID,
				Owner:  g.SessionKey,
				From:   "@lead",
				To:     in.To,
				Text:   in.Text,
			})
		case "team_status", "team_result":
			var in struct {
				ID string `json:"id"`
			}
			_ = decode(&in)
			if in.ID != "" {
				return fd.Team(ctx, team.Request{
					Action: "wait",
					Card:   g.CardID,
					Owner:  g.SessionKey,
					ID:     in.ID,
				})
			}
			return fd.Team(ctx, team.Request{
				Action: "show",
				Card:   g.CardID,
				Owner:  g.SessionKey,
			})
		case "team_diff":
			var in struct {
				ID   string `json:"id"`
				Path string `json:"path"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action: "diff",
				Card:   g.CardID,
				Owner:  g.SessionKey,
				ID:     in.ID,
				Path:   in.Path,
			})
		case "team_integrate":
			var in struct {
				ID       string `json:"id"`
				Strategy string `json:"strategy"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action:   "integrate",
				Card:     g.CardID,
				Owner:    g.SessionKey,
				ID:       in.ID,
				Strategy: in.Strategy,
			})
		case "team_stop":
			var in struct {
				ID string `json:"id"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action: "stop",
				Card:   g.CardID,
				Owner:  g.SessionKey,
				ID:     in.ID,
			})
		case "team_request_review":
			var in struct {
				Provider string `json:"provider"`
				Focus    string `json:"focus"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			focus := strings.TrimSpace(in.Focus)
			if focus == "" {
				focus = "Review the lead worker's current diff via review_read_diff and submit structured findings via review_submit_findings."
			}
			return fd.Team(ctx, team.Request{
				Action:   "spawn",
				Card:     g.CardID,
				Owner:    g.SessionKey,
				Provider: in.Provider,
				Role:     "reviewer",
				Text:     focus,
			})
		}

	case executor.Helper:
		if fd.Team == nil || g.CardID == "" || g.JobID == "" {
			return nil, executor.ErrUnavailable
		}
		switch tool {
		case "peer_context", "team_context":
			return fd.Team(ctx, team.Request{
				Action: "context",
				Card:   g.CardID,
				ID:     g.JobID,
			})
		case "peer_ask":
			var in struct {
				To       string `json:"to"`
				Question string `json:"question"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action: "ask",
				Card:   g.CardID,
				ID:     g.JobID,
				To:     in.To,
				Text:   in.Question,
			})
		case "peer_report":
			var in struct {
				Status  string `json:"status"`
				Summary string `json:"summary"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			return fd.Team(ctx, team.Request{
				Action: "report",
				Card:   g.CardID,
				ID:     g.JobID,
				Status: in.Status,
				Text:   in.Summary,
			})
		case "review_read_diff":
			if g.AgentRole != "reviewer" || fd.ReviewWorkdir == nil {
				return nil, executor.ErrUnsupported
			}
			var in struct {
				Path string `json:"path"`
			}
			_ = decode(&in)
			cards, sErr := board.Scan(fd.BoardDir)
			if sErr != nil {
				return nil, sErr
			}
			for _, c := range cards {
				if c.ID == g.CardID {
					dir, wErr := fd.ReviewWorkdir(ctx, c)
					if wErr != nil {
						return nil, wErr
					}
					return team.InspectWorktreeDiff(ctx, dir, "", in.Path)
				}
			}
			return nil, orchestrator.ErrNoCard
		case "review_submit_findings":
			if g.AgentRole != "reviewer" {
				return nil, executor.ErrUnsupported
			}
			var in struct {
				Verdict  string `json:"verdict"`
				Summary  string `json:"summary"`
				Comments []struct {
					File    string `json:"file"`
					Line    int    `json:"line"`
					EndLine int    `json:"end_line"`
					Body    string `json:"body"`
				} `json:"comments"`
			}
			if err := decode(&in); err != nil {
				return nil, err
			}
			provider, _, _ := executor.ParseKey(g.SessionKey)
			author := string(provider)
			if author == "" {
				author = "reviewer"
			}
			handle := "@" + g.Handle
			if g.Handle == "" {
				handle = "@reviewer"
			}
			revDir := review.Dir(fd.BoardDir, g.CardID)
			cur, lErr := review.Load(revDir)
			if lErr != nil {
				return nil, lErr
			}
			var findings []review.AgentFinding
			for _, cm := range in.Comments {
				if cm.File == "" || cm.Line <= 0 || strings.TrimSpace(cm.Body) == "" {
					continue
				}
				endLine := cm.EndLine
				if endLine < cm.Line {
					endLine = cm.Line
				}
				findings = append(findings, review.AgentFinding{
					Anchor: review.Anchor{
						Path:  cm.File,
						Side:  review.SideNew,
						Start: cm.Line,
						End:   endLine,
					},
					Body: cm.Body,
				})
			}
			now := time.Now().UTC().Format(time.RFC3339)
			var roundN int
			var ids []string
			_, uErr := review.Update(revDir, g.CardID, cur.Rev, func(c *review.Comments) error {
				roundN, ids = c.SubmitAgentReview(author, handle, in.Verdict, in.Summary, "", now, findings, nil)
				return nil
			})
			if uErr != nil {
				return nil, uErr
			}
			// Also report summary onto the Card Team Bus so Lead and Operator see it immediately.
			_, _ = fd.Team(ctx, team.Request{
				Action: "report",
				Card:   g.CardID,
				ID:     g.JobID,
				Status: "completed",
				Text:   fmt.Sprintf("Review round #%d (%s): %s (%d comments)", roundN, in.Verdict, in.Summary, len(ids)),
			})
			if d.Changed != nil {
				d.Changed()
			}
			return map[string]any{"round": roundN, "commentIds": ids, "verdict": in.Verdict}, nil
		}
	}
	return nil, executor.ErrUnsupported
}

// suppress unused import if codexruntime is only used in sibling files
var _ = codexruntime.ProtocolVersion
