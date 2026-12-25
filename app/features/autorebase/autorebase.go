// Package autorebase is the autorebase feature: the periodic rebase of the tasks' MRs that are behind.
package autorebase

import (
	"time"

	"patrol/sdk"
)

// Name is the autorebase feature.
const Name = "autorebase"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 245

	return sdk.Entry{
		Order: order,
		What:  "Rebases the tasks' MRs that are behind, drafts aside",
		Icon:  sdk.IconFileDiff,
		Needs: []string{"tasks"},
	}
}

// Declaration is the module with no run bound; the core binds the run of its job by id.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Jobs: []sdk.Job{
			{ID: sdk.JobAutoRebase, Rank: 90, Class: sdk.JobClassNetwork,
				Every: 30 * time.Minute, Timeout: time.Minute,
				Label: "Auto rebase", Service: sdk.ServiceGitLab,
				Does: []string{"rebases MRs that are behind", "skips drafts and working parts"}},
		},
	}
}
