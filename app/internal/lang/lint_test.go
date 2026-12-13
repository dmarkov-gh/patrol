package lang_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/lang"
)

func TestCheckTextMixedWords(t *testing.T) {
	t.Parallel()

	for text, word := range map[string]string{
		"Передать coder'у задачу":  "coder'у",
		"Передать coder’у задачу":  "coder’у",
		"Поле неcommitted в плане": "неcommitted",
	} {
		err := lang.CheckText(text)
		if err == nil || !strings.Contains(err.Error(), word) {
			t.Errorf("%q: %v, want a refusal naming %q", text, err, word)
		}
	}

	for _, text := range []string{"Передать у coder задачу", "Обычная русская строка", "A plain English line", "don't use coder-сервис", ""} {
		if err := lang.CheckText(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestCheckTitleLength(t *testing.T) {
	t.Parallel()

	if err := lang.CheckTitle(strings.Repeat("я", 80), ""); err != nil {
		t.Errorf("80 runes: %v", err)
	}

	if err := lang.CheckTitle(strings.Repeat("я", 81), ""); err == nil {
		t.Error("81 runes accepted")
	}
}

func TestCheckTitleScript(t *testing.T) {
	t.Parallel()

	if err := lang.CheckTitle("Fix the lint", "Russian"); err == nil {
		t.Error("an all-Latin title accepted for Russian")
	}

	if err := lang.CheckTitle("Проверять coder в lint", "Russian"); err != nil {
		t.Errorf("mixed Russian title: %v", err)
	}

	for _, user := range []string{"", "English", "Klingon"} {
		if err := lang.CheckTitle("Fix the lint", user); err != nil {
			t.Errorf("user %q: %v", user, err)
		}
	}
}

func TestUserLanguage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := new(lang.Profile)

	p.SetSettingsDir(dir)

	if got := p.UserLanguage(); got != "" {
		t.Errorf("no file: %q", got)
	}

	write := func(body string) {
		t.Helper()

		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		p.SetSettingsDir(dir)
	}

	write(`{"model": "x"}`)

	if got := p.UserLanguage(); got != "" {
		t.Errorf("no key: %q", got)
	}

	write(`{"language": "Russian"}`)

	if got := p.UserLanguage(); got != "Russian" {
		t.Errorf("language %q", got)
	}

	write(`not json`)

	if got := p.UserLanguage(); got != "" {
		t.Errorf("bad json: %q", got)
	}
}
