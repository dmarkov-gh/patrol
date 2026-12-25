package patrol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/session"
)

// StateDir is patrol's state dir, outside the repos a sandboxed session may write; it is not created.
func StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("state dir: %w", err)
	}

	return filepath.Join(home, ".local", "state", "patrol"), nil
}

// InboxDir is where only the user's own tools and `patrol send` can drop commands.
func InboxDir() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("inbox: %w", err)
	}

	dir := filepath.Join(state, "inbox")

	if err = os.MkdirAll(dir, 0o700); err != nil {
		return dir, fmt.Errorf("make inbox dir: %w", err)
	}

	return dir, nil
}

// JiraSocket is where the running patrol answers the CLI's Jira reads.
func JiraSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("jira socket: %w", err)
	}

	return filepath.Join(state, "jira.sock"), nil
}

// DBSocket is where the running patrol answers `patrol db`.
func DBSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("db socket: %w", err)
	}

	return filepath.Join(state, "db.sock"), nil
}

// RuntimeSocket is where the running patrol answers the CLI's runtime read.
func RuntimeSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("runtime socket: %w", err)
	}

	return filepath.Join(state, "runtime.sock"), nil
}

// ActSocket is where the running patrol carries out an agent chat's answer.
func ActSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("act socket: %w", err)
	}

	return filepath.Join(state, "act.sock"), nil
}

// ViewSocket is where the running patrol mints a chat's URL of the read-only page view.
func ViewSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("view socket: %w", err)
	}

	return filepath.Join(state, "view.sock"), nil
}

// LandedSocket is where the running patrol serves an expert call the pages of a landed issue.
func LandedSocket() (string, error) {
	state, err := StateDir()
	if err != nil {
		return "", fmt.Errorf("landed socket: %w", err)
	}

	return filepath.Join(state, "landed.sock"), nil
}

// Send drops a command for the running patrol into its inbox, for tools that cannot type into its terminal.
func Send(line string) error {
	if f := strings.Fields(line); len(f) > 0 && os.Getenv(session.Env) != "" &&
		slices.Contains([]string{dispatch.CmdStop, dispatch.CmdQuit, dispatch.CmdReload, dispatch.CmdReset}, f[0]) {
		return fmt.Errorf("a patrol session does not %s patrol; ask the user", f[0])
	}

	dir, err := InboxDir()
	if err != nil {
		return err
	}

	file := filepath.Join(dir, strconv.FormatInt(time.Now().UnixNano(), 10)+".cmd")

	err = os.WriteFile(file+".tmp", []byte(line+"\n"), 0o600)
	if err == nil {
		err = os.Rename(file+".tmp", file)
	}

	if err != nil {
		return fmt.Errorf("inbox: %w", err)
	}

	return nil
}

// inboxCommands are what a file in the inbox may run; release, verdict and purge commands are not.
func inboxCommands() []string {
	return []string{
		dispatch.CmdStart, dispatch.CmdChat, dispatch.CmdRefresh, dispatch.CmdHome, dispatch.CmdCard,
		dispatch.CmdFocus, dispatch.CmdConsole, dispatch.CmdBridge, dispatch.CmdShow, dispatch.CmdBrowse,
		dispatch.CmdPanel, dispatch.CmdSeen, dispatch.CmdPark, dispatch.CmdResume,
		dispatch.CmdReload, dispatch.CmdStop, dispatch.CmdTaskResume, dispatch.CmdQuit, dispatch.CmdAgentChat, dispatch.CmdReset,
		dispatch.CmdDump, dispatch.CmdFeature, dispatch.CmdProfileCapture,
	}
}

// Inbox runs the commands Send dropped, as the terminal would, until ctx ends.
func (p *Patrol) Inbox(ctx context.Context) {
	dir, err := InboxDir()
	if err != nil {
		p.board.Failf(ctx, "inbox", "inbox: %v", err)

		return
	}

	p.recoverTaken(ctx, dir)

	tick := time.NewTicker(p.cfg.InboxEvery)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}

		files, _ := filepath.Glob(filepath.Join(dir, "*.cmd"))
		sort.Strings(files)

		for _, f := range files {
			p.runInboxFile(ctx, f)
		}
	}
}

// runInboxFile renames f to .taken, runs its command and only then removes it.
func (p *Patrol) runInboxFile(ctx context.Context, f string) {
	taken := strings.TrimSuffix(f, ".cmd") + ".taken"

	if os.Rename(f, taken) != nil {
		return
	}

	defer os.Remove(taken)

	data, err := os.ReadFile(taken)
	if err != nil {
		return
	}

	cmd, arg, _ := strings.Cut(strings.TrimSpace(string(data)), " ")
	arg = strings.TrimSpace(arg)
	p.board.Sayf("inbox: %s %s", cmd, arg)
	p.board.Input()

	switch {
	case !slices.Contains(inboxCommands(), cmd):
		p.board.Failf(ctx, "inbox:"+cmd, "inbox: %s only from the terminal or the sidebar", cmd)
	case !exclusive(cmd, arg):
		p.background(ctx, cmd, arg)
	default:
		p.startExclusive(ctx, cmd, arg)
	}
}

// recoverTaken reports each command a crash left taken but unfinished in dir and removes it; it is not run again,
// as a repeated reload, stop or quit would loop.
func (p *Patrol) recoverTaken(ctx context.Context, dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.taken"))
	sort.Strings(files)

	for _, f := range files {
		data, _ := os.ReadFile(f)
		p.board.Failf(ctx, "inbox:taken", "inbox: command lost before it finished: %s", strings.TrimSpace(string(data)))

		_ = os.Remove(f)
	}
}
