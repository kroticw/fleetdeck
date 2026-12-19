package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
)

func TestBothWindowsUseOneCardTransferAndRetirement(t *testing.T) {
	path, cfg, c, _ := twoFleetPanel(t, "")
	dir := filepath.Join(filepath.Dir(config.DefaultPath()), "transfers")
	main := orchestrator.NewTransfers(dir)
	var stops, resumes atomic.Int32
	ops := orchestrator.TransferOps{
		Inspect: func(context.Context, orchestrator.TransferRequest) (orchestrator.Draft, error) {
			return orchestrator.Draft{Activity: "idle", Revision: "v1"}, nil
		},
		Prepare: func(context.Context, orchestrator.TransferRequest, orchestrator.Draft) (string, error) {
			return "c0000001", nil
		},
		Stop: func(context.Context, string) error { stops.Add(1); return nil },
		Bind: func(orchestrator.TransferRequest, orchestrator.Draft, string) error { return nil },
		Send: func(context.Context, string, string, string, bool) error { return nil },
	}
	boardDir := cfg.FleetList()[1].BoardPath
	card := filepath.Join(boardDir, "cards", "work.md")
	if err := os.WriteFile(card, []byte("---\nstage: active\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// The dev HTTP handler passes the confined path to FleetDeps.Transfer.
	card, err := filepath.EvalSymlinks(card)
	if err != nil {
		t.Fatal(err)
	}
	primary := httptest.NewServer(server.New(server.Deps{
		Fleet: func(name string) (server.FleetDeps, error) {
			if name != "B" {
				return server.FleetDeps{}, errors.New("wrong fleet")
			}
			return server.FleetDeps{BoardDir: boardDir, Transfer: func(ctx context.Context, id string, r orchestrator.TransferRequest) (orchestrator.TransferView, error) {
				return main.Do(ctx, name, id, r, ops)
			}}, nil
		},
		ResumeSession: func(string) error { resumes.Add(1); return nil },
	}))
	defer primary.Close()
	dev := orchestrator.NewTransfers(t.TempDir())
	o := runOpts{configPath: path, shareSessions: true, transfers: dev, primary: &sharedPanel{origin: primary.URL, client: primary.Client()}}
	fd, err := newFleets(o, deadDaemon(t), c)("B")
	if err != nil {
		t.Fatal(err)
	}
	key := "codex:" + runtimeTestThread
	req := orchestrator.TransferRequest{Kind: "card", ExpectedSession: key, Card: card, Executor: "claude"}
	v, err := fd.Transfer(t.Context(), "", req)
	if err != nil || v.State != "preview" {
		t.Fatalf("preview: %+v %v", v, err)
	}
	confirm := orchestrator.TransferRequest{Action: "confirm", Summary: "reviewed", Revision: v.Revision}
	if _, err = fd.Transfer(t.Context(), v.ID, confirm); err != nil {
		t.Fatal(err)
	}
	if !main.Retired(key) || dev.Retired(key) || stops.Load() != 1 {
		t.Fatal("transfer was not owned by the main panel")
	}
	if v, err = main.Do(t.Context(), "B", v.ID, confirm, ops); err != nil || v.State != "sent" || stops.Load() != 1 {
		t.Fatal("main panel repeated a confirmed transfer")
	}
	if v, err = fd.Transfer(t.Context(), v.ID, orchestrator.TransferRequest{}); err != nil || v.State != "sent" {
		t.Fatal("status was not shared", err)
	}
	d := deps(nil, deadDaemon(t), c, cfg, o)
	if err = d.ResumeSession(key); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("retired resume: %v", err)
	}
	if err = d.ResumeSession("b0000002"); err != nil || resumes.Load() != 1 {
		t.Fatalf("resume not coordinated: %v", err)
	}
	lead, err := main.Do(t.Context(), "B", "", orchestrator.TransferRequest{Kind: "orchestrator", ExpectedSession: "a0000001", Executor: "codex"}, ops)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fd.Transfer(t.Context(), lead.ID, confirm); !errors.Is(err, errSharedLead) || stops.Load() != 1 {
		t.Fatal("confirmed a main panel lead change", err)
	}
	primary.Close()
	if _, err = fd.Transfer(t.Context(), "", req); err == nil {
		t.Fatal("fell back to local transfer")
	}
}

func TestSharedPanelWillNotForwardToAnUnrelatedListener(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer s.Close()
	p := installedPanel()
	p.origin = s.URL
	if err := p.resume("aaaa1234"); err == nil || requests.Load() != 0 {
		t.Fatal("sent session input to unrelated process")
	}
}

func TestSharedCardRoutesCheckOriginalFleetAndAllowLocalUnassignedCards(t *testing.T) {
	path, _, c, _ := twoFleetPanel(t, "")
	o := runOpts{configPath: path, shareSessions: true, transfers: orchestrator.NewTransfers(t.TempDir())}
	f := c.Config().FleetList()[1]
	root, err := filepath.EvalSymlinks(f.BoardPath)
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(root, "cards", "work.md")
	r := orchestrator.TransferRequest{Kind: "card", Card: card, Executor: "codex"}
	if use, err := o.useMainTransfer(f, "", r); use || err != nil {
		t.Fatalf("unassigned: %t %v", use, err)
	}
	r.ExpectedSession = "b0000002"
	if _, err := o.useMainTransfer(c.Config().FleetList()[0], "", r); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("different board: %v", err)
	}
	if _, err := o.useMainTransfer(f, "not-a-preview", r); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("unknown action: %v", err)
	}
}

func TestSharedCardConflictReturnsRevisedPreview(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" || r.URL.Query().Get("fleet") != "A+B" {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"operationId":"preview1","revision":"new","state":"preview"}`))
	}))
	defer s.Close()
	p := sharedPanel{origin: s.URL, client: s.Client()}
	v, err := p.transfer(t.Context(), "A+B", "preview1", orchestrator.TransferRequest{Action: "confirm"})
	if !errors.Is(err, executor.ErrConflict) || v.Revision != "new" {
		t.Fatalf("conflict: %+v %v", v, err)
	}
}

func TestUnknownDeliveryBlocksBothWindowsUntilReviewed(t *testing.T) {
	isolateHome(t)
	dir := filepath.Join(filepath.Dir(config.DefaultPath()), "transfers")
	main := orchestrator.NewTransfers(dir)
	source, target := "aaaa0001", "bbbb0002"
	card := filepath.Join(t.TempDir(), "work.md")
	ops := orchestrator.TransferOps{
		Inspect: func(context.Context, orchestrator.TransferRequest) (orchestrator.Draft, error) {
			return orchestrator.Draft{Activity: "idle", Revision: "rev"}, nil
		},
		Prepare: func(context.Context, orchestrator.TransferRequest, orchestrator.Draft) (string, error) {
			return target, nil
		},
		Stop: func(context.Context, string) error { return nil },
		Bind: func(orchestrator.TransferRequest, orchestrator.Draft, string) error {
			return os.WriteFile(card, []byte("---\nstage: active\nsession: "+target+"\n---\n"), 0600)
		},
		Send:    func(context.Context, string, string, string, bool) error { return executor.ErrDeliveryUnknown },
		Current: func(orchestrator.TransferRequest) (string, error) { return target, nil },
	}
	view, err := main.Do(t.Context(), "A", "", orchestrator.TransferRequest{Kind: "card", ExpectedSession: source, Card: card, Executor: "claude"}, ops)
	if err != nil {
		t.Fatal(err)
	}
	view, err = main.Do(t.Context(), "A", view.ID, orchestrator.TransferRequest{Action: "confirm", Revision: view.Revision, Summary: "approved"}, ops)
	if err != nil || view.State != "unknown" {
		t.Fatal(view.State, err)
	}
	for _, o := range []runOpts{{transfers: main}, {shareSessions: true, transfers: orchestrator.NewTransfers(t.TempDir())}} {
		_, release, err := beginCardEdit(o)(t.Context(), card)
		if release != nil {
			release()
		}
		if !errors.Is(err, orchestrator.ErrBusy) {
			t.Errorf("shared=%t edit: %v", o.shareSessions, err)
		}
		fd := server.FleetDeps{
			SendToSession: func(context.Context, string, string) error { t.Fatal("sent during pending handoff"); return nil },
			CleanupSession: func(context.Context, orchestrator.Accepted) (orchestrator.Result, error) {
				t.Fatal("cleanup during pending handoff")
				return orchestrator.Result{}, nil
			},
		}
		guardFleet(o, &fd)
		if !errors.Is(fd.SendToSession(t.Context(), target, "text"), executor.ErrConflict) {
			t.Fatal("send was not held")
		}
		if _, err := fd.CleanupSession(t.Context(), orchestrator.Accepted{Session: target}); !errors.Is(err, orchestrator.ErrBusy) {
			t.Fatal("cleanup was not held")
		}
	}
	if _, err := main.Do(t.Context(), "A", view.ID, orchestrator.TransferRequest{Action: "reviewed"}, ops); err != nil {
		t.Fatal(err)
	}
	o := runOpts{shareSessions: true, transfers: orchestrator.NewTransfers(t.TempDir())}
	_, release, err := beginCardEdit(o)(t.Context(), card)
	if err != nil {
		t.Fatalf("reviewed target still blocked: %v", err)
	}
	release()
}
