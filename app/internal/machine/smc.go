package machine

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A CPU reading outside these °C is a sensor that is off or broken.
const (
	minPlausible = 10
	maxPlausible = 150
)

var errNoReading = errors.New("no plausible CPU temperature")

// HottestCPU is the hottest CPU sensor of the SMC in °C, read without root.
func HottestCPU(ctx context.Context) (float64, error) {
	temps, err := readCPUTemps(ctx)
	if err != nil {
		return 0, fmt.Errorf("smc: %w", err)
	}

	top, err := hottest(temps)
	if err != nil {
		return 0, fmt.Errorf("smc: %w of %d readings", err, len(temps))
	}

	return top, nil
}

// isCPUKey says the SMC key is a CPU temperature: the keys macmon 0.12.3 averages into cpu_temp_avg.
func isCPUKey(key string) bool {
	return strings.HasPrefix(key, "Tp") || strings.HasPrefix(key, "Te") ||
		strings.HasPrefix(key, "Ts") && !strings.HasSuffix(key, "P")
}

func hottest(temps []float64) (float64, error) {
	top := 0.0

	for _, t := range temps {
		if t > minPlausible && t <= maxPlausible {
			top = max(top, t)
		}
	}

	if top == 0 {
		return 0, errNoReading
	}

	return top, nil
}
