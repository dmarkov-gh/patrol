package journal

import (
	"regexp"
	"strings"

	"patrol/internal/agents"
)

const (
	planner       = "planner"
	deputy        = "deputy"
	chatPrefix    = "chat-"
	rolloutPrefix = "rollout:"
)

var taskKey = regexp.MustCompile(`^[A-Z][A-Z0-9]*-\d+$`)

// byPrefix is the member of a name by its prefix, the first match winning.
func byPrefix() [][2]string {
	return [][2]string{
		{"task:", planner}, {"chat-review-", "reviewer"}, {chatPrefix, "chat"}, {rolloutPrefix, "rollout"}, {"review:", "review"},
		{"duty:", "patrol"},
	}
}

// Member is the registry member a member or session name stands for, "" when none fits.
func Member(name string) string {
	if isMember(name) {
		return name
	}

	if taskKey.MatchString(name) {
		return planner
	}

	if agent, ok := strings.CutPrefix(name, "chat-agent-"); ok {
		return known(agent)
	}

	for _, p := range byPrefix() {
		if strings.HasPrefix(name, p[0]) {
			return p[1]
		}
	}

	return sessionAgent(name)
}

// sessionAgent is the agent an `item:N:ROLE:K`, `area:AGENT[:N]` or `ask:AGENT:N` name holds.
func sessionAgent(name string) string {
	switch f := strings.Split(name, ":"); {
	case f[0] == "item" && len(f) == 4:
		return known(f[2])
	case f[0] == "area" && (len(f) == 2 || len(f) == 3), f[0] == "ask" && len(f) == 3:
		return known(f[1])
	}

	return ""
}

// By splits who into its member and, for a session name, that session; an origin such as `area:AGENT` or `task:KEY`
// names no session.
func By(who string) (actor, session string) {
	actor = Member(who)
	if actor == "" || !isSession(who) {
		return actor, ""
	}

	return actor, who
}

func isSession(name string) bool {
	for _, p := range []string{"item:", "ask:", chatPrefix, rolloutPrefix} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}

	return taskKey.MatchString(name) || strings.HasPrefix(name, "area:") && strings.Count(name, ":") == 2
}

// isMember says name is a row of agents.yml.
func isMember(name string) bool { return name != "" && agents.Of(name).Name == name }

// known is name when a session may stand for its row of agents.yml, else "": none stands for the deputy, which signs
// answers.
func known(name string) string {
	if name != deputy && isMember(name) {
		return name
	}

	return ""
}
