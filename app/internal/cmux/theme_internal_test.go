package cmux

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestParseTheme(t *testing.T) {
	t.Parallel()

	th, err := parseTheme("# c\nbackground = #101010\nforeground=#eeeeee\npalette = 1=#ff0000\npalette = 2=red\npalette = 40=#000000\npalette = 1x=#112233\ncursor-color = #123456\n")
	if err != nil {
		t.Fatal(err)
	}

	if th.Background != "#101010" || th.Foreground != "#eeeeee" || th.Palette[1] != "#ff0000" || th.Palette[2] != "" {
		t.Errorf("theme %+v", th)
	}

	if _, err = parseTheme("foreground = #eeeeee\nbackground = url(x)\n"); !errors.Is(err, ErrTheme) {
		t.Errorf("missing background: %v", err)
	}
}

func TestCurrentThemes(t *testing.T) {
	t.Parallel()

	names, err := currentThemes("Themes:\n  A\n  B\n\nCurrent light: Rose Pine Dawn\nCurrent dark: Nord\n")
	if err != nil || names != [2]string{"Rose Pine Dawn", "Nord"} {
		t.Errorf("names %v: %v", names, err)
	}

	if _, err = currentThemes("Current light: A\n"); !errors.Is(err, ErrNoThemes) {
		t.Errorf("one name: %v", err)
	}
}

func TestFindTheme(t *testing.T) {
	t.Parallel()
	first, second := t.TempDir(), t.TempDir()

	if err := os.WriteFile(filepath.Join(second, "Nord"), []byte("background = #000000\nforeground = #ffffff\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if th, err := findTheme("Nord", first, second); err != nil || th.Background != "#000000" {
		t.Errorf("theme %+v: %v", th, err)
	}

	if _, err := findTheme("Gone", first, second); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}

	for _, name := range []string{"../Nord", "a/b", ""} {
		if _, err := findTheme(name, first, second); !errors.Is(err, ErrThemeName) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
