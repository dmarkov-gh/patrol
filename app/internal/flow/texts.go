package flow

import (
	"bufio"
	"context"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

var (
	// ErrNoResult is a step answer its step cannot use.
	ErrNoResult = errors.New("no valid result")
	ErrFlight   = errors.New("a step patrol runs itself is open")
)

// TreeConflict is the tree of a checkout whose index holds unmerged files.
const TreeConflict = "conflict"

// Texts are the team language, the writing guide text, the user guide text per profile and the user's shell.
type Texts struct {
	Team, Guide, Shell string
	User               map[string]string
}

// GuideBlock is the writing guide's text for an editor prompt, "" without one.
func GuideBlock(guide string) string {
	if strings.TrimSpace(guide) == "" {
		return ""
	}

	return "Writing guide; apply it over your rules:\n<guide>\n" + strings.TrimSpace(guide) + "\n</guide>\n"
}

// LastEnded is the newest ended step named step, of any name for "", nil for none.
func LastEnded(steps []tracker.Step, step string) *tracker.Step {
	for k := range slices.Backward(steps) {
		if (step == "" || steps[k].Step == step) && steps[k].Ended != 0 {
			return &steps[k]
		}
	}

	return nil
}

// LastCode is the newest done code step, nil for none.
func LastCode(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if steps[k].Step == tracker.StepCode && steps[k].Result == tracker.ResDone {
			return &steps[k]
		}
	}

	return nil
}

// NewestOpen is the newest step not ended, nil for none.
func NewestOpen(steps []tracker.Step) *tracker.Step {
	for k := range slices.Backward(steps) {
		if steps[k].Ended == 0 {
			return &steps[k]
		}
	}

	return nil
}

// Count counts the steps named step that ended with result.
func Count(steps []tracker.Step, step, result string) int {
	n := 0

	for k := range steps {
		if steps[k].Step == step && steps[k].Result == result {
			n++
		}
	}

	return n
}

// BackToWork closes the asks of an item not in working and puts it back there.
func BackToWork(ctx context.Context, t *tracker.Store, i *tracker.Item) error {
	if i.State == tracker.StateWorking {
		return nil
	}

	if err := t.CloseAsks(ctx, i.ID); err != nil {
		return err
	}

	return t.SetState(ctx, i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{})
}

// StepWords is a step id as words: team-review reads "team review".
func StepWords(step string) string {
	return strings.ReplaceAll(step, "-", " ")
}

// NonEmpty are the lines that are not empty.
func NonEmpty(lines string) []string {
	var out []string

	for p := range strings.SplitSeq(lines, "\n") {
		if p != "" {
			out = append(out, p)
		}
	}

	return out
}

// NulNames are the names in untrimmed -z output.
func NulNames(out string) []string {
	var names []string

	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			names = append(names, p)
		}
	}

	return names
}

// PatchID drops what a main commit outside the change moves: blob ids and hunk positions, so an answered Land holds.
func PatchID(diff string) string {
	var b strings.Builder

	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "index "):
			continue
		case strings.HasPrefix(line, "@@ "):
			line = "@@"
		}

		b.WriteString(line)
		b.WriteByte('\n')
	}

	return b.String()
}

// The marks are zero width: the page draws a phrase between them as the ask's template, not the agent's text.
const (
	TemplateMark = "\xe2\x81\xa3" // U+2063
	LeadMark     = "\xe2\x81\xa4" // U+2064
)

// Template marks s as a section label of the ask.
func Template(s string) string { return TemplateMark + s + TemplateMark }

// Lead marks s as the ask's opening sentence.
func Lead(s string) string { return LeadMark + s + LeadMark }

// ruleNames are the targets a Makefile line makes a rule for; none for a recipe, comment or variable.
func ruleNames(line string) iter.Seq[string] {
	if line == "" || line[0] == '\t' || line[0] == '#' {
		return func(func(string) bool) {}
	}

	head, rest, ok := strings.Cut(line, ":")
	if !ok || strings.HasPrefix(rest, "=") || strings.ContainsAny(head, "=$") {
		return func(func(string) bool) {}
	}

	return strings.FieldsSeq(head)
}

// MakefileTargets are those of targets the worktree's Makefile defines as a rule.
func MakefileTargets(wt string, targets []string) []string {
	if wt == "" || len(targets) == 0 {
		return nil
	}

	f, err := os.Open(filepath.Join(wt, "Makefile"))
	if err != nil {
		return nil
	}
	defer f.Close()

	rules := map[string]bool{}

	for sc := bufio.NewScanner(f); sc.Scan(); {
		for name := range ruleNames(sc.Text()) {
			rules[name] = true
		}
	}

	return slices.DeleteFunc(slices.Clone(targets), func(t string) bool { return !rules[t] })
}
