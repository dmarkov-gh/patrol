package issueflow

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

const phoneLandFile = "docs/one.md"

// phoneRounds are the outputs of the code and the review round phoneAsked ends.
type phoneRounds struct {
	code, review tracker.Output
	unchecked    bool // no full checks round
}

// passedLane is a lane whose file, now text, passed review and, unless unchecked, checks.
func passedLane(t *testing.T, r *Runner, rounds *phoneRounds, file, text string) int64 {
	t.Helper()

	id := takeLane(t, r)
	passRounds(t, r, id, rounds, file, text)

	return id
}

// passRounds puts text in the file of the issue's lane and ends the rounds a passedLane has.
func passRounds(t *testing.T, r *Runner, id int64, rounds *phoneRounds, file, text string) {
	t.Helper()

	put(t, filepath.Join(r.Worktree(id), file), text)

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)

	endRound(t, r, id, tracker.StepCode, tracker.RoleCoder, tracker.ResDone, tree, &rounds.code)
	endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, tree, &rounds.review)

	if !rounds.unchecked {
		endRound(t, r, id, tracker.StepChecks, tracker.RolePatrol, tracker.ResPassed, tree, &tracker.Output{})
	}

	replayedClean(t, r, id)
}

// phoneAsked is a passedLane that asks for its land.
func phoneAsked(t *testing.T, r *Runner, rounds *phoneRounds, file, text string) (id, ask int64) {
	t.Helper()

	id = passedLane(t, r, rounds, file, text)

	return id, askLand(t, r, id, file)
}

// askLand asks for the land of the issue, or its Rework, with an open note on the file.
func askLand(t *testing.T, r *Runner, id int64, file string) (ask int64) {
	t.Helper()

	steps := allSteps(t, r, id)

	ask, err := r.t.AskUser(t.Context(), &tracker.Ask{Item: id, Step: steps[len(steps)-1].ID, Question: "land?",
		Findings: []contract.Finding{{Severity: contract.SeverityNit, Path: file, Line: 1, Text: "an open note"}},
		Options: []tracker.Option{
			{Key: "Land", Label: "land it", Action: tracker.ActLand}, {Key: "Rework", Label: "rework", Action: tracker.ActReply}}})
	noErr(t, err)

	return ask
}

// phoneLands answers the ask as a phone that showed the change does.
func phoneLands(t *testing.T, r *Runner, ask int64) {
	t.Helper()

	l, err := r.PhoneLand(hostCtx(t, r), ask)
	if err != nil || l.Refused != nil || l.Tree == "" || len(l.Files) == 0 || l.Behind || l.Code == nil || l.Checks == nil || l.Review == nil {
		t.Fatalf("the phone shows %+v, %v", l, err)
	}

	noErr(t, r.AnswerPhoneLand(hostCtx(t, r), ask, "Land", l.Tree))
}

// wantAskedAgain fails unless the issue asks for its land anew and main is still at head.
func wantAskedAgain(t *testing.T, r *Runner, root string, id int64, head string) {
	t.Helper()

	asks := asksOf(t, r, id)
	if len(asks) != 2 || asks[1].Answered != 0 || !tracker.LandAsk(asks[1].Options) || stateOf(t, r, id) != tracker.StateAsking {
		t.Errorf("#%d %s, asks %+v; want a second land ask open", id, stateOf(t, r, id), asks)
	}

	if got := git(t, root, "rev-parse", "main"); got != head {
		t.Errorf("main moved to %s", got)
	}
}

func TestAnswerPhoneLandRefuses(t *testing.T) {
	t.Parallel()

	removed := tracker.Output{Removed: []string{"the retry"}}
	blocker := tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityBlocker, Text: "nil deref"}}}

	for name, c := range map[string]struct {
		file   string
		rounds phoneRounds
		before func(t *testing.T, r *Runner, id int64) // before the phone reads the ask
		after  func(t *testing.T, r *Runner, id int64) // between its read and the press
		tree   string                                  // the form's when not the shown one
		key    string
		moved  bool
	}{
		"another tree in the form": {tree: strings.Repeat("0", 40), moved: true},
		"an edit after the ask": {moved: true, after: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(id), phoneLandFile), "edited\n")
		}},
		"a new file after the ask": {moved: true, after: func(t *testing.T, r *Runner, id int64) {
			t.Helper()
			put(t, filepath.Join(r.Worktree(id), "docs", "new.md"), "new\n")
		}},
		"Rework":         {key: "Rework"},
		"no such option": {key: "Land and reload"},
		"protected":      {file: ".claude/agents/coder.md"},
		"risky":          {file: "scripts/one"},
		"a migration":    {file: migrationsDir + "20261128000000_x.sql"},
		"a web file":     {file: "app/internal/web/one.txt"},
		"a remote file":  {file: "app/internal/remote/one.txt"},
		"removed":        {rounds: phoneRounds{code: removed}},
		"unasked":        {rounds: phoneRounds{review: removed}},
		"a blocker":      {rounds: phoneRounds{review: blocker}},
		"plain": {before: func(t *testing.T, r *Runner, id int64) {
			t.Helper()

			_, err := store(t, r).Add(t.Context(), &proposal.Draft{Issue: id, Author: "item:1:coder:1",
				Target: proposal.Plain, Root: r.paths.Root, Path: "config.yml", Why: "key", Data: []byte("a: 1\n")})
			noErr(t, err)
		}},
		"the level reloads": {after: func(_ *testing.T, r *Runner, _ int64) { r.Levels().Levels[len(r.Levels().Levels)-1].Reload = true }},
		"the shape reloads": {after: func(t *testing.T, r *Runner, id int64) {
			t.Helper()

			i, err := r.t.Get(t.Context(), id)
			noErr(t, err)

			i.Shape.Reload = true
			noErr(t, r.t.SetShape(t.Context(), id, &i.Shape))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			ctx := hostCtx(t, r)
			file, key := phoneLandFile, "Land"

			if c.file != "" {
				file = c.file
			}

			if c.key != "" {
				key = c.key
			}

			id, ask := phoneAsked(t, r, &c.rounds, file, "one\n")
			head := git(t, root, "rev-parse", "main")

			if c.before != nil {
				c.before(t, r, id)
			}

			l, err := r.PhoneLand(ctx, ask)
			noErr(t, err)

			if c.after != nil {
				c.after(t, r, id)
			}

			if c.tree != "" {
				l.Tree = c.tree
			}

			err = r.AnswerPhoneLand(ctx, ask, key, l.Tree)
			if _, ok := errors.AsType[tracker.PhoneError](err); !ok || errors.Is(err, tracker.ErrPhoneMoved) != c.moved {
				t.Errorf("answered: %v, want a refusal, moved %t", err, c.moved)
			}

			ticks(t, r, 2)

			if asks := asksOf(t, r, id); len(asks) != 1 || asks[0].Answered != 0 || git(t, root, "rev-parse", "main") != head {
				t.Errorf("asks %+v, main at %s; want the ask open and main at %s", asks, git(t, root, "rev-parse", "main"), head)
			}
		})
	}
}

func TestPhoneLandBeforeChecksWaitsForThem(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id, ask := phoneAsked(t, r, &phoneRounds{unchecked: true}, phoneLandFile, "one\n")
	head := git(t, root, "rev-parse", "main")

	l, err := r.PhoneLand(hostCtx(t, r), ask)
	noErr(t, err)

	if l.Checks != nil || l.Refused != nil {
		t.Fatalf("the phone shows %+v, want no checks and no refusal", l)
	}

	noErr(t, r.AnswerPhoneLand(hostCtx(t, r), ask, "Land", l.Tree))
	wantChecks(t, r, id)
	ticks(t, r, 6)
	wantChecks(t, r, id, tracker.ResPassed)

	if got := stateOf(t, r, id); got != tracker.StateDone || git(t, root, "rev-list", "--count", head+"..main") != "1" {
		t.Errorf("#%d %s, want it landed after its checks", id, got)
	}
}

func TestPhoneLandAfterMainMoved(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		file   string // what main changes after the answer
		landed bool
	}{
		"the same change":    {file: "docs/other.md", landed: true},
		"the change differs": {file: "docs/nine.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f, root := newRunner(t)
			clean := cleanReview(contract.ModeIssue)
			f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)

			moveMain(t, root, "docs/nine.md", nineLines)

			id, ask := phoneAsked(t, r, &phoneRounds{}, "docs/nine.md", strings.Replace(nineLines, "9", "lane", 1))

			phoneLands(t, r, ask)
			// Line 6 is in the context of the lane's patch.
			moveMain(t, root, c.file, strings.Replace(nineLines, "6", "main", 1))

			head := git(t, root, "rev-parse", "main")

			ticks(t, r, 6)

			if !c.landed {
				wantAskedAgain(t, r, root, id, head)

				return
			}

			wantChecks(t, r, id, tracker.ResPassed, tracker.ResPassed)

			if got := stateOf(t, r, id); got != tracker.StateDone || git(t, root, "rev-list", "--count", head+"..main") != "1" {
				t.Errorf("#%d %s, want it landed as one commit on the moved main", id, got)
			}

			if asks := asksOf(t, r, id); len(asks) != 1 {
				t.Errorf("asks %+v, want the phone's one", asks)
			}
		})
	}
}

func TestPhoneLandVoidedAfterAnswer(t *testing.T) {
	t.Parallel()

	for _, killed := range []bool{false, true} {
		t.Run(map[bool]string{false: "before the land", true: "in the land"}[killed], func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			id, ask := phoneAsked(t, r, &phoneRounds{}, phoneLandFile, "one\n")
			head := git(t, root, "rev-parse", "main")

			phoneLands(t, r, ask)

			if killed {
				faultAt(r, "land-forward", 1)
				ticks(t, r, 2)

				if _, ok, err := r.t.LandIntent(t.Context(), id); err != nil || !ok {
					t.Fatalf("no intent after the kill: %v", err)
				}

				reloadLand(t, r)
				r.land.ClearDelay(id)
			}

			r.Levels().Levels[len(r.Levels().Levels)-1].Reload = true
			ticks(t, r, 4)
			wantAskedAgain(t, r, root, id, head)
		})
	}
}

func TestPhoneLandLandsAlone(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	in, d := batchInput(t, r, phoneLandFile)
	last := in.Steps[len(in.Steps)-1].ID

	in.Asks = []tracker.Ask{{ID: 1, Step: last, Answered: 1, AnswerKey: "Land", Options: []tracker.Option{{Key: "Land", Action: tracker.ActLand}}}}
	if !r.batchable(t.Context(), in, &d) {
		t.Fatal("a Land from the Mac rides no batch")
	}

	in.Asks[0].Tree = in.Tree
	if r.batchable(t.Context(), in, &d) {
		t.Error("a phone's Land rides a batch")
	}

	head := git(t, root, "rev-parse", "main")
	said := sayings(r)

	in = withChecks(t, r, in)
	in.Asks[0].Tree = "another"

	if _, err := r.land.Issue(hostCtx(t, r), in, &flow.Decision{Kind: flow.Land}); err != nil {
		t.Fatal(err)
	}

	stale := func(line string) bool { return strings.Contains(line, land.ErrStale.Error()) }
	if got := git(t, root, "rev-parse", "main"); got != head || !slices.ContainsFunc(said(), stale) {
		t.Errorf("main at %s of %s, said %q; want nothing landed", got, head, said())
	}
}
