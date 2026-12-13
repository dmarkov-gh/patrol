// Package session is the session service a feature reads Claude sessions and their config through.
package session

import (
	"patrol/internal/session"
)

type (
	// Session is one Claude session.
	Session = session.Session
	// Sessions is the session store.
	Sessions = session.Sessions
	// NamedProfile is a launch profile with its name.
	NamedProfile = session.NamedProfile
	// Profile is a launch profile.
	Profile = session.Profile
	// Folder is a folder a session may use.
	Folder = session.Folder
	// AgentModels are the models of the agents.
	AgentModels = session.AgentModels
	// Config is the session section of the config.
	Config = session.Config
	// ChatPick is the chat a command line picks.
	ChatPick = session.ChatPick
)

// The kinds and states of a session.
const (
	KindPlanner  = session.KindPlanner
	KindRollout  = session.KindRollout
	StateRunning = session.StateRunning
	StateParked  = session.StateParked
)

// DefaultConfig is the session section's defaults.
func DefaultConfig() *Config { return session.DefaultConfig() }

// CutPick cuts a chat pick off words and returns the rest.
func CutPick(words []string, browser bool) (pick ChatPick, rest []string, err error) {
	return session.CutPick(words, browser)
}

// AgentChatOf is the agent a chat name belongs to.
func AgentChatOf(name string) (string, bool) { return session.AgentChatOf(name) }
