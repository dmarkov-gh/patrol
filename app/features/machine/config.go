package machine

import (
	"time"

	"patrol/sdk"
)

// Section is the machine section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	MachineCPUStop      int           `yaml:"machine_cpu_stop" doc:"the busiest CPU cluster's busy percent that overloads the Mac"`
	MachineSwapStop     int           `yaml:"machine_swap_stop" doc:"swap GiB overloading the Mac; a larger footprint marks its row"`
	MachinePressureStop int           `yaml:"machine_pressure_stop" doc:"the memory pressure in percent above which the Mac is overloaded"`
	MachineTempStop     int           `yaml:"machine_temp_stop" doc:"the CPU temperature in °C above which the Mac is overloaded"`
	MachineSampleKeep   time.Duration `yaml:"machine_sample_keep" doc:"how long a Mac sample and its processes stay"`
	MacmonTimeout       time.Duration `yaml:"macmon_timeout" doc:"how long macmon may take before the sample goes on without it"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
