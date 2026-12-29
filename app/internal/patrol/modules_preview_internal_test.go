//go:build preview

package patrol

import (
	"slices"
	"testing"

	"patrol/internal/features"
	"patrol/internal/repotest"
	"patrol/internal/roles/rolestest"
	"patrol/internal/web"
)

func TestPreviewJobsFollowTheJobs(t *testing.T) {
	repotest.Contract(t)
	t.Setenv("TMPDIR", t.TempDir())

	view, _ := web.Preview(rolestest.Must(), testManifest(), nil)
	rows := view().Jobs
	scheduled := scheduledSpecs()

	if len(rows) != len(scheduled) {
		t.Fatalf("%d preview rows for %d scheduled jobs", len(rows), len(scheduled))
	}

	for i, spec := range scheduled {
		row := rows[i]
		if row.Name != spec.ID || row.Label != spec.Label || row.Service != spec.Service || !slices.Equal(row.Does, spec.Does) ||
			row.Net != (spec.Class == features.JobClassNetwork) || row.Probe != (spec.Class == features.JobClassProbe) {
			t.Errorf("preview row %d %+v differs from the job's %+v", i, row, spec)
		}
	}
}

// TestPreviewJobsAgreeWithFeatures: a preview network job names its feature and is held exactly while that feature is not live.
func TestPreviewJobsAgreeWithFeatures(t *testing.T) {
	repotest.Contract(t)
	t.Setenv("TMPDIR", t.TempDir())

	view, _ := web.Preview(rolestest.Must(), testManifest(), nil)
	d := view()
	live := map[string]bool{}

	for _, f := range d.Features {
		live[f.Name] = f.Live
	}

	var running, failed bool

	specs := scheduledSpecs()

	for i := range specs {
		row := &d.Jobs[i]

		if !previewRowHeld(row, &specs[i], live) {
			t.Errorf("preview row %+v is not held by its feature as %v", row, live)
		}

		running = running || row.State == web.JobStateRunning
		failed = failed || row.State == web.JobStateError
	}

	if !running || !failed {
		t.Errorf("the preview jobs hold a running one %v and a failing one %v", running, failed)
	}
}

// previewRowHeld says a preview row names its owner and feature, and waits exactly while that feature is not live, if it is a network job.
func previewRowHeld(row *web.Job, spec *features.JobSpec, live map[string]bool) bool {
	isLive, known := live[row.Feature]
	held := row.Net && known && !isLive

	return row.Feature == testManifest().OwnerOfJob(spec.ID) && row.Owner == "patrol" && row.Paused == held &&
		(!held || row.State == web.JobStateHeld && row.Error == "")
}
