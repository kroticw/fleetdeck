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
