// Package awake reads what keeps the Mac from sleeping out of `pmset -g assertions` and holds it out of idle sleep.
package awake

import (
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

var errNoHold = errors.New("no sleep assertion off darwin")

// Hold keeps the Mac out of idle sleep while pid lives, or until release.
func Hold(pid int) (release func(), err error) {
	if runtime.GOOS != "darwin" {
		return nil, errNoHold
	}

	return hold(caffeinate, pid)
}

func hold(bin string, pid int) (release func(), err error) {
	cmd := exec.Command(bin, "-i", "-w", strconv.Itoa(pid)) //nolint:noctx // our own argv; it outlives patrol with pid
	// In a session of its own it survives a hang-up of patrol's terminal, as a detached run does.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", bin, err)
	}

	done := make(chan struct{})

	go func() {
		_ = cmd.Wait()

		close(done)
	}()

	return sync.OnceFunc(func() {
		_ = cmd.Process.Kill()

		<-done
	}), nil
}

// Keeper is one hold on this process, shared by its holders.
type Keeper struct {
	mu      sync.Mutex
	take    func(pid int) (func(), error)
	holders int
	dropped bool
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

// Drop ends the hold and takes none until resume.
func (k *Keeper) Drop() (resume func()) {
	k.mu.Lock()
	defer k.mu.Unlock()

	k.dropped = true
	k.letGo()

	return func() {
		k.mu.Lock()
		defer k.mu.Unlock()

		k.dropped = false
		k.retake()
	}
}

func (k *Keeper) retake() {
	if k.dropped || k.holders == 0 || k.release != nil {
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

// Holder is one process holding sleep assertions; Since is 0 when its age is unknown.
type Holder struct {
	PID     int
	Process string
	Kinds   []string
	Name    string
	Since   int64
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

	for _, line := range lines[start+1:] {
		if strings.HasPrefix(line, kernelEnd) {
			break
		}

		e, ok := parseEntry(line)
		if !ok {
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
	}

	for i := range holders {
		if age := oldest[holders[i].PID]; age >= 0 {
			holders[i].Since = now.Unix() - age
		}
	}

	return holders, nil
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
