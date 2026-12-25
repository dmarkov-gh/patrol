package release

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/card"
	"patrol/internal/cmux"
	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/taskitem"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/testkit"
)

func TestRolloutNoticeIsInfo(t *testing.T) {
	t.Parallel()

	p := rebaseTestPatrol(t, &rebaseGitLab{})
	ctx := t.Context()

	if err := p.noteRollout(ctx, "DEMO-1", "rollout:m", "v1.0.0", "rollout opened"); err != nil {
		t.Fatal(err)
	}

	var action int

	err := p.db().QueryRowContext(ctx, `SELECT action FROM mr_event WHERE task_key = 'DEMO-1' AND text = 'rollout opened'`).Scan(&action)
	if err != nil || action != 0 {
		t.Fatalf("notice action = %d, err = %v, want an info event", action, err)
	}

	if _, seen, _ := p.host.MarkTime(ctx, "rollout:m"); !seen {
		t.Error("mark not set")
	}
}

func TestLateNote(t *testing.T) {
	t.Parallel()

	now := time.Unix(100000, 0)
	check := func(late time.Duration) *rollouts.Check {
		return &rollouts.Check{RolloutID: 3, Name: "30m", DueAt: now.Add(-late).Unix()}
	}
	plain := &rollouts.Rollout{Checks: []rollouts.Check{{Name: "30m"}}}
	paused := &rollouts.Rollout{Checks: []rollouts.Check{{Name: "30m", Text: "paused"}}}

	tests := map[string]struct {
		o    *rollouts.Rollout
		c    *rollouts.Check
		held bool
		want string
	}{
		"on time":  {plain, check(10 * time.Second), false, ""},
		"away":     {plain, check(38 * time.Minute), false, " (38m0s late: patrol was paused or not running)"},
		"held":     {plain, check(5 * time.Minute), true, " (5m0s late: waited for 2 running checks)"},
		"requeued": {paused, check(40 * time.Minute), false, " (40m0s late: requeued after a pause)"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p := &Releaser{held: map[string]int{}}
			if tt.held {
				p.held["3/30m"] = 2
			}

			if got := p.lateNote(tt.o, tt.c, now); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRolloutEvery(t *testing.T) {
	t.Parallel()

	p := &Releaser{cfg: &Config{RolloutPace: Pace{Every: time.Minute, Quiet: 15 * time.Minute}}}
	now := time.Unix(10000, 0)
	due := func(d time.Duration) []rollouts.Check { return []rollouts.Check{{DueAt: now.Add(d).Unix()}} }

	tests := map[string]struct {
		list []*rollouts.Rollout
		want time.Duration
	}{
		"none":           {nil, 15 * time.Minute},
		"done":           {[]*rollouts.Rollout{{Status: rollouts.Done}}, 15 * time.Minute},
		"deploying":      {[]*rollouts.Rollout{{Status: rollouts.Deploying}}, time.Minute},
		"check runs":     {[]*rollouts.Rollout{{Status: rollouts.Running, Checks: []rollouts.Check{{StartedAt: 1, DueAt: 1}}}}, time.Minute},
		"due in 6m":      {[]*rollouts.Rollout{{Status: rollouts.Running, Ref: "v1.0.1", Checks: due(6 * time.Minute)}}, 6 * time.Minute},
		"due in 6h":      {[]*rollouts.Rollout{{Status: rollouts.Running, Ref: "v1.0.1", Checks: due(6 * time.Hour)}}, 15 * time.Minute},
		"overdue":        {[]*rollouts.Rollout{{Status: rollouts.Running, Ref: "v1.0.1", Checks: due(-time.Minute)}}, time.Minute},
		"branch running": {[]*rollouts.Rollout{{Status: rollouts.Running, Ref: "DEMO-1-x", Checks: due(20 * time.Minute)}}, time.Minute},
		"stopped, due":   {[]*rollouts.Rollout{{Status: rollouts.Stopped, Checks: due(time.Minute)}}, 15 * time.Minute},
	}

	for name, tt := range tests {
		if got := p.RolloutEvery(tt.list, now); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}

func TestDisplacedBy(t *testing.T) {
	t.Parallel()

	branch := func(status, base string, checks ...rollouts.Check) *rollouts.Rollout {
		return &rollouts.Rollout{ID: 5, Env: "stage", Service: "x", Ref: "DEMO-1-x", Status: status, Base: base, Checks: checks}
	}
	newer := &rollouts.Rollout{ID: 6, Env: "stage", Service: "x", Status: rollouts.Deploying}
	others := []*rollouts.Rollout{
		{ID: 5, Env: "stage", Service: "x", Ref: "DEMO-1-x", Status: rollouts.Running},
		{ID: 7, Env: "stage", Service: "y", Status: rollouts.Running},
		{ID: 3, Env: "stage", Service: "x", Status: rollouts.Running},
	}
	newerRunning := &rollouts.Rollout{ID: 8, Env: "stage", Service: "x", Status: rollouts.Running}

	tests := map[string]struct {
		o    *rollouts.Rollout
		tags []string
		list []*rollouts.Rollout
		want string
	}{
		"tag ref":           {&rollouts.Rollout{Ref: "v1.0.1", Status: rollouts.Running}, []string{"v1.0.2"}, nil, ""},
		"branch serving":    {branch(rollouts.Deploying, "v1"), []string{"demo-1-x-abc"}, nil, ""},
		"nothing ready":     {branch(rollouts.Deploying, "v1"), nil, nil, ""},
		"base unknown":      {branch(rollouts.Deploying, ""), []string{"v2"}, nil, ""},
		"base tag only":     {branch(rollouts.Deploying, "v1,v0"), []string{"v0"}, nil, ""},
		"new tag deploying": {branch(rollouts.Deploying, "v1"), []string{"v1", "v2"}, others, "v2"},
		"running replaced":  {branch(rollouts.Running, "v1"), []string{"v2"}, others, "v2"},
		"running, other deployment keeps base tag": {branch(rollouts.Running, "v1,v0"), []string{"v0"}, nil, ""},
		"running, base unknown":                    {branch(rollouts.Running, ""), []string{"v2"}, nil, ""},
		"newer running":                            {branch(rollouts.Running, "v1"), []string{"v2"}, []*rollouts.Rollout{newerRunning}, ""},
		"newer stopped":                            {branch(rollouts.Deploying, "v1"), []string{"v2"}, []*rollouts.Rollout{{ID: 6, Env: "stage", Service: "x", Status: rollouts.Stopped}}, "v2"},
		"running check starts":                     {branch(rollouts.Running, "v1", rollouts.Check{StartedAt: 1}), []string{"v2"}, nil, ""},
		"newer deploy":                             {branch(rollouts.Deploying, "v1"), []string{"v2"}, []*rollouts.Rollout{newer}, ""},
		"stopped":                                  {branch(rollouts.Stopped, "v1"), []string{"v2"}, nil, ""},
	}

	for name, tt := range tests {
		if got := testConfig().displacedBy(tt.o, tt.tags, tt.list); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestReplacedTag(t *testing.T) {
	t.Parallel()

	tag := func(status string) *rollouts.Rollout {
		return &rollouts.Rollout{ID: 5, Env: "stage", Service: "x", Ref: "v1.0.1", Status: status}
	}
	newerRunning := &rollouts.Rollout{ID: 8, Env: "stage", Service: "x", Status: rollouts.Running}

	tests := map[string]struct {
		o    *rollouts.Rollout
		tags []string
		list []*rollouts.Rollout
		want string
	}{
		"replaced":         {tag(rollouts.Running), []string{"v1.0.2"}, nil, "v1.0.2"},
		"still served":     {tag(rollouts.Running), []string{"v1.0.1"}, nil, ""},
		"among several":    {tag(rollouts.Running), []string{"v1.0.2", "v1.0.1"}, nil, ""},
		"deploying":        {tag(rollouts.Deploying), []string{"v1.0.2"}, nil, ""},
		"branch ref":       {&rollouts.Rollout{Ref: "DEMO-1-x", Status: rollouts.Running}, []string{"v1.0.2"}, nil, ""},
		"nothing ready":    {tag(rollouts.Running), nil, nil, ""},
		"branch image":     {tag(rollouts.Running), []string{"demo-1-x-abc123"}, nil, ""},
		"tag after branch": {tag(rollouts.Running), []string{"demo-1-x-abc123", "v1.0.2"}, nil, "v1.0.2"},
		"newer recorded":   {tag(rollouts.Running), []string{"v1.0.2"}, []*rollouts.Rollout{newerRunning}, ""},
	}

	for name, tt := range tests {
		if got := testConfig().replacedTag(tt.o, tt.tags, tt.list); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

func TestDeployClass(t *testing.T) {
	t.Parallel()

	for status, want := range map[string]string{"": "", "manual": "", "created": "", "pending": "started", "running": "started", "success": "done", "failed": "failed"} {
		if got := deployClass(status); got != want {
			t.Errorf("%q: %q, want %q", status, got, want)
		}
	}
}

func TestCommitKeys(t *testing.T) {
	t.Parallel()

	titles := []string{"[DEMO-2] b", "[DEMO-1] a", "Merge branch x", "[DEMO-2] b2", "[NOTASK-x] n"}
	if got := testConfig().Release.keys(titles, "DEMO-1"); !slices.Equal(got, []string{"DEMO-2"}) {
		t.Errorf("got %v", got)
	}
}

func TestServesRef(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		tag, ref string
		want     bool
	}{
		{"v1.3.21", "v1.3.21", true},
		{"v1.3.2", "v1.3.21", false},
		{"demo-7-logging-linux-amd64", "DEMO-7-logging", true},
		{"demo-7-linux-amd64", "DEMO-7-logging", false},
	} {
		if got := servesRef(c.tag, c.ref); got != c.want {
			t.Errorf("servesRef(%q, %q) = %v", c.tag, c.ref, got)
		}
	}
}

func TestReadyImageTags(t *testing.T) {
	t.Parallel()

	// x is a Deployment scaled to 0 beside a settled Rollout, y has two live ReplicaSets, z is not ready.
	out := []byte(`{"items": [
		{"metadata": {"name": "x-1", "generation": 4, "ownerReferences": [{"kind": "Deployment", "name": "x", "controller": true}]},
		 "spec": {"replicas": 0, "template": {"spec": {"containers": [{"image": "r/x:v0"}]}}}, "status": {"observedGeneration": 4, "replicas": 0}},
		{"metadata": {"name": "x-2", "generation": 2, "ownerReferences": [{"kind": "Rollout", "name": "x", "controller": true}]},
		 "spec": {"replicas": 2, "template": {"metadata": {"labels": {"planner.example/app-commit": "abcd1234"}}, "spec": {"containers": [{"image": "r/x:v1"}]}}},
		 "status": {"observedGeneration": 2, "replicas": 2, "readyReplicas": 2}},
		{"metadata": {"name": "y-1", "ownerReferences": [{"kind": "Rollout", "name": "y", "controller": true}]},
		 "spec": {"replicas": 1, "template": {"spec": {"containers": [{"image": "r/y:v1"}]}}}, "status": {"replicas": 1, "readyReplicas": 1}},
		{"metadata": {"name": "y-2", "ownerReferences": [{"kind": "Rollout", "name": "y", "controller": true}]},
		 "spec": {"replicas": 1, "template": {"spec": {"containers": [{"image": "r/y:v2"}]}}}, "status": {"replicas": 1, "readyReplicas": 1}},
		{"metadata": {"name": "z-1"}, "spec": {"replicas": 2, "template": {"spec": {"containers": [{"image": "r/z:v3"}]}}},
		 "status": {"replicas": 2, "readyReplicas": 1}}]}`)

	imgs, err := readyImageTags(out, "planner.example/app-commit")
	if err != nil || len(imgs) != 1 || imgs[0] != (image{Tag: "v1", Commit: "abcd1234"}) {
		t.Fatalf("images %v %v", imgs, err)
	}

	imgs, err = readyImageTags(out, "")
	if err != nil || len(imgs) != 1 || imgs[0] != (image{Tag: "v1"}) {
		t.Fatalf("no label: images %v %v", imgs, err)
	}
}

func TestSpecImageTags(t *testing.T) {
	t.Parallel()

	out := []byte(`{"items": [
		{"metadata": {"name": "y-1"}, "spec": {"replicas": 0, "template": {"spec": {"containers": [{"image": "r/y:v0"}]}}}},
		{"metadata": {"name": "y-2", "ownerReferences": [{"kind": "Rollout", "name": "y", "controller": true}]},
		 "spec": {"replicas": 1, "template": {"spec": {"containers": [{"image": "r/y:v1"}]}}}},
		{"metadata": {"name": "y-3", "ownerReferences": [{"kind": "Rollout", "name": "y", "controller": true}]},
		 "spec": {"replicas": 2, "template": {"spec": {"containers": [{"image": "r/y:v2"}]}}},
		 "status": {"replicas": 2, "readyReplicas": 1}}]}`)

	imgs, err := specImageTags(out, "")
	if err != nil || !slices.Equal(tags(imgs), []string{"v1", "v2"}) {
		t.Fatalf("images %v %v", imgs, err)
	}
}

func TestServesDeploy(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		img  image
		o    rollouts.Rollout
		want bool
	}{
		{"same tag, old commit", image{"b-1-x", "11111111"}, rollouts.Rollout{Ref: "B-1-x", SHA: "22222222aaaa"}, false},
		{"new commit", image{"b-1-x", "22222222"}, rollouts.Rollout{Ref: "B-1-x", SHA: "22222222aaaa"}, true},
		{"no label", image{Tag: "b-1-x"}, rollouts.Rollout{Ref: "B-1-x", SHA: "22222222aaaa"}, true},
		{"no sha", image{"b-1-x", "11111111"}, rollouts.Rollout{Ref: "B-1-x"}, true},
		{"tag ref", image{"v1.2.3", "11111111"}, rollouts.Rollout{Ref: "v1.2.3", SHA: "22222222aaaa"}, true},
	} {
		if got := testConfig().servesDeploy(c.img, &c.o); got != c.want {
			t.Errorf("%s: servesDeploy = %v", c.name, got)
		}
	}
}

func TestRolloutOffsets(t *testing.T) {
	t.Parallel()

	c := &Config{RolloutChecks: map[string][]string{"tag": {"0m", "24h"}, "branch": {"soon"}, "later": {"6h"}}}

	got, err := c.Offsets(refTag)
	if err != nil || len(got) != 2 || got[1].Name != "24h" || got[1].After != 24*time.Hour {
		t.Fatalf("tag %+v %v", got, err)
	}

	if _, err = c.Offsets(refBranch); err == nil {
		t.Fatal("branch: no error for a bad offset")
	}

	if got := c.rolloutChecks("gitlab/g/x", "v1.2.3"); len(got) != 2 {
		t.Fatalf("checks %v", got)
	}

	if got := c.LaterOffsets(); len(got) != 1 || got[0].Name != "6h" || got[0].After != 6*time.Hour {
		t.Fatalf("later %+v", got)
	}
}

func TestPickOffsetsAndChoicesConfig(t *testing.T) {
	t.Parallel()

	s := DefaultSettings()
	noErr(t, s.Initialize())
	noErr(t, s.Validate())

	want := map[string][]string{choices: {"0m", "30m", "1h", "4h", "12h", "24h"}, refTag: {"0m", "30m"}, refBranch: {"0m", "30m"}}
	for kind, names := range want {
		if got := s.Config().RolloutChecks[kind]; !slices.Equal(got, names) {
			t.Errorf("default %s = %v, want %v", kind, got, names)
		}
	}

	for name, mutate := range map[string]func(*Settings){
		"preset outside choices": func(s *Settings) { s.Rollout.Checks[refTag] = []string{"0m", "2h"} },
		"empty choices":          func(s *Settings) { s.Rollout.Checks[choices] = nil },
		"repeated choice":        func(s *Settings) { s.Rollout.Checks[choices] = []string{"0m", "30m", "0m"} },
		"bad choice":             func(s *Settings) { s.Rollout.Checks[choices] = []string{"0m", "30m", "soon"} },
	} {
		bad := DefaultSettings()
		bad.Rollout.Checks = maps.Clone(bad.Rollout.Checks)
		mutate(bad)

		if err := bad.Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: Validate = %v", name, err)
		}
	}
}

func TestPickOffsets(t *testing.T) {
	t.Parallel()

	c := testConfig()

	got, err := c.PickOffsets([]string{"4h", "0m"})
	if err != nil || len(got) != 2 || got[0].Name != "0m" || got[1].Name != "4h" || got[1].After != 4*time.Hour {
		t.Fatalf("pick %+v %v", got, err)
	}

	for name, names := range map[string][]string{"empty": nil, "duplicate": {"0m", "0m"}, "unoffered": {"0m", "2h"}} {
		if _, err := c.PickOffsets(names); !errors.Is(err, ErrPick) {
			t.Errorf("%s: PickOffsets = %v", name, err)
		}
	}
}

func TestRolloutItemByPart(t *testing.T) {
	t.Parallel()

	c := card.Card{Key: "DEMO-9", Rollouts: []card.RolloutItem{
		{Env: "stage", Service: "pictures", Text: "any"},
		{Env: "stage", Service: "pictures", Part: "api", Text: "A"},
		{Env: "stage", Service: "pictures", Part: "projects", Text: "C"},
	}}
	row := func(branch string) card.Row {
		return card.Row{Repo: "backend/pictures", Branch: branch, State: card.Merged, MergeSHA: "abc"}
	}

	for branch, want := range map[string]string{"DEMO-9-api": "A", "DEMO-9-projects": "C", "DEMO-9-other": "any", "DEMO-9": "any"} {
		r := row(branch)
		if it, ok := rolloutItem(&c, &r, "stage"); !ok || it.Text != want {
			t.Errorf("%s: %+v %v, want %s", branch, it, ok, want)
		}
	}

	prodRow := row("DEMO-9-api")
	if _, ok := rolloutItem(&c, &prodRow, "prod"); ok {
		t.Error("prod matched a stage item")
	}

	c.Done = []card.Row{row("DEMO-9-api"), row("DEMO-9-projects")}
	if r, ok := mergedRow(&c, c.Rollouts[2]); !ok || r.Branch != "DEMO-9-projects" {
		t.Errorf("part row %+v %v", r, ok)
	}

	if _, ok := mergedRow(&c, c.Rollouts[0]); ok {
		t.Error("part-less item paired with one of two merged rows")
	}

	c.Done = c.Done[:1]
	if r, ok := mergedRow(&c, c.Rollouts[0]); !ok || r.Branch != "DEMO-9-api" {
		t.Errorf("single row %+v %v", r, ok)
	}
}

// A passed rollout closes the item that names its env and service as done by patrol; an undecided one leaves it open.
func TestPassedRolloutClosesItem(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), testReleaser(t)
	url := "https://gitlab.example/backend/pictures/-/merge_requests/5"

	noErr(t, p.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "T", Worktrees: []card.Row{
		{Repo: "backend/pictures", Branch: "DEMO-1", URL: url, State: card.Merged, MergeSHA: "abc"},
	}}, "Goal.\n"))

	stage, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "stage", Service: "pictures", Text: "logs"})
	noErr(t, err)

	prod, err := p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "prod", Service: "pictures", Text: "logs"})
	noErr(t, err)

	roll := func(env, verdict string) *rollouts.Rollout {
		return &rollouts.Rollout{ID: 7, Env: env, Service: "pictures", Checks: []rollouts.Check{{Name: "0m", Verdict: verdict}},
			MRs: []rollouts.MR{{Key: "DEMO-1", URL: url}}}
	}

	_, err = p.route(ctx, roll("stage", rollouts.Stopped), &rollouts.Check{Name: "0m", Verdict: rollouts.Stopped})
	noErr(t, err)

	open, err := taskitem.New(p.db()).Open(ctx, "DEMO-1")
	noErr(t, err)

	if len(open) != 2 {
		t.Fatalf("an undecided rollout closed an item: %+v", open)
	}

	_, err = p.route(ctx, roll("stage", rollouts.OK), &rollouts.Check{Name: "0m", Verdict: rollouts.OK})
	noErr(t, err)

	items, err := p.tasks.Items(ctx, "DEMO-1")
	noErr(t, err)

	byID := map[int64]taskitem.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}

	if got := byID[stage]; got.State != taskitem.StateDone || got.ClosedBy != taskitem.ByPatrol {
		t.Errorf("stage item %+v", got)
	}

	if got := byID[prod]; got.State != taskitem.StateOpen {
		t.Errorf("prod item %+v", got)
	}

	text, _ := os.ReadFile(p.cards.File("DEMO-1"))
	if !strings.Contains(string(text), "- [x] rollout: stage pictures — logs (#1)\n- [ ] rollout: prod pictures — logs (#2)\n") {
		t.Errorf("card\n%s", text)
	}
}

// An open rollout item of a done task follows its newest rollout, whose verdict came before the item was filed.
func TestLateItemsOfDoneTask(t *testing.T) {
	t.Parallel()

	const undecided = ""

	for name, c := range map[string]struct {
		stage, status string
		verdicts      []string // of the task's rollouts, oldest first
		want          string
	}{
		"passed":         {tasks.StageDone, "In Progress", []string{rollouts.OK}, taskitem.StateDone},
		"skipped":        {tasks.StageDone, "In Progress", []string{rollouts.Skipped}, taskitem.StateDropped},
		"failed":         {tasks.StageDone, "In Progress", []string{rollouts.Off}, taskitem.StateOpen},
		"passed first":   {tasks.StageDone, "In Progress", []string{rollouts.OK, undecided}, taskitem.StateOpen},
		"in work":        {tasks.StageParts, "In Progress", []string{rollouts.OK}, taskitem.StateOpen},
		"closed in Jira": {tasks.StageParts, "Done", []string{rollouts.OK}, taskitem.StateDone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, p, now := t.Context(), testReleaser(t), time.Unix(1000, 0)
			p.cards = card.New(&card.Config{Tracker: tasktracker.Settings{Statuses: tasktracker.Statuses{Done: []string{"Done"}}}}, p.paths, p.db())
			p.tasks = tasks.New(p.paths, p.db(), nil, nil, p.cards)
			url := "https://gitlab.example/backend/pictures/-/merge_requests/5"

			noErr(t, p.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "T", Status: c.status, Worktrees: []card.Row{
				{Repo: "backend/pictures", Branch: "DEMO-1", URL: url, State: card.Merged, MergeSHA: "abc"},
			}}, "Goal.\n"))

			_, err := p.db().ExecContext(ctx, `UPDATE task SET stage = ? WHERE key = 'DEMO-1'`, c.stage)
			noErr(t, err)

			for i, verdict := range c.verdicts {
				d := rollouts.Deploy{Repo: "backend/pictures", Service: "pictures", Env: "prod", Ref: fmt.Sprintf("v1.0.%d", i), SHA: "a"}
				id, oerr := p.rollouts.Open(ctx, &d, []rollouts.MR{{Key: "DEMO-1", URL: url}}, now)
				noErr(t, oerr)

				switch verdict {
				case undecided:
					noErr(t, p.rollouts.Wait(ctx, id))
				case rollouts.Skipped:
					noErr(t, p.rollouts.Wait(ctx, id))
					noErr(t, p.rollouts.Skip(ctx, id, now))
					noErr(t, p.rollouts.Routed(ctx, id, rollouts.Choice))
				default:
					noErr(t, p.rollouts.Stall(ctx, id, verdict, "checked", now, true))
				}
			}

			_, err = p.tasks.AddItem(ctx, "DEMO-1", &taskitem.Item{Kind: taskitem.KindRollout, Env: "prod", Service: "pictures", Text: "logs"})
			noErr(t, err)

			noErr(t, p.CheckRollouts(ctx, now, true, nil))

			items, err := p.tasks.Items(ctx, "DEMO-1")
			noErr(t, err)

			if got := items[0]; got.State != c.want || c.want != taskitem.StateOpen && got.ClosedBy != taskitem.ByPatrol {
				t.Errorf("item %+v, want %s", got, c.want)
			}
		})
	}
}

func TestHoldChecks(t *testing.T) {
	t.Parallel()

	ctx, now := t.Context(), time.Unix(100000, 0)
	p := testReleaser(t)
	p.cfg.RolloutParallel = 1

	ids := make([]int64, 0, 3)

	for _, svc := range []string{"a", "b", "c"} {
		id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "r/" + svc, Service: svc, Env: "prod", Ref: "v1", SHA: "abc"}, nil, now)
		noErr(t, err)
		p.pick(t, id, now, []rollouts.Offset{{Name: "0m"}})

		ids = append(ids, id)
	}

	noErr(t, p.rollouts.Start(ctx, ids[0], "0m", now))

	for range 2 {
		noErr(t, p.startDueChecks(ctx, now))

		if len(p.held) != 2 {
			t.Fatalf("held %v, want 2 entries", p.held)
		}
	}

	if n := p.testHost().count("2 due wait for 1 running"); n != 1 {
		t.Errorf("said %d held lines, want 1: %q", n, p.testHost().said)
	}

	noErr(t, p.rollouts.Cancel(ctx, ids[2], now))
	noErr(t, p.startDueChecks(ctx, now))

	if _, ok := p.held[fmt.Sprintf("%d/0m", ids[1])]; !ok || len(p.held) != 1 {
		t.Errorf("held %v, want only rollout %d", p.held, ids[1])
	}
}

// profileReleaser is a releaser whose sessions run on the patrol and work profiles in different dirs.
func profileReleaser(t *testing.T) (p *Releaser, patrolDir, workDir string) {
	t.Helper()

	p = testReleaser(t)
	patrolDir, workDir = filepath.Join(t.TempDir(), "patrol"), filepath.Join(t.TempDir(), "work")
	p.sessions = session.NewWith(p.paths, p.db(), testRoles, nil, &session.Profiles{
		Dirs: map[string]session.Profile{session.RoutePatrol: {ConfigDir: patrolDir}, session.RouteWork: {ConfigDir: workDir}}})

	return p, patrolDir, workDir
}

// keptRollout is a rollout with one check due, its conversation kept on profile; the transcript is written when
// withLog is set.
func keptRollout(t *testing.T, p *Releaser, profile string, withLog bool) *rollouts.Rollout {
	t.Helper()

	ctx, now := t.Context(), time.Unix(1000, 0)
	d := rollouts.Deploy{Repo: "gitlab/acme/x", Service: "x", Env: "prod", Ref: "v1.0.1", SHA: "abc"}

	id, err := p.rollouts.Open(ctx, &d, []rollouts.MR{{Key: "K-1", URL: "u1"}}, now)
	noErr(t, err)
	p.pick(t, id, now, []rollouts.Offset{{Name: "0m"}})
	noErr(t, p.rollouts.Converse(ctx, id, "conv-1", profile))

	o, err := p.rollouts.Get(ctx, id)
	noErr(t, err)

	if withLog {
		log := p.sessions.Transcript(&session.Session{Name: o.Session(), Kind: session.KindRollout, Cwd: p.paths.Root,
			ClaudeID: "conv-1", Profile: profile})
		noErr(t, os.MkdirAll(filepath.Dir(log), 0o755))
		noErr(t, os.WriteFile(log, nil, 0o600))
	}

	return o
}

// fakeClaude returns a context naming a claude that prints its arguments and exits, and writes the settings a check
// reads under p's root.
func fakeClaude(t *testing.T, p *Releaser) context.Context {
	t.Helper()

	ctx := testkit.FakeBin(t.Context(), t, "claude", "#!/bin/sh\nprintf '%s\\n' \"$@\"\n")
	noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, ".claude"), 0o755))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600))

	return ctx
}

// endedSession waits for the named session's run to end and returns its row.
func endedSession(t *testing.T, p *Releaser, name string) *session.Session {
	t.Helper()

	var ended *session.Session

	testkit.Eventually(t, name+" ended", func() bool {
		s, err := p.sessions.Get(t.Context(), name)
		ended = s

		return err == nil && s != nil && s.State == session.StateEnded
	})

	return ended
}

// A rollout's conversation stays on the profile it was kept under, though a new one would route to work.
func TestStartCheckKeepsStoredProfile(t *testing.T) {
	t.Parallel()

	p, patrolDir, _ := profileReleaser(t)
	o := keptRollout(t, p, session.RoutePatrol, true)
	ctx := fakeClaude(t, p)

	noErr(t, p.startCheck(ctx, o, &o.Checks[0], time.Unix(1000, 0)))

	s := endedSession(t, p, o.Session())
	if s.ClaudeID != "conv-1" || s.Profile != session.RoutePatrol {
		t.Fatalf("the check's session: %+v", s)
	}

	argv, err := os.ReadFile(rollouts.LogPath(p.paths.Run, o.ID, o.Checks[0].Name))
	noErr(t, err)

	for _, want := range []string{"--strict-mcp-config\n", "--mcp-config\n", `"browser"`, "--permission-prompts\nnone\n"} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("no %q in the launch argv %q", want, argv)
		}
	}

	l, ok, err := p.sessions.Launches().Latest(t.Context(), o.Session())
	if err != nil || !ok || l.Profile != session.RoutePatrol || !strings.HasPrefix(l.Transcript, patrolDir) {
		t.Errorf("launch %+v, %t, %v", l, ok, err)
	}
}

// A check beside a running chat on its conversation starts one of its own; the rollout keeps the chat's.
func TestStartCheckLeavesOpenChat(t *testing.T) {
	t.Parallel()

	p, _, _ := profileReleaser(t)
	o := keptRollout(t, p, session.RoutePatrol, true)
	ctx := fakeClaude(t, p)

	noErr(t, p.sessions.Put(ctx, &session.Session{Name: "chat-a", Kind: session.KindChat, State: session.StateRunning, ClaudeID: "conv-1",
		Profile: session.RoutePatrol, Cwd: p.paths.Root}))
	noErr(t, p.startCheck(ctx, o, &o.Checks[0], time.Unix(1000, 0)))

	s := endedSession(t, p, o.Session())
	if s.ClaudeID == "" || s.ClaudeID == "conv-1" || s.Profile != session.RoutePatrol {
		t.Errorf("the check's session: %+v", s)
	}

	kept, err := p.rollouts.Get(ctx, o.ID)
	if err != nil || kept.ClaudeID != "conv-1" {
		t.Errorf("the rollout keeps %+v, %v, want conv-1", kept, err)
	}
}

func TestShellRolloutScriptConfigDir(t *testing.T) {
	t.Parallel()

	p, patrolDir, _ := profileReleaser(t)
	o := keptRollout(t, p, session.RoutePatrol, true)
	noErr(t, os.MkdirAll(filepath.Join(p.paths.Root, ".claude"), 0o755))
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"),
		[]byte(`{"sandbox":{"excludedCommands":["kubectl *"]}}`), 0o600))

	var made *cmux.NewWorkspace

	p.create = func(_ context.Context, w *cmux.NewWorkspace) (string, error) {
		made = w

		return "ws", nil
	}

	noErr(t, p.ShellRollout(t.Context(), o.ID))

	if made == nil || !strings.HasPrefix(made.Command, "zsh '") {
		t.Fatalf("workspace %+v", made)
	}

	data, err := os.ReadFile(strings.Trim(strings.TrimPrefix(made.Command, "zsh "), "'"))
	noErr(t, err)

	script := string(data)
	for _, want := range []string{"export CLAUDE_CONFIG_DIR='" + patrolDir + "'", "'--resume' 'conv-1' '--fork-session'",
		"'--settings' '{", "kubectl *", "export PATROL_SESSION='" + o.Session() + ":fork'"} {
		if !strings.Contains(script, want) {
			t.Errorf("no %q in %q", want, script)
		}
	}

	if strings.Contains(script, "rollout tail") || strings.Contains(script, "session started") {
		t.Errorf("a script of no live check: %q", script)
	}
}

// A live check is followed first and opens its fork before the transcript exists.
func TestShellRolloutLiveCheck(t *testing.T) {
	t.Parallel()

	p, _, workDir := profileReleaser(t)
	o := keptRollout(t, p, session.RouteWork, false)

	var made *cmux.NewWorkspace

	p.create = func(_ context.Context, w *cmux.NewWorkspace) (string, error) {
		made = w

		return "ws", nil
	}

	noErr(t, p.shellRollout(fakeClaude(t, p), o, true))

	if made == nil {
		t.Fatal("no workspace opened")
	}

	data, err := os.ReadFile(strings.Trim(strings.TrimPrefix(made.Command, "zsh "), "'"))
	noErr(t, err)

	script := string(data)
	for _, want := range []string{"export CLAUDE_CONFIG_DIR='" + workDir + "'", fmt.Sprintf("scripts/patrol rollout tail %d", o.ID),
		"'--settings' '{", "'--resume' 'conv-1' '--fork-session'", "export PATROL_SESSION='" + o.Session() + ":fork'"} {
		if !strings.Contains(script, want) {
			t.Errorf("no %q in %q", want, script)
		}
	}

	tail, export := strings.Index(script, "rollout tail"), strings.Index(script, "export PATROL_SESSION")
	if tail > export || export > strings.Index(script, "'--fork-session'") {
		t.Errorf("not tail, export, fork: %q", script)
	}
}

func TestShellRolloutMissingConversation(t *testing.T) {
	t.Parallel()

	p, _, workDir := profileReleaser(t)
	o := keptRollout(t, p, session.RouteWork, false)
	p.create = func(context.Context, *cmux.NewWorkspace) (string, error) {
		t.Error("a workspace opened")

		return "", nil
	}

	err := p.ShellRollout(t.Context(), o.ID)
	if !errors.Is(err, errNoTranscript) || !strings.Contains(err.Error(), "profile work") || !strings.Contains(err.Error(), workDir) {
		t.Errorf("error %v", err)
	}
}

type waitRollout struct {
	repo, env, ref string
	verdicts       []string
	checks         int
}

func TestSettleWaiting(t *testing.T) {
	t.Parallel()

	const (
		repo = "g/pictures"
		url  = "https://git.example/g/pictures/-/merge_requests/7"
	)

	prod := func(ref string, checks int, verdicts ...string) waitRollout {
		return waitRollout{repo: repo, env: "prod", ref: ref, verdicts: verdicts, checks: checks}
	}
	held := []string{"v1.0.0", "v1.0.1", "v1.0.2"}

	tests := []struct {
		name     string
		rollouts []waitRollout
		tags     []string
		want     []bool
	}{
		{"passes via unlisted tag", []waitRollout{prod("v1.0.1", 2, "ok", "ok")}, held, []bool{true}},
		{"failed", []waitRollout{prod("v1.0.1", 2, "ok", "error")}, held, []bool{false}},
		{"off fails", []waitRollout{prod("v1.0.1", 1, "off")}, held, []bool{false}},
		{"newest decided wins over older failed", []waitRollout{prod("v1.0.1", 1, "off"), prod("v1.0.2", 1, "ok")}, held, []bool{true}},
		{"newest failed wins over older passed", []waitRollout{prod("v1.0.1", 1, "ok"), prod("v1.0.2", 1, "error")}, held, []bool{false}},
		{"pending newest falls back", []waitRollout{prod("v1.0.1", 1, "ok"), prod("v1.0.2", 2, "ok")}, held, []bool{true}},
		{"pending decides nothing", []waitRollout{prod("v1.0.1", 2, "ok")}, held, nil},
		{"skipped only decides nothing", []waitRollout{prod("v1.0.1", 1, "skipped")}, held, nil},
		{"stopped only decides nothing", []waitRollout{prod("v1.0.1", 1, "stopped")}, held, nil},
		{"stage ignored", []waitRollout{{repo: repo, env: "stage", ref: "v1.0.1", verdicts: []string{"ok"}, checks: 1}}, held, nil},
		{"other repo ignored", []waitRollout{{repo: "g/other", env: "prod", ref: "v1.0.1", verdicts: []string{"ok"}, checks: 1}}, held, nil},
		{"branch ref ignored", []waitRollout{prod("feature-x", 1, "ok")}, []string{"feature-x"}, nil},
		{"tag lacking the sha ignored", []waitRollout{prod("v1.0.0", 1, "ok")}, []string{"v1.0.1"}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, now := t.Context(), time.Unix(100000, 0)
			p := testReleaser(t)
			h := p.testHost()
			h.waits = []RolloutWait{{Task: "A-1", URL: url, Repo: repo, SHA: "abc"}}

			for i, r := range tt.rollouts {
				id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: r.repo, Service: path.Base(r.repo), Env: r.env, Ref: r.ref,
					SHA: fmt.Sprintf("sha%d", i)}, nil, now)
				noErr(t, err)

				names := []string{"0m", "30m"}[:r.checks]
				offsets := make([]rollouts.Offset, len(names))

				for k, n := range names {
					offsets[k] = rollouts.Offset{Name: n, After: time.Duration(k) * time.Minute}
				}

				p.pick(t, id, now, offsets)

				for k, v := range r.verdicts {
					noErr(t, p.rollouts.Start(ctx, id, names[k], now))
					noErr(t, p.rollouts.Record(ctx, id, names[k], v, v, now))
				}
			}

			g := &gitCalls{}
			src := g.src(true, tt.tags...)
			noErr(t, p.settleWaiting(ctx, src, nil))

			got := make([]bool, 0, len(h.events))
			for _, e := range h.events {
				got = append(got, e.passed)

				if e.url != url || !strings.Contains(e.detail, "rollout #") {
					t.Errorf("event %+v", e)
				}
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("events %v, want %v", got, tt.want)
			}
		})
	}
}

// displacedRepo makes a clone under p's repos holding commit A tagged v1 and B tagged v2, and returns both commits.
func displacedRepo(t *testing.T, p *Releaser, repo string) (a, b string) {
	t.Helper()

	origin := filepath.Join(t.TempDir(), "origin")
	p.paths.Repos = t.TempDir()

	git := func(dir string, args ...string) string {
		t.Helper()

		args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)

		out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}

	noErr(t, os.MkdirAll(origin, 0o755))
	git(origin, "init", "-q", "-b", "main")
	git(origin, "commit", "-q", "--allow-empty", "-m", "a")
	git(origin, "tag", "v1")

	a = git(origin, "rev-parse", "HEAD")

	git(origin, "commit", "-q", "--allow-empty", "-m", "b")
	git(origin, "tag", "v2")

	b = git(origin, "rev-parse", "HEAD")

	dst := filepath.Join(p.paths.Repos, repo)
	noErr(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	git(p.paths.Repos, "clone", "-q", origin, dst)

	return a, b
}

// A branch deploy displaced by a tag holding its merged MR ends done and skipped; one displaced by a tag lacking it
// stops with an off verdict.
func TestDisplaced(t *testing.T) {
	t.Parallel()

	const (
		repo = "backend/pictures"
		url  = "https://gitlab.example/backend/pictures/-/merge_requests/5"
	)

	const (
		holds = "superseded by v2, which contains the merged DEMO-1"
		lacks = "redeploy the branch"
	)

	// The merge commit is A, held by v2 and v1, or B, held by v2 only.
	tests := map[string]struct {
		merged bool
		useB   bool
		tag    string
		status string
		off    bool
		text   string
	}{
		"tag holds the merged MR": {true, false, "v2", rollouts.Done, false, holds},
		"tag lacks the merge":     {true, true, "v1", rollouts.Stopped, true, lacks},
		"MR not merged":           {false, false, "v2", rollouts.Stopped, true, lacks},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctx, p := t.Context(), testReleaser(t)
			a, b := displacedRepo(t, p, repo)

			row := card.Row{Repo: repo, Branch: "DEMO-1", URL: url, State: card.Merged, MergeSHA: a}
			if tt.useB {
				row.MergeSHA = b
			}

			if !tt.merged {
				row.State, row.MergeSHA = card.Open, ""
			}

			noErr(t, p.cards.Create(ctx, &card.Card{Key: "DEMO-1", Title: "T", Worktrees: []card.Row{row}}, "Goal.\n"))

			d := rollouts.Deploy{Repo: repo, Service: "pictures", Env: "stage", Ref: "DEMO-1", SHA: "abc", Base: "v1"}
			id, err := p.rollouts.Open(ctx, &d, []rollouts.MR{{Key: "DEMO-1", URL: url}}, time.Now())
			noErr(t, err)
			p.pick(t, id, time.Now(), []rollouts.Offset{{Name: "0m"}, {Name: "5m", After: 5 * time.Minute}})

			o, err := p.rollouts.Get(ctx, id)
			noErr(t, err)

			off := fmt.Sprintf("stage pictures serves %s instead of DEMO-1: %s", tt.tag, lacks)
			noErr(t, p.displaced(ctx, o, tt.tag, off, time.Now()))

			got, err := p.rollouts.Get(ctx, id)
			noErr(t, err)

			wantDisplaced(t, got, tt.status, tt.off, tt.text)
		})
	}
}

// wantDisplaced checks that every check of o is skipped with text, but for an off deploy check when off.
func wantDisplaced(t *testing.T, o *rollouts.Rollout, status string, off bool, text string) {
	t.Helper()

	if o.Status != status || len(o.Checks) == 0 {
		t.Errorf("status %q with %d checks, want %q", o.Status, len(o.Checks), status)
	}

	for _, c := range o.Checks {
		verdict := rollouts.Skipped
		if off && c.Name == "deploy" {
			verdict = rollouts.Off
		}

		if c.Verdict != verdict || !strings.Contains(c.Text, text) {
			t.Errorf("check %+v, want verdict %q and text %q", c, verdict, text)
		}
	}
}

func TestSettleWaitingNoParts(t *testing.T) {
	t.Parallel()

	p := testReleaser(t)
	g := &gitCalls{}

	noErr(t, p.settleWaiting(t.Context(), g.src(true, "v1.0.0"), nil))

	if *g != (gitCalls{}) {
		t.Errorf("git calls %+v, want none", *g)
	}
}

// prodReleaser is a testReleaser whose prod env has a cluster to read.
func prodReleaser(t *testing.T) *Releaser {
	t.Helper()

	p := testReleaser(t)
	p.kube = kubetest.Default(map[string]kube.Cluster{"p": {Env: "prod", Namespaces: []string{"n"}}})

	return p
}

func wantChoosing(t *testing.T, p *Releaser, ref, url string) *rollouts.Rollout {
	t.Helper()

	list, err := p.rollouts.List(t.Context())
	noErr(t, err)

	if len(list) != 1 {
		t.Fatalf("rollouts %d, want one", len(list))
	}

	o := list[0]
	if o.Status != rollouts.Choosing || o.Env != "prod" || o.Ref != ref || len(o.MRs) != 1 || o.MRs[0].URL != url {
		t.Fatalf("rollout %+v, want prod %s choosing for %s", o, ref, url)
	}

	return o
}

// A release closed because prod already runs the tag opens no rollout; the waiting part's step then gets one to pick checks.
func TestProdRunsOpensChoiceForWaitingPart(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	running := map[string]map[string][]Runs{"x": {"prod": {{Version: "v1.0.2"}}}}

	p, _ := scanTagged(t, running)

	if mark, _ := p.host.Mark(ctx, "released:"+deployNotesURL); mark != "v1.0.2" {
		t.Fatalf("released mark = %q, want v1.0.2", mark)
	}

	if _, opened := deployNotesCounts(t, p); opened != 0 {
		t.Fatalf("rollouts = %d after the scan, want none", opened)
	}

	p.testHost().waits = []RolloutWait{{Task: "DEMO-1", URL: deployNotesURL, Repo: "g/x", SHA: "abc"}}

	for range 2 {
		noErr(t, p.settleWaiting(ctx, (&gitCalls{}).src(true, "v1.0.1", "v1.0.2"), running))
	}

	wantChoosing(t, p, "v1.0.2", deployNotesURL)
}

// A prod rollout closed by Overtaken without checks holds no part: prod's running tag gets the pick, once.
func TestSettleWaitingOvertakenOpensChoice(t *testing.T) {
	t.Parallel()

	const url = "https://git.example/g/pictures/-/merge_requests/7"

	ctx, p := t.Context(), prodReleaser(t)
	p.testHost().waits = []RolloutWait{{Task: "A-1", URL: url, Repo: "g/pictures", SHA: "abc"}}
	running := map[string]map[string][]Runs{"pictures": {"prod": {{Version: "v1.0.2"}}}}

	id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "g/pictures", Service: "pictures", Env: "prod", Ref: "v1.0.1"}, nil, time.Now())
	noErr(t, err)
	noErr(t, p.rollouts.Overtaken(ctx, id, "overtaken by v1.0.2", time.Now()))

	for range 2 {
		noErr(t, p.settleWaiting(ctx, (&gitCalls{}).src(true, "v1.0.1", "v1.0.2"), running))
	}

	list, err := p.rollouts.List(ctx)
	noErr(t, err)

	got := map[string]string{}
	for _, o := range list {
		got[o.Ref] = o.Status + " " + o.Env

		if o.Ref == "v1.0.2" && (len(o.MRs) != 1 || o.MRs[0].URL != url) {
			t.Errorf("rollout %+v, want the part's MR %s", o, url)
		}
	}

	want := map[string]string{"v1.0.1": rollouts.Done + " prod", "v1.0.2": rollouts.Choosing + " prod"}
	if !maps.Equal(got, want) {
		t.Errorf("rollouts %v, want %v", got, want)
	}
}

// A done prod rollout without a verdict neither settles the part nor holds it; an unfinished one holds it.
func TestDecidingRolloutDoneHoldsNothing(t *testing.T) {
	t.Parallel()

	const repo = "g/pictures"

	tests := []struct {
		name   string
		status string
		held   bool
	}{
		{"done", rollouts.Done, false},
		{"choosing", rollouts.Choosing, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, p := t.Context(), testReleaser(t)

			id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: repo, Service: "pictures", Env: "prod", Ref: "v1.0.1"}, nil, time.Now())
			noErr(t, err)

			if tt.status == rollouts.Done {
				noErr(t, p.rollouts.Overtaken(ctx, id, "overtaken", time.Now()))
			}

			o, err := p.rollouts.Get(ctx, id)
			noErr(t, err)

			cache := &tagCache{src: (&gitCalls{}).src(true, "v1.0.1"), verdict: map[[3]string]bool{}, fetched: map[string]error{}, tags: map[[2]string][]string{}}

			deciding, _, held, err := decidingRollout(ctx, cache, []*rollouts.Rollout{o}, RolloutWait{Repo: repo, SHA: "abc"})
			noErr(t, err)

			if deciding != nil || held != tt.held {
				t.Errorf("deciding %v held %v, want none and %v", deciding, held, tt.held)
			}
		})
	}
}

// A part with no rollout row gets the pick, and the user's skip of it ends the part's step.
func TestSettleWaitingOpensWithoutRow(t *testing.T) {
	t.Parallel()

	ctx, p := t.Context(), prodReleaser(t)
	h := p.testHost()
	h.waits = []RolloutWait{{Task: "A-1", URL: "https://git.example/g/pictures/-/merge_requests/7", Repo: "g/pictures", SHA: "abc"}}
	running := map[string]map[string][]Runs{"pictures": {"prod": {{Version: "v1.0.1"}}}}

	noErr(t, p.settleWaiting(ctx, (&gitCalls{}).src(true, "v1.0.1"), running))

	o := wantChoosing(t, p, "v1.0.1", h.waits[0].URL)

	noErr(t, p.rollouts.Skip(ctx, o.ID, time.Now()))

	o, err := p.rollouts.Get(ctx, o.ID)
	noErr(t, err)

	_, err = p.route(ctx, o, &o.Checks[0])
	noErr(t, err)

	if len(h.skips) != 1 || h.skips[0].url != h.waits[0].URL {
		t.Errorf("skips %+v, want one for the part's MR", h.skips)
	}
}

func TestSettleWaitingOpensNothing(t *testing.T) {
	t.Parallel()

	prod := func(r ...Runs) map[string]map[string][]Runs {
		return map[string]map[string][]Runs{"pictures": {"prod": r}}
	}

	tests := []struct {
		name    string
		running map[string]map[string][]Runs
		tags    []string
		seed    string
		noWaits bool
	}{
		{name: "nil running", tags: []string{"v1.0.1"}},
		{name: "rolling tag", running: prod(Runs{Version: "v1.0.1", Rolling: true}), tags: []string{"v1.0.1"}},
		{name: "tag lacking the merge", running: prod(Runs{Version: "v1.0.9"}), tags: []string{"v1.0.1"}},
		{name: "stage only", running: map[string]map[string][]Runs{"pictures": {"stage": {{Version: "v1.0.1"}}}}, tags: []string{"v1.0.1"}},
		{name: "other service", running: map[string]map[string][]Runs{"other": {"prod": {{Version: "v1.0.1"}}}}, tags: []string{"v1.0.1"}},
		{name: "branch ref", running: prod(Runs{Version: "feature-x"}), tags: []string{"feature-x"}},
		{name: "prod tag row holds the merge", running: prod(Runs{Version: "v1.0.1"}), tags: []string{"v1.0.1"}, seed: "v1.0.1"},
		{name: "no waits", running: prod(Runs{Version: "v1.0.1"}), tags: []string{"v1.0.1"}, noWaits: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, p := t.Context(), prodReleaser(t)

			if !tt.noWaits {
				p.testHost().waits = []RolloutWait{{Task: "A-1", URL: "https://git.example/g/pictures/-/merge_requests/7", Repo: "g/pictures", SHA: "abc"}}
			}

			want := 0

			if tt.seed != "" {
				_, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "g/pictures", Service: "pictures", Env: "prod", Ref: tt.seed}, nil, time.Now())
				noErr(t, err)

				want = 1
			}

			noErr(t, p.settleWaiting(ctx, (&gitCalls{}).src(true, tt.tags...), tt.running))

			list, err := p.rollouts.List(ctx)
			noErr(t, err)

			if len(list) != want {
				t.Errorf("rollouts %d, want %d", len(list), want)
			}
		})
	}
}
