package tracker

import (
	"context"
	"strings"
)

const (
	itemTest       = "app/internal/cli/item_test.go"
	retryEnumsTest = "TestRetryEnumsMatchRoutes"
	hookTest       = "app/internal/gate/hook_internal_test.go"
	agentsTest     = "app/internal/agents/agents_internal_test.go"
	agentFiles     = ".claude/agents/*.md"
)

func pairRules() []placeRule {
	return []placeRule{
		{
			File:     "app/internal/cli/issue.go",
			Rule:     "with `app/internal/tracker/route.go`'s issue route: `IssueRetry.Step`'s `enum` lists the route's steps in its order",
			TestFile: itemTest,
			Test:     retryEnumsTest,
		},
		{
			File:     "app/internal/cli/part.go",
			Rule:     "with `app/internal/tracker/route.go`'s part route: `PartRetry.Step`'s `enum` lists the route's steps in its order",
			TestFile: itemTest,
			Test:     retryEnumsTest,
		},
		{
			File:     "app/internal/cli/review.go",
			Rule:     "with `app/internal/tracker/route.go`'s review route: `ReviewRetry.Step`'s `enum` lists it in its order, without `edit`",
			TestFile: itemTest,
			Test:     retryEnumsTest,
		},
		{
			File:     "ui/src/scene/critter/cast.tsx",
			Rule:     "with `app/internal/agents/agents.yml`: `CAST` has an entry for every `kind` of the agents",
			TestFile: "ui/src/scene/critter.test.ts",
			Test:     "has an entry for every kind in agents.yml",
		},
		{
			File: "app/features/*/*.go",
			Rule: "a feature's Grants with the prompts `checkedPrompts()` in `app/internal/gate/agentverbs.go` lists: " +
				"a patrol command a prompt names is one its step may run",
			TestFile: hookTest,
			Test:     "TestStepAllowlistCoversTheAgents",
		},
		{
			File: "app/internal/roles/testdata/resolved.golden.json",
			Rule: "with the Grants of `app/features/*/*.go` and the profiles of `app/internal/roles/profiles.go`: " +
				"each role's resolved verbs, groups and drops; a changed grant rewrites the golden with `-update`",
			TestFile: "app/internal/roles/resolved_internal_test.go",
			Test:     "TestResolvedGolden",
		},
		{
			File:     agentRows,
			Rule:     "with `.claude/agents/*.md`: a prompt file has a row and a step, expert or area row has its prompt file",
			TestFile: agentsTest,
			Test:     "TestRowsMatchAgentFiles",
		},
		{
			File:     agentFiles,
			Rule:     "with `app/internal/agents/agents.yml`: the prompt files and the registry rows name the same agents",
			TestFile: "app/internal/roles/roles_internal_test.go",
			Test:     "TestAgentsMatchFiles",
		},
		{
			File:     agentFiles,
			Rule:     "with `app/internal/agents/agents.yml`: a prompt's frontmatter matches the agent definition patrol launches with",
			TestFile: "app/internal/session/agentflag_internal_test.go",
			Test:     "TestAgentsJSONFrontmatter",
		},
		{
			File: "app/internal/roster/testdata/team.golden.json",
			Rule: "with the agent rows, the built-in rows of `area.Builtin()`, step registry, default models, " +
				"run outputs (the base set and a seat's `Outputs` and `NoOutputs`) and an agent file's browser tools; " +
				"adding or changing a skill, or an agent file's `skills:`, leaves it as is; " +
				"rewrite it with `go test ./internal/roster -run TestTeamGolden -update` from app/",
			TestFile: "app/internal/roster/roster_internal_test.go",
			Test:     "TestTeamGolden",
		},
		{
			File: "app/internal/patrol/testdata/prompts/*.txt",
			Rule: "with the area and leader Grants of `app/features/*/*.go`: each run's first prompt lists its patrol commands, " +
				"so a changed grant rewrites these goldens with `go test ./internal/patrol -run TestAreaPromptGolden -update` from app/",
			TestFile: "app/internal/patrol/promptgolden_internal_test.go",
			Test:     "TestAreaPromptGolden",
		},
		{
			File: "app/internal/dashboard/sidebar.go",
			Rule: "with `cmux/patrol.js`: the script reads each top-level JSON key of `Sidebar`, and each key it reads off the board " +
				"is one of them",
			TestFile: "app/internal/dashboard/sidebar_internal_test.go",
			Test:     "TestSidebarFieldsMatchTheScript",
		},
		{
			Rule:     "a command the page posts from `ui/src` is a page command a module declares: add both, or neither",
			TestFile: "app/internal/uisync/commands_test.go",
			Test:     "TestUICommandsArePageCommands",
		},
		{
			File:     "scripts/jobs/*/load",
			Rule:     "with the `Settings` of `app/features/*/*.go`: each `--start` key is a setting of the job's agent",
			TestFile: "app/internal/patrol/areas_internal_test.go",
			Test:     "TestLoadJobs",
		},
		{
			File: "Makefile",
			Rule: "with the build constraints of the Go files under `app/`: `VET_PKGS` lists the package of every file " +
				"`app-lint` does not read (`!preview` or cgo-only)",
			TestFile: "app/internal/vetpkgs/vetpkgs_internal_test.go",
			Test:     "TestAppVetCoversUntaggedFiles",
		},
	}
}

// PairRuleTestFiles is the Go test file of each pair rule.
func PairRuleTestFiles() []string {
	var files []string

	for _, r := range pairRules() {
		if strings.HasSuffix(r.TestFile, ".go") {
			files = append(files, r.TestFile)
		}
	}

	return files
}

// briefPairs lists the pairs of files a test compares, for an issue only: they are patrol's own.
func briefPairs(_ context.Context, b *brief) error {
	if b.item.Kind != KindIssue {
		return nil
	}

	b.places("when the change edits one side of a pair a test compares", pairRules())

	return nil
}
