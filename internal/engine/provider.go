package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
)

// Provider is the database an application's resources run on.
type Provider struct {
	name    string
	dialect filtersql.Dialect
	// db runs every request: on its writer, its reader handle
	// (sqlexec.Database.Reader) or a transaction it joins.
	db *sqlexec.Database
	// requireTenancy refuses a resource that declares no tenancy at Bind
	// (sqlexec.Config.RequireTenancy).
	requireTenancy bool
	// catalog checks the resources against the database's catalog
	// (Check); nil for a database quarry reads no catalog of.
	catalog *catalog
}

// NewProvider is for quarry's provider packages, which open a provider for
// an application (quarrysql.New, quarrypgx.New, quarrycrdb.New) from the
// parts cfg names, internal to quarry. A provider without a dialect or a
// database is refused, as is one whose timeouts are not positive
// (sqlexec.Config.Validate): every statement compiles for the one and runs
// on the other.
func NewProvider(cfg sqlexec.Config) (*Provider, error) {
	if cfg.Dialect == nil {
		err := fmt.Errorf("quarry: provider %q: nil dialect", cfg.Name)
		return nil, err
	}
	if cfg.DB == nil {
		err := fmt.Errorf("quarry: provider %q: nil database", cfg.Name)
		return nil, err
	}
	err := cfg.Validate()
	if err != nil {
		err = fmt.Errorf("quarry: provider %q: %w", cfg.Name, err)
		return nil, err
	}
	db := sqlexec.Open(cfg)
	provider := &Provider{name: cfg.Name, dialect: cfg.Dialect, db: db, requireTenancy: cfg.RequireTenancy}
	reader := db.Catalog()
	if reader != nil {
		provider.catalog = newCatalog(cfg.Name, reader)
	}
	return provider, nil
}

// Name is the provider's name in configuration.
func (p *Provider) Name() string { return p.name }

// Begin begins a transaction on the provider's database.
func (p *Provider) Begin(ctx context.Context) (*Tx, error) {
	begun, err := p.begin(ctx, 1)
	return begun, err
}

// begin begins the attempt-th run of a transaction (sqlexec.Database.Begin).
func (p *Provider) begin(ctx context.Context, attempt int) (*Tx, error) {
	tx, err := p.db.Begin(ctx, attempt)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", p.name, err)
		return nil, err
	}
	begun := &Tx{provider: p.name, began: p, tx: tx}
	return begun, nil
}

// Transact runs fn in a transaction of its own and commits it.
func (p *Provider) Transact(ctx context.Context, fn func(ctx context.Context, tx *Tx) error) error {
	err := p.db.Attempts(ctx, func(attempt int) error {
		err := p.transactOnce(ctx, attempt, fn)
		return err
	})
	return err
}

// transactOnce is the attempt-th run of Transact: Begin, fn, then Commit,
// or Rollback when fn fails or panics.
func (p *Provider) transactOnce(ctx context.Context, attempt int, fn func(ctx context.Context, tx *Tx) error) error {
	tx, err := p.begin(ctx, attempt)
	if err != nil {
		return err
	}
	settled := false
	defer func() {
		if !settled {
			// fn panicked: the transaction must not stay open while the
			// panic unwinds, and the panic is the error that matters.
			_ = tx.Rollback(ctx)
		}
	}()
	err = fn(ctx, tx)
	settled = true
	if err != nil {
		rollbackErr := tx.Rollback(ctx)
		if rollbackErr != nil {
			err = errors.Join(err, rollbackErr)
		}
		return err
	}
	err = tx.Commit(ctx)
	return err
}

// Tx is a transaction resources run in.
type Tx struct {
	provider string
	// began is the provider that began the transaction; nil for one a
	// provider package wrapped, whose database the driver cannot name.
	began *Provider
	tx    sqlexec.Transaction
}

// NewTx is for quarry's provider packages, which wrap an application's
// transaction (quarrysql.Tx, quarrypgx.Tx, quarrycrdb.Tx): tx, the
// transport's, on a database of the provider named provider.
func NewTx(provider string, tx sqlexec.Tx) *Tx {
	wrapped := &Tx{provider: provider, tx: sqlexec.NewTransaction(tx)}
	return wrapped
}

// Transport is tx as the transport of provider, the provider package that
// asks, holds it: the package sends the application's own statements in it
// (quarrysql.StatementsIn, quarrypgx.StatementsIn, quarrycrdb.StatementsIn). A
// transaction of another provider is ErrProviderMismatch.
func (tx *Tx) Transport(provider string) (sqlexec.Tx, error) {
	if tx == nil {
		err := fmt.Errorf("quarry: %s: nil transaction", provider)
		return nil, err
	}
	if tx.provider != provider {
		err := fmt.Errorf("quarry: %s: a %s transaction: %w", provider, tx.provider, ErrProviderMismatch)
		return nil, err
	}
	transport := tx.tx.Transport()
	return transport, nil
}

// Commit commits the transaction.
func (tx *Tx) Commit(ctx context.Context) error {
	err := tx.tx.Commit(ctx)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", tx.provider, backend.StatementFailed("", observe.StageCommit, "", err))
		return err
	}
	return nil
}

// Rollback rolls the transaction back.
func (tx *Tx) Rollback(ctx context.Context) error {
	err := tx.tx.Rollback(ctx)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", tx.provider, backend.StatementFailed("", observe.StageRollback, "", err))
		return err
	}
	return nil
}
