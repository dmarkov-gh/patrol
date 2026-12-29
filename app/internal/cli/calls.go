package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"patrol/internal/issueflow"
	"patrol/internal/secret"
	"patrol/internal/textcut"
)

const (
	callsMax     = 100
	callLineMax  = 200
	callRedacted = secret.Redacted
)

// CallsCmd is `patrol calls`.
type CallsCmd struct {
	Text  []string `arg:"" name:"text" help:"a literal, case-sensitive part of the command; words are joined by one space"`
	Limit int      `default:"20" help:"how many of the newest calls, at most 100"`
}

// Run prints the newest step and area run calls whose command holds the text, newest last.
func (c *CallsCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return c.print(os.Stdout, a.Paths.Work, a.Paths.Run)
}

func (c *CallsCmd) print(w io.Writer, work, runDir string) error {
	if c.Limit < 1 {
		return fmt.Errorf("%w: --limit is at least 1", errUsage)
	}

	calls, err := issueflow.FindCalls(work, runDir, strings.Join(c.Text, " "), min(c.Limit, callsMax))
	if err != nil {
		return fmt.Errorf("find calls: %w", err)
	}

	if len(calls) == 0 {
		fmt.Fprintln(w, "no step or area run call holds this text")
	}

	for i := range calls {
		s := &calls[i]

		at := "-"
		if !s.At.IsZero() {
			at = time.Unix(s.At.Unix(), 0).Format("01-02 15:04")
		}

		who := fmt.Sprintf("#%d %d-%s-%d", s.Item, s.Attempt, s.Step, s.Round)
		if s.Area != "" {
			who = fmt.Sprintf("area:%s:%d", s.Area, s.Run)
		}

		fmt.Fprintf(w, "%s %s %s\n  $ %s\n", at, who, s.Status, callText(s.Command))

		if s.Output != "" {
			fmt.Fprintf(w, "  %s\n", callText(s.Output))
		}
	}

	return nil
}

// callText is the first line of s as printed; a secret anywhere in s, past the cut too, redacts it whole.
func callText(s string) string {
	if secret.Looks(s) {
		return callRedacted
	}

	first, _, _ := strings.Cut(strings.TrimLeft(s, "\n"), "\n")

	return textcut.Ellipsis(first, callLineMax)
}
