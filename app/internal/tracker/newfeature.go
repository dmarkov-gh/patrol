package tracker

import (
	"context"
	"strings"
)

const (
	builtinTest  = "app/internal/featurelist/builtin_test.go"
	freshTest    = "app/internal/featurelist/featurelist_test.go"
	runsTest     = "app/internal/patrol/modules_internal_test.go"
	configTest   = "app/internal/cli/cli_test.go"
	uiSyncTest   = "app/internal/uisync/features_test.go"
	rowsComplete = "TestBuiltinRowsComplete"
	uiGen        = "run `make -C W ui-gen`"
	moduleUsed   = "the module has runs or its `Declaration()` declares anything besides the feature row " +
		"(jobs, sections, commands, tables, reclaim)"
)

func featureRules() []placeRule {
	return []placeRule{
		{
			File: featureRows,
			Rule: "new package with `Declaration()` and `sdk.Declare`; `Row()` has `Order`, `What`, an unused `Icon`, and " +
				"an area-agent `Expert` if and only if it has `Scripts` or `Deep`",
			TestFile: builtinTest,
			Test:     rowsComplete,
		},
		{
			File:     "app/internal/featurelist/zz_features.go",
			Rule:     "run `go generate ./internal/featurelist` from app/",
			TestFile: freshTest,
			Test:     "TestZzFeaturesFresh",
		},
		{
			File:     "ui/src/api/needs.json",
			Rule:     uiGen,
			TestFile: uiSyncTest,
			Test:     "TestNeedsJSONFresh",
		},
		{
			File:     "ui/src/api/manifest.ts",
			Rule:     "when the row has events, a route or pages, or the module has board sections, " + uiGen,
			TestFile: uiSyncTest,
			Test:     "TestManifestFresh",
		},
		{
			File:     builtinTest,
			Rule:     "add the name to the page-order `want` list, where the row's `Order` puts it",
			TestFile: builtinTest,
			Test:     "TestNamesFollowManifest",
		},
		{
			File:     builtinTest,
			Rule:     "add the name to the sorted `want` list of features",
			TestFile: builtinTest,
			Test:     "TestBuiltinManifestDecodes",
		},
		{
			File:     "ui/src/features/*/feature.ts",
			Rule:     "when the row has a route or pages, add the feature's index with a matching nav id and page ids",
			TestFile: uiSyncTest,
			Test:     "TestUIRoutesAndPagesOwned",
		},
		{
			File: "app/internal/app/app.go",
			Rule: "when " + moduleUsed + ", use it in `useModules`",
		},
		{
			File:     runsTest,
			Rule:     "when the module has a scheduled job, use it in `useOuter` or a helper it calls",
			TestFile: "app/internal/patrol/commands_internal_test.go",
			Test:     "TestEveryJobHasARunAndTuning",
		},
		{
			File: runsTest,
			Rule: "without a scheduled job, use it there too when " + moduleUsed,
		},
		{
			File:     configTest,
			Rule:     "when config.example.yml holds a key the feature reads, add its declaration to the `patrol.ReadConfig` list",
			TestFile: configTest,
			Test:     "TestConfigLoads",
		},
	}
}

// NewFeatureRuleFiles is the file of each new-feature rule.
func NewFeatureRuleFiles() []string {
	rules := featureRules()
	files := make([]string, len(rules))

	for i, r := range rules {
		files[i] = r.File
	}

	return files
}

func iconRules() []placeRule {
	return []placeRule{
		{File: "app/internal/icon/icon.go", Rule: "add the const and its entry in `All`"},
		{File: "app/sdk/sdk.go", Rule: "add the alias"},
		{File: "ui/src/api/icon.ts", Rule: uiGen},
		{File: "ui/src/pages/patrol/feature-map.tsx", Rule: "add the lucide import and its `FEATURE_ICON_SET` entry, enforced by tsc"},
		{Rule: "give an icon to one feature only", TestFile: builtinTest, Test: rowsComplete},
	}
}

// briefNewFeature lists the rules for an issue only: they are patrol's own.
func briefNewFeature(_ context.Context, b *brief) error {
	if b.item.Kind != KindIssue {
		return nil
	}

	b.places("when the change adds a built-in feature", featureRules())
	b.places("when the change adds a feature icon", iconRules())

	if b.s.icons == nil {
		return nil
	}

	taken, free := b.s.icons()
	if len(free) == 0 {
		free = []string{"none"}
	}

	b.linef("taken icons: %s", strings.Join(taken, ", "))
	b.linef("free icons: %s", strings.Join(free, ", "))

	return nil
}
