//go:build preview

package app

import (
	"strings"
	"testing"
)

func TestSampleView(t *testing.T) {
	t.Parallel()

	if v := SampleView(); len(v.Sections) < len(defaultFeatures(t))/2 || len(v.Routes) == 0 {
		t.Errorf("sample view %+v", v)
	}
}

func TestViewDocs(t *testing.T) {
	t.Parallel()

	docs := map[string]string{}

	for _, sec := range SampleView().Sections {
		for _, r := range sec.Rows {
			docs[sec.Name+"."+r.Key] = r.Doc
		}
	}

	for key, want := range map[string]string{
		"jira.statuses.start":          "what a started task moves to",
		"kube.clusters.demo-stage.env": "the env of the cluster; empty is a context sessions may use that patrol never watches",
		"agents.coder.effort":          "the claude effort level",
		"release.rollout.checks.tag":   "check offsets after a deploy, by tag, branch, choices and later",
		"flow.issues.design_rounds":    "design check rounds of an issue",
		"languages.user_guide.patrol":  "the file the sessions of the patrol profile get",
		"profiles.patrol.config_dir":   "the claude config dir; empty is claude's default",
		"plugins.marketplaces[0].name": "the clone's directory",
		"tuning.disk_classes[0].root":  "the root its globs are relative to: work, run, repos, transcripts or caches",
	} {
		if docs[nk(key)] != want {
			t.Errorf("%s doc = %q, want %q", nk(key), docs[nk(key)], want)
		}
	}

	for key, doc := range docs {
		if doc == "" && !strings.HasSuffix(key, ".") {
			t.Errorf("%s has no doc", key)
		}
	}
}

func TestSampleViewPlugins(t *testing.T) {
	t.Parallel()

	rows := viewRows(SampleView())

	for key, want := range map[string]string{
		"plugins.marketplaces[0].name": "*acme-marketplace",
		"plugins.marketplaces[0].url":  "*https://git.example/acme/marketplace.git",
		"plugins.marketplaces[0].ref":  "*main",
		"plugins.marketplaces[1].name": "*acme-tools",
		"plugins.marketplaces[1].url":  "*https://git.example/acme/tools.git",
		"worktree.copy":                " [.env, vendor, .npmrc]",
		"devkube.ports.first":          " 18080",
		"jobs.jira.every":              " 15m",
		"checks.vpn.type":              "*cmd",
		"checks.work-net.every":        "*30s",
		"checks.unlocked.run":          " [scripts/unlocked]",
		"agents.coder.effort":          "*high",
		"issues.parallel":              "*4",
		"agents.designer.deep":         "*168h",
		"leaders.foreman.slots":        " 4",
		"features.kind.ready":          " [kind]",
	} {
		if got, ok := rows[nk(key)]; !ok || got != want {
			t.Errorf("%s = %q, want %q", nk(key), got, want)
		}
	}
}
