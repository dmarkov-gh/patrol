package gate

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// RefusalGroup is the refused calls of one role for one reason key, their ids ascending.
type RefusalGroup struct {
	Role, Reason string
	IDs          []int64
}

const noRole = "-"

// callHints are the parts of a reason that vary with the refused call.
var callHints = regexp.MustCompile(" The cwd already is .+?: drop the cd\\." +
	"| Run `cd [^`]+` as its own call first\\." +
	"| `scripts/patrol [a-z]+ show` takes several IDs in one call\\.")

// GroupRefusals groups calls by role and reason key, the largest group first.
func GroupRefusals(calls []Call) []RefusalGroup {
	type key struct{ role, reason string }

	ids := map[key][]int64{}

	for i := range calls {
		k := key{refusalRole(calls[i].Session), reasonKey(calls[i].Reason)}
		ids[k] = append(ids[k], calls[i].ID)
	}

	groups := make([]RefusalGroup, 0, len(ids))

	for k, v := range ids {
		slices.Sort(v)
		groups = append(groups, RefusalGroup{Role: k.role, Reason: k.reason, IDs: v})
	}

	slices.SortFunc(groups, func(a, b RefusalGroup) int {
		return cmp.Or(cmp.Compare(len(b.IDs), len(a.IDs)), cmp.Compare(a.Role, b.Role), cmp.Compare(a.Reason, b.Reason))
	})

	return groups
}

func refusalRole(session string) string {
	s, ok := tracker.ParseSession(session)

	switch {
	case ok && s.Kind == tracker.SessionStep:
		return cmp.Or(s.Role, noRole)
	case ok && (s.Kind == tracker.SessionAsk || s.Kind == tracker.SessionArea):
		return cmp.Or(s.Agent, noRole)
	}

	role, _ := SessionRole(session)

	return cmp.Or(role, noRole)
}

// reasonKey is reason without its Rerun tail, call hints, guide and policy prefix.
func reasonKey(reason string) string {
	for _, tail := range []string{". Rerun: `", ". Rerun without "} {
		reason, _, _ = strings.Cut(reason, tail)
	}

	reason = strings.TrimSuffix(callHints.ReplaceAllString(reason, ""), guide)

	return strings.TrimPrefix(reason, "patrol policy: ")
}
