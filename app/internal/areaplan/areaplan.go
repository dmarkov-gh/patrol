// Package areaplan ties an issue's plan ref to the plan file of the area agent that filed it, and words the messages that
// start the owner's run when such an issue ends.
package areaplan

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"patrol/internal/sandboxset"
	"patrol/internal/tracker"
)

// messageHead opens the body of every message about a plan item, followed by the plan's slug and a colon.
const messageHead = "Plan "

var (
	slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	bodyRe = regexp.MustCompile(`^` + messageHead + `([a-z0-9][a-z0-9-]*): `)

	landedRe = regexp.MustCompile(`^` + messageHead + `[a-z0-9][a-z0-9-]*: item [^\n]*: landed\.\nPlan file: [^\n]*$`)
	// failedRe tells a CheckFailed body whose check text ends like a landed one.
	failedRe = regexp.MustCompile(`: check \d+ failed: `)
)

// Has tells whether ref names a plan of agent: its slug has a file in the agent's plans folder, no symlink on the way.
func Has(root, agent, ref string) bool {
	_, ok := planFile(root, agent, tracker.PlanSlug(ref))

	return ok && plansDir(root, agent)
}

// plansDir says agent has a plans folder, no symlink on the way.
func plansDir(root, agent string) bool {
	if agent == "" {
		return false
	}

	for _, dir := range []string{sandboxset.AgentDir(agent), sandboxset.PlansDir(agent)} {
		if info, err := os.Lstat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			return false
		}
	}

	return true
}

// planFile is the regular file of a plan in agent's plans folder.
func planFile(root, agent, slug string) (os.FileInfo, bool) {
	if !slugRe.MatchString(slug) {
		return nil, false
	}

	info, err := os.Lstat(filepath.Join(root, file(agent, slug)))

	return info, err == nil && info.Mode().IsRegular()
}

func file(agent, slug string) string { return sandboxset.PlansDir(agent) + "/" + slug + ".md" }

// Settled is the message to the owner of it, which reached state to; into is the issue it was merged into.
func Settled(it *tracker.PlanItem, to tracker.State, into int64) string {
	what := string(to)

	if to == tracker.StateWontfix {
		what = "dropped"
	}

	if to == tracker.StateMerged {
		what = fmt.Sprintf("merged into #%d", into)
	}

	return head(it) + what + "." + tail(it)
}

// Landed says body is what Settled words for a landed item.
func Landed(body string) bool { return landedRe.MatchString(body) && !failedRe.MatchString(body) }

// CheckFailed is the message to the owner of it that a check of it failed with text; followUp is the issue filed for it, 0
// for none.
func CheckFailed(it *tracker.PlanItem, check, followUp int64, text string) string {
	filed := ""
	if followUp != 0 {
		filed = fmt.Sprintf("\nFollow-up issue: #%d.", followUp)
	}

	return fmt.Sprintf("%scheck %d failed: %s%s%s", head(it), check, strings.TrimSpace(text), filed, tail(it))
}

func head(it *tracker.PlanItem) string {
	return fmt.Sprintf("%s%s: item %s, #%d %s: ", messageHead, it.Plan(), it.Ref, it.ID, it.Title)
}

func tail(it *tracker.PlanItem) string {
	return fmt.Sprintf("\nPlan file: %s. File or change what follows, or close the plan.", file(it.Owner(), it.Plan()))
}

// Of is the slug of the plan a Settled or CheckFailed message is about; false for any other body.
func Of(body string) (slug string, ok bool) {
	m := bodyRe.FindStringSubmatch(body)
	if m == nil {
		return "", false
	}

	return m[1], true
}
