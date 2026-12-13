package kindcli

import (
	"errors"
	"strings"
	"testing"

	"patrol/internal/devkube"
)

func TestKindLoad(t *testing.T) {
	t.Parallel()

	cluster, err := KindCluster([]string{"test-stage", "kind-dev", "kind-other"})
	if err != nil || cluster != "dev" {
		t.Fatalf("cluster %q %v", cluster, err)
	}

	if _, err = KindCluster([]string{"test-stage", "kind-"}); !errors.Is(err, devkube.ErrArg) {
		t.Errorf("no kind context: %v", err)
	}

	argv, err := KindLoad("r/x:v1", cluster)
	if err != nil || strings.Join(argv, " ") != "kind load docker-image r/x:v1 -n dev" {
		t.Errorf("argv %v %v", argv, err)
	}

	if _, err = KindLoad("-x", cluster); !errors.Is(err, devkube.ErrArg) {
		t.Errorf("bad image: %v", err)
	}
}
