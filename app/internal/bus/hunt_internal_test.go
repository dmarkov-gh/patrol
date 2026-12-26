package bus

import "testing"

func TestHuntID(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		sender, body string
		want         int64
		ok           bool
	}{
		{SubscriberPatrol, HuntBody(12, "read a"), 12, true},
		{SubscriberUser, HuntBody(12, "read a"), 0, false},
		{SubscriberPatrol, "see " + HuntBody(12, "read a"), 0, false},
		{SubscriberPatrol, TriageBody(12, "a"), 0, false},
	} {
		if got, ok := HuntID(c.sender, c.body); got != c.want || ok != c.ok {
			t.Errorf("HuntID(%q, %q) = %d, %v, want %d, %v", c.sender, c.body, got, ok, c.want, c.ok)
		}
	}
}
