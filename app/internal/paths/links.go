package paths

import (
	"os"
	"path/filepath"
)

// EnsureLocalLinks restores a missing root link whose target exists; a present non-matching one is only reported.
func EnsureLocalLinks(root string) []string {
	links := [][2]string{
		{filepath.Join(".claude", "settings.local.json"), filepath.Join("..", LocalDir, "claude", "settings.json")},
		{".mcp.json", filepath.Join(LocalDir, "claude", "mcp.json")},
		{"CLAUDE.local.md", filepath.Join(LocalDir, "CLAUDE.md")},
	}

	var said []string

	for _, l := range links {
		if line := ensureLink(filepath.Join(root, l[0]), l[0], l[1]); line != "" {
			said = append(said, line)
		}
	}

	return said
}

func ensureLink(path, name, target string) string {
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), target)); err != nil {
		return ""
	}

	cur, err := os.Readlink(path)
	if err == nil && cur == target {
		return ""
	}

	if err == nil {
		return "links: " + name + " links to " + cur + ", want " + target
	}

	if _, serr := os.Lstat(path); serr == nil {
		return "links: " + name + " is not a symlink to " + target
	}

	if err = os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		err = os.Symlink(target, path)
	}

	if err != nil {
		return "links: " + name + ": " + err.Error()
	}

	return "links: linked " + name
}
