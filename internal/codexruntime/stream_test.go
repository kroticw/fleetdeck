package codexruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func streamClient(t *testing.T, p *terminal) Client {
	t.Helper()
	record := runtimeRecord()
	handle := func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "terminal.attach" {
			return nil, errors.New("unexpected method")
		}
		var req struct {
			Offset *uint64 `json:"offset"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		// A typed nil in `any` would pass as a streamer.
		attached, err := p.attachStream(ctx, req.Offset)
		if err != nil {
			return nil, err
		}
		return attached, nil
	}
	return Client{Socket: protocolListener(t, record, handle), Record: record}
}

func attachStream(t *testing.T, c Client, offset *uint64) *TerminalStream {
	t.Helper()
	// The view lives as long as this context; the test ends it with Close.
	s, err := c.AttachTerminal(context.Background(), offset)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// awaitStream reads events until want appears in the data since the last
// reset, failing on an end of stream.
func awaitStream(t *testing.T, s *TerminalStream, want string) string {
	t.Helper()
	var got strings.Builder
	for !strings.Contains(got.String(), want) {
		ev, err := s.Next(time.Now().Add(3 * time.Second))
		if err != nil {
			t.Fatalf("waiting for %q: %v (got %q)", want, err, got.String())
		}
		if ev.End != "" {
			t.Fatalf("stream ended %s before %q", ev.End, want)
		}
		if ev.Reset {
			got.Reset()
		}
		got.Write(ev.Data)
	}
	return got.String()
}

func TestTerminalStreamCarriesInputOutputAndResize(t *testing.T) {
	p := testPTY(t)
	c := streamClient(t, p)
	s := attachStream(t, c, nil)
	if !s.Writable {
		t.Fatal("first view did not get the input lease")
	}
	if err := s.Input([]byte("size\n")); err != nil {
		t.Fatal(err)
	}
	awaitStream(t, s, "SIZE=80x24")
	if err := s.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if err := s.Input([]byte("size\n")); err != nil {
		t.Fatal(err)
	}
	awaitStream(t, s, "SIZE=100x30")
}

func TestTerminalStreamDetachMovesLeaseAndKeepsProcess(t *testing.T) {
	p := testPTY(t)
	c := streamClient(t, p)
	first := attachStream(t, c, nil)
	second := attachStream(t, c, nil)
	if second.Writable {
		t.Fatal("observer got the input lease")
	}
	// An observer's keys never reach the process. Frames on two connections
	// are unordered, so the check finishes before the lease can move.
	if err := second.Input([]byte("finish\n")); err != nil {
		t.Fatal(err)
	}
	if err := first.Input([]byte("size\n")); err != nil {
		t.Fatal(err)
	}
	awaitStream(t, first, "SIZE=80x24")
	time.Sleep(100 * time.Millisecond)
	if isDone(p.done) {
		t.Fatal("observer input reached the process")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	var writable []bool
	for len(writable) == 0 {
		ev, err := second.Next(time.Now().Add(3 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if ev.End != "" {
			t.Fatalf("process ended (%s): detach or observer input stopped it", ev.End)
		}
		if ev.Writable != nil {
			writable = append(writable, *ev.Writable)
		}
	}
	if !writable[0] {
		t.Fatal("lease change was not announced")
	}
	if err := second.Input([]byte("size\n")); err != nil {
		t.Fatal(err)
	}
	awaitStream(t, second, "SIZE=80x24")
}

func TestTerminalStreamResumesFromOffsetOrRepaintsAfterOverflow(t *testing.T) {
	p := testPTY(t)
	c := streamClient(t, p)
	s := attachStream(t, c, nil)
	if err := s.Input([]byte("tui\n")); err != nil {
		t.Fatal(err)
	}
	awaitStream(t, s, "FRAME=80x24")
	offset := s.Offset()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again := attachStream(t, c, &offset)
	if again.Reset {
		t.Fatal("a retained offset should resume without a repaint")
	}
	if err := again.Input([]byte("flood\n")); err != nil {
		t.Fatal(err)
	}
	waitPTY(t, p, "FLOOD_DONE")
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	late := attachStream(t, c, &offset)
	if !late.Reset {
		t.Fatal("a lost offset must start from a repaint")
	}
	if screen := awaitStream(t, late, "FRAME=80x24"+frameEnd); strings.Contains(screen, "FLOOD_DONE") {
		t.Fatalf("repaint replayed the overflowed stream: %q", screen)
	}
}

func overflowTUI(t *testing.T, writer *terminalView) {
	t.Helper()
	p := writer.terminal
	if _, err := writer.Write([]byte("tui\n")); err != nil {
		t.Fatal(err)
	}
	waitPTY(t, p, "FRAME=80x24"+frameEnd)
	if _, err := writer.Write([]byte("flood\n")); err != nil {
		t.Fatal(err)
	}
	waitPTY(t, p, "FLOOD_DONE")
}

func TestLateTerminalRestoresWheelReportingBeforeRedraw(t *testing.T) {
	p := testPTY(t)
	writer := p.attach(0)
	overflowTUI(t, writer)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	late := attachStream(t, streamClient(t, p), nil)
	if !late.Reset {
		t.Fatal("late view did not need a repaint")
	}
	screen := awaitStream(t, late, "FRAME=80x24"+frameEnd)
	setup, _, found := strings.Cut(screen, "\x1b[2J")
	if !found || !strings.Contains(setup, "\x1b[?1049h") ||
		!strings.Contains(setup, "\x1b[?1003h") || !strings.Contains(setup, "\x1b[?1006h") {
		t.Fatalf("redraw lost the alternate screen or SGR mouse reporting: %q", screen)
	}
}

func TestSlowTerminalRestoresWheelReportingOnReset(t *testing.T) {
	p := testPTY(t)
	// Attach before output, but only start reading after it has overflowed.
	view, err := p.attachStream(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	overflowTUI(t, view.view)
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = view.stream(t.Context(), server, bufio.NewReader(server))
	}()
	defer func() {
		_ = client.Close()
		<-done
	}()
	stream := &TerminalStream{conn: client, r: bufio.NewReader(client)}
	ev, err := stream.Next(time.Now().Add(3 * time.Second))
	if err != nil || !ev.Reset || !strings.Contains(string(ev.Data), "\x1b[?1006h") {
		t.Fatalf("missing mouse setup on reset: %+v, %v", ev, err)
	}
	awaitStream(t, stream, "FRAME=80x24"+frameEnd)
}

func TestTerminalStreamReportsProcessExit(t *testing.T) {
	p := testPTY(t)
	c := streamClient(t, p)
	s := attachStream(t, c, nil)
	if err := s.Input([]byte("finish\n")); err != nil {
		t.Fatal(err)
	}
	for {
		ev, err := s.Next(time.Now().Add(3 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if ev.End == "exited" {
			return
		}
	}
}

func TestTerminalStreamEndsWithItsContext(t *testing.T) {
	p := testPTY(t)
	c := streamClient(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	s, err := c.AttachTerminal(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	observer := attachStream(t, c, nil)
	cancel()
	if _, err := s.Next(time.Now().Add(time.Second)); err == nil {
		t.Fatal("stream outlived its context")
	}
	// The canceled view released its lease to the observer.
	for {
		ev, err := observer.Next(time.Now().Add(3 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if ev.Writable != nil && *ev.Writable {
			return
		}
	}
}
