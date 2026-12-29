package sandboxset

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/confine"
	"patrol/internal/paths"
	"patrol/internal/perm"
)

// credentials are the home-relative paths of stored credentials: those Claude Code hides, and the forge, git and
// keychain ones.
func credentials() []string {
	return []string{".ssh", ".aws", ".azure", ".config/gcloud", ".okta", ".vault-token", ".terraform.d", ".terraformrc",
		".gnupg", ".config/gh", ".config/glab-cli", "Library/Application Support/glab-cli", ".config/op",
		"Library/Group Containers/2BUA8C4S2C.com.1password", ".docker", ".cargo/credentials", ".cargo/credentials.toml",
		".kube", ".netrc", ".npmrc", ".git-credentials", ".config/git/credentials", "Library/Keychains"}
}

// settingsSource is a Claude settings file and the dir its `/path` patterns start from.
type settingsSource struct{ path, anchor string }

// Box is what no worktree code patrol runs may read: patrol's own state, the credentials, the Claude config dirs and
// what the Claude settings deny a Read of. A missing settings file is skipped, a broken one is an error.
func Box(root string, configDirs []string) (*confine.Box, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("read deny list: %w", err)
	}

	box := &confine.Box{Deny: []string{filepath.Join(root, TasksDir), filepath.Join(root, paths.LocalDir),
		filepath.Join(home, ".local", "state", "patrol")}}

	for _, c := range credentials() {
		box.Deny = append(box.Deny, filepath.Join(home, c))
	}

	// The default profile's account and MCP servers, and the copies beside it.
	box.DenyExpr = []string{perm.Expr("~/.claude.json*", home, root, home)}

	project, local := filepath.Join(root, dotClaude), filepath.Join(root, paths.LocalDir, "claude")
	sources := []settingsSource{
		{filepath.Join(project, "settings.json"), root}, {filepath.Join(project, "settings.local.json"), root},
		{filepath.Join(local, "settings.json"), root}, {filepath.Join(local, "worker.json"), root},
	}

	for _, dir := range add([]string{filepath.Join(home, dotClaude)}, configDirs) {
		box.Deny = append(box.Deny, dir)
		sources = append(sources, settingsSource{filepath.Join(dir, "settings.json"), dir},
			settingsSource{filepath.Join(dir, "settings.local.json"), dir})
	}

	for _, s := range sources {
		doc, err := read(s.path, true)
		if err != nil {
			return nil, err
		}

		for _, pat := range readPatterns(doc, s.anchor) {
			if p, ok := perm.Literal(pat, s.anchor, root, home); ok {
				box.Deny = add(box.Deny, []string{p})
			} else {
				box.DenyExpr = add(box.DenyExpr, []string{perm.Expr(pat, s.anchor, root, home)})
			}
		}
	}

	return box, nil
}

// readPatterns are the patterns of doc's Read deny rules and of its denyRead entries, where, unlike in a rule, `/`
// starts an absolute path and a relative one starts at anchor.
func readPatterns(doc map[string]any, anchor string) []string {
	var out []string

	for _, rule := range list(doc, "permissions", "deny") {
		if pat, ok := strings.CutPrefix(rule, "Read("); ok && strings.HasSuffix(pat, ")") {
			out = append(out, strings.TrimSuffix(pat, ")"))
		}
	}

	for _, p := range list(doc, "sandbox", "filesystem", "denyRead") {
		switch {
		case strings.HasPrefix(p, "~/"), strings.HasPrefix(p, "//"):
		case filepath.IsAbs(p):
			p = "/" + p
		default:
			p = "/" + filepath.Join(anchor, p)
		}

		out = append(out, p)
	}

	return out
}
