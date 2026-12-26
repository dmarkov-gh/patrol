package awake

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"patrol/internal/testkit"
)

var now = time.Unix(1_800_000_000, 0)

func TestHold(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	bin, argv := filepath.Join(dir, "caffeinate"), filepath.Join(dir, "argv")
	script := "#!/bin/sh\necho $$ \"$@\" >" + argv + ".tmp && mv " + argv + ".tmp " + argv + "\nexec sleep 60\n"

	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		cmd  *exec.Cmd
		mark string
	}{{pidCommand(bin, 4242), "patrol-caffeinate"}, {modeCommand(bin, ModeSystem, 4242, 0), "patrol-awake"}} {
		if c.cmd.Path != bin || c.cmd.Args[0] != c.mark {
			t.Errorf("%s %q, want %s under %s", c.cmd.Path, c.cmd.Args, bin, c.mark)
		}
	}

	release, err := hold(pidCommand(bin, 4242))
	if err != nil {
		t.Fatal(err)
	}

	defer release()

	own, args, _ := strings.Cut(awaitFile(t, argv), " ")
	if args != "-i -w 4242\n" {
		t.Fatalf("argv %q", args)
	}

	pid, err := strconv.Atoi(own)
	if err != nil {
		t.Fatal(err)
	}

	if sid, sidErr := unix.Getsid(pid); sidErr != nil || sid != pid {
		t.Fatalf("session %d of %d, %v", sid, pid, sidErr)
	}

	release()
	release()

	if err = syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("after release: %v, want ESRCH", err)
	}

	if _, err = hold(command(markPatrol, filepath.Join(dir, "missing"), "-i")); err == nil {
		t.Fatal("a missing binary held")
	}
}

func TestHoldRun(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	bin, outer, inner := filepath.Join(dir, "caffeinate"), filepath.Join(dir, "outer"), filepath.Join(dir, "inner")
	// As caffeinate: -i runs the utility, -w waits for the pid.
	script := "#!/bin/sh\nif [ \"$1\" = -i ]; then echo $$ $1 >" + outer + "; shift; exec \"$@\"; fi\n" +
		"echo \"$@\" >" + inner + ".tmp && mv " + inner + ".tmp " + inner + "\nwhile kill -0 $2 2>/dev/null; do sleep 0.02; done\n"

	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	run := exec.CommandContext(t.Context(), "cat")

	stdin, err := run.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = run.Start(); err != nil {
		t.Fatal(err)
	}

	if args := runCommand(bin, 4242, time.Second).Args; args[0] != markPatrol || args[len(args)-1] != markPatrol {
		t.Fatalf("unmarked %q", args)
	}

	release, err := holdRun(bin, run.Process.Pid, time.Second)
	if err != nil {
		t.Fatal(err)
	}

	defer release()

	if got, want := awaitFile(t, inner), "-w "+strconv.Itoa(run.Process.Pid)+"\n"; got != want {
		t.Fatalf("inner argv %q, want %q", got, want)
	}

	own, flags, _ := strings.Cut(awaitFile(t, outer), " ")
	if flags != "-i\n" {
		t.Fatalf("flags %q", flags)
	}

	pid, err := strconv.Atoi(own)
	if err != nil {
		t.Fatal(err)
	}

	ended := time.Now()

	if err = errors.Join(stdin.Close(), run.Wait()); err != nil {
		t.Fatal(err)
	}

	testkit.Eventually(t, "the hold ends by itself", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })

	if after := time.Since(ended); after < time.Second {
		t.Fatalf("the hold outlasted the run by %v", after)
	}

	// A release while the run lives ends the inner process too.
	waited := filepath.Join(dir, "waited")
	script = "#!/bin/sh\nif [ \"$1\" = -i ]; then shift; exec \"$@\"; fi\n" +
		"echo $$ >" + waited + ".tmp && mv " + waited + ".tmp " + waited + "\nexec sleep 60\n"

	if err = os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	live, err := holdRun(bin, os.Getpid(), time.Second)
	if err != nil {
		t.Fatal(err)
	}

	defer live()

	waiter, err := strconv.Atoi(strings.TrimSpace(awaitFile(t, waited)))
	if err != nil {
		t.Fatal(err)
	}

	live()
	testkit.Eventually(t, "the inner process ends", func() bool { return errors.Is(syscall.Kill(waiter, 0), syscall.ESRCH) })
}

func TestKeeperLinger(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		held := 0
		k := NewKeeper(func(int) (func(), error) {
			held++

			return func() { held-- }, nil
		})

		want := func(step string, after time.Duration, wantHeld int) {
			t.Helper()

			time.Sleep(after)
			synctest.Wait()

			if held != wantHeld {
				t.Fatalf("%s: %d held, want %d", step, held, wantHeld)
			}
		}

		release := k.Hold()

		k.Linger()
		release()
		want("lingering", LingerFor-time.Second, 1)
		k.Linger()
		want("extended", LingerFor-time.Second, 1)
		want("over", time.Second, 0)

		k.Linger()
		resume := k.Drop()

		want("dropped", 0, 0)
		time.Sleep(LingerFor)
		synctest.Wait()
		resume()
		want("resumed without holders", 0, 0)
	})
}

func awaitFile(t *testing.T, file string) string {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got, err := os.ReadFile(file); err == nil {
			return string(got)
		}

		if time.Now().After(deadline) {
			t.Fatal("the binary did not run")
		}
	}
}

func TestKeeper(t *testing.T) {
	t.Parallel()

	var takes, held int

	fail := true
	k := NewKeeper(func(pid int) (func(), error) {
		if pid != os.Getpid() {
			t.Errorf("pid %d", pid)
		}

		if fail {
			return nil, os.ErrNotExist
		}

		takes++
		held++

		return func() { held-- }, nil
	})

	want := func(step string, wantTakes, wantHeld int) {
		t.Helper()

		if takes != wantTakes || held != wantHeld {
			t.Fatalf("%s: %d takes, %d held; want %d, %d", step, takes, held, wantTakes, wantHeld)
		}
	}

	first := k.Hold()

	want("failed take", 0, 0)

	fail = false
	second := k.Hold()

	want("retried", 1, 1)

	first()
	first()
	want("one holder left", 1, 1)
	second()
	want("none left", 1, 0)

	third := k.Hold()
	resume := k.Drop()

	want("dropped", 2, 0)

	fourth := k.Hold()

	want("held while dropped", 2, 0)
	resume()
	want("resumed", 3, 1)

	resume, again := k.Drop(), k.Drop()

	resume()
	resume()
	want("one of two drops resumed", 3, 0)
	again()
	want("both resumed", 4, 1)

	resume = k.Drop()

	third()
	fourth()
	resume()
	want("resumed without holders", 4, 0)
}

func TestParseFixture(t *testing.T) {
	t.Parallel()

	out, err := os.ReadFile("testdata/assertions.txt")
	if err != nil {
		t.Fatal(err)
	}

	got, err := Parse(out, now)
	if err != nil {
		t.Fatal(err)
	}

	idle := []string{"PreventUserIdleSystemSleep"}

	want := []Holder{
		{
			PID: 1234, Process: "caffeinate", Name: "caffeinate command-line tool",
			Kinds: []string{"PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep", "PreventSystemSleep"},
			Since: now.Unix() - (2*3600 + 39*60 + 45),
		},
		{PID: 2001, Process: "caffeinate", Name: "caffeinate command-line tool", Kinds: idle, Since: now.Unix() - 30, Behalf: 900},
		{PID: 2002, Process: "caffeinate", Name: "caffeinate command-line tool", Kinds: idle, Since: now.Unix() - 20, Behalf: 2000},
		// The skipped entry below it keeps its Details to itself.
		{PID: 700, Process: "cmux", Name: "cmux Keep Mac Awake", Kinds: idle, Since: now.Unix() - (35*60 + 52)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("holders = %+v, want %+v", got, want)
	}
}

func TestParseHandoff(t *testing.T) {
	t.Parallel()

	out := []byte(`Listed by owning process:
   pid 421(sharingd): [0x0005e0a00001a001] 00:00:12 PreventUserIdleSystemSleep named: "Handoff"
	Timeout will fire in 20 secs Action=TimeoutActionRelease
   pid 360(powerd): [0x0005e06f0001938e] 02:39:49 PreventUserIdleSystemSleep named: "Powerd - Prevent sleep while display is on"
Kernel Assertions: 0x100=MAGICWAKE
   pid 99(late): [0x1] 00:00:01 PreventSystemSleep named: "after the section"
`)

	got, err := Parse(out, now)
	if err != nil {
		t.Fatal(err)
	}

	want := []Holder{{PID: 421, Process: "sharingd", Name: "Handoff", Kinds: []string{"PreventUserIdleSystemSleep"}, Since: now.Unix() - 12}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("holders = %+v, want %+v", got, want)
	}
}

func TestParseNoHolders(t *testing.T) {
	t.Parallel()

	out := []byte(`Listed by owning process:
   pid 360(powerd): [0x0005e06f0001938e] 02:39:49 PreventUserIdleSystemSleep named: "Powerd - Prevent sleep while display is on"
   pid 360(powerd): [0x000601c6000998ab] 00:05:40 UserIsActive named: "useractive"
	Timeout will fire in 259 secs Action=TimeoutActionRelease
   pid 416(WindowServer): [0x0005ea670009953a] 00:04:59 UserIsActive named: "tickle"
`)

	got, err := Parse(out, now)
	if err != nil {
		t.Fatal(err)
	}

	if got == nil || len(got) != 0 {
		t.Fatalf("holders = %#v, want an empty non-nil slice", got)
	}
}

func TestParseBadOutput(t *testing.T) {
	t.Parallel()

	for _, out := range []string{"", "pmset: command not found\n"} {
		if _, err := Parse([]byte(out), now); err == nil {
			t.Errorf("Parse(%q) = nil error", out)
		}
	}
}

func TestParseAges(t *testing.T) {
	t.Parallel()

	line := func(age string) []byte {
		return []byte("Listed by owning process:\n   pid 7(tool): [0x1] " + age + " PreventSystemSleep named: \"x\"\n")
	}

	for age, want := range map[string]int64{
		"100:00:00": now.Unix() - 360000,
		"00:00:00":  now.Unix(),
		"bogus":     0,
		"01:99:00":  0,
	} {
		got, err := Parse(line(age), now)
		if err != nil || len(got) != 1 {
			t.Fatalf("age %q: %+v, %v", age, got, err)
		}

		if got[0].Since != want {
			t.Errorf("age %q: Since = %d, want %d", age, got[0].Since, want)
		}
	}
}

func TestClassify(t *testing.T) {
	t.Parallel()

	const (
		commands = `    1     0 /sbin/launchd
   10     1 patrol-caffeinate -i -w 50
   20    21 patrol-caffeinate -i /bin/sh -c "$0" -w "$1"; exec sleep "$2" /usr/bin/caffeinate 50 120 patrol-caffeinate
   21     1 sleep 120
   22    23 /usr/bin/caffeinate -w 50
   23     1 /bin/sh -c "$0" -w "$1"; exec sleep "$2" /usr/bin/caffeinate 50 120 patrol-caffeinate
   30     1 patrol-awake -i -s -w 50
   40    41 caffeinate -w 42
   41     1 -zsh
   42     1 /opt/x
   50    51 caffeinate -t 60
   51     1 /Applications/My App.app/Contents/MacOS/My App
   60     1 caffeinate -t 60
`
		comms = `   41 -zsh
   42 /usr/local/bin/rsync
   51 /Applications/My App.app/Contents/MacOS/My App
`
	)

	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if strings.Contains(args[len(args)-1], "command") {
			return []byte(commands), nil
		}

		return []byte(comms), nil
	}

	held := func() []Holder {
		pids := []int{10, 20, 22, 30, 40, 50, 60, 99}
		hs := make([]Holder, 0, len(pids)+2)
		hs = append(hs, Holder{PID: 1, Process: "cmux", Name: "cmux Keep Mac Awake"}, Holder{PID: 2, Process: "cmux", Name: "other"})

		for _, pid := range pids {
			hs = append(hs, Holder{PID: pid, Process: "caffeinate"})
		}

		hs[6].Behalf = 42

		return hs
	}

	got, err := Classify(t.Context(), run, held())
	if err != nil {
		t.Fatal(err)
	}

	lines := make([]string, 0, len(got))
	for _, h := range got {
		lines = append(lines, strconv.Itoa(h.PID)+" "+h.Cause+" "+h.For)
	}

	want := []string{"1 cmux ", "2  ", "10 patrol ", "20 patrol ", "22 patrol ", "30 mode ", "40  rsync", "50  My App", "60  "}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("causes %q, want %q", lines, want)
	}

	failed := func(context.Context, string, ...string) ([]byte, error) { return nil, os.ErrPermission }

	got, err = Classify(t.Context(), failed, held())
	if !errors.Is(err, os.ErrPermission) || len(got) != len(held()) || got[0].Cause != CauseCmux {
		t.Fatalf("failed ps: %+v, %v", got, err)
	}

	for _, h := range got[1:] {
		if h.Cause != "" {
			t.Errorf("failed ps marks %d as %s", h.PID, h.Cause)
		}
	}
}

func TestUserHold(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		mode Mode
		d    time.Duration
		want string
	}{
		{ModeSystem, 0, "-i -s"},
		{ModeDisplay, 0, "-d -i -s"},
		{ModeSystem, 90*time.Minute + 500*time.Millisecond, "-i -s -t 5401"},
	} {
		if got := strings.Join(modeFlags(c.mode, c.d), " "); got != c.want {
			t.Errorf("modeFlags(%q, %v) = %q, want %q", c.mode, c.d, got, c.want)
		}
	}

	synctest.Test(t, func(t *testing.T) {
		type take struct {
			mode Mode
			d    time.Duration
		}

		var takes []take

		held := 0
		u := NewUserHold(func(mode Mode, pid int, d time.Duration) (func(), error) {
			if pid != os.Getpid() {
				t.Errorf("pid %d", pid)
			}

			takes = append(takes, take{mode, d})
			held++

			return func() { held-- }, nil
		})

		want := func(step string, wantTakes []take, wantHeld int) {
			t.Helper()

			if !reflect.DeepEqual(takes, wantTakes) || held != wantHeld {
				t.Fatalf("%s: takes %+v, %d held; want %+v, %d", step, takes, held, wantTakes, wantHeld)
			}
		}

		if err := u.Set(ModeSystem, time.Time{}); err != nil {
			t.Fatal(err)
		}

		want("no end", []take{{ModeSystem, 0}}, 1)

		if err := u.Set(ModeDisplay, time.Now().Add(4*time.Hour)); err != nil {
			t.Fatal(err)
		}

		want("replaced", []take{{ModeSystem, 0}, {ModeDisplay, 4 * time.Hour}}, 1)

		resume := u.Drop()

		want("dropped", takes, 0)
		time.Sleep(time.Hour)
		resume()
		want("resumed", []take{{ModeSystem, 0}, {ModeDisplay, 4 * time.Hour}, {ModeDisplay, 3 * time.Hour}}, 1)

		if err := u.Set(ModeOff, time.Time{}); err != nil {
			t.Fatal(err)
		}

		want("off", takes, 0)

		if err := u.Set(ModeSystem, time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}

		want("past end", takes, 0)
	})
}

func TestParseBattery(t *testing.T) {
	t.Parallel()

	const source = "Now drawing from '"

	file, err := os.ReadFile("testdata/battery.txt")
	if err != nil {
		t.Fatal(err)
	}

	// The estimate is spelled by pmset's own format, `; %d:%d%d remaining` in /usr/bin/pmset; the others are its output.
	saved := strings.Split(string(file), source)[1:]
	if len(saved) != 3 {
		t.Fatalf("%d saved outputs, want 3", len(saved))
	}

	for _, c := range []struct {
		name, out string
		want      Battery
	}{
		{"on mains", source + saved[0], Battery{Present: true, Percent: 80}},
		{"no estimate", source + saved[1], Battery{Present: true, OnBattery: true, Percent: 80}},
		{"an estimate", source + saved[2], Battery{Present: true, OnBattery: true, Percent: 80, Left: 4*60 + 7}},
		{"a zero estimate", source + strings.Replace(saved[2], "4:07", "0:00", 1), Battery{Present: true, OnBattery: true, Percent: 80}},
		{"no battery", "Now drawing from 'AC Power'\n", Battery{}},
	} {
		if got, perr := parseBattery([]byte(c.out)); perr != nil || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, perr, c.want)
		}
	}

	for _, out := range []string{"", "pmset: broken\n", "Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\tfull\n"} {
		if _, perr := parseBattery([]byte(out)); !errors.Is(perr, errBattery) || !strings.Contains(perr.Error(), strconv.Quote(out)) {
			t.Errorf("parseBattery(%q) = %v, want an error quoting it", out, perr)
		}
	}
}

func TestScreen(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name           string
		ioreg, display string
		displayErr     error
		locked, off    bool
	}{
		{"unlocked, on", `"IOConsoleLocked" = No`, "0\n", nil, false, false},
		{"locked, off", `"IOConsoleLocked" = Yes`, "1\n", nil, true, true},
		{"osascript failed", `"IOConsoleLocked" = Yes`, "", os.ErrDeadlineExceeded, true, false},
	} {
		run := func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "osascript" {
				return []byte(c.display), c.displayErr
			}

			return []byte(c.ioreg), nil
		}

		locked, off, err := Screen(t.Context(), run)
		if err != nil || locked != c.locked || off != c.off {
			t.Errorf("%s: locked %v, off %v, %v; want %v, %v", c.name, locked, off, err, c.locked, c.off)
		}
	}

	failed := func(context.Context, string, ...string) ([]byte, error) { return nil, os.ErrPermission }
	if _, _, err := Screen(t.Context(), failed); err == nil {
		t.Error("a failed ioreg read nothing wrong")
	}
}
