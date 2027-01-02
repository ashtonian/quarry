package sqlplan

import (
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// replace adds the pairs update, of the row with key, replaces.
func (b *Batch) replace(key core.Key, update *patch.ComposedPatch) {
	ops := update.RelationOps()
	if len(ops) == 0 {
		return
	}
	for _, op := range ops {
		at := slices.IndexFunc(b.pairs, func(p patch.RelationPairs) bool {
			same := p.Field == op.Field
			return same
		})
		if at < 0 {
			at = len(b.pairs)
			b.pairs = append(b.pairs, patch.RelationPairs{Field: op.Field, Schema: op.Schema})
		}
		b.pairs[at].Owners = append(b.pairs[at].Owners, key)
		b.pairs[at].Targets = append(b.pairs[at].Targets, op.Values)
	}
	b.related = append(b.related, key)
	if b.touch != nil {
		return
	}
	// The batch stamps and counts every row alike.
	touch := update.Touch()
	if touch.Assigns() {
		b.touch = touch
	}
}

// ReplacesPairs reports whether a row of the batch replaces a relation's pairs.
func (b *Batch) ReplacesPairs() bool {
	replaces := len(b.pairs) > 0
	return replaces
}

// Touches reports whether a row whose pairs the batch moves, and whose columns it
// did not write, takes a statement of its own (TouchBatch).
func (b *Batch) Touches() bool {
	touches := b.touch != nil
	return touches
}

// RelatedBatch are a batch's statements after those that read its rows.
type RelatedBatch struct {
	// Owners are the batch's, in order.
	Owners []Statement
	// Relations replace the rows' pairs, each statement returning the owner of
	// every pair it changes.
	Relations []RelationStatement
	// Handed reports that they all run in one batch, each handing on what those
	// after it need (filtersql.HandedKeys). Touch is nil otherwise, and
	// TouchBatch is given the keys of the rows that moved.
	Handed bool
	Touch  *Statement
	// Reread reads the rows that replace pairs again, for a resource with computed
	// columns.
	Reread *Statement
}

// RelateBatch is batch, req's, with the statements that replace its rows' pairs.
func RelateBatch(untyped filtersql.Dialect, req backend.UpdateBatchRequest, batch *Batch) (RelatedBatch, error) {
	related := RelatedBatch{Owners: make([]Statement, len(batch.Owners))}
	for i, owner := range batch.Owners {
		related.Owners[i] = owner.Statement
	}
	if !batch.ReplacesPairs() {
		return related, nil
	}
	res := req.Resource
	keys, d, hands, err := handedKeys(untyped, req.Catalog, res)
	if err != nil {
		return RelatedBatch{}, err
	}
	for _, pairs := range batch.pairs {
		opts := relationOptions(d, res, req.Relations, pairs.Field, pairs.Schema)
		opts.ReturnOwners = true
		rendered, err := patchsql.RenderRelationReplacePairs(pairs, d, opts)
		if err != nil {
			err = fmt.Errorf("quarry: %s: relation %q: %w", res.Table, pairs.Field, err)
			return RelatedBatch{}, err
		}
		for _, stmt := range rendered {
			related.Relations = append(related.Relations, RelationStatement{Relation: pairs.Schema, Statement: Statement(stmt)})
		}
		if hands {
			_, hands = keys.OwnersOf(res.Schema.Fields[pairs.Field], false)
		}
	}
	if res.Computed {
		reread, err := rereadStatement(d, res, req.Relations.Tenant).For(batch.related)
		if err != nil {
			err = fmt.Errorf("quarry: %s: reread: %w", res.Table, err)
			return RelatedBatch{}, err
		}
		related.Reread = &reread
	}
	if hands {
		err = related.hand(d, req, batch, keys)
		if err != nil {
			return RelatedBatch{}, err
		}
	}
	return related, nil
}

// hand has the statements of r hand on the keys of the rows they write and of those
// whose pairs they move, which its Touch reads.
func (r *RelatedBatch) hand(d filtersql.Dialect, req backend.UpdateBatchRequest, batch *Batch, keys *filtersql.HandedKeys) error {
	r.Handed = true
	if batch.touch == nil {
		return nil
	}
	res := req.Resource
	written, moved := keys.Named(writtenKeys), keys.Named(movedKeys)
	var unwritten string
	for i, owner := range r.Owners {
		if i == 0 {
			unwritten = " AND NOT (" + written.Condition(res.Table) + ")"
			r.Owners[i].SQL = written.Hand(owner.SQL, res.Columns, 0)
			continue
		}
		r.Owners[i].SQL = written.Gather(owner.SQL, res.Columns)
	}
	handMoved(r.Relations, moved, res.Key)
	touches, err := touchStatement(d, res, req.Relations.Tenant, batch.touch, unwritten)
	if err != nil {
		return err
	}
	touch, err := touches.Handed(moved)
	if err != nil {
		return err
	}
	r.Touch = &touch
	return nil
}

// TouchBatch is the statement that stamps and counts the rows of batch, req's, with
// keys moved, rows whose pairs it moved and whose columns it did not write
// (Touch). Nil for none, and for a batch that stamps and counts nothing.
func TouchBatch(untyped filtersql.Dialect, req backend.UpdateBatchRequest, batch *Batch, moved []core.Key) (*Statement, error) {
	if batch.touch == nil || len(moved) == 0 {
		return nil, nil
	}
	res := req.Resource
	d, err := Typed(untyped, req.Catalog, res)
	if err != nil {
		return nil, err
	}
	touches, err := touchStatement(d, res, req.Relations.Tenant, batch.touch, "")
	if err != nil {
		return nil, err
	}
	stmt, err := touches.For(moved)
	if err != nil {
		err = fmt.Errorf("quarry: %s: touch: %w", res.Table, err)
		return nil, err
	}
	touch := &stmt
	return touch, nil
}
