package leader

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"patrol/internal/tracker"
)

var ErrRule = errors.New("bad review rule")

type (
	Rules struct {
		DB  *sql.DB
		Now func() time.Time
		// Repos lists the checkouts under REPOS, which a repo named without its group resolves against.
		Repos func() ([]string, error)
	}

	// Rule takes the MRs of its authors in its repos at its level; an empty list matches any. A repo is its path under
	// REPOS, or its last name when exactly one checkout has it: Paths holds those, Notes the names that match none.
	Rule struct {
		ID      int64    `json:"id"`
		Authors []string `json:"authors"`
		Repos   []string `json:"repos"`
		Level   string   `json:"level"`
		Created int64    `json:"created"`
		Paths   []string `json:"-"`
		Notes   []string `json:"-"`
	}
)

// Levels are the review levels, the most cautious first.
func Levels() []string {
	return []string{tracker.LevelReview, tracker.LevelComment, tracker.LevelApprove}
}

// Add stores a rule; it needs an author or a repo.
func (rs *Rules) Add(ctx context.Context, authors, repos []string, level string) (int64, error) {
	a, r, err := ruleFields(authors, repos, level)
	if err != nil {
		return 0, err
	}

	err = rs.refuseTwin(ctx, 0, &Rule{Authors: names(authors), Repos: names(repos), Level: level})
	if err != nil {
		return 0, err
	}

	res, err := rs.DB.ExecContext(ctx, `INSERT INTO review_rule (authors, repos, level, created) VALUES (?, ?, ?, ?)`,
		a, r, level, rs.now().Unix())
	if err != nil {
		return 0, fmt.Errorf("add rule: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("add rule: %w", err)
	}

	return id, nil
}

// Update replaces the authors, repos and level of rule id; its id and creation time stay.
func (rs *Rules) Update(ctx context.Context, id int64, authors, repos []string, level string) error {
	a, r, err := ruleFields(authors, repos, level)
	if err != nil {
		return err
	}

	err = rs.refuseTwin(ctx, id, &Rule{Authors: names(authors), Repos: names(repos), Level: level})
	if err != nil {
		return err
	}

	res, err := rs.DB.ExecContext(ctx, `UPDATE review_rule SET authors = ?, repos = ?, level = ? WHERE id = ?`, a, r, level, id)
	if err != nil {
		return fmt.Errorf("update rule %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: no rule %d", ErrRule, id)
	}

	return nil
}

// ruleFields checks a rule and returns its authors and repos as JSON.
func ruleFields(authors, repos []string, level string) (authorsJSON, reposJSON string, err error) {
	authors, repos = names(authors), names(repos)

	switch {
	case !slices.Contains(Levels(), level):
		return "", "", fmt.Errorf("%w: level %q", ErrRule, level)
	case len(authors) == 0 && len(repos) == 0:
		return "", "", fmt.Errorf("%w: it names no author and no repo", ErrRule)
	}

	a, _ := json.Marshal(authors) //nolint:errchkjson // strings
	r, _ := json.Marshal(repos)   //nolint:errchkjson // strings

	return string(a), string(r), nil
}

// Drop deletes a rule.
func (rs *Rules) Drop(ctx context.Context, id int64) error {
	res, err := rs.DB.ExecContext(ctx, `DELETE FROM review_rule WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("drop rule %d: %w", id, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: no rule %d", ErrRule, id)
	}

	return nil
}

// List is every rule, oldest first.
func (rs *Rules) List(ctx context.Context) ([]Rule, error) {
	out, err := rs.load(ctx)
	if err != nil {
		return nil, err
	}

	return out, rs.resolve(out)
}

// refuseTwin is ErrRule when a rule other than skip twins r.
func (rs *Rules) refuseTwin(ctx context.Context, skip int64, r *Rule) error {
	existing, err := rs.load(ctx)
	if err != nil {
		return err
	}

	existing = slices.DeleteFunc(existing, func(x Rule) bool { return x.ID == skip })

	if dup := duplicate(existing, r); dup != 0 {
		return fmt.Errorf("%w: duplicate of rule #%d", ErrRule, dup)
	}

	return nil
}

func (rs *Rules) load(ctx context.Context) ([]Rule, error) {
	rows, err := rs.DB.QueryContext(ctx, `SELECT id, authors, repos, level, created FROM review_rule ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Rule

	for rows.Next() {
		var (
			r    Rule
			a, p string
		)

		if err = rows.Scan(&r.ID, &a, &p, &r.Level, &r.Created); err != nil {
			return nil, fmt.Errorf("rules: %w", err)
		}

		if err = errors.Join(json.Unmarshal([]byte(a), &r.Authors), json.Unmarshal([]byte(p), &r.Repos)); err != nil {
			return nil, fmt.Errorf("rule %d: %w", r.ID, err)
		}

		out = append(out, r)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}

	return out, nil
}

// resolve fills each rule's Paths and Notes from the checkouts, listed only when a rule names a repo by its last name.
func (rs *Rules) resolve(rules []Rule) error {
	short := func(r Rule) bool {
		return slices.ContainsFunc(r.Repos, func(n string) bool { return !strings.Contains(n, "/") })
	}

	if !slices.ContainsFunc(rules, short) {
		return nil
	}

	var repos []string

	if rs.Repos != nil {
		var err error
		if repos, err = rs.Repos(); err != nil {
			return fmt.Errorf("rules: %w", err)
		}
	}

	for k := range rules {
		Resolve(&rules[k], repos)
	}

	return nil
}

// Resolve sets the rule's Paths and Notes for its repos named by their last name.
func Resolve(r *Rule, repos []string) {
	r.Paths, r.Notes = nil, nil

	for _, n := range r.Repos {
		if strings.Contains(n, "/") {
			continue
		}

		var hits []string

		for _, p := range repos {
			if path.Base(p) == n {
				hits = append(hits, p)
			}
		}

		switch len(hits) {
		case 0:
			r.Notes = append(r.Notes, n+": no repo under REPOS has this name")
		case 1:
			r.Paths = append(r.Paths, hits[0])
		default:
			r.Notes = append(r.Notes, fmt.Sprintf("%s: names %s, so it matches none; give the path", n, strings.Join(hits, " and ")))
		}
	}
}

// Match is the rule that takes an MR of author in repo: the most specific, an author and a repo over either alone; on a
// tie the more cautious level.
func Match(rules []Rule, author, repo string) (Rule, bool) {
	var (
		best Rule
		rank = -1
	)

	for k := range rules {
		r := &rules[k]
		if !r.matches(author, repo) {
			continue
		}

		n := 0
		if len(r.Authors) > 0 && len(r.Repos) > 0 {
			n = 1
		}

		if n > rank || n == rank && slices.Index(Levels(), r.Level) < slices.Index(Levels(), best.Level) {
			best, rank = *r, n
		}
	}

	return best, rank >= 0
}

// Overridden maps the id of each rule that never applies to the lowest id of a rule that takes all its MRs at the same
// specificity and an equal or more cautious level. Names compare as written.
func Overridden(rules []Rule) map[int64]int64 {
	out := map[int64]int64{}

	for i := range rules {
		a := &rules[i]

		for j := range rules {
			if b := &rules[j]; i != j && overrides(b, a) {
				if id, ok := out[a.ID]; !ok || b.ID < id {
					out[a.ID] = b.ID
				}
			}
		}
	}

	return out
}

// overrides reports whether b takes all of a's MRs at a's specificity and a more cautious level, or an equal one and a
// lower id, which Match prefers.
func overrides(b, a *Rule) bool {
	levels := Levels()

	if specific(a) != specific(b) || !covers(b.Authors, a.Authors) || !covers(b.Repos, a.Repos) {
		return false
	}

	bi, ai := slices.Index(levels, b.Level), slices.Index(levels, a.Level)

	return bi < ai || bi == ai && b.ID < a.ID
}

func twins(a, b *Rule) bool {
	return a.Level == b.Level && sameSet(a.Authors, b.Authors) && sameSet(a.Repos, b.Repos)
}

// duplicate is the id of the rule that twins r, else 0.
func duplicate(rules []Rule, r *Rule) int64 {
	for k := range rules {
		if twins(&rules[k], r) {
			return rules[k].ID
		}
	}

	return 0
}

func specific(r *Rule) bool { return len(r.Authors) > 0 && len(r.Repos) > 0 }

// covers reports whether the list of b takes every name of a's.
func covers(b, a []string) bool {
	if len(b) == 0 {
		return true
	}

	return len(a) > 0 && !slices.ContainsFunc(a, func(n string) bool { return !slices.Contains(b, n) })
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)

	return slices.Equal(x, y)
}

// String is one line of the rule.
func (r *Rule) String() string {
	line := fmt.Sprintf("#%d %s: authors %s, repos %s", r.ID, r.Level, orAny(r.Authors), orAny(r.Repos))
	if len(r.Notes) > 0 {
		line += " (" + strings.Join(r.Notes, "; ") + ")"
	}

	return line
}

func (r *Rule) matches(author, repo string) bool {
	return (len(r.Authors) == 0 || slices.Contains(r.Authors, author)) &&
		(len(r.Repos) == 0 || slices.Contains(r.Repos, repo) || slices.Contains(r.Paths, repo))
}

func orAny(list []string) string {
	if len(list) == 0 {
		return "any"
	}

	return strings.Join(list, ", ")
}

// names trims, drops empty and repeated names.
func names(list []string) []string {
	out := []string{}

	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}

	return out
}

func (rs *Rules) now() time.Time {
	if rs.Now == nil {
		return time.Now()
	}

	return rs.Now()
}
