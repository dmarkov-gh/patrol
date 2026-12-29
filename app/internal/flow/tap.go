package flow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// acceptStands says an accept stands: of this attempt, with no retry after it but patrol's own and no reply to a question asked since.
func acceptStands(in *Input) bool {
	a := in.Accepted
	if a == nil || a.Attempt != in.Item.Attempt || in.AcceptRetrySeq > a.Seq {
		return false
	}

	return !slices.ContainsFunc(in.Asks, func(k tracker.Ask) bool {
		return k.ID > a.Ask && k.Answered != 0 && answerAction(&k) == tracker.ActReply
	})
}

// shape is the item's shape, an issue's review raised to what its changed files need unless the user skipped it.
func (in *Input) shape() tracker.Shape {
	if in.Item.Kind != tracker.KindIssue || in.Item.Extra.Skips[tracker.StepReview] != "" {
		return in.Item.Shape
	}

	return tracker.RaiseReview(&in.Item.Shape, in.Item.Category, in.Item.Size, in.Changed)
}

// Tap reason kinds: why a change waits for the user's tap.
const (
	ReasonProtected = "protected"
	ReasonRisky     = "risky"
	ReasonLandTap   = "land-tap"
	ReasonMockup    = "mockup"
	ReasonUnmet     = "unmet"
	ReasonRemoved   = "removed"
	ReasonUnasked   = "unasked"
	ReasonPlain     = "plain"
	ReasonDropped   = "dropped"
	ReasonAccepted  = "accepted"
	ReasonReload    = "reload"
	ReasonFeatureOn = "feature-on"

	ReasonGateReplay = "gate-replay"
	ReasonDefaults   = "defaults"
)

const (
	gateReplayListMax = 20 // how many commands of each gate replay list the ask names
	verdictDeny       = "deny"
	verdictAllow      = "allow"
)

// ReplayNeeded says an issue's change holds a non-test file under app/, which any gate verdict may rest on.
func ReplayNeeded(in *Input) bool {
	return in.Item.Kind == tracker.KindIssue && slices.ContainsFunc(in.Changed, func(p string) bool {
		return strings.HasPrefix(p, "app/") && !strings.HasSuffix(p, "_test.go") && !strings.Contains(p, "/testdata/")
	})
}

// ReplayPending says the change needs a gate replay of its tree and has none yet.
func ReplayPending(in *Input) bool { return in.GateReplay == nil && in.Tree != "" && ReplayNeeded(in) }

// gateReplayReason is the replay's tap reason: always for a change under app/internal/gate/, else only when a verdict
// changed, the replay failed or judged no call.
func gateReplayReason(in *Input) (Reason, bool) {
	g := in.GateReplay
	if g == nil || !ReplayNeeded(in) {
		return Reason{}, false
	}

	gateDiff := slices.ContainsFunc(in.Changed, func(p string) bool { return strings.HasPrefix(p, "app/internal/gate/") })
	if !gateDiff && g.Error == "" && g.Judged > 0 && len(g.NewlyAllowed)+len(g.NewlyRefused) == 0 {
		return Reason{}, false
	}

	return Reason{Kind: ReasonGateReplay, Items: gateReplayItems(g)}, true
}

// gateReplayItems are the replay's lines: the error, else both lists capped, then the counts, the builds and the tree.
func gateReplayItems(g *tracker.GateReplay) []string {
	var out []string

	if g.Error != "" {
		out = append(out, "the replay failed, its lists say nothing: "+g.Error)
	} else {
		for _, l := range []struct {
			title   string
			drifts  []tracker.GateDrift
			allowed bool
		}{{"newly allowed", g.NewlyAllowed, true}, {"newly refused", g.NewlyRefused, false}} {
			out = append(out, fmt.Sprintf("%s: %d", l.title, len(l.drifts)))

			for _, d := range l.drifts[:min(len(l.drifts), gateReplayListMax)] {
				was := cmp.Or(d.Was, "rules")
				if l.allowed && d.Now != verdictAllow {
					was += ", now " + cmp.Or(d.Now, "rules")
				}

				line := fmt.Sprintf("%#q (was %s)", d.Command, was)
				if d.Now == verdictDeny && d.Reason != "" {
					line += ": " + d.Reason
				}

				out = append(out, line)
			}

			if n := len(l.drifts) - gateReplayListMax; n > 0 {
				out = append(out, fmt.Sprintf("and %d more", n))
			}
		}
	}

	return append(out, fmt.Sprintf("%d recent calls judged, %d skipped (redacted, not Bash or without session facts)", g.Judged, g.Skipped),
		fmt.Sprintf("the worktree's build against the running build %s, tree %s", cmp.Or(g.Commit, "of unknown commit"), g.Tree))
}

// defaultsReason holds a change whose build shows another value in effect for a key, or could not be compared.
func defaultsReason(in *Input) (Reason, bool) {
	g := in.GateReplay
	if g == nil || !ReplayNeeded(in) || len(g.Defaults) == 0 && g.DefaultsError == "" {
		return Reason{}, false
	}

	var out []string

	if g.DefaultsError != "" {
		out = append(out, fmt.Sprintf("the values were not compared: %s, tree %s", g.DefaultsError, g.Tree))
	}

	for i := range g.Defaults {
		d := &g.Defaults[i]
		out = append(out, fmt.Sprintf("%#q", d.Feature+"."+d.Key+": "+cmp.Or(d.Was, "empty")+" → "+cmp.Or(d.Value, "empty")))
	}

	return Reason{Kind: ReasonDefaults, Items: out}, true
}

// Reason is one cause of a tap; Items are the paths, lines or removed features it lists.
type Reason struct {
	Kind  string   `json:"kind"`
	Items []string `json:"items,omitempty"`
}

// uncovered are the reasons no approved reason of the same kind covers, item for item.
func uncovered(reasons, approved []Reason) []Reason {
	return slices.DeleteFunc(slices.Clone(reasons), func(r Reason) bool {
		return slices.ContainsFunc(approved, func(a Reason) bool {
			return a.Kind == r.Kind && !slices.ContainsFunc(r.Items, func(it string) bool { return !slices.Contains(a.Items, it) })
		})
	})
}

// TapReasons are why only the user's tap lands the change, one per kind; none when it lands alone.
func TapReasons(in *Input) []Reason {
	var out []Reason

	if paths := slices.DeleteFunc(slices.Clone(in.Changed), func(p string) bool { return !tracker.Protected(p) }); len(paths) > 0 {
		out = append(out, Reason{Kind: ReasonProtected, Items: paths})
	}

	risky := tracker.RiskyOf(in.Changed)
	for _, p := range in.Stops {
		if !slices.Contains(risky, p) {
			risky = append(risky, p)
		}
	}

	if len(risky) > 0 {
		out = append(out, Reason{Kind: ReasonRisky, Items: risky})
	}

	if len(in.Plain) > 0 {
		out = append(out, Reason{Kind: ReasonPlain, Items: in.Plain})
	}

	if len(in.Dropped) > 0 {
		out = append(out, Reason{Kind: ReasonDropped, Items: in.Dropped})
	}

	if len(in.StartsOn) > 0 {
		out = append(out, Reason{Kind: ReasonFeatureOn, Items: in.StartsOn})
	}

	if in.Item.Shape.Design == tracker.DesignMockup {
		out = append(out, Reason{Kind: ReasonMockup})
	}

	unasked := UnaskedOf(in)
	if len(unasked) > 0 {
		out = append(out, Reason{Kind: ReasonUnasked, Items: slices.Clone(unasked)})
	}

	removed := slices.DeleteFunc(slices.Clone(RemovedOf(in)), func(it string) bool { return slices.Contains(unasked, it) })
	if len(removed) > 0 {
		out = append(out, Reason{Kind: ReasonRemoved, Items: removed})
	}

	if acceptStands(in) {
		line := in.Accepted.Actor
		if in.Accepted.Text != "" {
			line += ": " + in.Accepted.Text
		}

		out = append(out, Reason{Kind: ReasonAccepted, Items: []string{line}})
	}

	if in.Item.Shape.Reload {
		out = append(out, Reason{Kind: ReasonReload})
	}

	if r, ok := gateReplayReason(in); ok {
		out = append(out, r)
	}

	if r, ok := defaultsReason(in); ok {
		out = append(out, r)
	}

	return out
}

// RemovedOf is what the newest code round that ended done says the branch takes out.
func RemovedOf(in *Input) []string {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step == tracker.StepCode && s.Ended != 0 && s.Result == tracker.ResDone {
			return s.Output.Removed
		}
	}

	return nil
}

// UnaskedOf is what the newest review says the diff takes out, none once a code round ended done after it.
func UnaskedOf(in *Input) []string {
	for k := range slices.Backward(in.Steps) {
		s := &in.Steps[k]
		if s.Step == tracker.StepCode && s.Ended != 0 && s.Result == tracker.ResDone {
			return nil
		}

		if s.Step == tracker.StepReview && s.Ended != 0 {
			return s.Output.Removed
		}
	}

	return nil
}
