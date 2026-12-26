package dashboard

import (
	"regexp"
	"slices"
	"strings"

	"patrol/internal/features"
)

// ShowRoute is the shape of a page route that show and page take.
var ShowRoute = regexp.MustCompile(`^[A-Za-z0-9:._/=&+%*-]*$`)

type (
	// JobClass and JobSpec are the features package's: the modules declare the jobs, not this package.
	JobClass = features.JobClass
	JobSpec  = features.JobSpec
)

const (
	JobClassNetwork = features.JobClassNetwork
	JobClassLocal   = features.JobClassLocal
	JobClassProbe   = features.JobClassProbe
	JobClassLoop    = features.JobClassLoop
)

// PruneJobs are the jobs that prune old records and files: the built-in jobs whose id ends in "-prune".
func PruneJobs(man *features.Manifest) []string {
	var ids []string

	for _, f := range man.Builtin() { //nolint:gocritic // a few dozen rows, read once
		for _, id := range f.Jobs {
			if strings.HasSuffix(id, "-prune") {
				ids = append(ids, id)
			}
		}
	}

	slices.Sort(ids)

	return ids
}

// EventStoreCleaned is the journal kind of the user's Clean; its payload holds each class's count and bytes.
const EventStoreCleaned = "store.cleaned"

// EventStoreReset is the journal kind of the user's fresh start; its payload holds each class's count and bytes.
const EventStoreReset = "store.reset"

// PrunedKind is the journal kind of the feature's prune: its name and ".pruned".
func PrunedKind(feature string) string { return feature + ".pruned" }
