module github.com/ashtonian/quarry/quarryslog

go 1.27.0

require (
	// quarry and this module release together at one version, which
	// release-please writes here as it releases them.
	github.com/ashtonian/quarry v0.43.0 // x-release-please-version
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/ashtonian/pkg/gowalker v0.11.1 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
)
