package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/roles"
	"patrol/internal/tracker"
)

// errCheck is commandCheck's refusal alone.
func errCheck(root string) func(command, dir string) error {
	return func(command, dir string) error {
		_, err := commandCheck(root)(command, dir)

		return err
	}
}

func TestCommandCheckStoresAbsoluteDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	check := commandCheck(root)

	for dir, want := range map[string]string{"": root, "sub": filepath.Join(root, "sub"), filepath.Join(root, "sub"): filepath.Join(root, "sub")} {
		if got, err := check("scripts/patrol task show KEY-1", dir); err != nil || got != want {
			t.Errorf("dir %q: got %q, %v, want %q", dir, got, err, want)
		}
	}

	if got, err := check("scripts/patrol task show", "sub"); err == nil || got != filepath.Join(root, "sub") {
		t.Errorf("a parser refusal still returns the absolute dir: %q, %v", got, err)
	}
}

func TestCommandCheckMissingKey(t *testing.T) {
	t.Parallel()

	err := errCheck(t.TempDir())("scripts/patrol task show", "")
	if err == nil || !strings.Contains(err.Error(), "expected") {
		t.Fatalf("got %v, want kong's expected-argument error", err)
	}
}

func TestCommandCheckAccepts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	check := errCheck(root)

	for _, dir := range []string{"", "sub", filepath.Join(root, "sub")} {
		if err := check("scripts/patrol task show KEY-1", dir); err != nil {
			t.Errorf("dir %q: %v", dir, err)
		}
	}
}

func TestCommandCheckMissingDir(t *testing.T) {
	t.Parallel()

	err := errCheck(t.TempDir())("scripts/patrol task show KEY-1", "no/such/dir")
	if err == nil || !strings.Contains(err.Error(), "no/such/dir") {
		t.Fatalf("got %v, want an error naming the dir", err)
	}
}

func TestCommandCheckExpansion(t *testing.T) {
	t.Parallel()

	check := errCheck(t.TempDir())

	for _, c := range []string{`scripts/patrol task show "$KEY"`, `scripts/patrol task $(x)`, `scripts/patrol task show *`} {
		if err := check(c, ""); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
}

func TestCommandCheckHelp(t *testing.T) { //nolint:paralleltest // swaps os.Stdout and os.Stderr
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}

	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = out, out

	t.Cleanup(func() { os.Stdout, os.Stderr = stdout, stderr })

	check := errCheck(t.TempDir())

	if err = check("scripts/patrol task --help", ""); !errors.Is(err, errHelpExit) {
		t.Errorf("--help: got %v, want %v", err, errHelpExit)
	}

	if err = check("scripts/patrol", ""); !errors.Is(err, errNoCommand) {
		t.Errorf("bare: got %v, want %v", err, errNoCommand)
	}

	if info, serr := out.Stat(); serr != nil || info.Size() != 0 {
		t.Errorf("printed %d bytes, want none (%v)", info.Size(), serr)
	}
}

func TestCommandCheckOtherCommand(t *testing.T) {
	t.Parallel()

	check := errCheck(t.TempDir())

	for _, c := range []string{"make apply", "bin/patrol task show KEY-1 && make x", "echo scripts/patrol nosuch"} {
		if err := check(c, ""); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}

	if err := check("make x && bin/patrol nosuch", ""); err == nil {
		t.Error("a chained unknown patrol command was accepted")
	}
}

func TestCommandRefusal(t *testing.T) {
	t.Parallel()

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	tb, err := roles.New(man)
	if err != nil {
		t.Fatal(err)
	}

	refused := commandRefusal(tb, t.TempDir())

	for command, want := range map[string]bool{
		"scripts/patrol feature check dotfiles": true,
		"scripts/patrol security":               true,
		"scripts/patrol feature show dotfiles":  false,
		"scripts/patrol security-stored":        false,
		"scripts/patrol nosuch":                 false,
	} {
		if got := refused("steward", command); (got != "") != want {
			t.Errorf("%q: refused %q, want %v", command, got, want)
		}
	}
}

func TestCommandAgentRun(t *testing.T) {
	t.Parallel()

	man, err := app.NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	tb, err := roles.New(man)
	if err != nil {
		t.Fatal(err)
	}

	runs := commandAgentRun(tb, t.TempDir())

	const diff = "scripts/patrol preview selfdiff --sessions "

	for command, want := range map[string]bool{
		diff + "8; " + diff + "4":         true,
		"":                                false,
		diff + "8; make x":                false,
		diff + `"$N"`:                     false,
		"A=1 " + diff + "8":               false,
		diff + "8 > out":                  false,
		diff + "8 2>&1":                   false,
		diff + "8 | tail":                 false,
		diff + "8 &":                      false,
		diff + "$(echo 8)":                false,
		"scripts/patrol nosuch":           false,
		"scripts/patrol feature check kb": false,
	} {
		if got := runs("steward", command); got != want {
			t.Errorf("%q: %v, want %v", command, got, want)
		}
	}
}

func TestCommandCheckParseWrap(t *testing.T) {
	t.Parallel()

	check := errCheck(t.TempDir())

	if err := check("scripts/patrol task show", ""); !errors.Is(err, area.ErrCommandParse) {
		t.Errorf("parse refusal: got %v, want ErrCommandParse", err)
	}

	for name, c := range map[string]string{"bare": "scripts/patrol", "help": "scripts/patrol task --help"} {
		if err := check(c, ""); err == nil || errors.Is(err, area.ErrCommandParse) {
			t.Errorf("%s: got %v, want an unwrapped refusal", name, err)
		}
	}

	if err := check("scripts/patrol task show KEY-1", "no/such/dir"); err == nil || errors.Is(err, area.ErrCommandParse) {
		t.Errorf("dir: got %v, want an unwrapped refusal", err)
	}
}

func TestCommandCheckThroughCheckStepAsk(t *testing.T) { //nolint:paralleltest // --help prints to os.Stdout
	r := &area.Runs{CheckCommand: commandCheck(t.TempDir())}

	for bind, ok := range map[string]bool{"before:code": false, tracker.BindAfterLand: true, tracker.BindAfterReload: true} {
		a := &tracker.StepAsk{Text: "x", Command: "scripts/patrol task show", Bind: bind}
		if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, a, false); (err == nil) != ok {
			t.Errorf("%s: err %v, want ok %v", bind, err, ok)
		}
	}

	a := &tracker.StepAsk{Text: "x", Command: "scripts/patrol", Bind: tracker.BindAfterLand}
	if err := r.CheckStepAsk(t.Context(), 0, tracker.RoleSteward, a, false); err == nil {
		t.Error("a bare scripts/patrol after land was accepted")
	}
}
