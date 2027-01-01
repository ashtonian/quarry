package patchsql

import (
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/patch"
)

// RenderPreconditions renders pre for d. all is true of a row exactly when
// every precondition holds of its stored documents; firstUnmet is the
// position in pre of the first that does not, or NULL when all hold: one
// operation can have more than one, a merge's each naming an object it
// merges into, and the precondition's Err is the one to report. Both use
// the same placeholders, which bind binds and returns. A precondition that
// a member exists naming no member is an error: patch.ComposePatch makes none.
func RenderPreconditions(dialect filtersql.Dialect, pre []patch.Precondition, bind func(any) string) (all, firstUnmet string, err error) {
	if len(pre) == 0 {
		return "", "", nil
	}
	d, err := sqlwrite.Of(dialect)
	if err != nil {
		return "", "", err
	}
	conds := make([]string, len(pre))
	var unmet strings.Builder
	unmet.WriteString("CASE")
	for i, p := range pre {
		if p.Exists && len(p.Member) == 0 {
			err = fmt.Errorf("patch: precondition of operation %d (%s) names no member of column %s", p.Op, p.Path, p.Column)
			return "", "", err
		}
		cond, err := condition(p, d, bind)
		if err != nil {
			err = dialectError("precondition", p.Path, err)
			return "", "", err
		}
		conds[i] = cond
		fmt.Fprintf(&unmet, " WHEN NOT %s THEN %d", cond, i)
	}
	unmet.WriteString(" END")
	all = "(" + strings.Join(conds, " AND ") + ")"
	firstUnmet = unmet.String()
	return all, firstUnmet, nil
}

// condition is p as a condition on the stored row that is never NULL. A
// member is read by object keys only: PostgreSQL's #> would index an array
// with a token that reads as an integer, which documentPaths refuses where
// an array can stand, and SQLite's quoted labels never index one.
func condition(p patch.Precondition, d sqlwrite.Dialect, bind func(any) string) (string, error) {
	doc, err := d.MemberDocument(d.QuoteIdent(p.Column))
	if err != nil {
		return "", err
	}
	if p.Exists {
		var condition string
		condition, err = d.HasMember(doc, p.Member, bind)
		return condition, err
	}
	condition, err := d.IsObject(doc, p.Holder(), bind)
	return condition, err
}
