package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/store"
)

const (
	WaitDep        = "dep"
	WaitUserAction = "user_action"
	WaitReload     = "reload"
	WaitOverlap    = "overlap"
	WaitAuthor     = "author"
	WaitMR         = "mr"      // a review waits for its MR's draft, unfinished or failed pipeline
	WaitFeature    = "feature" // a part waits for a feature to be ready, Ref its name; not the user's move
	WaitDevkube    = "devkube" // a part waits for the devkube namespace; not the user's move
	WaitSlot       = "slot"    // an issue answered out of asking waits for a free slot; not the user's move
	// WaitDeferred is a part the user deferred on its Ship ask, Ref "", `#N` or a task key; not the user's move.
	WaitDeferred = "deferred"

	// RefProposals is the Ref of a user_action wait patrol lifts itself once no proposal is open.
	RefProposals = "waits for the proposals to be applied"

	OriginUser    = "user"
	OriginSteward = "steward"
	OriginArea    = "area:" // + the agent's name

	OriginRenovator = OriginArea + "renovator"
)

var origin = regexp.MustCompile(`^(user|steward|duty:\S+|area:[a-z][a-z-]*|review:\d+|task:\S+)$`)

func waitReasons() []string {
	return []string{WaitDep, WaitUserAction, WaitReload, WaitOverlap, WaitAuthor, WaitMR, WaitFeature, WaitDevkube, WaitSlot, WaitDeferred}
}

// next is the states a state may move to; the flow engine is the only caller beyond groom and close.
func next(kind Kind, state State) []State {
	switch kind { //nolint:exhaustive // issues below
	case KindPart:
		return nextPart(state)
	case KindReview:
		return nextReview(state)
	}

	return nextIssue(state)
}

func nextIssue(state State) []State {
	switch state {
	case StateNew:
		return []State{StateGroomed, StateWaiting, StateAsking, StateWontfix, StateMerged}
	case StateGroomed:
		return []State{StateNew, StateGroomed, StateWaiting, StateWorking, StateWontfix, StateMerged}
	case StateWaiting:
		return []State{StateNew, StateGroomed, StateWaiting, StateWorking, StateWontfix, StateMerged}
	case StateWorking:
		return []State{StateWaiting, StateAsking, StateLanded, StateDone, StateGroomed, StateWontfix, StateMerged}
	case StateAsking:
		return []State{StateNew, StateWorking, StateWaiting, StateLanded, StateGroomed, StateWontfix}
	case StateLanded:
		return []State{StateDone, StateWorking, StateWontfix}
	case StateDone, StateWontfix:
		return []State{StateGroomed}
	case StateMerged:
		return nil
	}

	return nil
}

// nextPart: a settled part reopens to new, as its MR may.
func nextPart(state State) []State {
	switch state {
	case StateNew, StateWaiting:
		return []State{StateNew, StateWaiting, StateWorking, StateDone, StateWontfix}
	case StateWorking:
		return []State{StateWaiting, StateAsking, StateDone, StateWontfix}
	case StateAsking:
		return []State{StateWorking, StateWaiting, StateDone, StateWontfix}
	case StateDone, StateWontfix:
		return []State{StateNew}
	case StateGroomed, StateLanded, StateMerged:
	}

	return nil
}

// nextReview: a push moves a review waiting for its author, or done, back to work, or to waiting when its MR is gated;
// one that left the list and came back is new again.
func nextReview(state State) []State {
	switch state {
	case StateNew:
		return []State{StateWorking, StateWontfix}
	case StateWorking:
		return []State{StateAsking, StateWaiting, StateDone, StateWontfix}
	case StateAsking:
		return []State{StateWorking, StateWaiting, StateDone, StateWontfix}
	case StateWaiting:
		return []State{StateWorking, StateWaiting, StateDone, StateWontfix}
	case StateDone:
		return []State{StateWorking, StateWaiting, StateNew}
	case StateWontfix:
		return []State{StateNew}
	case StateGroomed, StateLanded, StateMerged:
	}

	return nil
}

func settled(state State) bool {
	return state == StateDone || state == StateWontfix || state == StateMerged
}

// Run is the user's start or stop of an item; RunAuto leaves it to its leader's intake.
type Run string

const (
	RunAuto  Run = ""
	RunStart Run = "start"
	RunStop  Run = "stop"
)

// Valid says r is one of the three runs.
func (r Run) Valid() bool { return r == RunAuto || r == RunStart || r == RunStop }

// Item is one item row: a steward issue, a task's part or a review of someone else's MR.
type Item struct {
	ID         int64      `json:"id"`
	Created    int64      `json:"created"`
	Updated    int64      `json:"updated"`
	Kind       Kind       `json:"kind"`
	Category   Category   `json:"category"` // an issue's only; "" for others
	Origin     string     `json:"origin"`
	FromPhone  bool       `json:"from_phone,omitempty"` // the user filed it from a paired phone
	Parent     int64      `json:"parent,omitempty"`
	FiledBy    int64      `json:"filed_by,omitempty"`   // the issue whose step filed this one
	FiledStep  string     `json:"filed_step,omitempty"` // that step
	Task       string     `json:"task,omitempty"`
	Name       string     `json:"name,omitempty"`
	Repo       string     `json:"repo,omitempty"`
	Branch     string     `json:"branch,omitempty"`
	MR         string     `json:"mr,omitempty"`
	Transcript string     `json:"transcript,omitempty"`
	Title      string     `json:"title"`
	Body       string     `json:"body,omitempty"`
	State      State      `json:"state"`
	Waiting    Waiting    `json:"waiting"`
	Size       string     `json:"size,omitempty"`
	Shape      Shape      `json:"shape"`
	Files      []string   `json:"files"`
	Attempt    int        `json:"attempt"`
	MergedInto int64      `json:"merged_into,omitempty"`
	SHA        string     `json:"sha,omitempty"`
	Move       string     `json:"move,omitempty"`
	Closed     int64      `json:"closed,omitempty"`
	CausedBy   int64      `json:"caused_by,omitempty"` // the issue that brought this bug
	MissedBy   string     `json:"missed_by,omitempty"` // the check that missed it
	Extra      Extra      `json:"extra,omitzero"`
	Level      string     `json:"level,omitempty"`    // the queue level, "" the default
	LevelBy    string     `json:"level_by,omitempty"` // who set Level: the user, an agent or a creator's proposal
	Run        Run        `json:"run,omitempty"`      // the user's start or stop; cleared when the item settles
	Verified   []int64    `json:"verified_deps,omitempty"`
	Approvals  []Approval `json:"approvals,omitempty"` // where the user or an agent approves before the issue goes on
	MainRed    []string   `json:"-"`                   // the failed names a main-red fix was filed for
	Flaky      []string   `json:"-"`                   // the flaky names the issue was filed for
	PlanRef    string     `json:"-"`                   // `<slug> N` of the plan item it was filed for
	// AwaitsBuild: patrol does not yet run the commit the item landed as.
	AwaitsBuild bool `json:"awaits_build,omitempty"`
}

type Waiting struct {
	Reason string `json:"reason,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// Open tells an item not yet settled.
func (i *Item) Open() bool { return !settled(i.State) }

func (s *Store) File(ctx context.Context, n *NewItem) (int64, error) {
	var id int64

	err := s.change(ctx, func(t *txn) error {
		var err error

		id, err = t.file(ctx, n)

		return err
	})

	return id, err
}

// FileOnce files n with its images in one transaction; found: an open issue already matches and nothing is written.
func (s *Store) FileOnce(ctx context.Context, n *NewItem, work string, images []Blob) (id int64, found bool, err error) {
	n.Once = true

	var written []string

	drop := func() {
		for _, path := range written {
			_ = os.Remove(path)
		}

		written = nil
	}

	err = s.change(ctx, func(t *txn) error {
		drop()

		var ferr error

		id, ferr = t.file(ctx, n)
		if ferr != nil || n.Found || len(images) == 0 {
			return ferr
		}

		dir := filepath.Join(ItemDir(work, id), "files")
		if ferr = os.MkdirAll(dir, 0o755); ferr != nil {
			return fmt.Errorf("item files: %w", ferr)
		}

		for _, b := range images {
			path := filepath.Join(dir, StoredName(b.Name))
			written = append(written, path)

			if werr := os.WriteFile(path, b.Data, 0o600); werr != nil {
				return fmt.Errorf("item files: %w", werr)
			}

			if _, aerr := t.addArtifact(ctx, &Artifact{Item: id, Kind: ArtShot, Path: path, Label: b.Name}); aerr != nil {
				return aerr
			}
		}

		return nil
	})
	if err != nil {
		drop()

		return 0, false, err
	}

	return id, n.Found, nil
}

// openSame finds the oldest open issue of n's origin with its title and body.
func (t *txn) openSame(ctx context.Context, n *NewItem) (id int64, found bool, err error) {
	if cmp.Or(n.Kind, KindIssue) != KindIssue {
		return 0, false, nil
	}

	err = t.QueryRowContext(ctx, `SELECT id FROM item WHERE kind = ? AND origin = ? AND title = ? AND body = ?
		AND state NOT IN (?, ?, ?) ORDER BY id LIMIT 1`, KindIssue, n.Origin, strings.TrimSpace(n.Title), strings.TrimSpace(n.Body),
		StateDone, StateWontfix, StateMerged).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}

	if err != nil {
		return 0, false, fmt.Errorf("same issue: %w", err)
	}

	return id, true, nil
}

var idRef = regexp.MustCompile(`^#(\d+)$`)

// FileChain files the items in order in one transaction, each waiting on its After: a `#ID` of an issue not wontfix or
// merged, or the plan ref of an earlier item of the batch or of an earlier filing of its origin. A bad ref files none.
func (s *Store) FileChain(ctx context.Context, items []ChainItem) ([]int64, error) {
	ids := make([]int64, 0, len(items))

	err := s.change(ctx, func(t *txn) error {
		ids = ids[:0]
		batch := map[[2]string]int64{}

		for k := range items {
			c := &items[k]
			c.PlanRef = strings.TrimSpace(c.PlanRef)

			if strings.HasPrefix(c.PlanRef, "#") {
				return invalid("plan ref %q starts with #", c.PlanRef)
			}

			key := [2]string{c.Origin, c.PlanRef}
			if _, dup := batch[key]; dup && c.PlanRef != "" {
				return invalid("plan ref %q twice in the batch", c.PlanRef)
			}

			c.Found = false

			if c.Once {
				id, found, err := t.openSame(ctx, &c.NewItem)
				if err != nil {
					return err
				}

				if found {
					c.Found = true

					ids = append(ids, id)
					batch[key] = id

					continue
				}
			}

			deps, err := t.chainDeps(ctx, c, batch)
			if err != nil {
				return err
			}

			id, err := t.fileDeps(ctx, &c.NewItem, deps)
			if err != nil {
				return err
			}

			ids = append(ids, id)
			batch[key] = id
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return ids, nil
}

// chainDeps resolves the After refs of c to item ids, sorted and unique.
func (t *txn) chainDeps(ctx context.Context, c *ChainItem, batch map[[2]string]int64) ([]int64, error) {
	var deps []int64

	for _, ref := range c.After {
		ref = strings.TrimSpace(ref)

		var (
			id  int64
			err error
		)

		if m := idRef.FindStringSubmatch(ref); m != nil {
			id, err = strconv.ParseInt(m[1], 10, 64)
			if err != nil {
				return nil, invalid("ref %q: %v", ref, err)
			}
		} else if batched, ok := batch[[2]string{c.Origin, ref}]; ok && ref != "" {
			id = batched
		} else {
			id, err = t.refItem(ctx, c.Origin, ref)
			if err != nil {
				return nil, err
			}
		}

		if oerr := t.openIssue(ctx, ref, id); oerr != nil {
			return nil, oerr
		}

		deps = append(deps, id)
	}

	slices.Sort(deps)

	return slices.Compact(deps), nil
}

// refItem is the item an earlier filing of the origin made for the plan ref.
func (t *txn) refItem(ctx context.Context, origin, ref string) (int64, error) {
	var id int64

	err := t.QueryRowContext(ctx, `SELECT id FROM item WHERE origin = ? AND plan_ref = ? AND plan_ref <> ''`, origin, ref).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, invalid("unknown plan ref %q", ref)
	}

	if err != nil {
		return 0, fmt.Errorf("plan ref %q: %w", ref, err)
	}

	return id, nil
}

// filedRef finds the item the origin already filed for the plan ref.
func (t *txn) filedRef(ctx context.Context, origin, ref string) (id int64, st State, found bool, err error) {
	err = t.QueryRowContext(ctx, `SELECT id, state FROM item WHERE origin = ? AND plan_ref = ? AND plan_ref <> ''`, origin, ref).Scan(&id, &st)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}

	if err != nil {
		return 0, "", false, fmt.Errorf("plan ref %q: %w", ref, err)
	}

	return id, st, true, nil
}

// checkNew validates the origin, title and plan ref of n and returns the trimmed title and plan ref.
func (t *txn) checkNew(ctx context.Context, n *NewItem) (title, planRef string, err error) {
	if !origin.MatchString(n.Origin) {
		return "", "", invalid("origin %q", n.Origin)
	}

	title = strings.TrimSpace(n.Title)
	if title == "" || strings.Contains(title, "\n") {
		return "", "", invalid("title must be one non-empty line")
	}

	planRef = strings.TrimSpace(n.PlanRef)

	return title, planRef, t.freshRef(ctx, n.Origin, planRef)
}

// freshRef fails when the origin already filed a non-empty plan ref.
func (t *txn) freshRef(ctx context.Context, origin, ref string) error {
	if ref == "" {
		return nil
	}

	id, st, found, err := t.filedRef(ctx, origin, ref)
	if err != nil {
		return err
	}

	if found {
		return invalid("plan ref %q already filed as #%d (%s)", ref, id, st)
	}

	return nil
}

// openIssue fails unless id is an issue that can still be done: not wontfix, merged or missing.
func (t *txn) openIssue(ctx context.Context, ref string, id int64) error {
	kind, st, err := t.kindState(ctx, id)
	if err != nil {
		return invalid("ref %q: %v", ref, err)
	}

	if kind != KindIssue || st == StateWontfix || st == StateMerged {
		return invalid("ref %q is a %s %s, not an open issue", ref, st, kind)
	}

	return nil
}

// Filed is the plan ref and deps recorded when the item was filed.
func (s *Store) Filed(ctx context.Context, id int64) (Filed, error) {
	var (
		f             Filed
		deps, dropped string
	)

	err := s.db.QueryRowContext(ctx, `SELECT plan_ref, deps, dropped_deps FROM item WHERE id = ?`, id).Scan(&f.Ref, &deps, &dropped)
	if errors.Is(err, sql.ErrNoRows) {
		return f, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return f, fmt.Errorf("item %d: %w", id, err)
	}

	if err = json.Unmarshal([]byte(deps), &f.Deps); err != nil {
		return f, fmt.Errorf("item %d deps: %w", id, err)
	}

	if err = json.Unmarshal([]byte(dropped), &f.DroppedDeps); err != nil {
		return f, fmt.Errorf("item %d dropped deps: %w", id, err)
	}

	return f, nil
}

// PlanRefs maps each plan ref of the origin that starts with prefix to its item's state, whatever that is.
func (s *Store) PlanRefs(ctx context.Context, origin, prefix string) (map[string]State, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT plan_ref, state FROM item
		WHERE origin = ? AND plan_ref <> '' AND substr(plan_ref, 1, length(?)) = ?`, origin, prefix, prefix)
	if err != nil {
		return nil, fmt.Errorf("plan refs %q: %w", prefix, err)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]State{}

	for rows.Next() {
		var (
			ref string
			st  State
		)

		if err = rows.Scan(&ref, &st); err != nil {
			return nil, fmt.Errorf("plan refs %q: %w", prefix, err)
		}

		out[ref] = st
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("plan refs %q: %w", prefix, err)
	}

	return out, nil
}

// PlanItem is an issue an area agent filed with a plan ref.
type PlanItem struct {
	Ref    string
	Title  string
	Origin string
	ID     int64
	State  State
	SHA    string
	// Updated is the unix time of the issue's last change.
	Updated int64
}

// Owner is the agent that filed the item.
func (i *PlanItem) Owner() string { return strings.TrimPrefix(i.Origin, OriginArea) }

// Plan is the slug of the item's plan.
func (i *PlanItem) Plan() string { return PlanSlug(i.Ref) }

// PlanSlug is the plan's slug in a plan ref `<slug> N`.
func PlanSlug(ref string) string {
	slug, _, _ := strings.Cut(strings.TrimSpace(ref), " ")

	return slug
}

// planItemRows selects the issues of the area origins with a plan ref, as scanPlanItem reads them.
const planItemRows = `SELECT plan_ref, title, origin, id, state, sha, updated FROM item
	WHERE kind = 'issue' AND origin LIKE '` + OriginArea + `%' AND plan_ref <> ''`

func scanPlanItem(sc store.Scanner) (PlanItem, error) {
	var it PlanItem

	err := sc.Scan(&it.Ref, &it.Title, &it.Origin, &it.ID, &it.State, &it.SHA, &it.Updated)

	return it, err
}

// PlanItems lists the issues of every area origin with a plan ref, by id; a ref need not name a plan file.
func (s *Store) PlanItems(ctx context.Context) ([]PlanItem, error) {
	out, err := store.All(ctx, s.db, scanPlanItem, planItemRows+` ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("plan items: %w", err)
	}

	return out, nil
}

// PlanItemOf is issue id as a plan item, read through q; false when PlanItems would not list it.
func (s *Store) PlanItemOf(ctx context.Context, q store.Querier, id int64) (PlanItem, bool, error) {
	it, err := store.One(ctx, q, scanPlanItem, planItemRows+` AND id = ?`, id)
	if errors.Is(err, store.ErrNotFound) {
		return PlanItem{}, false, nil
	}

	if err != nil {
		return PlanItem{}, false, fmt.Errorf("plan item %d: %w", id, err)
	}

	return it, true, nil
}

func (t *txn) file(ctx context.Context, n *NewItem) (int64, error) { return t.fileDeps(ctx, n, n.Deps) }

// fileDeps files n with the deps Filed reports.
func (t *txn) fileDeps(ctx context.Context, n *NewItem, filedDeps []int64) (int64, error) {
	kind := cmp.Or(n.Kind, KindIssue)
	if err := checkKind(kind, n); err != nil {
		return 0, err
	}

	n.Found = false

	if n.Once {
		id, found, err := t.openSame(ctx, n)
		if err != nil || found {
			n.Found = found

			return id, err
		}
	}

	title, planRef, err := t.checkNew(ctx, n)
	if err != nil {
		return 0, err
	}

	var parent any
	if n.Parent != 0 {
		parent = n.Parent
	}

	deps, err := json.Marshal(append([]int64{}, filedDeps...))
	if err != nil {
		return 0, fmt.Errorf("file: %w", err)
	}

	levelBy := ""
	if n.Level != "" {
		levelBy = cmp.Or(n.LevelBy, n.Origin)
	}

	approvals, err := json.Marshal(append([]Approval{}, n.Approvals...))
	if err != nil {
		return 0, fmt.Errorf("file: %w", err)
	}

	mainRed, flaky, err := filedNames(n)
	if err != nil {
		return 0, fmt.Errorf("file: %w", err)
	}

	res, err := t.ExecContext(ctx, `INSERT INTO item (created, updated, kind, category, origin, parent, task, name, repo, branch,
		transcript, title, body, plan_ref, deps, level, level_by, approvals, main_red, flaky, filed_by, filed_step, from_phone)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.at, t.at, kind, n.Category, n.Origin, parent, n.Task, n.Name, n.Repo, n.Branch, n.Transcript, title,
		strings.TrimSpace(n.Body), planRef, string(deps), n.Level, levelBy, string(approvals), mainRed, flaky, n.FiledBy, n.FiledStep,
		n.FromPhone)
	if err != nil {
		return 0, fmt.Errorf("file: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("file: %w", err)
	}

	err = t.logTask(ctx, EventFiled, n.Origin, n.Task, id, map[string]any{keyKind: kind, keyCategory: n.Category, keyTitle: title,
		"parent": n.Parent})
	if err != nil || n.Expect == nil {
		return id, err
	}

	return id, t.setExpect(ctx, id, n.Expect)
}

// filedNames is the JSON of the two lists of names n is filed for.
func filedNames(n *NewItem) (mainRed, flaky string, err error) {
	red, err := json.Marshal(append([]string{}, n.MainRed...))
	if err != nil {
		return "", "", err //nolint:wrapcheck // the caller wraps it
	}

	names, err := json.Marshal(append([]string{}, n.Flaky...))

	return string(red), string(names), err
}

// AddFlaky appends to item id's flaky names those of names it lacks.
func (s *Store) AddFlaky(ctx context.Context, id int64, names []string) error {
	return s.change(ctx, func(t *txn) error {
		var stored string

		err := t.QueryRowContext(ctx, `SELECT flaky FROM item WHERE id = ?`, id).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return fmt.Errorf("item %d flaky: %w", id, err)
		}

		var held []string
		if err = json.Unmarshal([]byte(stored), &held); err != nil {
			return fmt.Errorf("item %d flaky: %w", id, err)
		}

		for _, n := range names {
			if !slices.Contains(held, n) {
				held = append(held, n)
			}
		}

		all, err := json.Marshal(append([]string{}, held...))
		if err != nil {
			return fmt.Errorf("item %d flaky: %w", id, err)
		}

		if _, err = t.ExecContext(ctx, `UPDATE item SET flaky = ?, updated = ? WHERE id = ?`, string(all), t.at, id); err != nil {
			return fmt.Errorf("item %d flaky: %w", id, err)
		}

		return nil
	})
}

// checkKind: an issue has a category and no repo, a part a task and a repo, a review a repo and no task.
func checkKind(kind Kind, n *NewItem) error {
	switch {
	case !slices.Contains(Kinds(), kind):
		return invalid("kind %q", kind)
	case kind == KindIssue && !slices.Contains(Categories(), n.Category):
		return invalid("category %q", n.Category)
	case kind != KindIssue && n.Category != "":
		return invalid("a %s has no category", kind)
	case (kind == KindIssue) != (n.Repo == ""):
		return invalid("a %s with repo %q", kind, n.Repo)
	case (kind == KindPart) != (n.Task != ""):
		return invalid("a %s with task %q", kind, n.Task)
	}

	return nil
}

const itemColumns = `id, created, updated, kind, category, origin, coalesce(parent, 0), task, name, repo, branch, mr, transcript,
	title, body, state, waiting_reason, waiting_ref, size, shape, files, attempt, coalesce(merged_into, 0), sha, move, closed,
	author, head, base, reply_at, replies, verdict, auto, commented, unseen, ready, draft, pipeline, reviewer, described, skips,
	level, level_by, run, verified_deps, approvals, main_red, flaky, filed_by, filed_step, gate_replay, from_phone,
	replies_read, keep_draft, awaits_build, plan_ref, caused_by, missed_by`

func scanItem(row interface{ Scan(dest ...any) error }) (Item, error) {
	var (
		i                                                 Item
		shape, files, replies, skips, verified, approvals string
		mainRed, flaky, gateReplay                        string
	)

	err := row.Scan(&i.ID, &i.Created, &i.Updated, &i.Kind, &i.Category, &i.Origin, &i.Parent, &i.Task, &i.Name, &i.Repo, &i.Branch,
		&i.MR, &i.Transcript, &i.Title, &i.Body, &i.State, &i.Waiting.Reason, &i.Waiting.Ref, &i.Size, &shape, &files,
		&i.Attempt, &i.MergedInto, &i.SHA, &i.Move, &i.Closed, &i.Extra.Author, &i.Extra.Head, &i.Extra.Base, &i.Extra.ReplyAt,
		&replies, &i.Extra.Verdict, &i.Extra.Auto, &i.Extra.Commented, &i.Extra.Unseen, &i.Extra.Ready, &i.Extra.Draft,
		&i.Extra.Pipeline, &i.Extra.Reviewer, &i.Extra.Described, &skips, &i.Level, &i.LevelBy, &i.Run, &verified, &approvals,
		&mainRed, &flaky, &i.FiledBy, &i.FiledStep, &gateReplay, &i.FromPhone, &i.Extra.RepliesRead,
		&i.Extra.KeepDraft, &i.AwaitsBuild, &i.PlanRef, &i.CausedBy, &i.MissedBy)
	if err != nil {
		return i, err
	}

	if gateReplay != "" {
		i.Extra.GateReplay = new(GateReplay)
		if err = json.Unmarshal([]byte(gateReplay), i.Extra.GateReplay); err != nil {
			return i, fmt.Errorf("item %d gate replay: %w", i.ID, err)
		}
	}

	if err = json.Unmarshal([]byte(flaky), &i.Flaky); err != nil {
		return i, fmt.Errorf("item %d flaky: %w", i.ID, err)
	}

	if err = json.Unmarshal([]byte(mainRed), &i.MainRed); err != nil {
		return i, fmt.Errorf("item %d main red: %w", i.ID, err)
	}

	err = json.Unmarshal([]byte(verified), &i.Verified)
	if err != nil {
		return i, fmt.Errorf("item %d verified deps: %w", i.ID, err)
	}

	if err = json.Unmarshal([]byte(approvals), &i.Approvals); err != nil {
		return i, fmt.Errorf("item %d approvals: %w", i.ID, err)
	}

	err = json.Unmarshal([]byte(skips), &i.Extra.Skips)
	if err != nil {
		return i, fmt.Errorf("item %d skips: %w", i.ID, err)
	}

	err = json.Unmarshal([]byte(shape), &i.Shape)
	if err != nil {
		return i, fmt.Errorf("item %d shape: %w", i.ID, err)
	}

	err = json.Unmarshal([]byte(files), &i.Files)
	if err != nil {
		return i, fmt.Errorf("item %d files: %w", i.ID, err)
	}

	err = json.Unmarshal([]byte(replies), &i.Extra.Replies)
	if err != nil {
		return i, fmt.Errorf("item %d replies: %w", i.ID, err)
	}

	return i, nil
}

// ItemDir holds an item's files: attachments, step logs and shots.
func ItemDir(work string, id int64) string {
	return filepath.Join(work, "shared", "items", strconv.FormatInt(id, 10))
}

// StepLog is the step's log; a test step that ran as dev-env keeps its old file name.
func StepLog(work string, item int64, attempt int, step string, round int) string {
	dir := filepath.Join(ItemDir(work, item), "steps")
	path := filepath.Join(dir, fmt.Sprintf("%d-%s-%d.jsonl", attempt, step, round))

	if step != StepTest {
		return path
	}

	if _, err := os.Stat(path); err == nil {
		return path
	}

	old := filepath.Join(dir, fmt.Sprintf("%d-dev-env-%d.jsonl", attempt, round))
	if _, err := os.Stat(old); err == nil {
		return old
	}

	return path
}

// PartDrafts holds the proposal drafts of a part's coder, under its task's card dir.
func PartDrafts(work, task string, id int64) string {
	return filepath.Join(work, "tasks", task, "proposed-"+strconv.FormatInt(id, 10))
}

func (s *Store) Get(ctx context.Context, id int64) (Item, error) {
	i, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM item WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return i, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return i, fmt.Errorf("item %d: %w", id, err)
	}

	return i, nil
}

// List is the items of the filter by id.
func (s *Store) List(ctx context.Context, f Filter) ([]Item, error) {
	var (
		conds []string
		args  []any
	)

	if len(f.Kinds) > 0 {
		conds = append(conds, `kind IN (`+marks(len(f.Kinds))+`)`)
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}

	if len(f.States) > 0 {
		conds = append(conds, `state IN (`+marks(len(f.States))+`)`)
		for _, st := range f.States {
			args = append(args, st)
		}
	}

	if f.Since > 0 {
		conds = append(conds, `id >= ?`)
		args = append(args, f.Since)
	}

	where := ""
	if len(conds) > 0 {
		where = `WHERE ` + strings.Join(conds, ` AND `)
	}

	return s.items(ctx, where+` ORDER BY id`, args...)
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

// OpenStates are the states of an item not yet settled.
func OpenStates() []State {
	return []State{StateNew, StateGroomed, StateWaiting, StateWorking, StateAsking, StateLanded}
}

// SettledStates are the states that close an item.
func SettledStates() []State { return []State{StateDone, StateWontfix, StateMerged} }

// IssueFilter is the issues of a named filter: open, closed or all.
func IssueFilter(name string) (Filter, error) {
	f := Filter{Kinds: []Kind{KindIssue}}

	switch name {
	case "open":
		f.States = OpenStates()
	case "closed":
		f.States = SettledStates()
	case "all":
	default:
		return f, fmt.Errorf("%w: item filter %q", ErrInvalid, name)
	}

	return f, nil
}

// items is the rows the clause after FROM selects.
func (s *Store) items(ctx context.Context, clause string, args ...any) ([]Item, error) {
	//nolint:gosec // clause is one of this package's literals; values go as args
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemColumns+` FROM item `+clause, args...)
	if err != nil {
		return nil, fmt.Errorf("issues: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Item

	for rows.Next() {
		i, scanErr := scanItem(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("issues: %w", scanErr)
		}

		out = append(out, i)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("issues: %w", err)
	}

	return out, nil
}

func (t *txn) state(ctx context.Context, id int64) (State, error) {
	_, st, err := t.kindState(ctx, id)

	return st, err
}

func (t *txn) kindState(ctx context.Context, id int64) (Kind, State, error) {
	var (
		kind Kind
		st   State
	)

	err := t.QueryRowContext(ctx, `SELECT kind, state FROM item WHERE id = ?`, id).Scan(&kind, &st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return "", "", fmt.Errorf("item %d: %w", id, err)
	}

	return kind, st, nil
}

// setState moves the item, checking the transition; a move into working starts a new attempt.
func (t *txn) setState(ctx context.Context, id int64, actor string, to State, w Waiting) error {
	return t.moveState(ctx, id, actor, to, w, false)
}

// setStateKeep is setState without a new attempt.
func (t *txn) setStateKeep(ctx context.Context, id int64, actor string, to State, w Waiting) error {
	return t.moveState(ctx, id, actor, to, w, true)
}

func checkWaiting(to State, w Waiting) error {
	if (to == StateWaiting) != (w.Reason != "") {
		return invalid("waiting needs a reason, and only waiting has one")
	}

	if w.Reason != "" && !slices.Contains(waitReasons(), w.Reason) {
		return invalid("unknown waiting reason %q", w.Reason)
	}

	return nil
}

func (t *txn) moveState(ctx context.Context, id int64, actor string, to State, w Waiting, keep bool) error {
	kind, from, err := t.kindState(ctx, id)
	if err != nil {
		return err
	}

	if !slices.Contains(next(kind, from), to) {
		return fmt.Errorf("%w: item %d %s -> %s", ErrState, id, from, to)
	}

	if werr := checkWaiting(to, w); werr != nil {
		return werr
	}

	return t.writeState(ctx, id, actor, kind, from, to, w, keep)
}

// writeState is moveState's write, with no transition check.
func (t *txn) writeState(ctx context.Context, id int64, actor string, kind Kind, from, to State, w Waiting, keep bool) error {
	closed := int64(0)
	if settled(to) {
		closed = t.at
	}

	fresh := newAttempt(kind, from, to, keep)
	ends := settled(to) || to == StateLanded

	_, err := t.ExecContext(ctx, `UPDATE item SET state = ?, waiting_reason = ?, waiting_ref = ?, attempt = attempt + ?,
		move = CASE WHEN ? = 1 THEN '' ELSE move END, run = CASE WHEN ? = 1 THEN '' ELSE run END, closed = ?, updated = ? WHERE id = ?`,
		to, w.Reason, w.Ref, fresh, fresh, ends, closed, t.at, id)
	if err != nil {
		return fmt.Errorf("item %d state: %w", id, err)
	}

	if cerr := t.closeOnMove(ctx, id, to, fresh == 1); cerr != nil {
		return cerr
	}

	if eerr := t.moveExpect(ctx, id, to); eerr != nil {
		return eerr
	}

	return t.log(ctx, EventState, actor, id, 0, map[string]any{keyFrom: from, keyTo: to, keyWaiting: w})
}

// closeOnMove closes the rows a move ends: a new attempt closes the last one's asks, a settled state every open row.
func (t *txn) closeOnMove(ctx context.Context, id int64, to State, fresh bool) error {
	if fresh {
		if err := t.closeAsks(ctx, id); err != nil {
			return err
		}
	}

	if settled(to) {
		return t.closeSettled(ctx, id, bus.ReasonItemSettled)
	}

	return nil
}

// keyRun is the run in an EventControl payload.
const keyRun = "run"

// SetRun sets the user's run of an open item: start or stop pin it against its leader's intake, auto gives it back.
func (s *Store) SetRun(ctx context.Context, id int64, actor string, run Run) error {
	if !run.Valid() {
		return invalid("run %q", run)
	}

	return s.setControl(ctx, id, actor, `run = ?`, string(run), map[string]any{keyRun: run})
}

// RetryPending says the user's newest rerun of the item names step and no step has started since.
func (s *Store) RetryPending(ctx context.Context, id int64, step string) (bool, error) {
	var pending bool

	err := s.db.QueryRowContext(ctx, `SELECT actor = ? AND coalesce(payload ->> 'step', '') = ? AND
		coalesce(payload ->> 'after', 0) = (SELECT coalesce(max(id), 0) FROM item_step WHERE item = ?)
		FROM event WHERE item = ? AND kind = ? ORDER BY seq DESC LIMIT 1`, AuthorUser, step, id, id, EventRetried).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("pending retry of #%d: %w", id, err)
	}

	return pending, nil
}

// ResumeSlot moves an issue waiting for a free slot back to work in the attempt it left.
func (s *Store) ResumeSlot(ctx context.Context, id int64) error {
	return s.resume(ctx, id, StateWaiting, WaitSlot, "waiting for a slot")
}

// ResumeStopped moves a groomed issue back to work in the attempt it left.
func (s *Store) ResumeStopped(ctx context.Context, id int64) error {
	return s.resume(ctx, id, StateGroomed, "", "groomed")
}

// resume moves an item in state from, waiting for why, to working in its attempt; what names that in the refusal.
func (s *Store) resume(ctx context.Context, id int64, from State, why, what string) error {
	return s.change(ctx, func(t *txn) error {
		var state State

		var reason string

		err := t.QueryRowContext(ctx, `SELECT state, waiting_reason FROM item WHERE id = ?`, id).Scan(&state, &reason)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if state != from || reason != why {
			return fmt.Errorf("%w: item %d is %s, not %s", ErrState, id, state, what)
		}

		return t.setStateKeep(ctx, id, RolePatrol, StateWorking, Waiting{})
	})
}

// CloseAsks closes the item's unanswered asks as AnswerClosed.
func (s *Store) CloseAsks(ctx context.Context, id int64) error {
	return s.change(ctx, func(t *txn) error { return t.closeAsks(ctx, id) })
}

// newAttempt is 1 for a move into working that starts an attempt; back from asking, or a part back from waiting on
// the user, continues the attempt.
func newAttempt(kind Kind, from, to State, keep bool) int {
	if !keep && to == StateWorking && from != StateWorking && from != StateAsking && (kind != KindPart || from == StateNew) {
		return 1
	}

	return 0
}

// SetState moves the item to a state; see transitions.
func (s *Store) SetState(ctx context.Context, id int64, actor string, to State, w Waiting) error {
	return s.change(ctx, func(t *txn) error { return t.setState(ctx, id, actor, to, w) })
}

// EventTitle journals a changed title with the old and the new one.
const EventTitle = "item.title"

// SetTitle replaces the title of an open item with a one-line text.
func (s *Store) SetTitle(ctx context.Context, id int64, actor, title string) error {
	if !slices.Contains(authors(), actor) {
		return invalid("author %q", actor)
	}

	title = strings.TrimSpace(title)
	if title == "" || strings.ContainsAny(title, "\r\n") {
		return invalid("the title is empty or has several lines")
	}

	return s.change(ctx, func(t *txn) error {
		var (
			state State
			old   string
		)

		err := t.QueryRowContext(ctx, `SELECT state, title FROM item WHERE id = ?`, id).Scan(&state, &old)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w %d", ErrNoItem, id)
		}

		if err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		if settled(state) {
			return fmt.Errorf("%w: #%d is %s", ErrState, id, state)
		}

		if _, err = t.ExecContext(ctx, `UPDATE item SET title = ?, updated = ? WHERE id = ?`, title, t.at, id); err != nil {
			return fmt.Errorf("item %d: %w", id, err)
		}

		return t.log(ctx, EventTitle, actor, id, 0, map[string]any{"from": old, keyTo: title})
	})
}

// Merge closes item id into another open one.
func (s *Store) Merge(ctx context.Context, id, into int64, actor string) error {
	if id == into {
		return invalid("an item cannot merge into itself")
	}

	return s.change(ctx, func(t *txn) error { return t.merge(ctx, id, into, actor) })
}

// CanMerge refuses what Merge of the two items would, changing nothing.
func (s *Store) CanMerge(ctx context.Context, id, into int64) error {
	return s.change(ctx, func(t *txn) error {
		_, err := t.mergeable(ctx, id, into)

		return err
	})
}

// MergeInto is Merge plus a merged comment on into, by patrol for the user so none awaits a reply; none if refused.
func (s *Store) MergeInto(ctx context.Context, id, into int64, actor, text string, approvals ...Approval) error {
	if !slices.Contains(authors(), actor) {
		return invalid("author %q", actor)
	}

	author := actor
	if author == AuthorUser {
		author = RolePatrol
	}

	text = strings.TrimSpace(text)

	return s.change(ctx, func(t *txn) error {
		if _, err := t.addKindedComment(ctx, into, author, CmtMerged, []int64{id}, text, 0); err != nil {
			return err
		}

		if err := t.addApprovals(ctx, into, approvals); err != nil {
			return err
		}

		return t.merge(ctx, id, into, actor)
	})
}

// Split files the parts as children of issue id, makes the issues a part blocks wait for it, comments their ids and
// merges id into the first, all or nothing.
func (s *Store) Split(
	ctx context.Context, id int64, actor string, kind CommentKind, report string, parts []NewItem,
) ([]int64, error) {
	if !slices.Contains(authors(), actor) {
		return nil, invalid("author %q", actor)
	}

	if !slices.Contains(commentKinds(), kind) {
		return nil, invalid("comment kind %q", kind)
	}

	if len(parts) == 0 {
		return nil, invalid("a split names no parts")
	}

	report = strings.TrimSpace(report)
	ids := make([]int64, 0, len(parts))

	err := s.change(ctx, func(t *txn) error {
		ids = ids[:0]

		for k := range parts {
			part, err := waitingOnSiblings(&parts[k], ids)
			if err != nil {
				return err
			}

			n, err := t.file(ctx, &part)
			if err != nil {
				return err
			}

			ids = append(ids, n)
		}

		why := fmt.Sprintf("a part of the split of #%d", id)

		for k := range parts {
			if slices.Contains(parts[k].Blocks, id) {
				return invalid("a split part cannot block #%d, the issue it splits", id)
			}

			for _, x := range parts[k].Blocks {
				if err := t.blockOn(ctx, x, ids[k], nil, actor, why); err != nil {
					return err
				}
			}
		}

		if _, err := t.addKindedComment(ctx, id, actor, kind, ids, report, 0); err != nil {
			return err
		}

		return t.merge(ctx, id, ids[0], actor)
	})
	if err != nil {
		return nil, err
	}

	return ids, nil
}

// waitingOnSiblings is a copy of n whose deps include the filed ids of the earlier parts its Siblings name.
func waitingOnSiblings(n *NewItem, earlier []int64) (NewItem, error) {
	part := *n
	part.Deps = slices.Clone(n.Deps)

	for _, pos := range n.Siblings {
		if pos < 1 || pos > len(earlier) {
			return part, invalid("part %d waits on part %d, not an earlier one", len(earlier)+1, pos)
		}

		part.Deps = append(part.Deps, earlier[pos-1])
	}

	slices.Sort(part.Deps)
	part.Deps = slices.Compact(part.Deps)

	return part, nil
}

// merge closes item id into another open one inside the transaction.
func (t *txn) merge(ctx context.Context, id, into int64, actor string) error {
	from, err := t.mergeable(ctx, id, into)
	if err != nil {
		return err
	}

	_, err = t.ExecContext(ctx, `UPDATE item SET state = 'merged', waiting_reason = '', waiting_ref = '', run = '',
		merged_into = ?, closed = ?, updated = ? WHERE id = ?`, into, t.at, t.at, id)
	if err != nil {
		return fmt.Errorf("merge: %w", err)
	}

	if cerr := t.closeSettled(ctx, id, bus.ReasonItemSettled); cerr != nil {
		return cerr
	}

	if eerr := t.mergeExpect(ctx, id, into); eerr != nil {
		return eerr
	}

	return t.log(ctx, EventState, actor, id, 0, map[string]any{keyFrom: from, keyTo: StateMerged, "into": into})
}

// mergeable checks that item id can merge into item `into` and returns the state id leaves.
func (t *txn) mergeable(ctx context.Context, id, into int64) (State, error) {
	if id == into {
		return "", invalid("an item cannot merge into itself")
	}

	st, err := t.state(ctx, into)
	if err != nil {
		return "", err
	}

	if !(&Item{State: st}).Open() {
		return "", fmt.Errorf("%w: item %d is %s", ErrState, into, st)
	}

	kind, from, err := t.kindState(ctx, id)
	if err != nil {
		return "", err
	}

	if !slices.Contains(next(kind, from), StateMerged) {
		return "", fmt.Errorf("%w: item %d %s -> merged", ErrState, id, from)
	}

	for _, n := range []int64{id, into} {
		if p, perr := pullOf(ctx, t, n); perr != nil || p != nil {
			return "", errors.Join(perr, invalid("item %d lands a pull request and merges with no other", n))
		}
	}

	return from, nil
}
