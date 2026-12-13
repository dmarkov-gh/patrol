package cli

import (
	"strings"
	"testing"
	"time"

	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

func TestChecksCodeOutput(t *testing.T) {
	t.Parallel()

	call := func(class string, secs int) issueflow.CodeCall {
		return issueflow.CodeCall{Class: class, Took: time.Duration(secs) * time.Second, Timed: true}
	}
	step := func(item, ended, wall int64, calls ...issueflow.CodeCall) codeStep {
		return codeStep{
			step:  tracker.Step{Item: item, Step: tracker.StepCode, Round: 1, Started: ended - wall, Ended: ended},
			calls: calls,
		}
	}
	stamp := func(at int64) string { return time.Unix(at, 0).Format("2006-01-02 15:04:05") }

	var b strings.Builder

	printCode(&b, []codeStep{
		step(3, 3000, 500, call(issueflow.CodeTest, 10), call(issueflow.CodeTest, 20), call(issueflow.CodeTest, 60),
			issueflow.CodeCall{Class: issueflow.CodeTest}, call(issueflow.CodeBoth, 100)),
		step(2, 2000, 200, call(issueflow.CodeTest, 30), issueflow.CodeCall{Class: issueflow.CodeLint}),
		step(1, 1000, 100),
	}, 4)

	out := b.String()

	for _, want := range []string{
		"3 read, ended " + stamp(1000) + " to " + stamp(3000) + "; 4 skipped, log cut or gone\n",
		"  #3 0-code-1 " + stamp(3000) + " wall=500 | test calls=4 sum=90.0 median=20.0 no-duration=1" +
			" | test+lint calls=1 sum=100.0 median=100.0\n",
		"  #2 0-code-1 " + stamp(2000) + " wall=200 | test calls=1 sum=30.0 median=30.0 | lint calls=1 no-duration=1\n",
		"  #1 0-code-1 " + stamp(1000) + " wall=100\n",
		"  test calls=5 total=120.0 median/call=25.0 median/step=60.0 over 2 steps no-duration=1\n",
		"  lint calls=1 no-duration=1\n",
		"  test+lint calls=1 total=100.0 median/call=100.0 median/step=100.0 over 1 steps\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	b.Reset()
	printCode(&b, nil, 2)

	if got, want := b.String(), "no data yet; 2 steps skipped, log cut or gone\n"; got != want {
		t.Errorf("empty %q, want %q", got, want)
	}
}
