package docker

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/standby"
)

// States of the kind namespaces on the panel.
const (
	namespacesUp        = "up"
	namespacesDown      = "down"
	namespacesUnmanaged = "unmanaged"

	usageKey = "docker-usage"
	diskKey  = "docker-disk"

	// readReserve is the part of a job's time a read leaves unused: one in readReserve.
	readReserve = 3
)

// running says the docker feature is ready; the usage jobs start nothing, take no need and leave every idle clock.
func (d *Docker) running() bool {
	return d.h.Store(Name) != nil && d.h.Ready(Name)
}

func (d *Docker) setUsage(v *DockerUsageView) {
	d.mu.Lock()
	d.usage = v
	d.mu.Unlock()

	d.h.Push(KeyUsage)
}

func (d *Docker) setDisk(v *DockerDiskView) {
	d.mu.Lock()
	d.disk = v
	d.mu.Unlock()

	d.h.Push(KeyDisk)
}

// down says, after a failed read, that patrol holds the feature asleep or its ready checks, run now, do not read up; a
// done ctx says nothing, so a job timeout is reported.
func (d *Docker) down(ctx context.Context, feature string) bool {
	if ctx.Err() != nil {
		return false
	}

	if _, asleep := d.Asleep(ctx)[feature]; !asleep {
		ready := d.h.Features()[feature].Ready
		if len(ready) == 0 {
			return false
		}

		reg := d.h.CheckRegistry()
		standby.RunChecks(ctx, reg, ready)

		if ctx.Err() != nil || standby.ReadsUp(reg, ready) {
			return false
		}
	}

	_ = d.h.ApplyChecks(ctx, time.Now())

	return true
}

// readContext ends before ctx, so a hung read leaves down the time to run the checks.
func readContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}

	left := time.Until(deadline)

	return context.WithTimeout(ctx, left-left/readReserve)
}

// refreshUsage reads the containers, their CPU and memory, and the kind namespaces. With docker down it clears what it
// showed.
func (d *Docker) refreshUsage(ctx context.Context) error {
	if d.h.Store(Name) == nil {
		return nil
	}

	now := time.Now().Unix()

	if !d.running() {
		d.showUsageDown(now)

		return nil
	}

	units := d.powerUnits()
	v := &DockerUsageView{Up: true, At: now}

	rctx, cancel := readContext(ctx)
	defer cancel()

	containersErr := d.readContainers(rctx, units, v)
	namespacesErr := d.readNamespaces(rctx, units, &v.Namespaces)

	if (containersErr != nil || namespacesErr != nil) && d.down(ctx, Name) {
		d.showUsageDown(now)

		return nil
	}

	if namespacesErr != nil && d.down(ctx, d.cluster()) {
		v.Namespaces, namespacesErr = NamespacesView{State: namespacesDown}, nil
	}

	d.setUsage(v)
	d.reportRead(ctx, usageKey, "docker usage", errors.Join(containersErr, namespacesErr))

	return nil
}

func (d *Docker) showUsageDown(now int64) {
	d.setUsage(&DockerUsageView{At: now, Namespaces: NamespacesView{State: d.namespacesDown()}})
	d.h.Dismiss(usageKey)
}

// namespacesDown is the state of the namespaces while docker is down: unmanaged without a kind cluster to read.
func (d *Docker) namespacesDown() string {
	if d.c.Kind == nil {
		return namespacesUnmanaged
	}

	return namespacesDown
}

// readContainers fills v from `docker ps` and `docker stats`; a failed list leaves the section empty with its error, and
// stats without it are not read, as they join to the list.
func (d *Docker) readContainers(ctx context.Context, units *standby.Units, v *DockerUsageView) error {
	out, err := units.Run(ctx, d.c.Standby.Ps)
	if err != nil {
		v.Error = err.Error()

		return err
	}

	owner := standby.Owner{Label: standby.MakeLabelKey}
	if d.c.Kind != nil {
		owner.Cluster = d.c.Kind.Cluster
	}

	list, err := standby.ParseContainers(out, owner)
	if err != nil {
		v.Error = err.Error()

		return err
	}

	for i := range list {
		c := &list[i]

		switch {
		case !c.Running:
			v.Stopped++
		case c.Mine:
			v.Running++
		default:
			v.Running++
			v.Foreign = append(v.Foreign, ContainerRow{Name: c.Name, Image: c.Image, Cluster: c.Cluster, Since: c.Created})
		}
	}

	slices.SortFunc(v.Foreign, func(a, b ContainerRow) int { return cmp.Compare(a.Name, b.Name) })

	return d.readUse(ctx, units, list, v)
}

func (d *Docker) readUse(ctx context.Context, units *standby.Units, list []standby.Container, v *DockerUsageView) error {
	out, err := units.Run(ctx, d.c.Standby.Stats)
	if err == nil {
		var use standby.Use

		if use, err = standby.ParseStats(out, list); err == nil {
			v.CPU, v.Mem, v.MemLimit = use.CPU, use.Mem, use.MemLimit
			v.KindCPU, v.KindMem, v.KindNodes = use.KindCPU, use.KindMem, use.KindNodes

			return nil
		}
	}

	v.UseError = err.Error()

	return err
}

// readNamespaces fills ns from kubectl, only while the kind feature is ready.
func (d *Docker) readNamespaces(ctx context.Context, units *standby.Units, ns *NamespacesView) error {
	kind := d.c.Kind
	if kind == nil {
		ns.State = namespacesUnmanaged

		return nil
	}

	if !d.h.Ready(d.cluster()) {
		ns.State = namespacesDown

		return nil
	}

	ns.State = namespacesUp

	base := []string{"kubectl", "--context", "kind-" + kind.Cluster, "get"}

	nsOut, err := units.Run(ctx, append(slices.Clone(base), "namespaces", "-o", "json"))
	if err != nil {
		ns.Error = err.Error()

		return err
	}

	podOut, err := units.Run(ctx, append(slices.Clone(base), "pods", "-A", "-o", "json"))
	if err != nil {
		ns.Error = err.Error()

		return err
	}

	list, err := standby.ParseNamespaces(nsOut, podOut, kind.SystemNamespaces)
	if err != nil {
		ns.Error = err.Error()

		return err
	}

	for i := range list {
		ns.Rows = append(ns.Rows, NamespaceRow{Name: list[i].Name, Pods: list[i].Pods, NotReady: list[i].NotReady})
	}

	return nil
}

// reportRead lists a failed read under key in Problems and drops the entry once the read succeeds.
func (d *Docker) reportRead(ctx context.Context, key, what string, err error) {
	if err != nil {
		d.h.Failf(ctx, key, "%s: %v", what, err)

		return
	}

	d.h.Dismiss(key)
}

// refreshDisk reads `docker system df`; with docker down it clears what it showed.
func (d *Docker) refreshDisk(ctx context.Context) error {
	if d.h.Store(Name) == nil {
		return nil
	}

	v := &DockerDiskView{At: time.Now().Unix()}

	var err error

	if d.running() {
		v.Up = true

		rctx, cancel := readContext(ctx)
		defer cancel()

		switch err = d.readDisk(rctx, v); {
		case err == nil:
		case d.down(ctx, Name):
			v.Up, err = false, nil
		default:
			v.Error = err.Error()
		}
	}

	d.setDisk(v)
	d.reportRead(ctx, diskKey, "docker disk", err)

	return nil
}

func (d *Docker) readDisk(ctx context.Context, v *DockerDiskView) error {
	out, err := d.powerUnits().Run(ctx, d.c.Standby.Df)
	if err != nil {
		return err
	}

	rows, err := standby.ParseDisk(out)
	if err != nil {
		return err
	}

	for i := range rows {
		r := &rows[i]
		v.Rows = append(v.Rows, DiskRow{
			Type: r.Type, Size: r.Size, Reclaimable: r.Reclaimable, Percent: r.Percent, Active: r.Active, Total: r.Total,
		})
	}

	return nil
}

// cluster is the feature that provides the cluster role.
func (d *Docker) cluster() string { return sdk.OfRoleIn(d.h.Features(), sdk.RoleCluster) }
