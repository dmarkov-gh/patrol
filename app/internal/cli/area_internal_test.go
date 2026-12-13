package cli

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

func TestParseMatchFlags(t *testing.T) {
	t.Parallel()

	got, err := parseMatch([]string{"to=done|wontfix", "from=review", "to=merged"})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{"to": {"done", "wontfix", "merged"}, "from": {"review"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("match %v, want %v", got, want)
	}

	if got, err = parseMatch(nil); err != nil || got != nil {
		t.Errorf("no flag: %v, %v", got, err)
	}

	for _, bad := range []string{"to", "=done", "to="} {
		var ee exitError
		if _, err = parseMatch([]string{bad}); !errors.As(err, &ee) || !errors.Is(err, errUsage) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}
