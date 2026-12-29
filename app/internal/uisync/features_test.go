package uisync_test

import (
	"bytes"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/repotest"
)

func TestNeedsJSONFresh(t *testing.T) {
	t.Parallel()

	want, err := featurelist.NeedsJSON()
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(repotest.Path("ui", "src", "api", "needs.json"))
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatal("ui/src/api/needs.json is stale: run `make -C W ui-gen`")
	}
}

func TestManifestFresh(t *testing.T) {
	t.Parallel()

	want, err := featurelist.ManifestTS()
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(repotest.Path("ui", "src", "api", "manifest.ts"))
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatal("ui/src/api/manifest.ts is stale: run `make -C W ui-gen`")
	}
}

// tygoSkipped are the JSON-tagged files, by path under app/, that tygo leaves out, each with why the page reads none of it.
func tygoSkipped() map[string]string {
	return map[string]string{
		"features/events/events.go":          "decodes act and say event payloads",
		"features/remote/lan.go":             "decodes a phone check event's payload",
		"internal/area/check.go":             "a check's stored delivery payload",
		"internal/bus/delivery.go":           "stored delivery payloads",
		"internal/bus/journal.go":            "decodes a say event's payload",
		"internal/bus/subscription.go":       "decodes subscription payloads",
		"internal/features/args.go":          "a command's fields, which the manifest carries",
		"internal/features/features.go":      "the feature rows, which the manifest carries",
		"internal/features/known.go":         "the rows of needs.json, which eslint and a land read",
		"internal/features/module.go":        "a page section's rows, which the feature page reads by key",
		"internal/features/row.go":           "the sidebar's rows, which cmux/patrol.js reads",
		"internal/profile/read.go":           "decodes a capture's file",
		"internal/session/agents.go":         "decodes subagent files and transcripts",
		"internal/session/session.go":        "the session row outside the board",
		"internal/session/wind.go":           "decodes the Stop hook's input",
		"internal/tracker/classes.go":        "supervisor's answer on a class",
		"internal/tracker/deputy.go":         "decodes a reply's stored basis",
		"internal/tracker/deputy_recheck.go": "the stored answers of guard's check; the page reads web.DeputyRecheck",
		"internal/tracker/deputy_summary.go": "the stored facts and lines of a summary; the page reads web.DeputySummary",

		"internal/tracker/digest.go":   "decodes a state event's payload",
		"internal/tracker/params.go":   "decodes part specs",
		"internal/tracker/pull.go":     "the stored pull request of an issue; the page reads the issues feature's PatrolPull",
		"internal/tracker/settings.go": "the stored settings of the last start and a change's event payload",
		"internal/tracker/staffing.go": "a CLI report",
		"internal/tracker/tier.go":     "tiers of config and stored items",
		"internal/tracker/times.go":    "decodes stored check results",
		"internal/tracker/tracker.go":  "decodes stored check results",
		"internal/tracker/watch.go":    "a CLI report",
		"internal/web/wire.go":         "decodes the ids of the board's split elements",
	}
}

func TestTygoListsEveryJSONFile(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	data, err := os.ReadFile(repotest.Path("app", "tygo.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	var cfg struct {
		Packages []struct {
			Path         string   `yaml:"path"`
			IncludeFiles []string `yaml:"include_files"`
		} `yaml:"packages"`
	}

	if err = yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}

	skipped := tygoSkipped()
	unused := maps.Clone(skipped)

	for _, p := range cfg.Packages {
		if len(p.IncludeFiles) == 0 {
			continue
		}

		dir := strings.TrimPrefix(p.Path, "patrol/")

		for _, name := range jsonFiles(t, dir) {
			rel := path.Join(dir, name)
			_, skip := skipped[rel]
			listed := slices.Contains(p.IncludeFiles, name)

			if !listed && !skip {
				t.Errorf("app/%s has JSON tags: add it to include_files of %s in app/tygo.yaml, or to tygoSkipped", rel, p.Path)
			}

			if !listed {
				delete(unused, rel)
			}
		}
	}

	for _, rel := range slices.Sorted(maps.Keys(unused)) {
		t.Errorf("tygoSkipped lists %s, which is missing, listed in app/tygo.yaml or without JSON tags", rel)
	}
}

// jsonFiles are the non-test Go files of app/dir that hold a JSON tag.
func jsonFiles(t *testing.T, dir string) []string {
	t.Helper()

	files, err := filepath.Glob(repotest.Path("app", dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files in app/%s: %v", dir, err)
	}

	var out []string

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}

		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		if bytes.Contains(src, []byte(`json:"`)) {
			out = append(out, filepath.Base(file))
		}
	}

	return out
}

// parseFeatureIndex returns the feature name, its nav id (empty without one) and its page ids from one feature.ts.
func parseFeatureIndex(src []byte) (nav, name string, pageIDs []string) {
	nameRe := regexp.MustCompile(`name: '([^']+)'`)
	navRe := regexp.MustCompile(`nav: \{\s*id: '([^']+)'`)
	pagesRe := regexp.MustCompile(`(?s)pages: \[(.*?)\n?\s*\],?\n`)
	idRe := regexp.MustCompile(`\{\s*id: '([^']+)'`)

	if m := nameRe.FindSubmatch(src); m != nil {
		name = string(m[1])
	}

	if m := navRe.FindSubmatch(src); m != nil {
		nav = string(m[1])
	}

	if block := pagesRe.FindSubmatch(src); block != nil {
		for _, m := range idRe.FindAllSubmatch(block[1], -1) {
			pageIDs = append(pageIDs, string(m[1]))
		}
	}

	return nav, name, pageIDs
}

// uiFeatures reads ui/src/features/*/feature.ts: the nav ids and the page id → feature name map they declare.
func uiFeatures(t *testing.T) (ids []string, pages map[string]string) {
	t.Helper()

	files, err := filepath.Glob(repotest.Path("ui", "src", "features", "*", "feature.ts"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no features/*/feature.ts: %v", err)
	}

	pages = map[string]string{}

	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}

		nav, name, own := parseFeatureIndex(src)
		if name == "" {
			t.Fatalf("%s declares no name", file)
		}

		if nav != "" {
			ids = append(ids, nav)
		}

		for _, id := range own {
			pages[id] = name
		}
	}

	if len(ids) == 0 {
		t.Fatal("no feature declares a nav id")
	}

	if len(pages) == 0 {
		t.Fatal("no feature declares a page")
	}

	return ids, pages
}

// checkOneOwner fails unless each UI id is listed by exactly one feature and each listed entry is a UI id; it returns
// the owner of each id that has exactly one.
func checkOneOwner(t *testing.T, kind string, ids []string, list func(*features.Feature) []string) map[string]string {
	t.Helper()

	listed := map[string][]string{}
	set := builtinManifest(t).Builtin()

	for _, name := range slices.Sorted(maps.Keys(set)) {
		f := set[name]

		for _, entry := range list(&f) {
			if entry == "" {
				continue
			}

			if !slices.Contains(ids, entry) {
				t.Errorf("feature %s lists %s %q, which is unknown", name, kind, entry)
			}

			listed[entry] = append(listed[entry], name)
		}
	}

	owners := map[string]string{}

	for _, id := range ids {
		if got := listed[id]; len(got) != 1 {
			t.Errorf("%s %s is owned by %v, want exactly one feature", kind, id, got)
		} else {
			owners[id] = got[0]
		}
	}

	return owners
}

func TestUIRoutesAndPagesOwned(t *testing.T) {
	t.Parallel()

	nav, pages := uiFeatures(t)

	checkOneOwner(t, "route", nav, func(f *features.Feature) []string { return []string{f.Route} })

	owners := checkOneOwner(t, "page", slices.Sorted(maps.Keys(pages)), func(f *features.Feature) []string { return f.Pages })

	for id, drawn := range pages {
		got := builtinManifest(t).OwnerOfPage(id)
		if got != drawn {
			t.Errorf("page %s: the UI draws it in feature %q, the manifest says %q", id, drawn, got)
		}

		if owner, ok := owners[id]; ok && got != owner {
			t.Errorf("page %s: lookup says %q, manifest says %q", id, got, owner)
		}
	}
}

func builtinManifest(t *testing.T) *features.Manifest {
	t.Helper()

	man, err := featurelist.Manifest(nil)
	if err != nil {
		t.Fatal(err)
	}

	return man
}
