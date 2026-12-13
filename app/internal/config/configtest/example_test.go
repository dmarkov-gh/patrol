package configtest_test

import (
	"reflect"
	"strings"
	"testing"

	"patrol/internal/config"
	"patrol/internal/config/configtest"
)

type (
	inner struct {
		Size int `yaml:"size" doc:"the size"`
	}

	entry struct {
		Name string `yaml:"name" doc:"the entry name"`
		Port int    `yaml:"port" doc:"the entry port"`
	}

	exSection struct {
		Mode string           `yaml:"mode" doc:"the mode"`
		Sub  inner            `yaml:"sub"  doc:"the sub block"`
		Rows map[string]entry `yaml:"rows" doc:"rows by name"`
	}

	exBare struct {
		Mode string `yaml:"mode"`
	}
)

const exampleOK = `
a:
  mode: x # the mode, free text
  sub: # the sub block
    size: 1 # the size
  # NAME: {name, port}
  rows: {} # rows by name
b:
  size: 1 # the size
# NAME: {name, port}
c: {}
`

func checkSections(data []byte, secs []config.Section) error {
	keys := make([]config.Key, len(secs))
	for i, s := range secs {
		keys[i] = s.Key()
	}

	return configtest.CheckExampleKeys(data, keys)
}

func TestCheckExample(t *testing.T) {
	t.Parallel()

	secs := []config.Section{
		{Name: "a", Type: reflect.TypeFor[exSection]()},
		{Name: "b", Type: reflect.TypeFor[inner]()},
		{Name: "c", Type: reflect.TypeFor[map[string]entry]()},
	}

	if err := checkSections([]byte(exampleOK), secs); err != nil {
		t.Fatalf("a matching example: %v", err)
	}

	const noMode = "  mode: x # the mode, free text\n"

	for name, c := range map[string]struct{ data, want string }{
		"missing key":      {strings.Replace(exampleOK, noMode, "", 1), "a.mode is missing"},
		"missing section":  {strings.Replace(exampleOK, "# NAME: {name, port}\nc: {}\n", "", 1), "c is missing"},
		"extra key":        {strings.Replace(exampleOK, "mode: x", "mode: x\n  more: 1", 1), "a.more is not read by the code"},
		"no comment":       {strings.Replace(exampleOK, " # the mode, free text", "", 1), "a.mode has no comment"},
		"other doc":        {strings.Replace(exampleOK, "# the mode, free", "# a mode, free", 1), "a.mode: its comment does not start with"},
		"no shape":         {strings.Replace(exampleOK, "  # NAME: {name, port}\n", "", 1), "a.rows: no comment line above it starts with # NAME: {name, port}"},
		"no section shape": {strings.Replace(exampleOK, "# NAME: {name, port}\nc: {}", "c: {}", 1), "c: no comment line above it starts with # NAME: {name, port}"},
		"nested key":       {strings.Replace(exampleOK, "    size: 1 # the size", "    size: 1", 1), "a.sub.size has no comment"},
		"not a mapping":    {strings.Replace(exampleOK, "  sub: # the sub block\n    size: 1 # the size\n", "  sub: 1 # the sub block\n", 1), "a.sub is not a mapping"},
	} {
		err := checkSections([]byte(c.data), secs)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}

	err := checkSections([]byte("a:\n  mode: x # a mode\n"), []config.Section{{Name: "a", Type: reflect.TypeFor[exBare]()}})
	if err == nil || !strings.Contains(err.Error(), "a.mode has no doc tag in code") {
		t.Errorf("a field without a doc tag: %v", err)
	}
}
