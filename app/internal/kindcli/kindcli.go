// Package kindcli is the kind provider of the cluster role.
package kindcli

import (
	"fmt"
	"strings"

	"patrol/internal/clusters"
	"patrol/internal/devkube"
)

// Cluster is the kind provider of clusters.Cluster.
type Cluster struct{}

var _ clusters.Cluster = Cluster{}

// Name is KindCluster.
func (Cluster) Name(contexts []string) (string, error) { return KindCluster(contexts) }

// LoadArgv is KindLoad.
func (Cluster) LoadArgv(img, name string) ([]string, error) { return KindLoad(img, name) }

// KindCluster is the name of the kind cluster behind the first kind-* kube context.
func KindCluster(contexts []string) (string, error) {
	for _, c := range contexts {
		if name, ok := strings.CutPrefix(c, "kind-"); ok && name != "" {
			return name, nil
		}
	}

	return "", fmt.Errorf("%w: no kind-* context in rollouts.kube.clusters", devkube.ErrArg)
}

// KindLoad is the argv that loads a local image into the kind cluster.
func KindLoad(img, cluster string) ([]string, error) {
	if err := devkube.CheckImage(img); err != nil {
		return nil, err
	}

	return []string{"kind", "load", "docker-image", img, "-n", cluster}, nil
}
