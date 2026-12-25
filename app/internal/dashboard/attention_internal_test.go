package dashboard

import (
	"testing"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/mrwatch"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

func TestPartClass(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		state tracker.State
		wait  string
		step  string
		want  string
	}{
		{tracker.StateWorking, "", tracker.StepPlan, ClassWork},
		{tracker.StateWorking, "", tracker.StepCode, ClassWork},
		{tracker.StateWorking, "", tracker.StepMake, ClassWork},
		{tracker.StateWorking, "", tracker.StepDraft, ClassWork},
		{tracker.StateWorking, "", tracker.StepShip, ClassYou},
		{tracker.StateWorking, "", tracker.StepPost, ClassYou},
		{tracker.StateWorking, "", tracker.StepCI, ClassSoon},
		{tracker.StateWorking, "", tracker.StepMerged, ClassAfter},
		{tracker.StateWorking, "", tracker.StepRollout, ClassAfter},
		{tracker.StateWorking, "", tracker.StepTeamReview, ClassAway},
		{tracker.StateWorking, "", "", ClassWork},
		{tracker.StateNew, "", "", ClassAway},
		{tracker.StateWaiting, tracker.WaitDep, "", ClassAway},
		{tracker.StateAsking, "", tracker.StepCode, ClassYou},
		{tracker.StateWaiting, tracker.WaitUserAction, tracker.StepCI, ClassYou},
		{tracker.StateWaiting, tracker.WaitFeature, tracker.StepChecks, ClassWork},
		{tracker.StateWaiting, tracker.WaitDeferred, tracker.StepDraft, ClassAway},
	} {
		x := &tracker.Item{ID: 1, State: c.state, Waiting: tracker.Waiting{Reason: c.wait}}

		step := tracker.NewestStep{Step: c.step}
		if c.wait == tracker.WaitDeferred {
			step.Ended = 1
		}

		if got := NewSidePart(x, step, time.Now(), DefaultLimits().StallAfter).Class; got != c.want {
			t.Errorf("%s %s %q: class %s, want %s", c.state, c.wait, c.step, got, c.want)
		}
	}
}

func TestPartStalled(t *testing.T) {
	t.Parallel()

	now := time.Unix(10_000, 0)
	x := &tracker.Item{ID: 1, State: tracker.StateWorking}

	for _, c := range []struct {
		ended int64
		want  string
	}{
		{0, ClassWork},
		{now.Add(-time.Minute).Unix(), ClassWork},
		{now.Add(-time.Hour).Unix(), ClassStalled},
	} {
		if got := NewSidePart(x, tracker.NewestStep{Step: tracker.StepPlan, Ended: c.ended}, now, DefaultLimits().StallAfter).Class; got != c.want {
			t.Errorf("ended %d: class %s, want %s", c.ended, got, c.want)
		}
	}

	asking := &tracker.Item{ID: 1, State: tracker.StateAsking}
	if got := NewSidePart(asking, tracker.NewestStep{Step: tracker.StepPlan, Ended: 1}, now, DefaultLimits().StallAfter).Class; got != ClassYou {
		t.Errorf("asking part: class %s", got)
	}

	stage := tasks.StageParts
	task := &tasks.Task{Stage: &stage}

	if !taskVisible(task, []SidePart{{Class: ClassStalled}}, 0, 0) || taskMoved(task, []SidePart{{Class: ClassStalled}}, 0, 0) {
		t.Error("a stalled part shows its task as idle")
	}
}

func TestPartAwaitMergeLabel(t *testing.T) {
	t.Parallel()

	x := &tracker.Item{ID: 1, State: tracker.StateWorking}

	merged := NewSidePart(x, tracker.NewestStep{Step: tracker.StepMerged}, time.Now(), DefaultLimits().StallAfter)
	if merged.Step != "awaits merge" || merged.Class != ClassAfter {
		t.Errorf("merged step: %q %s", merged.Step, merged.Class)
	}

	code := NewSidePart(x, tracker.NewestStep{Step: tracker.StepCode}, time.Now(), DefaultLimits().StallAfter)
	if code.Step != tracker.StepCode {
		t.Errorf("code step: %q", code.Step)
	}
}

func TestMergeBlock(t *testing.T) {
	t.Parallel()

	const unresolved = "discussions_not_resolved"

	for _, c := range []struct {
		name string
		mr   mrwatch.MROut
		want string
	}{
		{"no approval", mrwatch.MROut{MergeStatus: "mergeable"}, "no approval"},
		{"threads", mrwatch.MROut{Approvals: 1, MergeStatus: unresolved, Unresolved: 4}, "4 open threads"},
		{"both", mrwatch.MROut{MergeStatus: unresolved, Unresolved: 4}, "no approval · 4 open threads"},
		{"one thread", mrwatch.MROut{Approvals: 1, MergeStatus: unresolved, Unresolved: 1}, "1 open thread"},
		{"mergeable", mrwatch.MROut{Approvals: 1, MergeStatus: "mergeable"}, ""},
		{"no review", mrwatch.MROut{NoReview: true, MergeStatus: "mergeable"}, ""},
		{"running pipeline", mrwatch.MROut{Pipeline: new("running"), MergeStatus: unresolved, Unresolved: 4}, "ci"},
		{"failed pipeline", mrwatch.MROut{Pipeline: new("failed")}, "ci failed"},
		{"lost approval", mrwatch.MROut{Unapproved: true, MergeStatus: unresolved, Unresolved: 1}, "approval reset · 1 open thread"},
	} {
		if got := mergeBlock(&c.mr); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTeamState(t *testing.T) {
	t.Parallel()

	ann := []string{"ann"}

	for _, c := range []struct {
		name        string
		mr          mrwatch.MROut
		label, tone string
	}{
		{"draft over a failed pipeline", mrwatch.MROut{Draft: true, Pipeline: new("failed")}, "MR draft", features.ToneYou},
		{"failed over threads", mrwatch.MROut{Pipeline: new("failed"), MergeStatus: statusThreads, Unresolved: 2}, "ci failed", features.ToneFail},
		{"canceled", mrwatch.MROut{Pipeline: new("canceled")}, "ci failed", features.ToneFail},
		{"running over threads", mrwatch.MROut{Pipeline: new("running"), MergeStatus: statusThreads, Unresolved: 2}, "ci", features.ToneWork},
		{"pending", mrwatch.MROut{Pipeline: new("pending")}, "ci", features.ToneWork},
		{"threads over no reviewer", mrwatch.MROut{MergeStatus: statusThreads, Unresolved: 1}, "1 open thread", features.ToneTeam},
		{"threads that do not block the merge", mrwatch.MROut{MergeStatus: "not_approved", Unresolved: 2, Reviewers: ann},
			"2 open threads", features.ToneTeam},
		{"no reviewer", mrwatch.MROut{Pipeline: new("success")}, "no reviewer", features.ToneYou},
		{"manual passes", mrwatch.MROut{Pipeline: new("manual"), Reviewers: ann}, "awaits review", features.ToneTeam},
		{"skipped passes", mrwatch.MROut{Pipeline: new("skipped"), Reviewers: ann}, "awaits review", features.ToneTeam},
		{"approved without a reviewer", mrwatch.MROut{Approvals: 1}, "awaits review", features.ToneTeam},
		{"no review repo", mrwatch.MROut{NoReview: true}, "awaits review", features.ToneTeam},
		{"lost approval without a reviewer", mrwatch.MROut{Unapproved: true}, "approval reset", features.ToneTeam},
	} {
		if label, tone := teamState(&c.mr); label != c.label || tone != c.tone {
			t.Errorf("%s: %q %s, want %q %s", c.name, label, tone, c.label, c.tone)
		}
	}
}

func TestSidebarVisibility(t *testing.T) {
	t.Parallel()

	part := func(step, class string) []SidePart { return []SidePart{{ID: 1, Step: step, Class: class}} }
	stage := func(s string) *string { return &s }

	for name, c := range map[string]struct {
		task    tasks.Task
		parts   []SidePart
		asks    int
		pending int
		want    bool
		idle    bool
	}{
		"only team review is idle":       {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: part(tracker.StepTeamReview, ClassAway), want: true, idle: true},
		"a team review beside code":      {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: append(part(tracker.StepTeamReview, ClassAway), SidePart{Class: ClassWork}), want: true},
		"ci is shown":                    {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: part(tracker.StepCI, ClassSoon), want: true},
		"queued parts are idle":          {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: part("", ClassAway), want: true, idle: true},
		"stalled parts are idle":         {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: part(tracker.StepCode, ClassStalled), want: true, idle: true},
		"research is hidden":             {task: tasks.Task{Stage: stage(tasks.StageResearch)}},
		"research with planner is shown": {task: tasks.Task{Stage: stage(tasks.StageResearch), Planner: true}, want: true},
		"design is shown":                {task: tasks.Task{Stage: stage(tasks.StageDesign)}, want: true},
		"release is shown":               {task: tasks.Task{Stage: stage(tasks.StageRelease)}, want: true},
		"a running step is shown":        {task: tasks.Task{Stage: stage(tasks.StageParts), Steps: []string{"item:1:coder:1"}}, want: true},
		"pending events are shown":       {task: tasks.Task{Stage: stage(tasks.StageResearch)}, pending: 1, want: true},
		"an asking part is shown":        {task: tasks.Task{Stage: stage(tasks.StageParts)}, parts: part("", ClassAway), asks: 1, want: true},
		"stopped is hidden":              {task: tasks.Task{Stage: stage(tasks.StageDesign), Stopped: true, Planner: true}, parts: part(tracker.StepCode, ClassWork)},
		"stopped parts are hidden":       {task: tasks.Task{Stage: stage(tasks.StageParts), Stopped: true}, parts: part("", ClassAway)},
		"stopped asking is shown":        {task: tasks.Task{Stage: stage(tasks.StageParts), Stopped: true, Asks: true}, want: true},
	} {
		if got := taskVisible(&c.task, c.parts, c.asks, c.pending); got != c.want {
			t.Errorf("%s: visible %v, want %v", name, got, c.want)
		}

		if got := c.want && !c.task.Stopped && !taskMoved(&c.task, c.parts, c.asks, c.pending); got != c.idle {
			t.Errorf("%s: idle %v, want %v", name, got, c.idle)
		}
	}
}

// The research chat opens on a task at any stage unless the planner runs or the chat is open; an open chat takes Start, restart,
// drop, purge and release away.
func TestTaskCanWithChat(t *testing.T) {
	t.Parallel()

	stage := func(s string) *string { return &s }

	for name, c := range map[string]struct {
		task                                       tasks.Task
		chat, start, begin, restart, release, drop bool
	}{
		"research without a row":       {task: tasks.Task{Stage: stage(tasks.StageResearch)}, chat: true, start: true, begin: true},
		"a task with parts reopens it": {task: tasks.Task{Stage: stage(tasks.StageParts), PlannerRan: true}, chat: true},
		"a live planner refuses it":    {task: tasks.Task{Stage: stage(tasks.StageParts), Planner: true, PlannerRan: true}, restart: true},
		"an open chat holds the task":  {task: tasks.Task{Stage: stage(tasks.StageResearch), Chat: "chat-A-1"}},
		"an open chat past the design": {task: tasks.Task{Stage: stage(tasks.StageRelease), PlannerRan: true, Chat: "chat-A-1"}},
		"an epic has no chat":          {task: tasks.Task{Stage: stage(tasks.StageResearch), Epic: true}},
		"a release stage releases":     {task: tasks.Task{Stage: stage(tasks.StageRelease), PlannerRan: true}, chat: true, release: true},
	} {
		b := newKeeper("").b

		if c.task.Status == nil {
			c.task.Status = stage("In Progress")
		}

		c.task.Key = "A-1"

		_, row := taskRow(&b, &c.task, taskInfo{})
		got := row.Can

		if got[dispatch.CmdTaskChat] != c.chat || got[dispatch.CmdStart] != c.start || got[web.CanBegin] != c.begin || got[dispatch.CmdRestart] != c.restart ||
			got[dispatch.CmdPurge] || got[dispatch.CmdRelease] != c.release || got[dispatch.CmdDrop] != c.drop || row.Chat != c.task.Chat {
			t.Errorf("%s: can %v, chat %q", name, got, row.Chat)
		}
	}
}

func TestTaskCanStopped(t *testing.T) {
	t.Parallel()

	stage := func(s string) *string { return &s }

	for name, c := range map[string]struct {
		task                                tasks.Task
		stop, resume, begin, start, restart bool
	}{
		"parts without a row starts, no begin on events": {task: tasks.Task{Stage: stage(tasks.StageParts)}, stop: true, start: true},
		"planner stops and restarts":                     {task: tasks.Task{Stage: stage(tasks.StageParts), Planner: true, PlannerRan: true}, stop: true, restart: true},
		"ended planner in parts offers no start":         {task: tasks.Task{Stage: stage(tasks.StageParts), PlannerRan: true}, stop: true},
		"ended planner in research offers no start":      {task: tasks.Task{Stage: stage(tasks.StageResearch), PlannerRan: true}, stop: true},
		"ended planner in design offers no start":        {task: tasks.Task{Stage: stage(tasks.StageDesign), PlannerRan: true}, stop: true},
		"stopped past design with a row resumes":         {task: tasks.Task{Stage: stage(tasks.StageParts), Stopped: true, PlannerRan: true}, resume: true},
		"stopped past design without a row resumes":      {task: tasks.Task{Stage: stage(tasks.StageParts), Stopped: true}, resume: true, start: true},
		"stopped in design with a row resumes":           {task: tasks.Task{Stage: stage(tasks.StageDesign), Stopped: true, PlannerRan: true}, resume: true},
		"stopped in design without a row starts":         {task: tasks.Task{Stage: stage(tasks.StageDesign), Stopped: true}, begin: true, start: true},
		"unstarted has nothing to stop":                  {task: tasks.Task{}, begin: true, start: true},
		"an epic does not stop":                          {task: tasks.Task{Stage: stage(tasks.StageParts), Epic: true}},
		"a led epic's planner stops":                     {task: tasks.Task{Stage: stage(tasks.StageDesign), Epic: true, Led: true, Planner: true, PlannerRan: true}, stop: true, restart: true},
	} {
		b := newKeeper("").b
		b.Watch = []mrwatch.TaskOut{{Key: "", Pending: []string{"x"}}}
		c.task.Status = stage("In Progress")

		_, row := taskRow(&b, &c.task, taskInfo{})
		got := row.Can

		if got[dispatch.CmdStop] != c.stop || got[dispatch.CmdTaskResume] != c.resume || got[web.CanBegin] != c.begin || got[dispatch.CmdStart] != c.start ||
			got[dispatch.CmdRestart] != c.restart {
			t.Errorf("%s: can %v", name, got)
		}
	}
}
