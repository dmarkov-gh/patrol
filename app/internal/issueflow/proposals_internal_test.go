package issueflow

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// proposingPart is a taken part whose coder changes nothing and an open proposal for its worktree.
func proposingPart(t *testing.T) (r *Runner, f *fakeSessions, tells *[]string, i tracker.Item, p *proposal.Proposal) {
	t.Helper()

	r, f, _ = newRunner(t)
	partRepos(t, r)

	tells = told(r)
	f.answers[tracker.RoleCoder] = ans(tracker.ResDone, &tracker.Output{Subject: "Add x", Report: "proposed the rules"})
	f.answers[tracker.RoleReviewer] = ans(tracker.ResClean, &tracker.Output{Report: "clean"})

	i = filePart(t, r, "x", tracker.SizeS)
	noErr(t, r.Take(t.Context(), &i))

	p, err := storeOf(t, r).Add(t.Context(), &proposal.Draft{Task: i.Task, Author: "item:1:coder:1", Target: proposal.Repo, Repo: i.Repo,
		Branch: i.Branch, Root: r.checkout(tracker.KindPart).Dir(&i), Path: "CLAUDE.md", Why: "rules", Data: []byte("rules\n")})
	noErr(t, err)

	ticks(t, r, 3)

	got, err := r.t.Get(t.Context(), i.ID)
	noErr(t, err)

	want := tracker.Waiting{Reason: tracker.WaitUserAction, Ref: flow.ReasonProposals}
	if got.State != tracker.StateWaiting || got.Waiting != want || !slices.Equal(f.ran, []string{tracker.RoleCoder}) {
		t.Fatalf("part is %s %+v after %v, want waiting %+v after the coder alone", got.State, got.Waiting, f.ran, want)
	}

	return r, f, tells, i, p
}

func storeOf(t *testing.T, r *Runner) *proposal.Store {
	t.Helper()

	s, ok := r.proposals.(*proposal.Store)
	if !ok {
		t.Fatal("the runner's proposals are no store")
	}

	return s
}

func TestPartWaitsForItsProposalsApplied(t *testing.T) {
	t.Parallel()

	r, f, _, i, p := proposingPart(t)

	_, err := storeOf(t, r).Apply(t.Context(), p.ID, p.Base, proposal.Hooks{})
	noErr(t, err)

	ticks(t, r, 3)

	if !checksRan(t, r, i.ID) || stateOf(t, r, i.ID) != tracker.StateWorking {
		t.Errorf("ran %v, part %s; want the checks on the applied file", f.ran, stateOf(t, r, i.ID))
	}

	if n := coderRuns(f); n != 1 {
		t.Errorf("ran %v; want the coder once", f.ran)
	}
}

func TestPartAppliedProposalInStoppedRebaseGoesToCoder(t *testing.T) {
	t.Parallel()

	r, f, _, i, p := proposingPart(t)

	wt := r.checkout(tracker.KindPart).Dir(&i)
	commit := func(text string) {
		put(t, filepath.Join(wt, "x.txt"), text)
		git(t, wt, "add", "x.txt")
		git(t, wt, "commit", "-q", "-m", text)
	}

	git(t, wt, "checkout", "-q", "-b", "side")
	commit("theirs")
	git(t, wt, "checkout", "-q", "-B", i.Branch, "HEAD~1")
	commit("mine")

	if _, err := proc.Git(t.Context(), wt, "rebase", "side"); err == nil {
		t.Fatal("the rebase did not stop")
	}

	_, err := storeOf(t, r).Apply(t.Context(), p.ID, p.Base, proposal.Hooks{})
	noErr(t, err)

	in := flow.Input{Item: i}
	noErr(t, r.Parts().ReadProposals(t.Context(), &in))

	if in.AppliedAt != 0 {
		t.Errorf("AppliedAt %d during a stopped rebase, want 0", in.AppliedAt)
	}

	ticks(t, r, 2)

	if n := coderRuns(f); n != 2 {
		t.Errorf("ran %v; want the coder again to continue the rebase", f.ran)
	}
}

func coderRuns(f *fakeSessions) int {
	return len(slices.DeleteFunc(slices.Clone(f.ran), func(role string) bool { return role != tracker.RoleCoder }))
}

func TestPartWaitsForItsProposalsRejected(t *testing.T) {
	t.Parallel()

	r, f, tells, i, p := proposingPart(t)

	_, err := storeOf(t, r).Reject(t.Context(), p.ID, "")
	noErr(t, err)

	ticks(t, r, 2)

	if checksRan(t, r, i.ID) || stateOf(t, r, i.ID) == tracker.StateWaiting ||
		!slices.ContainsFunc(*tells, func(s string) bool { return strings.Contains(s, "rejected its proposals") }) {
		t.Errorf("ran %v, part %s, told %q; want the leader told and no checks", f.ran, stateOf(t, r, i.ID), *tells)
	}
}
