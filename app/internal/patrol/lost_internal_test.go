package patrol

import (
	"testing"

	"patrol/internal/tracker"
)

func TestLostFilesOneNextItem(t *testing.T) {
	t.Parallel()

	p, _ := tidyPatrol(t, "parts")
	ctx := t.Context()
	part := &tracker.Item{ID: 7, Task: "K-1"}
	text := "#7: the MR merged without the latest changes; read them with `scripts/patrol part show 7`"

	noErr(t, p.lostChanges(ctx, part, text))
	noErr(t, p.lostChanges(ctx, part, text))

	items, err := p.tasks.Items(ctx, "K-1")
	noErr(t, err)

	var n int

	for i := range items {
		if items[i].Text == text {
			n++
		}
	}

	if got := tidyMessages(t, p); n != 1 || len(got) != 1 || got[0] != text {
		t.Errorf("%d items, messages %q, want one of each", n, got)
	}
}
