package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/daemon"
	"github.com/kroticw/fleetdeck/internal/daemon/daemontest"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/replaytest"
	"github.com/kroticw/fleetdeck/internal/state"
)

func replayCards(t testing.TB, dir string, size replaytest.Board) []board.Card {
	t.Helper()
	cards, err := board.Scan(dir)
	if err != nil || len(cards) != size.Cards {
		t.Fatalf("read synthetic board: %v", err)
	}
	for i := range cards {
		// Temporary directory lengths must not affect the payload size.
		cards[i].Path = "/fixture/cards/" + filepath.Base(cards[i].Path)
		if cards[i].Stage == "done" {
			cards[i].DoneOrder = 1
			if i < 15 {
				cards[i].DoneOrder = 2
			}
		}
	}
	return cards
}

func replayFleet(t testing.TB, dir string, size replaytest.Board) Deps {
	t.Helper()
	replaytest.WriteCards(t, dir, size)
	cards := replayCards(t, dir, size)
	sessions := make([]state.SessionView, size.Sessions)
	for i := range sessions {
		sessions[i].Session = daemon.Session{Short: replaytest.Short(i), Name: fmt.Sprintf("Replay session %d", i), CWD: "/fixture", State: "idle"}
		sessions[i].Lifecycle = state.LifecycleStopped
		if i < size.Live {
			sessions[i].Lifecycle = state.LifecycleLive
		}
	}
	snap := state.Snapshot{Sessions: sessions, Cards: cards, Boards: []state.FleetBoard{
		{Fleet: fleet.Fleet{Name: "replay", BoardPath: "/fixture"}, Cards: cards},
		{Fleet: fleet.Fleet{Name: "empty", BoardPath: "/empty"}},
	}}
	return Deps{Snapshot: func() state.Snapshot { return snap }, starts: newStarts()}
}

func TestReplayFleet(t *testing.T) {
	for _, size := range replaytest.Boards() {
		t.Run(size.Name, func(t *testing.T) {
			d := replayFleet(t, t.TempDir(), size)
			for step, name := range []string{"replay", "empty", "replay"} {
				v, err := d.fleetView(httptest.NewRequest("GET", "/api/snapshot?fleet="+name+"&cards=heads", nil))
				if err != nil || v.Fleet != name || len(v.Sessions) != size.Sessions {
					t.Fatalf("fleet %s: %v", name, err)
				}
				if out := os.Getenv("FLEETDECK_REPLAY_DIR"); out != "" && step == 0 {
					file, err := os.OpenFile(filepath.Join(out, size.Name+".json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if err != nil {
						t.Fatal(err)
					}
					defer file.Close()
					if err := json.NewEncoder(file).Encode(v); err != nil {
						t.Fatal(err)
					}
				}
				if name == "empty" {
					if len(v.Cards) != 0 {
						t.Fatal("cards crossed fleets")
					}
					continue
				}
				if len(v.Cards) != size.Cards || len(v.StoppedCards) != size.Sessions-size.Live {
					t.Fatalf("cards %d, stopped %d", len(v.Cards), len(v.StoppedCards))
				}
				for i, s := range v.Sessions {
					if (s.Lifecycle == state.LifecycleLive) != (i < size.Live) || s.CardPath == "" {
						t.Fatalf("session %d: %q %q", i, s.Lifecycle, s.CardPath)
					}
				}
				if v.Cards[0].Body != "" || !slices.Equal(v.Cards[0].Links, []string{"design"}) || d.Snapshot().Cards[0].Body == "" {
					t.Fatal("card projection lost links or changed the source")
				}
			}
		})
	}
}

func BenchmarkFleetView(b *testing.B) {
	for _, size := range replaytest.Boards() {
		b.Run(size.Name, func(b *testing.B) {
			d := replayFleet(b, b.TempDir(), size)
			for _, shape := range []string{"heads", "full"} {
				b.Run(shape, func(b *testing.B) {
					req := httptest.NewRequest("GET", "/api/snapshot?fleet=replay&cards="+shape, nil)
					b.ReportAllocs()
					var data []byte
					for b.Loop() {
						v, err := d.fleetView(req)
						if err != nil || len(v.Cards) != size.Cards || len(v.Sessions) != size.Sessions {
							b.Fatalf("incomplete fleet: %v", err)
						}
						data, err = json.Marshal(v)
						if err != nil {
							b.Fatal(err)
						}
					}
					b.ReportMetric(float64(len(data)), "bytes/frame")
				})
			}
			b.Run("unknown", func(b *testing.B) {
				req := httptest.NewRequest("GET", "/api/snapshot?fleet=unknown", nil)
				b.ReportAllocs()
				for b.Loop() {
					if _, err := d.fleetView(req); !errors.Is(err, fleet.ErrUnknown) {
						b.Fatalf("unexpected fleet result: %v", err)
					}
				}
			})
		})
	}
}

// This measures the bridge and a held Unix socket. It does not include drawing a frame.
func TestReplayTerminalEcho(t *testing.T) {
	stub := daemontest.StartTest(t, daemontest.Ops(map[string]daemontest.Handler{
		"attach": func(_ map[string]any, c net.Conn, r *bufio.Reader) {
			if _, err := fmt.Fprintln(c, daemontest.AttachHeader); err == nil {
				_, _ = io.Copy(c, r)
			}
		},
	}))
	client := daemon.New(stub.Socket, func() (string, error) { return testToken, nil })
	d := Deps{TerminalToken: testToken, Attach: func(ctx context.Context, id string, cols, rows int) (Terminal, error) {
		return client.Attach(ctx, id, cols, rows)
	}}
	url, _ := wsServer(t, d)
	conn, _, err := dialPTY(t, url+"/api/sessions/"+replaytest.Short(0)+"/pty?cols=120&rows=40", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if msg := readControl(t, conn); msg["type"] != "ready" || msg["writable"] != true {
		t.Fatal("echo terminal not writable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var samples []time.Duration
	for i := range 100 {
		packet := fmt.Appendf(nil, "echo-%03d\r", i)
		start := time.Now()
		if err := conn.Write(ctx, websocket.MessageBinary, packet); err != nil {
			t.Fatal(err)
		}
		var echoed []byte
		for len(echoed) < len(packet) {
			kind, frame, err := conn.Read(ctx)
			if err != nil || kind != websocket.MessageBinary {
				t.Fatalf("echo %d: %v, %v", i, kind, err)
			}
			echoed = append(echoed, frame...)
		}
		samples = append(samples, time.Since(start))
		if !bytes.Equal(echoed, packet) {
			t.Fatalf("echo %d: %q", i, echoed)
		}
	}
	if got := len(stub.Requests("attach")); got != 1 {
		t.Fatalf("%d attachments", got)
	}
	logLatency(t, "bridge", samples)
}

func logLatency(t *testing.T, name string, samples []time.Duration) {
	t.Helper()
	if len(samples) != 100 {
		t.Fatalf("expected 100 %s samples", name)
	}
	if os.Getenv("FLEETDECK_REPLAY_DIR") != "" {
		raw := make([]int64, len(samples))
		for i, d := range samples {
			raw[i] = d.Nanoseconds()
		}
		t.Logf("%s samples_ns=%v", name, raw)
	}
	slices.Sort(samples)
	t.Logf("%s events=%d p50=%s p95=%s", name, len(samples), samples[49], samples[94])
}

// Publish an immutable snapshot after each scan. The end point is the decoded
// WebSocket frame, before any window layout or display refresh.
func TestReplayBoardDelivery(t *testing.T) {
	if os.Getenv("FLEETDECK_REPLAY_DIR") == "" {
		t.Skip("timed run via scripts/replay-baseline.sh")
	}
	size := replaytest.Boards()[0]
	dir := t.TempDir()
	d := replayFleet(t, dir, size)
	base := d.Snapshot()
	var current atomic.Pointer[state.Snapshot]
	current.Store(&base)
	d.Snapshot = func() state.Snapshot { return *current.Load() }
	d.Updates = NewNotifier()
	d.interval = time.Hour
	url, _ := wsServer(t, d)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url+"/ws?fleet=replay&cards=heads", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxBodyBytes)
	readSnapshot(ctx, t, conn)
	var samples []time.Duration
	index := size.Done
	for i := range 100 {
		stage := "review"
		if i%2 != 0 {
			stage = "active"
		}
		start := time.Now()
		size.WriteCard(t, dir, index, stage)
		cards := replayCards(t, dir, size)
		next := base
		next.Boards = slices.Clone(base.Boards)
		next.Boards[0].Cards = cards
		next.Cards = cards
		current.Store(&next)
		d.Updates.Notify()
		got := readSnapshot(ctx, t, conn)
		samples = append(samples, time.Since(start))
		if len(got.Cards) != size.Cards || got.Cards[index].Stage != stage || got.Cards[index].ID != replaytest.ID(index) || got.Cards[index].Session != base.Cards[index].Session {
			t.Fatalf("stale delivery %d", i)
		}
	}
	logLatency(t, "board", samples)
}
