package engine

import (
	"strings"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	textPageLines = "Check on the page:"
	textPageStart = "The page is down until you start it; it stops by itself later:"
	textLivePage  = "Open live page starts it when it is down."
)

// StartLine says how a live page comes up.
func StartLine() string { return flow.Template(textLivePage) }

// StartBlock is the commands that bring up a page that stops by itself.
func StartBlock(commands string) string {
	return flow.Template(textPageStart) + "\n\n```sh\n" + commands + "\n```"
}

// PageList is an ask's list of the groom's page lines, "" for none. base is the page's address the lines link, "" for
// addresses as text; start says how it comes up; code and design give the results, both nil: none are shown.
func PageList(g *tracker.Groom, base, start string, code, design *tracker.Step) string {
	if !g.HasPageLine() {
		return ""
	}

	var b strings.Builder

	if start != "" {
		b.WriteString(start + "\n\n")
	}

	b.WriteString(flow.Template(textPageLines))

	for k := range g.DoneWhen {
		l := &g.DoneWhen[k]
		if l.By != tracker.ByPage {
			continue
		}

		address := "`" + l.Address() + "`"
		if base != "" {
			address = "[" + address + "](" + base + l.Address() + ")"
		}

		b.WriteString("\n- " + listItem(l.Text+" — "+strings.Join(l.Walk(), "; ")) + "\n  - page: " + address)

		if code != nil || design != nil {
			b.WriteString("\n  - coder: " + pageResult(code, l.Text) + "\n  - designer: " + pageResult(design, l.Text))
		}
	}

	return b.String()
}

func pageResult(st *tracker.Step, text string) string {
	if st != nil {
		if c := tracker.PageResult(st.Output.PageChecks, text); c != nil {
			verdict := tracker.PageVerdict(c)
			if !c.Passed {
				verdict = "**" + verdict + "**"
			}

			return verdict + " — " + strings.ReplaceAll(c.Saw, "\n", "\n    ")
		}
	}

	return "no result"
}
