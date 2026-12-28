package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// ErrCardBlockedByDeps refuses starting work on a card while one or more of
	// its depends_on cards have not reached stage done.
	ErrCardBlockedByDeps = errors.New("card is blocked by unfinished dependencies")
	// ErrDependencyCycle refuses a depends_on graph containing a self-edge or cycle.
	ErrDependencyCycle = errors.New("card dependencies contain a cycle")
	// ErrUnknownDependency refuses a depends_on reference to a missing card ID.
	ErrUnknownDependency = errors.New("depends_on references an unknown card")

	cardIDPattern = regexp.MustCompile(`^T-(?:\d{3}|[1-9]\d{3,})$`)
)

type dependsField []string

func (d *dependsField) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		ids, err := ParseDependsOn(value.Value)
		if err != nil {
			return err
		}
		*d = ids
		return nil
	case yaml.SequenceNode:
		var raw []string
		if err := value.Decode(&raw); err != nil {
			return err
		}
		ids, err := ParseDependsOn(strings.Join(raw, ","))
		if err != nil {
			return err
		}
		*d = ids
		return nil
	default:
		return errors.New("depends_on must be a comma-separated list of card IDs")
	}
}

// ParseDependsOn parses a flat comma-separated list of T-NNN card IDs, preserving
// first-seen order and deduplicating repeats.
func ParseDependsOn(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "[")
	raw = strings.TrimSuffix(raw, "]")
	if raw == "" {
		return nil, nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		id := strings.TrimSpace(strings.Trim(part, `"'`))
		if id == "" {
			continue
		}
		if !cardIDPattern.MatchString(id) {
			return nil, fmt.Errorf("invalid dependency card ID %q (expected T-NNN)", id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// FormatDependsOn renders canonical single-line frontmatter syntax readable by
// both Go yaml.v3 and validate_cards.py without PyYAML.
func FormatDependsOn(ids []string) string {
	var clean []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(clean, id) {
			clean = append(clean, id)
		}
	}
	return strings.Join(clean, ", ")
}

// ResolveBlockedBy populates BlockedBy on every card whose DependsOn names a
// card that is missing or not in stage "done".
func ResolveBlockedBy(cards []Card) {
	doneSet := make(map[string]bool, len(cards))
	for _, c := range cards {
		if c.ParseError == "" && c.ID != "" && c.Stage == "done" {
			doneSet[c.ID] = true
		}
	}
	for i := range cards {
		if len(cards[i].DependsOn) == 0 {
			cards[i].BlockedBy = nil
			continue
		}
		var blockers []string
		for _, dep := range cards[i].DependsOn {
			if !doneSet[dep] {
				blockers = append(blockers, dep)
			}
		}
		cards[i].BlockedBy = blockers
	}
}

// ValidateDAG verifies that all referenced dependencies exist among cards and
// that the dependency graph contains no self-dependencies or cycles.
func ValidateDAG(cards []Card) error {
	adj := make(map[string][]string, len(cards))
	known := make(map[string]bool, len(cards))
	for _, c := range cards {
		if c.ParseError != "" || c.ID == "" {
			continue
		}
		known[c.ID] = true
		adj[c.ID] = c.DependsOn
	}
	for id, deps := range adj {
		for _, dep := range deps {
			if dep == id {
				return fmt.Errorf("%w: %s depends on itself", ErrDependencyCycle, id)
			}
			if !known[dep] {
				return fmt.Errorf("%w: %s -> %s", ErrUnknownDependency, id, dep)
			}
		}
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(adj))
	var stack []string

	var dfs func(u string) error
	dfs = func(u string) error {
		color[u] = visiting
		stack = append(stack, u)
		for _, v := range adj[u] {
			switch color[v] {
			case visiting:
				idx := slices.Index(stack, v)
				cycle := append(slices.Clone(stack[max(0, idx):]), v)
				return fmt.Errorf("%w: %s", ErrDependencyCycle, strings.Join(cycle, " -> "))
			case unvisited:
				if err := dfs(v); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = visited
		return nil
	}

	ids := make([]string, 0, len(adj))
	for id := range adj {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if color[id] == unvisited {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckCardUnblocked verifies against boardDir that card has no unfinished
// depends_on blockers. When cardPath is outside a standard board/cards layout,
// only self-dependencies can block it.
func CheckCardUnblocked(card Card) error {
	if len(card.DependsOn) == 0 {
		return nil
	}
	for _, dep := range card.DependsOn {
		if dep == card.ID && card.ID != "" {
			return fmt.Errorf("%w: %s", ErrDependencyCycle, card.ID)
		}
	}
	cardsDir := filepath.Dir(card.Path)
	if filepath.Base(cardsDir) != "cards" {
		return nil
	}
	boardDir := filepath.Dir(cardsDir)
	cards, err := Scan(boardDir)
	if err != nil {
		return err
	}
	doneSet := make(map[string]bool, len(cards))
	for _, c := range cards {
		if c.ParseError == "" && c.ID != "" && c.Stage == "done" {
			doneSet[c.ID] = true
		}
	}
	var blockers []string
	for _, dep := range card.DependsOn {
		if !doneSet[dep] {
			blockers = append(blockers, dep)
		}
	}
	if len(blockers) > 0 {
		return fmt.Errorf("%w: %s waits on %s", ErrCardBlockedByDeps, card.ID, strings.Join(blockers, ", "))
	}
	return nil
}

// SetDependencies validates the proposed dependency list against the full board
// DAG and writes depends_on to cardPath.
func SetDependencies(boardDir, cardPath string, deps []string, expect *string) error {
	parsed, err := ParseDependsOn(strings.Join(deps, ","))
	if err != nil {
		return err
	}
	cards, err := Scan(boardDir)
	if err != nil {
		return err
	}
	cleanPath := filepath.Clean(cardPath)
	found := false
	for i := range cards {
		if filepath.Clean(cards[i].Path) == cleanPath {
			cards[i].DependsOn = parsed
			found = true
			break
		}
	}
	if !found {
		return os.ErrNotExist
	}
	if err := ValidateDAG(cards); err != nil {
		return err
	}
	return SetField(cardPath, "depends_on", FormatDependsOn(parsed), expect)
}
