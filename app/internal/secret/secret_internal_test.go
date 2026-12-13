package secret

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCommandTimeout(t *testing.T) {
	t.Parallel()

	start := time.Now()

	_, err := Command(t.Context(), []string{"sh", "-c", "sleep 30; echo late"}, 100*time.Millisecond)
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 10*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestCommandOutputOutOfError(t *testing.T) {
	t.Parallel()

	_, err := Command(t.Context(), []string{"sh", "-c", "echo OUT-VALUE; echo ERR-VALUE >&2; exit 1"}, time.Minute)

	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok || len(exit.Stderr) != 0 || strings.Contains(err.Error(), "-VALUE") {
		t.Fatalf("err = %v", err)
	}

	got, err := Command(t.Context(), []string{"echo", " v "}, time.Minute)
	if err != nil || got != "v" {
		t.Fatalf("got %q, %v", got, err)
	}

	if _, err = Command(t.Context(), nil, time.Minute); !errors.Is(err, ErrNoCommand) {
		t.Fatalf("empty argv: %v", err)
	}
}

func TestMask(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"curl -H 'Authorization: Bearer " + "abcdefgh12345'",
		"echo " + "eyJhbGciOiJIUzI1NiJ9.x.y",
		"token " + "glpat" + "-abc",
		"first line\nsecond " + "AKIA" + "ABCDEFGHIJKLMNOP",
		"password" + " = hunter2",
	} {
		if got := Mask(text); got != Redacted {
			t.Errorf("Mask(%q) = %q", text, got)
		}
	}

	for _, text := range []string{"scripts/patrol audit 100", "grep -rn bearer app", ""} {
		if got := Mask(text); got != text {
			t.Errorf("Mask(%q) = %q", text, got)
		}
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"a " + "glpat" + "-abc_DEF-1 b":                        "a [redacted] b",
		"a " + "glrt" + "-abc b":                               "a [redacted] b",
		"a " + "gldt" + "-abc b":                               "a [redacted] b",
		"a " + "ghp" + "_abc123 b":                             "a [redacted] b",
		"a " + "github" + "_pat_abc123 b":                      "a [redacted] b",
		"a " + "sk" + "-ant-abc123 b":                          "a [redacted] b",
		"a " + "xoxb" + "-123-abc b":                           "a [redacted] b",
		"a " + "AKIA" + "ABCDEFGHIJKLMNOP b":                   "a [redacted] b",
		"a " + "ctx7sk" + "-abc b":                             "a [redacted] b",
		"a password" + "=hunter2 b":                            "a password=[redacted] b",
		"curl -H 'Authorization: Bearer " + "abcdefgh12345' b": "curl -H 'Authorization: Bearer [redacted]' b",
		"a " + "eyJhbGciOiJIUzI1NiJ9.eyJzdWIi.sig_n b":         "a [redacted] b",
		"before\n-----BEGIN " + "RSA PRIVATE KEY-----\nMIIE\n-----END " + "RSA PRIVATE KEY-----\nafter": "before\n[redacted]\nafter",
		"plain line, bearer of news": "plain line, bearer of news",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHas(t *testing.T) {
	t.Parallel()

	if !Has([]byte("glpat" + "-abc")) {
		t.Error("Has misses a GitLab token")
	}

	for _, p := range []string{"glrt-", "gldt-", "ghp_", "github_pat_", "sk-ant-"} {
		if !Has([]byte("x "+p+"abc")) || !Looks("x "+p+"abc") {
			t.Errorf("Has or Looks misses %s", p)
		}
	}

	if Has([]byte("Bearer "+"abcdefgh12345")) || Has([]byte("eyJ"+"abcdefghij")) {
		t.Error("Has matches a Bearer token or a JWT")
	}

	if !Looks("Bearer " + "abcdefgh12345") {
		t.Error("Looks misses a Bearer token")
	}
}
