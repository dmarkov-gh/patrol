package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/tasks"
)

// commitItem is one path to commit with its subject.
type commitItem struct{ path, subject string }

// ResearchCmd is `patrol research`.
type ResearchCmd struct {
	Delete ResearchDelete `cmd:"" write:"" help:"removes _work/tasks/research/SLUG and commits the removal"`
}

// ResearchDelete is `research delete`.
type ResearchDelete struct {
	Slug Slug `arg:"" help:"the report's directory name"`
}

// Run removes the report.
func (c *ResearchDelete) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Tasks.DeleteResearch(k.Context, string(c.Slug))
}

// WorkCmd is `patrol work`.
type WorkCmd struct {
	Commit WorkCommit `cmd:"" write:"" help:"commits card files in _work (KEY, tasks/epics/KEY, tasks/research/SLUG) with a generated subject; a part step is refused, and a task's planner another task's dir"`
}

// WorkCommit is `work commit`.
type WorkCommit struct {
	Paths []string `arg:"" name:"path" help:"card files or directories in _work"`
}

// Run commits the card files.
func (c *WorkCommit) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	items, err := workItems(a.Paths.Work, c.Paths)
	if err != nil {
		return err
	}

	for _, i := range items {
		if err := a.Tasks.CommitPath(k.Context, i.path, i.subject); err != nil {
			return err
		}
	}

	return nil
}

func workItems(work string, files []string) ([]commitItem, error) {
	var items []commitItem

	for _, p := range files {
		if rel, err := filepath.Rel(work, p); err == nil && filepath.IsAbs(p) && !strings.HasPrefix(rel, "..") {
			p = rel
		}

		dir, subject, key, err := tasks.WorkPath(p)
		if err != nil {
			return nil, exitError{err, exitUsage}
		}

		if err := tasks.CheckWorkScope(os.Getenv(session.Env), key); err != nil {
			return nil, exitError{err, exitUsage}
		}

		if !slices.ContainsFunc(items, func(i commitItem) bool { return i.path == dir }) {
			items = append(items, commitItem{dir, subject})
		}
	}

	return items, nil
}

// LocalCmd is `patrol local`.
type LocalCmd struct {
	Init   LocalInit   `cmd:"" write:"" help:"makes local/ a git repo from local.example and links it into the root; a part step is refused"`
	Commit LocalCommit `cmd:"" write:"" help:"commits files in local/ with a generated subject; a part step is refused"`
}

// LocalInit is `local init`.
type LocalInit struct{}

// Run makes local/ a repo.
func (c *LocalInit) Run(k *Ctx) error {
	if err := tasks.CheckWorkScope(os.Getenv(session.Env), ""); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	made, err := a.Tasks.InitLocal(k.Context)
	if err != nil {
		return err
	}

	if !made {
		fmt.Println("local/ is already a repo")
	}

	for _, line := range paths.EnsureLocalLinks(a.Paths.Root) {
		fmt.Println(line)
	}

	return nil
}

// LocalCommit is `local commit`.
type LocalCommit struct {
	Paths []string `arg:"" name:"path" help:"files in local/"`
}

// Run commits the files.
func (c *LocalCommit) Run(k *Ctx) error {
	if err := tasks.CheckWorkScope(os.Getenv(session.Env), ""); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	items, err := localItems(a.Paths.Local, c.Paths)
	if err != nil {
		return err
	}

	for _, i := range items {
		if err := a.Tasks.CommitLocal(k.Context, i.path, i.subject); err != nil {
			return err
		}
	}

	return nil
}

func localItems(local string, files []string) ([]commitItem, error) {
	var items []commitItem

	for _, p := range files {
		rel, subject, err := tasks.LocalPath(local, p)
		if err != nil {
			return nil, exitError{err, exitUsage}
		}

		if !slices.ContainsFunc(items, func(i commitItem) bool { return i.path == rel }) {
			items = append(items, commitItem{rel, subject})
		}
	}

	return items, nil
}
