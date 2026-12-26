package patrol

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/area"
	"patrol/internal/config"
	"patrol/internal/proposal"
)

const adviceConfig = "issues:\n  parallel: 2 # slots\n  steps:\n    code: {parallel: 1}\n"

// stubEffective flattens the yaml over one default step, which a groom entry replaces whole.
func stubEffective(data []byte) (map[string]string, error) {
	doc := map[string]any{}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}

	out := map[string]string{}

	var flatten func(prefix string, v any)

	flatten = func(prefix string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			out[prefix] = fmt.Sprint(v)

			return
		}

		for k, child := range maps.All(m) {
			flatten(strings.TrimPrefix(prefix+"."+k, "."), child)
		}
	}
	flatten("", doc)

	if !strings.Contains(string(data), "groom:") {
		out["issues.steps.groom.slot"], out["issues.steps.groom.parallel"] = "false", "2"
	}

	return out, nil
}

func advicePatrol(t *testing.T) (p *Patrol, path string) {
	t.Helper()

	p = areaPatrol(t)
	p.SetProposals(proposal.New(p.db), func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Effective: stubEffective}
	})

	path = filepath.Join(p.paths.Root, proposal.ConfigFile)
	writeConfig(t, path, adviceConfig)

	return p, path
}

func advice(edit func(*area.SettingAdvice)) *area.SettingAdvice {
	s := &area.SettingAdvice{Key: "issues.parallel", Value: "3", Why: "slots wait", Reading: "issue list: 14 queued",
		Expect: "shorter wait", Risk: "more memory", ReadAfter: "24h"}
	if edit != nil {
		edit(s)
	}

	return s
}

func TestRecommendationFilesOneLine(t *testing.T) {
	t.Parallel()

	p, _ := advicePatrol(t)
	ctx := t.Context()
	run := area.Run{Area: "keeper", Kind: area.KindMessage, Output: area.Output{Settings: []area.SettingAdvice{
		*advice(nil), *advice(func(s *area.SettingAdvice) { s.Key, s.Value = "issues.steps.groom.slot", "true" }),
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Settings) != 2 || len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	pr, err := p.proposals.Get(ctx, o.Settings[0])
	if err != nil {
		t.Fatal(err)
	}

	data, err := p.proposals.Content(ctx, pr)
	if err != nil {
		t.Fatal(err)
	}

	want := strings.Replace(adviceConfig, "parallel: 2", "parallel: 3", 1)
	if string(data) != want || pr.Issue != 0 || pr.Task != "" || pr.State != proposal.Open || pr.Setting != "issues.parallel" ||
		pr.Recommendation.Agent != "keeper" {
		t.Errorf("proposal %+v holds %q", pr, data)
	}
}

func TestRecommendationRowRefused(t *testing.T) {
	t.Parallel()

	p, path := advicePatrol(t)
	p.cfg.MaxPatch = 1 << 20
	ctx := t.Context()
	// The stub drops the default slot once the file names groom, as an entry the recommendation does not fill would.
	moves := false

	p.SetProposals(p.proposals, func(*proposal.Proposal) proposal.Hooks {
		return proposal.Hooks{Effective: func(data []byte) (map[string]string, error) {
			out, err := stubEffective(data)
			if moves && strings.Contains(string(data), "parallel: 3") {
				out["issues.other"] = "moved"
			}

			return out, err
		}}
	})
	writeConfig(t, path, adviceConfig)

	id, err := p.recommend(ctx, &area.Run{Area: "keeper"}, advice(nil))
	if err != nil {
		t.Fatal(err)
	}

	pr, err := p.proposals.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	if row := p.proposalRow(ctx, pr); row.Error != "" {
		t.Fatalf("row refused: %s", row.Error)
	}

	moves = true

	writeConfig(t, path, adviceConfig+"\n")

	row := p.proposalRow(ctx, pr)
	if !strings.Contains(row.Error, "issues.other") || row.Patch == "" || row.Setting.Doc == "" {
		t.Errorf("error %q, patch %q", row.Error, row.Patch)
	}
}

func TestRecommendationBounds(t *testing.T) {
	t.Parallel()

	p, path := advicePatrol(t)
	ctx := t.Context()
	run := &area.Run{Area: "keeper"}
	refused := func(name string, want error, say string, edit func(*area.SettingAdvice)) {
		t.Helper()

		_, err := p.recommend(ctx, run, advice(edit))
		if err == nil || want != nil && !errors.Is(err, want) || !strings.Contains(err.Error(), say) {
			t.Errorf("%s: %v", name, err)
		}
	}

	refused("closed section", config.ErrNotAllowed, "security.", func(s *area.SettingAdvice) { s.Key = "security.gate.x" })
	refused("text", config.ErrNotAllowed, "app.paths.repos", func(s *area.SettingAdvice) { s.Key = "app.paths.repos" })
	refused("bool", config.ErrValue, "true or false",
		func(s *area.SettingAdvice) { s.Key, s.Value = "issues.steps.groom.slot", "1" })
	refused("value", config.ErrValue, "issues.parallel", func(s *area.SettingAdvice) { s.Value = "0" })
	refused("read_after", errAdvice, "read_after", func(s *area.SettingAdvice) { s.ReadAfter = "soon" })
	refused("empty", errAdvice, "why", func(s *area.SettingAdvice) { s.Why = " " })
	refused("long", errAdvice, "reading", func(s *area.SettingAdvice) { s.Reading = strings.Repeat("é", maxAdvice+1) })
	refused("lines", errAdvice, "expect", func(s *area.SettingAdvice) { s.Expect = "a\nb" })
	refused("control", errAdvice, "risk", func(s *area.SettingAdvice) { s.Risk = "a\x1bb" })
	refused("bidi", errAdvice, "risk", func(s *area.SettingAdvice) { s.Risk = "a\u202eb" })
	refused("in effect", errAdvice, "already 2", func(s *area.SettingAdvice) { s.Value = "2" })

	id, err := p.recommend(ctx, run, advice(nil))
	if err != nil {
		t.Fatal(err)
	}

	refused("open", proposal.ErrOpenKey, "open", func(s *area.SettingAdvice) { s.Value = "4" })

	if _, err = p.proposals.Reject(ctx, id, ""); err != nil {
		t.Fatal(err)
	}

	refused("rejected", proposal.ErrClosedKey, "14 days", func(s *area.SettingAdvice) { s.Reading = "a new reading" })

	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}

	refused("no file", errAdvice, proposal.ConfigFile, func(s *area.SettingAdvice) { s.Key = "docker.idle"; s.Value = "1h" })
}
