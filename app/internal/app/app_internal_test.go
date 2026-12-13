package app

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/features/docker"
	"patrol/internal/checks"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/patrol"
)

func TestSetGitLabHost(t *testing.T) {
	t.Setenv("GITLAB_HOST", "")
	setGitLabHost("git.example")

	if got := os.Getenv("GITLAB_HOST"); got != "git.example" {
		t.Errorf("empty env: %q", got)
	}

	setGitLabHost("other.example")

	if got := os.Getenv("GITLAB_HOST"); got != "git.example" {
		t.Errorf("set env overwritten: %q", got)
	}
}

func readSharedOf(t *testing.T, data string) *shared {
	t.Helper()

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	return sh
}

func TestDockerCheckTakesStatus(t *testing.T) {
	t.Parallel()

	sh := readSharedOf(t, "docker:\n  status: [orb, status]\n")
	if got := (*sh.checks)["docker"].Run; !slices.Equal(got, []string{"orb", "status"}) {
		t.Errorf("built-in docker check runs %q, want docker.status", got)
	}

	sh = readSharedOf(t, "docker:\n  status: [orb, status]\n  checks:\n    docker: {type: cmd, run: [own, check], every: 1m}\n")
	if got := (*sh.checks)["docker"].Run; !slices.Equal(got, []string{"own", "check"}) {
		t.Errorf("site docker check runs %q, want its own run", got)
	}
}

func TestDockerFeaturePower(t *testing.T) {
	t.Parallel()

	sh := readSharedOf(t, "docker:\n  start: [vm, start]\n  stop: [vm, stop]\n  containers: [vm, ps]\n  idle: 1h\n")
	fs := docker.WithPower(defaultFeatures(t), sh.docker, sh.kind)
	pw := fs[docker.Name].Power

	if !slices.Equal(pw.Start, []string{"vm", "start"}) || !slices.Equal(pw.Stop, []string{"vm", "stop"}) ||
		!slices.Equal(pw.Keep, []string{"vm", "ps"}) || pw.Idle != time.Hour {
		t.Errorf("docker power %+v, want docker.start, stop, containers and idle", pw)
	}
}

func TestKindSectionRead(t *testing.T) {
	t.Parallel()

	const kube = "rollouts: {kube: {clusters: {s0: {env: stage}, kind-dev: {env: stage}}}}\n"

	if sh := readSharedOf(t, kube); sh.kind != nil {
		t.Errorf("no kind section read as %+v", sh.kind)
	}

	sh := readSharedOf(t, kube+"kind: {}\n")
	if sh.kind == nil || sh.kind.Cluster != "dev" || len(sh.kind.SystemNamespaces) != 4 {
		t.Errorf("empty kind section read as %+v, want cluster dev from kube and the default namespaces", sh.kind)
	}

	sh = readSharedOf(t, kube+"kind: {cluster: own, system_namespaces: [a]}\n")
	if sh.kind.Cluster != "own" || !slices.Equal(sh.kind.SystemNamespaces, []string{"a"}) {
		t.Errorf("kind section read as %+v", sh.kind)
	}

	wantSharedErr(t, "kind: {}\n", "config kind: cluster: ")
	wantSharedErr(t, kube+"docker: {k8s: {kind: {}}}\n", "unknown key docker.k8s")
	wantSharedErr(t, kube+"kind: {cluster: x, idle: 1m}\n", "unknown key kind.idle")
}

func TestSiteUsageThresholdSurvivesProfileChecks(t *testing.T) {
	t.Parallel()

	const data = "tasks:\n  ready: [usage-work]\n  checks:\n    usage-work: {type: usage, profile: work, threshold: 80}\n"

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	withAccounts(sh, s)

	if got := (*sh.checks)["usage-work"].Threshold; got != 80 {
		t.Errorf("usage-work threshold %d, want the site's 80", got)
	}

	if got := (*sh.checks)["usage-patrol"].Threshold; got != 90 {
		t.Errorf("usage-patrol threshold %d, want the default 90", got)
	}
}

func TestBuildAddsProfileFeatures(t *testing.T) {
	t.Parallel()

	const data = "claude:\n  profiles:\n    work: {config_dir: /w}\n    extra: {config_dir: /e}\n"

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	subs := withAccounts(sh, s)

	for _, name := range []string{"patrol", "work", "extra"} {
		_, inSubs := subs["claude/"+name]
		_, inFeatures := s.patrol.Features["claude/"+name]

		if !inSubs || !inFeatures {
			t.Errorf("claude/%s in the subs %v and the features %v, want both", name, inSubs, inFeatures)
		}

		wantProfileChecks(t, sh.checks, name)
	}

	if err = fitChecks(sh, s); err != nil {
		t.Errorf("the generated features and checks are refused: %v", err)
	}
}

func wantProfileChecks(t *testing.T, cs *checks.Config, name string) {
	t.Helper()

	for _, check := range []string{"usage-" + name, "limit-" + name} {
		if k, ok := (*cs)[check]; !ok || k.Profile != name {
			t.Errorf("check %s = %+v, want a check of profile %s", check, k, name)
		}
	}
}

func wantSharedErr(t *testing.T, data, want string) {
	t.Helper()

	y, err := config.Bytes([]byte(data))
	if err == nil {
		_, err = readShared(y, io.Discard)
	}

	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%q: %v, want %q", data, err, want)
	}
}

func TestJiraSectionTakesCommonBlocks(t *testing.T) {
	t.Parallel()

	y, err := config.Bytes([]byte("jira: {site: https://j.example, project: P, needs: [net], jobs: {jira: {every: 20m}}}\n"))
	if err != nil {
		t.Fatal(err)
	}

	sec, err := config.ReadOptional(y, "jira", new(jiraSection))
	if err != nil || sec.Site != "https://j.example" || sec.Project != "P" || sec.Needs[0] != "net" || sec.Jobs["jira"].Every != 20*time.Minute {
		t.Errorf("section %+v, %v", sec, err)
	}

	if _, err = config.ReadOptional(y, "jira", &struct {
		jiraSection `yaml:",inline"`
	}{}); err != nil {
		t.Errorf("an embedded section: %v", err)
	}

	bad := &config.YAML{Data: []byte("jira: {nope: 1}\n"), Strict: true}
	if _, err = config.ReadOptional(bad, "jira", new(jiraSection)); err == nil || !strings.Contains(err.Error(), "jira.nope") {
		t.Errorf("an unknown key: %v", err)
	}
}

func TestKindSectionSetByAClusterKey(t *testing.T) {
	t.Parallel()

	const kube = "rollouts: {kube: {clusters: {kind-dev: {env: stage}}}}\n"

	for data, set := range map[string]bool{
		kube + "kind:\n":                                 false,
		kube + "kind: {power: {idle: 1m}}\n":             false,
		kube + "kind: {devkube: {values: v.yaml}}\n":     false,
		kube + "kind: {}\n":                              true,
		kube + "kind: {cluster: x}\n":                    true,
		kube + "kind: {system_namespaces: [a]}\n":        true,
		kube + "kind: {needs: [docker], cluster: dev}\n": true,
	} {
		if got := readSharedOf(t, data).kind != nil; got != set {
			t.Errorf("%q: kind section set %t, want %t", data, got, set)
		}
	}
}

// defaultFeatures are the built-in features of a new manifest.
func defaultFeatures(tb testing.TB) features.Set {
	tb.Helper()

	man, err := NewManifest()
	if err != nil {
		tb.Fatal(err)
	}

	return patrol.DefaultFeatures(man)
}
