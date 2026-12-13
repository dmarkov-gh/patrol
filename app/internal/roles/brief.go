package roles

import (
	"maps"
	"slices"
	"strings"

	"patrol/internal/features"
)

// Brief is the block a session's first prompt shows: one line per patrol group the row runs, its bare groups, its run
// output, then what only the user's tap does. An empty row prints only the last part.
func (t *Table) Brief(r *Row) string {
	var b strings.Builder

	groups, whole := map[string][]string{}, []string(nil)

	for _, v := range r.Verbs {
		words, optional := verbWords(v)
		if len(words) == 1 {
			whole = append(whole, v)

			continue
		}

		rest := strings.Join(words[1:], " ")
		if optional {
			rest += " [ARG]"
		}

		groups[words[0]] = append(groups[words[0]], rest)
	}

	if len(groups) > 0 || len(whole) > 0 || len(r.Groups) > 0 {
		b.WriteString("Your patrol commands:\n")
	}

	for _, g := range slices.Sorted(maps.Keys(groups)) {
		b.WriteString("- " + g + ": " + strings.Join(sortedSet(groups[g]), ", ") + "\n")
	}

	if whole = sortedSet(whole); len(whole) > 0 {
		b.WriteString("- whole commands, any arguments: " + strings.Join(whole, ", ") + "\n")
	}

	if g := sortedSet(r.Groups); len(g) > 0 {
		b.WriteString("- group alone, no subcommand: " + strings.Join(g, ", ") + "\n")
	}

	outputBrief(&b, r.Outputs)
	userBrief(&b, t.PageControls())

	return b.String()
}

// outputBrief writes the line of what an area run may return, nothing without outputs.
func outputBrief(b *strings.Builder, outputs []string) {
	if len(outputs) == 0 {
		return
	}

	names := slices.Clone(outputs)
	if i := slices.Index(names, features.OutputMessageFiles); i >= 0 {
		names[i] += " (a message run files issues, jobs and instructions)"
	}

	b.WriteString("Your run output: " + strings.Join(names, ", ") + "\n")
}

// userBrief writes the list of what only the user's tap does.
func userBrief(b *strings.Builder, pages []string) {
	b.WriteString("Only the user's taps, never yours:\n")

	taps := append(userTaps(), pages...)
	slices.Sort(taps)
	b.WriteString("- page commands: " + strings.Join(slices.Compact(taps), ", ") + "\n")

	verbs := UserVerbs()
	for _, g := range slices.Sorted(maps.Keys(verbs)) {
		words := strings.Fields(verbs[g])
		slices.Sort(words)
		b.WriteString("- " + g + ": " + strings.Join(words, ", ") + "\n")
	}
}
