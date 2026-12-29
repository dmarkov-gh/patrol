package boardhealth

import (
	"errors"
	"testing"
	"time"

	"patrol/internal/leader"
	"patrol/internal/tracker"
)

// landedDays is how many days before night the issue of an expectation landed; with 7 days it is due on night's day.
const landedDays = 8

// expects stores the expectation of a done issue filed by filer, landed landedDays before night.
func (b *board) expects(filer string, e *tracker.Expect) int64 {
	b.Helper()

	id := b.item(tracker.KindIssue, tracker.StateDone)
	landed := night.AddDate(0, 0, -landedDays).Unix()
	b.exec(`INSERT INTO issue_expect (item, title, filer, figure, label, was, target, days, landed, due)
		VALUES (?1, 'A title', ?2, ?3, 'l', ?4, ?5, ?6, ?7, (?7 / 86400 + ?6 + 1) * 86400)`,
		id, filer, e.Figure, e.From, e.To, e.Days, landed)

	return id
}

// reads stores n samples of the figure, each of the value, on the day so many days before night.
func (b *board) reads(figure string, daysAgo, n int, value float64) {
	b.Helper()
	b.exec(`INSERT INTO board_figure (leader, name, day, sum, n) VALUES (?, ?, ?, ?, ?)`, leader.Steward, figure,
		firstDay(night, daysAgo+1), value*float64(n), n)
}

func (b *board) settles(now time.Time) tracker.Expected {
	b.Helper()

	if err := settleExpects(b.Context(), b.db, nil, now); err != nil {
		b.Fatal(err)
	}

	got, err := Expectations(b.Context(), b.db, "")
	if err != nil || len(got) != 1 {
		b.Fatalf("expectations %+v, error %v; want one", got, err)
	}

	return got[0]
}

func TestExpectSettles(t *testing.T) {
	t.Parallel()

	own := &tracker.Expect{Figure: "own-time-ui", From: "20.0m", To: "15.0m", Days: 7}
	review := &tracker.Expect{Figure: "first-review-ui", From: "50%", To: "60%", Days: 7}

	for _, c := range []struct {
		name   string
		expect *tracker.Expect
		value  float64
		want   tracker.Gain
		read   string
	}{
		{"less reaches", own, 15.04, tracker.GainMet, "15.0m"},
		{"less falls short", own, 15.1, tracker.GainMissed, "15.1m"},
		{"less slips", own, 21.9, tracker.GainMissed, "21.9m"},
		{"less loses a tenth", own, 22, tracker.GainWorse, "22.0m"},
		{"more reaches", review, 0.6, tracker.GainMet, "60%"},
		{"more slips", review, 0.46, tracker.GainMissed, "46%"},
		{"more loses a tenth", review, 0.45, tracker.GainWorse, "45%"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			b := newBoard(t)
			b.expects(tracker.OriginSteward, c.expect)
			b.reads(c.expect.Figure, landedDays, 50, 1000)
			b.reads(c.expect.Figure, 0, 50, 1000)
			b.reads(c.expect.Figure, 7, 4, c.value)
			b.reads(c.expect.Figure, 1, 6, c.value)

			if got := b.settles(night.AddDate(0, 0, -1)); got.Verdict != "" || got.Extended {
				t.Fatalf("settled before its due: %+v", got)
			}

			if got := b.settles(night); got.Verdict != c.want || got.Value != c.read || got.N != minSamples || got.Settled != night.Unix() {
				t.Errorf("settled %+v, want %s at %s", got, c.want, c.read)
			}
		})
	}

	t.Run("too few samples", func(t *testing.T) {
		t.Parallel()

		b := newBoard(t)
		b.expects(tracker.OriginSteward, own)
		b.reads(own.Figure, 3, 4, 10)

		due := b.settles(night.AddDate(0, 0, -1)).Due

		got := b.settles(night)
		if got.Verdict != "" || !got.Extended || got.N != 4 || got.Due != due+7*daySeconds {
			t.Fatalf("at its due %+v, want it moved by 7 days", got)
		}

		b.reads(own.Figure, -2, 5, 10)

		if got = b.settles(night.AddDate(0, 0, 7)); got.Verdict != tracker.GainScant || got.N != 9 {
			t.Errorf("at the moved due %+v, want too few samples", got)
		}
	})

	t.Run("enough once moved", func(t *testing.T) {
		t.Parallel()

		b := newBoard(t)
		b.expects(tracker.OriginSteward, own)
		b.reads(own.Figure, 3, 4, 10)
		b.settles(night)
		b.reads(own.Figure, -2, 6, 10)

		if got := b.settles(night.AddDate(0, 0, 7)); got.Verdict != tracker.GainMet || got.N != 10 {
			t.Errorf("settled %+v, want met over both periods", got)
		}
	})
}

func TestWorseTellsFilerOnce(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, filer, channel, to string }{
		{"an area agent", "area:keeper", "run", "keeper"},
		{"a retired one", "area:ghost", "run", leader.Steward},
		{"a task", "task:DEMO-1", "session", "DEMO-1"},
		{"a deleted task", "task:DEMO-2", "run", leader.Steward},
		{"the user", "user", "note", "user"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			b := newBoard(t)
			b.exec(`INSERT INTO task (key) VALUES ('DEMO-1')`)

			id := b.expects(c.filer, &tracker.Expect{Figure: "own-time-ui", From: "20.0m", To: "15.0m", Days: 7})
			b.reads("own-time-ui", 4, minSamples, 30)

			record := func() {
				t.Helper()

				err := Record(t.Context(), b.db, leader.Steward, State{Ready: true, Reaches: func(name string) bool { return name == "keeper" }}, night,
					func([]Finding) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
			}

			record()
			record()

			var (
				n           int
				channel, to string
			)

			err := b.db.QueryRowContext(t.Context(), `SELECT count(*), max(channel), max(recipient) FROM delivery`).Scan(&n, &channel, &to)
			if err != nil || n != 1 || channel != c.channel || to != c.to {
				t.Fatalf("%d messages, the last to %s %s, error %v; want one to %s %s", n, channel, to, err, c.channel, c.to)
			}

			b.exec(`DELETE FROM item WHERE id = ?`, id)

			got, err := Expectations(t.Context(), b.db, "own-time-ui")
			if err != nil || len(got) != 1 || got[0].Verdict != tracker.GainWorse || got[0].Title != "A title" || !got[0].Gone {
				t.Errorf("after the issue was deleted %+v, error %v", got, err)
			}
		})
	}
}

func TestCheckExpect(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		in   tracker.Expect
		want *tracker.Expect
	}{
		{"minutes", tracker.Expect{Figure: "own-time-ui", From: "25.84m", To: "18m", Days: 7},
			&tracker.Expect{Figure: "own-time-ui", Label: "own time · with UI", From: "25.8m", To: "18.0m", Days: 7}},
		{"tokens past a million", tracker.Expect{Figure: "tokens-m-no-ui", From: "1.2M", To: "800k", Days: 14},
			&tracker.Expect{Figure: "tokens-m-no-ui", Label: "tokens size M · no UI", From: "1.2M", To: "800k", Days: 14}},
		{"more is better", tracker.Expect{Figure: "first-review-ui", From: "31%", To: "49%", Days: 7},
			&tracker.Expect{Figure: "first-review-ui", Label: "first review · with UI", From: "31%", To: "49%", Days: 7}},
		{"hours", tracker.Expect{Figure: "take-to-close", From: "5.3h", To: "4h", Days: 60},
			&tracker.Expect{Figure: "take-to-close", Label: "take to close", From: "5.3h", To: "4.0h", Days: 60}},
		{"a sum", tracker.Expect{Figure: "queue-growth", From: "12", To: "9", Days: 7}, nil},
		{"unknown", tracker.Expect{Figure: "joy", From: "1", To: "2", Days: 7}, nil},
		{"another unit", tracker.Expect{Figure: "own-time-ui", From: "2h", To: "18m", Days: 7}, nil},
		{"no unit", tracker.Expect{Figure: "own-time-ui", From: "25.8", To: "18.0", Days: 7}, nil},
		{"over all", tracker.Expect{Figure: "first-review-ui", From: "90%", To: "110%", Days: 7}, nil},
		{"the bad side", tracker.Expect{Figure: "own-time-ui", From: "18m", To: "25m", Days: 7}, nil},
		{"the bad side of more", tracker.Expect{Figure: "first-review-ui", From: "49%", To: "31%", Days: 7}, nil},
		{"the same once rounded", tracker.Expect{Figure: "own-time-ui", From: "18.04m", To: "18.01m", Days: 7}, nil},
		{"no days", tracker.Expect{Figure: "own-time-ui", From: "25m", To: "18m"}, nil},
		{"too many days", tracker.Expect{Figure: "own-time-ui", From: "25m", To: "18m", Days: 61}, nil},
	} {
		got, err := CheckExpect(&c.in)
		if c.want == nil {
			if !errors.Is(err, ErrExpect) {
				t.Errorf("%s: %+v, error %v; want it refused", c.name, got, err)
			}

			continue
		}

		if err != nil || *got != *c.want {
			t.Errorf("%s: %+v, error %v; want %+v", c.name, got, err, c.want)
		}
	}
}
