package instruction

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func newInstructions(t *testing.T) *Instructions {
	t.Helper()

	dir := t.TempDir()
	for _, r := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(dir, "repos", r, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	w := New(p, db, session.New(p, db))
	w.alive = func(*session.Session) bool { return true }

	return w
}

// add files a user's instruction; flag is its ask-off flag.
func add(t *testing.T, w *Instructions, text, target string, flag bool) int64 {
	t.Helper()

	id, err := w.Add(t.Context(), text, "", target, "user", flag)
	noErr(t, err)

	return id
}

func TestDeliveryGaps(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a", "A-2": "b", "A-3": "a"})

	id := add(t, w, "x", "repo:a repo:b", false)
	drain(t, w)

	noErr(t, w.Take(ctx, id, "A-1", "a", ""))
	noErr(t, w.Take(ctx, id, "A-2", "b", ""))
	noErr(t, w.Merged(ctx, "A-1", "a", "u1"))
	wantNone(t, drain(t, w), "merge of one repo")

	noErr(t, w.Edit(ctx, id, "y", "", "repo:a repo:b", false))

	if g := drain(t, w); len(g) != 1 || g["A-2"] != "instruction #1 changed: [on] y (by user);" {
		t.Fatalf("done repo hears: %v", g)
	}

	noErr(t, w.Merged(ctx, "A-2", "b", "u2"))

	if g := drain(t, w); len(g) != 1 || g["A-2"] != "instruction #1 removed;" {
		t.Fatalf("merge off: %v", g)
	}

	w.alive = func(s *session.Session) bool { return s.Name != "A-2" }

	add(t, w, "z", "repo:b", false)
	wantNone(t, drain(t, w), "dead claude")
}

// hqs puts a running the planner for each task, with a part on its repo.
func hqs(t *testing.T, w *Instructions, repos map[string]string) {
	t.Helper()

	for key, repo := range repos {
		noErr(t, w.sessions.Put(t.Context(), &session.Session{Name: key, Kind: session.KindPlanner, Task: key, State: session.StateRunning}))

		_, err := tracker.New(w.db).EnsurePart(t.Context(), key, repo, key+"-x")
		noErr(t, err)
	}
}

func ids(list []Instruction) []int64 {
	out := make([]int64, 0, len(list))
	for i := range list {
		x := &list[i]

		out = append(out, x.ID)
	}

	return out
}

func TestTarget(t *testing.T) {
	t.Parallel()
	w := newInstructions(t)

	for in, want := range map[string]string{
		"": "", "  ": "", " agent:coder ": "agent:coder", "repo:a repo:b repo:a": "repo:a repo:b",
		"agent:coder repo:a agent:reviewer": "agent:coder repo:a agent:reviewer", "repo:patrol": "repo:patrol",
		"agent:planner agent:chat agent:rollout agent:steward": "agent:planner agent:chat agent:rollout agent:steward",
	} {
		if got, err := w.Target(in); err != nil || got != want {
			t.Errorf("Target(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	for _, in := range []string{"all", "planner", "issue", "part", "review", "steward", "chat", "repo:", "repo:nope", "repo:../a",
		"repo:a/../b", "repo:/a", "agent:", "agent:nobody", "agent:shell", "agent:CODER", "coder", "agent:coder planner"} {
		if _, err := w.Target(in); !errors.Is(err, ErrTarget) {
			t.Errorf("Target(%q): %v", in, err)
		}
	}

	for _, r := range []string{"g/uniq", "g/dup", "h/dup"} {
		if err := os.MkdirAll(filepath.Join(w.paths.Repos, r, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if got, err := w.Target("repo:uniq repo:g/uniq repo:a"); err != nil || got != "repo:g/uniq repo:a" {
		t.Errorf("short name: %q, %v", got, err)
	}

	for in, list := range map[string][]string{"repo:dup": {"g/dup", "h/dup"}, "repo:nope": {"a", "b", "g/uniq"}} {
		_, err := w.Target(in)
		if !errors.Is(err, ErrTarget) {
			t.Fatalf("Target(%q): %v", in, err)
		}

		for _, p := range list {
			if !strings.Contains(err.Error(), p) {
				t.Errorf("Target(%q) error %q lacks %s", in, err, p)
			}
		}
	}

	if _, err := w.Add(t.Context(), "x", "", "bogus", "user", false); !errors.Is(err, ErrTarget) {
		t.Fatalf("add: %v", err)
	}

	if _, err := w.Add(t.Context(), "  ", "", "", "user", false); !errors.Is(err, ErrText) {
		t.Fatalf("empty: %v", err)
	}
}

func TestReachesAgentsAndRepos(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		target string
		reader Reader
		via    string
		ok     bool
	}{
		{"", Reader{Agent: "coder"}, "everyone", true},
		{"", Reader{Agent: "chat", Repos: []string{"a"}}, "everyone", true},
		{"agent:coder", Reader{Agent: "coder"}, "agent:coder", true},
		{"agent:coder", Reader{Agent: "coder", Repos: []string{"a"}}, "agent:coder", true},
		{"agent:coder", Reader{Agent: "reviewer"}, "", false},
		{"agent:coder agent:reviewer", Reader{Agent: "reviewer"}, "agent:reviewer", true},
		{"repo:a", Reader{Agent: "coder", Repos: []string{"a"}}, "repo:a", true},
		{"repo:a", Reader{Agent: "steward", Repos: []string{"b", "a"}}, "repo:a", true},
		{"repo:a", Reader{Agent: "coder"}, "", false},
		{"repo:a", Reader{Agent: "coder", Repos: []string{"b"}}, "", false},
		{"agent:coder repo:a", Reader{Agent: "coder", Repos: []string{"a", "b"}}, "agent:coder repo:a", true},
		{"agent:coder repo:a", Reader{Agent: "reviewer", Repos: []string{"a"}}, "", false},
		{"agent:coder repo:a", Reader{Agent: "coder", Repos: []string{"b"}}, "", false},
		{"agent:coder agent:reviewer repo:a repo:b", Reader{Agent: "reviewer", Repos: []string{"b"}}, "agent:reviewer repo:b", true},
		{"repo:patrol", Reader{Agent: "steward", Repos: []string{RepoPatrol}}, "repo:patrol", true},
	} {
		via, ok := reaches(c.target, c.reader)
		if via != c.via || ok != c.ok {
			t.Errorf("reaches(%q, %+v) = %q, %t; want %q, %t", c.target, c.reader, via, ok, c.via, c.ok)
		}
	}
}

func TestForReadsByName(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	for _, target := range []string{"", "agent:planner", "agent:steward", "agent:coder agent:reviewer", "repo:a", "repo:b",
		"agent:coder repo:a", "agent:foreman"} {
		add(t, w, "for "+target, target, false)
	}

	for _, c := range []struct {
		reader Reader
		want   []int64
	}{
		{Reader{Agent: "planner", Repos: []string{"a"}}, []int64{1, 2, 5}},
		{Reader{Agent: "planner", Repos: []string{"a", "b"}}, []int64{1, 2, 5, 6}},
		{Reader{Agent: "planner"}, []int64{1, 2}},
		{Reader{Agent: "steward"}, []int64{1, 3}},
		{Reader{Agent: "coder", Repos: []string{"b"}}, []int64{1, 4, 6}},
		{Reader{Agent: "coder", Repos: []string{"a"}}, []int64{1, 4, 5, 7}},
		{Reader{Agent: "reviewer"}, []int64{1, 4}},
		{Reader{Agent: "foreman"}, []int64{1, 8}},
		{Reader{Agent: "chat", Repos: []string{"a"}}, []int64{1, 5}},
	} {
		got, over, err := w.For(ctx, c.reader)
		if err != nil || len(over) != 0 || !slices.Equal(ids(got), c.want) {
			t.Errorf("For(%+v) = %v, %v, %v; want %v", c.reader, ids(got), over, err, c.want)
		}
	}
}

func TestForEveryState(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	on := add(t, w, "on one", "", false)
	asked := add(t, w, "asked one", "agent:coder", true)
	noErr(t, w.AskOff(ctx, asked, "coder", "done", ""))

	proposed, err := w.Add(ctx, "proposed one", "", "agent:coder", "A-1", false)
	noErr(t, err)

	off, err := w.Add(ctx, "off one", "", "", "area:keeper", false)
	noErr(t, err)

	_, err = w.Reject(ctx, off, "no")
	noErr(t, err)

	flagged := add(t, w, "flagged one", "", true)

	list, over, err := w.For(ctx, Reader{Agent: "coder"})
	if err != nil || len(over) != 0 || !slices.Equal(ids(list), []int64{on, asked, flagged, proposed, off}) || flagged != 5 {
		t.Fatalf("for coder: %v, %v, %v", ids(list), over, err)
	}

	hasAll(t, "step block", Block(list, WayStep),
		"- #1 [on] on one (to everyone, by user)\n", "- #2 [off-asked] asked one (to agent:coder, by user)\n",
		"- #5 [on] flagged one (to everyone, by user) [may ask off]\n", "- #3 [proposed] proposed one (to agent:coder, by A-1)\n",
		"- #4 [off] off one (to everyone, by area:keeper) [rejected: no]\n", "`ask_off`")
	hasNone(t, "step block", Block(list, WayStep), "in any state")
	hasAll(t, "read block", Block(list, WayRead), "[off-asked] asked one")
	hasNone(t, "read block", Block(list, WayRead), "may ask off", "ask_off")
	hasAll(t, "rules block", Block(list, WayRules), "[may ask off]")
	hasNone(t, "rules block", Block(list, WayRules), "`ask_off`", "instruction ask-off")
}

// hasAll fails for each want that got lacks.
func hasAll(t *testing.T, what, got string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, got)
		}
	}
}

// hasNone fails for each bad that got holds.
func hasNone(t *testing.T, what, got string, bad ...string) {
	t.Helper()

	for _, b := range bad {
		if strings.Contains(got, b) {
			t.Errorf("%s holds %q:\n%s", what, b, got)
		}
	}
}

func TestLimitLiveFirst(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)
	coder := Reader{Agent: "coder"}

	for i := range 4 {
		add(t, w, strings.Repeat("x", 450)+strconv.Itoa(i), "", false)
	}

	tiny, err := w.Add(ctx, "tiny", "", "", "A-1", false)
	noErr(t, err)

	big, err := w.Add(ctx, strings.Repeat("y", 400), "", "", "A-1", false)
	noErr(t, err)

	wantFor(t, w, coder, []int64{1, 2, 3, 4, tiny}, nil)

	fifth := add(t, w, strings.Repeat("z", 450), "", false)

	wantFor(t, w, coder, []int64{1, 2, 3, 4}, []int64{fifth})

	all, err := w.ListAll(ctx)
	noErr(t, err)

	use, overIDs, agents := Use(all)
	if !overIDs[fifth] || overIDs[tiny] || overIDs[big] || !agents["coder"] || !agents["planner"] || use["coder"] > Limit {
		t.Errorf("use %v over %v agents %v", use, overIDs, agents)
	}
}

func TestProposalNeedsApproval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a"})

	user := add(t, w, "from the user", "agent:planner", false)
	drain(t, w)

	byTask, err := w.Add(ctx, "from a task", "", "agent:planner", "A-1", false)
	noErr(t, err)

	byArea, err := w.Add(ctx, "from an area", "", "repo:a", "area:keeper", true)
	noErr(t, err)

	wantNone(t, drain(t, w), "a proposal")

	for id, c := range map[int64][2]string{user: {"on", ""}, byTask: {"proposed", "A-1"}, byArea: {"proposed", "keeper"}} {
		if x, _ := w.Get(ctx, id); x.State != c[0] || x.Asker != c[1] {
			t.Errorf("#%d: %+v", id, x)
		}
	}

	wantErr(t, w.Take(ctx, byArea, "A-1", "a", ""), ErrInactive, "take of a proposal")
	noErr(t, w.Approve(ctx, byTask))

	if g := drain(t, w); len(g) != 1 || g["A-1"] != "instruction #2 changed: [on] from a task (by A-1);" {
		t.Fatalf("approve: %v", g)
	}

	wantErr(t, w.Approve(ctx, byTask), ErrAskState, "approve of an instruction that is on")
	wantErr(t, w.Approve(ctx, 99), ErrNoInstruction, "approve of a missing one")

	_, err = w.Add(ctx, "from a task", "", "", "A-2", false)
	wantErr(t, err, ErrSame, "same text as a live one")

	_, err = w.Add(ctx, "from an area", "", "", "area:guard", false)
	wantErr(t, err, ErrSame, "same text as a proposal")
}

func TestAskOffRefusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	plain := add(t, w, "plain", "", false)
	flagged := add(t, w, "flagged", "", true)
	forCoder := add(t, w, "for the coder", "agent:coder", true)
	repoOne := add(t, w, "in repos", "repo:a", true)

	proposed, err := w.Add(ctx, "proposed", "", "", "A-1", true)
	noErr(t, err)

	wantErr(t, w.AskOff(ctx, plain, "coder", "done", ""), ErrNoAskOff, "no flag")
	wantErr(t, w.AskOff(ctx, proposed, "coder", "done", ""), ErrAskState, "a proposal")
	wantErr(t, w.AskOff(ctx, flagged, "coder", " \x00 ", ""), ErrText, "no reason")
	wantErr(t, w.AskOff(ctx, flagged, "coder", strings.Repeat("x", MaxText+1), ""), ErrLong, "long reason")
	wantErr(t, w.AskOff(ctx, repoOne, "coder", "done", "b"), ErrNotRepo, "foreign repo")
	wantErr(t, w.AskOff(ctx, 99, "coder", "done", ""), ErrNoInstruction, "missing")
	wantErr(t, w.AskOffBy(ctx, Reader{Agent: "reviewer"}, forCoder, "done", ""), ErrNotReader, "another agent")
	wantErr(t, w.AskOffBy(ctx, Reader{Agent: "coder", Repos: []string{"b"}}, repoOne, "done", ""), ErrNotReader, "another repo")
	wantErr(t, w.AskOffBy(ctx, Reader{Agent: "coder"}, plain, "done", ""), ErrNoAskOff, "reached, no flag")

	noErr(t, w.AskOffBy(ctx, Reader{Agent: "coder"}, forCoder, " done\n it ", ""))

	if x, _ := w.Get(ctx, forCoder); x.State != StateOffAsked || x.Reason != "done it" || x.Asker != "coder" {
		t.Fatalf("ask: %+v", x)
	}

	wantErr(t, w.AskOff(ctx, forCoder, "coder", "again", ""), ErrAskState, "a second ask")

	step := &session.Session{Name: "item:1:coder:1", Kind: session.KindStep}
	wantErr(t, w.AskOffSession(ctx, step, flagged, "done", ""), ErrNotReader, "a step session")

	chat := &session.Session{Name: "chat-1", Kind: session.KindChat}
	noErr(t, w.AskOffSession(ctx, chat, flagged, "done", ""))

	if x, _ := w.Get(ctx, flagged); x.Asker != "chat-1" {
		t.Fatalf("session ask: %+v", x)
	}
}

func TestApproveDropsRepo(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "tidy", "repo:a repo:b", true)

	noErr(t, w.AskOff(ctx, id, "coder", "a is done", "a"))
	noErr(t, w.Approve(ctx, id))

	x, _ := w.Get(ctx, id)
	if x.State != StateOn || x.Reason != "" || x.Repo != "" || x.Marks[0].DoneAt == 0 || x.Marks[1].DoneAt != 0 {
		t.Fatalf("after the first repo: %+v", x)
	}

	wantErr(t, w.AskOff(ctx, id, "coder", "a again", "a"), ErrNotRepo, "a done repo")
	noErr(t, w.AskOff(ctx, id, "coder", "b is done", "b"))
	noErr(t, w.Approve(ctx, id))

	if x, _ = w.Get(ctx, id); x.State != StateOff || x.Marks[1].DoneAt == 0 {
		t.Fatalf("after the last repo: %+v", x)
	}

	whole := add(t, w, "whole", "repo:a repo:b", true)

	noErr(t, w.AskOff(ctx, whole, "coder", "all done", ""))
	noErr(t, w.Approve(ctx, whole))

	if x, _ = w.Get(ctx, whole); x.State != StateOff || x.Marks[0].DoneAt != 0 {
		t.Fatalf("an ask without a repo: %+v", x)
	}
}

func TestRejectedProposalReachesAsker(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a"})

	proposal, err := w.Add(ctx, "propose", "", "agent:coder", "A-1", true)
	noErr(t, err)

	asker, err := w.Reject(ctx, proposal, " not now ")
	if err != nil || asker != "A-1" {
		t.Fatalf("reject: %q, %v", asker, err)
	}

	if g := drain(t, w); len(g) != 1 || g["A-1"] != "instruction #1: the user rejected your proposal: not now;" {
		t.Fatalf("the session hears: %v", g)
	}

	wantRejected(t, w, proposal, StateOff, "not now", "[rejected: not now]")
}

func TestRejectedAskReachesAsker(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	on := add(t, w, "on", "", true)

	noErr(t, w.AskOff(ctx, on, "coder", "done", ""))

	asker, err := w.Reject(ctx, on, "not done")
	if err != nil || asker != "coder" {
		t.Fatalf("reject of an ask: %q, %v", asker, err)
	}

	wantRejected(t, w, on, StateOn, "not done", "[ask-off rejected: not done]")
	noErr(t, w.AskOff(ctx, on, "coder", "done now", ""))

	if x, _ := w.Get(ctx, on); x.Rejected != "" {
		t.Fatalf("a new ask keeps the old verdict: %+v", x)
	}

	_, err = w.Reject(ctx, on, " ")
	wantErr(t, err, ErrText, "no reason")

	_, err = w.Reject(ctx, add(t, w, "plain on", "", false), "no")
	wantErr(t, err, ErrAskState, "reject of an instruction that is on")
}

// wantRejected: the instruction is in state, holds the user's reason and its step line shows label.
func wantRejected(t *testing.T, w *Instructions, id int64, state, rejected, label string) {
	t.Helper()

	x, _ := w.Get(t.Context(), id)
	if x.State != state || x.Rejected != rejected || x.Reason != "" || !strings.Contains(line(&x, WayStep), label) {
		t.Fatalf("rejected instruction: %+v", x)
	}
}

// wantFor: reader reads the instructions with ids want and misses the live ones over.
func wantFor(t *testing.T, w *Instructions, r Reader, want, over []int64) {
	t.Helper()

	got, miss, err := w.For(t.Context(), r)
	if err != nil || !slices.Equal(ids(got), want) || !slices.Equal(miss, over) {
		t.Fatalf("for %+v: %v, over %v, %v; want %v, over %v", r, ids(got), miss, err, want, over)
	}
}

func TestMergedSettles(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "tidy", "repo:a repo:b", true)
	noErr(t, w.Take(ctx, id, "A-1", "a", ""))
	noErr(t, w.Take(ctx, id, "A-2", "b", ""))

	noErr(t, w.AskOff(ctx, id, "coder", "a is done", "a"))
	noErr(t, w.Merged(ctx, "A-1", "a", "u1"))

	x, _ := w.Get(ctx, id)
	if x.State != StateOn || x.Reason != "" || x.Marks[0].DoneAt == 0 || x.Marks[0].MR != "u1" {
		t.Fatalf("an ask that names the merged repo: %+v", x)
	}

	noErr(t, w.AskOff(ctx, id, "coder", "all done", ""))
	noErr(t, w.Merged(ctx, "A-2", "b", "u2"))

	if x, _ = w.Get(ctx, id); x.State != StateOff || x.Reason != "" || x.Asker != "" {
		t.Fatalf("the last repo settles the ask: %+v", x)
	}

	open := add(t, w, "other", "repo:a repo:b", true)
	noErr(t, w.Take(ctx, open, "A-3", "a", ""))
	noErr(t, w.AskOff(ctx, open, "coder", "b is done", "b"))
	noErr(t, w.Merged(ctx, "A-3", "a", "u3"))

	if x, _ = w.Get(ctx, open); x.State != StateOffAsked || x.Repo != "b" {
		t.Fatalf("an ask for another repo stays: %+v", x)
	}
}

func TestEveryChangeIsAnEvent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "tidy", "repo:a repo:b", true)
	noErr(t, w.Take(ctx, id, "A-2", "b", ""))

	noErr(t, w.AskOff(ctx, id, "coder", "repo a done", "a"))
	noErr(t, w.Approve(ctx, id))
	noErr(t, w.AskOff(ctx, id, "coder", "not sure", ""))

	_, err := w.Reject(ctx, id, "wait")
	noErr(t, err)
	noErr(t, w.Merged(ctx, "A-2", "b", "u"))

	p1, err := w.Add(ctx, "p1", "", "", "A-1", false)
	noErr(t, err)

	p2, err := w.Add(ctx, "p2", "", "", "A-1", false)
	noErr(t, err)

	noErr(t, w.Approve(ctx, p1))

	_, err = w.Reject(ctx, p2, "no")
	noErr(t, err)

	rows, err := w.db.QueryContext(ctx, `SELECT actor||' '||json_extract(payload, '$.from')||' '||json_extract(payload, '$.to')||' '||
		json_extract(payload, '$.repo')||' '||text FROM event WHERE kind = 'instruction.changed' ORDER BY seq`)
	noErr(t, err)

	defer func() { _ = rows.Close() }()

	var got []string

	for rows.Next() {
		var s string

		noErr(t, rows.Scan(&s))

		got = append(got, s)
	}

	noErr(t, rows.Err())

	want := []string{
		"coder on off-asked a repo a done", "user off-asked on a repo a done", "coder on off-asked  not sure", "user off-asked on  wait",
		"patrol on off b ", "user proposed on  ", "user proposed off  no",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events\n got %q\nwant %q", got, want)
	}
}

func TestForSessionKinds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a"})
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning}))
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "chat-A-1", Kind: session.KindChat, Task: "A-1", State: session.StateEnded}))
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "rollout:s:e:r", Kind: session.KindRollout, State: session.StateRunning}))
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "item:1:coder:1", Kind: session.KindStep, State: session.StateRunning}))

	for _, x := range [][2]string{{"agent:planner repo:a", "planner"}, {"agent:chat", "chat"}, {"agent:rollout", "rollout"}, {"", "everyone"},
		{"agent:planner repo:b", "planner of b"}} {
		add(t, w, x[1], x[0], false)
	}

	for name, want := range map[string][]int64{"A-1": {1, 4}, "chat-A-1": {1, 4}, "chat-1": {2, 4}, "rollout:s:e:r": {3, 4},
		"item:1:coder:1": nil} {
		s, err := w.sessions.Get(ctx, name)
		noErr(t, err)

		list, _, err := w.ForSession(ctx, s)
		noErr(t, err)

		if !slices.Equal(ids(list), want) && (len(list) != 0 || len(want) != 0) {
			t.Errorf("%s reads %v, want %v", name, ids(list), want)
		}
	}
}

func TestTakeAndMerged(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "tidy up", "repo:a repo:b", false)
	wantErr(t, w.Take(ctx, id, "A-1", "c", ""), ErrNotRepo, "take in a foreign repo")
	noErr(t, w.Merged(ctx, "A-1", "a", "u"))

	if x, _ := w.Get(ctx, id); x.Marks[0].DoneAt != 0 || x.State != StateOn {
		t.Fatalf("a merge of a task that took nothing marked %+v", x)
	}

	for _, r := range []string{"a", "b"} {
		noErr(t, w.Take(ctx, id, "A-"+r, r, ""))
	}

	// A merge elsewhere or of another task leaves the marks open.
	noErr(t, w.Merged(ctx, "A-a", "b", "u0"))
	noErr(t, w.Merged(ctx, "A-a", "a", "u1"))

	checkOneMerged(t, w, id)

	if open, _ := w.Open(ctx, "a"); len(open) != 0 {
		t.Fatalf("open for a: %v", ids(open))
	}

	if open, _ := w.Open(ctx, "a", "b"); !slices.Equal(ids(open), []int64{id}) {
		t.Fatalf("open for b: %v", ids(open))
	}

	wantErr(t, w.Take(ctx, id, "A-x", "a", ""), ErrDone, "take of a done repo")
	noErr(t, w.Merged(ctx, "A-b", "b", "u2"))

	if x, _ := w.Get(ctx, id); x.State != StateOff {
		t.Fatalf("still %s: %+v", x.State, x)
	}
}

// checkOneMerged: of the instruction's two repos only the first is merged, as u1.
func checkOneMerged(t *testing.T, w *Instructions, id int64) {
	t.Helper()

	x, err := w.Get(t.Context(), id)
	if err != nil || x.State != StateOn || x.Marks[0].MR != "u1" || x.Marks[0].DoneAt == 0 || x.Marks[1].DoneAt != 0 {
		t.Fatalf("after one repo: %+v, %v", x, err)
	}
}

func TestEditMarks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "x", "repo:a repo:b", false)
	noErr(t, w.Take(ctx, id, "A-1", "a", ""))
	noErr(t, w.Edit(ctx, id, "y", "", "repo:a", false))

	x, err := w.Get(ctx, id)
	if err != nil || x.Text != "y" || len(x.Marks) != 1 || x.Marks[0].Task != "A-1" {
		t.Fatalf("%+v, %v", x, err)
	}

	noErr(t, w.Delete(ctx, id))

	if _, err = w.Get(ctx, id); !errors.Is(err, ErrNoInstruction) {
		t.Fatalf("after delete: %v", err)
	}
}

// askRows lists the delivery rows about instruction id as kind:conversation or transport:key:sender>recipient, in id order.
func askRows(t *testing.T, w *Instructions, id int64) []string {
	t.Helper()

	out, err := store.All(t.Context(), w.db, func(sc store.Scanner) (row string, err error) {
		err = sc.Scan(&row)

		return row, err
	}, `SELECT kind || ':' || coalesce(conversation, transport) || ':' ||
		CASE WHEN blocks ->> '$.answer.option' IS NULL THEN '[]' ELSE json_array(blocks ->> '$.answer.option') END || ':' ||
		sender || '>' || recipient
		|| ':' || body || ':' || (reply_to > 0 AND reply_to IN (SELECT id FROM delivery WHERE ref = d.ref AND kind = 'instruction'))
		FROM delivery d WHERE ref = ? ORDER BY id`, ref(id))
	noErr(t, err)

	return out
}

func wantAsks(t *testing.T, w *Instructions, id int64, label string, want ...string) {
	t.Helper()

	if got := askRows(t, w, id); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%s: %q, want %q", label, got, want)
	}
}

func TestInstructionDeliveryLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	byUser := add(t, w, "from the user", "", true)
	wantAsks(t, w, byUser, "user's own instruction")

	proposed, err := w.Add(ctx, "propose", "", "agent:coder", "area:keeper", true)
	noErr(t, err)
	wantAsks(t, w, proposed, "proposal", "instruction:open:[]:keeper>user:propose:0")

	noErr(t, w.Approve(ctx, proposed))
	wantAsks(t, w, proposed, "approved proposal", "instruction:answered:[]:keeper>user:propose:0",
		`reply:read:["approved"]:user>keeper::1`)

	noErr(t, w.AskOff(ctx, proposed, "coder", "done", ""))
	wantAsks(t, w, proposed, "ask-off", "instruction:answered:[]:keeper>user:propose:0", `reply:read:["approved"]:user>keeper::1`,
		"instruction:open:[]:coder>user:done:0")

	_, err = w.Reject(ctx, proposed, "not done")
	noErr(t, err)
	wantAsks(t, w, proposed, "rejected ask", "instruction:answered:[]:keeper>user:propose:0", `reply:read:["approved"]:user>keeper::1`,
		"instruction:answered:[]:coder>user:done:0", `reply:read:["rejected"]:user>coder:not done:1`)

	rejected, err := w.Add(ctx, "propose again", "", "agent:coder", "A-1", false)
	noErr(t, err)

	_, err = w.Reject(ctx, rejected, "no")
	noErr(t, err)
	wantAsks(t, w, rejected, "rejected proposal", "instruction:answered:[]:A-1>user:propose again:0", `reply:read:["rejected"]:user>A-1:no:1`)

	deleted, err := w.Add(ctx, "to delete", "", "agent:coder", "A-1", false)
	noErr(t, err)
	noErr(t, w.Delete(ctx, deleted))
	wantAsks(t, w, deleted, "deleted proposal", "instruction:answered:[]:A-1>user:to delete:0")
}

func TestBlock(t *testing.T) {
	t.Parallel()

	if got := Block(nil, WayStep); got != "" {
		t.Fatalf("empty block %q", got)
	}

	list := []Instruction{{ID: 3, Text: "one", Source: "user", State: StateOn, Via: "agent:coder"},
		{ID: 7, Text: "two", Source: "A-1", State: StateProposed}}

	if got, want := Block(list, WayStep), header+"\n- #3 [on] one (to agent:coder, by user)\n- #7 [proposed] two (by A-1)\n"; got != want {
		t.Fatalf("block %q", got)
	}
}

func TestBlockDetailAndAskOffHints(t *testing.T) {
	t.Parallel()

	detail := []Instruction{{ID: 3, Text: "one", Detail: "more", Source: "user", State: StateOn}}

	hasAll(t, "session block", Block(detail, WaySession), "instruction show ID", "(by user) [detail]")

	for _, way := range []Way{WayStep, WayRules, WayRead} {
		hasNone(t, "block of a detail", Block(detail, way), "[detail]", "instruction show")
	}

	flagged := []Instruction{{ID: 3, Text: "one", Source: "user", State: StateOn, AskOff: true}}

	hasAll(t, "session block", Block(flagged, WaySession), "`scripts/patrol instruction ask-off ID [--repo REPO] REASON…`", "[may ask off]")
	hasAll(t, "step block", Block(flagged, WayStep), "`ask_off`", "[may ask off]")
}

func TestDetail(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id, err := w.Add(ctx, "do it", "  ## How\n\nlike so\n", "repo:a repo:b", "steward", false)
	noErr(t, err)

	x, _ := w.Get(ctx, id)
	if x.Detail != "## How\n\nlike so" || line(&x, WaySession) != "- #1 [proposed] do it (by steward) [detail]\n" {
		t.Fatalf("detail %q, line %q", x.Detail, line(&x, WaySession))
	}

	if _, err = w.Add(ctx, "x", strings.Repeat("d", MaxDetail+1), "", "user", false); !errors.Is(err, ErrDetail) {
		t.Fatalf("long detail: %v", err)
	}

	noErr(t, w.Edit(ctx, id, "do it", "", "repo:a repo:b", false))

	if x, _ = w.Get(ctx, id); x.Detail != "" || line(&x, WaySession) != "- #1 [proposed] do it (by steward)\n" {
		t.Fatalf("cleared detail %q", x.Detail)
	}
}

func TestNotes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "x", "repo:a repo:b", false)
	noErr(t, w.Take(ctx, id, "A-1", "a", " needs\n the proto "))
	noErr(t, w.Take(ctx, id, "A-1", "a", ""))
	noErr(t, w.SetNote(ctx, id, "b", "blocked: later"))

	x, _ := w.Get(ctx, id)
	if x.Marks[0].Note != "needs the proto" || x.Marks[1].Note != "blocked: later" {
		t.Fatalf("marks %+v", x.Marks)
	}

	noErr(t, w.SetNote(ctx, id, "b", ""))
	wantErr(t, w.SetNote(ctx, id, "c", "x"), ErrNotRepo, "foreign repo")
	wantErr(t, w.SetNote(ctx, 99, "a", "x"), ErrNoInstruction, "no instruction")
	wantErr(t, w.SetNote(ctx, id, "a", strings.Repeat("x", MaxText+1)), ErrLong, "long note")
	noErr(t, w.Edit(ctx, id, "x", "", "repo:a", false))

	if x, _ = w.Get(ctx, id); len(x.Marks) != 1 || x.Marks[0].Note != "needs the proto" {
		t.Fatalf("after leaving b: %+v", x.Marks)
	}
}

func TestTextHygiene(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id, err := w.Add(ctx, " a \n\t b\x00\x1b  c\r\n", "", "", "user", false)
	noErr(t, err)

	if x, _ := w.Get(ctx, id); x.Text != "a b c" {
		t.Fatalf("text %q", x.Text)
	}

	noErr(t, w.Edit(ctx, id, "d\n\ne", "", "", false))

	if x, _ := w.Get(ctx, id); x.Text != "d e" {
		t.Fatalf("edited %q", x.Text)
	}

	if _, err = w.Add(ctx, "\x00 \n", "", "", "user", false); !errors.Is(err, ErrText) {
		t.Fatalf("control only: %v", err)
	}

	if _, err = w.Add(ctx, strings.Repeat("ы", MaxText), "", "", "user", false); err != nil {
		t.Fatalf("at the cap: %v", err)
	}

	if _, err = w.Add(ctx, strings.Repeat("ы", MaxText+1), "", "", "user", false); !errors.Is(err, ErrLong) {
		t.Fatalf("over the cap: %v", err)
	}

	if err = w.Edit(ctx, id, strings.Repeat("ы", MaxText+1), "", "", false); !errors.Is(err, ErrLong) {
		t.Fatalf("edit over the cap: %v", err)
	}
}

func TestTakeRefusals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	id := add(t, w, "x", "repo:a", false)
	noErr(t, w.Take(ctx, id, "A-1", "a", ""))
	noErr(t, w.Take(ctx, id, "A-1", "a", ""))

	err := w.Take(ctx, id, "A-2", "a", "")
	if !errors.Is(err, ErrTaken) || !strings.Contains(err.Error(), "A-1") {
		t.Fatalf("take by another: %v", err)
	}
}

func TestEditDelivery(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a", "A-2": "b"})

	got := func() map[string]string { return drain(t, w) }
	id := add(t, w, "x", "repo:a", true)

	if g := got(); len(g) != 1 || g["A-1"] == "" {
		t.Fatalf("add: %v", g)
	}

	noErr(t, w.Edit(ctx, id, "y", "", "repo:b", true))

	if g := got(); len(g) != 2 || g["A-1"] != "instruction #1 removed;" || g["A-2"] != "instruction #1 changed: [on] y (by user) [may ask off];" {
		t.Fatalf("move: %v", g)
	}

	noErr(t, w.Edit(ctx, id, "z", "", "repo:b", true))

	if g := got(); len(g) != 1 || g["A-2"] != "instruction #1 changed: [on] z (by user) [may ask off];" {
		t.Fatalf("text: %v", g)
	}

	noErr(t, w.AskOff(ctx, id, "coder", "done", ""))
	wantNone(t, got(), "an ask")

	noErr(t, w.Approve(ctx, id))

	if g := got(); g["A-2"] != "instruction #1 removed;" {
		t.Fatalf("off: %v", g)
	}

	noErr(t, w.Edit(ctx, id, "w", "", "repo:a", true))

	wantNone(t, got(), "edit of an off instruction")
}

func TestDeleteToldOfRemoval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a"})

	live := add(t, w, "live", "agent:planner", false)

	proposal, err := w.Add(ctx, "proposal", "", "agent:planner", "A-2", false)
	noErr(t, err)

	drain(t, w)
	noErr(t, w.Delete(ctx, proposal))
	wantNone(t, drain(t, w), "delete of a proposal")

	noErr(t, w.Delete(ctx, live))

	if g := drain(t, w); g["A-1"] != "instruction #1 removed;" {
		t.Fatalf("delete of a live instruction: %v", g)
	}
}

// A task's research chat reads what its planner reads, with the task's repos, and is left out of an edit's audience; a chat
// without a task keeps its own reader.
func TestForSessionTaskChat(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	w := newInstructions(t)

	hqs(t, w, map[string]string{"A-1": "a"})
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "chat-A-1", Kind: session.KindChat, Task: "A-1", State: session.StateEnded}))
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning}))

	id := add(t, w, "x", "repo:a", false)

	if g := drain(t, w); len(g) != 1 || g["A-1"] == "" {
		t.Fatalf("add: %v", g)
	}

	read := func(name string) []int64 {
		t.Helper()

		s, serr := w.sessions.Get(ctx, name)
		noErr(t, serr)

		list, _, ferr := w.ForSession(ctx, s)
		noErr(t, ferr)

		return ids(list)
	}

	if got := read("chat-A-1"); len(got) != 1 || got[0] != id {
		t.Errorf("the task's chat reads %v, want [%d]", got, id)
	}

	if got := read("chat-1"); len(got) != 0 {
		t.Errorf("a chat without a task reads %v", got)
	}

	// The task's chat runs in place of its planner and hears nothing of the edit.
	noErr(t, w.sessions.Set(ctx, "A-1", map[string]any{"state": session.StateEnded}))
	noErr(t, w.sessions.Put(ctx, &session.Session{Name: "chat-A-1", Kind: session.KindChat, Task: "A-1", State: session.StateRunning}))
	noErr(t, w.Edit(ctx, id, "y", "", "repo:a", false))

	wantNone(t, drain(t, w), "edit with the task's chat running")
}

func TestUse(t *testing.T) {
	t.Parallel()

	mk := func(id int64, target string, size int, state string) Instruction {
		return Instruction{ID: id, Text: strings.Repeat("x", size), Target: target, Source: "user", State: state}
	}

	list := []Instruction{
		mk(1, "", 100, StateOn), mk(2, "agent:steward", 50, StateOn), mk(3, "agent:coder", 50, StateOff),
		mk(4, "agent:planner", MaxText, StateOn), mk(5, "agent:planner", MaxText, StateOn), mk(6, "agent:planner", MaxText, StateOn),
		mk(7, "agent:planner", MaxText, StateOn),
	}

	use, over, agents := Use(list)

	all, steward, off := list[0], list[1], list[2]
	all.Via, steward.Via, off.Via = everyone, "agent:steward", "agent:coder"

	if use["steward"] != len(line(&all, WaySession))+len(line(&steward, WaySession)) {
		t.Errorf("steward use %d", use["steward"])
	}

	if use["coder"] != len(line(&all, WaySession))+len(line(&off, WaySession)) {
		t.Errorf("coder use %d: a switched off instruction counts when it fits", use["coder"])
	}

	if over[1] || over[3] || !over[7] || use["planner"] > Limit || !agents["planner"] || agents["steward"] || agents["coder"] {
		t.Errorf("use %v over %v agents %v", use, over, agents)
	}
}

func TestUsePerRepo(t *testing.T) {
	t.Parallel()

	n := int64(Limit/MaxText + 1)
	list := make([]Instruction, 0, n)

	for i := range n {
		repo := fmt.Sprintf("r%d", i)
		list = append(list, Instruction{ID: i + 1, Text: strings.Repeat("x", MaxText), Target: "repo:" + repo, Source: "user",
			State: StateOn, Marks: []Mark{{Repo: repo}}})
	}

	use, over, agents := Use(list)

	one := list[0]
	one.Via = "repo:r0"

	want := len(line(&one, WaySession))
	if len(over) != 0 || len(agents) != 0 || use["coder"] != want || use["planner"] != want {
		t.Errorf("use %v over %v, want %d", use, over, want)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, target error, what string) {
	t.Helper()

	if !errors.Is(err, target) {
		t.Fatalf("%s: %v", what, err)
	}
}

// drain hands over every pending message and returns their texts by target.
func drain(t *testing.T, w *Instructions) map[string]string {
	t.Helper()

	ctx := t.Context()

	evs, err := w.sessions.Pending(ctx, "")
	noErr(t, err)

	out := map[string]string{}
	for _, e := range evs {
		out[e.Target] += e.Text + ";"
		noErr(t, w.sessions.Delivered(ctx, e.ID))
	}

	return out
}

func wantNone(t *testing.T, g map[string]string, what string) {
	t.Helper()

	if len(g) != 0 {
		t.Fatalf("%s: %v", what, g)
	}
}
