package backend

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
)

// CatalogReader reads the catalog of a provider's database, which declares
// the type of each column of the tables the application created and the
// constraints its migrations created: the engine checks what each
// resource declares of its columns and its unique constraints against it
// (quarry.Provider.Check). Every provider has one
// (internal/sqlexec.Database.Catalog) but a SQLite provider opened with
// quarrysql.SkipCatalogCheck, which reads no catalog and has nothing to
// check.
//
// A transaction's executor has one too where the provider reads the
// catalog in the transaction a request runs in
// (internal/sqlexec.Executor.TxCatalog): where the transaction may hold
// the one connection a read on the database would wait for (SQLite), and a
// failed read leaves it as it was, as a failed statement does not on
// PostgreSQL. A request in that transaction reads there, for itself alone,
// under its own ctx.
type CatalogReader interface {
	// ReadCatalog reads the columns of tables, by the names the resources'
	// statements quote, and their constraints unless the provider skips
	// them, in one round trip: the stage observe.StageCatalog of a request
	// of operation observe.OperationCheck on table's resource ("" for a
	// check of several), and observe.StageConstraints after it, bounded by
	// the provider's catalog timeout. On the database that is its only
	// bound, since one read answers every caller waiting on it and ctx, the
	// starting caller's, carries its values but not its cancellation
	// (context.WithoutCancel). A table the database lacks is absent from
	// the read; a failure is the stage's (StatementFailed).
	ReadCatalog(ctx context.Context, table string, tables []string) (CatalogRead, error)
}

// CatalogRead is what one read of the catalog found of the tables it
// read.
type CatalogRead struct {
	// Columns are each table's columns with their types: a table the read
	// found is present with every column it has, each keyed by its name
	// as FoldName folds it. A column has no type where the database
	// declares none a resource could contradict (SQLite).
	Columns core.Catalog
	// FoldName is how the database compares column names, which Columns
	// keys them by: nil for exactly, as PostgreSQL and CockroachDB compare
	// the quoted names statements send; SQLite ignores ASCII case.
	FoldName func(string) string
	// Constraints are each table's constraints, by table, as Columns holds
	// its columns; nil when the provider reads none (the SQL providers'
	// SkipCatalogCheck).
	Constraints map[string]TableConstraints
	// ForeignKeysUnenforced reports a connection that enforces none of
	// the foreign keys the read found: SQLite's, unless PRAGMA
	// foreign_keys is on.
	ForeignKeysUnenforced bool
}

// Column is what r found of column of table, and whether it found it: the
// name compared as the database compares it (FoldName).
func (r CatalogRead) Column(table, column string) (core.CatalogColumn, bool) {
	name := column
	if r.FoldName != nil {
		name = r.FoldName(column)
	}
	found, ok := r.Columns.Column(table, name)
	return found, ok
}

// TableConstraints are the constraints of one table a check judges.
type TableConstraints struct {
	// Unique are the table's unique indexes over its own columns, the
	// key's included; an index over an expression is none, and so is a
	// partial index, but for one over the rows a column holds NULL in
	// (UniqueIndex.LiveOn).
	Unique []UniqueIndex
	// Foreign are the table's foreign keys, in the order the catalog lists
	// them.
	Foreign []ForeignKey
}

// Named are the columns of c's named unique constraints and foreign keys, by
// name, and key, the name of the key's constraint, "" where the database gives
// it none.
func (c TableConstraints) Named() (columns map[string][]string, key string) {
	columns = map[string][]string{}
	for _, index := range c.Unique {
		if index.Name == "" {
			continue
		}
		columns[index.Name] = index.Columns
		if index.Primary {
			key = index.Name
		}
	}
	for _, foreign := range c.Foreign {
		if foreign.Name != "" {
			columns[foreign.Name] = foreign.Columns
		}
	}
	return columns, key
}

// ForeignKey is a foreign key the catalog declares on a table: Columns
// reference ReferencedColumns of Referenced, paired in order, and
// OnDelete is what deleting a referenced row does to the rows that
// reference it, the rule's SQL words (NO ACTION, RESTRICT, CASCADE, SET
// NULL, SET DEFAULT). SetColumns are the ones of Columns a SET rule names
// to set, PostgreSQL's SET NULL (parent_id); empty where it names none and
// sets every one.
type ForeignKey struct {
	// Name is the constraint's name; empty where the database keeps none
	// (SQLite).
	Name              string
	Columns           []string
	Referenced        string
	ReferencedColumns []string
	OnDelete          string
	SetColumns        []string
	// Unenforced reports a key the database records and never acts on
	// (PostgreSQL's NOT ENFORCED): it carries out no rule and holds no
	// reference. A connection that enforces none is
	// CatalogRead.ForeignKeysUnenforced.
	Unenforced bool
}

// UniqueIndex is a unique index the catalog declares: of a unique
// constraint, of the primary key (Primary), or created on its own
// (CREATE UNIQUE INDEX).
type UniqueIndex struct {
	// Name is the index's name, which is its constraint's on PostgreSQL
	// and CockroachDB; empty where the database names it itself and keeps
	// no name of the constraint (SQLite's index of a UNIQUE or PRIMARY KEY
	// clause).
	Name string
	// Columns are its columns, in index order.
	Columns []string
	Primary bool
	// LiveOn is the column a partial index's predicate holds NULL
	// (LiveColumn), as the predicate names it; empty for an index over
	// every row.
	LiveOn string
	// Nullable are the ones of Columns that may hold NULL, in index order:
	// two rows holding NULL in one may hold the same values in the others,
	// unless NullsConflict.
	// A read may leave it empty for a partial index, which proves no key.
	Nullable []string
	// NullsConflict reports an index that holds two NULLs equal, as it does
	// any other value (PostgreSQL's NULLS NOT DISTINCT).
	NullsConflict bool
	// Finer are the ones of Columns the index may hold apart two values in
	// that the column itself holds equal: it compares them by a collation of
	// its own ("abc" and "ABC" under a BINARY index of a NOCASE column). One
	// key then selects two rows.
	Finer []string
	// Unpaired are the ones of Columns, each with its collation, that quarry
	// pairs no key with its row in: "code COLLATE RTRIM".
	Unpaired []string
	// Invalid reports an index the database does not vouch for over the
	// rows the table holds: one a failed or unfinished CREATE INDEX
	// CONCURRENTLY left, or a partitioned table's that some partition
	// lacks (PostgreSQL's pg_index.indisvalid).
	Invalid bool
	// Deferrable reports the index of a constraint PostgreSQL may check as
	// late as at COMMIT (pg_index.indimmediate is false). It proves a key,
	// since the database holds it by then, and no ON CONFLICT takes it.
	Deferrable bool
}

// ProvesKey reports whether the index holds the columns of key unique
// together over every row of its table: each of its columns is one of key,
// none may hold NULL, it compares each as the column does (Finer), and it is a
// valid index over every row. A superset of a unique index's columns is as
// unique as they are. fold is how the database compares column names
// (CatalogRead.FoldName), nil for exactly.
//
// A primary key's columns are taken to hold no NULL whatever Nullable says:
// SQLite lets one hold NULL in an ordinary table that does not declare it
// NOT NULL, and a row that does has no key to read it by.
func (u UniqueIndex) ProvesKey(key []string, fold func(string) string) bool {
	if u.LiveOn != "" || u.Invalid || len(u.Columns) == 0 || len(u.Finer) > 0 {
		return false
	}
	if len(u.Nullable) > 0 && !u.Primary {
		return false
	}
	if fold == nil {
		fold = func(name string) string { return name }
	}
	named := make(map[string]bool, len(key))
	for _, column := range key {
		named[fold(column)] = true
	}
	for _, column := range u.Columns {
		ofKey := named[fold(column)]
		if !ofKey {
			return false
		}
	}
	return true
}

// LiveColumn is the column predicate, a partial index's as the database
// renders or keeps it, holds NULL, false for any other predicate:
// "deleted_at IS NULL" as PostgreSQL and CockroachDB render it, with or
// without enclosing parentheses, and as SQLite keeps it, the column bare
// or quoted ("…", `…` or […]) and ISNULL for IS NULL. A qualified column,
// a comment, or a predicate of more than that one test is none.
func LiveColumn(predicate string) (string, bool) {
	p := strings.TrimSpace(predicate)
	for enclosed(p) {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	column, rest, ok := leadingIdentifier(p)
	if !ok {
		return "", false
	}
	words := strings.Fields(rest)
	isNull := len(words) == 2 && strings.EqualFold(words[0], "IS") && strings.EqualFold(words[1], "NULL")
	isNullWord := len(words) == 1 && strings.EqualFold(words[0], "ISNULL")
	if !isNull && !isNullWord {
		return "", false
	}
	return column, true
}

// enclosed reports whether p is one parenthesized expression: its first
// parenthesis closes at its last character. Quoted text holds no
// parenthesis.
func enclosed(p string) bool {
	if !strings.HasPrefix(p, "(") || !strings.HasSuffix(p, ")") {
		return false
	}
	depth := 0
	var quote byte
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '`' || c == '\'':
			quote = c
		case c == '[':
			quote = ']'
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 && i < len(p)-1 {
				return false
			}
		}
	}
	balanced := depth == 0 && quote == 0
	return balanced
}

// leadingIdentifier is the identifier p starts with, unquoted, and the
// text after it: bare (a letter or underscore, then letters, digits,
// underscores and dollar signs), or quoted in double quotes or backticks,
// each doubled inside to stand for itself, or in brackets.
func leadingIdentifier(p string) (string, string, bool) {
	if p == "" {
		return "", "", false
	}
	switch p[0] {
	case '"', '`':
		identifier, rest, ok := quotedIdentifier(p, p[0])
		return identifier, rest, ok
	case '[':
		end := strings.IndexByte(p, ']')
		if end < 2 {
			return "", "", false
		}
		identifier, rest := p[1:end], p[end+1:]
		return identifier, rest, true
	}
	end := strings.IndexFunc(p, func(r rune) bool {
		part := r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
		ends := !part
		return ends
	})
	if end < 0 {
		end = len(p)
	}
	first, _ := utf8.DecodeRuneInString(p)
	if end == 0 || unicode.IsDigit(first) || first == '$' {
		return "", "", false
	}
	identifier, rest := p[:end], p[end:]
	return identifier, rest, true
}

// quotedIdentifier is the identifier p starts with, quoted in quote, a
// doubled quote inside standing for itself, and the text after it.
func quotedIdentifier(p string, quote byte) (string, string, bool) {
	var b strings.Builder
	for i := 1; i < len(p); i++ {
		if p[i] != quote {
			b.WriteByte(p[i])
			continue
		}
		doubled := i+1 < len(p) && p[i+1] == quote
		if doubled {
			b.WriteByte(quote)
			i++
			continue
		}
		identifier := b.String()
		if identifier == "" {
			return "", "", false
		}
		rest := p[i+1:]
		return identifier, rest, true
	}
	return "", "", false
}

// Constraints are the constraints a write may violate, as the reads of the
// catalog found them. PostgreSQL and CockroachDB report a violated constraint
// by its name alone, whose columns these tell.
type Constraints struct {
	// Key is the name of the key's constraint of the write's table, "" where
	// no read found one, as under a provider's SkipCatalogCheck.
	Key string
	// Columns are the columns of each named unique constraint and foreign key
	// of the tables read, by table, then by the constraint's name.
	Columns map[string]map[string][]string
}
