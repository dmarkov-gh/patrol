// Package lang holds the language settings for texts written to people.
package lang

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Config is the languages section.
type Config struct {
	Team      string    `yaml:"team"       doc:"the language of Jira, MR and review texts"`
	Guide     string    `yaml:"guide"      doc:"an editor guide file under local/, applied over the editor's own rules"`
	UserGuide UserGuide `yaml:"user_guide" doc:"guide files under local/ by profile name, all for every session"`
	Shell     string    `yaml:"shell"      doc:"the shell of the user's terminal: zsh or nushell"`
}

// UserGuide maps a profile name, or GuideAll, to a file under local/.
type UserGuide map[string]string

var (
	ErrGuide        = errors.New("app.languages.guide must be a path under local/")
	ErrUserGuide    = errors.New("app.languages.user_guide must be paths under local/")
	ErrUserGuideKey = errors.New("app.languages.user_guide: a key names no profile")
	ErrOldKey       = errors.New("languages: retired key")
	ErrShell        = errors.New("app.languages.shell must be zsh or nushell")
)

// The shells the user's terminal may run.
const (
	ShellZsh     = "zsh"
	ShellNushell = "nushell"
)

const (
	localPrefix = "local/"
	// English is the language of every text no config names one for.
	English = "English"
	// GuideAll is the user guide key of the file every session gets.
	GuideAll = "all"
)

func (c *Config) Initialize() error {
	c.Team = cmp.Or(c.Team, English)
	c.Shell = cmp.Or(c.Shell, ShellZsh)

	return nil
}

// JiraBlocks are the block names of a Jira description, in their order: Russian for a Russian team, else English.
func (c *Config) JiraBlocks() []string {
	if c != nil && strings.EqualFold(strings.TrimSpace(c.Team), "Russian") {
		return []string{"Зачем", "Что сделать", "Сверх задачи", "Затронет"}
	}

	return []string{"Why", "To do", "Beyond the task", "Affects"}
}

// UserShell is the shell of the user's terminal, zsh when none is set.
func (c *Config) UserShell() string {
	if c == nil {
		return ShellZsh
	}

	return cmp.Or(c.Shell, ShellZsh)
}

// ShellLine tells an agent to write the user's commands in shell; "" for zsh.
func ShellLine(shell string) string {
	if shell == "" || shell == ShellZsh {
		return ""
	}

	return fmt.Sprintf("The user's terminal runs %s: write every command the user is to run there (an ask's `command`, "+
		"command blocks, texts) in its syntax; commands you run and ones the user runs from the chat with `!` stay zsh.\n", shell)
}

// CommandLine tells an agent where a command, code or SQL goes in a text the user reads.
func CommandLine() string {
	return "In asks, questions, reports, findings and notes put a command, code or SQL in a fenced block, a shell block " +
		"tagged with its shell (```sh, ```nu) and starting with a `cd DIR` line, or in `command` and `dir` where the " +
		"answer has them; never inline in the text.\n"
}

// Validate cleans every path set; it reports each bad key, ErrGuide, ErrUserGuide and ErrShell joined.
func (c *Config) Validate() error {
	var errs []error

	if !cleanLocal(&c.Guide) {
		errs = append(errs, ErrGuide)
	}

	ok := true
	for key, path := range c.UserGuide {
		ok = cleanLocal(&path) && ok
		c.UserGuide[key] = path
	}

	if !ok {
		errs = append(errs, ErrUserGuide)
	}

	if c.Shell != "" && c.Shell != ShellZsh && c.Shell != ShellNushell {
		errs = append(errs, ErrShell)
	}

	return errors.Join(errs...)
}

// CheckProfiles refuses a user guide key that is neither GuideAll nor a profile name known says.
func (c *Config) CheckProfiles(known func(string) bool) error {
	for _, key := range slices.Sorted(maps.Keys(c.UserGuide)) {
		if key != GuideAll && !known(key) {
			return fmt.Errorf("%w: app.languages.user_guide.%s", ErrUserGuideKey, key)
		}
	}

	return nil
}

// cleanLocal replaces *path with its clean form; false when a set path is not one under local/.
func cleanLocal(path *string) bool {
	if *path == "" {
		return true
	}

	clean := filepath.ToSlash(filepath.Clean(*path))
	if filepath.IsAbs(*path) || !strings.HasPrefix(clean, localPrefix) || clean == localPrefix {
		return false
	}

	*path = clean

	return true
}

// UserGuideText is the text of the `all` guide followed by the one of profile; a file that is missing or unreadable is
// skipped, "" for none.
func (c *Config) UserGuideText(root, profile string) string {
	if c == nil {
		return ""
	}

	paths := []string{c.UserGuide[GuideAll]}
	if profile != GuideAll {
		paths = append(paths, c.UserGuide[profile])
	}

	var parts []string

	for _, p := range paths {
		if text := readGuide(filepath.Join(root, p)); p != "" && text != "" {
			parts = append(parts, text)
		}
	}

	if len(parts) == 0 {
		return ""
	}

	return strings.Join(parts, "\n\n") + "\n"
}

// readGuide is the trimmed text of the regular file at path, "" when it is missing or unreadable.
func readGuide(path string) string {
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return ""
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(raw))
}
