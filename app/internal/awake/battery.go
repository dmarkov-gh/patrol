package awake

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	batteryTimeout = 2 * time.Second
	onBattery      = "Battery"
	internalCell   = "-InternalBattery-"
)

var (
	sourceRe = regexp.MustCompile(`^Now drawing from '(AC|Battery|UPS) Power'\s*$`)
	chargeRe = regexp.MustCompile(`^\s*-InternalBattery-\d+ .*?(\d{1,3})%;`)
	leftRe   = regexp.MustCompile(`; (\d+):(\d{2}) remaining`)

	errBattery = errors.New("unexpected battery reply")
)

// Battery is the Mac's own battery; Left is the minutes left, 0 with no estimate.
type Battery struct {
	Present, OnBattery bool
	Percent, Left      int
}

// ReadBattery reads `pmset -g batt`; a Mac without a battery has none Present and no error.
func ReadBattery(ctx context.Context, run Exec) (Battery, error) {
	ctx, cancel := context.WithTimeout(ctx, batteryTimeout)
	defer cancel()

	out, err := run(ctx, "pmset", "-g", "batt")
	if err != nil {
		return Battery{}, fmt.Errorf("read the battery: %w", err)
	}

	return parseBattery(out)
}

func parseBattery(out []byte) (Battery, error) {
	head, rest, _ := strings.Cut(string(out), "\n")

	source := sourceRe.FindStringSubmatch(head)
	if source == nil {
		return Battery{}, fmt.Errorf("%w: %q", errBattery, out)
	}

	b := Battery{OnBattery: source[1] == onBattery}

	for line := range strings.Lines(rest) {
		if !strings.HasPrefix(strings.TrimSpace(line), internalCell) {
			continue
		}

		m := chargeRe.FindStringSubmatch(line)
		if m == nil {
			return Battery{}, fmt.Errorf("%w: %q", errBattery, out)
		}

		b.Present = true
		b.Percent, _ = strconv.Atoi(m[1])

		if m = leftRe.FindStringSubmatch(line); m != nil {
			hours, _ := strconv.Atoi(m[1])
			minutes, _ := strconv.Atoi(m[2])
			b.Left = hours*minute + minutes
		}

		break
	}

	return b, nil
}
