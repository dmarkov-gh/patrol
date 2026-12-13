// Package kubetest builds kube configs for tests.
package kubetest

import "patrol/internal/kube"

// Default is config.example.yml's kube section with clusters; it panics on clusters Validate refuses.
func Default(clusters map[string]kube.Cluster) *kube.Config {
	c := &kube.Config{Envs: kube.Envs{Stage: "stage", Prod: "prod"}, Clusters: clusters, ServiceLabel: "app",
		TagSuffix: `-linux-[a-z0-9]+$`}
	if err := c.Validate(); err != nil {
		panic(err)
	}

	return c
}
