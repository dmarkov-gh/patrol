package docker

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	kindfeature "patrol/features/kind"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/standby"
)

func TestWithPowerKindCluster(t *testing.T) {
	t.Parallel()

	d := standby.DefaultConfig()
	d.Start, d.Stop, d.Idle = []string{"vm", "start"}, []string{"vm", "stop"}, time.Hour

	builtin := builtinSet(t)
	builtin[featKind] = features.Feature{Role: features.RoleCluster, Needs: []string{featDocker}, Ready: []string{"kind"},
		Power: &standby.Power{Start: []string{"k", "start"}, Stop: []string{"k", "stop"}, Idle: time.Minute}}

	fs := WithPower(builtin, d, &standby.Kind{Cluster: "dev"})
	docker, kind := fs[featDocker].Power, fs[featKind].Power

	if want := d.DockerPower(); !reflect.DeepEqual(docker, want) || !docker.Managed() {
		t.Errorf("docker power %+v, want the docker section's %+v", docker, want)
	}

	want := &standby.Power{Start: []string{"k", "start"}, Stop: []string{"k", "stop"}, Idle: time.Minute, Cluster: "dev"}
	if !reflect.DeepEqual(kind, want) {
		t.Errorf("kind power %+v, want the site's argv and idle with the kind section's cluster", kind)
	}

	if fs["tasks"].Power != nil || builtin[featKind].Power.Cluster != "" {
		t.Error("a feature without power gained one, or the given features changed")
	}

	if WithPower(builtin, d, nil)[featKind].Power.Cluster != "" {
		t.Error("kind got a cluster without a kind section")
	}
}

func TestBuiltinKindNeedsDocker(t *testing.T) {
	t.Parallel()

	kind := builtinSet(t)[featKind]
	if !slices.Equal(kind.Needs, []string{featDocker}) || kind.Power == nil {
		t.Fatalf("built-in kind %+v, want a power block and docker among its needs", kind)
	}

	fs := WithPower(builtinSet(t), standby.DefaultConfig(), &standby.Kind{Cluster: "dev"})
	if pw := fs[featKind].Power; pw.Managed() || pw.Cluster != "dev" {
		t.Errorf("built-in kind power %+v with a kind section, want the cluster and no start or stop", pw)
	}
}

func parserOf(data string) config.Parser { return &config.YAML{Data: []byte(data)} }

func TestNeedChecks(t *testing.T) {
	t.Parallel()

	const managed = "docker:\n  start: [vm, start]\n  stop: [vm, stop]\n"

	cmd := checks.Check{Type: checks.TypeCmd, Run: []string{"true"}, Every: time.Minute}
	fs := WithPower(builtinSet(t), standby.DefaultConfig(), nil)

	for name, c := range map[string]struct {
		yaml    string
		builtin checks.Config
		want    string
	}{
		"managed docker, its check present": {managed, checks.Config{"docker": cmd}, ""},
		"managed docker, no check":          {managed, checks.Config{"kind": cmd}, `needs a check named "docker"`},
		"unmanaged docker, no check":        {"", checks.Config{}, ""},
	} {
		err := NeedChecks(parserOf(c.yaml), fs, &c.builtin)

		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want != "" && (!errors.Is(err, checks.ErrConfig) || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want a config error with %q", name, err, c.want)
		}
	}

	kind := WithPower(builtinSet(t), standby.DefaultConfig(), nil)
	kind[featKind] = features.Feature{Role: features.RoleCluster, Needs: []string{featDocker}, Ready: []string{"kind"},
		Power: &standby.Power{Start: []string{"k", "start"}, Stop: []string{"k", "stop"}}}

	err := NeedChecks(parserOf(""), kind, &checks.Config{"docker": cmd})
	if err == nil || !strings.Contains(err.Error(), `needs a check named "kind"`) {
		t.Errorf("managed kind without its check: %v", err)
	}

	if err = NeedChecks(parserOf(""), kind, &checks.Config{"docker": cmd, "kind": cmd}); err != nil {
		t.Errorf("managed kind with its check: %v", err)
	}
}

func TestCheckStatus(t *testing.T) {
	t.Parallel()

	builtin := checks.Config{"docker": {Type: checks.TypeCmd, Run: []string{"docker", "info"}, Every: time.Minute}}
	d := standby.DefaultConfig()
	d.Status = []string{"orb", "status"}

	own := checks.Config{"docker": {Type: checks.TypeCmd, Run: []string{"own", "check"}, Every: time.Minute}}
	same := maps.Clone(builtin)

	CheckStatus(&same, &builtin, d)
	CheckStatus(&own, &builtin, d)

	if got := same["docker"].Run; !slices.Equal(got, []string{"orb", "status"}) {
		t.Errorf("built-in docker check runs %q, want docker.status", got)
	}

	if got := own["docker"].Run; !slices.Equal(got, []string{"own", "check"}) {
		t.Errorf("site docker check runs %q, want its own run", got)
	}

	if got := builtin["docker"].Run; !slices.Equal(got, []string{"docker", "info"}) {
		t.Errorf("the built-in checks changed to %q", got)
	}
}

// builtinSet is the docker and kind rows and a bare tasks row, as the manifest resolves them.
func builtinSet(tb testing.TB) features.Set {
	tb.Helper()

	man, err := features.NewManifest(features.Set{
		featDocker: Row(), featKind: kindfeature.Row(), "tasks": {},
	}, nil)
	if err != nil {
		tb.Fatal(err)
	}

	return man.Builtin()
}
