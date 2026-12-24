package antigravity

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kroticw/fleetdeck/internal/userenv"
)

func Executable() string {
	for _, entry := range userenv.Environ() {
		if path, ok := strings.CutPrefix(entry, "PATH="); ok {
			for _, dir := range filepath.SplitList(path) {
				if !filepath.IsAbs(dir) {
					continue
				}
				file := filepath.Join(dir, "agy")
				if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
					return file
				}
			}
		}
	}
	return ""
}

type Model struct {
	ID   string `json:"id"`
	Name string `json:"displayName"`
}

func Models(ctx context.Context, cli string) ([]Model, error) {
	wait, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(wait, cli, "models")
	cmd.Env = userenv.Environ()
	data, err := cmd.Output()
	if err != nil {
		return nil, errors.New("agy models failed. Check Antigravity login and account access")
	}
	var out []Model
	for line := range strings.Lines(string(data)) {
		if id, label, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && id != "" && label != "" {
			out = append(out, Model{ID: id, Name: strings.TrimSpace(label)})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no Antigravity models available. Check agy login")
	}
	return out, nil
}
