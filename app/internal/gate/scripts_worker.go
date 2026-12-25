package gate

import "strings"

// workerPlain refuses a call of the worker's bin/patrol that is not one plain command, in cmd or in a substitution.
func workerPlain(cmd string, env *Env, depth int) Decision {
	if depth > maxApplyDepth {
		return Decision{Verdict: Deny, Reason: plainMsg}
	}

	c := split(cmd)

	for _, sub := range c.Subs {
		if d := workerPlain(sub, env, depth+1); d.Verdict == Deny {
			return d
		}
	}

	for _, sc := range c.Cmds {
		if d := workerCmd(&c, cmd, sc, env, depth); d.Verdict == Deny {
			return d
		}
	}

	return Decision{}
}

// absScriptsPatrol: Words[t] is the root's scripts/patrol by its absolute path, which no settings exclude from the sandbox.
func absScriptsPatrol(sc command, t int, env *Env) bool {
	return t < len(sc.Words) && sc.Words[t].Text == env.Root+"/"+scriptPatrol
}

// absPatrolDeny names tool in place of the absolute scripts/patrol, with the arguments when they can be restated.
func absPatrolDeny(sc command, t int, env *Env, tool string) Decision {
	text := hintQuote(tool)
	reason := "patrol policy: " + env.Root + "/" + scriptPatrol + " runs in the sandbox: call `" + text + "`"

	if args := quoteWords(sc.Words[t+1:]); restatable(sc) && !strings.Contains(args, "$") && !sandboxMarked(args) {
		reason += rerunLine(strings.TrimSpace(text+" "+args), drops{})
	}

	return Decision{Verdict: Deny, Reason: reason + guide}
}

// workerCmd is the verdict on one command of a call: only a patrol command by absolute path can be refused.
func workerCmd(c *call, cmd string, sc command, env *Env, depth int) Decision {
	t := skipWrappers(sc.Words)
	if absScriptsPatrol(sc, t, env) {
		return absPatrolDeny(sc, t, env, env.Root+"/bin/"+patrolBin)
	}

	if t >= len(sc.Words) || sc.Words[t].Text != env.Root+"/bin/"+patrolBin {
		return Decision{}
	}

	single := len(c.Cmds) == 1 && !c.AnyRedirect && !sc.Assigns

	return workerDecision(c, cmd, single, single && depth == 0 && t == 0)
}

// workerDecision refuses a bin/patrol command; single: nothing else in the call, plain: also unwrapped at its top.
func workerDecision(c *call, cmd string, single, plain bool) Decision {
	switch {
	case plain && len(c.Subs) == 0 && (strings.Contains(cmd, "$") || sandboxMarked(cmd)):
		return Decision{Verdict: Deny, Reason: sandboxReason(cmd)}
	case plain && !c.Complex:
		return Decision{}
	case single && len(c.Subs) > 0:
		return Decision{Verdict: Deny, Reason: substReason(cmd)}
	}

	return Decision{Verdict: Deny, Reason: plainMsg}
}
