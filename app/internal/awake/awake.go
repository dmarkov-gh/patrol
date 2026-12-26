// Package awake reads what keeps the Mac from sleeping out of `pmset -g assertions`, holds it awake and reads its lock.
package awake

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const caffeinate = "/usr/bin/caffeinate"

const darwin = "darwin"

// LingerFor is how long a hold outlasts its work, so the Mac stays awake until the next step takes its own.
const LingerFor = 2 * time.Minute

var errNoHold = errors.New("no sleep assertion off darwin")

// Hold keeps the Mac out of idle sleep while pid lives, or until release.
func Hold(pid int) (release func(), err error) {
	if runtime.GOOS != darwin {
		return nil, errNoHold
	}

	return hold(pidCommand(caffeinate, pid))
}

func pidCommand(bin string, pid int) *exec.Cmd {
	return command(markPatrol, bin, "-i", "-w", strconv.Itoa(pid))
}

// HoldRun is Hold that lasts LingerFor past pid and ends by itself, patrol gone or not.
func HoldRun(pid int) (release func(), err error) {
	if runtime.GOOS != darwin {
		return nil, errNoHold
	}

	return holdRun(caffeinate, pid, LingerFor)
}

// holdRun is one assertion over a shell that waits for pid, then sleeps, so no gap lies between the two.
func holdRun(bin string, pid int, after time.Duration) (release func(), err error) {
	return hold(runCommand(bin, pid, after))
}

// runCommand passes markPatrol as the shell's unused last argument, which marks the inner caffeinate by its parent.
func runCommand(bin string, pid int, after time.Duration) *exec.Cmd {
	return command(markPatrol, bin, "-i", "/bin/sh", "-c", `"$0" -w "$1"; exec sleep "$2"`,
		bin, strconv.Itoa(pid), strconv.Itoa(int(after/time.Second)), markPatrol)
}

// HoldMode keeps the Mac awake by mode while pid lives, for d when d > 0, or until release.
func HoldMode(mode Mode, pid int, d time.Duration) (release func(), err error) {
	if runtime.GOOS != darwin {
		return nil, errNoHold
	}

	return hold(modeCommand(caffeinate, mode, pid, d))
}

func modeCommand(bin string, mode Mode, pid int, d time.Duration) *exec.Cmd {
	return command(markMode, bin, append(modeFlags(mode, d), "-w", strconv.Itoa(pid))...)
}

func modeFlags(mode Mode, d time.Duration) []string {
	flags := []string{"-i", "-s"}
	if mode == ModeDisplay {
		flags = append([]string{"-d"}, flags...)
	}

	if d > 0 {
		flags = append(flags, "-t", strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10))
	}

	return flags
}

// command runs bin under the argv[0] mark.
func command(mark, bin string, args ...string) *exec.Cmd {
	//nolint:noctx // our own argv; it outlives patrol
	cmd := exec.Command(bin, args...)
	cmd.Args[0] = mark
	// In a session of its own it survives a hang-up of patrol's terminal, as a detached run does.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	return cmd
}

func hold(cmd *exec.Cmd) (release func(), err error) {
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", cmd.Path, err)
	}

	done := make(chan struct{})

	go func() {
		_ = cmd.Wait()

		close(done)
	}()

	return sync.OnceFunc(func() {
		select {
		case <-done:
			// Its pid may be another process's by now.
			return
		default:
		}

		// Setsid makes the pid its group's id: a kill of the pid alone leaves a run hold's inner caffeinate.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

		<-done
	}), nil
}

// Keeper is one hold on this process, shared by its holders.
type Keeper struct {
	mu      sync.Mutex
	take    func(pid int) (func(), error)
	holders int
	drops   int
	release func() // nil while nothing is held
}

// NewKeeper is a Keeper that takes its hold with take.
func NewKeeper(take func(pid int) (func(), error)) *Keeper { return &Keeper{take: take} }

// Hold adds a holder until release.
func (k *Keeper) Hold() (release func()) {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.holders++
	k.retake()

	return sync.OnceFunc(func() {
		k.mu.Lock()
		defer k.mu.Unlock()

		k.holders--
		if k.holders == 0 {
			k.letGo()
		}
	})
}

// Linger keeps the hold for LingerFor from now, holders or not.
func (k *Keeper) Linger() {
	time.AfterFunc(LingerFor, k.Hold())
}

// Drop ends the hold; none is taken until the resume of every Drop ran.
func (k *Keeper) Drop() (resume func()) {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.drops++
	k.letGo()

	return sync.OnceFunc(func() {
		k.mu.Lock()
		defer k.mu.Unlock()

		k.drops--
		k.retake()
	})
}

func (k *Keeper) retake() {
	if k.drops > 0 || k.holders == 0 || k.release != nil {
		return
	}

	release, err := k.take(os.Getpid())
	if err != nil {
		slog.Warn("keep the Mac awake", "err", err)

		return
	}

	k.release = release
}

func (k *Keeper) letGo() {
	if k.release != nil {
		k.release()
		k.release = nil
	}
}

// Mode is the user's awake mode: ModeSystem keeps the Mac awake, ModeDisplay its screen too.
type Mode string

const (
	ModeOff     Mode = ""
	ModeSystem  Mode = "system"
	ModeDisplay Mode = "display"
)

// UserHold is the user's one hold by mode, apart from the Keeper's.
type UserHold struct {
	mu      sync.Mutex
	take    func(mode Mode, pid int, d time.Duration) (func(), error)
	mode    Mode
	until   time.Time // zero: no end
	dropped bool
	release func() // nil while nothing is held
}

// NewUserHold is a UserHold that takes its hold with take.
func NewUserHold(take func(mode Mode, pid int, d time.Duration) (func(), error)) *UserHold {
	return &UserHold{take: take}
}

// Set replaces the hold with mode until until, zero for no end; ModeOff or a past until only releases.
func (u *UserHold) Set(mode Mode, until time.Time) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	u.letGo()
	u.mode, u.until = mode, until

	return u.retake()
}

// Drop ends the hold and takes none until resume, which takes it again for the time left.
func (u *UserHold) Drop() (resume func()) {
	u.mu.Lock()
	defer u.mu.Unlock()

	u.dropped = true
	u.letGo()

	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()

		u.dropped = false
		if err := u.retake(); err != nil {
			slog.Warn("keep the Mac awake by mode", "err", err)
		}
	}
}

func (u *UserHold) retake() error {
	if u.dropped || u.mode == ModeOff || u.release != nil {
		return nil
	}

	var d time.Duration

	if !u.until.IsZero() {
		if d = time.Until(u.until); d <= 0 {
			u.mode, u.until = ModeOff, time.Time{}

			return nil
		}
	}

	release, err := u.take(u.mode, os.Getpid(), d)
	if err != nil {
		return err
	}

	u.release = release

	return nil
}

func (u *UserHold) letGo() {
	if u.release != nil {
		u.release()
		u.release = nil
	}
}

// Exec runs a command and returns its stdout.
type Exec func(ctx context.Context, name string, args ...string) ([]byte, error)

const (
	screenTimeout = 3 * time.Second
	consoleLocked = `"IOConsoleLocked" = Yes`
	// displayAsleep prints 1 while the main display sleeps; it throws without one.
	displayAsleep = `ObjC.import("CoreGraphics"); var d = $.CGMainDisplayID(); ` +
		`if (!d) throw new Error("no main display"); $.CGDisplayIsAsleep(d) ? "1" : "0"`
)

const (
	lowPowerTimeout = 2 * time.Second
	lowPowerScript  = `ObjC.import('Foundation'); $.NSProcessInfo.processInfo.isLowPowerModeEnabled`
)

var errLowPower = errors.New("unexpected Low Power Mode reply")

// LowPower reads whether macOS's Low Power Mode is on; nil with the error when unread.
func LowPower(ctx context.Context, run Exec) (*bool, error) {
	ctx, cancel := context.WithTimeout(ctx, lowPowerTimeout)
	defer cancel()

	out, err := run(ctx, "osascript", "-l", "JavaScript", "-e", lowPowerScript)
	if err != nil {
		return nil, fmt.Errorf("read Low Power Mode: %w", err)
	}

	s := strings.TrimSpace(string(out))

	on, perr := strconv.ParseBool(s)
	if perr != nil || s != strconv.FormatBool(on) {
		return nil, fmt.Errorf("%w: %q", errLowPower, s)
	}

	return &on, nil
}

// Screen reads whether the session is locked and the main display is off; a failed display read counts as on.
func Screen(ctx context.Context, run Exec) (locked, displayOff bool, err error) {
	if locked, err = consoleIsLocked(ctx, run); err != nil {
		return false, false, err
	}

	dctx, cancel := context.WithTimeout(ctx, screenTimeout)
	defer cancel()

	out, derr := run(dctx, "osascript", "-l", "JavaScript", "-e", displayAsleep)

	return locked, derr == nil && strings.TrimSpace(string(out)) == "1", nil
}

func consoleIsLocked(ctx context.Context, run Exec) (bool, error) {
	out, err := run(ctx, "ioreg", "-n", "Root", "-d1")
	if err != nil {
		return false, fmt.Errorf("ioreg: %w", err)
	}

	return strings.Contains(string(out), consoleLocked), nil
}

// Holder is one process holding sleep assertions; Since is 0 when its age is unknown. Behalf is the pid it asserts for,
// 0 for none; Classify sets Cause and For.
type Holder struct {
	PID     int
	Process string
	Kinds   []string
	Name    string
	Since   int64
	Behalf  int
	Cause   string
	For     string
}

const (
	header    = "Listed by owning process:"
	kernelEnd = "Kernel Assertions:"
	// powerd holds Prevent sleep while display is on whenever the display is on.
	selfProcess = "powerd"

	ageParts = 3
	minute   = 60
)

var (
	entryRe = regexp.MustCompile(`^\s+pid (\d+)\((.+?)\): \[0x[0-9a-f]+\] (\S+) (\w+) named: "(.*)"\s*$`)
	// behalfRe reads the pid an assertion was taken for out of the lines under its entry.
	behalfRe = regexp.MustCompile(`^\s+(?:Details:.* on behalf of (?:Process ID |'.*' \(pid )|Created for PID: )(\d+)`)

	errNoSection = errors.New("pmset output has no " + header + " section")
)

// entry is one assertion line of a sleep-preventing kind; age is -1 when unknown.
type entry struct {
	pid                 int
	process, kind, name string
	age                 int64
}

// Parse lists the holders of sleep assertions in out, in the order pmset prints them, one per pid.
func Parse(out []byte, now time.Time) ([]Holder, error) {
	lines := strings.Split(string(out), "\n")

	start := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == header })
	if start < 0 {
		return nil, errNoSection
	}

	holders := []Holder{}
	oldest := map[int]int64{}

	above := -1 // the holder of the entry the line is under, -1 under a skipped one

	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, kernelEnd) {
			break
		}

		e, ok := parseEntry(line)
		if !ok {
			switch {
			case strings.HasPrefix(strings.TrimSpace(line), "pid "):
				above = -1
			case above >= 0:
				setBehalf(&holders[above], line)
			}

			continue
		}

		i := slices.IndexFunc(holders, func(h Holder) bool { return h.PID == e.pid })
		if i < 0 {
			holders = append(holders, Holder{PID: e.pid, Process: e.process, Name: e.name})
			i = len(holders) - 1
			oldest[e.pid] = -1
		}

		if !slices.Contains(holders[i].Kinds, e.kind) {
			holders[i].Kinds = append(holders[i].Kinds, e.kind)
		}

		oldest[e.pid] = max(oldest[e.pid], e.age)
		above = i
	}

	for i := range holders {
		if age := oldest[holders[i].PID]; age >= 0 {
			holders[i].Since = now.Unix() - age
		}
	}

	return holders, nil
}

func setBehalf(h *Holder, line string) {
	m := behalfRe.FindStringSubmatch(line)
	if len(m) == 0 {
		return
	}

	if pid, err := strconv.Atoi(m[1]); err == nil {
		h.Behalf = pid
	}
}

// parseEntry reads an assertion line; ok is false for any other line, powerd's and kinds that do not hold the Mac awake.
func parseEntry(line string) (e entry, ok bool) {
	m := entryRe.FindStringSubmatch(line)
	if len(m) == 0 || m[2] == selfProcess || !keepsAwake(m[4]) {
		return entry{}, false
	}

	pid, err := strconv.Atoi(m[1])
	if err != nil {
		return entry{}, false
	}

	return entry{pid: pid, process: m[2], kind: m[4], name: m[5], age: parseAge(m[3])}, true
}

func keepsAwake(kind string) bool {
	switch kind {
	case "PreventUserIdleSystemSleep", "PreventSystemSleep", "PreventUserIdleDisplaySleep":
		return true
	}

	return false
}

// parseAge reads H+:MM:SS as seconds, -1 when it does not parse.
func parseAge(s string) int64 {
	parts := strings.Split(s, ":")
	if len(parts) != ageParts {
		return -1
	}

	var secs int64

	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n < 0 || (i > 0 && n >= minute) {
			return -1
		}

		secs = secs*minute + n
	}

	return secs
}
