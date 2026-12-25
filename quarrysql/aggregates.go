package quarrysql

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"modernc.org/sqlite"

	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/decimals"
)

// The SQL names of the functions filtersql.SQLite's group statements call.
const (
	SumFunc     = filtersql.SQLiteSumFunc
	MinFunc     = filtersql.SQLiteMinFunc
	MaxFunc     = filtersql.SQLiteMaxFunc
	AverageFunc = filtersql.SQLiteAverageFunc
	BucketFunc  = filtersql.SQLiteBucketFunc
)

// AggregateFunction is one of the SQL aggregate functions filtersql.SQLite
// calls: its name, the number of arguments it takes, and a constructor of
// the Accumulator of one invocation.
type AggregateFunction struct {
	Name  string
	NArgs int
	New   func() Accumulator
}

// Accumulator is one invocation of an AggregateFunction over one group's
// rows.
type Accumulator interface {
	// Step takes one row's arguments.
	Step(args []driver.Value) error
	// Result is the aggregate of the rows stepped, nil (SQL NULL) where
	// none held a value.
	Result() (driver.Value, error)
}

var aggregateFunctions = [...]AggregateFunction{ //nolint:gochecknoglobals // read-only
	{SumFunc, 1, func() Accumulator {
		accumulator := &sum{}
		return accumulator
	}},
	{MinFunc, 1, func() Accumulator {
		accumulator := &extreme{sign: -1}
		return accumulator
	}},
	{MaxFunc, 1, func() Accumulator {
		accumulator := &extreme{sign: 1}
		return accumulator
	}},
}

// AggregateFunctions returns the table of aggregate functions Register
// installs beside [Functions], for a SQLite driver other than
// modernc.org/sqlite to register under the same names. Each call returns a
// new slice.
func AggregateFunctions() []AggregateFunction {
	values := slices.Clone(aggregateFunctions[:])
	return values
}

// sum is quarry_sum: the exact sum of the decimals its rows hold, in
// canonical text. A row holding no decimal adds nothing, as NULL does.
type sum struct{ total decimals.Total }

func (s *sum) Step(args []driver.Value) error {
	text, ok := decimals.Value(args[0])
	if ok {
		s.total.Add(text)
	}
	return nil
}

func (s *sum) Result() (driver.Value, error) {
	text, ok, err := s.total.Text()
	if err != nil {
		err = fmt.Errorf("%s: %w", SumFunc, err)
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return text, nil
}

// extreme is quarry_min (sign -1) and quarry_max (sign 1): the least or the
// greatest of the decimals its rows hold, compared as numbers.
type extreme struct {
	sign int
	best string
	held bool
}

func (e *extreme) Step(args []driver.Value) error {
	text, ok := decimals.Value(args[0])
	if !ok {
		return nil
	}
	if !e.held {
		e.best, e.held = text, true
		return nil
	}
	order := decimals.Compare(text, e.best)
	if order*e.sign > 0 {
		e.best = text
	}
	return nil
}

func (e *extreme) Result() (driver.Value, error) {
	if !e.held {
		return nil, nil
	}
	return e.best, nil
}

// Average is quarry_average: the float64 quotient of a group's sum over its
// count, which orders groups by their average, or nil (SQL NULL) for no sum.
// It is exported for a SQLite driver other than modernc.org/sqlite to
// register under AverageFunc.
func Average(total, count driver.Value) (driver.Value, error) {
	text, ok := decimals.Value(total)
	rows, counted := count.(int64)
	if !ok || !counted || rows == 0 {
		return nil, nil
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		err = fmt.Errorf("%s: %w", AverageFunc, err)
		return nil, err
	}
	average := n / float64(rows)
	return average, nil
}

// Bucket is quarry_bucket: the greatest multiple of width, a positive
// decimal, not above value, in canonical text, or nil (SQL NULL) where value
// holds no decimal. It is exported for a SQLite driver other than
// modernc.org/sqlite to register under BucketFunc.
func Bucket(value, width driver.Value) (driver.Value, error) {
	text, ok := decimals.Value(value)
	if !ok {
		return nil, nil
	}
	step, ok := decimals.Value(width)
	positive := ok && decimals.Compare(step, "0") > 0
	if !positive {
		err := fmt.Errorf("%s: width %v is not a positive decimal", BucketFunc, width)
		return nil, err
	}
	bucket, err := decimals.Bucket(text, step)
	if err != nil {
		err = fmt.Errorf("%s: %w", BucketFunc, err)
		return nil, err
	}
	return bucket, nil
}

// accumulation runs an Accumulator as modernc.org/sqlite's aggregate.
type accumulation struct{ Accumulator }

func (a accumulation) Step(_ *sqlite.FunctionContext, args []driver.Value) error {
	err := a.Accumulator.Step(args)
	return err
}

// WindowInverse refuses a window frame: quarry's statements run these over
// groups alone.
func (a accumulation) WindowInverse(*sqlite.FunctionContext, []driver.Value) error {
	err := errors.New("quarrysql: a quarry aggregate is no window function")
	return err
}

func (a accumulation) WindowValue(*sqlite.FunctionContext) (driver.Value, error) {
	v, err := a.Result()
	return v, err
}

func (a accumulation) Final(*sqlite.FunctionContext) {}

// implementation is fn as modernc.org/sqlite registers it.
func (fn AggregateFunction) implementation() *sqlite.FunctionImpl {
	begin := func(sqlite.FunctionContext) (sqlite.AggregateFunction, error) {
		invocation := accumulation{fn.New()}
		return invocation, nil
	}
	impl := &sqlite.FunctionImpl{NArgs: int32(fn.NArgs), Deterministic: true, MakeAggregate: begin}
	return impl
}
