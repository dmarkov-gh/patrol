package cli

import (
	"strings"
	"testing"

	"patrol/internal/jobrun"
)

func TestPrintRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		run  jobrun.Run
		want []string
		not  []string
	}{
		{"ok with output", jobrun.Run{ID: 1, Job: "curator/npm-outdated", Output: "vite 1 2\n"}, []string{"#1 curator/npm-outdated ok", "\n  vite 1 2\n"}, nil},
		{"ok with blank output", jobrun.Run{ID: 2, Job: "keeper/cards", Output: " \n"}, []string{"#2 keeper/cards ok"}, []string{"\n  "}},
		{"ok without output", jobrun.Run{ID: 3, Job: "keeper/cards"}, []string{"#3 keeper/cards ok"}, []string{"\n  "}},
		{"findings with output", jobrun.Run{ID: 4, Job: "keeper/cards", Exit: 1, Output: "?? x"}, []string{"findings (exit 1)", "\n  ?? x\n"}, []string{"failed"}},
		{"failed without output", jobrun.Run{ID: 5, Job: "keeper/cards", Exit: 2, Error: "boom"}, []string{"failed (exit 2)", "\n  boom\n"}, []string{"findings"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var b strings.Builder

			printRun(&b, &tt.run)

			got := b.String()

			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("output %q lacks %q", got, w)
				}
			}

			for _, n := range tt.not {
				if strings.Contains(got, n) {
					t.Errorf("output %q has %q", got, n)
				}
			}
		})
	}
}
