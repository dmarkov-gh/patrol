package patrol

import (
	"testing"
	"time"

	"patrol/internal/checks"
)

func allUp() []checks.Status {
	return []checks.Status{status("internet", checks.Up), status("claude", checks.Up), status("work-net", checks.Up),
		status("docker", checks.Up), status("kind", checks.Up)}
}

// localKindFeatures are the built-in features, whose kind cluster runs in the local docker.
func localKindFeatures() map[string]Feature { return DefaultFeatures(testManifest()) }

func TestFeatureStatesAsleep(t *testing.T) {
	t.Parallel()

	fs := localKindFeatures()
	slept := time.Unix(1000, 0)
	kindDown := allUp()
	kindDown[4] = status("kind", checks.Down)

	got := featureStates(fs, kindDown, map[string]time.Time{"kind": slept}, nil, nil)
	if got["kind"] != (featureState{Live: true, Asleep: true}) || !got["docker"].Ready || !got["tasks"].Ready {
		t.Errorf("kind asleep: kind %+v, docker %+v, tasks %+v, want kind asleep with no holder", got["kind"], got["docker"], got["tasks"])
	}

	dockerDown := allUp()
	dockerDown[3], dockerDown[4] = status("docker", checks.Down), status("kind", checks.Down)

	got = featureStates(fs, dockerDown, map[string]time.Time{"docker": slept}, nil, nil)
	if got["docker"] != (featureState{Live: true, Asleep: true}) || got["kind"] != (featureState{Live: true, Asleep: true}) ||
		!got["tasks"].Ready {
		t.Errorf("docker asleep: docker %+v, kind %+v, want both asleep through needs", got["docker"], got["kind"])
	}

	if got = featureStates(fs, kindDown, nil, nil, nil); got["kind"] != (featureState{Live: true, Holder: "kind"}) {
		t.Errorf("kind awake: %+v, want it held by its check", got["kind"])
	}
}

func TestRestingChecks(t *testing.T) {
	t.Parallel()

	fs := localKindFeatures()
	t0, t1 := time.Unix(1000, 0), time.Unix(2000, 0)

	if got := restingChecks(fs, nil); len(got) != 0 {
		t.Errorf("nothing asleep: %v", got)
	}

	got := restingChecks(fs, map[string]time.Time{"kind": t1})
	if len(got) != 1 || !got["kind"].Equal(t1) {
		t.Errorf("kind asleep: %v, want kind since its sleep", got)
	}

	got = restingChecks(fs, map[string]time.Time{"docker": t0, "kind": t1})
	if len(got) != 2 || !got["docker"].Equal(t0) || !got["kind"].Equal(t0) {
		t.Errorf("both asleep: %v, want both since the earliest sleep", got)
	}
}

func TestRestingChecksShared(t *testing.T) {
	t.Parallel()

	t0, t1 := time.Unix(1000, 0), time.Unix(2000, 0)
	shared := map[string]Feature{"a": {Ready: []string{"shared"}}, "b": {Ready: []string{"shared", "own"}}}

	got := restingChecks(shared, map[string]time.Time{"a": t0})
	if len(got) != 0 {
		t.Errorf("a check an awake feature names: %v, want it running", got)
	}

	got = restingChecks(shared, map[string]time.Time{"a": t0, "b": t1})
	if len(got) != 2 || !got["shared"].Equal(t0) || !got["own"].Equal(t1) {
		t.Errorf("both features asleep: %v", got)
	}
}
