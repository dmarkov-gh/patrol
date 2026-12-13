package release

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/proc"
	"patrol/internal/web"
)

// repoTags reads the release tags of a repo checkout.
type repoTags struct {
	has      func(ctx context.Context, repo, tag string) bool
	commit   func(ctx context.Context, repo, sha string) bool
	fetch    func(ctx context.Context, repo string) error
	contains func(ctx context.Context, repo, sha string) ([]string, error)
}

func (p *Releaser) repoTags() repoTags {
	git := func(ctx context.Context, repo string, args ...string) (string, error) {
		R, err := p.paths.Repo(repo)
		if err != nil {
			return "", err
		}

		return proc.Git(ctx, R, args...)
	}

	return repoTags{
		has: func(ctx context.Context, repo, tag string) bool {
			_, err := git(ctx, repo, "rev-parse", "-q", "--verify", "refs/tags/"+tag)

			return err == nil
		},
		commit: func(ctx context.Context, repo, sha string) bool {
			_, err := git(ctx, repo, "cat-file", "-e", sha+"^{commit}")

			return err == nil
		},
		fetch: func(ctx context.Context, repo string) error {
			_, err := git(ctx, repo, "fetch", "-q", "--tags", "origin")

			return err
		},
		contains: func(ctx context.Context, repo, sha string) ([]string, error) {
			out, err := git(ctx, repo, "tag", "--contains", sha)

			return strings.Fields(out), err
		},
	}
}

// tagCache tells whether a tag contains a commit; verdicts outlive the pass, fetches and tag lists do not.
type tagCache struct {
	src     repoTags
	verdict map[[3]string]bool
	fetched map[string]error
	tags    map[[2]string][]string
}

// fetch fetches a repo once per pass and drops its tag lists.
func (c *tagCache) fetch(ctx context.Context, repo string) error {
	err, done := c.fetched[repo]
	if !done {
		err = c.src.fetch(ctx, repo)
		c.fetched[repo] = err

		if err == nil {
			maps.DeleteFunc(c.tags, func(k [2]string, _ []string) bool { return k[0] == repo })
		}
	}

	return err
}

func (c *tagCache) contains(ctx context.Context, repo, sha, tag string) (bool, error) {
	id := [3]string{repo, sha, tag}
	if v, ok := c.verdict[id]; ok {
		return v, nil
	}

	list, ok := c.tags[[2]string{repo, sha}]
	missing := !c.src.has(ctx, repo, tag)

	if !missing && !ok {
		missing = !c.src.commit(ctx, repo, sha)
	}

	if missing {
		if err := c.fetch(ctx, repo); err != nil {
			return false, fmt.Errorf("fetch tags %s: %w", repo, err)
		}

		list, ok = c.tags[[2]string{repo, sha}]
	}

	if !ok {
		var err error

		list, err = c.src.contains(ctx, repo, sha)
		if err != nil {
			return false, fmt.Errorf("tags of %s in %s: %w", sha, repo, err)
		}

		c.tags[[2]string{repo, sha}] = list
	}

	v := slices.Contains(list, tag)
	c.verdict[id] = v

	return v, nil
}

// CardServices are the services of a card's open rows and merged rows, once each in card order.
func CardServices(c *card.Card) []string {
	var out []string

	add := func(r *card.Row) {
		if svc := path.Base(r.Repo); !slices.Contains(out, svc) {
			out = append(out, svc)
		}
	}

	for _, rows := range [][]card.Row{c.Rows, c.Worktrees} {
		for i := range rows {
			add(&rows[i])
		}
	}

	for i := range c.Done {
		if c.Done[i].State == card.Merged {
			add(&c.Done[i])
		}
	}

	return out
}

// ours is the newest merged row of the service with a merge commit.
func ours(c *card.Card, svc string) (card.Row, bool) {
	for _, r := range slices.Backward(c.Done) {
		if r.State == card.Merged && r.MergeSHA != "" && path.Base(r.Repo) == svc {
			return r, true
		}
	}

	return card.Row{}, false
}

// taskRuns is, per task, what stage and prod run of its services that run somewhere; an env is off when our version
// ran there and another deploy replaced it. An env whose cluster failed this pass keeps its row in prev.
func (p *Releaser) taskRuns(ctx context.Context, cards []card.Card, out map[string]map[string][]Runs, failed map[string]bool,
	prev map[string][]web.RunsRow, src repoTags) (map[string][]web.RunsRow, []error) {
	var errs []error

	if p.tagIn == nil {
		p.tagIn = map[[3]string]bool{}
	}

	cache := &tagCache{src: src, verdict: p.tagIn, fetched: map[string]error{}, tags: map[[2]string][]string{}}
	rows := map[string][]web.RunsRow{}

	for i := range cards {
		c := &cards[i]

		for _, svc := range CardServices(c) {
			old, had := oldRow(prev[c.Key], svc)

			if out[svc] == nil {
				if had && (failed[p.kube.Envs.Stage] || failed[p.kube.Envs.Prod]) {
					rows[c.Key] = append(rows[c.Key], old)
				}

				continue
			}

			row, rerrs := p.serviceRuns(ctx, cache, c, svc, out[svc], failed, old)
			errs = append(errs, rerrs...)

			rows[c.Key] = append(rows[c.Key], row)
		}
	}

	return rows, errs
}

func (p *Releaser) serviceRuns(ctx context.Context, cache *tagCache, c *card.Card, svc string, runs map[string][]Runs,
	failed map[string]bool, old web.RunsRow) (web.RunsRow, []error) {
	var errs []error

	row := web.RunsRow{Service: svc, Stage: runsText(runs[p.kube.Envs.Stage]), Prod: runsText(runs[p.kube.Envs.Prod])}
	mine, isOurs := ours(c, svc)

	for _, e := range []struct {
		env     string
		text    *string
		off     *bool
		oldText string
		oldOff  bool
	}{
		{p.kube.Envs.Stage, &row.Stage, &row.StageOff, old.Stage, old.StageOff},
		{p.kube.Envs.Prod, &row.Prod, &row.ProdOff, old.Prod, old.ProdOff},
	} {
		if failed[e.env] {
			*e.text, *e.off = e.oldText, e.oldOff

			continue
		}

		if !isOurs {
			continue
		}

		off, err := p.envOff(ctx, cache, c.Key, e.env, svc, &mine, runs[e.env])
		if err != nil {
			errs = append(errs, err)
		}

		*e.off = off
	}

	return row, errs
}

func oldRow(rows []web.RunsRow, svc string) (web.RunsRow, bool) {
	for _, r := range rows {
		if r.Service == svc {
			return r, true
		}
	}

	return web.RunsRow{}, false
}

// envOff marks the tag of ours running in env and tells whether the mark exists while ours no longer runs there.
func (p *Releaser) envOff(ctx context.Context, cache *tagCache, key, env, svc string, mine *card.Row, runs []Runs) (bool, error) {
	name := fmt.Sprintf("runs:%s:%s:%s:%s", key, env, svc, mine.MergeSHA)

	marked, err := p.host.Mark(ctx, name)
	if err != nil {
		return false, err
	}

	for _, r := range runs {
		if marked != "" && cmp.Or(r.Tag, r.Version) == marked {
			return false, nil
		}
	}

	for _, r := range runs {
		tag := cmp.Or(r.Tag, r.Version)
		if tag == "" {
			continue
		}

		in, err := cache.contains(ctx, mine.Repo, mine.MergeSHA, tag)
		if err != nil {
			return marked != "", err
		}

		if in {
			return false, p.host.SetMark(ctx, name, tag)
		}
	}

	return marked != "", nil
}
