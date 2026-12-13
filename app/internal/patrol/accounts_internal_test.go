package patrol

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"patrol/internal/checks"
	"patrol/internal/features"
	"patrol/internal/session"
)

// accountFeatures are the built-in features with the config rows' profile needs and the sub-features of the default profiles.
func accountFeatures() features.Set {
	fs, _, _ := WithAccounts(withProfileNeeds(DefaultFeatures(testManifest())), nil, (*session.Profiles)(nil).Names(), DefaultTuning().UsageThreshold)

	return fs
}

var accountGates = map[string]string{
	"issues":  "claude/patrol",
	"tasks":   "claude/work",
	"reviews": "claude/work",
}

// withProfileNeeds is fs with the rows of config.example.yml: each gate needs its route's profile.
func withProfileNeeds(fs features.Set) features.Set {
	out := maps.Clone(fs)

	for gate, sub := range accountGates {
		f := out[gate]
		f.Needs = append(slices.Clone(f.Needs), sub)
		out[gate] = f
	}

	return out
}

func TestWithAccountsThreeProfiles(t *testing.T) {
	t.Parallel()

	fs, cs, subs := WithAccounts(DefaultFeatures(testManifest()), checks.Config{"internet": {Name: "internet"}}, []string{"patrol", "work", "extra"}, DefaultTuning().UsageThreshold)

	if len(subs) != 3 {
		t.Fatalf("subs %v, want three", subs)
	}

	for _, name := range []string{"patrol", "work", "extra"} {
		f := subs["claude/"+name]
		if f.Parent != "claude" || !slices.Equal(f.Needs, []string{"claude"}) ||
			!slices.Equal(f.Live, []string{"limit-" + name}) || !slices.Equal(f.Ready, []string{"usage-" + name}) ||
			!slices.Equal(f.Checks, []string{"usage-" + name, "limit-" + name}) {
			t.Errorf("claude/%s = %+v", name, f)
		}

		wantAccountWidget(t, name, f.Widgets)

		if _, ok := fs["claude/"+name]; !ok {
			t.Errorf("claude/%s is missing from the features", name)
		}

		wantUsageChecks(t, cs, name)
	}

	if _, ok := cs["internet"]; !ok {
		t.Error("the checks given were dropped")
	}
}

func TestWithAccountsFollowsModelRole(t *testing.T) {
	t.Parallel()

	_, _, subs := WithAccounts(features.Set{"llm": {Role: features.RoleModel}}, nil, []string{"work"}, DefaultTuning().UsageThreshold)
	if f, ok := subs["llm/work"]; !ok || f.Parent != "llm" || !slices.Equal(f.Needs, []string{"llm"}) {
		t.Errorf("subs %+v, want llm/work under the model provider llm", subs)
	}

	if fs, _, subs := WithAccounts(features.Set{"os": {}}, nil, []string{"work"}, DefaultTuning().UsageThreshold); len(subs) != 0 || len(fs) != 1 {
		t.Errorf("subs %+v, features %v: want none without a model provider", subs, fs)
	}
}

func wantAccountWidget(t *testing.T, name string, ws []features.Widget) {
	t.Helper()

	if len(ws) != 1 {
		t.Fatalf("claude/%s widgets = %+v, want one", name, ws)
	}

	w := ws[0]
	if w.Name != "account" || !slices.Equal(w.Sizes, []string{"2x1", "4x1", "4x2"}) || len(w.Jobs) != 0 {
		t.Errorf("claude/%s widget = %+v, want account at 2x1 4x1 4x2 with no job", name, w)
	}
}

func wantUsageChecks(t *testing.T, cs checks.Config, name string) {
	t.Helper()

	if u := cs["usage-"+name]; u.Type != checks.TypeUsage || u.Profile != name || u.Threshold != 90 || u.Name != "usage-"+name {
		t.Errorf("usage-%s = %+v, want a usage check of the profile at 90", name, u)
	}

	if l := cs["limit-"+name]; l.Type != checks.TypeUsage || l.Profile != name || l.Threshold != 0 {
		t.Errorf("limit-%s = %+v, want a usage check of the profile without a threshold", name, l)
	}
}

func TestWithAccountsGateNeeds(t *testing.T) {
	t.Parallel()

	for name, base := range map[string]features.Set{"manifest": DefaultFeatures(testManifest()), "rows": withProfileNeeds(DefaultFeatures(testManifest()))} {
		fs, _, _ := WithAccounts(base, nil, []string{"patrol", "work", "extra"}, DefaultTuning().UsageThreshold)

		for gate := range accountGates {
			if !slices.Equal(fs[gate].Needs, base[gate].Needs) {
				t.Errorf("%s: %s needs %v, want %v", name, gate, fs[gate].Needs, base[gate].Needs)
			}
		}
	}

	for gate := range accountGates {
		for _, need := range DefaultFeatures(testManifest())[gate].Needs {
			if strings.HasPrefix(need, "claude/") {
				t.Errorf("the manifest gives %s the profile need %s", gate, need)
			}
		}
	}
}
