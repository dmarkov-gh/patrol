package issueflow

import (
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/tracker"
)

func TestPairsNewView(t *testing.T) {
	t.Parallel()

	const (
		mockup = "mockup-done-when-1-390.png"
		result = "result-done-when-1-390.png"
	)

	view := func(text string) *tracker.Groom {
		g := groomed("ui/src/a.tsx").Groom
		g.DoneWhen = []tracker.DoneLine{{Text: text, By: tracker.ByPage, Route: "#/a", See: "it", New: true}}

		return g
	}

	for _, c := range []struct {
		name  string
		drawn bool
		now   *tracker.Groom
		want  []string
	}{
		{"mockup and result", true, nil, []string{mockup, result}},
		{"no mockup", false, nil, []string{result}},
		{"the number names another line now", true, view("another"), []string{result}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()
			step := steppedClock(r)
			id := fileBug(t, r, "row")

			noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, view("shows")))
			noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
			step()

			if c.drawn {
				st, err := r.t.StartStep(ctx, id, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
				noErr(t, err)
				put(t, filepath.Join(r.ShotsDir(&st), mockup), "drawn")
				_, err = r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
				noErr(t, err)
				step()
			}

			if c.now != nil {
				noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateGroomed, tracker.Waiting{}))
				noErr(t, r.t.PutGroom(ctx, id, tracker.RoleLead, c.now))
				noErr(t, r.t.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
			}

			file := filepath.Join(t.TempDir(), "preview-diff.txt")
			put(t, filepath.Join(PairsDir(file), result), "drawn")
			noErr(t, WritePairs(file, &PairReport{Shots: []string{result}}))
			noErr(t, r.t.SaveSweep(ctx, id, &tracker.StoredSweep{Tree: "t", File: file}))

			st, err := r.t.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{})
			noErr(t, err)

			// The end of a step a kill cut is applied again.
			for range 2 {
				end := &tracker.End{}
				r.addPairs(ctx, &st, end, "t")

				if end.Output.ShotsNote != "" {
					t.Errorf("a note beside the result: %q", end.Output.ShotsNote)
				}
			}

			arts, err := r.t.Artifacts(ctx, id)
			noErr(t, err)

			var got []string

			for _, a := range arts {
				if a.Step == st.ID && filepath.Dir(a.Path) != PairsDir(file) {
					got = append(got, filepath.Base(a.Path))
				}
			}

			slices.Sort(got)

			if !slices.Equal(got, c.want) {
				t.Errorf("shots = %q, want %q", got, c.want)
			}
		})
	}
}

func TestPairsNote(t *testing.T) {
	t.Parallel()

	shots := []string{"before-a-390.png", "after-a-390.png"}
	failed := []string{"#/a 390: x", "#/a 1280: x", "#/b 390: x"}

	for _, c := range []struct {
		name string
		rep  *PairReport
		own  bool
		want string
	}{
		{"pairs", &PairReport{Shots: shots, Failed: failed, Clicks: 1}, false, ""},
		{"views left", &PairReport{Shots: shots, Left: 4}, false, "4 more views differ, not shot"},
		{"no sweep", nil, false, noShots + "the comparison with main did not run"},
		{"failed", &PairReport{Failed: failed, Clicks: 1}, false, noShots + "2 views could not be shot"},
		{"equal, views left", &PairReport{Same: 8, Left: 1, Clicks: 1}, false, noShots + "the views shot look the same, 1 more differs"},
		{"equal, routes unread", &PairReport{Same: 2, Unread: 3, Clicks: 1}, false, noShots + "3 views could not be compared with main"},
		{"clicks", &PairReport{Clicks: 1, Same: 1}, false, noShots + "the changed states open only by clicks"},
		{"equal", &PairReport{Same: 2}, false, noShots + "main and the change draw the same pages"},
		{"beside the designer's shots", &PairReport{}, true, noPairs + "main and the change draw the same pages"},
	} {
		if got := pairsNote(c.rep, c.own); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
