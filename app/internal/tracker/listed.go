package tracker

import (
	"slices"
	"strings"
)

// listedDirs are the dirs whose every file is on the short list: what grants rights, and the deputy.
func listedDirs() []string {
	return []string{
		"app/internal/gate/", "app/internal/sandboxset/", rolesDir, "app/internal/workerset/", "app/internal/proposal/",
		"app/internal/claude/", "app/internal/confine/", "app/internal/deputy/",
	}
}

// listedFiles are the single files on the short list beside Protected and Automation.
func listedFiles() []string {
	return []string{
		"config.yml", "app/internal/session/resolve.go",
		// The deputy, its recheck and this list.
		"app/internal/issueflow/deputy.go", "app/internal/issueflow/judge.go", "app/internal/patrol/deputy_run.go",
		"app/internal/patrol/deputy_recheck.go", "app/internal/tracker/deputy.go", "app/internal/tracker/deputy_recheck.go",
		"app/internal/tracker/shape.go", "app/internal/tracker/listed.go",
	}
}

// ListedPath tells a path on the short list: only the user lands its change, and no agent judges it. It reads names as
// Protected does.
func ListedPath(p string) bool { return Protected(p) || Automation(p) || gitNamed(p, listedName) }

// listedName tells a path the short list names itself. Each is a user path too.
func listedName(p string) bool {
	return slices.ContainsFunc(listedDirs(), func(dir string) bool { return hasPrefixFold(p, dir) }) ||
		slices.ContainsFunc(listedFiles(), func(file string) bool { return strings.EqualFold(p, file) })
}

// WatchedPath tells a path off the short list where a change may still widen what an agent may do: the deputy lands it
// and guard's recheck names it.
func WatchedPath(p string) bool {
	if ListedPath(p) {
		return false
	}

	return UserPath(p) || gitNamed(p, func(p string) bool {
		return strings.EqualFold(p, "Makefile") || slices.ContainsFunc([]string{scriptsDir, toolsDir, cliDir}, func(dir string) bool {
			return hasPrefixFold(p, dir)
		})
	})
}
