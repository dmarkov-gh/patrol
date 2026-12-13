package tasks

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/card"
	"patrol/internal/tracker"
)

type Issue struct {
	Key, Level, What, Detail string
}

var (
	mdLink     = regexp.MustCompile(`\]\(([^)#\s]+)\)`)
	workerFile = regexp.MustCompile(`^(plan|report|review)-(.+)\.md$`)
)

// Check validates cards against the layout and git: errors break the flow, warnings are drift to fix.
func (t *Tasks) Check(ctx context.Context, key string) ([]Issue, error) {
	cards, err := t.cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	var out []Issue

	for i := range cards {
		c := &cards[i]

		if key == "" || c.Key == key {
			out = append(out, t.checkCard(ctx, c)...)
		}
	}

	if key != "" && !slices.ContainsFunc(cards, func(c card.Card) bool { return c.Key == key }) {
		detail := ""
		if _, err = os.Stat(t.cards.File(key)); err == nil {
			detail = "scripts/patrol task new " + key + " adopts its task.md"
		}

		out = append(out, Issue{key, severityError, "no card", detail})
	}

	if key == "" {
		epics, _ := filepath.Glob(filepath.Join(t.paths.Work, "tasks", "epics", "*", "epic.md"))
		for _, e := range epics {
			out = append(out, brokenLinks(filepath.Base(filepath.Dir(e)), e)...)
		}
	}

	return out, nil
}

func (t *Tasks) checkCard(ctx context.Context, c *card.Card) []Issue {
	file := t.cards.File(c.Key)

	data, err := os.ReadFile(file)
	if err != nil {
		return []Issue{{c.Key, severityError, "missing task.md", ""}}
	}

	out := textIssues(c.Key, string(data))
	out = append(out, t.syncIssues(c)...)
	out = append(out, workerFileIssues(c, file)...)

	rows, byRepo := t.rowIssues(ctx, c)
	out = append(out, rows...)
	out = append(out, t.strayIssues(ctx, c.Key, byRepo)...)

	return append(out, brokenLinks(c.Key, file)...)
}

// textIssues checks the card text's header marker, Scope, headings and length.
func textIssues(key, text string) []Issue {
	var out []Issue

	if !strings.Contains(text, card.End+"\n") {
		out = append(out, Issue{key, severityError, "header end marker gone", card.End})
	}

	if templated(text) {
		out = append(out, Issue{key, severityError, "Scope is still the template", ""})
	}

	if !strings.Contains(text, "\n## Scope\n") {
		out = append(out, Issue{key, severityWarn, "no ## Scope", ""})
	}

	if n := strings.Count(text, "\n"); n > cardLinesMax {
		out = append(out, Issue{key, severityWarn, "card too long", fmt.Sprintf("%d lines", n)})
	}

	return out
}

// syncIssues checks the card against its Jira description and its epic card.
func (t *Tasks) syncIssues(c *card.Card) []Issue {
	var out []Issue

	if t.cards.JiraDrift(c) {
		out = append(out, Issue{c.Key, severityWarn, "Scope changed since Jira sync", "offer the description, then task set jira-synced"})
	}

	if c.Epic != "" {
		epic := filepath.Join(t.paths.Work, "tasks", "epics", c.Epic, "epic.md")
		if data, err := os.ReadFile(epic); err == nil && !inEpic(string(data), c.Key) {
			out = append(out, Issue{c.Key, severityWarn, "not in epic Tasks", c.Epic})
		}
	}

	return out
}

// workerFileIssues lists worker files beside the card whose branch is not in its table.
func workerFileIssues(c *card.Card, file string) []Issue {
	live := map[string]bool{}
	for _, r := range c.Worktrees {
		live[path.Base(r.Repo)+"-"+r.Branch] = true
	}

	var out []Issue

	entries, _ := os.ReadDir(filepath.Dir(file))
	for _, e := range entries {
		if m := workerFile.FindStringSubmatch(e.Name()); len(m) > 2 && !live[m[2]] {
			out = append(out, Issue{c.Key, severityWarn, "worker file of a branch not in table", e.Name()})
		}
	}

	return out
}

// rowIssues checks each table row's checkout, branch and worktree; it returns the rows' branches by repo.
func (t *Tasks) rowIssues(ctx context.Context, c *card.Card) (out []Issue, byRepo map[string][]string) {
	byRepo = map[string][]string{}

	for _, r := range c.Worktrees {
		R, err := t.paths.Repo(r.Repo)
		if err != nil {
			out = append(out, Issue{c.Key, severityError, "not a git checkout", r.Repo})

			continue
		}

		byRepo[r.Repo] = append(byRepo[r.Repo], r.Branch)

		if t.notTaken(ctx, c.Key, &r) {
			continue
		}

		_, lerr := git(ctx, R, "rev-parse", flagQuiet, "--verify", "refs/heads/"+r.Branch)
		_, rerr := git(ctx, R, "rev-parse", flagQuiet, "--verify", "refs/remotes/origin/"+r.Branch)

		if lerr != nil && rerr != nil {
			out = append(out, Issue{c.Key, severityWarn, "branch gone: patrol worktree forget", r.Repo + " " + r.Branch})
		} else if _, err := os.Stat(t.Worktree(r.Repo, r.Branch)); err != nil {
			out = append(out, Issue{c.Key, severityWarn, "worktree missing: patrol worktree add", r.Repo + " " + r.Branch})
		}
	}

	return out, byRepo
}

// notTaken tells a row with no MR whose spec part never ran its code step, so it has no branch yet.
func (t *Tasks) notTaken(ctx context.Context, key string, r *card.Row) bool {
	if r.URL != "" {
		return false
	}

	store := t.partStore()

	it, err := store.PartOf(ctx, key, r.Repo, r.Branch)
	if err != nil {
		return false
	}

	if _, spec, err := store.Spec(ctx, it.ID); err != nil || !spec {
		return false
	}

	for attempt := 1; attempt <= it.Attempt; attempt++ {
		steps, err := store.Steps(ctx, it.ID, attempt)
		if err != nil || slices.ContainsFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode }) {
			return false
		}
	}

	return true
}

// strayIssues lists the task's branches and worktrees in each repo that its table lacks.
func (t *Tasks) strayIssues(ctx context.Context, key string, byRepo map[string][]string) []Issue {
	var out []Issue

	for repo, branches := range byRepo {
		R, _ := t.paths.Repo(repo)

		refs, _ := git(ctx, R, "for-each-ref", "--format=%(refname:short)", "refs/heads/"+key, "refs/heads/"+key+"-*")
		for b := range strings.FieldsSeq(refs) {
			if !slices.Contains(branches, b) {
				out = append(out, Issue{key, severityWarn, "branch not in table", repo + " " + b})
			}
		}

		dirs, _ := os.ReadDir(filepath.Join(R, ".claude", "worktrees"))
		for _, d := range dirs {
			if d.IsDir() && (d.Name() == key || strings.HasPrefix(d.Name(), key+"-")) && !slices.Contains(branches, d.Name()) {
				out = append(out, Issue{key, severityWarn, "worktree not in table", repo + " " + d.Name()})
			}
		}
	}

	return out
}

func brokenLinks(key, file string) []Issue {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}

	var out []Issue

	for _, m := range mdLink.FindAllStringSubmatch(string(data), -1) {
		target := m[1]
		if strings.Contains(target, ":") {
			continue
		}

		//nolint:gosec // stat only; target is a link in a card file under Work
		if _, err := os.Stat(filepath.Join(filepath.Dir(file), target)); err != nil {
			out = append(out, Issue{key, severityError, "broken link", filepath.Base(file) + ": " + target})
		}
	}

	return out
}

func inEpic(text, key string) bool {
	if strings.Contains(text, "["+key+"]") {
		return true
	}

	_, rel, ok := strings.Cut(text, "\nReleased: ")
	rel, _, _ = strings.Cut(rel, "\n")

	return ok && slices.ContainsFunc(strings.Split(rel, "; "), func(s string) bool { return strings.HasPrefix(s, key+" ") })
}
