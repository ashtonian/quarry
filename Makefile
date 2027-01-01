# quarry, its provider modules and its observers, which release together at one
# version; internal/pgxconn is the pgx transport the PostgreSQL and CockroachDB
# providers share. "." is quarry itself, the module at the repository root.
# internal/observertest holds the observers to the providers, so neither
# requires the other's libraries; it is never published.
QUARRY_MODULES := . internal/pgxconn quarrypgx quarrycrdb quarrysql quarryslog quarryprom quarryotel internal/observertest
# The modules whose integration tests run on CockroachDB, in a run of their
# own; the rest run on SQLite and PostgreSQL.
QUARRY_COCKROACH_MODULES := quarrycrdb
# The Go request builder and wire types (standard library only), and the
# resource client over it and httpx: no SQL suites.
QUARRY_CLIENT_MODULES := client client/quarryclient
# Every module go.work uses.
MODULES := $(QUARRY_MODULES) $(QUARRY_CLIENT_MODULES)
# Programs that use the modules; tested, never published, kept out of the
# workspace with dependency graphs of their own.
QUARRY_EXAMPLE := examples/server
QUARRY_SQLC_EXAMPLE := examples/sqlc
# sqlc generates the sqlc example's fixed queries; the committed code is
# checked against this release (quarry-sqlc-generate-check).
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0
# Staticcheck runs on Go 1.27.4 or later whatever toolchain vets. Earlier 1.27
# releases write export data with a type's generic methods moved last, so its
# facts for every method declared after a generic one belong to another method
# (golang/go#82106), and SA4023 can panic on them.
STATICCHECK := GOTOOLCHAIN=go1.27.4 go run honnef.co/go/tools/cmd/staticcheck@v0.8.2
# go fix's fixers come with the toolchain, so the check pins the same release.
# Three fixers are off. embedlit flattens literals of embedded structs, which
# the tests of promoted fields spell out on purpose. omitzero deletes omitempty
# from struct-typed fields, where only encoding/json ignores it: the patch
# decoding reads it, and its tests pin that. stditerators turns Value.Field(i)
# walks into Value.Fields(), which also builds each field's StructField: about
# ten times the cost of the walk it replaces.
GOFIX := GOTOOLCHAIN=go1.27.4 go fix -embedlit=false -omitzero=false -stditerators=false
GOFMT = $(shell GOTOOLCHAIN=go1.27.4 go env GOROOT)/bin/gofmt
LINT_TOOLCHAIN ?= $(CURDIR)/tools/lint-toolchain
# actionlint checks every workflow: its YAML, its expressions and the contexts
# they read, reusable workflows' inputs, secrets and permissions, and runner
# labels, the self-hosted ones from .github/actionlint.yaml. Its shellcheck and
# pyflakes passes are off: each runs whichever shellcheck or pyflakes the host
# installed, or none, so a run's result would depend on the host.
ACTIONLINT := go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 -shellcheck= -pyflakes=
# govulncheck reports the known vulnerabilities (vuln.go.dev) a module's code
# calls, in its dependencies and in the standard library of the Go that runs
# it. It runs on the toolchain go selects, not the analyzers' pin: the nightly
# job sets up the latest stable release, the one a build of these modules gets,
# so a standard-library advisory clears once its fix is released.
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
# The repository tools, released from github.com/ashtonian/ci and pinned here
# as module@version. docs-check runs doccheck; the release scripts archive
# with modarchive, which make exports to them.
DOCCHECK := github.com/ashtonian/ci/doccheck@v0.2.0
export MODARCHIVE := github.com/ashtonian/ci/modarchive@v0.2.1
# apidiff compares a module's exported API with its last release's (api-check),
# which make exports it to. golang.org/x/exp tags no release, so the pin is a
# commit's pseudo-version.
export APIDIFF := golang.org/x/exp/cmd/apidiff@v0.0.0-20261221221335-b60be12c2001
# Empty: golangci-lint reports only the issues on lines changed since the merge
# base with origin/main (.lint-overlay.json). 1: every issue.
LINT_ALL ?=
GOLANGCI_LINT := GOTOOLCHAIN=go1.27.4 $(LINT_TOOLCHAIN) run$(if $(LINT_ALL), --new-from-merge-base=)
# The server and sqlc examples, kept out of the workspace, are held to every
# issue whatever LINT_ALL says: each conforms in full, and the job that checks
# them fetches no merge base.
GOLANGCI_LINT_EVERY := GOTOOLCHAIN=go1.27.4 $(LINT_TOOLCHAIN) run --new-from-merge-base=
# The race build instruments every package, modernc.org/sqlite included, at
# about five times the SQLite-backed suites' time. Excluding one package
# (-gcflags=<pkg>=-race=false) leaves the linker its uninstrumented copies of
# generic code every package shares, sync.Map's among them, so the detector
# would report a correct publish through any sync.Map in the binary as a race
# (golang/go#83598).
RACE := -race
MODULE_PATH := github.com/ashtonian/quarry
GITHUB_REPO := $(MODULE_PATH:github.com/%=%)
# The release tools and the workflow tests' modules run from an install of
# go-ci-actions at the commit the release workflow pins. Its installer places
# a commit once, in a directory of its own, and prints that directory
# (go-ci-actions' docs/local-tools.md).
GO_CI_ACTIONS_SHA = $(shell sed -n 's|.*ashtonian/go-ci-actions/release-please@\([0-9a-f]\{40\}\).*|\1|p' .github/workflows/release-please.yml | head -n 1)
INSTALL_TOOLS = curl -fsSL https://raw.githubusercontent.com/ashtonian/go-ci-actions/$(GO_CI_ACTIONS_SHA)/install.cjs | node - $(GO_CI_ACTIONS_SHA)
# Leaves the install's directory in the recipe's $$tools. An installer that
# could not be fetched prints nothing, which the test refuses.
WITH_TOOLS = tools=$$($(INSTALL_TOOLS)) && test -n "$$tools" &&
# The packages the test targets cover: "all", or the import paths a change
# scope reaches.
PACKAGES ?= all
# go test's count flag for the unit targets, whose tests read nothing the test
# cache cannot see. Empty: a package replays its last passing result while its
# test binary and the environment variables and files its tests read are
# unchanged. -count=1 reruns every test.
UNIT_TEST_COUNT ?=
# $(call module-import-path,<module dir>): the module's path.
module-import-path = $(if $(filter .,$(1)),$(MODULE_PATH),$(MODULE_PATH)/$(1))
# $(call nested-modules,<module dir>): the workspace modules inside it.
nested-modules = $(if $(filter .,$(1)),$(filter-out .,$(MODULES)),$(filter $(1)/%,$(MODULES)))
# $(call module-pattern,<module dir>): the go command pattern of its packages
# from the repository root; a directory pattern stops at a nested module.
module-pattern = $(if $(filter .,$(1)),./...,./$(1)/...)
# $(call module-packages,<module dir>): its covered packages: the import paths
# under it, less those of the workspace modules nested inside it.
module-packages = $(filter-out $(foreach n,$(call nested-modules,$(1)),$(MODULE_PATH)/$(n) $(MODULE_PATH)/$(n)/%),$(filter $(call module-import-path,$(1)) $(call module-import-path,$(1))/%,$(PACKAGES)))
# $(call packages,<module dirs>,<build tags>): those modules' covered packages
# under the tags, as go command arguments from the repository root. A ./...
# pattern skips a package whose files the tags all exclude, but go refuses one
# named explicitly, so an explicit list keeps only the packages with a file.
packages = $(strip $(if $(filter all,$(PACKAGES)),$(foreach m,$(1),$(call module-pattern,$(m))),$(call buildable,$(foreach m,$(1),$(call module-packages,$(m))),$(2))))
# $(call buildable,<packages>,<build tags>): the import paths among them with a
# Go file under the tags, and their path/... patterns as they are, except the
# root module's: as an import path it would match every nested module too.
buildable = $(call buildable-paths,$(filter-out %/...,$(1)),$(2)) $(patsubst $(MODULE_PATH)/...,./...,$(filter %/...,$(1)))
buildable-paths = $(if $(strip $(1)),$(shell go list -e -tags='$(2)' -f '{{if or .GoFiles .CgoFiles .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' $(1)))
# $(call scoped,<command and flags>,<module dirs>[,<build tags>]): run it with
# the tags over their covered packages; a change that reaches none of them runs
# nothing.
scoped = $(call scoped-over,$(strip $(1))$(if $(3), -tags=$(3)),$(2),$(call packages,$(2),$(3)))
scoped-over = $(if $(3),$(1) $(3),@echo "no covered packages in $(strip $(2))")
# $(call lint-dirs,<packages>): golangci-lint takes directories, not import
# paths: ./ patterns as they are, and each import path's directory.
lint-dirs = $(strip $(filter ./%,$(1)) $(if $(filter-out ./%,$(1)),$(shell go list -e -f '{{.Dir}}' $(filter-out ./%,$(1)))))
LINT_TAGS := unit,integration
# The Go programs a check runs by their path (go run). Each is build-ignored,
# part of no package, so no package pattern reaches it and the analyzers take
# it as a file.
TOOL_PROGRAMS := $(wildcard tools/*.go)
RELEASE_CHECKS := quarry-release-check quarry-client-release-check quarryclient-release-check

.PHONY: ci lint lint-workflows fix vulncheck test test-ci release-check go-ci-actions-pin release-tools release-config-check release-pr-check release-merge test-quarry-unit test-quarry-race test-quarry-race-all test-quarry-integration test-quarry-cockroach test-quarry-cross-server quarry-postgres-up quarry-postgres-down quarry-cockroach-up quarry-cockroach-report quarry-cockroach-down test-quarry-client quarry-release-check quarry-client-release-check quarryclient-release-check test-quarry-sdk quarry-sdk-release-check quarry-sdk-registry-check quarry-example-check quarry-server-example-check quarry-sqlc-example-check quarry-sqlc-generate quarry-sqlc-generate-check quarry-openapi-client-check quarry-catalog-check docs-check api-check compile-memory

## test: every module from the working tree (go.work), race detector on, and
## the TypeScript SDK. The unit targets take UNIT_TEST_COUNT; -count=1 where a
## test depends on state the test cache cannot see: processes it starts,
## servers, files outside its module. The CockroachDB provider's integration
## tests have a target of their own (test-quarry-cockroach).
test: test-quarry-race-all test-quarry-integration test-quarry-client test-quarry-sdk

## test-ci: the CI configuration's self-tests: the change scope, the workflows'
## gates and the tools the workflows run. They read the workflows and evaluate
## their job gates with go-ci-actions' modules, from the install release-tools
## prints.
test-ci: go-ci-actions-pin
	@$(WITH_TOOLS) PYTHONPATH="$$tools/lib" python3 -B -m unittest discover -s tools -p 'test_ci_*.py'

## test-quarry-unit: quarry unit tests, without the race detector.
test-quarry-unit:
	$(call scoped,go test $(UNIT_TEST_COUNT),$(QUARRY_MODULES),unit)

## test-quarry-race: under the race detector, the quarry tests that run its code
## on several goroutines (files tagged concurrency). Quarry starts no goroutines
## of its own, so only these can race; the rest would cost race builds of
## quarry's test packages for no coverage.
test-quarry-race:
	$(call scoped,go test $(RACE) $(UNIT_TEST_COUNT),$(QUARRY_MODULES),concurrency)

## test-quarry-race-all: every quarry unit test under the race detector.
test-quarry-race-all:
	$(call scoped,go test $(RACE) $(UNIT_TEST_COUNT),$(QUARRY_MODULES),unit)

# SQLite always runs. Supply QUARRY_POSTGRES_DSN and QUARRY_POSTGIS_DSN for SQL parity.
test-quarry-integration:
	$(call scoped,go test $(RACE) -count=1 -timeout=15m,$(filter-out $(QUARRY_COCKROACH_MODULES),$(QUARRY_MODULES)),integration)

## test-quarry-cockroach: the CockroachDB provider's integration tests, its
## corpus run included, on the server QUARRY_COCKROACH_DSN names
## (quarry-cockroach-up). They skip without it, unless QUARRY_REQUIRE_COCKROACH=1.
## Under the race detector they take about 3 minutes in CI on the node
## quarry-cockroach-up starts, the corpus's cases in parallel; the timeout
## stays under a 45-minute job, so a hang still ends with go test's stacks.
test-quarry-cockroach:
	$(call scoped,go test $(RACE) -count=1 -timeout=15m,$(QUARRY_COCKROACH_MODULES),integration)

## test-quarry-cross-server: the pgx providers' tests that need both servers,
## each provider's New refusing the other's, on QUARRY_POSTGRES_DSN and
## QUARRY_COCKROACH_DSN. Each skips without its other server, as the
## single-server suites run it, unless QUARRY_REQUIRE_PG=1 and
## QUARRY_REQUIRE_COCKROACH=1. It names their packages, since a pattern over
## the providers would compile the corpus too, about 6 GB of memory.
QUARRY_CROSS_SERVER_PACKAGES := $(MODULE_PATH)/quarrypgx/internal/crossserver $(MODULE_PATH)/quarrycrdb/internal/crossserver
test-quarry-cross-server:
	$(call scoped-over,go test $(RACE) -tags=integration -count=1 -timeout=5m,quarrypgx quarrycrdb,$(if $(filter all,$(PACKAGES)),$(QUARRY_CROSS_SERVER_PACKAGES),$(filter $(QUARRY_CROSS_SERVER_PACKAGES),$(PACKAGES))))

# The PostgreSQL integration server: one PostGIS server serves both DSN
# variables. postgis/postgis publishes amd64 images only, so arm64 hosts run
# it emulated. CI's jobs run the same image.
QUARRY_PG_IMAGE ?= postgis/postgis:19-3.7@sha256:be7283bbe397ca1462e9706e9d667be18792332f9e14bac07f7562f7731a5201
QUARRY_PG_NAME ?= quarry-postgres
QUARRY_PG_PORT ?= 55432
QUARRY_PG_READY_SECONDS ?= 180
QUARRY_PG_DSN = postgres://quarry:quarry@127.0.0.1:$(QUARRY_PG_PORT)/quarry?sslmode=disable
# PgBouncer in front of it in transaction and statement pool mode.
QUARRY_PGBOUNCER_IMAGE ?= edoburu/pgbouncer:v1.26.2-p0@sha256:001ba8507c02529935f25116d7ca678b95a1112c7b1d8b682f6d986b8c76f28c
QUARRY_PGBOUNCER_TRANSACTION_PORT ?= 56432
QUARRY_PGBOUNCER_STATEMENT_PORT ?= 56433
QUARRY_PGBOUNCER_DSN = postgres://quarry:quarry@127.0.0.1:$(1)/quarry?sslmode=disable

## quarry-postgres-up: start the PostgreSQL integration server and the
## PgBouncer servers in front of it, and print the exports that point the
## quarry tests at them: eval "$(make -s quarry-postgres-up)". A server that
## stops while starting, or is not ready in time, is removed with the others
## after its log is printed (tools/db-up.sh).
quarry-postgres-up:
	@bash tools/db-up.sh --engine postgres --name '$(QUARRY_PG_NAME)' --image '$(QUARRY_PG_IMAGE)' --platform linux/amd64 \
		--port '$(QUARRY_PG_PORT)' --user quarry --ready-seconds '$(QUARRY_PG_READY_SECONDS)' \
		--pgbouncer-image '$(QUARRY_PGBOUNCER_IMAGE)' \
		--pgbouncer '$(QUARRY_PG_NAME)-pgbouncer-transaction:$(QUARRY_PGBOUNCER_TRANSACTION_PORT):transaction' \
		--pgbouncer '$(QUARRY_PG_NAME)-pgbouncer-statement:$(QUARRY_PGBOUNCER_STATEMENT_PORT):statement'
	@echo "export QUARRY_POSTGRES_DSN='$(QUARRY_PG_DSN)'"
	@echo "export QUARRY_POSTGIS_DSN='$(QUARRY_PG_DSN)'"
	@echo "export QUARRY_PGBOUNCER_TRANSACTION_DSN='$(call QUARRY_PGBOUNCER_DSN,$(QUARRY_PGBOUNCER_TRANSACTION_PORT))'"
	@echo "export QUARRY_PGBOUNCER_STATEMENT_DSN='$(call QUARRY_PGBOUNCER_DSN,$(QUARRY_PGBOUNCER_STATEMENT_PORT))'"

## quarry-postgres-down: stop and remove the PostgreSQL integration server,
## its PgBouncer servers and their network.
quarry-postgres-down:
	docker rm -f $(QUARRY_PG_NAME) $(QUARRY_PG_NAME)-pgbouncer-transaction $(QUARRY_PG_NAME)-pgbouncer-statement
	if docker network inspect $(QUARRY_PG_NAME)-net >/dev/null 2>&1; then docker network rm $(QUARRY_PG_NAME)-net; fi

# The CockroachDB integration server: one insecure node, pinned by digest (an
# index of amd64 and arm64 images), its memory bounded, a quarter of it the
# node's cache and a quarter its SQL memory, and its diagnostics reporting off
# (tools/db-up.sh).
QUARRY_CRDB_IMAGE ?= cockroachdb/cockroach:v26.4.3@sha256:e65ed42aecf4ff3090301a06c3bfcc1e7a079bc97878cefb844b7b811f40c764
QUARRY_CRDB_NAME ?= quarry-cockroach
QUARRY_CRDB_PORT ?= 56257
QUARRY_CRDB_MEMORY ?= 4g
QUARRY_CRDB_READY_SECONDS ?= 120
QUARRY_CRDB_GC_TTL_SECONDS ?= 600
QUARRY_CRDB_DSN = postgresql://root@127.0.0.1:$(QUARRY_CRDB_PORT)/quarry?sslmode=disable

## quarry-cockroach-up: start the CockroachDB integration server and print the
## export that points the quarry tests at it: eval "$(make -s quarry-cockroach-up)".
## A server that stops while starting, or is not ready in time, is removed
## after its log is printed (tools/db-up.sh).
quarry-cockroach-up:
	@bash tools/db-up.sh --engine cockroachdb --name '$(QUARRY_CRDB_NAME)' --image '$(QUARRY_CRDB_IMAGE)' \
		--port '$(QUARRY_CRDB_PORT)' --user quarry --memory '$(QUARRY_CRDB_MEMORY)' --ready-seconds '$(QUARRY_CRDB_READY_SECONDS)' --gc-ttl-seconds '$(QUARRY_CRDB_GC_TTL_SECONDS)'
	@echo "export QUARRY_COCKROACH_DSN='$(QUARRY_CRDB_DSN)'"

## quarry-cockroach-report: print how the CockroachDB integration server ended,
## or that it runs, and the end of its logs (tools/db-report.sh).
quarry-cockroach-report:
	@bash tools/db-report.sh '$(QUARRY_CRDB_NAME)'

## quarry-cockroach-down: stop and remove the CockroachDB integration server.
quarry-cockroach-down:
	docker rm -f $(QUARRY_CRDB_NAME)

## test-quarry-client: client's and client/quarryclient's unit tests, race
## detector on, against quarry's recorded wire and corpora (testdata).
## Always -count=1: testdata is outside both modules, and go test's cache
## checks no file a test reads outside its module, so a changed corpus would
## replay the last passing result.
test-quarry-client:
	$(call scoped,go test $(RACE) -count=1,$(QUARRY_CLIENT_MODULES),unit)

## release-check: each published module as a consumer gets it: outside the
## workspace, its dependencies at the versions its go.mod requires. The test
## targets run these tests under the race detector; these run them once without
## it, against the archive and its required versions.
release-check: $(RELEASE_CHECKS)

## quarry-release-check: quarry, its providers and its observers as a consumer
## gets them, outside the workspace, from module archives of the working tree,
## with client archived beside them at their shared version.
quarry-release-check:
	bash tools/check-quarry-release.sh

## quarry-client-release-check: client's module archive in a fresh consumer.
quarry-client-release-check:
	bash tools/check-quarry-client-release.sh

## quarryclient-release-check: client/quarryclient's module archive in a fresh
## consumer, with client archived beside it at their shared version.
quarryclient-release-check:
	bash tools/check-quarryclient-release.sh

## test-quarry-sdk: the repository's pnpm contract and the check of it, then the
## TypeScript SDK's type checks, lint, tests and shared corpora, and its build.
test-quarry-sdk:
	node tools/check-pnpm.mjs
	node --test tools/check-pnpm.test.mjs
	cd sdk/ts && pnpm install --frozen-lockfile && pnpm run check && pnpm run check:compat && pnpm run lint && pnpm test && pnpm run build

## quarry-sdk-release-check: the packed SDK in a fresh consumer (run
## test-quarry-sdk first, which builds it).
quarry-sdk-release-check:
	bash tools/check-quarry-sdk-release.sh

## quarry-sdk-registry-check: bounded registry availability and integrity checks
quarry-sdk-registry-check:
	node --test tools/check-quarry-sdk-registry.test.mjs

## quarry-example-check: check the Quarry examples, modules outside the
## workspace, against the Quarry working tree: the server example
## (quarry-server-example-check) and the sqlc example
## (quarry-sqlc-example-check). Their tests run on SQLite, and on the servers
## QUARRY_POSTGRES_DSN and QUARRY_COCKROACH_DSN name (quarry-postgres-up,
## quarry-cockroach-up); those legs skip without them, unless
## QUARRY_REQUIRE_PG=1 and QUARRY_REQUIRE_COCKROACH=1.
quarry-example-check: quarry-server-example-check quarry-sqlc-example-check

## quarry-server-example-check: check the server example's generated query
## catalogs (quarry-catalog-check) and OpenAPI client
## (quarry-openapi-client-check), then tidy, vet, go fix -diff, staticcheck,
## golangci-lint (every issue) and test it under race. Its tests, the
## README's walkthrough among them, run on SQLite, and on PostgreSQL and
## CockroachDB (quarry-example-check).
quarry-server-example-check: quarry-catalog-check quarry-openapi-client-check
	cd $(QUARRY_EXAMPLE) && GOWORK=off go mod tidy -diff && GOWORK=off go vet -tags=unit,integration ./... && GOWORK=off $(GOFIX) -diff -tags=unit,integration ./... && GOWORK=off $(STATICCHECK) -tags=unit,integration ./... && GOWORK=off $(GOLANGCI_LINT_EVERY) --build-tags=unit,integration ./... && GOWORK=off go test $(RACE) -tags=unit,integration -count=1 ./...

## quarry-sqlc-example-check: tidy, vet, go fix -diff, staticcheck,
## golangci-lint (every issue) and test the sqlc example under race: quarry and
## sqlc in one transaction on SQLite, and on PostgreSQL (quarry-example-check).
## Its generated code is checked by quarry-sqlc-generate-check.
quarry-sqlc-example-check:
	cd $(QUARRY_SQLC_EXAMPLE) && GOWORK=off go mod tidy -diff && GOWORK=off go vet -tags=integration ./... && GOWORK=off $(GOFIX) -diff -tags=integration ./... && GOWORK=off $(STATICCHECK) -tags=integration ./... && GOWORK=off $(GOLANGCI_LINT_EVERY) --build-tags=integration ./... && GOWORK=off go test $(RACE) -tags=integration -count=1 ./...

## quarry-sqlc-generate: regenerate the sqlc example's fixed queries
## (internal/pgdb, internal/litedb, internal/onestructdb) from its sqlc.yaml with
## the pinned sqlc.
quarry-sqlc-generate:
	cd $(QUARRY_SQLC_EXAMPLE) && $(SQLC) generate

## quarry-sqlc-generate-check: fail when the sqlc example's committed code
## differs from what the pinned sqlc generates from its SQL and sqlc.yaml (sqlc
## diff); fix it with quarry-sqlc-generate.
quarry-sqlc-generate-check:
	cd $(QUARRY_SQLC_EXAMPLE) && $(SQLC) diff

## quarry-openapi-client-check: regenerate the Quarry server example's
## OpenAPI client (internal/productsapi) from its openapi.json into a
## temporary directory and fail when it differs from the committed one
## (refresh it with go generate ./internal/productsapi there). The example's
## tests hold openapi.json to the document the server serves.
quarry-openapi-client-check:
	cd $(QUARRY_EXAMPLE) && scratch=$$(mktemp -d) && trap 'rm -rf "$$scratch"' EXIT && \
		GOWORK=off go tool oapi-codegen -config internal/productsapi/oapi-codegen.yaml -o "$$scratch/client.gen.go" openapi.json && \
		diff -u internal/productsapi/client.gen.go "$$scratch/client.gen.go"

## quarry-catalog-check: fail when a query catalog under the Quarry server
## example's internal/catalog is stale, missing or orphaned against the model
## it is generated from (refresh them with go run ./cmd/generate there).
quarry-catalog-check:
	cd $(QUARRY_EXAMPLE) && GOWORK=off go run ./cmd/generate -check

## docs-check: every module's Markdown, in the workspace or not, against its
## code: Go identifiers, relative links and anchors, code maps (doccheck, with
## the allow list .doccheck.json); and quarry's guide tables against the code
## they render from: its operator, option and error tables (TestDocTables) and
## its capability matrix (TestCapabilityMatrix), which needs no database.
docs-check:
	GOWORK=off go run $(DOCCHECK) -root . -allow .doccheck.json
	go test -tags=unit -count=1 -run '^TestDocTables$$' ./internal/apitest/wire && go test -tags=integration -count=1 -run '^TestCapabilityMatrix$$' ./internal/corpus/

## lint: actionlint over the workflows (lint-workflows), gofmt over every
## tracked Go file, then go vet, go fix -diff, staticcheck and golangci-lint
## over every published module's covered packages, with both build tags in one
## pass: no file requires either tag's absence, and over each Go program in
## tools/ (TOOL_PROGRAMS). golangci-lint reports only new issues unless
## LINT_ALL=1; gofmt and go fix report every one. make fix applies gofmt's and
## go fix's.
lint: lint-workflows
	@unformatted="$$(git ls-files '*.go' | xargs $(GOFMT) -l)" || exit 1; \
	if [ -n "$$unformatted" ]; then printf 'gofmt: run make fix\n%s\n' "$$unformatted"; exit 1; fi
	$(call scoped,go vet,$(MODULES),$(LINT_TAGS))
	$(call scoped,$(GOFIX) -diff,$(MODULES),$(LINT_TAGS))
	$(call scoped,$(STATICCHECK),$(MODULES),$(LINT_TAGS))
	$(call scoped-over,$(GOLANGCI_LINT) --build-tags=$(LINT_TAGS),$(MODULES),$(call lint-dirs,$(call packages,$(MODULES),$(LINT_TAGS))))
	@for program in $(TOOL_PROGRAMS); do \
		echo "lint: $$program"; \
		go vet "$$program" && $(GOFIX) -diff "$$program" && $(STATICCHECK) "$$program" && $(GOLANGCI_LINT) "$$program" || exit 1; \
	done

## lint-workflows: actionlint over every workflow in .github/workflows.
lint-workflows:
	$(ACTIONLINT)

## fix: apply gofmt to every tracked Go file and go fix's fixers, as lint checks
## them, to every published module's covered packages.
fix:
	git ls-files '*.go' | xargs $(GOFMT) -w
	$(call scoped,$(GOFIX),$(MODULES),$(LINT_TAGS))

## vulncheck: govulncheck over every published module, in the workspace, and
## over each example on its own go.mod, against the vulnerability database as it
## stands: it fails on a vulnerability the code calls, not on one in a package it
## never reaches. The nightly workflow runs it whether main moved or not.
# Every module's path is below the root's, so one pattern names them all.
vulncheck:
	$(GOVULNCHECK) $(MODULE_PATH)/...
	set -e; for m in $(QUARRY_EXAMPLE) $(QUARRY_SQLC_EXAMPLE); do echo "vulncheck: $$m"; (cd $$m && GOWORK=off $(GOVULNCHECK) ./...); done

go-ci-actions-pin:
	@test -n "$(GO_CI_ACTIONS_SHA)" || { echo 'no ashtonian/go-ci-actions/release-please pin in .github/workflows/release-please.yml' >&2; exit 2; }

## release-tools: go-ci-actions at the commit the release workflow pins,
## installed once per commit; prints the install's directory. The targets
## below and test-ci run from it.
release-tools: go-ci-actions-pin
	@$(WITH_TOOLS) echo "$$tools"

## release-config-check: the release-please configuration against what a release
## needs of it: the tags, the linked group, and every version a release moves.
release-config-check: go-ci-actions-pin
	@$(WITH_TOOLS) node "$$tools/release-please/check-config.mjs"

## api-check: each published module's API, with the types of internal packages
## it exports, against its last release, read from that release's tag
## (apidiff). It lists a v0 module's incompatible changes and fails on any in
## a module at v1 or above, where one is a new major version at a /vN module
## path (docs/internals/releases.md, Compatibility). It needs the repository's history
## and tags.
api-check:
	python3 -B tools/ci_api_check.py

## compile-memory: the peak resident memory of every compile and link of the
## published modules' packages and tests, each compiled afresh under both
## build tags. It lists the largest and fails when one takes more than
## COMPILE_MEMORY_LIMIT_MIB: a package past the bound is split
## (docs/internals/compile-memory.md).
COMPILE_MEMORY_LIMIT_MIB ?= 2048
compile-memory:
	python3 -B tools/ci_compile_memory.py --limit-mib=$(COMPILE_MEMORY_LIMIT_MIB) --tags=$(LINT_TAGS) $(foreach m,$(MODULES),$(call module-pattern,$(m)))

## release-pr-check: the open release PR's merge into main, as origin has both
## branches now: it is release-please's build on main's current head, its
## commits made by GitHub for release-please's account, releases something, and
## its go.work.sum holds the go.mod checksums that release requires. It changes
## nothing. It reads GitHub's API with GITHUB_TOKEN, else gh auth token's.
release-pr-check: go-ci-actions-pin
	@$(WITH_TOOLS) GITHUB_TOKEN="$${GITHUB_TOKEN:-$$(gh auth token)}" node "$$tools/release-please/check-release-sums.mjs" --pull-request --repo $(GITHUB_REPO)

## release-merge: merge the open release PR: release-pr-check's check, then a
## signed merge commit of the head it passed onto the main it read, pushed to
## release-merge/<number>, where ci.yml runs on it, and once CI has passed
## there, to main; each push under a lease on both branches. It merges nothing
## the check refuses, nothing CI has not passed on, and nothing once main or
## the release PR has moved. RELEASE_MERGE_DRY_RUN=1 prints the commit and push
## commands instead of running them.
release-merge: go-ci-actions-pin
	@$(WITH_TOOLS) GITHUB_TOKEN="$${GITHUB_TOKEN:-$$(gh auth token)}" node "$$tools/release-please/release-merge.mjs" --repo $(GITHUB_REPO) $(if $(RELEASE_MERGE_DRY_RUN),--dry-run)

## ci: what CI runs, but test-quarry-cockroach and test-quarry-cross-server.
## test's integration tests skip a database server whose DSN variable is
## unset.
ci: test-ci lint test release-check release-config-check api-check compile-memory quarry-sdk-release-check quarry-sdk-registry-check quarry-example-check quarry-sqlc-generate-check docs-check vulncheck
