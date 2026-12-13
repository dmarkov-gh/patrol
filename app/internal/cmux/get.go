package cmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrGetRefused matches a Get call outside the allowlist.
var ErrGetRefused = errors.New("cmux get refused")

const (
	getEventsMax  = 50
	verbRPC       = "rpc"
	verbEvents    = "events"
	flagLimit     = "--limit"
	flagAfter     = "--after"
	flagWorkspace = "--workspace"
	noParams      = "{}"
)

// The allowlist: every read Get runs, as data.

func getRPCMethods() []string {
	return []string{"extension.sidebar.snapshot", "workspace.list", "system.identify", "pane.list"}
}

// getReadVerbs take only getSelectors, each with a value.
func getReadVerbs() [][]string {
	return [][]string{
		{"tree"}, {"list-workspaces"}, {"list-panes"}, {"list-pane-surfaces"}, {"list-panels"},
		{"sidebar-state"}, {"list-status"}, {"workspace", "status"}, {"identify"}, {"capabilities"},
	}
}

func getSelectors() []string { return []string{flagWorkspace, "--window"} }

// getAllowed names the whole allowlist for a refusal.
func getAllowed() string {
	verbs := make([]string, 0, len(getReadVerbs()))
	for _, v := range getReadVerbs() {
		verbs = append(verbs, strings.Join(v, " "))
	}

	return fmt.Sprintf("rpc methods (no params): %s; reads (flags %s): %s; events (flags %s N with N <= %d, %s SEQ)",
		strings.Join(getRPCMethods(), ", "), strings.Join(getSelectors(), ", "), strings.Join(verbs, ", "),
		flagLimit, getEventsMax, flagAfter)
}

func refuse(format string, a ...any) error {
	return fmt.Errorf("%w: %s; allowed: %s", ErrGetRefused, fmt.Sprintf(format, a...), getAllowed())
}

// Get runs one allowlisted read-only cmux call and returns its reply; anything else is ErrGetRefused.
func Get(ctx context.Context, what string, args []string) ([]byte, error) {
	reply, err := get(ctx, what, args, From(ctx).limits().EventsTimeout)
	if err != nil {
		return nil, err
	}

	return redactKeys(reply), nil
}

// keyParam matches a one-time `k` query value in a URL, plain or JSON-escaped `&`.
var keyParam = regexp.MustCompile(`(\?|&|\\u0026)k=[0-9a-fA-F]+`)

// redactKeys replaces the value of a `k` URL parameter with `-`, so a session never reads a live page key.
func redactKeys(reply []byte) []byte {
	return keyParam.ReplaceAll(reply, []byte("${1}k=-"))
}

func get(ctx context.Context, what string, args []string, timeout time.Duration) ([]byte, error) {
	words := slices.Concat(strings.Fields(what), args)
	if len(words) == 0 {
		return nil, refuse("no call named")
	}

	switch {
	case words[0] == verbRPC || slices.Contains(getRPCMethods(), words[0]):
		return getRPC(ctx, words)
	case words[0] == verbEvents:
		argv, err := eventsArgs(words[1:])
		if err != nil {
			return nil, err
		}

		return eventsRead(ctx, argv, timeout)
	}

	for _, verb := range getReadVerbs() {
		if len(words) < len(verb) || !slices.Equal(words[:len(verb)], verb) {
			continue
		}

		flags, err := getFlags(words[len(verb):], getSelectors()...)
		if err != nil {
			return nil, err
		}

		return run(ctx, slices.Concat(verb, flags)...)
	}

	return nil, refuse("%q is not allowed", strings.Join(words, " "))
}

// Shot saves a capture of cmux's frontmost window, the sidebar included, to out: the one capture verb patrol runs.
func Shot(ctx context.Context, out string) error {
	_, err := run(ctx, "shot", "--out", out)

	return err
}

// getRPC runs a listed method, named bare or after `rpc`, with {} or no params.
func getRPC(ctx context.Context, words []string) ([]byte, error) {
	if words[0] == verbRPC {
		words = words[1:]
		if len(words) == 0 {
			return nil, refuse("rpc without a method")
		}
	}

	if !slices.Contains(getRPCMethods(), words[0]) {
		return nil, refuse("rpc method %q is not allowed", words[0])
	}

	if len(words) > 2 || len(words) == 2 && words[1] != noParams {
		return nil, refuse("%s takes no params", words[0])
	}

	return run(ctx, verbRPC, words[0], noParams)
}

// getFlags checks args are each of the named flags at most once, with a value that is no flag, and returns them.
func getFlags(args []string, names ...string) ([]string, error) {
	var seen []string

	for i := 0; i < len(args); i += 2 {
		name := args[i]
		if !slices.Contains(names, name) || slices.Contains(seen, name) {
			return nil, refuse("flag %q is not allowed", name)
		}

		if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
			return nil, refuse("flag %s needs a value", name)
		}

		seen = append(seen, name)
	}

	return args, nil
}

// eventsArgs builds the events argv: --no-ack and --no-heartbeat always, --limit 1..50 and --after SEQ as given.
func eventsArgs(args []string) ([]string, error) {
	flags, err := getFlags(args, flagLimit, flagAfter)
	if err != nil {
		return nil, err
	}

	for i := 0; i < len(flags); i += 2 {
		n, err := strconv.Atoi(flags[i+1])

		switch {
		case err != nil || n < 0 || strconv.Itoa(n) != flags[i+1]:
			return nil, refuse("%s needs a number, got %q", flags[i], flags[i+1])
		case flags[i] == flagLimit && (n < 1 || n > getEventsMax):
			return nil, refuse("%s %d is outside 1..%d", flagLimit, n, getEventsMax)
		}
	}

	return append([]string{verbEvents, "--no-ack", "--no-heartbeat"}, flags...), nil
}

// eventsRead runs cmux for the timeout and returns what it printed by then.
func eventsRead(ctx context.Context, argv []string, timeout time.Duration) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	err := guardCLI(ctx)
	if err != nil {
		return nil, err
	}

	var out, stderr bytes.Buffer

	cmd := exec.CommandContext(tctx, binary(ctx), argv...)

	cmd.Env = cliEnv()
	cmd.WaitDelay = time.Second
	cmd.Stdout = &out
	cmd.Stderr = &stderr

	err = cmd.Run()
	if err == nil {
		return out.Bytes(), nil
	}

	if ctx.Err() != nil {
		return nil, fmt.Errorf("cmux events: %w", ctx.Err())
	}

	if tctx.Err() != nil {
		return out.Bytes(), nil
	}

	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, fmt.Errorf("cmux events: %s", msg)
	}

	return nil, fmt.Errorf("cmux events: %w", err)
}
