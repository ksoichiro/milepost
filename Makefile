BINARY := bin/milepost
# Only version tags count: the tag `builds` holds the published binaries.
VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty)
# The commit of the build, and whether it had local changes. Untracked files
# count, because Go compiles them too.
BUILD_COMMIT := $(shell git rev-parse HEAD)
BUILD_TREE := $(if $(shell git status --porcelain),dirty,clean)
# The place of the commit in the history of main, as in the published manifests.
# An update never goes to a lower one.
BUILD_SEQUENCE := $(shell git rev-list --count --first-parent HEAD)
# Where `install` puts milepost.
INSTALL_DIR ?= $(HOME)/.local/bin
export INSTALL_DIR
# The launchd label of the server agent; -backup, -preview, -updater and -runner are
# added for the others.
LAUNCHD_LABEL ?= com.ksoichiro.milepost
export LAUNCHD_LABEL
LDFLAGS := -X github.com/ksoichiro/milepost/internal/cli.Version=$(VERSION) \
	-X github.com/ksoichiro/milepost/internal/cli.Commit=$(BUILD_COMMIT) \
	-X github.com/ksoichiro/milepost/internal/cli.Tree=$(BUILD_TREE) \
	-X github.com/ksoichiro/milepost/internal/cli.Sequence=$(BUILD_SEQUENCE)

.PHONY: test-load-check build install deploy deploy-nobackup restart test coverage-html lint ci openapi openapi-check web web-lint web-test web-e2e skew web-size tla extension-test seed preview preview-stop install-preview deploy-preview restart-preview install-plists install-runner-plist install-vps install-vps-units install-vps-offsite deploy-vps deploy-vps-nobackup rollback-vps rollback-vps-db load-test-vps build-linux build-darwin

MILEPOST_URL ?= http://127.0.0.1:3832
MILEPOST_TEST_MAX_RUNS ?= 2
export MILEPOST_TEST_MAX_RUNS

build: web
	go build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/milepost

# The web UI is embedded at build time, so install must rebuild it too or the
# installed binary serves whatever internal/webui/dist last held.
install: web
	go build -ldflags "$(LDFLAGS)" -o "$(INSTALL_DIR)/milepost" ./cmd/milepost

# Check the migrations first, then back up through the running server, because
# the new binary applies pending migrations on start. A failed check or backup
# aborts the deploy. The migration check exists because branches merged into
# main can clash (two migrations with one version) without any branch's CI
# failing, and the server then dies on start. Only main is deployed, so the
# running server never gets a change that is not merged. `milepost config check`
# also aborts the deploy when the config file has a typo (the server only warns
# about unknown keys, so a typo would otherwise go unnoticed).
# `config require-local` comes first in both targets: the backup follows the
# configured URL while the restart is always this machine's, so with the server on
# a VPS they would back up one server and restart another.
deploy:
	@test "$$(git branch --show-current)" = main || { echo "deploy runs only on main (on $$(git branch --show-current))" >&2; exit 1; }
	go run ./cmd/milepost config require-local
	go test -count=1 -run TestMigrationsApplyToFreshDatabase ./internal/store/
	go run ./cmd/milepost config check
	"$(INSTALL_DIR)/milepost" data backup
	$(MAKE) install
	$(MAKE) restart

# Recovery for a server that is down: deploy without the backup, which goes
# through the running server and fails with connection refused. Kept apart from
# deploy so a skipped backup is never a flag left on by mistake. The migration
# check still runs, since a failing start is the usual reason the server is down.
# The config check does not: the server only warns about unknown keys, and a
# check that fails would block the very recovery this target is for.
deploy-nobackup:
	@test "$$(git branch --show-current)" = main || { echo "deploy-nobackup runs only on main (on $$(git branch --show-current))" >&2; exit 1; }
	go run ./cmd/milepost config require-local
	go test -count=1 -run TestMigrationsApplyToFreshDatabase ./internal/store/
	$(MAKE) install
	$(MAKE) restart

# Restart the launchd-managed production server (kills it first with -k).
restart:
	launchctl kickstart -k gui/$$(id -u)/$(LAUNCHD_LABEL)

# The server on a Linux VPS, managed from this machine (deploy/README.md, "Server
# on a Linux VPS"). VPS is a host name ssh knows. VPS_RUN_AS is the user that runs the
# server, when it is not the one ssh logs in as. Skipping the backup and restoring
# the database are targets of their own, for the reason deploy-nobackup is one.
export VPS_RUN_AS
install-vps:
	VERSION="$(VERSION)" scripts/vps.sh install "$(VPS)"

install-vps-units:
	scripts/vps.sh units "$(VPS)"

# Sets up the off-site backup, or replaces its script and units.
install-vps-offsite:
	scripts/vps.sh offsite "$(VPS)"

deploy-vps:
	VERSION="$(VERSION)" scripts/vps.sh update "$(VPS)"

deploy-vps-nobackup:
	VERSION="$(VERSION)" scripts/vps.sh update-nobackup "$(VPS)"

rollback-vps:
	scripts/vps.sh rollback "$(VPS)"

rollback-vps-db:
	scripts/vps.sh rollback-db "$(VPS)"

# Measures memory, times and disk use on the VPS with made-up data.
# LOAD_TEST_ARGS goes to scripts/load-test.py.
load-test-vps:
	VERSION="$(VERSION)" LOAD_TEST_ARGS="$(LOAD_TEST_ARGS)" scripts/vps.sh load-test "$(VPS)"

# The SQLite driver is pure Go, so no C cross compiler is needed.
LINUX_ARCH ?= amd64
build-linux: web
	CGO_ENABLED=0 GOOS=linux GOARCH=$(LINUX_ARCH) go build -ldflags "$(LDFLAGS)" -o bin/milepost-linux-$(LINUX_ARCH) ./cmd/milepost

# CI publishes this one too, and linux-arm64 from build-linux. The Go linker
# signs it ad hoc, so it also starts on a Mac when Linux built it.
build-darwin: web
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/milepost-darwin-arm64 ./cmd/milepost

test-load-check:
	@python3 scripts/check-test-load.py

# Coverage needs -covermode=atomic next to -race. The floor lives in
# scripts/go-coverage-floor (see "Coverage" in AGENTS.md).
test: test-load-check
	python3 -B -m unittest discover -s scripts/tests
	go test -race -coverprofile=coverage.out -covermode=atomic ./...
	python3 -B scripts/check-go-coverage.py coverage.out scripts/go-coverage-floor

# HTML view of the profile the last `make test` wrote.
coverage-html:
	go tool cover -html=coverage.out -o coverage.html

lint:
	go -C tools build -o ../bin/golangci-lint github.com/golangci/golangci-lint/v2/cmd/golangci-lint
	bin/golangci-lint run

ci: test-load-check lint test web-lint web-test extension-test openapi-check

# The Go binary embeds the web build, so build it into internal/webui/dist
# before compiling.
web:
	pnpm --dir web install --frozen-lockfile && pnpm --dir web build

web-lint:
	pnpm --dir web install --frozen-lockfile && pnpm --dir web lint

web-test: test-load-check
	pnpm --dir web install --frozen-lockfile && pnpm --dir web test

openapi:
	go run ./internal/cmd/openapi -out web/openapi.json
	pnpm --dir web openapi

# What programs of the current runner protocol exchange with the server. A Go
# test fails when the file is out of date.
compat:
	go run ./internal/cmd/compat

openapi-check: openapi
	git diff --exit-code -- web/openapi.json web/src/api/schema.d.ts

extension-test:
	node --test extensions/chrome/lib.test.js

# End-to-end flows against the built binary. Not part of `ci`: the e2e job in
# the workflow runs it after installing Chromium.
web-e2e: test-load-check build
	pnpm --dir web e2e

# Published builds as runners of today's server: the last one of the runner
# protocol before and the first one of the current protocol. Needs the network
# and a signed-in gh.
skew:
	rm -rf bin/skew
	go build -o bin/skew/server ./cmd/milepost
	go run ./internal/cmd/publish skew -server bin/skew/server -out bin/skew
	MILEPOST_SKEW_DIR=$(CURDIR)/bin/skew go test -count=1 -v -run '^TestPublishedRunnersEndToEnd$$' ./internal/cli

# TLA+ models under docs/tla, checked with TLC (needs Java). Not part of `ci`:
# run it when you change what the models follow (docs/tla/README.md).
tla:
	./scripts/tla.sh

# Gzipped entry-chunk budget. Not part of `ci` because it needs the web build,
# which the `e2e` job already does; that job runs this target too.
web-size: web
	./scripts/check-bundle-size.sh

# Fills a fresh server (MILEPOST_URL) with demo data; refuses a non-empty one.
seed:
	./scripts/seed.sh $(MILEPOST_URL)

# Per-worktree preview server next to production (see docs for milepost-preview).
# PREVIEW_FLAGS=--reset wipes and re-seeds the preview's data.
# TASK=<milepost task ID> shows the task next to the preview name.
preview: build
	go run ./cmd/milepost-preview start $(if $(TASK),--task $(TASK)) $(PREVIEW_FLAGS)

preview-stop:
	go run ./cmd/milepost-preview stop

install-plists:
	python3 scripts/install-plists.py

# For a machine that runs `milepost runner run`. Not part of install-plists,
# because launchd starts everything it finds at login.
install-runner-plist:
	python3 scripts/install-plists.py --runner

install-preview:
	go build -o "$(INSTALL_DIR)/milepost-preview" ./cmd/milepost-preview

# Like deploy, only main is installed: the proxy serves every worktree's
# preview, so it must not run a branch's unmerged code. Restarting the proxy
# leaves the preview servers running.
deploy-preview:
	@test "$$(git branch --show-current)" = main || { echo "deploy-preview runs only on main (on $$(git branch --show-current))" >&2; exit 1; }
	$(MAKE) install-preview
	$(MAKE) restart-preview

restart-preview:
	launchctl kickstart -k gui/$$(id -u)/$(LAUNCHD_LABEL)-preview
