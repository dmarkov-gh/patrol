package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/checks"
	"patrol/internal/clusters"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/tracker"
)

const (
	verbUp     = "up"
	verbDeploy = "deploy"
	verbDown   = "down"
)

// DevkubeCmd runs the host steps of /devkube from validated arguments: argv without a shell, output streamed.
type DevkubeCmd struct {
	Up       DevkubeUp       `cmd:"" write:"" help:"make kind.devkube.makefile.up of a task's worktree W, output streamed; without --tools or --full the values file of the repo's Makefile/.env applies"`
	Deploy   DevkubeDeploy   `cmd:"" write:"" help:"make kind.devkube.makefile.deploy of a task's worktree W, output streamed; without --tools or --full the lease's flag from up applies, else the values file of the repo's Makefile/.env; a failed migrations job is removed and the deploy retried once"`
	Down     DevkubeDown     `cmd:"" write:"" help:"make kind.devkube.makefile.down of a task's worktree W, output streamed; without --tools or --full the values file of the repo's Makefile/.env applies"`
	Status   DevkubeStatus   `cmd:"" help:"the held devkube namespaces and the tasks waiting for each"`
	KindLoad DevkubeKindLoad `cmd:"" write:"" name:"kind-load" help:"loads a local docker image into the kind cluster of the first kind-* gate context"`
	HTTP     DevkubeHTTP     `cmd:"" name:"http" help:"request to localhost:PORT, one of kind.devkube.ports (18080-18099); prints the status line, the response headers, an empty line, then the body; with --parallel or --requests, the count per status instead"`
	GRPC     DevkubeGRPC     `cmd:"" name:"grpc" help:"buf curl by reflection to localhost:PORT; JSON may not start with @"`
	Wait     DevkubeWait     `cmd:"" name:"wait" help:"waits for the worktree's running up or deploy to end, then for deployment SVC of the worktree's namespace to appear and be rolled out, else until all are available"`
	Logs     DevkubeLogs     `cmd:"" name:"logs" help:"the last log lines of deployment SVC, or with --job of job SVC, of the worktree's namespace"`
	Forward  DevkubeForward  `cmd:"" name:"forward" help:"forwards the ports of Kubernetes service SVC to free localhost ports of kind.devkube.ports; prints them, stays attached and restarts on the same ports after an exit"`
	SQL      DevkubeSQL      `cmd:"" name:"sql" help:"one SELECT, from sql or --file, or with --write one INSERT, UPDATE or DELETE, on the postgres deployment DEPLOY of the worktree's namespace"`
	Exec     DevkubeExec     `cmd:"" name:"exec" help:"runs CMD, its own --flag words included, without a shell in a pod of deployment SVC of the worktree's namespace; --file FILE, a script under the worktree, feeds its stdin; kind- leases only; exits with CMD's code"`
	Redis    DevkubeRedis    `cmd:"" name:"redis" help:"runs redis-cli CMD in redis deployment DEPLOY of the worktree's namespace; kind- leases only; flushall, flushdb, config, shutdown and other destructive or blocking commands are refused"`
	Query    DevkubeQuery    `cmd:"" name:"query" help:"a read-only query from config kind.devkube.queries on its target of the db section, by name and values; no worktree, no lease; the SQL, target and service are the config's"`
	UIUp     DevkubeUIUp     `cmd:"" write:"" name:"ui-up" help:"builds and loads the stub image of a UI part's worktree W and starts its watch build, for a test step on a devkube host (config kind.devkube.hosts); for a part with a released UI, W is the part's worktree and that UI is built; waits for the first build"`
}

// devkubeApp is the app, once the devkube check passed.
func devkubeApp(k *Ctx) (*app.App, error) {
	a, err := k.App()
	if err != nil {
		return nil, err
	}

	return a, a.Checks.Gate(k.Context, a.Log, checks.Devkube)
}

// DevkubeUp is `devkube up`.
type DevkubeUp struct {
	W     string   `arg:"" help:"the task's worktree"`
	Tools bool     `help:"deploys with the values file kind.devkube.values"`
	Full  bool     `help:"deploys with the values file kind.devkube.full; not with --tools"`
	Set   []string `sep:"none" placeholder:"K=V" help:"adds to the repo's default chart install args; repeat for more"`
}

// Run recreates the devkube.
func (c *DevkubeUp) Run(k *Ctx) error {
	return devkubeMakeRun(k, verbUp, c.W, makeFlags(c.Tools, c.Full, nil, c.Set))
}

// makeFlags are the flags in the form devkube.Make reads.
func makeFlags(tools, full bool, extra, sets []string) []string {
	var args []string

	if tools {
		args = append(args, "--tools")
	}

	if full {
		args = append(args, "--full")
	}

	args = append(args, extra...)

	for _, s := range sets {
		args = append(args, "--set", s)
	}

	return args
}

// DevkubeDeploy is `devkube deploy`.
type DevkubeDeploy struct {
	W        string   `arg:"" help:"the task's worktree"`
	Tools    bool     `help:"deploys with the values file kind.devkube.values"`
	Full     bool     `help:"deploys with the values file kind.devkube.full; not with --tools"`
	HostPath bool     `name:"host-path" help:"sets the variable kind.devkube.makefile.host_path to true"`
	Vars     bool     `help:"passes the make variables kind.devkube.vars sets for the worktree's repo"`
	Set      []string `sep:"none" placeholder:"K=V" help:"adds to the repo's default chart deploy args; repeat for more"`
}

// Run deploys to the devkube.
func (c *DevkubeDeploy) Run(k *Ctx) error {
	var extra []string
	if c.HostPath {
		extra = append(extra, "--host-path")
	}

	if c.Vars {
		extra = append(extra, flagVarsValue)
	}

	return devkubeMakeRun(k, verbDeploy, c.W, makeFlags(c.Tools, c.Full, extra, c.Set))
}

// DevkubeDown is `devkube down`.
type DevkubeDown struct {
	W     string `arg:"" help:"the task's worktree"`
	Tools bool   `help:"deploys with the values file kind.devkube.values"`
	Full  bool   `help:"deploys with the values file kind.devkube.full; not with --tools"`
}

// Run tears the devkube down.
func (c *DevkubeDown) Run(k *Ctx) error {
	return devkubeMakeRun(k, verbDown, c.W, makeFlags(c.Tools, c.Full, nil, nil))
}

// markAndAdmit marks the worktree's deploy as running, then admits the build; release undoes both.
func markAndAdmit(a *app.App, resolved string) (release func(), err error) {
	unmark, err := writeDeployMarker(devkubeDeployMarker(a, resolved))
	if err != nil {
		return nil, err
	}

	rel, err := admitBuild(a)
	if err != nil {
		unmark()

		return nil, err
	}

	return func() { rel(); unmark() }, nil
}

func devkubeMakeRun(k *Ctx, verb, w string, flags []string) error {
	a, err := devkubeApp(k)
	if err != nil {
		return err
	}

	resolved, err := devkubeWorktree(k.Context, a, w)
	if err != nil {
		return err
	}

	if verb != verbDown {
		release, derr := markAndAdmit(a, resolved)
		if derr != nil {
			return derr
		}
		defer release()
	}

	if done, derr := chatHostDown(k, a, resolved, verb, flags); done || derr != nil {
		return derr
	}

	argv, lease, err := devkubePrepare(k, a, resolved, verb, flags)
	if err != nil {
		return err
	}

	if werr := powerWaitDevkube(k.Context, a); werr != nil {
		return werr
	}

	if runErr := devkubeRunVerb(k.Context, verb, lease, argv); runErr != nil {
		return runErr
	}

	devkubeLog(k.Context, a, k.caller(), verb, resolved)

	return lease.after(k.Context, verb, flags)
}

// devkubeRunVerb runs the verb's make; a deploy goes through deployRetry.
func devkubeRunVerb(ctx context.Context, verb string, lease *devkubeLease, argv []string) error {
	run := func() error { return devkubeRun(ctx, argv) }
	if verb != verbDeploy {
		return run()
	}

	return deployRetry(ctx, lease.claim.Context, lease.claim.Namespace, lease.recheckedRuns(ctx, run),
		deployKube{output: kubeOutput, attached: devkubeRun, waitFor: lease.a.Devkube.RetryWait})
}

// recheckedRuns is run, which from its second call on refuses a test step whose worktree was edited since admit.
func (l *devkubeLease) recheckedRuns(ctx context.Context, run func() error) func() error {
	ran := false

	return func() error {
		if ran && l.claim.Part != 0 {
			if err := l.unedited(ctx); err != nil {
				fmt.Fprintf(os.Stdout, kubeFailedFmt, "not deploying again", err)

				return err
			}
		}

		ran = true

		return run()
	}
}

func kubeOutput(ctx context.Context, argv []string) ([]byte, error) {
	return proc.Output(ctx, argv[0], argv[1:]...)
}

// deployKube runs the kubectl calls of deployRetry.
type deployKube struct {
	output   func(ctx context.Context, argv []string) ([]byte, error)
	attached func(ctx context.Context, argv []string) error
	waitFor  string // the deployment a retry waits for first, "" for none
}

const (
	jobLogSince   = "1h"
	jobLogTail    = 40
	kubeFailedFmt = "devkube: %s: %v\n"
)

// deployRetry runs deploy once more when it left a failed migrations job, which blocks every later deploy. A kubectl
// error is printed and never replaces deploy's.
func deployRetry(ctx context.Context, kctx, ns string, deploy func() error, kube deployKube) error {
	if left := kube.failedMigrations(ctx, kctx, ns); len(left) > 0 {
		fmt.Fprintf(os.Stdout, "deleting the failed jobs of an earlier deploy: %s\n", strings.Join(left, " "))
		kube.deleteJobs(ctx, kctx, ns, left)
	}

	runErr := deploy()
	if runErr == nil {
		return nil
	}

	failed := kube.failedMigrations(ctx, kctx, ns)
	if len(failed) == 0 {
		return runErr
	}

	fmt.Fprintf(os.Stdout, "failed jobs: %s; deleting them and deploying once more\n", strings.Join(failed, " "))
	kube.jobLogs(ctx, kctx, ns, failed)
	kube.deleteJobs(ctx, kctx, ns, failed)

	if kube.waitFor != "" {
		wait, err := devkube.WaitArgv(kctx, ns, kube.waitFor)
		if err == nil {
			err = kube.attached(ctx, wait)
		}

		if err != nil {
			fmt.Fprintf(os.Stdout, kubeFailedFmt, "wait for "+kube.waitFor, err)
		}
	}

	if runErr = deploy(); runErr != nil {
		// the chart's TTL soon removes the job, and its log with it
		kube.jobLogs(ctx, kctx, ns, kube.failedMigrations(ctx, kctx, ns))
	}

	return runErr
}

func (d deployKube) failedMigrations(ctx context.Context, kctx, ns string) []string {
	var (
		out    []byte
		failed []string
	)

	argv, err := devkube.JobsArgv(kctx, ns)
	if err == nil {
		out, err = d.output(ctx, argv)
	}

	if err == nil {
		failed, err = devkube.FailedMigrations(out)
	}

	if err != nil {
		fmt.Fprintf(os.Stdout, kubeFailedFmt, "list jobs", err)
	}

	return failed
}

func (d deployKube) jobLogs(ctx context.Context, kctx, ns string, jobs []string) {
	for _, j := range jobs {
		fmt.Fprintf(os.Stdout, "job %s log:\n", j)

		argv, err := devkube.LogsArgv(kctx, ns, j, jobLogSince, jobLogTail, true)
		if err == nil {
			err = d.attached(ctx, argv)
		}

		if err != nil {
			fmt.Fprintf(os.Stdout, kubeFailedFmt, "read the log of "+j, err)
		}
	}
}

func (d deployKube) deleteJobs(ctx context.Context, kctx, ns string, jobs []string) {
	argv, err := devkube.DeleteJobsArgv(kctx, ns, jobs)
	if err == nil {
		err = d.attached(ctx, argv)
	}

	if err != nil {
		fmt.Fprintf(os.Stdout, kubeFailedFmt, "delete jobs", err)
	}
}

// after releases the lease for down and records the --tools, --full and --set operands for up; a host lease runs --tools.
func (l *devkubeLease) after(ctx context.Context, verb string, flags []string) error {
	if l != nil && l.claim.Host != "" {
		flags = append(slices.Clone(flags), flagToolsValue)
	}

	switch verb {
	case verbDown:
		return l.release(ctx)
	case verbUp:
		return l.setHeld(ctx, slices.Contains(flags, flagToolsValue), slices.Contains(flags, "--full"), devkube.SetOperands(flags))
	}

	return nil
}

// devkubePrepare admits the caller and builds the verb's argv. A step's files may be edited, so its lease and baseline
// are checked before make reads the Makefile; the planner's arguments are checked first.
func devkubePrepare(k *Ctx, a *app.App, resolved, verb string, flags []string) (argv []string, lease *devkubeLease, err error) {
	_, step := devkubeStep(k.caller())
	key, repo := devkubeOwner(k.Context, a, resolved)
	dir := resolved

	if step, err = chatGate(k, a, resolved, verb, key, repo, step); err != nil {
		return nil, nil, err
	}

	if step {
		if lease, err = devkubeAdmit(k, a, resolved, verb); err != nil {
			return nil, nil, err
		}

		if dir, repo, flags, err = lease.hostMake(a, resolved, repo, verb, flags); err != nil {
			return nil, nil, exitError{err, exitUsage}
		}
	}

	if argv, err = devkubeMake(k.Context, a.Devkube, dir, repo, verb, flags); err != nil {
		return nil, nil, exitError{err, exitUsage}
	}

	if !step {
		if lease, err = devkubeAdmit(k, a, resolved, verb); err != nil {
			return nil, nil, err
		}
	}

	if verb != verbDeploy {
		return argv, lease, nil
	}

	if argv, err = devkubeDeployHeld(k, a, lease, argv, dir, repo, flags); err != nil {
		return nil, nil, err
	}

	return argv, lease, nil
}

// devkubeDeployHeld is the deploy's argv with the --tools or --full and the --set the namespace was brought up with;
// argv as it is when the flags already carry them.
func devkubeDeployHeld(k *Ctx, a *app.App, lease *devkubeLease, argv []string, dir, repo string, flags []string) ([]string, error) {
	tools, full, sets, err := lease.held(k.Context)
	if err != nil {
		return nil, err
	}

	with := devkube.WithHeld(verbDeploy, flags, tools, full, sets)
	if slices.Equal(with, flags) {
		return argv, nil
	}

	fmt.Fprintf(os.Stdout, "devkube %s was brought up with %s: deploying with it\n", lease.claim.Namespace,
		strings.Join(heldFlags(tools, full, sets), " "))

	if argv, err = devkubeMake(k.Context, a.Devkube, dir, repo, verbDeploy, with); err != nil {
		return nil, exitError{err, exitUsage}
	}

	return argv, nil
}

func heldFlags(tools, full bool, sets []string) []string {
	var out []string

	if tools {
		out = append(out, "--tools")
	}

	if full {
		out = append(out, "--full")
	}

	for _, s := range sets {
		out = append(out, "--set "+s)
	}

	return out
}

func devkubeAdmit(k *Ctx, a *app.App, resolved, verb string) (*devkubeLease, error) {
	lease, err := newDevkubeLease(k.Context, a, k.caller(), resolved)
	if err != nil {
		return nil, err
	}

	if aerr := lease.admit(k.Context, verb); aerr != nil {
		return nil, aerr
	}

	return lease, nil
}

// DevkubeKindLoad is `devkube kind-load`.
type DevkubeKindLoad struct {
	Image string `arg:"" help:"a local docker image"`
}

// Run loads the image.
func (c *DevkubeKindLoad) Run(k *Ctx) error {
	a, err := devkubeApp(k)
	if err != nil {
		return err
	}

	cluster, err := clusters.Name(a.Cluster, a.Gate.Contexts)
	if err != nil {
		return exitError{err, exitUsage}
	}

	argv, err := clusters.LoadArgv(a.Cluster, c.Image, cluster)
	if err != nil {
		return exitError{err, exitUsage}
	}

	release, derr := admitBuild(a)
	if derr != nil {
		return derr
	}
	defer release()

	if werr := powerWaitDevkube(k.Context, a); werr != nil {
		return werr
	}

	return devkubeRun(k.Context, argv)
}

// DevkubeHTTP is `devkube http`.
type DevkubeHTTP struct {
	Port    string   `arg:"" help:"forwarded port"`
	Path    string   `arg:"" help:"request path, starting with /"`
	Method  string   `short:"X" help:"request method"`
	Headers []string `short:"H" sep:"none" placeholder:"'K: V'" help:"request header; repeat for more"`
	Data    string   `short:"d" help:"request body, or @FILE: a .json in a task worktree, in a test step only its own"`

	ToolsAuth bool `name:"tools-auth" help:"logs in by config kind.devkube.tools_auth through the gateway on PORT and sends the session; tokens print as <redacted>"`
	Sign      bool `name:"sign" help:"sets the config kind.devkube.sign header to the HMAC-SHA256 hex of the body; the secret and signature print as <redacted>"`

	Parallel int `name:"parallel" short:"p" help:"requests in flight at once; prints the count per status instead of the response"`
	Requests int `name:"requests" short:"n" help:"total requests to send (default: --parallel); prints the count per status"`
}

// Run sends the request.
func (c *DevkubeHTTP) Run(k *Ctx) error {
	a, err := devkubeApp(k)
	if err != nil {
		return err
	}

	args := []string{c.Port, c.Path}
	if c.Method != "" {
		args = append(args, "-X", c.Method)
	}

	for _, h := range c.Headers {
		args = append(args, "-H", h)
	}

	data, err := bodyData(k, a, c.Data)
	if err != nil {
		return err
	}

	if data != "" {
		args = append(args, "-d", data)
	}

	r, err := a.Devkube.ParseHTTP(args)
	if err != nil {
		return exitError{err, exitUsage}
	}

	if aerr := c.authorize(k, a, &r); aerr != nil {
		return aerr
	}

	if c.Parallel != 0 || c.Requests != 0 {
		return c.runMany(k, &r)
	}

	return devkube.Do(k.Context, &r, os.Stdout)
}

// authorize puts on r what --sign and --tools-auth ask for.
func (c *DevkubeHTTP) authorize(k *Ctx, a *app.App, r *devkube.Request) (err error) {
	if c.Sign {
		if r.Sign, err = a.Devkube.Signing(); err != nil {
			return exitError{err, exitUsage}
		}
	}

	if !c.ToolsAuth {
		return nil
	}

	r.Auth, err = a.Devkube.ToolsSession(k.Context, c.Port, a.Paths.RunPath("devkube-auth"))
	if errors.Is(err, devkube.ErrArg) {
		return exitError{err, exitUsage}
	}

	return err
}

// bodyData is the -d value, a @FILE replaced by the file's content.
func bodyData(k *Ctx, a *app.App, data string) (string, error) {
	path, ok := strings.CutPrefix(data, "@")
	if !ok {
		return data, nil
	}

	roots, err := bodyRoots(k.Context, a, k.caller())
	if err != nil {
		return "", err
	}

	body, err := readBodyFile(k.Context, roots, path, nil)
	if err != nil {
		return "", exitError{err, exitUsage}
	}

	return body, nil
}

// bodyRoots are the worktrees a -d @FILE of the caller may come from: for a test step only its lease's, never the host.
func bodyRoots(ctx context.Context, a *app.App, who caller) ([]string, error) {
	n, ok := devkubeStep(who)
	if !ok {
		return taskWorktrees(ctx, a)
	}

	held, err := devkube.NewLeases(a.DB, a.Devkube).Status(ctx)
	if err != nil {
		return nil, err
	}

	for i := range held {
		if held[i].Part == n.Item {
			return []string{held[i].Worktree}, nil
		}
	}

	return nil, exitError{fmt.Errorf("%w: -d @FILE: %w a devkube lease for part #%d", devkube.ErrArg, errNotHeld, n.Item), exitUsage}
}

// readBodyFile reads the .json body file path, which must resolve inside one of roots and not be ignored by git,
// from the one fd it checked. An error never carries the content. checked, nil outside tests, runs between the two.
func readBodyFile(ctx context.Context, roots []string, path string, checked func()) (string, error) {
	refuse := func(why string) (string, error) {
		return "", fmt.Errorf("%w: -d @%s %s", devkube.ErrArg, path, why)
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return refuse("does not resolve")
	}

	file, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return refuse("does not resolve")
	}

	f, why := openBody(ctx, roots, file)
	if why != "" {
		return refuse(why)
	}

	defer f.Close()

	if checked != nil {
		checked()
	}

	if !sameBody(f, file) {
		return refuse("changed while it was checked")
	}

	b, err := io.ReadAll(f)
	if err != nil {
		return refuse("cannot be read")
	}

	switch {
	case len(b) == 0:
		return refuse("is empty")
	case b[0] == '@':
		return refuse("starts with @")
	}

	return string(b), nil
}

// openBody opens the resolved file when it is a body file of roots; else f is nil and why says what it is.
func openBody(ctx context.Context, roots []string, file string) (f *os.File, why string) {
	root, rel := rootOf(roots, file)
	if root == "" {
		return nil, "is outside the allowed worktrees"
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	inGit := slices.ContainsFunc(parts, func(p string) bool { return strings.EqualFold(p, ".git") })

	if inGit || filepath.Ext(file) != ".json" || strings.HasPrefix(strings.ToLower(filepath.Base(file)), ".env") {
		return nil, "is not a .json body file"
	}

	f, err := openIn(root, rel)
	if err != nil {
		return nil, "cannot be opened"
	}

	if !soleRegular(f) {
		_ = f.Close()

		return nil, "is not a regular file with one link"
	}

	if err = proc.CheckConfig(ctx, root); err == nil {
		cmd, cancel := hostGit(ctx, root, "check-ignore", "-q", "--", rel)
		err = cmd.Run()

		cancel()
	}

	if ee, ok := errors.AsType[*exec.ExitError](err); !ok || ee.ExitCode() != 1 {
		_ = f.Close()

		return nil, "is ignored by git, or git cannot tell"
	}

	return f, ""
}

// openIn opens rel for reading without leaving root; a symlink that stays inside is followed despite O_NOFOLLOW.
func openIn(root, rel string) (*os.File, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open root: %w", err)
	}

	defer r.Close()

	f, err := r.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open in root: %w", err)
	}

	return f, nil
}

// soleRegular says f is a regular file with no second hardlink.
func soleRegular(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	st, ok := info.Sys().(*syscall.Stat_t)

	return ok && st.Nlink == 1
}

// sameBody says file still resolves to itself and names the file f holds.
func sameBody(f *os.File, file string) bool {
	if now, err := filepath.EvalSymlinks(file); err != nil || now != file {
		return false
	}

	held, herr := f.Stat()
	named, nerr := os.Lstat(file)

	return herr == nil && nerr == nil && os.SameFile(held, named)
}

// rootOf is the resolved root that holds the resolved file, and the file's path in it; empty when none does.
func rootOf(roots []string, file string) (root, rel string) {
	for _, r := range roots {
		resolved, err := filepath.EvalSymlinks(r)
		if err != nil {
			continue
		}

		if in, rerr := filepath.Rel(resolved, file); rerr == nil && filepath.IsLocal(in) {
			return resolved, in
		}
	}

	return "", ""
}

// runMany prints the status summary of Requests copies of r, Parallel at a time.
func (c *DevkubeHTTP) runMany(k *Ctx, r *devkube.Request) error {
	parallel, requests := c.Parallel, c.Requests
	if requests == 0 {
		requests = parallel
	}

	if parallel == 0 {
		parallel = 1
	}

	err := devkube.DoMany(k.Context, r, parallel, requests, os.Stdout)
	if errors.Is(err, devkube.ErrArg) {
		return exitError{err, exitUsage}
	}

	return err
}

// DevkubeGRPC is `devkube grpc`.
type DevkubeGRPC struct {
	Port    string   `arg:"" help:"forwarded port"`
	Method  string   `arg:"" name:"pkg.service/method" help:"the call"`
	Headers []string `short:"H" sep:"none" placeholder:"'K: V'" help:"request header; repeat for more"`
	Data    string   `short:"d" placeholder:"JSON" help:"request body"`
}

// Run sends the call.
func (c *DevkubeGRPC) Run(k *Ctx) error {
	a, err := devkubeApp(k)
	if err != nil {
		return err
	}

	var args []string

	for _, h := range c.Headers {
		args = append(args, "-H", h)
	}

	if c.Data != "" {
		args = append(args, "-d", c.Data)
	}

	argv, err := a.Devkube.Grpc(c.Port, c.Method, args)
	if err != nil {
		return exitError{err, exitUsage}
	}

	return devkubeRun(k.Context, argv)
}

// devkubeLog journals a devkube step on the task whose worktree w is.
func devkubeLog(ctx context.Context, a *app.App, who caller, verb, resolved string) {
	key, repo := devkubeOwner(ctx, a, resolved)
	if key == "" {
		return
	}

	text := verb + " " + filepath.Base(repo)

	switch verb {
	case verbDeploy:
		text = "deployed " + filepath.Base(repo)
	case verbDown:
		text = "down"
	}

	_ = a.Tasks.LogAs(ctx, key, "devkube", who.actor(), text)
}

// devkubeOwner is the key and repo of the task whose worktree is resolved; empty when none.
func devkubeOwner(ctx context.Context, a *app.App, resolved string) (key, repo string) {
	cards, err := a.Cards.Load(ctx)
	if err != nil {
		return "", ""
	}

	for i := range cards {
		for _, r := range cards[i].Worktrees {
			if p, perr := filepath.EvalSymlinks(a.Tasks.Worktree(r.Repo, r.Branch)); perr == nil && p == resolved {
				return cards[i].Key, r.Repo
			}
		}
	}

	return "", ""
}

// devkubeMake is the argv of the verb for the resolved worktree w of repo.
func devkubeMake(ctx context.Context, c *devkube.Config, w, repo, verb string, rest []string) ([]string, error) {
	if err := devkube.CheckMake(w); err != nil {
		return nil, err
	}

	return c.Make(verb, w, repo, rest, func(name string) (string, error) { return devkube.Default(ctx, w, name) })
}

func devkubeRun(ctx context.Context, argv []string) error {
	err := proc.Attached(ctx, argv[0], argv[1:]...)

	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitError{err, max(ee.ExitCode(), 1)} // -1: killed by a signal
	}

	return err
}

// taskWorktrees are the worktrees the task cards list.
func taskWorktrees(ctx context.Context, a *app.App) ([]string, error) {
	cards, err := a.Cards.Load(ctx)
	if err != nil {
		return nil, err
	}

	var known []string

	for i := range cards {
		c := &cards[i]

		for _, r := range c.Worktrees {
			known = append(known, a.Tasks.Worktree(r.Repo, r.Branch))
		}
	}

	return known, nil
}

func devkubeWorktree(ctx context.Context, a *app.App, w string) (string, error) {
	known, err := taskWorktrees(ctx, a)
	if err != nil {
		return "", err
	}

	resolved, err := devkube.Resolve(w, known)
	if err != nil {
		return "", exitError{err, exitUsage}
	}

	return resolved, nil
}

const (
	uiReadyPoll    = 2 * time.Second
	uiMarker       = ".patrol-host"
	flagToolsValue = "--tools"
	flagVarsValue  = "--vars"
)

var errUINotBuilt = errors.New("the first UI build wrote nothing")

// hostMake is where a test step's up or deploy runs make and with which flags: on a host lease in the host worktree
// of the host repo with --tools, the entry's chart values and, for a deploy of a host repo with vars, --vars added,
// else in w with the flags as given.
func (l *devkubeLease) hostMake(a *app.App, w, repo, verb string, flags []string) (dir, makeRepo string, out []string, err error) {
	if host, _ := filepath.EvalSymlinks(l.claim.Host); l.claim.Host == "" || verb == verbDown || host == w && l.claim.UI == "" {
		return w, repo, flags, nil
	}

	h, uiRepo, uiDir, err := l.uiSide(a, repo, w)
	if err != nil {
		return "", "", nil, err
	}

	rel, err := worktreeRel(a, uiRepo, uiDir)
	if err != nil {
		return "", "", nil, err
	}

	sets, err := h.SetArgs(rel)
	if err != nil {
		return "", "", nil, err
	}

	out = slices.Clone(flags)
	if !slices.Contains(out, flagToolsValue) {
		out = append(out, flagToolsValue)
	}

	if verb == verbDeploy && len(a.Devkube.Vars[h.Repo]) > 0 && !slices.Contains(out, flagVarsValue) {
		out = append(out, flagVarsValue)
	}

	return l.claim.Host, h.Repo, append(out, sets...), nil
}

// worktreeRel is the path of the resolved worktree w below the checkout of repo.
func worktreeRel(a *app.App, repo, w string) (string, error) {
	root, err := a.Paths.Repo(repo)
	if err != nil {
		return "", err
	}

	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", fmt.Errorf("resolve %s: %w", repo, err)
	}

	rel, err := filepath.Rel(root, w)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w worktree: %q is not below %s", devkube.ErrArg, w, root)
	}

	return rel, nil
}

// DevkubeUIUp is `devkube ui-up`.
type DevkubeUIUp struct {
	W string `arg:"" help:"the step's own worktree; for a part whose design sets ui, the released UI is built from its own"`
}

// Run builds the stub image, loads it into the cluster and starts the watch build, then waits for its first output.
func (c *DevkubeUIUp) Run(k *Ctx) error {
	a, err := devkubeApp(k)
	if err != nil {
		return err
	}

	release, derr := admitBuild(a)
	if derr != nil {
		return derr
	}
	defer release()

	lease, h, dir, err := uiAdmit(k, a, c.W)
	if err != nil {
		return err
	}

	if werr := powerWaitDevkube(k.Context, a); werr != nil {
		return werr
	}

	stub := filepath.Join(tracker.ItemDir(a.Paths.Work, lease.uiPart), "steps", "ui-stub")

	if serr := uiUp(k.Context, a, &h, dir, stub); serr != nil {
		fmt.Fprintln(os.Stdout, "the UI build failed:", serr)
		uiLogs(k.Context, a.Containers, &h)

		return exitError{serr, 1}
	}

	uiLogs(k.Context, a.Containers, &h)

	return nil
}

// uiAdmit lets only a test step with a host lease on its own worktree w, or the research chat of w's task, build its
// UI, and returns the lease, the UI's host entry and the resolved worktree dir to build.
func uiAdmit(k *Ctx, a *app.App, w string) (lease *devkubeLease, h devkube.Host, dir string, err error) {
	resolved, err := devkubeWorktree(k.Context, a, w)
	if err != nil {
		return nil, h, "", err
	}

	if key, _ := devkubeOwner(k.Context, a, resolved); key != "" && k.caller().actor() == session.TaskChatName(key) {
		lease, h, err = chatUIAdmit(k, a, resolved, key)

		return lease, h, resolved, err
	}

	if _, step := devkubeStep(k.caller()); !step {
		return nil, h, "", exitError{fmt.Errorf("%w: ui-up runs in a test step or the task's research chat", devkube.ErrArg), exitUsage}
	}

	return stepUIAdmit(k, a, resolved)
}

// stepUIAdmit is the test step's own host lease on the worktree resolved, the UI's host entry and the dir to build.
func stepUIAdmit(k *Ctx, a *app.App, resolved string) (lease *devkubeLease, h devkube.Host, dir string, err error) {
	if lease, err = newDevkubeLease(k.Context, a, k.caller(), resolved); err != nil {
		return nil, h, "", err
	}

	lease.uiPart = lease.claim.Part

	if oerr := lease.ownWorktree(k.Context, resolved); oerr != nil {
		return nil, h, "", oerr
	}

	if aerr := lease.admit(k.Context, verbUp); aerr != nil {
		return nil, h, "", aerr
	}

	_, repo := devkubeOwner(k.Context, a, resolved)

	if lease.claim.Host == "" {
		return nil, h, "", exitError{fmt.Errorf("%w: %s has no devkube host", devkube.ErrArg, repo), exitUsage}
	}

	if h, _, dir, err = lease.uiSide(a, repo, resolved); err == nil {
		err = devkube.CheckMount(dir)
	}

	if err != nil {
		return nil, h, "", exitError{err, exitUsage}
	}

	return lease, h, dir, nil
}

// ownWorktree refuses a w that is not the worktree the step's lease was taken for: docker mounts it.
func (l *devkubeLease) ownWorktree(ctx context.Context, w string) error {
	h, err := l.leases.Holder(ctx, l.claim.Context, l.claim.Namespace)
	if err != nil {
		return err
	}

	if h == nil || !h.Holds(&l.claim) {
		return exitError{fmt.Errorf("%w the lease of devkube %s", errNotHeld, l.claim.Namespace), exitUsage}
	}

	if own, serr := filepath.EvalSymlinks(h.Worktree); serr != nil || own != w {
		return exitError{fmt.Errorf("%w worktree: %q is not the step's own", devkube.ErrArg, w), exitUsage}
	}

	return nil
}

func newChatLease(a *app.App, who caller, key, w string) (*devkubeLease, error) {
	cluster, err := clusters.Name(a.Cluster, a.Gate.Contexts)
	if err != nil {
		return nil, exitError{err, exitUsage}
	}

	return &devkubeLease{
		leases: devkube.NewLeases(a.DB, a.Devkube), a: a,
		claim: devkube.Claim{Context: "kind-" + cluster, Task: key, Worktree: w, Session: who.actor()},
	}, nil
}

// chatUIAdmit takes the research chat's host lease for the UI part whose worktree is resolved, or keeps its own.
func chatUIAdmit(k *Ctx, a *app.App, resolved, key string) (*devkubeLease, devkube.Host, error) {
	_, repo := devkubeOwner(k.Context, a, resolved)

	h, ok := a.Devkube.Hosts[repo]
	if !ok {
		return nil, h, exitError{fmt.Errorf("%w: %s has no devkube host", devkube.ErrArg, repo), exitUsage}
	}

	part, err := uiPart(k.Context, a, key, resolved)
	if err != nil {
		return nil, h, err
	}

	lease, err := newChatLease(a, k.caller(), key, resolved)
	if err != nil {
		return nil, h, err
	}

	if lerr := lease.chatUILease(k.Context, a, &part, &h); lerr != nil {
		return nil, h, lerr
	}

	lease.uiPart = part.ID

	if err = devkube.CheckMount(resolved); err != nil {
		return nil, h, exitError{err, exitUsage}
	}

	return lease, h, nil
}

// chatUILease keeps the host lease the chat holds on the part's worktree, or takes one.
func (l *devkubeLease) chatUILease(ctx context.Context, a *app.App, part *tracker.Item, h *devkube.Host) error {
	held, err := l.chatLease(ctx, l.claim.Worktree)

	switch {
	case err != nil:
		return err
	case held && l.claim.Host == "":
		return exitError{fmt.Errorf("%w: the chat holds devkube %s without a host; run devkube down first", devkube.ErrArg,
			l.claim.Namespace), exitUsage}
	case held:
		return l.admit(ctx, verbUp)
	}

	return l.hostClaim(ctx, a, part, h)
}

// uiPart is the part of the task whose worktree is resolved.
func uiPart(ctx context.Context, a *app.App, key, resolved string) (tracker.Item, error) {
	parts, err := a.Tracker.Parts(ctx, key)
	if err != nil {
		return tracker.Item{}, err
	}

	for i := range parts {
		if p, perr := filepath.EvalSymlinks(a.Tasks.Worktree(parts[i].Repo, parts[i].Branch)); perr == nil && p == resolved {
			return parts[i], nil
		}
	}

	return tracker.Item{}, exitError{fmt.Errorf("%w: %s is no part's worktree", devkube.ErrArg, resolved), exitUsage}
}

// hostClaim takes the host's namespace (queueing while held), then makes the host worktree when patrol has to.
func (l *devkubeLease) hostClaim(ctx context.Context, a *app.App, part *tracker.Item, h *devkube.Host) error {
	dir, added, skip, err := partflow.HostTarget(ctx, a.Tracker, a.Tasks, part, h)
	if err != nil {
		return err
	}

	if skip != "" {
		return exitError{fmt.Errorf("%w: %s", devkube.ErrArg, skip), exitUsage}
	}

	ns, err := hostNamespace(ctx, a, h, dir, added)
	if err != nil {
		return err
	}

	l.claim.Namespace, l.claim.Host, l.claim.HostAdded = ns, dir, added

	if err = l.take(ctx); err != nil || !added {
		return err
	}

	if _, _, _, cerr := a.Tasks.CreateWorktree(ctx, h.Repo, tracker.HostBranch(l.claim.Task)); cerr != nil {
		return errors.Join(l.release(ctx), exitError{fmt.Errorf("make the host worktree: %w", cerr), 1})
	}

	return nil
}

// hostNamespace reads the namespace from the host worktree dir, or from the host repo's checkout while dir is to be made.
func hostNamespace(ctx context.Context, a *app.App, h *devkube.Host, dir string, added bool) (string, error) {
	var err error

	if added {
		if dir, err = a.Paths.Repo(h.Repo); err != nil {
			return "", err
		}
	}

	if err = devkube.CheckMake(dir); err != nil {
		return "", exitError{err, exitUsage}
	}

	nsVar := a.Devkube.Makefile.Namespace

	ns, err := devkube.Default(ctx, dir, nsVar)
	if err != nil {
		return "", err
	}

	if ns == "" {
		return "", exitError{fmt.Errorf("%s in %s %w", nsVar, dir, errNoNamespace), exitUsage}
	}

	return ns, nil
}

// chatGate makes a research chat's up and deploy go through its lease like a step's: step is true for it.
func chatGate(k *Ctx, a *app.App, resolved, verb, key, repo string, step bool) (bool, error) {
	if key == "" || verb == verbDown || k.caller().actor() != session.TaskChatName(key) {
		return step, nil
	}

	return true, chatNeedsUIUp(k, a, resolved, key, repo)
}

// chatNeedsUIUp refuses a chat's up in a host repo of its task's UI part while it holds no host lease.
func chatNeedsUIUp(k *Ctx, a *app.App, resolved, key, repo string) error {
	lease, err := newDevkubeLease(k.Context, a, k.caller(), resolved)
	if err != nil || lease.claim.Host != "" {
		return err
	}

	parts, err := a.Tracker.Parts(k.Context, key)
	if err != nil {
		return err
	}

	for i := range parts {
		if h, ok := a.Devkube.Hosts[parts[i].Repo]; ok && h.Repo == repo {
			return exitError{fmt.Errorf("%w: run devkube ui-up on the UI part's worktree before up in %s", devkube.ErrArg, repo), exitUsage}
		}
	}

	return nil
}

// chatHostDown takes down a research chat's host lease and the host worktree patrol made; done is false for any other.
func chatHostDown(k *Ctx, a *app.App, resolved, verb string, flags []string) (done bool, err error) {
	key, _ := devkubeOwner(k.Context, a, resolved)
	if verb != verbDown || key == "" || k.caller().actor() != session.TaskChatName(key) {
		return false, nil
	}

	lease, err := newChatLease(a, k.caller(), key, resolved)
	if err != nil {
		return false, err
	}

	if held, cerr := lease.chatLease(k.Context, resolved); cerr != nil || !held || lease.claim.Host == "" {
		return false, cerr
	}

	return true, lease.hostDown(k, resolved, flags)
}

// hostDown stops the watch container, takes the host's devkube down with --tools, frees the lease and removes the host
// worktree patrol made.
func (l *devkubeLease) hostDown(k *Ctx, resolved string, flags []string) error {
	if err := l.admit(k.Context, verbDown); err != nil {
		return err
	}

	_, uiRepo := devkubeOwner(k.Context, l.a, l.claim.Worktree)

	h, ok := l.a.Devkube.Hosts[uiRepo]
	if !ok {
		return exitError{fmt.Errorf("%w: %s has no devkube host", devkube.ErrArg, uiRepo), exitUsage}
	}

	argv, err := devkubeMake(k.Context, l.a.Devkube, l.claim.Host, h.Repo, verbDown, append(slices.Clone(flags), flagToolsValue))
	if err != nil {
		return exitError{err, exitUsage}
	}

	if werr := powerWaitDevkube(k.Context, l.a); werr != nil {
		return werr
	}

	if rm, rerr := containers.RemoveArgv(l.a.Containers, &h); rerr == nil {
		_ = exec.CommandContext(k.Context, rm[0], rm[1:]...).Run()
	}

	if runErr := devkubeRun(k.Context, argv); runErr != nil {
		return runErr
	}

	devkubeLog(k.Context, l.a, k.caller(), verbDown, resolved)

	if rerr := l.release(k.Context); rerr != nil || !l.claim.HostAdded {
		return rerr
	}

	repoDir, err := l.a.Paths.Repo(h.Repo)
	if err != nil {
		return err
	}

	return partflow.RemoveHost(k.Context, repoDir, l.claim.Host, tracker.HostBranch(l.claim.Task))
}

func uiUp(ctx context.Context, a *app.App, h *devkube.Host, w, stub string) error {
	if err := uiImage(ctx, a, h, w, stub); err != nil {
		return err
	}

	if rm, err := containers.RemoveArgv(a.Containers, h); err == nil {
		_ = exec.CommandContext(ctx, rm[0], rm[1:]...).Run()
	}

	if err := installModules(ctx, a.Containers, h, w); err != nil {
		return err
	}

	ready := filepath.Join(w, h.Ready)
	if err := os.Remove(ready); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("clear %s: %w", h.Ready, err)
	}

	watch, err := containers.WatchArgv(a.Containers, h, w)
	if err != nil {
		return err
	}

	if err := devkubeRun(ctx, watch); err != nil {
		return err
	}

	return waitFile(ctx, ready, a.Devkube.UIReady())
}

// uiImage builds the stub image from the worktree w's files and loads it into the cluster.
func uiImage(ctx context.Context, a *app.App, h *devkube.Host, w, stub string) error {
	if err := writeStub(w, stub, h); err != nil {
		return err
	}

	cluster, err := clusters.Name(a.Cluster, a.Gate.Contexts)
	if err != nil {
		return err
	}

	load, err := clusters.LoadArgv(a.Cluster, h.Image, cluster)
	if err != nil {
		return err
	}

	build, err := containers.BuildArgv(a.Containers, h, stub)
	if err != nil {
		return err
	}

	for _, argv := range [][]string{build, load} {
		if rerr := devkubeRun(ctx, argv); rerr != nil {
			return rerr
		}
	}

	return nil
}

// installModules runs the install once per worktree: a node_modules patrol did not make may be another platform's.
func installModules(ctx context.Context, rt containers.Runtime, h *devkube.Host, w string) error {
	marker := filepath.Join(w, "node_modules", uiMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil
	}

	install, err := containers.InstallArgv(rt, h, w)
	if err != nil {
		return err
	}

	if rerr := devkubeRun(ctx, install); rerr != nil {
		return rerr
	}

	if err = os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		return fmt.Errorf("mark node_modules: %w", err)
	}

	if err = os.WriteFile(marker, nil, 0o600); err != nil {
		return fmt.Errorf("mark node_modules: %w", err)
	}

	return nil
}

// writeStub makes the stub image's build dir from the entry's files of the worktree w and its empty dirs.
func writeStub(w, dir string, h *devkube.Host) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("clear %s: %w", dir, err)
	}

	for _, d := range h.StubDirs {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return fmt.Errorf("stub dir %s: %w", d, err)
		}
	}

	for _, f := range h.Stub {
		src := filepath.Join(w, f)

		if info, err := os.Lstat(src); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("%w stub file: %s is not a regular file of the worktree", devkube.ErrArg, f)
		}

		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}

		dst := filepath.Join(dir, f)

		if err = os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("stub dir of %s: %w", f, err)
		}

		if err = os.WriteFile(dst, data, 0o600); err != nil { //nolint:gosec // dst is below the stub dir: Stub entries are local paths
			return fmt.Errorf("write %s: %w", f, err)
		}
	}

	return nil
}

// waitFile waits for path, up to limit.
func waitFile(ctx context.Context, path string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	tick := time.NewTicker(uiReadyPoll)
	defer tick.Stop()

	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: no %s within %s; %s", errUINotBuilt, path, limit, dirListing(filepath.Dir(path)))
		case <-tick.C:
		}
	}
}

// dirListing names dir's entries, or those of its nearest readable parent.
func dirListing(dir string) string {
	const limit = 20

	var missed string

	for {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if missed == "" {
				missed = fmt.Sprintf("cannot list %s (%v), nearest parent ", dir, err)
			}

			if parent := filepath.Dir(dir); parent != dir {
				dir = parent

				continue
			}

			return missed + "is unreadable too"
		}

		names := make([]string, 0, min(len(entries), limit))

		for _, e := range entries[:min(len(entries), limit)] {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}

			names = append(names, name)
		}

		list := cmp.Or(strings.Join(names, ", "), "nothing")
		if more := len(entries) - len(names); more > 0 {
			list += fmt.Sprintf(" and %d more", more)
		}

		return fmt.Sprintf("%s%s has: %s", missed, dir, list)
	}
}

// uiLogs prints the tail of the watch container's log.
func uiLogs(ctx context.Context, rt containers.Runtime, h *devkube.Host) {
	argv, err := containers.LogsArgv(rt, h)
	if err != nil {
		return
	}

	out, _ := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()

	fmt.Fprintf(os.Stdout, "%s log:\n%s", h.Name, out)
}
