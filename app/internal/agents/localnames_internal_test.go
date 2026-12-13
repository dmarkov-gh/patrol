package agents

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

const (
	namesRobot = "scripts/jobs/security/local-names"
	fakeName   = "zzfakename"
	noNames    = "local/public-names holds no name\n"
)

// newNamesTree is a temp git tree holding the script, a clean tracked file and, with withLocal, an ignored local/.
func newNamesTree(t *testing.T, withLocal bool) tree {
	t.Helper()

	robot, err := os.ReadFile(repotest.Path("scripts", "jobs", "security", "local-names"))
	if err != nil {
		t.Fatal(err)
	}

	r := tree{t: t, root: t.TempDir()}
	r.write(namesRobot, string(robot), 0o755)
	r.write(".gitignore", "local/\n", 0o644)
	r.write("a.txt", "clean\n", 0o644)

	if withLocal {
		r.write("local/CLAUDE.md", "# Site\n", 0o644)
	}

	if out, err := r.run("git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	r.stage()

	return r
}

func (r tree) names(data string) {
	r.t.Helper()
	r.write("local/public-names", data, 0o644)
}

// commit commits the staged tree, empty or not, and returns its short sha.
func (r tree) commit(subject, body string) string {
	r.t.Helper()

	args := []string{
		"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null",
		"commit", "-q", "--allow-empty", "-m", subject,
	}
	if body != "" {
		args = append(args, "-m", body)
	}

	if out, err := r.run("git", args...); err != nil {
		r.t.Fatalf("git commit: %v\n%s", err, out)
	}

	out, err := r.run("git", "log", "-1", "--format=%h")
	if err != nil {
		r.t.Fatalf("git log: %v\n%s", err, out)
	}

	return strings.TrimSpace(out)
}

// setOrigin points refs/remotes/origin/main at the current commit.
func (r tree) setOrigin() {
	r.t.Helper()

	if out, err := r.run("git", "update-ref", "refs/remotes/origin/main", "HEAD"); err != nil {
		r.t.Fatalf("git update-ref: %v\n%s", err, out)
	}
}

// newPushedTree is a names tree whose first commit origin/main already holds.
func newPushedTree(t *testing.T) tree {
	t.Helper()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")
	r.commit("base", "")
	r.setOrigin()

	return r
}

func TestLocalNamesHit(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")
	r.write("b.txt", "x\nsee "+strings.ToUpper(fakeName)+" here\n", 0o644)
	r.stage()

	out, err := r.run("zsh", namesRobot)
	if err == nil || out != "b.txt: 1 matching lines\n" {
		t.Fatalf("a name in a tracked file: err %v, out %q", err, out)
	}

	if strings.Contains(strings.ToLower(out), fakeName) {
		t.Fatalf("output holds the name: %q", out)
	}
}

func TestLocalNamesCommentsAndBlanks(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names("# zzcomment\n\n   \n  " + fakeName + "  \n")
	r.write("b.txt", "zzcomment\n", 0o644)
	r.stage()

	if out, err := r.run("zsh", namesRobot); err != nil {
		t.Fatalf("a comment and blanks match: %v\n%s", err, out)
	}

	r.write("c.txt", fakeName+"\n", 0o644)
	r.stage()

	out, err := r.run("zsh", namesRobot)
	if err == nil || out != "c.txt: 1 matching lines\n" {
		t.Fatalf("the named line: err %v, out %q", err, out)
	}
}

func TestLocalNamesIgnoresSiteLine(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.write("local/CLAUDE.md", "# Site: zzsitename\n", 0o644)
	r.names(fakeName + "\n")
	r.write("b.txt", "zzsitename\n", 0o644)
	r.stage()

	if out, err := r.run("zsh", namesRobot); err != nil {
		t.Fatalf("the Site line is no name: %v\n%s", err, out)
	}
}

func TestLocalNamesTrackedPath(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")
	r.write("docs/"+strings.ToUpper(fakeName)+"-notes.txt", "x\n", 0o644)
	r.stage()

	out, err := r.run("zsh", namesRobot)
	if err == nil || out != "1 tracked paths hold a name\n" {
		t.Fatalf("a name in a tracked path: err %v, out %q", err, out)
	}
}

func TestLocalNamesClean(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")

	if out, err := r.run("zsh", namesRobot); err != nil {
		t.Fatalf("clean tree: %v\n%s", err, out)
	}
}

func TestLocalNamesNoLocal(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, false)

	if out, err := r.run("zsh", namesRobot); err != nil {
		t.Fatalf("no local/: %v\n%s", err, out)
	}
}

func TestLocalNamesCommitSubject(t *testing.T) {
	t.Parallel()

	r := newPushedTree(t)
	sha := r.commit("Fix "+strings.ToUpper(fakeName)+" case", "")

	r.wantMode(1, "commit "+sha+": subject holds a name\n", "", "commit", sha)
}

func TestLocalNamesCommitBody(t *testing.T) {
	t.Parallel()

	r := newPushedTree(t)
	sha := r.commit("Fix a case", "see "+fakeName+" here")

	r.wantMode(1, "commit "+sha+": body holds a name\n", "", "commit", sha)
}

func TestLocalNamesCommitDiffAddRemove(t *testing.T) {
	t.Parallel()

	r := newPushedTree(t)

	r.write("n.txt", "x "+strings.ToUpper(fakeName)+"\n", 0o644)
	r.stage()

	added := r.commit("Add a file", "")

	if out, err := r.run("git", "rm", "-q", "n.txt"); err != nil {
		t.Fatalf("git rm: %v\n%s", err, out)
	}

	removed := r.commit("Drop the file", "")

	r.wantMode(1, "commit "+added+": diff holds a name\n", "", "commit", added)
	r.wantMode(0, "", "", "commit", removed)
}

// wantMode runs the script in a commit or text mode and checks its exit code and output.
func (r tree) wantMode(code int, want, stdin string, args ...string) {
	r.t.Helper()

	cmd := exec.CommandContext(r.t.Context(), "zsh", append([]string{namesRobot}, args...)...)
	cmd.Dir = r.root
	cmd.Stdin = strings.NewReader(stdin)

	out, err := cmd.CombinedOutput()

	got := 0
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		got = exit.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}

	if got != code || string(out) != want {
		r.t.Fatalf("%v: exit %d, out %q, want %d %q", args, got, out, code, want)
	}
}

func (r tree) git(args ...string) {
	r.t.Helper()

	if out, err := r.run("git", args...); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestLocalNamesCommitMode(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")
	r.commit("base", "")

	body := "one\ntwo\nthree\nfour\nfive\nsix\n"
	add := func(path, data, subject, message string) string {
		r.write(path, data, 0o644)
		r.stage()

		return r.commit(subject, message)
	}
	hit := func(sha, what string) {
		t.Helper()
		r.wantMode(1, "commit "+sha+": "+what+"\n", "", "commit", sha)
	}
	clean := func(sha string) {
		t.Helper()
		r.wantMode(0, "", "", "commit", sha)
	}

	hit(r.commit("Fix "+strings.ToUpper(fakeName), ""), "subject holds a name")
	hit(r.commit("Fix a case", "see "+fakeName), "body holds a name")
	hit(add("n.txt", body+fakeName+"\n", "Add a line", ""), "diff holds a name")
	clean(add("n.txt", "zero\n"+body+fakeName+"\n", "Keep the line", ""))

	r.git("mv", "n.txt", "m.txt")
	clean(r.commit("Rename it", ""))

	clean(add("m.txt", body, "Remove the line", ""))
	hit(add("p.txt", "++ "+fakeName+"\n", "Add plus lines", ""), "diff holds a name")
	hit(add("bin.dat", "\x00\n"+fakeName+"\n", "Add a binary", ""), "diff holds a name")
	hit(add("docs/"+fakeName+".txt", "x\n", "Add a path", ""), "a path holds a name")

	r.git("mv", "m.txt", strings.ToUpper(fakeName)+".md")
	hit(r.commit("Rename to a name", ""), "a path holds a name")

	r.wantMode(2, "", "", "commit", "0000000000000000000000000000000000000000")
	r.wantMode(2, "", "", "commit")

	last := r.commit("Fix "+fakeName, "")
	r.names("# none\n")
	clean(last)

	bare := newNamesTree(t, false)
	bare.wantMode(0, "", "", "commit", bare.commit("Fix "+fakeName, ""))
}

func TestLocalNamesTextMode(t *testing.T) {
	t.Parallel()

	r := newNamesTree(t, true)
	r.names(fakeName + "\n")

	r.wantMode(1, "text holds a name\n", "Fix "+strings.ToUpper(fakeName)+" case", "text")
	r.wantMode(0, "", "Fix a case", "text")
}

func TestLocalNamesSkipsLocalCommits(t *testing.T) {
	t.Parallel()

	r := newPushedTree(t)
	r.commit("Fix "+fakeName+" case", "")

	if out, err := r.run("zsh", namesRobot); err != nil {
		t.Fatalf("a local commit holding a name: %v\n%s", err, out)
	}
}

func TestLocalNamesNoNames(t *testing.T) {
	t.Parallel()

	t.Run("no file", func(t *testing.T) {
		t.Parallel()

		out, err := newNamesTree(t, true).run("zsh", namesRobot)
		if err != nil || out != "local/public-names not found: the names check is not set up\n" {
			t.Fatalf("no public-names: err %v, out %q", err, out)
		}
	})

	t.Run("only comments", func(t *testing.T) {
		t.Parallel()

		r := newNamesTree(t, true)
		r.names("# a name per line\n\n")

		out, err := r.run("zsh", namesRobot)
		if err == nil || out != noNames {
			t.Fatalf("only comments: err %v, out %q", err, out)
		}
	})
}
