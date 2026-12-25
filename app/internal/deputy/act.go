package deputy

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/tracker"
)

const (
	// ReloadBehind is how many commits of main the running build lacks when a land takes the reload along.
	ReloadBehind = 10
	// StallAfter is how long a working issue stands with no step before the deputy retries it.
	StallAfter = 20 * time.Minute
	// IdleTalk is how long a `needs you` and a user comment wait for the steward, IdleNew a new issue.
	IdleTalk = 20 * time.Minute
	IdleNew  = time.Hour

	problemReason = "problem: "
)

// Pick is the option the deputy takes of an ask: its land, with the reload when that is required, nothing else works or
// the build is ReloadBehind behind; without a land the first that is no Drop, the zero Option for none.
func Pick(options []tracker.Option, othersWork bool, behind func() (int, error)) (tracker.Option, error) {
	first := func(fits func(o *tracker.Option) bool) (o tracker.Option, ok bool) {
		k := slices.IndexFunc(options, func(o tracker.Option) bool { return fits(&o) })
		if k < 0 {
			return o, false
		}

		return options[k], true
	}

	if o, ok := first(func(o *tracker.Option) bool { return o.Required }); ok {
		return o, nil
	}

	plain, ok := first(func(o *tracker.Option) bool { return o.Action == tracker.ActLand && !o.Switch })
	if !ok {
		plain, _ = first(func(o *tracker.Option) bool { return o.Action != tracker.ActDrop })

		return plain, nil
	}

	reload, ok := first(func(o *tracker.Option) bool { return o.Action == tracker.ActLand && o.Switch })
	if !ok {
		return plain, nil
	}

	if othersWork {
		n, err := behind()
		if err != nil {
			return tracker.Option{}, err
		}

		if n < ReloadBehind {
			return plain, nil
		}
	}

	return reload, nil
}

// ToldJudge is the outcome of an ask its approvers are still to judge: it is no record, their verdicts are.
const ToldJudge = "judge"

// Answers is the outcome of an ask under the rule at the user's level and on the verdicts of its approvers, nil while they
// have none, and its one reason; a hold comes before all.
func Answers(rule *Rule, level tracker.DeputyLevel, hold *tracker.DeputyHold, verdicts []Verdict) (outcome, why string) {
	judged := len(rule.By) > 0

	switch {
	case hold != nil:
		return tracker.ToldHeld, fmt.Sprintf("comment %d has no answer", hold.Comment)
	case rule.Level < 1:
		return tracker.ToldLeft, rule.Why
	case level.Chosen && rule.Level > level.Level:
		return tracker.ToldLeft, fmt.Sprintf("it takes level %d, the deputy is at %d", rule.Level, level.Level)
	case judged && (!level.Chosen || len(verdicts) == 0):
		return ToldJudge, "it takes a verdict of " + strings.Join(rule.By, " and ")
	case judged:
		if split := disagree(rule, verdicts); split != "" {
			return tracker.ToldLeft, split
		}

		return tracker.ToldDid, fmt.Sprintf("on the verdict of %s at level %d", strings.Join(rule.By, " and "), rule.Level)
	case !level.Chosen:
		return tracker.ToldWould, fmt.Sprintf("by rule at level %d", rule.Level)
	}

	return tracker.ToldDid, fmt.Sprintf("by rule at level %d", rule.Level)
}

// disagree is why the verdicts carry no one answer of all the rule's approvers, "" when they do.
func disagree(rule *Rule, verdicts []Verdict) string {
	for _, by := range rule.By {
		k := slices.IndexFunc(verdicts, func(v Verdict) bool { return v.By == by })

		switch {
		case k < 0:
			return by + " has no verdict"
		case verdicts[k].Result != ResultPassed:
			return by + " is unsure"
		case verdicts[k].Key != verdicts[0].Key:
			return "its approvers picked different answers"
		case verdicts[k].Text != "" && len(rule.By) > 1:
			return "two approvers wrote a reply"
		}
	}

	return ""
}

// Stall is a working issue with no open step: Since its newest sign of life, Launch that the flow would start a step,
// Held that something else keeps it, Told that the deputy retried this stall, Reason the stored decision's.
type Stall struct {
	Now, Since         time.Time
	Launch, Held, Told bool
	Reason             string
}

// Verdict is tracker.ToldRetry, tracker.ToldLeft for a stall a retry did not end, or "" for no stall, with the reason.
func (s *Stall) Verdict() (act, why string) {
	stood := s.Now.Sub(s.Since)

	switch {
	case s.Held || !s.Launch || stood <= StallAfter:
		return "", ""
	case s.Reason != "" && !strings.HasPrefix(s.Reason, problemReason):
		return "", ""
	case s.Told:
		return tracker.ToldLeft, "it stalled again after the deputy's retry"
	}

	why = fmt.Sprintf("no step for %d min", int(stood.Minutes()))
	if s.Reason != "" {
		why += ", " + s.Reason
	}

	return tracker.ToldRetry, why
}
