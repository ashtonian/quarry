// Package dialect is the SQL dialect kind quarry compiles for: the
// placeholder, identifier and literal rules of PostgreSQL, CockroachDB and
// SQLite.
// filter's dialects embed a kind and add their SQL as methods, which
// filtersql.Dialect and, for writes, internal/sqlwrite.Dialect name: SQL
// differs by database only there. A kind is also what a DSN names
// (KindOfDSN), which quarryprovider holds to the provider its
// configuration selects.
//
// The set is closed. Dialect has an unexported method, so only this
// package's Postgres, Cockroach and SQLite, and the types embedding them,
// implement it. A new SQL provider is a kind here and a type in filter
// implementing sqlwrite.Dialect, filtersql.Dialect with the SQL a write
// renders.
package dialect

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ErrUnknownDSN is returned by KindOfDSN for a DSN that names no database
// quarry compiles SQL for.
var ErrUnknownDSN = errors.New("quarry: unsupported DSN")

// Dialect is the dialect-specific part of a statement: its kind, its
// placeholders and identifier quoting.
type Dialect interface {
	// Name is the dialect's name for messages: "postgres", "cockroachdb"
	// or "sqlite".
	// SQL is chosen by the dialect's methods, never by name.
	Name() string
	// Placeholder is the nth parameter's placeholder (1-based): "$1" on
	// PostgreSQL, "?1" on SQLite.
	Placeholder(n int) string
	// QuoteIdent quotes an identifier with double quotes, doubling any
	// quote inside it.
	QuoteIdent(name string) string
	// QuoteLiteral quotes s as a string literal that reads as s whatever
	// the session's settings, for text a statement writes rather than
	// binds: a JSON path's member names.
	QuoteLiteral(s string) string
	// MaxParams is the most parameters one statement binds.
	MaxParams() int

	kind() Kind
}

// Kind is a database quarry compiles SQL for.
type Kind uint8

const (
	KindPostgres Kind = iota + 1
	KindSQLite
	KindCockroach
)

// KindOf is d's kind.
func KindOf(d Dialect) Kind {
	kindOf := d.kind()
	return kindOf
}

// String is the kind's dialect name.
func (k Kind) String() string {
	switch k {
	case KindPostgres:
		return "postgres"
	case KindSQLite:
		return "sqlite"
	case KindCockroach:
		return "cockroachdb"
	}
	s := "Kind(" + strconv.Itoa(int(k)) + ")"
	return s
}

// SQLiteNetworkKeyFunc is the SQLite function filtersql.SQLite orders
// an inet or cidr key through and quarrysql registers: corevalue.NetworkKey of
// the value's text, as a BLOB.
const SQLiteNetworkKeyFunc = "parse_network_key"

// SQLiteFoldFunc is the SQLite function filtersql.SQLite folds a
// searched field through and quarrysql registers: corevalue.FoldText of the
// value's text.
const SQLiteFoldFunc = "quarry_fold"

// SQLiteStampFunc is the SQLite function filtersql.SQLite stamps a
// monotonic timestamp through (patch.WithMonotonicTimestamp) and
// quarrysql registers: corevalue.StampAfter of the stamp's time, the stored
// stamp and a step in microseconds.
const SQLiteStampFunc = "quarry_stamp"

// SQLiteIntervalKeyFunc is the SQLite function filtersql.SQLite
// compares an interval through and quarrysql registers: corevalue.IntervalKey of
// the value's ISO 8601 text, as a BLOB.
const SQLiteIntervalKeyFunc = "parse_interval_key"

// Unsupported is the error of a switch on a kind that has no case for k: a
// bug, since every Dialect has one of the kinds the switch names.
func Unsupported(k Kind, what string) error {
	err := fmt.Errorf("quarry: %s has no form for dialect %s", what, k)
	return err
}

const supportedDSNs = "want a postgres:// or postgresql:// URL, a cockroach://, cockroachdb:// or crdb:// URL, a sqlite:// or sqlite3:// URL, a file: URI, :memory:, or an absolute, ./ or ../ path to a .db, .sqlite or .sqlite3 file"

// KindOfDSN is the database a connection string names, decided by its form
// alone.
// A postgres:// or postgresql:// URL is PostgreSQL, and a cockroach://,
// cockroachdb:// or crdb:// URL CockroachDB. SQLite is a sqlite:// or
// sqlite3:// URL, a file: URI (lower case, as SQLite reads it), :memory:,
// or a path to a .db, .sqlite or .sqlite3 file, before any ?query, that is
// absolute (/…, C:\…, C:/…, \\server\…, \\?\C:\…) or relative through ./ or ../ (or
// .\ and ..\). Schemes and extensions match case-insensitively.
//
// Anything else is refused, because another driver's DSN takes its form:
//   - a bare name such as app.db or data/app.db, which a keyword/value
//     string (host=h dbname=app.db), a MySQL DSN (u:pw@tcp(h)/app.db) or an
//     Oracle easy connect (dbhost:1521/app.db) also ends as;
//   - //host/…, Oracle's easy connect, and a one-segment /name.db, which is
//     go-sql-driver/mysql's /dbname.
//
// The accepted forms are SQLite's own and filesystem paths, but any string
// is a SQLite file name, so a form is evidence, not proof: another driver's
// DSN that takes one, such as a MySQL user named file (file:pw@tcp(h)/db),
// selects SQLite, as a postgres:// URL to a CockroachDB cluster, which
// speaks PostgreSQL's protocol, selects PostgreSQL.
//
// Errors name the scheme and never the DSN, which may carry a password.
func KindOfDSN(dsn string) (Kind, error) {
	// A bare file: is SQLite's temporary database.
	if strings.HasPrefix(dsn, "file:") {
		return KindSQLite, nil
	}
	scheme, isURL := URLScheme(dsn)
	if isURL {
		lower := strings.ToLower(scheme)
		switch lower {
		case "postgres", "postgresql":
			return KindPostgres, nil
		case "sqlite", "sqlite3":
			return KindSQLite, nil
		case "cockroach", "cockroachdb", "crdb":
			return KindCockroach, nil
		default:
			err := fmt.Errorf("%w: scheme %q: %s", ErrUnknownDSN, scheme, supportedDSNs)
			return 0, err
		}
	}
	// A query, such as the modernc driver's ?_pragma=, follows the name; the
	// ? of a Windows extended-length prefix (\\?\C:\…) is part of it.
	start := 0
	if strings.HasPrefix(dsn, `\\?\`) {
		start = len(`\\?\`)
	}
	name := dsn
	i := strings.IndexByte(dsn[start:], '?')
	if i >= 0 {
		name = dsn[:start+i]
	}
	if name == ":memory:" || isSQLitePath(name) {
		return KindSQLite, nil
	}
	err := fmt.Errorf("%w: %s", ErrUnknownDSN, supportedDSNs)
	return 0, err
}

// URLScheme is the scheme of dsn when it is a URL, scheme://…, whose scheme
// is an RFC 3986 scheme of two or more characters (isURIScheme).
func URLScheme(dsn string) (string, bool) {
	scheme, _, ok := strings.Cut(dsn, "://")
	if !ok || !isURIScheme(scheme) {
		return "", false
	}
	return scheme, true
}

// isURIScheme reports whether s is an RFC 3986 scheme of two or more
// characters. A single letter before :// is a Windows drive, and text that
// is no scheme at all is part of a path, or of a malformed DSN that an
// error must not quote.
func isURIScheme(s string) bool {
	if len(s) < 2 {
		return false
	}
	for i, c := range s {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// isSQLitePath reports whether name is a path to a SQLite file in a form no
// other driver's DSN takes.
func isSQLitePath(name string) bool {
	if !hasSQLiteExtension(name) {
		return false
	}
	switch {
	case strings.HasPrefix(name, "//"):
		return false
	case strings.HasPrefix(name, "/"):
		contains := strings.Contains(name[1:], "/")
		return contains
	}
	for _, prefix := range []string{"./", "../", `.\`, `..\`, `\\`} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	if len(name) < 3 {
		return false
	}
	drive := name[0]
	ok := ('a' <= drive && drive <= 'z' || 'A' <= drive && drive <= 'Z') &&
		name[1] == ':' && (name[2] == '\\' || name[2] == '/')
	return ok
}

func hasSQLiteExtension(name string) bool {
	name = strings.ToLower(name)
	for _, ext := range []string{".db", ".sqlite", ".sqlite3"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// PostgresCollation is the collation PostgreSQL compares strings by code
// point under: pg_c_utf8, which a database encoded UTF8 has. Its case
// mapping is Unicode's, so ILIKE on a column declared with it folds
// non-ASCII letters.
const PostgresCollation = "pg_c_utf8"

// Postgres is PostgreSQL: $n placeholders.
type Postgres struct{}

// Name returns "postgres".
func (Postgres) Name() string {
	name := KindPostgres.String()
	return name
}

func (Postgres) kind() Kind { return KindPostgres }

// MaxParams is 65535: a Bind message counts its parameters in 16 bits.
func (Postgres) MaxParams() int { return 65535 }

// Placeholder returns "$n". A non-positive n is a statement builder's bug
// and panics: it would render invalid SQL.
func (Postgres) Placeholder(n int) string {
	s := placeholder('$', n)
	return s
}

// QuoteIdent quotes name per the SQL standard.
func (Postgres) QuoteIdent(name string) string {
	ident := quoteIdent(name)
	return ident
}

// Cockroach is CockroachDB, which speaks PostgreSQL's protocol: $n
// placeholders, and Postgres's identifier and literal rules.
type Cockroach struct{}

// Name returns "cockroachdb".
func (Cockroach) Name() string {
	name := KindCockroach.String()
	return name
}

func (Cockroach) kind() Kind { return KindCockroach }

// MaxParams is 65535, PostgreSQL's protocol's bound, which CockroachDB
// speaks.
func (Cockroach) MaxParams() int { return 65535 }

// Placeholder returns "$n"; a non-positive n panics, as for Postgres.
func (Cockroach) Placeholder(n int) string {
	s := placeholder('$', n)
	return s
}

// QuoteIdent quotes name per the SQL standard.
func (Cockroach) QuoteIdent(name string) string {
	ident := quoteIdent(name)
	return ident
}

// SQLite is SQLite: ?n placeholders.
type SQLite struct{}

// Name returns "sqlite".
func (SQLite) Name() string {
	name := KindSQLite.String()
	return name
}

func (SQLite) kind() Kind { return KindSQLite }

// MaxParams is 999, SQLITE_MAX_VARIABLE_NUMBER before SQLite 3.32: a build
// may keep that limit, and a statement cannot ask which it has.
func (SQLite) MaxParams() int { return 999 }

// Placeholder returns "?n"; a non-positive n panics, as for Postgres.
func (SQLite) Placeholder(n int) string {
	s := placeholder('?', n)
	return s
}

// QuoteIdent quotes name per the SQL standard.
func (SQLite) QuoteIdent(name string) string {
	ident := quoteIdent(name)
	return ident
}

// FoldIdent is name as SQLite compares identifiers, quoted or not: its
// ASCII letters in lower case, every other character as it is, so two
// names that fold alike name one table or column.
func (SQLite) FoldIdent(name string) string {
	folded := []byte(name)
	for i, c := range folded {
		if 'A' <= c && c <= 'Z' {
			folded[i] = c + ('a' - 'A')
		}
	}
	ident := string(folded)
	return ident
}

// CheckStartParam refuses n as the offset a builder's caller numbers its
// placeholders from, when it is negative: the first placeholder, n+1, would be
// one no dialect numbers.
func CheckStartParam(n int) error {
	if n < 0 {
		err := fmt.Errorf("quarry: start parameter %d is negative: the first placeholder is the offset plus one", n)
		return err
	}
	return nil
}

func placeholder(sigil byte, n int) string {
	if n < 1 {
		panic("quarry: placeholder index must be >= 1, got " + strconv.Itoa(n))
	}
	s := string(sigil) + strconv.Itoa(n)
	return s
}

func quoteIdent(name string) string {
	ident := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	return ident
}

// InsertRows is what an INSERT writes, rendered for the columns it writes
// before any of its rows is known: one dialect's form of the rows
// (sqlwrite.Dialect.InsertRows). Its parameters are the statement's first.
// It is immutable and safe for concurrent use.
type InsertRows interface {
	// SQL is the source of rows rows.
	SQL(rows int) string
	// Params is how many parameters SQL(rows) binds.
	Params(rows int) int
	// Args are the parameters SQL(len(rows)) binds for rows, each a value
	// per column in its storage form (corevalue.StorageValue).
	Args(rows [][]any) ([]any, error)
}

// UpdateRows is what an UPDATE of several rows, or the read before it, takes
// them from: a FROM item of a row per row, each a value per column and then the
// texts the update's expressions read (sqlwrite.Dialect.UpdateRows). Its
// parameters are the statement's first. It is immutable and safe for
// concurrent use.
type UpdateRows interface {
	// With is the WITH clause that holds rows rows, which the statement starts
	// with; "" where From holds them.
	With(rows int) string
	// From is the FROM item.
	From() string
	// Value is the expression of a row's value of column i, from zero, as the
	// column takes it.
	Value(i int) string
	// Params is how many parameters rows rows bind.
	Params(rows int) int
	// Args are the parameters that bind rows, each a value per column in its
	// storage form (corevalue.StorageValue), then its texts.
	Args(rows [][]any) ([]any, error)
}

// RowsWithin is how many of the next left rows source binds in at most budget
// parameters, zero where one row takes more.
func RowsWithin(source UpdateRows, left, budget int) int {
	all := source.Params(left)
	if all <= budget {
		return left
	}
	perRow := source.Params(1)
	rows := min(budget/perRow, left)
	bound := source.Params(rows)
	if bound > budget {
		return 0
	}
	return rows
}

// RowText is the expression of a row's text n, from one, in the FROM item
// alias (UpdateRows), which is the same whatever columns the rows hold.
func RowText(alias string, n int) string {
	name := alias + "_text" + strconv.Itoa(n)
	return name
}

// RowValue is the name of a row's value of column n, from one, in the FROM item
// alias (UpdateRows).
func RowValue(alias string, n int) string {
	name := alias + "_value" + strconv.Itoa(n)
	return name
}

// OwnerRows are a relation's owners as rows of a statement's own, read by name.
type OwnerRows struct {
	// Alias names the rows, whose columns are named as the relation's
	// source columns are.
	Alias string
	// At is the position of each target's owner, and Position the column
	// that holds an owner's own; At is nil where every owner takes every
	// target.
	At       []int64
	Position string
}

// NameApart is base, or base_N for the least N from 1 that held does not
// hold.
func NameApart(base string, held func(string) bool) string {
	name := base
	for n := 1; held(name); n++ {
		name = base + "_" + strconv.Itoa(n)
	}
	return name
}

// NamedIn reports whether names hold name in any case: SQLite takes an
// identifier in any case, quoted or not, so a name apart from every
// spelling of the others is apart on every dialect.
func NamedIn(names []string, name string) bool {
	named := slices.ContainsFunc(names, func(n string) bool {
		same := strings.EqualFold(n, name)
		return same
	})
	return named
}
