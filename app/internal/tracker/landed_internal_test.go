package tracker

import (
	"encoding/json"
	"testing"
)

func TestLandedEvent(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		earlier, notes []string
		reload, all    bool
		want           string
	}{
		"newest of the attempt": {notes: []string{"first", "second", " "}, want: "second"},
		"all, awaiting build":   {notes: []string{"it works"}, reload: true, all: true, want: "it works"},
		"an earlier attempt's":  {earlier: []string{"old"}},
		"none, all":             {notes: []string{""}, all: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := newStore(t)
			ctx := t.Context()
			id := working(t, s)

			code := func(notes []string) {
				for _, note := range notes {
					st := startedStep(t, s, id, StepCode, RoleCoder)
					_, err := s.EndStep(ctx, st.ID, &End{Result: ResDone, Output: Output{ChangedNote: note}})
					noErr(t, err)
				}
			}

			code(tc.earlier)

			if tc.earlier != nil {
				_, err := s.db.ExecContext(ctx, `UPDATE item SET attempt = attempt + 1 WHERE id = ?`, id)
				noErr(t, err)
			}

			code(tc.notes)

			if tc.all {
				noErr(t, s.SetLandedAll(ctx, []Landing{{ID: id, SHA: "abc123", AwaitsBuild: tc.reload}}))
			} else {
				noErr(t, s.SetLanded(ctx, id, "abc123"))
			}

			note, err := s.ChangedNote(ctx, id)
			noErr(t, err)
			eq(t, "note", note, tc.want)

			es, err := s.Feed(ctx, id, 0, 0)
			noErr(t, err)

			var landed int

			for k := range es {
				if es[k].Kind != EventLanded {
					continue
				}

				landed++

				var p struct {
					SHA    string `json:"sha"`
					Reload bool   `json:"reload"`
					Note   string `json:"changed_note"`
				}

				noErr(t, json.Unmarshal(es[k].Payload, &p))

				text := tc.want
				if text == "" {
					text = "x"
				}

				eq(t, "text", es[k].Text, text)
				eq(t, "sha", p.SHA, "abc123")
				eq(t, "reload", p.Reload, tc.reload)
				eq(t, "payload note", p.Note, tc.want)
			}

			eq(t, "land events", landed, 1)
		})
	}
}
