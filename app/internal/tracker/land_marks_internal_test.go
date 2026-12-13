package tracker

import (
	"slices"
	"testing"
	"time"
)

func TestLandMarksBatchRow(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	ctx := t.Context()
	id := working(t, s)
	at := time.Unix(100, 5)

	rows := func() int {
		var n int

		noErr(t, s.db.QueryRowContext(ctx, `SELECT count(*) FROM land_batch`).Scan(&n))

		return n
	}

	for _, c := range []struct {
		name string
		in   LandMarks
		rows int
	}{
		{"nothing", LandMarks{}, 0},
		{"batch delay", LandMarks{Delay: LandDelay{At: at, Wait: time.Minute}}, 1},
		{"split", LandMarks{Split: [][]int64{{1, 2}, {3, 4}}}, 1},
		{"land delay", LandMarks{Delays: map[int64]LandDelay{id: {At: at, Wait: time.Second}}}, 0},
		{"nothing again", LandMarks{}, 0},
	} {
		noErr(t, s.SetLandMarks(ctx, &c.in))

		got, err := s.LandMarks(ctx)
		noErr(t, err)

		if n := rows(); n != c.rows {
			t.Fatalf("%s: %d land_batch rows, want %d", c.name, n, c.rows)
		}

		if !got.Delay.At.Equal(c.in.Delay.At) || got.Delay.Wait != c.in.Delay.Wait ||
			!slices.EqualFunc(got.Split, c.in.Split, slices.Equal) || len(got.Delays) != len(c.in.Delays) {
			t.Fatalf("%s: read %+v, want %+v", c.name, got, c.in)
		}

		if d, ok := got.Delays[id]; ok && (!d.At.Equal(at) || d.Wait != time.Second) {
			t.Fatalf("%s: land delay %+v", c.name, d)
		}
	}
}
