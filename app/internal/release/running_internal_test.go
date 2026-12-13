package release

import (
	"fmt"
	"reflect"
	"testing"

	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
	"patrol/internal/proc"
)

func TestDeployedRuns(t *testing.T) {
	t.Parallel()

	out := []byte(`{"items": [
	{"metadata": {"name": "pictures-1", "generation": 2}, "spec": {"replicas": 1, "template": {"metadata": {"labels": {"app": "pictures",
		"planner.example/app-version": "v1.2.3", "planner.example/app-commit": "6f2a67ce"}}, "spec": {"containers": [{"image": "r/pictures:v1.2.3"}]}}},
		"status": {"observedGeneration": 2, "replicas": 1, "readyReplicas": 1}},
	{"metadata": {"name": "pictures-0"}, "spec": {"replicas": 0, "template": {"metadata": {"labels": {"app": "pictures"}},
		"spec": {"containers": [{"image": "r/pictures:v1.2.2"}]}}}},
	{"metadata": {"name": "pay-1", "ownerReferences": [{"kind": "Rollout", "name": "pay", "controller": true}]},
		"spec": {"replicas": 1, "template": {"metadata": {"labels": {"app": "pay"}},
		"spec": {"containers": [{"image": "r/pay:main-linux-amd64"}]}}}, "status": {"replicas": 1, "readyReplicas": 1}},
	{"metadata": {"name": "pay-2", "ownerReferences": [{"kind": "Rollout", "name": "pay", "controller": true}]},
		"spec": {"replicas": 1, "template": {"metadata": {"labels": {"app": "pay"}},
		"spec": {"containers": [{"image": "r/pay:feat-x-linux-amd64"}]}}}, "status": {"replicas": 1, "readyReplicas": 1}}]}`)

	got, err := deployedRuns(out, DeployLabels{Version: "planner.example/app-version", Commit: "planner.example/app-commit"}, kubetest.Default(nil))
	if err != nil {
		t.Fatal(err)
	}

	want := map[string][]Runs{
		"pictures": {{Version: "v1.2.3", Tag: "v1.2.3", Commit: "6f2a67ce"}},
		"pay":      {{Version: "main", Tag: "main", Rolling: true}, {Version: "feat-x", Tag: "feat-x", Rolling: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestWatched(t *testing.T) {
	t.Parallel()

	p := &Releaser{kube: kubetest.Default(map[string]kube.Cluster{"s": {Env: "stage", Namespaces: []string{"n"}}, "p": {Env: "prod"}})}

	if !p.watched("stage") || p.watched("prod") || p.watched("none") {
		t.Error("watched follows the clusters of an env")
	}
}

func TestKubectlUnanswered(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"kubectl get deploy: dial tcp 10.0.0.4:443: i/o timeout":    true,
		"kubectl: dial tcp: lookup api.example: no such host":       true,
		"Error from server (Forbidden): deployments is forbidden":   false,
		"error: You must be logged in to the server (Unauthorized)": false,
		`error: context "x" does not exist`:                         false,
		"dial tcp 10.0.0.4:443: connection refused":                 false,
	} {
		if got := unanswered(textError(text)); got != want {
			t.Errorf("unanswered(%q) = %v, want %v", text, got, want)
		}
	}

	if !unanswered(fmt.Errorf("kubectl get: %w", proc.ErrTimeout)) {
		t.Error("a wrapped timeout is not unanswered")
	}
}

// textError is an error with only its text, as a command prints it.
type textError string

func (e textError) Error() string { return string(e) }
