//go:build preview

package app

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/localfeatures"
	"patrol/internal/patrol"
	"patrol/internal/web"
)

func TestSampleView(t *testing.T) {
	t.Parallel()

	v := SampleView()
	if len(v.Sections) < len(defaultFeatures(t))/2 || len(v.Routes) == 0 {
		t.Errorf("sample view %+v", v)
	}

	if !slices.ContainsFunc(v.Allowed, func(g web.ConfigGrant) bool { return g.Feature == "tides" }) {
		t.Errorf("grants %+v, want one of tides", v.Allowed)
	}

	rows := map[string]web.ConfigRow{}

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			rows[sec.Name+"."+r.Key] = r
		}
	}

	if r := rows["team.agents.coder.mcp"]; r.Set || r.Value != "[]" {
		t.Errorf("team.agents.coder.mcp %+v, want an unset empty list", r)
	}

	if !rows[samplePending].Pending {
		t.Errorf("%s does not wait for a reload", samplePending)
	}

	checkSampleForms(t, rows)
	checkSamplePieces(t, v)
}

func checkSampleForms(t *testing.T, rows map[string]web.ConfigRow) {
	t.Helper()

	if r := rows["issues.steps.groom.slot"]; !r.Set || r.Edit != "bool" || r.Builtin == r.Value {
		t.Errorf("issues.steps.groom.slot %+v, want a set yes/no key off its default", r)
	}

	if r := rows[samplePendingForm]; !r.Set || !r.Pending || r.Edit == "" || r.Running == "" || r.Running == r.Value {
		t.Errorf("%s %+v, want a set key with a form, waiting beside another value in effect", samplePendingForm, r)
	}

	if r := rows["db.keep"]; !r.Set || r.Value != "0s" || r.Edit != "duration" || r.Zero == "" {
		t.Errorf("db.keep %+v, want a set duration at 0s with a meaning of 0", r)
	}
}

func checkSamplePieces(t *testing.T, v *web.ConfigView) {
	t.Helper()

	const secret, long = "hush", 10

	pieces := map[string]web.ConfigPiece{}

	for _, sec := range v.Sections {
		for _, p := range sec.Pieces {
			pieces[sec.Name+"."+p.Key] = p

			if strings.Contains(p.Text, secret) {
				t.Errorf("the piece %s.%s shows the secret", sec.Name, p.Key)
			}
		}

		for i := range sec.Rows {
			if strings.Contains(sec.Rows[i].Value, secret) {
				t.Errorf("%s.%s shows the secret", sec.Name, sec.Rows[i].Key)
			}
		}
	}

	if !strings.Contains(sample, "secret: "+secret) {
		t.Errorf("the sample does not set the secret %q", secret)
	}

	if p := pieces["rollouts.kube"]; !p.Own || strings.Count(p.Text, "\n")+1 < long {
		t.Errorf("rollouts.kube %+v, want at least %d of the file's own lines", p, long)
	}

	if p := pieces["kind.devkube.sign"]; !strings.Contains(p.Text, redacted) {
		t.Errorf("kind.devkube.sign %+v, want a redacted secret", p)
	}
}

var (
	strictFactory sync.Once
	strictAsked   atomic.Bool
)

func TestSampleViewLocalFactory(t *testing.T) {
	t.Parallel()

	strictFactory.Do(func() {
		localfeatures.Register(sampleOff, func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) {
			strictAsked.Store(true)

			return nil, errors.New("option dir is required")
		})
	})

	v := SampleView()

	if strictAsked.Load() {
		t.Error("the sample asked a local factory")
	}

	if !slices.ContainsFunc(v.Switches, func(r web.SwitchRow) bool {
		return r.Feature == sampleOff && r.Key == features.SwitchEnable
	}) {
		t.Errorf("no enable switch of %s", sampleOff)
	}
}

func TestSampleViewSwitches(t *testing.T) {
	t.Parallel()

	man, err := NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		t.Fatal(err)
	}

	v, chosen := SampleView(), sampleSet()
	known, links := map[string]bool{}, 0

	for _, m := range reg.Modules() {
		links += len(m.Links)

		for _, s := range m.Switches {
			known[s.Key] = true

			k := slices.IndexFunc(v.Switches, func(r web.SwitchRow) bool { return r.Feature == m.Name && r.Key == s.Key })
			if k < 0 {
				t.Errorf("no switch %s of %s", s.Key, m.Name)

				continue
			}

			r := v.Switches[k]

			var values []string
			for _, c := range r.Values {
				values = append(values, c.Value)
			}

			if r.Default != s.Default || r.Doc != s.Doc || r.Store != s.Store ||
				!slices.EqualFunc(values, s.Values, func(got string, want features.Choice) bool { return got == want.Value }) {
				t.Errorf("switch %+v, want the declaration %+v", r, s)
			}

			if _, set := chosen[s.Key]; r.Set != set {
				t.Errorf("%s set = %v, want %v", s.Key, r.Set, set)
			}
		}
	}

	for key := range chosen {
		if !known[key] {
			t.Errorf("sampleSet names %s, which no feature declares", key)
		}
	}

	if len(v.Links) != links {
		t.Errorf("%d links, want %d", len(v.Links), links)
	}

	for name, set := range map[string]bool{"tides": false, sampleOff: true} {
		if !slices.ContainsFunc(v.Switches, func(r web.SwitchRow) bool {
			return r.Feature == name && r.Key == features.SwitchEnable && r.Set == set
		}) {
			t.Errorf("the local feature %s has no enable switch with set = %v", name, set)
		}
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
