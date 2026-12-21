package main

import (
	"context"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/team"
)

// URLSession and the CLI use loopback. Validate the client side of this
// exact connection instead of accepting a session ID as proof of identity.
func teamClientPID(ctx context.Context, remote, local string) int {
	host, port, err := net.SplitHostPort(remote)
	if err != nil || host != "127.0.0.1" {
		return 0
	}
	if _, err = strconv.ParseUint(port, 10, 16); err != nil {
		return 0
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	data, err := exec.CommandContext(wait, "/usr/sbin/lsof", "-nP", "-a", "-iTCP:"+port, "-sTCP:ESTABLISHED", "-Fpn").Output()
	if err != nil {
		return 0
	}
	var pid, found int
	for line := range strings.SplitSeq(string(data), "\n") {
		if number, ok := strings.CutPrefix(line, "p"); ok {
			pid, _ = strconv.Atoi(number)
		}
		if line == "n"+remote+"->"+local {
			if pid <= 1 || found != 0 && found != pid {
				return 0
			}
			found = pid
		}
	}
	return found
}

func teamAgent(m *team.Manager, board string, reg *executor.Registry) func(context.Context, int, team.Request) bool {
	return func(ctx context.Context, pid int, q team.Request) bool {
		key := q.Owner
		if q.Action == "context" {
			key = ""
			for _, job := range m.View(board, q.Card).Jobs {
				if job.ID == q.ID && job.State == "running" {
					key = job.Session
					break
				}
			}
		} else if m.IsHelper(key) {
			return false
		}
		a, k, e := reg.ForKey(key)
		if e != nil || a.ID == executor.Codex {
			return false
		}
		s, e := findSession(ctx, a, string(k))
		if e != nil || s.Lifecycle != "live" || s.PID <= 1 {
			return false
		}
		// The tool is usually a child of the agent's shell, not a direct child.
		wait, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		data, e := exec.CommandContext(wait, "/bin/ps", "-axo", "pid=,ppid=").Output()
		if e != nil {
			return false
		}
		parents := map[int]int{}
		for line := range strings.SplitSeq(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			child, _ := strconv.Atoi(fields[0])
			parent, _ := strconv.Atoi(fields[1])
			parents[child] = parent
		}
		for depth := 0; pid > 1 && depth < 64; depth++ {
			if pid == s.PID {
				return true
			}
			pid = parents[pid]
		}
		return false
	}
}
