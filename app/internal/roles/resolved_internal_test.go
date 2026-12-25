package roles

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/agents"
	"patrol/internal/features"
	"patrol/internal/repotest"
)

var update = flag.Bool("update", false, "rewrite testdata/resolved.golden.json")

const goldenPath = "testdata/resolved.golden.json"

// resolvedRow is a Row as the golden holds it: verbs and groups sorted and deduplicated.
type resolvedRow struct {
	Plugins            []string `json:"plugins"`
	Skills             []string `json:"skills"`
	DenySkills         []string `json:"deny_skills"`
	Drop               []string `json:"drop"`
	DropWithoutBrowser []string `json:"drop_without_browser"`
	Verbs              []string `json:"verbs"`
	Groups             []string `json:"groups"`
	DisableSlash       bool     `json:"disable_slash"`
	Writes             []string `json:"writes,omitempty"`
}

func resolve(r *Row) resolvedRow {
	return resolvedRow{
		Plugins: r.Plugins, Skills: r.Skills, DenySkills: r.DenySkills, Drop: r.Drop,
		DropWithoutBrowser: r.DropWithoutBrowser, Verbs: sortedSet(r.Verbs), Groups: sortedSet(r.Groups),
		DisableSlash: r.DisableSlash,
	}
}

var sessionRoles = []string{Planner, Chat, ResearchChat, AgentChat, WorktreeChat, ReposChat, ReviewChat, Rollout}

// chatKey keys an agent's agent-chat row in the golden.
const chatKey = "chat"

// resolvedOf is every session role's row and the step, ask, area and agent-chat row of every agent with a model, keyed
// `KIND ROLE`.
func resolvedOf(t *Table) map[string]resolvedRow {
	out := map[string]resolvedRow{}

	for _, role := range sessionRoles {
		out[string(Session)+" "+role] = resolve(t.For(role, Session))
	}

	for _, agent := range slices.Sorted(maps.Keys(t.Agents)) {
		for _, kind := range []Kind{Step, Ask, Area} {
			row := resolve(t.For(agent, kind))
			if kind == Area {
				row.Writes = t.WritesOf(agent)
			}

			out[string(kind)+" "+agent] = row
		}

		out[chatKey+" "+agent] = resolve(t.For(agent, Session))
	}

	return out
}

func readGolden(t *testing.T) map[string]resolvedRow {
	t.Helper()

	raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
	if err != nil {
		t.Fatal(err)
	}

	var out map[string]resolvedRow
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}

	return out
}

// shapes are the argument lists the golden's verbs and groups reach: each verb's words, plus one and plus two words,
// and each group bare and with one word.
func shapes(golden map[string]resolvedRow) [][]string {
	var verbs, groups []string

	for key := range golden {
		verbs = append(verbs, golden[key].Verbs...)
		groups = append(groups, golden[key].Groups...)
	}

	verbs, groups = sortedSet(verbs), sortedSet(groups)
	out := make([][]string, 0, 3*len(verbs)+2*len(groups))

	for _, v := range verbs {
		words, _ := verbWords(v)
		out = append(out, words, append(slices.Clone(words), "x"), append(slices.Clone(words), "x", "y"))
	}

	for _, g := range groups {
		out = append(out, []string{g}, []string{g, "x"})
	}

	return out
}

func TestResolvedGolden(t *testing.T) {
	t.Parallel()

	got := resolvedOf(testTable(t))

	if *update {
		raw := append(must(json.MarshalIndent(got, "", "  ")), '\n')
		if err := os.WriteFile(filepath.FromSlash(goldenPath), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	golden := readGolden(t)

	for _, key := range slices.Sorted(maps.Keys(golden)) {
		if want, ok := got[key]; !ok {
			t.Errorf("%s: no row", key)
		} else if !bytes.Equal(must(json.Marshal(golden[key])), must(json.Marshal(want))) {
			t.Errorf("%s:\n got %+v\nwant %+v", key, want, golden[key])
		}
	}

	for key := range got {
		if _, ok := golden[key]; !ok {
			t.Errorf("%s: a row the golden lacks", key)
		}
	}

	checkShapes(t, golden)
}

// checkShapes: each live row runs the argument lists the golden's verbs and groups reach as its golden row does.
func checkShapes(t *testing.T, golden map[string]resolvedRow) {
	t.Helper()

	all := shapes(golden)

	for key := range golden {
		kind, role, _ := strings.Cut(key, " ")
		old := &Row{Verbs: golden[key].Verbs, Groups: golden[key].Groups}

		live := testTable(t).For(role, Kind(kind))
		if kind == chatKey {
			live = testTable(t).For(role, Session)
		}

		for _, args := range all {
			if live.Runs(args) != old.Runs(args) {
				t.Errorf("%s runs %v = %v, golden %v", key, args, live.Runs(args), old.Runs(args))
			}
		}
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}

	return b
}

func TestGoldenCatchesDroppedGrant(t *testing.T) {
	t.Parallel()

	golden := must(json.Marshal(readGolden(t)))
	set, rows := builtinSet(t), agents.All()
	pairs := 0

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for i, g := range set[name].Grants {
			for j, to := range g.To {
				cut, f := maps.Clone(set), set[name]
				f.Grants = features.CloneGrants(f.Grants)

				if f.Grants[i].To = slices.Delete(f.Grants[i].To, j, j+1); len(f.Grants[i].To) == 0 {
					f.Grants = slices.Delete(f.Grants, i, i+1)
				}

				cut[name] = f

				tb, err := build(cut, rows)
				if err != nil {
					t.Fatalf("%s without %s of %q: %v", name, to, g.Verb, err)
				}

				if bytes.Equal(must(json.Marshal(resolvedOf(tb))), golden) {
					t.Errorf("%s without %s of %q still matches the golden", name, to, g.Verb)
				}

				pairs++
			}
		}
	}

	if pairs < 100 {
		t.Errorf("only %d grants", pairs)
	}
}

func TestTableFrozen(t *testing.T) {
	t.Parallel()

	row := testTable(t).For("coder", Step)
	row.Verbs[0], row.Groups[0] = "zzz", "zzz"
	row.Drop = append(row.Drop, "zzz")

	if again := testTable(t).For("coder", Step); slices.Contains(again.Verbs, "zzz") || slices.Contains(again.Groups, "zzz") || slices.Contains(again.Drop, "zzz") {
		t.Errorf("a changed row reached the table: %+v", again)
	}

	c := testTable(t).ControlList()
	c[0].Who[0], c[0].Page = "zzz", nil

	if again := testTable(t).ControlList(); again[0].Who[0] == "zzz" || len(again[0].Page) == 0 {
		t.Errorf("a changed control reached the table: %+v", again[0])
	}

	set := builtinSet(t)
	site := "issues:\n  what: x\n  grants: [{verb: issue close, to: ['set:read']}]\n  controls: [{name: x, does: x, who: [user]}]\n" +
		"site:\n  grants: [{verb: issue stop, to: ['set:read']}]\n"

	if err := yaml.Unmarshal([]byte(site), &set); err != nil {
		t.Fatal(err)
	}

	tb, err := build(set, agents.All())
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(tb, testTable(t)) {
		t.Error("a config or local row changed the grant table")
	}

	checkNoFileReads(t)
}

// checkNoFileReads: the package's code imports nothing that reads a file, the config or local features.
func checkNoFileReads(t *testing.T) {
	t.Helper()

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}

		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}

		for _, imp := range parsed.Imports {
			if path := strings.Trim(imp.Path.Value, `"`); slices.Contains([]string{"embed", "os", "io/fs", "patrol/internal/config",
				"patrol/internal/localfeatures", "patrol/internal/paths"}, path) {
				t.Errorf("%s imports %s", f, path)
			}
		}
	}
}

// TestGrantsHaveOneReader: outside features and roles no code reads a feature's Grants or Controls, so the gate and the
// session settings reach the grants only through For.
func TestGrantsHaveOneReader(t *testing.T) {
	t.Parallel()

	app := repotest.Path("app")
	skip := []string{filepath.Join(app, "internal", "features"), filepath.Join(app, "internal", "roles")}

	err := filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if slices.Contains(skip, path) || d.Name() == "node_modules" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
		case strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"):
			for _, sel := range grantReads(t, path) {
				t.Errorf("%s reads .%s", path, sel)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// grantReads are the selectors of the Go file at path that read Grants, or Controls without calling it, in a file
// whose own types have no Controls field.
func grantReads(t *testing.T, path string) []string {
	t.Helper()

	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(src, []byte(".Grants")) && !bytes.Contains(src, []byte(".Controls")) {
		return nil
	}

	file, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
	if err != nil {
		t.Fatal(err)
	}

	called, ownField := callsAndFields(file)

	var out []string

	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && !called[sel] &&
			(sel.Sel.Name == "Grants" || sel.Sel.Name == "Controls" && !ownField) {
			out = append(out, sel.Sel.Name)
		}

		return true
	})

	return out
}

// callsAndFields are the selectors file calls and whether one of its types has a Controls field.
func callsAndFields(file *ast.File) (map[*ast.SelectorExpr]bool, bool) {
	called, ownField := map[*ast.SelectorExpr]bool{}, false

	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				called[sel] = true
			}
		case *ast.Field:
			ownField = ownField || slices.ContainsFunc(x.Names, func(id *ast.Ident) bool { return id.Name == "Controls" })
		}

		return true
	})

	return called, ownField
}
