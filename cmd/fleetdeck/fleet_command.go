package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/codexruntime"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
)

func fleetAction(ctx context.Context, f fleet.Fleet, key string, fd server.FleetDeps, call codexruntime.FleetCall) (any, error) {
	if key == "" || key != f.Orchestrator || f.BoardPath == "" || f.BoardPath != fd.BoardDir {
		return nil, executor.ErrConflict
	}
	decode := func(v any) error {
		if !json.Valid(call.Arguments) {
			return orchestrator.ErrBadRequest
		}
		dec := json.NewDecoder(bytes.NewReader(call.Arguments))
		dec.DisallowUnknownFields()
		return dec.Decode(v)
	}
	if call.Tool == "fleet_create_card" {
		var input struct{ Title, Zone, Repo, Description, Executor string }
		if err := decode(&input); err != nil || fd.CreateCard == nil {
			return nil, orchestrator.ErrBadRequest
		}
		if _, err := executor.ParseID(input.Executor); err != nil || input.Executor == "" {
			return nil, orchestrator.ErrBadRequest
		}
		path, err := fd.CreateCard(board.NewCard{Title: input.Title, Zone: input.Zone, Repo: input.Repo, Description: input.Description, Executor: input.Executor})
		if err != nil {
			return nil, err
		}
		return filepath.Base(path), nil
	}
	cards, err := board.Scan(fd.BoardDir)
	if err != nil {
		return nil, err
	}
	if call.Tool == "fleet_status" {
		if err := decode(&struct{}{}); err != nil {
			return nil, err
		}
		type assignment struct{ ID, Title, Stage, Executor, Session string }
		out := []assignment{}
		for _, c := range cards {
			out = append(out, assignment{c.ID, c.Title, c.Stage, c.Executor, c.Session})
		}
		return out, nil
	}
	var input struct{ ID string }
	if call.Tool != "fleet_dispatch" || decode(&input) != nil || input.ID == "" || fd.StartWork == nil {
		return nil, orchestrator.ErrBadRequest
	}
	path := ""
	for _, c := range cards {
		if c.ID != input.ID {
			continue
		}
		if path != "" || c.Stage != "new" || c.Session != "" || c.ParseError != "" {
			return nil, orchestrator.ErrCardTaken
		}
		path = c.Path
	}
	if path == "" {
		return nil, orchestrator.ErrNoCard
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, orchestrator.ErrNoCard
	}
	return fd.StartWork(ctx, orchestrator.Work{Card: path})
}

// A native tool call is pulled from the current lead, never accepted over HTTP.
// Recheck the assignment under the same gate used by appointment and transfer.
func serveFleetTools(ctx context.Context, o runOpts, c *Collector, d server.Deps) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		cfg := c.Config()
		if o.teams != nil && d.Snapshot != nil && d.Fleet != nil {
			serveTeamCalls(ctx, o, d)
		}
		if !codexAllowed(o, cfg) {
			continue
		}
		for _, f := range cfg.FleetList() {
			if !strings.HasPrefix(f.Orchestrator, "codex:") || f.BoardPath == "" {
				continue
			}
			handleFleetTool(ctx, o, c, d, f)
		}
	}
}

func handleFleetTool(ctx context.Context, o runOpts, c *Collector, d server.Deps, f fleet.Fleet) {
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, err := codexruntime.Connect(wait, o.runtimeDir(), executor.Key(f.Orchestrator))
	if err != nil || client.Record.Role != executor.Orchestrator {
		return
	}
	root, err := filepath.EvalSymlinks(f.BoardPath)
	if err != nil || root != client.Record.Board {
		return
	}
	var call codexruntime.FleetCall
	if err = client.Call(wait, "fleet.claim", nil, &call); err != nil || call.Tool == "" {
		return
	}
	reply := codexruntime.FleetReply{Token: call.Token}
	result, err := func() (any, error) {
		o.transfers.Gate.RLock()
		defer o.transfers.Gate.RUnlock()
		current, e := fleet.Select(c.Config().FleetList(), f.Name)
		if e != nil || current.BoardPath != f.BoardPath || o.transfers.Reserved(f.Orchestrator) {
			return nil, executor.ErrConflict
		}
		fd, e := d.Fleet(f.Name)
		if e != nil {
			return nil, e
		}

		work, stop := context.WithTimeout(ctx, 3*time.Minute)
		defer stop()
		return fleetAction(context.WithValue(work, gateHeld{}, o.transfers), current, f.Orchestrator, fd, call)
	}()
	if err == nil {
		data, e := json.Marshal(result)
		if e != nil || len(data) > 128<<10 {
			err = errors.New("result unavailable, check the board before retrying")
		} else {
			reply.Text = string(data)
			reply.OK = true
		}
	}
	if err != nil {
		reply.Text = err.Error()
	}
	response, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	_ = client.Call(response, "fleet.reply", reply, nil)
	if d.Changed != nil {
		d.Changed()
	}
}
