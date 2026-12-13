package proc

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestTraceGitKeepsOtherTraces(t *testing.T) {
	t.Parallel()

	h := NewHost()
	ctx := With(t.Context(), h)

	repo := t.TempDir()
	if _, err := Git(ctx, repo, "init", "-q"); err != nil {
		t.Fatal(err)
	}

	var (
		mu            sync.Mutex
		first, second []string
	)

	stopFirst := h.TraceGit(func(_ string, args []string) {
		mu.Lock()
		defer mu.Unlock()

		first = append(first, strings.Join(args, " "))
	})
	stopSecond := h.TraceGit(func(_ string, args []string) {
		mu.Lock()
		defer mu.Unlock()

		second = append(second, strings.Join(args, " "))
	})

	_, _ = Git(ctx, repo, "status")

	stopSecond()

	_, _ = Git(ctx, repo, "rev-parse", "HEAD")

	stopFirst()

	mu.Lock()
	defer mu.Unlock()

	if !slices.Contains(first, "status") || !slices.Contains(first, "rev-parse HEAD") || !slices.Contains(second, "status") ||
		slices.Contains(second, "rev-parse HEAD") {
		t.Errorf("first %v, second %v: a stop dropped another trace, or the traces missed calls", first, second)
	}
}
