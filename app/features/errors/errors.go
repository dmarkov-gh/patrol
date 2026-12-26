// Package errors is the errors feature: the Problems list, the causes the Garage groups and what the user does to them.
package errors

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"patrol/sdk"
	"patrol/sdk/bus"
	"patrol/sdk/journal"
	"patrol/sdk/page"
)

// Name is the errors feature.
const Name = "errors"

const agentMechanic = "mechanic"

// TargetTriage addresses the mechanic's triage of failures.
const TargetTriage = "errors.triage"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 140

	return sdk.Entry{
		Caps:  []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead, sdk.CapGitRead},
		Order: order,
		Class: sdk.ClassCore,
		What: "Failures of patrol's Go code and the shell commands it runs, their causes, the page, the cmux sidebar and " +
			"failed cmux calls, watched by the mechanic, and its weekly bug hunt in patrol's code",
		Icon:      sdk.IconBug,
		Publishes: publishes(),
		Hears:     []sdk.Hear{{Kind: bus.EventRunDone, Match: []string{keyAgent}, By: subHuntDone}},
		Settings:  []string{"error_repeat", "seen_for", "hunt_lines", "hunt_model"},
		Expert:    agentMechanic,
		Deep:      24 * time.Hour,
		Pages:     []string{"garage"},
		Seats: []sdk.Seat{{Agent: agentMechanic,
			Outputs: []string{sdk.OutputBroken, sdk.OutputMessageFiles}}},
	}
}

func kinds() []string { return []string{"patrol.error", kindJobFailed, sdk.EventGarageSeen} }

const kindJobFailed = "job.failed"

// publishes are kinds() with the payload keys of `job.failed`, and the hunt's kind.
func publishes() []sdk.Publish {
	const keyRun = "run"

	out := append(sdk.Kinds(kinds()...), sdk.Publish{Kind: kindHunt, Keys: []string{sectionHunt, "result", keyRun}})

	for i := range out {
		if out[i].Kind == kindJobFailed {
			out[i].Keys = []string{"exit", "fault", "fingerprint", "job", "output", "owner", keyRun}
		}
	}

	return out
}

// userName is the actor of the user's "seen".
const userName = "user"

var (
	nameShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]*$`)
	kindShape = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	page.Boards
}

// Config is the checkout the bug hunt reads and the most lines one hunt takes.
type Config struct {
	Root  string
	Lines int
}

// Errors is the module over h.
type Errors struct {
	h   Host
	cfg Config

	mu   sync.Mutex
	tree *sourceTree // the sources of the last HEAD read
}

// New is the module over h.
func New(h Host, cfg Config) *Errors { return &Errors{h: h, cfg: cfg} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	every := []string{sdk.AllRoutes}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Commands: []sdk.Command{
			sdk.PageCommand(sdk.CmdDismiss, sdk.Field("name", sdk.ArgName)),
			sdk.PageCommand(sdk.CmdCauseSeen, sdk.Field("ids", sdk.ArgIDs)),
			{Name: sdk.CmdError},
		},
		Sections: []sdk.BoardSection{
			{Key: "causes", Routes: every, Kinds: kinds(), Keeper: true},
			{Key: "errors", Routes: every, Kinds: kinds(), Keeper: true},
			{Key: "mechanic_run", Routes: every, Kinds: kinds()},
			{Key: sectionHunt, Routes: []string{"patrol"}, Kinds: []string{kindHunt, "say.delivered", "say.queued"}, View: (*HuntView)(nil)},
		},
		Jobs: []sdk.Job{{ID: JobHunt, Rank: 365, Class: sdk.JobClassLocal, Every: time.Hour, Timeout: time.Minute,
			Label: "Bug hunt",
			Does:  []string{"picks the packages to read", "queues the weekly bug hunt", "marks what a hunt checked"}}},
		Subscriptions: []sdk.Subscription{{Name: subHuntDone, Kind: bus.EventRunDone, Match: map[string][]string{keyAgent: {agentMechanic}}}},
		Keeps:         sdk.Owned{Tables: []string{"hunt", "hunt_file"}},
		Targets: []sdk.Target{{ID: TargetTriage, Title: "Error triage", Repos: sdk.ReposNone, Lifecycle: sdk.LifecycleStanding,
			Does: "The mechanic reads it when it answers a message and in its deep pass: it changes which failures it files and how",
			Readers: []sdk.TargetReader{{Agent: agentMechanic, Run: sdk.RunMessage},
				{Agent: agentMechanic, Run: sdk.RunDeep}},
			Proposers: []string{agentMechanic}}},
	}
}

// Module is Declaration with the runs and the hunt section's build set.
func (e *Errors) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = e.hunt
	m.Subscriptions[0].Run = huntRunDone

	runs := map[string]func(context.Context, string) error{
		sdk.CmdDismiss:   e.dismiss,
		sdk.CmdCauseSeen: e.causeSeen,
		sdk.CmdError:     e.sidebarError,
	}

	for i := range m.Sections {
		if m.Sections[i].Key == sectionHunt {
			m.Sections[i].Build = e.buildHunt
		}
	}

	for i := range m.Commands {
		run := runs[m.Commands[i].Name]
		m.Commands[i].Run = func(ctx context.Context, arg string) (bool, error) { return false, run(ctx, arg) }
	}

	return m
}

func badArg(arg string) error {
	return fmt.Errorf("bad argument %q", arg)
}

// dismiss runs `dismiss KEY`: drops the problem under KEY.
func (e *Errors) dismiss(_ context.Context, arg string) error {
	if !nameShape.MatchString(arg) {
		return badArg(arg)
	}

	e.h.Dismiss(arg)

	return nil
}

// causeSeen runs `cause-seen SEQ…`: journals the user's "seen" on each `patrol.error` event SEQ and redraws the board once.
func (e *Errors) causeSeen(ctx context.Context, arg string) error {
	words := strings.Fields(arg)
	seqs := make([]int64, 0, len(words))

	for _, w := range words {
		seq, err := strconv.ParseInt(w, 10, 64)
		if err != nil || seq <= 0 {
			return badArg(arg)
		}

		seqs = append(seqs, seq)
	}

	if len(seqs) == 0 {
		return badArg(arg)
	}

	for _, seq := range seqs {
		_, err := journal.Record(ctx, e.h.Store(Name).Write(), &journal.Event{Kind: sdk.EventGarageSeen, Actor: userName,
			Payload: journal.JSON(map[string]any{"seq": seq})})
		if err != nil {
			return fmt.Errorf("journal %s: %w", sdk.EventGarageSeen, err)
		}
	}

	e.h.Board().Update(func(*page.Board) {})

	return nil
}

// sidebarError journals an error line `KIND MESSAGE` the sidebar sent, under the key sidebar:KIND.
func (e *Errors) sidebarError(ctx context.Context, arg string) error {
	kind, msg, _ := strings.Cut(arg, " ")

	msg = strings.TrimSpace(msg)
	if !kindShape.MatchString(kind) || msg == "" {
		return badArg(arg)
	}

	e.h.Board().Errorf(ctx, "sidebar:"+kind, "sidebar %s: %s", kind, msg)

	return nil
}
