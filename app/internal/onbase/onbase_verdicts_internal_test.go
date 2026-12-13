package onbase

import (
	"errors"
	"strings"
	"testing"
)

func TestVerdictsCountOnlyAnExplicitFail(t *testing.T) {
	t.Parallel()

	out := `{"Action":"run","Test":"TestA"}
{"Action":"output","Test":"TestA","Output":"boom\n"}
{"Action":"fail","Test":"TestA"}
{"Action":"run","Test":"TestHung"}
`

	var w strings.Builder

	err := verdicts(out, []string{"TestA", "TestHung"}, &w)
	if !errors.Is(err, ErrNotAllFailed) || !strings.Contains(w.String(), "TestHung: did not finish") ||
		!strings.Contains(w.String(), "TestA: failed") {
		t.Errorf("err %v, output %q", err, w.String())
	}

	w.Reset()

	if err = verdicts(out, []string{"TestA"}, &w); err != nil {
		t.Errorf("a failed test: %v", err)
	}
}
