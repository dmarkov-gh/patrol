package cli

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxHeadingRunes = 40

var (
	jiraBullet   = regexp.MustCompile(`^([-*+]|\d+[.)])\s+`)
	jiraMDLink   = regexp.MustCompile(`\[[^\]]*\]\(https?://[^)\s]+\)`)
	jiraBareLink = regexp.MustCompile(`https?://[^\s)\]]+`)
)

// jiraHeading names the block a line opens; unknown is true for a block-like line no rule allows.
func jiraHeading(line string, blocks []string) (name string, unknown, ok bool) {
	if line == "" || line[0] == ' ' || line[0] == '\t' || jiraBullet.MatchString(line) {
		return "", false, false
	}

	bare := strings.Trim(line, "*_ ")
	marked := strings.HasPrefix(line, "#") || strings.HasSuffix(bare, ":") ||
		(strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**"))
	text := strings.TrimSpace(strings.Trim(line, "#*_ :"))

	if !marked || text == "" {
		return "", false, false
	}

	for _, b := range blocks {
		if strings.EqualFold(text, b) {
			return b, false, true
		}
	}

	if strings.HasPrefix(line, "#") || utf8.RuneCountInString(text) <= maxHeadingRunes {
		return text, true, true
	}

	return "", false, false
}

func jiraLinks(line string) int {
	return len(jiraMDLink.FindAllString(line, -1)) + len(jiraBareLink.FindAllString(jiraMDLink.ReplaceAllString(line, ""), -1))
}

func jiraItemText(line string) string {
	t := strings.TrimSpace(jiraBullet.ReplaceAllString(strings.TrimSpace(line), ""))

	return strings.ToLower(strings.TrimRight(t, ". "))
}

// jiraDescFault says what a Jira description breaks of the form `.claude/skills/task-start/jira.md` sets, its blocks
// named as in blocks; "" when it keeps it.
func jiraDescFault(desc string, blocks []string) string {
	body := map[string][]string{}
	why := blocks[0]

	var (
		cur, last = "", -1
		fence     bool
	)

	for raw := range strings.SplitSeq(desc, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trim := strings.TrimSpace(line)

		if strings.HasPrefix(trim, "```") {
			if cur != why {
				return fmt.Sprintf("a code block belongs only in %q, right after its text", why)
			}

			fence = !fence

			body[cur] = append(body[cur], line)

			continue
		}

		if fence {
			body[cur] = append(body[cur], line)

			continue
		}

		name, unknown, ok := jiraHeading(line, blocks)

		switch {
		case ok && unknown:
			return fmt.Sprintf("block %q is not allowed; the blocks are %s", name, strings.Join(blocks, ", "))
		case ok:
			i := slices.Index(blocks, name)
			if i <= last {
				return fmt.Sprintf("block %q is repeated or out of order; the order is %s", name, strings.Join(blocks, ", "))
			}

			cur, last = name, i
		case trim == "":
		case cur == "":
			return fmt.Sprintf("the description starts with %q, not text", why+":")
		default:
			body[cur] = append(body[cur], line)
		}
	}

	if fence {
		return "a code block is not closed"
	}

	return jiraBodyFault(body, blocks)
}

func jiraBodyFault(body map[string][]string, blocks []string) string {
	why, todo, extra, touch := blocks[0], blocks[1], blocks[2], blocks[3]

	for _, b := range []string{why, touch} {
		if len(body[b]) == 0 {
			return fmt.Sprintf("block %q is required and holds text", b+":")
		}
	}

	told := map[string]bool{}
	for _, l := range body[why] {
		told[jiraItemText(l)] = true
	}

	for _, b := range []string{todo, extra} {
		for _, l := range body[b] {
			if !jiraBullet.MatchString(strings.TrimSpace(l)) {
				return fmt.Sprintf("%q holds a paragraph %q; write each point as one bullet, nested only by indent under its parent", b, jiraClip(l))
			}

			if b == todo && told[jiraItemText(l)] {
				return fmt.Sprintf("%q retells %q: %q", b, why, jiraClip(l))
			}
		}
	}

	for _, l := range body[touch] {
		if !jiraBullet.MatchString(l) || jiraLinks(l) != 1 {
			return fmt.Sprintf("%q takes one repo link per bullet: %q", touch, jiraClip(l))
		}
	}

	return ""
}

func jiraClip(l string) string {
	t := strings.TrimSpace(l)
	if utf8.RuneCountInString(t) > maxHeadingRunes {
		return string([]rune(t)[:maxHeadingRunes]) + "…"
	}

	return t
}
