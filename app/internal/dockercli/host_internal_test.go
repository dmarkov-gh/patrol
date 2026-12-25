package dockercli

import (
	"slices"
	"strings"
	"testing"

	"patrol/internal/devkube"
)

// The docker argv mount only the worktree, carry the entry's env and name, and run no shell.
func TestHostArgv(t *testing.T) {
	t.Parallel()

	h := &devkube.Host{
		Repo: "core", Image: "ui-stub:dev", Builder: "node:20", Install: []string{"npm", "ci"},
		Watch: []string{"npm", "run", "watch"}, Env: []string{"NODE_ENV=development"}, Name: "ui-watch",
	}
	w, r := "/repos/grp/ui/wt", Runtime{}

	if got, want := r.BuildArgv(h, "/stub"), []string{"docker", "build", "-t", "ui-stub:dev", "/stub"}; !slices.Equal(got, want) {
		t.Errorf("build = %v, want %v", got, want)
	}

	if got, want := r.RemoveArgv(h), []string{"docker", "rm", "-f", "ui-watch"}; !slices.Equal(got, want) {
		t.Errorf("remove = %v, want %v", got, want)
	}

	if got, want := r.LogsArgv(h), []string{"docker", "logs", "--tail", "40", "ui-watch"}; !slices.Equal(got, want) {
		t.Errorf("logs = %v, want %v", got, want)
	}

	for want, argv := range map[string][]string{
		"docker ps --format {{.ID}} {{.Names}} --filter label=patrol.make.run=r1": r.MakeListArgv("r1"),
		"docker top c1":                        r.TopArgv("c1"),
		"docker kill c1":                       r.KillArgv("c1"),
		"docker volume ls -q --filter name=p-": r.VolumeListArgv("p-"),
		"docker volume rm a b":                 r.VolumeRemoveArgv([]string{"a", "b"}),
	} {
		if got := strings.Join(argv, " "); got != want {
			t.Errorf("argv = %q, want %q", got, want)
		}
	}

	install := r.InstallArgv(h, w)
	if got := strings.Join(install, " "); got != "docker run --rm -v /repos/grp/ui/wt:/app -w /app node:20 npm ci" {
		t.Errorf("install = %q", got)
	}

	watch := r.WatchArgv(h, w)
	if got := strings.Join(watch, " "); got != "docker run -d --name ui-watch -v /repos/grp/ui/wt:/app -w /app -e NODE_ENV=development node:20 npm run watch" {
		t.Errorf("watch = %q", got)
	}

	for _, argv := range [][]string{install, watch} {
		if n := strings.Count(strings.Join(argv, " "), " -v "); n != 1 {
			t.Errorf("%v mounts %d volumes, want only the worktree", argv, n)
		}
	}
}
