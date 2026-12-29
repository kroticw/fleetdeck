package main

import (
	"bytes"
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
	shared    bool
	broker    *chathub.Broker
	queues    *chathub.QueueManager
	files     *chathub.FileIndex
	clauderaw *clauderaw.Manager
	mcp       *mcpbridge.Hub

	mu            sync.Mutex
	knownUnblocks map[string]bool
	lastActivity  map[string]string
	localNotices  map[string][]localNotice
}

func newChatBridge(ctx context.Context, o runOpts, current func() config.Config) *chatBridge {
	b := &chatBridge{
		shared:        o.shareSessions,
		broker:        chathub.NewBroker(),
		queues:        chathub.NewQueueManager(),
		files:         chathub.NewFileIndex(),
		knownUnblocks: make(map[string]bool),
		lastActivity:  make(map[string]string),
		localNotices:  make(map[string][]localNotice),
	}
	if o.standSocket == "" && !o.shareSessions {
		b.clauderaw = clauderaw.New(ctx, chatCommand(current))
	}
	return b
}

// Resolve from the collector on each launch. runOpts is passed by value
// before other panel services populate its live configuration callback.
func chatCommand(current func() config.Config) func() []string {
	return func() []string {
		if command := current().Agent.Command; len(command) > 0 {
			return slices.Clone(command)
		}
		home, _ := os.UserHomeDir()
		bin, err := orchestrator.FindClaude(home, exec.LookPath, claudePlaces)
		if err != nil {
			return nil
		}
		return []string{bin}
	}
}

func (b *chatBridge) notifySessionChanged(key executor.Key) {
	if b == nil || b.broker == nil {
		return
	}
	id := string(key)
	if b.broker.Signal(chathub.SessionTopic(id)) {
		return
	}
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

	if b.shared {
		return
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

	d.WatchChat = func(ctx context.Context, key executor.Key, changed func()) {
		a, _, err := reg.ForKey(string(key))
		if err != nil || a.ID != executor.Codex {
			return
		}
		for ctx.Err() == nil {
			client, err := codexruntime.Connect(ctx, o.runtimeDir(), key)
			if err == nil {
				if !client.ChatWatch {
					return
				}
				_ = client.WatchChat(ctx, changed)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
	d.ChatLive = func(ctx context.Context, key executor.Key) (executor.HistoryPage, error) {
		var page executor.HistoryPage
		a, _, err := reg.ForKey(string(key))
		if err != nil {
			return page, err
		}
		if a.ID != executor.Codex {
			if a.ID == executor.Claude && b.clauderaw != nil {
				if live, ok := b.clauderaw.Page(key, nil); ok {
					prepareConversation(live.Entries)
					b.enrichPage(string(key), o, collector, d.Snapshot(), &live)
					return live, nil
				}
			}
			return d.Conversation(ctx, string(key), "")
		}
		client, err := codexruntime.Connect(ctx, o.runtimeDir(), key)
		if err != nil {
			return page, err
		}
		if client.ChatVersion == 0 {
			var status codexruntime.Status
			if err = client.Call(ctx, "status", nil, &status); err != nil || !status.Native {
				return page, executor.ErrUnavailable
			}
			if status.ThreadID != client.Record.ThreadID {
				return page, codexruntime.ErrIdentity
			}
			if status.Activity == "working" {
				if latest, readErr := legacyThread(ctx, collector.Config(), client.Record, "", 1); readErr == nil {
					page.Entries = latest.Entries
				}
			}
			page.Controls = &executor.ChatControls{HistoryWarning: "legacy", Working: status.Activity == "working", CanSwitchView: true, CanInterrupt: true}
		} else if err = client.Call(ctx, "chat.live", nil, &page); err != nil {
			return page, err
		}
		if page.Controls != nil && !page.Controls.Working {
			page.Entries = nil
		}
		prepareConversation(page.Entries)
		b.enrichPage(string(key), o, collector, d.Snapshot(), &page)
		return page, nil
	}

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
				if cursor == "" {
					b.enrichPage(session, o, collector, d.Snapshot(), &page)
				}
				b.mergeNotices(session, &page)
				return page, nil
			}
		}
		var page executor.HistoryPage
		offset, local := strings.CutPrefix(cursor, "local:")
		if provider == executor.Codex && local {
			if offset == "" {
				return page, executor.ErrConflict
			}
			page, err = localCodexPage(cCtx, o, collector.Config(), reg, session, offset)
		} else {
			page, err = prevConv(cCtx, session, cursor)
			if provider == executor.Codex && errors.Is(err, codexruntime.ErrLegacyChat) {
				if client, cErr := codexruntime.Connect(cCtx, o.runtimeDir(), key); cErr == nil && client.ChatVersion == 0 {
					if history, hErr := legacyThread(cCtx, collector.Config(), client.Record, cursor, 10); hErr == nil {
						page, err = history, nil
						page.Controls = &executor.ChatControls{HistoryWarning: "legacy", CanSwitchView: true, CanInterrupt: true}
					}
				}
			}
		}
		if err != nil && provider == executor.Codex && cursor == "" {
			cause := err
			page, err = localCodexPage(cCtx, o, collector.Config(), reg, session, "")
			if errors.Is(cause, codexruntime.ErrLegacyChat) {
				page.Controls = &executor.ChatControls{HistoryWarning: "legacy"}
				err = nil
			} else if errors.Is(cause, codexruntime.ErrFrameTooLarge) {
				live, liveErr := d.ChatLive(cCtx, key)
				if liveErr == nil && live.Controls != nil {
					page.Controls = live.Controls
					page.Controls.HistoryWarning = "local"
					err = nil
				}
			}
			if err != nil {
				return executor.HistoryPage{}, cause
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
		if cursor == "" {
			b.enrichPage(session, o, collector, d.Snapshot(), &page)
		}
		b.mergeNotices(session, &page)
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

		// Handle instant zero-token console slash commands (/mcp, /status, /clear, /compact, /model <id>, /effort <lvl>, /permissions <mode>).
		if handled, hErr := b.tryHandleSlashCommand(cCtx, session, key, a, collector, d, &q); handled {
			return hErr
		}

		// Only the send request wakes a session. The owning panel finishes
		// the resume before the executor sees the original message once.
		hasMessage := strings.TrimSpace(q.Text) != "" || len(q.Images) > 0
		rawLive := a.ID == executor.Claude && b.clauderaw != nil && b.clauderaw.Has(key)
		if hasMessage && !rawLive {
			row, lookupErr := findSession(cCtx, a, session)
			if lookupErr != nil && d.Snapshot != nil {
				for _, s := range d.Snapshot().Sessions {
					if s.Short == session {
						row.Lifecycle = s.Lifecycle
						break
					}
				}
			}
			switch row.Lifecycle {
			case "dead":
				return executor.ErrNotResumable
			case "stopped":
				if q.Mode == "steer" {
					return executor.ErrConflict
				}
				if a.ID == executor.Claude && b.clauderaw != nil && (o.views == nil || o.views.explicit(session) != "terminal") {
					if err := b.adoptStoppedClaudeIntoChat(cCtx, o, collector, key); err != nil {
						return err
					}
				} else {
					if d.ResumeSession == nil {
						return executor.ErrNotResumable
					}
					if err := d.ResumeSession(session); err != nil {
						return err
					}
				}
				if (a.ID == executor.Junie || a.ID == executor.Antigravity) && a.SwitchView != nil {
					if err := a.SwitchView(cCtx, key, "chat", false); err != nil {
						return err
					}
				}
				if o.views != nil {
					o.views.pin(key, "chat")
				}
				if err := cCtx.Err(); err != nil {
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

		if q.Model != "" || q.Effort != "" || q.Permission != "" || len(q.Images) > 0 {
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
			return b.handleMCPTool(mCtx, o, collector, *d, g, tool, args)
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

func (b *chatBridge) handleMCPTool(ctx context.Context, o runOpts, collector *Collector, d server.Deps, g mcpbridge.Grant, tool string, args json.RawMessage) (any, error) {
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

type localNotice struct {
	after string
	entry executor.Entry
}

func (b *chatBridge) appendNotice(session, text string, page executor.HistoryPage) {
	if b == nil || strings.TrimSpace(text) == "" {
		return
	}
	now := time.Now()
	entry := executor.Entry{
		ID:   "sys:" + rand.Text(),
		Role: "system",
		Text: text,
		At:   &now,
	}
	// A provider snapshot excludes local commands. Anchor to a provider
	// row instead of the previous notice, which can age out of the cache.
	n := localNotice{entry: entry}
	for _, row := range slices.Backward(page.Entries) {
		if row.ID != "" && !strings.HasPrefix(row.ID, "sys:") {
			n.after = row.ID
			break
		}
	}
	b.mu.Lock()
	list := append(b.localNotices[session], n)
	if len(list) > 20 {
		list = slices.Clone(list[len(list)-20:])
	}
	b.localNotices[session] = list
	b.mu.Unlock()

	if b.broker != nil {
		b.broker.Publish(chathub.SessionTopic(session), chathub.Event{
			Kind:    "entry_upsert",
			Session: session,
			Entry:   &entry,
		})
	}
	b.notifySessionChanged(executor.Key(session))
}

func (b *chatBridge) clearNotices(session string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	delete(b.localNotices, session)
	b.mu.Unlock()
	if b.broker != nil {
		b.broker.Publish(chathub.SessionTopic(session), chathub.Event{Kind: "refresh", Session: session})
	}
}

// Merge on history reads only. Live subscribers already received the upsert.
// A notice preceding all provider activity belongs on the oldest page.
func (b *chatBridge) mergeNotices(session string, page *executor.HistoryPage) {
	b.mu.Lock()
	notices := slices.Clone(b.localNotices[session])
	b.mu.Unlock()
	if len(notices) == 0 {
		return
	}
	byAnchor := make(map[string][]executor.Entry)
	for _, n := range notices {
		byAnchor[n.after] = append(byAnchor[n.after], n.entry)
	}
	rows := make([]executor.Entry, 0, len(page.Entries)+len(notices))
	if page.Next == "" {
		rows = append(rows, byAnchor[""]...)
	}
	for _, row := range page.Entries {
		rows = append(rows, row)
		if row.ID != "" {
			rows = append(rows, byAnchor[row.ID]...)
		}
	}
	page.Entries = rows
}

func (b *chatBridge) enrichPage(session string, o runOpts, collector *Collector, snap state.Snapshot, page *executor.HistoryPage) {
	if page == nil {
		return
	}
	if page.Controls == nil {
		page.Controls = &executor.ChatControls{
			ViewMode:      "chat",
			CanSwitchView: true,
			CanQueue:      true,
		}
	}
	ctrl := page.Controls
	provider, _, _ := executor.ParseKey(session)
	cfg := collector.Config()

	if ctrl.Session == nil {
		ctrl.Session = &executor.SessionMeta{}
	}
	meta := ctrl.Session

	for _, sv := range snap.Sessions {
		if sv.Short != session {
			continue
		}
		if meta.CWD == "" {
			meta.CWD = sv.CWD
		}
		if meta.NativeID == "" && sv.SessionID != "" {
			meta.NativeID = sv.SessionID
		}
		if ctrl.Model == "" && sv.Model != "" {
			ctrl.Model = sv.Model
		}
		if meta.ContextWindow == 0 && sv.Context != nil && sv.Context.Window > 0 {
			meta.ContextTokens = int64(sv.Context.Tokens)
			meta.ContextWindow = int64(sv.Context.Window)
			meta.ContextPercent = int((meta.ContextTokens*100 + meta.ContextWindow/2) / meta.ContextWindow)
		}
		if meta.CostUSD == nil && sv.CostUSD != nil {
			cost := *sv.CostUSD
			meta.CostUSD = &cost
		}
		break
	}

	if provider == executor.Claude && jobStoreDir != "" {
		if rec, rErr := jobRecord(jobStoreDir, session); rErr == nil {
			if rec.WorktreePath != "" {
				meta.CWD = rec.WorktreePath
			} else if meta.CWD == "" {
				meta.CWD = rec.CWD
			}
			if meta.NativeID == "" {
				meta.NativeID = rec.ResumeID()
			}
		}
	}

	if meta.GitBranch == "" && meta.CWD != "" {
		meta.GitBranch = executor.ReadGitBranch(meta.CWD)
	}

	readOnly := o.teams != nil && o.teams.IsReadOnlySession(session)
	if readOnly && meta.Sandbox == "" {
		meta.Sandbox = "read-only"
	}

	switch provider {
	case executor.Claude:
		if meta.PermissionMode == "" {
			meta.PermissionMode = cmp.Or(cfg.Workers.PermissionMode, "default")
		}
		if !readOnly && len(meta.AvailablePermissions) == 0 {
			meta.AvailablePermissions = []string{"default", "acceptEdits", "plan", "bypassPermissions"}
		}
		if len(meta.MCPServers) == 0 {
			meta.MCPServers = readConfiguredClaudeMCPNames()
		}
	case executor.Codex:
		if meta.Sandbox == "" {
			meta.Sandbox = cmp.Or(cfg.Codex.Sandbox, "workspace-write")
		}
		if meta.PermissionMode == "" {
			meta.PermissionMode = cmp.Or(cfg.Codex.ApprovalPolicy, "on-request")
		}
		if !readOnly && len(meta.AvailablePermissions) == 0 {
			meta.AvailablePermissions = []string{"never", "on-request", "untrusted"}
		}
	case executor.Junie:
		if meta.PermissionMode == "" && o.teams != nil && o.teams.IsHelper(session) {
			meta.PermissionMode = cfg.JunieHelperTrust()
		}
	}

	// Ensure Fleetdeck's own role-scoped MCP bridge / dynamic toolset appears in MCP inventory.
	// Only the role determines the tool count. Never scan card files for
	// display metadata on each live frame. Actual grants still use resolveGrant.
	grant := mcpbridge.Grant{Role: executor.Worker}
	for _, f := range cfg.FleetList() {
		if f.Orchestrator == session {
			grant.Role = executor.Orchestrator
			break
		}
	}
	if o.teams != nil {
		if _, _, job, ok := o.teams.Assignment(session); ok {
			grant.Role, grant.AgentRole = executor.Helper, job.Role
		}
	}
	roleTools := mcpbridge.ToolsForGrant(grant)
	if len(roleTools) > 0 && !slices.ContainsFunc(meta.MCPServers, func(s executor.MCPServerInfo) bool { return s.Name == "fleetdeck" }) {
		if b.mcp != nil || provider == executor.Codex {
			meta.MCPServers = append([]executor.MCPServerInfo{{
				Name:   "fleetdeck",
				Status: "stdio",
				Tools:  len(roleTools),
			}}, meta.MCPServers...)
		}
	}

	hasPerm := len(meta.AvailablePermissions) > 0
	canCompact := provider == executor.Codex || provider == executor.Claude
	builtins := executor.BuiltinChatCommands(len(ctrl.Models) > 0 || provider == executor.Claude, len(ctrl.Efforts) > 0, hasPerm, canCompact)
	ctrl.Commands = executor.MergeCommands(builtins, ctrl.Commands)
}

func readConfiguredClaudeMCPNames() []executor.MCPServerInfo {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Disabled bool `json:"disabled"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.MCPServers) == 0 {
		return nil
	}
	names := make([]string, 0, len(doc.MCPServers))
	for name := range doc.MCPServers {
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	out := make([]executor.MCPServerInfo, 0, len(names))
	for _, name := range names {
		st := "configured"
		if doc.MCPServers[name].Disabled {
			st = "disabled"
		}
		out = append(out, executor.MCPServerInfo{Name: name, Status: st})
	}
	return out
}

func (b *chatBridge) tryHandleSlashCommand(ctx context.Context, session string, key executor.Key, a executor.Adapter, collector *Collector, d *server.Deps, q *executor.ChatAction) (bool, error) {
	if q.Interrupt || len(q.Images) > 0 || q.Model != "" || q.Effort != "" || q.Permission != "" {
		return false, nil
	}
	trimmed := strings.TrimSpace(q.Text)
	if !strings.HasPrefix(trimmed, "/") {
		return false, nil
	}
	fields := strings.Fields(trimmed)
	cmd := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	arg := ""
	if len(fields) > 1 {
		arg = strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	}
	ru := collector.Config().UI.Language == "ru"

	switch cmd {
	case "clear":
		b.clearNotices(session)
		return true, nil

	case "mcp":
		if a.ID == executor.Codex && a.Chat != nil {
			_ = a.Chat(ctx, key, executor.ChatAction{Text: "/mcp"})
		}
		var page executor.HistoryPage
		if d.Conversation != nil {
			page, _ = d.Conversation(ctx, session, "")
		}
		b.appendNotice(session, formatMCPNotice(session, page.Controls, ru), page)
		return true, nil

	case "status":
		var page executor.HistoryPage
		if d.Conversation != nil {
			page, _ = d.Conversation(ctx, session, "")
		}
		var snap state.Snapshot
		if d.Snapshot != nil {
			snap = d.Snapshot()
		}
		b.appendNotice(session, formatStatusNotice(session, page.Controls, snap, ru), page)
		return true, nil

	case "model":
		if arg == "" {
			return false, nil
		}
		q.Model = arg
		q.Text = ""
		return false, nil

	case "effort":
		if arg == "" {
			return false, nil
		}
		q.Effort = arg
		q.Text = ""
		return false, nil

	case "permissions":
		if arg == "" {
			return false, nil
		}
		q.Permission = arg
		q.Text = ""
		return false, nil

	case "compact":
		if a.ID == executor.Codex && a.Chat != nil {
			if err := a.Chat(ctx, key, executor.ChatAction{Text: "/compact"}); err != nil {
				return true, err
			}
			msg := "Context compaction started for this Codex thread."
			if ru {
				msg = "Запущено нативное сжатие контекста сессии Codex (`/compact`)."
			}
			var page executor.HistoryPage
			if d.Conversation != nil {
				page, _ = d.Conversation(ctx, session, "")
			}
			b.appendNotice(session, msg, page)
			return true, nil
		}
	}
	return false, nil
}

func formatMCPNotice(session string, ctrl *executor.ChatControls, ru bool) string {
	var servers []executor.MCPServerInfo
	if ctrl != nil && ctrl.Session != nil {
		servers = ctrl.Session.MCPServers
	}
	if len(servers) == 0 {
		if ru {
			return "**MCP** — в этой сессии нет активных или настроенных MCP-серверов."
		}
		return "**MCP** — no active or configured MCP servers reported for this session."
	}
	var sb strings.Builder
	if ru {
		fmt.Fprintf(&sb, "**MCP-серверы сессии `%s` (%d)**\n\n", session, len(servers))
		sb.WriteString("| Сервер | Статус | Инструменты |\n| :--- | :--- | :--- |\n")
	} else {
		fmt.Fprintf(&sb, "**Session MCP Servers `%s` (%d)**\n\n", session, len(servers))
		sb.WriteString("| Server | Status | Tools |\n| :--- | :--- | :--- |\n")
	}
	for _, s := range servers {
		statusLabel := s.Status
		switch s.Status {
		case "connected":
			if ru {
				statusLabel = "Подключён"
			} else {
				statusLabel = "Connected"
			}
		case "stdio":
			if ru {
				statusLabel = "Подключён (stdio)"
			} else {
				statusLabel = "Connected (stdio)"
			}
		case "oauth":
			statusLabel = "OAuth"
		case "bearer":
			statusLabel = "Bearer token"
		case "not_logged_in":
			if ru {
				statusLabel = "Не авторизован"
			} else {
				statusLabel = "Not logged in"
			}
		case "disabled":
			if ru {
				statusLabel = "Отключён"
			} else {
				statusLabel = "Disabled"
			}
		case "failed":
			if ru {
				statusLabel = "Ошибка"
			} else {
				statusLabel = "Failed"
			}
		case "configured":
			if ru {
				statusLabel = "Настроен"
			} else {
				statusLabel = "Configured"
			}
		}
		toolsStr := "—"
		if s.Tools > 0 {
			toolsStr = fmt.Sprintf("%d", s.Tools)
		}
		fmt.Fprintf(&sb, "| `%s` | %s | %s |\n", s.Name, statusLabel, toolsStr)
	}
	return strings.TrimSpace(sb.String())
}

func formatStatusNotice(session string, ctrl *executor.ChatControls, snap state.Snapshot, ru bool) string {
	provider, _, _ := executor.ParseKey(session)
	model := string(provider)
	effort := ""
	var meta executor.SessionMeta
	if ctrl != nil {
		if ctrl.Model != "" {
			model = ctrl.Model
		}
		effort = ctrl.Effort
		if ctrl.Session != nil {
			meta = *ctrl.Session
		}
	}
	cardInfo := "—"
	stateStr := "live"
	for _, sv := range snap.Sessions {
		if sv.Short == session {
			if sv.Lifecycle != "" {
				stateStr = sv.Lifecycle
			}
			if sv.State != "" && sv.Lifecycle == state.LifecycleLive {
				stateStr = sv.State
			}
			if sv.CardID != "" {
				cardInfo = sv.CardID
			}
			break
		}
	}
	ctxStr := "—"
	if meta.ContextWindow > 0 {
		ctxStr = fmt.Sprintf("%s / %s (%d%%)", formatCompactTokens(meta.ContextTokens), formatCompactTokens(meta.ContextWindow), meta.ContextPercent)
	}
	costStr := "—"
	if meta.CostUSD != nil {
		costStr = fmt.Sprintf("$%.2f", *meta.CostUSD)
	}
	branchStr := cmp.Or(meta.GitBranch, "—")
	cwdStr := cmp.Or(meta.CWD, "—")
	permStr := cmp.Or(meta.PermissionMode, "—")
	if meta.Sandbox != "" {
		if permStr == "—" {
			permStr = meta.Sandbox
		} else {
			permStr += " · " + meta.Sandbox
		}
	}
	modelStr := model
	if effort != "" {
		modelStr += " (" + effort + ")"
	}

	var sb strings.Builder
	if ru {
		fmt.Fprintf(&sb, "**Статус сессии `%s`**\n\n", session)
		fmt.Fprintf(&sb, "- **Движок / модель:** `%s` · `%s`\n", provider, modelStr)
		fmt.Fprintf(&sb, "- **Состояние:** `%s` · **Карточка:** %s\n", stateStr, cardInfo)
		fmt.Fprintf(&sb, "- **Контекст:** %s · **Стоимость:** %s\n", ctxStr, costStr)
		fmt.Fprintf(&sb, "- **Папка / ветка:** `%s` (`%s`)\n", cwdStr, branchStr)
		fmt.Fprintf(&sb, "- **Права / песочница:** `%s` · **MCP:** %d\n", permStr, len(meta.MCPServers))
		if meta.NativeID != "" {
			fmt.Fprintf(&sb, "- **Native ID:** `%s`\n", meta.NativeID)
		}
	} else {
		fmt.Fprintf(&sb, "**Session Status `%s`**\n\n", session)
		fmt.Fprintf(&sb, "- **Engine / model:** `%s` · `%s`\n", provider, modelStr)
		fmt.Fprintf(&sb, "- **State:** `%s` · **Card:** %s\n", stateStr, cardInfo)
		fmt.Fprintf(&sb, "- **Context:** %s · **Cost:** %s\n", ctxStr, costStr)
		fmt.Fprintf(&sb, "- **Folder / branch:** `%s` (`%s`)\n", cwdStr, branchStr)
		fmt.Fprintf(&sb, "- **Permissions / sandbox:** `%s` · **MCP:** %d\n", permStr, len(meta.MCPServers))
		if meta.NativeID != "" {
			fmt.Fprintf(&sb, "- **Native ID:** `%s`\n", meta.NativeID)
		}
	}
	return strings.TrimSpace(sb.String())
}

func formatCompactTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%dK", (n+500)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// Native cursors are opaque. Only the verified rollout reader can interpret
// a local byte offset, even if the runtime has recovered since the last read.
func localCodexPage(ctx context.Context, o runOpts, cfg config.Config, reg *executor.Registry, session, offset string) (executor.HistoryPage, error) {
	var empty executor.HistoryPage
	_, key, err := reg.ForKey(session)
	if err != nil {
		return empty, err
	}
	store, err := codexruntime.OpenStore(o.runtimeDir())
	if err != nil {
		return empty, err
	}
	defer func() { _ = store.Close() }()
	row, err := store.Read(string(key))
	if err != nil || row.ThreadID == "" {
		return empty, executor.ErrUnavailable
	}
	home, err := codexHome(cfg.Codex, userenv.Environ())
	if err != nil {
		return empty, err
	}
	page, err := codex.LocalHistoryWithPartials(ctx, home, row.ThreadID, offset, func(turn string) (executor.Entry, bool) { return store.Partial(row, turn) })
	if err != nil {
		return empty, err
	}
	prepareConversation(page.Entries)
	if page.Next != "" {
		page.Next = "local:" + page.Next
	}
	page.Controls = &executor.ChatControls{ViewMode: "chat", CanSwitchView: true, CanQueue: true, Images: row.Lifecycle == "stopped" || row.Lifecycle == "unknown"}
	if row.Lifecycle == "live" {
		page.Controls.HistoryWarning = "offline"
	}
	return page, nil
}

// The old runtime cannot safely page history on its control socket. Use
// the saved thread on an independent, read-only connection instead.
func legacyThread(ctx context.Context, cfg config.Config, record codexruntime.Record, cursor string, limit int) (executor.HistoryPage, error) {
	home, err := codexHome(resumeLaunch(record, cfg.Codex), userenv.Environ())
	if err != nil {
		return executor.HistoryPage{}, err
	}
	return codexruntime.ReadThreadPage(ctx, filepath.Join(home, "app-server-control", "app-server-control.sock"), record, cursor, limit)
}
