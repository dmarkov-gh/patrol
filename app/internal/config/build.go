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

// RunBuild runs the patrol build at bin with args from root outside any session and with only HOME, PATH and TMPDIR of
// the host env, in on its stdin, and returns its stdout; an error carries its stderr, and a reload or stop ends it.
func RunBuild(ctx context.Context, bin, root string, in []byte, args ...string) ([]byte, error) {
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

		return cmd
	})
	if err != nil {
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

// CheckWith has the build at bin load data as config.yml; ErrRefused when it refuses it.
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

	if out, cerr := check.CombinedOutput(); cerr != nil {
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "patrol:"))

		return fmt.Errorf("%w: %s", ErrRefused, msg)
	}

	return nil
}
