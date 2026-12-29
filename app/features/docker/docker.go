// Package docker is the docker feature: its usage and disk reads, and the power of docker and kind.
package docker

import (
	"context"
	"sync"
	"time"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/devkube"
	"patrol/sdk/lifecycle"
	"patrol/sdk/standby"
)

// Name is the docker feature, which owns the jobs, the power command and the board keys.
const Name = "docker"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 260

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Order:     order,
		Role:      sdk.RoleRuntime,
		What:      "The docker daemon that checks and tests run in",
		Icon:      sdk.IconContainer,
		Ready:     []string{Name},
		Power:     &standby.Power{},
		Publishes: sdk.Kinds("power.*"),
		Checks:    []string{Name},
	}
}

// CmdPower is `power on|off FEATURE`, or `power start|stop FEATURE` while its switch is off; it only writes a row.
const CmdPower = "power"

// Board keys of the module's sections.
const (
	KeyPower = "power"
	KeyUsage = "docker_usage"
	KeyDisk  = "docker_disk"
)

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	config.Roster
	lifecycle.Force
	devkube.Waits
	// WorkDir is patrol's work dir, which holds the copies of the `patrol make` runs.
	WorkDir() string
}

// Config is the docker and kind sections; Exec replaces the commands the module runs, tests set it.
type Config struct {
	Standby *standby.Config
	Kind    *standby.Kind
	Exec    standby.Exec
}

// Docker is the module's state: the last view of each board key and the stops in flight.
type Docker struct {
	h Host
	c Config

	mu    sync.Mutex
	usage *DockerUsageView
	disk  *DockerDiskView
	// diskTimeouts is the disk reads in a row that ran out of their deadline.
	diskTimeouts int
	power        *PowerView
	// going is the features whose power stop is in flight, each since the stop's start.
	going map[string]time.Time
	// orphans is the containers of ended make runs, each since the sweep first saw it.
	orphans map[string]time.Time
}

// New is the module over h.
func New(h Host, c Config) *Docker {
	if c.Standby == nil {
		c.Standby = standby.DefaultConfig()
	}

	return &Docker{h: h, c: c}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	routes := []string{"patrol"}

	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{
			{ID: sdk.JobPower, Rank: 260, Class: sdk.JobClassLocal,
				Every: 30 * time.Second, Timeout: 5 * time.Minute,
				Label: "Power", Refresh: true,
				OwnDeadline: true, Does: []string{"reads the features with power", "starts what is needed", "stops what idles"}},
			{ID: JobDockerUsage, Rank: 270, Class: sdk.JobClassLocal,
				Every: 2 * time.Minute, Timeout: 30 * time.Second,
				Label: "Docker usage", Refresh: true,
				Does: []string{"reads containers and stats", "reads kind namespaces"}},
			{ID: JobDockerDisk, Rank: 280, Class: sdk.JobClassLocal,
				Every: time.Hour, Timeout: 31 * time.Minute,
				Label: "Docker disk",
				Does:  []string{"reads docker disk use", "reads reclaimable space"}},
		},
		Keeps: sdk.Owned{Tables: []string{"power"}},
		Commands: []sdk.Command{sdk.PageCommand(CmdPower, sdk.Enum("action", "on", "off", "start", "stop"),
			sdk.Field("feature", sdk.ArgSlug))},
		Sections: []sdk.BoardSection{
			{Key: KeyUsage, Routes: routes, Keeper: true, View: (*DockerUsageView)(nil)},
			{Key: KeyDisk, Routes: routes, Keeper: true, View: (*DockerDiskView)(nil)},
			{Key: KeyPower, Routes: routes, Keeper: true, View: (*PowerView)(nil)},
		},
		Switches: []sdk.Switch{{Key: "docker-power", Doc: "Whether patrol starts docker when work needs it and stops it when idle",
			Default: sdk.StateOff, Store: "patrol.db: power", Advised: true,
			Values: sdk.Choices(CmdPower, "action", map[string]string{"feature": Name}, sdk.StateOn, sdk.StateOff)}},
	}
}

// Module is Declaration with the runs, the power command and the sections' builds set.
func (d *Docker) Module() sdk.Module {
	m := Declaration()
	runs := map[string]func(context.Context) error{
		sdk.JobPower: d.refreshPower, JobDockerUsage: d.refreshUsage, JobDockerDisk: d.refreshDisk,
	}

	for i := range m.Jobs {
		m.Jobs[i].Run = runs[m.Jobs[i].ID]
	}

	m.Commands[0].Run = d.command

	builds := map[string]func(context.Context) (any, error){
		KeyUsage: func(context.Context) (any, error) { return d.usageView(), nil },
		KeyDisk:  func(context.Context) (any, error) { return d.diskView(), nil },
		KeyPower: func(context.Context) (any, error) { return d.powerViewLast(), nil },
	}

	for i := range m.Sections {
		m.Sections[i].Build = builds[m.Sections[i].Key]
	}

	m.Asleep = d.Asleep
	m.Switches[0].IsSet = sdk.SetByRow(d.h, Name, `SELECT count(*) FROM power WHERE feature = ? AND by <> ''`, Name)
	m.Switches[0].InEffect = sdk.StateByRow(d.h, Name, `SELECT count(*) FROM power WHERE feature = ? AND "on" = 1`, Name)

	return m
}

// command is the page's power command: it writes the row, then has the power job read it.
func (d *Docker) command(ctx context.Context, arg string) (bool, error) {
	err := d.setPower(ctx, arg)

	d.h.RunNow(sdk.JobPower)

	return false, err
}

func (d *Docker) usageView() *DockerUsageView {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.usage
}

func (d *Docker) diskView() *DockerDiskView {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.disk
}

func (d *Docker) powerViewLast() *PowerView {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.power
}
