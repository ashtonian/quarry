// Package sqlwrite is the SQL quarry's writes render whose form differs
// between databases: a patch's SET clause, its change predicate and its
// preconditions, the rows a membership insert pairs, and the rows an
// insert writes. patch/patchsql and the statement plans consume it; the
// quarry/filter dialects implement it beside their read-side SQL
// (filtersql.Dialect). It is internal so that write SQL is no part of
// filtersql.Dialect's or patchsql's exported contract: an application renders
// writes through patchsql.Render and the relation renderers, which take a
// filtersql.Dialect.
package sqlwrite

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/jsonmerge"
)

// Dialect is a filtersql.Dialect with the SQL a write renders: one method per
// piece of write SQL whose form differs between databases. patch decides
// what a patch writes; the dialect decides how its database spells it, so
// a new provider is one type in quarry/filter and patch names no
// database. PostgreSQL writes over jsonb and native arrays, SQLite over
// JSON text.
//
// Every method that binds takes bind, which appends one argument and
// returns its placeholder; a method binds in the order its SQL reads, so
// SQL text and arguments are built together and cannot disagree. InsertRows
// binds none: an insert's text is the same for any rows, so its form gives
// the text and the arguments of rows apart (dialect.InsertRows). A member
// is a JSON Pointer's tokens below the column, each an object member's
// name, never an array index, and valid UTF-8 without U+0000, which
// neither database holds in text: patch.ParsePatch refuses a path holding
// it as E2075 (corevalue.CheckText). doc is the expression MemberDocument
// renders, or one SetMember or RemoveMember returned for it.
//
// A method refuses what its database cannot write or test with a
// *quarryerr.Error whose Code is quarryerr.CodeOpNotSQLCompilable and whose
// Message says why: patchsql.Render reports it as the operation's E2070,
// naming its path, so the patch can be applied to the typed row with
// patch.Applier instead. Any other error is a failure to render
// the statement.
type Dialect interface {
	filtersql.Dialect

	// AssignedParam is param, the placeholder of a value written whole to
	// column of table (patchsql.WithTable; "" when unnamed), as the database
	// must be told it is typed to take it: the dialect a catalog types
	// casts what its database types otherwise (filtersql.Dialect.WithCatalog),
	// and refuses a table its catalog lacks, "" included, with an error
	// wrapping core.ErrCatalogUnchecked; any other dialect returns param.
	AssignedParam(table, column, param string) (string, error)

	// AssignedValue is value, written whole to column of table (patchsql.WithTable;
	// "" when unnamed), as AssignedParam's parameter binds it: MarshalValue's,
	// but the text a type that writes itself gives as bytes is a string where
	// the dialect's catalog declares the column json, jsonb or one of text,
	// since a driver writes bytes as it would to a column of bytes wherever it
	// is not told the parameter's type.
	AssignedValue(table, column string, value any, t core.TypeInfo) (any, error)

	// AssignedDocument is what the SET clause assigns column of table
	// (patchsql.WithTable; "" when unnamed), written in place: doc is the
	// finished document or array, of type t, that MergePatch, ArrayAppend or
	// the member methods built. A database that holds a document as text
	// stores the one text of its value, the form MarshalValue writes; one
	// that holds it by value returns doc, in the column's own type where the
	// dialect's catalog (filtersql.Dialect.WithCatalog) declares it another
	// than the methods build.
	AssignedDocument(table, column, doc string, t core.TypeInfo) string

	// ChangedCondition is the null-safe condition, one operand a caller
	// may AND or OR, that column, written whole, set to expr reads back
	// other than it does; t is the column's type and declared storage as
	// the patch's path declares them. expr is never the NULL literal. A
	// false "changed" costs a write, a false "unchanged" drops one, so a
	// type whose equality is coarser than what a read returns compares by
	// that.
	ChangedCondition(column, expr string, t core.TypeInfo) (string, error)
	// ChangedDocumentCondition is ChangedCondition for a JSON document
	// column whose members the patch writes over the stored document:
	// doc is the document MergePatch built, or the member methods from
	// MemberDocument's, so it has the type MemberDocument reads the column
	// as, whatever JSON type, or text, the column is declared.
	ChangedDocumentCondition(column, doc string) (string, error)

	// MergePatch merges the RFC 7396 patch object into the JSON document
	// column doc, read as MemberDocument reads it, whatever JSON type, or
	// text, the column is: patch members replace, nested objects merge,
	// nulls delete, and a target that is not an object, NULL included,
	// merges as {} (RFC 7396 §2), but for the objects of patch wholes names.
	MergePatch(doc string, patch map[string]any, wholes jsonmerge.Wholes, bind func(any) string) (string, error)

	// ArrayAppend appends element, a value of the array's element type t,
	// to the native array expression array, a NULL array as an empty one,
	// so the first append to a fresh column yields a one-element array.
	// array is column of table, or appends to it already rendered
	// (patchsql.WithTable; table "" when unnamed), so a dialect typed by its
	// database's catalog appends as the column's type takes it, and
	// refuses a table its catalog lacks as AssignedParam does.
	ArrayAppend(table, column, array string, element any, t core.TypeInfo, bind func(any) string) (string, error)

	// MemberDocument is the JSON document column expression expr holds,
	// as the member methods read and write it.
	MemberDocument(expr string) (string, error)
	// SetMember sets member of doc to value, a JSON text, whether or not
	// the member exists; its parent must be an object, which a
	// precondition holds the row to (IsObject).
	SetMember(doc string, member []string, value json.RawMessage, bind func(any) string) (string, error)
	// RemoveMember removes member from doc.
	RemoveMember(doc string, member []string, bind func(any) string) (string, error)
	// HasMember is true of a row whose doc holds member, and never NULL.
	HasMember(doc string, member []string, bind func(any) string) (string, error)
	// IsObject is true of a row whose doc's member, or doc itself when
	// member is empty, is an object, and never NULL.
	IsObject(doc string, member []string, bind func(any) string) (string, error)
	// DropEmptyMember is doc without member where member is an empty
	// object or an empty array, and doc otherwise: a map or a list a patch
	// may leave empty that its document's type leaves out when it is empty.
	// It reads doc once, however long the merge or the member writes that
	// built it.
	DropEmptyMember(doc string, member []string, bind func(any) string) (string, error)

	// MonotonicStamp is the expression that stamps column, a timestamp
	// column's quoted name, with the later of bound, the stamp's time as
	// the column takes it (AssignedParam), and the stamp the row holds
	// plus step; bound for a row that holds NULL. step is a positive whole
	// number of microseconds (patch.WithMonotonicTimestamp).
	MonotonicStamp(column, bound string, step time.Duration) (string, error)

	// RelationRows renders the rows an insert into rel.JoinTable selects
	// when no target table holds the values: owners, keys of
	// rel.SourceColumns, crossed with values, keys of rel.TargetColumns,
	// each set bound as one parameter whatever its size, and each key read
	// back as its column's type. tenant, when not nil, is the tenant of
	// rel.TenantColumn every pair is written for. The result names what
	// the select list writes each column from, which the statement repeats
	// (core.PairRows), and the conditions the statement's own are ANDed
	// after.
	RelationRows(rel *core.RelationSchema, owners, values []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error)
	// RelationPairRows renders the rows an insert into rel.JoinTable
	// selects for pairs, each a key of rel.SourceColumns followed by one of
	// rel.TargetColumns, bound as one set whatever its size, as
	// RelationRows renders its own: the pairs of owners that each relate
	// their own targets, which a create writes.
	RelationPairRows(rel *core.RelationSchema, pairs []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error)
	// RelationOwnerRows renders the rows an insert into rel.JoinTable
	// selects for owners the statement already reads as rows: each with
	// every one of targets, keys of rel.TargetColumns, or with its own
	// (dialect.OwnerRows.At). The targets bind as one set whatever its size,
	// read back as RelationRows reads values.
	RelationOwnerRows(rel *core.RelationSchema, owners dialect.OwnerRows, targets []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error)

	// NoneOf is the condition that row, the operands of a key's columns, is
	// none of the keys given reads from rows, which no row of the statement
	// correlates with: written so that the database reads them once, not
	// again for every row it holds to the condition. None of the keys' columns
	// is NULL.
	NoneOf(row, given []string, rows core.PairRows) string

	// InsertRows is what an INSERT INTO table (columns, then a column per
	// exprs) writes, its text the same whatever the rows hold: rows of a
	// value per column of the type types names, then exprs, expressions the
	// database evaluates for every row alike (the server's trusted SQL,
	// such as NOW()), as a VALUES list of a parameter per value, or a SELECT
	// over an array per column for more rows than one (PostgreSQL,
	// CockroachDB).
	InsertRows(table string, columns []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error)
	// UpdateRows is what an UPDATE of several rows of table reads the values
	// it gives columns from, of the types types names, and the texts texts its
	// expressions read beside them (dialect.RowText): an array per column and
	// per text (PostgreSQL, CockroachDB), or a VALUES list (SQLite). alias
	// names the FROM item and leads every name in it, so the caller takes one
	// that no column of table starts with. It is nil where the catalog does not
	// declare the columns, whose types an array needs: each row is then an
	// UPDATE of its own.
	UpdateRows(table, alias string, columns []string, types []core.TypeInfo, texts int) (dialect.UpdateRows, error)
	// ReturnsInsertOrder reports whether the database's RETURNING reports
	// the rows in the order InsertRows lists them, which an insert whose
	// keys the database fills relies on to tell its rows apart.
	ReturnsInsertOrder() bool
	// StoresOverflow reports whether the database stores an infinity, or
	// zero, for a number a real column cannot hold, where another refuses it
	// or has no such column.
	StoresOverflow() bool
	// RoundTimestamp is at as a timestamp column that declares no precision
	// holds it, in the year 10000 where it rounds there: a year the database
	// holds and no answer can write.
	RoundTimestamp(at time.Time) time.Time
}

// HeldTimestamp is at as the timestamp column declared says holds it: to d's
// precision, or the column's own where it declares a coarser one.
func HeldTimestamp(d Dialect, declared core.CatalogColumn, at time.Time) time.Time {
	held := d.RoundTimestamp(at)
	if declared.Resolution > time.Microsecond {
		held = held.Round(declared.Resolution)
	}
	return held
}

// Of is d with its write SQL, which every dialect a filtersql constructor
// returns renders. A nil d is refused, and so is a type that embeds a
// dialect: it has filtersql.Dialect's methods and none of this contract's.
func Of(d filtersql.Dialect) (Dialect, error) {
	if d == nil {
		err := errors.New("quarry: no SQL dialect to render a write for")
		return nil, err
	}
	w, ok := d.(Dialect)
	if !ok {
		err := fmt.Errorf("quarry: dialect %s renders no write SQL", gowalker.TypeText(reflect.TypeOf(d)))
		return nil, err
	}
	return w, nil
}
