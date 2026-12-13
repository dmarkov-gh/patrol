package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/devkube"
	"patrol/internal/proc"
)

// devkubeOwned resolves the task's worktree w and refuses a caller whose lease does not hold the worktree's namespace.
func devkubeOwned(k *Ctx, w string) (*app.App, *devkubeLease, error) {
	a, err := devkubeApp(k)
	if err != nil {
		return nil, nil, err
	}

	resolved, err := devkubeWorktree(k.Context, a, w)
	if err != nil {
		return nil, nil, err
	}

	lease, err := newDevkubeLease(k.Context, a, k.caller(), resolved)
	if err != nil {
		return nil, nil, err
	}

	if oerr := lease.own(k.Context); oerr != nil {
		return nil, nil, oerr
	}

	return a, lease, nil
}

// DevkubeWait is `devkube wait`.
type DevkubeWait struct {
	W   string `arg:"" help:"the task's worktree"`
	Svc string `arg:"" optional:"" help:"a deployment; all of them when absent"`
}

// devkubeDeployMarker is the file an up or deploy of the resolved worktree holds while it runs.
func devkubeDeployMarker(a *app.App, resolved string) string {
	sum := sha256.Sum256([]byte(resolved))

	return filepath.Join(a.Paths.Run, "devkube-deploy", hex.EncodeToString(sum[:8])+".pid")
}

// writeDeployMarker writes this process's pid to path; remove deletes it.
func writeDeployMarker(path string) (remove func(), err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("deploy marker: %w", err)
	}

	if err = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return nil, fmt.Errorf("deploy marker: %w", err)
	}

	return func() { _ = os.Remove(path) }, nil
}

var errDeployWait = errors.New("the running deploy did not end")

// deployRunning reads the marker: true while its file exists and its pid is alive; a stale or unreadable one is removed.
func deployRunning(marker string) bool {
	data, err := os.ReadFile(marker)
	if err != nil {
		return false
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err == nil && pid > 0 && !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}

	_ = os.Remove(marker)

	return false
}

// waitDeployDone waits while the marker is there and its pid lives, up to limit.
func waitDeployDone(ctx context.Context, marker string, poll, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	tick := time.NewTicker(poll)
	defer tick.Stop()

	for deployRunning(marker) {
		select {
		case <-ctx.Done():
			return exitError{fmt.Errorf("%w within %s: %w", errDeployWait, limit, ctx.Err()), 1}
		case <-tick.C:
		}
	}

	return nil
}

var errNoDeployment = errors.New("the deployment did not appear")

// waitDeployment calls exists every poll until it reports true, up to limit.
func waitDeployment(
	ctx context.Context, svc string, exists func(context.Context) (bool, error), poll, limit time.Duration,
) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	tick := time.NewTicker(poll)
	defer tick.Stop()

	for {
		found, err := exists(ctx)
		if found {
			return nil
		}

		if err != nil && ctx.Err() == nil {
			return err
		}

		select {
		case <-ctx.Done():
			return exitError{fmt.Errorf("%w: deploy/%s within %s: %w", errNoDeployment, svc, limit, ctx.Err()), 1}
		case <-tick.C:
		}
	}
}

// Run waits for the worktree's running up or deploy, for SVC to appear when given, then for the rollout.
func (c *DevkubeWait) Run(k *Ctx) error {
	a, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	resolved, err := devkubeWorktree(k.Context, a, c.W)
	if err != nil {
		return err
	}

	marker := devkubeDeployMarker(a, resolved)

	if werr := waitDeployDone(k.Context, marker, uiReadyPoll, a.Devkube.UIReady()); werr != nil {
		return werr
	}

	if c.Svc != "" {
		get, gerr := devkube.ExistsArgv(lease.claim.Context, lease.claim.Namespace, c.Svc)
		if gerr != nil {
			return exitError{gerr, exitUsage}
		}

		exists := func(ctx context.Context) (bool, error) {
			out, oerr := proc.Output(ctx, get[0], get[1:]...)

			return strings.TrimSpace(string(out)) != "", oerr
		}

		if werr := waitDeployment(k.Context, c.Svc, exists, uiReadyPoll, a.Devkube.UIReady()); werr != nil {
			return werr
		}

		// The deploy that created SVC may have written its marker during the poll.
		if werr := waitDeployDone(k.Context, marker, uiReadyPoll, a.Devkube.UIReady()); werr != nil {
			return werr
		}
	}

	argv, err := devkube.WaitArgv(lease.claim.Context, lease.claim.Namespace, c.Svc)
	if err != nil {
		return exitError{err, exitUsage}
	}

	return devkubeRun(k.Context, argv)
}

// DevkubeLogs is `devkube logs`.
type DevkubeLogs struct {
	W     string `arg:"" help:"the task's worktree"`
	Svc   string `arg:"" help:"a deployment, or a job with --job"`
	Job   bool   `help:"read the logs of job SVC instead of a deployment"`
	Since string `placeholder:"5m" help:"how far back to read: a number and s, m or h"`
	Tail  int    `placeholder:"200" help:"the last lines to show, at most 2000"`
}

// Run prints the log lines.
func (c *DevkubeLogs) Run(k *Ctx) error {
	_, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	argv, err := devkube.LogsArgv(lease.claim.Context, lease.claim.Namespace, c.Svc, c.Since, c.Tail, c.Job)
	if err != nil {
		return exitError{err, exitUsage}
	}

	return devkubeRun(k.Context, argv)
}

// DevkubeForward is `devkube forward`.
type DevkubeForward struct {
	W     string `arg:"" help:"the task's worktree"`
	Svc   string `arg:"" help:"a Kubernetes service"`
	Ports []int  `arg:"" help:"the service's ports to forward"`
}

// Run forwards the ports to free localhost ports of kind.devkube.ports and stays attached.
func (c *DevkubeForward) Run(k *Ctx) error {
	a, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	local, err := a.Devkube.FreePorts(k.Context, len(c.Ports))
	if err != nil {
		return exitError{err, exitUsage}
	}

	argv, err := devkube.ForwardArgv(lease.claim.Context, lease.claim.Namespace, c.Svc, local, c.Ports)
	if err != nil {
		return exitError{err, exitUsage}
	}

	for i := range local {
		fmt.Fprintf(os.Stdout, "localhost:%d -> svc/%s:%d\n", local[i], c.Svc, c.Ports[i])
	}

	return keepForward(k.Context, func(ctx context.Context) error { return devkubeRun(ctx, argv) }, forwardMinUp, forwardPause)
}

const (
	forwardMinUp = 2 * time.Second
	forwardPause = time.Second
)

var errForwardExit = errors.New("port-forward exited at once")

// keepForward reruns run after each exit until ctx ends; an exit sooner than minUp returns its error.
func keepForward(ctx context.Context, run func(context.Context) error, minUp, pause time.Duration) error {
	for {
		start := time.Now()
		err := run(ctx)

		if ctx.Err() != nil {
			return err
		}

		if time.Since(start) < minUp {
			if err == nil {
				err = errForwardExit
			}

			return err
		}

		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

// DevkubeSQL is `devkube sql`.
type DevkubeSQL struct {
	W      string        `arg:"" help:"the task's worktree"`
	Deploy string        `arg:"" help:"the postgres deployment"`
	SQL    string        `arg:"" optional:"" name:"sql" help:"one SELECT, or with --write any SQL; read-only takes no comment, second statement or backslash command"`
	File   string        `name:"file" help:"a script file under the worktree instead of sql, for a text with quotes or several lines: one SELECT, or with --write any SQL, $ included"`
	DB     string        `short:"d" help:"the database; by default the deployment's name without -postgres, else postgres"`
	User   string        `short:"U" help:"the database user; by default the deployment's name without -postgres, else postgres"`
	Write  bool          `help:"run any SQL, several statements included, committed in one transaction on the leased namespace's database; no psql backslash commands"`
	Wait   time.Duration `name:"wait" placeholder:"5m" help:"read-only: repeat the SELECT every 2s until it returns a row (put the condition in WHERE or HAVING; a bare count(*) always returns one), at most this long, up to 9m; exit 1 when none came; set the Bash call's timeout above it"`
}

// Run runs one SELECT in a read-only transaction and prints the rows; with --write it commits any SQL, from sql or --file.
func (c *DevkubeSQL) Run(k *Ctx) error {
	script, err := c.checkInput()
	if err != nil {
		return exitError{err, exitUsage}
	}

	_, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	sql := c.SQL

	if c.File != "" {
		script, err = readSQLFile(lease.claim.Worktree, c.File, c.Write)
		if err != nil {
			return exitError{err, exitUsage}
		}

		sql = script
	}

	db, user := c.dbUser()

	argv, err := devkube.SQLArgv(lease.claim.Context, lease.claim.Namespace, c.Deploy, db, user, script, c.Write)
	if err != nil {
		return exitError{err, exitUsage}
	}

	if c.Wait > 0 {
		return c.poll(k.Context, argv, sql)
	}

	var stdin io.Reader
	if !c.Write {
		stdin = strings.NewReader(devkube.SQLInput(sql))
	}

	return runStreamed(k.Context, argv, stdin, "psql in "+c.Deploy)
}

// runStreamed runs argv with its output streamed; the command's exit code is kept, any other failure is wrapped with what.
func runStreamed(ctx context.Context, argv []string, stdin io.Reader, what string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, os.Stdout, os.Stderr

	err := cmd.Run()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitError{err, max(ee.ExitCode(), 1)}
	}

	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}

	return nil
}

// DevkubeExec is `devkube exec`.
type DevkubeExec struct {
	W   string   `arg:"" help:"the task's worktree"`
	Svc string   `arg:"" help:"a deployment of the worktree's namespace"`
	Cmd []string `arg:"" passthrough:"" help:"the command and its words, run without a shell"`

	File string `name:"file" help:"a script under the worktree fed to CMD's stdin"`
}

// Run runs the command in a pod of the deployment and exits with its code.
func (c *DevkubeExec) Run(k *Ctx) error {
	_, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	var stdin io.Reader

	if c.File != "" {
		text, rerr := readInside(lease.claim.Worktree, c.File)
		if rerr != nil {
			return exitError{rerr, exitUsage}
		}

		stdin = strings.NewReader(text)
	}

	argv, err := devkube.ExecArgv(lease.claim.Context, lease.claim.Namespace, c.Svc, c.Cmd, stdin != nil)
	if err != nil {
		return exitError{err, exitUsage}
	}

	return runStreamed(k.Context, argv, stdin, "exec in "+c.Svc)
}

// DevkubeRedis is `devkube redis`.
type DevkubeRedis struct {
	W      string   `arg:"" help:"the task's worktree"`
	Deploy string   `arg:"" help:"the redis deployment of the worktree's namespace"`
	Cmd    []string `arg:"" passthrough:"" help:"the redis-cli command and its words"`
}

// Run runs redis-cli with the command in the deployment and exits with its code.
func (c *DevkubeRedis) Run(k *Ctx) error {
	_, lease, err := devkubeOwned(k, c.W)
	if err != nil {
		return err
	}

	argv, err := devkube.RedisArgv(lease.claim.Context, lease.claim.Namespace, c.Deploy, c.Cmd)
	if err != nil {
		return exitError{err, exitUsage}
	}

	return runStreamed(k.Context, argv, nil, "redis in "+c.Deploy)
}

// sqlPoll is the pause between the runs of a `devkube sql --wait`.
const sqlPoll = 2 * time.Second

// maxWait is the longest `devkube sql --wait`.
const maxWait = 9 * time.Minute

var errNoRow = errors.New("no row came")

// poll runs the SELECT until it returns a row, printing the last output; psql's own failure ends it at once.
func (c *DevkubeSQL) poll(ctx context.Context, argv []string, sql string) error {
	run := func(ctx context.Context) ([]byte, error) {
		var out bytes.Buffer

		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(devkube.SQLInput(sql)), &out, os.Stderr

		err := cmd.Run()

		return out.Bytes(), err
	}

	out, err := pollSQL(ctx, run, sqlPoll, c.Wait)
	_, _ = os.Stdout.Write(out)

	if errors.Is(err, errNoRow) {
		return exitError{fmt.Errorf("%w within %s", err, c.Wait), 1}
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitError{err, max(ee.ExitCode(), 1)}
	}

	if err != nil {
		return fmt.Errorf("psql in %s: %w", c.Deploy, err)
	}

	return nil
}

// pollSQL runs the query every poll until its output holds a row, more than the header line, or limit passes; it returns
// the last output, with errNoRow on expiry and a run's own error at once.
func pollSQL(ctx context.Context, run func(context.Context) ([]byte, error), poll, limit time.Duration) ([]byte, error) {
	deadline := time.Now().Add(limit)

	for {
		out, err := run(ctx)
		if err != nil {
			return out, err
		}

		if bytes.Count(out, []byte("\n")) > 1 {
			return out, nil
		}

		if !time.Now().Add(poll).Before(deadline) {
			return out, errNoRow
		}

		select {
		case <-ctx.Done():
			return out, fmt.Errorf("wait: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
}

// dbUser is the database and user of the command, each by default the deployment's name without -postgres.
func (c *DevkubeSQL) dbUser() (db, user string) {
	db, user = c.DB, c.User
	if db == "" {
		db = devkube.DBDefault(c.Deploy)
	}

	if user == "" {
		user = devkube.DBDefault(c.Deploy)
	}

	return db, user
}

// checkInput vets the flags and an inline text and returns the write script, empty for --file or read-only.
func (c *DevkubeSQL) checkInput() (string, error) {
	if err := c.checkFlags(); err != nil {
		return "", err
	}

	if c.File != "" {
		return "", nil
	}

	if c.Write {
		return c.SQL, devkube.CheckScript(c.SQL)
	}

	return "", devkube.CheckSQL(c.SQL)
}

// checkFlags vets the combination of --wait, --write, --file and the inline text.
func (c *DevkubeSQL) checkFlags() error {
	switch {
	case c.Wait < 0 || c.Wait > maxWait:
		return fmt.Errorf("%w: --wait is between 0 and %s", devkube.ErrArg, maxWait)
	case c.Wait > 0 && c.Write:
		return fmt.Errorf("%w: --wait is for a read-only SELECT, not --write", devkube.ErrArg)
	case c.File != "" && c.SQL != "":
		return fmt.Errorf("%w: --file and sql are exclusive", devkube.ErrArg)
	case c.File == "" && c.SQL == "" && !c.Write:
		return fmt.Errorf("%w: sql is required", devkube.ErrArg)
	}

	return nil
}

// readSQLFile reads the script file path of worktree w; without write it must also be one read-only statement.
func readSQLFile(w, path string, write bool) (string, error) {
	text, err := readScript(w, path)
	if err != nil || write {
		return text, err
	}

	return text, devkube.CheckSQL(text)
}

// readScript is readInside for an SQL script.
func readScript(w, path string) (string, error) {
	text, err := readInside(w, path)
	if err != nil {
		return "", err
	}

	return text, devkube.CheckScript(text)
}

// readInside reads the file path, which must resolve inside the worktree w.
func readInside(w, path string) (string, error) {
	root, err := filepath.EvalSymlinks(w)
	if err != nil {
		return "", fmt.Errorf("%w: worktree %s: %w", devkube.ErrArg, w, err)
	}

	file, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("%w: --file %s: %w", devkube.ErrArg, path, err)
	}

	if rel, rerr := filepath.Rel(root, file); rerr != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: --file %s is outside the worktree", devkube.ErrArg, path)
	}

	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("%w: --file %s: %w", devkube.ErrArg, path, err)
	}

	return string(b), nil
}

// DevkubeQuery is `devkube query`.
type DevkubeQuery struct {
	Name string   `arg:"" help:"a name of config kind.devkube.queries"`
	Args []string `arg:"" optional:"" help:"the query's values, each a lower-case word"`
}

// Run runs the configured query through the database gateway, as argv without a shell, from the patrol root.
func (c *DevkubeQuery) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	service, sql, err := a.Devkube.Query(c.Name, c.Args)
	if err != nil {
		return exitError{err, exitUsage}
	}

	if a.Gate.DBGateway == "" {
		return exitError{fmt.Errorf("%w: security.gate.db_gateway is empty", devkube.ErrArg), exitUsage}
	}

	cmd := exec.CommandContext(k.Context, filepath.Join(a.Paths.Root, a.Gate.DBGateway), service, sql)
	cmd.Dir, cmd.Stdout, cmd.Stderr = a.Paths.Root, os.Stdout, os.Stderr

	err = cmd.Run()
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitError{err, max(ee.ExitCode(), 1)}
	}

	if err != nil {
		return fmt.Errorf("query %s: %w", c.Name, err)
	}

	return nil
}
