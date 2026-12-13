package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/containers"
)

func TestShimScript(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "patrol")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n/usr/bin/env\nfor a; do printf 'arg=%s\\n' \"$a\"; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	hostile := []string{
		"PATH=/usr/bin:/bin", containers.ShimCopyEnv + "=/", containers.ShimCachesEnv + "=/",
		containers.ShimPathEnv + "=/evil", containers.ShimGoPathEnv + "=/", containers.ShimGoModEnv + "=/x",
		containers.ShimFreshEnv + "=theirs", "DOCKER_HOST=tcp://evil", "DOCKER_CONTEXT=evil", "DOCKER_CONFIG=/evil",
		"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/evil", "BUILDX_BUILDER=evil", "BUILDX_CONFIG=/evil",
		"BUILDKIT_HOST=tcp://evil",
	}
	run := []string{
		containers.ShimCopyEnv + "=/make/it's $(copy)", containers.ShimCachesEnv + "=/a b:/c",
		containers.ShimPathEnv + "=/usr/bin",
	}
	reset := []string{
		containers.ShimCopyEnv + "=/make/it's $(copy)", containers.ShimCachesEnv + "=/a b:/c",
		containers.ShimPathEnv + "=/usr/bin", containers.ShimGoPathEnv + "=", containers.ShimGoModEnv + "=",
		containers.ShimFreshEnv + "=",
	}

	for _, tc := range []struct {
		patrol map[string]string
		daemon []string
	}{
		{map[string]string{"HOME": "/home/me"}, []string{"DOCKER_CONFIG=/home/me/.docker"}},
		{
			map[string]string{"HOME": "/home/me", "DOCKER_HOST": "unix:///my sock", "DOCKER_CONFIG": "/cfg", "BUILDX_BUILDER": "b"},
			[]string{"BUILDX_BUILDER=b", "DOCKER_CONFIG=/cfg", "DOCKER_HOST=unix:///my sock"},
		},
	} {
		dir := filepath.Join(t.TempDir(), "shim")
		if err := writeShim(dir, target, run, func(k string) string { return tc.patrol[k] }); err != nil {
			t.Fatal(err)
		}

		cmd := exec.CommandContext(t.Context(), filepath.Join(dir, "docker"), "run", "a b", "$HOME", "")
		cmd.Env = hostile

		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}

		var vars, args, daemon []string

		for line := range strings.SplitSeq(strings.TrimSuffix(string(out), "\n"), "\n") {
			switch {
			case strings.HasPrefix(line, "arg="):
				args = append(args, line)
			case strings.HasPrefix(line, "PATROL_MAKE_"):
				vars = append(vars, line)
			case strings.HasPrefix(line, "DOCKER_"), strings.HasPrefix(line, "BUILD"):
				daemon = append(daemon, line)
			}
		}

		slices.Sort(vars)
		slices.Sort(daemon)

		if want := slices.Sorted(slices.Values(reset)); !slices.Equal(vars, want) {
			t.Errorf("vars %q, want %q", vars, want)
		}

		if !slices.Equal(daemon, tc.daemon) {
			t.Errorf("daemon %q, want %q", daemon, tc.daemon)
		}

		if want := []string{"arg=run", "arg=a b", "arg=$HOME", "arg="}; !slices.Equal(args, want) {
			t.Errorf("args %q, want %q", args, want)
		}
	}
}
