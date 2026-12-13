package cli

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestChecksStressCaller(t *testing.T) {
	t.Parallel()

	a, lane := profileRepo(t)

	got, err := stressLane(t.Context(), a, caller{session: "item:5:coder:1"})
	if err != nil || got != lane {
		t.Errorf("coder: %q, %v", got, err)
	}

	for _, name := range []string{"item:5:architect:2", "item:5:reviewer:1", "item:5:lead:1", "ask:architect:1", "chat-a", ""} {
		if _, err = stressLane(t.Context(), a, caller{session: name}); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want a usage error", name, err)
		}
	}
}

func TestChecksStressArgs(t *testing.T) {
	t.Parallel()

	ok := ChecksStress{Package: "./internal/p", Pattern: "^TestA$", Count: 5, Parallel: 64}
	if _, err := ok.check(); err != nil {
		t.Fatalf("a good call refused: %v", err)
	}

	named := ChecksStress{Package: "./p", Tests: []string{"TestA", "TestB"}, Count: 1, Parallel: 4}

	re, err := named.check()
	if err != nil {
		t.Fatalf("--tests refused: %v", err)
	}

	for name, want := range map[string]bool{"TestA": true, "TestB": true, "TestAB": false, "XTestA": false} {
		if re.MatchString(name) != want {
			t.Errorf("%s: matched %v, want %v", name, !want, want)
		}
	}

	for name, bad := range map[string]ChecksStress{
		"run and tests": {Package: "./p", Pattern: "x", Tests: []string{"TestA"}, Count: 1, Parallel: 4},
		"neither":       {Package: "./p", Count: 1, Parallel: 4},
		"empty name":    {Package: "./p", Tests: []string{"TestA", ""}, Count: 1, Parallel: 4},
		"count 0":       {Package: "./p", Pattern: "x", Count: 0, Parallel: 4},
		"count 21":      {Package: "./p", Pattern: "x", Count: 21, Parallel: 4},
		"parallel 0":    {Package: "./p", Pattern: "x", Count: 1, Parallel: 0},
		"parallel 129":  {Package: "./p", Pattern: "x", Count: 1, Parallel: 129},
		"bad regexp":    {Package: "./p", Pattern: "(", Count: 1, Parallel: 4},
		"all":           {Package: "./...", Pattern: "x", Count: 1, Parallel: 4},
	} {
		if _, err := bad.check(); !errors.Is(err, errUsage) {
			t.Errorf("%s: got %v, want a usage error", name, err)
		}
	}
}

func TestChecksStressOneAtATime(t *testing.T) {
	t.Parallel()

	a, _ := profileRepo(t)
	profileWrite(t, filepath.Join(a.Paths.Run, "keep"), "")

	unlock, err := stressLock(a)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = stressLock(a); !errors.Is(err, errStressBusy) {
		t.Errorf("a second lock: %v, want busy", err)
	}

	unlock()

	again, err := stressLock(a)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}

	again()
}
