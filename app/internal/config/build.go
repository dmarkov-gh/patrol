package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"patrol/internal/confine"
	"patrol/internal/proc"
)

var ErrRefused = errors.New("the build refuses it")

// BuildCheck builds patrol from appDir and has that build load data as config.yml.
func BuildCheck(ctx context.Context, appDir string, data []byte) error {
	dir, err := os.MkdirTemp("", "patrol-check-*")
	if err != nil {
		return fmt.Errorf("config check: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	bin := filepath.Join(dir, "patrol")

	if berr := Build(ctx, appDir, bin); berr != nil {
		return berr
	}

	return checkWith(ctx, bin, filepath.Dir(appDir), data)
}

// Origin says whose code a build holds; the zero one runs nothing.
type Origin struct {
	own   bool
	box   *confine.Box
	reads []string
}

// Own is a build of main or the running one.
func Own() Origin { return Origin{own: true} }

// Worktree is a build of worktree code, run confined by box with reads as the files it opens in spite of it.
func Worktree(box *confine.Box, reads ...string) Origin { return Origin{box: box, reads: reads} }

var errNoOrigin = errors.New("not run: a build of unknown origin or without a deny list")

// RunBuild runs the patrol build at bin with args from root outside any session and with only HOME, PATH and TMPDIR of
// the host env, in on its stdin, and returns its stdout; an error carries its stderr, and a reload or stop ends it.
func RunBuild(ctx context.Context, bin, root string, from Origin, in []byte, args ...string) ([]byte, error) {
	var tmp string

	if !from.own {
		if from.box == nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(bin), errNoOrigin)
		}

		var err error
		if tmp, err = os.MkdirTemp("", "patrol-build-*"); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(bin), err)
		}

		defer func() { _ = os.RemoveAll(tmp) }()
	}

	env := []string{}

	for _, k := range []string{"HOME", "PATH", "TMPDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}

	var out, errOut bytes.Buffer

	err := proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		out.Reset()
		errOut.Reset()

		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir, cmd.Env = root, env
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &out, &errOut

		if !from.own {
			// A refused cmd keeps the error, and its start returns it.
			_ = from.box.Wrap(cmd, &confine.Run{Read: from.reads, Tmp: tmp})
		}

		return cmd
	})
	if err != nil {
		if !from.own && confine.Refused(errOut.String()) {
			err = fmt.Errorf("%w: %w", confine.ErrConfine, err)
		}

		return nil, fmt.Errorf("%s %s: %w: %s", filepath.Base(bin), strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}

	return out.Bytes(), nil
}

// Build builds patrol from appDir into bin with the host's build caches.
func Build(ctx context.Context, appDir, bin string) error {
	caches, err := proc.HostCacheVars(proc.BuildCaches)
	if err != nil {
		return fmt.Errorf("build %s: %w", appDir, err)
	}

	var out bytes.Buffer

	berr := proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		args := []string{"build", "-C", appDir, "-trimpath", "-o", bin, "./cmd/patrol"}
		build := exec.CommandContext(ctx, proc.Binary(ctx, "go"), args...)

		build.Env = append(append(os.Environ(), "GOWORK=off"), caches...)
		build.Stdout, build.Stderr = &out, &out

		return build
	})
	if berr != nil {
		return fmt.Errorf("build %s: %w: %s", appDir, berr, strings.TrimSpace(out.String()))
	}

	return nil
}

// CheckWith has the build at bin load data as config.yml; ErrRefused only when it ran and refused it: a missing binary,
// a signal and the end of ctx are other errors.
func CheckWith(ctx context.Context, bin string, data []byte) error {
	return checkWith(ctx, bin, filepath.Dir(filepath.Dir(bin)), data)
}

func checkWith(ctx context.Context, bin, root string, data []byte) error {
	dir, err := os.MkdirTemp("", "patrol-check-*")
	if err != nil {
		return fmt.Errorf("config check: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	cfg := filepath.Join(dir, "config.yml")
	if err = os.WriteFile(cfg, data, 0o600); err != nil {
		return fmt.Errorf("config check: %w", err)
	}

	check := exec.CommandContext(ctx, bin, "config", "check", "-f", cfg)
	check.Dir = root
	// A session's `config check` refuses cfg, which lies outside _work.
	check.Env = proc.Environ("PATROL_SESSION")

	out, err := check.CombinedOutput()
	if err == nil {
		return nil
	}

	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || !exit.Exited() || ctx.Err() != nil {
		return fmt.Errorf("config check did not finish: %w", errors.Join(ctx.Err(), err))
	}

	return fmt.Errorf("%w: %s", ErrRefused, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "patrol:")))
}
