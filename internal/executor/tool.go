package executor

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	MaxCompactDiffLines = 200
	MaxCompactDiffBytes = 32 << 10
	MaxErrorTailLines   = 20
	MaxErrorTailBytes   = 4 << 10
	MaxTargetRunes      = 240
)

var secretPattern = regexp.MustCompile(`(?i)(authorization:\s*(?:(?:bearer|basic|token)\s+)?\S+|bearer\s+\S+|(?:api[_-]?key|password|secret|token)\s*[:=]\s*\S+|sk-[a-zA-Z0-9_-]{12,}|gh[pousr]_[a-zA-Z0-9_]+|-----BEGIN [A-Z ]*PRIVATE KEY-----)`)

// RedactSecrets replaces common credential patterns in single-line or multi-line strings.
func RedactSecrets(text string) string {
	if text == "" {
		return ""
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "PRIVATE KEY-----") {
			lines = append(lines, "[redacted]")
			continue
		}
		lines = append(lines, secretPattern.ReplaceAllString(line, "[redacted]"))
	}
	return strings.Join(lines, "\n")
}

// CleanTarget normalizes a file path relative to cwd (when inside cwd) or trims
// and redacts a command line for compact display in a tool card.
func CleanTarget(cwd, raw string, isPath bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if isPath && cwd != "" && filepath.IsAbs(cwd) && filepath.IsAbs(raw) {
		cleanCWD := filepath.Clean(cwd)
		cleanRaw := filepath.Clean(raw)
		if rel, err := filepath.Rel(cleanCWD, cleanRaw); err == nil && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
			raw = filepath.ToSlash(rel)
		} else {
			raw = filepath.Base(cleanRaw)
		}
	}
	raw = strings.Join(strings.Fields(RedactSecrets(raw)), " ")
	runes := []rune(raw)
	if len(runes) > MaxTargetRunes {
		return string(runes[:MaxTargetRunes-1]) + "…"
	}
	return raw
}

// SummarizeDiff counts added and removed lines in a unified diff or constructs
// a compact diff from oldText -> newText, capping lines and bytes.
func SummarizeDiff(diff string) (compact string, additions, deletions int, truncated bool) {
	if strings.TrimSpace(diff) == "" {
		return "", 0, 0, false
	}
	diff = RedactSecrets(strings.ReplaceAll(diff, "\r\n", "\n"))
	lines := strings.Split(diff, "\n")
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "@@"):
		case strings.HasPrefix(line, "+"):
			additions++
		case strings.HasPrefix(line, "-"):
			deletions++
		}
	}
	if len(lines) > MaxCompactDiffLines {
		lines = lines[:MaxCompactDiffLines]
		truncated = true
	}
	compact = strings.Join(lines, "\n")
	if len(compact) > MaxCompactDiffBytes {
		compact = compact[:MaxCompactDiffBytes]
		truncated = true
	}
	return compact, additions, deletions, truncated
}

// BuildEditDiff renders a compact unified-style patch snippet for oldText -> newText.
func BuildEditDiff(target, oldText, newText string) (compact string, additions, deletions int, truncated bool) {
	if oldText == "" && newText == "" {
		return "", 0, 0, false
	}
	var b strings.Builder
	if target != "" {
		fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", target, target)
	}
	oldLines := splitNonEmpty(oldText)
	newLines := splitNonEmpty(newText)
	fmt.Fprintf(&b, "@@ -%d +%d @@\n", len(oldLines), len(newLines))
	for _, l := range oldLines {
		b.WriteString("-")
		b.WriteString(l)
		b.WriteByte('\n')
	}
	for _, l := range newLines {
		b.WriteString("+")
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return SummarizeDiff(strings.TrimRight(b.String(), "\n"))
}

func splitNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// ExtractErrorTail keeps the last MaxErrorTailLines non-empty lines of an error
// or stderr output, redacted and byte-bounded.
func ExtractErrorTail(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if raw == "" {
		return ""
	}
	raw = RedactSecrets(raw)
	all := strings.Split(raw, "\n")
	var kept []string
	for _, line := range all {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	if len(kept) > MaxErrorTailLines {
		kept = kept[len(kept)-MaxErrorTailLines:]
	}
	out := strings.Join(kept, "\n")
	if len(out) > MaxErrorTailBytes {
		out = out[len(out)-MaxErrorTailBytes:]
	}
	return out
}
