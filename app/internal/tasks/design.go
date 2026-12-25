package tasks

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"patrol/internal/taskitem"
	"patrol/internal/tracker"
)

// Design is the planner's split of a task into parts, or of a led epic into tasks, pending until the user approves it.
type Design struct {
	Parts []tracker.PartSpec `json:"parts"`
	Tasks []EpicTask         `json:"tasks,omitempty"`
}

// EpicTask is a child task an epic design asks for; After names design tasks or existing child keys.
type EpicTask struct {
	Name        string   `json:"name"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	After       []string `json:"after,omitempty"`
}

// DesignDiff is what approving a design does to the task's parts.
type DesignDiff struct {
	File  []tracker.PartSpec `json:"file,omitempty"`
	Amend []Amend            `json:"amend,omitempty"`
	Close []int64            `json:"close,omitempty"`
}

// Amend is a new spec for an open part that DiffDesign lets change.
type Amend struct {
	ID   int64            `json:"id"`
	Spec tracker.PartSpec `json:"spec"`
}

var (
	ErrDesign   = errors.New("design")
	ErrNoDesign = errors.New("no pending design")
	ErrNoTask   = errors.New("no task")

	taskName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

func designErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDesign, fmt.Sprintf(format, args...))
}

// Empty says the design changes nothing.
func (d *DesignDiff) Empty() bool { return len(d.File)+len(d.Amend)+len(d.Close) == 0 }

func (d *DesignDiff) String() string {
	return fmt.Sprintf("%d new, %d amended, %d closed", len(d.File), len(d.Amend), len(d.Close))
}

// DesignHash names a pruned design and what approving it does; "" when they do not encode.
func DesignHash(d *Design, diff *DesignDiff) string {
	raw, err := json.Marshal(struct {
		Design *Design     `json:"design"`
		Diff   *DesignDiff `json:"diff"`
	}{d, diff})
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:])
}

// ParseDesign reads a design.json: {"parts": [spec…]} or {"tasks": [task…]}, no other field.
func ParseDesign(data []byte) (*Design, error) {
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(data, &shape); err != nil {
		return nil, designErr("%v", err)
	}

	if _, ok := shape["tasks"]; ok {
		if _, both := shape["parts"]; both {
			return nil, designErr("a design holds parts or tasks, not both")
		}

		return parseEpicDesign(data)
	}

	parts, err := tracker.DecodeDesignParts(data)
	if err != nil {
		return nil, designErr("%v", err)
	}

	d := Design{Parts: parts}

	if err = tracker.CheckSpecs(d.Parts); err != nil {
		return nil, designErr("%v", err)
	}

	for k := range d.Parts {
		if d.Parts[k].TeamReview == nil {
			d.Parts[k].TeamReview = new(true)
		}
	}

	return &d, nil
}

func parseEpicDesign(data []byte) (*Design, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var d Design
	if err := dec.Decode(&d); err != nil {
		return nil, designErr("%v", err)
	}

	if len(d.Tasks) == 0 {
		return nil, designErr("an epic design lists at least one task")
	}

	seen := map[string]bool{}

	for k := range d.Tasks {
		x := &d.Tasks[k]

		switch {
		case !taskName.MatchString(x.Name):
			return nil, designErr("task name %q is not lowercase-dash", x.Name)
		case seen[x.Name]:
			return nil, designErr("task %s is named twice", x.Name)
		case strings.TrimSpace(x.Summary) == "" || strings.TrimSpace(x.Description) == "":
			return nil, designErr("task %s needs a summary and a description", x.Name)
		}

		seen[x.Name] = true
	}

	return &d, nil
}

// shipped says the part has an MR or a merge commit: a design that leaves it out does not close it.
func shipped(i *tracker.Item) bool { return i.MR != "" || i.SHA != "" }

// frozen says the part's spec no longer changes: it is shipped, other than an MR on a part still new.
func frozen(i *tracker.Item) bool { return shipped(i) && (i.SHA != "" || i.State != tracker.StateNew) }

// DiffDesign compares a checked design with the task's parts and their specs: a new name is filed, an open part not
// shipped, or new with an MR and no merge, takes its new spec; one not shipped that the design leaves out closes.
func DiffDesign(d *Design, parts []tracker.Item, specs map[int64]tracker.PartSpec) (DesignDiff, error) {
	var diff DesignDiff

	byName, named := map[string]*tracker.Item{}, map[string]bool{}
	for k := range parts {
		byName[parts[k].Name] = &parts[k]
	}

	for k := range d.Parts {
		s := &d.Parts[k]
		named[s.Name] = true

		if err := diffPart(&diff, s, byName[s.Name], specs, parts); err != nil {
			return diff, err
		}
	}

	closing := map[string]bool{}

	for k := range parts {
		x := &parts[k]
		if x.Open() && !shipped(x) && !named[x.Name] {
			diff.Close, closing[x.Name] = append(diff.Close, x.ID), true
		}
	}

	return diff, errors.Join(checkAfter(d, byName, named, closing), checkHost(d, byName, named, closing))
}

// kept says the design names the part or keeps it among the task's parts.
func kept(name string, byName map[string]*tracker.Item, named, closing map[string]bool) bool {
	ex, ok := byName[name]

	return named[name] || ok && !closing[name] && ex.State != tracker.StateWontfix
}

// checkAfter refuses an after name the design neither names nor keeps among the task's parts.
func checkAfter(d *Design, byName map[string]*tracker.Item, named, closing map[string]bool) error {
	for k := range d.Parts {
		for _, a := range d.Parts[k].After {
			if !kept(a, byName, named, closing) {
				return designErr("part %s waits for %s, which the design does not keep", d.Parts[k].Name, a)
			}
		}
	}

	return nil
}

// checkHost refuses a host name the design neither names nor keeps among the task's parts.
func checkHost(d *Design, byName map[string]*tracker.Item, named, closing map[string]bool) error {
	for k := range d.Parts {
		if h := d.Parts[k].Host; h != "" && !kept(h, byName, named, closing) {
			return designErr("part %s tests on the host part %s, which the design does not keep", d.Parts[k].Name, h)
		}
	}

	return nil
}

// diffPart adds what the design's spec s does to ex, its part of the same name or nil.
func diffPart(diff *DesignDiff, s *tracker.PartSpec, ex *tracker.Item, specs map[int64]tracker.PartSpec, parts []tracker.Item) error {
	if ex == nil {
		if err := freeBranch(parts, s); err != nil {
			return err
		}

		diff.File = append(diff.File, *s)

		return nil
	}

	old, has := specs[ex.ID]

	switch {
	case !ex.Open():
		return closedPart(s, ex, &old, has)
	case ex.Repo != s.Repo || ex.Branch != s.Branch:
		return designErr("part %s keeps repo %s and branch %s", s.Name, ex.Repo, ex.Branch)
	case has && sameSpec(&old, s):
	case frozen(ex):
		return designErr("part %s has shipped; leave it out or as it is", s.Name)
	default:
		diff.Amend = append(diff.Amend, Amend{ID: ex.ID, Spec: *s})
	}

	return nil
}

// closedPart accepts a done part named as stored or unstored; any other closed part needs a new name.
func closedPart(s *tracker.PartSpec, ex *tracker.Item, old *tracker.PartSpec, has bool) error {
	switch {
	case ex.State != tracker.StateDone:
		return designErr("part %s is %s; name a new part", s.Name, ex.State)
	case has && !sameSpec(old, s):
		return designErr("part %s is done; leave it out or as it is", s.Name)
	}

	return nil
}

func freeBranch(parts []tracker.Item, s *tracker.PartSpec) error {
	for k := range parts {
		if parts[k].Repo == s.Repo && parts[k].Branch == s.Branch {
			return designErr("part %s takes branch %s of part %s", s.Name, s.Branch, parts[k].Name)
		}
	}

	return nil
}

func sameSpec(a, b *tracker.PartSpec) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)

	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// ProposeDesign checks the design against the task's parts and REPOS and stores it as the pending one.
func (t *Tasks) ProposeDesign(ctx context.Context, key string, d *Design) (DesignDiff, error) {
	if t.IsLedEpic(key) {
		return DesignDiff{}, designErr("an epic is split into tasks, not parts")
	}

	for k := range d.Parts {
		p := &d.Parts[k]
		if !dirExists(filepath.Join(t.paths.Repos, p.Repo)) {
			return DesignDiff{}, designErr("part %s: no repo %s under REPOS", p.Name, p.Repo)
		}

		// EqualFold: macOS paths ignore case.
		if strings.EqualFold(p.Branch, tracker.HostBranch(key)) {
			return DesignDiff{}, designErr("part %s: branch %s is reserved for the worktree patrol makes and removes for a test step",
				p.Name, p.Branch)
		}
	}

	diff, err := t.diff(ctx, key, d)
	if err != nil {
		return diff, err
	}

	if diff.Empty() {
		return diff, t.withdraw(ctx, key)
	}

	if err := t.storeDesign(ctx, key, d); err != nil {
		return diff, err
	}

	if err := t.CloseAsks(ctx, key); err != nil {
		return diff, err
	}

	if lerr := t.Log(ctx, key, "design", "proposed: "+diff.String()); lerr != nil {
		return diff, lerr
	}

	return diff, t.syncStage(ctx, key)
}

// ProposeEpicDesign checks a design of a led epic's tasks against its cached children and stores it as the pending one.
func (t *Tasks) ProposeEpicDesign(ctx context.Context, key string, d *Design) error {
	if !t.IsLedEpic(key) {
		return designErr("%s has no epic card", key)
	}

	if len(d.Parts) > 0 || len(d.Tasks) == 0 {
		return designErr("an epic design lists tasks and no parts")
	}

	children, err := t.epicChildren(ctx)
	if err != nil {
		return err
	}

	known := map[string]bool{}
	for _, c := range children[key] {
		known[c.Key] = true
	}

	for k := range d.Tasks {
		known[d.Tasks[k].Name] = true
	}

	waits := map[string][]string{}

	for k := range d.Tasks {
		x := &d.Tasks[k]

		for _, a := range x.After {
			if !known[a] {
				return designErr("task %s waits for %s, neither a task of the design nor a child of %s", x.Name, a, key)
			}

			waits[x.Name] = append(waits[x.Name], a)
		}
	}

	if at := cycleAt(waits); at != "" {
		return designErr("task %s waits for itself", at)
	}

	if err := t.storeDesign(ctx, key, d); err != nil {
		return err
	}

	if err := t.CloseAsks(ctx, key); err != nil {
		return err
	}

	if err := t.Log(ctx, key, "design", fmt.Sprintf("proposed: %d tasks", len(d.Tasks))); err != nil {
		return err
	}

	return t.syncStage(ctx, key)
}

func (t *Tasks) storeDesign(ctx context.Context, key string, d *Design) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("design of %s: %w", key, err)
	}

	res, err := t.db.ExecContext(ctx, `UPDATE task SET design = ? WHERE key = ?`, string(raw), key)
	if err != nil {
		return fmt.Errorf("design of %s: %w", key, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return designErr("no task %s", key)
	}

	return nil
}

// withdraw clears the pending design of an empty diff; with none pending the empty diff is refused.
func (t *Tasks) withdraw(ctx context.Context, key string) error {
	var raw string

	err := t.db.QueryRowContext(ctx, `SELECT design FROM task WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw == "" {
		return designErr("it changes no part")
	}

	if err != nil {
		return fmt.Errorf("design of %s: %w", key, err)
	}

	return t.ClearDesign(ctx, key, "withdrawn: it changes no part")
}

// partSpecs is the task's parts and the stored spec of each that has one.
func (t *Tasks) partSpecs(ctx context.Context, key string) ([]tracker.Item, map[int64]tracker.PartSpec, error) {
	store := t.partStore()

	parts, err := store.Parts(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	specs := map[int64]tracker.PartSpec{}

	for k := range parts {
		s, ok, serr := store.Spec(ctx, parts[k].ID)
		if serr != nil {
			return nil, nil, serr
		}

		if ok {
			specs[parts[k].ID] = s
		}
	}

	return parts, specs, nil
}

func (t *Tasks) diff(ctx context.Context, key string, d *Design) (DesignDiff, error) {
	parts, specs, err := t.partSpecs(ctx, key)
	if err != nil {
		return DesignDiff{}, err
	}

	diff, err := DiffDesign(d, parts, specs)
	if err != nil {
		return diff, err
	}

	items, err := t.Items(ctx, key)
	if err != nil {
		return diff, err
	}

	return diff, checkNextDeps(d, parts, items)
}

// checkNextDeps refuses an after_items id the task's Next items lack and a part and a Next item that wait for each other.
func checkNextDeps(d *Design, parts []tracker.Item, items []taskitem.Item) error {
	known := map[int64]bool{}
	for k := range items {
		known[items[k].ID] = true
	}

	waits := map[string][]string{}

	for k := range d.Parts {
		p := &d.Parts[k]

		for _, a := range p.After {
			waits["part "+p.Name] = append(waits["part "+p.Name], "part "+a)
		}

		for _, n := range p.AfterItems {
			if !known[n] {
				return designErr("part %s waits for Next item #%d, which the task lacks", p.Name, n)
			}

			waits["part "+p.Name] = append(waits["part "+p.Name], fmt.Sprintf("Next item #%d", n))
		}
	}

	addItemWaits(waits, parts, items)

	if at := cycleAt(waits); at != "" {
		return designErr("%s waits for itself through the parts and Next items", at)
	}

	return nil
}

// addItemWaits adds the edges of the open Next items to the wait graph.
func addItemWaits(waits map[string][]string, parts []tracker.Item, items []taskitem.Item) {
	name := map[int64]string{}
	for k := range parts {
		name[parts[k].ID] = parts[k].Name
	}

	for k := range items {
		it, from := &items[k], fmt.Sprintf("Next item #%d", items[k].ID)

		if it.State != taskitem.StateOpen {
			continue
		}

		for _, id := range it.AfterParts {
			waits[from] = append(waits[from], "part "+name[id])
		}

		for _, n := range it.AfterItems {
			waits[from] = append(waits[from], fmt.Sprintf("Next item #%d", n))
		}
	}
}

// cycleAt is a node on a cycle of the wait graph, "" when there is none.
func cycleAt(waits map[string][]string) string {
	const (
		onPath = iota + 1
		checked
	)

	state := map[string]int{}

	var visit func(string) string

	visit = func(n string) string {
		switch state[n] {
		case onPath:
			return n
		case checked:
			return ""
		}

		state[n] = onPath

		for _, d := range waits[n] {
			if at := visit(d); at != "" {
				return at
			}
		}

		state[n] = checked

		return ""
	}

	for _, n := range slices.Sorted(maps.Keys(waits)) {
		if at := visit(n); at != "" {
			return at
		}
	}

	return ""
}

// PendingDesign is the waiting design, closed parts' refused specs left out, and what approving it does now.
func (t *Tasks) PendingDesign(ctx context.Context, key string) (*Design, DesignDiff, error) {
	d, _, err := t.prunedDesign(ctx, key)
	if err != nil {
		return nil, DesignDiff{}, err
	}

	if len(d.Tasks) > 0 {
		return d, DesignDiff{}, nil
	}

	diff, err := t.diff(ctx, key, d)

	return d, diff, err
}

// prunedDesign is PendingDesign's design and the names left out; it writes nothing, ErrNoDesign when none waits.
func (t *Tasks) prunedDesign(ctx context.Context, key string) (*Design, []string, error) {
	var raw string

	err := t.db.QueryRowContext(ctx, `SELECT design FROM task WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || err == nil && raw == "" {
		return nil, nil, fmt.Errorf("%w for %s", ErrNoDesign, key)
	}

	if err != nil {
		return nil, nil, fmt.Errorf("design of %s: %w", key, err)
	}

	var d Design
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, nil, fmt.Errorf("design of %s: %w", key, err)
	}

	parts, specs, err := t.partSpecs(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	return &d, dropClosed(&d, parts, specs), nil
}

// PruneDesign drops the pending specs that parts closed since the store now refuse, and returns the parts' names.
func (t *Tasks) PruneDesign(ctx context.Context, key string) ([]string, error) {
	d, dropped, err := t.prunedDesign(ctx, key)
	if err != nil || len(dropped) == 0 {
		return nil, err
	}

	diff, err := t.diff(ctx, key, d)
	if err != nil {
		return nil, err
	}

	why := "dropped closed parts: " + strings.Join(dropped, ", ")
	if diff.Empty() {
		return dropped, t.ClearDesign(ctx, key, why+"; it changes no part")
	}

	if err := t.storeDesign(ctx, key, d); err != nil {
		return nil, err
	}

	return dropped, t.Log(ctx, key, "design", why)
}

// dropClosed removes from the design each spec its closed part refuses and returns their names.
func dropClosed(d *Design, parts []tracker.Item, specs map[int64]tracker.PartSpec) []string {
	var dropped []string

	d.Parts = slices.DeleteFunc(d.Parts, func(s tracker.PartSpec) bool {
		k := slices.IndexFunc(parts, func(x tracker.Item) bool { return x.Name == s.Name })
		if k < 0 || parts[k].Open() {
			return false
		}

		old, has := specs[parts[k].ID]
		if closedPart(&s, &parts[k], &old, has) == nil {
			return false
		}

		dropped = append(dropped, s.Name)

		return true
	})

	return dropped
}

// ClearDesign drops the pending design, once approved, and moves the task to the stage its parts give.
func (t *Tasks) ClearDesign(ctx context.Context, key, why string) error {
	if _, err := t.db.ExecContext(ctx, `UPDATE task SET design = '' WHERE key = ?`, key); err != nil {
		return fmt.Errorf("design of %s: %w", key, err)
	}

	if err := t.Log(ctx, key, "design", why); err != nil {
		return err
	}

	return t.syncStage(ctx, key)
}

func (t *Tasks) syncStage(ctx context.Context, key string) error {
	all, err := t.stages(ctx)
	if err != nil {
		return err
	}

	parts, err := t.partStore().Parts(ctx, key)
	if err != nil {
		return err
	}

	cur := all[key]
	if want := StageOf(cur.design, parts); want != cur.stage {
		return t.setStage(ctx, key, want)
	}

	return nil
}

// AutostartHoldMark plus a key names the mark that holds a queued task, which has no task row, out of the autostart.
const AutostartHoldMark = "autostart-hold:"

// SetHold holds the task's parts not yet taken, or a queued task's autostart, with reason, or lifts the hold with "".
func (t *Tasks) SetHold(ctx context.Context, key, reason, by string) error {
	res, err := t.db.ExecContext(ctx, `UPDATE task SET hold = ? WHERE key = ?`, reason, key)
	if err != nil {
		return fmt.Errorf("hold %s: %w", key, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		if err := t.holdQueued(ctx, key, reason); err != nil {
			return err
		}
	}

	text := "lifted"
	if reason != "" {
		text = reason
	}

	return t.LogAs(ctx, key, "hold", by, text)
}

// holdQueued is SetHold for a key with no task row: ErrNoTask unless it is marked or an open non-epic issue.
func (t *Tasks) holdQueued(ctx context.Context, key, reason string) error {
	const queued = `FROM jira_issue WHERE key = ? AND open = 1 AND is_epic = 0`

	var (
		res sql.Result
		err error
	)

	if reason != "" {
		res, err = t.db.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) SELECT ?, ?, ? `+queued,
			AutostartHoldMark+key, reason, t.now().Unix(), key)
	} else {
		res, err = t.db.ExecContext(ctx, `DELETE FROM mark WHERE name = ?`, AutostartHoldMark+key)
	}

	if err != nil {
		return fmt.Errorf("hold %s: %w", key, err)
	}

	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}

	if reason == "" {
		var n int
		if err = t.db.QueryRowContext(ctx, `SELECT count(*) `+queued, key).Scan(&n); err != nil {
			return fmt.Errorf("hold %s: %w", key, err)
		}

		if n > 0 {
			return nil
		}
	}

	return fmt.Errorf("%w %s", ErrNoTask, key)
}

// SetRun sets the user's run of the task, which governs its planner and all its parts.
func (t *Tasks) SetRun(ctx context.Context, key string, run tracker.Run, by string) error {
	if !run.Valid() {
		return fmt.Errorf("run %s: %w: %q", key, tracker.ErrInvalid, run)
	}

	res, err := t.db.ExecContext(ctx, `UPDATE task SET run = ? WHERE key = ?`, string(run), key)
	if err != nil {
		return fmt.Errorf("run %s: %w", key, err)
	}

	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w %s", ErrNoTask, key)
	}

	text := map[tracker.Run]string{
		tracker.RunAuto:  "auto: the foreman's intake decides",
		tracker.RunStart: "started: new work allowed",
		tracker.RunStop:  "stopped: no new work",
	}[run]

	return t.LogAs(ctx, key, KindSession, by, text)
}

// Run is the user's run of the task, auto for none.
func (t *Tasks) Run(ctx context.Context, key string) (tracker.Run, error) {
	var run tracker.Run

	err := t.db.QueryRowContext(ctx, `SELECT run FROM task WHERE key = ?`, key).Scan(&run)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return tracker.RunAuto, fmt.Errorf("run %s: %w", key, err)
	}

	return run, nil
}

// Stopped says the user stopped the task.
func (t *Tasks) Stopped(ctx context.Context, key string) (bool, error) {
	run, err := t.Run(ctx, key)

	return run == tracker.RunStop, err
}

// Hold is why the task is held, "" when it is not.
func (t *Tasks) Hold(ctx context.Context, key string) (string, error) {
	var hold string

	err := t.db.QueryRowContext(ctx, `SELECT hold FROM task WHERE key = ?`, key).Scan(&hold)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("hold %s: %w", key, err)
	}

	return hold, nil
}
