package flow

import (
	"slices"
	"strings"

	"patrol/internal/contract"
	"patrol/internal/tracker"
)

const (
	errPhoneLandKind     tracker.PhoneError = "only an issue's plain land opens on the phone"
	errPhoneLandConflict tracker.PhoneError = "the change conflicts with main"
	errPhoneLandOther    tracker.PhoneError = "the change is no longer the one this question is about"
	errPhoneLandReason   tracker.PhoneError = "this change needs a closer look"
	errPhoneLandBlockers tracker.PhoneError = "the change ships with a blocker"
	errPhoneLandReload   tracker.PhoneError = "this land restarts patrol"
)

// phoneReasons is the line of each tap reason that has its own.
func phoneReasons() map[string]tracker.PhoneError {
	return map[string]tracker.PhoneError{
		ReasonProtected:  "the change touches files agents may only propose",
		ReasonRisky:      "the change touches patrol's own policy files",
		ReasonPlain:      "the land writes files outside git",
		ReasonDropped:    "a file you approved is gone from the change or differs",
		ReasonUnasked:    "the change takes out something you did not ask to remove",
		ReasonRemoved:    "the change takes out a feature or a behaviour",
		ReasonAccepted:   "the issue was accepted before its checks were done",
		ReasonReload:     errPhoneLandReload,
		ReasonFeatureOn:  "the change adds a feature that starts on",
		ReasonGateReplay: "the gate replay needs a look",
		ReasonDefaults:   "the change's default values need a look",
	}
}

// phoneReason refuses the first tap reason that is no approved mockup, an unknown one included.
func phoneReason(reasons []Reason) error {
	for _, r := range reasons {
		if r.Kind == ReasonMockup {
			continue
		}

		if why, ok := phoneReasons()[r.Kind]; ok {
			return why
		}

		return errPhoneLandReason
	}

	return nil
}

// PhoneLand is nil when the land ask a may be answered from a phone, or a phone's Land on it still holds, else a
// tracker.PhoneError. An approved mockup is the one tap reason it lets through.
func PhoneLand(in *Input, a *tracker.Ask) error {
	if in.Item.Kind != tracker.KindIssue || !tracker.LandAsk(a.Options) {
		return errPhoneLandKind
	}

	if len(in.Conflict) > 0 {
		return errPhoneLandConflict
	}

	if phoneLandMoved(in, a) {
		return errPhoneLandOther
	}

	if err := phoneReason(TapReasons(in)); err != nil {
		return err
	}

	if contract.Blocking(StandingChecks(in.Steps)) {
		return errPhoneLandBlockers
	}

	if autoReload(in) || in.LevelReload || in.Item.Shape.Reload ||
		slices.ContainsFunc(a.Options, func(o tracker.Option) bool { return o.Required }) {
		return errPhoneLandReload
	}

	for _, dir := range []string{"app/internal/web/", "app/internal/remote/"} {
		if slices.ContainsFunc(in.Changed, func(p string) bool { return hasDir(p, dir) }) {
			return tracker.PhoneError("the change touches " + dir)
		}
	}

	return nil
}

// hasDir ignores letter case, as the file system may.
func hasDir(p, dir string) bool { return strings.HasPrefix(strings.ToLower(p), dir) }

// phoneLandMoved says the worktree no longer holds the change the ask was put on and, once answered, the Land names.
func phoneLandMoved(in *Input, a *tracker.Ask) bool {
	k := slices.IndexFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step })

	return in.Tree == "" || k < 0 || in.Steps[k].Tree != in.Tree || a.Answered != 0 && a.Tree != in.Tree ||
		slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.Step == tracker.StepCode && s.ID > a.Step })
}

// NewestAnswer is the ask answered last, of one second the later in the list; nil for none.
func NewestAnswer(asks []tracker.Ask) *tracker.Ask {
	var newest *tracker.Ask

	for k := range asks {
		if asks[k].Answered > 0 && (newest == nil || asks[k].Answered >= newest.Answered) {
			newest = &asks[k]
		}
	}

	return newest
}

// boundLand is the phone's or the deputy's Land of this attempt no other answer came after, nil for none.
func boundLand(in *Input) *tracker.Ask {
	a := NewestAnswer(in.Asks)
	if a == nil || a.Tree == "" || answerAction(a) != tracker.ActLand ||
		!slices.ContainsFunc(in.Steps, func(s tracker.Step) bool { return s.ID == a.Step }) {
		return nil
	}

	return a
}

// BoundTree is the one change hash the issue may land: that of its newest answer, a phone's or the deputy's Land, else
// of its given before:land approval; empty when neither binds it.
func BoundTree(in *Input) string {
	if a := boundLand(in); a != nil {
		return a.Tree
	}

	if a := in.Item.Approving(tracker.BindBeforeLand); a != nil && !a.Open && a.Answer == tracker.ApprovalGiven {
		return a.Tree
	}

	return ""
}

// LandVoid says the issue's newest answer is a phone's or the deputy's Land that no longer holds, so the land is asked
// again.
func LandVoid(in *Input) bool {
	a := boundLand(in)

	switch {
	case a == nil:
		return false
	case a.By == tracker.AuthorDeputy:
		return len(in.Conflict) > 0 || phoneLandMoved(in, a) || in.DeputyVoid
	}

	return PhoneLand(in, a) != nil
}
