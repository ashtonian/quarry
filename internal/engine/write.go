package engine

import (
	"fmt"
	"slices"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
)

// An option names the writes it applies to by the interfaces it
// implements, so a call takes exactly the options that apply to it and the
// compiler refuses the rest.
type (
	// CreateOption configures a create.
	CreateOption interface{ applyCreate(*createConfig) }
	// UpdateOption configures an update.
	UpdateOption interface{ applyUpdate(*UpdateConfig) }
	// DeleteOption configures a delete: Delete and its build (BuildDelete).
	DeleteOption interface{ applyDelete(*deleteConfig) }
	// TargetOption configures every write of a target: an update, a restore
	// and a delete.
	TargetOption interface {
		UpdateOption
		DeleteOption
	}
	// WriteOption configures every write: a create, an update and a delete.
	WriteOption interface {
		CreateOption
		UpdateOption
		DeleteOption
	}
)

// writeConfig is what an option every write takes sets.
type writeConfig struct {
	// stamps are the stamps the call named, each column once, in the order
	// first named.
	stamps []callStamp
	limits Limits
}

// callStamp is a column a call stamps: with at, or with sql, an
// expression the database evaluates, when it is set.
type callStamp struct {
	column, sql string
	at          time.Time
}

// stamp records s, replacing an earlier stamp of its column in place.
func (c *writeConfig) stamp(s callStamp) {
	i := slices.IndexFunc(c.stamps, func(prev callStamp) bool {
		same := prev.column == s.column
		return same
	})
	if i >= 0 {
		c.stamps[i] = s
		return
	}
	c.stamps = append(c.stamps, s)
}

type createConfig struct {
	writeConfig
	conflict *conflictOption
}

type UpdateConfig struct {
	writeConfig
	increments    []string
	skipUnchanged bool
	requireAll    bool
	// expect are what the call expects of the stored row, in the order given.
	expect []Expectation
	// Judges are the call's Judge options, in the order given.
	Judges []Judge
}

type deleteConfig struct {
	writeConfig
	hard, requireAll bool
	// expect are what the call expects of the stored row, in the order given.
	expect []Expectation
}

// writeOption is an option every write takes.
type writeOption func(*writeConfig)

func (o writeOption) applyCreate(c *createConfig) { o(&c.writeConfig) }

func (o writeOption) applyUpdate(c *UpdateConfig) { o(&c.writeConfig) }

func (o writeOption) applyDelete(c *deleteConfig) { o(&c.writeConfig) }

// createOption is an option only a create takes.
type createOption func(*createConfig)

func (o createOption) applyCreate(c *createConfig) { o(c) }

// UpdateOnlyOption is an option only an update takes.
type UpdateOnlyOption func(*UpdateConfig)

func (o UpdateOnlyOption) applyUpdate(c *UpdateConfig) { o(c) }

// Stamp sets column to at on every row the write writes.
func Stamp(column string, at time.Time) WriteOption {
	stamp := writeOption(func(c *writeConfig) { c.stamp(callStamp{column: column, at: at}) })
	return stamp
}

// StampSQL is Stamp with expr, trusted SQL the database evaluates.
func StampSQL(column, expr string) WriteOption {
	stampSQL := writeOption(func(c *writeConfig) { c.stamp(callStamp{column: column, sql: expr}) })
	return stampSQL
}

// WithLimits bounds the call's write.
func WithLimits(l Limits) WriteOption {
	withLimits := writeOption(func(c *writeConfig) { c.limits = l })
	return withLimits
}

// Increment adds one to an integer column on every row an update writes.
func Increment(column string) UpdateOption {
	increment := UpdateOnlyOption(func(c *UpdateConfig) { c.increments = append(c.increments, column) })
	return increment
}

// SkipUnchanged updates only the target rows the patch's columns change.
func SkipUnchanged() UpdateOption {
	skipUnchanged := UpdateOnlyOption(func(c *UpdateConfig) { c.skipUnchanged = true })
	return skipUnchanged
}

// limits are the call's limits over the resource's, refusing a negative
// one.
func (r *Core) limits(call Limits) (Limits, error) {
	err := call.check("WithLimits")
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return Limits{}, err
	}
	limits := call.over(r.writes.limits)
	return limits, nil
}

// stamps are the stamps of an update at now: the declared UpdatedAt column
// first, at the later of now and one step past the stamp each row holds
// (stampStep) unless the call stamps it, then the call's other stamps,
// each checked against the resource.
func (r *Core) stamps(calls []callStamp, now time.Time) ([]backend.Stamp, error) {
	var stamps []backend.Stamp
	updatedAt := r.writes.updatedAt
	if updatedAt != "" {
		step := r.stampStep(updatedAt)
		stamps = append(stamps, backend.Stamp{Column: updatedAt, At: now, Step: step})
	}
	for _, call := range calls {
		err := r.checkStamp(call)
		if err != nil {
			return nil, err
		}
		stamp := backend.Stamp{Column: call.column, At: call.at, SQL: call.sql}
		if call.column == updatedAt {
			stamps[0] = stamp
			continue
		}
		stamps = append(stamps, stamp)
	}
	return stamps, nil
}

// stampStep is how far past the stamp a row holds an update stamps column,
// the declared UpdatedAt: a microsecond on every provider, or the column's
// resolution where the catalog check read a coarser one (timestamptz(3)
// steps by a millisecond), since the database rounds a finer step back to
// the stamp the row holds. A statement built before the check has read the
// catalog (Provider.Check) steps by a microsecond.
func (r *Core) stampStep(column string) time.Duration {
	declared, _ := r.provider.typing().Column(r.Table, column)
	step := max(declared.Resolution, time.Microsecond)
	return step
}

// checkStamp refuses a stamp of a column that is not the resource's, is
// computed, is one quarry writes itself (checkServerWrite), or has no time.
func (r *Core) checkStamp(s callStamp) error {
	_, ok := r.tableColumns[s.column]
	if !ok || !core.IsIdentifier(s.column) {
		err := fmt.Errorf("quarry: %s: stamp column %q is not a column of the resource", r.Table, s.column)
		return err
	}
	if r.computed(s.column) {
		err := computedWriteError(s.column, "is stamped")
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return err
	}
	err := r.checkServerWrite(s.column, r.writes.updatedAt)
	if err != nil {
		err = fmt.Errorf("quarry: %s: stamp: %w", r.Table, err)
		return err
	}
	if s.sql == "" && s.at.IsZero() {
		err = fmt.Errorf("quarry: %s: stamp column %q has no time", r.Table, s.column)
		return err
	}
	return nil
}

// increments are the call's increments, each checked against the
// resource.
func (r *Core) increments(calls []string) ([]string, error) {
	var increments []string
	for _, col := range calls {
		t, ok := r.tableColumns[col]
		if !ok || !core.IsIdentifier(col) {
			err := fmt.Errorf("quarry: %s: increment column %q is not a column of the resource", r.Table, col)
			return nil, err
		}
		if r.computed(col) {
			err := computedWriteError(col, "is incremented")
			err = fmt.Errorf("quarry: %s: %w", r.Table, err)
			return nil, err
		}
		err := r.checkServerWrite(col, "")
		if err != nil {
			err = fmt.Errorf("quarry: %s: increment: %w", r.Table, err)
			return nil, err
		}
		typeOf := core.TypeOf(t)
		if typeOf.Type != core.FieldTypeInt {
			err = fmt.Errorf("quarry: %s: increment column %q is not an integer column", r.Table, col)
			return nil, err
		}
		increments = append(increments, col)
	}
	return increments, nil
}

// checkServerWrite refuses a write option's column when quarry writes it
// itself: the soft-delete column, and a lifecycle column other than
// allowed. The key and tenant columns are the composed update's identity
// check's (backend.Resource.CheckUpdate), which refuses them alike from a
// patch and from an option.
func (r *Declared) checkServerWrite(column, allowed string) error {
	if column == r.deleted {
		err := fmt.Errorf("writes the deleted column %q", column)
		return err
	}
	option, lifecycle := r.writes.lifecycleColumns()[column]
	if lifecycle && column != allowed {
		err := fmt.Errorf("writes the %s column %q, which quarry writes", option, column)
		return err
	}
	return nil
}
