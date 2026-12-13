package flow

import (
	"slices"
	"strings"

	"patrol/internal/repocfg"
)

// PartChecks is what a part's checks step runs in Repo: make Targets, the JSON check, `run:` Commands as argv, `git diff
// --check Base`; None: `patrol:none` listed. Refused are names `patrol make` refuses, Skipped the leader's skips.
type PartChecks struct {
	Repo                      string
	Targets, Refused, Skipped []string
	Commands                  [][]string
	JSON, None                bool
	Leader, Base              string
}

// SkippedChecks are the entries of listed that text writes in backticks, a `run:` entry also by its bare command.
func SkippedChecks(text string, listed []string) []string {
	var named []string

	spans := strings.Split(text, "`")
	for k := 1; k < len(spans); k += 2 {
		named = append(named, strings.Join(strings.Fields(spans[k]), " "))
	}

	return slices.DeleteFunc(slices.Clone(listed), func(c string) bool {
		if slices.Contains(named, c) {
			return false
		}

		cmd, ok := strings.CutPrefix(c, repocfg.CheckRunPrefix)

		return !ok || !slices.Contains(named, strings.Join(strings.Fields(cmd), " "))
	})
}
