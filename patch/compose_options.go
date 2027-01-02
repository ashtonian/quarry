package patch

import (
	"fmt"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/patchplan"
)

// ComposeOption decides what an update writes beside its patch
// (ComposePatch).
type ComposeOption func(*composeConfig)

type composeConfig struct {
	// sets are the columns the update writes as its own change, in the
	// order they were named.
	sets []patchplan.Set
	// stamps are the stamped columns, in the order they were named.
	stamps         []stampOption
	increments     []string
	timeFunc       func() time.Time
	findingsJudged bool
	// catalog is what the database's catalog declares of the columns, by
	// name.
	catalog map[string]core.CatalogColumn
}

// stampOption is a column a stamp option stamps: with at when fixed
// (WithAutoTimestampAt), with the later of at and the stored stamp plus
// step when monotonic (WithMonotonicTimestamp), with sql when it is set
// (WithAutoTimestampSQL), and otherwise with the configuration's clock
// (WithAutoTimestamp).
type stampOption struct {
	column, sql string
	at          time.Time
	fixed       bool
	monotonic   bool
	step        time.Duration
}

// WithFindingsJudged composes a patch with findings (WithFindings), which
// is otherwise ErrUnjudged: whoever writes it has judged them against the
// row it leaves, and writes none with a finding that no judgment can accept
// (Finding.Null, Finding.Member). Composing does not refuse those, since the
// row they leave is what the judge is shown.
func WithFindingsJudged() ComposeOption {
	option := func(c *composeConfig) { c.findingsJudged = true }
	return option
}

// WithCatalogColumns composes the update for columns as the database's
// catalog declares them, by name (core.Catalog's of the table): a list type
// that writes itself (driver.Valuer) is its elements in a column the catalog
// declares a native array, as in one its path declares one
// (PathSchema.SQLType). Without it, such a column that declares no type
// takes what the list's Value writes.
func WithCatalogColumns(columns map[string]core.CatalogColumn) ComposeOption {
	option := func(c *composeConfig) { c.catalog = columns }
	return option
}

// WithAutoTimestamp also sets col to the current time (WithTimeFunc), once,
// even if the patch sets it. Each stamp option (WithAutoTimestamp,
// WithAutoTimestampAt, WithAutoTimestampSQL) adds a column, and the clock
// is read once for every WithAutoTimestamp column of one update.
func WithAutoTimestamp(col string) ComposeOption {
	option := func(c *composeConfig) { c.stamps = append(c.stamps, stampOption{column: col}) }
	return option
}

// WithAutoTimestampAt is WithAutoTimestamp with col set to at, whatever the
// clock reads: a time the caller read once for several writes.
func WithAutoTimestampAt(col string, at time.Time) ComposeOption {
	option := func(c *composeConfig) {
		c.stamps = append(c.stamps, stampOption{column: col, at: at, fixed: true})
	}
	return option
}

// WithMonotonicTimestamp is WithAutoTimestampAt with col set to the later
// of at and one step past the stamp the row holds, at for a NULL one: each
// write of a row stamps it later than the last, whatever order the
// writers read their clocks in, evaluated on the row the update writes (an
// UPDATE that waited for the row's lock, on the version it locks). step
// is a positive whole number of microseconds; on a column coarser than
// that (timestamptz(3)) it must be the column's resolution, or the
// database rounds the stamp back to the one it holds. It renders as
// the dialect's monotonic stamp, and ComposedPatch.Apply computes it alike
// (corevalue.StampAfter).
func WithMonotonicTimestamp(col string, at time.Time, step time.Duration) ComposeOption {
	option := func(c *composeConfig) {
		c.stamps = append(c.stamps, stampOption{column: col, at: at, fixed: true, monotonic: true, step: step})
	}
	return option
}

// WithAutoTimestampSQL is WithAutoTimestamp with the column set to a SQL
// expression — the database's clock, NOW() — instead of a bound time, for a
// repository whose other writes stamp the database's clock: two clocks make
// timestamps incomparable once they skew.
func WithAutoTimestampSQL(col, expr string) ComposeOption {
	option := func(c *composeConfig) { c.stamps = append(c.stamps, stampOption{column: col, sql: expr}) }
	return option
}

// WithSetTimestamp also writes col, a timestamp column, to at, whatever
// the patch writes there, as a change the update makes itself: unlike a
// stamp, which is written only with a column the patch assigns, it is a
// column the update assigns, so an update whose patch assigns none still
// writes, stamps and counts the rows it reaches, and the change predicate
// compares it. A soft delete writes its deleted column so.
func WithSetTimestamp(col string, at time.Time) ComposeOption {
	option := func(c *composeConfig) { c.sets = append(c.sets, patchplan.Set{Column: col, At: at}) }
	return option
}

// WithSetNull is WithSetTimestamp with col written NULL, a column of any
// nullable type: a restore clears its deleted column so.
func WithSetNull(col string) ComposeOption {
	option := func(c *composeConfig) { c.sets = append(c.sets, patchplan.Set{Column: col, Null: true}) }
	return option
}

// WithIncrement also sets col to one more than it holds — a version the
// server moves on every write (once, even if the patch sets it). Each
// WithIncrement adds a column.
func WithIncrement(col string) ComposeOption {
	option := func(c *composeConfig) { c.increments = append(c.increments, col) }
	return option
}

// WithTimeFunc overrides the function used to generate timestamps.
func WithTimeFunc(fn func() time.Time) ComposeOption {
	option := func(c *composeConfig) { c.timeFunc = fn }
	return option
}

// newComposeConfig is the configuration opts make.
func newComposeConfig(opts []ComposeOption) *composeConfig {
	cfg := &composeConfig{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// now is the time the configuration stamps a row with.
func (cfg *composeConfig) now() time.Time {
	if cfg.timeFunc == nil {
		now := time.Now().UTC()
		return now
	}
	now := cfg.timeFunc()
	return now
}

// serverColumns are the columns the server writes on every update: the
// sets, the stamps and the counters, each an identifier named once.
func serverColumns(cfg *composeConfig) (map[string]bool, error) {
	named := len(cfg.sets) + len(cfg.stamps) + len(cfg.increments)
	if named == 0 {
		return nil, nil
	}
	cols := make(map[string]bool, named)
	add := func(col string) error {
		if !core.IsIdentifier(col) {
			err := fmt.Errorf("patch: server column %q is not an identifier", col)
			return err
		}
		if cols[col] {
			err := fmt.Errorf("patch: server column %q is named twice", col)
			return err
		}
		cols[col] = true
		return nil
	}
	for _, set := range cfg.sets {
		err := add(set.Column)
		if err != nil {
			return nil, err
		}
	}
	for _, stamp := range cfg.stamps {
		err := add(stamp.column)
		if err != nil {
			return nil, err
		}
		err = stamp.checkStep()
		if err != nil {
			return nil, err
		}
	}
	for _, col := range cfg.increments {
		err := add(col)
		if err != nil {
			return nil, err
		}
	}
	return cols, nil
}

// checkStep refuses a monotonic stamp (WithMonotonicTimestamp) whose step
// is not a positive whole number of microseconds, the finest step the SQL
// databases store and render.
func (s stampOption) checkStep() error {
	if !s.monotonic {
		return nil
	}
	if s.step <= 0 || s.step%time.Microsecond != 0 {
		err := fmt.Errorf("patch: monotonic timestamp %s steps by %v, not a positive whole number of microseconds", s.column, s.step)
		return err
	}
	return nil
}
