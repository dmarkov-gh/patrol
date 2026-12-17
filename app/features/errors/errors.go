// Package errors is the errors feature: the Problems list, the causes the Garage groups and what the user does to them.
package errors

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"patrol/sdk"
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
		Caps:  []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order: order,
		Class: sdk.ClassCore,
		What: "Failures of patrol's Go code and the shell commands it runs, their causes, the page, the cmux sidebar and " +
			"failed cmux calls, watched by the mechanic",
		Icon:      sdk.IconBug,
		Publishes: publishes(),
		Settings:  []string{"error_repeat", "seen_for"},
		Expert:    agentMechanic,
		Deep:      24 * time.Hour,
		Pages:     []string{"garage"},
		Seats: []sdk.Seat{{Agent: agentMechanic,
			Outputs: []string{sdk.OutputBroken, sdk.OutputMessageFiles}}},
	}
}

func kinds() []string { return []string{"patrol.error", kindJobFailed, sdk.EventGarageSeen} }

const kindJobFailed = "job.failed"

// publishes are kinds() with the payload keys of `job.failed`.
func publishes() []sdk.Publish {
	out := sdk.Kinds(kinds()...)

	for i := range out {
		if out[i].Kind == kindJobFailed {
			out[i].Keys = []string{"exit", "fault", "fingerprint", "job", "output", "owner", "run"}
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

// Errors is the module over h.
type Errors struct{ h Host }

// New is the module over h.
func New(h Host) *Errors { return &Errors{h: h} }

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	pocket := []string{sdk.AllRoutes, "pocket"}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Commands: []sdk.Command{
			sdk.PageCommand(sdk.CmdDismiss, sdk.Field("name", sdk.ArgName)),
			sdk.PageCommand(sdk.CmdCauseSeen, sdk.Field("ids", sdk.ArgIDs)),
			{Name: sdk.CmdError},
		},
		Sections: []sdk.BoardSection{
			{Key: "causes", Routes: pocket, Kinds: kinds(), Keeper: true},
			{Key: "errors", Routes: pocket, Kinds: kinds(), Keeper: true},
			{Key: "mechanic_run", Routes: pocket, Kinds: kinds()},
		},
		Targets: []sdk.Target{{ID: TargetTriage, Title: "Error triage", Repos: sdk.ReposNone, Lifecycle: sdk.LifecycleStanding,
			Does: "The mechanic reads it when it answers a message and in its deep pass: it changes which failures it files and how",
			Readers: []sdk.TargetReader{{Agent: agentMechanic, Run: sdk.RunMessage},
				{Agent: agentMechanic, Run: sdk.RunDeep}},
			Proposers: []string{agentMechanic}}},
	}
}

// Module is Declaration with the commands' runs set.
func (e *Errors) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context, string) error{
		sdk.CmdDismiss:   e.dismiss,
		sdk.CmdCauseSeen: e.causeSeen,
		sdk.CmdError:     e.sidebarError,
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
