package config

import (
	"errors"
	"testing"
)

func TestUnsetKeepsTheRest(t *testing.T) {
	t.Parallel()

	const key = "issues.steps.checks.memory"

	builtin := map[string]string{"parallel": "2"}

	for name, c := range map[string]struct{ in, key, want string }{
		"comments around": {"# top\nissues:\n  # slots\n  parallel: 3 # mine\n  # budget\n  budget: 75\n", "issues.parallel",
			"# top\nissues:\n  # slots\n  # budget\n  budget: 75\n"},
		"emptied parents": {"issues:\n  steps:\n    # why\n    checks:\n      memory: 4\n\n# docker\ndocker:\n  idle: 30m\n", key,
			"    # why\n\n# docker\ndocker:\n  idle: 30m\n"},
		"the whole file": {"issues:\n  parallel: 3", "issues.parallel", ""},
		"only built-in values left": {"issues:\n  budget: 75\n  steps:\n    checks:\n      memory: 4\n      parallel: 2\n", key,
			"issues:\n  budget: 75\n"},
		"other values left": {"issues:\n  steps:\n    checks:\n      memory: 4\n      parallel: 5\n", key,
			"issues:\n  steps:\n    checks:\n      parallel: 5\n"},
		"one-line flow entry": {"issues:\n  steps:\n    checks: {memory: 4, parallel: 2}\n    code: {parallel: 1}\n", key,
			"issues:\n  steps:\n    code: {parallel: 1}\n"},
	} {
		got, err := Unset([]byte(c.in), c.key, builtin)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, c.want)
		}
	}

	for name, in := range map[string]string{
		"alias on the path":           "a: &a {memory: 1}\nissues:\n  steps:\n    checks: *a\n",
		"anchor on the path":          "issues:\n  steps: &s\n    checks:\n      memory: 1\nx: *s\n",
		"flow mapping with other key": "issues:\n  steps:\n    checks: {memory: 4, parallel: 5}\n",
		"flow mapping over two lines": "issues:\n  steps:\n    checks: {memory: 4,\n      parallel: 2}\n",
		"multi-line value":            "issues:\n  steps:\n    checks:\n      memory: >\n        4\n",
		"absent":                      "issues:\n  parallel: 3\n",
		"empty file":                  "",
	} {
		if got, err := Unset([]byte(in), key, builtin); !errors.Is(err, ErrEdit) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}

	for value, want := range map[string]string{
		"":  "remove by hand under issues.steps.checks: `memory`",
		"4": "write by hand under issues.steps.checks: `memory: 4`",
	} {
		if got := ByHand(key, value); got != want {
			t.Errorf("ByHand %q = %q, want %q", value, got, want)
		}
	}
}
