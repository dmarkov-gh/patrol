package tasktracker

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestNoTracker(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	if _, err := Get(ctx, nil, "DEMO-1"); !errors.Is(err, ErrConfig) {
		t.Errorf("Get: %v", err)
	}

	if _, err := Search(ctx, nil, "", 1); !errors.Is(err, ErrConfig) {
		t.Errorf("Search: %v", err)
	}

	if _, _, err := Type(ctx, nil, "DEMO-1"); !errors.Is(err, ErrConfig) {
		t.Errorf("Type: %v", err)
	}

	if _, err := Status(ctx, nil, "DEMO-1"); !errors.Is(err, ErrConfig) {
		t.Errorf("Status: %v", err)
	}

	if err := Transition(ctx, nil, "DEMO-1", "Done"); !errors.Is(err, ErrConfig) {
		t.Errorf("Transition: %v", err)
	}

	if _, err := Answer(ctx, nil, Request{Op: OpMe}); !errors.Is(err, ErrConfig) {
		t.Errorf("Answer: %v", err)
	}
}

func TestStatusesDefaults(t *testing.T) {
	t.Parallel()

	var s Statuses

	s.Defaults()

	want := Statuses{
		Start: "In Progress", Startable: []string{"To Do"}, Released: "Done", Done: []string{"Done"},
		Order: []string{"In Progress", "To Do"},
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("defaults = %+v, want %+v", s, want)
	}

	set := Statuses{Start: "Doing", Done: []string{"Closed"}}
	set.Defaults()

	if set.Start != "Doing" || !slices.Equal(set.Done, []string{"Closed"}) || set.Released != "Done" {
		t.Fatalf("set = %+v", set)
	}

	if !set.IsDone("Closed") || !set.IsStartable("To Do") {
		t.Fatalf("IsDone/IsStartable on %+v", set)
	}
}
