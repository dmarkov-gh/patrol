package repotest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const probeTest = `package probe

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) {
	os.Exit(repotest.InTwo(func() int { return repotest.Run(m) }))
}

func TestReads(t *testing.T) {
	if _, err := os.ReadFile("testdata/in.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadDir("testdata"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("missing"); err == nil {
		t.Fatal("missing exists")
	}
	if _, err := os.Getwd(); err != nil {
		t.Fatal(err)
	}
}

func TestChdir(t *testing.T) {
	t.Chdir("testdata")
	if _, err := os.ReadFile("in.txt"); err != nil {
		t.Fatal(err)
	}
}
`

func TestAppKeysCacheAcrossCopies(t *testing.T) {
	t.Parallel()

	needTools(t, "git", "perl")

	sources, err := filepath.Glob("*.go")
	must(t, err)

	const in = "app/internal/probe/testdata/in.txt"

	// A run of this test before finds nothing of this one in go test's cache.
	nonce := strconv.FormatInt(time.Now().UnixNano(), 10)
	repos := []string{t.TempDir(), t.TempDir()}

	for _, repo := range repos {
		copyRepoFile(t, repo, "scripts", "appkeys")
		writeFile(t, filepath.Join(repo, "app", "go.mod"), "module patrol\n\ngo 1.27\n")
		writeFile(t, filepath.Join(repo, "app", "internal", "probe", "probe_test.go"), probeTest)
		writeFile(t, filepath.Join(repo, in), nonce)

		for _, name := range sources {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}

			src, err := os.ReadFile(name)
			must(t, err)
			writeFile(t, filepath.Join(repo, "app", "internal", "repotest", name), string(src))
		}

		gitInit(t, repo)
		must(t, exec.CommandContext(t.Context(), "git", "-C", repo, "add", ".").Run())
	}

	wantCached := func(when, repo string, want bool) {
		t.Helper()

		cmd := exec.CommandContext(t.Context(), "perl", "../scripts/appkeys", "go", "test", "-vet=off", "-parallel=2", "./internal/probe")
		cmd.Dir = filepath.Join(repo, "app")
		cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOFLAGS=-trimpath")

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", when, err, out)
		}

		if got := strings.Contains(string(out), "(cached)"); got != want {
			t.Errorf("%s: cached %v, want %v\n%s", when, got, want, out)
		}
	}

	wantCached("the first copy", repos[0], false)
	wantCached("the second copy", repos[1], true)

	writeFile(t, filepath.Join(repos[1], in), nonce+"x")
	wantCached("a changed byte", repos[1], false)
	writeFile(t, filepath.Join(repos[0], in), nonce+"x")
	wantCached("the same byte in the other copy", repos[0], true)

	for _, repo := range repos {
		writeFile(t, filepath.Join(repo, filepath.Dir(in), "untracked"), "")
	}

	wantCached("a file outside git", repos[0], false)
	wantCached("a file outside git in the other copy", repos[1], false)
}
