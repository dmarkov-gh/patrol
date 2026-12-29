package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/journal"
)

// Fields and ops of a GroomChange.
const (
	ChangeCause    = "cause"
	ChangeFix      = "fix"
	ChangeDoneWhen = "done_when"
	ChangeSize     = "size"
	ChangeDeps     = "deps"
	ChangeTitle    = "title"

	ChangeTests    = "tests"
	ChangeNotDoing = "not_doing"

	OpAdded   = "added"
	OpRemoved = "removed"
	OpChanged = "changed"
)

// Doc is one version of a document.
type Doc struct {
	Version int             `json:"version"`
	At      int64           `json:"at"`
	Actor   string          `json:"actor"`
	Body    json.RawMessage `json:"body"`
}

// GroomChange is one difference between two versions of a groom or a plan; Key is a fix's or a plan file's path.
type GroomChange struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Key   string `json:"key,omitempty"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// DocVersion is a stored version; Changes is what a groom or plan version changed against the one before it.
type DocVersion struct {
	Doc `tstype:",extends"`

	Changes []GroomChange `json:"changes,omitempty"`
}

// Docs are all versions of a kind, oldest first; empty when there is none.
func (s *Store) Docs(ctx context.Context, id int64, kind string) ([]Doc, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, at, actor, body FROM item_doc WHERE item = ? AND kind = ?
		ORDER BY version`, id, kind)
	if err != nil {
		return nil, fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	defer func() { _ = rows.Close() }()

	out := []Doc{}

	for rows.Next() {
		var (
			d   Doc
			raw string
		)

		if err := rows.Scan(&d.Version, &d.At, &d.Actor, &raw); err != nil {
			return nil, fmt.Errorf("%s of #%d: %w", kind, id, err)
		}

		d.Body = json.RawMessage(raw)
		out = append(out, d)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	return out, nil
}

// ExpertCalls are the expert call events of an item, oldest first, each with its question and answer in the payload.
func (s *Store) ExpertCalls(ctx context.Context, id int64) ([]journal.Event, error) {
	card := &ItemView{}
	if err := s.fillCalls(ctx, map[int64]*ItemView{id: card}, oneItem(id)); err != nil {
		return nil, fmt.Errorf("expert calls of #%d: %w", id, err)
	}

	return card.Calls, nil
}

// DocHistory is Docs with, for a groom or a plan, each version's changes against the last one that decodes.
func (s *Store) DocHistory(ctx context.Context, id int64, kind string) ([]DocVersion, error) {
	docs, err := s.Docs(ctx, id, kind)
	if err != nil {
		return nil, err
	}

	out := make([]DocVersion, len(docs))

	switch kind {
	case DocGroom:
		diffVersions(docs, out, GroomChanges)
	case DocPlan:
		diffVersions(docs, out, PlanChanges)
	default:
		for i, d := range docs {
			out[i] = DocVersion{Doc: d}
		}
	}

	return out, nil
}

// WorkAt is when the newest groom version that added or changed a fix or done_when entry was stored, else the first
// version; 0 with no groom. A fix entry for a file the code step before it left outside the plan is no new work.
func (s *Store) WorkAt(ctx context.Context, id int64) (int64, error) {
	versions, err := s.DocHistory(ctx, id, DocGroom)
	if err != nil || len(versions) == 0 {
		return 0, err
	}

	steps, err := s.Steps(ctx, id, 0)
	if err != nil {
		return 0, err
	}

	for _, v := range slices.Backward(versions) {
		written := writtenOutside(steps, v.At)
		adds := func(c GroomChange) bool {
			if c.Op == OpRemoved {
				return false
			}

			return c.Field == ChangeDoneWhen || c.Field == ChangeFix && !slices.Contains(written, c.Key)
		}

		if slices.ContainsFunc(v.Changes, adds) {
			return v.At, nil
		}
	}

	return versions[0].At, nil
}

// writtenOutside are the files outside the plan of the newest done code step started before at, plus those any such
// step was granted open.
func writtenOutside(steps []Step, at int64) []string {
	before := slices.DeleteFunc(slices.Clone(steps), func(s Step) bool { return s.Started >= at })

	st := lastDoneCode(before)
	if st == nil {
		return nil
	}

	out := contract.PlanOnly(st.Output.Findings)

	for k := range before {
		for p, g := range before[k].Output.GrantedBy {
			if before[k].Step == StepCode && before[k].Result == ResDone && g.By == GrantOpen {
				out = append(out, p)
			}
		}
	}

	return out
}

func diffVersions[T any](docs []Doc, out []DocVersion, diff func(prev, next *T) []GroomChange) {
	var prev *T

	for i, d := range docs {
		out[i] = DocVersion{Doc: d}

		var v T
		if json.Unmarshal(d.Body, &v) != nil {
			continue
		}

		if prev != nil {
			out[i].Changes = diff(prev, &v)
		}

		prev = &v
	}
}

// GroomChanges is what next changed against prev, in the order cause, fix, done_when, size, deps, title; a nil prev
// counts as an empty groom.
func GroomChanges(prev, next *Groom) []GroomChange {
	if next == nil {
		return nil
	}

	if prev == nil {
		prev = &Groom{}
	}

	var out []GroomChange

	if strings.TrimSpace(prev.Cause) != strings.TrimSpace(next.Cause) {
		out = append(out, GroomChange{Field: ChangeCause, Op: OpChanged, From: prev.Cause, To: next.Cause})
	}

	out = append(out, fixChanges(prev.Fix, next.Fix)...)
	out = append(out, doneWhenChanges(prev.DoneWhen, next.DoneWhen)...)

	if prev.Size != next.Size {
		out = append(out, GroomChange{Field: ChangeSize, Op: OpChanged, From: prev.Size, To: next.Size})
	}

	if from, to := depsText(prev.Deps), depsText(next.Deps); from != to {
		out = append(out, GroomChange{Field: ChangeDeps, Op: OpChanged, From: from, To: to})
	}

	if prev.Title != next.Title {
		out = append(out, GroomChange{Field: ChangeTitle, Op: OpChanged, From: prev.Title, To: next.Title})
	}

	return out
}

func fixKey(f Fix) string {
	if p, err := cleanPath(f.Path); err == nil {
		return p
	}

	return strings.TrimSpace(f.Path)
}

func fixMap(fixes []Fix) map[string]string {
	m := make(map[string]string, len(fixes))

	for _, f := range fixes {
		m[fixKey(f)] = f.Change
	}

	return m
}

func fixChanges(prev, next []Fix) []GroomChange {
	before, after := fixMap(prev), fixMap(next)

	var out []GroomChange

	for _, f := range next {
		key := fixKey(f)

		from, had := before[key]

		switch {
		case !had:
			out = append(out, GroomChange{Field: ChangeFix, Op: OpAdded, Key: key, To: after[key]})
		case strings.TrimSpace(from) != strings.TrimSpace(after[key]):
			out = append(out, GroomChange{Field: ChangeFix, Op: OpChanged, Key: key, From: from, To: after[key]})
		}

		delete(before, key)
	}

	for _, f := range prev {
		key := fixKey(f)
		if from, left := before[key]; left {
			out = append(out, GroomChange{Field: ChangeFix, Op: OpRemoved, Key: key, From: from})
			delete(before, key)
		}
	}

	return out
}

// doneWhenChanges compares a line by its text alone when its earlier or later version has no way of checking.
func doneWhenChanges(prev, next []DoneLine) []GroomChange {
	return lineChanges(ChangeDoneWhen, comparedWith(prev, next), comparedWith(next, prev))
}

// comparedWith are the lines whole, but the text alone where the line, or one of its text in other, has no By.
func comparedWith(lines, other []DoneLine) []string {
	out := make([]string, len(lines))

	for k := range lines {
		l := &lines[k]
		bare := slices.ContainsFunc(other, func(o DoneLine) bool { return o.Text == l.Text && o.By == "" })

		out[k] = l.String()
		if bare {
			out[k] = l.Text
		}
	}

	return out
}

func lineChanges(field string, prev, next []string) []GroomChange {
	var out []GroomChange

	for _, line := range next {
		if !slices.Contains(prev, line) {
			out = append(out, GroomChange{Field: field, Op: OpAdded, To: line})
		}
	}

	for _, line := range prev {
		if !slices.Contains(next, line) {
			out = append(out, GroomChange{Field: field, Op: OpRemoved, From: line})
		}
	}

	return out
}

// PlanChanges is what next changed against prev, in the order cause, files by path, tests, not_doing; a nil prev
// counts as an empty plan.
func PlanChanges(prev, next *Plan) []GroomChange {
	if next == nil {
		return nil
	}

	if prev == nil {
		prev = &Plan{}
	}

	var out []GroomChange

	if strings.TrimSpace(prev.Cause) != strings.TrimSpace(next.Cause) {
		out = append(out, GroomChange{Field: ChangeCause, Op: OpChanged, From: prev.Cause, To: next.Cause})
	}

	out = append(out, fixChanges(planFixes(prev.Files), planFixes(next.Files))...)
	out = append(out, lineChanges(ChangeTests, testLines(prev.Tests), testLines(next.Tests))...)
	out = append(out, lineChanges(ChangeNotDoing, prev.NotDoing, next.NotDoing)...)

	return out
}

func planFixes(files []contract.File) []Fix {
	out := make([]Fix, len(files))

	for i, f := range files {
		out[i] = Fix{Path: f.Path, Change: f.Change}
	}

	return out
}

func depsText(deps []int64) string {
	sorted := slices.Compact(slices.Sorted(slices.Values(deps)))
	parts := make([]string, len(sorted))

	for i, d := range sorted {
		parts[i] = strconv.FormatInt(d, 10)
	}

	return strings.Join(parts, ",")
}
