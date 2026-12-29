// Package claude builds the argv of every claude launch patrol makes.
package claude

import (
	"cmp"
	"slices"
	"strings"

	"patrol/internal/roles"
)

// Mode is how a launch runs: headless with -p, or interactive in a cmux tab.
type Mode string

const (
	Headless    Mode = "headless"
	Interactive Mode = "interactive"
)

const (
	FlagModel          = "--model"
	FlagEffort         = "--effort"
	FlagAgent          = "--agent"
	FlagPermissionMode = "--permission-mode"

	bin           = "claude"
	flagPrint     = "-p"
	flagName      = "-n"
	flagSettings  = "--settings"
	flagSchema    = "--json-schema"
	flagDisallow  = "--disallowedTools"
	flagTools     = "--tools"
	flagNoPersist = "--no-session-persistence"
	flagFormat    = "--output-format"
	streamJSON    = "stream-json"
	flagVerbose   = "--verbose"
)

// Params are what a launch's caller resolved: Cause and Role, else the agent, pick the role-map row; MCP is the
// MCP flags; Browser keeps the browser tools; Stream asks for stream-json output.
type Params struct {
	Cause                                       roles.Kind
	Role, Model, Effort, Name, Schema, Settings string
	MCP                                         []string
	Browser, Stream                             bool
}

// Launch is the argv of agent's launch in mode, its prompt left out; --agent, --model, --effort and --json-schema
// appear only when set.
func Launch(tb *roles.Table, agent string, mode Mode, p *Params) []string {
	head := []string{bin}
	if mode == Headless {
		head = append(head, flagPrint)
	}

	head = append(head, opt(FlagAgent, agent)...)
	head = append(head, opt(FlagModel, p.Model)...)
	head = append(head, opt(FlagEffort, p.Effort)...)
	role := roleArgs(tb, cmp.Or(p.Role, agent), p.Cause, p.Browser)

	if mode == Interactive {
		return slices.Concat(head, []string{flagName, p.Name}, p.MCP, role, []string{flagSettings, p.Settings})
	}

	tail := []string{FlagPermissionMode, "auto", "--permission-prompts", "none", flagName, p.Name}
	if p.Stream {
		tail = append(tail, flagFormat, streamJSON, flagVerbose)
	}

	tail = append(tail, opt(flagSchema, p.Schema)...)

	return slices.Concat(head, role, tail, []string{flagSettings, p.Settings}, p.MCP)
}

// Narrow is argv with tools also disallowed. A flag it adds goes before the others, never last, as Detached appends the
// prompt.
func Narrow(argv []string, tools ...string) []string {
	out := slices.Clone(argv)

	if k := slices.Index(out, flagDisallow); k >= 0 && k+1 < len(out) {
		dropped := strings.Split(out[k+1], ",")

		for _, t := range tools {
			if !slices.Contains(dropped, t) {
				dropped = append(dropped, t)
			}
		}

		out[k+1] = strings.Join(dropped, ",")

		return out
	}

	return slices.Insert(out, min(1, len(out)), flagDisallow, strings.Join(tools, ","))
}

// Only is argv with no built-in tool but tools and its conversation not kept on disk, the flags placed as Narrow's.
func Only(argv []string, tools ...string) []string {
	return slices.Insert(slices.Clone(argv), min(1, len(argv)), flagTools, strings.Join(tools, ","), flagNoPersist)
}

// Persists is whether a run of argv keeps a transcript.
func Persists(argv []string) bool { return !slices.Contains(argv, flagNoPersist) }

// Usage is the argv of the /usage probe run by path, claude when empty: no session, settings, MCP or tools.
func Usage(path string) []string {
	return []string{cmp.Or(path, bin), flagPrint, "/usage", flagFormat, streamJSON, flagVerbose, "--safe-mode",
		"--strict-mcp-config", flagNoPersist, "--setting-sources", "", flagTools, ""}
}

// User is the argv of the user's own session on settings, then extra.
func User(settings string, extra []string) []string {
	return slices.Concat([]string{bin, flagSettings, settings}, extra)
}

func opt(flag, val string) []string {
	if val == "" {
		return nil
	}

	return []string{flag, val}
}

// roleArgs is the argv tail of a role's launch from the role map: its dropped tools, those without a browser too when
// browser is false, and --disable-slash-commands. It goes before another flag, never last, as Detached appends the prompt.
func roleArgs(tb *roles.Table, role string, kind roles.Kind, browser bool) []string {
	row := tb.For(role, kind)
	drop := row.Drop

	if !browser {
		drop = slices.Concat(drop, row.DropWithoutBrowser)
	}

	var args []string

	if len(drop) > 0 {
		args = append(args, flagDisallow, strings.Join(drop, ","))
	}

	if row.DisableSlash {
		args = append(args, "--disable-slash-commands")
	}

	return args
}
