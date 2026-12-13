package web

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/features"
	"patrol/internal/tracker"
)

const (
	rolePlanner = "planner"
	verbReviews = "reviews"
)

// stepVerb says what the role of a route step does with the feature's items of the kind, "" for none.
func stepVerb(kind tracker.Kind, role string) string {
	switch role {
	case tracker.RoleSteward:
		return "triages"
	case tracker.RoleLead:
		return "grooms"
	case tracker.RoleArchitect:
		return "plans"
	case tracker.RoleDesigner:
		return "designs"
	case tracker.RoleCoder:
		return "codes"
	case tracker.RoleReviewer:
		if kind == tracker.KindReview {
			return "writes"
		}

		return verbReviews
	case tracker.RoleTester:
		return "tests"
	case tracker.RoleEditor:
		return "drafts"
	}

	return ""
}

// FillCrew sets the row's Team (the roles of its items' route steps, its seats and the planner of the feature holding parts,
// without lead, expert and patrol) and the Duties of every member; the expert's deep job joins the row's Jobs.
func FillCrew(man *features.Manifest, row *FeatureRow, areas area.Areas) {
	lead, expert := man.LeadOf(row.Name), man.ExpertOf(row.Name)
	duties := map[string][]FeatureDuty{}
	add := func(agent string, d FeatureDuty) {
		d.Agent = agent
		if !slices.Contains(duties[agent], d) {
			duties[agent] = append(duties[agent], d)
		}
	}

	team := routeDuties(man, row.Name, lead, add)

	for _, s := range row.Seats {
		team = append(team, s.Agent)
	}

	if man.OfItem(tracker.KindPart) == row.Name {
		team = append(team, rolePlanner)
		add(rolePlanner, FeatureDuty{Text: "plans its tasks"})
	}

	expertDuty(row, expert, areas, add)

	for _, s := range row.Seats {
		switch {
		case len(s.Verbs) > 0:
			add(s.Agent, FeatureDuty{Text: "uses " + counted(len(s.Verbs), "command"), Seat: true})
		case len(duties[s.Agent]) == 0:
			add(s.Agent, FeatureDuty{Text: "seat, no commands", Seat: true})
		}
	}

	row.Team = nil

	for _, r := range team {
		if r != lead && r != expert && r != tracker.RolePatrol && !slices.Contains(row.Team, r) {
			row.Team = append(row.Team, r)
		}
	}

	row.Duties = slices.Concat(duties[lead], nil)
	if expert != lead {
		row.Duties = append(row.Duties, duties[expert]...)
	}

	for _, r := range row.Team {
		row.Duties = append(row.Duties, duties[r]...)
	}
}

// routeDuties adds the duties of the lead and of the route steps of the feature's items, returning the steps' roles.
func routeDuties(man *features.Manifest, feature, lead string, add func(string, FeatureDuty)) []string {
	var team []string

	reg := tracker.Reg()

	for _, r := range reg.Routes {
		if man.OfItem(r.Kind) != feature {
			continue
		}

		items := string(r.Kind) + "s"
		if lead != "" {
			add(lead, FeatureDuty{Text: "leads its " + items})
		}

		for _, step := range r.Steps {
			i := slices.IndexFunc(reg.Steps, func(s tracker.StepInfo) bool { return s.Key == step })
			if i < 0 {
				continue
			}

			role := reg.Steps[i].Role
			team = append(team, role)

			if verb := stepVerb(r.Kind, role); role != lead && verb != "" {
				add(role, FeatureDuty{Text: verb + " its " + items})
			}
		}
	}

	return team
}

// expertDuty adds the expert's jobs and deep pass in the row's feature, linking the first of them.
func expertDuty(row *FeatureRow, expert string, areas area.Areas, add func(string, FeatureDuty)) {
	x, ok := areas.Get(expert)
	if !ok {
		return
	}

	var (
		words []string
		link  string
		jobs  int
	)

	for i := range x.Jobs {
		if x.Jobs[i].Feature != row.Name {
			continue
		}

		if jobs == 0 {
			link = x.Jobs[i].ID()
		}

		jobs++
	}

	if jobs > 0 {
		words = append(words, counted(jobs, "job"))
	}

	if id := x.DeepJobID(); id != "" && x.DeepFeature == row.Name {
		words = append(words, "deep every "+period(x.Deep))

		if link == "" {
			link = id
		}

		if !slices.Contains(row.Jobs, id) {
			row.Jobs = append(row.Jobs, id)
		}
	}

	if len(words) > 0 {
		add(expert, FeatureDuty{Text: strings.Join(words, " · "), Job: link})
	}
}

func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}

	return strconv.Itoa(n) + " " + word
}

// period is a duration in whole days, else without its zero minute or second tail.
func period(d time.Duration) string {
	const day = 24 * time.Hour
	if d%day == 0 {
		return strconv.Itoa(int(d/day)) + "d"
	}

	s := d.String()
	if d%time.Minute == 0 {
		s = strings.TrimSuffix(s, "0s")
	}

	if d%time.Hour == 0 {
		s = strings.TrimSuffix(s, "0m")
	}

	return s
}
