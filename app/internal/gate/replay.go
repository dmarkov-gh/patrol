package gate

import (
	"cmp"
	"errors"
	"fmt"

	"patrol/internal/secret"
)

type (
	// Drift is a stored call the current policy judges otherwise: Was is the stored verdict, Now and Reason the new one.
	Drift struct {
		Call   Call
		Was    string
		Now    string
		Reason string
	}

	// ReplayResult is the drifts of a replay; Skipped calls hold a redacted command and NoSnapshot calls lack the
	// session facts they were judged with, and neither is judged.
	ReplayResult struct {
		Total        int
		Skipped      int
		NoSnapshot   int
		NewlyAllowed []Drift
		NewlyRefused []Drift
	}

	// Snapshot is the session-dependent part of the Env a call was judged with; the rest is rebuilt from config and the
	// session's name.
	Snapshot struct {
		Cwd         string   `json:"cwd,omitempty"`
		Worktree    string   `json:"worktree,omitempty"`
		Drafts      string   `json:"drafts,omitempty"`
		Frozen      bool     `json:"frozen,omitempty"`
		RootStep    bool     `json:"root_step,omitempty"`
		Lane        string   `json:"lane,omitempty"`
		DesignLane  string   `json:"design_lane,omitempty"`
		DesignSweep string   `json:"design_sweep,omitempty"`
		DesignDump  string   `json:"design_dump,omitempty"`
		StepLane    string   `json:"step_lane,omitempty"`
		Sketch      string   `json:"sketch,omitempty"`
		ChatTree    string   `json:"chat_tree,omitempty"`
		ChatTrees   []string `json:"chat_trees,omitempty"`
		ChatRun     string   `json:"chat_run,omitempty"`
		ToolResults string   `json:"tool_results,omitempty"`

		Unsandboxed bool `json:"unsandboxed,omitempty"`
	}

	// Verdict is one call's verdict as `audit judge` prints it.
	Verdict struct {
		ID      int64  `json:"id"`
		Verdict string `json:"verdict"`
		Reason  string `json:"reason"`
	}
)

// ErrVerdicts is a verdict set that does not answer the calls sent, one verdict per call in order.
var ErrVerdicts = errors.New("the verdicts do not match the calls")

func SnapshotOf(env *Env) *Snapshot {
	return &Snapshot{
		Cwd: env.Cwd, Worktree: env.Worktree, Drafts: env.Drafts, Frozen: env.Frozen, RootStep: env.RootStep,
		Lane: env.Lane, DesignLane: env.DesignLane, DesignSweep: env.DesignSweep, StepLane: env.StepLane,
		Sketch: env.Sketch, ChatTree: env.ChatTree, ChatTrees: env.ChatTrees, ChatRun: env.ChatRun,
		DesignDump: env.DesignDump, ToolResults: env.ToolResults, Unsandboxed: env.Unsandboxed,
	}
}

func (s *Snapshot) Apply(env *Env) {
	env.Cwd, env.Worktree, env.Drafts, env.Frozen, env.RootStep = s.Cwd, s.Worktree, s.Drafts, s.Frozen, s.RootStep
	env.Lane, env.DesignLane, env.StepLane, env.Sketch = s.Lane, s.DesignLane, s.StepLane, s.Sketch
	env.DesignSweep, env.DesignDump = s.DesignSweep, s.DesignDump
	env.ChatTree, env.ChatTrees, env.ChatRun = s.ChatTree, s.ChatTrees, s.ChatRun
	env.ToolResults, env.Unsandboxed = s.ToolResults, s.Unsandboxed
}

// Judgeable are the calls a replay judges: Bash ones, neither redacted nor without a snapshot; noSnapshot counts those
// without one, skipped the rest.
func Judgeable(calls []Call) (judged []Call, skipped, noSnapshot int) {
	for i := range calls {
		switch {
		case calls[i].Command == secret.Redacted || cmp.Or(calls[i].Tool, toolBash) != toolBash:
			skipped++
		case calls[i].Env == nil:
			noSnapshot++
		default:
			judged = append(judged, calls[i])
		}
	}

	return judged, skipped, noSnapshot
}

// Judge judges each judgeable call as BashHook does, under the Env env gives for its session with the call's snapshot
// restored over it.
func Judge(calls []Call, env func(session string) Env) []Verdict {
	judged, _, _ := Judgeable(calls)
	out := make([]Verdict, 0, len(judged))

	for i := range judged {
		c := &judged[i]
		e := env(c.Session)
		c.Env.Apply(&e)

		d := ForSession(e.Roles, judgeCall(c.Command, c.Session, e), c.Session)
		out = append(out, Verdict{ID: c.ID, Verdict: d.Verdict, Reason: d.Reason})
	}

	return out
}

// Replay judges each stored call again and lists the calls the policy now allows or no longer refuses, and now
// refuses that it did not.
func Replay(calls []Call, env func(session string) Env) ReplayResult {
	judged, _, _ := Judgeable(calls)
	was := make([]Verdict, 0, len(judged))

	for i := range judged {
		was = append(was, Verdict{ID: judged[i].ID, Verdict: judged[i].Verdict, Reason: judged[i].Reason})
	}

	res, _ := Compare(calls, was, Judge(calls, env)) // both answer the judgeable calls in order

	return res
}

// Compare lists the judgeable calls whose verdict was and now differ: newly allowed when now allows or a refusal is
// gone, newly refused when now refuses; ErrVerdicts when either does not hold one verdict per judgeable call, in order.
func Compare(calls []Call, was, now []Verdict) (ReplayResult, error) {
	judged, skipped, noSnapshot := Judgeable(calls)
	res := ReplayResult{Total: len(calls), Skipped: skipped, NoSnapshot: noSnapshot}

	for _, side := range []struct {
		name string
		vs   []Verdict
	}{{"was", was}, {"now", now}} {
		if len(side.vs) != len(judged) {
			return res, fmt.Errorf("%w: %s holds %d verdicts for %d calls", ErrVerdicts, side.name, len(side.vs), len(judged))
		}

		for i := range judged {
			if side.vs[i].ID != judged[i].ID {
				return res, fmt.Errorf("%w: %s answers call %d with call %d", ErrVerdicts, side.name, judged[i].ID, side.vs[i].ID)
			}
		}
	}

	for i := range judged {
		drift := Drift{Call: judged[i], Was: was[i].Verdict, Now: now[i].Verdict, Reason: now[i].Reason}

		switch {
		case drift.Now == Allow && drift.Was != Allow, drift.Was == Deny && drift.Now != Deny:
			res.NewlyAllowed = append(res.NewlyAllowed, drift)
		case drift.Now == Deny && drift.Was != Deny:
			res.NewlyRefused = append(res.NewlyRefused, drift)
		}
	}

	return res, nil
}
