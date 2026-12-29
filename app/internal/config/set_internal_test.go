package config

import (
	"errors"
	"testing"
)

func TestAllowedKeys(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		kind        Kind
		value, want string
		err         error
	}{
		{KindInt, " 3 ", "3", nil},
		{KindDuration, "60m", "1h", nil},
		{KindDuration, "90m", "1h30m", nil},
		{KindFloat, "1.50", "1.5", nil},
		{KindBool, "false", "false", nil},
		{KindInt, "1h", "", ErrValue},
		{KindInt, "0", "", ErrValue},
		{KindInt, "-1", "", ErrValue},
		{KindDuration, "30", "", ErrValue},
		{KindDuration, "0s", "", ErrValue},
		{KindDuration, "-5m", "", ErrValue},
		{KindFloat, "+Inf", "", ErrValue},
		{KindBool, "1", "", ErrValue},
	} {
		got, err := AllowedKey{Kind: c.kind, Key: "k"}.Canonical(c.value)
		if err == nil && got != c.want || !errors.Is(err, c.err) {
			t.Errorf("kind %d Canonical(%q) = %q, %v; want %q, %v", c.kind, c.value, got, err, c.want, c.err)
		}
	}

	declared := AllowedKey{Kind: KindInt, Key: "k", Zero: "off"}
	if got, err := declared.Typed(" 0 "); got != "0" || err != nil {
		t.Errorf("Typed of a declared 0 = %q, %v", got, err)
	}

	if _, err := declared.Canonical("0"); !errors.Is(err, ErrValue) {
		t.Errorf("Canonical of a declared 0: %v", err)
	}

	if _, err := (AllowedKey{Kind: KindInt, Key: "k"}).Typed("0"); !errors.Is(err, ErrValue) {
		t.Errorf("Typed of an undeclared 0: %v", err)
	}

	span := AllowedKey{Kind: KindDuration, Key: "k", Zero: "for one query"}

	for _, zero := range []string{"0", " 0s "} {
		if got, err := span.Typed(zero); got != "0s" || err != nil {
			t.Errorf("Typed(%q) of a duration with a declared 0 = %q, %v", zero, got, err)
		}

		if _, err := span.Canonical(zero); !errors.Is(err, ErrValue) {
			t.Errorf("Canonical(%q) of a duration with a declared 0: %v", zero, err)
		}

		if _, err := (AllowedKey{Kind: KindDuration, Key: "k"}).Typed(zero); !errors.Is(err, ErrValue) {
			t.Errorf("Typed(%q) of a duration with an undeclared 0: %v", zero, err)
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
		{"zero duration", "db:\n  keep: 5m # one query\n", "db.keep", "0s", "db:\n  keep: 0s # one query\n"},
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
		{"bool", "issues:\n  steps:\n    groom: {slot: false}\n", "issues.steps.groom.slot", "true",
			"issues:\n  steps:\n    groom: {slot: true}\n"},
		{"comments only", "# issues:\n#   parallel: 4\n", "issues.parallel", "3",
			"# issues:\n#   parallel: 4\nissues:\n  parallel: 3\n"},
	} {
		got, err := SetValue([]byte(c.in), c.key, c.value)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	for name, in := range map[string]string{
		"alias on the path":         "a: &a {parallel: 1}\nissues: *a\n",
		"anchored scalar elsewhere": "issues:\n  parallel: &n 2\ntasks:\n  slots: *n\n",
		"scalar parent":             "issues: 3\n",
	} {
		if got, err := SetValue([]byte(in), "issues.parallel", "3"); !errors.Is(err, ErrEdit) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}

	builtin := map[string]string{"parallel": "2"}
	for in, want := range map[string]string{
		"x: 1\n": "x: 1\nissues:\n  steps:\n    checks:\n      memory: 4\n      parallel: 2\n",
		"issues:\n  steps:\n    checks: {cpus: 9}\n": "issues:\n  steps:\n    checks: {cpus: 9, memory: 4}\n",
	} {
		got, err := SetEntry([]byte(in), "issues.steps.checks.memory", "4", builtin)
		if err != nil || string(got) != want {
			t.Errorf("SetEntry(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	old, two := []byte("issues:\n  parallel: 2\n  budget: 75\n"), []byte("issues:\n  parallel: 3\n  budget: 50\n")
	if err := onlyKeyChanged(old, two, []string{"issues", "parallel"}, "3"); !errors.Is(err, ErrEdit) {
		t.Errorf("a second changed key: %v", err)
	}
}
