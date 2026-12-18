# quarry and its provider modules, which release together at one version;
# internal/pgxconn is the pgx transport the PostgreSQL and CockroachDB
# providers share. "." is quarry itself, the module at the repository root.
QUARRY_MODULES := . internal/pgxconn quarrypgx quarrycrdb quarrysql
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
# checked against this release (quarry-sqlc-generate-check). Its PostgreSQL
# parser is cgo, so it builds with the host's C compiler.
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
# The repository tools, released from github.com/ashtonian/ci and pinned here
# as module@version. docs-check runs doccheck; the release scripts archive
# with modarchive, which make exports to them.
DOCCHECK := github.com/ashtonian/ci/doccheck@v0.1.0
export MODARCHIVE := github.com/ashtonian/ci/modarchive@v0.1.0
# The race build instruments every package, modernc.org/sqlite included, at
# about five times the SQLite-backed suites' time. Excluding one package
# (-gcflags=<pkg>=-race=false) leaves the linker its uninstrumented copies of
# generic code every package shares, sync.Map's among them, so the detector
# would report a correct publish through any sync.Map in the binary as a race
# (golang/go#83598).
RACE := -race
MODULE_PATH := github.com/ashtonian/quarry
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
# Go file under the tags, and their path/... patterns as they are.
buildable = $(call buildable-paths,$(filter-out %/...,$(1)),$(2)) $(filter %/...,$(1))
buildable-paths = $(if $(strip $(1)),$(shell go list -e -tags='$(2)' -f '{{if or .GoFiles .CgoFiles .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' $(1)))
# $(call scoped,<command and flags>,<module dirs>[,<build tags>]): run it with
# the tags over their covered packages; a change that reaches none of them runs
# nothing.
scoped = $(call scoped-over,$(strip $(1))$(if $(3), -tags=$(3)),$(2),$(call packages,$(2),$(3)))
scoped-over = $(if $(3),$(1) $(3),@echo "no covered packages in $(strip $(2))")

.PHONY: test-quarry-unit test-quarry-race test-quarry-race-all test-quarry-integration test-quarry-cockroach test-quarry-cross-server quarry-postgres-up quarry-postgres-down quarry-cockroach-up quarry-cockroach-down test-quarry-client quarry-release-check quarry-client-release-check quarryclient-release-check test-quarry-sdk quarry-sdk-release-check quarry-sdk-registry-check quarry-example-check quarry-server-example-check quarry-sqlc-example-check quarry-sqlc-generate quarry-sqlc-generate-check quarry-openapi-client-check quarry-catalog-check docs-check

## test-quarry-unit: quarry unit tests, without the race detector.
test-quarry-unit:
	$(call scoped,go test $(UNIT_TEST_COUNT),$(QUARRY_MODULES),unit)

## test-quarry-race: under the race detector, the quarry tests that run its code
## on several goroutines (files tagged concurrency). Quarry starts no goroutines
## of its own, so only these can race; the rest would cost a race build of
## quarry's large test package for no coverage.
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
## Under the race detector they take about 25 minutes on the node
## quarry-cockroach-up starts; the timeout stays under a 45-minute job, so a
## hang still ends with go test's stacks.
test-quarry-cockroach:
	$(call scoped,go test $(RACE) -count=1 -timeout=40m,$(QUARRY_COCKROACH_MODULES),integration)

## test-quarry-cross-server: the pgx providers' tests that need both servers,
## each provider's New refusing the other's, on QUARRY_POSTGRES_DSN and
## QUARRY_COCKROACH_DSN. Each skips without its other server, as the
## single-server suites run it, unless QUARRY_REQUIRE_PG=1 and
## QUARRY_REQUIRE_COCKROACH=1.
test-quarry-cross-server:
	$(call scoped,go test $(RACE) -count=1 -timeout=5m -run '^TestNew_RefusesA(PostgreSQL|CockroachDB)Server$$',quarrypgx quarrycrdb,integration)

# The PostgreSQL integration server: one PostGIS server serves both DSN
# variables. postgis/postgis publishes amd64 images only, so arm64 hosts run
# it emulated.
QUARRY_PG_IMAGE ?= postgis/postgis:18-3.6
QUARRY_PG_NAME ?= quarry-postgres
QUARRY_PG_PORT ?= 55432
QUARRY_PG_READY_SECONDS ?= 180
QUARRY_PG_DSN = postgres://quarry:quarry@127.0.0.1:$(QUARRY_PG_PORT)/quarry?sslmode=disable
# PgBouncer in front of it in transaction and statement pool mode.
QUARRY_PGBOUNCER_IMAGE ?= edoburu/pgbouncer:v1.26.1-p0@sha256:488422e38cff912895d0d65d8963fcd306e6ac589a724398b6eb8e294e94d624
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
QUARRY_CRDB_IMAGE ?= cockroachdb/cockroach:v26.4.1@sha256:13331054ac7b815bcf7d4396e3416d3ef53522be308b5c4a8155079f35fe58a1
QUARRY_CRDB_NAME ?= quarry-cockroach
QUARRY_CRDB_PORT ?= 56257
QUARRY_CRDB_MEMORY ?= 2g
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

## quarry-release-check: quarry and its providers as a consumer gets them,
## outside the workspace, from module archives of the working tree, with
## client archived beside them at their shared version.
quarry-release-check:
	bash tools/check-quarry-release.sh

## quarry-client-release-check: client's module archive in a fresh consumer.
quarry-client-release-check:
	bash tools/check-quarry-client-release.sh

## quarryclient-release-check: client/quarryclient's module archive in a fresh
## consumer, with client archived beside it at their shared version.
quarryclient-release-check:
	bash tools/check-quarryclient-release.sh

## test-quarry-sdk: the repository's pnpm contract, then the TypeScript SDK's
## type checks, lint, tests and shared corpora, and its build.
test-quarry-sdk:
	node tools/check-pnpm.mjs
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
## (quarry-openapi-client-check), then tidy, vet and test it under race. Its
## tests, the README's walkthrough among them, run on SQLite, and on
## PostgreSQL and CockroachDB (quarry-example-check).
quarry-server-example-check: quarry-catalog-check quarry-openapi-client-check
	cd $(QUARRY_EXAMPLE) && GOWORK=off go mod tidy -diff && GOWORK=off go vet -tags=unit,integration ./... && GOWORK=off go test $(RACE) -tags=unit,integration -count=1 ./...

## quarry-sqlc-example-check: tidy, vet and test the sqlc example under race:
## quarry and sqlc in one transaction on SQLite, and on PostgreSQL
## (quarry-example-check). Its generated code is checked by
## quarry-sqlc-generate-check.
quarry-sqlc-example-check:
	cd $(QUARRY_SQLC_EXAMPLE) && GOWORK=off go mod tidy -diff && GOWORK=off go vet -tags=integration ./... && GOWORK=off go test $(RACE) -tags=integration -count=1 ./...

## quarry-sqlc-generate: regenerate the sqlc example's fixed queries
## (internal/pgdb, internal/litedb, internal/taggeddb) from its sqlc.yaml with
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

## quarry-catalog-check: regenerate the Quarry server example's query catalogs
## into a temporary directory and fail on any file added, missing or changed
## against internal/catalog (refresh them with go run ./cmd/generate there).
quarry-catalog-check:
	cd $(QUARRY_EXAMPLE) && scratch=$$(mktemp -d) && trap 'rm -rf "$$scratch"' EXIT && \
		GOWORK=off go run ./cmd/generate -dir "$$scratch" && \
		diff -ru internal/catalog "$$scratch"

## docs-check: every module's Markdown, in the workspace or not, against its
## code: Go identifiers, relative links and anchors, code maps (doccheck, with
## the allow list .doccheck.json); and quarry's guide tables against the code
## they render from: its operator, option and error tables (TestDocTables) and
## its capability matrix (TestCapabilityMatrix), which needs no database.
docs-check:
	GOWORK=off go run $(DOCCHECK) -root . -allow .doccheck.json
	go test -tags=unit -count=1 -run '^TestDocTables$$' . && go test -tags=integration -count=1 -run '^TestCapabilityMatrix$$' ./internal/corpus/
