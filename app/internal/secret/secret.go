// Package secret finds secret-like text, masks it, and runs the commands that print credentials.
package secret

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Redacted replaces a text that holds a secret.
const Redacted = "[redacted]"

// waitDelay bounds the wait for a grandchild that keeps the output open.
const waitDelay = time.Second

var (
	// ErrTimeout is a command that did not finish within its own timeout.
	ErrTimeout = errors.New("secret command timed out")
	// ErrNoCommand is an empty argv.
	ErrNoCommand = errors.New("secret command is empty")
)

// Command runs argv without a shell and returns its trimmed stdout; the command's output stays out of every error.
func Command(parent context.Context, argv []string, timeout time.Duration) (string, error) {
	if len(argv) == 0 {
		return "", ErrNoCommand
	}

	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = waitDelay

	out, err := cmd.Output()
	// ErrWaitDelay follows a successful exit only.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && parent.Err() == nil {
			return "", ErrTimeout
		}

		return "", fmt.Errorf("%w", err)
	}

	return strings.TrimSpace(string(out)), nil
}

var (
	committed = regexp.MustCompile(`glpat-|glrt-|gldt-|ghp_|github_pat_|sk-ant-|xox[abp]-|ctx7sk-|` +
		`-----BEGIN [A-Z ]*PRIVATE KEY|AKIA[0-9A-Z]{16}|password\s*=\s*\S`)
	token = regexp.MustCompile(`(?i:\bbearer)\s+[A-Za-z0-9._~+/=-]{8,}|\beyJ[A-Za-z0-9_-]{8,}`)

	// whole matches are replaced; keepPrefix matches keep their group 1.
	wholeMatch = regexp.MustCompile(`(?:glpat-|glrt-|gldt-|ghp_|github_pat_|sk-ant-|xox[abp]-|ctx7sk-)[A-Za-z0-9_-]*` +
		`|AKIA[0-9A-Z]{16}` +
		`|(?s:-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z))` +
		`|\beyJ[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)*`)
	keepPrefix = regexp.MustCompile(`((?i:password)[ \t]*=[ \t]*)\S+|((?i:\bbearer)\s+)[A-Za-z0-9._~+/=-]{8,}`)
)

// Has reports whether line holds a secret that does not belong in a committed file.
func Has(line []byte) bool { return committed.Match(line) }

// Looks reports whether text holds a secret on any line, a Bearer token or a JWT too.
func Looks(text string) bool { return committed.MatchString(text) || token.MatchString(text) }

// Redact replaces each secret in text with Redacted and leaves the rest as it was.
func Redact(text string) string {
	text = wholeMatch.ReplaceAllString(text, Redacted)

	return keepPrefix.ReplaceAllString(text, "${1}${2}"+Redacted)
}

// Mask is Redacted when Looks holds for text, else text.
func Mask(text string) string {
	if Looks(text) {
		return Redacted
	}

	return text
}
