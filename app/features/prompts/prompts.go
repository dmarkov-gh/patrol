// Package prompts is the prompts feature: the instructions and where they are used.
package prompts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"patrol/sdk"
	"patrol/sdk/area"
)

// Name is the prompts feature.
const Name = "prompts"

// Board keys of the module's sections.
const (
	KeyInstructions       = "instructions"
	KeyInstructionUse     = "instruction_use"
	KeyInstructionTargets = "instruction_targets"
)

// kindsInstruction are the journal kinds that move the keys.
const kindsInstruction = "instruction.*"

const (
	agentScribe      = "scribe"
	routePatrol      = "patrol"
	pageInstructions = "instructions"
)

// jobAudit asks the user for a prompt audit when a model alias points at a new model.
const jobAudit = "prompt-audit"

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	area.Asks
}

// Prompts is the module over its host.
type Prompts struct {
	h    Host
	root string
}

// New is the module over h; root is patrol's repo, where the audit runs.
func New(h Host, root string) *Prompts { return &Prompts{h: h, root: root} }

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 180

	return sdk.Entry{
		Order:     order,
		What:      "The prompts and skills of the agents",
		Icon:      sdk.IconMessageSquareText,
		Publishes: sdk.Kinds(kindsInstruction),
		Caps:      []sdk.Capability{sdk.CapStoreOwn, sdk.CapStoreRead},
		Expert:    agentScribe,
		Scripts: []sdk.Script{
			{Name: "names-exist", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "nicks", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
		},
		Deep:  168 * time.Hour,
		Pages: []string{pageInstructions},
	}
}

// Declaration is the module with no run bound; the core's board builds and stamps the keys.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(),
		Keeps: sdk.Owned{Tables: []string{"instruction", "instruction_repo", "request_offer", "prompt_audit"}},
		Jobs: []sdk.Job{{ID: jobAudit, Rank: 370, Class: sdk.JobClassLocal,
			Every: time.Hour, Timeout: 30 * time.Second,
			Label: "Prompt audit",
			Does:  []string{"reads the newest models", "asks for a prompt audit"}}},
		Sections: []sdk.BoardSection{
			{Key: KeyInstructions, Routes: []string{sdk.AllRoutes}, Kinds: []string{kindsInstruction}},
			{Key: KeyInstructionUse, Routes: []string{routePatrol, pageInstructions}, Kinds: []string{kindsInstruction}},
			{Key: KeyInstructionTargets, Routes: []string{sdk.AllRoutes}, Kinds: []string{kindsInstruction}},
		},
	}
}

// Module is Declaration with the run set.
func (p *Prompts) Module() sdk.Module {
	m := Declaration()
	m.Jobs[0].Run = p.audit

	return m
}

// audit asks about each alias whose newest launch ran a model not asked about yet.
func (p *Prompts) audit(ctx context.Context) error {
	return errors.Join(p.auditAlias(ctx, "opus"), p.auditAlias(ctx, "sonnet"))
}

func (p *Prompts) auditAlias(ctx context.Context, alias string) error {
	st := p.h.Store(Name)

	var model string

	err := st.Read().QueryRowContext(ctx, `SELECT model FROM launch
		WHERE json_extract(expected, '$.model') = ? AND model LIKE ? ORDER BY id DESC LIMIT 1`,
		alias, "claude-"+alias+"-%").Scan(&model)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("newest %s launch: %w", alias, err)
	}

	var asked bool

	err = st.Read().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM prompt_audit WHERE model = ?)`, model).Scan(&asked)
	if err != nil {
		return fmt.Errorf("audit of %s: %w", model, err)
	}

	if asked {
		return nil
	}

	// The command differs per model: an open ask with the same command would swallow this one.
	err = p.h.AskUser(ctx, agentScribe, &area.Ask{
		Text: fmt.Sprintf("The %s alias now points at %s, which the prompts were not audited for: run /doctor prompt-audit.",
			alias, model),
		Command: fmt.Sprintf(`claude --model %s "/doctor prompt-audit"`, model),
		Dir:     p.root,
	})
	if err != nil {
		return fmt.Errorf("ask for an audit of %s: %w", model, err)
	}

	_, err = st.Write().ExecContext(ctx, `INSERT INTO prompt_audit (model, asked) VALUES (?, ?)`, model, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("audit of %s: %w", model, err)
	}

	return nil
}
