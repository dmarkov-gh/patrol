package cli

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	issuesfeature "patrol/features/issues"
	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/proposal"
	"patrol/internal/tracker"
)

// decisionAsk files an open decision ask of an agent with the option keep.
func decisionAsk(t *testing.T, a *app.App) int64 {
	t.Helper()

	id, err := a.Patrol.AreaRuns().AddAsk(t.Context(), "keeper", 0, &area.Ask{Text: "columns?", Pick: "drop",
		Options: []area.AskOption{{Key: "keep", Label: "Keep them"}, {Key: "drop", Label: "Drop them"}}})
	noErr(t, err)

	return id
}

func TestUserVerbsNeedOwnTerminal(t *testing.T) {
	_, a := builtApp(t)
	ctx := t.Context()

	item, err := a.Tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)
	ask, err := a.Tracker.AskUser(ctx, &tracker.Ask{Item: item, Question: "go?",
		Options: []tracker.Option{{Key: "Go", Label: "go", Action: tracker.ActLand}}})
	noErr(t, err)

	agentAsk := decisionAsk(t, a)

	pr, err := a.Proposals.Add(ctx, &proposal.Draft{Author: "DEMO-1", Task: "DEMO-1", Target: proposal.Plain, Root: a.Paths.Root,
		Path: "notes.txt", Why: "test", Data: []byte("new\n")})
	noErr(t, err)

	for _, c := range []struct {
		name, sess string
		term       terminal
		reason     string
	}{
		{"a named session", "KEY-1", terminal{tty: true}, "KEY-1"},
		{"a launcher chat", "", terminal{launcher: true, claude: true}, launcherEnv},
		{"a launcher chat without its variable", "", terminal{claude: true, tty: true}, claudeEnv},
		{"no variable and no tty", "", terminal{}, "tty"},
	} {
		for _, args := range [][]string{
			{"item", "answer", strconv.FormatInt(ask, 10), "Go"},
			{"area", "answer", strconv.FormatInt(agentAsk, 10), "option", "keep"},
			{"proposal", "apply", strconv.FormatInt(pr.ID, 10)},
		} {
			var exit exitError

			err := runCaller(ctx, t, a, &caller{session: c.sess}, &c.term, args...)
			if !errors.As(err, &exit) || exit.code != exitUsage || !strings.Contains(err.Error(), c.reason) {
				t.Errorf("%s, %v: %v, want a refusal naming %s", c.name, args, err, c.reason)
			}
		}
	}

	if asks, aerr := a.Tracker.Asks(ctx, item); aerr != nil || len(asks) != 1 || asks[0].Answered != 0 {
		t.Errorf("the item's ask: %+v %v", asks, aerr)
	}

	if got, gerr := a.Patrol.AreaRuns().AskByID(ctx, agentAsk); gerr != nil || got.AnsweredAt != 0 {
		t.Errorf("the agent's ask: %+v %v", got, gerr)
	}

	if got, gerr := a.Proposals.Get(ctx, pr.ID); gerr != nil || got.State != proposal.Open {
		t.Errorf("the proposal: %+v %v", got, gerr)
	}

	t.Setenv(launcherEnv, "1")
	t.Setenv(claudeEnv, "")

	if got := processTerminal(); !got.launcher || got.claude {
		t.Errorf("with the launcher variable: %+v", got)
	}

	t.Setenv(launcherEnv, "")
	t.Setenv(claudeEnv, "1")

	if got := processTerminal(); got.launcher || !got.claude {
		t.Errorf("with the Claude Code variable: %+v", got)
	}
}

func TestInstructionAddForDeputyTakesOwnTerminal(t *testing.T) {
	t.Parallel()

	_, a := builtApp(t)
	add := func(term *terminal, target, text string) error {
		return runCaller(t.Context(), t, a, &caller{}, term, "instruction", "add", "-t", target, text)
	}
	stored := func() []string {
		t.Helper()

		list, err := a.Instructions.ListAll(t.Context())
		noErr(t, err)

		out := make([]string, 0, len(list))
		for k := range list {
			out = append(out, list[k].Text+" "+list[k].State)
		}

		return out
	}

	for name, term := range map[string]terminal{"a Claude session": {claude: true, tty: true}, "no tty": {}} {
		var exit exitError
		if err := add(&term, issuesfeature.TargetDeputy, "lands go"); !errors.As(err, &exit) || exit.code != exitUsage {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}

	if got := stored(); len(got) != 0 {
		t.Errorf("stored %q after the refusals", got)
	}

	noErr(t, add(&terminal{}, issuesfeature.TargetTriage, "docs first"))
	noErr(t, add(&terminal{tty: true}, issuesfeature.TargetDeputy, "lands go"))

	if got := stored(); !slices.Equal(got, []string{"docs first on", "lands go on"}) {
		t.Errorf("stored %q", got)
	}
}

func TestAreaAnswerFromOwnTerminal(t *testing.T) {
	t.Parallel()

	_, a := builtApp(t)
	id := decisionAsk(t, a)

	noErr(t, runOwn(t, a, "area", "answer", strconv.FormatInt(id, 10), "option", "keep"))

	if got, err := a.Patrol.AreaRuns().AskByID(t.Context(), id); err != nil || got.AnsweredAt == 0 || got.Answer != "Keep them" {
		t.Errorf("the ask after its answer: %+v %v", got, err)
	}
}
