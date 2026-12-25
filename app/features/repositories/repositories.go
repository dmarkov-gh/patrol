// Package repositories is the repositories feature: the facts of the checkouts and worktrees, their sync and the issues
// for new and gone repos.
package repositories

import (
	"context"
	"errors"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/page"
	"patrol/sdk/paths"
	"patrol/sdk/tasks"
	"patrol/sdk/tracker"
)

// Name is the repositories feature.
const Name = "repositories"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 290

	return sdk.Entry{
		Order:    order,
		What:     "The repos under the repos dir: sync and their entries",
		Icon:     sdk.IconFolderGit2,
		Settings: []string{"refresh_timeout", "sync_parallel", "git_timeout"},
		Pages:    []string{routeList},
		Grants:   grants(),
		Seats: []sdk.Seat{
			{Agent: "architect"},
			{Agent: "coder"}, {Agent: "reviewer"},
			{Agent: "lead"}, {Agent: "steward"},
		},
	}
}

func grants() []sdk.Grant {
	read, expert, session := sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession)
	step := func(agent string) string { return sdk.GrantSeat(agent, Name) }
	rollout, reviewChat := sdk.GrantSession(sdk.SessionRollout), sdk.GrantSession(sdk.SessionReviewChat)
	chats := []string{
		sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionResearchChat),
		sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionWorktreeChat), sdk.GrantSession(sdk.SessionReposChat),
	}

	return []sdk.Grant{
		{Verb: "repos get", To: []string{read, expert, session, rollout}},
		{Verb: "repos list", To: []string{read, expert, session, rollout}},
		{Verb: "repos show", To: []string{step("architect"), step("coder"), step("reviewer")}},
		{Verb: "repos tags", To: []string{step("coder")}},
		{Verb: "repos-sync", To: []string{session, step("architect"), step("lead"), rollout}},
		{Verb: "instruction add", To: []string{session}},
		{Verb: "instruction ask-off", To: []string{session, rollout}},
		{Verb: "instruction list", To: []string{expert, session, step("lead"), step("steward"), step("coder"), reviewChat}},
		{Verb: "instruction show", To: []string{expert, session, step("lead"), step("coder"), reviewChat, rollout}},
		{Verb: "instruction take", To: []string{sdk.GrantSet(sdk.SetTask)}},
		{Verb: "repos", Group: true, To: append([]string{
			sdk.GrantKind(sdk.LaunchStep), sdk.GrantKind(sdk.LaunchAsk), sdk.GrantKind(sdk.LaunchArea), reviewChat,
		}, chats...)},
		{Verb: "instruction", Group: true, To: chats},
	}
}

// CmdAnalyze is the page's re-analysis of a repo: `repo-analyze REPO`.
const CmdAnalyze = "repo-analyze"

// Board keys of the module's sections.
const (
	KeyFacts = "repo_facts"
	KeyRepos = "repos"
)

// routeList is the page route of the repo list.
const routeList = "list"

// selfRepo is this repo's name in the list, which lives outside the repos dir.
const selfRepo = "patrol"

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
}

// Config is the parts the module reads; a nil Tasks, Tracker or Reviews leaves out what they add.
type Config struct {
	Paths   *paths.Paths
	Tracker *tracker.Store
	Tasks   *tasks.Tasks
	Reviews *tasks.Reviews
}

// Repositories is the module over a host.
type Repositories struct {
	h Host
	c Config

	// readTimeout bounds one repo's read; zero means repoReadTimeout.
	readTimeout time.Duration
}

// New is the module over h.
func New(h Host, c Config) *Repositories { return &Repositories{h: h, c: c} }

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{job(&sdk.JobSpec{ID: sdk.JobRepoFacts, Rank: 330, Class: sdk.JobClassLocal,
			Every: time.Hour, Timeout: 5 * time.Minute,
			Label: "Repos", Refresh: true, Gated: true, Does: []string{"reads checkouts and worktrees", "maps worktrees to owners",
				"files new and gone repo issues"}}),
			job(&sdk.JobSpec{ID: JobRepoWatch, Rank: 460, Class: sdk.JobClassLoop, Label: "Repo watch",
				Does: []string{"watches worktrees and fetches", "re-reads only changed repos"}})},
		Commands: []sdk.Command{
			sdk.PageCommand(CmdAnalyze, sdk.Field("repo", sdk.ArgRepo)),
			sdk.PageCommand(CmdRepoSync, sdk.Field("path", sdk.ArgAbsPath)),
		},
		Sections: []sdk.BoardSection{
			{Key: KeyFacts, Routes: []string{routeList}, Keeper: true},
			{Key: KeyRepos, Routes: []string{"tasks", "reviews", routeList, "instructions"}, Keeper: true},
		},
	}
}

// Module is Declaration with the job and the commands' runs set.
func (r *Repositories) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = r.refresh
	m.Jobs[1].Run = r.watch

	for i := range m.Commands {
		switch m.Commands[i].Name {
		case CmdAnalyze:
			m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) {
				err := r.analyze(ctx, arg)

				r.h.RunNow(sdk.JobItemSteps)

				return false, err
			}
		case CmdRepoSync:
			m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) {
				target, found := r.targetOf(arg)
				err := r.syncPath(ctx, arg)

				if found {
					err = errors.Join(err, r.refreshRepos(ctx, target.Repo))
				}

				return false, err
			}
		}
	}

	return m
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}

	return slices.Clone(s)
}
