//go:build preview

package app

import (
	"os"
	"slices"

	dbfeature "patrol/features/db"
	"patrol/features/docker"
	errorsfeature "patrol/features/errors"
	issuesfeature "patrol/features/issues"
	machinefeature "patrol/features/machine"
	"patrol/features/pins"
	"patrol/internal/config"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/web"
)

// PreviewModules are the page commands and board sections of the preview, with fixture views for the outer modules' keys.
func PreviewModules() ([]features.Command, []features.BoardSection, error) {
	man, err := NewManifest()
	if err != nil {
		return nil, nil, err
	}

	reg, err := patrol.Registry(man, featurelist.Declarations()...)
	if err != nil {
		return nil, nil, err
	}

	now := web.PreviewNow()
	fixtures := slices.Concat(docker.Preview(now), machinefeature.Preview(now), pins.Preview(man, now), dbfeature.Preview(now),
		errorsfeature.Preview(now), issuesfeature.Preview(now))
	secs := reg.Sections()

	for i := range secs {
		if j := slices.IndexFunc(fixtures, func(f features.BoardSection) bool { return f.Key == secs[i].Key }); j >= 0 {
			secs[i] = fixtures[j]
		}
	}

	return reg.PageCommands(), secs, nil
}

// sample is the site config the preview's Config section shows.
const sample = `jira: {site: "https://acme.atlassian.net", project: DEMO, email_cmd: [op, read, "op://Vault/Tracker/username"]}
gitlab: {host: gitlab.example, developers: [a.dev, b.dev, c.dev], reviewers: [a.dev, b.dev]}
rollouts:
  kube:
    clusters:
      demo-stage: {env: stage, namespaces: [acme-stage], prometheus: prometheus.demo-stage.example, allow: [port-forward, exec]}
      prod0: {env: prod, namespaces: [acme], allow: [port-forward]}
  release: {title_key: '^([A-Z][A-Z0-9]+-\d+):'}
app:
  log: {level: warn}
  paths: {repos: ../repos}
  languages: {team: German}
  checks:
    vpn: {type: cmd, run: [scutil, --nc, status, Demo], before: [task-start, poll], on_fail: stop}
claude: {profiles: {work: {config_dir: ~/.claude-second}}}
team:
  agents:
    coder: {effort: high}
    designer: {deep: 168h}
issues: {parallel: 4}
tasks: {steps: {code: {parallel: 2}}}
work-net:
  checks:
    work-net: {type: tcp, target: "gitlab.example:443", every: 30s}
repositories:
  repos:
    acme/pictures: {worktree: {refresh: [[make, setup]]}, make: {targets: [check]}, docker: {without: true}}
plugins:
  marketplaces:
    - {name: acme-marketplace, url: 'https://git.example/acme/marketplace.git', ref: main}
    - {name: acme-tools, url: 'https://git.example/acme/tools.git'}
`

// SampleView is the config view of a sample site.
func SampleView() *web.ConfigView {
	y, err := config.Bytes([]byte(sample))
	if err != nil {
		panic(err)
	}

	sh, err := readShared(y, os.Stderr)
	if err != nil {
		panic(err)
	}

	s, err := readSections(y)
	if err != nil {
		panic(err)
	}

	v := View("config.yml", y.Data, effective(sh, s), routes(s.profiles, s.patrol.WorkAgents()))
	mark(v, y.Data, s.man)

	return v
}
