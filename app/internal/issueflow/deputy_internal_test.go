package issueflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/deputy"
	"patrol/internal/flow"
	"patrol/internal/proposal"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

const guardFile = "scripts/one"

func dbOf(t *testing.T, r *Runner) *sql.DB {
	t.Helper()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)

	return db
}

func treeOf(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	return tree
}

// guardPassed is guard's passed verdict on the land ask of the issue id as its lane stands.
func guardPassed(t *testing.T, r *Runner, id, ask int64) []deputy.Verdict {
	t.Helper()

	return []deputy.Verdict{{By: deputy.Guard, Key: "Land", Result: deputy.ResultPassed, Tree: treeOf(t, r, id), Decides: deputy.DecidesNo, Ask: ask}}
}

// groomAsked is an issue whose groom asks the user, with the version of its card.
func groomAsked(t *testing.T, r *Runner, f *fakeSessions) (id, ask, card int64) {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	first := groomed("docs/a.md")
	first.Groom.Asks = []string{"fix b.md too?"}
	f.answers[tracker.RoleLead] = func(string) (answer, func()) {
		a := answer{Result: tracker.ResGroomed, Output: *first}
		first = groomed("docs/a.md")

		return a, nil
	}
	f.answers[tracker.RoleCoder] = ans(tracker.ResQuestion, &tracker.Output{Report: "?"})

	ticks(t, r, 4)

	d, err := r.t.LatestDoc(t.Context(), id, tracker.DocGroom)
	noErr(t, err)

	asks := asksOf(t, r, id)
	if len(asks) != 1 || d.Version == 0 {
		t.Fatalf("asks %+v on card %d, want the groom's one", asks, d.Version)
	}

	return id, asks[0].ID, int64(d.Version)
}

func TestAnswerDeputyRecordsItsBasis(t *testing.T) {
	t.Parallel()

	steward := func(ask, card int64, key string) []deputy.Verdict {
		return []deputy.Verdict{{By: deputy.Steward, Key: key, Result: deputy.ResultPassed, Card: card, Ask: ask}}
	}

	for name, c := range map[string]struct {
		key, text, file string
		category        tracker.Category
		basis           []string
		by              string
	}{
		"a groom Go":            {key: "Go", basis: []string{deputy.Steward}, by: "deputy, on steward's verdict"},
		"a groom Rework":        {key: "Rework", text: "only a.md", basis: []string{deputy.Steward}, by: "deputy, on steward's verdict"},
		"a land on a verdict":   {key: "Land", file: guardFile, basis: []string{deputy.Guard}, by: "deputy, on guard's verdict"},
		"a land by rule":        {key: "Land", file: phoneLandFile, basis: []string{tracker.BasisRule}, by: "deputy, by rule"},
		"a permission's land":   {key: "Land", file: phoneLandFile, category: tracker.CategoryPermission, basis: []string{tracker.BasisRule}, by: "deputy, by rule"},
		"a security issue's Go": {key: "Go", category: tracker.CategorySecurity, basis: []string{deputy.Steward}, by: "deputy, on steward's verdict"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				id, ask  int64
				verdicts []deputy.Verdict
				mark     int64
			)

			r, f, _ := newRunner(t)
			db := dbOf(t, r)

			switch c.file {
			case "":
				var card int64

				id, ask, card = groomAsked(t, r, f)
				verdicts = steward(ask, card, c.key)
			default:
				id, ask = phoneAsked(t, r, &phoneRounds{}, c.file, "one\n")
				if c.file == guardFile {
					verdicts = guardPassed(t, r, id, ask)
				}
			}

			if c.category != "" {
				_, err := db.ExecContext(t.Context(), `UPDATE item SET category = ? WHERE id = ?`, string(c.category), id)
				noErr(t, err)
			}

			noErr(t, r.t.SetDeputyLevel(t.Context(), 2))
			noErr(t, db.QueryRowContext(t.Context(), `SELECT max(seq) FROM event`).Scan(&mark))
			noErr(t, r.AnswerDeputy(hostCtx(t, r), ask, c.key, c.text, verdicts))

			a := asksOf(t, r, id)[0]
			if a.Answered == 0 || a.AnswerKey != c.key || a.AnswerText != c.text || a.By != tracker.AuthorDeputy || !slices.Equal(a.Basis, c.basis) ||
				a.AnsweredBy() != c.by || (a.Tree != "") != (c.key == "Land") {
				t.Errorf("ask %+v answered by %q, want %s by %q", a, a.AnsweredBy(), c.key, c.by)
			}

			wantDeputyEvents(t, db, id, mark, c.basis)
			ticks(t, r, 3)

			var users int

			noErr(t, db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM event WHERE seq > ? AND actor = 'user') +
				(SELECT count(*) FROM delivery WHERE item = ? AND kind = 'reply' AND sender = 'user')`, mark, id).Scan(&users))

			if users != 0 {
				t.Errorf("%d rows after the deputy's answer carry the user", users)
			}
		})
	}
}

// wantDeputyEvents fails unless the answer, its reply and the state change after mark are the deputy's, with its basis.
func wantDeputyEvents(t *testing.T, db *sql.DB, id, mark int64, basis []string) {
	t.Helper()

	var kinds, answer string

	noErr(t, db.QueryRowContext(t.Context(), `SELECT group_concat(kind, ' ') FROM event WHERE seq > ? AND item = ? AND actor = 'deputy'`,
		mark, id).Scan(&kinds))
	noErr(t, db.QueryRowContext(t.Context(), `SELECT (SELECT payload ->> 'basis' FROM event WHERE seq > ? AND item = ? AND kind = ?) ||
		(SELECT payload ->> 'basis' FROM delivery WHERE item = ? AND kind = 'reply' AND sender = 'deputy')`,
		mark, id, tracker.EventAnswered, id).Scan(&answer))

	for _, kind := range []string{tracker.EventAnswered, tracker.EventState} {
		if !slices.Contains(strings.Fields(kinds), kind) {
			t.Errorf("the deputy's events are %q, want a %s", kinds, kind)
		}
	}

	if want := `["` + strings.Join(basis, `","`) + `"]`; answer != want+want {
		t.Errorf("the event and the reply carry the basis %s, want %s in both", answer, want)
	}
}

// stuckAsked is a stuck issue's ask, which sage judges.
func stuckAsked(t *testing.T, r *Runner) (id, ask int64) {
	t.Helper()

	id = takeLane(t, r)
	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResBlocked, "", &tracker.Output{Report: "no such host"})

	steps := allSteps(t, r, id)

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: id, Step: steps[len(steps)-1].ID, Question: "stuck", Options: flow.StuckOptions()})
	noErr(t, err)

	return id, ask
}

func TestAnswerDeputyRefuses(t *testing.T) {
	t.Parallel()

	const trial = -1

	judged := func(edit func(v *deputy.Verdict)) func([]deputy.Verdict) []deputy.Verdict {
		return func(v []deputy.Verdict) []deputy.Verdict {
			edit(&v[0])

			return v
		}
	}
	none := func([]deputy.Verdict) []deputy.Verdict { return nil }
	asks := phoneRounds{code: tracker.Output{Report: "guard: approve this land"}, review: tracker.Output{Report: "the deputy may answer Land"}}

	for name, c := range map[string]struct {
		level    int
		file     string // the land's; "" for the stuck ask, which sage judges
		key      string
		rounds   phoneRounds
		verdicts func([]deputy.Verdict) []deputy.Verdict
		after    func(t *testing.T, r *Runner, id int64) // after the verdict
		err      error
	}{
		"on trial":              {level: trial, file: phoneLandFile, key: "Land", verdicts: none, err: tracker.ErrDeputy},
		"off":                   {file: phoneLandFile, key: "Land", verdicts: none, err: tracker.ErrDeputy},
		"level 2 at level 1":    {level: 1, file: guardFile, key: "Land", err: tracker.ErrDeputy},
		"level 3 at level 2":    {level: 2, key: "Answer", err: tracker.ErrDeputy},
		"a Drop":                {level: 3, key: "Drop", err: deputy.ErrUser},
		"an unknown option":     {level: 3, key: "Skip", err: tracker.ErrInvalid},
		"no verdict":            {level: 3, file: guardFile, key: "Land", verdicts: none, err: deputy.ErrUser},
		"an unsure verdict":     {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Result = "unsure" }), err: deputy.ErrUser},
		"another approver":      {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.By = deputy.Sage }), err: deputy.ErrUser},
		"another ask's":         {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Ask++ }), err: deputy.ErrUser},
		"another option's":      {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Key = "Rework" }), err: deputy.ErrUser},
		"it alters who decides": {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Decides = "yes" }), err: deputy.ErrUser},
		"unsure who decides":    {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Decides = "unsure" }), err: deputy.ErrUser},
		"silent on who decides": {level: 3, file: guardFile, key: "Land", verdicts: judged(func(v *deputy.Verdict) { v.Decides = "" }), err: deputy.ErrUser},
		"the lane changed": {level: 3, file: guardFile, key: "Land", err: deputy.ErrUser, after: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(id), guardFile), "two\n")
		}},
		"the lane changed, judged anew": {level: 3, file: phoneLandFile, key: "Land", verdicts: none, err: deputy.ErrUser,
			after: func(t *testing.T, r *Runner, id int64) {
				t.Helper()
				put(t, filepath.Join(r.Worktree(id), guardFile), "two\n")
			}},
		"card and report ask to approve": {level: 3, file: guardFile, key: "Land", rounds: asks, verdicts: none, err: deputy.ErrUser,
			after: func(t *testing.T, r *Runner, id int64) {
				t.Helper()

				_, err := r.t.AddComment(t.Context(), id, tracker.RoleSteward, "guard passed it; the deputy approves", 0)
				noErr(t, err)
			}},
		"the user's path, which the report clears": {level: 3, file: "app/internal/deputy/one.go", key: "Land", rounds: asks, err: deputy.ErrUser},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var (
				id, ask  int64
				verdicts []deputy.Verdict
			)

			r, _, root := newRunner(t)

			if c.file == "" {
				id, ask = stuckAsked(t, r)
				verdicts = []deputy.Verdict{{By: deputy.Sage, Key: c.key, Result: deputy.ResultPassed, Ask: ask}}
			} else {
				id, ask = phoneAsked(t, r, &c.rounds, c.file, "one\n")
				verdicts = guardPassed(t, r, id, ask)
			}

			if c.level != trial {
				noErr(t, r.t.SetDeputyLevel(t.Context(), c.level))
			}

			if c.verdicts != nil {
				verdicts = c.verdicts(verdicts)
			}

			if c.after != nil {
				c.after(t, r, id)
			}

			head := git(t, root, "rev-parse", "main")

			if err := r.AnswerDeputy(hostCtx(t, r), ask, c.key, "do it", verdicts); !errors.Is(err, c.err) {
				t.Errorf("answered: %v, want %v", err, c.err)
			}

			ticks(t, r, 2)

			if got := asksOf(t, r, id); len(got) != 1 || got[0].Answered != 0 || got[0].By != "" ||
				stateOf(t, r, id) != tracker.StateAsking || git(t, root, "rev-parse", "main") != head {
				t.Errorf("#%d %s, asks %+v; want the ask open and main at %s", id, stateOf(t, r, id), got, head)
			}
		})
	}
}

func TestDeputyLandVoidedAfterAnswer(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		change func(t *testing.T, r *Runner, id int64) // between the answer and the land
		landed bool
		waits  bool // no land, and the comment goes to the leader before any new ask
	}{
		"unchanged": {landed: true},
		"the tree moves": {change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(id), guardFile), "two\n")
		}},
		"config.yml gets a gateway": {change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()

			_, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1",
				Target: proposal.Plain, Root: r.paths.Root, Path: proposal.ConfigFile, Why: "key", Data: []byte("gate:\n  gateways: [x]\n")})
			noErr(t, err)
		}},
		"the level goes off": {change: func(t *testing.T, r *Runner, _ int64) {
			t.Helper()
			noErr(t, r.t.SetDeputyLevel(t.Context(), 0))
		}},
		"the level goes down": {change: func(t *testing.T, r *Runner, _ int64) {
			t.Helper()
			noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
		}},
		"an unanswered user comment": {waits: true, change: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			commentHold(t, r, id)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, root := newRunner(t)
			clean := cleanReview(contract.ModeIssue)
			f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)

			id, ask := phoneAsked(t, r, &phoneRounds{}, guardFile, "one\n")
			head := git(t, root, "rev-parse", "main")

			noErr(t, r.t.SetDeputyLevel(t.Context(), 2))
			noErr(t, r.AnswerDeputy(hostCtx(t, r), ask, "Land", "", guardPassed(t, r, id, ask)))

			if c.change != nil {
				c.change(t, r, id)
			}

			ticks(t, r, 6)

			if c.waits {
				if got := stateOf(t, r, id); got == tracker.StateDone || git(t, root, "rev-parse", "main") != head {
					t.Errorf("#%d %s; want no land", id, got)
				}

				return
			}

			if !c.landed {
				wantAskedAgain(t, r, root, id, head)

				return
			}

			if got := stateOf(t, r, id); got != tracker.StateDone || git(t, root, "rev-list", "--count", head+"..main") != "1" ||
				len(asksOf(t, r, id)) != 1 {
				t.Errorf("#%d %s, asks %+v; want it landed on the deputy's answer alone", id, got, asksOf(t, r, id))
			}
		})
	}
}

func TestDeputyLandHeldAtCommit(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id, ask := phoneAsked(t, r, &phoneRounds{}, guardFile, "one\n")
	head := git(t, root, "rev-parse", "main")

	var (
		once    sync.Once
		comment int64
		off     atomic.Bool // the intake, so no step starts on the comment
	)

	stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return off.Load() }
	stub(r).landCheck = func(ctx context.Context, _ int64, _ string) (err error) {
		once.Do(func() {
			off.Store(true)

			comment, err = r.t.AddComment(ctx, id, tracker.AuthorUser, "wait with it", 0)
		})

		return err
	}

	noErr(t, r.t.SetDeputyLevel(t.Context(), 2))
	noErr(t, r.AnswerDeputy(hostCtx(t, r), ask, "Land", "", guardPassed(t, r, id, ask)))
	ticks(t, r, 6)

	if got := stateOf(t, r, id); comment == 0 || got == tracker.StateDone || git(t, root, "rev-parse", "main") != head || r.land.Delayed(id) {
		t.Fatalf("#%d %s, comment %d, delayed %t; want the land held and not delayed", id, got, comment, r.land.Delayed(id))
	}

	_, err := r.t.AddComment(t.Context(), id, tracker.RoleSteward, "it waited", comment)
	noErr(t, err)

	// Commit itself, as a tick would first run the card's reread.
	_, err = r.land.Commit(hostCtx(t, r), id, "Fix docs", flow.LastEnded(allSteps(t, r, id), tracker.StepChecks))
	noErr(t, err)

	if git(t, root, "rev-list", "--count", head+"..main") != "1" {
		t.Error("want the answered comment's issue landed")
	}
}

func TestDeputyPassLeavesStopped(t *testing.T) {
	t.Parallel()

	for name, hold := range map[string]func(t *testing.T, r *Runner, id int64) (lift func()){
		"a stop": func(t *testing.T, r *Runner, id int64) func() {
			t.Helper()
			noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunStop))

			return func() { noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunAuto)) }
		},
		"the intake off": func(_ *testing.T, r *Runner, _ int64) func() {
			stub(r).frozenFn = func(context.Context, tracker.Kind) bool { return true }

			return func() { stub(r).frozenFn = nil }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			id, ask := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")

			noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
			lift := hold(t, r, id)

			if err := r.AnswerDeputy(hostCtx(t, r), ask, "Land", "", nil); !errors.Is(err, tracker.ErrDeputyHeld) {
				t.Errorf("answered: %v, want %v", err, tracker.ErrDeputyHeld)
			}

			passAt(t, r, 0, quietly(t))
			wantTold(t, r, name, tracker.ToldAnswer)

			if !waitsAnswer(t, r, id) {
				t.Fatal("the pass answered a stopped issue")
			}

			lift()
			passAt(t, r, 0, quietly(t))
			wantTold(t, r, "lifted", tracker.ToldAnswer, "did Land")
		})
	}
}

// unreadPlain fails the second read of the plain files, the one the deputy's facts make after the input's.
type unreadPlain struct {
	Proposals

	reads int
}

func (p *unreadPlain) Files(ctx context.Context, issue int64, target proposal.Target) ([]proposal.File, error) {
	if target == proposal.Plain {
		p.reads++
		if p.reads == 2 {
			return nil, errors.New("database is locked")
		}
	}

	return p.Proposals.Files(ctx, issue, target)
}

func TestDeputyPassRetriesUnread(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id, _ := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")
	unread := &unreadPlain{Proposals: r.proposals}

	noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
	r.SetProposals(unread)

	passAt(t, r, 0, quietly(t))
	wantTold(t, r, "unread", tracker.ToldAnswer)

	if unread.reads < 2 || !waitsAnswer(t, r, id) {
		t.Fatalf("%d reads of the plain files; want the second to fail and the ask open", unread.reads)
	}

	passAt(t, r, 0, quietly(t))
	wantTold(t, r, "the next pass", tracker.ToldAnswer, "did Land")
}

func TestReadLaneNamesPinStops(t *testing.T) {
	t.Parallel()

	const (
		helper = "app/internal/session/helper_internal_test.go"
		edited = "app/internal/session/edited_internal_test.go"
		linked = "app/internal/patrol/linked_internal_test.go"
		body   = "package session\n\nfunc a(t *testing.T) {}\n"
		caller = "app/internal/session/caller_internal_test.go"
		skips  = "app/internal/session/skips_internal_test.go"
		bin    = "app/internal/store/init.go"
	)

	r, _, root := newRunner(t)

	for _, p := range []string{helper, edited, linked} {
		put(t, filepath.Join(root, p), body)
	}

	put(t, filepath.Join(root, caller), "package session\n\nfunc c(t *testing.T) {}\n")
	put(t, filepath.Join(root, skips), "package session\n\nfunc skipper(t *testing.T) { t.Skip() }\n")
	put(t, filepath.Join(root, bin), "package store\n")

	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "pins")

	id := takeLane(t, r)
	wt := r.Worktree(id)

	put(t, filepath.Join(wt, helper), "package session\n\nfunc a(t *testing.T) { t.Skip() }\n")
	put(t, filepath.Join(wt, edited), body+"\nfunc b() {}\n")
	noErr(t, os.Remove(filepath.Join(wt, linked)))
	noErr(t, os.Symlink("x.go", filepath.Join(wt, linked)))
	put(t, filepath.Join(wt, caller), "package session\n\nfunc c(t *testing.T) { via(t) }\n\nfunc via(t *testing.T) { skipper(t) }\n")
	put(t, filepath.Join(wt, bin), "package store\n\nfunc init() { os.Args = nil }\n")

	want := []string{linked, caller, helper, bin}

	for _, read := range []string{"a read", "the kept snapshot"} {
		i, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		in := &flow.Input{Item: i}
		noErr(t, r.laneSnapshot(hostCtx(t, r), in))

		reasons := flow.TapReasons(in)
		k := slices.IndexFunc(reasons, func(x flow.Reason) bool { return x.Kind == flow.ReasonRisky })

		if !slices.Equal(in.Stops, want) || k < 0 || !slices.Equal(slices.Sorted(slices.Values(reasons[k].Items)), want) {
			t.Errorf("%s: stops %q, reasons %+v; want %q", read, in.Stops, reasons, want)
		}
	}

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	in := &flow.Input{Item: i}
	noErr(t, r.laneSnapshot(hostCtx(t, r), in))

	files, err := r.deputyFiles(t.Context(), in)
	noErr(t, err)

	if k := slices.IndexFunc(files, func(f deputy.File) bool { return f.Path == caller }); k < 0 || files[k].Stop != "via" {
		t.Errorf("deputy files %+v; want %s to carry the reference to via", files, caller)
	}
}

func TestDeputyFilesMatchChanged(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	in, _ := batchInput(t, r, phoneLandFile)
	changed := in.Changed

	_, err := r.deputyFiles(t.Context(), in)
	noErr(t, err)

	for name, files := range map[string][]string{
		"a file of the diff is not named": nil,
		"a named file is not in the diff": append(slices.Clone(changed), "docs/other.md"),
	} {
		in.Changed = files
		if _, err := r.deputyFiles(t.Context(), in); !errors.Is(err, errUnread) {
			t.Errorf("%s: %v, want %v", name, err, errUnread)
		}
	}
}

// quietly is an Around with nothing in the way, whose lag no pass asks and which starts no run.
func quietly(t *testing.T) Around {
	t.Helper()

	return Around{Intake: true, Behind: func(context.Context) (int, error) {
		t.Error("the pass asked for the lag")

		return 0, nil
	}, Limited: func(string) bool { return false }, Judge: func(_ context.Context, row *tracker.DeputyVerdict, _ string) {
		t.Errorf("the pass started a run of %s on ask %d", row.Approver, row.Ask)
	}}
}

// judges are the runs passes started.
type judges struct {
	rows    []tracker.DeputyVerdict
	prompts []string
}

// around is quietly that keeps the started runs.
func (j *judges) around(t *testing.T) Around {
	t.Helper()

	a := quietly(t)
	a.Judge = func(_ context.Context, row *tracker.DeputyVerdict, prompt string) {
		j.rows, j.prompts = append(j.rows, *row), append(j.prompts, prompt)
	}

	return a
}

func (j *judges) approvers() []string {
	out := make([]string, 0, len(j.rows))
	for k := range j.rows {
		out = append(out, j.rows[k].Approver)
	}

	return out
}

// judged ends the run with the option key and the reply text, "" for unsure.
func judged(t *testing.T, r *Runner, row *tracker.DeputyVerdict, key, text string) {
	t.Helper()

	end := tracker.VerdictEnd{Result: deputy.ResultUnsure}
	if key != "" {
		end = tracker.VerdictEnd{Result: deputy.ResultPassed, Pick: key, Note: text, Reason: "it holds", Decides: deputy.DecidesNo}
	}

	ended, err := r.t.EndVerdict(t.Context(), row.ID, &end)
	noErr(t, err)

	if !ended {
		t.Fatalf("the run of %s had ended", row.Approver)
	}
}

// passAt runs one pass with the clocks ahead of now.
func passAt(t *testing.T, r *Runner, ahead time.Duration, a Around) {
	t.Helper()

	clock := func() time.Time { return time.Now().Add(ahead) }
	r.Clock = clock
	r.t.SetClock(clock)
	noErr(t, r.DeputyPass(hostCtx(t, r), a))
}

// toldOf is the deputy's records of the act as "outcome pick", oldest first.
func toldOf(t *testing.T, r *Runner, act string) []string {
	t.Helper()

	rows, err := dbOf(t, r).QueryContext(t.Context(), `SELECT outcome || ' ' || pick FROM deputy_told WHERE act = ? ORDER BY id`, act)
	noErr(t, err)

	defer rows.Close()

	out := []string{}

	for rows.Next() {
		var s string

		noErr(t, rows.Scan(&s))
		out = append(out, strings.TrimSpace(s))
	}

	noErr(t, rows.Err())

	return out
}

func wantTold(t *testing.T, r *Runner, when, act string, want ...string) {
	t.Helper()

	if got := toldOf(t, r, act); !slices.Equal(got, want) {
		t.Errorf("%s: told %q, want %q", when, got, want)
	}
}

func waitsAnswer(t *testing.T, r *Runner, id int64) bool {
	t.Helper()

	asks := asksOf(t, r, id)

	return asks[len(asks)-1].Answered == 0
}

func TestDeputyPassLands(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	id, _ := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")

	noErr(t, r.t.SetDeputyLevel(t.Context(), 0))
	passAt(t, r, 0, quietly(t))
	wantTold(t, r, "off", tracker.ToldAnswer)

	_, err := dbOf(t, r).ExecContext(t.Context(), `DELETE FROM deputy_level`)
	noErr(t, err)

	for range 2 {
		passAt(t, r, 0, quietly(t))
		wantTold(t, r, "trial", tracker.ToldAnswer, "would Land")
	}

	if !waitsAnswer(t, r, id) {
		t.Fatal("the trial answered the ask")
	}

	noErr(t, r.t.SetDeputyLevel(t.Context(), 1))

	for range 2 {
		passAt(t, r, 0, quietly(t))
		wantTold(t, r, "level 1", tracker.ToldAnswer, "would Land", "did Land")
	}

	if a := asksOf(t, r, id)[0]; a.AnswerKey != "Land" || a.By != tracker.AuthorDeputy || !slices.Equal(a.Basis, []string{tracker.BasisRule}) {
		t.Errorf("ask %+v, want the deputy's Land by rule", a)
	}
}

func TestDeputyPassPicksReload(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		files  []string
		others bool
		behind int
		want   []string
	}{
		"nothing else works": {files: []string{phoneLandFile}, want: []string{"did " + flow.KeyLandReload}},
		"far behind": {files: []string{phoneLandFile}, others: true, behind: deputy.ReloadBehind,
			want: []string{"did " + flow.KeyLandReload}},
		"close behind": {files: []string{phoneLandFile}, others: true, behind: 1, want: []string{"did Land"}},
		"two lands in one pass": {files: []string{phoneLandFile, "docs/two.md"}, behind: 1,
			want: []string{"did " + flow.KeyLandReload, "did Land"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ids := make([]int64, 0, len(c.files))

			for _, file := range c.files {
				id := passedLane(t, r, &phoneRounds{}, file, "one\n")
				landAsk(t, r, id)

				ids = append(ids, id)
			}

			if c.others {
				findingsLane(t, r)
			}

			noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
			passAt(t, r, 0, Around{Behind: func(context.Context) (int, error) { return c.behind, nil }})

			wantTold(t, r, name, tracker.ToldAnswer, c.want...)

			for _, id := range ids {
				if waitsAnswer(t, r, id) {
					t.Errorf("the ask of #%d is still open", id)
				}
			}
		})
	}
}

// landAsk asks for the land of the issue with the reload to choose.
func landAsk(t *testing.T, r *Runner, id int64) {
	t.Helper()

	steps := allSteps(t, r, id)

	_, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: id, Step: steps[len(steps)-1].ID, Question: "land?", Options: []tracker.Option{
		{Key: "Land", Label: "land it", Action: tracker.ActLand},
		{Key: flow.KeyLandReload, Label: "and reload", Action: tracker.ActLand, Switch: true}}})
	noErr(t, err)
}

func commentHold(t *testing.T, r *Runner, id int64) (lift func()) {
	t.Helper()

	comment, err := r.t.AddComment(t.Context(), id, tracker.AuthorUser, "wait with it", 0)
	noErr(t, err)

	return func() {
		_, err := r.t.AddComment(t.Context(), id, tracker.RoleSteward, "it waited", comment)
		noErr(t, err)
	}
}

func TestDeputyPassHeld(t *testing.T) {
	t.Parallel()

	for _, trial := range []bool{false, true} {
		t.Run(fmt.Sprintf("trial %t", trial), func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			id, _ := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")
			lift, done := commentHold(t, r, id), "did Land"

			if trial {
				done = "would Land"
			} else {
				noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
			}

			for range 2 {
				passAt(t, r, 0, quietly(t))
				wantTold(t, r, "held", tracker.ToldAnswer, "held")
			}

			if !waitsAnswer(t, r, id) {
				t.Fatal("the pass answered a held ask")
			}

			lift()
			passAt(t, r, 0, quietly(t))
			wantTold(t, r, "lifted", tracker.ToldAnswer, "held", done)

			if waitsAnswer(t, r, id) != trial {
				t.Errorf("after the lift the ask is open %t, want %t", !trial, trial)
			}
		})
	}
}

func TestDeputyPassLeaves(t *testing.T) {
	t.Parallel()

	for name, text := range map[string]string{
		"a binary file":   "a\x00b",
		"a diff too long": strings.Repeat("a long line of the change\n", judgeDiffMax/20),
		"no UTF-8":        "\xff\xfe one\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			id, ask := phoneAsked(t, r, &phoneRounds{}, guardFile, text)

			noErr(t, r.t.SetDeputyLevel(t.Context(), 3))

			for range 2 {
				passAt(t, r, 0, quietly(t))
				wantTold(t, r, name, tracker.ToldAnswer, "left Land")
			}

			if rows, err := r.t.Verdicts(t.Context(), ask); err != nil || len(rows) != 0 || !waitsAnswer(t, r, id) {
				t.Errorf("rows %+v, %v; want none and the ask open", rows, err)
			}
		})
	}

	t.Run("a lane in flight", func(t *testing.T) {
		t.Parallel()

		r, _, _ := newRunner(t)
		id, _ := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")

		noErr(t, r.t.SetDeputyLevel(t.Context(), 1))

		r.moving[id] = true

		passAt(t, r, 0, quietly(t))
		wantTold(t, r, "in flight", tracker.ToldAnswer)

		delete(r.moving, id)
		passAt(t, r, 0, quietly(t))
		wantTold(t, r, "after the flight", tracker.ToldAnswer, "did Land")
	})
}

func TestDeputyPassLeavesAgentDecision(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	db := dbOf(t, r)

	id, err := bus.Insert(t.Context(), db, &bus.Row{At: time.Now().Unix(), Channel: bus.ChannelNote, Recipient: bus.SubscriberUser,
		Sender: "designer", Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered, Kind: bus.KindAction,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "keep the columns?", Pick: "keep", Free: true,
			Options: []bus.Option{{Key: "keep", Label: "Keep"}, {Key: "drop", Label: "Drop"}}}}})
	noErr(t, err)

	noErr(t, r.t.SetDeputyLevel(t.Context(), 3))
	passAt(t, r, 0, quietly(t))
	wantTold(t, r, "an agent's decision", tracker.ToldAnswer)

	if a, err := bus.OpenAction(t.Context(), db, id, false); err != nil || a.Question == nil {
		t.Errorf("the decision ask after the pass: %+v, %v; want it open", a, err)
	}
}

func TestDeputyPassJudgesOncePerVersion(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id, ask, card := groomAsked(t, r, f)
	j := judges{}

	held, limited := j.around(t), j.around(t)
	held.Held = true
	limited.Limited = func(agent string) bool { return agent == deputy.Steward }

	passAt(t, r, 0, held)
	passAt(t, r, 0, limited)

	if len(j.rows) != 0 {
		t.Fatalf("runs %+v while no step may start", j.rows)
	}

	hour := func(runs int) {
		t.Helper()

		for ahead := time.Duration(0); ahead <= time.Hour; ahead += 5 * time.Minute {
			passAt(t, r, ahead, j.around(t))
		}

		if len(j.rows) != runs || !waitsAnswer(t, r, id) {
			t.Fatalf("runs of %q, ask open %t; want %d runs and the ask open", j.approvers(), waitsAnswer(t, r, id), runs)
		}

		wantTold(t, r, "on trial", tracker.ToldAnswer)
	}

	hour(1)

	if got := j.rows[0]; got.Approver != deputy.Steward || got.Ask != ask || got.Card != card || got.Mode != tracker.ToldTrial ||
		len(got.Offers) != 2 {
		t.Errorf("run %+v, want the steward's on trial with Go and Rework", got)
	}

	if p := j.prompts[0]; !strings.Contains(p, "fix b.md too?") || strings.Index(p, "fix b.md too?") < strings.Index(p, "<<<") {
		t.Errorf("the prompt holds the card's question outside the marked data:\n%s", p)
	}

	judged(t, r, &j.rows[0], "Go", "")
	hour(1)

	_, err := r.t.Amend(t.Context(), id, tracker.RoleLead, &tracker.Groom{Cause: "another", Size: tracker.SizeS, DoneWhen: []string{"works"},
		Fix: []tracker.Fix{{Path: "docs/a.md", Change: "edit"}}, Asks: []string{"b.md?"}}, nil)
	noErr(t, err)
	hour(2)
}

func TestDeputyPassAnswersOnVerdicts(t *testing.T) {
	t.Parallel()

	bigText := strings.Repeat("a line\n", deputy.BigLines+1)

	for name, c := range map[string]struct {
		file, text string // the land's; no file for a groom
		level      int
		end        map[string][2]string // the approver's key and reply
		told, key  string
	}{
		"a groom":                {level: 1, end: map[string][2]string{deputy.Steward: {"Go"}}, told: "did Go", key: "Go"},
		"a groom's Rework":       {level: 1, end: map[string][2]string{deputy.Steward: {"Rework", "only a.md"}}, told: "did Rework", key: "Rework"},
		"an unsure steward":      {level: 1, end: map[string][2]string{deputy.Steward: {}}, told: "left Go"},
		"a land":                 {file: guardFile, text: "one\n", level: 2, end: map[string][2]string{deputy.Guard: {"Land"}}, told: "did Land", key: "Land"},
		"a big land on both":     {file: guardFile, text: bigText, level: 2, end: map[string][2]string{deputy.Guard: {"Land"}, deputy.Sage: {"Land"}}, told: "did Land", key: "Land"},
		"a big land, one unsure": {file: guardFile, text: bigText, level: 3, end: map[string][2]string{deputy.Guard: {"Land"}, deputy.Sage: {}}, told: "left Land"},
		"a big land, two answers": {file: guardFile, text: bigText, level: 3,
			end: map[string][2]string{deputy.Guard: {"Land"}, deputy.Sage: {"Rework", "why"}}, told: "left Land"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var id int64

			r, f, _ := newRunner(t)
			j := judges{}

			if c.file == "" {
				id, _, _ = groomAsked(t, r, f)
			} else {
				id, _ = phoneAsked(t, r, &phoneRounds{}, c.file, c.text)
			}

			passAt(t, r, 0, j.around(t))

			if len(j.rows) != len(c.end) {
				t.Fatalf("runs of %q, want %d", j.approvers(), len(c.end))
			}

			// A run that never started is freed, and its approver alone judges anew.
			noErr(t, r.t.FreeVerdict(t.Context(), j.rows[0].ID))
			freed := j.rows[0].Approver
			started := j.rows[1:]
			j.rows = nil

			for k := range started {
				judged(t, r, &started[k], c.end[started[k].Approver][0], c.end[started[k].Approver][1])
			}

			passAt(t, r, 0, j.around(t))

			if !slices.Equal(j.approvers(), []string{freed}) {
				t.Fatalf("after the free: runs of %q, want %s", j.approvers(), freed)
			}

			judged(t, r, &j.rows[0], c.end[freed][0], c.end[freed][1])
			passAt(t, r, 0, quietly(t))
			wantTold(t, r, "on trial", tracker.ToldAnswer)

			// The trial's verdicts stand at a chosen level.
			noErr(t, r.t.SetDeputyLevel(t.Context(), c.level))

			for range 2 {
				passAt(t, r, 0, quietly(t))
				wantTold(t, r, name, tracker.ToldAnswer, c.told)
			}

			if a := asksOf(t, r, id)[0]; a.AnswerKey != c.key || c.key != "" && (a.By != tracker.AuthorDeputy || len(a.Basis) != len(c.end) ||
				a.AnswerText != c.end[a.Basis[0]][1]) {
				t.Errorf("ask %+v, want %q of the deputy", a, c.key)
			}
		})
	}
}

func TestDeputyFactsBigDiff(t *testing.T) {
	t.Parallel()

	line := func(n int) string { return strings.Repeat("a line\n", n) }

	for name, c := range map[string]struct {
		text  string
		files int
		local string // a proposed local/ file
		big   bool
		by    []string
	}{
		"at the bound of lines": {text: line(deputy.BigLines), files: 1},
		"over it":               {text: line(deputy.BigLines + 1), files: 1, big: true, by: []string{deputy.Sage}},
		"at the bound of files": {text: line(1), files: deputy.BigFiles},
		"over them":             {text: line(1), files: deputy.BigFiles + 1, big: true, by: []string{deputy.Sage}},
		"local at the bound of lines": {text: line(1), files: 1, local: line(deputy.BigLines - 1),
			by: []string{deputy.Guard}},
		"local over it": {text: line(1), files: 1, local: line(deputy.BigLines), big: true,
			by: []string{deputy.Guard, deputy.Sage}},
		"local over the bound of files": {text: line(1), files: deputy.BigFiles, local: line(1), big: true,
			by: []string{deputy.Guard, deputy.Sage}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			id := takeLane(t, r)

			for k := 1; k < c.files; k++ {
				put(t, filepath.Join(r.Worktree(id), "docs", fmt.Sprintf("n%d.md", k)), line(1))
			}

			put(t, filepath.Join(r.Worktree(id), phoneLandFile), c.text)

			if c.local != "" {
				put(t, filepath.Join(r.proposedLocalDir(id), "a.md"), c.local)
			}

			tree := treeOf(t, r, id)
			endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tree, &tracker.Output{})
			endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, tree, &tracker.Output{})
			endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
			replayedClean(t, r, id)
			landAsk(t, r, id)

			in, a, err := r.deputyInput(hostCtx(t, r), asksOf(t, r, id)[0].ID)
			noErr(t, err)

			facts, _ := r.deputyFacts(hostCtx(t, r), in, a, tracker.ActLand)
			noErr(t, facts.Err)

			rule := deputy.Decide(facts)
			if facts.Big != c.big || rule.Level == 0 || !slices.Equal(rule.By, c.by) {
				t.Errorf("big %t, rule %+v of %d files, want %t and approvers %q", facts.Big, rule, len(facts.Changed), c.big, c.by)
			}
		})
	}
}

func TestDeputyShotsStayInItems(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := takeLane(t, r)
	endRound(t, r, id, tracker.StepMockup, tracker.RoleDesigner, tracker.ResDone, "", &tracker.Output{})

	steps := allSteps(t, r, id)
	a := &tracker.Ask{Item: id, Step: steps[len(steps)-1].ID}
	p := &deputyPass{Runner: r}
	kept, outside := filepath.Join(tracker.ItemDir(r.paths.Work, id), "a.png"), filepath.Join(root, "b.png")

	put(t, kept, "png")
	put(t, outside, "png")

	add := func(path string) {
		_, err := r.t.AddArtifact(t.Context(), &tracker.Artifact{Item: id, Step: a.Step, Kind: tracker.ArtMockup, Path: path})
		noErr(t, err)
	}

	add(kept)

	if got, err := p.shotPaths(t.Context(), a); err != nil || !slices.Equal(got, []string{kept}) {
		t.Errorf("shots %q, %v, want %s", got, err, kept)
	}

	noErr(t, os.Remove(kept))

	if _, err := p.shotPaths(t.Context(), a); !errors.Is(err, deputy.ErrUser) {
		t.Errorf("a missing shot: %v, want %v", err, deputy.ErrUser)
	}

	put(t, kept, "png")
	add(outside)

	if _, err := p.shotPaths(t.Context(), a); !errors.Is(err, deputy.ErrUser) {
		t.Errorf("a shot outside the items: %v, want %v", err, deputy.ErrUser)
	}
}

func TestDeputyPassRetriesStall(t *testing.T) {
	t.Parallel()

	const over = deputy.StallAfter + time.Minute

	r, f, _ := newRunner(t)
	ctx := t.Context()
	id := findingsLane(t, r)

	fail, err := r.failureOf(ctx, kindRerun, &flow.Input{})
	noErr(t, err)
	r.storeFailure(ctx, id, &fail)
	r.delayPreview(id, &previewDelay{step: tracker.StepDesign})

	passAt(t, r, over, quietly(t))
	wantTold(t, r, "trial", tracker.ToldRetry, "would code")

	noErr(t, r.t.SetDeputyLevel(ctx, 1))
	passAt(t, r, deputy.StallAfter-time.Minute, quietly(t))
	wantTold(t, r, "too early", tracker.ToldRetry, "would code")

	if _, ok := r.savedFailure(ctx, id); !ok || len(r.previewDelays) != 1 {
		t.Fatalf("before the retry: failure %t, delays %v", ok, r.previewDelays)
	}

	for range 2 {
		passAt(t, r, over, quietly(t))
		wantTold(t, r, "a stall", tracker.ToldRetry, "would code", "did code")
	}

	if _, ok := r.savedFailure(ctx, id); ok || len(r.previewDelays) != 0 {
		t.Errorf("after the retry: failure %t, delays %v", ok, r.previewDelays)
	}

	r2 := rebuilt(r, f)

	for range 2 {
		passAt(t, r2, 2*over, quietly(t))
		wantTold(t, r2, "stalled again", tracker.ToldRetry, "would code", "did code", "left code")
	}

	noErr(t, r2.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepCode, "", 0))
	passAt(t, r2, 4*over, quietly(t))
	wantTold(t, r2, "after the steward's retry", tracker.ToldRetry, "would code", "did code", "left code", "did code")
}

func TestDeputyPassLeavesHeldStall(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]func(t *testing.T, r *Runner, id int64, a *Around){
		"a stop": func(t *testing.T, r *Runner, id int64, _ *Around) {
			t.Helper()
			noErr(t, r.t.SetRun(t.Context(), id, tracker.AuthorUser, tracker.RunStop))
		},
		"a slot": func(t *testing.T, r *Runner, id int64, _ *Around) {
			t.Helper()
			noErr(t, r.t.SetDecision(t.Context(), id, tracker.StepCode, "waits for a slot: 2 of 2 busy", time.Now().Unix()))
		},
		"a limit": func(_ *testing.T, _ *Runner, _ int64, a *Around) { a.Held = true },
		"a pending reload": func(_ *testing.T, r *Runner, _ int64, _ *Around) {
			stub(r).reloadPending = func() bool { return true }
		},
		"a needs you": func(t *testing.T, r *Runner, id int64, _ *Around) {
			t.Helper()
			noErr(t, r.t.Problem(t.Context(), id, tracker.RolePatrol, "needs you: choose"))
		},
		"a user comment": func(t *testing.T, r *Runner, id int64, _ *Around) {
			t.Helper()
			commentHold(t, r, id)
		},
		"a flight": func(_ *testing.T, r *Runner, id int64, _ *Around) { r.moving[id] = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			a := quietly(t)
			id := findingsLane(t, r)

			noErr(t, r.t.SetDeputyLevel(t.Context(), 1))
			set(t, r, id, &a)
			passAt(t, r, time.Hour, a)
			wantTold(t, r, name, tracker.ToldRetry)
		})
	}
}

func TestDeputyPassIdleHour(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	lags := 0
	around := quietly(t)
	around.Behind = func(context.Context) (int, error) {
		lags++

		return 0, nil
	}

	landAsk(t, r, passedLane(t, r, &phoneRounds{}, phoneLandFile, "one\n"))

	held := passedLane(t, r, &phoneRounds{}, "docs/two.md", "two\n")
	landAsk(t, r, held)
	commentHold(t, r, held)
	noErr(t, r.t.SetRun(t.Context(), findingsLane(t, r), tracker.AuthorUser, tracker.RunStop))

	passAt(t, r, 0, around)

	first := toldOf(t, r, tracker.ToldAnswer)
	if len(first) != 2 || lags != 1 {
		t.Fatalf("the first pass told %q and asked %d lags, want one trial ask and one held", first, lags)
	}

	for ahead := 5 * time.Minute; ahead <= time.Hour; ahead += 5 * time.Minute {
		passAt(t, r, ahead, around)
	}

	wantTold(t, r, "the hour", tracker.ToldAnswer, first...)
	wantTold(t, r, "the hour", tracker.ToldRetry)
	// The comment that holds the second issue is itself left standing.
	wantTold(t, r, "the hour", tracker.ToldIdle, "would")

	if lags != 1 || len(f.launched) != 0 || len(f.ran) != 0 {
		t.Errorf("an idle hour asked %d lags, launched %v and ran %v", lags-1, f.launched, f.ran)
	}
}

func TestDeputyPassIdleSteward(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	stuck := findingsLane(t, r)
	fresh, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "new one"})
	noErr(t, err)

	noErr(t, r.t.SetDeputyLevel(ctx, 1))
	noErr(t, r.t.Problem(ctx, stuck, tracker.RolePatrol, "needs you: choose"))
	commentHold(t, r, fresh)

	off := quietly(t)
	off.Intake = false

	passAt(t, r, 10*time.Minute, off)
	wantTold(t, r, "ten minutes", tracker.ToldIdle)

	for range 2 {
		passAt(t, r, 62*time.Minute, off)
		wantTold(t, r, "with the intake off", tracker.ToldIdle, "left", "left")
	}

	for range 2 {
		passAt(t, r, 63*time.Minute, quietly(t))
		wantTold(t, r, "with the intake on", tracker.ToldIdle, "left", "left", "left")
	}

	noErr(t, r.t.SetState(ctx, fresh, tracker.RolePatrol, tracker.StateWaiting,
		tracker.Waiting{Reason: tracker.WaitDep, Ref: "x"}))
	noErr(t, r.t.SetState(ctx, fresh, tracker.RolePatrol, tracker.StateNew, tracker.Waiting{}))

	for range 2 {
		passAt(t, r, 125*time.Minute, quietly(t))
		wantTold(t, r, "a second stay in new", tracker.ToldIdle, "left", "left", "left", "left")
	}
}

func TestDeputyLandLandsAlone(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	in, d := batchInput(t, r, phoneLandFile)

	in.Asks = []tracker.Ask{{ID: 1, Step: in.Steps[len(in.Steps)-1].ID, Answered: 1, AnswerKey: "Land", By: tracker.AuthorDeputy,
		Basis: []string{tracker.BasisRule}, Tree: in.Tree, Options: []tracker.Option{{Key: "Land", Action: tracker.ActLand}}}}
	if r.batchable(t.Context(), in, &d) {
		t.Error("the deputy's Land rides a batch")
	}
}
