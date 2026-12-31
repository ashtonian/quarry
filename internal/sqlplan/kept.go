package sqlplan

import (
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
)

// A statement that compares columns with one value each has one text for all
// of their values. It is compiled once, by the compiler that would compile it
// for each call, for values that stand for the call's (StandIn), and its
// arguments then say which value each of them binds (keptArgs).

// StandIn is a value a statement is compiled for in the place of each call's,
// and the type of the column it meets.
type StandIn struct {
	Value any
	Info  core.TypeInfo
}

// keptArgs are a kept statement's arguments, each one of a call's values.
type keptArgs []keptArg

// keptArg is an argument: the value it binds, by position.
type keptArg struct {
	value int
	info  core.TypeInfo
	// text binds the value's canonical text, as PostgreSQL's dialects bind
	// one (corevalue.CanonicalText); the value itself otherwise.
	text bool
}

// keepArgs are args, compiled for standIns, as arguments of any values in
// their places, normalized as they are. It is false unless each argument is
// one stand-in, or its text, and each stand-in is an argument: an argument
// that is neither was derived in a way another value's would have to be too.
// The stand-ins' texts must differ.
func keepArgs(args []any, standIns []StandIn) (keptArgs, bool) {
	kept := make(keptArgs, len(args))
	bound := make([]bool, len(standIns))
	for i, arg := range args {
		held, ok := keptArgOf(arg, standIns)
		if !ok {
			return nil, false
		}
		kept[i] = held
		bound[held.value] = true
	}
	for _, ok := range bound {
		if !ok {
			return nil, false
		}
	}
	return kept, true
}

// keptArgOf is the stand-in arg binds, and whether one is.
func keptArgOf(arg any, standIns []StandIn) (keptArg, bool) {
	for i, standIn := range standIns {
		if !keepable(standIn.Info) {
			return keptArg{}, false
		}
		if arg == standIn.Value {
			held := keptArg{value: i, info: standIn.Info}
			return held, true
		}
		text, err := corevalue.CanonicalText(standIn.Info, standIn.Value)
		if err == nil && arg == text {
			held := keptArg{value: i, info: standIn.Info, text: true}
			return held, true
		}
	}
	return keptArg{}, false
}

// keepable reports a type whose values each bind as themselves or as their
// canonical text. A type that binds a value in a form of its own, a decimal's
// order or a timestamp's precision, could bind a stand-in as either by chance.
func keepable(t core.TypeInfo) bool {
	if t.Enum != nil {
		return false
	}
	switch t.Type {
	case core.FieldTypeString, core.FieldTypeUUID, core.FieldTypeInt:
		return true
	}
	return false
}

// of are the arguments that bind values, in the order of the stand-ins.
func (k keptArgs) of(values []any) ([]any, error) {
	args := make([]any, len(k))
	for i, arg := range k {
		value := values[arg.value]
		if !arg.text {
			args[i] = value
			continue
		}
		text, err := corevalue.CanonicalText(arg.info, value)
		if err != nil {
			err = fmt.Errorf("binding argument %d: %w", i+1, err)
			return nil, err
		}
		args[i] = text
	}
	return args, nil
}

// KeptStatement is a statement compiled once for the values of each call.
type KeptStatement struct {
	sql  string
	args keptArgs
}

// KeepStatement is st, compiled for standIns, kept for any values in their
// places, and whether it can be (keepArgs).
func KeepStatement(st Statement, standIns []StandIn) (KeptStatement, bool) {
	args, ok := keepArgs(st.Args, standIns)
	if !ok {
		return KeptStatement{}, false
	}
	kept := KeptStatement{sql: st.SQL, args: args}
	return kept, true
}

// Of is the statement for values, in the order of the stand-ins.
func (k KeptStatement) Of(values []any) (Statement, error) {
	args, err := k.args.of(values)
	if err != nil {
		return Statement{}, err
	}
	st := Statement{SQL: k.sql, Args: args}
	return st, nil
}

// KeptWhere is a WHERE compiled once for the values of each call, whatever
// parameters the statement that carries it binds before it.
type KeptWhere struct {
	dialect filtersql.Dialect
	// text is the condition around its placeholders, one part more than
	// args.
	text []string
	args keptArgs
}

// keptWhereOffset is a number of parameters before a WHERE at which a kept
// one is compared with a compiled one, its placeholders of two digits.
const keptWhereOffset = 11

// KeepWhere is where, a filter of res composed for standIns, compiled for
// untyped (CompileUpdate's WHERE) and kept for any values in their places. It
// is false for one that does not compile, or whose arguments are not the
// stand-ins (keepArgs), and for one whose text its placeholders do not divide
// so that numbering them again writes what compiling it again does.
func KeepWhere(untyped filtersql.Dialect, catalog core.Catalog, res *backend.Resource, where *filter.FilterAST, scope filtersql.RelationScope, standIns []StandIn) (KeptWhere, bool) {
	d, err := Typed(untyped, catalog, res)
	if err != nil {
		return KeptWhere{}, false
	}
	sql, bound, err := compileWhere(d, res, where, scope, 0)
	if err != nil {
		return KeptWhere{}, false
	}
	args, ok := keepArgs(bound, standIns)
	if !ok {
		return KeptWhere{}, false
	}
	kept := KeptWhere{dialect: d, args: args}
	rest := sql
	for i := range args {
		before, after, found := strings.Cut(rest, d.Placeholder(i+1))
		if !found {
			return KeptWhere{}, false
		}
		kept.text = append(kept.text, before)
		rest = after
	}
	kept.text = append(kept.text, rest)
	moved, _, err := compileWhere(d, res, where, scope, keptWhereOffset)
	if err != nil {
		return KeptWhere{}, false
	}
	first := kept.sql(0)
	after := kept.sql(keptWhereOffset)
	if first != sql || after != moved {
		return KeptWhere{}, false
	}
	return kept, true
}

// sql is the condition, its placeholders after offset ones.
func (k KeptWhere) sql(offset int) string {
	var b strings.Builder
	for i := range k.args {
		b.WriteString(k.text[i])
		b.WriteString(k.dialect.Placeholder(offset + i + 1))
	}
	b.WriteString(k.text[len(k.args)])
	sql := b.String()
	return sql
}

// Of is the condition for values, in the order of the stand-ins, its
// placeholders after offset ones, and the arguments it binds.
func (k KeptWhere) Of(values []any, offset int) (string, []any, error) {
	args, err := k.args.of(values)
	if err != nil {
		return "", nil, err
	}
	sql := k.sql(offset)
	return sql, args, nil
}
