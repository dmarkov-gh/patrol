package gate

import (
	"slices"
	"strings"
)

// judgeUnnamed denies a session with no name the commands that take the user's own terminal.
func judgeUnnamed(cmd string) Decision {
	m := &matcher{unnamed: true}
	m.fn = func(args []string) bool { return userAnswers(args, !m.unparsed) }

	if verbIn(cmd, 0, m) {
		return Decision{Verdict: Deny, Reason: applyMsg}
	}

	return Decision{}
}

// userAnswers is item answer, area answer or proposal apply, or a call whose unknown word can make it one; a cleanly
// split helpOnly call is none.
func userAnswers(args []string, clean bool) bool {
	if clean && helpOnly(args) {
		return false
	}

	words := dropFlags(args)

	// an unknown word may expand to a flag or to nothing
	known := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return w == unknownArg })

	return userAnswer(words) || userAnswer(known)
}

func userAnswer(words []string) bool {
	if len(words) == 0 {
		return false
	}

	if len(words) == 1 {
		return words[0] == unknownArg
	}

	group, verb := words[0], words[1]

	const wordAnswer, wordApply = "answer", "apply"

	return slices.ContainsFunc([][2]string{{"item", wordAnswer}, {"area", wordAnswer}, {"proposal", wordApply}}, func(c [2]string) bool {
		return (group == c[0] || group == unknownArg) && (verb == c[1] || verb == unknownArg)
	})
}

// dropFlags drops every flag wherever it stands, with the next word for `-c`, `--c` and `--config`.
func dropFlags(args []string) []string {
	var words []string

	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains([]string{optShort, optAbbrev, optConfig}, args[i]):
			i++
		case !strings.HasPrefix(args[i], "-"):
			words = append(words, args[i])
		}
	}

	return words
}
