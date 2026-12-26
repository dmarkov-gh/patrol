// Package gitlab is the gitlab feature: MRs, their pushes and pipelines, and release rows.
package gitlab

import (
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
)

// Name is the gitlab feature.
const Name = "gitlab"

// ClassMREvents is the reclaim class of the MR events.
const ClassMREvents = "mr-events"

const tableMR = "mr"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 220

	return sdk.Entry{
		Order:     order,
		Role:      sdk.RoleForge,
		What:      "GitLab: MRs, their pushes and pipelines, and release rows",
		Icon:      sdk.IconGitMerge,
		Needs:     []string{"work-net"},
		Caps:      []sdk.Capability{sdk.CapStoreOwn},
		Publishes: sdk.Kinds("mr", "mr.*", "push", "follow", "squash", "rebase", "undrafted", "wasready"),
		Settings:  []string{"ci_grace", "event_keep", "gone_grace", "pilot_timeout"},
	}
}

// Declaration is the module with no run bound; Module binds the runs.
func Declaration() sdk.Module {
	every := []string{sdk.AllRoutes}

	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{
			{ID: sdk.JobMRFlows, Rank: 80, Class: sdk.JobClassNetwork,
				Every: 5 * time.Minute, Timeout: 30 * time.Second, Busy: time.Minute, Quiet: 15 * time.Minute,
				Label: "MRs", Service: sdk.ServiceGitLab,
				Slot: sdk.SlotMRs, Refresh: true,
				Does: []string{"reads MRs and CI", "moves part flows", "undrafts passed drafts", "purges done tasks"}},
			{ID: sdk.JobReleaseRows, Rank: 120, Class: sdk.JobClassNetwork,
				Every: 5 * time.Minute, Timeout: time.Minute, Busy: time.Minute,
				Label:   "Releases",
				Service: sdk.ServiceGitLab, Slot: sdk.SlotMRs, Refresh: true,
				Does: []string{"builds release rows", "updates holds"}},
		},
		Reclaim: []sdk.Reclaim{{Class: ClassMREvents, What: "seen MR events past their keep and events of gone tasks",
			Owns: sdk.Owned{Tables: []string{"mr_event"}}}},
		Keeps: sdk.Owned{Tables: []string{tableMR}},
		Sections: []sdk.BoardSection{
			{Key: "mrs", Routes: every, Keeper: true, Kinds: []string{"item.*", "step.*"}},
			{Key: "releases", Routes: every, Keeper: true},
			{Key: "mrevents", Routes: []string{"patrol", "tasks"}, Kinds: page.MREventKinds()},
		},
	}
}
