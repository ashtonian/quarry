package quarrysql

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"

	"modernc.org/sqlite"
)

// Driver is a modernc.org/sqlite driver of the application's own with quarry's
// functions on it (NewDriver). What is registered on it, a function, a
// collation, a module or a connection hook, reaches the databases opened
// through it alone: by Open with OnDriver, or through a Connector of its own.
// The package-level driver, which Open uses without one, is the whole
// process's.
type Driver struct {
	sqlite *sqlite.Driver
}

// NewDriver registers quarry's functions, its aggregates and its collation on
// d, as [Register] does on the package-level driver, which they do not reach
// from here. Call it once for d, before d opens its first connection, and give
// what it returns to each Open. It refuses a nil d, and one that holds a name
// of quarry's already: what came before the name is then registered and the
// rest is not.
//
// d is still the application's: what else its databases need is registered on
// it, before or after, and sql.Register gives it a name for sql.Open.
func NewDriver(d *sqlite.Driver) (*Driver, error) {
	if d == nil {
		err := errors.New("quarrysql: nil driver")
		return nil, err
	}
	err := registerAll(d.RegisterDeterministicScalarFunction, d.RegisterFunction, d.RegisterCollationUtf8)
	if err != nil {
		return nil, err
	}
	registered := &Driver{sqlite: d}
	return registered, nil
}

// NewConnector is the package's NewConnector on d, for a database the
// application opens itself.
func (d *Driver) NewConnector(dsn string, size int) (*Connector, error) {
	connector, err := newConnector(dsn, size, d, nil)
	return connector, err
}

// connector is the driver's own connector to dsn: d's connections, or the
// package-level driver's for a nil d, on which it registers quarry's functions.
func (d *Driver) connector(dsn string) (driver.Connector, error) {
	if d == nil {
		err := Register()
		if err != nil {
			return nil, err
		}
	}
	shared, err := sqlite.NewConnector(dsn)
	if err != nil {
		err = fmt.Errorf("quarrysql: opening the database: %w", err)
		return nil, err
	}
	if d == nil {
		return shared, nil
	}
	own := driverConnector{driver: d.sqlite, dsn: dsn}
	return own, nil
}

// driverConnector opens dsn's connections on driver: sqlite.NewConnector's are
// the package-level driver's alone.
type driverConnector struct {
	driver *sqlite.Driver
	dsn    string
}

func (c driverConnector) Connect(ctx context.Context) (driver.Conn, error) {
	err := ctx.Err()
	if err != nil {
		return nil, err
	}
	conn, err := c.driver.Open(c.dsn)
	return conn, err
}

func (c driverConnector) Driver() driver.Driver { return c.driver }
