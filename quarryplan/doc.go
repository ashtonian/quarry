// Package quarryplan compiles a resource's requests into the statements
// its provider would run, without running them, and scans the rows of
// statements an application runs itself.
//
// A plan holds a request's statements in the provider's dialect, with
// their parameters typed by the catalog the provider's checks have read,
// composed as the resource's own method composes them: the tenant floor,
// soft-delete masking, policy, keyset and relations. An application runs
// them in a transaction of its own beside its own statements, or reads its
// own projection of the resource's table (ListPlan.Fragment, Columns,
// RowScanner). Describe names a plan's stages for a log line or a trace,
// without its values or its SQL.
//
// Each function takes the resource first, after ctx where there is one:
// List(items.Table(), req, s) compiles what items.List(ctx, req, s) runs.
// A function that reads or returns rows of T (Replace, Page, PagePointers,
// QueryStatement, NewRowScanner, NewKeyScanner) takes the
// *quarry.Resource[T]; every other takes its *quarry.Table, which names no
// row type, so tables of several row types can be held together.
package quarryplan
