package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/checks"
	"patrol/internal/features"
	"patrol/internal/localfeatures"
)

var (
	errLocalNamed   = errors.New("config's features section already has a feature of this name")
	errLocalMissing = errors.New("not compiled into this build")
	errLocalNone    = errors.New("the factory returned no feature")
)

const localTimeout = time.Minute

// loadLocal joins each enabled local feature, which the build compiled in, to the manifest set, the module
// registry, the jobs and the board; one that cannot join is off with its why, shown as its holder. It builds nothing.
func (p *Patrol) loadLocal(_ context.Context) {
	accepted, reg := features.Set{}, p.modules()
	factories, compiled := localfeatures.Registered(), localfeatures.Off()

	for i := range p.cfg.LocalFeatures {
		row := &p.cfg.LocalFeatures[i]
		if !row.Enable {
			continue
		}

		name := row.Name

		if why, ok := compiled[name]; ok {
			p.markOffLocal(name, why, &features.Feature{})

			continue
		}

		lf, err := p.makeLocal(row, factories[name])
		if err == nil {
			var next *features.Registry

			if next, err = p.joinLocal(row, lf, accepted, reg); err == nil {
				reg = next
			}
		}

		if err != nil {
			p.markOffLocal(name, err.Error(), &features.Feature{})
		}
	}

	p.mods = reg
	p.setTargets(reg)

	if len(accepted) > 0 {
		features.PushPins(p)
	}
}

// makeLocal is the row's feature, made by its factory.
func (p *Patrol) makeLocal(row *localfeatures.Row, factory localfeatures.Factory) (*localfeatures.Feature, error) {
	if factory == nil {
		return nil, errLocalMissing
	}

	return callFactory(factory, row, localHost{Patrol: p, name: row.Name})
}

// localHost is the Host patrol hands the named local feature's factory.
type localHost struct {
	*Patrol

	name string
}

// Store is the local feature's own, whatever name it asks for.
func (h localHost) Store(string) *features.Store { return h.Patrol.Store(h.name) }

func (h localHost) Root() string { return h.paths.Root }

func (h localHost) Hold(why string) { h.holdLocal(h.name)(why) }

// checkHost is the Host of a factory called while the config is checked: no DB, nothing ready, every action a no-op.
type checkHost struct{}

func (checkHost) Store(string) *features.Store                  { return nil }
func (checkHost) CheckRegistry() *checks.Registry               { return nil }
func (checkHost) Ready(string) bool                             { return false }
func (checkHost) Failf(context.Context, string, string, ...any) {}
func (checkHost) Dismiss(string)                                {}
func (checkHost) Push(...string)                                {}
func (checkHost) RunNow(...string)                              {}
func (checkHost) ApplyChecks(context.Context, time.Time) error  { return nil }
func (checkHost) Root() string                                  { return "" }
func (checkHost) Hold(string)                                   {}

// holdLocal is the Hold of the named local feature: a why's first line keeps it not ready, an empty one clears it; both end its wait.
func (p *Patrol) holdLocal(name string) func(why string) {
	return func(why string) {
		why, _, _ = strings.Cut(strings.TrimSpace(why), "\n")
		why = strings.TrimSpace(why)

		p.localMu.Lock()
		defer p.localMu.Unlock()

		delete(p.localWaiting, name)

		if why == "" {
			delete(p.localHeld, name)

			return
		}

		if p.localHeld == nil {
			p.localHeld = map[string]string{}
		}

		p.localHeld[name] = why
	}
}

// heldLocal is the local features a Hold keeps not ready with their whys.
func (p *Patrol) heldLocal() map[string]string {
	p.localMu.Lock()
	defer p.localMu.Unlock()

	return maps.Clone(p.localHeld)
}

// waitingLocal is the joined local features with jobs whose Hold has not answered and whose job has not run this boot.
func (p *Patrol) waitingLocal() map[string]bool {
	p.localMu.Lock()
	defer p.localMu.Unlock()

	return maps.Clone(p.localWaiting)
}

// answerLocal ends the wait of the named local feature; any other name is a no-op.
func (p *Patrol) answerLocal(name string) {
	p.localMu.Lock()
	defer p.localMu.Unlock()

	delete(p.localWaiting, name)
}

// callFactory hands the row's options to its factory; a panic in it is its error, and no feature is no feature.
func callFactory(factory localfeatures.Factory, row *localfeatures.Row, host localfeatures.Host) (*localfeatures.Feature, error) {
	node, err := row.Node()
	if err != nil {
		return nil, err
	}

	var lf *localfeatures.Feature

	err = recovering(func() error {
		var ferr error

		lf, ferr = factory(node, host)

		return ferr
	})
	if err != nil {
		return nil, err
	}

	if lf == nil {
		return nil, errLocalNone
	}

	return lf, nil
}

// joinLocal adds the row's feature to the manifest set, the registry and the jobs; it leaves the manifest set as it was on
// an error.
func (p *Patrol) joinLocal(
	row *localfeatures.Row, lf *localfeatures.Feature, accepted features.Set, reg *features.Registry,
) (*features.Registry, error) {
	name := row.Name

	if _, ok := p.cfg.Features[name]; ok {
		return nil, fmt.Errorf("%s: %w", name, errLocalNamed)
	}

	entry := lf.Entry
	if len(entry.Publishes) == 0 {
		entry.Publishes = features.Kinds(name + ".*")
	}

	entry.Widgets, entry.Allowed = features.PinWidgets(lf.Module.Pins), row.Allow

	if err := features.CheckCaps(name, &entry); err != nil {
		return nil, err
	}

	next := maps.Clone(accepted)
	next[name] = entry

	if err := p.manifest.SetLocal(next); err != nil {
		return nil, err
	}

	mod := lf.Module
	mod.Name = name

	out, err := reg.With([]features.Module{mod})
	if err != nil {
		_ = p.manifest.SetLocal(accepted)

		return nil, err
	}

	accepted[name] = entry
	p.cfg.Features[name] = entry
	p.addLocalJobs(&mod, lf.Paces)

	if len(mod.Jobs) > 0 {
		p.localMu.Lock()
		defer p.localMu.Unlock()

		if p.localWaiting == nil {
			p.localWaiting = map[string]bool{}
		}

		p.localWaiting[name] = true
	}

	return out, nil
}

// addLocalJobs sets the pace of the module's jobs and enters them in the job table and on the board.
func (p *Patrol) addLocalJobs(mod *features.Module, paces map[string]localfeatures.Pace) {
	if p.cfg.Jobs == nil {
		p.cfg.Jobs = map[string]JobConfig{}
	}

	specs := make([]features.JobSpec, 0, len(mod.Jobs))
	owners := make(map[string]string, len(mod.Jobs))

	for i := range mod.Jobs {
		j := &mod.Jobs[i]
		pace := paces[j.ID]
		pace.Every, pace.Timeout = cmp.Or(pace.Every, j.Every, p.cfg.LocalEvery), cmp.Or(pace.Timeout, j.Timeout, localTimeout)

		p.cfg.Jobs[j.ID] = JobConfig{Owner: patrolName, Every: pace.Every, Timeout: pace.Timeout}

		s := &scheduledJob{name: j.ID, run: j.Run}
		s.every.Store(int64(pace.Every))
		p.jobs[j.ID] = s

		specs = append(specs, j.JobSpec)
		owners[j.ID] = patrolName
	}

	p.board.AddJobs(specs)
	p.board.SetJobOwners(owners)
}

// markOffLocal keeps the feature off with its why; it still has a page row, with the name, what and icon its entry gave.
func (p *Patrol) markOffLocal(name, why string, entry *features.Feature) {
	if _, ok := p.cfg.Features[name]; !ok {
		p.cfg.Features[name] = features.Feature{What: entry.What, Icon: entry.Icon}
	}

	p.localMu.Lock()
	defer p.localMu.Unlock()

	if p.localOff == nil {
		p.localOff = map[string]string{}
	}

	p.localOff[name] = why
}

// offLocal is the off local features with their whys, and the features lacking a required grant.
func (p *Patrol) offLocal() map[string]string {
	p.localMu.Lock()
	out := maps.Clone(p.localOff)
	p.localMu.Unlock()

	var lacking map[string][]string

	for _, l := range p.accessLacks() {
		if lacking == nil {
			lacking = map[string][]string{}
		}

		lacking[l.Feature] = append(lacking[l.Feature], "lacks "+l.Verb+" for "+l.By)
	}

	for name, whys := range lacking {
		if out == nil {
			out = map[string]string{}
		}

		if _, ok := out[name]; !ok {
			out[name] = "access: " + strings.Join(whys, "; ")
		}
	}

	return out
}

// accessLacks is the unmet requirements of the features, from roles unless a test sets p.lacks.
func (p *Patrol) accessLacks() []features.Lack {
	if p.lacks != nil {
		return p.lacks()
	}

	tb := p.Roles()
	if tb == nil {
		return nil
	}

	out := slices.Concat(tb.Lacks(), tb.LacksOf(p.manifest.LocalSet()), features.CapLacks(p.Features()))
	slices.SortFunc(out, func(a, b features.Lack) int {
		return cmp.Or(strings.Compare(a.Feature, b.Feature), strings.Compare(a.Verb, b.Verb), strings.Compare(a.By, b.By))
	})

	return out
}

// reportLacks records one failure per unmet requirement, which the Garage lists as a cause.
func (p *Patrol) reportLacks(ctx context.Context) {
	for _, l := range p.accessLacks() {
		p.board.Failf(ctx, "access:"+l.Feature+":"+l.Verb, "%s", l.String())
	}
}
