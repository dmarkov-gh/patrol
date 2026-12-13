package kube_test

import (
	"errors"
	"slices"
	"testing"

	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
)

func TestClusters(t *testing.T) {
	t.Parallel()

	k := kubetest.Default(map[string]kube.Cluster{
		"s0":   {Env: "stage", Namespaces: []string{"a", "b"}, Prometheus: "prom.s0"},
		"s1":   {Env: "stage", Prometheus: "prom.s1"},
		"p0":   {Env: "prod", Namespaces: []string{"a"}, Prometheus: "prom.p0"},
		"kind": {},
	})

	if !slices.Equal(k.Prod(), []string{"p0"}) || !slices.Equal(k.Other(), []string{"kind", "s0", "s1"}) {
		t.Errorf("prod %v, other %v", k.Prod(), k.Other())
	}

	if w := k.Watched("stage"); len(w) != 1 || w[0].Context != "s0" || len(k.Watched("prod")) != 1 {
		t.Errorf("watched %+v", w)
	}

	if !slices.Equal(k.Prometheus(), []string{"prom.p0", "prom.s0", "prom.s1"}) {
		t.Errorf("prometheus %v", k.Prometheus())
	}

	if k.Tag("r/x:v1.2.3-linux-amd64") != "v1.2.3" || k.Selector("x") != "app=x" {
		t.Errorf("tag %q, selector %q", k.Tag("r/x:v1.2.3-linux-amd64"), k.Selector("x"))
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]kube.Config{
		"same envs":   {Envs: kube.Envs{Stage: "x", Prod: "x"}, ServiceLabel: "app"},
		"unknown env": {Envs: kube.Envs{Stage: "stage", Prod: "prod"}, ServiceLabel: "app", Clusters: map[string]kube.Cluster{"c": {Env: "dev"}}},
		"no env ns":   {Envs: kube.Envs{Stage: "stage", Prod: "prod"}, ServiceLabel: "app", Clusters: map[string]kube.Cluster{"c": {Namespaces: []string{"a"}}}},
		"bad suffix":  {Envs: kube.Envs{Stage: "stage", Prod: "prod"}, ServiceLabel: "app", TagSuffix: "("},
		"no label":    {Envs: kube.Envs{Stage: "stage", Prod: "prod"}},
	} {
		if err := c.Validate(); !errors.Is(err, kube.ErrConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}

	renamed := kube.Config{Envs: kube.Envs{Stage: "staging", Prod: "production"}, ServiceLabel: "app.kubernetes.io/name",
		Clusters: map[string]kube.Cluster{"c": {Env: "production", Namespaces: []string{"a"}}}}
	if err := renamed.Validate(); err != nil || !slices.Equal(renamed.Prod(), []string{"c"}) || renamed.Selector("x") != "app.kubernetes.io/name=x" {
		t.Errorf("renamed: %v, %v", err, renamed.Prod())
	}
}
