package dashboard

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/checks"
	"patrol/internal/web"
)

// The kinds and sources of a verdict and the actions a rule offers.
const (
	VerdictDiagnosing = "diagnosing"
	VerdictFine       = "fine"
	VerdictBug        = "bug"
	VerdictBroken     = "broken"
	VerdictUser       = "user"

	SourceRule     = "rule"
	SourceMechanic = "mechanic"

	ActionRefresh = "refresh"
	ActionUnpin   = "unpin"
)

// ruleOfCause is the rule behind a cause's verdict, "" when it has none.
func ruleOfCause(c *web.Cause) string {
	if c.Verdict != nil && c.Verdict.Source == SourceRule {
		return c.Kind
	}

	return ""
}

// jobVerdict: a job in error that runs on a schedule reruns by itself, and Refresh runs it at once.
func jobVerdict(j *web.Job) *web.Verdict {
	every, err := time.ParseDuration(j.Every)
	if j.State != jobError || err != nil || every <= 0 {
		return nil
	}

	v := &web.Verdict{Kind: VerdictFine, Source: SourceRule, Text: "reruns by itself in " + Span(every)}
	if !j.NoRefresh {
		v.Action = &web.VerdictAction{Kind: ActionRefresh, Name: j.Name, Does: "runs the job now"}
	}

	return v
}

// checkVerdict: a down usage check is fine, its limit resets by itself; any other needs its cause fixed, then Run check.
func checkVerdict(c *web.Cause, typ string) *web.Verdict {
	if typ == checks.TypeUsage {
		back := "once a usage read shows the limit clear"
		if _, at, ok := strings.Cut(c.Why, ", resets "); ok {
			back = "by themselves after the reset at " + at
		}

		return &web.Verdict{Kind: VerdictFine, Source: SourceRule, Text: c.Why + "; nothing to fix, the features come back " + back}
	}

	return &web.Verdict{Kind: VerdictUser, Source: SourceRule, Text: c.Why + "; fix its cause, then Run check re-tests it"}
}

func answered(t *web.MechanicTake) bool {
	return slices.Contains([]string{area.ResClean, area.ResFindings, area.ResAnswer}, t.Result)
}

// finished says the run ended with an answer and no error of its own.
func finished(t *web.MechanicTake) bool {
	return t.Ended > 0 && answered(t) && len(t.Outcome.Errors) == 0
}

// fineTake says the run ended with no issue and no ask: it found no failure.
func fineTake(t *web.MechanicTake) bool {
	return finished(t) && len(t.Outcome.Issues) == 0 && len(t.Outcome.Asks) == 0
}

// mechanicVerdict is the verdict of the mechanic's take: broken when it marked a breakage, bug once it filed issues,
// the user's while an ask is open, else no failure; an open or failed run is still diagnosing.
func mechanicVerdict(t *web.MechanicTake, asks []web.Move) web.Verdict {
	switch {
	case t == nil || t.Ended == 0:
		return web.Verdict{Kind: VerdictDiagnosing}
	case !answered(t):
		return web.Verdict{Kind: VerdictDiagnosing, Text: fmt.Sprintf("run #%d ended with %s", t.Run, cmp.Or(t.Result, "no result"))}
	case !finished(t):
		return web.Verdict{Kind: VerdictDiagnosing, Text: fmt.Sprintf("run #%d reported errors", t.Run)}
	case t.Broken:
		return web.Verdict{Kind: VerdictBroken, Source: SourceMechanic, Issues: t.Outcome.Issues}
	case len(t.Outcome.Issues) > 0:
		return web.Verdict{Kind: VerdictBug, Source: SourceMechanic, Issues: t.Outcome.Issues}
	}

	for _, id := range t.Outcome.Asks {
		if i := slices.IndexFunc(asks, func(a web.Move) bool { return a.ID == id }); i >= 0 {
			return web.Verdict{Kind: VerdictUser, Source: SourceMechanic, Ask: id, Text: asks[i].Text}
		}
	}

	return web.Verdict{Kind: VerdictFine, Source: SourceMechanic, Text: cmp.Or(t.Note, "the mechanic found no failure")}
}
