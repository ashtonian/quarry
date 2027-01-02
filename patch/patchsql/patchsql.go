package patchsql

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/patchplan"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// Result is the SQL of a composed patch's update of its row (Render). What
// SQL has no part in stays on the composition: its relation membership
// changes (patch.ComposedPatch.RelationOps), which RenderRelationOp renders
// for the rows the update wrote, and its preconditions one by one
// (patch.ComposedPatch.Preconditions).
type Result struct {
	// SetClause is the comma-separated `"col" = $N` fragment ready to drop
	// into UPDATE … SET, each column quoted by the dialect. Empty when the
	// update does not write the row: an empty patch, or one of relation
	// operations alone.
	SetClause string

	// Assignments are the same SET expressions before comma-separated rendering.
	// Expressions share Args and its placeholder numbering.
	Assignments []ColumnAssignment

	// Args are the bound values for SetClause's and Precondition's
	// placeholders, in $N order.
	Args []any

	// ParamCount is the number of placeholders SetClause and Precondition
	// consume. Callers append filter params starting at startParam +
	// ParamCount.
	ParamCount int

	// Precondition, set when the patch writes a member of a JSON document
	// (an add, replace or remove below a field), is true for a row whose
	// stored documents hold what RFC 6902 needs to apply those operations:
	// each member a replace or a remove names, and each object an add sets
	// a member of, where the patch's earlier operations do not settle it.
	// The UPDATE must AND it into its WHERE: SetClause sets a member
	// whether or not it exists, and its placeholders, which Args binds and
	// ParamCount counts, appear nowhere else. A target row it is false for
	// is one the patch does not apply to; the composition's Preconditions say
	// which operation fails there (RenderPreconditions).
	Precondition string

	// ChangePredicate, rendered with WithChangePredicate, is true for a row
	// the SET clause's patch columns would change: a parenthesized OR of
	// null-safe comparisons of each column with the expression it is set to,
	// over the SET clause's own placeholders and no arguments of its own,
	// so a caller may AND or OR it as one operand. It
	// leaves out the auto-timestamp and increments, so ANDed into an UPDATE's
	// WHERE it keeps them from moving on a row the patch leaves as it is.
	// Empty when SetClause is.
	ChangePredicate string
}

// ColumnAssignment is one canonical folded column expression.
type ColumnAssignment struct {
	// Column is the column's name, unquoted; Expression reads the stored
	// column, where it does, quoted and unqualified, so it is the target's
	// own in an UPDATE of one table.
	Column, Expression string
}

// Option configures Render.
type Option func(*config)

type config struct {
	startParam      int
	table           string
	changePredicate bool
}

// WithStartParam offsets the SET clause's placeholders by n: the first is
// n+1, as with filtersql.WithStartParam, so one zero-based offset composes
// both builders. Default 0 (first placeholder $1). A negative offset is an
// error from Render.
func WithStartParam(n int) Option {
	option := func(c *config) { c.startParam = n }
	return option
}

// WithTable names the table whose columns the SET clause writes, so the
// dialect binds each value written whole as the table's column takes it
// (the dialect's write SQL). Without it each binds as the database types
// it, and a dialect that must be told a column's type
// (filtersql.Cockroach) refuses the write.
func WithTable(table string) Option {
	option := func(c *config) { c.table = table }
	return option
}

// WithChangePredicate also renders Result.ChangePredicate, the condition
// under which the SET clause changes a row, for an UPDATE that writes, stamps
// and counts only the rows it changes.
func WithChangePredicate() Option {
	option := func(c *config) { c.changePredicate = true }
	return option
}

// Render renders update, a composed patch (patch.ComposePatch), for dialect.
//
// Each column has one assignment, whatever number of operations wrote it
// (SQLite keeps the last of two assignments to one column, and loses the
// other's write), in the order the composition assigns them
// (patch.ComposedPatch.Columns). A column written whole is bound, or NULL;
// an append, a merge and an add, replace or remove below a JSON document
// field are written over the stored column (jsonb_set and #- on PostgreSQL,
// json_set and json_remove on SQLite), sibling members kept, with the RFC
// 6902 preconditions the stored row decides in Precondition.
//
// What no store writes, the composition refused before anything was
// rendered. What the dialect's database cannot write, test or compare is
// refused here, as the operation's E2070 (quarryerr.CodeOpNotSQLCompilable)
// naming its path: such a patch applies to the typed row instead
// (patch.Applier). A value no column holds is E2077.
func Render(update *patch.ComposedPatch, dialect filtersql.Dialect, opts ...Option) (*Result, error) {
	d, err := sqlwrite.Of(dialect)
	if err != nil {
		return nil, err
	}
	result, err := render(update.Plan(), update.Preconditions(), d, newConfig(opts))
	return result, err
}

func newConfig(opts []Option) *config {
	cfg := &config{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// render is Render of plan, an update with preconditions, under cfg.
func render(plan patchplan.Update, preconditions []patch.Precondition, d sqlwrite.Dialect, cfg *config) (*Result, error) {
	err := dialect.CheckStartParam(cfg.startParam)
	if err != nil {
		return nil, err
	}
	b := &setBuilder{dialect: d, table: cfg.table, next: cfg.startParam + 1}
	changes, err := b.columns(plan.Columns, cfg.changePredicate)
	if err != nil {
		return nil, err
	}
	setChanges, err := b.sets(plan.Sets, cfg.changePredicate)
	if err != nil {
		return nil, err
	}
	changes = append(changes, setChanges...)
	var changePredicate string
	if len(changes) > 0 {
		changePredicate = "(" + strings.Join(changes, " OR ") + ")"
	}
	precondition, _, err := RenderPreconditions(d, preconditions, b.bind)
	if err != nil {
		return nil, err
	}
	for _, stamp := range plan.Stamps {
		var value string
		value, err = b.stamp(stamp)
		if err != nil {
			err = fmt.Errorf("auto timestamp %s: %w", stamp.Column, err)
			return nil, err
		}
		b.assign(stamp.Column, value)
	}
	for _, column := range plan.Increments {
		b.assign(column, d.QuoteIdent(column)+" + 1")
	}

	clauses := make([]string, len(b.assignments))
	for i, assignment := range b.assignments {
		clauses[i] = d.QuoteIdent(assignment.Column) + " = " + assignment.Expression
	}
	result := &Result{
		SetClause:       strings.Join(clauses, ", "),
		Assignments:     b.assignments,
		Args:            b.args,
		ParamCount:      b.next - cfg.startParam - 1,
		ChangePredicate: changePredicate,
		Precondition:    precondition,
	}
	return result, nil
}

// changedSQL is the null-safe condition, one operand, that col written as
// w reads back other than it does: set to NULL, that col holds a value.
func changedSQL(d sqlwrite.Dialect, col string, w columnWrite) (string, error) {
	switch {
	case w.members:
		sql, err := d.ChangedDocumentCondition(col, w.expr)
		return sql, err
	case w.expr == "NULL":
		sql := col + " IS NOT NULL"
		return sql, nil
	}
	sql, err := d.ChangedCondition(col, w.expr, w.t)
	return sql, err
}

// dialectError is err, which the dialect returned rendering what of the
// operation at path: a refusal (sqlwrite.Dialect) as that path's E2070, anything
// else wrapped with what and path.
func dialectError(what, path string, err error) error {
	if !errors.Is(err, quarryerr.CodeOpNotSQLCompilable) {
		err = fmt.Errorf("%s for %s: %w", what, path, err)
		return err
	}
	why := err.Error()
	refusal, ok := errors.AsType[*quarryerr.Error](err)
	if ok {
		why = refusal.Message
	}
	pe := quarryerr.NewError(quarryerr.CodeOpNotSQLCompilable, what+" for "+path+": "+why+" — apply via ApplyValidatedPatch",
		quarryerr.WithPath(path), quarryerr.WithCause(err))
	return pe
}

// setBuilder accumulates SET clauses and their bound arguments. Placeholders
// are numbered as they are bound, so Args is always in placeholder order.
// table is the table the clauses write (WithTable), "" when unnamed.
type setBuilder struct {
	dialect     sqlwrite.Dialect
	table       string
	next        int
	assignments []ColumnAssignment
	args        []any
}

func (b *setBuilder) bind(v any) string {
	ph := b.dialect.Placeholder(b.next)
	b.next++
	b.args = append(b.args, v)
	return ph
}

// assign sets column to expression.
func (b *setBuilder) assign(column, expression string) {
	b.assignments = append(b.assignments, ColumnAssignment{Column: column, Expression: expression})
}

// columns assigns the patch's columns, and returns the condition each
// changes its column under when predicate is set.
func (b *setBuilder) columns(columns []*patchplan.Column, predicate bool) ([]string, error) {
	var changes []string
	for _, col := range columns {
		write, err := b.columnExpr(col)
		if err != nil {
			return nil, err
		}
		assigned := write.expr
		if col.Kind != patchplan.KindSet {
			assigned = b.dialect.AssignedDocument(b.table, col.Name, write.expr, col.Compared())
		}
		b.assign(col.Name, assigned)
		if !predicate {
			continue
		}
		changed, err := changedSQL(b.dialect, b.dialect.QuoteIdent(col.Name), write)
		if err != nil {
			err = dialectError("change predicate", patchplan.FieldPath(col.First.Path), err)
			return nil, err
		}
		changes = append(changes, changed)
	}
	return changes, nil
}

// sets is columns for the columns the update writes as its own change.
func (b *setBuilder) sets(sets []patchplan.Set, predicate bool) ([]string, error) {
	var changes []string
	for _, set := range sets {
		value := "NULL"
		if !set.Null {
			var err error
			value, err = b.assigned(set.Column, set.Stored())
			if err != nil {
				err = fmt.Errorf("set %s: %w", set.Column, err)
				return nil, err
			}
		}
		b.assign(set.Column, value)
		if !predicate {
			continue
		}
		write := columnWrite{expr: value, t: core.TypeInfo{Type: core.FieldTypeTimestamp}}
		changed, err := changedSQL(b.dialect, b.dialect.QuoteIdent(set.Column), write)
		if err != nil {
			err = fmt.Errorf("set %s: change predicate: %w", set.Column, err)
			return nil, err
		}
		changes = append(changes, changed)
	}
	return changes, nil
}

// stamp is the expression s stamps its column with: its SQL; its time,
// canonical text, which SQLite compares as text and pgx binds to
// timestamptz, bound as the column takes it; or, for a monotonic stamp,
// the later of that time and the stored stamp plus its step
// (sqlwrite.Dialect.MonotonicStamp).
func (b *setBuilder) stamp(s patchplan.Stamp) (string, error) {
	if s.SQL != "" {
		return s.SQL, nil
	}
	bound, err := b.assigned(s.Column, corevalue.FormatTimestamp(s.At))
	if err != nil {
		return "", err
	}
	if s.Step == 0 {
		return bound, nil
	}
	column := b.dialect.QuoteIdent(s.Column)
	stamped, err := b.dialect.MonotonicStamp(column, bound, s.Step)
	if err != nil {
		return "", err
	}
	return stamped, nil
}

// assigned binds v, the value column is written whole, as the column takes
// it (sqlwrite.Dialect.AssignedParam).
func (b *setBuilder) assigned(column string, v any) (string, error) {
	ph := b.bind(v)
	typed, err := b.dialect.AssignedParam(b.table, column, ph)
	if err != nil {
		return "", err
	}
	return typed, nil
}

// mergeOrWhole is merged, the merge of ch into its column, where the column
// holds an object, and ch's merged object written whole (patchplan.Column.Whole)
// where it holds none, such as NULL: one document, assigned as any merge's
// is (sqlwrite.Dialect.AssignedDocument), its whole branch the object's
// stored JSON text read as a document.
func (b *setBuilder) mergeOrWhole(ch *patchplan.Column, merged columnWrite) (columnWrite, error) {
	op := ch.First
	stored, err := ch.Whole.Stored()
	if err != nil {
		err = patchplan.StorageError(op.Path, err)
		return columnWrite{}, err
	}
	text, isText := stored.(string)
	if !isText {
		storedType := gowalker.TypeText(reflect.TypeOf(stored))
		err = fmt.Errorf("patch: column %s: the merged document is stored as %s, not JSON text", ch.Name, storedType)
		return columnWrite{}, err
	}
	whole, err := b.dialect.MemberDocument(b.bind(text))
	if err != nil {
		err = dialectError(op.Op, op.Path, err)
		return columnWrite{}, err
	}
	column, err := b.dialect.MemberDocument(b.dialect.QuoteIdent(ch.Name))
	if err != nil {
		err = dialectError(op.Op, op.Path, err)
		return columnWrite{}, err
	}
	isObject, err := b.dialect.IsObject(column, nil, b.bind)
	if err != nil {
		err = dialectError(op.Op, op.Path, err)
		return columnWrite{}, err
	}
	document := "(CASE WHEN " + isObject + " THEN " + merged.expr + " ELSE " + whole + " END)"
	mergeOrWhole := columnWrite{expr: document, members: true}
	return mergeOrWhole, nil
}

// dropEmpty is doc, the document ch's merge or member writes build, without
// each member ch may leave empty (patchplan.Column.Drops) that it does
// (sqlwrite.Dialect.DropEmptyMember).
func (b *setBuilder) dropEmpty(ch *patchplan.Column, doc string) (string, error) {
	for _, member := range ch.Drops {
		var err error
		doc, err = b.dialect.DropEmptyMember(doc, member, b.bind)
		if err != nil {
			err = dialectError("document", patchplan.FieldPath(ch.First.Path), err)
			return "", err
		}
	}
	return doc, nil
}

// columnWrite is what one column's operations fold to: the expression of
// its new value, which the SET clause assigns (a document or array written
// in place through sqlwrite.Dialect.AssignedDocument), and what the change
// predicate compares the column with it as.
type columnWrite struct {
	expr string
	// t is the type of a column written whole, which it is compared as
	// (sqlwrite.Dialect.ChangedCondition). members marks a document
	// whose members are written over the stored one, by a merge or member
	// operations: quarry's document, whatever type wrote the one stored, and
	// compared as such (sqlwrite.Dialect.ChangedDocumentCondition).
	t       core.TypeInfo
	members bool
}

// columnExpr renders one column's change as the SQL expression of its new
// value: a value bound as its path declares it, or NULL; a merge into,
// appends to or member writes over the stored column.
func (b *setBuilder) columnExpr(ch *patchplan.Column) (columnWrite, error) {
	col := b.dialect.QuoteIdent(ch.Name)
	switch ch.Kind {
	case patchplan.KindMerge:
		op := ch.First
		expr, err := b.dialect.MergePatch(col, ch.Merge, ch.Wholes, b.bind)
		if err != nil {
			err = dialectError(op.Op, op.Path, err)
			return columnWrite{}, err
		}
		expr, err = b.dropEmpty(ch, expr)
		if err != nil {
			return columnWrite{}, err
		}
		merged := columnWrite{expr: expr, members: true}
		if ch.Whole == nil {
			return merged, nil
		}
		merged, err = b.mergeOrWhole(ch, merged)
		return merged, err
	case patchplan.KindAppend:
		expr := col
		elem := core.TypeInfo{Type: ch.Type.Elem, NumberKind: ch.Type.NumberKind}
		for _, op := range ch.Appends {
			var err error
			expr, err = b.dialect.ArrayAppend(b.table, ch.Name, expr, op.Element, elem, b.bind)
			if errors.Is(err, corevalue.ErrIntegerBeyondStorage) {
				err = patchplan.StorageError(op.Path, err)
				return columnWrite{}, err
			}
			if err != nil {
				err = dialectError(op.Op, op.Path, err)
				return columnWrite{}, err
			}
		}
		appended := columnWrite{expr: expr, t: ch.Type}
		return appended, nil
	case patchplan.KindMembers:
		doc, err := b.dialect.MemberDocument(col)
		if err != nil {
			err = dialectError("document", patchplan.FieldPath(ch.First.Path), err)
			return columnWrite{}, err
		}
		for _, e := range ch.Edits {
			if e.Remove {
				doc, err = b.dialect.RemoveMember(doc, e.Member, b.bind)
			} else {
				doc, err = b.dialect.SetMember(doc, e.Member, e.Value, b.bind)
			}
			if err != nil {
				err = dialectError(e.Op, e.Path, err)
				return columnWrite{}, err
			}
		}
		doc, err = b.dropEmpty(ch, doc)
		if err != nil {
			return columnWrite{}, err
		}
		members := columnWrite{expr: doc, members: true}
		return members, nil
	}
	if ch.Value == nil {
		cleared := columnWrite{expr: "NULL", t: ch.Type}
		return cleared, nil
	}
	val, err := b.dialect.AssignedValue(b.table, ch.Name, ch.Value, ch.Type)
	if err != nil {
		err = patchplan.StorageError(ch.Base.Path, err)
		return columnWrite{}, err
	}
	expr, err := b.assigned(ch.Name, val)
	if err != nil {
		err = dialectError("write", ch.Base.Path, err)
		return columnWrite{}, err
	}
	bound := columnWrite{expr: expr, t: ch.Type}
	return bound, nil
}
