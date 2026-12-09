package buildinfo

import (
	"encoding/json"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func TestFromBuildInfoReadsTheCommit(t *testing.T) {
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "24d0c7a657ebdf751972b6963b7039d5f4c10eb5"},
		{Key: "vcs.time", Value: "2026-09-10T19:00:15Z"},
		{Key: "vcs.modified", Value: "true"},
	}}

	var f Fingerprint
	fromBuildInfo(&f, info)

	if f.Revision != "24d0c7a657ebdf751972b6963b7039d5f4c10eb5" {
		t.Errorf("revision = %q", f.Revision)
	}
	if !f.Modified {
		t.Error("modified tree reported as clean")
	}
	want := time.Date(2026, 9, 10, 19, 0, 15, 0, time.UTC)
	if !f.CommitTime.Equal(want) {
		t.Errorf("commit time = %v, want %v", f.CommitTime, want)
	}
}

// A binary built outside a checkout -- or by `go test`, which never stamps
// vcs settings -- has no commit. It must say so by leaving the field empty,
// not by inventing one.
func TestFromBuildInfoWithoutVCSLeavesTheCommitEmpty(t *testing.T) {
	var f Fingerprint
	fromBuildInfo(&f, &debug.BuildInfo{})

	if f.Revision != "" || f.Modified || !f.CommitTime.IsZero() {
		t.Fatalf("invented a commit: %+v", f)
	}
}

// BuiltAt is when the binary was written, never when its commit was made.
// The two diverge exactly in the case this package exists for -- a binary
// built today from yesterday's commit -- and reading one for the other puts a
// second false date on the screen next to the first.
func TestBuiltAtIsTheBinaryFilesTimeNotTheCommitTime(t *testing.T) {
	dir := t.TempDir()
	exe := dir + "/fleetdeck"
	if err := os.WriteFile(exe, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	written := time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(exe, written, written); err != nil {
		t.Fatal(err)
	}

	f := read(exe, &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.time", Value: "2026-09-10T19:00:15Z"},
	}})

	if !f.BuiltAt.Equal(written) {
		t.Errorf("built at = %v, want the file's own time %v", f.BuiltAt, written)
	}
	if f.BuiltAt.Equal(f.CommitTime) {
		t.Error("built-at and commit time are the same value: one was read for the other")
	}
	if f.Executable != exe {
		t.Errorf("executable = %q, want %q", f.Executable, exe)
	}
}

// The version is the one `fleetdeck version` prints -- the release tag the
// build was stamped with, or "dev" -- so the header and the command line can
// never name two different versions of one binary. A person who downloaded the
// app cannot tell a release from a commit hash; the header shows them this.
func TestTheFingerprintCarriesTheVersionTheBinaryReports(t *testing.T) {
	was := versionOf
	t.Cleanup(func() { versionOf = was })
	versionOf = func() string { return "v7.7.7" }

	f := Read()
	if f.Version != "v7.7.7" {
		t.Errorf("version = %q, want the binary's own %q", f.Version, "v7.7.7")
	}
}

// The app reads snapshot.build.version (macos/, Snapshot.swift's Build). The
// field's JSON name is the other half of that agreement, in another language.
func TestTheVersionReachesThePageUnderTheNameTheHeaderReads(t *testing.T) {
	out, err := json.Marshal(Fingerprint{Version: "v7.7.7"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"version":"v7.7.7"`) {
		t.Errorf("the fingerprint marshals as %s, without the \"version\" the header reads", out)
	}
}
