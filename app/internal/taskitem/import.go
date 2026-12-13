package taskitem

import (
	"regexp"
	"strings"
)

const heading = "## Next"

var (
	checkbox = regexp.MustCompile(`^- \[([ xX])\] ?(.*)$`)
	// rolloutLine is a `rollout: <env> <service>[ (<part>)] — <signals>` item text.
	rolloutLine = regexp.MustCompile(`^rollout:\s*([a-z][a-z0-9-]*) ([A-Za-z0-9._-]+)\b(?: \(([A-Za-z0-9._-]+)\))?(.*)$`)
)

// Import takes the `## Next` section out of a card's prose: its items, and the prose without the section. A
// `- [ ]` line is an open item, `- [x]` one planner closed; indented and other plain lines join the item before them.
func Import(prose string) (items []Item, rest string) {
	var before, section, after strings.Builder

	in, seen := false, false

	for line := range strings.Lines(prose) {
		bare := strings.TrimRight(line, "\r\n")

		switch {
		case !seen && bare == heading:
			in, seen = true, true

			continue
		case in && strings.HasPrefix(bare, "## "):
			in = false
		}

		switch {
		case in:
			section.WriteString(line)
		case seen:
			after.WriteString(line)
		default:
			before.WriteString(line)
		}
	}

	if !seen {
		return nil, prose
	}

	return parse(section.String()), before.String() + after.String()
}

func parse(section string) []Item {
	var items []Item

	for line := range strings.Lines(section) {
		line = strings.TrimRight(line, "\r\n")

		if strings.TrimSpace(line) == "" {
			continue
		}

		if m := checkbox.FindStringSubmatch(line); m != nil {
			items = append(items, itemOf(strings.Join(strings.Fields(m[2]), " "), m[1] != " "))

			continue
		}

		text := strings.Join(strings.Fields(line), " ")

		switch {
		case len(items) > 0:
			last := &items[len(items)-1]

			last.Text = strings.TrimSpace(last.Text + " " + text)
		case !placeholder(text):
			items = append(items, itemOf(text, false))
		}
	}

	return items
}

// placeholder is a template line like `<parts, in order>`.
func placeholder(text string) bool {
	return strings.HasPrefix(text, "<") && strings.HasSuffix(text, ">")
}

func itemOf(text string, ticked bool) Item {
	it := Item{Kind: KindPlain, Text: text, State: StateOpen}

	if ticked {
		it.State, it.ClosedBy = StateDone, ByPlanner
	}

	if m := rolloutLine.FindStringSubmatch(text); m != nil {
		it.Kind, it.Env, it.Service, it.Part = KindRollout, m[1], m[2], m[3]
		it.Text = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(m[4]), "—-:"))
	}

	return it
}
