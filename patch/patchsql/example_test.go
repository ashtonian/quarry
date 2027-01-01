//go:build unit

package patchsql_test

import (
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// Example is the README Quick Start: a patch composed with the version the
// server counts, and the UPDATE its rendered parts make.
func Example() {
	type Device struct {
		Name   string         `json:"name"   db:"name"   quarry:"patch"`
		Labels map[string]any `json:"labels" db:"labels" quarry:"patch"`
	}
	schema, err := patch.GeneratePatchSchema[Device](core.NewSchemaGenerator())
	if err != nil {
		panic(err)
	}
	parsed, err := patch.ParseMergePatch([]byte(`{"name":"lobby","labels":{"floor":2}}`), schema, nil)
	if err != nil {
		panic(err)
	}
	update, err := patch.ComposePatch(parsed, patch.WithIncrement("version"))
	if err != nil {
		panic(err)
	}

	dialect := filtersql.SQLite()
	set, err := patchsql.Render(update, dialect)
	if err != nil {
		panic(err)
	}
	// The WHERE's placeholders follow the SET clause's.
	where := `"id" = ` + dialect.Placeholder(set.ParamCount+1)
	if set.Precondition != "" {
		where += " AND " + set.Precondition
	}
	fmt.Println(`UPDATE "devices" SET ` + set.SetClause)
	fmt.Println("WHERE " + where)
	fmt.Println(append(set.Args, 7))
	// Output:
	// UPDATE "devices" SET "labels" = parse_canonical(json_patch(COALESCE("labels", '{}'), ?1), 'document'), "name" = ?2, "version" = "version" + 1
	// WHERE "id" = ?3
	// [{"floor":2} lobby 7]
}
