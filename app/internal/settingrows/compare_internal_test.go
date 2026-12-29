package settingrows

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"patrol/internal/settingrows/settingrowstest"
	"patrol/internal/web"
)

func buildReads(defaults map[string]string) SettingReads {
	return SettingReads(settingrowstest.Reads(defaults))
}

func changedRows(c *web.ProposalChanges) []string { return settingrowstest.ChangedRows(c) }

func TestSettingChanges(t *testing.T) {
	t.Parallel()

	running := map[string]string{"parallel": "4", "stuck": "1h", "token": ""}
	issue := map[string]string{"parallel": "6", "stuck": "1h", "token": "", "budget": "1"}
	base := "issues:\n  parallel: 2 # slots\n  stuck: 2h\n  token: hush\n"

	for name, tc := range map[string]struct {
		old, data string
		build     map[string]string
		want      []string
		other     bool
	}{
		"one number":          {data: strings.Replace(base, "2 #", "3 #", 1), want: []string{"parallel 2>3"}},
		"only a comment":      {data: strings.Replace(base, "# slots", "# more slots", 1), other: true},
		"a number, a comment": {data: strings.Replace(base, "2 # slots", "3 # more", 1), want: []string{"parallel 2>3"}, other: true},
		"only the order":      {data: "issues:\n  stuck: 2h\n  parallel: 2 # slots\n  token: hush\n", other: true},
		"a secret":            {data: strings.Replace(base, "hush", "whisper", 1), other: true},
		"a secret and a number": {
			data: strings.NewReplacer("hush", "whisper", "2h", "3h").Replace(base), want: []string{"stuck 2h>3h"}, other: true,
		},
		"back to the default": {data: strings.Replace(base, "  stuck: 2h\n", "", 1), want: []string{"stuck 2h>1h"}},
		"the first key":       {old: "app: {}\n", data: "app: {}\nissues:\n  parallel: 3\n", want: []string{"parallel 4>3"}},
		"the same file":       {data: base},
		"a key of the issue's build": {
			data: strings.Replace(base, "  token", "  budget: 3\n  token", 1), build: issue, want: []string{"budget >3 new"},
		},
		"a key the issue's build dropped, a default it changed": {
			old: "issues:\n  stuck: 2h\n  token: hush\n", data: "issues:\n  token: hush\n",
			build: map[string]string{"parallel": "6", "token": ""}, want: []string{"stuck 2h> gone"},
		},
		"a file the issue's build refuses before": {
			old: "issues:\n  parallel: 2\n  gone: 1\n", data: "issues:\n  parallel: 2\n  budget: 3\n", build: issue,
			want: []string{"budget >3 new", "parallel >2"}, other: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if tc.old == "" {
				tc.old = base
			}

			own, reads := buildReads(running), buildReads(running)
			if tc.build != nil {
				reads = buildReads(tc.build)
			}

			d := &settingDocs{old: []byte(tc.old), data: []byte(tc.data)}
			d.before, _ = reads.View(d.old)
			d.running, _ = own.View(d.old)

			var err error
			if d.after, err = reads.View(d.data); err != nil {
				t.Fatal(err)
			}

			if tc.build != nil {
				d.known = own.known
			}

			got := own.changes(d)
			if rows := changedRows(got); !slices.Equal(rows, tc.want) || got.Other != tc.other {
				t.Errorf("rows %q, other %t; want %q, %t", rows, got.Other, tc.want, tc.other)
			}

			if text, _ := json.Marshal(got); strings.Contains(string(text), "hush") || strings.Contains(string(text), "whisper") {
				t.Errorf("a secret is in %s", text)
			}
		})
	}
}
