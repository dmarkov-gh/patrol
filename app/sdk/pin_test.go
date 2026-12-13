package sdk_test

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/sdk"
)

// exampleHost records the pushed board keys; the rest of the Host is nil.
type exampleHost struct {
	sdk.Host

	pushed []string
}

func (h *exampleHost) Push(keys ...string) { h.pushed = append(h.pushed, keys...) }

// sampleRegistry holds the example feature as patrol loads a local one.
func sampleRegistry(t *testing.T, host sdk.Host) *features.Registry {
	t.Helper()

	f, err := newSample(nil, host)
	if err != nil {
		t.Fatal(err)
	}

	man, err := features.NewManifest(features.Set{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	entry, mod := f.Entry, f.Module
	entry.Widgets, mod.Name = features.PinWidgets(mod.Pins), "sample"

	if err = man.SetLocal(features.Set{"sample": entry}); err != nil {
		t.Fatal(err)
	}

	base, err := features.NewRegistry(man, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	reg, err := base.With([]features.Module{mod})
	if err != nil {
		t.Fatal(err)
	}

	return reg
}

// checkImports fails on an import of patrol/internal in the file.
func checkImports(t *testing.T, path string) {
	t.Helper()

	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}

	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if p == "patrol/internal" || strings.HasPrefix(p, "patrol/internal/") {
			t.Errorf("%s imports %s; a feature reaches patrol only through patrol/sdk", path, p)
		}
	}
}

func TestExamplePins(t *testing.T) {
	t.Parallel()

	checkImports(t, "example_pin_test.go")

	host := &exampleHost{}
	reg := sampleRegistry(t, host)

	build := func(widget string) sdk.PinBody {
		t.Helper()

		pin, ok := reg.Pin("sample", widget)
		if !ok {
			t.Fatalf("no pin %s", widget)
		}

		body, berr := pin.Build(t.Context(), "sample")
		if berr != nil {
			t.Fatal(berr)
		}

		return body
	}

	if p := build("open-findings").Parts[0]; p.Kind != features.PartCount || p.Count != 3 {
		t.Errorf("count pin = %+v, want the count 3", p)
	}

	last := build("last-check")
	if p := last.Parts[0]; p.Kind != features.PartMark || p.Tone != sdk.ToneFail || len(last.Buttons) != 1 {
		t.Fatalf("check pin = %+v, want a fail mark and one button", last)
	}

	button := last.Buttons[0]

	cmd, ok := reg.Command(button.Cmd)
	if !ok {
		t.Fatalf("no command %s", button.Cmd)
	}

	args := map[string]json.RawMessage{}

	for name, v := range button.Args {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}

		args[name] = raw
	}

	line, err := cmd.Line(args)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = cmd.Run(t.Context(), line); err != nil {
		t.Fatal(err)
	}

	for _, widget := range []string{"open-findings", "last-check"} {
		if p := build(widget).Parts[0]; p.Kind != features.PartMark || p.Tone != sdk.ToneDone {
			t.Errorf("%s after the button = %+v, want the check mark", widget, p)
		}
	}

	if want := []string{sdk.KeyPins, sdk.KeyPinCatalog}; !slices.Equal(host.pushed, want) {
		t.Errorf("pushed %v, want %v", host.pushed, want)
	}
}
