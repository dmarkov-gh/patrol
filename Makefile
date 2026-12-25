# The checks a change must pass; the steward's coder runs them on what it touched, patrol runs their parts one by one.
# PKGS narrows the Go checks to packages of app/, e.g. PKGS='./internal/runner/... ./cmd/patrol'

PKGS ?= ./...
# go test's cache never rechecks files outside app/; repotest keys it per top dir, .claude per second-level dir.
OUTSIDE := -- . ':!app'
TOPDIRS := $(sort $(shell { git ls-files $(OUTSIDE); git ls-files -o --exclude-standard $(OUTSIDE); } | grep / | grep -v '^\.claude/[^/]*$$' | sed -E 's\#^(\.claude/[^/]+|[^/]+)/.*\#\1\#'))
tree_name = $(shell printf %s '$(1)' | tr -c 'A-Za-z0-9' _)
tree_hash = $(shell { git ls-files -s -- $(1); git diff -- $(1); \
	git ls-files -oz --exclude-standard -- $(1) | xargs -0 shasum; } | shasum | cut -c1-40)
define tree_key
export PATROL_TREE_$(1) := $(2)
TREE_ALL += $(2)
endef
$(eval $(call tree_key,ROOT,$(call tree_hash,':(glob)*')))
$(eval $(call tree_key,_claude,$(call tree_hash,':(glob).claude/*')))
$(foreach d,$(TOPDIRS),$(eval $(call tree_key,$(call tree_name,$(d)),$(call tree_hash,$(d)))))
export PATROL_TREE := $(shell printf %s '$(TREE_ALL)' | shasum | cut -c1-40)
export GOWORK := off
export GOFLAGS := -trimpath

.PHONY: check check-par check-app check-ui app-vet app-test app-lint app-lint-par app-lint-go app-lint-nicks app-lint-dead app-lint-keys ui-gen ui-types ui-check ui-bundle fmt preview-lane

check: ui-types
	$(MAKE) --no-print-directory -j -k check-par

check-par: par-app-vet par-app-test par-app-lint par-ui-check par-ui-bundle

# ui-bundle rewrites app/internal/web/dist, which the Go targets embed.
par-ui-bundle: | par-app-vet par-app-test par-app-lint

# Runs target % with its output buffered and printed whole at its end; no make 4 features (GNU Make 3.81 is the Mac default).
par-%:
	@t=$$(mktemp "$${TMPDIR:-/tmp}/par.XXXXXX"); $(MAKE) --no-print-directory $* >$$t 2>&1; rc=$$?; cat $$t; rm -f $$t; exit $$rc

check-app: app-vet app-test app-lint

# app-lint's govet vets the preview, cgo-off build of PKGS; this vets the packages holding files it does not read.
VET_PKGS ?= ./internal/cli ./internal/fsevents ./internal/machine
app-vet:
	cd app && ../scripts/timed app-vet go vet $(VET_PKGS)

# gotestsum ends the output with the failed tests; the checks step sets PATROL_TEST_JSON and PATROL_TEST_TRACE for test JSON and a go build trace.
# -timeout pairs with goTestTimeout in app/internal/issueflow/checks/blame.go; the checks step SIGQUITs a binary silent past sessions.checks_idle.
# Over about 4 parallel git-heavy tests a binary slows down: the time goes to the kernel.
TEST_PARALLEL ?= 4
# go test keys its cache on the env tests read; a sandbox's proxy URL changes per command.
NO_PROXY_ENV := env -u HTTP_PROXY -u HTTPS_PROXY -u NO_PROXY -u http_proxy -u https_proxy -u no_proxy -u ALL_PROXY -u all_proxy
app-test:
	cd app && ../scripts/timed app-test $(NO_PROXY_ENV) GIT_TEMPLATE_DIR= ../scripts/appkeys go tool -modfile=../tools/go.mod gotestsum --format standard-quiet $(if $(PATROL_TEST_JSON),--jsonfile $(PATROL_TEST_JSON)) -- -tags preview -vet=off -parallel $(TEST_PARALLEL) -timeout 14m $(if $(PATROL_CPUS),-p $(PATROL_CPUS)) $(if $(PATROL_TEST_TRACE),-debug-trace=$(PATROL_TEST_TRACE)) $(if $(TEST_RUN),-run '$(TEST_RUN)') $(PKGS)

app-lint:
	$(MAKE) --no-print-directory -j -k app-lint-par

app-lint-par: app-lint-go par-app-lint-nicks par-app-lint-dead par-app-lint-keys

app-lint-go:
	scripts/timed lint scripts/lint $(PKGS)

app-lint-nicks:
	scripts/timed nicks scripts/jobs/prompts/nicks

app-lint-dead:
	scripts/timed deadcode scripts/deadcode

app-lint-keys:
	cd app && ../scripts/timed TestExampleKeys go test -tags preview -run '^TestExampleKeys$$' ./internal/app

check-ui: ui-types ui-check ui-bundle

ui-gen:
	scripts/timed ui-gen go -C app tool -modfile=../tools/go.mod tygo generate --config tygo.yaml
	scripts/timed ui-gen go -C app run ./cmd/needsgen

ui-types: ui-gen
	@{ git diff --quiet -- ui/src/api && test -z "$$(git ls-files --others --exclude-standard -- ui/src/api)"; } || { git status --short -- ui/src/api; echo "ui/src/api is stale: stage or commit the regenerated types"; exit 1; }

ui-check:
	node ui/stamp.mjs ui-check scripts/timed ui-check npm --prefix ui run check

ui-bundle:
	node ui/stamp.mjs ui-bundle sh -c 'PATROL_BUNDLE_STRICT=1 scripts/timed bundle npm --prefix ui run bundle && scripts/timed budget npm --prefix ui run budget'

fmt:
	scripts/lint fmt
	npm --prefix ui run format

# Serves this checkout's page for 15 minutes on ADDR=127.0.0.1:PORT from `patrol cmux repl url`; run it in the background.
preview-lane:
	test -n '$(ADDR)'
	npm --prefix ui run build
	go -C app build -tags preview -o ../bin/preview ./cmd/patrol
	bin/preview preview serve --for 15m $(ADDR)
