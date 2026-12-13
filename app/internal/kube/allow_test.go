package kube_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"patrol/internal/kube"
	"patrol/internal/kube/kubetest"
)

func TestAllowValidation(t *testing.T) {
	t.Parallel()

	for name, cl := range map[string]kube.Cluster{
		"unknown":      {Allow: []string{"shell"}},
		"all+others":   {Allow: []string{"all", "logs"}},
		"all on prod":  {Env: "prod", Allow: []string{"all"}},
		"exec on prod": {Env: "prod", Allow: []string{"exec"}},
		"db on prod":   {Env: "prod", Allow: []string{"logs", "db"}},
	} {
		k := &kube.Config{Envs: kube.Envs{Stage: "stage", Prod: "prod"}, ServiceLabel: "app", TagSuffix: "x",
			Clusters: map[string]kube.Cluster{"c": cl}}
		if err := k.Validate(); !errors.Is(err, kube.ErrConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProdPortForwardLoads(t *testing.T) {
	t.Parallel()

	k := kubetest.Default(map[string]kube.Cluster{"p": {Env: "prod", Allow: []string{"logs", "port-forward"}}})

	if _, allow := k.AutoMode(); len(allow) != 1 || strings.Contains(allow[0], "port-forward") {
		t.Errorf("prod allow lines %v", allow)
	}
}

func checkGrants(t *testing.T, k *kube.Config) {
	t.Helper()

	g := k.Grants()
	if !slices.Equal(g["a"], []string{"logs"}) || !slices.Equal(g["b"], []string{"logs", "port-forward"}) ||
		!slices.Equal(g["kind"], []string{"logs", "all"}) || len(g["c"]) != 4 || g["p"] != nil {
		t.Errorf("grants %v", g)
	}
}

func TestGrantsAndAutoMode(t *testing.T) {
	t.Parallel()

	k := kubetest.Default(map[string]kube.Cluster{
		"a":    {Env: "stage"},
		"b":    {Env: "stage", Allow: []string{"logs", "port-forward"}},
		"c":    {Env: "stage", Allow: []string{"db", "exec", "port-forward"}},
		"kind": {Allow: []string{"all"}},
		"p":    {Env: "prod"},
	})

	checkGrants(t, k)

	env, allow := k.AutoMode()
	if len(env) != 1 || len(allow) != 5 {
		t.Fatalf("env %v, allow %v", env, allow)
	}

	for i, want := range []string{
		"On kube context a: kubectl get, describe and logs, piped or filtered too.",
		"On kube context b: kubectl get, describe and logs, piped or filtered too, port-forward.",
		"On kube context c: kubectl get, describe and logs, piped or filtered too, port-forward, exec into its pods, " +
			"database clients through kubectl exec.",
	} {
		if allow[i] != want {
			t.Errorf("allow[%d] = %q, want %q", i, allow[i], want)
		}
	}

	for _, want := range []string{"kubectl create, delete, apply", "--patch-file) wait for the user", "Secret objects stays refused", "kind (logs, all)", "disposable dev cluster"} {
		if !strings.Contains(allow[3]+env[0], want) {
			t.Errorf("lacks %q: env %v, allow %v", want, env, allow)
		}
	}
}

func TestAutoModeWithoutClusters(t *testing.T) {
	t.Parallel()

	if e, a := kubetest.Default(nil).AutoMode(); e != nil || a != nil {
		t.Errorf("no clusters: %v, %v", e, a)
	}
}
