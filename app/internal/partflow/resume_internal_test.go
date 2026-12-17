package partflow

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flowtest"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

// How a case spoils the resume of a step's next round.
const (
	spoilNone = iota
	spoilTTL
	spoilFull
	spoilModel
	spoilDelta
)

// resumeRig is a part rig whose sessions keep a conversation row; spoil is applied to each ended step of name.
func resumeRig(t *testing.T, name string, spoil int) (r *rig, f *flowtest.Sessions) {
	t.Helper()

	r, f = newRig(t)
	partRepos(t, r)
	r.E.ContextSave = 60
	f.Rows, f.Percent = map[string]*session.Session{}, map[string]int{}

	set := map[int]string{spoilTTL: "ended = ended - 3600", spoilModel: "model = 'haiku'"}[spoil]
	if set == "" {
		return r, f
	}

	db, err := storetest.Open(t, r.Paths)
	noErr(t, err)

	//nolint:gosec // the test's own constants
	_, err = db.ExecContext(t.Context(), "CREATE TRIGGER spoil AFTER UPDATE OF ended ON item_step WHEN NEW.step = '"+name+
		"' AND OLD.ended = 0 BEGIN UPDATE item_step SET "+set+" WHERE id = NEW.id; END")
	noErr(t, err)

	return r, f
}

// kept answers as a, keeping the step's conversation row, full past context_save when the case spoils it.
func kept(f *flowtest.Sessions, spoil int, a func(string) (answer, func())) func(string) (answer, func()) {
	return func(name string) (answer, func()) {
		f.Rows[name] = &session.Session{Name: name, ClaudeID: "c-" + name, Profile: "work"}
		if spoil == spoilFull {
			f.Percent[name] = 60
		}

		return a(name)
	}
}

// launchesOf are the sessions launched for role.
func launchesOf(f *flowtest.Sessions, role string) []session.Session {
	var out []session.Session

	for k, ran := range f.Ran {
		if ran == role {
			out = append(out, f.Launched[k])
		}
	}

	return out
}

// wantRound says the role's launch n resumed the one before it, or started fresh.
func wantRound(t *testing.T, f *flowtest.Sessions, role string, n int, resumed bool) {
	t.Helper()

	got := launchesOf(f, role)
	if len(got) <= n {
		t.Fatalf("%s ran %d times, want %d: %v", role, len(got), n+1, f.Ran)
	}

	want, profile := "", ""
	if resumed {
		want, profile = "c-"+got[n-1].Name, "work"
	}

	if got[n].ClaudeID != want || got[n].Profile != profile {
		t.Errorf("%s round %d resumed %q on %q, want %q on %q", role, n+1, got[n].ClaudeID, got[n].Profile, want, profile)
	}
}

// reviewedPart runs a part whose review keeps finding a blocker until the coder and the reviewer each ran rounds times.
func reviewedPart(t *testing.T, name string, spoil, rounds int) (*rig, *flowtest.Sessions, int64) {
	t.Helper()

	r, f := resumeRig(t, name, spoil)
	i := filePart(t, r, "api", tracker.SizeS)
	i.Shape.Rounds = 4 // blocked rounds before the ladder leaves the coder
	noErr(t, r.T.SetShape(t.Context(), i.ID, &i.Shape))

	wt := gitWorktrees{repos: r.Paths.Repos}.Worktree(partRepo, "T-1-api")
	commits := 0

	f.Answers[tracker.RoleCoder] = kept(f, spoil, func(string) (answer, func()) {
		commits++

		return answer{Result: tracker.ResDone, Subject: "Add api", Report: "done"}, func() {
			if spoil == spoilDelta && commits == 2 {
				flowtest.Git(t, wt, "update-ref", "-d", engine.ReviewedRefOf(&i))
			}

			put(t, filepath.Join(wt, fmt.Sprintf("api%d.txt", commits)), "api\n")
			flowtest.Git(t, wt, "add", "-A")
			flowtest.Git(t, wt, "commit", "-q", "-m", "Add api")
		}
	})
	review := partReview(contract.Finding{Severity: contract.SeverityBlocker, Check: contract.Checks(contract.ModePart)[0],
		Path: "api1.txt", Line: 1, Text: "nil deref", Confidence: 100, Verified: true})
	f.Answers[tracker.RoleReviewer] = kept(f, spoil, func(name string) (answer, func()) {
		a, act := review(name)
		a.Result = contract.VerdictNeedWork

		return a, act
	})

	for range 16 {
		if len(launchesOf(f, tracker.RoleReviewer)) >= rounds {
			break
		}

		r.Ticks(t, 1)
	}

	return r, f, i.ID
}

// replannedPart runs a part's plan twice, the second on the foreman's retry.
func replannedPart(t *testing.T, spoil int) (*rig, *flowtest.Sessions, int64) {
	t.Helper()

	r, f := resumeRig(t, tracker.StepPlan, spoil)
	f.Answers[tracker.RoleArchitect] = kept(f, spoil, ans(tracker.ResOpen, &tracker.Output{Report: "open"}))

	i := filePart(t, r, "api", tracker.SizeM)
	r.Ticks(t, 3)

	noErr(t, r.T.Retry(t.Context(), i.ID, tracker.RoleForeman, tracker.StepPlan, "Plan it again.", 0))
	r.Ticks(t, 3)

	return r, f, i.ID
}

// wantWhy asserts the reasons recorded on the item's first rounds of step, "" for a resumed one.
func wantWhy(t *testing.T, r *rig, item int64, step string, want ...string) {
	t.Helper()

	steps, err := r.T.AllSteps(t.Context(), item)
	noErr(t, err)

	why, err := r.T.FreshWhy(t.Context(), item)
	noErr(t, err)

	var got []string

	for k := range steps {
		if steps[k].Step == step && len(got) < len(want) {
			got = append(got, why[steps[k].ID])
		}
	}

	if !slices.Equal(got, want) {
		t.Errorf("%s rounds recorded %q, want %q", step, got, want)
	}
}

func TestPartRoundsResume(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		spoil int
		why   string
	}{
		{"under the TTL", spoilNone, ""},
		{"past the TTL", spoilTTL, "ttl"},
		{"past context_save", spoilFull, "context_save"},
		{"model changed", spoilModel, "model"},
	} {
		resumed := c.spoil == spoilNone

		t.Run("code/"+c.name, func(t *testing.T) {
			t.Parallel()

			r, f, id := reviewedPart(t, tracker.StepCode, c.spoil, 2)
			wantRound(t, f, tracker.RoleCoder, 1, resumed)
			wantWhy(t, r, id, tracker.StepCode, "no_previous", c.why)
		})
		t.Run("review/"+c.name, func(t *testing.T) {
			t.Parallel()

			r, f, id := reviewedPart(t, tracker.StepReview, c.spoil, 2)
			wantRound(t, f, tracker.RoleReviewer, 1, resumed)
			wantWhy(t, r, id, tracker.StepReview, "no_previous", c.why)
		})
		t.Run("plan/"+c.name, func(t *testing.T) {
			t.Parallel()

			r, f, id := replannedPart(t, c.spoil)
			wantRound(t, f, tracker.RoleArchitect, 1, resumed)
			wantWhy(t, r, id, tracker.StepPlan, "no_previous", c.why)
		})
	}

	t.Run("review/not isolated", func(t *testing.T) {
		t.Parallel()

		r, f, id := reviewedPart(t, tracker.StepReview, spoilDelta, 2)
		wantRound(t, f, tracker.RoleReviewer, 1, false)
		wantWhy(t, r, id, tracker.StepReview, "no_previous", "not_isolated")
	})
	t.Run("review/last round", func(t *testing.T) {
		t.Parallel()

		r, f, id := reviewedPart(t, tracker.StepReview, spoilNone, 3)
		wantRound(t, f, tracker.RoleReviewer, 1, true)
		wantRound(t, f, tracker.RoleReviewer, 2, false)
		wantWhy(t, r, id, tracker.StepReview, "no_previous", "", "last_round")
	})
}
