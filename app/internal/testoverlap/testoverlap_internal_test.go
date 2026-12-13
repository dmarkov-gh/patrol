package testoverlap

import (
	"reflect"
	"strings"
	"testing"
)

func set(blocks ...string) map[string]bool {
	m := map[string]bool{}
	for _, b := range blocks {
		m[b] = true
	}

	return m
}

func TestParseProfile(t *testing.T) {
	t.Parallel()

	in := "mode: set\na.go:1.1,2.2 1 1\na.go:3.1,4.2 2 0\nb.go:1.1,2.2 1 3\n"

	got, err := parseProfile(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}

	want := set("a.go:1.1,2.2 1", "b.go:1.1,2.2 1")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCandidatesSubset(t *testing.T) {
	t.Parallel()

	got := candidates(map[string]map[string]bool{
		"TestA": set("s", "a", "b"),
		"TestB": set("s", "a"),
		"TestC": set("s", "c"),
	})

	want := []Candidate{{"TestB", "TestA"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCandidatesSharedSubtracted(t *testing.T) {
	t.Parallel()

	got := candidates(map[string]map[string]bool{
		"TestA": set("setup", "x"),
		"TestB": set("setup", "y"),
		"TestC": set("setup", "x", "y", "z"),
	})

	want := []Candidate{{"TestA", "TestC"}, {"TestB", "TestC"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	got = candidates(map[string]map[string]bool{
		"TestA": set("setup", "x"),
		"TestB": set("setup", "y"),
	})
	if len(got) != 0 {
		t.Fatalf("false candidates: %v", got)
	}
}

func TestCandidatesEqualSets(t *testing.T) {
	t.Parallel()

	got := candidates(map[string]map[string]bool{
		"TestA": set("s", "x"),
		"TestB": set("s", "x"),
		"TestC": set("s", "y"),
	})

	want := []Candidate{{"TestB", "TestA"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCandidatesSubtestApart(t *testing.T) {
	t.Parallel()

	got := candidates(map[string]map[string]bool{
		"TestA":     set("s", "x", "y"),
		"TestA/one": set("s", "x"),
		"TestB":     set("s", "z"),
	})
	if len(got) != 0 {
		t.Fatalf("subtest compared with its parent: %v", got)
	}
}

func TestCandidatesEmptyRemainder(t *testing.T) {
	t.Parallel()

	got := candidates(map[string]map[string]bool{
		"TestA": set("s", "x"),
		"TestB": set("s"),
		"TestC": set("s", "y"),
	})

	want := []Candidate{{"TestB", noExtra}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
