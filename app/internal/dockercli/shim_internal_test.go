package dockercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/containers"
)

func shimAdded(copyDir string) string {
	return "--label " + MakeLabel + " --label patrol.make.run=" + filepath.Base(filepath.Dir(copyDir)) + " --env GIT_TERMINAL_PROMPT=0"
}

func TestShimCall(t *testing.T) {
	t.Parallel()

	dir, copyDir := t.TempDir(), filepath.Join(t.TempDir(), "w")
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o500); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{containers.ShimCopyEnv: copyDir, containers.ShimPathEnv: dir}
	getenv := func(k string) string { return env[k] }

	target, argv, code := shimCall([]string{"run", "--rm", "img", "make"}, getenv, true)
	if code != 0 || target != filepath.Join(dir, "docker") {
		t.Fatalf("run: target %q, code %d", target, code)
	}

	if want := "run " + shimAdded(copyDir) + " --rm img make"; strings.Join(argv, " ") != want {
		t.Errorf("run argv %q, want %q", argv, want)
	}

	if _, argv, code = shimCall([]string{"ps", "-a"}, getenv, true); code != 0 || strings.Join(argv, " ") != "ps -a" {
		t.Errorf("ps: argv %q, code %d", argv, code)
	}

	if _, _, code = shimCall([]string{"run", "--privileged", "img"}, getenv, true); code != exitRefused {
		t.Errorf("--privileged: code %d, want %d", code, exitRefused)
	}

	env[containers.ShimPathEnv] = t.TempDir()

	if _, _, code = shimCall([]string{"ps"}, getenv, true); code != exitNotFound {
		t.Errorf("no docker: code %d, want %d", code, exitNotFound)
	}

	env[containers.ShimCopyEnv] = ""

	if _, _, code = shimCall([]string{"ps"}, getenv, true); code != exitRefused {
		t.Errorf("outside make: code %d, want %d", code, exitRefused)
	}
}

func TestShimCallNarrowGoPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o500); err != nil {
		t.Fatal(err)
	}

	const gopath, gomod, gocache = "/home/me/go", "/home/me/go/pkg/mod", "/home/me/Library/Caches/go-build"

	copyDir := filepath.Join(t.TempDir(), "w")
	env := map[string]string{
		containers.ShimCopyEnv:   copyDir,
		containers.ShimPathEnv:   dir,
		containers.ShimCachesEnv: gomod + string(os.PathListSeparator) + gocache,
	}
	getenv := func(k string) string { return env[k] }

	args := strings.Fields(
		"run --rm -v " + copyDir + ":/app --mount type=bind,source=" + gopath + ",target=" + gopath + ",consistency=delegated" +
			" --mount type=bind,source=" + gocache + ",target=" + gopath + "/cache,consistency=delegated img make test")

	if _, _, code := shimCall(args, getenv, false); code != exitRefused {
		t.Errorf("GOPATH mount without the env: code %d, want %d", code, exitRefused)
	}

	env[containers.ShimGoPathEnv], env[containers.ShimGoModEnv] = gopath, gomod

	_, argv, code := shimCall(args, getenv, false)
	if code != 0 {
		t.Fatalf("GOPATH mount: code %d", code)
	}

	want := "run " + shimAdded(copyDir) + " --rm -v " + copyDir + ":/app" +
		" --mount type=bind,source=" + gomod + ",target=" + gomod + ",consistency=delegated" +
		" --mount type=bind,source=" + gocache + ",target=" + gopath + "/cache,consistency=delegated img make test"
	if got := strings.Join(argv, " "); got != want {
		t.Errorf("argv %q, want %q", got, want)
	}
}

func TestShimCallNoTTY(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\n"), 0o500); err != nil {
		t.Fatal(err)
	}

	copyDir := filepath.Join(t.TempDir(), "w")
	env := map[string]string{containers.ShimCopyEnv: copyDir, containers.ShimPathEnv: dir}
	getenv := func(k string) string { return env[k] }

	for _, tc := range []struct {
		args string
		tty  bool
		want string
	}{
		{"run -it img make", false, "run " + shimAdded(copyDir) + " -i img make"},
		{"run -it img make", true, "run " + shimAdded(copyDir) + " -it img make"},
		{"ps -a", false, "ps -a"},
		{"ps -a", true, "ps -a"},
	} {
		_, argv, code := shimCall(strings.Fields(tc.args), getenv, tc.tty)
		if code != 0 || strings.Join(argv, " ") != tc.want {
			t.Errorf("%q tty=%t: argv %q, code %d, want %q", tc.args, tc.tty, argv, code, tc.want)
		}
	}
}

func TestShimCallExec(t *testing.T) {
	t.Parallel()

	dir, copyDir := t.TempDir(), filepath.Join(t.TempDir(), "w")
	script := "#!/bin/sh\ncase \"$5\" in\nmine) echo " + containers.RunID(copyDir) + " ;;\nother) echo elsewhere ;;\n" +
		"bare) echo ;;\n*) exit 1 ;;\nesac\n"

	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o500); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{containers.ShimCopyEnv: copyDir, containers.ShimPathEnv: dir}
	getenv := func(k string) string { return env[k] }

	for name, want := range map[string]int{"mine": 0, "other": exitRefused, "bare": exitRefused, "unknown": exitRefused} {
		if _, _, code := shimCall([]string{"exec", "-u", "1", name, "sh"}, getenv, false); code != want {
			t.Errorf("exec %s: code %d, want %d", name, code, want)
		}
	}
}

func TestRealDocker(t *testing.T) {
	t.Parallel()

	shim, target := t.TempDir(), t.TempDir()
	for _, d := range []string{shim, target} {
		if err := os.WriteFile(filepath.Join(d, "docker"), []byte("#!/bin/sh\n"), 0o500); err != nil {
			t.Fatal(err)
		}
	}

	if got := realDocker(target + string(os.PathListSeparator) + t.TempDir()); got != filepath.Join(target, "docker") {
		t.Errorf("got %q", got)
	}

	if got := realDocker(t.TempDir()); got != "" {
		t.Errorf("got %q without a docker", got)
	}
}
