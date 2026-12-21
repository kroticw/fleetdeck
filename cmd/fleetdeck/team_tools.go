package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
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
						_, _ = fd.Team(check, team.Request{Action: "wait", Owner: card.Session, Card: card.ID, ID: j.ID})
						cancel()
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
			var answer team.Reply
			answer, err = teamTool(work, fd.Team, c, job, call)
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
