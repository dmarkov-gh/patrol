package dashboard

import (
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
)

const jobProbe = "probe"

// testJobs are the jobs the tests in this package name, in start order, one of each kind: the probe, a held local job,
// the network jobs of each slot, a gated job, one that runs during a stop and a loop.
func testJobs() []features.JobSpec {
	does := []string{"does one thing", "does another"}

	return []features.JobSpec{
		{ID: jobProbe, Class: JobClassProbe, Label: "Online", Refresh: true, Does: does},
		{ID: dispatch.JobSessionUpkeep, Class: JobClassLocal, Label: "Sessions", Slot: SlotTasks, Refresh: true, DuringStop: true, Does: does},
		{ID: dispatch.JobWorkspacesDock, Class: JobClassLocal, Label: "Dock", Slot: SlotTasks, Refresh: true, DuringStop: true, Does: does},
		{ID: "launches", Class: JobClassLocal, Label: "Launches", Does: does},
		{ID: dispatch.JobJiraTasks, Class: JobClassNetwork, Label: "Jira", Service: features.ServiceJira, Slot: SlotTasks, Refresh: true, Does: does},
		{ID: dispatch.JobReviewMRs, Class: JobClassNetwork, Label: "Reviews", Service: features.ServiceGitLab, Slot: SlotReviews, Refresh: true, Busy: time.Minute,
			Does: does},
		{ID: dispatch.JobMRFlows, Class: JobClassNetwork, Label: "MRs", Service: features.ServiceGitLab, Slot: SlotMRs, Refresh: true, Busy: time.Minute, Quiet: time.Minute,
			Does: does},
		{ID: "plugins", Class: JobClassNetwork, Label: "Plugins", Refresh: true, Does: does},
		{ID: dispatch.JobRolloutChecks, Class: JobClassNetwork, Label: "Rollouts", Service: features.ServiceKubernetes, Refresh: true, Quiet: time.Minute, Does: does},
		{ID: dispatch.JobItemSteps, Class: JobClassLocal, Label: "Items", OwnDeadline: true, Does: does},
		{ID: "layout", Class: JobClassLocal, Label: "Layout", Does: does},
		{ID: dispatch.JobPower, Class: JobClassLocal, Label: "Power", Refresh: true, OwnDeadline: true, Does: does},
		{ID: dispatch.JobAreas, Class: JobClassLocal, Label: "Area agents", DuringStop: true, OwnDeadline: true, Does: does},
		{ID: dispatch.JobRepoFacts, Class: JobClassLocal, Label: "Repos", Refresh: true, Gated: true, Does: does},
		{ID: dispatch.JobWeb, Class: JobClassLoop, Label: "Web", Does: does},
	}
}

func newKeeper(saved string) *Keeper { return NewKeeper(saved, testMan, testJobs()) }

// testSpec is the test job with id.
func testSpec(id string) JobSpec {
	jobs := testJobs()
	for i := range jobs {
		if jobs[i].ID == id {
			return jobs[i]
		}
	}

	return JobSpec{}
}

// testIDs are the ids of the test jobs that keep, in start order.
func testIDs(keep func(*JobSpec) bool) []string {
	var ids []string

	jobs := testJobs()
	for i := range jobs {
		if keep(&jobs[i]) {
			ids = append(ids, jobs[i].ID)
		}
	}

	return ids
}
