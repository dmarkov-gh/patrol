// Package rollouts is the rollouts feature: deploys and what each env runs.
package rollouts

import (
	"time"

	"patrol/sdk"
)

// Name is the rollouts feature.
const Name = "rollouts"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 230

	return sdk.Entry{
		Order:     order,
		What:      "Deploys and what each env runs",
		Icon:      sdk.IconRocket,
		Needs:     []string{"os", "work-net"},
		Publishes: sdk.Kinds("rollout", "rollout.*", "deploy"),
		Settings:  []string{"rollout_ping", "rollout_repeat"},
		Grants:    grants(),
		Requires:  []sdk.Require{{Verb: "issue add", By: sdk.GrantSession(sdk.SessionRollout)}},
	}
}

func grants() []sdk.Grant {
	expert, planner, rollout := sdk.GrantSet(sdk.SetExpert), sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionRollout)

	return []sdk.Grant{
		{Verb: "rollout list", To: []string{expert, planner, rollout}},
		{Verb: "rollout record", To: []string{rollout}},
		{Verb: "rollout show", To: []string{expert, planner, rollout}},
		{Verb: groupRollout, Group: true, To: []string{sdk.GrantKind(sdk.LaunchAsk), sdk.GrantKind(sdk.LaunchArea), rollout}},
	}
}

const groupRollout = "rollout"

// Declaration is the module with no run bound; the core binds the runs of its jobs by id.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			{ID: sdk.JobRolloutChecks, Rank: 110, Class: sdk.JobClassNetwork,
				Every: time.Minute, Timeout: 2 * time.Minute, Quiet: 15 * time.Minute,
				Label:   "Rollouts",
				Service: sdk.ServiceKubernetes, Refresh: true,
				Does: []string{"follows open rollouts", "publishes their status"}},
			{ID: sdk.JobDeployedRefs, Rank: 140, Class: sdk.JobClassNetwork,
				Every: 2 * time.Minute, Timeout: time.Minute,
				Label:   "Deployed",
				Service: sdk.ServiceKubernetes, Slot: sdk.SlotMRs, Refresh: true,
				Does: []string{"reads what each env runs", "fills task run rows"}},
		},
		Sections: []sdk.BoardSection{{Key: "rollouts", Routes: []string{sdk.AllRoutes, "pocket"}, Keeper: true}},
	}
}
