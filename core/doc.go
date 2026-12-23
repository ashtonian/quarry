// Package core is quarry's type model and its configuration: what a schema
// holds for each field of a row, and the limits every parser reads.
//
// It classifies a Go type as the column that stores it ([TypeOf],
// [FieldType], [SQLType], [TypeInfo]), walks a struct's fields and tags once
// per type and tag pair ([StructFieldsOf], [Field], [Tags]), reads what a
// field declares (its [Bounds] and [Enum], a relation as a [RelationSchema],
// a document member's [MemberRules]) and names tables and columns through
// the [SchemaGenerator]. [ParserConfig] holds the limits the filter and
// patch parsers share, and [Catalog] what a database's catalog declares of a
// table's columns.
//
// Most users import quarry or its sub-packages (filter, patch) directly.
// Import core to configure the schema generator or a parser, or to build a
// schema adapter of your own.
//
// # Naming Conventions
//
// The schema generator converts Go struct field names to SQL column names
// and type names to table names. Override the defaults with convention
// functions:
//
//	gen := core.NewSchemaGenerator(
//	    core.WithColumnConvention(core.CamelCase),     // productType instead of product_type
//	    core.WithTableConvention(core.Singular),        // product instead of products
//	    core.WithFieldNameTag("bson"),                   // read field names from bson tag
//	    core.WithColumnTag("sql"),                       // read column names from sql tag
//	)
//
// # Tag Resolution Priority
//
// Column name: column tag value (default "db") → [NamingConvention] → snake_case.
// A [SQLColumnMapper] maps that column to the SQL expression that reads it.
//
// Table name: [WithSQLTableName] → [TableConvention] → plural snake_case.
//
// Field name: the configured tag (default "json") under encoding/json's
// rules: an untagged exported field is named by its Go name, and "-" hides
// a field.
//
// # Related packages
//
// Quarry's errors, the types a row field is declared with and the rules
// for a column's values are packages of their own:
//
//   - quarry/quarryerr declares the errors a request fails with and their
//     codes. Schema generation and [ParserConfig.Validate] return plain
//     errors naming the field or option to fix: they are the server's
//     configuration, raised at startup.
//   - quarry/rowtype declares the types a row field is declared with for
//     SQL DATE, TIME, INTERVAL, INET, CIDR and MACADDR columns, which
//     [TypeOf] classifies by the type itself.
//   - quarry/core/corevalue holds the rules every backend agrees on for a
//     value of a column: normalizing a request value, canonical text,
//     comparison and order, key text, and the stored and storage forms.
package core
