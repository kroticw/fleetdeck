package board

import (
	"crypto/sha256"
	"errors"
	"os"

	"github.com/kroticw/fleetdeck/internal/executor"
	"gopkg.in/yaml.v3"
)

type Owner struct{ Executor, Session string }
type OwnerRevision struct {
	Owner
	Hash                      [32]byte
	ID, Stage, Repo, Worktree string
}

func ReadOwner(path string) (OwnerRevision, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return OwnerRevision{}, err
	}
	c, err := ParseCard(path)
	if err != nil {
		return OwnerRevision{}, err
	}
	if c.ParseError != "" {
		return OwnerRevision{}, errors.New(c.ParseError)
	}
	return OwnerRevision{Owner: Owner{c.Executor, c.Session}, Hash: sha256.Sum256(raw), ID: c.ID, Stage: c.Stage, Repo: c.Repo, Worktree: c.Worktree}, nil
}

// TransferOwner changes the pair together, outside the general field PATCH.
// The revision also covers edits to the log made during the preview.
func TransferOwner(path string, expected OwnerRevision, next Owner) error {
	fieldMu.Lock()
	defer fieldMu.Unlock()
	current, err := ReadOwner(path)
	if err != nil {
		return err
	}
	if current != expected {
		return ErrStale
	}
	id, err := executor.ParseID(next.Executor)
	if err != nil || next.Executor == "" {
		return executor.ErrUnknownExecutor
	}
	switch current.Stage {
	case "new":
		if next.Session != "" || current.Session != "" {
			return ErrStale
		}
	case "active", "blocked", "review":
		owner, _, e := executor.ParseKey(next.Session)
		if e != nil || id != owner || current.Session == "" || current.Session == next.Session {
			return executor.ErrInvalidKey
		}
	default:
		return ErrStale
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return ErrStale
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if sha256.Sum256(raw) != expected.Hash {
		return ErrStale
	}
	out, err := substituteField(raw, "executor", next.Executor)
	if errors.Is(err, ErrNoSuchField) {
		out, err = insertField(raw, "executor", next.Executor)
	}
	if err != nil {
		return err
	}
	if next.Session != "" {
		out, err = writeFrontmatterField(out, "session", next.Session)
		if err != nil {
			return err
		}
	}
	// The reader accepts more YAML forms than the line editor can patch.
	// Refuse a broken or ineffective edit before replacing the original.
	m := frontmatterRe.FindSubmatch(out)
	var fm frontmatter
	if m == nil || yaml.Unmarshal(m[1], &fm) != nil || fm.Executor != next.Executor || fm.Session != next.Session {
		return errors.New("cannot update card owner safely: use one YAML field per line")
	}
	return atomicWrite(path, out, fi.Mode())
}
