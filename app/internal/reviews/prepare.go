package reviews

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"patrol/internal/checkout"
	"patrol/internal/forge"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const (
	descriptionMax = 4000
	modulesErrMax  = 500
	modulesTimeout = 5 * time.Minute
	// slowPrepare is how long a Prepare may take before it reports the time of each phase.
	slowPrepare = time.Second
)

// Target is a review's MR checked out at its head; Since is the reviewed head the head builds on, "" for none.
type Target struct {
	URL         string `json:"url"`
	Repo        string `json:"repo"`
	Worktree    string `json:"worktree"`
	Branch      string `json:"branch"`
	Target      string `json:"target"`
	Base        string `json:"base"`
	Head        string `json:"head"`
	Since       string `json:"since,omitempty"`
	Rebased     bool   `json:"rebased,omitempty"`    // the reviewed head is gone from the branch
	BaseMoved   bool   `json:"base_moved,omitempty"` // the target was merged into the branch since the last review
	Title       string `json:"title"`
	Author      string `json:"author"`
	Description string `json:"description"`
	ModulesErr  string `json:"modules_err,omitempty"` // why `go mod download` failed in the worktree
	Phases      string `json:"-"`                     // the time of each phase of a Prepare that took long; "" for a quick one
}

var (
	ErrArgs   = errors.New("not an MR link")
	ErrNoRepo = errors.New("no checkout")
	ErrNoBase = errors.New("GitLab gave no base")

	ErrModules = errors.New("go mod download")

	mrPath = regexp.MustCompile(`^/(.+)/-/merge_requests/(\d+)`)
)

// canonicalURL cuts an MR link down to scheme://host/project/-/merge_requests/iid, dropping a tail, query and fragment.
func canonicalURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}

	m := mrPath.FindStringSubmatch(u.Path)
	if m == nil {
		return raw
	}

	return u.Scheme + "://" + u.Host + "/" + m[1] + "/-/merge_requests/" + m[2]
}

// Dir is the review's detached worktree `REPO/.claude/worktrees/review-IID`; "" for a review with no MR link.
func (r *Reviews) Dir(i *tracker.Item) string {
	_, _, iid, err := mrParts(i.MR)
	if err != nil {
		return ""
	}

	return filepath.Join(r.paths.Repos, i.Repo, ".claude", "worktrees", "review-"+iid)
}

func mrParts(mr string) (host, project, iid string, err error) {
	u, err := url.Parse(canonicalURL(mr))
	if err != nil {
		return "", "", "", ErrArgs
	}

	m := mrPath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", "", "", fmt.Errorf("%w: %s", ErrArgs, mr)
	}

	return u.Host, m[1], m[2], nil
}

// Prepare checks the MR's head out in the review's worktree and finds its base on the target branch and what the last
// review, the item's sha, left.
func (r *Reviews) Prepare(ctx context.Context, i *tracker.Item) (*Target, error) {
	host, project, iid, err := mrParts(i.MR)
	if err != nil {
		return nil, err
	}

	repoDir := filepath.Join(r.paths.Repos, i.Repo)
	if _, serr := os.Stat(filepath.Join(repoDir, ".git")); serr != nil {
		return nil, fmt.Errorf("%w of %s under %s", ErrNoRepo, project, r.paths.Repos)
	}

	ph := startPhases()

	mr := &forge.MergeRequest{}
	if aerr := r.api(ctx, host, "projects/"+url.PathEscape(project)+"/merge_requests/"+iid, mr); aerr != nil {
		return nil, aerr
	}

	ph.mark("api")

	t := &Target{URL: i.MR, Repo: i.Repo, Worktree: r.Dir(i), Branch: mr.SourceBranch, Target: mr.TargetBranch,
		Title: mr.Title, Author: mr.Author.Username, Description: truncate(mr.Description, descriptionMax)}

	fetched, perr := r.place(ctx, repoDir, iid, t, ph)
	if perr != nil {
		return nil, perr
	}

	if derr := downloadModules(ctx, t.Worktree, r.modulesWait); errors.Is(derr, proc.ErrStopped) {
		return nil, derr
	} else if derr != nil {
		t.ModulesErr = truncate(strings.TrimSpace(derr.Error()), modulesErrMax)
	}

	ph.mark("modules")

	apiBase := ""
	if mr.DiffRefs != nil {
		apiBase = mr.DiffRefs.BaseSHA
	}

	t.Base, t.Since, t.Rebased, t.BaseMoved, err = ranges(ctx, repoDir, t.Target, t.Head, i.SHA, apiBase, fetched)
	if err != nil {
		return nil, err
	}

	ph.mark("ranges")
	t.Phases = ph.slow()

	return t, nil
}

// phases times the steps of a Prepare.
type phases struct {
	began, last time.Time
	marks       []string
}

func startPhases() *phases {
	now := time.Now()

	return &phases{began: now, last: now}
}

// mark records the time since the last mark as phase name.
func (p *phases) mark(name string) {
	now := time.Now()
	p.marks = append(p.marks, name+" "+now.Sub(p.last).Round(time.Millisecond).String())
	p.last = now
}

// slow is each phase's time, "" while the whole took less than slowPrepare.
func (p *phases) slow() string {
	if time.Since(p.began) < slowPrepare {
		return ""
	}

	return strings.Join(p.marks, ", ")
}

// downloadModules fills the module cache from dir's go.mod, which the sandboxed review step cannot reach; no go.mod, no call.
func downloadModules(ctx context.Context, dir string, wait time.Duration) error {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, cmp.Or(wait, modulesTimeout))
	defer cancel()

	var out bytes.Buffer

	err := proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, proc.Binary(ctx, "go"), "mod", "download")
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = &out, &out

		cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = time.Second

		return cmd
	})
	if errors.Is(err, proc.ErrStopped) {
		return fmt.Errorf("%w: %w", ErrModules, err)
	}

	if err != nil {
		if msg := strings.TrimSpace(out.String()); msg != "" {
			return fmt.Errorf("%w: %s", ErrModules, truncate(msg, modulesErrMax))
		}

		return fmt.Errorf("%w: %w", ErrModules, err)
	}

	return nil
}

// ranges is the MR's base (merge-base with the fetched target, else apiBase) and the reviewed sha as since.
func ranges(ctx context.Context, repoDir, target, head, reviewed, apiBase string,
	fetched bool) (base, since string, rebased, baseMoved bool, err error) {
	switch {
	case fetched:
		if base, err = git(ctx, repoDir, "merge-base", "origin/"+target, head); err != nil {
			return "", "", false, false, err
		}
	case apiBase != "":
		base = apiBase
	default:
		return "", "", false, false, fmt.Errorf("%w: fetch of %s failed", ErrNoBase, target)
	}

	if reviewed == "" || reviewed == head {
		return base, "", false, false, nil
	}

	if _, aerr := git(ctx, repoDir, "merge-base", "--is-ancestor", reviewed, head); aerr != nil {
		return base, "", true, false, nil //nolint:nilerr // not an ancestor: the branch was rebased
	}

	if _, aerr := git(ctx, repoDir, "merge-base", "--is-ancestor", base, reviewed); aerr != nil {
		return base, "", false, true, nil //nolint:nilerr // the target was merged in since: since..head holds its commits
	}

	return base, reviewed, false, false, nil
}

// place fetches the MR's head and checks it out; fetched is whether the target fetch worked.
func (r *Reviews) place(ctx context.Context, repoDir, iid string, t *Target, ph *phases) (fetched bool, err error) {
	fetched, err = r.fetch(ctx, repoDir, iid, t)

	ph.mark("fetch")

	if err != nil {
		return false, err
	}

	err = r.checkout(ctx, repoDir, t)

	ph.mark("checkout")

	return fetched, err
}

// fetch reads the MR's head into t and fetches its target branch, one repo at a time: both fetches write FETCH_HEAD.
func (r *Reviews) fetch(ctx context.Context, repoDir, iid string, t *Target) (fetched bool, err error) {
	defer r.lockFetch(repoDir)()

	if _, err = git(ctx, repoDir, "fetch", "-q", "origin", "refs/merge-requests/"+iid+"/head"); err != nil {
		return false, err
	}

	if t.Head, err = git(ctx, repoDir, "rev-parse", "FETCH_HEAD"); err != nil {
		return false, err
	}

	_, gerr := git(ctx, repoDir, "fetch", "-q", "origin", t.Target)

	return gerr == nil, nil
}

func (r *Reviews) checkout(ctx context.Context, repoDir string, t *Target) error {
	if _, err := git(ctx, repoDir, "check-ignore", "-q", ".claude/worktrees/x"); err != nil {
		common, err := git(ctx, repoDir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return err
		}

		if aerr := appendLine(filepath.Join(common, "info", "exclude"), "**/.claude/worktrees/"); aerr != nil {
			return aerr
		}
	}

	if _, serr := os.Stat(t.Worktree); serr == nil {
		_, err := git(ctx, t.Worktree, "checkout", "-q", "--detach", t.Head)

		return err
	}

	return checkout.Add(ctx, repoDir, t.Worktree, checkout.Detached, "", t.Head)
}

// Remove drops the review's worktree.
func (r *Reviews) Remove(ctx context.Context, i *tracker.Item) error {
	wt := r.Dir(i)
	if wt == "" {
		return nil
	}

	if _, err := os.Stat(wt); err != nil {
		return nil //nolint:nilerr // nothing to remove
	}

	return checkout.Discard(ctx, filepath.Join(r.paths.Repos, i.Repo), wt)
}

// api reads GitLab through the client on its host, else through glab, which knows other hosts.
func (r *Reviews) api(ctx context.Context, host, path string, out any) error {
	if host == r.gitlab.Host() {
		return r.gitlab.Get(ctx, path, out)
	}

	data, err := proc.Output(ctx, "glab", "api", "--hostname", host, path)
	if err != nil {
		return err
	}

	err = json.Unmarshal(data, out)
	if err != nil {
		return fmt.Errorf("glab api %s: %w", path, err)
	}

	return nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	return proc.Git(ctx, dir, args...)
}

func appendLine(file, line string) error {
	err := os.MkdirAll(filepath.Dir(file), 0o755)
	if err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", file, err)
	}

	_, err = f.WriteString(line + "\n")

	err = errors.Join(err, f.Close())
	if err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}

	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n]
}
