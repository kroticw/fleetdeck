package main

/*
#include <stdlib.h>
#include "liveterminal_darwin.h"
#include "nativereview_darwin.h"
#include "testhelpers_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

// reviewProbe is what the native review sheet did in a window never put on
// screen, with no panel behind its address: what it showed after each step,
// and what was left alive once taken down.
type reviewProbe struct {
	states map[string]string
	// leftBy is the sheets left alive by each thing the window does to one,
	// done to a sheet of its own and counted alone.
	leftBy map[string]int
	// left and terminalsLeft: sheets and live terminals alive after a review
	// with its card's session docked, and twenty more made and taken down,
	// and the run loop turned.
	left, terminalsLeft int
}

// probeReviewHead and probeReviewBase are the canned review's commits.
const (
	probeReviewHead = "1111111111111111111111111111111111111111"
	probeReviewBase = "2222222222222222222222222222222222222222"
)

// probeReviewJSON is a review of T-7 (probeCardSnapshot's card): a renamed
// file with one hunk, a comment sent on its added line and answered, a draft
// on the next, a comment whose file is gone, and a new file far longer than
// the sheet, whose lines are made only as they come into sight.
func probeReviewJSON() string {
	type line struct {
		Kind string `json:"kind"`
		Old  int    `json:"old"`
		New  int    `json:"new"`
		Text string `json:"text"`
	}
	long := make([]line, 0, 600)
	for n := 1; n <= 600; n++ {
		long = append(long, line{Kind: "+", New: n, Text: fmt.Sprintf("const line%d = %d;", n, n)})
	}
	anchor := func(path string, n int, text string) map[string]any {
		return map[string]any{"commit": probeReviewHead, "path": path, "side": "new", "start": n, "end": n, "text": []string{text}}
	}
	review := map[string]any{
		"workdir": "/w/t7", "head": probeReviewHead, "base": map[string]any{"ref": "master", "commit": probeReviewBase},
		"files": []any{
			map[string]any{"oldPath": "a/old.go", "newPath": "a/new.go", "hunks": []any{map[string]any{
				"oldStart": 10, "oldCount": 3, "newStart": 10, "newCount": 4,
				"lines": []line{{" ", 10, 10, "func f() {"}, {"-", 11, 0, "\treturn 1"}, {"+", 0, 11, "\treturn 2"}, {"+", 0, 12, "\t// two"}, {" ", 12, 13, "}"}},
			}}},
			map[string]any{"oldPath": "", "newPath": "web/big.js", "hunks": []any{map[string]any{
				"oldStart": 0, "oldCount": 0, "newStart": 1, "newCount": 600, "lines": long,
			}}},
		},
		"uncommitted": []string{"notes.txt"},
		"comments": []any{
			map[string]any{"id": "c1", "round": 1, "anchor": anchor("a/new.go", 11, "\treturn 2"), "body": "why two?",
				"position": map[string]any{"path": "a/new.go", "start": 11, "end": 11, "state": "in_place"}},
			map[string]any{"id": "c2", "round": 0, "anchor": anchor("a/new.go", 12, "\t// two"), "body": "drop the comment",
				"position": map[string]any{"path": "a/new.go", "start": 12, "end": 12, "state": "in_place"}},
			map[string]any{"id": "c3", "round": 1, "anchor": anchor("gone.go", 3, "x := 1"), "body": "this file?",
				"position": map[string]any{"path": "gone.go", "start": 3, "end": 3, "state": "file_gone"}},
		},
		"replies": []any{map[string]any{"id": "c1", "status": "fixed", "commit": "abc1234", "text": "made it 2 on purpose", "parsed": true}},
		"rounds":  []any{map[string]any{"n": 1, "sent": "2026-12-01 10:00", "head": probeReviewHead}},
		"rev":     3,
	}
	text, err := json.Marshal(review)
	if err != nil {
		panic(err)
	}
	return string(text)
}

// probeNativeReviewForTest runs the review sheet through what the window does
// to it, in f's sheet view, shown. Main thread only.
func probeNativeReviewForTest(f *frame) reviewProbe {
	out := reviewProbe{states: map[string]string{}, leftBy: map[string]int{}}
	const page = "http://127.0.0.1:1/?fleet=work"
	f.showSheet(true)
	defer f.showSheet(false)
	run := func(p *surface, command string) string {
		c := C.CString(command)
		defer C.free(unsafe.Pointer(c))
		return C.GoString(C.fd_test_native_review_run(p.p, c))
	}
	reviewJSON := probeReviewJSON()
	for _, step := range []struct {
		name string
		do   func(*surface)
	}{
		{"made", func(*surface) {}},
		{"loaded", func(p *surface) { p.load(page) }},
		{"reviewed", func(p *surface) {
			p.load(page)
			run(p, "snapshot:"+probeCardSnapshot)
			run(p, "review:"+reviewJSON)
			C.fd_test_turn_run_loop(0.1)
		}},
		{"themed", func(p *surface) { p.send(map[string]any{"type": "theme", "choice": "dark"}) }},
		{"focused", func(p *surface) {
			p.load(page)
			p.focus()
			C.fd_test_turn_run_loop(0.1)
		}},
	} {
		before := int(C.fd_native_review_live())
		p := newNativeReview(f.sheet(), 1, "/b/active/T-7.md", "", "")
		step.do(p)
		p.close()
		C.fd_test_turn_run_loop(0.2)
		out.leftBy[step.name] = int(C.fd_native_review_live()) - before
	}

	before := int(C.fd_native_review_live())
	terminals := int(C.fd_live_terminals())
	// A tall sheet, so the first file's rows are in sight under what the
	// review says above the diff, and the long file's are still not all.
	widths := panelWidths{Orchestrator: 368, Sessions: 348}
	f.layout(layoutFor(1512, 2400, widths))
	defer f.layout(layoutFor(1512, 982, widths))
	r := newNativeReview(f.sheet(), 1, "/b/active/T-7.md", "/d/report.md", "light")
	out.states["made"] = run(r, "")
	r.load(page)
	r.focus()
	run(r, "snapshot:"+probeCardSnapshot)
	out.states["reviewed"] = run(r, "review:"+reviewJSON)
	C.fd_test_turn_run_loop(0.3)
	out.states["laid out"] = run(r, "")
	out.states["chat escape"] = run(r, "chat-escape")
	out.states["dragged"] = run(r, "drag:a/new.go:10:13")
	C.fd_test_turn_run_loop(0.1)
	out.states["form shown"] = run(r, "")
	out.states["failed add"] = run(r, "failadd:a/new.go:11:keep these words")
	out.states["font"] = run(r, "font:1")
	run(r, "font:0")
	r.focus()
	out.states["escape"] = run(r, "escape")
	r.close()

	for round := 0; round < 20; round++ {
		p := newNativeReview(f.sheet(), round, "/b/active/T-7.md", "", "dark")
		p.load(page)
		run(p, "snapshot:"+probeCardSnapshot)
		run(p, "review:"+reviewJSON)
		p.close()
	}
	C.fd_test_turn_run_loop(0.3)
	out.left = int(C.fd_native_review_live()) - before
	out.terminalsLeft = int(C.fd_live_terminals()) - terminals
	return out
}
