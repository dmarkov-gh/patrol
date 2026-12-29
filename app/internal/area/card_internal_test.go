package area

import (
	"errors"
	"strings"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/tracker"
)

func TestArmWaitsForTheCard(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		state, language, want string
	}{
		"applied":             {state: "applied"},
		"rejected":            {state: "rejected", want: "you rejected"},
		"rejected in Russian": {state: "rejected", language: "Russian", want: "ты отклонил"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _ := clocked(t)
			ctx := t.Context()
			r.Language = func() string { return tc.language }

			itemAt(t, r, 5, tracker.StateLanded)

			_, err := r.DB.ExecContext(ctx, `INSERT INTO proposal (item, author, target, root, path, why, content, sha, state, created_at, card)
				VALUES (5, 'coder', 'file', '/r', 'config.yml', 'key', x'', '', 'open', 1, 1)`)
			checkOK(t, err)

			land := mustCheck(t, r, 5, landCheck(""))
			mustCheck(t, r, 5, &tracker.StepAsk{Text: "after a reload", Bind: tracker.BindAfterReload})

			itemAt(t, r, 6, tracker.StateLanded)
			mustCheck(t, r, 6, landCheck(""))
			mustCheck(t, r, 6, &tracker.StepAsk{Text: "after a reload", Bind: tracker.BindAfterReload})

			arm := func() {
				checkOK(t, errors.Join(r.ArmLanded(ctx, 5), r.ArmLanded(ctx, 6), r.ArmReload(ctx)))
			}

			arm()

			for _, c := range openChecks(t, r) {
				if c.Due != 0 {
					t.Fatalf("check %+v is due while the card is open", c)
				}
			}

			other, err := r.OpenChecksOfItem(ctx, 6)
			checkOK(t, err)

			if len(other) != 2 || other[0].Due == 0 || other[1].Due == 0 {
				t.Fatalf("checks of an issue without a card %+v, want both due", other)
			}

			_, err = r.DB.ExecContext(ctx, `UPDATE proposal SET state = ?`, tc.state)
			checkOK(t, err)

			if tc.want == "" {
				arm()

				for _, c := range openChecks(t, r) {
					if c.Due == 0 {
						t.Errorf("check %+v is not due after the card was applied", c)
					}
				}

				return
			}

			ids, err := r.DropHeld(ctx, 5, "not now")
			checkOK(t, err)

			var answer string

			checkOK(t, r.DB.QueryRowContext(ctx, `SELECT json_extract(blocks, '$.answer.option') || ' ' || body FROM delivery WHERE reply_to = ?`, land).Scan(&answer))

			if len(ids) != 2 || len(openChecks(t, r)) != 0 || !strings.HasPrefix(answer, bus.VerdictRefused) ||
				!strings.Contains(answer, tc.want) || !strings.Contains(answer, "not now") {
				t.Errorf("closed %v, open %+v, answer %q; want both refused with the reason", ids, openChecks(t, r), answer)
			}
		})
	}
}
