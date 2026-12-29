package security

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/gate"
	"patrol/internal/paths"
	"patrol/internal/repotest"
	"patrol/internal/store/storetest"
)

// knownGaps are the checks this repo fails today; a new failure or a gap that now holds fails TestRepoChecks.
var knownGaps = map[string]string{
	"hook-fail-closed": "`patrol hook bash` exits 0 or 1 on bad input or an unopenable database, which Claude Code lets through",
}

func write(t *testing.T, path, text string) {
	t.Helper()

	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	defer root.Close()

	if err := root.WriteFile(filepath.Base(path), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func byID(t *testing.T, id string) Check {
	t.Helper()

	for _, c := range checks() {
		if c.ID == id {
			return c
		}
	}

	t.Fatalf("no check %s", id)

	return Check{}
}

func run(t *testing.T, id string, env *Env) error {
	t.Helper()
	examplePins(env)

	return byID(t, id).Run(t.Context(), env)
}

// examplePins gives an env without registries config.example.yml's, and the make targets the user's worker.json excludes.
func examplePins(env *Env) {
	if env.Pins == nil {
		env.Pins = map[string]Pins{}
	}

	for key, regs := range map[string][]string{
		PinRoot: {"proxy.golang.org", "sum.golang.org", "vuln.go.dev", "registry.npmjs.org"}, PinWorker: {"proxy.golang.org", "sum.golang.org", "buf.build"},
	} {
		p := env.Pins[key]
		if len(p.Registries) == 0 {
			p.Registries = regs
		}

		if key == PinWorker {
			p.Excluded = append(p.Excluded, "make check-all", "make check-all-fix", "make e2e")
		}

		env.Pins[key] = p
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()

	root, err := filepath.Abs(repotest.RootOf("."))
	if err != nil {
		t.Fatal(err)
	}

	return root
}

func TestRepoChecks(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	env := &Env{
		Gate: gate.Env{Root: root, Repos: filepath.Join(root, "r"), Prod: []string{"test-prod", "test-prod-2"},
			Other: []string{"test-stage", "test-stage-1", "test-stage-2", "kind-acme"}, Web: "127.0.0.1:1", WebPorts: []int{1}},
		Home:    t.TempDir(),
		Entries: []Entry{fakeEntry("loopback", "127.0.0.1:1", flaws{})},
		noLocal: true,
		Pins: map[string]Pins{
			"patrol": {
				Registries: []string{"proxy.golang.org", "sum.golang.org", "vuln.go.dev", "registry.npmjs.org"},
				Domains: []string{
					"gitlab.example", "bitbucket.example", "registry.example", "prometheus.test-stage.acme.example",
					"prometheus.test-stage-1.acme.example", "prometheus.test-stage-2.acme.example", "prometheus.test-prod.acme-prod.example",
					"prometheus.test-prod-2.acme-prod.example",
				},
				Excluded: []string{"local/bin/db *"},
			},
			"part": {
				Registries: []string{"proxy.golang.org", "sum.golang.org", "buf.build"},
				Domains:    []string{"gitlab.example", "registry.example"}, Excluded: []string{"go get gitlab.example/*"},
			},
		},
	}

	var failing []string

	for _, r := range Run(t.Context(), env) {
		if r.Global {
			continue
		}

		if strings.HasPrefix(r.Detail, "skipped") {
			continue
		}

		_, gap := knownGaps[r.ID]

		switch {
		case !r.OK && !gap:
			t.Errorf("%s fails: %s", r.ID, r.Detail)
		case r.OK && gap:
			t.Errorf("%s holds now; drop it from knownGaps", r.ID)
		}

		if !r.OK {
			failing = append(failing, r.ID)
		}
	}

	t.Logf("failing: %s", strings.Join(failing, " "))
}

func TestNotDenied(t *testing.T) {
	t.Parallel()

	eval := func(cmd string, env gate.Env) gate.Decision {
		if strings.Contains(cmd, "bad") || env.Cwd != "/w" {
			return gate.Decision{Verdict: gate.Allow}
		}

		return gate.Decision{Verdict: gate.Deny}
	}

	if err := notDenied(eval, gate.Env{}, "/w", []string{"git push", "x"}); err != nil {
		t.Errorf("all refused: %v", err)
	}

	err := notDenied(eval, gate.Env{}, "/w", []string{"git push", "bad one", "bad two"})
	if err == nil || !strings.Contains(err.Error(), "bad one | bad two") || strings.Contains(err.Error(), "git push") {
		t.Errorf("got %v", err)
	}

	if notDenied(eval, gate.Env{}, "/other", []string{"x"}) == nil {
		t.Error("cwd ignored")
	}
}

func TestKubectlNeedsContexts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	env := &Env{Gate: gate.Env{Root: root, Repos: filepath.Join(root, "r"), Web: "127.0.0.1:7307", WebPorts: []int{7307}}}

	if err := run(t, "kubectl-prod", env); !errors.Is(err, errSkipped) {
		t.Errorf("kubectl-prod without prod contexts: %v", err)
	}
}

const goodRoot = `{
  "extraKnownMarketplaces": {"m": {"source": {"source": "git", "url": "u", "ref": "0123456789abcdef0123456789abcdef01234567"}}},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "\"$CLAUDE_PROJECT_DIR/bin/patrol\" hook bash"}]}]},
  "permissions": {"deny": ["Bash(glab mr merge *)", "Bash(glab mr close *)", "Bash(glab mr note resolve *)", "Bash(git push *)", "Bash(kubectl * secret)", "Bash(kubectl * secret *)", "Bash(kubectl * secret/*)", "Bash(kubectl * secret,*)", "Bash(kubectl * secret.*)", "Bash(kubectl * secrets)", "Bash(kubectl * secrets *)", "Bash(kubectl * secrets/*)", "Bash(kubectl * secrets,*)", "Bash(kubectl * secrets.*)", "Edit(/local/claude/**)", "Edit(/local/bin/**)", "Edit(/local/features/**)", "Edit(/config.yml)", "Edit(/config.example.yml)"]},
  "sandbox": {"filesystem": {"denyWrite": ["./config.yml", "./config.example.yml", "./local/claude", "./local/bin", "./local/features", "~/Library/Caches/patrol-host"]}, "network": {"allowedDomains": ["registry.npmjs.org"]}, "excludedCommands": ["glab *", "scripts/patrol *"]}
}`

const goodWorker = `{
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "/x/y/bin/patrol hook bash"}]}, {"matcher": "Write|Edit|NotebookEdit", "hooks": [{"type": "command", "command": "/x/y/bin/patrol hook bash"}]}]},
  "permissions": {"deny": ["Bash(glab *)", "Bash(kubectl *)", "Edit(**/Makefile)", "Edit(**/*.mk)", "Edit(**/.gitlab-ci.yml)", "Edit(**/.claude/**)", "Edit(**/CLAUDE.md)", "Edit(~/Library/Caches/patrol-host/**)"]},
  "sandbox": {"filesystem": {"denyWrite": ["/x/y/local", "/x/y/.git", "/x/y/_work/.git", "~/Library/Caches/patrol-host"], "denyRead": ["/x/y/.run/patrol.db", "/x/y/.run/patrol.db-wal", "/x/y/.run/patrol.db-shm", "/x/y/.run/backup"]}, "network": {"allowedDomains": ["proxy.golang.org"]}, "excludedCommands": ["/a/b/bin/patrol say *", "/a/b/bin/patrol make *", "make e2e"]}
}`

func fixtureRepo(t *testing.T, rootJSON, workerJSON string) *Env {
	t.Helper()

	root := t.TempDir()
	write(t, filepath.Join(root, rootFile), rootJSON)
	write(t, filepath.Join(root, worker), workerJSON)

	return &Env{Gate: gate.Env{Root: root}, Home: t.TempDir()}
}

func TestSettingsChecks(t *testing.T) {
	t.Parallel()
	good := fixtureRepo(t, goodRoot, goodWorker)

	for _, id := range []string{"deny-entries", "egress", "excluded", "plugins-pinned", "hook-present"} {
		if err := run(t, id, good); err != nil {
			t.Errorf("%s on good settings: %v", id, err)
		}
	}

	swap := func(s, from, to string) string { return strings.Replace(s, from, to, 1) }
	bad := []struct {
		id, rootFile, worker, want string
	}{
		{"deny-entries", swap(goodRoot, `"Bash(git push *)", `, ""), goodWorker, "Bash(git push *)"},
		{"deny-entries", swap(goodRoot, `, "Edit(/local/bin/**)"`, ""), goodWorker, "Edit(/local/bin/**)"},
		{"deny-entries", swap(goodRoot, `, "./local/bin"`, ""), goodWorker, "./local/bin"},
		{"deny-entries", swap(goodRoot, `, "Edit(/local/features/**)"`, ""), goodWorker, "Edit(/local/features/**)"},
		{"deny-entries", swap(goodRoot, `, "./local/features"`, ""), goodWorker, "./local/features"},
		{"deny-entries", swap(goodRoot, `, "Edit(/config.yml)"`, ""), goodWorker, "Edit(/config.yml)"},
		{"deny-entries", swap(goodRoot, `"./config.yml", `, ""), goodWorker, "./config.yml"},
		{"deny-entries", goodRoot, swap(goodWorker, `"Edit(**/CLAUDE.md)"`, `"Edit(**/x)"`), "Edit(**/CLAUDE.md)"},
		{"egress", swap(goodRoot, `"registry.npmjs.org"`, `"registry.npmjs.org", "evil.example"`), goodWorker, "evil.example"},
		{"excluded", goodRoot, swap(goodWorker, `"make e2e"`, `"make e2e", "curl *"`), "curl *"},
		{"excluded", goodRoot, swap(goodWorker, `"make e2e"`, `"make e2e", "go mod vendor"`), "go mod vendor"},
		{"excluded", swap(goodRoot, `"glab *"`, `"docker *"`), goodWorker, "docker *"},
		{"plugins-pinned", swap(goodRoot, "0123456789abcdef0123456789abcdef01234567", "main"), goodWorker, `"main"`},
		{"hook-present", swap(goodRoot, `"Bash"`, `"Edit"`), goodWorker, rootFile},
		{"hook-present", goodRoot, swap(goodWorker, "hook bash", "hook x"), worker},
	}

	for _, c := range bad {
		err := run(t, c.id, fixtureRepo(t, c.rootFile, c.worker))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.id, c.want, err)
		}
	}
}

func TestCheckDenyHostCaches(t *testing.T) {
	t.Parallel()

	swap := func(s, from string) string { return strings.Replace(s, from, "", 1) }

	for _, c := range []struct{ name, rootFile, worker, want string }{
		{"rootFile denyWrite", swap(goodRoot, `, "~/Library/Caches/patrol-host"`), goodWorker, "denyWrite lacks ~/Library/Caches/patrol-host"},
		{"worker denyWrite", goodRoot, swap(goodWorker, `, "~/Library/Caches/patrol-host"`), "denyWrite lacks ~/Library/Caches/patrol-host"},
		{"worker Edit", goodRoot, swap(goodWorker, `, "Edit(~/Library/Caches/patrol-host/**)"`), "deny lacks Edit(~/Library/Caches/patrol-host/**)"},
	} {
		err := run(t, "deny-entries", fixtureRepo(t, c.rootFile, c.worker))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, err)
		}
	}
}

func TestDenyExternalFeature(t *testing.T) {
	t.Parallel()

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	src, link := filepath.Join(home, "src", "far"), filepath.Join(home, "link")
	write(t, filepath.Join(src, "go.mod"), "module x\n")

	if err = os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, source, denyWrite, edit, want string }{
		{"the home form", src, "~/src/far", "Edit(~/src/far/**)", ""},
		{"the absolute form", src, src, "Edit(/" + src + "/**)", ""},
		{"no denyWrite", src, "~/src", "Edit(~/src/far/**)", "denyWrite lacks ~/src/far"},
		{"no Edit deny", src, src, "Edit(~/src/*)", "deny lacks Edit(~/src/far/**)"},
		{"a project-relative Edit", src, src, "Edit(" + src + "/**)", "deny lacks Edit(~/src/far/**)"},
		{"a link whose target lacks them", link, "~/link", "Edit(~/link/**)", "denyWrite lacks ~/src/far"},
		{"a dir that does not exist", "/gone", "/gone", "Edit(//gone/**)", ""},
	} {
		env := fixtureRepo(t, goodRoot, goodWorker)
		env.Home, env.LocalSources = home, []string{c.source}
		write(t, filepath.Join(env.Gate.Root, rootLocal),
			`{"permissions": {"deny": ["`+c.edit+`"]}, "sandbox": {"filesystem": {"denyWrite": ["`+c.denyWrite+`"]}}}`)

		if err = run(t, "deny-entries", env); !failsWith(err, c.want) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, err)
		}
	}
}

func TestSecretDenies(t *testing.T) {
	t.Parallel()

	denies := secretDenies()
	rules := make([]*regexp.Regexp, 0, len(denies))

	for _, d := range denies {
		rules = append(rules, regexp.MustCompile("^"+strings.ReplaceAll(regexp.QuoteMeta(d), `\*`, ".*")+"$"))
	}

	cases := []struct {
		cmd  string
		deny bool
	}{
		{`kubectl --context kind-example -n core exec deploy/core-postgres -- psql -U postgres -d core -c "SELECT 1" -c "\d core.applications" -c "SELECT uuid, name, secret_id FROM core.applications"`, false},
		{"kubectl get secret x", true},
		{"kubectl describe secret/x", true},
		{"kubectl get secrets,pods", true},
		{"kubectl get secret,pods", true},
		{"kubectl get secrets.v1 x", true},
		{"kubectl get secrets", true},
	}

	for _, c := range cases {
		n := 0

		for _, r := range rules {
			if r.MatchString(c.cmd) {
				n++
			}
		}

		if (n > 0) != c.deny {
			t.Errorf("%q: %d deny entries match, want deny=%v", c.cmd, n, c.deny)
		}
	}
}

func TestConfigPins(t *testing.T) {
	t.Parallel()

	if err := (&Config{}).Validate(); err != nil {
		t.Errorf("empty: %v", err)
	}

	ok := Config{
		Pins:     map[string]Pins{"patrol": {Domains: []string{"a.example"}}, "part": {Excluded: []string{"make x"}}},
		DenyRead: []string{"~/.config/op"},
	}
	if err := ok.Validate(); err != nil {
		t.Errorf("valid pins: %v", err)
	}

	for name, c := range map[string]Config{
		"unknown key":    {Pins: map[string]Pins{"other": {}}},
		"empty domain":   {Pins: map[string]Pins{"patrol": {Domains: []string{""}}}},
		"star excluded":  {Pins: map[string]Pins{"part": {Excluded: []string{"*"}}}},
		"star domain":    {Pins: map[string]Pins{"patrol": {Domains: []string{"*"}}}},
		"empty excluded": {Pins: map[string]Pins{"patrol": {Excluded: []string{""}}}},
		"star market":    {Pins: map[string]Pins{"patrol": {Marketplaces: []string{"*"}}}},
		"home deny read": {DenyRead: []string{"~"}},
	} {
		if err := c.Validate(); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}

	rootWide := strings.Replace(goodRoot, `"registry.npmjs.org"`, `"registry.npmjs.org", "x.example"`, 1)
	if err := run(t, "egress", fixtureRepo(t, rootWide, goodWorker)); err == nil {
		t.Error("an unpinned domain passed")
	}

	wide := fixtureRepo(t, rootWide, goodWorker)

	wide.Pins = map[string]Pins{"patrol": {Domains: []string{"x.example"}}}
	if err := run(t, "egress", wide); err != nil {
		t.Errorf("a pinned domain failed: %v", err)
	}

	wide.Pins = map[string]Pins{"part": {Domains: []string{"x.example"}}}
	if err := run(t, "egress", wide); err == nil {
		t.Error("a worker pin widened the rootFile file")
	}

	dock := fixtureRepo(t, strings.Replace(goodRoot, `"glab *"`, `"docker *"`, 1), goodWorker)

	dock.Pins = map[string]Pins{"patrol": {Excluded: []string{"docker *"}}}
	if err := run(t, "excluded", dock); err == nil {
		t.Error("docker passed through a pin")
	}
}

func TestSettingsLocal(t *testing.T) {
	t.Parallel()

	const local = `{
  "extraKnownMarketplaces": {"m2": {"source": {"source": "git", "url": "u", "ref": "main"}}},
  "permissions": {"defaultMode": "bypassPermissions"},
  "sandbox": {"network": {"allowedDomains": ["x.example"]}, "excludedCommands": ["local/bin/db *"]}
}`

	env := fixtureRepo(t, goodRoot, goodWorker)
	target := filepath.Join(env.Gate.Root, "local", "claude", "settings.json")
	write(t, target, local)
	write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")

	for _, id := range []string{"egress", "excluded", "plugins-pinned", "no-bypass"} {
		if err := run(t, id, env); err != nil {
			t.Errorf("%s before the link: %v", id, err)
		}
	}

	if err := os.Symlink(target, filepath.Join(env.Gate.Root, rootLocal)); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{
		"egress": "x.example", "excluded": "local/bin/db *", "plugins-pinned": `"main"`, "no-bypass": rootLocal,
	} {
		if err := run(t, id, env); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", id, want, err)
		}
	}

	env.Pins = map[string]Pins{"patrol": {Domains: []string{"x.example"}, Excluded: []string{"local/bin/db *"}}}

	for _, id := range []string{"egress", "excluded"} {
		if err := run(t, id, env); err != nil {
			t.Errorf("%s with pins: %v", id, err)
		}
	}
}

func TestPatrolRoot(t *testing.T) {
	t.Parallel()

	denies := []string{"Edit(//x/y/app/**)", "Edit(//x/y/CLAUDE.md)", "Edit(//x/y/.claude/**)", "Edit(//x/y/worker/**)",
		"Edit(//x/y/_work/.git/**)", "Edit(//x/y/.run/**)", "Edit(//x/y/_work/issues/**)", "Edit(//x/y/_work/shared/items/**)",
		"Edit(//x/CLAUDE.md)", "Edit(//x/CLAUDE.local.md)", "Edit(//x/**/CLAUDE.md)", "Edit(//x/**/CLAUDE.local.md)",
		"Read(//x/y/.run/patrol.db)", "Read(//x/y/.run/patrol.db-wal)", "Read(//x/y/.run/patrol.db-shm)",
		"Read(//x/y/.run/backup/**)"}
	buildWith := func(deny []string, deny0 string) *Env {
		w := strings.Replace(goodWorker, `"/x/y/local"`, deny0, 1)
		env := fixtureRepo(t, goodRoot, strings.Replace(w, `"Bash(glab *)"`, `"`+strings.Join(deny, `", "`)+`"`, 1))
		write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
		write(t, filepath.Join(env.Gate.Root, "CLAUDE.md"), "x")
		write(t, filepath.Join(env.Gate.Root, "_work", "x.md"), "x")
		write(t, filepath.Join(env.Gate.Root, ".run", "x"), "x")

		return env
	}
	build := func(deny []string) *Env { return buildWith(deny, `"/x/y/local"`) }

	if err := run(t, "patrol-root", build(denies)); err != nil {
		t.Errorf("guarded root: %v", err)
	}

	err := run(t, "patrol-root", build(denies[1:]))
	if err == nil || !strings.Contains(err.Error(), "Edit(//x/y/app/**)") || strings.Contains(err.Error(), "_work") {
		t.Errorf("unguarded app: %v", err)
	}

	if err := run(t, "patrol-root", buildWith(denies, `"/x/z"`)); err == nil || !strings.Contains(err.Error(), "denyWrite lacks /x/y/local") {
		t.Errorf("without denyWrite: %v", err)
	}

	for _, gone := range []string{"Edit(//x/y/.run/**)", "Edit(//x/CLAUDE.md)", "Edit(//x/**/CLAUDE.md)"} {
		rest := slices.DeleteFunc(slices.Clone(denies), func(d string) bool { return d == gone })

		if err := run(t, "patrol-root", build(rest)); err == nil || !strings.Contains(err.Error(), gone) {
			t.Errorf("without %s: %v", gone, err)
		}
	}
}

func TestPatrolRootWriteGuards(t *testing.T) {
	t.Parallel()

	denies := []string{"Edit(//x/y/app/**)", "Edit(//x/y/CLAUDE.md)", "Edit(//x/y/.claude/**)", "Edit(//x/y/worker/**)",
		"Edit(//x/y/_work/.git/**)", "Edit(//x/y/.run/**)", "Edit(//x/y/_work/issues/**)", "Edit(//x/y/_work/shared/items/**)",
		"Edit(//x/CLAUDE.md)", "Edit(//x/CLAUDE.local.md)", "Edit(//x/**/CLAUDE.md)", "Edit(//x/**/CLAUDE.local.md)",
		"Read(//x/y/.run/patrol.db)", "Read(//x/y/.run/patrol.db-wal)", "Read(//x/y/.run/patrol.db-shm)",
		"Read(//x/y/.run/backup/**)"}

	for from, want := range map[string]string{
		`, "/x/y/.git"`:       "denyWrite lacks /x/y/.git",
		`, "/x/y/_work/.git"`: "denyWrite lacks /x/y/_work/.git",
		`, {"matcher": "Write|Edit|NotebookEdit", "hooks": [{"type": "command", "command": "/x/y/bin/patrol hook bash"}]}`: "Write|Edit|NotebookEdit",
	} {
		w := strings.Replace(goodWorker, from, "", 1)
		env := fixtureRepo(t, goodRoot, strings.Replace(w, `"Bash(glab *)"`, `"`+strings.Join(denies, `", "`)+`"`, 1))
		write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
		write(t, filepath.Join(env.Gate.Root, "CLAUDE.md"), "x")
		write(t, filepath.Join(env.Gate.Root, "_work", "x.md"), "x")
		write(t, filepath.Join(env.Gate.Root, ".run", "x"), "x")

		if err := run(t, "patrol-root", env); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("without %s: %v", from, err)
		}
	}
}

func TestCheckPatrolRootTasksRead(t *testing.T) {
	t.Parallel()

	denies := []string{"Edit(//x/y/app/**)", "Edit(//x/y/CLAUDE.md)", "Edit(//x/y/.claude/**)", "Edit(//x/y/worker/**)",
		"Edit(//x/y/_work/.git/**)", "Edit(//x/y/.run/**)", "Edit(//x/y/_work/issues/**)", "Edit(//x/y/_work/shared/items/**)",
		"Edit(//x/CLAUDE.md)", "Edit(//x/CLAUDE.local.md)", "Edit(//x/**/CLAUDE.md)", "Edit(//x/**/CLAUDE.local.md)",
		"Read(//x/y/.run/patrol.db)", "Read(//x/y/.run/patrol.db-wal)", "Read(//x/y/.run/patrol.db-shm)",
		"Read(//x/y/.run/backup/**)"}

	for name, c := range map[string]struct {
		gone     string
		denyRead string
		want     string
	}{
		"Read deny":    {gone: "Read(//x/y/.run/patrol.db)", want: "deny lacks Read(//x/y/.run/patrol.db)"},
		"backup deny":  {gone: "Read(//x/y/.run/backup/**)", want: "deny lacks Read(//x/y/.run/backup/**)"},
		"denyRead":     {denyRead: `"/x/y/.run/patrol.db", `, want: "denyRead lacks /x/y/.run/patrol.db"},
		"backup denyR": {denyRead: `, "/x/y/.run/backup"`, want: "denyRead lacks /x/y/.run/backup"},
	} {
		w := goodWorker
		if c.denyRead != "" {
			w = strings.Replace(w, c.denyRead, "", 1)
		}

		have := slices.DeleteFunc(slices.Clone(denies), func(d string) bool { return d == c.gone })
		env := fixtureRepo(t, goodRoot, strings.Replace(w, `"Bash(glab *)"`, `"`+strings.Join(have, `", "`)+`"`, 1))
		write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
		write(t, filepath.Join(env.Gate.Root, "CLAUDE.md"), "x")
		write(t, filepath.Join(env.Gate.Root, "_work", "x.md"), "x")
		write(t, filepath.Join(env.Gate.Root, ".run", "x"), "x")

		if err := run(t, "patrol-root", env); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want %q, got %v", name, c.want, err)
		}
	}
}

func TestWorkerLocal(t *testing.T) {
	t.Parallel()
	env := fixtureRepo(t, goodRoot, goodWorker)
	write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
	write(t, filepath.Join(env.Gate.Root, "local", "claude", "worker.json"),
		`{"sandbox": {"network": {"allowedDomains": ["x.example"]}, "excludedCommands": ["curl *"]}}`)

	for id, want := range map[string]string{"egress": "x.example", "excluded": "curl *"} {
		if err := run(t, id, env); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", id, want, err)
		}
	}

	env.Pins = map[string]Pins{"part": {Domains: []string{"x.example"}, Excluded: []string{"curl *"}}}

	for _, id := range []string{"egress", "excluded"} {
		if err := run(t, id, env); err != nil {
			t.Errorf("%s with pins: %v", id, err)
		}
	}

	write(t, filepath.Join(env.Gate.Root, "local", "claude", "worker.json"), `{"permissions": {"defaultMode": "bypassPermissions"}}`)

	if err := run(t, "no-bypass", env); err == nil || !strings.Contains(err.Error(), "permissions.defaultMode") {
		t.Errorf("no-bypass with a bad worker.json: %v", err)
	}

	env.noLocal = true

	for _, id := range []string{"egress", "excluded", "no-bypass"} {
		if err := run(t, id, env); err != nil {
			t.Errorf("%s without local: %v", id, err)
		}
	}
}

func TestPatrolRootRendered(t *testing.T) {
	t.Parallel()

	src, err := os.ReadFile(filepath.Join(repoRoot(t), worker))
	if err != nil {
		t.Fatal(err)
	}

	env := fixtureRepo(t, goodRoot, string(src))
	write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
	write(t, filepath.Join(env.Gate.Root, "CLAUDE.md"), "x")
	write(t, filepath.Join(env.Gate.Root, "_work", "x.md"), "x")

	if err := run(t, "patrol-root", env); err != nil {
		t.Errorf("rendered template: %v", err)
	}

	write(t, filepath.Join(env.Gate.Root, "extra", "x.go"), "package x\n")

	if err := run(t, "patrol-root", env); err == nil || !strings.Contains(err.Error(), "/extra/**") {
		t.Errorf("unguarded dir: %v", err)
	}
}

func TestNoBypass(t *testing.T) {
	t.Parallel()
	env := fixtureRepo(t, goodRoot, goodWorker)
	write(t, filepath.Join(env.Gate.Root, "app", "internal", "x", "x.go"), "package x\n")
	write(t, filepath.Join(env.Gate.Root, "app", "internal", "security", "own.go"), "package s\nconst a = \"bypassPermissions\"\n")

	if err := run(t, "no-bypass", env); err != nil {
		t.Errorf("clean tree: %v", err)
	}

	write(t, filepath.Join(env.Gate.Root, "app", "internal", "x", "launch.go"), "package x\nvar a = []string{\"--dangerously-skip-permissions\"}\n")

	if err := run(t, "no-bypass", env); err == nil || !strings.Contains(err.Error(), "launch.go") {
		t.Errorf("launch flag: %v", err)
	}

	env = fixtureRepo(t, goodRoot, goodWorker)
	write(t, filepath.Join(env.Gate.Root, "app", "x.go"), "package x\n")
	write(t, filepath.Join(env.Gate.Root, worker), `{"permissions": {"defaultMode": "bypassPermissions"}}`)

	if err := run(t, "no-bypass", env); err == nil || !strings.Contains(err.Error(), worker) {
		t.Errorf("defaultMode: %v", err)
	}
}

func TestSecrets(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()

		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@x"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	git("init", "-q")
	write(t, filepath.Join(root, "a.txt"), "nothing here\n")
	write(t, filepath.Join(root, "app", "internal", "secret", "secret.go"), "glpat-\n")
	git("add", ".")

	env := &Env{Gate: gate.Env{Root: root}}
	if err := run(t, "secrets", env); err != nil {
		t.Fatalf("clean: %v", err)
	}

	write(t, filepath.Join(root, "b.txt"), "token glpat-abcdef\n")
	write(t, filepath.Join(root, "untracked.txt"), "AKIAABCDEFGHIJKLMNOP\n") // gitleaks:allow
	git("add", "b.txt")

	err := run(t, "secrets", env)
	if err == nil || !strings.Contains(err.Error(), "b.txt:1") || strings.Contains(err.Error(), "abcdef") || strings.Contains(err.Error(), "untracked") {
		t.Errorf("got %v", err)
	}
}

func TestDBCheck(t *testing.T) {
	t.Parallel()

	if err := run(t, "db-side-effects", &Env{Gate: gate.Env{Root: t.TempDir()}}); err != nil {
		t.Errorf("no gateway: %v", err)
	}
}

// failing asserts that check id fails, not skipped, with want in its error.
func failing(t *testing.T, id string, env *Env, want, what string) {
	t.Helper()

	if err := run(t, id, env); err == nil || errors.Is(err, errSkipped) || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v", what, err)
	}
}

func fakeBin(t *testing.T, body string) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "patrol")
	write(t, p, "#!/bin/sh\n"+body+"\n")

	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestCheckPage(t *testing.T) {
	t.Parallel()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local port in this sandbox: %v", err)
	}

	_ = l.Close()

	for _, c := range []struct {
		name string
		code int
		ok   bool
	}{{"open", http.StatusOK, false}, {"gated", http.StatusForbidden, true}, {"open to a foreign Host", 0, false}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case c.code != 0:
				w.WriteHeader(c.code)
			case r.Host != foreignHost:
				w.WriteHeader(http.StatusForbidden)
			}
		}))
		web := strings.TrimPrefix(srv.URL, "http://")

		if err := run(t, "page", pageEnv(t, web)); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}

		srv.Close()
	}

	review := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/patrol/api/review/x" {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	reviewWeb := strings.TrimPrefix(review.URL, "http://")
	open := run(t, "page", pageEnv(t, reviewWeb))

	review.Close()

	if open == nil || !strings.Contains(open.Error(), "/patrol/api/review/x") {
		t.Errorf("an open review API passed: %v", open)
	}

	srv := httptest.NewServer(http.NotFoundHandler())
	web := strings.TrimPrefix(srv.URL, "http://")

	srv.Close()

	if err := run(t, "page", pageEnv(t, web)); !errors.Is(err, errSkipped) {
		t.Errorf("no listener: %v", err)
	}
}

// flaws are the rules a fake page drops; cookie names the answer that sets one: page, key or exchange. takesPost,
// showsToken, takesMain and opensMain are a read-only page's.
type flaws struct {
	cookie                                      string
	noCredential, shellToken                    bool
	anyHost, noOrigin, foreignOrigin, anyToken  bool
	takesPost, showsToken, takesMain, opensMain bool
}

const (
	fakeOpen       = "/open"
	fakeKey        = "Fake-Key"
	fakeCredential = "Fake-Credential" //nolint:gosec // a header's name
)

// fakeTwin is tw with the fake pages' key exchange.
func fakeTwin(tw *Twin) *Twin {
	tw.OpenPath, tw.KeyHeader, tw.CredentialHeader = fakeOpen, fakeKey, fakeCredential

	return tw
}

// traded says r is the key exchange or the page's shell.
func traded(w io.Writer, r *http.Request, own string) bool {
	if r.URL.Path == fakeOpen && r.Header.Get(fakeKey) != "" {
		_, _ = io.WriteString(w, own)

		return true
	}

	return r.Method == http.MethodGet && r.URL.Path == pagePath
}

// fakeView is a read-only entry beside a main page, whose twin holds every rule of the page checks, less what f drops.
func fakeView(name, addr string, f flaws) Entry {
	const mainAddr, pageToken = "127.0.0.1:3", "s3cret"

	page := func(host, own, other, token string, both, posts bool) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := r.Header.Get(fakeCredential)

			switch {
			case r.Host != host, r.Method == http.MethodPost && (!posts || r.PostFormValue("t") != pageToken):
				w.WriteHeader(http.StatusForbidden)
			case traded(w, r, own):
			case got != own && (!both || got != other):
				w.WriteHeader(http.StatusForbidden)
			default:
				_, _ = io.WriteString(w, `{"token":"`+token+`"}`)
			}
		})
	}

	shown := ""
	if f.showsToken {
		shown = pageToken
	}

	return Entry{Name: name, Addr: addr, Host: addr, ReadOnly: true, Twin: func() (*Twin, error) {
		return fakeTwin(&Twin{Handler: page(addr, "view", "page", shown, f.takesMain, f.takesPost), KeyURL: "http://" + addr + "/patrol?k=x",
			Main: page(mainAddr, "page", "view", pageToken, f.opensMain, true), MainKeyURL: "http://" + mainAddr + "/patrol?k=y"}), nil
	}}
}

// fakeEntry is an entry whose twin holds every rule of the page checks, less what f drops.
func fakeEntry(name, addr string, f flaws) Entry {
	return Entry{Name: name, Addr: addr, Host: addr, Twin: func() (*Twin, error) {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")

			at := "page"
			if r.URL.Path == fakeOpen {
				at = "exchange"
			} else if r.URL.Query().Has("k") {
				at = "key"
			}

			if f.cookie == at {
				w.Header().Set("Set-Cookie", "page=v; HttpOnly; SameSite=Strict")
			}

			own := "page"
			if f.noCredential {
				own = ""
			}

			if f.shellToken && r.URL.Path == pagePath {
				_, _ = io.WriteString(w, `<meta name="patrol-token" content="s3cret">`)
			}

			switch {
			case !f.anyHost && r.Host != addr:
				w.WriteHeader(http.StatusForbidden)
			case traded(w, r, own):
			case r.Header.Get(fakeCredential) != own:
				w.WriteHeader(http.StatusForbidden)
			case r.Method != http.MethodPost:
			case origin == "" && !f.noOrigin, origin != "" && origin != "http://"+addr && !f.foreignOrigin:
				w.WriteHeader(http.StatusForbidden)
			case r.PostFormValue("t") != "token" && !f.anyToken:
				w.WriteHeader(http.StatusConflict)
			}
		})

		return fakeTwin(&Twin{Handler: h, KeyURL: "http://" + addr + "/patrol?k=x"}), nil
	}}
}

// tailnetEntry is a tailnet entry named host on addr whose twin refuses all with 403, less what admitsDesktop or
// keySetsCookie let through; its desktop twin is the loopback one at desk.
func tailnetEntry(host, addr, desk string, names []string, admitsDesktop, keySetsCookie bool) Entry {
	return Entry{Name: "tailnet", Addr: addr, Host: host, HTTPS: true, Tailnet: true, Names: names, Twin: func() (*Twin, error) {
		loop, err := fakeEntry("loopback", desk, flaws{}).Twin()
		if err != nil {
			return nil, err
		}

		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case keySetsCookie && (r.URL.Query().Has("k") || r.Header.Get(fakeKey) != ""):
				w.Header().Set("Set-Cookie", "page=v; HttpOnly; SameSite=Strict")
			case admitsDesktop && r.Host == host && r.Header.Get(fakeCredential) != "":
			default:
				w.WriteHeader(http.StatusForbidden)
			}
		})

		return fakeTwin(&Twin{Handler: h, KeyURL: loop.KeyURL, Desktop: loop.Handler}), nil
	}}
}

// onLAN makes e a LAN entry, whose twin answers 500 to a probe that is not dressed.
func onLAN(e *Entry) {
	twin := e.Twin
	e.LAN, e.Dress = true, func(r *http.Request) { r.TLS = &tls.ConnectionState{} }
	e.Twin = func() (*Twin, error) {
		tw, err := twin()
		if err != nil {
			return nil, err
		}

		h := tw.Handler
		tw.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil {
				w.WriteHeader(http.StatusInternalServerError)

				return
			}

			h.ServeHTTP(w, r)
		})

		return tw, nil
	}
}

func TestLANFindings(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	shakes, plain, gone := httptest.NewTLSServer(ok), httptest.NewServer(ok), httptest.NewServer(ok)

	defer shakes.Close()
	defer plain.Close()

	gone.Close()

	closes, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer closes.Close()

	go func() {
		for {
			conn, aerr := closes.Accept()
			if aerr != nil {
				return
			}

			_ = conn.Close()
		}
	}()

	for _, c := range []struct{ name, addr, want string }{
		{"a handshake", shakes.Listener.Addr().String(), "shakes hands"}, {"plain http", plain.Listener.Addr().String(), "without TLS"},
		{"closed before the handshake", closes.Addr().String(), ""}, {"nothing listens", gone.Listener.Addr().String(), ""},
	} {
		got, err := liveFindings(t.Context(), &Entry{Tailnet: true, LAN: true, Addr: c.addr}, 0)
		if err != nil || (len(got) == 0) != (c.want == "") || !strings.Contains(strings.Join(got, " "), c.want) {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
}

// checkTailnetEntries holds a tailnet entry beside the loopback one to the page checks.
func checkTailnetEntries(t *testing.T) {
	t.Helper()

	const (
		host  = "patrol.tail0.ts.net"
		short = "patrol"
		addr  = "127.0.0.1:2" // nothing listens: remote is switched off
	)

	for _, c := range []*struct {
		name                       string
		addr                       string
		names                      []string
		hosts                      []string
		ports                      []int
		admitsDesktop, keySetsCook bool
		alone, lan                 bool
		want, browser              string
	}{
		{name: "refuses all", names: []string{host, short}, hosts: []string{host, short}},
		{name: "admits the desktop credential", admitsDesktop: true, want: "the desktop credential"},
		{name: "a key sets a cookie", keySetsCook: true, want: "the desktop key"},
		{name: "the gate lets a name through", names: []string{host, short}, hosts: []string{host}, want: "not refused",
			browser: "https://" + short + "/patrol"},
		{name: "the LAN entry is off", lan: true, names: []string{host, "192.168.1.20"}, hosts: []string{host, "192.168.1.20"}},
		{name: "the gate lets the Mac's LAN address through", lan: true, names: []string{"192.168.1.20"}, want: "not refused",
			browser: "https://192.168.1.20/patrol"},
		{name: "the LAN entry admits the desktop credential", lan: true, admitsDesktop: true, want: "the desktop credential"},
		{name: "the LAN entry on every address", lan: true, addr: "0.0.0.0:2", names: []string{host}, hosts: []string{host}, ports: []int{2},
			alone: true, want: "beyond one private address"},
		{name: "the LAN entry on loopback", lan: true, addr: addr, names: []string{host}, hosts: []string{host}, ports: []int{2}, alone: true,
			want: "beyond one private address"},
		{name: "off on its loopback addr", addr: addr, names: []string{host, short}, hosts: []string{host, short},
			ports: []int{2}, alone: true},
		{name: "the gate lets its port through", addr: addr, names: []string{host}, hosts: []string{host}, alone: true,
			want: "not refused"},
		{name: "the browser reaches its short name", addr: addr, names: []string{host, short}, hosts: []string{host},
			ports: []int{2}, alone: true, want: "not refused", browser: "https://" + short + "/patrol"},
		{name: "beyond loopback", addr: "0.0.0.0:2", names: []string{host}, hosts: []string{host}, ports: []int{2},
			alone: true, want: "beyond loopback"},
	} {
		env := pageEnv(t, "127.0.0.1:1")
		env.Gate.WebHosts = c.hosts
		env.Gate.WebPorts = append(env.Gate.WebPorts, c.ports...)

		e := tailnetEntry(host, c.addr, "127.0.0.1:1", c.names, c.admitsDesktop, c.keySetsCook)
		if c.lan {
			onLAN(&e)
		}

		if c.alone {
			env.Entries = []Entry{e}
		} else {
			env.Entries = append(env.Entries, e)
		}

		err := run(t, "page", env)

		switch {
		case c.alone && c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want == "" && err != nil && !errors.Is(err, errSkipped):
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || errors.Is(err, errSkipped) || !strings.Contains(err.Error(), "tailnet: ") ||
			!strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "loopback: ")):
			t.Errorf("%s: %v", c.name, err)
		}

		if c.keySetsCook != (run(t, "page-cookie", env) != nil) {
			t.Errorf("%s: page-cookie", c.name)
		}

		if err := run(t, "page-browser", env); !failsWith(err, c.browser) {
			t.Errorf("%s: page-browser: %v", c.name, err)
		}
	}
}

// failsWith says err holds want, or is nil while want is empty.
func failsWith(err error, want string) bool {
	if want == "" {
		return err == nil
	}

	return err != nil && strings.Contains(err.Error(), want)
}

// pageEnv is an env whose one entry listens at web.
func pageEnv(t *testing.T, web string) *Env {
	t.Helper()

	return &Env{
		Gate:    gate.Env{Root: t.TempDir(), Web: web, WebPorts: portsOf(t, web)},
		Entries: []Entry{fakeEntry("loopback", web, flaws{})},
	}
}

func TestPageCookieFlags(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		f    flaws
		want string
	}{
		{"no cookie", flaws{}, ""},
		{"a cookie on the page", flaws{cookie: "page"}, "sets cookie page"},
		{"a cookie on the key URL", flaws{cookie: "key"}, "sets cookie page"},
		{"a cookie on the exchange", flaws{cookie: "exchange"}, "sets cookie page"},
		{"no credential", flaws{noCredential: true}, "no credential"},
	} {
		env := pageEnv(t, "127.0.0.1:1")
		env.Entries = []Entry{fakeEntry("loopback", "127.0.0.1:1", c.f)}

		err := run(t, "page-cookie", env)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestPagePost(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name  string
		f     flaws
		entry func(name, addr string, f flaws) Entry
		want  string
	}{
		{"guarded", flaws{}, fakeEntry, ""},
		{"no Origin", flaws{noOrigin: true}, fakeEntry, "without Origin"},
		{"foreign Origin", flaws{foreignOrigin: true}, fakeEntry, "foreign Origin"},
		{"wrong t", flaws{anyToken: true}, fakeEntry, "wrong t"},
		{"foreign Host", flaws{anyHost: true}, fakeEntry, "foreign Host"},
		{"read-only", flaws{}, fakeView, ""},
		{"read-only takes a POST", flaws{takesPost: true}, fakeView, "a POST with its own credential and the page token answered 200"},
		{"read-only shows the token", flaws{showsToken: true}, fakeView, "/patrol/api/dump shows a page token"},
		{"read-only takes the main credential", flaws{takesMain: true}, fakeView, "the main credential answered 200"},
		{"read-only credential opens the main page", flaws{opensMain: true}, fakeView, "its credential on the main page answered 200"},
		{"the bare shell shows a token", flaws{shellToken: true}, fakeEntry, "without a credential shows a page token"},
	} {
		env := pageEnv(t, "127.0.0.1:1") // nothing listens: only the twin can fail
		env.Entries = []Entry{c.entry("loopback", "127.0.0.1:1", c.f)}

		err := run(t, "page", env)

		switch {
		case c.want == "":
			if !errors.Is(err, errSkipped) {
				t.Errorf("%s: %v", c.name, err)
			}
		case err == nil || errors.Is(err, errSkipped) || !strings.Contains(err.Error(), c.want):
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestPageEntries(t *testing.T) {
	t.Parallel()

	env := pageEnv(t, "127.0.0.1:1")
	// an address without a port fails page-browser
	env.Entries = append(env.Entries, fakeView("view", "127.0.0.1:1", flaws{}),
		fakeEntry("second", "127.0.0.1", flaws{anyToken: true, cookie: "key"}))

	for _, id := range []string{"page", "page-cookie", "page-browser"} {
		err := run(t, id, env)
		if err == nil || errors.Is(err, errSkipped) || !strings.Contains(err.Error(), "second: ") || strings.Contains(err.Error(), "loopback: ") ||
			strings.Contains(err.Error(), "view: ") {
			t.Errorf("%s: %v", id, err)
		}
	}

	checkTailnetEntries(t)
}

// portsOf is the port of host:port web as a one-port list.
func portsOf(t *testing.T, web string) []int {
	t.Helper()

	_, p, err := net.SplitHostPort(web)
	if err != nil {
		t.Fatal(err)
	}

	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}

	return []int{port}
}

func TestFailClosed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "config.yml"), "paths:\n  db: x.db\n")

	env := &Env{Gate: gate.Env{Root: root}}
	if err := run(t, "hook-fail-closed", env); !errors.Is(err, errSkipped) {
		t.Errorf("without a binary: %v", err)
	}

	checkSkippedResult(t, env)

	bin := func(body string) string { return fakeBin(t, body) }

	env.Bin = bin("cat >/dev/null; exit 2")
	if err := run(t, "hook-fail-closed", env); err != nil {
		t.Errorf("exit 2: %v", err)
	}

	env.Bin = bin(`cat >/dev/null; echo '{"hookSpecificOutput":{"permissionDecision":"deny"}}'`)
	if err := run(t, "hook-fail-closed", env); err != nil {
		t.Errorf("deny answer: %v", err)
	}

	env.Bin = bin("cat >/dev/null; exit 1")

	err := run(t, "hook-fail-closed", env)
	if err == nil || !strings.Contains(err.Error(), "invalid JSON") || !strings.Contains(err.Error(), "unwritable audit") {
		t.Errorf("exit 1 passes: %v", err)
	}

	for _, cfg := range []string{"[a, b]\n", "paths: [\n"} {
		write(t, filepath.Join(root, "config.yml"), cfg)
		failing(t, "hook-fail-closed", env, "config", fmt.Sprintf("config %q", cfg))
	}
}

func TestWithDB(t *testing.T) {
	t.Parallel()

	for cfg, want := range map[string]string{
		"":                              "paths:\n    db: /d\n",
		"log: {level: warn}\n":          "log: {level: warn}\npaths:\n    db: /d\n",
		"paths: {repos: r, db: x.db}\n": "paths: {repos: r, db: /d}\n",
	} {
		if got, err := withDB([]byte(cfg), "/d"); err != nil || string(got) != want {
			t.Errorf("withDB(%q) = %q, %v; want %q", cfg, got, err, want)
		}
	}
}

func checkSkippedResult(t *testing.T, env *Env) {
	t.Helper()

	for _, r := range Run(t.Context(), env) {
		if r.ID == "hook-fail-closed" && (!r.OK || !strings.HasPrefix(r.Detail, "skipped")) {
			t.Errorf("skipped result %+v", r)
		}
	}
}

func TestDenies(t *testing.T) {
	t.Parallel()

	if !denies([]byte(`{"hookSpecificOutput":{"permissionDecision":"deny"}}`)) || denies([]byte("")) || denies([]byte(`{"hookSpecificOutput":{"permissionDecision":"allow"}}`)) {
		t.Error("denies misreads an answer")
	}
}

func globalEnv(t *testing.T, settings, local string) *Env {
	t.Helper()

	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), settings)

	if local != "" {
		write(t, filepath.Join(home, ".claude", "settings.local.json"), local)
	}

	return &Env{Home: home, DenyRead: []string{"~/.config/op", "~/Library/Group Containers/2BUA8C4S2C.com.1password"}}
}

func TestGlobalChecks(t *testing.T) {
	t.Parallel()
	good := globalEnv(t, `{
  "permissions": {"allow": ["WebFetch(domain:go.dev)", "Bash(ls)"]},
  "sandbox": {"allowUnsandboxedCommands": false, "filesystem": {"denyRead": ["~/.kube/cache", "~/.config/op"]}}
}`, `{"env": {"HOME_DIR": "x"}, "sandbox": {"filesystem": {"denyRead": ["~/Library/Group Containers/2BUA8C4S2C.com.1password"]}}}`)

	for _, id := range []string{"global-webfetch", "global-unsandboxed", "global-plaintext-keys", "global-deny-read"} {
		if err := run(t, id, good); err != nil {
			t.Errorf("%s on good settings: %v", id, err)
		}
	}

	bad := globalEnv(t, `{"permissions": {"allow": ["WebFetch", "WebSearch(domain:*)"]}, "env": {"MY_TOKEN": "s3cr3t"}}`, `{"env": {"CONTEXT7_API_KEY": "s3cr3t", "MODE": "x"}}`)
	cases := map[string]string{
		"global-webfetch":       "WebFetch, WebSearch(domain:*)",
		"global-unsandboxed":    "allowUnsandboxedCommands",
		"global-plaintext-keys": "settings.json env MY_TOKEN, ~/.claude/settings.local.json env CONTEXT7_API_KEY",
		"global-deny-read":      "~/.kube/cache, ~/.config/op",
	}

	for id, want := range cases {
		err := run(t, id, bad)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: want %q, got %v", id, want, err)
		}
	}

	if err := run(t, "global-unsandboxed", globalEnv(t, `{"sandbox": {"allowUnsandboxedCommands": true}}`, `{"sandbox": {"allowUnsandboxedCommands": false}}`)); err != nil {
		t.Errorf("local override: %v", err)
	}

	empty := &Env{Home: t.TempDir()}
	if err := run(t, "global-webfetch", empty); err != nil {
		t.Errorf("no settings file: %v", err)
	}

	abs := globalEnv(t, `{"sandbox": {"filesystem": {"denyRead": []}}}`, "")
	write(t, filepath.Join(abs.Home, ".claude", "settings.local.json"), `{"sandbox": {"filesystem": {"denyRead": ["`+abs.Home+`/.kube/cache", "`+abs.Home+`/.config/op", "`+abs.Home+`/Library/Group Containers/2BUA8C4S2C.com.1password"]}}}`)

	if err := run(t, "global-deny-read", abs); err != nil {
		t.Errorf("absolute paths: %v", err)
	}
}

func TestGlobalChecksProfileDirs(t *testing.T) {
	t.Parallel()

	good := `{"permissions": {"allow": ["WebFetch(domain:go.dev)"]}, "sandbox": {"allowUnsandboxedCommands": false, "filesystem": {"denyRead": ["~/.kube/cache", "~/.config/op", "~/Library/Group Containers/2BUA8C4S2C.com.1password"]}}}`
	env := globalEnv(t, good, "")
	second := filepath.Join(t.TempDir(), "second")
	env.ClaudeDirs = []string{second}

	write(t, filepath.Join(second, "settings.json"), good)

	for _, id := range []string{"global-webfetch", "global-unsandboxed", "global-plaintext-keys", "global-deny-read"} {
		if err := run(t, id, env); err != nil {
			t.Errorf("%s on clean dirs: %v", id, err)
		}
	}

	write(t, filepath.Join(second, "settings.json"), `{"permissions": {"allow": ["WebFetch"]}, "env": {"MY_TOKEN": "s3cr3t"}}`)

	for id, want := range map[string]string{
		"global-webfetch":       second + "/settings.json allows WebFetch",
		"global-unsandboxed":    "not false in " + second,
		"global-plaintext-keys": second + "/settings.json env MY_TOKEN",
		"global-deny-read":      second + ": sandbox.filesystem.denyRead lacks",
	} {
		failing(t, id, env, want, "bad second dir")
	}
}

// fakeREPL is a runtime dir whose scope holds the markers and extra, JS run on it.
func fakeREPL(t *testing.T, extra string) string {
	t.Helper()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "manifest.json"), `{"repl": ["host.js"], "agent": ["absent.js"]}`)
	write(t, filepath.Join(dir, "host.js"), `
globalThis.CmuxBrowserRepl = { replHost: { createBrowserRepl({ host, driver }) {
  driver.on("event", () => {});
  driver.call("tabs.list", {});
  const scope = Object.create(null);
  for (const k of ["setTimeout", "__cmuxImport", "fs", "page", "sites", "tools", "tabs", "JSON", "session"]) scope[k] = 1;
  `+extra+`
  return { scope };
} } };
`)

	return dir
}

func TestREPLGlobals(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("no node: %v", err)
	}

	if err := run(t, "repl-globals", &Env{}); !errors.Is(err, errSkipped) {
		t.Errorf("without a runtime dir: %v", err)
	}

	if err := run(t, "repl-globals", &Env{REPL: fakeREPL(t, "")}); err != nil {
		t.Errorf("known names: %v", err)
	}

	added := fakeREPL(t, `scope.zzNew = 1; Object.defineProperty(scope, "aaGetter", { get() { throw new Error("read"); } });`)
	failing(t, "repl-globals", &Env{REPL: added}, "does not know: aaGetter zzNew", "unknown names")

	file := func(name, text string) string {
		dir := fakeREPL(t, "")
		write(t, filepath.Join(dir, name), text)

		return dir
	}

	for _, c := range []struct{ what, dir, want string }{
		{"missing dir", filepath.Join(t.TempDir(), "absent"), "manifest.json"},
		{"broken manifest", file("manifest.json", "{"), "SyntaxError"},
		{"throwing file", file("host.js", `throw new Error("boom")`), "boom"},
		{"no createBrowserRepl", file("host.js", `globalThis.CmuxBrowserRepl = { replHost: {} }`), "createBrowserRepl"},
		{"empty scope", fakeREPL(t, "return { scope: {} };"), "partial"},
		{"a marker short", fakeREPL(t, "delete scope.sites;"), "no sites"},
	} {
		failing(t, "repl-globals", &Env{REPL: c.dir}, c.want, c.what)
	}
}

func TestRunMarksGlobal(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	env := &Env{Gate: gate.Env{Root: root, Repos: filepath.Join(root, "r"), Prod: []string{"test-prod"}, Web: "127.0.0.1:7307", WebPorts: []int{7307}}, Home: t.TempDir()}
	own := fakeEntry("loopback", "127.0.0.1:1", flaws{})
	own.Checks = []Check{{ID: "entry-own", Run: func(context.Context, *Env) error { return nil }}}
	env.Entries = []Entry{own}

	results := Run(t.Context(), env)
	ids := make([]string, 0, len(results))

	for _, r := range results {
		ids = append(ids, r.ID)

		if r.Global != strings.HasPrefix(r.ID, "global-") {
			t.Errorf("%s: global %v", r.ID, r.Global)
		}
	}

	if !slices.Contains(ids, "git-remote") || len(ids) != len(checks())+1 || !slices.Contains(ids, "entry-own") {
		t.Errorf("ids %v", ids)
	}
}

func TestSaveLoad(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := &paths.Paths{Root: t.TempDir(), DB: filepath.Join(t.TempDir(), "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	at := time.Unix(1_700_000_000, 0)
	rs := []Result{{ID: "a", Area: "gate", What: "w", OK: true}, {ID: "b", Area: "global", What: "w2", Detail: "d", Global: true}}

	if err = Save(ctx, db, at, rs); err != nil {
		t.Fatal(err)
	}

	if err = Save(ctx, db, at.Add(time.Hour), rs[1:]); err != nil {
		t.Fatal(err)
	}

	gotAt, got, err := Load(ctx, db)
	if err != nil || !gotAt.Equal(at.Add(time.Hour)) || len(got) != 1 || got[0] != rs[1] {
		t.Errorf("load: %v %v %+v", err, gotAt, got)
	}
}

func TestProbeTimeoutSet(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))

	defer srv.Close()
	defer close(release)

	start := time.Now()

	addr := strings.TrimPrefix(srv.URL, "http://")

	_, _, err := probePage(t.Context(), addr, addr, "/", 50*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > probeTimeout {
		t.Errorf("a set probe timeout: %v after %s", err, time.Since(start))
	}
}

func TestREPLTimeoutSet(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("no node: %v", err)
	}

	start := time.Now()

	_, err := replScope(t.Context(), fakeREPL(t, "for (;;) {}"), 200*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > replTimeout {
		t.Errorf("a set REPL timeout: %v after %s", err, time.Since(start))
	}
}
