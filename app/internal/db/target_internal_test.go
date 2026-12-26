package db

import (
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	podYAML = `
pod: {context: c1, namespace: "ns-{name}", selector: "app={name},role=master"}
user: reader
password: [store, read, word]
database: "{name}"
`
	sshYAML = `
ssh: {bastion: me@bastion}
user: reader
password: hidden-word
host: [store, read, host]
port: 6432
database: main
`
	directYAML = `
direct: {}
user: reader
password: hidden-word
host: pg.example
port: 5432
database: main
`
)

func targetOf(t *testing.T, text string) Target {
	t.Helper()

	var out Target
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}

	return out
}

func TestTargetValidate(t *testing.T) {
	t.Parallel()

	check := func(name string, tg *Target) error {
		c := Config{Targets: map[string]Target{name: *tg}, Rows: 200, Bytes: 1 << 10, Timeout: time.Second}

		return c.Validate()
	}

	for _, text := range []string{podYAML, sshYAML, directYAML} {
		tg := targetOf(t, text)
		if err := check("main-1", &tg); err != nil {
			t.Errorf("%s: %v", text, err)
		}
	}

	for _, tc := range []struct {
		name, from string
		edit       func(*Target)
	}{
		{"no way", directYAML, func(tg *Target) { tg.Direct = nil }},
		{"two ways", directYAML, func(tg *Target) { tg.SSH = &SSH{Bastion: "b"} }},
		{"no user", directYAML, func(tg *Target) { tg.User = Value{} }},
		{"no password", directYAML, func(tg *Target) { tg.Password = Secret{} }},
		{"no database", directYAML, func(tg *Target) { tg.Database = Value{} }},
		{"no host", sshYAML, func(tg *Target) { tg.Host = Value{} }},
		{"no port", sshYAML, func(tg *Target) { tg.Port = Value{} }},
		{"a port out of range", sshYAML, func(tg *Target) { tg.Port.Literal = "65536" }},
		{"a socket path for a host", directYAML, func(tg *Target) { tg.Host.Literal = "/tmp" }},
		{"a list of hosts", directYAML, func(tg *Target) { tg.Host.Literal = "a,b" }},
		{"a flag for a bastion", sshYAML, func(tg *Target) { tg.SSH.Bastion = "-oProxyCommand=x" }},
		{"an unknown tls", directYAML, func(tg *Target) { tg.Direct.TLS = "prefer" }},
		{"a pod with a host", podYAML, func(tg *Target) { tg.Host.Literal = "h" }},
		{"a pod without a selector", podYAML, func(tg *Target) { tg.Pod.Selector = "" }},
		{"an unknown placeholder in a selector", podYAML, func(tg *Target) { tg.Pod.Selector = "app={service}" }},
		{"an unknown placeholder beside {name}", podYAML, func(tg *Target) { tg.Database.Literal = "{name}-{service}" }},
		{"an unknown placeholder in an argv", sshYAML, func(tg *Target) { tg.Password = Secret{Value{Argv: []string{"store", "{Name}"}}} }},
		{"rows past the most", directYAML, func(tg *Target) { tg.Rows = maxRows + 1 }},
		{"bytes past the most", directYAML, func(tg *Target) { tg.Bytes = maxBytes + 1 }},
		{"a timeout past the most", directYAML, func(tg *Target) { tg.Timeout = maxTimeout + 1 }},
		{"a keep below 0", directYAML, func(tg *Target) { tg.Keep = -time.Second }},
		{"a keep past the most", directYAML, func(tg *Target) { tg.Keep = maxKeep + 1 }},
	} {
		tg := targetOf(t, tc.from)
		tc.edit(&tg)

		if err := check("main", &tg); err == nil {
			t.Errorf("%s: valid", tc.name)
		} else if strings.Contains(err.Error(), "hidden-word") {
			t.Errorf("%s: the error shows the password: %v", tc.name, err)
		}
	}

	if tg := targetOf(t, directYAML); check("Main/x", &tg) == nil {
		t.Error("a target name with a slash is valid")
	}

	for _, name := range []string{"list", "cancel", "query"} {
		if tg := targetOf(t, directYAML); check(name, &tg) == nil {
			t.Errorf("a target named as the command %s is valid", name)
		}
	}

	out, err := yaml.Marshal(targetOf(t, directYAML))
	if err != nil || strings.Contains(string(out), "hidden-word") {
		t.Errorf("the target as YAML: %v\n%s", err, out)
	}
}

func TestFindTarget(t *testing.T) {
	t.Parallel()

	c := Config{Targets: map[string]Target{"stage": targetOf(t, podYAML+"keep: 30m\n"), "core": targetOf(t, sshYAML)}, Rows: 7, Bytes: 8,
		Timeout: time.Second, Keep: time.Minute}

	got, err := c.find("stage/pay-2")
	if err != nil {
		t.Fatal(err)
	}

	core, err := c.find("core")
	if err != nil {
		t.Fatal(err)
	}

	if got.Keep != 30*time.Minute || core.Keep != time.Minute {
		t.Errorf("keep %s and %s, want the target's own 30m and the section's 1m", got.Keep, core.Keep)
	}

	if got.Pod.Selector != "app=pay-2,role=master" || got.Pod.Namespace != "ns-pay-2" || got.Database.Literal != "pay-2" || got.Rows != 7 {
		t.Errorf("stage/pay-2 = %+v, pod %+v", got, got.Pod)
	}

	if kept := c.Targets["stage"]; kept.Pod.Namespace != "ns-{name}" {
		t.Errorf("the config's own target changed: %+v", kept.Pod)
	}

	for _, spec := range []string{"", "other", "stage", "stage/", "stage/A,b", "stage/x/y", "core/x"} {
		if _, err := c.find(spec); err == nil {
			t.Errorf("%q names a target", spec)
		}
	}
}
