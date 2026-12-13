package paths

import (
	"regexp"
	"strconv"
	"strings"
)

// issueEntry names a file a steward's session leaves under _work/issues: kind-ID….
var issueEntry = regexp.MustCompile(`^[a-z]+-\d+`)

// IssueEntry says name is a kind-ID… entry of _work/issues.
func IssueEntry(name string) bool { return issueEntry.MatchString(name) }

// StepMayWrite says a step session on item may write rel, a slash path under the work dir: inside the item's own dir
// under shared/items, or under issues an entry named kind-ID…; the issue coder also writes inside a lane.
func StepMayWrite(rel string, item int64, coder bool) bool {
	parts := strings.Split(rel, "/")

	switch parts[0] {
	case SharedName:
		return len(parts) > 3 && parts[1] == "items" && parts[2] == strconv.FormatInt(item, 10)
	case "issues":
		return issuesMayWrite(parts[1:], coder, strconv.FormatInt(item, 10))
	}

	return false
}

// issuesMayWrite: the coder writes in its own lane i<item> or an issue entry; others only an issue entry directly under
// issues.
func issuesMayWrite(parts []string, coder bool, item string) bool {
	switch {
	case len(parts) == 0:
		return false
	case !coder:
		return len(parts) == 1 && IssueEntry(parts[0])
	case parts[0] == "lanes":
		return len(parts) > 2 && parts[1] == "i"+item
	}

	return IssueEntry(parts[0])
}
