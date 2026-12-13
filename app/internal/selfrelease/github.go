package selfrelease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"patrol/internal/proc"
)

// The states of a release's GitHub check.
const (
	CheckPending = "pending"
	CheckRunning = "running"
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	repoHolder   = "{owner}/{repo}"
)

// KindPulls is the journal kind of the open pull requests; its payload is the list.
const KindPulls = "patrol.pulls"

// ErrNotGitHub is GH's error for an origin on another host.
var ErrNotGitHub = errors.New("not on GitHub")

// Pull is an open pull request; Head is its head commit and Check that commit's state. Push: the user may push to its
// repository.
type Pull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Author string `json:"author"`
	URL    string `json:"url"`
	Head   string `json:"head"`
	Check  string `json:"check"`
	Push   bool   `json:"push"`
}

// CanPush says whether gh's user may push to root's GitHub repository.
func CanPush(ctx context.Context, run Runner, root string) (bool, error) {
	out, err := run(ctx, root, "api", "repos/"+repoHolder)
	if err != nil {
		return false, err
	}

	var got struct {
		Permissions struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}

	if err = json.Unmarshal(out, &got); err != nil {
		return false, fmt.Errorf("push right on origin: %w", err)
	}

	return got.Permissions.Push, nil
}

// Pulls lists the open pull requests of root's GitHub repository, at most 100; a failed read returns no list.
func Pulls(ctx context.Context, run Runner, root string) ([]Pull, error) {
	out, err := run(ctx, root, "pr", "list", "-R", repoHolder, "--state", "open", "--limit", "100",
		"--json", "number,title,author,url,headRefOid")
	if err != nil {
		return nil, err
	}

	var got []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		URL    string `json:"url"`
		Head   string `json:"headRefOid"` //nolint:tagliatelle // gh's field name
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
	}

	if err = json.Unmarshal(out, &got); err != nil {
		return nil, fmt.Errorf("pull requests: %w", err)
	}

	pulls := make([]Pull, 0, len(got))
	if len(got) == 0 {
		return pulls, nil
	}

	push, err := CanPush(ctx, run, root)
	if err != nil {
		return nil, err
	}

	for i := range got {
		g := &got[i]

		state, _, err := Check(ctx, run, root, g.Head)
		if err != nil {
			return nil, err
		}

		pulls = append(pulls, Pull{Number: g.Number, Title: g.Title, Author: g.Author.Login, URL: g.URL, Head: g.Head,
			Check: state, Push: push})
	}

	return pulls, nil
}

// Runner runs gh in a checkout's dir.
type Runner func(ctx context.Context, dir string, args ...string) ([]byte, error)

// GH runs the gh CLI, the one place patrol starts it, with {owner}/{repo} in args taken from dir's GitHub origin.
func GH(ctx context.Context, dir string, args ...string) ([]byte, error) {
	url, err := proc.Git(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return nil, err
	}

	repo := githubRepo(url)
	if repo == "" {
		return nil, fmt.Errorf("origin %s is %w", url, ErrNotGitHub)
	}

	for i := range args {
		args[i] = strings.ReplaceAll(args[i], repoHolder, repo)
	}

	return proc.Output(ctx, "gh", args...)
}

// githubRepo is owner/repo of a github.com remote URL, "" for another host.
func githubRepo(url string) string {
	_, path, ok := strings.Cut(url, "github.com")
	if !ok || path == "" || (path[0] != ':' && path[0] != '/') {
		return ""
	}

	return strings.TrimSuffix(strings.Trim(path[1:], "/"), ".git")
}

// ClosePull comments the release tag on pull request number, once however often it is called, and closes it; a closed
// one is not closed again.
func ClosePull(ctx context.Context, run Runner, root string, number int, tag string) error {
	comments := fmt.Sprintf("repos/%s/issues/%d/comments", repoHolder, number)
	note := "Released in " + tag + "."

	out, err := run(ctx, root, "api", comments, "--paginate", "--jq", ".[].body")
	if err != nil {
		return err
	}

	if !slices.Contains(lines(strings.TrimSpace(string(out))), note) {
		if _, err = run(ctx, root, "api", comments, "-f", "body="+note); err != nil {
			return err
		}
	}

	pull := fmt.Sprintf("repos/%s/pulls/%d", repoHolder, number)

	out, err = run(ctx, root, "api", pull, "--jq", ".state")
	if err != nil || strings.TrimSpace(string(out)) == "closed" {
		return err
	}

	_, err = run(ctx, root, "api", pull, "-X", "PATCH", "-f", "state=closed")

	return err
}

// Publish creates the GitHub Release of the pushed tag with notes and returns its link; one that exists is success.
func Publish(ctx context.Context, run Runner, root, tag, notes string) (url string, err error) {
	// A file, not an argument: GH rewrites {owner}/{repo} in every argument.
	f, err := os.CreateTemp("", "release-notes-*.md")
	if err != nil {
		return "", fmt.Errorf("release notes: %w", err)
	}

	defer func() { _ = os.Remove(f.Name()) }()

	_, err = f.WriteString(notes)
	if err = errors.Join(err, f.Close()); err != nil {
		return "", fmt.Errorf("release notes: %w", err)
	}

	out, err := run(ctx, root, "release", "create", tag, "--repo", repoHolder, "--verify-tag", "--title", tag,
		"--notes-file", f.Name())
	if err != nil {
		view, verr := run(ctx, root, "release", "view", tag, "--repo", repoHolder, "--json", "url", "--jq", ".url")
		if verr != nil {
			return "", err
		}

		out = view
	}

	return strings.TrimSpace(string(out)), nil
}

// Check folds the GitHub check runs of sha into one state, with the first failed run's link, else the first run's.
func Check(ctx context.Context, run Runner, root, sha string) (state, url string, err error) {
	out, err := run(ctx, root, "api", "repos/"+repoHolder+"/commits/"+sha+"/check-runs")
	if err != nil {
		return "", "", err
	}

	var got struct {
		Runs []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			URL        string `json:"html_url"`
		} `json:"check_runs"`
	}

	if err = json.Unmarshal(out, &got); err != nil {
		return "", "", fmt.Errorf("check runs of %s: %w", sha, err)
	}

	if len(got.Runs) == 0 {
		return CheckPending, "", nil
	}

	state, url = CheckPassed, got.Runs[0].URL

	for _, r := range got.Runs {
		switch {
		case r.Status != "completed":
			if state == CheckPassed {
				state = CheckRunning
			}
		case !slices.Contains([]string{"success", "neutral", "skipped"}, r.Conclusion):
			return CheckFailed, r.URL, nil
		}
	}

	return state, url, nil
}
