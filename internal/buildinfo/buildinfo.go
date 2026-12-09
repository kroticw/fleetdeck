// Package buildinfo says which build of the panel is running: where the
// binary is, which commit it came from and when it was built.
//
// Each field answers its own question, and none of them answers another's:
//
//   - Executable is the path of the running binary. More than one install of
//     fleetdeck can exist on a machine, and "which one is answering on the
//     port" is otherwise a question for a terminal.
//   - Revision, Modified and CommitTime come from the vcs settings `go build`
//     stamps into every binary built inside a checkout. Modified is kept, not
//     hidden: it is what says a revision label does not describe the contents.
//     An untracked file is enough to set it, so it is shown as a note beside
//     the revision and never used as a trigger.
//   - BuiltAt is when the binary file was written. It is not CommitTime: a
//     binary built today from yesterday's commit carries yesterday's commit
//     time, and that divergence is the very thing worth seeing.
//   - Version is what `fleetdeck version` prints: the release tag the build was
//     stamped with, or "dev". It is the one field a person who downloaded the
//     app can read; a commit hash tells them nothing.
package buildinfo

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/kroticw/fleetdeck/internal/version"
)

// versionOf is internal/version's answer, behind a variable so a test can
// stand a release tag in for the "dev" every test binary is built with.
var versionOf = version.String

// Fingerprint describes the running build. Zero-valued fields mean "not
// known", never "false" or "none": a binary built outside a checkout has no
// revision to report, and says so by leaving it empty.
type Fingerprint struct {
	Version    string    `json:"version,omitempty"`
	Executable string    `json:"executable,omitempty"`
	Revision   string    `json:"revision,omitempty"`
	Modified   bool      `json:"modified,omitempty"`
	CommitTime time.Time `json:"commitTime,omitzero"`
	BuiltAt    time.Time `json:"builtAt,omitzero"`
	// Owner is the PID of the fleetdeck window that started this panel, which
	// the panel does not outlive; 0 for a panel started any other way, from a
	// terminal say. Not about the build, strictly -- it sits beside Executable
	// as the other half of "which panel is this".
	Owner int `json:"owner,omitempty"`
}

// Executable is the path of the running binary, or "" when it cannot be found.
func Executable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		// A symlink in PATH points at an install somewhere else, and that
		// somewhere else is what the operator needs to know.
		return resolved
	}
	return exe
}

// Read fingerprints the running binary.
func Read() Fingerprint {
	info, _ := debug.ReadBuildInfo()
	f := read(Executable(), info)
	f.Version = versionOf()
	return f
}

func read(exe string, info *debug.BuildInfo) Fingerprint {
	f := Fingerprint{Executable: exe}
	if info != nil {
		fromBuildInfo(&f, info)
	}
	if exe != "" {
		if st, err := os.Stat(exe); err == nil {
			f.BuiltAt = st.ModTime()
		}
	}
	return f
}

func fromBuildInfo(f *Fingerprint, info *debug.BuildInfo) {
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			f.Revision = s.Value
		case "vcs.modified":
			f.Modified = s.Value == "true"
		case "vcs.time":
			if at, err := time.Parse(time.RFC3339, s.Value); err == nil {
				f.CommitTime = at
			}
		}
	}
}
