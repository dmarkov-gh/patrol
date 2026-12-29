package flow

import (
	"cmp"
	"maps"
	"slices"

	"patrol/internal/tracker"
)

// FilePatch is a changed file as a Land ask compares it: Name is its path with an added migration's stamp replaced, Sum
// a hash of its patch, empty when that is unknown.
type FilePatch struct {
	Name string `json:"name"`
	Sum  string `json:"sum,omitempty"`
}

// LandScope is what a Land approves, stored with its ask; a file reason's items are the Names in Files.
type LandScope struct {
	Reasons []Reason            `json:"reasons,omitempty"`
	Files   []FilePatch         `json:"files,omitempty"`
	Replay  *tracker.GateReplay `json:"replay,omitempty"`
}

// LandCover is what the newest answered Land still covers of the change.
type LandCover struct {
	Approved   []Reason // the tap reasons it covers
	Dropped    []string // approved files that are gone or differ and that no tap reason names now
	LandStands bool     // the Land holds; an uncovered reason still asks
	Carried    bool     // it stands and only a rebase onto main or a conflict resolution changed the tree: no new review or design
}

// FileReason says the items of a reason of kind are files, compared by their patches.
func FileReason(kind string) bool {
	return slices.Contains([]string{ReasonProtected, ReasonRisky, ReasonPlain}, kind)
}

// ScopeOf is the scope of an ask for reasons, with those an earlier Land already covers.
func ScopeOf(in *Input, reasons []Reason) LandScope {
	all := slices.Concat(reasons, in.Approved)
	s := LandScope{Files: guardedFiles(in, all)}

	if g := in.GateReplay; g != nil {
		s.Replay = &tracker.GateReplay{Judged: g.Judged, NewlyAllowed: g.NewlyAllowed, NewlyRefused: g.NewlyRefused}
	}

	for _, r := range all {
		items := slices.Clone(r.Items)
		if FileReason(r.Kind) {
			for k, p := range items {
				items[k] = patchOf(in, r.Kind, p).Name
			}
		}

		s.Reasons = append(s.Reasons, Reason{Kind: r.Kind, Items: items})
	}

	return s
}

// Covers are the change's tap reasons the scope approves, and the approved files that are gone or differ and that no
// tap reason names now.
func (s *LandScope) Covers(in *Input) (approved []Reason, dropped []string) {
	now := TapReasons(in)

	for k := range now {
		if s.covers(in, &now[k]) {
			approved = append(approved, now[k])
		}
	}

	return approved, s.dropped(in, guardedFiles(in, now))
}

func (s *LandScope) covers(in *Input, r *Reason) bool {
	k := slices.IndexFunc(s.Reasons, func(a Reason) bool { return a.Kind == r.Kind })

	switch {
	case k < 0:
		return false
	case r.Kind == ReasonGateReplay:
		return s.coversReplay(in.GateReplay)
	case !FileReason(r.Kind):
		return len(uncovered([]Reason{*r}, s.Reasons)) == 0
	}

	left := slices.DeleteFunc(slices.Clone(s.Files), func(f FilePatch) bool { return !slices.Contains(s.Reasons[k].Items, f.Name) })

	for _, p := range r.Items {
		if !take(&left, patchOf(in, r.Kind, p)) {
			return false
		}
	}

	return true
}

// coversReplay ignores the tree, the build and the counts: only a verdict the ask did not list is new.
func (s *LandScope) coversReplay(g *tracker.GateReplay) bool {
	if g.Error != "" || s.Replay == nil || g.Judged == 0 && s.Replay.Judged > 0 {
		return false
	}

	within := func(now, was []tracker.GateDrift) bool {
		return !slices.ContainsFunc(now, func(d tracker.GateDrift) bool { return !slices.Contains(was, d) })
	}

	return within(g.NewlyAllowed, s.Replay.NewlyAllowed) && within(g.NewlyRefused, s.Replay.NewlyRefused)
}

// dropped are the scope's files the change no longer holds as approved, but for those of a name still in guarded.
func (s *LandScope) dropped(in *Input, guarded []FilePatch) []string {
	all := slices.Collect(maps.Values(in.Patches))
	for p := range in.PlainSums {
		all = append(all, patchOf(in, ReasonPlain, p))
	}

	var gone []FilePatch

	for _, f := range s.Files {
		take(&guarded, f)

		if !take(&all, f) {
			gone = append(gone, f)
		}
	}

	var out []string

	for _, f := range gone {
		if k := slices.IndexFunc(guarded, func(g FilePatch) bool { return g.Name == f.Name }); k >= 0 {
			guarded = slices.Delete(guarded, k, k+1)
		} else {
			out = append(out, f.Name)
		}
	}

	return out
}

// guardedFiles are the files of the file reasons, each once.
func guardedFiles(in *Input, reasons []Reason) []FilePatch {
	var (
		out  []FilePatch
		lane []string
	)

	for _, r := range reasons {
		for _, p := range r.Items {
			if !FileReason(r.Kind) || r.Kind != ReasonPlain && slices.Contains(lane, p) {
				continue
			}

			if r.Kind != ReasonPlain {
				lane = append(lane, p)
			}

			out = append(out, patchOf(in, r.Kind, p))
		}
	}

	return out
}

// patchOf is the file p of a reason of kind as it stands.
func patchOf(in *Input, kind, p string) FilePatch {
	if kind == ReasonPlain {
		return FilePatch{Name: p, Sum: in.PlainSums[p]}
	}

	return FilePatch{Name: cmp.Or(in.Patches[p].Name, p), Sum: in.Patches[p].Sum}
}

// take removes f from left once; false when left lacks it or its patch is unknown.
func take(left *[]FilePatch, f FilePatch) bool {
	k := slices.Index(*left, f)
	if k < 0 || f.Sum == "" {
		return false
	}

	*left = slices.Delete(*left, k, k+1)

	return true
}
