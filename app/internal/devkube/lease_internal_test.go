package devkube

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

var leaseBase = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

func leasesAt(t *testing.T) (*Leases, *time.Time) {
	t.Helper()

	dir := t.TempDir()

	db, err := storetest.Open(t, &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	now := leaseBase
	m := NewLeases(db, nil)
	m.now = func() time.Time { return now }

	return m, &now
}

func claim(task, ns string) *Claim {
	return &Claim{Context: "kind-dev", Namespace: ns, Task: task, Worktree: "/w/" + task, Session: task}
}

func live(Lease) string { return "" }

var allParts = map[string]string{"A-1": "parts", "B-2": "parts", "C-3": "parts", "D-4": "parts"}

func mustTake(t *testing.T, m *Leases, c *Claim, stale func(Lease) string) Taken {
	t.Helper()

	got, err := m.Take(t.Context(), c, stale)
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func mustStatus(t *testing.T, m *Leases) []Lease {
	t.Helper()

	list, err := m.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func TestTakeQueuesSecondTask(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)

	if got := mustTake(t, m, claim("A-1", "core"), live); !got.Got {
		t.Fatalf("free namespace not taken: %+v", got)
	}

	*now = now.Add(2 * time.Hour)

	got := mustTake(t, m, claim("B-2", "core"), live)
	if got.Got || got.Holder.Task != "A-1" || got.Position != 1 || got.Age != 2*time.Hour {
		t.Fatalf("second task = %+v, want queued behind A-1 at 1 after 2h", got)
	}

	if third := mustTake(t, m, claim("C-3", "core"), live); third.Position != 2 {
		t.Fatalf("third position = %d, want 2", third.Position)
	}

	if again := mustTake(t, m, claim("B-2", "core"), live); again.Position != 1 {
		t.Fatalf("re-queued position = %d, want 1", again.Position)
	}
}

func TestReleaseReturnsHead(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)
	mustTake(t, m, claim("C-3", "core"), live)

	head, err := m.Release(t.Context(), "kind-dev", "core", "A-1", 0, allParts)
	if err != nil || head == nil || head.Task != "B-2" {
		t.Fatalf("Release = %+v, %v; want B-2", head, err)
	}

	if h, _ := m.Holder(t.Context(), "kind-dev", "core"); h != nil {
		t.Fatalf("namespace still held by %s", h.Task)
	}

	if err = m.Mark(t.Context(), "kind-dev", "core", "B-2", 0); err != nil {
		t.Fatal(err)
	}

	if got := mustTake(t, m, claim("B-2", "core"), live); !got.Got {
		t.Fatalf("told head did not get the namespace: %+v", got)
	}

	if left := Next(mustStatus(t, m)[0].Waiting, leaseBase); left == nil || left.Task != "C-3" {
		t.Fatalf("queue head after B-2 took it = %+v, want C-3", left)
	}
}

func TestNextWaitsOutToldGrace(t *testing.T) {
	t.Parallel()

	told := leaseBase.Unix()
	waiting := []Waiter{{Task: "B-2", ToldAt: told}, {Task: "C-3"}}

	if w := Next(waiting, leaseBase.Add(ToldGrace-time.Minute)); w != nil {
		t.Fatalf("Next within grace = %+v, want nil", w)
	}

	if w := Next(waiting, leaseBase.Add(ToldGrace+time.Minute)); w == nil || w.Task != "C-3" {
		t.Fatalf("Next past grace = %+v, want C-3", w)
	}
}

func TestStatusListsFreeQueue(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)

	if _, err := m.Release(t.Context(), "kind-dev", "core", "A-1", 0, allParts); err != nil {
		t.Fatal(err)
	}

	if l := mustStatus(t, m); len(l) != 1 || l[0].Task != "" || l[0].Namespace != "core" || len(l[0].Waiting) != 1 {
		t.Fatalf("status = %+v, want free core with B-2 waiting", l)
	}
}

func TestReleaseSkipsToldAndGoneWaiters(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)
	mustTake(t, m, claim("C-3", "core"), live)
	mustTake(t, m, claim("D-4", "core"), live)

	// B-2 was told once and never came back within the grace; C-3's task is done.
	if err := m.Mark(t.Context(), "kind-dev", "core", "B-2", 0); err != nil {
		t.Fatal(err)
	}

	*now = now.Add(ToldGrace + time.Minute)

	stages := map[string]string{"A-1": "parts", "B-2": "parts", "C-3": "done", "D-4": "parts"}

	head, err := m.Release(t.Context(), "kind-dev", "core", "A-1", 0, stages)
	if err != nil || head == nil || head.Task != "D-4" {
		t.Fatalf("Release = %+v, %v; want D-4", head, err)
	}

	if got := mustTake(t, m, claim("D-4", "core"), live); !got.Got {
		t.Fatalf("D-4 not granted: %+v", got)
	}

	if l := mustStatus(t, m); len(l) != 1 || len(l[0].Waiting) != 1 || l[0].Waiting[0].Task != "B-2" {
		t.Fatalf("queue after prune = %+v, want only B-2", l)
	}
}

func TestPruneOldToldWaiter(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)

	if err := m.Mark(t.Context(), "kind-dev", "core", "B-2", 0); err != nil {
		t.Fatal(err)
	}

	*now = now.Add(LeaseMaxAge + time.Minute)

	if err := m.Prune(t.Context(), allParts); err != nil {
		t.Fatal(err)
	}

	if l := mustStatus(t, m); len(l[0].Waiting) != 0 {
		t.Fatalf("queue = %+v, want empty", l[0].Waiting)
	}
}

func TestTakeStaleLease(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)

	got := mustTake(t, m, claim("B-2", "core"), func(l Lease) string { return l.Task + " is purged" })
	if !got.Got || got.Stale != "A-1 is purged" || got.Holder.Task != "A-1" {
		t.Fatalf("stale take = %+v", got)
	}

	if h, _ := m.Holder(t.Context(), "kind-dev", "core"); h == nil || h.Task != "B-2" || len(mustStatus(t, m)[0].Waiting) != 0 {
		t.Fatalf("holder after takeover = %+v", h)
	}
}

func TestTakeOldLease(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)

	*now = now.Add(LeaseMaxAge - time.Minute)

	if got := mustTake(t, m, claim("B-2", "core"), live); got.Got {
		t.Fatalf("a lease under a day old was taken: %+v", got)
	}

	*now = now.Add(2 * time.Minute)

	got := mustTake(t, m, claim("B-2", "core"), live)
	if !got.Got || got.Stale == "" {
		t.Fatalf("a lease over a day old = %+v, want taken with a reason", got)
	}
}

func TestSameTaskKeepsLease(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)

	*now = now.Add(time.Hour)

	got := mustTake(t, m, claim("A-1", "core"), func(Lease) string { return "never asked" })
	if !got.Got || got.Stale != "" {
		t.Fatalf("re-up = %+v", got)
	}

	if l := mustStatus(t, m); len(l) != 1 || l[0].StartedAt != leaseBase.Unix() {
		t.Fatalf("leases = %+v, want one started at the first take", l)
	}
}

func TestLeaseValues(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	c := claim("A-1", "core")
	mustTake(t, m, c, live)

	wantValues(t, m, c, false, false, nil, "new lease")
	setValues(t, m, c, true, false, []string{"a=b", "c=d"})
	wantValues(t, m, c, true, false, []string{"a=b", "c=d"}, "SetValues tools")
	mustTake(t, m, c, live)
	wantValues(t, m, c, true, false, []string{"a=b", "c=d"}, "Take by the holder")
	setValues(t, m, c, false, true, nil)
	wantValues(t, m, c, false, true, nil, "SetValues full")
	setValues(t, m, c, false, false, nil)
	wantValues(t, m, c, false, false, nil, "SetValues none")
	setValues(t, m, c, false, true, []string{"a=b"})

	*now = now.Add(LeaseMaxAge + time.Hour)

	c = claim("B-2", "core")
	if got := mustTake(t, m, c, live); !got.Got || got.Stale == "" {
		t.Fatalf("take over = %+v", got)
	}

	wantValues(t, m, c, false, false, nil, "replacing lease")
}

func setValues(t *testing.T, m *Leases, c *Claim, tools, full bool, sets []string) {
	t.Helper()

	if err := m.SetValues(t.Context(), c.Context, c.Namespace, c.Task, c.Part, tools, full, sets); err != nil {
		t.Fatal(err)
	}
}

func wantValues(t *testing.T, m *Leases, c *Claim, tools, full bool, sets []string, what string) {
	t.Helper()

	h, err := m.Holder(t.Context(), c.Context, c.Namespace)
	if err != nil || h == nil {
		t.Fatalf("%s: holder = %v, %v", what, h, err)
	}

	l := mustStatus(t, m)
	if h.Tools != tools || h.Full != full || !slices.Equal(h.Sets, sets) ||
		len(l) != 1 || l[0].Tools != tools || l[0].Full != full || !slices.Equal(l[0].Sets, sets) {
		t.Fatalf("%s: holder %v/%v/%v, status %+v, want tools %v full %v sets %v", what, h.Tools, h.Full, h.Sets, l, tools, full, sets)
	}
}

func TestOtherNamespaceFree(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)

	if got := mustTake(t, m, claim("B-2", "pictures"), live); !got.Got {
		t.Fatalf("other namespace blocked: %+v", got)
	}

	other := claim("B-2", "core")
	other.Context = "kind-other"

	if got := mustTake(t, m, other, live); !got.Got {
		t.Fatalf("other context blocked: %+v", got)
	}
}

func TestReleaseByNonHolder(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)
	mustTake(t, m, claim("B-2", "core"), live)

	head, err := m.Release(t.Context(), "kind-dev", "core", "B-2", 0, allParts)
	if err != nil || head != nil {
		t.Fatalf("Release by a waiter = %+v, %v", head, err)
	}

	if h, _ := m.Holder(t.Context(), "kind-dev", "core"); h == nil || h.Task != "A-1" {
		t.Fatalf("holder = %+v, want A-1", h)
	}
}

func TestStale(t *testing.T) {
	t.Parallel()

	stale := Stale(map[string]string{"A-1": "parts", "B-2": "done"}, func(task string) bool { return task != "A-1" }, nil)

	for task, want := range map[string]string{"A-1": "planner of A-1 ended", "B-2": "B-2 is done", "C-3": "C-3 is purged"} {
		if got := stale(Lease{Task: task}); got != want {
			t.Errorf("Stale(%s) = %q, want %q", task, got, want)
		}
	}

	if got := Stale(map[string]string{"A-1": "parts"}, func(string) bool { return true }, nil)(Lease{Task: "A-1"}); got != "" {
		t.Errorf("live lease = %q", got)
	}
}

func TestStaleChat(t *testing.T) {
	t.Parallel()

	chat := Lease{Task: "A-1", Session: "chat-A-1"}
	only := func(rows ...string) func(string) bool {
		return func(row string) bool { return slices.Contains(rows, row) }
	}

	if got := Stale(allParts, only("chat-A-1"), nil)(chat); got != "" {
		t.Errorf("live chat lease = %q", got)
	}

	if got := Stale(allParts, only("A-1"), nil)(chat); got != "research chat of A-1 ended" {
		t.Errorf("ended chat lease = %q", got)
	}
}

func TestLeaseNameChat(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		l    Lease
		name string
		row  string
	}{
		{Lease{Task: "A-1", Session: "chat-A-1"}, "A-1 (research chat)", "chat-A-1"},
		{Lease{Task: "A-1", Session: "A-1"}, "A-1", "A-1"},
		{Lease{Task: "A-1", Part: 7, Session: "part:7"}, "A-1 (part #7)", "A-1"},
	} {
		if c.l.Name() != c.name || c.l.Row() != c.row {
			t.Errorf("lease %+v = %q, row %q; want %q, %q", c.l, c.l.Name(), c.l.Row(), c.name, c.row)
		}
	}
}

func TestWaiterNameChat(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		w    Waiter
		name string
		tell string
	}{
		{Waiter{Task: "A-1", Session: "chat-A-1"}, "A-1 (research chat)", "chat-A-1"},
		{Waiter{Task: "A-1", Session: "A-1"}, "A-1", "A-1"},
		{Waiter{Task: "A-1", Part: 7, Session: "part:7"}, "A-1 (part #7)", "A-1"},
	} {
		if c.w.Name() != c.name || c.w.Recipient() != c.tell {
			t.Errorf("waiter %+v = %q, tell %q; want %q, %q", c.w, c.w.Name(), c.w.Recipient(), c.name, c.tell)
		}
	}
}

func partClaim(task string, part int64) *Claim {
	c := claim(task, "core")
	c.Part = part

	return c
}

// partStale judges leases with the planner ended and only part 7's step open.
func partStale() func(Lease) string {
	return Stale(allParts, func(string) bool { return false }, func(id, _ int64) bool { return id == 7 })
}

// A part's lease is its own: the planner ended does not stale it, a second part and the task's planner queue behind it.
func TestLeasePart(t *testing.T) {
	t.Parallel()

	m, now := leasesAt(t)
	stale := partStale()

	if got := mustTake(t, m, partClaim("A-1", 7), stale); !got.Got || got.Kept {
		t.Fatalf("part 7 = %+v, want taken fresh", got)
	}

	if got := mustTake(t, m, partClaim("A-1", 7), stale); !got.Got || !got.Kept {
		t.Fatalf("part 7 again = %+v, want kept", got)
	}

	*now = now.Add(time.Hour)

	if got := mustTake(t, m, partClaim("A-1", 8), stale); got.Got || got.Position != 1 || got.Holder.Part != 7 {
		t.Fatalf("second part = %+v, want queued behind part 7", got)
	}

	if got := mustTake(t, m, claim("A-1", "core"), stale); got.Got || got.Position != 2 {
		t.Fatalf("planner behind its part = %+v, want queued at 2", got)
	}
}

// A part's lease is live while its step is open whatever its planner does; a dead part's is stale.
func TestPartStale(t *testing.T) {
	t.Parallel()

	stale := partStale()

	if got := stale(Lease{Task: "A-1", Part: 7}); got != "" {
		t.Fatalf("part lease with the planner ended = %q, want live", got)
	}

	if got := stale(Lease{Task: "A-1", Part: 9}); got == "" {
		t.Fatal("a dead part's lease is live")
	}

	if got := stale(Lease{Task: "A-1"}); got != "planner of A-1 ended" {
		t.Fatalf("planner lease with the planner ended = %q", got)
	}
}

// A part's release tells the planner waiter, not the part; the first due waiter takes the free namespace.
func TestLeasePartRelease(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	stale := partStale()

	mustTake(t, m, partClaim("A-1", 7), stale)
	mustTake(t, m, partClaim("A-1", 8), stale)
	mustTake(t, m, claim("A-1", "core"), stale)

	head, err := m.Release(t.Context(), "kind-dev", "core", "A-1", 7, allParts)
	if err != nil || head == nil || head.Part != 0 || head.Task != "A-1" {
		t.Fatalf("Release = %+v, %v; want the planner waiter, not part 8", head, err)
	}

	if err = m.Mark(t.Context(), "kind-dev", "core", "A-1", 0); err != nil {
		t.Fatal(err)
	}

	if got := mustTake(t, m, claim("A-1", "core"), stale); got.Got {
		t.Fatalf("planner behind the first due waiter, part 8 = %+v, want queued", got)
	}

	if got := mustTake(t, m, partClaim("A-1", 8), stale); !got.Got {
		t.Fatalf("part 8, first due = %+v, want taken", got)
	}
}

// The task's planner lease is not the part's, and a part waiter is never told.
func TestLeasePlannerAndPart(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)

	if got := mustTake(t, m, partClaim("A-1", 7), live); got.Got || got.Holder.Part != 0 {
		t.Fatalf("part against its planner's lease = %+v, want queued", got)
	}

	if head, err := m.Release(t.Context(), "kind-dev", "core", "B-2", 0, allParts); err != nil || head != nil {
		t.Fatalf("Release by a non-holder = %+v, %v", head, err)
	}

	head, err := m.Release(t.Context(), "kind-dev", "core", "A-1", 0, allParts)
	if err != nil || head != nil {
		t.Fatalf("Release with only a part waiting = %+v, %v; want nobody to tell", head, err)
	}

	if err = m.Leave(t.Context(), "kind-dev", "core", "A-1", 7); err != nil {
		t.Fatal(err)
	}

	if l := mustStatus(t, m); len(l) != 0 {
		t.Fatalf("status after leaving = %+v, want empty", l)
	}
}

func TestProbeChangesNothing(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("A-1", "core"), live)

	ok, err := m.Probe(t.Context(), partClaim("B-2", 3), live)
	if err != nil || ok {
		t.Fatalf("Probe against a live holder = %v, %v; want false", ok, err)
	}

	if l := mustStatus(t, m); len(l[0].Waiting) != 0 {
		t.Fatalf("Probe queued the claim: %+v", l[0].Waiting)
	}

	if ok, err = m.Probe(t.Context(), partClaim("B-2", 3), func(Lease) string { return "gone" }); err != nil || !ok {
		t.Fatalf("Probe against a stale holder = %v, %v; want true", ok, err)
	}

	if h, _ := m.Holder(t.Context(), "kind-dev", "core"); h == nil || h.Task != "A-1" {
		t.Fatalf("Probe took the lease: %+v", h)
	}
}

func TestPartLive(t *testing.T) {
	t.Parallel()

	live := PartLive(map[int64]bool{7: true}, leaseBase, ClaimGrace)

	if !live(7, leaseBase.Add(-time.Hour).Unix()) || !live(8, leaseBase.Add(-time.Minute).Unix()) || live(8, leaseBase.Add(-time.Hour).Unix()) {
		t.Fatal("PartLive: want an open step and a fresh claim live, an old claim of a closed step not")
	}
}

func TestLeaseTimesFromConfig(t *testing.T) {
	t.Parallel()

	m0, _ := leasesAt(t)
	now := leaseBase
	m := NewLeases(m0.db, &Config{LeaseMaxAge: time.Hour, ClaimGrace: 10 * time.Minute})
	m.now = func() time.Time { return now }

	mustTake(t, m, claim("A-1", "core"), live)

	now = now.Add(2 * time.Hour)

	if got := mustTake(t, m, claim("B-2", "core"), live); !got.Got || got.Stale != LeaseOld {
		t.Fatalf("a lease past lease_max_age was kept: %+v", got)
	}

	cfg := &Config{ClaimGrace: 10 * time.Minute}
	if g := cfg.Grace(); g != 10*time.Minute || (*Config)(nil).Grace() != ClaimGrace || (*Config)(nil).MaxAge() != LeaseMaxAge {
		t.Errorf("Grace = %s, nil defaults wrong", g)
	}

	in := leaseBase.Add(-5 * time.Minute).Unix()
	if !PartLive(nil, leaseBase, cfg.Grace())(8, in) || PartLive(nil, leaseBase, time.Minute)(8, in) {
		t.Error("PartLive ignores its grace")
	}
}
