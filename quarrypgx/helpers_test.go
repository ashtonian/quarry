//go:build unit || integration

package quarrypgx_test

import (
	"testing"

	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/quarrypgx"
)

// configOn is the default Config on dsn.
func configOn(t *testing.T, dsn string) quarrypgx.Config {
	t.Helper()
	cfg := providertest.Defaults[quarrypgx.Config](t)
	cfg.DSN = dsn
	return cfg
}
