package tracker

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/lang"
	"patrol/internal/store"
)

const (
	DocGroom       = "groom"
	DocPlan        = "plan"
	DocResult      = "result"
	DocDescription = "description"

	SizeS = "S"
	SizeM = "M"
	SizeL = "L"
)

var ErrNoDoc = errors.New("no document")

// Fix is one file a change touches and what changes in it.
type Fix struct {
	Path   string `json:"path"`
	Change string `json:"change"`
}

// Binds of a StepAsk: after the groom, before any work step; after the land or the first reload past it; or before the
// step BindBefore names. BindBeforeLand is an approval's alone.
const (
	BindAfterGroom  = "after:groom"
	BindAfterLand   = "after:land"
	BindAfterReload = "after:reload"
	BindBefore      = "before:"
	BindBeforeLand  = "before:land"
)

// BindSteps are the steps of an issue's flow a BindBefore ask may name.
func BindSteps() []string {
	return []string{StepPlan, StepMockup, StepCode, StepChecks, StepReview, StepDesign}
}

// Binds are the values a StepAsk's bind takes.
func Binds() []string {
	steps := BindSteps()
	after := []string{BindAfterGroom, BindAfterLand, BindAfterReload}
	out := make([]string, 0, len(after)+len(steps))
	out = append(out, after...)

	for _, s := range steps {
		out = append(out, BindBefore+s)
	}

	return out
}

// ValidBind says bind is a value of Binds.
func ValidBind(bind string) bool { return slices.Contains(Binds(), bind) }

// IsAfter says bind holds the issue after its land.
func IsAfter(bind string) bool { return bind == BindAfterLand || bind == BindAfterReload }

// EventBind is a journal event: its kind and, per payload key, the values any of which it may have.
type EventBind struct {
	Kind  string              `json:"kind"`
	Match map[string][]string `json:"match,omitempty"`
	Count int                 `json:"count,omitempty"` // the Nth matching event; 0 or 1 the first
}

// String is the kind, then each match key and its values, then a count above 1.
func (e *EventBind) String() string {
	var out strings.Builder

	out.WriteString(e.Kind)

	for _, k := range slices.Sorted(maps.Keys(e.Match)) {
		out.WriteString(" " + k + "=" + strings.Join(e.Match[k], "|"))
	}

	if e.Count > 1 {
		fmt.Fprintf(&out, " ×%d", e.Count)
	}

	return out.String()
}

// StepAsk is a check an agent runs (after:*) or an action of the user (before:*) the flow waits for; Agent is set by patrol.
type StepAsk struct {
	ID      int64  `json:"id,omitempty"`
	Text    string `json:"text"`
	Command string `json:"command,omitempty"`
	Dir     string `json:"dir,omitempty"`
	Bind    string `json:"bind"`
	Delay   string `json:"delay,omitempty"` // a Go duration past the bind; empty: none
	// On makes an after:* check wait for a journal event; Delay is then only its fallback.
	On    *EventBind `json:"on,omitempty"`
	Agent string     `json:"agent,omitempty"`
	// Look marks an ask about how the page looks: it needs Shots (paths in the step's run dir) or the URL of a page kept up.
	Look  bool         `json:"look,omitempty"`
	URL   string       `json:"url,omitempty"`
	Shots []string     `json:"shots,omitempty"`
	Files []bus.Upload `json:"-"` // the checked Shots, read by the runner or patrol
	// Approval marks an approval's check, which takes no other text and is added to none.
	Approval bool `json:"-"`
}

// Holds says a, an open ask or check, holds the card's line, alone or added to it.
func (a *StepAsk) Holds(line *StepAsk) bool {
	command := strings.TrimSpace(line.Command)

	return strings.Contains("\n\n"+a.Text+"\n\n", "\n\n"+strings.TrimSpace(line.Text)+"\n\n") &&
		(command == "" || command == a.Command || strings.Contains(a.Text, "Command: "+command)) &&
		(line.Bind == a.Bind || strings.Contains(a.Text, "Added later ("+line.Bind))
}

// FiledAsk is a StepAsk as filed, open or settled; Recipient is the user or the agent that answers it.
type FiledAsk struct {
	ID                                   int64
	Recipient, Bind, Text, State, Answer string
}

// Groom is the lead's analysis of an item.
type Groom struct {
	Cause    string     `json:"cause"`
	Fix      []Fix      `json:"fix"`
	DoneWhen []DoneLine `json:"done_when"`
	Size     string     `json:"size"`
	Deps     []int64    `json:"deps,omitempty"`     // the steward's triage sets them, the lead's groom carries them
	UIMajor  bool       `json:"ui_major,omitempty"` // a layout or new elements: the designer drafts a mockup the user approves first
	Redraw   bool       `json:"redraw,omitempty"`   // an amend changed what the approved mockup shows
	Asks     []string   `json:"asks,omitempty"`
	StepAsks []StepAsk  `json:"step_asks,omitempty"` // checks and actions of the user, each bound to a step of the flow
	Related  []int64    `json:"related,omitempty"`
	Title    string     `json:"title,omitempty"` // renames the item; empty keeps it
	Staffing *Staffing  `json:"staffing,omitempty"`

	// Of a bug: the number of the issue that brought it, "old" or "unknown", and the check that missed it.
	CausedBy string `json:"caused_by,omitempty"`
	MissedBy string `json:"missed_by,omitempty"`

	// Deps removed by DropDep; triage and amend keep them out.
	DroppedDeps []int64 `json:"dropped_deps,omitempty"`

	// The approved mockup is the whole result: no fix, code, checks, review or design run and the approval closes the issue.
	MockupOnly bool `json:"mockup_only,omitempty"`

	// What a plan would add, for the code and review of an issue no plan step runs for.
	Signatures []string        `json:"signatures,omitempty"`
	Tests      []contract.Test `json:"tests,omitempty"`
	NotDoing   []string        `json:"not_doing,omitempty"`
}

// Plan is the architect's plan.
type Plan = contract.Plan

// Result is what works differently for the user, written by the coder.
type Result struct {
	Subject     string   `json:"subject"`
	Lines       []string `json:"lines"`
	ChangedNote string   `json:"changed_note,omitempty"`
}

func cleanPath(p string) (string, error) {
	if contract.BreaksLine(p) {
		return "", invalid("path %q holds a control character", p)
	}

	c := path.Clean(strings.TrimSpace(p))
	if c == "." || c == "" || path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") {
		return "", invalid("path %q must be repo-relative", p)
	}

	return c, nil
}

func checkFixes(fixes []Fix, what string) ([]string, error) {
	if len(fixes) == 0 {
		return nil, invalid("%s names no file", what)
	}

	var files []string

	for _, f := range fixes {
		p, err := cleanPath(f.Path)
		if err != nil {
			return nil, err
		}

		if contract.Glob(p) {
			return nil, invalid("%s: path %q is a glob: name each file", what, p)
		}

		if strings.TrimSpace(f.Change) == "" {
			return nil, invalid("%s: %s says no change", what, p)
		}

		files = append(files, p)
	}

	slices.Sort(files)

	return slices.Compact(files), nil
}

// lint trims the title and checks it and the done_when lines; an empty title keeps the item's.
func (g *Groom) lint(user string) error {
	g.Title = strings.TrimSpace(g.Title)
	if strings.Contains(g.Title, "\n") {
		return invalid("groom title must be one line")
	}

	if g.Title != "" {
		if err := lang.CheckTitle(g.Title, user); err != nil {
			return invalid("groom title: %v", err)
		}
	}

	for k := range g.DoneWhen {
		if err := g.DoneWhen[k].lint(); err != nil {
			return err
		}
	}

	return nil
}

func (g *Groom) check(user string) ([]string, error) {
	if strings.TrimSpace(g.Cause) == "" {
		return nil, invalid("groom has no cause")
	}

	if !slices.Contains([]string{SizeS, SizeM, SizeL}, g.Size) {
		return nil, invalid("size %q", g.Size)
	}

	if len(g.DoneWhen) == 0 {
		return nil, invalid("groom has no done_when line")
	}

	if err := g.lint(user); err != nil {
		return nil, err
	}

	if g.MockupOnly {
		if len(g.Fix) > 0 {
			return nil, invalid("a mockup_only groom names no fix")
		}

		return []string{}, nil
	}

	files, err := checkFixes(g.Fix, "groom fix")
	if err != nil {
		return nil, err
	}

	if g.UIMajor && !slices.ContainsFunc(files, isUI) {
		return nil, invalid("ui_major with no ui/ file")
	}

	return files, nil
}

func (t *txn) putDoc(ctx context.Context, id int64, kind, actor string, body any) (int, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", kind, err)
	}

	var version int

	err = t.QueryRowContext(ctx, `SELECT coalesce(max(version), 0) + 1 FROM item_doc WHERE item = ? AND kind = ?`, id, kind).
		Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("%s version: %w", kind, err)
	}

	_, err = t.ExecContext(ctx, `INSERT INTO item_doc (item, kind, version, at, actor, body) VALUES (?, ?, ?, ?, ?, ?)`,
		id, kind, version, t.at, actor, string(raw))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", kind, err)
	}

	return version, nil
}

// liveDeps is deps with each merged one replaced by its successors, sorted, unique and without id.
func (t *txn) liveDeps(ctx context.Context, id int64, deps []int64) ([]int64, error) {
	return t.liveWithout(ctx, id, deps, nil)
}

// liveWithout is liveDeps that never enters an id of dropped, listed or reached as a successor.
func (t *txn) liveWithout(ctx context.Context, id int64, deps, dropped []int64) ([]int64, error) {
	var (
		out  []int64
		seen = map[int64]bool{}
	)

	for queue := slices.Clone(deps); len(queue) > 0; queue = queue[1:] {
		d := queue[0]
		if seen[d] || slices.Contains(dropped, d) {
			continue
		}

		seen[d] = true

		next, err := t.successors(ctx, d)
		if err != nil {
			return nil, err
		}

		if len(next) == 0 {
			out = append(out, d)
		}

		for _, n := range next {
			if n != id {
				queue = append(queue, n)
			}
		}
	}

	slices.Sort(out)

	return out, nil
}

// successors of a merged dep: its merged_into, plus the dep's steward-filed children when that is a split part.
func (t *txn) successors(ctx context.Context, dep int64) ([]int64, error) {
	var into, parent sql.NullInt64

	err := t.QueryRowContext(ctx, `SELECT m.merged_into, p.parent FROM item m LEFT JOIN item p ON p.id = m.merged_into
		WHERE m.id = ?`, dep).Scan(&into, &parent)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !into.Valid {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("successors of #%d: %w", dep, err)
	}

	out := []int64{into.Int64}
	if parent.Int64 != dep {
		return out, nil
	}

	rows, err := t.QueryContext(ctx, `SELECT id FROM item WHERE parent = ? AND origin = ? ORDER BY id`, dep, OriginSteward)
	if err != nil {
		return nil, fmt.Errorf("parts of #%d: %w", dep, err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var n int64
		if err = rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("parts of #%d: %w", dep, err)
		}

		out = append(out, n)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("parts of #%d: %w", dep, err)
	}

	return out, nil
}

// openDeps is depsLeft without the blocked list, refusing a dep cycle and a dep that does not exist.
func (t *txn) openDeps(ctx context.Context, id int64, deps []int64) (string, error) {
	if err := t.refuseCycle(ctx, id, deps); err != nil {
		return "", err
	}

	open, _, err := t.leftDeps(ctx, id, deps, true)

	return open, err
}

// verifiedDeps is the verified_deps of id, each merged one replaced by its successors.
func (t *txn) verifiedDeps(ctx context.Context, id int64) ([]int64, error) {
	var raw string

	err := t.QueryRowContext(ctx, `SELECT verified_deps FROM item WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("item %d verified deps: %w", id, err)
	}

	var marked []int64

	if err = json.Unmarshal([]byte(raw), &marked); err != nil {
		return nil, fmt.Errorf("item %d verified deps: %w", id, err)
	}

	return t.liveDeps(ctx, id, marked)
}

// MarkVerified adds deps to the verified deps of an issue: they release it once done and not awaiting a build.
func (s *Store) MarkVerified(ctx context.Context, id int64, deps []int64) error {
	if len(deps) == 0 {
		return nil
	}

	return s.change(ctx, func(t *txn) error { return t.markVerified(ctx, id, deps) })
}

func (t *txn) markVerified(ctx context.Context, id int64, deps []int64) error {
	var raw string

	err := t.QueryRowContext(ctx, `SELECT verified_deps FROM item WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return fmt.Errorf("item %d verified deps: %w", id, err)
	}

	var marked []int64

	if err = json.Unmarshal([]byte(raw), &marked); err != nil {
		return fmt.Errorf("item %d verified deps: %w", id, err)
	}

	marked = slices.DeleteFunc(slices.Concat(marked, deps), func(d int64) bool { return d == id })
	slices.Sort(marked)
	marked = slices.Compact(marked)

	out, err := json.Marshal(append([]int64{}, marked...))
	if err != nil {
		return fmt.Errorf("item %d verified deps: %w", id, err)
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET verified_deps = ? WHERE id = ?`, string(out), id); err != nil {
		return fmt.Errorf("item %d verified deps: %w", id, err)
	}

	return nil
}

// VerifyDep marks a live dep of a groomed or dep-waiting issue verified; a groomed one not yet done waits again.
func (s *Store) VerifyDep(ctx context.Context, id, dep int64, actor string) error {
	return s.change(ctx, func(t *txn) error {
		if err := t.requireDepWait(ctx, id); err != nil {
			return err
		}

		deps, err := t.depsOf(ctx, id)
		if err != nil {
			return err
		}

		if !slices.Contains(deps, dep) {
			return invalid("#%d is not a dep of #%d", dep, id)
		}

		if merr := t.markVerified(ctx, id, []int64{dep}); merr != nil {
			return merr
		}

		left, _, err := t.depsLeft(ctx, id, deps)
		if err != nil {
			return err
		}

		if left != "" {
			err = t.setState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: left})
			if err != nil {
				return err
			}
		}

		_, err = t.addComment(ctx, id, RolePatrol, fmt.Sprintf("#%d marked verified by %s", dep, actor), 0)

		return err
	})
}

// requireDepWait is nil when id is groomed or waiting on deps.
func (t *txn) requireDepWait(ctx context.Context, id int64) error {
	var (
		st   State
		wait string
	)

	err := t.QueryRowContext(ctx, `SELECT state, waiting_reason FROM item WHERE id = ?`, id).Scan(&st, &wait)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return fmt.Errorf("item %d: %w", id, err)
	}

	if st != StateGroomed && (st != StateWaiting || wait != WaitDep) {
		return fmt.Errorf("%w: item %d is %s, not groomed or waiting on deps", ErrState, id, st)
	}

	return nil
}

// depsOf is the live deps of id not passed: its groom's, else the filed and waited ones without the dropped.
func (t *txn) depsOf(ctx context.Context, id int64) ([]int64, error) {
	deps, groomed, err := t.groomDeps(ctx, id)
	if err != nil {
		return nil, err
	}

	if groomed {
		return t.unpassed(ctx, id, deps)
	}

	filed, gone, waited, err := t.ungroomedDeps(ctx, id)
	if err != nil {
		return nil, err
	}

	return t.liveWithout(ctx, id, slices.Concat(filed, waited), gone)
}

const depMissing = "missing"

func depStuck(state State) bool {
	return state == StateWontfix || state == StateMerged || string(state) == depMissing
}

// ReleaseDeps moves an issue to groomed (without a groom, to new for a retry) once its deps are landed or done, verified
// ones done and not awaiting a build, a part to new once merged, else keeps it waiting; it returns the stuck deps.
func (s *Store) ReleaseDeps(ctx context.Context) ([]Blocked, error) {
	var (
		stuck []Blocked
		moves bool
	)

	// On the read pool, so a tick with nothing to move does not wait for the writer.
	err := store.Tx(ctx, s.readDB(), func(ctx context.Context, tx *sql.Tx) (err error) {
		t := &txn{Tx: tx, at: s.now().Unix(), bounds: s.bounds, noReview: s.noReview}
		stuck, moves, err = t.release(ctx, false)

		return err
	})
	if err == nil && moves {
		err = s.change(ctx, func(t *txn) (err error) {
			stuck, _, err = t.release(ctx, true)

			return err
		})
	}

	if err != nil {
		return nil, err
	}

	return stuck, nil
}

// waitMove writes the change of one waiter's state or ref; nil when there is none.
type waitMove func() error

// release applies each waiter's move; without apply it writes nothing and stops at the first, reporting moves.
func (t *txn) release(ctx context.Context, apply bool) (stuck []Blocked, moves bool, err error) {
	waiters, err := t.waiters(ctx, KindIssue)
	if err != nil {
		return nil, false, err
	}

	for _, w := range waiters {
		m, blocked, rerr := t.releaseDeps(ctx, w)
		if rerr == nil && m != nil {
			if !apply {
				return nil, true, nil
			}

			rerr = m()
		}

		if rerr != nil {
			return nil, false, rerr
		}

		stuck = append(stuck, blocked...)
	}

	if waiters, err = t.waiters(ctx, KindIssue); err != nil {
		return nil, false, err
	}

	refs := map[int64][]int64{}
	for _, w := range waiters {
		refs[w.id] = refIDs(w.ref)
	}

	stuck = append(stuck, waitCycles(refs)...)

	parts, moves, err := t.releaseParts(ctx, apply)

	return append(stuck, parts...), moves, err
}

// waiter is an item of a kind waiting on its deps.
type waiter struct {
	id        int64
	task, ref string
}

func (t *txn) waiters(ctx context.Context, kind Kind) ([]waiter, error) {
	rows, err := t.QueryContext(ctx, `SELECT id, task, waiting_ref FROM item WHERE kind = ? AND state = ?
		AND waiting_reason = ? ORDER BY id`, kind, StateWaiting, WaitDep)
	if err != nil {
		return nil, fmt.Errorf("waiting %ss: %w", kind, err)
	}

	defer func() { _ = rows.Close() }()

	var out []waiter

	for rows.Next() {
		var w waiter
		if err = rows.Scan(&w.id, &w.task, &w.ref); err != nil {
			return nil, fmt.Errorf("waiting %s: %w", kind, err)
		}

		out = append(out, w)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("waiting %ss: %w", kind, err)
	}

	return out, nil
}

// groomDeps is the deps of the item's groom in force, and whether it has one.
func (t *txn) groomDeps(ctx context.Context, id int64) (deps []int64, groomed bool, err error) {
	g, groomed, err := t.groomInForce(ctx, id)

	return g.Deps, groomed, err
}

// GroomInForce is whether the item has a groom in force.
func (s *Store) GroomInForce(ctx context.Context, id int64) (bool, error) {
	var groomed bool

	err := s.change(ctx, func(t *txn) error {
		var err error

		_, groomed, err = t.groomInForce(ctx, id)

		return err
	})

	return groomed, err
}

// AwaitsDep is whether id has an open dep and no stuck one; when not, deps is its live deps as `#1 #2`.
func (s *Store) AwaitsDep(ctx context.Context, id int64) (awaits bool, deps string, err error) {
	err = s.change(ctx, func(t *txn) error {
		awaits, deps = false, ""

		ids, derr := t.depsOf(ctx, id)
		if derr != nil {
			return derr
		}

		left, blocked, lerr := t.depsLeft(ctx, id, ids)
		if lerr != nil {
			return lerr
		}

		if left != "" && len(blocked) == 0 {
			awaits = true

			return nil
		}

		refs := make([]string, len(ids))
		for k, d := range ids {
			refs[k] = fmt.Sprintf("#%d", d)
		}

		deps = strings.Join(refs, " ")

		return nil
	})

	return awaits, deps, err
}

// groomInForce is the latest groom, unless the item returned to new after its latest item.groomed event.
func (t *txn) groomInForce(ctx context.Context, id int64) (Groom, bool, error) {
	g, groomed, err := t.latestGroom(ctx, id)
	if err != nil || !groomed {
		return Groom{}, false, err
	}

	var stale bool

	err = t.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM event WHERE item = ? AND kind = ? AND payload ->> 'to' = ?
		AND seq > coalesce((SELECT max(seq) FROM event WHERE item = ? AND kind = ?), 0))`,
		id, EventState, StateNew, id, EventGroomed).Scan(&stale)
	if err != nil {
		return Groom{}, false, fmt.Errorf("groom of #%d: %w", id, err)
	}

	if stale {
		return Groom{}, false, nil
	}

	return g, true, nil
}

func (t *txn) latestGroom(ctx context.Context, id int64) (g Groom, groomed bool, err error) {
	var raw string

	err = t.QueryRowContext(ctx, `SELECT body FROM item_doc WHERE item = ? AND kind = ? ORDER BY version DESC LIMIT 1`,
		id, DocGroom).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Groom{}, false, nil
	}

	if err != nil {
		return Groom{}, false, fmt.Errorf("groom of #%d: %w", id, err)
	}

	if err = json.Unmarshal([]byte(raw), &g); err != nil {
		return Groom{}, false, fmt.Errorf("groom of #%d: %w", id, err)
	}

	return g, true, nil
}

// CardKept says the newest groom stored by since equals the latest one, deps, redraw and the bug's cause aside.
func (s *Store) CardKept(ctx context.Context, id, since int64) (bool, error) {
	cards, stored, err := s.cardsSince(ctx, id, since)
	if err != nil || !stored {
		return false, err
	}

	for k := range cards {
		cards[k].Deps, cards[k].DroppedDeps, cards[k].Redraw = nil, nil, false
		cards[k].CausedBy, cards[k].MissedBy = "", ""
	}

	return sameJSON(&cards[0], &cards[1])
}

// cardsSince are the newest groom stored by since and the latest one; stored is false when none was stored by then.
func (s *Store) cardsSince(ctx context.Context, id, since int64) (cards [2]Groom, stored bool, err error) {
	var was, now string

	err = s.db.QueryRowContext(ctx, `SELECT w.body, n.body FROM item_doc w JOIN item_doc n ON n.item = w.item AND n.kind = w.kind
		WHERE w.item = ? AND w.kind = ? AND w.at <= ? ORDER BY w.version DESC, n.version DESC LIMIT 1`,
		id, DocGroom, since).Scan(&was, &now)
	if errors.Is(err, sql.ErrNoRows) {
		return cards, false, nil
	}

	if err != nil {
		return cards, false, fmt.Errorf("card of #%d: %w", id, err)
	}

	for k, raw := range []string{was, now} {
		if err = json.Unmarshal([]byte(raw), &cards[k]); err != nil {
			return cards, false, fmt.Errorf("card of #%d: %w", id, err)
		}
	}

	return cards, true, nil
}

// WaitAlso adds dep to the filed deps and the wait of an issue waiting on deps without a groom in force; false for any other issue.
func (s *Store) WaitAlso(ctx context.Context, id, dep int64) (bool, error) {
	var added bool

	err := s.change(ctx, func(t *txn) error {
		ungroomed, err := t.waitsUngroomed(ctx, id)
		if err != nil || !ungroomed {
			return err
		}

		added = true

		return t.waitAlso(ctx, id, dep)
	})

	return added, err
}

// waitAlso adds dep to the filed deps and the wait of an issue without a groom in force.
func (t *txn) waitAlso(ctx context.Context, id, dep int64) error {
	if cerr := t.refuseCycle(ctx, id, []int64{dep}); cerr != nil {
		return cerr
	}

	if uerr := t.unpass(ctx, id, []int64{dep}); uerr != nil {
		return uerr
	}

	filed, gone, waited, err := t.ungroomedDeps(ctx, id)
	if err != nil {
		return err
	}

	filed = append(filed, dep)
	slices.Sort(filed)
	filed = slices.Compact(filed)
	gone = slices.DeleteFunc(gone, func(n int64) bool { return n == dep })

	if derr := t.storeDeps(ctx, id, filed, gone); derr != nil {
		return derr
	}

	return t.settleUngroomed(ctx, id, append(waited, dep))
}

// DropDep removes a closed or cycle-closing dep from the groom, or without one the filed deps, of an issue waiting on deps.
func (s *Store) DropDep(ctx context.Context, id, dep int64, actor, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return invalid("say why dep #%d is dropped", dep)
	}

	return s.change(ctx, func(t *txn) error {
		ungroomed, err := t.waitsUngroomed(ctx, id)
		if err != nil {
			return err
		}

		if ungroomed {
			return t.dropUngroomed(ctx, id, dep, actor, reason)
		}

		g, err := t.droppable(ctx, id, dep)
		if err != nil {
			return err
		}

		g.DroppedDeps = append(g.DroppedDeps, dep)
		slices.Sort(g.DroppedDeps)
		g.DroppedDeps = slices.Compact(g.DroppedDeps)

		passed, err := t.passedDeps(ctx, id)
		if err != nil {
			return err
		}

		if g.Deps, err = t.liveWithout(ctx, id, g.Deps, slices.Concat(g.DroppedDeps, passed)); err != nil {
			return err
		}

		if _, err = t.putDoc(ctx, id, DocGroom, actor, &g); err != nil {
			return err
		}

		left, _, err := t.depsLeft(ctx, id, g.Deps)
		if err != nil {
			return err
		}

		to, w := StateGroomed, Waiting{}
		if left != "" {
			to, w = StateWaiting, Waiting{Reason: WaitDep, Ref: left}
		}

		err = t.setState(ctx, id, RolePatrol, to, w)
		if err != nil {
			return err
		}

		_, err = t.addComment(ctx, id, RolePatrol, fmt.Sprintf("#%d dropped from the deps by %s: %s", dep, actor, reason), 0)

		return err
	})
}

// droppable is the groom of an issue waiting on its deps, when dep is listed or live in it and passes requireDroppable.
func (t *txn) droppable(ctx context.Context, id, dep int64) (Groom, error) {
	g, err := t.waitingGroom(ctx, id)
	if err != nil {
		return g, err
	}

	if !slices.Contains(g.Deps, dep) {
		live, lerr := t.liveDeps(ctx, id, g.Deps)
		if lerr != nil {
			return g, lerr
		}

		if !slices.Contains(live, dep) {
			return g, invalid("#%d is not a dep of #%d", dep, id)
		}
	}

	return g, t.requireDroppable(ctx, id, dep)
}

// requireStuck is nil when dep ended without being done or is gone.
func (t *txn) requireStuck(ctx context.Context, dep int64) error {
	dst, err := t.state(ctx, dep)
	if errors.Is(err, ErrNoItem) {
		dst = State(depMissing)
	} else if err != nil {
		return err
	}

	if !depStuck(dst) {
		return invalid("dep #%d is %s, not closed", dep, dst)
	}

	return nil
}

// waitsUngroomed is whether the issue waits on deps and has no groom.
func (t *txn) waitsUngroomed(ctx context.Context, id int64) (bool, error) {
	var (
		st   State
		wait string
	)

	err := t.QueryRowContext(ctx, `SELECT state, waiting_reason FROM item WHERE id = ?`, id).Scan(&st, &wait)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return false, fmt.Errorf("item %d: %w", id, err)
	}

	if st != StateWaiting || wait != WaitDep {
		return false, nil
	}

	_, groomed, err := t.groomInForce(ctx, id)

	return !groomed, err
}

// dropUngroomed drops dep from the filed deps and the wait of an issue without a groom and records it in dropped_deps, so
// a regroom keeps it out; the issue returns to new for a groom once no dep is left.
func (t *txn) dropUngroomed(ctx context.Context, id, dep int64, actor, reason string) error {
	filed, gone, waited, err := t.ungroomedDeps(ctx, id)
	if err != nil {
		return err
	}

	if !slices.Contains(filed, dep) && !slices.Contains(waited, dep) {
		return invalid("#%d is not a dep of #%d", dep, id)
	}

	err = t.requireDroppable(ctx, id, dep)
	if err != nil {
		return err
	}

	gone = append(gone, dep)
	slices.Sort(gone)
	gone = slices.Compact(gone)

	rest, err := t.liveWithout(ctx, id, slices.Concat(filed, waited), gone)
	if err != nil {
		return err
	}

	if filed, err = t.liveWithout(ctx, id, filed, gone); err != nil {
		return err
	}

	err = t.storeDeps(ctx, id, filed, gone)
	if err != nil {
		return err
	}

	err = t.settleUngroomed(ctx, id, rest)
	if err != nil {
		return err
	}

	_, err = t.addComment(ctx, id, RolePatrol, fmt.Sprintf("#%d dropped from the deps by %s: %s", dep, actor, reason), 0)

	return err
}

// ungroomedDeps are the filed and dropped deps of an issue without a groom in force, the filed ones without those its
// stale groom dropped, and the live deps of its wait; neither holds a passed one.
func (t *txn) ungroomedDeps(ctx context.Context, id int64) (filed, dropped, waited []int64, err error) {
	var deps, gone, ref string

	err = t.QueryRowContext(ctx, `SELECT deps, dropped_deps, waiting_ref FROM item WHERE id = ?`, id).Scan(&deps, &gone, &ref)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("item %d: %w", id, err)
	}

	if err = json.Unmarshal([]byte(deps), &filed); err != nil {
		return nil, nil, nil, fmt.Errorf("item %d deps: %w", id, err)
	}

	if err = json.Unmarshal([]byte(gone), &dropped); err != nil {
		return nil, nil, nil, fmt.Errorf("item %d dropped deps: %w", id, err)
	}

	stale, _, err := t.latestGroom(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}

	passed, err := t.passedDeps(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}

	if out := slices.Concat(stale.DroppedDeps, passed); len(out) > 0 {
		if filed, err = t.liveWithout(ctx, id, filed, out); err != nil {
			return nil, nil, nil, err
		}
	}

	waited, err = t.liveWithout(ctx, id, refIDs(ref), passed)

	return filed, dropped, waited, err
}

// settleUngroomed makes an issue without a groom wait on the open ones of deps, or return to new for a groom when none is open.
func (t *txn) settleUngroomed(ctx context.Context, id int64, deps []int64) error {
	left, _, err := t.depsLeft(ctx, id, deps)
	if err != nil {
		return err
	}

	if left != "" {
		return t.setState(ctx, id, RolePatrol, StateWaiting, Waiting{Reason: WaitDep, Ref: left})
	}

	err = t.setState(ctx, id, RolePatrol, StateNew, Waiting{})
	if err != nil {
		return err
	}

	return t.markRetried(ctx, id, RolePatrol, StepGroom)
}

func (t *txn) storeDeps(ctx context.Context, id int64, deps, dropped []int64) error {
	d, err := json.Marshal(append([]int64{}, deps...))
	if err != nil {
		return fmt.Errorf("item %d deps: %w", id, err)
	}

	g, err := json.Marshal(append([]int64{}, dropped...))
	if err != nil {
		return fmt.Errorf("item %d dropped deps: %w", id, err)
	}

	if _, err = t.ExecContext(ctx, `UPDATE item SET deps = ?, dropped_deps = ? WHERE id = ?`, string(d), string(g), id); err != nil {
		return fmt.Errorf("item %d deps: %w", id, err)
	}

	return nil
}

// waitingGroom is the groom in force of an issue waiting on its deps.
func (t *txn) waitingGroom(ctx context.Context, id int64) (Groom, error) {
	var (
		st   State
		wait string
	)

	err := t.QueryRowContext(ctx, `SELECT state, waiting_reason FROM item WHERE id = ?`, id).Scan(&st, &wait)
	if errors.Is(err, sql.ErrNoRows) {
		return Groom{}, fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return Groom{}, fmt.Errorf("item %d: %w", id, err)
	}

	g, groomed, err := t.groomInForce(ctx, id)
	if err != nil {
		return Groom{}, err
	}

	if st != StateWaiting || wait != WaitDep || !groomed {
		return Groom{}, fmt.Errorf("%w: item %d is %s, not waiting on the deps of a groom", ErrState, id, st)
	}

	return g, nil
}

// refIDs are the `#N` words of a waiting ref.
func refIDs(ref string) []int64 {
	var ids []int64

	for f := range strings.FieldsSeq(ref) {
		if n, err := strconv.ParseInt(strings.TrimPrefix(f, "#"), 10, 64); err == nil && n > 0 && strings.HasPrefix(f, "#") {
			ids = append(ids, n)
		}
	}

	return ids
}

// WaitBack makes a new issue wait (dep) on the open ones of deps; false when none is open.
func (s *Store) WaitBack(ctx context.Context, id int64, actor string, deps []int64) (bool, error) {
	var waiting bool

	err := s.change(ctx, func(t *txn) error {
		waiting = false

		st, err := t.state(ctx, id)
		if err != nil {
			return err
		}

		if st != StateNew {
			return fmt.Errorf("%w: item %d is %s, a back makes only a new issue wait", ErrState, id, st)
		}

		if uerr := t.unpass(ctx, id, deps); uerr != nil {
			return uerr
		}

		open, err := t.openDeps(ctx, id, deps)
		if err != nil || open == "" {
			return err
		}

		waiting = true

		return t.setState(ctx, id, actor, StateWaiting, Waiting{Reason: WaitDep, Ref: open})
	})
	if err != nil {
		return false, err
	}

	return waiting, nil
}

// releases says dep in state st no longer holds its waiter.
func (t *txn) releases(ctx context.Context, dep int64, st State, verified bool) (bool, error) {
	if !verified {
		return st == StateDone || st == StateLanded, nil
	}

	if st != StateDone {
		return false, nil
	}

	var awaits bool

	if err := t.QueryRowContext(ctx, `SELECT awaits_build FROM item WHERE id = ?`, dep).Scan(&awaits); err != nil {
		return false, fmt.Errorf("item %d awaits build: %w", dep, err)
	}

	return !awaits, nil
}

// depsLeft is the live deps of id still open, as `#1 #2`, and those that ended undone.
func (t *txn) depsLeft(ctx context.Context, id int64, deps []int64) (string, []Blocked, error) {
	return t.leftDeps(ctx, id, deps, false)
}

// depState is the state of dep, depMissing when it does not exist unless strict.
func (t *txn) depState(ctx context.Context, dep int64, strict bool) (State, error) {
	st, err := t.state(ctx, dep)
	if errors.Is(err, ErrNoItem) && !strict {
		return State(depMissing), nil
	}

	return st, err
}

// leftDeps is depsLeft; strict refuses a dep that does not exist, else it counts as missing.
func (t *txn) leftDeps(ctx context.Context, id int64, deps []int64, strict bool) (string, []Blocked, error) {
	deps, err := t.liveDeps(ctx, id, deps)
	if err != nil {
		return "", nil, err
	}

	verified, err := t.verifiedDeps(ctx, id)
	if err != nil {
		return "", nil, err
	}

	var (
		open    []string
		blocked []Blocked
	)

	for _, d := range deps {
		st, err := t.depState(ctx, d, strict)
		if err != nil {
			return "", nil, err
		}

		released, err := t.releases(ctx, d, st, slices.Contains(verified, d))
		if err != nil {
			return "", nil, err
		}

		if released {
			continue
		}

		open = append(open, fmt.Sprintf("#%d", d))

		if depStuck(st) {
			blocked = append(blocked, Blocked{ID: id, Dep: d, State: st})
		}
	}

	return strings.Join(open, " "), blocked, nil
}

func (t *txn) releaseDeps(ctx context.Context, w waiter) (waitMove, []Blocked, error) {
	deps, groomed, err := t.groomDeps(ctx, w.id)
	if err != nil {
		return nil, nil, err
	}

	if !groomed {
		deps = refIDs(w.ref)
	}

	if len(deps) == 0 {
		return nil, nil, nil
	}

	if deps, err = t.unpassed(ctx, w.id, deps); err != nil {
		return nil, nil, err
	}

	want, blocked, err := t.depsLeft(ctx, w.id, deps)
	if err != nil {
		return nil, nil, err
	}

	id, ref := w.id, w.ref
	to := func(state State, wait Waiting) waitMove {
		return func() error { return t.setState(ctx, id, RolePatrol, state, wait) }
	}

	switch {
	case want == "" && !groomed:
		return func() error {
			if serr := to(StateNew, Waiting{})(); serr != nil {
				return serr
			}

			return t.markRetried(ctx, id, RolePatrol, StepGroom)
		}, nil, nil
	case want == "":
		return to(StateGroomed, Waiting{}), nil, nil
	case want != ref:
		return to(StateWaiting, Waiting{Reason: WaitDep, Ref: want}), blocked, nil
	}

	return nil, blocked, nil
}

// PutGroom stores a new groom version, sets the size, files and shape, and moves a new or waiting item to groomed, or
// to waiting while a dep is open.
func (s *Store) PutGroom(ctx context.Context, id int64, actor string, g *Groom) error {
	files, err := g.check(s.userLanguage())
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		st, err := t.groom(ctx, id, actor, g, files)
		if err != nil {
			return err
		}

		deps, err := t.openDeps(ctx, id, g.Deps)
		if err != nil {
			return err
		}

		switch {
		case deps != "":
			return t.setState(ctx, id, actor, StateWaiting, Waiting{Reason: WaitDep, Ref: deps})
		case st != StateGroomed:
			return t.setState(ctx, id, actor, StateGroomed, Waiting{})
		}

		return nil
	})
}

// groom stores the document, size, files and shape; it returns the item's state before.
func (t *txn) groom(ctx context.Context, id int64, actor string, g *Groom, files []string) (State, error) {
	var (
		kind Category
		st   State
	)

	err := t.QueryRowContext(ctx, `SELECT category, state FROM item WHERE id = ?`, id).Scan(&kind, &st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w %d", ErrNoItem, id)
	}

	if err != nil {
		return "", fmt.Errorf("item %d: %w", id, err)
	}

	if st != StateNew && st != StateGroomed && st != StateWaiting {
		return "", fmt.Errorf("%w: item %d is %s", ErrState, id, st)
	}

	version, err := t.putDoc(ctx, id, DocGroom, actor, g)
	if err != nil {
		return "", err
	}

	shape, err := t.reshape(ctx, id, kind, g, files)
	if err != nil {
		return "", err
	}

	return st, t.log(ctx, EventGroomed, actor, id, 0,
		map[string]any{keyVersion: version, keySize: g.Size, keyShape: shape, keyTitle: g.Title})
}

// reshape sets the item's size, files, shape and title from its groom.
func (t *txn) reshape(ctx context.Context, id int64, kind Category, g *Groom, files []string) (Shape, error) {
	shape := DeriveShape(kind, g.Size, files, g.UIMajor, g.Staffing, t.bounds)
	if g.MockupOnly {
		shape = mockupOnlyShape(shape)
	}

	rawShape, err := json.Marshal(shape)
	if err != nil {
		return Shape{}, fmt.Errorf("shape: %w", err)
	}

	rawFiles, err := json.Marshal(files)
	if err != nil {
		return Shape{}, fmt.Errorf("files: %w", err)
	}

	// 0 for no issue: "", "old" and "unknown".
	cause, _ := strconv.ParseInt(g.CausedBy, 10, 64)

	_, err = t.ExecContext(ctx, `UPDATE item SET size = ?, shape = ?, files = ?, title = coalesce(nullif(?, ''), title),
		caused_by = ?, missed_by = ?, updated = ? WHERE id = ?`,
		g.Size, string(rawShape), string(rawFiles), g.Title, cause, g.MissedBy, t.at, id)
	if err != nil {
		return Shape{}, fmt.Errorf("groom: %w", err)
	}

	return shape, nil
}

// requireAmendable refuses a new or dep-waiting issue without a groom in force: an amend would put the stale one back.
func (t *txn) requireAmendable(ctx context.Context, id int64) error {
	st, err := t.state(ctx, id)
	if err != nil {
		return err
	}

	ungroomed, err := t.waitsUngroomed(ctx, id)
	if err != nil {
		return err
	}

	if st == StateNew {
		_, groomed, gerr := t.groomInForce(ctx, id)
		if gerr != nil {
			return gerr
		}

		ungroomed = !groomed
	}

	if ungroomed {
		return fmt.Errorf("%w: item %d is %s without a groom in force, an amend rewrites only one in force", ErrState, id, st)
	}

	return nil
}

// amendGroom stores g as the newest groom unless it equals it.
func (t *txn) amendGroom(ctx context.Context, id int64, actor string, g *Groom, files []string) (bool, error) {
	was, _, err := t.latestGroom(ctx, id)
	if err != nil {
		return false, err
	}

	was.Redraw = g.Redraw

	same, err := sameJSON(&was, g)
	if err != nil || same {
		return false, err
	}

	version, err := t.putDoc(ctx, id, DocGroom, actor, g)
	if err != nil {
		return false, err
	}

	var kind Category

	if err = t.QueryRowContext(ctx, `SELECT category FROM item WHERE id = ?`, id).Scan(&kind); err != nil {
		return false, fmt.Errorf("item %d: %w", id, err)
	}

	shape, err := t.reshape(ctx, id, kind, g, files)
	if err != nil {
		return false, err
	}

	return true, t.log(ctx, EventGroomed, actor, id, 0,
		map[string]any{keyVersion: version, keySize: g.Size, keyShape: shape, keyTitle: g.Title})
}

// waitOnAmended moves a working or asking item with one of deps open to waiting (dep); true when it moved.
func (t *txn) waitOnAmended(ctx context.Context, id int64, actor string, deps []int64) (bool, error) {
	open, err := t.openDeps(ctx, id, deps)
	if err != nil || open == "" {
		return false, err
	}

	st, err := t.state(ctx, id)
	if err != nil || st != StateWorking && st != StateAsking {
		return false, err
	}

	return true, t.setState(ctx, id, actor, StateWaiting, Waiting{Reason: WaitDep, Ref: open})
}

func sameJSON(a, b any) (bool, error) {
	x, err := json.Marshal(a)
	if err != nil {
		return false, fmt.Errorf("groom: %w", err)
	}

	y, err := json.Marshal(b)
	if err != nil {
		return false, fmt.Errorf("groom: %w", err)
	}

	return bytes.Equal(x, y), nil
}

// PutDoc stores a new version of a plan, a result or a part's sorted threads.
func (s *Store) PutDoc(ctx context.Context, id int64, actor string, body any) error {
	kind, err := docKind(body)
	if err != nil {
		return err
	}

	return s.change(ctx, func(t *txn) error {
		if err := t.touch(ctx, id); err != nil {
			return err
		}

		version, err := t.putDoc(ctx, id, kind, actor, body)
		if err != nil {
			return err
		}

		return t.log(ctx, EventDoc, actor, id, 0, map[string]any{keyKind: kind, keyVersion: version})
	})
}

// PutDescription stores a review's MR description as a new version unless it is blank or equals the latest one.
func (s *Store) PutDescription(ctx context.Context, id int64, actor, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	return s.change(ctx, func(t *txn) error {
		var last string
		if err := t.latestInto(ctx, id, DocDescription, &last); err != nil {
			return err
		}

		if last == text {
			return nil
		}

		if err := t.touch(ctx, id); err != nil {
			return err
		}

		version, err := t.putDoc(ctx, id, DocDescription, actor, text)
		if err != nil {
			return err
		}

		return t.log(ctx, EventDoc, actor, id, 0, map[string]any{keyKind: DocDescription, keyVersion: version})
	})
}

func docKind(body any) (string, error) {
	switch b := body.(type) {
	case *Plan:
		if err := b.Check(false); err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalid, err)
		}

		return DocPlan, nil
	case *Result:
		if strings.TrimSpace(b.Subject) == "" || len(b.Lines) == 0 && strings.TrimSpace(b.ChangedNote) == "" {
			return "", invalid("result needs a subject and a line or a changed note")
		}

		return DocResult, nil
	case *Threads:
		return DocThreads, b.check()
	}

	return "", invalid("document %T", body)
}

// LatestDoc is the newest version of a kind; ErrNoDoc when there is none.
func (s *Store) LatestDoc(ctx context.Context, id int64, kind string) (Doc, error) {
	var (
		d   Doc
		raw string
	)

	err := s.db.QueryRowContext(ctx, `SELECT version, at, actor, body FROM item_doc WHERE item = ? AND kind = ?
		ORDER BY version DESC LIMIT 1`, id, kind).Scan(&d.Version, &d.At, &d.Actor, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("%w: %s of #%d", ErrNoDoc, kind, id)
	}

	if err != nil {
		return d, fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	d.Body = json.RawMessage(raw)

	return d, nil
}

// LatestInto decodes the newest version of a kind into v; ErrNoDoc when there is none.
func (s *Store) LatestInto(ctx context.Context, id int64, kind string, v any) error {
	d, err := s.LatestDoc(ctx, id, kind)
	if err != nil {
		return err
	}

	err = json.Unmarshal(d.Body, v)
	if err != nil {
		return fmt.Errorf("%s of #%d: %w", kind, id, err)
	}

	return nil
}
