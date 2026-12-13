package gate

import (
	"regexp"
	"slices"
	"strings"

	"patrol/internal/roles"
)

var promptCall = regexp.MustCompile(`(?:scripts/patrol|\{\{PATROL\}\}) ([a-z-]+)(?: ([a-z-]+|T))?(?: ([a-z-]+))?`)

// promptLaunch is one way a session reads a prompt: the role it runs as and its kind.
type promptLaunch struct {
	role string
	kind roles.Kind
}

// checkedPrompts maps each checked prompt, repo-relative, to the launches that read it.
func checkedPrompts() map[string][]promptLaunch {
	out := map[string][]promptLaunch{".claude/worker/brief.md": {{agentCoder, roles.Step}}}

	for _, role := range []string{"lead", "architect", agentCoder, "reviewer", "designer", "editor"} {
		out[".claude/agents/"+role+".md"] = []promptLaunch{{role, roles.Step}}
	}

	const steward = "steward"

	out[".claude/agents/foreman.md"] = []promptLaunch{{"foreman", roles.Area}}
	out[".claude/agents/inspector.md"] = []promptLaunch{{"inspector", roles.Area}}
	out[".claude/agents/"+steward+".md"] = []promptLaunch{{steward, roles.Step}, {steward, roles.Area}}

	return out
}

// patrolCalls are the patrol commands text names, each as the words after patrol.
func patrolCalls(text string) [][]string {
	found := promptCall.FindAllStringSubmatch(text, -1)
	out := make([][]string, 0, len(found))

	for _, m := range found {
		args := slices.DeleteFunc([]string{m[1], m[2]}, func(w string) bool { return w == "" })
		if args[0] == wordMake {
			args = strings.Fields("make vendor")
		}

		if m[3] != "" && slices.Contains([]string{"sidebar shot", "cmux repl"}, strings.Join(args, " ")) {
			args = append(args, m[3])
		}

		out = append(out, args)
	}

	return out
}

// promptRunnable reports whether a session launched as l, a step in a worktree, may run args.
func promptRunnable(tb *roles.Table, l promptLaunch, args []string) bool {
	if l.kind == roles.Step {
		return stepMayRun(l.role, args, &Env{Worktree: ".", Roles: tb}, true)
	}

	return len(args) > 0 && !slices.ContainsFunc(args, unsafeArg) && tb.For(l.role, l.kind).Runs(args)
}

// UnlistedCalls returns the role of the checked prompt file, repo-relative, and the patrol calls in text that any
// launch reading it may not run; "" and nil for any other file. coder.md also takes a worktree chat verb.
func UnlistedCalls(tb *roles.Table, file, text string) (role string, calls [][]string) {
	launches, ok := checkedPrompts()[file]
	if !ok {
		return "", nil
	}

	for _, args := range patrolCalls(text) {
		chat := file == ".claude/agents/coder.md" && tb.For(roles.WorktreeChat, roles.Session).Runs(args)
		denied := slices.ContainsFunc(launches, func(l promptLaunch) bool { return !promptRunnable(tb, l, args) })

		if !chat && denied {
			calls = append(calls, args)
		}
	}

	return launches[0].role, calls
}
