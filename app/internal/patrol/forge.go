package patrol

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/flow"
	forgepkg "patrol/internal/forge"
	"patrol/internal/mrwatch"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

// forge ships parts with the task commands and answers on their MRs through GitLab.
type forge struct {
	tasks  *tasks.Tasks
	gitlab forgepkg.Forge
	// pushed, when set, hears of each successful push.
	pushed func(ctx context.Context, task, repo, branch string, rebased bool)
	// title is an MR's cached title, "" when unknown.
	title func(mrURL string) string
	// pipeline is the MR's cached head pipeline; ok is false when unknown.
	pipeline func(mrURL string) (project int, pipeline int64, ok bool)
	// retried, when set, hears that the MR's failed jobs are about to rerun.
	retried func(ctx context.Context, mrURL string) error
}

func (f forge) RetryFailedJobs(ctx context.Context, mr string) error {
	var (
		project  int
		pipeline int64
		ok       bool
	)

	if f.pipeline != nil {
		project, pipeline, ok = f.pipeline(mr)
	}

	if !ok {
		return fmt.Errorf("no pipeline known of %s", mr)
	}

	jobs, err := f.gitlab.FailedJobs(ctx, project, pipeline)
	if err != nil || len(jobs) == 0 {
		return err
	}

	// Marked first, so a retry that fails halfway cannot lose it.
	if f.retried != nil {
		if merr := f.retried(ctx, mr); merr != nil {
			return merr
		}
	}

	for _, j := range jobs {
		if err = f.gitlab.RetryJob(ctx, project, j.ID); err != nil {
			return fmt.Errorf("retry %s: %w", j.Name, err)
		}
	}

	return nil
}

// mrPipeline is the project and head pipeline of the board's MR at url.
func (p *Patrol) mrPipeline(url string) (project int, pipeline int64, ok bool) {
	p.board.View(func(b *dashboard.Board) {
		if i := slices.IndexFunc(b.MRs, func(m mrwatch.MROut) bool { return m.URL == url }); i >= 0 {
			project, pipeline = b.MRs[i].ProjectID, b.MRs[i].PipelineID
		}
	})

	return project, pipeline, project != 0 && pipeline != 0
}

func (f forge) KeptTitle(ctx context.Context, repo, branch, mr string) (string, error) {
	var title string
	if f.title != nil {
		title = f.title(mr)
	}

	return f.tasks.KeptTitle(ctx, repo, branch, title)
}

func (f forge) Squash(ctx context.Context, key, repo, branch, subject string) (string, error) {
	return f.tasks.Squash(ctx, key, repo, branch, subject)
}

func (f forge) Push(ctx context.Context, key, repo, branch, expect string) error {
	var rebased bool

	// Push drops the request.
	if f.pushed != nil {
		var err error
		if rebased, err = f.tasks.RebaseRequested(ctx, repo, branch); err != nil {
			return err
		}
	}

	err := f.tasks.Push(ctx, key, repo, branch, expect)
	if err == nil && f.pushed != nil {
		f.pushed(ctx, key, repo, branch, rebased)
	}

	return err
}

// rebasePushed drops the refused rebase of the part's MR once its branch is pushed; rebased marks the push of a
// conflict rebase.
func (p *Patrol) rebasePushed(ctx context.Context, task, repo, branch string, rebased bool) {
	it, err := p.tracker.PartOf(ctx, task, repo, branch)
	if errors.Is(err, tracker.ErrNoItem) {
		return
	}

	if err != nil {
		p.board.Errorf(ctx, "rebase", "  %s %s: %v", task, branch, err)

		return
	}

	// RebaseFailed's mark: without it the next conflict goes to code again.
	if err = p.setMark(ctx, fmt.Sprintf("rebase-retried:%d", it.ID), ""); err != nil {
		p.board.Errorf(ctx, "rebase", "  %s %s: %v", task, branch, err)
	}

	if rebased && it.MR != "" {
		sha, serr := p.tasks.LastPush(ctx, task, repo, branch)
		if serr != nil {
			p.board.Errorf(ctx, "rebase", "  %s %s: %v", task, branch, serr)
		}

		p.watcher.Resolved(it.MR, sha)
	}

	if p.board.ForgetFailed(it.MR, dispatch.CmdRebase) {
		_ = p.sched.RunNow(dispatch.JobMRFlows)
	}
}

func (f forge) OnGitLab(ctx context.Context, repo string) bool {
	return f.tasks.OnGitLab(ctx, repo)
}

func (f forge) RunsCI(ctx context.Context, repo, branch string) bool {
	return f.tasks.RunsCI(ctx, repo, branch)
}

func (f forge) Ready(ctx context.Context, mr string, reviewers []string) error {
	ids, err := f.userIDs(ctx, reviewers)
	if err != nil {
		return err
	}

	return f.gitlab.Ready(ctx, mr, ids)
}

func (f forge) Describe(ctx context.Context, mr, text string) error {
	return f.gitlab.Describe(ctx, mr, text)
}

func (f forge) Retitle(ctx context.Context, key, repo, branch string) error {
	return f.tasks.RetitleMR(ctx, key, repo, branch)
}

func (f forge) Reply(ctx context.Context, mr, discussion, body string) error {
	return f.gitlab.Reply(ctx, mr, discussion, body)
}

func (f forge) Resolve(ctx context.Context, mr, discussion string) error {
	return f.gitlab.Resolve(ctx, mr, discussion)
}

func (f forge) CurrentUser(ctx context.Context) (string, error) {
	return f.gitlab.CurrentUser(ctx)
}

func (f forge) Discussions(ctx context.Context, mr string) ([]forgepkg.Discussion, error) {
	return f.gitlab.Discussions(ctx, mr)
}

// userIDs are the GitLab ids of names; a name GitLab knows none for is an error.
func (f forge) userIDs(ctx context.Context, names []string) ([]int, error) {
	var ids []int

	for _, name := range names {
		id, err := f.gitlab.UserID(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("user %s: %w", name, err)
		}

		if id == 0 {
			return nil, fmt.Errorf("GitLab knows no user %s", name)
		}

		ids = append(ids, id)
	}

	return ids, nil
}

// draftTexts are the runner's texts: the team language, the user's shell, the user guides and the text of the writing
// guide when it is a readable file.
func (p *Patrol) draftTexts() flow.Texts {
	if p.text == nil {
		return flow.Texts{}
	}

	t := flow.Texts{Team: p.text.Team, Shell: p.text.UserShell(), User: map[string]string{}}

	for _, name := range p.sessions.ProfileNames() {
		t.User[name] = p.text.UserGuideText(p.paths.Root, name)
	}

	if g := filepath.Join(p.paths.Root, p.text.Guide); p.text.Guide != "" {
		if st, err := os.Stat(g); err == nil && st.Mode().IsRegular() {
			if raw, rerr := os.ReadFile(g); rerr == nil {
				t.Guide = string(raw)
			}
		}
	}

	return t
}
