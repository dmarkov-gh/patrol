package session

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"

	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/workerset"
)

// LaunchSpec is what a launch site knows of a launch: the agent or session role at Kind, the session Name, a chat's
// Scope, the MCP Servers, the browser REPL's session and dir, the cwd, a step's Item, and Worker for a part step.
type LaunchSpec struct {
	Role    string
	Kind    roles.Kind
	Name    string
	Scope   ChatScope
	Servers []string
	Item    int64

	Browser, BrowserDir, Cwd string
	// BrowserWorkspace is the cmux workspace the browser REPL opens its pages in, empty for the session's own.
	BrowserWorkspace string
	Worker           bool
	// Judge is an ask launch the deputy makes: an approver that reads no agent's files.
	Judge bool
}

// LaunchEnv is the machine a launch resolves on: patrol's root, REPOS, the installed plugin ids and the dirs of the
// transcripts.
type LaunchEnv struct {
	Root, Repos string
	Installed   []string
	Transcripts []string
	Roles       *roles.Table
}

// Resolved is a launch's effective role, its --settings JSON (a part step's: the worker settings path), cwd, MCP flags
// and `enabledPlugins`.
type Resolved struct {
	Role, Settings, Cwd string
	MCP                 []string
	Plugins             map[string]bool
}

// Resolve is the settings, MCP and plugins of spec's launch on env; a Worker spec writes its worker settings file.
func Resolve(env *LaunchEnv, spec *LaunchSpec) (Resolved, error) {
	out := Resolved{Role: chatRole(spec), Cwd: cmp.Or(spec.Cwd, env.Root)}
	out.Plugins = env.Roles.For(out.Role, spec.Kind).EnabledPlugins(env.Installed)

	var err error

	if spec.Worker {
		out.Settings, err = workerset.Write(env.Root, env.Repos, out.Role, out.Plugins)
	} else {
		out.Settings, err = sandbox(env, spec, out.Role, out.Plugins)
		if err == nil {
			out.Settings, err = roleSettings(env.Roles, out.Settings, out.Role, spec.Kind)
		}
	}

	if err != nil {
		return Resolved{}, err
	}

	out.MCP, err = LaunchMCP(env.Root, spec)
	if err != nil {
		return Resolved{}, err
	}

	return out, nil
}

// Resolve is Resolve on m's root, REPOS and the plugins its config dirs install.
func (m *Sessions) Resolve(spec *LaunchSpec) (Resolved, error) {
	return Resolve(&LaunchEnv{Root: m.paths.Root, Repos: m.paths.Repos,
		Installed: sandboxset.Installed(m.paths.Root, m.ConfigDirs()), Transcripts: m.TranscriptDirs(), Roles: m.roles}, spec)
}

// chatRole is spec's role, a session chat's tree scope turning it into the worktree or repos chat.
func chatRole(spec *LaunchSpec) string {
	if spec.Kind != roles.Session || spec.Scope.UI != "" {
		return spec.Role
	}

	switch {
	case len(spec.Scope.Trees) > 0:
		return roles.ReposChat
	case spec.Scope.Tree != "":
		return roles.WorktreeChat
	}

	return spec.Role
}

// sandbox is the --settings JSON of a non-worker launch of role, before its skill denies.
func sandbox(env *LaunchEnv, spec *LaunchSpec, role string, plugins map[string]bool) (string, error) {
	root, repos, sc, tb := env.Root, env.Repos, spec.Scope, env.Roles

	switch {
	case spec.Kind == roles.Step:
		return sandboxset.StepSettings(tb, root, repos, role, spec.Item, plugins)
	case spec.Kind == roles.Area:
		return sandboxset.SettingsFor(tb, root, repos, spec.Name, plugins)
	case spec.Kind == roles.Ask && spec.Judge:
		return sandboxset.JudgeSettings(tb, root, repos, env.Transcripts, plugins)
	case spec.Kind == roles.Ask:
		return sandboxset.AskSettings(tb, root, repos, plugins)
	case role == roles.Planner, role == roles.Rollout:
		return sandboxset.Settings(tb, root, repos, plugins)
	case sc.UI != "":
		return sandboxset.SketchSettings(tb, root, repos, spec.Name, sc.UI, plugins)
	case len(sc.Trees) > 0:
		return sandboxset.ReposChatSettings(tb, root, repos, spec.Name, sc.Trees, plugins)
	case sc.Tree != "":
		return sandboxset.WorktreeChatSettings(tb, root, repos, spec.Name, sc.Tree, plugins)
	}

	return sandboxset.SettingsFor(tb, root, repos, spec.Name, plugins)
}

// LaunchMCP are the MCP flags of spec's launch: always --strict-mcp-config, and one --mcp-config with the servers of
// <root>/.mcp.json spec names plus the browser REPL of the session spec.Browser, started in spec.BrowserDir, else $TMPDIR.
func LaunchMCP(root string, spec *LaunchSpec) ([]string, error) {
	set := map[string]any{}

	if len(spec.Servers) > 0 {
		all, err := projectServers(root)
		if err != nil {
			return nil, err
		}

		for _, s := range spec.Servers {
			raw, ok := all[s]
			if !ok {
				return nil, fmt.Errorf("%w: server %q is not in %s", errMCP, s, filepath.Join(root, ".mcp.json"))
			}

			set[s] = raw
		}
	}

	if spec.Browser != "" {
		set["browser"] = browserServer(root, spec.Browser, spec.BrowserWorkspace, spec.BrowserDir)
	}

	if len(set) == 0 {
		return []string{strictFlag}, nil
	}

	b, err := json.Marshal(map[string]any{serversKey: set})
	if err != nil {
		return nil, fmt.Errorf("encode mcp config: %w", err)
	}

	return []string{strictFlag, mcpFlag, string(b)}, nil
}
