package junie

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
)

// Only use a disposable project with a README containing the test marker.
func TestLiveLite(t *testing.T) {
	dir := os.Getenv("FLEETDECK_LIVE_JUNIE_FIXTURE")
	if dir == "" {
		t.Skip("no disposable Junie fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	state := t.TempDir()
	a := New(ctx, state, os.Getenv("FLEETDECK_LIVE_JUNIE_CLI")).Adapter()
	s, err := a.Start(ctx, executor.StartRequest{CWD: dir, Role: executor.Worker, Name: "Lite smoke"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Stop(ctx, s.Key) }()
	for i, q := range []string{"Use the answer tool. What is the marker in README.md? Do not edit files.", "Use the answer tool. Repeat the marker from the previous response without reading files."} {
		type delivery struct {
			r   executor.Receipt
			err error
		}
		sent := make(chan delivery, 1)
		go func(adapter executor.Adapter) {
			r, e := adapter.Send(ctx, s.Key, executor.Message{Text: q, First: i == 0})
			sent <- delivery{r, e}
		}(a)
		v, err := a.OpenTerminal(ctx, s.Key, 110, 32)
		if err != nil {
			t.Fatal(err)
		}
		go observeFixture(v)
		d := <-sent
		r, err := d.r, d.err
		if err != nil || r.State != executor.Accepted {
			e, _ := a.History(ctx, s.Key)
			for _, v := range e {
				t.Log(v.Role, len(v.Text), v.Text == q)
			}
			t.Fatalf("turn %d: %v %v", i, r, err)
		}
		for {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(250 * time.Millisecond):
			}
			entries, err := a.History(ctx, s.Key)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) > 2*i+1 {
				if !strings.Contains(entries[len(entries)-1].Text, "winter-cobalt") {
					t.Fatal("answer missing marker")
				}
				t.Log("verified marker in turn", i+1)
				break
			}
		}
		_ = v.Close()
		if i == 0 {
			if err = a.Stop(ctx, s.Key); err != nil {
				t.Fatal(err)
			}
			a = New(ctx, state, os.Getenv("FLEETDECK_LIVE_JUNIE_CLI")).Adapter()
			if _, err = a.Resume(ctx, s.Key); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func observeFixture(v executor.Terminal) {
	var screen string
	asked := false
	b := make([]byte, 32768)
	for {
		n, err := v.Read(b)
		if err != nil {
			return
		}
		screen += string(b[:n])
		if !asked && strings.Contains(screen, "Trust this project") && strings.Contains(screen, "Trust all projects") && strings.Contains(screen, "Keep untrusted") {
			asked = true
			_, _ = v.Write([]byte("\x1b[B\x1b[B\r"))
		}
		if len(screen) > 1000 {
			screen = screen[len(screen)-1000:]
		}
		if strings.Contains(screen, "Junie Lite") && strings.Contains(screen, "Type your prompt") {
			_, _ = io.Copy(io.Discard, v)
			return
		}
	}
}

func TestLiveDispatchLite(t *testing.T) {
	dir := os.Getenv("FLEETDECK_LIVE_JUNIE_FIXTURE")
	if dir == "" {
		t.Skip("no disposable Junie fixture")
	}
	root, err := os.MkdirTemp(dir, "test-board-")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "cards"), 0700); err != nil {
		t.Fatal(err)
	}
	card, err := board.CreateCard(root, board.NewCard{Executor: "junie", Title: "Read the marker from README.md", Description: "Isolated test. Read README.md in the project root. Use the answer tool to return the exact marker even if writing to the board is not available. No project edits.", Repo: filepath.Base(dir), Zone: "planned"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Log("isolated card", card)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	a := New(ctx, t.TempDir(), os.Getenv("FLEETDECK_LIVE_JUNIE_CLI")).Adapter()
	reg, err := executor.NewRegistry(a)
	if err != nil {
		t.Fatal(err)
	}
	var key executor.Key
	d := orchestrator.Dispatcher{Executors: reg, Home: filepath.Dir(dir), SetFields: func(path string, w []board.FieldWrite) error {
		if err := board.SetFields(path, w); err != nil {
			return err
		}
		row, err := board.ParseCard(path)
		if err != nil {
			return err
		}
		key = executor.Key(row.Session)
		go func() {
			v, err := a.OpenTerminal(ctx, executor.Key(row.Session), 110, 32)
			if err == nil {
				defer v.Close()
				observeFixture(v)
			}
		}()
		return nil
	}}
	res, err := d.Dispatch(ctx, orchestrator.Work{Card: card})
	defer func() { _ = a.Stop(ctx, key) }()
	if err != nil || !res.OK {
		t.Fatalf("dispatch: %v, accepted=%v", err, res.OK)
	}
	t.Log("card assigned before task, submission confirmed")
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
		es, e := a.History(ctx, key)
		if e != nil {
			t.Fatal(e)
		}
		if len(es) >= 2 {
			if !strings.Contains(es[len(es)-1].Text, "winter-cobalt") {
				t.Fatal("missing marker in response")
			}
			t.Log("received marker from Junie Lite")
			break
		}
	}
}
