// Package prompts is the prompts feature: the instructions and where they are used.
package prompts

import (
	"time"

	"patrol/sdk"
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

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 180

	return sdk.Entry{
		Order:     order,
		What:      "The prompts and skills of the agents",
		Icon:      sdk.IconMessageSquareText,
		Publishes: sdk.Kinds(kindsInstruction),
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
		Keeps: sdk.Owned{Tables: []string{"instruction", "instruction_repo", "request_offer"}},
		Sections: []sdk.BoardSection{
			{Key: KeyInstructions, Routes: []string{sdk.AllRoutes, "pocket"}, Kinds: []string{kindsInstruction}},
			{Key: KeyInstructionUse, Routes: []string{routePatrol, pageInstructions}, Kinds: []string{kindsInstruction}},
			{Key: KeyInstructionTargets, Routes: []string{sdk.AllRoutes}, Kinds: []string{kindsInstruction}},
		},
	}
}
