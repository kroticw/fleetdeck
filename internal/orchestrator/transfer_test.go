package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kroticw/fleetdeck/internal/executor"
)

func TestTransferReviewsContextAndNeverResendsLostReceipt(t *testing.T) {
	dir := t.TempDir()
	coordinator := NewTransfers(dir)
	var calls []string
	rev := "first"
	state := "working"
	deps := TransferOps{
		Inspect: func(context.Context, TransferRequest) (Draft, error) {
			return Draft{Revision: rev, Summary: "private work", History: []string{"private work"}, Activity: state}, nil
		},
		Prepare: func(context.Context, TransferRequest, Draft) (string, error) {
			calls = append(calls, "start")
			return codexKey, nil
		},
		Stop: func(context.Context, string) error { calls = append(calls, "stop"); return nil },
		Bind: func(TransferRequest, Draft, string) error { calls = append(calls, "bind"); return nil },
		Send: func(_ context.Context, id, key, text string, first bool) error {
			if !first || id == "" || key != codexKey || text != "edited context" {
				t.Fatal("unreviewed send")
			}
			calls = append(calls, "send")
			return executor.ErrDeliveryUnknown
		},
	}
	r := TransferRequest{Kind: "orchestrator", Executor: "codex", ExpectedSession: "aaaa1234"}
	do := func(id string, req TransferRequest) (TransferView, error) {
		return coordinator.Do(t.Context(), "A", id, req, deps)
	}
	v, err := do("", r)
	if err != nil || v.State != "waiting" {
		t.Fatalf("%+v %v", v, err)
	}
	state = "idle"
	v, err = do(v.ID, TransferRequest{Action: "wait"})
	if err != nil || v.State != "preview" {
		t.Fatal(v, err)
	}
	confirm := TransferRequest{Action: "confirm", Revision: v.Revision, Summary: "edited context"}
	rev = "second"
	v, err = do(v.ID, confirm)
	if !errors.Is(err, executor.ErrConflict) || len(calls) != 0 {
		t.Fatal(v, err, calls)
	}
	confirm.Revision = v.Revision
	v, err = do(v.ID, confirm)
	if err != nil || v.State != "unknown" {
		t.Fatal(v, err)
	}
	coordinator = NewTransfers(dir)
	v, err = do(v.ID, confirm)
	if err != nil || v.State != "unknown" || !reflect.DeepEqual(calls, []string{"start", "stop", "bind", "send"}) {
		t.Fatal(v, err, calls)
	}
	raw, err := os.ReadFile(filepath.Join(dir, v.ID+".json"))
	if err != nil || strings.Contains(string(raw), "edited context") || strings.Contains(string(raw), "private work") {
		t.Fatal("journal leaked context", err)
	}
}

func TestRecoverTransferBoundariesWithoutRepeatingSideEffects(t *testing.T) {
	for _, phase := range []string{"starting", "prepared", "stopping", "source_stopped", "binding", "bound", "unknown"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			tr := NewTransfers(dir)
			row := transferRecord{Fleet: "A", Request: TransferRequest{Kind: "orchestrator", ExpectedSession: "aaaa1234", Executor: "codex"}, View: TransferView{ID: "test", Target: codexKey, State: phase}}
			if err := tr.save(row); err != nil {
				t.Fatal(err)
			}
			tr = NewTransfers(dir)
			next := phase == "binding" || phase == "bound" || phase == "unknown"
			ops := TransferOps{Current: func(TransferRequest) (string, error) {
				if next {
					return codexKey, nil
				}
				return "aaaa1234", nil
			}, Reconcile: func(context.Context, string, string) (executor.DeliveryState, error) { return executor.Accepted, nil }}
			v, err := tr.Do(t.Context(), "A", "test", TransferRequest{Action: "reconcile"}, ops)
			if err != nil || pendingState(v.State) || tr.Reserved(codexKey) {
				t.Fatal(v, err)
			}
			if next != tr.Retired("aaaa1234") {
				t.Fatal("wrong owner protected")
			}
		})
	}
}

func TestInterruptRevalidatesOwnerAndTurn(t *testing.T) {
	tr := NewTransfers(t.TempDir())
	count := 0
	activity := "working"
	ops := TransferOps{Inspect: func(context.Context, TransferRequest) (Draft, error) {
		return Draft{Activity: activity, CanInterrupt: true}, nil
	},
		Interrupt: func(context.Context, string, string) error { count++; activity = "idle"; return nil }}
	v, err := tr.Do(t.Context(), "A", "", TransferRequest{Kind: "orchestrator", Executor: "codex", ExpectedSession: "aaaa1234"}, ops)
	if err != nil || v.State != "waiting" {
		t.Fatal(v, err)
	}
	activity = "idle"
	v, err = tr.Do(t.Context(), "A", v.ID, TransferRequest{Action: "interrupt"}, ops)
	if err != nil || count != 0 || v.State != "preview" {
		t.Fatal(v, count, err)
	}
}

func TestTransferDoesNotStopSourceBeforeTargetIsReady(t *testing.T) {
	tr := NewTransfers(t.TempDir())
	stopped := false
	ops := TransferOps{
		Inspect: func(context.Context, TransferRequest) (Draft, error) {
			return Draft{Revision: "rev", Activity: "idle", Summary: "text"}, nil
		},
		Prepare:  func(context.Context, TransferRequest, Draft) (string, error) { return codexKey, nil },
		Validate: func(context.Context, TransferRequest, Draft, string) error { return executor.ErrConflict },
		Stop:     func(context.Context, string) error { stopped = true; return nil },
	}
	row, err := tr.Do(t.Context(), "A", "", TransferRequest{Kind: "orchestrator", ExpectedSession: "aaaa1234", Executor: "codex"}, ops)
	if err != nil {
		t.Fatal(err)
	}
	row, err = tr.Do(t.Context(), "A", row.ID, TransferRequest{Action: "confirm", Revision: row.Revision, Summary: "text"}, ops)
	if err != nil || row.State != "rejected" || stopped {
		t.Fatal(row, err, stopped)
	}
}

func TestRecoveryRequiresCurrentAcknowledgementAndVerifiedCheckout(t *testing.T) {
	tr := NewTransfers(t.TempDir())
	d := Draft{Revision: "v1", Activity: "idle", Summary: "work log", Recovery: "unknown", WorktreeBlocked: true}
	prepared, sent := 0, 0
	ops := TransferOps{
		Inspect: func(context.Context, TransferRequest) (Draft, error) { return d, nil },
		Prepare: func(context.Context, TransferRequest, Draft) (string, error) { prepared++; return codexKey, nil },
		Bind:    func(TransferRequest, Draft, string) error { return nil },
		Stop:    func(context.Context, string) error { t.Fatal("must not contact the unavailable source"); return nil },
		Send: func(_ context.Context, _, _, text string, _ bool) error {
			if text != "reviewed" {
				t.Fatal(text)
			}
			sent++
			return nil
		},
	}
	row, err := tr.Do(t.Context(), "a", "", TransferRequest{Kind: "card", Card: "one", Executor: "codex", ExpectedSession: "aaaa1234"}, ops)
	if err != nil || row.State != "preview" || !row.WorktreeBlocked || row.Summary != "work log" {
		t.Fatal(row, err)
	}
	confirm := TransferRequest{Action: "confirm", Revision: row.Revision, Summary: "reviewed", StoppedSession: "aaaa1234"}
	do := func() { row, err = tr.Do(t.Context(), "a", row.ID, confirm, ops) }
	do()
	if prepared != 0 || !errors.Is(err, executor.ErrConflict) {
		t.Fatal(row, err)
	}
	d.WorktreeBlocked = false
	d.CWD = "/work"
	d.Checkout = "abc"
	d.Revision = "v2"
	do()
	if prepared != 0 || row.Revision != "v2" || !errors.Is(err, executor.ErrConflict) {
		t.Fatal(row, err)
	}
	confirm.Revision = "v2"
	for _, key := range []string{"", "wrong"} {
		confirm.StoppedSession = key
		do()
		if prepared != 0 || !errors.Is(err, executor.ErrConflict) {
			t.Fatal(row, err)
		}
	}
	confirm.StoppedSession = "aaaa1234"
	do()
	if err != nil || row.State != "sent" || prepared != 1 || sent != 1 {
		t.Fatal(row, err)
	}
}

func TestDirectoryRecoveryNeedsAnExactPathBeforePreparing(t *testing.T) {
	tr := NewTransfers(t.TempDir())
	d := Draft{Revision: "v1", Activity: "idle", Summary: "resume", Recovery: "unknown", Directory: "/home/.codex", CWD: "/home/.codex", Checkout: "identity"}
	prepared := false
	ops := TransferOps{
		Inspect: func(context.Context, TransferRequest) (Draft, error) { return d, nil },
		Prepare: func(context.Context, TransferRequest, Draft) (string, error) { prepared = true; return codexKey, nil },
		Bind:    func(TransferRequest, Draft, string) error { return nil },
		Send:    func(context.Context, string, string, string, bool) error { return nil },
	}
	row, err := tr.Do(t.Context(), "a", "", TransferRequest{Kind: "card", Card: "one", Executor: "codex", ExpectedSession: "aaaa1234"}, ops)
	if err != nil || row.Directory != d.Directory {
		t.Fatal(row, err)
	}
	confirm := TransferRequest{Action: "confirm", Revision: row.Revision, StoppedSession: "aaaa1234", Summary: "ok"}
	for _, path := range []string{"", "/another"} {
		confirm.ConfirmedDirectory = path
		if _, err := tr.Do(t.Context(), "a", row.ID, confirm, ops); !errors.Is(err, executor.ErrConflict) || prepared {
			t.Fatal(err, prepared)
		}
	}
	confirm.ConfirmedDirectory = d.Directory
	if sent, err := tr.Do(t.Context(), "a", row.ID, confirm, ops); err != nil || sent.State != "sent" || !prepared {
		t.Fatal(sent, err)
	}
}

func TestCheckSessionReadsTheCurrentJournalAndRejectsUnreadableState(t *testing.T) {
	dir := t.TempDir()
	if err := CheckSession(dir, codexKey); err != nil {
		t.Fatal(err)
	}
	tr := NewTransfers(dir)
	row := transferRecord{Request: TransferRequest{ExpectedSession: codexKey}, View: TransferView{ID: "handed", State: "sent"}}
	if err := tr.save(row); err != nil {
		t.Fatal(err)
	}
	if err := CheckSession(dir, codexKey); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("retired: %v", err)
	}
	if err := CheckSession(dir, "another"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckSession(dir, "another"); !errors.Is(err, executor.ErrConflict) {
		t.Fatalf("invalid journal: %v", err)
	}
}
