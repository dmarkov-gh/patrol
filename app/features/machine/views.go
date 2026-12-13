package machine

type (
	// MachineView is the last hour of load: the samples, the processes of the latest one and those of the worst minute.
	MachineView struct { //nolint:revive // the page's type name
		Samples []LoadPoint  `json:"samples"`
		Now     []LoadProc   `json:"now"`
		Worst   *WorstMinute `json:"worst,omitempty"`
	}

	// LoadPoint is one sample in Unix seconds; one with no host (Host false) is a gap. Memory is in bytes, power in
	// watts, temperatures in °C.
	LoadPoint struct {
		At        int64      `json:"at"`
		Host      bool       `json:"host"`
		Tiers     []LoadTier `json:"tiers,omitempty"`
		RAMUsed   int64      `json:"ram_used,omitempty"`
		RAMTotal  int64      `json:"ram_total,omitempty"`
		SwapUsed  int64      `json:"swap_used,omitempty"`
		SwapTotal int64      `json:"swap_total,omitempty"`
		CPUTemp   float64    `json:"cpu_temp,omitempty"`
		GPUTemp   float64    `json:"gpu_temp,omitempty"`
		SysPower  float64    `json:"sys_power,omitempty"`
		CPUPower  float64    `json:"cpu_power,omitempty"`
		GPUPower  float64    `json:"gpu_power,omitempty"`
	}

	// LoadTier is one CPU cluster as the sample labels it; Active is 0..1.
	LoadTier struct {
		Label  string  `json:"label"`
		Active float64 `json:"active"`
	}

	// LoadProc is a process: CPU in percent of a core, RSS and footprint in bytes, and who started it. Footprint is nil
	// when unread; Over marks one above the swap limit.
	LoadProc struct {
		PID       int     `json:"pid"`
		CPU       float64 `json:"cpu"`
		RSS       int64   `json:"rss"`
		Footprint *int64  `json:"footprint,omitempty"`
		Over      bool    `json:"over,omitempty"`
		Command   string  `json:"command"`
		Owner     string  `json:"owner,omitempty"`
		Item      int64   `json:"item,omitempty"`
		Step      string  `json:"step,omitempty"`
		Session   string  `json:"session,omitempty"`
	}

	// WorstMinute is the clock minute (Unix seconds) of the highest mean CPU usage, in percent, and its processes.
	WorstMinute struct {
		At    int64      `json:"at"`
		CPU   float64    `json:"cpu"`
		Procs []LoadProc `json:"procs"`
	}
)
