// Package security is the security feature: the user's yes or no to the files sessions propose.
package security

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"patrol/sdk"
	"patrol/sdk/proposal"
)

// Name is the security feature.
const Name = "security"

const (
	agentGuard     = "guard"
	kindsProposals = "proposal.*"
)

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 150

	return sdk.Entry{
		Order:     order,
		What:      "The guard of what sessions may run and write",
		Icon:      sdk.IconShieldCheck,
		Publishes: sdk.Kinds(kindsProposals, "call.*"),
		Settings:  []string{"probe_timeout", "repl_timeout"},
		Expert:    agentGuard,
		Scripts: []sdk.Script{
			{Name: "govulncheck", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
			{Name: "local-names", Every: 24 * time.Hour, Timeout: 5 * time.Minute},
			{Name: "security", Every: 24 * time.Hour, Timeout: 15 * time.Minute},
		},
		Deep: 168 * time.Hour,
		Grants: []sdk.Grant{
			{Verb: "audit", To: []string{sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession), sdk.GrantSeat("lead", Name)}},
			{Verb: "security-stored", To: []string{sdk.GrantSet(sdk.SetExpert), sdk.GrantSet(sdk.SetSession)}},
		},
		Seats: []sdk.Seat{{Agent: "lead"}},
	}
}

// Board keys of the module's sections.
const (
	KeySecurity  = "security"
	KeyProposals = "proposals"
)

var errArg = errors.New("want ID HASH (- for a missing file) to apply, ID to reject")

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	proposal.Owners
	// CheckConfigFile puts the live keys of an edited config.yml in effect.
	CheckConfigFile(ctx context.Context) error
}

// Deps are the store of the proposals and the hooks of each target; a nil Proposals refuses both commands.
type Deps struct {
	Proposals *proposal.Store
	Hooks     func(*proposal.Proposal) proposal.Hooks
}

// Security is the module over a host.
type Security struct {
	h Host
	d Deps
}

// New is the module over h.
func New(h Host, d Deps) *Security { return &Security{h: h, d: d} }

// Declaration is the module with no run bound; the core's board builds and stamps both keys.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Keeps: sdk.Owned{Tables: []string{"security_result"}},
		Commands: []sdk.Command{
			sdk.PageCommand(CmdApplyProposal, sdk.Field("id", sdk.ArgID), sdk.Field("sha256", sdk.ArgDigest)),
			sdk.PageCommand(CmdDropProposal, sdk.Field("id", sdk.ArgID)),
		},
		Sections: []sdk.BoardSection{
			{Key: KeySecurity, Routes: []string{"patrol"}},
			{Key: KeyProposals, Routes: []string{sdk.AllRoutes}, Kinds: []string{kindsProposals}},
		},
	}
}

// Module is Declaration with the commands' runs set.
func (s *Security) Module() sdk.Module {
	m := Declaration()
	m.Commands[0].Run = func(ctx context.Context, arg string) (bool, error) { return false, s.apply(ctx, arg) }
	m.Commands[1].Run = func(ctx context.Context, arg string) (bool, error) { return false, s.reject(ctx, arg) }

	return m
}

// apply is the user's yes to a proposal over the file the page showed, whose hash is seen.
func (s *Security) apply(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) != 2 || s.d.Proposals == nil {
		return errArg
	}

	id, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return errArg
	}

	seen := strings.TrimPrefix(f[1], "-")

	pr, err := s.d.Proposals.Get(ctx, id)
	if err != nil {
		return err
	}

	pr, err = s.d.Proposals.Apply(ctx, id, seen, s.d.Hooks(pr))
	if err != nil {
		return err
	}

	s.h.Push()

	if pr.Consented() {
		return s.h.TellOwner(ctx, pr, fmt.Sprintf("The user agreed to proposal %s: %q is not written yet, as the installed "+
			"build does not take it; the next reload or start writes it.", f[0], pr.Display()))
	}

	checked := s.h.CheckConfigFile(ctx)

	text := fmt.Sprintf("The user applied proposal %s: %q", f[0], pr.Display())
	if pr.Note != "" {
		text += " (" + pr.Note + ")"
	}

	return errors.Join(checked, s.h.TellOwner(ctx, pr, text+"."))
}

// reject is the user's no.
func (s *Security) reject(ctx context.Context, arg string) error {
	id, err := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
	if err != nil || s.d.Proposals == nil {
		return errArg
	}

	pr, err := s.d.Proposals.Reject(ctx, id, "")
	if err != nil {
		return err
	}

	s.h.Push()

	return s.h.TellOwner(ctx, pr, fmt.Sprintf("The user rejected proposal %d: %q stays as it is; ask them in the terminal.", id,
		pr.Display()))
}
