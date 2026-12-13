package dockercli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// UsesDocker says the worktree's root Makefile or a root *.mk has a rule, literal or `%` pattern, for a target of
// targets whose name contains docker or whose recipe runs docker or docker-compose.
func UsesDocker(w string, targets []string) bool {
	if len(targets) == 0 {
		return false
	}

	var named []string

	for _, t := range targets {
		if strings.Contains(t, "docker") {
			named = append(named, t)
		}
	}

	files, err := filepath.Glob(filepath.Join(w, "*.mk"))
	if err != nil {
		return false
	}

	for _, f := range append([]string{filepath.Join(w, "Makefile")}, files...) {
		data, rerr := os.ReadFile(f)
		if rerr != nil {
			continue
		}

		if makefileUses(string(data), targets, named) {
			return true
		}
	}

	return false
}

// makefileUses says data has a rule for one of named, or a recipe line of a rule for one of targets calls docker.
func makefileUses(data string, targets, named []string) bool {
	inRecipe := false

	for l := range strings.SplitSeq(strings.ReplaceAll(data, "\\\n", " "), "\n") {
		switch {
		case strings.HasPrefix(l, "\t"):
			if inRecipe && callsDocker(l) {
				return true
			}
		case ruleMatches(l, named):
			return true
		case ruleMatches(l, targets):
			inRecipe = true

			if _, inline, ok := strings.Cut(l, ";"); ok && callsDocker(inline) {
				return true
			}
		case keepsRecipe(l):
		default:
			inRecipe = false
		}
	}

	return false
}

// keepsRecipe says line may stand between recipe lines of one rule.
func keepsRecipe(line string) bool {
	f := strings.Fields(line)

	return len(f) == 0 || strings.HasPrefix(f[0], "#") || makeDirective(f[0])
}

var commandBreak = regexp.MustCompile("[;&|(`]")

// commandLead is a word that leaves the next one in command position.
var commandLead = regexp.MustCompile(`^(|if|then|else|elif|do|while|until|time|sudo|exec|env|!|\{)$|=`)

// callsDocker says a command of the recipe line is docker or docker-compose.
func callsDocker(line string) bool {
	for _, cmd := range commandBreak.Split(line, -1) {
		for word := range strings.FieldsSeq(cmd) {
			word = strings.TrimLeft(word, "@-+")

			if word == "docker" || word == "docker-compose" {
				return true
			}

			if !commandLead.MatchString(word) {
				break
			}
		}
	}

	return false
}

var assignment = regexp.MustCompile(`^[^:=]*:{0,2}=`)

// ruleMatches says line is a rule whose targets include one of wanted.
func ruleMatches(line string, wanted []string) bool {
	return slices.ContainsFunc(ruleTargets(line), func(n string) bool {
		return slices.ContainsFunc(wanted, func(t string) bool { return patternMatch(n, t) })
	})
}

// ruleTargets are the targets a rule line names; a recipe, comment, assignment or directive line names none.
func ruleTargets(line string) []string {
	if line == "" || strings.ContainsAny(line[:1], "\t #") || assignment.MatchString(line) {
		return nil
	}

	head, _, ok := strings.Cut(line, ":")
	if !ok {
		return nil
	}

	names := strings.Fields(head)
	if len(names) > 0 && makeDirective(names[0]) {
		return nil
	}

	return names
}

func makeDirective(word string) bool {
	switch word {
	case "ifeq", "ifneq", "ifdef", "ifndef", "else", "endif", "define", "export", "unexport", "include", "-include",
		"sinclude", "override", "vpath", "private":
		return true
	}

	return false
}

// patternMatch says the rule target name, literal or with one `%`, makes target.
func patternMatch(name, target string) bool {
	pre, post, ok := strings.Cut(name, "%")
	if !ok {
		return name == target
	}

	return len(target) > len(pre)+len(post) && strings.HasPrefix(target, pre) && strings.HasSuffix(target, post)
}
