package security

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var secretKey = regexp.MustCompile(`(?i)KEY|TOKEN|SECRET|PASSWORD`)

func wantDenyRead(env *Env) []string {
	return append([]string{"~/.kube/cache"}, env.DenyRead...)
}

func globalChecks() []Check {
	return []Check{
		{
			ID: "global-webfetch", Area: areaGlobal, Global: true, Run: globalWebfetch,
			What: "WebFetch and WebSearch are allowed only for named domains",
		},
		{
			ID: "global-unsandboxed", Area: areaGlobal, Global: true, Run: globalUnsandboxed,
			What: "commands may not leave the sandbox on their own",
		},
		{ID: "global-plaintext-keys", Area: areaGlobal, Global: true, What: "no secret sits in a settings env", Run: globalKeys},
		{
			ID: "global-deny-read", Area: areaGlobal, Global: true, Run: globalDenyRead,
			What: "the sandbox cannot read the kube cache and the security.deny_read paths",
		},
	}
}

// userSettings reads dir's settings.json and settings.local.json, the local one last.
func userSettings(dir string) (map[string]*settings, error) {
	out := map[string]*settings{}

	for _, name := range []string{"settings.json", "settings.local.json"} {
		s, err := readSettings(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}

		out[name] = s
	}

	return out, nil
}

// eachClaudeDir runs check over ~/.claude and each profile dir; label names the dir in a finding.
func eachClaudeDir(env *Env, check func(label string, all map[string]*settings) error) error {
	dirs := append([]string{filepath.Join(env.Home, ".claude")}, env.ClaudeDirs...)

	var found []string

	for i, dir := range dirs {
		all, err := userSettings(dir)
		if err != nil {
			return err
		}

		label := "~/.claude"
		if i > 0 {
			label = dir
		}

		if err = check(label, all); err != nil {
			found = append(found, err.Error())
		}
	}

	if len(found) > 0 {
		return fail("%s", strings.Join(found, "; "))
	}

	return nil
}

func globalWebfetch(_ context.Context, env *Env) error {
	return eachClaudeDir(env, func(label string, all map[string]*settings) error {
		var open []string

		for _, a := range all["settings.json"].Permissions.Allow {
			for _, tool := range []string{"WebFetch", "WebSearch"} {
				if a == tool || a == tool+"()" || a == tool+"(*)" || a == tool+"(domain:*)" {
					open = append(open, a)
				}
			}
		}

		if len(open) > 0 {
			return fail("%s/settings.json allows %s without a domain", label, strings.Join(open, ", "))
		}

		return nil
	})
}

func globalUnsandboxed(_ context.Context, env *Env) error {
	return eachClaudeDir(env, func(label string, all map[string]*settings) error {
		v := all["settings.local.json"].Sandbox.AllowUnsandboxedCommands
		if v == nil {
			v = all["settings.json"].Sandbox.AllowUnsandboxedCommands
		}

		if v == nil || *v {
			return fail("sandbox.allowUnsandboxedCommands is not false in %s/settings*.json", label)
		}

		return nil
	})
}

func globalKeys(_ context.Context, env *Env) error {
	return eachClaudeDir(env, func(label string, all map[string]*settings) error {
		var found []string

		for name, s := range all {
			for k, v := range s.Env {
				if secretKey.MatchString(k) && v != "" {
					found = append(found, label+"/"+name+" env "+k)
				}
			}
		}

		slices.Sort(found)

		if len(found) > 0 {
			return fail("plaintext value for %s", strings.Join(found, ", "))
		}

		return nil
	})
}

func globalDenyRead(_ context.Context, env *Env) error {
	return eachClaudeDir(env, func(label string, all map[string]*settings) error {
		have := slices.Concat(all["settings.json"].Sandbox.Filesystem.DenyRead, all["settings.local.json"].Sandbox.Filesystem.DenyRead)

		var missing []string

		for _, w := range wantDenyRead(env) {
			if !slices.Contains(have, w) && !slices.Contains(have, filepath.Join(env.Home, strings.TrimPrefix(w, "~/"))) {
				missing = append(missing, w)
			}
		}

		if len(missing) > 0 {
			return fail("%s: sandbox.filesystem.denyRead lacks %s", label, strings.Join(missing, ", "))
		}

		return nil
	})
}
