package config

import (
	"errors"
	"testing"
)

func TestAllowedKeys(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		key, value, want string
		err              error
	}{
		{"issues.parallel", " 3 ", "3", nil},
		{"issues.steps.review.parallel", "2", "2", nil},
		{"issues.steps.checks.cpus", "4", "4", nil},
		{"tasks.steps.draft.parallel", "1", "1", nil},
		{"docker.idle", "60m", "1h", nil},
		{"issues.land_retry_max", "90m", "1h30m", nil},
		{"issues.steps.land.parallel", "1", "", ErrNotAllowed},
		{"issues.preview_life", "1h", "", ErrNotAllowed},
		{"issues.limits.check_fails", "3", "", ErrNotAllowed},
		{"issues.budget", "50", "", ErrNotAllowed},
		{"issues.steps.code.slot", "1", "", ErrNotAllowed},
		{"machine.load", "3", "", ErrNotAllowed},
		{"nothing", "3", "", ErrNotAllowed},
		{"issues.parallel", "1h", "", ErrValue},
		{"issues.parallel", "0", "", ErrValue},
		{"issues.parallel", "-1", "", ErrValue},
		{"docker.idle", "30", "", ErrValue},
		{"docker.idle", "0s", "", ErrValue},
		{"docker.retry", "-5m", "", ErrValue},
	} {
		got, err := Canonical(c.key, c.value)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("Canonical(%q, %q) = %q, %v; want %q, %v", c.key, c.value, got, err, c.want, c.err)
		}
	}
}

func TestSetValueKeepsTheRest(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, in, key, value, want string
	}{
		{"block with comment", "issues:\n  parallel: 2 # slots\n  budget: 75\n", "issues.parallel", "3",
			"issues:\n  parallel: 3 # slots\n  budget: 75\n"},
		{"flow mapping", "issues:\n  steps:\n    code: {slot: false, parallel: 2}\n", "issues.steps.code.parallel", "5",
			"issues:\n  steps:\n    code: {slot: false, parallel: 5}\n"},
		{"characters before the scalar", "issues:\n  steps: {x: {what: ü, parallel: 1}, code: {parallel: 2}}\n",
			"issues.steps.code.parallel", "4", "issues:\n  steps: {x: {what: ü, parallel: 1}, code: {parallel: 4}}\n"},
		{"quoted", "docker:\n  idle: \"30m\"\n", "docker.idle", "1h", "docker:\n  idle: 1h\n"},
		{"same value", "docker:\n  idle: 60m\n", "docker.idle", "1h", "docker:\n  idle: 60m\n"},
		{"missing key", "issues:\n  budget: 75\n\n# docker\ndocker:\n  idle: 30m\n", "issues.parallel", "3",
			"issues:\n  budget: 75\n  parallel: 3\n\n# docker\ndocker:\n  idle: 30m\n"},
		{"missing parents", "issues:\n  budget: 75\nx: 1\n", "issues.steps.code.parallel", "2",
			"issues:\n  budget: 75\n  steps:\n    code:\n      parallel: 2\nx: 1\n"},
		{"missing section without newline", "x: 1", "docker.retry", "1m", "x: 1\ndocker:\n  retry: 1m\n"},
		{"empty parent", "tasks:\n  steps: # none\n  slots: 4\n", "tasks.steps.code.parallel", "2",
			"tasks:\n  steps: # none\n    code:\n      parallel: 2\n  slots: 4\n"},
		{"empty flow", "tasks:\n  steps: {} # none\n", "tasks.steps.code.parallel", "2",
			"tasks:\n  steps: {code: {parallel: 2}} # none\n"},
		{"flow entry added", "tasks:\n  steps: {plan: {parallel: 1}}\n", "tasks.steps.code.parallel", "2",
			"tasks:\n  steps: {plan: {parallel: 1}, code: {parallel: 2}}\n"},
	} {
		got, err := SetValue([]byte(c.in), c.key, c.value)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	for name, in := range map[string]string{
		"alias on the path":         "a: &a {parallel: 1}\nissues: *a\n",
		"anchored scalar elsewhere": "issues:\n  parallel: &n 2\ntasks:\n  slots: *n\n",
		"no mapping":                "",
		"scalar parent":             "issues: 3\n",
	} {
		if got, err := SetValue([]byte(in), "issues.parallel", "3"); !errors.Is(err, ErrEdit) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}

	old, two := []byte("issues:\n  parallel: 2\n  budget: 75\n"), []byte("issues:\n  parallel: 3\n  budget: 50\n")
	if err := onlyKeyChanged(old, two, []string{"issues", "parallel"}, "3"); !errors.Is(err, ErrEdit) {
		t.Errorf("a second changed key: %v", err)
	}
}
