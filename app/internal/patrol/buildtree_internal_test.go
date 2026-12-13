package patrol

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/preview"
	"patrol/internal/testkit"
)

const (
	treeIgnore = "bin/\nnode_modules/\n/_work/\n/.run/\n/config.yml\n/local/\n/go.work\n/app/cmd/patrol/zz_local.go\n" +
		"/ui/local-pages.json\n"
	// treeLocalgen writes the zz_local.go the stub patrol needs to compile, naming the ROOT it was given.
	treeLocalgen = "package main\n\nimport (\n\t\"os\"\n\t\"strconv\"\n)\n\nfunc main() {\n" +
		"\tsrc := \"package main\\n\\nconst root = \" + strconv.Quote(os.Args[1]) + \"\\n\"\n" +
		"\tif err := os.WriteFile(\"cmd/patrol/zz_local.go\", []byte(src), 0o600); err != nil {\n\t\tpanic(err)\n\t}\n}\n"
	treeMain = "package main\n\nfunc main() { println(root) }\n"
)

// treeGit runs git in dir with a committer set.
func treeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	argv := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)

	out, err := exec.CommandContext(t.Context(), "git", argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func putFile(t *testing.T, path, text string) {
	t.Helper()

	noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	noErr(t, os.WriteFile(path, []byte(text), 0o600))
}

// treePatrol is a patrol over a root repo with a stub app and its own _work repo inside, as in production; it returns
// the root's HEAD.
func treePatrol(t *testing.T) (p *Patrol, head string) {
	t.Helper()

	root := t.TempDir()
	work := filepath.Join(root, "_work")

	putFile(t, filepath.Join(root, ".gitignore"), treeIgnore)
	putFile(t, filepath.Join(root, "app", "go.mod"), "module fixture\n\ngo 1.27\n")
	putFile(t, filepath.Join(root, "app", "cmd", "localgen", "main.go"), treeLocalgen)
	putFile(t, filepath.Join(root, "app", "cmd", "patrol", "main.go"), treeMain)
	putFile(t, filepath.Join(root, "cmux", "patrol.js"), "const ROOT = 1;\n// committed\n")
	treeGit(t, root, "init", "-q", "-b", "main")
	treeGit(t, root, "add", "-A")
	treeGit(t, root, "commit", "-q", "-m", "base")

	putFile(t, filepath.Join(work, ".gitignore"), "*\n")
	treeGit(t, work, "init", "-q", "-b", "main")
	treeGit(t, work, "commit", "-q", "--allow-empty", "-m", "work")

	pp := &paths.Paths{Root: root, Work: work}
	p = &Patrol{manifest: testManifest(), cfg: &Config{Tuning: *DefaultTuning()}, paths: pp, previews: preview.New(pp, nil, nil), board: dashboard.NewKeeper("", testManifest(), jobSpecs())}
	// A real go build under parallel checks outlasts the default; the go test deadline bounds it.
	p.cfg.BuildTimeout = time.Hour

	return p, treeGit(t, root, "rev-parse", "HEAD")
}

// buildSetting is the value of key in the build info of the binary at bin.
func buildSetting(t *testing.T, bin, key string) string {
	t.Helper()

	out, err := exec.CommandContext(t.Context(), "go", "version", "-m", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m: %v\n%s", err, out)
	}

	for line := range strings.SplitSeq(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "build\t"+key+"="); ok {
			return v
		}
	}

	return ""
}

func TestBuildBinaryIgnoresDirtyRoot(t *testing.T) {
	t.Parallel()

	p, head := treePatrol(t)
	root := p.paths.Root

	// The stub exits 0 for any argument, so it passes replaceBinary's config check.
	putFile(t, filepath.Join(root, "app", "cmd", "patrol", "main.go"), "package main\n\nfunc main() { undefined() }\n")
	putFile(t, filepath.Join(root, "app", "cmd", "patrol", "extra.go"), "package main\n\nvar broken = \n")

	bin := filepath.Join(root, "bin", "patrol")
	putFile(t, bin, "old\n")

	// The start's build path, which reload shares, run without a loop.
	if err := p.installBuild(t.Context(), bin, io.Discard); err != nil {
		t.Fatalf("build with a dirty root: %v", err)
	}

	if prev, err := os.ReadFile(bin + ".prev"); err != nil || string(prev) != "old\n" {
		t.Errorf("bin.prev %q, %v; want the replaced build", prev, err)
	}

	if rev := buildSetting(t, bin, "vcs.revision"); rev != head {
		t.Errorf("vcs.revision %q, want HEAD %s", rev, head)
	}

	if dirty := buildSetting(t, bin, "vcs.modified"); dirty != "false" {
		t.Errorf("vcs.modified %q, want false", dirty)
	}

	tree := p.buildTreeDir()
	if said := p.board.LastSaid(); !strings.Contains(said, shortRev(head)) || !strings.Contains(said, tree) {
		t.Errorf("said %q, want the build of %s in %s", said, shortRev(head), tree)
	}

	if _, err := os.Stat(filepath.Join(tree, "app", "cmd", "patrol", "zz_local.go")); err != nil {
		t.Errorf("localgen did not write in the build tree: %v", err)
	}

	if _, err := os.Stat(filepath.Join(root, "app", "cmd", "patrol", "zz_local.go")); err == nil {
		t.Error("localgen wrote in the root checkout")
	}
}

func TestBuildTreeFollowsHead(t *testing.T) {
	t.Parallel()

	p, head := treePatrol(t)
	ctx, root := t.Context(), p.paths.Root

	feature := filepath.Join(root, "local", "features", "f")
	putFile(t, filepath.Join(root, "config.yml"), "features: {}\n")
	putFile(t, filepath.Join(feature, "f.go"), "package f\n")
	putFile(t, filepath.Join(feature, "ui", "index.tsx"), "export {}\n")
	putFile(t, filepath.Join(feature, ".git", "HEAD"), "ref\n")
	putFile(t, filepath.Join(feature, "node_modules", "m.js"), "x\n")
	putFile(t, filepath.Join(root, "ui", "untracked.ts"), "x\n")
	putFile(t, filepath.Join(root, "cmux", "untracked.js"), "x\n")

	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	noErr(t, os.Chtimes(filepath.Join(feature, "f.go"), old, old))

	dir, err := p.buildTree(ctx, head)
	noErr(t, err)

	copied := filepath.Join(dir, "local", "features", "f")
	checkMirrored(t, dir, copied, old)

	putFile(t, filepath.Join(root, "cmux", "patrol.js"), "const ROOT = 1;\n// second\n")
	treeGit(t, root, "commit", "-q", "-am", "second")
	second := treeGit(t, root, "rev-parse", "HEAD")

	putFile(t, filepath.Join(dir, "stray.txt"), "x\n")
	putFile(t, filepath.Join(dir, "ui", "node_modules", "kept.js"), "x\n")
	noErr(t, os.Remove(filepath.Join(feature, "f.go")))
	noErr(t, os.Remove(filepath.Join(root, "config.yml")))

	again, err := p.buildTree(ctx, second)
	noErr(t, err)

	if again != dir || treeGit(t, dir, "rev-parse", "HEAD") != second {
		t.Fatalf("tree %s at %s, want %s reused at %s", again, treeGit(t, dir, "rev-parse", "HEAD"), dir, second)
	}

	checkFollowed(t, dir, copied)
	checkRecovers(t, p, second)
}

func TestBuildTreeExternalFeature(t *testing.T) {
	t.Parallel()

	p, head := treePatrol(t)
	root := p.paths.Root
	inRoot, src := filepath.Join(root, "local", "features"), filepath.Join(t.TempDir(), "any")

	putFile(t, filepath.Join(root, "config.yml"), "far: {enable: true, path: "+src+"}\nidle: {enable: false, path: "+src+"}\n")
	putFile(t, filepath.Join(src, "far.go"), "package far\n")
	putFile(t, filepath.Join(inRoot, "far", "stale.go"), "package far\n")
	putFile(t, filepath.Join(inRoot, "near", "near.go"), "package near\n")

	features := filepath.Join(p.buildTreeDir(), "local", "features")

	for _, step := range []struct {
		what, gone string
		want       []string
	}{
		{"both sources", "", []string{"far/far.go", "near/near.go"}},
		{"the same again", "", []string{"far/far.go", "near/near.go"}},
		{"no local/features in the root", inRoot, []string{"far/far.go"}},
		{"no external dir", src, nil},
	} {
		if step.gone != "" {
			noErr(t, os.RemoveAll(step.gone))
		}

		_, err := p.buildTree(t.Context(), head)
		noErr(t, err)

		var got []string

		for _, glob := range []string{"*", "*/*"} {
			names, _ := filepath.Glob(filepath.Join(features, glob))
			for _, name := range names {
				if fi, serr := os.Stat(name); serr == nil && (!fi.IsDir() || step.want == nil) {
					rel, _ := filepath.Rel(features, name)
					got = append(got, rel)
				}
			}
		}

		if !slices.Equal(got, step.want) {
			t.Errorf("%s: the tree holds %v, want %v", step.what, got, step.want)
		}
	}
}

// checkMirrored: regular copies with the source's mtime, without .git, node_modules or the root's untracked files.
func checkMirrored(t *testing.T, dir, copied string, mtime time.Time) {
	t.Helper()

	for _, path := range []string{filepath.Join(copied, "f.go"), filepath.Join(copied, "ui", "index.tsx"), filepath.Join(dir, "config.yml")} {
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s not copied as a regular file: %v %v", path, fi, err)
		}
	}

	if fi, err := os.Stat(filepath.Join(copied, "f.go")); err != nil || !fi.ModTime().Equal(mtime) {
		t.Errorf("f.go mtime %v (%v), want the source's %v", fi, err, mtime)
	}

	for _, path := range []string{filepath.Join(copied, ".git"), filepath.Join(copied, "node_modules"),
		filepath.Join(dir, "ui", "untracked.ts"), filepath.Join(dir, "cmux", "untracked.js")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is in the build tree", path)
		}
	}
}

// checkFollowed: the moved tree dropped the untracked file and what the source lost, and kept the ignored modules.
func checkFollowed(t *testing.T, dir, copied string) {
	t.Helper()

	for _, gone := range []string{filepath.Join(dir, "stray.txt"), filepath.Join(copied, "f.go"), filepath.Join(dir, "config.yml")} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s survived the move", gone)
		}
	}

	if _, err := os.Stat(filepath.Join(dir, "ui", "node_modules", "kept.js")); err != nil {
		t.Errorf("ignored modules lost: %v", err)
	}

	if b, _ := os.ReadFile(filepath.Join(dir, "cmux", "patrol.js")); !strings.Contains(string(b), "second") {
		t.Errorf("sidebar %q, want the second commit's", b)
	}
}

// checkRecovers: a tree without .git and one with a stuck index.lock are made again.
func checkRecovers(t *testing.T, p *Patrol, head string) {
	t.Helper()

	dir := p.buildTreeDir()
	noErr(t, os.Remove(filepath.Join(dir, ".git")))

	if _, err := p.buildTree(t.Context(), head); err != nil || !hasGit(dir) {
		t.Fatalf("a tree without .git not recovered: %v", err)
	}

	gitDir := treeGit(t, dir, "rev-parse", "--absolute-git-dir")
	putFile(t, filepath.Join(gitDir, "index.lock"), "")

	if _, err := p.buildTree(t.Context(), head); err != nil || treeGit(t, dir, "rev-parse", "HEAD") != head {
		t.Fatalf("a stuck tree not recovered: %v", err)
	}
}

func TestWarmBuildTreeOnlyWhenMissing(t *testing.T) {
	t.Parallel()

	p, head := treePatrol(t)

	unlock, err := issueflow.LockMain(p.paths.Work)
	noErr(t, err)

	defer unlock()

	warm := func() {
		t.Helper()

		done := make(chan struct{})

		go func() {
			defer close(done)

			p.warmBuildTree(t.Context())
		}()

		if !testkit.Await(t, "warm returns while the main lock is held", done) {
			t.FailNow()
		}
	}

	warm()

	dir := p.buildTreeDir()
	if !hasGit(dir) || treeGit(t, dir, "rev-parse", "HEAD") != head {
		t.Fatalf("warm left no tree at %s; said %q", head, p.board.LastSaid())
	}

	if _, err = os.Stat(filepath.Join(dir, "app", "cmd", "patrol", "zz_local.go")); err != nil {
		t.Errorf("warm ran no localgen: %v", err)
	}

	if _, err = os.Stat(filepath.Join(p.paths.Root, "bin")); err == nil {
		t.Error("warm wrote under bin/")
	}

	stray := filepath.Join(dir, "stray.txt")
	putFile(t, stray, "x\n")

	warm()

	if _, err = os.Stat(stray); err != nil {
		t.Errorf("warm touched an existing tree: %v", err)
	}
}

func TestRefreshSidebarFromBuildTree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	p, head := treePatrol(t)
	root := p.paths.Root

	p.buildMu.Lock()
	_, err := p.buildTree(t.Context(), head)
	p.buildMu.Unlock()
	noErr(t, err)

	putFile(t, filepath.Join(root, "cmux", "patrol.js"), "const ROOT = 1;\n// uncommitted\n")

	dst := filepath.Join(home, ".config", "cmux", "sidebars", "patrol.js")
	noErr(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	noErr(t, os.Symlink(filepath.Join(root, "cmux", "patrol.js"), dst))

	p.reloadSidebar = func(context.Context) error { return nil }

	for _, c := range []struct{ rev, want string }{{head, "// committed"}, {"other", "// uncommitted"}} {
		p.buildRev = c.rev
		p.refreshSidebar(t.Context())

		if b, _ := os.ReadFile(dst); !strings.Contains(string(b), c.want) || !strings.Contains(string(b), root+"/cmux") {
			t.Errorf("build %s: sidebar %q, want %q with root's marker", c.rev, b, c.want)
		}
	}
}
