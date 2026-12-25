package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is how an allowed key's value parses.
type Kind string

const (
	KindInt      Kind = "int"
	KindDuration Kind = "duration"
)

// AllowedKey is a dotted config.yml key an agent may recommend a value of.
type AllowedKey struct {
	Kind

	Key string
}

var (
	ErrNotAllowed = errors.New("not a key patrol takes a recommendation of")
	ErrValue      = errors.New("bad value")
)

// Allowed are the only keys a recommendation may name. None may weaken a check, a question to the user or the Mac's
// protection.
func Allowed() []AllowedKey {
	ints := strings.Fields("issues.parallel issues.steps.checks.cpus issues.steps.land.batch tasks.part_parallel")
	for step := range strings.FieldsSeq("triage groom plan mockup design code checks review make") {
		ints = append(ints, "issues.steps."+step+".parallel")
	}

	for step := range strings.FieldsSeq("plan code checks review test make draft") {
		ints = append(ints, "tasks.steps."+step+".parallel")
	}

	durations := strings.Fields("issues.land_retry_first issues.land_retry_max docker.idle docker.start_wait docker.retry")

	out := make([]AllowedKey, 0, len(ints)+len(durations))
	for _, k := range ints {
		out = append(out, AllowedKey{KindInt, k})
	}

	for _, k := range durations {
		out = append(out, AllowedKey{KindDuration, k})
	}

	return out
}

// Canonical is value in the one form patrol writes it for key; it refuses a key outside Allowed, a value that does not
// parse as the key's kind and one not above 0.
func Canonical(key, value string) (string, error) {
	list := Allowed()

	i := slices.IndexFunc(list, func(a AllowedKey) bool { return a.Key == key })
	if i < 0 {
		return "", fmt.Errorf("%w: %q", ErrNotAllowed, key)
	}

	value = strings.TrimSpace(value)

	if list[i].Kind == KindInt {
		n, err := strconv.Atoi(value)
		if err != nil || n <= 0 {
			return "", fmt.Errorf("%w: %s takes a whole number above 0, not %q", ErrValue, key, value)
		}

		return strconv.Itoa(n), nil
	}

	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return "", fmt.Errorf("%w: %s takes a duration above 0, not %q", ErrValue, key, value)
	}

	return Short(d.String()), nil
}

// Short drops a duration's zero minutes and seconds: 24h, not 24h0m0s.
func Short(v string) string {
	if _, err := time.ParseDuration(v); err != nil || v == "0s" {
		return v
	}

	if strings.HasSuffix(v, "m0s") {
		v = strings.TrimSuffix(v, "0s")
	}

	if strings.HasSuffix(v, "h0m") {
		v = strings.TrimSuffix(v, "0m")
	}

	return v
}
