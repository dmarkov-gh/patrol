package cmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Theme is a Ghostty theme: colors as #rrggbb, an unset palette slot empty.
type Theme struct {
	Background, Foreground string
	Palette                [16]string
}

var (
	ErrThemeName = errors.New("bad theme name")
	ErrTheme     = errors.New("theme without background or foreground")
	ErrNoThemes  = errors.New("no current themes in cmux themes list")
)

var (
	hexColor    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	currentLine = regexp.MustCompile(`(?m)^\s*Current (light|dark):\s*(\S.*?)\s*$`)
)

// Themes reads the light and dark terminal themes cmux currently uses.
func Themes(ctx context.Context) (light, dark Theme, err error) {
	out, err := run(ctx, "themes", "list")
	if err != nil {
		return light, dark, err
	}

	names, err := currentThemes(string(out))
	if err != nil {
		return light, dark, err
	}

	dirs := themeDirs()

	if light, err = findTheme(names[0], dirs...); err != nil {
		return light, dark, err
	}

	dark, err = findTheme(names[1], dirs...)

	return light, dark, err
}

func themeDirs() []string {
	var dirs []string

	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".config", "ghostty", "themes"))
	}

	if bin, err := exec.LookPath("cmux"); err == nil {
		if bin, err = filepath.EvalSymlinks(bin); err == nil {
			dirs = append(dirs, filepath.Join(filepath.Dir(bin), "..", "ghostty", "themes"))
		}
	}

	return dirs
}

func currentThemes(out string) ([2]string, error) {
	var names [2]string

	for _, m := range currentLine.FindAllStringSubmatch(out, -1) {
		if m[1] == "light" {
			names[0] = m[2]
		} else {
			names[1] = m[2]
		}
	}

	if names[0] == "" || names[1] == "" {
		return names, ErrNoThemes
	}

	return names, nil
}

// findTheme parses the first of dirs that holds the theme file.
func findTheme(name string, dirs ...string) (Theme, error) {
	if name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") {
		return Theme{}, fmt.Errorf("%w: %q", ErrThemeName, name)
	}

	for _, dir := range dirs {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}

		return parseTheme(string(b))
	}

	return Theme{}, fmt.Errorf("theme %q: %w", name, os.ErrNotExist)
}

func parseTheme(text string) (Theme, error) {
	var t Theme

	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key, val = strings.TrimSpace(key), strings.TrimSpace(val)

		switch key {
		case "background":
			t.Background = hex(val)
		case "foreground":
			t.Foreground = hex(val)
		case "palette":
			t.setPalette(val)
		}
	}

	if t.Background == "" || t.Foreground == "" {
		return t, ErrTheme
	}

	return t, nil
}

// setPalette sets one `N=#color` entry; a malformed or out-of-range one is ignored.
func (t *Theme) setPalette(val string) {
	n, color, ok := strings.Cut(val, "=")
	if !ok {
		return
	}

	if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && i >= 0 && i < len(t.Palette) {
		t.Palette[i] = hex(strings.TrimSpace(color))
	}
}

func hex(v string) string {
	if hexColor.MatchString(v) {
		return v
	}

	return ""
}
