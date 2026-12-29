package issueflow

import (
	"strings"

	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// stubLaneHeld holds what tracker protects and one of gate's built-in names; gate has the real rule.
func stubLaneHeld(rel string) bool { return tracker.Protected(rel) || rel == "Makefile" }

// stubUnlistedCalls finds one unlisted command, in the designer's prompt; gate has the real rule.
func stubUnlistedCalls(_ *roles.Table, file, text string) (role string, calls [][]string) {
	if file == ".claude/agents/designer.md" && strings.Contains(text, "patrol land now") {
		return "designer", [][]string{{"land", "now"}}
	}

	return "", nil
}
