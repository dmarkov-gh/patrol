package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// put writes the files, by path under dir.
func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))

		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// mod is the go.mod of local feature name.
func mod(name string) string { return "module " + modPrefix + name + "\n\ngo 1.27\n" }

// site is a patrol root with a config.yml and the given local features, and an app that is a stdlib-only module named
// patrol with internal/store and sdk packages.
func site(t *testing.T, config string, files map[string]string) (root, app string) {
	t.Helper()

	root = t.TempDir()
	app = filepath.Join(root, "app")

	put(t, app, map[string]string{
		"go.mod":                  "module patrol\n\ngo 1.27\n",
		"internal/store/store.go": "package store\n\nvar V = 1\n",
		"sdk/sdk.go":              "package sdk\n\nvar V = 1\n",
	})
	put(t, root, files)

	if config != "" {
		put(t, root, map[string]string{"config.yml": config})
	}

	return root, app
}

func read(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

const rows = `
good:
  enable: true
idle:
  enable: false
`

func TestGenerateWritesWorkspace(t *testing.T) {
	t.Parallel()

	root, app := site(t, rows, map[string]string{
		"local/features/good/go.mod":  mod("good"),
		"local/features/good/main.go": "package good\n\nimport \"patrol/sdk\"\n\nvar X = sdk.V\n",
		"local/features/idle/go.mod":  mod("idle"),
		"local/features/idle/main.go": "package idle\n",
	})

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	want := "go 1.27\n\nuse (\n\t\"./app\"\n\t\"./local/features/good\"\n)\n"
	if got := read(t, filepath.Join(root, "go.work")); got != want {
		t.Errorf("go.work = %q, want %q", got, want)
	}

	if zz := read(t, filepath.Join(app, "cmd", "patrol", "zz_local.go")); !strings.Contains(zz, `_ "local/features/good"`) {
		t.Errorf("zz_local.go lacks the import:\n%s", zz)
	}

	if exists(filepath.Join(app, "internal", "localfeatures")) {
		t.Error("localgen made app/internal/localfeatures")
	}

	if exists(filepath.Join(root, "local", "features", "good", "go.work")) {
		t.Error("a go.work landed in the feature")
	}
}

func TestGenerateLeavesOutBrokenFeature(t *testing.T) {
	t.Parallel()

	gone := filepath.Join(t.TempDir(), "gone")

	root, app := site(t, "bad: {enable: true}\n"+
		"nomod: {enable: true}\nwrongmod: {enable: true}\nlong: {enable: true}\nfar: {enable: true, path: "+gone+"}\n",
		map[string]string{
			"local/features/far/go.mod":      mod("far"),
			"local/features/far/main.go":     "package far\n",
			"local/features/bad/go.mod":      mod("bad"),
			"local/features/bad/main.go":     "package bad\n\nvar X = undefinedName\n",
			"local/features/nomod/main.go":   "package nomod\n",
			"local/features/wrongmod/go.mod": "module patrol/wrongmod\n\ngo 1.27\n",
			"local/features/long/go.mod":     mod("long"),
			"local/features/long/main.go":    longSource(),
		})

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	zz := read(t, filepath.Join(app, "cmd", "patrol", "zz_local.go"))
	if strings.Contains(zz, `_ "local/features/`) {
		t.Errorf("zz_local.go imports a feature that did not compile:\n%s", zz)
	}

	if exists(filepath.Join(root, "go.work")) {
		t.Error("go.work stays with no feature built")
	}

	if why := whyOf(t, zz, "bad"); !strings.Contains(why, "undefinedName") {
		t.Errorf("bad is off with %q, want the compiler's output", why)
	}

	if why := whyOf(t, zz, "far"); !strings.Contains(why, gone) {
		t.Errorf("far is off with %q, want its missing path %s", why, gone)
	}

	if why := whyOf(t, zz, "nomod"); !strings.Contains(why, "no go.mod") {
		t.Errorf("nomod is off with %q, want no go.mod", why)
	}

	if why := whyOf(t, zz, "wrongmod"); !strings.Contains(why, modPrefix+"wrongmod") {
		t.Errorf("wrongmod is off with %q, want the module path it needs", why)
	}

	if why := whyOf(t, zz, "long"); !strings.HasPrefix(why, "…") || len(why) > whyBytes+len("…") {
		t.Errorf("the long output is not cut to its last %d bytes behind …: %d bytes", whyBytes, len(why))
	}
}

// longSource is a package whose ten undefined names make the compiler's output exceed whyBytes.
func longSource() string {
	var b strings.Builder

	b.WriteString("package long\n")

	for i := range 10 {
		fmt.Fprintf(&b, "\nvar V%d = undefined%s%d\n", i, strings.Repeat("x", 200), i)
	}

	return b.String()
}

// whyOf is the why zz_local.go marks the feature off with.
func whyOf(t *testing.T, zz, name string) string {
	t.Helper()

	_, rest, ok := strings.Cut(zz, "localfeatures.MarkOff("+strconv.Quote(name)+", ")
	if !ok {
		t.Fatalf("%s is not marked off:\n%s", name, zz)
	}

	line, _, _ := strings.Cut(rest, "\n")

	why, err := strconv.Unquote(strings.TrimSuffix(line, ")"))
	if err != nil {
		t.Fatal(err)
	}

	return why
}

func TestGenerateRefusesInternalImport(t *testing.T) {
	t.Parallel()

	root, app := site(t, "leak: {enable: true}\nok: {enable: true}\n",
		map[string]string{
			"local/features/leak/go.mod":  mod("leak"),
			"local/features/leak/main.go": "package leak\n\nimport \"patrol/internal/store\"\n\nvar X = store.V\n",
			"local/features/ok/go.mod":    mod("ok"),
			"local/features/ok/main.go":   "package ok\n\nimport (\n\t\"local/features/ok/sub\"\n\t\"patrol/sdk\"\n)\n\nvar X = sdk.V + sub.V\n",
			"local/features/ok/sub/s.go":  "package sub\n\nvar V = 1\n",
		})

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	zz := read(t, filepath.Join(app, "cmd", "patrol", "zz_local.go"))

	if !strings.Contains(zz, `_ "local/features/ok"`) || strings.Contains(zz, `_ "local/features/leak"`) {
		t.Errorf("zz_local.go must import ok and not leak:\n%s", zz)
	}

	if why := whyOf(t, zz, "leak"); !strings.Contains(why, "patrol/internal/store") {
		t.Errorf("leak is off with %q, want the import named", why)
	}

	if work := read(t, filepath.Join(root, "go.work")); strings.Contains(work, "leak") || !strings.Contains(work, "ok") {
		t.Errorf("go.work must use ok and not leak:\n%s", work)
	}
}

func TestGenerateKeepsUnchangedFiles(t *testing.T) {
	t.Parallel()

	root, app := site(t, rows, map[string]string{
		"local/features/good/go.mod":  mod("good"),
		"local/features/good/main.go": "package good\n",
	})

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	paths := []string{filepath.Join(root, "go.work"), filepath.Join(app, "cmd", "patrol", "zz_local.go")}

	for _, p := range paths {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	for _, p := range paths {
		if info, err := os.Stat(p); err != nil || !info.ModTime().Equal(old) {
			t.Errorf("%s was rewritten: %v, %v", p, info, err)
		}
	}
}

func TestGenerateLocalPagesList(t *testing.T) {
	t.Parallel()

	page := "export const Page = () => null\n"
	root, app := site(t, "zeta: {enable: true}\ngood: {enable: true}\n"+
		"plain: {enable: true}\nidle: {enable: false}\n"+
		"bad: {enable: true}\nleak: {enable: true}\n",
		map[string]string{
			"local/features/good/go.mod":       mod("good"),
			"local/features/good/main.go":      "package good\n",
			"local/features/good/ui/index.tsx": page,
			"local/features/zeta/go.mod":       mod("zeta"),
			"local/features/zeta/main.go":      "package zeta\n",
			"local/features/zeta/ui/index.tsx": page,
			"local/features/plain/go.mod":      mod("plain"),
			"local/features/plain/main.go":     "package plain\n",
			"local/features/plain/ui/page.tsx": page,
			"local/features/idle/go.mod":       mod("idle"),
			"local/features/idle/main.go":      "package idle\n",
			"local/features/idle/ui/index.tsx": page,
			"local/features/bad/go.mod":        mod("bad"),
			"local/features/bad/main.go":       "package bad\n\nvar X = undefinedName\n",
			"local/features/bad/ui/index.tsx":  page,
			"local/features/leak/go.mod":       mod("leak"),
			"local/features/leak/main.go":      "package leak\n\nimport \"patrol/internal/store\"\n\nvar X = store.V\n",
			"local/features/leak/ui/index.tsx": page,
		})

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	list := filepath.Join(root, "ui", "local-pages.json")
	if got := read(t, list); got != `["good","zeta"]`+"\n" {
		t.Errorf("local-pages.json = %q, want only the kept features with ui/index.tsx", got)
	}

	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(list, old, old); err != nil {
		t.Fatal(err)
	}

	if err := generate(t.Context(), root, app); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Stat(list); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("an unchanged list was rewritten: %v, %v", info, err)
	}
}

func TestGenerateWithoutConfig(t *testing.T) {
	t.Parallel()

	for _, config := range []string{"", "app:\n  log: {level: info}\n", "dots: [unclosed\n"} {
		root, app := site(t, config, nil)
		put(t, root, map[string]string{"go.work": "go 1.27\n"})

		if err := generate(t.Context(), root, app); err != nil {
			t.Fatal(err)
		}

		zz := read(t, filepath.Join(app, "cmd", "patrol", "zz_local.go"))
		if strings.Contains(zz, "import") || exists(filepath.Join(root, "go.work")) {
			t.Errorf("config %q: a feature came from nowhere or a go.work stays:\n%s", config, zz)
		}
	}
}
