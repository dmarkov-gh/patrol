package patrol

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/features"
)

var errNoDB = errors.New("no database")

// The states of the `feature` command that move the sidebar block only.
const (
	verbShow = "show"
	verbHide = "hide"
)

// syncKnown records the features of this build and turns off the new ones, which then wait for the user.
func (p *Patrol) syncKnown(ctx context.Context) error {
	if p.db == nil {
		return nil
	}

	waiting, err := features.SyncKnown(ctx, p.db, p.cfg.Features, p.manifest.Names())
	if err != nil {
		return err
	}

	for _, name := range waiting {
		p.board.Sayf("%s is new, waits to be turned on", name)
	}

	return nil
}

// switched says the feature is off by its switch, itself or through a need.
func (p *Patrol) switched(feature string) bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	return p.feat[feature].OffBy != ""
}

// switchedBy is the feature whose switch holds the feature down, "" when it is on.
func (p *Patrol) switchedBy(feature string) string {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	return p.feat[feature].OffBy
}

// offReason is why the feature is off by a switch, "" when it is on.
func (p *Patrol) offReason(feature string) string {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	return features.OffWhy(p.feat[feature].OffBy, p.feat[feature].New)
}

// Switch is `feature on|off|show|hide NAME`: it turns the feature off or on, or shows or hides its sidebar block, and
// applies the features at once.
func (p *Patrol) Switch(ctx context.Context, arg string) error {
	verb, name, _ := strings.Cut(arg, " ")
	if _, ok := p.cfg.Features[name]; !ok {
		return fmt.Errorf("no feature %q", name)
	}

	if p.db == nil {
		return errNoDB
	}

	switch verb {
	case verbShow, verbHide:
		if err := p.setHidden(ctx, name, verb == verbHide); err != nil {
			return err
		}

		return p.ApplyChecks(ctx, time.Now())
	}

	was := p.offNow()

	if err := p.setOff(ctx, name, verb == "off"); err != nil {
		return err
	}

	if err := p.ApplyChecks(ctx, time.Now()); err != nil {
		return err
	}

	p.dismissSwitched(ctx)

	var errs []error

	p.switchModules(ctx, func(_ string, err error) { errs = append(errs, err) })

	if err := errors.Join(errs...); err != nil {
		return err
	}

	for _, n := range slices.Sorted(maps.Keys(was)) {
		if p.switched(n) {
			continue
		}

		if ids := p.takeSwitchedJobs(n); len(ids) > 0 {
			p.runStaggered(ids)
		}
	}

	return nil
}

// setOff records the feature as turned off by the user, a new one too, or deletes the record; a core feature stays on.
func (p *Patrol) setOff(ctx context.Context, name string, off bool) error {
	if !off {
		if _, err := p.db.ExecContext(ctx, `DELETE FROM feature_off WHERE feature = ?`, name); err != nil {
			return fmt.Errorf("turn %s on: %w", name, err)
		}

		return nil
	}

	if !features.Switchable(p.cfg.Features, name) {
		return fmt.Errorf("%s is core or needed by a core feature: it stays on", name)
	}

	_, err := p.db.ExecContext(ctx, `INSERT INTO feature_off (feature, by, at) VALUES (?, ?, unixepoch())
		ON CONFLICT (feature) DO UPDATE SET by = excluded.by, at = excluded.at WHERE feature_off.by = ?`,
		name, userName, features.ByNew)
	if err != nil {
		return fmt.Errorf("turn %s off: %w", name, err)
	}

	return nil
}

// setHidden records the feature's sidebar block as hidden, or deletes the record.
func (p *Patrol) setHidden(ctx context.Context, name string, hidden bool) error {
	if !hidden {
		if _, err := p.db.ExecContext(ctx, `DELETE FROM feature_hidden WHERE feature = ?`, name); err != nil {
			return fmt.Errorf("show %s: %w", name, err)
		}

		return nil
	}

	if !p.modules().HasSidebar(name) {
		return fmt.Errorf("%s has nothing in the sidebar", name)
	}

	_, err := p.db.ExecContext(ctx, `INSERT INTO feature_hidden (feature, at) VALUES (?, unixepoch())
		ON CONFLICT (feature) DO NOTHING`, name)
	if err != nil {
		return fmt.Errorf("hide %s: %w", name, err)
	}

	return nil
}

// offNow are the features off by the switch now.
func (p *Patrol) offNow() map[string]bool {
	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	out := map[string]bool{}

	for n, s := range p.feat {
		if s.OffBy != "" {
			out[n] = true
		}
	}

	return out
}

// takeSwitchedJobs returns the held jobs of the feature and clears their marks.
func (p *Patrol) takeSwitchedJobs(feature string) []string {
	p.pauseMu.Lock()
	marked := slices.Sorted(maps.Keys(p.heldJobs))
	p.pauseMu.Unlock()

	var ids []string

	for _, id := range marked {
		if declared, ok := p.modules().Job(id); ok && p.manifest.OwnerOfJob(declared.ID) == feature {
			ids = append(ids, id)
		}
	}

	p.pauseMu.Lock()
	defer p.pauseMu.Unlock()

	for _, id := range ids {
		delete(p.heldJobs, id)
	}

	return ids
}

// dismissSwitched drops the problems and fault causes of the jobs whose feature is off by the switch.
func (p *Patrol) dismissSwitched(ctx context.Context) {
	defer p.syncJobFaults(ctx)

	for id := range p.cfg.Jobs {
		if declared, ok := p.modules().Job(id); ok && p.switched(p.manifest.OwnerOfJob(declared.ID)) {
			p.Dismiss("job:" + id)
		}
	}

	for i := range p.cfg.Areas {
		a := &p.cfg.Areas[i]

		for _, id := range a.JobIDs() {
			if p.switched(p.manifest.OwnerOfScript(a.Agent, id)) {
				p.Dismiss("job:" + id)
			}
		}

		if id := a.DeepJobID(); id != "" && p.switched(p.manifest.OwnerOfAgent(a.Agent)) {
			p.Dismiss("job:" + id)
		}
	}
}
