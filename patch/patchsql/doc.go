// Package patchsql renders a composed patch (patch.ComposePatch) as SQL: the
// SET clause of its UPDATE, the conditions that guard it, and the statements
// that change its relation memberships.
//
//	update, err := patch.ComposePatch(parsed, patch.WithAutoTimestamp("updated_at"))
//	set, err := patchsql.Render(update, filtersql.Postgres(filtersql.PostgresConfig{}))
//	// set.SetClause = `"name" = $1, "updated_at" = $2`
//	// set.Args = ["new-name", corevalue.FormatTimestamp(now)]
//
// A SET clause is not a whole UPDATE: the caller adds the table, its WHERE,
// and [Result.Precondition], without which a member is set whether or not the
// patch applies to the row. [WithChangePredicate] also renders
// [Result.ChangePredicate], true for a row the patch's columns change; ANDed
// into the WHERE, it writes, stamps and counts only those rows.
//
// patch decides what an update writes, and this package how a database spells
// it. It names no database either: SQL whose form differs between databases
// is a method of the quarry/filter dialect it renders for, through an internal
// write contract each dialect implements beside filtersql.Dialect. A dialect
// without it renders no write, and a new SQL provider is one type in
// quarry/filter that implements both.
package patchsql
