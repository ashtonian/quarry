package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// BindOption gives Bind what a resource needs from the application.
type BindOption func(*bindConfig)

// bindConfig is what BindOptions gave, each option counted so Bind can
// refuse one given twice.
type bindConfig struct {
	keys       KeyGenerator
	keysGiven  int
	clock      func() time.Time
	clockGiven int
	defaults   []boundDefault
}

// boundDefault is a GeneratedDefault column's function (WithDefaultFunc).
type boundDefault struct {
	column string
	fn     DefaultFunc
}

// DefaultFunc computes a GeneratedDefault column's value for each row.
type DefaultFunc func(ctx context.Context) (any, error)

// writeTimeKey is the context key of a write's instant (WriteTime).
type writeTimeKey struct{}

// WriteTime returns the resource clock's instant.
func WriteTime(ctx context.Context) (time.Time, bool) {
	at, ok := ctx.Value(writeTimeKey{}).(time.Time)
	return at, ok
}

// withWriteTime is ctx carrying at, the instant of the write it belongs to
// (WriteTime).
func withWriteTime(ctx context.Context, at time.Time) context.Context {
	inWrite := context.WithValue(ctx, writeTimeKey{}, at)
	return inWrite
}

// WithKeyGenerator gives a definition the KeyGenerator its keys need.
func WithKeyGenerator(g KeyGenerator) BindOption {
	withKeyGenerator := func(c *bindConfig) {
		c.keys = g
		c.keysGiven++
	}
	return withKeyGenerator
}

// WithClock sets the resource clock.
func WithClock(now func() time.Time) BindOption {
	withClock := func(c *bindConfig) {
		c.clock = now
		c.clockGiven++
	}
	return withClock
}

// WithDefaultFunc gives the GeneratedDefault column its function.
func WithDefaultFunc(column string, fn DefaultFunc) BindOption {
	withDefaultFunc := func(c *bindConfig) {
		c.defaults = append(c.defaults, boundDefault{column: column, fn: fn})
	}
	return withDefaultFunc
}

// Option is an option of New: a ResourceOption or a BindOption.
type Option interface {
	addTo(o *newOptions)
}

// newOptions are New's options, split into Define's and Bind's.
type newOptions struct {
	Declare []ResourceOption
	Bind    []BindOption
}

func (opt ResourceOption) addTo(o *newOptions) { o.Declare = append(o.Declare, opt) }

func (opt BindOption) addTo(o *newOptions) { o.Bind = append(o.Bind, opt) }

// SplitOptions splits New's options into Define's and Bind's.
func SplitOptions(opts []Option) newOptions {
	var split newOptions
	for _, opt := range opts {
		opt.addTo(&split)
	}
	return split
}

// NewBindConfig applies opts and refuses an option given twice or given
// nothing.
func NewBindConfig(opts []BindOption) (bindConfig, error) {
	var c bindConfig
	for _, opt := range opts {
		opt(&c)
	}
	switch {
	case c.keysGiven > 1:
		err := fmt.Errorf("WithKeyGenerator is given %d times", c.keysGiven)
		return bindConfig{}, err
	case c.keysGiven == 1 && c.keys == nil:
		err := errors.New("WithKeyGenerator has no KeyGenerator")
		return bindConfig{}, err
	case c.clockGiven > 1:
		err := fmt.Errorf("WithClock is given %d times", c.clockGiven)
		return bindConfig{}, err
	case c.clockGiven == 1 && c.clock == nil:
		err := errors.New("WithClock has no clock")
		return bindConfig{}, err
	}
	seen := map[string]bool{}
	for _, d := range c.defaults {
		if d.fn == nil {
			err := fmt.Errorf("WithDefaultFunc column %q has no function", d.column)
			return bindConfig{}, err
		}
		if seen[d.column] {
			err := fmt.Errorf("WithDefaultFunc column %q is given twice", d.column)
			return bindConfig{}, err
		}
		seen[d.column] = true
	}
	return c, nil
}

// bindings are what Bind gave a resource beside its declaration: the key
// generator under GeneratedKeys and ClientOrGeneratedKeys, and each
// GeneratedDefault column's
// function. The clock is the resource's parser configuration's.
type bindings struct {
	keys         KeyGenerator
	defaultFuncs map[string]DefaultFunc
}

// bindWith checks c against what d declares and returns the bindings it
// gives: a key generator exactly when d declares GeneratedKeys or
// ClientOrGeneratedKeys, and a function for exactly the GeneratedDefault
// columns.
func (d *Declaration) bindWith(c bindConfig) (bindings, error) {
	keys := d.writes.keys
	generated := keys.generates()
	switch {
	case generated && c.keys == nil:
		err := fmt.Errorf("quarry: %s: %w: %s needs WithKeyGenerator", d.Table, ErrBindOptionMissing, keys.option())
		return bindings{}, err
	case !generated && c.keys != nil:
		err := fmt.Errorf("quarry: %s: %w: WithKeyGenerator, and the keys come from %s", d.Table, ErrBindOptionUndeclared, keys.kind())
		return bindings{}, err
	}
	b := bindings{keys: c.keys}
	for _, given := range c.defaults {
		def, ok := d.writes.defaults[given.column]
		if !ok || def.kind != defaultGenerated {
			err := fmt.Errorf("quarry: %s: %w: WithDefaultFunc column %q, which declares no GeneratedDefault", d.Table, ErrBindOptionUndeclared, given.column)
			return bindings{}, err
		}
		if b.defaultFuncs == nil {
			b.defaultFuncs = map[string]DefaultFunc{}
		}
		b.defaultFuncs[given.column] = given.fn
	}
	columns := slices.Sorted(maps.Keys(d.writes.defaults))
	for _, column := range columns {
		def := d.writes.defaults[column]
		if def.kind != defaultGenerated {
			continue
		}
		_, ok := b.defaultFuncs[column]
		if !ok {
			err := fmt.Errorf("quarry: %s: %w: GeneratedDefault column %q needs WithDefaultFunc", d.Table, ErrBindOptionMissing, column)
			return bindings{}, err
		}
	}
	return b, nil
}
