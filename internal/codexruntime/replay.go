package codexruntime

import (
	"strconv"
	"strings"
)

// A resize redraws Codex's cells but does not repeat the startup commands
// that route wheel input. Remember their state at the exact replay boundary.
// Never retain arbitrary startup output or send it to another view.
type replayPoint struct {
	offset uint64
	modes  wheelModes
}

type wheelModes struct {
	alternate bool
	tracking  int
	encoding  int
}

func (m wheelModes) setup() []byte {
	var out []byte
	if m.alternate {
		out = append(out, "\x1b[?1049h"...)
	}
	for _, mode := range []int{m.tracking, m.encoding} {
		if mode != 0 {
			out = append(out, "\x1b[?"...)
			out = strconv.AppendInt(out, int64(mode), 10)
			out = append(out, 'h')
		}
	}
	return out
}

type replayTracker struct {
	current wheelModes
	last    replayPoint
	// A control sequence can straddle PTY reads. Bound the partial
	// sequence even when a child never emits a final byte.
	pending [64]byte
	n       int
}

func (r *replayTracker) feed(data []byte, offset uint64) {
	for i, b := range data {
		switch {
		case b == '\x1b':
			r.n = 1
			r.pending[0] = b
		case r.n == 0:
			continue
		case r.n == 1 && b != '[':
			if b == 'c' { // Full terminal reset.
				r.current = wheelModes{}
			}
			r.n = 0
		case r.n == len(r.pending):
			r.n = 0
		default:
			r.pending[r.n] = b
			r.n++
			if r.n > 2 && b >= 0x40 && b <= 0x7e {
				r.control(r.pending[:r.n], offset+uint64(i)+1)
				r.n = 0
			}
		}
	}
}

func (r *replayTracker) control(seq []byte, end uint64) {
	if string(seq) == frameEnd {
		r.last = replayPoint{offset: end, modes: r.current}
		return
	}
	final := seq[len(seq)-1]
	if len(seq) < 5 || seq[2] != '?' || (final != 'h' && final != 'l') {
		return
	}
	for param := range strings.SplitSeq(string(seq[3:len(seq)-1]), ";") {
		mode, err := strconv.Atoi(param)
		if err != nil {
			continue
		}
		value := mode
		if final == 'l' {
			value = 0
		}
		switch mode {
		case 1049:
			r.current.alternate = final == 'h'
		case 1000, 1002, 1003:
			r.current.tracking = value
		case 1005, 1006, 1015, 1016:
			r.current.encoding = value
		}
	}
}
