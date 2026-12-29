package arearun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/areaplan"
	"patrol/internal/bus"
	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/issueflow"
	"patrol/internal/proc"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
)

// StartRun starts a run of kind on msgs; a deep run reads the HEAD its queued zone delta read.
func (r *Runner) StartRun(ctx context.Context, a *area.Area, kind string, msgs []area.Message) error {
	var head string

	if kind == area.KindDeep {
		var err error
		if head, err = r.st.Runs().DeepHead(ctx, a.Agent); err != nil {
			return err
		}
	}

	if head == "" {
		out, err := proc.Git(ctx, r.env.Paths().Root, "rev-parse", "HEAD")
		if err != nil {
			return err
		}

		head = out
	}

	ids := make([]int64, len(msgs))
	for i := range msgs {
		ids[i] = msgs[i].ID
	}

	run, err := r.st.Runs().Start(ctx, a.Agent, kind, strings.TrimSpace(head), ids)
	if errors.Is(err, area.ErrBusy) {
		return nil
	}

	if err != nil {
		return err
	}

	prompt, err := r.st.Brief().Prompt(ctx, a, &run, msgs)
	if err == nil {
		err = r.Launch(ctx, &run, prompt)
	}

	if err != nil {
		run.Result, run.Output.Report = area.EndLost, "could not start: "+err.Error()
		r.st.Messages().ReleaseMessages(context.WithoutCancel(ctx), &run)

		return errors.Join(err, r.st.Runs().End(context.WithoutCancel(ctx), &run))
	}

	r.env.Board().Sayf("  area %s: %s run #%d started", a.Agent, kind, run.ID)

	return nil
}

// AreaLog is the file the run's session writes.
func (r *Runner) AreaLog(run *area.Run) string {
	return issueflow.AreaLog(r.env.Paths().Run, run.Area, run.ID)
}

// SessionName is the session name of the run.
func SessionName(run *area.Run) string {
	return fmt.Sprintf("%s:%s:%d", areaSession, run.Area, run.ID)
}

// mcp are the MCP flags of an agent run; a browser agent's REPL starts in the run's own folder.
func (r *Runner) mcp(ctx context.Context, run *area.Run, servers []string, browser string) ([]string, error) {
	dir, workspace := "", ""
	root := r.env.Paths().Root

	if browser != "" {
		workspace, _ = cmux.BrowserWorkspace(ctx) // cmux reports the failure; the run goes without the workspace

		dir = areabrief.DesignDir(root, run)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("area run dir: %w", err)
		}
	}

	return session.LaunchMCP(root, &session.LaunchSpec{Role: run.Area, Kind: roles.Area, Name: SessionName(run),
		Servers: servers, Browser: browser, BrowserDir: dir, BrowserWorkspace: workspace})
}

// Launch starts the run's session with prompt.
func (r *Runner) Launch(ctx context.Context, run *area.Run, prompt string) error {
	name := SessionName(run)

	args, err := r.args(ctx, run, name)
	if err != nil {
		return err
	}

	s := &session.Session{Name: name, Kind: session.KindStep, Cwd: r.env.Paths().Root}
	if derr := r.env.Sessions().Detached(ctx, s, args, prompt, r.AreaLog(run), nil); derr != nil {
		return derr
	}

	return r.st.Runs().SetSession(ctx, run.ID, name)
}

// args is the claude argv of the run's session name, its prompt left out.
func (r *Runner) args(ctx context.Context, run *area.Run, name string) ([]string, error) {
	sess := r.env.Sessions()
	root := r.env.Paths().Root

	res, err := sess.Resolve(&session.LaunchSpec{Role: run.Area, Kind: roles.Area, Name: name})
	if err != nil {
		return nil, err
	}

	if err = os.MkdirAll(filepath.Dir(r.AreaLog(run)), 0o755); err != nil {
		return nil, fmt.Errorf("area log dir: %w", err)
	}

	if dir := sandboxset.Writes(name); dir != "" {
		if err = os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			return nil, fmt.Errorf("area dir: %w", err)
		}
	}

	m := sess.Models().AgentProfile(run.Area).Model

	tier, err := r.runModel(ctx, run, m)
	if err != nil {
		return nil, err
	}

	browser := ""
	if session.AgentBrowser(root, run.Area) {
		browser = name
	}

	mcp, err := r.mcp(ctx, run, m.MCP, browser)
	if err != nil {
		return nil, err
	}

	return claude.Launch(sess.Roles(), run.Area, claude.Headless, &claude.Params{Cause: roles.Area, Model: tier.Model, Effort: tier.Effort,
		Name: name, Schema: r.acts.Schema(run.Area), Settings: res.Settings, MCP: mcp, Browser: browser != "", Stream: true}), nil
}

// runModel is own with the hunt model for a run that took a bug hunt, the agent's landed tier for one that took only
// patrol's landed plan items, else own.
func (r *Runner) runModel(ctx context.Context, run *area.Run, own session.Model) (session.Model, error) {
	if run.Kind != area.KindMessage {
		return own, nil
	}

	msgs, err := r.st.Runs().Taken(ctx, run.ID)
	if err != nil {
		return session.Model{}, err
	}

	if hunt := r.cfg().HuntModel; hunt != "" && slices.ContainsFunc(msgs, func(m area.Message) bool {
		_, ok := bus.HuntID(m.Author, m.Body)

		return ok
	}) {
		own.Model = hunt

		return own, nil
	}

	if len(msgs) > 0 && !slices.ContainsFunc(msgs, func(m area.Message) bool {
		return m.Author != patrolName || !areaplan.Landed(m.Body)
	}) {
		return own.With(r.env.Sessions().Models().Agents[run.Area].Landed), nil
	}

	return own, nil
}
