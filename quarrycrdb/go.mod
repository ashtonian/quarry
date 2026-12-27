module github.com/ashtonian/quarry/quarrycrdb

go 1.27.0

require (
	// quarry and this module release together at one version, which
	// release-please writes here as it releases them.
	github.com/ashtonian/quarry v0.42.0 // x-release-please-version
	github.com/ashtonian/quarry/internal/pgxconn v0.42.0 // x-release-please-version
	github.com/jackc/pgx/v5 v5.14.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/ashtonian/pkg/gowalker v0.11.1 // indirect
	github.com/ashtonian/quarry/client v0.42.0 // indirect; x-release-please-version
	github.com/evanphx/json-patch/v5 v5.9.11 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.4 // indirect
	github.com/shopspring/decimal v1.6.0 // indirect
	github.com/vmihailenco/msgpack/v5 v5.4.1 // indirect
	github.com/vmihailenco/tagparser/v2 v2.0.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sync v0.22.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)
