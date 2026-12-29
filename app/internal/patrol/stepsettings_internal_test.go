package patrol

import (
	"os"
	"testing"
	"testing/fstest"

	"patrol/internal/gate"
	"patrol/internal/issueflow"
	"patrol/internal/reviews"
	"patrol/internal/roles"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

func TestLaneRulesAreTheGates(t *testing.T) {
	t.Parallel()

	var c issueflow.Config

	(&Patrol{gate: &gate.Config{Protected: []string{".gitlab-ci.yml"}}}).laneRules(&c)

	for rel, want := range map[string]bool{".gitlab-ci.yml": true, ".claude/agents/coder.md": true, "app/main.go": false} {
		if got := c.LaneHeld(rel); got != want {
			t.Errorf("LaneHeld(%q) = %t, want %t", rel, got, want)
		}
	}

	if c.UnlistedCalls == nil {
		t.Error("the loop's runner has no UnlistedCalls")
	}
}

func TestStepSettingsComeFromResolve(t *testing.T) {
	t.Parallel()

	p := cleanPatrol(t)
	p.reviews = reviews.New(p.paths, nil)
	r := p.newRunner()

	settings := fstest.MapFS{}

	for _, name := range []string{".claude/settings.json", ".claude/worker/settings.json"} {
		data, err := os.ReadFile("../../../" + name)
		noErrT(t, err)

		settings[name] = &fstest.MapFile{Data: data}
	}

	noErrT(t, os.CopyFS(p.paths.Root, settings))

	for _, i := range []*tracker.Item{
		{ID: 7, Kind: tracker.KindIssue}, {ID: 8, Kind: tracker.KindPart, Repo: "g/svc", Task: "K-1", Branch: "k-1"},
		{ID: 9, Kind: tracker.KindReview, Repo: "g/svc", MR: "https://h/g/svc/-/merge_requests/5"},
	} {
		co, part := r.Checkout(i.Kind), i.Kind == tracker.KindPart

		for _, role := range []string{tracker.RoleArchitect, tracker.RoleCoder, tracker.RoleReviewer} {
			got, gerr := co.Settings(role, i.ID)
			noErrT(t, gerr)

			spec := &session.LaunchSpec{Role: role, Kind: roles.Step, Item: i.ID, Worker: part}
			if part {
				spec.Item = 0
			}

			want, werr := p.sessions.Resolve(spec)
			noErrT(t, werr)

			if got == "" || got != want.Settings {
				t.Errorf("%s step of a %s runs on settings\n%s\nwant\n%s", role, i.Kind, got, want.Settings)
			}
		}

		cwd := co.Dir(i)
		if i.Kind == tracker.KindIssue {
			cwd = p.paths.Root
		}

		if got := co.Cwd(i); got != cwd || got == "" {
			t.Errorf("a %s's step runs in %q, want %q", i.Kind, got, cwd)
		}
	}
}
