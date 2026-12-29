package issueflow

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

var errUnlistedVerb = errors.New("plan: a prompt names an unlisted command")

// featureFiles are the Go files where a feature declares its grants; its tests grant nothing.
const featureFiles = "app/features/*/*.go"

const (
	agentsFile   = "app/internal/agents/agents.yml"
	profilesFile = "app/internal/roles/profiles.go"
)

func grantsFile(f string) bool {
	f = path.Clean(f)
	if f == agentsFile || f == profilesFile {
		return true
	}

	ok, _ := path.Match(featureFiles, f)

	return ok && !strings.HasSuffix(f, "_test.go")
}

// checkPromptVerbs refuses a plan that puts into a prompt a patrol command its step may not run, without a file that grants it.
func (r *Runner) checkPromptVerbs(p *tracker.Plan) error {
	if err := p.Check(false); err != nil {
		return err
	}

	if slices.ContainsFunc(p.Paths(), grantsFile) {
		return nil
	}

	if r.unlistedCalls == nil {
		return fmt.Errorf("%w: no rule to check the prompts' commands with", errUnlistedVerb)
	}

	for _, f := range p.Files {
		if role, calls := r.unlistedCalls(r.sessions.Models().Roles(), f.Path, f.Change); len(calls) > 0 {
			return fmt.Errorf("%w: %s names patrol %s, which the %s step may not run: add the file that grants "+
				"the verb to `files` (`%s` except `_test.go`, `%s` or `%s`), or, if the prompt does not gain this command, "+
				"word `change` without the patrol prefix", errUnlistedVerb, f.Path, strings.Join(calls[0], " "), role,
				featureFiles, agentsFile, profilesFile)
		}
	}

	return nil
}

// checkFolderRows refuses a plan row naming a directory of the item's worktree: it would cover none of the files in it.
func (r *Runner) checkFolderRows(item int64, p *tracker.Plan) error {
	for _, name := range p.Paths() {
		if strings.HasSuffix(name, "/") {
			continue
		}

		if info, err := os.Lstat(filepath.Join(r.Worktree(item), name)); err == nil && info.IsDir() {
			return fmt.Errorf("%w: path %q is a folder: name each file", contract.ErrPlan, name)
		}
	}

	return nil
}
