package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/paths"
	"patrol/internal/perm"
	"patrol/internal/roles"
	"patrol/internal/sandboxset"
	"patrol/internal/session"
	"patrol/internal/workerset"
)

const managedDir = "/Library/Application Support/ClaudeCode"

// sessionRules are the Edit deny rules the session's claude runs with: managed, user, project, local, and the
// settings patrol launched it with.
func sessionRules(ctx context.Context, tb *roles.Table, p *paths.Paths, db *sql.DB, name string) func(string) (string, string, bool) {
	if name == "" || db == nil {
		return nil
	}

	s, err := session.New(p, db).Get(ctx, name)
	if err != nil || s == nil {
		return nil
	}

	cwd := s.Cwd
	if cwd == "" {
		cwd = p.Root
	}

	home, _ := os.UserHomeDir()
	src := settingsSources(cwd, claudeDir())
	src = append(src, launchSettings(tb, p, s, cwd))

	rules := perm.Compile(src, cwd, home)

	return func(abs string) (string, string, bool) {
		r, ok := rules.Deny(abs)

		return r.Pattern, r.Source, ok
	}
}

// settingsSources are the settings files Claude Code reads for a session started in cwd.
func settingsSources(cwd, claude string) []perm.Source {
	var out []perm.Source

	add := func(name, path, anchor string) {
		if s, ok := perm.File(name, path, anchor); ok {
			out = append(out, s)
		}
	}

	add("managed settings", filepath.Join(managedDir, "managed-settings.json"), managedDir)

	drops, _ := filepath.Glob(filepath.Join(managedDir, "managed-settings.d", "*.json"))
	for _, f := range drops {
		add("managed "+filepath.Base(f), f, managedDir)
	}

	add(filepath.Join(claude, "settings.json"), filepath.Join(claude, "settings.json"), claude)
	add(filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(cwd, ".claude", "settings.json"), cwd)

	main, _, _ := strings.Cut(cwd, string(filepath.Separator)+filepath.Join(".claude", "worktrees")+string(filepath.Separator))
	add(filepath.Join(main, ".claude", "settings.local.json"), filepath.Join(main, ".claude", "settings.local.json"), cwd)

	return out
}

// launchSettings is the --settings patrol gave the session: the worker template for a part's step, or the lock every
// other one gets.
func launchSettings(tb *roles.Table, p *paths.Paths, s *session.Session, cwd string) perm.Source {
	if s.Kind == session.KindStep && s.Repo != "" {
		data, err := workerset.Render(p.Root, p.Repos, true)
		if err == nil {
			return perm.Source{Name: ".claude/worker/settings.json", Anchor: filepath.Join(p.Root, "bin"), Data: data}
		}
	}

	var doc struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}

	doc.Permissions.Deny = sandboxset.LockDeny(tb, p.Root, p.Repos, s.Name)

	data, err := json.Marshal(doc)
	if err != nil {
		return perm.Source{}
	}

	return perm.Source{Name: "patrol's lock", Anchor: cwd, Data: data}
}
