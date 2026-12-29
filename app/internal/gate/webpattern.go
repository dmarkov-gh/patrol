package gate

import (
	"slices"
	"strings"
)

const longFile = "file"

// onlySearches says every command is the grep form or a filter, so none of them connects anywhere.
func onlySearches(c *call) bool {
	return !slices.ContainsFunc(c.Cmds, func(sc command) bool {
		return sc.Assigns || len(sc.Words) == 0 || patternWords(sc.Words) == nil && !filterOK(sc)
	})
}

// patternWords are the indexes of the words that are only a search pattern; nil when words are not the grep form.
func patternWords(words []word) map[int]bool {
	if len(words) == 0 || words[0].Expands {
		return nil
	}

	switch words[0].Text {
	case toolGrep, toolEgrep, toolFgrep:
		return grepPatterns(words, 1, "efmABCdD")
	case toolGit:
	default:
		return nil
	}

	i := 1

	for i < len(words) {
		switch words[i].Text {
		case optChdir:
			i += 2

			continue
		case optNoPager:
			i++

			continue
		}

		break
	}

	// a glob may yield -O, which runs a program on the matches
	if i >= len(words) || words[i].Text != toolGrep || slices.ContainsFunc(words, func(w word) bool {
		return w.Expands || bundledO(w.Text) || strings.HasPrefix(w.Text, "--op")
	}) {
		return nil
	}

	return grepPatterns(words, i+1, "efmABCO")
}

// grepPatterns reads the arguments from words[from]; valued are the short options that take a value.
func grepPatterns(words []word, from int, valued string) map[int]bool {
	found := map[int]bool{}
	first, explicit, operands := -1, false, false

	for i := from; i < len(words); i++ {
		a := words[i].Text

		switch {
		case !operands && a == optEnd:
			operands = true
		case !operands && len(a) > 1 && a[0] == '-':
			opt, next := grepOption(a, valued)
			explicit = explicit || opt == 'e' || opt == 'f'

			if next {
				i++
			}

			if opt == 'e' && i < len(words) {
				found[i] = true
			}
		case first < 0:
			first = i
		}
	}

	if !explicit && first >= 0 {
		found[first] = true
	}

	for i := range found {
		if words[i].Expands {
			delete(found, i)
		}
	}

	return found
}

// grepOption reads an option word: opt is 'e' or 'f' where it gives the patterns; next: its value is the next word.
func grepOption(a, valued string) (opt byte, next bool) {
	if !strings.HasPrefix(a, optEnd) {
		at := strings.IndexAny(a[1:], valued)
		if at < 0 {
			return 0, false
		}

		return a[1+at], at+2 == len(a)
	}

	name, _, attached := strings.Cut(a, "=")

	name = strings.TrimPrefix(name, optEnd)

	switch name {
	case "regexp":
		opt = 'e'
	case longFile:
		opt = 'f'
	}

	long := strings.Fields("regexp file max-count after-context before-context context label include exclude " +
		"exclude-dir exclude-from devices directories binary-files max-depth threads")

	return opt, !attached && slices.Contains(long, name)
}
