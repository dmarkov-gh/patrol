// Package checks runs the site's checks: before the patrol actions they name, and on an interval in the registry.
package checks

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"patrol/internal/proc"
)

// Points are the actions a check may run before.
const (
	TaskStart = "task-start"
	Devkube   = "devkube"
	ShipPush  = "ship-push"
	Poll      = "poll"

	Stop = "stop"
	Warn = "warn"

	// TypeTCP dials Target, TypeHTTP gets it, TypeCmd runs Run; TypeJobs, TypeJob and TypeUsage are fed by patrol.
	TypeTCP   = "tcp"
	TypeHTTP  = "http"
	TypeCmd   = "cmd"
	TypeJobs  = "jobs"
	TypeJob   = "job"
	TypeUsage = "usage"

	maxPercent = 100

	// WorkNet is the check that gates the network features.
	WorkNet = "work-net"

	timeout         = 20 * time.Second
	probeTimeout    = 2 * time.Second
	periodicTimeout = 5 * time.Second
	outputMax       = 300
	maxStatus       = 599
	minStatus       = 100
	jobsFailAfter   = 3
	jobsHold        = time.Minute
	jobsHoldMax     = 15 * time.Minute
	defaultSSHPort  = "22"
)

type (
	// Config is the checks by name: the built-in rows with the site's over them, a site row replacing the built-in of its name.
	Config map[string]Check

	// Check is a named check. Before names the actions it runs ahead of; a failure stops the action or warns.
	// Every makes it periodic: the registry goes down after FailAfter failed results in a row, up after PassAfter passed.
	Check struct {
		Name      string        `yaml:"-"`
		Type      string        `yaml:"type"       doc:"tcp, http, cmd, jobs, job or usage"`
		Target    string        `yaml:"target"     doc:"HOST[:PORT] for tcp, a bare host taking its ssh port, a URL for http"`
		Run       []string      `yaml:"run"        doc:"the argv of a cmd check, without a shell; a path with a slash is under the repo root"`
		Status    int           `yaml:"status"     doc:"the http status that passes; zero is any below 400"`
		Timeout   time.Duration `yaml:"timeout"    doc:"one attempt; zero: 2s for tcp or http, 5s for a periodic cmd, else app.checks_timeout"`
		Every     time.Duration `yaml:"every"      doc:"makes the check periodic; a feature's live or ready must name it"`
		Attempts  int           `yaml:"attempts"   doc:"the tries one result may take"`
		FailAfter int           `yaml:"fail_after" doc:"failed results in a row before a periodic check goes down"`
		PassAfter int           `yaml:"pass_after" doc:"passed results in a row before it goes up"`
		Hold      time.Duration `yaml:"hold"       doc:"how long a jobs check stays down after fail_after unanswered network runs"`
		HoldMax   time.Duration `yaml:"hold_max"   doc:"the longest the hold doubles to"`
		Before    []string      `yaml:"before"     doc:"the actions it runs ahead of: task-start, devkube, ship-push, poll"`
		OnFail    string        `yaml:"on_fail"    doc:"stop or warn when a before action finds it down"`
		Profile   string        `yaml:"profile"    doc:"the Claude profile a usage check watches"`
		Threshold int           `yaml:"threshold"  doc:"the percent of any window that takes a usage check down; zero is only a rejected limit"`
	}

	// Result is a check that failed.
	Result struct {
		Name, Output string
		Stop         bool
	}
)

var (
	ErrConfig = errors.New("checks config")
	ErrFailed = errors.New("check failed")
)

func points() []string { return []string{TaskStart, Devkube, ShipPush, Poll} }

// Validate names each check by its key and fills its defaults.
func (c *Config) Validate() error { return c.ValidateWith(timeout) }

// ValidateWith validates the checks, a check with no timeout of its own that is no tcp, http or periodic cmd check taking def.
func (c *Config) ValidateWith(def time.Duration) error {
	for _, name := range c.Names() {
		k := (*c)[name]
		k.Name, k.OnFail = name, strings.ToLower(k.OnFail)

		if err := k.validate(def); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrConfig, name, err)
		}

		(*c)[name] = k
	}

	return nil
}

// Names are the check names, sorted.
func (c *Config) Names() []string {
	if c == nil {
		return nil
	}

	return slices.Sorted(maps.Keys(*c))
}

// Fit refuses a periodic check whose attempts may take limit or longer; the registry runs them in parallel.
func (c *Config) Fit(limit time.Duration) error {
	for _, name := range c.Names() {
		k := (*c)[name]
		if worst := k.Timeout * time.Duration(k.Attempts); k.runs() && worst >= limit {
			return fmt.Errorf("%w: %s: timeout x attempts may take %s, not under the checks pass's limit %s", ErrConfig,
				k.Name, worst, limit)
		}
	}

	return nil
}

// Periodic says the registry keeps the check's state: it has an Every, or is a jobs, job or usage check.
func (k *Check) Periodic() bool {
	return k.Every > 0 || k.Type == TypeJobs || k.Type == TypeJob || k.Type == TypeUsage
}

// runs says the registry runs the check itself.
func (k *Check) runs() bool {
	return k.Every > 0 && k.Type != TypeJobs && k.Type != TypeJob && k.Type != TypeUsage
}

// Failed runs the checks of point, all when point is empty, and returns those that failed.
func (c *Config) Failed(ctx context.Context, point string) []Result {
	if c == nil {
		return nil
	}

	var out []Result

	for _, name := range c.Names() {
		k := (*c)[name]
		if len(k.Before) == 0 || point != "" && !slices.Contains(k.Before, point) {
			continue
		}

		if msg, ok := k.run(ctx); !ok {
			out = append(out, Result{Name: k.Name, Output: msg, Stop: k.OnFail == Stop})
		}
	}

	return out
}

// Before runs the checks of point: a failed stop check is the error, a failed warn check a line of warnings.
func (c *Config) Before(ctx context.Context, point string) (warnings []string, err error) {
	var stops []string

	for _, r := range c.Failed(ctx, point) {
		line := r.Name + ": " + r.Output
		if r.Stop {
			stops = append(stops, line)
		} else {
			warnings = append(warnings, line)
		}
	}

	if len(stops) > 0 {
		return warnings, fmt.Errorf("%w before %s: %s", ErrFailed, point, strings.Join(stops, "; "))
	}

	return warnings, nil
}

// run is one attempt as a preflight sees it: an error is a failure.
func (k *Check) run(ctx context.Context) (string, bool) {
	ok, out, err := k.attempt(ctx, "")
	if err != nil {
		return cmp.Or(out, err.Error()), false
	}

	return out, ok
}

// attempt runs the check once. A refused or unanswered tcp or http check and a non-zero cmd exit are results; the
// error is a run that says nothing about the target: a cmd that did not start, a stopped or expired caller ctx.
// A cmd past its own timeout is a failed result.
func (k *Check) attempt(ctx context.Context, root string) (ok bool, out string, err error) {
	parent := ctx

	ctx, cancel := context.WithTimeout(ctx, k.Timeout)
	defer cancel()

	switch k.Type {
	case TypeTCP:
		return k.dial(ctx)
	case TypeHTTP:
		return k.get(ctx)
	default:
		ok, out, err = k.exec(ctx, root)
		if errors.Is(err, errTimedOut) && parent.Err() == nil {
			return false, out, nil
		}

		return ok, out, err
	}
}

var errTimedOut = errors.New("timed out")

func (k *Check) dial(ctx context.Context) (ok bool, out string, err error) {
	host, port, _ := strings.Cut(k.Target, ":")
	if port == "" {
		port = sshPort(ctx, host)
	}

	var d net.Dialer

	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false, trim(err.Error()), stopped(ctx, err)
	}

	_ = c.Close()

	return true, "", nil
}

func (k *Check) get(ctx context.Context) (ok bool, out string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.Target, http.NoBody)
	if err != nil {
		return false, trim(err.Error()), err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, trim(err.Error()), stopped(ctx, err)
	}

	_ = resp.Body.Close()

	if k.Status != 0 {
		return resp.StatusCode == k.Status, resp.Status, nil
	}

	return resp.StatusCode < http.StatusBadRequest, resp.Status, nil
}

func (k *Check) exec(ctx context.Context, root string) (ok bool, out string, err error) {
	argv := slices.Clone(k.Run)
	if root != "" && strings.Contains(argv[0], "/") && !strings.HasPrefix(argv[0], "/") {
		argv[0] = root + "/" + argv[0]
	}

	var buf bytes.Buffer

	err = proc.RunHeld(ctx, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdout, cmd.Stderr = &buf, &buf
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = time.Second

		return cmd
	})
	out = trim(buf.String())

	var exit *exec.ExitError

	switch {
	case err == nil:
		return true, out, nil
	case errors.Is(err, proc.ErrStopped):
		return false, cmp.Or(out, err.Error()), err
	case ctx.Err() != nil:
		return false, cmp.Or(out, fmt.Sprintf("timed out after %s", k.Timeout)),
			fmt.Errorf("%w after %s: %w", errTimedOut, k.Timeout, ctx.Err())
	case errors.As(err, &exit):
		return false, cmp.Or(out, err.Error()), nil
	}

	return false, cmp.Or(out, err.Error()), err
}

// stopped is err when the caller's ctx ended the attempt, else nil: an unanswered connection is a result.
func stopped(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}

	return nil
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > outputMax {
		return s[:outputMax] + "…"
	}

	return s
}

// sshPort is the port ssh would use for host, from its config.
func sshPort(ctx context.Context, host string) string {
	out, err := exec.CommandContext(ctx, "ssh", "-G", host).Output()
	if err == nil {
		for sc := bufio.NewScanner(bytes.NewReader(out)); sc.Scan(); {
			if v, ok := strings.CutPrefix(sc.Text(), "port "); ok {
				return v
			}
		}
	}

	return defaultSSHPort
}

// Gate is Before with the warnings printed to out, for an action run from a command.
func (c *Config) Gate(ctx context.Context, out io.Writer, point string) error {
	warnings, err := c.Before(ctx, point)
	for _, w := range warnings {
		fmt.Fprintln(out, "patrol: check", w)
	}

	return err
}

var (
	errType   = errors.New("type is required: tcp, http, cmd, jobs, job or usage")
	errUsage  = errors.New("a usage check needs a profile and takes no target, run, every or before; threshold is 0 to 100")
	errProf   = errors.New("profile and threshold belong to a usage check")
	errTCP    = errors.New("a tcp check needs a target HOST[:PORT]")
	errHTTP   = errors.New("an http check needs a target URL")
	errRun    = errors.New("run is required")
	errJobs   = errors.New("a jobs check takes no target, run or every")
	errJob    = errors.New("a job check takes no target, run, every or before")
	errWhen   = errors.New("needs before, every, type jobs or type job")
	errOnFail = errors.New("on_fail is stop or warn")
	errNumber = errors.New("a duration or count is negative")
	errStatus = errors.New("status is an http status of an http check")
	errHold   = errors.New("hold and hold_max belong to a jobs check, hold_max at least hold")
)

func (k *Check) validate(def time.Duration) error {
	for _, check := range []func() error{k.validateKind, k.validateProfile, k.validateWhen, k.validateNumbers} {
		if err := check(); err != nil {
			return err
		}
	}

	k.setDefaults(def)

	if k.HoldMax < k.Hold {
		return errHold
	}

	return nil
}

// validateKind refuses a type that is missing or unknown and the target it needs.
func (k *Check) validateKind() error {
	switch k.Type {
	case "":
		return errType
	case TypeTCP:
		return k.validateTCP()
	case TypeHTTP:
		return k.validateHTTP()
	case TypeCmd:
		return k.validateCmd()
	case TypeJobs:
		return k.validateJobs()
	case TypeJob:
		return k.validateJob()
	case TypeUsage:
		return k.validateUsage()
	}

	return fmt.Errorf("type %q is none of tcp, http, cmd, jobs, job, usage", k.Type)
}

func (k *Check) validateUsage() error {
	if k.Profile == "" || k.Target != "" || len(k.Run) > 0 || k.Every > 0 || len(k.Before) > 0 ||
		k.Threshold < 0 || k.Threshold > maxPercent {
		return errUsage
	}

	return nil
}

func (k *Check) validateTCP() error {
	if host, _, _ := strings.Cut(k.Target, ":"); host == "" {
		return errTCP
	}

	return nil
}

func (k *Check) validateHTTP() error {
	if u, err := url.Parse(k.Target); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return errHTTP
	}

	return nil
}

func (k *Check) validateCmd() error {
	if len(k.Run) == 0 || k.Run[0] == "" {
		return errRun
	}

	return nil
}

func (k *Check) validateJobs() error {
	if k.Target != "" || len(k.Run) > 0 || k.Every > 0 {
		return errJobs
	}

	return nil
}

func (k *Check) validateJob() error {
	if k.Target != "" || len(k.Run) > 0 || k.Every > 0 || len(k.Before) > 0 {
		return errJob
	}

	return nil
}

// validateWhen refuses a check that runs never or at no action and the actions it names wrongly.
func (k *Check) validateWhen() error {
	switch {
	case len(k.Before) == 0 && !k.Periodic():
		return errWhen
	case len(k.Before) > 0 && !slices.Contains([]string{Stop, Warn}, k.OnFail):
		return errOnFail
	}

	for _, p := range k.Before {
		if !slices.Contains(points(), p) {
			return fmt.Errorf("before %q is none of %s", p, strings.Join(points(), ", "))
		}
	}

	return nil
}

func (k *Check) validateNumbers() error {
	switch {
	case min(k.Timeout, k.Every, k.Hold, k.HoldMax) < 0 || min(k.Attempts, k.FailAfter, k.PassAfter) < 0:
		return errNumber
	case k.Status != 0 && (k.Type != TypeHTTP || k.Status < minStatus || k.Status > maxStatus):
		return errStatus
	case k.Type != TypeJobs && (k.Hold != 0 || k.HoldMax != 0):
		return errHold
	}

	return nil
}

func (k *Check) validateProfile() error {
	if k.Type != TypeUsage && (k.Profile != "" || k.Threshold != 0) {
		return errProf
	}

	return nil
}

func (k *Check) setDefaults(def time.Duration) {
	switch {
	case k.Type == TypeTCP || k.Type == TypeHTTP:
		k.Timeout = cmp.Or(k.Timeout, probeTimeout)
	case k.runs():
		k.Timeout = cmp.Or(k.Timeout, periodicTimeout)
	default:
		k.Timeout = cmp.Or(k.Timeout, def)
	}

	k.Attempts, k.PassAfter = cmp.Or(k.Attempts, 1), cmp.Or(k.PassAfter, 1)

	if k.Type == TypeJobs {
		k.FailAfter = cmp.Or(k.FailAfter, jobsFailAfter)
		k.Hold, k.HoldMax = cmp.Or(k.Hold, jobsHold), cmp.Or(k.HoldMax, jobsHoldMax)

		return
	}

	k.FailAfter = cmp.Or(k.FailAfter, 1)
}
