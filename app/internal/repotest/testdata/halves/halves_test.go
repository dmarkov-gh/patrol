package halves_test

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) {
	os.Exit(repotest.InTwo(func() int { return repotest.Run(m) }))
}

func TestA(t *testing.T) {
	t.Parallel()
	half(t)
}

func TestB(t *testing.T) {
	t.Parallel()
	half(t)
}

func TestC(t *testing.T) {
	t.Parallel()
	half(t)
}

func TestD(t *testing.T) {
	t.Parallel()
	half(t)
}

// half reads an env name of its own test, so only the process that runs the test logs it as a cache input.
func half(t *testing.T) {
	t.Helper()
	t.Log("pid", os.Getpid())

	switch os.Getenv("HALVES_" + t.Name()) {
	case "fail":
		t.Fatal("told to fail")
	case "exit":
		os.Exit(3)
	}
}
