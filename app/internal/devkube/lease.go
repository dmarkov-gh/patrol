package devkube

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
)

const (
	// LeaseMaxAge is the default of lease_max_age: how long a lease holds before the next claim may take it.
	LeaseMaxAge = 24 * time.Hour
	// LeaseOld is the stale reason of a lease older than LeaseMaxAge.
	LeaseOld = "older than a day"
	// ToldGrace is how long a waiter told the namespace is free has to take it before the next one is told.
	ToldGrace = time.Hour
	// ClaimGrace is the default of claim_grace: how long a part's fresh lease is live before its test step is open.
	ClaimGrace = 2 * time.Minute
)

type (
	// Leases is who uses each devkube namespace, and who waits for it.
	Leases struct {
		db     *sql.DB
		now    func() time.Time
		maxAge time.Duration
	}

	// Claim is a task asking for a namespace of a kube context; Part is the part whose test step asks, 0 for the
	// task's planner. Host: the worktree make runs in ("" for Worktree), HostAdded: patrol made it.
	// UI: the UI repo whose released worktree patrol makes for the step, "" for none.
	Claim struct {
		Context, Namespace, Task, Worktree, Session, Host, UI string
		Part                                                  int64
		HostAdded                                             bool
	}

	// Lease is a held namespace with its queue, oldest first; Task is empty for a free namespace with a queue.
	Lease struct {
		Context, Namespace, Task, Worktree, Session, Host, UI string
		StartedAt, Part                                       int64
		HostAdded                                             bool
		Tools                                                 bool     // `devkube up` passed --tools
		Full                                                  bool     // `devkube up` passed --full
		Sets                                                  []string // K=V operands of `devkube up`'s --set
		Waiting                                               []Waiter
	}

	// Waiter is a queued task or part; ToldAt is when it was told the namespace is free, 0 before.
	Waiter struct {
		Task, Session          string
		Part, QueuedAt, ToldAt int64
	}

	// Taken is the answer to a claim: Got when the caller holds the namespace now, Kept when it held it already.
	// Stale is why the previous holder's lease was replaced; else Holder, Age and Position say who the caller waits for.
	Taken struct {
		Got      bool
		Kept     bool
		Holder   Lease
		Stale    string
		Age      time.Duration
		Position int
	}
)

// NewLeases reads and writes the lease tables of db; cfg may be nil.
func NewLeases(db *sql.DB, cfg *Config) *Leases {
	return &Leases{db: db, now: time.Now, maxAge: cfg.MaxAge()}
}

const leaseColumns = `context, namespace, task, worktree, session, started_at, part, tools, full, host, host_added, ui, sets`

func scanLease(s store.Scanner) (Lease, error) {
	var (
		l    Lease
		sets string
	)

	err := s.Scan(&l.Context, &l.Namespace, &l.Task, &l.Worktree, &l.Session, &l.StartedAt, &l.Part, &l.Tools, &l.Full,
		&l.Host, &l.HostAdded, &l.UI, &sets)
	if sets != "" {
		l.Sets = strings.Split(sets, "\n")
	}

	return l, err
}

func scanWaiter(s store.Scanner) (Waiter, error) {
	var w Waiter

	err := s.Scan(&w.Task, &w.Part, &w.Session, &w.QueuedAt, &w.ToldAt)

	return w, err
}

func queue(ctx context.Context, q store.Querier, ctxName, ns string) ([]Waiter, error) {
	return store.All(ctx, q, scanWaiter,
		`SELECT task, part, session, queued_at, told_at FROM devkube_wait WHERE context = ? AND namespace = ? ORDER BY queued_at, rowid`,
		ctxName, ns)
}

// holder is the lease of a namespace, nil when it is free.
func holder(ctx context.Context, q store.Querier, ctxName, ns string) (*Lease, error) {
	l, err := store.One(ctx, q, scanLease,
		`SELECT `+leaseColumns+` FROM devkube_lease WHERE context = ? AND namespace = ?`, ctxName, ns)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil //nolint:nilnil // free is not an error
	}

	if err != nil {
		return nil, fmt.Errorf("read lease %s/%s: %w", ctxName, ns, err)
	}

	return &l, nil
}

// Holds says the lease is the claim's own: the same task, and the same part or both the task's planner.
func (l *Lease) Holds(c *Claim) bool { return l.Task == c.Task && l.Part == c.Part }

// Chat says the lease is the task's research chat's.
func (l *Lease) Chat() bool { return isChat(l.Task, l.Part, l.Session) }

// Row is the session row that keeps the lease alive: the research chat's for a chat, else the task's planner.
func (l *Lease) Row() string {
	if l.Chat() {
		return l.Session
	}

	return l.Task
}

// Name is who holds the lease, "KEY", "KEY (research chat)" or "KEY (part #N)".
func (l *Lease) Name() string { return who(l.Task, l.Part, l.Chat()) }

// Name is who waits, "KEY", "KEY (research chat)" or "KEY (part #N)".
func (w *Waiter) Name() string { return who(w.Task, w.Part, isChat(w.Task, w.Part, w.Session)) }

// Recipient is the session to tell the namespace is free: the research chat for a chat waiter, else the task.
func (w *Waiter) Recipient() string {
	if isChat(w.Task, w.Part, w.Session) {
		return w.Session
	}

	return w.Task
}

func isChat(task string, part int64, sess string) bool {
	return part == 0 && task != "" && sess == session.TaskChatName(task)
}

func who(task string, part int64, chat bool) string {
	switch {
	case chat:
		return task + " (research chat)"
	case part == 0:
		return task
	}

	return task + " (part #" + strconv.FormatInt(part, 10) + ")"
}

// due says the waiter may take a free namespace now: it was not told yet, or told within ToldGrace.
func (w *Waiter) due(now time.Time) bool {
	return w.ToldAt == 0 || now.Sub(time.Unix(w.ToldAt, 0)) < ToldGrace
}

// Take gives a free namespace, or one whose holder is stale or over LeaseMaxAge, to the first due waiter (any claim
// when none is due), and keeps the claim's own lease. Any other claim queues, keeping its first place.
func (m *Leases) Take(ctx context.Context, c *Claim, stale func(Lease) string) (Taken, error) {
	var out Taken

	err := store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		now := m.now()

		h, reason, wait, err := verdict(ctx, tx, c, stale, now, m.maxAge)
		if err != nil {
			return err
		}

		if wait {
			out, err = enqueue(ctx, tx, c, h, now)

			return err
		}

		if reason != "" {
			out.Stale, out.Holder = reason, *h
		}

		out.Kept = h != nil && h.Holds(c)

		return grant(ctx, tx, c, h, now, &out)
	})

	return out, err
}

// Probe says whether Take would give the claim the namespace now; it changes nothing.
func (m *Leases) Probe(ctx context.Context, c *Claim, stale func(Lease) string) (bool, error) {
	_, _, wait, err := verdict(ctx, m.db, c, stale, m.now(), m.maxAge)

	return !wait, err
}

// verdict is what Take does for c: h is the holder, reason why a foreign holder's lease is replaced, wait that c queues.
func verdict(ctx context.Context, q store.Querier, c *Claim, stale func(Lease) string, now time.Time, maxAge time.Duration,
) (h *Lease, reason string, wait bool, err error) {
	h, err = holder(ctx, q, c.Context, c.Namespace)
	if err != nil {
		return nil, "", false, err
	}

	if h != nil && h.Holds(c) {
		return h, "", false, nil
	}

	if reason = deadReason(h, stale, now, maxAge); h != nil && reason == "" {
		return h, "", true, nil
	}

	waiting, err := queue(ctx, q, c.Context, c.Namespace)
	if err != nil {
		return nil, "", false, fmt.Errorf("read queue: %w", err)
	}

	first := firstDue(waiting, now)

	return h, reason, first != nil && (first.Task != c.Task || first.Part != c.Part), nil
}

// deadReason is why the holder h's lease is dead: stale says so, or it is over LeaseMaxAge; "" for a live lease or none.
func deadReason(h *Lease, stale func(Lease) string, now time.Time, maxAge time.Duration) string {
	if h == nil {
		return ""
	}

	if stale != nil {
		if reason := stale(*h); reason != "" {
			return reason
		}
	}

	if now.Sub(time.Unix(h.StartedAt, 0)) > maxAge {
		return LeaseOld
	}

	return ""
}

func firstDue(waiting []Waiter, now time.Time) *Waiter {
	for i := range waiting {
		if waiting[i].due(now) {
			return &waiting[i]
		}
	}

	return nil
}

func grant(ctx context.Context, tx *sql.Tx, c *Claim, h *Lease, now time.Time, out *Taken) error {
	out.Got = true

	if h != nil && h.Holds(c) {
		_, err := store.Exec(ctx, tx, `UPDATE devkube_lease SET worktree = ?, session = ? WHERE context = ? AND namespace = ?`,
			c.Worktree, c.Session, c.Context, c.Namespace)
		if err != nil {
			return fmt.Errorf("keep lease: %w", err)
		}
	} else {
		_, err := store.Exec(ctx, tx,
			`INSERT OR REPLACE INTO devkube_lease (`+leaseColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?, '')`,
			c.Context, c.Namespace, c.Task, c.Worktree, c.Session, now.Unix(), c.Part, c.Host, c.HostAdded, c.UI)
		if err != nil {
			return fmt.Errorf("take lease: %w", err)
		}
	}

	_, err := store.Exec(ctx, tx, `DELETE FROM devkube_wait WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
		c.Context, c.Namespace, c.Task, c.Part)
	if err != nil {
		return fmt.Errorf("leave queue: %w", err)
	}

	return nil
}

// enqueue queues the claim behind holder h, nil for a free namespace whose first place is another's.
func enqueue(ctx context.Context, tx *sql.Tx, c *Claim, h *Lease, now time.Time) (Taken, error) {
	// A task told the namespace was free and beaten to it waits again, and is told again.
	_, err := store.Exec(ctx, tx,
		`INSERT INTO devkube_wait (context, namespace, task, part, session, queued_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (context, namespace, task, part) DO UPDATE SET session = excluded.session, told_at = 0`,
		c.Context, c.Namespace, c.Task, c.Part, c.Session, now.Unix())
	if err != nil {
		return Taken{}, fmt.Errorf("queue: %w", err)
	}

	waiting, err := queue(ctx, tx, c.Context, c.Namespace)
	if err != nil {
		return Taken{}, fmt.Errorf("read queue: %w", err)
	}

	pos := 0

	for i := range waiting {
		if waiting[i].Task == c.Task && waiting[i].Part == c.Part {
			pos = i + 1
		}
	}

	out := Taken{Position: pos}
	if h != nil {
		out.Holder, out.Age = *h, now.Sub(time.Unix(h.StartedAt, 0))
	}

	return out, nil
}

// Holder is the lease of a namespace, nil when it is free.
func (m *Leases) Holder(ctx context.Context, ctxName, ns string) (*Lease, error) {
	return holder(ctx, m.db, ctxName, ns)
}

// SetValues records the --tools, --full and --set operands the namespace the task's part (0: its planner) holds was brought up with.
func (m *Leases) SetValues(ctx context.Context, ctxName, ns, task string, part int64, tools, full bool, sets []string) error {
	_, err := store.Exec(ctx, m.db,
		`UPDATE devkube_lease SET tools = ?, full = ?, sets = ? WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
		tools, full, strings.Join(sets, "\n"), ctxName, ns, task, part)
	if err != nil {
		return fmt.Errorf("set lease values: %w", err)
	}

	return nil
}

// Release frees the namespace when the task's part (0: its planner) holds it; it returns the waiter to tell (see Next),
// nil otherwise.
func (m *Leases) Release(ctx context.Context, ctxName, ns, task string, part int64, stages map[string]string) (*Waiter, error) {
	var head *Waiter

	err := store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error {
		res, err := store.Exec(ctx, tx, `DELETE FROM devkube_lease WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
			ctxName, ns, task, part)
		if err != nil {
			return fmt.Errorf("release lease: %w", err)
		}

		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}

		if perr := prune(ctx, tx, stages, m.now(), m.maxAge); perr != nil {
			return perr
		}

		waiting, err := queue(ctx, tx, ctxName, ns)
		if err != nil {
			return fmt.Errorf("read queue: %w", err)
		}

		head = Next(waiting, m.now())

		return nil
	})

	return head, err
}

// Leave drops the queue row of the task's part (0: its planner).
func (m *Leases) Leave(ctx context.Context, ctxName, ns, task string, part int64) error {
	_, err := store.Exec(ctx, m.db, `DELETE FROM devkube_wait WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
		ctxName, ns, task, part)
	if err != nil {
		return fmt.Errorf("leave queue: %w", err)
	}

	return nil
}

// Prune drops wait rows of purged or done tasks (stages as tasks.StageMap) and of waiters told over a day ago.
func (m *Leases) Prune(ctx context.Context, stages map[string]string) error {
	return store.Tx(ctx, m.db, func(ctx context.Context, tx *sql.Tx) error { return prune(ctx, tx, stages, m.now(), m.maxAge) })
}

func prune(ctx context.Context, q store.Querier, stages map[string]string, now time.Time, maxAge time.Duration) error {
	type row struct {
		ctxName, ns, task string
		part, toldAt      int64
	}

	rows, err := store.All(ctx, q, func(s store.Scanner) (row, error) {
		var r row

		return r, s.Scan(&r.ctxName, &r.ns, &r.task, &r.part, &r.toldAt)
	}, `SELECT context, namespace, task, part, told_at FROM devkube_wait`)
	if err != nil {
		return fmt.Errorf("read waiters: %w", err)
	}

	for _, r := range rows {
		stage, known := stages[r.task]
		gone := !known || stage == tasks.StageDone || (r.toldAt != 0 && now.Sub(time.Unix(r.toldAt, 0)) > maxAge)

		if !gone {
			continue
		}

		_, err = store.Exec(ctx, q, `DELETE FROM devkube_wait WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
			r.ctxName, r.ns, r.task, r.part)
		if err != nil {
			return fmt.Errorf("prune waiter: %w", err)
		}
	}

	return nil
}

// Next is the first planner waiter not told yet, nil while one told within ToldGrace may still come; a told waiter past
// it is skipped. A part polls and is never told.
func Next(waiting []Waiter, now time.Time) *Waiter {
	for i := range waiting {
		if t := waiting[i].ToldAt; waiting[i].Part == 0 && t != 0 && now.Sub(time.Unix(t, 0)) < ToldGrace {
			return nil
		}
	}

	for i := range waiting {
		if waiting[i].Part == 0 && waiting[i].ToldAt == 0 {
			return &waiting[i]
		}
	}

	return nil
}

// Mark records that the task's waiter (part 0: its planner) was told ns is free.
func (m *Leases) Mark(ctx context.Context, ctxName, ns, task string, part int64) error {
	_, err := store.Exec(ctx, m.db,
		`UPDATE devkube_wait SET told_at = ? WHERE context = ? AND namespace = ? AND task = ? AND part = ?`,
		m.now().Unix(), ctxName, ns, task, part)
	if err != nil {
		return fmt.Errorf("mark told: %w", err)
	}

	return nil
}

// Status is every lease with its queue, oldest lease first, then each free namespace that has a queue.
func (m *Leases) Status(ctx context.Context) ([]Lease, error) {
	list, err := store.All(ctx, m.db, scanLease, `SELECT `+leaseColumns+` FROM devkube_lease ORDER BY started_at, context, namespace`)
	if err != nil {
		return nil, fmt.Errorf("read leases: %w", err)
	}

	free, err := store.All(ctx, m.db, func(s store.Scanner) (Lease, error) {
		var l Lease

		return l, s.Scan(&l.Context, &l.Namespace)
	}, `SELECT DISTINCT w.context, w.namespace FROM devkube_wait w
		WHERE NOT EXISTS (SELECT 1 FROM devkube_lease l WHERE l.context = w.context AND l.namespace = w.namespace)
		ORDER BY w.context, w.namespace`)
	if err != nil {
		return nil, fmt.Errorf("read free queues: %w", err)
	}

	list = append(list, free...)

	for i := range list {
		list[i].Waiting, err = queue(ctx, m.db, list[i].Context, list[i].Namespace)
		if err != nil {
			return nil, fmt.Errorf("read queue: %w", err)
		}
	}

	return list, nil
}

// PartLive judges a part's lease: live holds the parts whose newest step is an open test step, and a lease under
// grace old waits for that step to open.
func PartLive(live map[int64]bool, now time.Time, grace time.Duration) func(id, startedAt int64) bool {
	return func(id, startedAt int64) bool {
		return live[id] || now.Sub(time.Unix(startedAt, 0)) < grace
	}
}

// Stale judges a lease: its task is purged or done, its planner or research chat session (alive reads a Row) ended, or,
// for a part's, partLive says its test step is gone. The reason is "" for a live lease.
func Stale(stages map[string]string, alive func(row string) bool, partLive func(id, startedAt int64) bool) func(Lease) string {
	return func(l Lease) string {
		stage, known := stages[l.Task]

		switch {
		case !known:
			return l.Task + " is purged"
		case stage == tasks.StageDone:
			return l.Task + " is done"
		case l.Part != 0 && partLive != nil && !partLive(l.Part, l.StartedAt):
			return "the test step of part #" + strconv.FormatInt(l.Part, 10) + " ended"
		case l.Chat() && !alive(l.Row()):
			return "research chat of " + l.Task + " ended"
		case l.Part == 0 && !alive(l.Row()):
			return "planner of " + l.Task + " ended"
		}

		return ""
	}
}
