package patrol

import (
	"maps"
	"slices"

	"patrol/internal/checks"
	"patrol/internal/features"
)

// WithAccounts gives each profile a sub-feature MODEL/NAME of the model provider MODEL, with checks usage-NAME and
// limit-NAME, whose usage check holds new work at threshold percent. It returns fs and cs with them, and the sub-features
// alone; a gate needs one only through its config row.
func WithAccounts(fs features.Set, cs checks.Config, profiles []string,
	threshold int) (out features.Set, chk checks.Config, subs features.Set) {
	out, chk, subs = maps.Clone(fs), maps.Clone(cs), features.Set{}

	if chk == nil {
		chk = checks.Config{}
	}

	model := features.OfRoleIn(fs, features.RoleModel)
	if model == "" {
		return out, chk, subs
	}

	for _, name := range profiles {
		subs[model+"/"+name] = features.Feature{
			What: "The " + name + " Claude account's limit and usage", Icon: "KeyRound", Parent: model,
			Needs: []string{model}, Live: []string{"limit-" + name}, Ready: []string{"usage-" + name},
			Checks: []string{"usage-" + name, "limit-" + name}, Widgets: slices.Clone(fs[model].Widgets),
		}
		if _, ok := chk["usage-"+name]; !ok {
			chk["usage-"+name] = checks.Check{Name: "usage-" + name, Type: checks.TypeUsage, Profile: name, Threshold: threshold}
		}

		if _, ok := chk["limit-"+name]; !ok {
			chk["limit-"+name] = checks.Check{Name: "limit-" + name, Type: checks.TypeUsage, Profile: name}
		}
	}

	maps.Copy(out, subs)

	return out, chk, subs
}
