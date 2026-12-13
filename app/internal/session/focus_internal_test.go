package session

import (
	"context"
	"errors"
	"slices"
	"testing"

	"patrol/internal/cmux"
)

func TestFocusTab(t *testing.T) {
	t.Parallel()

	tabs := []cmux.Surface{{ID: "b", Type: "browser"}, {ID: "t2", Type: "terminal", Index: 2}, {ID: "t1", Type: "terminal", Index: 1}}

	for _, c := range []struct {
		name, surface string
		tabs          []cmux.Surface
		want          []string
	}{
		{"own surface", "mine", tabs, []string{"show w", "focus w mine"}},
		{"first terminal", "", tabs, []string{"show w", "focus w t1"}},
		{"no terminal", "", []cmux.Surface{{ID: "b", Type: "browser"}}, []string{"show w"}},
	} {
		f := newFake(t)
		ctx := t.Context()

		if err := f.m.Put(ctx, &Session{Name: "chat-1", Kind: KindChat, Workspace: "w", Surface: c.surface, State: StateRunning}); err != nil {
			t.Fatal(err)
		}

		var got []string

		f.m.show = func(_ context.Context, ws string) ([]cmux.Surface, error) {
			got = append(got, "show "+ws)

			return c.tabs, nil
		}
		f.m.focusTab = func(_ context.Context, ws, surface string) error {
			got = append(got, "focus "+ws+" "+surface)

			return nil
		}

		if err := f.m.Focus(ctx, "chat-1"); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if !slices.Equal(got, c.want) {
			t.Errorf("%s: calls %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFocusShowError(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	ctx := t.Context()
	boom := errors.New("boom")

	if err := f.m.Put(ctx, &Session{Name: "s", Kind: KindChat, Workspace: "w", State: StateRunning}); err != nil {
		t.Fatal(err)
	}

	f.m.show = func(context.Context, string) ([]cmux.Surface, error) { return nil, boom }

	if err := f.m.Focus(ctx, "s"); !errors.Is(err, boom) {
		t.Errorf("got %v", err)
	}
}
