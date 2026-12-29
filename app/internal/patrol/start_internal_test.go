package patrol

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/store/storetest"
)

var errExecStub = errors.New("exec stub")

const (
	acceptingBuild = "#!/bin/sh\nexit 0\n"
	refusingBuild  = "#!/bin/sh\necho 'patrol: jira.url is required' >&2\nexit 1\n"
)

// starterPatrol is treePatrol set up to start: config.yml present, every need found, a build that accepts any config
// stubbed and the exec recorded in execed.
func starterPatrol(t *testing.T) (p *Patrol, execed *[]string) {
	t.Helper()

	p, _ = treePatrol(t)
	p.paths.Run = filepath.Join(p.paths.Root, ".run")
	p.paths.Local = filepath.Join(p.paths.Root, "local")
	execed = new([]string)

	putFile(t, filepath.Join(p.paths.Root, "config.yml"), "app: {}\n")

	p.lookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
	p.sysctl = sysctlReply("18\n25769803776\n", nil)
	p.buildFn = func(_ context.Context, tmp string) error {
		putFile(t, tmp, acceptingBuild)
		noErr(t, os.Chmod(tmp, 0o700))

		return nil
	}
	p.execFn = func(_ string, argv, _ []string) error {
		*execed = argv

		return errExecStub
	}

	return p, execed
}

func TestStartRefuses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, p *Patrol)
		want  error
		names string
	}{
		{name: "dirty root", want: errDirtyRoot, names: "stray.txt", setup: func(t *testing.T, p *Patrol) {
			t.Helper()
			putFile(t, filepath.Join(p.paths.Root, "stray.txt"), "x")
		}},
		{name: "npm missing", want: errNeed, names: "npm", setup: func(_ *testing.T, p *Patrol) {
			p.lookPath = func(name string) (string, error) {
				if name == "npm" {
					return "", errors.New("not found")
				}

				return "/usr/bin/" + name, nil
			}
		}},
		{name: "a running loop", want: ErrRunning, names: "pid", setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			unclaim, err := (&Patrol{manifest: testManifest(), paths: p.paths}).claim(t.Context())
			noErr(t, err)
			t.Cleanup(unclaim)

			p.buildFn = func(context.Context, string) error {
				t.Error("start built while a loop runs")

				return nil
			}
		}},
		{name: "failing build", want: errBuildFailed, names: "no compile", setup: func(_ *testing.T, p *Patrol) {
			p.buildFn = func(context.Context, string) error { return errors.New("no compile") }
		}},
		// The build accepts any config: a seeded one passes the check, so start refuses on the seeding itself.
		{name: "seeded config", want: errSeeded, names: "app.paths.repos", setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			root := p.paths.Root
			noErr(t, os.Remove(filepath.Join(root, "config.yml")))
			putFile(t, filepath.Join(root, "config.example.yml"), "jira:\n  site: \"\"\n")
			treeGit(t, root, "add", "config.example.yml")
			treeGit(t, root, "commit", "-q", "-m", "example")
		}},
		{name: "config the build refuses", want: errConfigCheck, names: "jira.url", setup: func(t *testing.T, p *Patrol) {
			t.Helper()

			build := p.buildFn
			p.buildFn = func(ctx context.Context, tmp string) error {
				noErr(t, build(ctx, tmp))
				putFile(t, tmp, refusingBuild)

				return nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, execed := starterPatrol(t)
			bin := filepath.Join(p.paths.Root, "bin", "patrol")

			putFile(t, bin, "old\n")
			tc.setup(t, p)

			err := p.start(t.Context(), io.Discard)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.names) {
				t.Fatalf("start: %v; want %v naming %q", err, tc.want, tc.names)
			}

			if got, _ := os.ReadFile(bin); string(got) != "old\n" || *execed != nil {
				t.Errorf("bin/patrol %q, exec %q; want the old build and no exec", got, *execed)
			}
		})
	}
}

func sysctlReply(out string, err error) func(context.Context, string, ...string) ([]byte, error) {
	return func(context.Context, string, ...string) ([]byte, error) { return []byte(out), err }
}

func TestStartAdvice(t *testing.T) {
	t.Parallel()

	const example = "jira:\n  site: \"\"\n"

	seeded := map[string]bool{}

	for _, tc := range []struct {
		name, reply string
		err         error
		want, not   string
	}{
		{name: "small", reply: "10\n17179869184\n", want: "10 cores and 16 GB", not: "the defaults fit"},
		{name: "fits", reply: "18\n25769803776\n", want: "18 cores and 24 GB of RAM: the defaults fit", not: "bigger one"},
		{name: "unreadable", err: errors.New("sysctl gone"), want: "sysctl gone", not: "GB"},
	} {
		p, _ := starterPatrol(t)
		p.sysctl = sysctlReply(tc.reply, tc.err)

		root := p.paths.Root
		noErr(t, os.Remove(filepath.Join(root, "config.yml")))
		putFile(t, filepath.Join(root, "config.example.yml"), example)
		treeGit(t, root, "add", "config.example.yml")
		treeGit(t, root, "commit", "-q", "-m", "example")

		err := p.start(t.Context(), io.Discard)
		if !errors.Is(err, errSeeded) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.not) {
			t.Errorf("%s: %v", tc.name, err)
		}

		seeded[readBin(t, filepath.Join(root, "config.yml"))] = true
	}

	if len(seeded) != 1 {
		t.Errorf("config.yml differs between Macs: %v", seeded)
	}
}

func TestStartPendingConfig(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, running, built, data string
		want                       error
		applied, card              bool
	}{
		{name: "applied", running: keyBuild("old", "running"), built: keyBuild("new", "new build"), data: "new: 1\n",
			want: errExecStub, applied: true},
		{name: "refused", running: keyBuild("old", "running"), built: keyBuild("other", "new build"), data: "new: 1\n",
			want: errConfigCheck},
		{name: "open card", running: oldBuild("new", "running"), built: oldBuild("other", "new build"), data: "old: 1\nnew: 1\n",
			want: errExecStub, card: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, execed := starterPatrol(t)
			p.paths.DB = filepath.Join(t.TempDir(), "patrol.db")
			cfg := filepath.Join(p.paths.Root, proposal.ConfigFile)
			bin := filepath.Join(p.paths.Root, "bin", "patrol")

			putFile(t, cfg, "old: 1\n")
			putFile(t, bin, tc.running)
			noErr(t, os.Chmod(bin, 0o700))

			db, err := storetest.Open(t, p.paths)
			noErr(t, err)

			props := proposal.New(db)
			pr, err := props.Add(t.Context(), &proposal.Draft{Author: "coder", Issue: 7, Target: proposal.Plain,
				Root: p.paths.Root, Path: proposal.ConfigFile, Why: "rename", Data: []byte(tc.data)})
			noErr(t, err)
			noErr(t, props.SetCheck(t.Context(), pr.ID, "tree", proposal.Sum([]byte("old: 1\n")), tc.card))
			noErr(t, props.Landed(t.Context(), 7, "abc"))
			noErr(t, db.Close())

			p.buildFn = func(_ context.Context, tmp string) error {
				putFile(t, tmp, tc.built)

				return os.Chmod(tmp, 0o700)
			}

			if err = p.start(t.Context(), io.Discard); !errors.Is(err, tc.want) {
				t.Fatalf("start: %v; want %v", err, tc.want)
			}

			if p.proposals != nil {
				t.Error("start kept its proposals store")
			}

			db, err = storetest.Open(t, p.paths)
			noErr(t, err)

			p.proposals = proposal.New(db)

			if tc.card {
				pr, err = p.proposals.Get(t.Context(), pr.ID)
				noErr(t, err)

				if got := readBin(t, cfg); got != "old: 1\n" || pr.State != proposal.Open || !pr.Card || pr.AgreedAt != 0 ||
					!strings.Contains(readBin(t, bin), "# new build") {
					t.Errorf("config.yml %q, card %+v; want the new build and both as they were", got, pr)
				}

				return
			}

			if !tc.applied {
				wantPending(t, p, cfg, bin)

				if *execed != nil {
					t.Errorf("exec %q; want none", *execed)
				}

				return
			}

			list, err := p.proposals.List(t.Context(), proposal.Filter{Issue: 7, States: []proposal.State{proposal.Applied}})
			noErr(t, err)

			if got := readBin(t, cfg); got != "new: 1\n" || len(list) != 1 || !strings.Contains(readBin(t, bin), "# new build") {
				t.Fatalf("config.yml %q, applied %d, bin/patrol %q; want the landed file written and the new build",
					got, len(list), readBin(t, bin))
			}
		})
	}
}

func TestStartFirstRun(t *testing.T) {
	t.Parallel()

	p, execed := starterPatrol(t)
	noErr(t, os.RemoveAll(p.paths.Work))

	if err := p.start(t.Context(), io.Discard); !errors.Is(err, errExecStub) {
		t.Fatalf("start: %v; want the exec", err)
	}

	for _, dir := range []string{p.paths.Work, p.paths.Local} {
		if !hasGit(dir) {
			t.Errorf("%s is not a git repo", dir)
		}
	}

	if fi, err := os.Stat(p.paths.Run); err != nil || !fi.IsDir() {
		t.Errorf(".run: %v", err)
	}

	bin := filepath.Join(p.paths.Root, "bin", "patrol")
	if got, _ := os.ReadFile(bin); string(got) != acceptingBuild {
		t.Errorf("bin/patrol %q; want the build", got)
	}

	if want := []string{bin, "run"}; !slices.Equal(want, *execed) {
		t.Errorf("exec %q; want %q", *execed, want)
	}
}

// The loop start execs gets none of the build variables scripts/start exported.
func TestLoopEnvDropsStartBuildVars(t *testing.T) {
	t.Parallel()

	root, err := proc.HostCacheRoot()
	noErr(t, err)

	hc := filepath.Join(root, "build")
	env := []string{"GOCACHE=" + hc + "/go-build", "GOMODCACHE=" + hc + "/go-mod", "npm_config_cache=" + hc + "/npm",
		"NPM_CONFIG_CACHE=" + hc + "/npm", "GOWORK=off", "GOFLAGS=-trimpath", "PATH=/usr/bin", "GOCACHE_OTHER=x"}

	if got, want := loopEnv(env), []string{"PATH=/usr/bin", "GOCACHE_OTHER=x"}; !slices.Equal(want, got) {
		t.Errorf("loop env %q; want %q", got, want)
	}
}

func TestStartTuning(t *testing.T) {
	t.Parallel()

	def := DefaultTuning()

	for _, tc := range []struct {
		name, config string
		build, warm  time.Duration
	}{
		{name: "set", config: "app:\n  build_timeout: 7m\n  warm_timeout: 21m\n", build: 7 * time.Minute, warm: 21 * time.Minute},
		{name: "missing", build: def.BuildTimeout, warm: def.WarmTimeout},
		{name: "unparseable", config: "app: [\n", build: def.BuildTimeout, warm: def.WarmTimeout},
	} {
		root := t.TempDir()
		if tc.config != "" {
			putFile(t, filepath.Join(root, "config.yml"), tc.config)
		}

		if got := startTuning(testManifest(), root); got.BuildTimeout != tc.build || got.WarmTimeout != tc.warm {
			t.Errorf("%s: build %s, warm %s; want %s, %s", tc.name, got.BuildTimeout, got.WarmTimeout, tc.build, tc.warm)
		}
	}
}

func TestStartColdBuildTimeout(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		tree, bin bool
		want      time.Duration
	}{
		{name: "no build tree", bin: true, want: time.Hour},
		{name: "no bin/patrol", tree: true, want: time.Hour},
		{name: "warm", tree: true, bin: true, want: time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p, _ := starterPatrol(t)
			p.cfg.BuildTimeout, p.cfg.WarmTimeout = time.Minute, time.Hour

			if tc.tree {
				putFile(t, filepath.Join(p.buildTreeDir(), ".git"), "gitdir: x\n")
			}

			if tc.bin {
				putFile(t, filepath.Join(p.paths.Root, "bin", "patrol"), acceptingBuild)
			}

			var left time.Duration

			build := p.buildFn
			p.buildFn = func(ctx context.Context, tmp string) error {
				deadline, _ := ctx.Deadline()
				left = time.Until(deadline)

				return build(ctx, tmp)
			}

			_ = p.start(t.Context(), io.Discard)

			if left > tc.want || left < tc.want-time.Minute/2 {
				t.Errorf("the build had %s; want about %s", left, tc.want)
			}
		})
	}
}

func TestSweepLeftovers(t *testing.T) {
	t.Parallel()

	exited := exec.CommandContext(t.Context(), "true")
	noErr(t, exited.Run())

	dir := t.TempDir()
	dead, live := strconv.Itoa(exited.Process.Pid), strconv.Itoa(os.Getpid())

	gone, kept := make([]string, 0, 3), make([]string, 0, 6)

	for _, kind := range []string{"next", "tmp", "stamp"} {
		gone = append(gone, "patrol."+kind+"."+dead)
		kept = append(kept, "patrol."+kind+"."+live)
	}

	kept = append(kept, "patrol", "patrol.prev", "patrol.tmp")

	for _, name := range slices.Concat(gone, kept) {
		putFile(t, filepath.Join(dir, name), "x")
	}

	sweepLeftovers(dir)

	for _, name := range gone {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s of a dead pid stayed: %v", name, err)
		}
	}

	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s went: %v", name, err)
		}
	}
}
