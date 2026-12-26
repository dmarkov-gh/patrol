package release

import (
	"testing"
	"time"

	"patrol/internal/forge"
	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
	"patrol/internal/mrwatch"
	"patrol/internal/rollouts"
)

func TestDeployBusy(t *testing.T) {
	t.Parallel()

	now := time.Now()
	stuck := testConfig().RolloutStuck
	manual := forge.Job{Status: "manual"}
	deployed := func(status string, ago time.Duration) []*rollouts.Rollout {
		return []*rollouts.Rollout{{Service: "svc", Env: "stage", Ref: "v1.0.0", Status: status, DeployAt: now.Add(-ago).Unix()}}
	}
	runs := func(r ...Runs) map[string]map[string][]Runs { return map[string]map[string][]Runs{"svc": {"stage": r}} }
	old := Runs{Version: "v0.9.0", Tag: "v0.9.0"}

	cases := []struct {
		name    string
		rels    []Release
		list    []*rollouts.Rollout
		running map[string]map[string][]Runs
		want    bool
	}{
		{name: "nothing"},
		{name: "busy pipeline", rels: []Release{{Pipeline: forge.StatusRunning}}, want: true},
		{name: "running job beside a manual one", rels: []Release{{Pipeline: "manual", Stage: "manual",
			stageJobs: []forge.Job{manual, {Status: forge.StatusRunning}}}}, want: true},
		{name: "pending prod job", rels: []Release{{prodJobs: []forge.Job{{Status: forge.StatusPending}}}}, want: true},
		{name: "tag waits for the prod click", rels: []Release{{Pipeline: "manual", Stage: forge.StatusSuccess, Prod: "manual",
			stageJobs: []forge.Job{{Status: forge.StatusSuccess}}, prodJobs: []forge.Job{manual}}}},
		{name: "deploying", list: deployed(rollouts.Deploying, 0), want: true},
		{name: "deploying past stuck", list: deployed(rollouts.Deploying, 2*stuck)},
		{name: "ref not running yet", list: deployed(rollouts.Choosing, 0), running: runs(old), want: true},
		{name: "ref not running past stuck", list: deployed(rollouts.Choosing, 2*stuck), running: runs(old)},
		{name: "ref running", list: deployed(rollouts.Choosing, 0), running: runs(Runs{Version: "v1.0.0", Tag: "v1.0.0"})},
		{name: "rolling", running: runs(Runs{Version: "v1.0.0", Rolling: true}), want: true},
	}

	p := testReleaser(t)
	p.kube = kubetest.Default(map[string]kube.Cluster{"s": {Env: "stage", Namespaces: []string{"n"}}})

	for _, c := range cases {
		if got := p.DeployBusy(c.rels, c.list, c.running, now); got != c.want {
			t.Errorf("%s: busy %v", c.name, got)
		}
	}

	rolling := runs(Runs{Version: "v1.0.0", Rolling: true})

	p.DeployBusy(nil, nil, rolling, now)

	if p.DeployBusy(nil, nil, rolling, now.Add(2*stuck)) {
		t.Error("a service rolling past RolloutStuck is still busy")
	}

	p.DeployBusy(nil, nil, runs(), now.Add(2*stuck))

	if !p.DeployBusy(nil, nil, rolling, now.Add(3*stuck)) {
		t.Error("a new roll of the same version is not busy")
	}
}

func TestDeployIdle(t *testing.T) {
	t.Parallel()

	draft := []mrwatch.MROut{{}}
	draft[0].Draft = true
	over := []*rollouts.Rollout{{Status: rollouts.Done}}

	if !DeployIdle(nil, over, nil, draft) {
		t.Error("not idle with nothing to deploy")
	}

	for name, idle := range map[string]bool{
		"release":        DeployIdle([]Release{{}}, over, nil, draft),
		"active rollout": DeployIdle(nil, []*rollouts.Rollout{{Status: rollouts.Running}}, nil, draft),
		"rollout wait":   DeployIdle(nil, over, []RolloutWait{{}}, draft),
		"ready MR":       DeployIdle(nil, over, nil, []mrwatch.MROut{{}}),
	} {
		if idle {
			t.Errorf("idle with a %s", name)
		}
	}
}
