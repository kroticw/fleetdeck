package chathub

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxIndexedFiles = 20000
	maxReturnedHits = 50
	fileCacheTTL    = 15 * time.Second
)

type cachedFiles struct {
	at    time.Time
	files []string
}

// FileIndex caches worktree file lists briefly for fast @file autocomplete.
type FileIndex struct {
	mu    sync.Mutex
	cache map[string]cachedFiles
}

func NewFileIndex() *FileIndex {
	return &FileIndex{
		cache: make(map[string]cachedFiles),
	}
}

// Search lists up to 50 repository-relative file paths under dir matching query.
func (fi *FileIndex) Search(ctx context.Context, dir, query string) ([]string, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, os.ErrInvalid
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, os.ErrNotExist
	}
	files := fi.listAll(ctx, filepath.Clean(dir))
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		limit := min(len(files), maxReturnedHits)
		return slices.Clone(files[:limit]), nil
	}
	var basePrefix, pathPrefix, substring []string
	for _, f := range files {
		lf := strings.ToLower(f)
		base := filepath.Base(lf)
		switch {
		case strings.HasPrefix(base, q):
			basePrefix = append(basePrefix, f)
		case strings.HasPrefix(lf, q):
			pathPrefix = append(pathPrefix, f)
		case strings.Contains(lf, q):
			substring = append(substring, f)
		}
		if len(basePrefix) >= maxReturnedHits {
			break
		}
	}
	out := make([]string, 0, maxReturnedHits)
	for _, group := range [][]string{basePrefix, pathPrefix, substring} {
		for _, item := range group {
			if len(out) >= maxReturnedHits {
				return out, nil
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func (fi *FileIndex) listAll(ctx context.Context, dir string) []string {
	fi.mu.Lock()
	if hit, ok := fi.cache[dir]; ok && time.Since(hit.at) < fileCacheTTL {
		out := hit.files
		fi.mu.Unlock()
		return out
	}
	fi.mu.Unlock()

	files := gitListFiles(ctx, dir)
	if files == nil {
		files = walkShallowFiles(dir)
	}
	slices.Sort(files)

	fi.mu.Lock()
	fi.cache[dir] = cachedFiles{at: time.Now(), files: files}
	fi.mu.Unlock()
	return files
}

func gitListFiles(ctx context.Context, dir string) []string {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(runCtx, "git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil
	}
	var files []string
	for raw := range bytes.SplitSeq(out, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		p := filepath.ToSlash(string(raw))
		if isSafeRelPath(p) {
			files = append(files, p)
			if len(files) >= maxIndexedFiles {
				break
			}
		}
	}
	return files
}

var homeProtectedDirs = map[string]bool{
	"Applications": true,
	"Desktop":      true,
	"Documents":    true,
	"Downloads":    true,
	"Library":      true,
	"Movies":       true,
	"Music":        true,
	"Pictures":     true,
	"Public":       true,
	"Trash":        true,
}

func walkShallowFiles(root string) []string {
	cleanRoot := filepath.Clean(root)
	home, _ := os.UserHomeDir()
	isHome := home != "" && filepath.Clean(home) == cleanRoot
	maxDepth := 4
	if isHome {
		maxDepth = 2
	}

	var files []string
	_ = filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rErr := filepath.Rel(cleanRoot, path)
		if rErr != nil || rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if isHome && !strings.Contains(slash, "/") && homeProtectedDirs[name] {
				return filepath.SkipDir
			}
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == ".build" || strings.Count(slash, "/") >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if isSafeRelPath(slash) {
			files = append(files, slash)
			if len(files) >= maxIndexedFiles {
				return fs.SkipAll
			}
		}
		return nil
	})
	return files
}

func isSafeRelPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || p == ".." || strings.Contains(p, "/../") {
		return false
	}
	if strings.HasPrefix(p, ".git/") || p == ".git" {
		return false
	}
	return true
}
