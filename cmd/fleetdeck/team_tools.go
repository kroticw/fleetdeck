package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/review"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/team"
)

// Use the runtime's authenticated native channel. A model supplies only
// a subtask or job ID, never a board, parent session, or permission grant.
func serveTeamCalls(ctx context.Context, o runOpts, d server.Deps) {
	snap := d.Snapshot()
	live := map[string]bool{}
	settled := map[string]bool{}
	for _, s := range snap.Sessions {
		if s.Lifecycle == "dead" || s.Lifecycle == "stopped" || s.State == "idle" || s.State == "error" {
			settled[s.Short] = true
		}
		if strings.HasPrefix(s.Short, "codex:") && s.Lifecycle == "live" {
			live[s.Short] = true
		}
	}
	if len(live) == 0 && len(settled) == 0 {
		return
	}
	for _, b := range snap.Boards {
		for _, card := range b.Cards {
			if card.ParseError != "" {
				continue
			}
			if live[card.Session] {
				claimTeamCall(ctx, o, d, b.Fleet.Name, b.Fleet.BoardPath, card, card.Session, "")
			}
			for _, j := range o.teams.View(b.Fleet.BoardPath, card.ID).Jobs {
				if live[j.Session] {
					// Even stale helpers must receive an explicit refusal from team_context.
					claimTeamCall(ctx, o, d, b.Fleet.Name, b.Fleet.BoardPath, card, j.Session, j.ID)
				}
				if j.State != "running" {
					continue
				}
				if settled[j.Session] {
					// Finish recording a result even if the initiating command went away.
					fd, err := d.Fleet(b.Fleet.Name)
					if err == nil && fd.BoardDir == b.Fleet.BoardPath && fd.Team != nil {
						check, cancel := context.WithTimeout(ctx, 2*time.Second)
						waited, wErr := fd.Team(check, team.Request{Action: "wait", Owner: card.Session, Card: card.ID, ID: j.ID})
						cancel()
						if wErr == nil && len(waited.Jobs) == 1 && waited.Jobs[0].Role == "reviewer" && waited.Jobs[0].State == "completed" {
							recordFallbackReviewFindings(b.Fleet.BoardPath, card.ID, waited.Jobs[0])
							if d.Changed != nil {
								d.Changed()
							}
						}
					}
				}
			}
		}
	}
}

type teamRPC func(context.Context, string, any, any) error

func connectTeam(ctx context.Context, dir string, key executor.Key) (codexruntime.Record, teamRPC, error) {
	c, e := codexruntime.Connect(ctx, dir, key)
	return c.Record, c.Call, e
}

func claimTeamCall(ctx context.Context, o runOpts, d server.Deps, fleetName, root string, c board.Card, key, job string) {
	wait, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	connect := o.teamConnect
	if connect == nil {
		connect = connectTeam
	}
	record, rpc, err := connect(wait, o.runtimeDir(), executor.Key(key))
	if err != nil {
		return
	}
	if job == "" {
		path, e := filepath.EvalSymlinks(c.Path)
		if e != nil || record.Role != executor.Worker || record.Card != path {
			return
		}
	} else if record.Role != executor.Helper {
		return
	}
	var call codexruntime.FleetCall
	if err = rpc(wait, "fleet.claim", nil, &call); err != nil || call.Tool == "" {
		return
	}
	go func() {
		work, finish := context.WithTimeout(ctx, 90*time.Second)
		defer finish()
		reply := codexruntime.FleetReply{Token: call.Token}
		fd, err := d.Fleet(fleetName)
		if err == nil && (fd.BoardDir != root || fd.Team == nil) {
			err = executor.ErrConflict
		}
		if err == nil {
			var answer any
			if (call.Tool == "review_submit_findings" || call.Tool == "review_read_diff") && job != "" {
				view := o.teams.View(root, c.ID)
				idx, ok := team.FindJob(view.Jobs, job)
				if !ok || view.Jobs[idx].ID != job || !currentReviewer(view, view.Jobs[idx], c, key) {
					err = executor.ErrConflict
				} else if _, err = fd.Team(work, team.Request{Action: "context", Card: c.ID, Owner: c.Session, ID: job}); err == nil {
					// The context check re-reads the board and rejects a transferred card.
					if call.Tool == "review_read_diff" {
						answer, err = readLeadDiff(work, fd, c, view.Jobs[idx], call.Arguments)
					} else {
						answer, err = submitHelperReviewFindings(work, root, fd.Team, c.ID, job, view.Jobs[idx].Handle, key, call.Arguments)
					}
				}
			} else {
				answer, err = teamTool(work, fd.Team, c, job, call)
			}
			if err == nil {
				raw, e := json.Marshal(answer)
				if e != nil || len(raw) > 128<<10 {
					err = errors.New("team reply exceeds 128 KiB")
				} else {
					reply.OK, reply.Text = true, string(raw)
				}
			}
		}
		if err != nil {
			reply.Text = err.Error()
		}
		delivery, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		_ = rpc(delivery, "fleet.reply", reply, nil)
		if d.Changed != nil {
			d.Changed()
		}
	}()
}
func teamTool(ctx context.Context, run server.TeamFunc, c board.Card, job string, call codexruntime.FleetCall) (team.Reply, error) {
	var input struct{ Provider, Task, ID string }
	if err := json.Unmarshal(call.Arguments, &input); err != nil {
		return team.Reply{}, err
	}
	q := team.Request{Card: c.ID, Owner: c.Session}
	switch {
	case call.Tool == "team_context" && job != "":
		q.Action, q.ID = "context", job
	case call.Tool == "team_delegate" && job == "":
		q.Action, q.Provider, q.Text = "delegate", input.Provider, input.Task
	case call.Tool == "team_result" && job == "":
		q.Action, q.ID = "wait", input.ID
	default:
		return team.Reply{}, executor.ErrUnsupported
	}
	for attempt := 0; ; attempt++ {
		r, err := run(ctx, q)
		if err != nil || q.Action != "wait" || len(r.Jobs) != 1 || r.Jobs[0].State != "running" || attempt == 5 {
			return r, err
		}
		select {
		case <-ctx.Done():
			return team.Reply{}, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func currentReviewer(view team.Reply, j team.Job, c board.Card, key string) bool {
	return j.Role == "reviewer" && j.Owner == c.Session && j.Session == key && j.Provider == "codex" &&
		(j.State == "running" || j.State == "waiting") && slices.Contains(view.Allowed, j.Provider)
}

func readLeadDiff(ctx context.Context, fd server.FleetDeps, c board.Card, j team.Job, args json.RawMessage) (team.DiffSummary, error) {
	var in struct{ Path string }
	if err := json.Unmarshal(args, &in); err != nil {
		return team.DiffSummary{}, err
	}
	if fd.ReviewWorkdir == nil || j.Worktree == "" {
		return team.DiffSummary{}, executor.ErrUnavailable
	}
	dir, err := fd.ReviewWorkdir(ctx, c)
	if err != nil {
		return team.DiffSummary{}, err
	}
	// The lead chooses the checkout. Never accept a repository from the reviewer.
	if err = team.SameRepository(ctx, j.Worktree, dir); err != nil {
		return team.DiffSummary{}, err
	}
	git := review.Git{Dir: dir}
	base, err := git.Base(ctx)
	if err != nil && !errors.Is(err, review.ErrNoDefaultBranch) {
		return team.DiffSummary{}, err
	}
	if err != nil {
		// Local repositories can have no remote default branch. The helper's
		// checkout still pins the commit from which the review started.
		base.Commit = j.Base
	}
	return team.InspectWorktreeDiff(ctx, dir, base.Commit, in.Path)
}

type rawReviewSubmission struct {
	Verdict  string `json:"verdict"`
	Summary  string `json:"summary"`
	Comments []struct {
		File    string `json:"file"`
		Line    int    `json:"line"`
		EndLine int    `json:"end_line"`
		Body    string `json:"body"`
	} `json:"comments"`
}

func submitHelperReviewFindings(ctx context.Context, boardDir string, run server.TeamFunc, cardID, jobID, handle, sessionKey string, raw json.RawMessage) (any, error) {
	var in rawReviewSubmission
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	provider, _, _ := executor.ParseKey(sessionKey)
	author := string(provider)
	if author == "" {
		author = "reviewer"
	}
	authorHandle := "@" + handle
	if handle == "" {
		authorHandle = "@reviewer"
	}
	revDir := review.Dir(boardDir, cardID)
	cur, err := review.Load(revDir)
	if err != nil {
		return nil, err
	}
	var findings []review.AgentFinding
	for _, cm := range in.Comments {
		if cm.File == "" || cm.Line <= 0 || strings.TrimSpace(cm.Body) == "" {
			continue
		}
		end := max(cm.EndLine, cm.Line)
		findings = append(findings, review.AgentFinding{
			Anchor: review.Anchor{Path: cm.File, Side: review.SideNew, Start: cm.Line, End: end},
			Body:   cm.Body,
		})
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var roundN int
	var ids []string
	if _, err := review.Update(revDir, cardID, cur.Rev, func(c *review.Comments) error {
		roundN, ids = c.SubmitAgentReview(author, authorHandle, in.Verdict, in.Summary, "", now, findings, nil)
		return nil
	}); err != nil {
		return nil, err
	}
	if run != nil {
		_, _ = run(ctx, team.Request{
			Action: "report",
			Card:   cardID,
			ID:     jobID,
			Status: "completed",
			Text:   fmt.Sprintf("Review round #%d (%s): %s (%d comments)", roundN, in.Verdict, in.Summary, len(ids)),
		})
	}
	return map[string]any{"round": roundN, "commentIds": ids, "verdict": in.Verdict}, nil
}

func recordFallbackReviewFindings(boardDir, cardID string, j team.Job) {
	if strings.HasPrefix(j.Result, "Review round #") || strings.TrimSpace(j.Result) == "" {
		return
	}
	revDir := review.Dir(boardDir, cardID)
	cur, err := review.Load(revDir)
	if err != nil {
		return
	}
	authorHandle := "@" + j.Handle
	if j.Handle == "" {
		authorHandle = "@reviewer"
	}
	for _, r := range cur.Rounds {
		if r.AuthorHandle == authorHandle {
			return
		}
	}
	raw := strings.TrimSpace(j.Result)
	if idx := strings.Index(raw, "{"); idx >= 0 {
		if end := strings.LastIndex(raw, "}"); end > idx {
			var parsed rawReviewSubmission
			if json.Unmarshal([]byte(raw[idx:end+1]), &parsed) == nil && parsed.Summary != "" {
				_, _ = submitHelperReviewFindings(context.Background(), boardDir, nil, cardID, j.ID, j.Handle, j.Session, []byte(raw[idx:end+1]))
				return
			}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = review.Update(revDir, cardID, cur.Rev, func(c *review.Comments) error {
		c.SubmitAgentReview(j.Provider, authorHandle, "comment", raw, "", now, nil, nil)
		return nil
	})
}
