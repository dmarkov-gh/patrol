package app

import (
	"slices"
	"strings"
	"testing"

	"patrol/internal/features"
	"patrol/internal/web"
)

func manifestOf(t *testing.T) *features.Manifest {
	t.Helper()

	man, err := NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	return man
}

func TestConfigPieces(t *testing.T) {
	t.Parallel()

	got := configPieces([]byte(`# the site
issues:
  parallel: 7 # mine
  # what it waits for
  needs:
  - net
  # and the board
  - store

  # the limits
  steps:
    code: {parallel: 2, note: a}
    groom:
      parallel: 3
      extra: [
      1,
      2 ]
  what: |
    first

    second
  # the budget
  budget: 60
app: {paths: {repos: ../x}, log: {level: WARN}}
tasks: &t
  needs: [claude]
reviews:
  <<: *t
  slots: 2
pins: *t
`), manifestOf(t))

	want := map[string][]web.ConfigPiece{
		"issues": {
			{Key: "needs", Text: "needs:\n- net\n# and the board\n- store", Line: 5, Own: true},
			{Key: "steps.code.note", Text: "note: a", Line: 12},
			{Key: "steps.groom.extra", Text: "extra: [\n1,\n2 ]", Line: 15, Own: true},
			{Key: "what", Text: "what: |\n  first\n\n  second", Line: 18, Own: true},
		},
		"app": {
			{Key: "paths", Text: "paths: {repos: ../x}", Line: 24},
			{Key: "log", Text: "log: {level: WARN}", Line: 24},
		},
		"tasks":   {{Key: "needs", Text: "needs: [claude]", Line: 26}},
		"reviews": {{Key: "<<", Text: "<<: *t", Line: 28}},
		"pins":    {{Text: "pins: *t", Line: 30}},
	}

	for name, pieces := range got {
		for i := range pieces {
			if name == "issues" && pieces[i].Key == "needs" && pieces[i].Doc == "" {
				t.Error("issues.needs has no doc")
			}

			pieces[i].Doc = ""
		}

		if !slices.Equal(pieces, want[name]) {
			t.Errorf("%s: %+v, want %+v", name, pieces, want[name])
		}
	}

	if len(got) != len(want) {
		t.Errorf("%d sections, want %d", len(got), len(want))
	}
}

// No piece holds a secret, wherever the file writes it; a document yaml cannot read gives none.
func TestConfigPiecesHideSecrets(t *testing.T) {
	t.Parallel()

	man := manifestOf(t)

	for name, data := range map[string]string{
		"plain": "kind:\n  devkube:\n    sign:\n      header: X-Sign\n      secret: hush\n",
		"multi-line": "kind:\n  devkube:\n    sign:\n      header: X-Sign\n      secret: |\n        hush\n        too hush\n" +
			"    tools_auth:\n      headers:\n      - 'X-Api: hush'\n",
		"flow":    "kind: {devkube: {sign: {header: X-Sign, secret: hush}, tools_auth: {headers: ['X-Api: hush']}}}\n",
		"comment": "kind:\n  devkube:\n    sign: # hush\n      header: X-Sign\n      # secret: hush\n",
		"anchor":  "issues:\n  what: &s hush\nkind:\n  devkube:\n    sign:\n      header: X-Sign\n      secret: *s\n",
		"alias":   "issues:\n  extra: &s {secret: hush, header: X-Sign}\nkind:\n  devkube:\n    sign: *s\n",
		"merge":   "issues:\n  extra: &s {secret: hush, header: X-Sign}\nkind:\n  devkube:\n    sign:\n      <<: *s\n",
		"line end": "issues:\n  what: \"a\u2028b\"\n  icon: x\nkind:\n  devkube:\n    sign:\n      header: X-Sign\n" +
			"      secret: hush\n",
	} {
		var text strings.Builder

		for _, pieces := range configPieces([]byte(data), man) {
			for _, p := range pieces {
				text.WriteString(p.Text + "\n")
			}
		}

		if got := text.String(); strings.Contains(got, "hush") || !strings.Contains(got, "X-Sign") {
			t.Errorf("%s: %s", name, got)
		}

		if name != "comment" && !strings.Contains(text.String(), redacted) {
			t.Errorf("%s names no redacted value: %s", name, text.String())
		}
	}

	for _, data := range []string{"", "issues: [", "issues:\n  what: &x [*x]\n"} {
		if got := configPieces([]byte(data), man); len(got) > 0 {
			t.Errorf("%q gives %+v", data, got)
		}
	}
}
