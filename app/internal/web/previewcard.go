//go:build preview

package web

import (
	"fmt"
	"slices"
	"strings"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const (
	previewCardID = 31 + iota
	previewConflictID
	previewAgreedID
)

// previewCardIssue asks for its Land while its config.yml stays a card for the user after it.
const previewCardIssue = 95

// previewCards are the config.yml cards of landed issues: one to decide, one the file no longer takes and one the user
// applied that waits for the reload.
//
//nolint:goconst,mnd // canned fixture data
func previewCards(now int64) []Proposal {
	card := func(id, issue int64, why string, row *SettingChange, hunk string) Proposal {
		return Proposal{ID: id, Owner: fmt.Sprintf("issue:%d", issue), Author: fmt.Sprintf("item:%d:coder:1", issue), Target: "file",
			Path: "/w/patrol/config.yml", File: "w/patrol/config.yml", Why: why, State: "open", Card: true, At: now - 5400,
			Current: strings.Repeat("a", 64), Changes: &ProposalChanges{Rows: []SettingChange{*row}},
			Patch: "diff --git a/w/patrol/config.yml b/w/patrol/config.yml\n--- a/w/patrol/config.yml\n+++ b/w/patrol/config.yml\n" + hunk}
	}

	pause := previewChange("remote", "retry_pause", "2s", "5s", "2s", "how long a phone waits before it connects again")
	pause.New = true
	level := previewChange("app", "log.level", "INFO", "DEBUG", "INFO", "log level: debug, info, warn or error")
	budget := previewBudget()

	conflict := card(previewConflictID, previewLandedIssue, "log the token of a tab", &level,
		"@@ -1,2 +1,2 @@\n app:\n-  log: {level: INFO}\n+  log: {level: DEBUG}\n")
	conflict.Conflict, conflict.Error = true, "the part of the file this change edits is different now"

	agreed := card(previewAgreedID, 106, "set the retry budget", &budget, "@@ -1,2 +1,3 @@\n issues:\n+  retry_budget: 3\n   parallel: 2\n")
	agreed.Agreed = true

	return []Proposal{
		card(previewCardID, 84, "let the phone wait longer", &pause, "@@ -4,1 +4,2 @@\n remote:\n+  retry_pause: 5s\n"),
		conflict, agreed,
	}
}

// previewCardMoves are the deliveries of the cards the user has not decided.
//
//nolint:goconst,mnd // canned fixture data
func previewCardMoves(now int64) []Move {
	move := func(id, issue, proposal int64, state tracker.State, why string) Move {
		return Move{ID: id, At: now - 5400, Kind: "proposal", Sender: fmt.Sprintf("item:%d:coder:1", issue), Text: why, Item: issue,
			ItemKind: "issue", ItemState: string(state), Ref: fmt.Sprintf("proposal:%d", proposal)}
	}

	return []Move{
		move(61, 84, previewCardID, tracker.StateLanded, "let the phone wait longer"),
		move(62, previewLandedIssue, previewConflictID, tracker.StateDone, "log the token of a tab"),
	}
}

// previewCardDiff is proposed, the files of the issue id, with its config.yml as a card: a landed issue's card takes the
// place of a waiting config.yml, else stands last.
//
//nolint:goconst // canned fixture data
func previewCardDiff(id int64, proposed []Proposal) []Proposal {
	conf := slices.IndexFunc(proposed, func(p Proposal) bool { return p.State == "waiting" && p.File == "w/patrol/config.yml" })

	if id == previewCardIssue && conf >= 0 {
		proposed[conf].Card = true
		proposed[conf].Changes = &ProposalChanges{Rows: []SettingChange{previewBudget()}}
	}

	cards := previewCards(PreviewNow())
	for i := range cards {
		switch {
		case cards[i].Owner != fmt.Sprintf("issue:%d", id):
		case conf >= 0:
			proposed[conf] = cards[i]
		default:
			proposed = append(proposed, cards[i])
		}
	}

	return proposed
}

// previewCardLine ends a final ask whose land leaves a card.
func previewCardLine() string { return "\n\n" + flow.Template(engine.TextConfigCard) }
