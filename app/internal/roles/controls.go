package roles

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/features"
)

// The members a control names in who.
const (
	WhoUser    = features.WhoUser
	WhoSteward = features.WhoSteward
	WhoAuthor  = features.WhoAuthor
	WhoPatrol  = features.WhoPatrol
)

// Control is one thing done to an issue, declared by the feature that owns it.
type Control = features.Control

var (
	errControl  = errors.New("bad control")
	errUserOnly = errors.New("a grant of what only the user's tap does")
	commandForm = regexp.MustCompile(`^[a-z][a-z-]*$`)
)

// ControlList is the issue controls in their order.
func (t *Table) ControlList() []Control { return features.CloneControls(t.Controls) }

// PageControls is the page commands of every control, which only the user's tap sends.
func (t *Table) PageControls() []string {
	var out []string

	for _, c := range t.Controls {
		out = append(out, c.Page...)
	}

	return out
}

// userTaps are the page commands besides the controls' that only the user's tap sends.
func userTaps() []string {
	return []string{"ship", "post", "item-resume", "power", "awake-mode", "feature", "design-approve", "review-take",
		"review-pick", "review-post", "review-verdict", "review-seen", "delivery-read", "rule-add", "rule-drop", "rule-edit", "part-stop",
		"part-reset", "review-stop", "review-reset", "part-close", "part-accept", "part-skip", "part-retry", "part-threads", "review-retry",
		"session-stop", "worktree-remove", "task-chat", "agent-chat", "review-chat", "agent-sketch", "repos-chat", "worktree-chat",
		"area-clear", "area-deep", "area-ask", "task-item-done", "task-item-drop", "repo-analyze", "repo-sync",
		"rollout-run", "rollout-skip", "request-start", "request-decline", "request-task", "cleanup", "reset",
		"delivery-retry", "delivery-cancel", "delivery-delete", "subscription-retry", "subscription-cancel",
		"profile-capture", "patrol-release", "patrol-release-text", "remote-lan-make", "remote-lan-remove",
		"remote-lan-check", "remote-lan-on", "remote-lan-off", "remote-tailnet-on", "remote-tailnet-off",
		"proposal-apply", "proposal-reject", "config-set"}
}

// UserTaps are the page commands only the user's tap sends, the issue controls' among them.
func (t *Table) UserTaps() []string { return append(userTaps(), t.PageControls()...) }

// UserVerbs are the words after a patrol group that only the user's tap says.
func UserVerbs() map[string]string {
	return map[string]string{"item": "answer resume", "proposal": "apply", "area": "clear answer",
		"issue": "take hold unhold stop accept level skip drop-dep", "kind": "start stop"}
}

// userOnly are the argument lists of what only the user does: a tap sent, a user verb and a control's CLI verb.
func (t *Table) userOnly() [][]string {
	var out [][]string

	for _, tap := range append(userTaps(), t.PageControls()...) {
		out = append(out, []string{"send", tap})
	}

	for group, words := range UserVerbs() {
		for w := range strings.FieldsSeq(words) {
			out = append(out, []string{group, w})
		}
	}

	for _, c := range t.Controls {
		for _, v := range c.CLI {
			out = append(out, strings.Fields(v))
		}
	}

	return out
}

// checkUserOnly refuses a verb grant that runs, or runs part of, what only the user does.
func checkUserOnly(where, verb string, only [][]string) error {
	words, _ := verbWords(verb)
	if i := slices.IndexFunc(only, func(args []string) bool {
		return matches(verb, args) || len(words) >= len(args) && slices.Equal(words[:len(args)], args)
	}); i >= 0 {
		return fmt.Errorf("%s: %q: %w: %s", where, verb, errUserOnly, strings.Join(only[i], " "))
	}

	return nil
}

// checkControls refuses a bad control.
func (t *Table) checkControls() error {
	seen := map[string]bool{}

	for k := range t.Controls {
		c := &t.Controls[k]
		if err := checkControl(c, seen[c.Name]); err != nil {
			return err
		}

		seen[c.Name] = true
	}

	return nil
}

// checkControl refuses a control with no name, does or who, a repeated name, an unknown member, a steward action the
// steward may not take and a malformed command.
func checkControl(c *Control, repeated bool) error {
	where := "controls " + c.Name

	switch {
	case c.Name == "" || c.Does == "" || len(c.Who) == 0 || repeated:
		return fmt.Errorf("%s: %w: a name, does and who, each name once", where, errControl)
	case slices.ContainsFunc(c.Who, func(w string) bool { return !slices.Contains([]string{WhoUser, WhoSteward, WhoAuthor, WhoPatrol}, w) }):
		return fmt.Errorf("%s: %w: who %v", where, errControl, c.Who)
	case c.Steward != "" && !slices.Contains(c.Who, WhoSteward):
		return fmt.Errorf("%s: %w: a steward action without the steward in who", where, errControl)
	case slices.ContainsFunc(c.Page, func(p string) bool { return !commandForm.MatchString(p) }):
		return fmt.Errorf("%s: %w: page %v", where, errControl, c.Page)
	}

	return checkVerbs(where, c.CLI)
}
