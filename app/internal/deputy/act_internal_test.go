package deputy

import (
	"errors"
	"testing"
	"time"

	"patrol/internal/tracker"
)

func TestPickReload(t *testing.T) {
	t.Parallel()

	land := tracker.Option{Key: "Land", Action: tracker.ActLand}
	reload := tracker.Option{Key: "Reload", Action: tracker.ActLand, Switch: true}
	required := tracker.Option{Key: "Reload", Action: tracker.ActLand, Switch: true, Required: true}
	drop := tracker.Option{Key: "Drop", Action: tracker.ActDrop}
	approve := tracker.Option{Key: "Approve", Action: tracker.ActApprove}
	errLag := errors.New("no lag")

	for name, c := range map[string]struct {
		options []tracker.Option
		others  bool
		behind  int
		err     error
		want    string
		asked   bool
	}{
		"a required reload":          {[]tracker.Option{land, required, drop}, true, 0, nil, "Reload", false},
		"nothing else works":         {[]tracker.Option{land, reload, drop}, false, 0, nil, "Reload", false},
		"ten commits behind":         {[]tracker.Option{land, reload, drop}, true, ReloadBehind, nil, "Reload", true},
		"nine commits behind":        {[]tracker.Option{land, reload, drop}, true, ReloadBehind - 1, nil, "Land", true},
		"an unread lag":              {[]tracker.Option{land, reload, drop}, true, 0, errLag, "", true},
		"no reload option":           {[]tracker.Option{land, drop}, false, 0, nil, "Land", false},
		"an ask that is no land":     {[]tracker.Option{drop, approve}, false, 0, nil, "Approve", false},
		"an ask with a drop and all": {[]tracker.Option{drop}, false, 0, nil, "", false},
	} {
		asked := false

		got, err := Pick(c.options, c.others, func() (int, error) {
			asked = true

			return c.behind, c.err
		})
		if got.Key != c.want || !errors.Is(err, c.err) || asked != c.asked {
			t.Errorf("%s: %q, %v, lag asked %t; want %q, %v, %t", name, got.Key, err, asked, c.want, c.err, c.asked)
		}
	}
}

func TestAnswersOnlyByRule(t *testing.T) {
	t.Parallel()

	at := func(level int) tracker.DeputyLevel { return tracker.DeputyLevel{Chosen: true, Level: level} }
	plain := Rule{Level: levelSmall}
	comment := &tracker.DeputyHold{Comment: 4}

	one, two := Rule{Level: levelGuard, By: []string{Guard}}, Rule{Level: levelGuard, By: []string{Guard, Sage}}
	passed := func(by, key, text string) Verdict { return Verdict{By: by, Key: key, Text: text, Result: ResultPassed} }

	for name, c := range map[string]struct {
		rule     Rule
		level    tracker.DeputyLevel
		verdicts []Verdict
		want     string
	}{
		"one passed":                 {one, at(2), []Verdict{passed(Guard, "Land", "")}, tracker.ToldDid},
		"one passed on trial":        {one, tracker.DeputyLevel{}, []Verdict{passed(Guard, "Land", "")}, ToldJudge},
		"one passed above the level": {one, at(1), []Verdict{passed(Guard, "Land", "")}, tracker.ToldLeft},
		"one replies":                {one, at(2), []Verdict{passed(Guard, "Rework", "why")}, tracker.ToldDid},
		"one is unsure":              {one, at(2), []Verdict{{By: Guard, Result: ResultUnsure}}, tracker.ToldLeft},
		"both passed":                {two, at(2), []Verdict{passed(Sage, "Land", ""), passed(Guard, "Land", "")}, tracker.ToldDid},
		"both, one unsure":           {two, at(2), []Verdict{passed(Guard, "Land", ""), {By: Sage, Result: ResultUnsure}}, tracker.ToldLeft},
		"both, two answers":          {two, at(2), []Verdict{passed(Guard, "Land", ""), passed(Sage, "Rework", "why")}, tracker.ToldLeft},
		"both reply":                 {two, at(2), []Verdict{passed(Guard, "Rework", "a"), passed(Sage, "Rework", "b")}, tracker.ToldLeft},
		"both, one missing":          {two, at(2), []Verdict{passed(Guard, "Land", "")}, tracker.ToldLeft},
	} {
		if got, why := Answers(&c.rule, c.level, nil, c.verdicts); got != c.want || why == "" {
			t.Errorf("%s: %q (%s), want %q", name, got, why, c.want)
		}
	}

	for name, c := range map[string]struct {
		rule  Rule
		level tracker.DeputyLevel
		hold  *tracker.DeputyHold
		want  string
	}{
		"a plain land":           {plain, at(1), nil, tracker.ToldDid},
		"a plain land on trial":  {plain, tracker.DeputyLevel{}, nil, tracker.ToldWould},
		"off":                    {plain, at(0), nil, tracker.ToldLeft},
		"above the level":        {Rule{Level: levelGuard}, at(1), nil, tracker.ToldLeft},
		"approvers":              {Rule{Level: levelSmall, By: []string{Steward}}, at(3), nil, ToldJudge},
		"approvers on trial":     {Rule{Level: levelSage, By: []string{Steward}}, tracker.DeputyLevel{}, nil, ToldJudge},
		"approvers, level 1":     {one, at(1), nil, tracker.ToldLeft},
		"the user's":             {users("theirs"), at(3), nil, tracker.ToldLeft},
		"a comment at level 1":   {plain, at(1), comment, tracker.ToldHeld},
		"a comment at level 3":   {plain, at(3), comment, tracker.ToldHeld},
		"a comment on trial":     {plain, tracker.DeputyLevel{}, comment, tracker.ToldHeld},
		"a comment, the user's":  {users("theirs"), at(3), comment, tracker.ToldHeld},
		"a comment, no verdicts": {Rule{Level: levelSage, By: []string{Sage}}, at(3), comment, tracker.ToldHeld},
	} {
		if got, why := Answers(&c.rule, c.level, c.hold, nil); got != c.want || why == "" {
			t.Errorf("%s: %q (%s), want %q", name, got, why, c.want)
		}
	}
}

func TestStalled(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_800_000_000, 0)

	for name, c := range map[string]struct {
		stood time.Duration
		stall Stall
		want  string
	}{
		"twenty minutes":      {StallAfter, Stall{Launch: true}, ""},
		"a little more":       {StallAfter + time.Second, Stall{Launch: true}, tracker.ToldRetry},
		"a problem":           {time.Hour, Stall{Launch: true, Reason: "problem: no preview"}, tracker.ToldRetry},
		"a slot":              {time.Hour, Stall{Launch: true, Reason: "waits for a slot"}, ""},
		"a move of another":   {time.Hour, Stall{}, ""},
		"something holds it":  {time.Hour, Stall{Launch: true, Held: true}, ""},
		"retried already":     {time.Hour, Stall{Launch: true, Told: true}, tracker.ToldLeft},
		"retried, then holds": {time.Hour, Stall{Launch: true, Told: true, Held: true}, ""},
	} {
		c.stall.Now, c.stall.Since = now, now.Add(-c.stood)

		if got, why := c.stall.Verdict(); got != c.want || (why == "") != (got == "") {
			t.Errorf("%s: %q (%s), want %q", name, got, why, c.want)
		}
	}
}
