// Package app is the app feature: the program's own commands and the board keys of the page's frame.
package app

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/cmux"
	"patrol/sdk/lifecycle"
	"patrol/sdk/page"
)

// Name is the app feature.
const Name = "app"

const routePatrol = "patrol"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 90

	return sdk.Entry{
		Order: order,
		Class: sdk.ClassCore,
		What:  "The program: its loop, build, restart, config and the job runner",
		Icon:  sdk.IconCPU,
		Publishes: sdk.Kinds("feature.state", "feature.on", "feature.off", "feature.hide", "feature.show", "patrol.restarted",
			"config.changed"),
		Settings: []string{"job_output", "job_handover_wait", "job_run_keep", "build_timeout", "runtime_reply_wait", "start_gap",
			"start_limit", "shutdown_wait", "loops_wait", "schema_retry_base", "schema_retry_max", "dump_timeout", "dump_retry_timeout",
			"warm_timeout", "run_row_timeout", "late_row_timeout", "local_every", "inbox_every", "max_patch", "tick_stale_after", "checks_timeout",
			"profile_span", "profile_gap", "profile_command_span"},
		Route:  routePatrol,
		Pages:  []string{"settings"},
		Grants: grants(),
		Seats: []sdk.Seat{
			{Agent: "architect"}, {Agent: "coder"},
			{Agent: "designer"}, {Agent: "lead"},
			{Agent: "reviewer"},
		},
	}
}

func grants() []sdk.Grant {
	read, expert, session := sdk.GrantSet(sdk.SetRead), sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession)
	step := func(agent string) string { return sdk.GrantSeat(agent, Name) }
	area, rollout := sdk.GrantKind(sdk.LaunchArea), sdk.GrantSession(sdk.SessionRollout)
	architect, coder, designer, lead := step("architect"), step("coder"), step("designer"), step("lead")

	coderOnly := []string{"checks lint", "checks sample", "checks stress", "feature generate", "localtest", "prompt render",
		"testoverlap", "tests touched"}
	out := make([]sdk.Grant, 0, len(coderOnly))

	for _, verb := range coderOnly {
		out = append(out, sdk.Grant{Verb: verb, To: []string{coder}})
	}

	return append(out, []sdk.Grant{
		{Verb: "bundle entry", To: []string{read, expert}},
		{Verb: "checks code", To: []string{expert, lead}},
		{Verb: "checks main", To: []string{area, architect, lead}},
		{Verb: "checks profile", To: []string{architect, coder}},
		{Verb: "checks times", To: []string{area, architect, coder, lead}},
		{Verb: "checks vitest", To: []string{coder, lead, step("reviewer")}},
		{Verb: "checks wall", To: []string{area, architect, coder, lead}},
		{Verb: "config check", To: []string{area}},
		{Verb: "feature show", To: []string{expert, session}},
		{Verb: "flow", To: []string{read, expert, session, rollout}},
		{Verb: "preview diff", To: []string{designer}},
		{Verb: "preview selfdiff", To: []string{area}},
		{Verb: "preview selfshift", To: []string{area}},
		{Verb: "preview shift", To: []string{designer}},
		{Verb: "profile show", To: []string{area, lead}},
		{Verb: "reset", To: []string{lead}},
		{Verb: "runtime", To: []string{expert}},
		{Verb: "sdk needs", To: []string{architect, coder, lead}},
		{Verb: "source", To: []string{read}},
		{Verb: "version", To: []string{read, expert, session, rollout}},
		{Verb: "work commit", To: []string{session}},
		{Verb: "work", Group: true, To: []string{
			sdk.GrantSession(sdk.SessionPlanner), sdk.GrantSession(sdk.SessionChat), sdk.GrantSession(sdk.SessionResearchChat),
			sdk.GrantSession(sdk.SessionAgentChat), sdk.GrantSession(sdk.SessionWorktreeChat), sdk.GrantSession(sdk.SessionReposChat),
		}},
	}...)
}

// The event kinds that move a section.
const (
	kindsItem    = "item.*"
	kindsSession = "session.*"
)

// Host is what the module reads of the core: patrol's workspace, its log, and the loop's own refresh, checks, reload,
// stop and quit.
type Host interface {
	page.Anchor
	lifecycle.Checks
	lifecycle.Control
}

// App is the module over h.
type App struct{ h Host }

// New is the module over h.
func New(h Host) *App { return &App{h: h} }

// frame are the keys the page's frame reads on every route, moved by the in-memory board and by kinds.
func frame(kinds []string, keys ...string) []sdk.BoardSection {
	out := make([]sdk.BoardSection, 0, len(keys))

	for _, k := range keys {
		out = append(out, sdk.BoardSection{Key: k, Routes: []string{sdk.AllRoutes}, Kinds: slices.Clone(kinds), Keeper: true})
	}

	return out
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	name := sdk.Field("name", sdk.ArgName)

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{{ID: JobRuntimeRead, Rank: 420, Class: sdk.JobClassLoop, Label: "Runtime reads",
			Does: []string{"listens on the runtime socket", "sends a reading to each caller"}},
			{ID: JobConfigCheck, Rank: 310, Class: sdk.JobClassLocal,
				Every: time.Minute, Timeout: 30 * time.Second,
				Label: "Config check", Refresh: true,
				Does: []string{"watches config.yml for edits", "runs config check on a change"}}},
		Commands: []sdk.Command{
			sdk.PageCommand(sdk.CmdForce, name), sdk.PageCommand(CmdCheckRun, name), sdk.PageCommand(CmdCheckRunAll),
			sdk.PageCommand(sdk.CmdRefresh, sdk.Field("jobs", sdk.ArgJobs).Opt()),
			sdk.PageCommand(sdk.CmdStop, sdk.Field("task", sdk.ArgTask)),
			sdk.PageCommand(sdk.CmdFeature, sdk.Enum("state", "on", "off", "show", "hide"), name), sdk.PageCommand(sdk.CmdReload),
			sdk.PageCommand(CmdConfigSet, sdk.Field("key", sdk.ArgWord), sdk.Field("sha256", sdk.ArgDigest),
				sdk.Field("value", sdk.ArgWord).Opt()),
			sdk.PageCommand(sdk.CmdLog), {Name: sdk.CmdCopy}, {Name: sdk.CmdQuit},
		},
		Keeps: sdk.Owned{Entries: []string{"issues/build"},
			Tables: []string{"feature_off", "feature_known", "feature_hidden", "check_run", "feature_state", "check_state"}},
		Sections: slices.Concat(
			frame(nil, "state", "tone", "step", "last", "version", "at", "next", "pause", "focus", "focus_seq",
				"focus_exact", "context_save", "chatter", "stale", "reload", "built_at", "alerts", "commands", "jobs", "checks", "accounts"),
			frame([]string{kindsItem}, "ahead"), frame([]string{kindsSession}, "features"),
			[]sdk.BoardSection{
				{Key: "shell", Routes: []string{sdk.AllRoutes}, Keeper: true},
				{Key: "other_jobs", Routes: []string{sdk.AllRoutes}, Keeper: true},
				{Key: "config_pending", Routes: []string{routePatrol}, Keeper: true},
				{Key: "decks", Routes: []string{routePatrol, "issues", "tasks", "reviews"},
					Kinds: []string{kindsItem, "step.*", kindsSession, "say", "say.*"}},
			}),
	}
}

// Module is Declaration with the commands' runs set.
func (a *App) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = a.h.ServeRuntimeReads
	m.Jobs[1].Run = a.h.CheckConfigFile
	runs := map[string]func(context.Context, string) error{
		sdk.CmdRefresh: func(ctx context.Context, arg string) error { return a.h.Refresh(ctx, strings.Fields(arg)) },
		CmdCheckRun:    func(ctx context.Context, arg string) error { return a.h.RunCheck(ctx, strings.TrimSpace(arg)) },
		CmdCheckRunAll: func(ctx context.Context, _ string) error { return a.h.RunChecks(ctx) },
		CmdConfigSet:   a.h.EditConfig,
		sdk.CmdFeature: a.h.Switch,
		sdk.CmdReload:  func(ctx context.Context, _ string) error { return a.h.Reload(ctx) },
		sdk.CmdForce:   a.h.ForceTask,
		sdk.CmdStop:    a.h.Stop,
		sdk.CmdLog:     func(ctx context.Context, _ string) error { return a.openLog(ctx) },
		sdk.CmdCopy:    copyText,
	}

	for i := range m.Commands {
		if m.Commands[i].Name == sdk.CmdQuit {
			m.Commands[i].Run = func(ctx context.Context, _ string) (bool, error) { return true, a.h.Quit(ctx) }

			continue
		}

		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

	return m
}

// openLog selects the patrol workspace and shows patrol.log: the open tab, else a new one.
func (a *App) openLog(ctx context.Context) error {
	ws, log := a.h.Workspace(), a.h.LogPath()

	tabs, err := cmux.Surfaces(ctx, ws)
	if err != nil {
		return fmt.Errorf("list patrol tabs: %w", err)
	}

	if err := cmux.Select(ctx, ws); err != nil {
		return fmt.Errorf("select patrol: %w", err)
	}

	for _, s := range tabs {
		if s.Title == filepath.Base(log) {
			return cmux.FocusSurface(ctx, ws, s.ID)
		}
	}

	return cmux.OpenFile(ctx, ws, log)
}

func copyText(ctx context.Context, arg string) error {
	c := exec.CommandContext(ctx, "pbcopy")
	c.Stdin = strings.NewReader(arg)

	return runCmd(c)
}

func runCmd(c *exec.Cmd) error {
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", c.Args[0], err)
	}

	return nil
}
