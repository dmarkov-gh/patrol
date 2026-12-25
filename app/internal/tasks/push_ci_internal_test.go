package tasks

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"patrol/internal/gitlab"
)

// RunsCI follows the project's ci_config_path, else a root .gitlab-ci.yml; an error from git or GitLab counts as yes.
func TestRunsCI(t *testing.T) {
	t.Parallel()

	tk, _ := mrTasks(t, fakeGitLab())
	ctx := t.Context()
	W := tk.Worktree("x", "A-1")

	if tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a head without .gitlab-ci.yml runs CI")
	}

	sh(t, W, "echo 'x: {script: [true]}' > .gitlab-ci.yml && git add .gitlab-ci.yml && git commit -q -m ci")

	if !tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a head with .gitlab-ci.yml runs no CI")
	}

	sh(t, W, "git rm -q .gitlab-ci.yml && mkdir sub && echo y > sub/.gitlab-ci.yml && git add sub && git commit -q -m nested")

	if tk.RunsCI(ctx, "x", "A-1") {
		t.Error("a nested .gitlab-ci.yml counts as the root config")
	}

	if !tk.RunsCI(ctx, "x", "no-such-branch") {
		t.Error("a missing worktree runs no CI")
	}

	sh(t, W, "echo y > .gitlab-ci.yml && echo y > sub/ci.yml && git add . && git commit -q -m both")
	sh(t, tk.Worktree("x", "A-1")+"/../../..", "git remote set-url origin git@gl.test:g/x.git")

	var (
		status int
		body   string
	)

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.EscapedPath() != "/api/v4/projects/g%2Fx" {
			t.Errorf("request %s", r.URL.EscapedPath())
		}

		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	tk.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	for _, c := range []struct {
		path   string
		status int
		want   bool
	}{
		{"ci.yml@group/templates", http.StatusOK, true},
		{"https://ci.test/x.yml", http.StatusOK, true},
		{"sub/ci.yml", http.StatusOK, true},
		{"sub/none.yml", http.StatusOK, false},
		{"", http.StatusOK, true},
		{"sub/none.yml", http.StatusNotFound, true},
	} {
		status, body = c.status, `{"ci_config_path":"`+c.path+`"}`

		if got := tk.RunsCI(ctx, "x", "A-1"); got != c.want {
			t.Errorf("ci_config_path %q, status %d: %v", c.path, c.status, got)
		}
	}

	sh(t, W, "git rm -q .gitlab-ci.yml && git commit -q -m drop")

	status, body = http.StatusOK, `{"ci_config_path":""}`

	if tk.RunsCI(ctx, "x", "A-1") {
		t.Error("an unset ci_config_path without a root config runs CI")
	}
}
