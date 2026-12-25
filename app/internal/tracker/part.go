package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/lang"
)

const (
	DocSpec    = "spec"
	DocThreads = "threads"

	EventMR = "item.mr"

	originTask = "task:"
)

var partName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// HostBranch is the branch of the host or released UI worktree patrol makes for a task.
func HostBranch(task string) string { return task + "-devkube" }

// PartSpec is one part of a task's design: one branch in one repo.
type PartSpec struct {
	Name         string   `json:"name"`
	Repo         string   `json:"repo"`
	Branch       string   `json:"branch"`
	Title        string   `json:"title"`
	Items        []string `json:"items"`
	DoneWhen     []string `json:"done_when"`
	Size         string   `json:"size"`
	After        []string `json:"after,omitempty"`       // names of the parts whose merge this one waits for
	AfterItems   []int64  `json:"after_items,omitempty"` // ids of the Next items whose close this one waits for
	TeamReview   *bool    `json:"team_review,omitempty"` // nil: the team reviews its MR
	Instructions []int64  `json:"instructions,omitempty"`
	Test         []string `json:"test,omitempty"` // what to check in the devkube; empty: no test step
	Host         string   `json:"host,omitempty"` // an unmerged part whose worktree hosts the test; empty: the host repo's default branch
	UI           string   `json:"ui,omitempty"`   // the UI repo whose released pages the test opens on this part's devkube
}

// Threads is how the foreman sorted the open threads of a part's team review.
type Threads struct {
	Threads []Thread `json:"threads"`
}

// Thread is one MR discussion: Fix sends it to the coder, Question to the user, else it gets a reply.
type Thread struct {
	ID       string `json:"id"` // the GitLab discussion id
	Fix      bool   `json:"fix,omitempty"`
	Question bool   `json:"question,omitempty"`
	Note     string `json:"note,omitempty"`
	Path     string `json:"path,omitempty"` // Path, Line and Author: filled by patrol from the MR, not by the foreman
	Line     int    `json:"line,omitempty"`
	Author   string `json:"author,omitempty"`
	Text     string `json:"text,omitempty"` // the author's own words, filled by patrol like Path
}

// Fixes says a thread needs a code change.
func (t *Threads) Fixes() bool {
	return slices.ContainsFunc(t.Threads, func(x Thread) bool { return x.Fix })
}

// Questions says a thread waits on the user's answer.
func (t *Threads) Questions() bool {
	return slices.ContainsFunc(t.Threads, func(x Thread) bool { return x.Question })
}

// Thread is the sorted thread with the discussion id; false when there is none.
func (t *Threads) Thread(id string) (Thread, bool) {
	i := slices.IndexFunc(t.Threads, func(x Thread) bool { return x.ID == id })
	if i < 0 {
		return Thread{}, false
	}

	return t.Threads[i], true
}

func (t *Threads) check() error {
	if len(t.Threads) == 0 {
		return invalid("threads: none")
	}

	seen := map[string]bool{}

	for _, x := range t.Threads {
		switch {
		case strings.TrimSpace(x.ID) == "" || seen[x.ID]:
			return invalid("thread id %q", x.ID)
		case x.Fix && x.Question:
			return invalid("thread %s is both a fix and a question", x.ID)
		}

		seen[x.ID] = true
	}

	return nil
}

func (p *PartSpec) check(user string) error {
	p.Title = strings.TrimSpace(p.Title)

	if err := p.checkPlace(); err != nil {
		return err
	}

	if err := p.checkLinks(); err != nil {
		return err
	}

	switch {
	case p.Title == "" || strings.Contains(p.Title, "\n"):
		return invalid("part %s title must be one non-empty line", p.Name)
	case len(p.Items) == 0 || len(p.DoneWhen) == 0:
		return invalid("part %s needs items and done_when", p.Name)
	case !slices.Contains([]string{SizeS, SizeM, SizeL}, p.Size):
		return invalid("part %s size %q", p.Name, p.Size)
	case slices.ContainsFunc(p.Test, func(c string) bool { return strings.TrimSpace(c) == "" }):
		return invalid("part %s has a blank test check", p.Name)
	}

	return p.lint(user)
}

func (p *PartSpec) checkLinks() error {
	switch {
	case slices.Contains(p.After, p.Name):
		return invalid("part %s waits for itself", p.Name)
	case p.Host == p.Name || p.Host != "" && !partName.MatchString(p.Host):
		return invalid("part %s host %q", p.Name, p.Host)
	case slices.ContainsFunc(p.AfterItems, func(n int64) bool { return n <= 0 }):
		return invalid("part %s waits for a Next item with no id", p.Name)
	}

	return p.checkUI()
}

func (p *PartSpec) checkUI() error {
	switch {
	case p.UI == "":
		return nil
	case !cleanRepo(p.UI):
		return invalid("part %s ui %q", p.Name, p.UI)
	case len(p.Test) == 0:
		return invalid("part %s has ui %s and no test", p.Name, p.UI)
	case p.Host != "":
		return invalid("part %s has both ui %s and host %s", p.Name, p.UI, p.Host)
	}

	return nil
}

// cleanRepo says repo is a clean path that stays under REPOS.
func cleanRepo(repo string) bool {
	return repo != "" && !path.IsAbs(repo) && path.Clean(repo) == repo && !strings.HasPrefix(repo, "..")
}

func (p *PartSpec) lint(user string) error {
	if err := lang.CheckTitle(p.Title, user); err != nil {
		return invalid("part %s title: %v", p.Name, err)
	}

	for _, d := range p.DoneWhen {
		if err := lang.CheckText(d); err != nil {
			return invalid("part %s done_when: %v", p.Name, err)
		}
	}

	return nil
}

func (p *PartSpec) checkPlace() error {
	switch {
	case !partName.MatchString(p.Name):
		return invalid("part name %q", p.Name)
	case !cleanRepo(p.Repo):
		return invalid("part %s repo %q", p.Name, p.Repo)
	case strings.TrimSpace(p.Branch) == "" || strings.ContainsAny(p.Branch, " \n"):
		return invalid("part %s branch %q", p.Name, p.Branch)
	}

	return nil
}

// FileParts files the specs as parts of task, each with its spec; a part with `after` waits on those parts until
// they are merged. An after name is a part of the batch or one the task has.
func (s *Store) FileParts(ctx context.Context, task, actor string, specs []PartSpec) ([]int64, error) {
	if strings.TrimSpace(task) == "" || strings.ContainsAny(task, " \n") {
		return nil, invalid("task %q", task)
	}

	if err := s.CheckSpecs(specs); err != nil {
		return nil, err
	}

	var ids []int64

	err := s.change(ctx, func(t *txn) error {
		ids = nil

		byName, err := t.partNames(ctx, task)
		if err != nil {
			return err
		}

		for k := range specs {
			id, err := t.filePart(ctx, task, actor, &specs[k], byName)
			if err != nil {
				return err
			}

			ids, byName[specs[k].Name] = append(ids, id), id
		}

		for k := range specs {
			if err := t.waitAfter(ctx, ids[k], actor, task, &specs[k], byName); err != nil {
				return err
			}
		}

		return nil
	})

	return ids, err
}

// CheckSpecs is the Store's CheckSpecs without the user's language, whose script rule it skips.
func CheckSpecs(specs []PartSpec) error { return checkSpecs(specs, "") }

// CheckSpecs checks each spec, its title against the user's language, the names and branches being unique and the after
// names free of cycles within the batch.
func (s *Store) CheckSpecs(specs []PartSpec) error { return checkSpecs(specs, s.userLanguage()) }

func checkSpecs(specs []PartSpec, user string) error {
	if len(specs) == 0 {
		return invalid("no parts")
	}

	after := map[string][]string{}
	branches := map[string]bool{}

	for k := range specs {
		p := &specs[k]
		if err := p.check(user); err != nil {
			return err
		}

		if _, dup := after[p.Name]; dup {
			return invalid("part %s named twice", p.Name)
		}

		if branches[p.Repo+" "+p.Branch] {
			return invalid("branch %s in %s named twice", p.Branch, p.Repo)
		}

		after[p.Name], branches[p.Repo+" "+p.Branch] = p.After, true
	}

	return acyclic(after)
}

// acyclic refuses parts that wait for each other.
func acyclic(after map[string][]string) error {
	const (
		onPath = iota + 1
		checked
	)

	state := map[string]int{}

	var visit func(string) error

	visit = func(n string) error {
		switch state[n] {
		case onPath:
			return invalid("parts wait for each other through %s", n)
		case checked:
			return nil
		}

		state[n] = onPath
		for _, d := range after[n] {
			if err := visit(d); err != nil {
				return err
			}
		}

		state[n] = checked

		return nil
	}

	for _, n := range slices.Sorted(maps.Keys(after)) {
		if err := visit(n); err != nil {
			return err
		}
	}

	return nil
}

func (t *txn) partNames(ctx context.Context, task string) (map[string]int64, error) {
	rows, err := t.QueryContext(ctx, `SELECT name, id FROM item WHERE kind = 'part' AND task = ? AND name != ''`, task)
	if err != nil {
		return nil, fmt.Errorf("parts of %s: %w", task, err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]int64{}

	for rows.Next() {
		var (
			name string
			id   int64
		)

		if err = rows.Scan(&name, &id); err != nil {
			return nil, fmt.Errorf("parts of %s: %w", task, err)
		}

		out[name] = id
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("parts of %s: %w", task, err)
	}

	return out, nil
}

func (t *txn) filePart(ctx context.Context, task, actor string, p *PartSpec, byName map[string]int64) (int64, error) {
	if _, ok := byName[p.Name]; ok {
		return 0, invalid("%s has a part %s", task, p.Name)
	}

	id, err := t.file(ctx, &NewItem{Kind: KindPart, Origin: originTask + task, Title: p.Title, Task: task, Name: p.Name,
		Repo: p.Repo, Branch: p.Branch})
	if err != nil {
		return 0, err
	}

	if _, err = t.putDoc(ctx, id, DocSpec, actor, p); err != nil {
		return 0, err
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET size = ? WHERE id = ?`, p.Size, id); err != nil {
		return 0, fmt.Errorf("part %s: %w", p.Name, err)
	}

	if _, err = t.shapePart(ctx, id, task, p.Repo, p); err != nil {
		return 0, err
	}

	return id, nil
}

// ShapePart sets the part's shape from its spec, a bare part's from its size, and the task's ship_auto.
func (s *Store) ShapePart(ctx context.Context, id int64) (Shape, error) {
	var sh Shape

	err := s.change(ctx, func(t *txn) error {
		i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if i.Kind != KindPart {
			return invalid("#%d is no part", id)
		}

		spec := PartSpec{Size: cmp.Or(i.Size, SizeM)}
		if derr := t.latestInto(ctx, id, DocSpec, &spec); derr != nil {
			return derr
		}

		sh, err = t.shapePart(ctx, id, i.Task, i.Repo, &spec)

		return err
	})

	return sh, err
}

func (t *txn) shapePart(ctx context.Context, id int64, task, repo string, p *PartSpec) (Shape, error) {
	var shipAuto bool

	err := t.QueryRowContext(ctx, `SELECT ship_auto FROM task WHERE key = ?`, task).Scan(&shipAuto)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Shape{}, fmt.Errorf("ship_auto of %s: %w", task, err)
	}

	sh := DerivePartShape(p, shipAuto, t.bounds)
	if t.noReview != nil && t.noReview(repo) {
		sh.TeamReview = false
	}

	err = t.setShape(ctx, id, &sh)

	return sh, err
}

// SetShape stores the item's shape as it is.
func (s *Store) SetShape(ctx context.Context, id int64, sh *Shape) error {
	return s.change(ctx, func(t *txn) error { return t.setShape(ctx, id, sh) })
}

func (t *txn) setShape(ctx context.Context, id int64, sh *Shape) error {
	raw, err := json.Marshal(sh)
	if err != nil {
		return fmt.Errorf("shape: %w", err)
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET shape = ?, updated = ? WHERE id = ?`, string(raw), t.at, id); err != nil {
		return fmt.Errorf("shape of #%d: %w", id, err)
	}

	return nil
}

// Spec is the part's newest spec; false for a part filed bare.
func (s *Store) Spec(ctx context.Context, id int64) (PartSpec, bool, error) {
	var (
		spec PartSpec
		raw  string
	)

	err := s.db.QueryRowContext(ctx, `SELECT body FROM item_doc WHERE item = ? AND kind = ? ORDER BY version DESC LIMIT 1`,
		id, DocSpec).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return spec, false, nil
	}

	if err == nil {
		err = json.Unmarshal([]byte(raw), &spec)
	}

	if err != nil {
		return spec, false, fmt.Errorf("spec of #%d: %w", id, err)
	}

	return spec, true, nil
}

// AmendPart stores a redesign's spec of an open part with the same name, repo and branch: it is reshaped and waits
// anew on its after parts not merged; a part taken closes its asks and reruns plan, or code without one.
func (s *Store) AmendPart(ctx context.Context, id int64, actor string, spec *PartSpec) error {
	if err := spec.check(s.userLanguage()); err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		i, sh, err := t.respec(ctx, id, actor, spec)
		if err != nil {
			return err
		}

		if i.State == StateNew || i.State == StateWaiting && i.Waiting.Reason == WaitDep || stuckOnDeps(&i) {
			return t.rewait(ctx, &i, actor, spec)
		}

		if rerr := t.reopen(ctx, &i, actor); rerr != nil {
			return rerr
		}

		step := StepCode
		if sh.Plan {
			step = StepPlan
		}

		if merr := t.markRetried(ctx, id, actor, step); merr != nil {
			return merr
		}

		return t.waitOnAfter(ctx, &i, actor, spec)
	})
}

// waitOnAfter puts a working part to wait on its after parts not merged and open Next items; with none it stays working.
func (t *txn) waitOnAfter(ctx context.Context, i *Item, actor string, spec *PartSpec) error {
	byName, err := t.partNames(ctx, i.Task)
	if err != nil {
		return err
	}

	open, _, _, err := t.unmerged(ctx, i.ID, i.Task, spec, byName)
	if err != nil || len(open) == 0 {
		return err
	}

	return t.setState(ctx, i.ID, actor, StateWaiting, Waiting{Reason: WaitDep, Ref: strings.Join(open, " ")})
}

// reopen closes the open asks of an asking part and puts it back to work.
func (t *txn) reopen(ctx context.Context, i *Item, actor string) error {
	if i.State != StateAsking {
		return nil
	}

	if err := t.closeAsks(ctx, i.ID); err != nil {
		return err
	}

	return t.setStateKeep(ctx, i.ID, actor, StateWorking, Waiting{})
}

// respec stores the open part's new spec, size, title and shape.
func (t *txn) respec(ctx context.Context, id int64, actor string, spec *PartSpec) (Item, Shape, error) {
	i, err := scanItem(t.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
	if err != nil {
		return i, Shape{}, fmt.Errorf("item %d: %w", id, err)
	}

	switch {
	case i.Kind != KindPart || !i.Open():
		return i, Shape{}, invalid("#%d is no open part", id)
	case i.Name != spec.Name || i.Repo != spec.Repo || i.Branch != spec.Branch:
		return i, Shape{}, invalid("part %s keeps its name, repo and branch", i.Name)
	}

	if _, err = t.putDoc(ctx, id, DocSpec, actor, spec); err != nil {
		return i, Shape{}, err
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET size = ?, title = ? WHERE id = ?`, spec.Size, spec.Title, id); err != nil {
		return i, Shape{}, fmt.Errorf("part %s: %w", spec.Name, err)
	}

	sh, err := t.shapePart(ctx, id, i.Task, i.Repo, spec)
	if err != nil {
		return i, sh, err
	}

	err = t.keepSkips(ctx, id, &sh, i.Extra.Skips)

	return i, sh, err
}

// keepSkips turns off again the shape flag of each step the user skipped.
func (t *txn) keepSkips(ctx context.Context, id int64, sh *Shape, skips map[string]string) error {
	if len(skips) == 0 {
		return nil
	}

	for step := range skips {
		SkipShape(sh, step)
	}

	return t.setShape(ctx, id, sh)
}

// rewait has a part not yet taken wait on its after parts not merged and open Next items, or none.
func (t *txn) rewait(ctx context.Context, i *Item, actor string, spec *PartSpec) error {
	byName, err := t.partNames(ctx, i.Task)
	if err != nil {
		return err
	}

	open, _, _, err := t.unmerged(ctx, i.ID, i.Task, spec, byName)
	if err != nil {
		return err
	}

	to, w := StateNew, Waiting{}
	if len(open) > 0 {
		to, w = StateWaiting, Waiting{Reason: WaitDep, Ref: strings.Join(open, " ")}
	}

	if to == i.State && w == i.Waiting {
		return nil
	}

	return t.setState(ctx, i.ID, actor, to, w)
}

// Parts is the task's parts, settled ones too, in filing order.
func (s *Store) Parts(ctx context.Context, task string) ([]Item, error) {
	return s.items(ctx, `WHERE kind = 'part' AND task = ? ORDER BY id`, task)
}

// MRPart is the open part that holds an MR: its newest step, whether it waits for the user, and whether it rebases.
type MRPart struct {
	ID     int64  `json:"id"`
	Step   string `json:"step"`
	Asks   bool   `json:"asks"`
	Rebase bool   `json:"rebase"`
}

// settleRebase drops a stopped task's rebase; the retry to code may not have opened its step yet.
func (p *MRPart) settleRebase(stopped bool) {
	p.Rebase = p.Rebase && !stopped
	if p.Rebase && (p.Step == StepTeamReview || p.Step == StepMerged || p.Step == StepRollout) {
		p.Step = StepCode
	}
}

// MRParts maps an MR URL to its newest part that asks the user, works its team review or has a pending rebase.
func (s *Store) MRParts(ctx context.Context) (map[string]MRPart, error) {
	done, err := json.Marshal(SettledStates())
	if err != nil {
		return nil, fmt.Errorf("mr parts: %w", err)
	}

	// A part follows its task's run: a stopped one works only through the agent step still open.
	rows, err := s.db.QueryContext(ctx, `SELECT mr, id, state, waiting_reason, shape,
		coalesce((SELECT step FROM item_step WHERE item = item.id ORDER BY id DESC LIMIT 1), ''),
		EXISTS (SELECT 1 FROM task WHERE key = item.task AND run = ?) AND
			NOT EXISTS (SELECT 1 FROM item_step WHERE item = item.id AND ended = 0 AND role != ?),
		EXISTS (SELECT 1 FROM worktree_rebase WHERE repo = item.repo AND branch = item.branch)
		FROM item WHERE kind = 'part' AND mr != '' AND state NOT IN (SELECT value FROM json_each(?))
		ORDER BY id`, RunStop, RolePatrol, string(done))
	if err != nil {
		return nil, fmt.Errorf("mr parts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]MRPart{}

	for rows.Next() {
		var (
			url, reason, raw string
			state            State
			p                MRPart
			shape            Shape
			stopped          bool
		)

		if err = rows.Scan(&url, &p.ID, &state, &reason, &raw, &p.Step, &stopped, &p.Rebase); err != nil {
			return nil, fmt.Errorf("mr parts: %w", err)
		}

		if err = json.Unmarshal([]byte(raw), &shape); err != nil {
			return nil, fmt.Errorf("part %d shape: %w", p.ID, err)
		}

		p.Asks = state == StateAsking || state == StateWaiting && reason == WaitUserAction
		works := !stopped && shape.TeamReview && p.Step != "" && p.Step != StepMerged && p.Step != StepRollout

		p.settleRebase(stopped)

		if p.Asks || works || p.Rebase {
			out[url] = p
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("mr parts: %w", err)
	}

	return out, nil
}

// PartOf is the task's part on repo and branch; ErrNoItem when there is none.
func (s *Store) PartOf(ctx context.Context, task, repo, branch string) (Item, error) {
	return s.one(ctx, `WHERE kind = 'part' AND task = ? AND repo = ? AND branch = ?`, task, repo, branch)
}

// ByMR is the part whose MR is url; ErrNoItem when there is none.
func (s *Store) ByMR(ctx context.Context, url string) (Item, error) {
	if url == "" {
		return Item{}, fmt.Errorf("%w: empty MR", ErrNoItem)
	}

	return s.one(ctx, `WHERE kind = 'part' AND mr = ? ORDER BY id DESC LIMIT 1`, url)
}

func (s *Store) one(ctx context.Context, clause string, args ...any) (Item, error) {
	list, err := s.items(ctx, clause, args...)
	if err != nil {
		return Item{}, err
	}

	if len(list) == 0 {
		return Item{}, fmt.Errorf("%w: %v", ErrNoItem, args)
	}

	return list[0], nil
}

// EnsurePart is the task's part on repo and branch, filed bare when the task has none there.
func (s *Store) EnsurePart(ctx context.Context, task, repo, branch string) (Item, error) {
	it, err := s.PartOf(ctx, task, repo, branch)
	if !errors.Is(err, ErrNoItem) {
		return it, err
	}

	name := strings.TrimPrefix(branch, task+"-")
	if name == branch {
		name = path.Base(repo)
	}

	_, err = s.File(ctx, &NewItem{Kind: KindPart, Origin: originTask + task, Title: path.Base(repo) + " " + branch, Task: task,
		Name: name, Repo: repo, Branch: branch})
	if err != nil {
		return Item{}, err
	}

	return s.PartOf(ctx, task, repo, branch)
}

// SetMR links the part to its MR.
func (s *Store) SetMR(ctx context.Context, id int64, actor, url string) error {
	return s.change(ctx, func(t *txn) error {
		task, err := t.partTask(ctx, id)
		if err != nil {
			return err
		}

		if _, err = t.ExecContext(ctx, `UPDATE item SET mr = ?, updated = ? WHERE id = ?`, url, t.at, id); err != nil {
			return fmt.Errorf("part %d mr: %w", id, err)
		}

		return t.logTask(ctx, EventMR, actor, task, id, map[string]string{"mr": url})
	})
}

// SetMerged records the part's merge commit, an empty sha keeping the stored one; the part stays open for its rollout,
// unless no merge commit is known, when nothing can roll out and it settles done, as does a new part with no spec.
func (s *Store) SetMerged(ctx context.Context, id int64, actor, sha string) error {
	return s.change(ctx, func(t *txn) error {
		if _, err := t.partTask(ctx, id); err != nil {
			return err
		}

		var (
			st     State
			stored string
			spec   bool
		)

		err := t.QueryRowContext(ctx, `UPDATE item SET sha = coalesce(nullif(?, ''), sha), updated = ? WHERE id = ?
			RETURNING state, sha`, sha, t.at, id).Scan(&st, &stored)
		if err != nil {
			return fmt.Errorf("part %d sha: %w", id, err)
		}

		err = t.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM item_doc WHERE item = ? AND kind = ?)`, id, DocSpec).Scan(&spec)
		if err != nil {
			return fmt.Errorf("part %d spec: %w", id, err)
		}

		if st == StateDone || stored != "" && st != StateWontfix && (st != StateNew || spec) {
			return nil
		}

		return t.setState(ctx, id, actor, StateDone, Waiting{})
	})
}

func (t *txn) partTask(ctx context.Context, id int64) (string, error) {
	var task string

	err := t.QueryRowContext(ctx, `SELECT task FROM item WHERE id = ? AND kind = 'part'`, id).Scan(&task)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: part %d", ErrNoItem, id)
	}

	if err != nil {
		return "", fmt.Errorf("part %d: %w", id, err)
	}

	return task, nil
}

// DropParts deletes the task's parts on repo and branch, or every part of it when repo is empty, with their rows.
func (s *Store) DropParts(ctx context.Context, task, repo, branch string) error {
	ids, err := s.partIDs(ctx, task, repo, branch)
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		for _, id := range ids {
			if err := t.deleteItem(ctx, id); err != nil {
				return err
			}
		}

		return nil
	})
}

func (s *Store) partIDs(ctx context.Context, task, repo, branch string) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM item WHERE kind = 'part' AND task = ?1
		AND (?2 = '' OR repo = ?2 AND branch = ?3)`, task, repo, branch)
	if err != nil {
		return nil, fmt.Errorf("drop parts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64

	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("drop parts: %w", err)
		}

		ids = append(ids, id)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("drop parts: %w", err)
	}

	return ids, nil
}

// latestInto reads the newest doc of the kind into v; v stays zero when the item has none.
func (t *txn) latestInto(ctx context.Context, id int64, kind string, v any) error {
	var raw string

	err := t.QueryRowContext(ctx, `SELECT body FROM item_doc WHERE item = ? AND kind = ? ORDER BY version DESC LIMIT 1`,
		id, kind).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	if err = json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	return nil
}
