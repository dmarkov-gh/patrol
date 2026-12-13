package lang_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/lang"
)

func TestCreateDropsBadGuide(t *testing.T) {
	t.Parallel()

	p := &config.YAML{Data: []byte("app: {languages: {team: French, guide: /etc/passwd}}\n")}

	c, err := lang.ReadConfig(p, io.Discard)
	if err != nil || c.Guide != "" || c.Team != "French" {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestUserGuideValidate(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"/etc/passwd", "style.md", "local/../x.md", "local", "../local/x.md"} {
		c := &lang.Config{UserGuide: lang.UserGuide{"all": "local/a.md", "work": bad}}
		if err := c.Validate(); !errors.Is(err, lang.ErrUserGuide) || errors.Is(err, lang.ErrGuide) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	c := &lang.Config{UserGuide: lang.UserGuide{"all": "local/a/../u.md", "patrol": "local/p.md"}}
	if err := c.Validate(); err != nil || c.UserGuide["all"] != "local/u.md" {
		t.Errorf("%+v, %v", c, err)
	}

	p := &config.YAML{Data: []byte("app: {languages: {team: French, guide: local/s.md, user_guide: {all: /etc/passwd}}}\n"), Strict: true}

	got, err := lang.ReadConfig(p, io.Discard)
	if err != nil || len(got.UserGuide) != 0 || got.Team != "French" || got.Guide != "local/s.md" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestUserGuideText(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "local"), 0o755); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{"all.md": "ALL\n", "patrol.md": "PATROL\n", "work.md": "WORK\n"} {
		if err := os.WriteFile(filepath.Join(root, "local", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	c := &lang.Config{UserGuide: lang.UserGuide{"all": "local/all.md", "patrol": "local/patrol.md", "work": "local/work.md"}}

	if got := c.UserGuideText(root, "patrol"); got != "ALL\n\nPATROL\n" {
		t.Errorf("patrol: %q", got)
	}

	if got := c.UserGuideText(root, "work"); got != "ALL\n\nWORK\n" {
		t.Errorf("work: %q", got)
	}

	c.UserGuide["all"] = "local/none.md"

	if got := c.UserGuideText(root, "work"); got != "WORK\n" {
		t.Errorf("missing all: %q", got)
	}

	if got := (&lang.Config{}).UserGuideText(root, "work"); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestUserGuideKeys(t *testing.T) {
	t.Parallel()

	known := func(name string) bool { return name == "patrol" || name == "work" || name == "extra" }
	c := &lang.Config{UserGuide: lang.UserGuide{"all": "local/a.md", "patrol": "local/p.md", "work": "local/w.md", "extra": "local/x.md"}}

	if err := c.CheckProfiles(known); err != nil {
		t.Errorf("all, route names and a map name: %v", err)
	}

	c.UserGuide["stray"] = "local/s.md"

	err := c.CheckProfiles(known)
	if !errors.Is(err, lang.ErrUserGuideKey) || !strings.Contains(err.Error(), "languages.user_guide.stray") {
		t.Errorf("stray key: %v", err)
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "local"), 0o755); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{"a.md": "ALL\n", "x.md": "EXTRA\n"} {
		if err := os.WriteFile(filepath.Join(root, "local", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if got := c.UserGuideText(root, "extra"); got != "ALL\n\nEXTRA\n" {
		t.Errorf("extra: %q", got)
	}
}

func TestTeamAndGuide(t *testing.T) {
	t.Parallel()

	p := &config.YAML{Data: []byte("app: {languages: {team: French, guide: local/style.md}}\n"), Strict: true}

	c, err := lang.ReadConfig(p, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	if c.Team != "French" || c.Guide != "local/style.md" {
		t.Errorf("got %+v", c)
	}
}

func TestDefaultsToEnglish(t *testing.T) {
	t.Parallel()

	c, err := lang.ReadConfig(&config.YAML{Data: []byte("app: {languages: {}}\n"), Strict: true}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	if c.Team != "English" {
		t.Errorf("got %+v", c)
	}
}

func TestShellSetting(t *testing.T) {
	t.Parallel()

	for yaml, want := range map[string]string{
		"{}":                                lang.ShellZsh,
		"{shell: nushell}":                  lang.ShellNushell,
		"{shell: fish}":                     lang.ShellZsh,
		"{shell: fish, guide: /etc/passwd}": lang.ShellZsh,
		"{shell: fish, user_guide: {all: /etc/passwd}}": lang.ShellZsh,
	} {
		c, err := lang.ReadConfig(&config.YAML{Data: []byte("app: {languages: " + yaml + "}\n"), Strict: true}, io.Discard)
		if err != nil || c.Shell != want || c.Guide != "" || len(c.UserGuide) != 0 {
			t.Errorf("%s: %+v, %v", yaml, c, err)
		}
	}

	if err := (&lang.Config{Shell: "fish"}).Validate(); !errors.Is(err, lang.ErrShell) {
		t.Errorf("fish: %v", err)
	}

	var none *lang.Config
	if got := none.UserShell(); got != lang.ShellZsh {
		t.Errorf("nil: %q", got)
	}

	line := lang.ShellLine(lang.ShellNushell)
	if lang.ShellLine(lang.ShellZsh) != "" || lang.ShellLine("") != "" ||
		!strings.Contains(line, lang.ShellNushell) || !strings.Contains(line, "`!`") {
		t.Errorf("line: %q", line)
	}
}

func TestOldKeyNamesReplacement(t *testing.T) {
	t.Parallel()

	const (
		language = "`language` setting"
		team     = "languages.team"
	)

	cases := map[string]struct{ yaml, key, want string }{
		"default":        {"{default: French}", "languages.default", language},
		"user":           {"{user: {planner: French}}", "languages.user.planner", language},
		"work.task":      {"{work: {task: French}}", "languages.work.task", team},
		"work.mr":        {"{work: {mr: French}}", "languages.work.mr", team},
		"review.report":  {"{work: {review: {report: French}}}", "languages.work.review.report", language},
		"review.comment": {"{work: {review: {comment: French}}}", "languages.work.review.comment", team},
		"review.answer":  {"{work: {review: {answer: French}}}", "languages.work.review.answer", team},
		"issues":         {"{steward: {issues: French}}", "languages.steward.issues", language},
		"notes":          {"{steward: {notes: French}}", "languages.steward.notes", language},
		"results":        {"{steward: {results: French}}", "languages.steward.results", language},
		"asks":           {"{steward: {asks: French}}", "languages.steward.asks", language},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			for _, strict := range []bool{false, true} {
				_, err := lang.ReadConfig(&config.YAML{Data: []byte("app: {languages: " + tc.yaml + "}\n"), Strict: strict}, io.Discard)
				if !errors.Is(err, lang.ErrOldKey) || !strings.Contains(err.Error(), tc.key) ||
					!strings.Contains(err.Error(), tc.want) {
					t.Errorf("strict %v: %v", strict, err)
				}
			}
		})
	}
}
