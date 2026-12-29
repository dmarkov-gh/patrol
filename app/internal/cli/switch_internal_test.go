package cli

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/leader"
	"patrol/internal/proposal"
)

func TestSwitchAdviceInTerminal(t *testing.T) {
	t.Parallel()

	_, a := builtApp(t)
	ctx := t.Context()

	pr, err := a.Proposals.Add(ctx, &proposal.Draft{Author: "steward", Target: proposal.Plain, Root: a.Paths.Root,
		Path: "steward-intake", Why: "steward-intake: off → on", Direct: true, Setting: "steward-intake",
		Recommendation: &proposal.Recommendation{Agent: "steward", Value: "on", Was: "off", Command: "intake steward on",
			Reading: "9 groomed", Expect: "they land", ReadAfter: "24h"}})
	noErr(t, err)

	want := func(when string, state proposal.State, on bool) {
		t.Helper()

		got, gerr := a.Proposals.Get(ctx, pr.ID)
		noErr(t, gerr)

		in := &leader.Intake{DB: a.DB, Now: time.Now}
		if got.State != state || in.On(ctx, leader.Steward) != on {
			t.Errorf("%s: proposal %s, want %s and intake on %t", when, got.State, state, on)
		}
	}

	own := &terminal{tty: true}

	err = runCaller(ctx, t, a, &caller{}, own, "proposal", "apply", strconv.FormatInt(pr.ID, 10))
	if !errors.Is(err, proposal.ErrSwitch) || !strings.Contains(err.Error(), "scripts/patrol "+pr.Recommendation.Command) {
		t.Errorf("apply: %v, want a refusal naming the command", err)
	}

	want("after proposal apply", proposal.Open, false)

	noErr(t, runCaller(ctx, t, a, &caller{}, own, "intake", "steward", "on"))
	want("after the user's command", proposal.Applied, true)
}
