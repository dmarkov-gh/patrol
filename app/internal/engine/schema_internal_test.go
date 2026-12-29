package engine

import (
	"regexp"
	"testing"

	"patrol/internal/contract"
)

func TestPlanSchemaPathPattern(t *testing.T) {
	t.Parallel()

	prop := func(o obj, keys ...string) obj {
		for _, k := range keys {
			o, _ = o[k].(obj)
		}

		return o
	}
	row := prop(contract.PlanSchema(), jProps, "files", jItems, jProps)
	fix := prop(groomSchema(), jProps, keyFix, jItems, jProps, keyPath)

	for name, c := range map[string]struct {
		schema obj
		empty  bool
	}{"plan path": {prop(row, keyPath), false}, "plan to": {prop(row, "to"), true}, "fix path": {fix, false}} {
		pattern, ok := c.schema[jPattern].(string)
		if !ok {
			t.Fatalf("%s has no pattern: %v", name, c.schema)
		}

		re := regexp.MustCompile(pattern)

		for path, want := range map[string]bool{
			"a.go": true, "app/a.go": true, "Makefile": true, "": c.empty,
			"app/*.go": false, "app/a?.go": false, "app/": false,
		} {
			if re.MatchString(path) != want {
				t.Errorf("%s: %q matches %v", name, path, !want)
			}
		}
	}
}
