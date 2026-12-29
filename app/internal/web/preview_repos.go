//go:build preview

package web

import "fmt"

// previewManyRepos are 115 invented repos, synced, behind and dirty, some with a path longer than a list row.
func previewManyRepos(at int64, setup *WorktreeSetupFact) []RepoFact {
	const (
		count      = 115
		long       = "-with-a-very-long-descriptive-name-that-does-not-fit-into-one-row-of-the-repositories-list"
		longEvery  = 9
		stateCycle = 10
		behindAt   = 3
		dirtyAt    = 7
		maxBehind  = 7
		branch     = "main"
	)

	groups := []string{"billing", "catalog", "shipping", "search", "platform"}
	names := []string{"api", "worker", "gateway", "exporter", "scheduler", "indexer", "notifier"}
	repos := make([]RepoFact, 0, count)

	for i := range count {
		repo := fmt.Sprintf("demo/%s/%s-%03d", groups[i%len(groups)], names[i%len(names)], i+1)
		if i%longEvery == 0 {
			repo += long
		}

		f := RepoFact{Repo: repo, Path: "/repos/" + repo, Default: branch, Branch: branch, Registered: true,
			Tags: []string{}, Limits: []string{}, Depends: []string{}, Worktrees: []WorktreeFact{}, At: at, Setup: setup}

		switch i % stateCycle {
		case behindAt:
			f.Behind = 1 + i%maxBehind
		case dirtyAt:
			f.Dirty = true
		}

		repos = append(repos, f)
	}

	return repos
}
