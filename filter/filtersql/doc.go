// Package filtersql compiles what package filter parses to SQL for
// PostgreSQL, CockroachDB and SQLite: a filter's WHERE clause, a sort's
// ORDER BY and its keyset seek, a search, a facet count, a relation's include
// and expand queries, and the list query that composes them.
//
// # SQL Dialects
//
// [Postgres] returns the dialect that generates PostgreSQL SQL ($1
// placeholders, jsonb documents, native arrays, PostGIS geo). [Cockroach]
// returns the one that generates PostgreSQL's SQL where CockroachDB answers
// alike, and SQL that answers as PostgreSQL does where it does not. [SQLite]
// returns the one that generates SQLite SQL (?1 placeholders, JSON text
// documents and arrays matched through json_each). [KindOf] tells one from
// another. These are the only dialects, and the set is sealed: [Dialect] has
// unexported methods, so no type outside the module implements it of its
// own. A type that embeds one of the three to override a method is not a
// dialect quarry supports, whatever it compiles to: the built-in methods
// call their own receiver's (a statement quotes and binds as the embedded
// dialect does, whatever the outer type declares), and a plan is matched to
// its provider by Name alone. Every piece of SQL whose form differs between
// databases is a method of the dialect: a [Dialect] method for what a read
// renders and a row scan decodes, and a method of an internal write contract
// for what a patch, a membership change and an insert write, without which a
// dialect renders no write: a type that embeds one of the three has
// [Dialect]'s methods alone, so a write refuses it. A new SQL provider is
// one type in this package implementing both and a provider package that
// runs its statements. A dialect's Condition builds a predicate's SQL and
// arguments together. A `$in` / `$nin` set binds as one array parameter
// whatever its size: PostgreSQL compares a column with `= ANY`, typed by the
// column or, where the catalog declares a number column narrower than its
// field, as the wider type, and joins a path's set unnested; SQLite reads the set with
// json_each. SQLite has no exact decimal type and no geometry, so it
// compares and orders decimals, bounds an int or float path's number members
// and decides geo filters through deterministic functions the database must
// have: [github.com/ashtonian/quarry/quarrysql.Register] registers them, and
// [github.com/ashtonian/quarry/quarrysql.Functions] lists them for another
// driver. The plans need at least
// [github.com/ashtonian/quarry/quarrysql.MinSQLiteVersion], whose JSON paths
// read every quoted label as written, so they write and test a document
// member whatever its name holds; quarrysql.New refuses an older library
// when it opens the provider.
//
// A dialect's TwoValuedCondition renders some predicates a second way that
// an index serves, used where an even number of $not (usually none) enclose
// them: PostgreSQL compares a jsonb path's `$eq` and small `$in` sets by
// containment, which a GIN index on the document serves.
// [filter.SQLResult].Where is therefore a selection predicate.
//
// # ListResult Composition
//
// [ListResult] returns all SQL parts separately (Where, OrderBy, Args,
// CountSQL, Facets) so callers can compose with custom SQL fragments.
package filtersql
