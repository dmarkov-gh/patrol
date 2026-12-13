package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"patrol/internal/containers"
	"patrol/internal/proc"
)

const dockerConfigEnv = "DOCKER_CONFIG"

// shimDir holds the run's `docker`, beside the copy: a container mounts the copy, never this.
func shimDir(copyDir string) string {
	return filepath.Join(filepath.Dir(copyDir), ".patrol-shim")
}

// shimEnv is the make run's environment: patrol as `docker` first on PATH, the copy and the caches it may mount.
func shimEnv(ctx context.Context, dir, copyDir string) []string {
	path := os.Getenv("PATH")
	gopath, gomod := goPathEnv(ctx)

	return []string{
		"GIT_CEILING_DIRECTORIES=" + dir,
		"GIT_TERMINAL_PROMPT=0",
		"PATH=" + shimDir(copyDir) + string(os.PathListSeparator) + path,
		containers.ShimPathEnv + "=" + path,
		containers.ShimCopyEnv + "=" + copyDir,
		containers.ShimCachesEnv + "=" + strings.Join(makeCaches(ctx), string(os.PathListSeparator)),
		containers.ShimGoPathEnv + "=" + gopath,
		containers.ShimGoModEnv + "=" + gomod,
	}
}

// writeShim puts in dir a `docker` script that resets the run's PATROL_MAKE_* from env, and docker's daemon and config
// to patrol's own from getenv, whatever the recipe set, then runs self named docker.
func writeShim(dir, self string, env []string, getenv func(string) string) error {
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return fmt.Errorf("shim dir: %w", err)
	}

	link := filepath.Join(bin, "docker")
	if err := os.Symlink(self, link); err != nil {
		return fmt.Errorf("shim: %w", err)
	}

	run := map[string]string{}

	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		run[k] = v
	}

	// Only `export`, `unset` and `exec`: special builtins, which an exported shell function cannot replace.
	var b strings.Builder

	b.WriteString("#!/bin/sh\n")

	export := func(name, value string) {
		fmt.Fprintf(&b, "export %s=%s\n", name, shellQuote(value))
	}

	for _, name := range []string{
		containers.ShimCopyEnv, containers.ShimCachesEnv, containers.ShimPathEnv, containers.ShimGoPathEnv,
		containers.ShimGoModEnv, containers.ShimFreshEnv,
	} {
		export(name, run[name])
	}

	daemon := []string{
		"DOCKER_HOST", "DOCKER_CONTEXT", dockerConfigEnv, "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "BUILDX_BUILDER",
		"BUILDX_CONFIG", "BUILDKIT_HOST",
	}

	fmt.Fprintf(&b, "unset %s\n", strings.Join(daemon, " "))

	for _, name := range daemon {
		value := getenv(name)
		if value == "" && name == dockerConfigEnv {
			value = filepath.Join(getenv("HOME"), ".docker")
		}

		if value != "" {
			export(name, value)
		}
	}

	fmt.Fprintf(&b, "exec %s \"$@\"\n", shellQuote(link))

	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(b.String()), 0o700); err != nil { //nolint:gosec // run by the recipe
		return fmt.Errorf("shim: %w", err)
	}

	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// goPathEnv is `go env GOPATH GOMODCACHE`; both are empty when go fails.
func goPathEnv(ctx context.Context) (gopath, gomod string) {
	cmd := exec.CommandContext(ctx, "go", "env", "GOPATH", "GOMODCACHE") //nolint:forbidigo // go env, not git
	cmd.Env = proc.WithoutHostCaches(os.Environ())

	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}

	gopath, gomod, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")

	return gopath, gomod
}
