package pgxconn

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pools are the pool a provider was opened on and the reader handle's pool
// when one was opened: what both pgx providers' Database holds beside the
// provider.
type Pools struct {
	pool *pgxpool.Pool
	// reader is the reader handle's pool; nil for none.
	reader     *pgxpool.Pool
	ownsReader bool
	// name is the provider package's, which its errors start with.
	name string
}

// Open passes the primary pool and active reader to newProvider. An
// explicit reader overrides readerConfig and stays with its caller on
// both startup failure and shutdown.
func Open[P any](ctx context.Context, name string, config, readerConfig *pgxpool.Config, settings Settings, newProvider func(ctx context.Context, pool, reader *pgxpool.Pool) (P, error)) (Pools, P, error) {
	var none P
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		err = fmt.Errorf("%s: opening the pool: %w", name, err)
		return Pools{}, none, err
	}
	reader := settings.Reader
	ownsReader := readerConfig != nil && !settings.ReaderSet
	if ownsReader {
		reader, err = pgxpool.NewWithConfig(ctx, readerConfig)
		if err != nil {
			pool.Close()
			err = fmt.Errorf("%s: opening the reader's pool: %w", name, err)
			return Pools{}, none, err
		}
	}
	p, err := newProvider(ctx, pool, reader)
	if err != nil {
		pool.Close()
		if ownsReader {
			reader.Close()
		}
		return Pools{}, none, err
	}
	opened := Pools{pool: pool, reader: reader, ownsReader: ownsReader, name: name}
	return opened, p, nil
}

// Pool is the pool, for the application's own SQL on it: its schema, its
// own statements, a transaction it shares with quarry.
func (d Pools) Pool() *pgxpool.Pool { return d.pool }

// Reader is the reader handle's pool, for the application's own reads
// there. It returns the supplied reader if any, or nil without a reader.
func (d Pools) Reader() *pgxpool.Pool { return d.reader }

// Ping checks that the database answers, and its reader when one was
// opened, for a readiness probe.
func (d Pools) Ping(ctx context.Context) error {
	err := d.pool.Ping(ctx)
	if err != nil {
		err = fmt.Errorf("%s: pinging the database: %w", d.name, err)
		return err
	}
	if d.reader == nil {
		return nil
	}
	err = d.reader.Ping(ctx)
	if err != nil {
		err = fmt.Errorf("%s: pinging the reader: %w", d.name, err)
		return err
	}
	return nil
}

// Close closes only the pools opened here once the work on them is done; it waits for every
// connection in use to be released.
func (d Pools) Close() error {
	d.pool.Close()
	if d.ownsReader {
		d.reader.Close()
	}
	return nil
}
