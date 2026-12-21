package quarry

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"reflect"
	"slices"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
)

// Row is a row a get read (Get, GetPartial), with what its request
// includes and expands of it, as a page carries them of its items
// (filter.Page): the related keys of each relation it includes or expands,
// the relations whose keys were cut at their cap, and each expanded
// relation's rows by their keys' text (ExpandedRowsOf). It encodes as
// Item's JSON object followed by the members _relations, _truncated and
// _expanded, each only when not empty (MarshalJSONTo).
type Row[T any] struct {
	Item T
	// Relations are the related keys of each relation the request
	// includes or expands, by relation, each key by its text.
	Relations map[string][]string
	// Truncated names the relations whose keys were cut at the per-owner
	// cap (filter.WithMaxIncludePerRelation, ExpandLimit).
	Truncated []string
	// Expanded holds each expanded relation's rows, by relation and then
	// the related key's text, as Relations names them. Each row is the
	// related resource's, as it encodes under the relation's field mask.
	Expanded map[string]map[string]any
}

// GetResult is what GetMany reports: the rows the scope reaches, in the
// order of the keys that name them, each once, and the keys it reaches no
// row for, with what the request includes and expands of the rows, as a
// page carries them, by the owner's key text.
type GetResult[T any] struct {
	// Found are the rows, in the order their keys were first named.
	Found []T
	// Missing are the keys, as given and each once, that name no row the
	// scope reaches.
	Missing []Key
	// Relations, Truncated and Expanded are a page's (filter.Page), by
	// relation and then the owner's key text.
	Relations map[string]map[string][]string
	Truncated map[string][]string
	Expanded  map[string]map[string]any
}

// Get reads the row with key under scope s, exactly as a list in the same
// scope reaches it: its tenant, or its governance; live rows unless
// s.IncludeDeleted; its policy. A key the scope reaches no row for is
// ErrNotFound, whether no row has it or the scope hides it, which the
// error does not tell apart, so a caller outside the scope learns nothing
// of the row; one it reaches several rows for, as UnverifiedKey admits, is
// ErrKeyRepeated. The row carries every field (List reads every column whatever
// the mask names) and what req includes and expands of it; a nil req reads
// the row alone. A key its columns cannot hold is ErrKeyInvalid. Outside a
// transaction it reads on the provider's reader when it was opened with
// one, unless the get asks for the writer (Primary).
func (r *Resource[T]) Get(ctx context.Context, req *GetRequest, key Key, s Scope, opts ...GetOption) (Row[T], error) {
	c := engine.Of(r).Core
	read, err := c.Get(ctx, (*engine.GetRequest)(req), []Key{key}, engine.Scope(s), opts, false)
	if err != nil {
		return Row[T]{}, err
	}
	items := engine.PageItems[T](read.Page)
	row, err := oneRow(c.Table, read, items)
	return row, err
}

// GetPartial reads the row as Get does under the request's field mask
// (GetRequest.Fields), selecting only the columns of the fields it names
// and the key's, as ListPartial does: the item carries those fields alone
// (Partial). Without a mask it reads every column, and the item carries
// every field.
func (r *Resource[T]) GetPartial(ctx context.Context, req *GetRequest, key Key, s Scope, opts ...GetOption) (Row[Partial[T]], error) {
	c := engine.Of(r).Core
	read, err := c.Get(ctx, (*engine.GetRequest)(req), []Key{key}, engine.Scope(s), opts, true)
	if err != nil {
		return Row[Partial[T]]{}, err
	}
	items := partialItems(engine.PageItems[T](read.Page), read.Mask)
	row, err := oneRow(c.Table, read, items)
	return row, err
}

// GetMany reads the rows with keys under scope s, as Get reads one, in one
// list of a filter on the keys: at most the resource's maximum page size of
// keys (PageSize), each counted once, and, for a request that expands
// relations, as many as each owner's share of the related rows a read
// expands (MaxExpandRows) holds one row for; ErrTooManyRows beyond either,
// before anything is read. A key named twice is one row's, found or
// missing once; a key several rows have fails the get with ErrKeyRepeated.
// No keys read nothing.
func (r *Resource[T]) GetMany(ctx context.Context, req *GetRequest, keys []Key, s Scope, opts ...GetOption) (GetResult[T], error) {
	read, err := engine.Of(r).Core.Get(ctx, (*engine.GetRequest)(req), keys, engine.Scope(s), opts, false)
	if err != nil {
		return GetResult[T]{}, err
	}
	found, missing := read.Split(keys)
	res := GetResult[T]{
		Found:     engine.TypedRows[T](found),
		Missing:   missing,
		Relations: read.Page.Relations,
		Truncated: read.Page.Truncated,
		Expanded:  read.Page.Expanded,
	}
	return res, nil
}

// oneRow is the row a get of one key read, items being the page's items
// as the get returns them: ErrNotFound when the page holds none.
func oneRow[I any](table string, read engine.GetRead, items []I) (Row[I], error) {
	if len(items) == 0 {
		err := fmt.Errorf("quarry: %s: key %s: %w", table, core.KeyText(read.Target.Keys[0]), ErrNotFound)
		return Row[I]{}, err
	}
	relations, truncated := read.FirstRelated()
	row := Row[I]{Item: items[0], Relations: relations, Truncated: truncated, Expanded: read.Page.Expanded}
	return row, nil
}

// An option names the reads it applies to by the interfaces it
// implements, as a write's does (WriteOption).
type (
	// ListOption configures a list: List and ListPartial.
	ListOption = engine.ListOption
	// GetOption configures a get: Get, GetPartial and GetMany.
	GetOption = engine.GetOption
	// CountOption configures a count: Count and quarryplan.Count.
	CountOption = engine.CountOption
	// ExistsOption configures an existence check: Exists.
	ExistsOption = engine.ExistsOption
	// TotalOption configures a total: a list's and a count's.
	TotalOption = engine.TotalOption
	// ReadOption configures every read: a list, a get, a count and an
	// existence check.
	ReadOption = engine.ReadOption
)

// ExactBelow counts this list's or count's estimated total exactly below
// an estimate of n, in place of the resource's EstimateThreshold: a
// server's own choice for one read, such as a larger threshold for a
// report that must be near the truth. It never comes from a request. An n
// of 0 or less answers every estimated total with the estimate.
func ExactBelow(n int64) TotalOption {
	option := engine.ExactBelow(n)
	return option
}

// ForUpdate locks the rows a get reads until the transaction the resource
// runs in ends (In), so no other transaction writes them before this one
// does: a read-modify-write reads the row with ForUpdate, decides, and
// writes in the same transaction (Provider.Transact). PostgreSQL and
// CockroachDB take the lock with SELECT … FOR UPDATE on the resource's rows
// alone, not its includes' or expansions'; SQLite's writer transaction
// already holds every other writer off. A get outside
// a transaction, whose lock would end with its statement, is
// ErrNoTransaction before anything runs.
func ForUpdate() GetOption {
	option := engine.ForUpdate()
	return option
}

// IncludeKeys reads, beside what the request includes, the related keys
// of each named relation the scope may relate, at most limit a row, as an
// include reads them: Row.Relations holds them and Row.Truncated names a
// relation cut at limit. A relation the request includes too is read once,
// at the larger cap; one it expands is read as the expansion reads it, at
// its ExpandLimit. It is for the server's own reads of a row's state, such
// as an ETag a tagger names from its memberships (quarry/exchange/rowtag),
// and reads past the request's include caps, so limit bounds what one row
// costs. It reads a relation clients may not include (Includable) as well.
// A limit below 1, or a relation CheckIncludeKeys refuses, is an error
// before anything is read.
func IncludeKeys(limit int, relations ...string) GetOption {
	option := engine.IncludeKeys(limit, relations...)
	return option
}

// OneSnapshot reads the page, its total, its facets and its includes from
// one snapshot of the database, so they describe the same rows whatever
// commits while the list reads; a get, its rows, their includes and their
// expansions; a count, its estimate and the count that may follow it.
// Outside a transaction a provider reads on one connection in a read-only
// transaction of its own: on PostgreSQL REPEATABLE READ READ
// ONLY, its BEGIN and COMMIT sent in the round trips the list takes anyway
// (an empty page that asks for includes takes one more, for the COMMIT); on
// SQLite a deferred read transaction, which takes no write lock. In a
// transaction the resource runs in (In) the read is there when the
// transaction holds one snapshot for its life — any SQLite transaction, a
// PostgreSQL one at REPEATABLE READ or SERIALIZABLE — and is refused with
// ErrSnapshotIsolation otherwise.
func OneSnapshot() ReadOption {
	option := engine.OneSnapshot()
	return option
}

// Primary reads a list, its facets, a get, a count or an existence check
// on the provider's writer, not the reader handle it was opened with
// (quarrysql.Reader, quarrypgx.Reader, quarrycrdb.Reader): a read that
// must see the caller's own last write, which a replica may not have
// applied yet. A read in a transaction (In), or on a provider without a
// reader, is the writer's already.
func Primary() ReadOption {
	option := engine.Primary()
	return option
}

// CheckIncludeKeys reports whether IncludeKeys reads the related keys of
// each of relations: a has-many or many-to-many of the resource whose
// rows it correlates on its key, the key an include groups related keys
// by. A belongs-to has no include: its related key is the row's own
// foreign key.
func (a *resourceAPI) CheckIncludeKeys(relations ...string) error {
	err := engine.Of(a).CheckIncludeKeys(relations...)
	return err
}

// List composes req under scope s, as quarryplan.List does, and reads the
// page on the provider's database: its rows, its total when the request asks
// for it, its facet counts, and the related keys of its rows for each
// relation it includes. An estimated total is the planner's estimate,
// flagged PageInfo.TotalCountEstimated, on PostgreSQL at or above the
// resource's EstimateThreshold (ExactBelow), and a count otherwise. On a SQL
// provider the page, count and facet statements are sent together, and the
// includes, which need the page's keys, after them. Each statement runs in
// its own snapshot unless the list asks for one (OneSnapshot) or the
// resource runs in a transaction that holds one (In, on PostgreSQL at
// REPEATABLE READ or stricter): ask for one when the total, facets and
// includes must describe exactly the page's rows under concurrent writes.
// Outside a transaction it reads on the provider's reader when it was opened
// with one, unless the list asks for the writer (Primary).
func (r *Resource[T]) List(ctx context.Context, req *ListRequest, s Scope, opts ...ListOption) (*filter.Page[T], error) {
	read, _, err := engine.Of(r).Core.ListRows(ctx, (*engine.ListRequest)(req), engine.Scope(s), opts, false)
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[T](read)
	return page, nil
}

// ListPartial reads the page as List does under the request's field mask
// (ListRequest.Fields), and selects only the columns its items need: the
// columns of the fields the mask names, and the ones the page reads its
// cursors and includes from, its key and its sort's columns. Each item
// says which fields it carries (Partial) and encodes as those alone: its
// item's JSON narrowed to the mask's members (ListRequest.FieldMembers).
// Without a mask it reads every
// column, and each item carries every field.
func (r *Resource[T]) ListPartial(ctx context.Context, req *ListRequest, s Scope, opts ...ListOption) (*filter.Page[Partial[T]], error) {
	read, mask, err := engine.Of(r).Core.ListRows(ctx, (*engine.ListRequest)(req), engine.Scope(s), opts, true)
	if err != nil {
		return nil, err
	}
	page := engine.TypedPage[T](read)
	partial := partialPage(page, mask)
	return partial, nil
}

// Facets composes a facets request (ParseFacets) under scope s, as
// quarryplan.Facets does, and counts the rows it matches by each facet it
// names; nil when it names none. It takes a list's options and reads where a
// list would: outside a transaction on the provider's reader when it was
// opened with one, unless it asks for the writer (Primary), so a count that
// must see the caller's own last write sees it. Its counts are one
// statement, which reads one snapshot whatever OneSnapshot asks, and carry
// no total for ExactBelow to count.
func (a *resourceAPI) Facets(ctx context.Context, req *ListRequest, s Scope, opts ...ListOption) (map[string][]filter.FacetBucket, error) {
	facets, err := engine.Of(a).Facets(ctx, (*engine.ListRequest)(req), engine.Scope(s), opts...)
	return facets, err
}

// RowCount is the size of a list's matched population (Count).
type RowCount struct {
	// N is the rows counted, at most the count's bound (TotalsUpTo, UpTo);
	// or, when Estimated, the planner's estimate of them.
	N int64
	// Estimated reports an N the database's planner estimated: a count of
	// a request for an estimated total (filter.TotalEstimated), on
	// PostgreSQL at or above the resource's EstimateThreshold (ExactBelow).
	Estimated bool
	// AtLeast reports an N the count's bound stopped at: the population
	// holds N rows or more (filter.PageInfo.TotalCountAtLeast).
	AtLeast bool
}

// UpTo bounds a count at n: it reads at most n of the rows the request
// matches, so a population of n rows or more counts n. A capacity check
// (does the scope hold n rows yet) costs at most n rows however many the
// scope holds. A bounded count is exact whatever total the request asks
// for, as an estimate would cost more than the rows it reads; an n below 1
// is an error before anything is read. It replaces the resource's
// TotalsUpTo for this count: the server's bound, which no request sets.
func UpTo(n int64) CountOption {
	option := engine.UpTo(n)
	return option
}

// Count is the number of rows a list of req under s matches: req's filter
// and search, s's tenant or governance, live rows unless s.IncludeDeleted,
// and s.Policy, as List's total counts them. It ignores req's cursor, sort,
// page size, facets, field mask, includes and expansions, and reads no row:
// it runs the statement the list's total is (quarryplan.ListPlan.Count). A
// request for an estimated total (ListRequest.Total) is estimated as List's
// is (RowCount.Estimated, ExactBelow), and any other is counted exactly, at
// most the resource's TotalsUpTo rows; UpTo bounds it in TotalsUpTo's place.
// A nil req counts every row the scope reaches. Outside a transaction it
// reads on the provider's reader when it was opened with one, unless the
// count asks for the writer (Primary).
func (a *resourceAPI) Count(ctx context.Context, req *ListRequest, s Scope, opts ...CountOption) (RowCount, error) {
	rowCount, err := engine.Of(a).Count(ctx, (*engine.ListRequest)(req), engine.Scope(s), opts...)
	converted := RowCount(rowCount)
	return converted, err
}

// Exists reports whether Get would find the row with key under s: false
// exactly where Get is ErrNotFound, whether no row has the key or the
// scope hides it, and ErrKeyInvalid and ErrTenantRequired as Get returns
// them. It reads no column but the key's and decodes no row: one
// statement selecting the key's columns. It takes no lock; a caller that must
// hold the row until its transaction commits reads it with Get and
// ForUpdate. Outside a transaction it reads on the provider's reader when
// it was opened with one, unless the check asks for the writer (Primary).
func (a *resourceAPI) Exists(ctx context.Context, key Key, s Scope, opts ...ExistsOption) (bool, error) {
	exists, err := engine.Of(a).Exists(ctx, key, engine.Scope(s), opts...)
	return exists, err
}

// ExpandedRows are the rows page expands for relation (Expandable,
// ListRequest.Expand), by their keys' text, the text page.Relations names
// them by: each U, the relation's target's row type, carrying the fields
// of the relation's field mask. Nil when the page carries no rows for the
// relation; a row of another type than U is an error.
func ExpandedRows[U, T any](page *filter.Page[T], relation string) (map[string]Partial[U], error) {
	expandedRows, err := ExpandedRowsOf[U](page.Expanded, relation)
	return expandedRows, err
}

// ExpandedRowsOf are the rows expanded holds for relation, by their keys'
// text: expanded is what a page, a get's Row or a GetResult carries of its
// expansions (Expanded). Each U is the relation's target's row type,
// carrying the fields of the relation's field mask. Nil when expanded
// holds no rows for the relation; a row of another type than U is an
// error.
func ExpandedRowsOf[U any](expanded map[string]map[string]any, relation string) (map[string]Partial[U], error) {
	rows := expanded[relation]
	if rows == nil {
		return nil, nil
	}
	out := make(map[string]Partial[U], len(rows))
	for key, row := range rows {
		p, ok := row.(*Partial[U])
		if !ok {
			err := fmt.Errorf("quarry: expanded rows of %q: row %s is %s, not %s",
				relation, key, gowalker.TypeText(reflect.TypeOf(row)), gowalker.TypeText(reflect.TypeFor[*Partial[U]]()))
			return nil, err
		}
		out[key] = *p
	}
	return out, nil
}

// Partial is an item of a page read under a field mask (ListPartial). Item
// holds the row as its selected columns hold it, and the item carries the
// fields the mask names: Has reports them, and it encodes as Item narrowed
// to their JSON members (MarshalJSONTo). A field the mask leaves out is
// absent, never a zero value the row does not hold: its column is not
// selected, so Item holds the field's zero value, which the item does not
// carry. Item also holds the
// key and the sort's columns, which the page reads its cursors and
// includes from whatever the mask names; the item carries them only when
// the mask names them. A field with no column (a relation's keys) is
// carried when the mask names it, for the service to fill. A Partial read
// without a mask carries every field.
type Partial[T any] struct {
	Item T
	mask *engine.FieldMask
}

// Has reports whether the item carries field, a name of the field mask's
// vocabulary (the field-name tag's): one the mask names, or any field when
// the page was read without a mask.
func (p Partial[T]) Has(field string) bool {
	ok := p.mask == nil || p.mask.Names[field]
	return ok
}

// Fields are the fields the item carries, as the field mask named them;
// nil for an item read without a mask, which carries every field.
func (p Partial[T]) Fields() []string {
	if p.mask == nil {
		return nil
	}
	fields := slices.Clone(p.mask.Fields)
	return fields
}

// MarshalJSONTo writes Item to enc as enc's options encode it, through its
// own methods and its members' encoders, keeping the members of that
// object the fields the item carries encode as, in the order and with the
// bytes the encoder wrote them. An item read without a mask is Item's
// encoding whole, written straight to enc. Under a mask, an Item that does
// not encode as a JSON object is an error. encoding/json's Marshal and
// Encoder call it for each item of a page, which they reach by address,
// so an unmasked page costs what the List page's encoding does; an item
// they reach by value encodes through MarshalJSON.
func (p *Partial[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if p.mask == nil {
		err := jsonv2.MarshalEncode(enc, &p.Item)
		return err
	}
	masked, err := p.mask.Members.Append(nil, &p.Item, enc.Options())
	if err != nil {
		return err
	}
	err = enc.WriteValue(masked)
	return err
}

// MarshalJSON is the item as encoding/json encodes it (MarshalJSONTo),
// for an item reached by value and an encoder that calls only
// json.Marshaler.
func (p Partial[T]) MarshalJSON() ([]byte, error) {
	data, err := jsonv2.Marshal(&p, json.DefaultOptionsV1())
	return data, err
}

// partialPage is page with each item carrying the fields of mask, every
// field when mask is nil.
func partialPage[T any](page *filter.Page[T], mask *engine.FieldMask) *filter.Page[Partial[T]] {
	items := partialItems(page.Items, mask)
	partial := engine.WithItems(page, items)
	return partial
}

// partialItems are items, each carrying the fields of mask, every field
// when mask is nil.
func partialItems[T any](items []T, mask *engine.FieldMask) []Partial[T] {
	partial := make([]Partial[T], len(items))
	for i, item := range items {
		partial[i] = Partial[T]{Item: item, mask: mask}
	}
	return partial
}

// MarshalJSONTo writes the row to enc as enc's options encode it: Item's
// encoding whole when the row carries no related keys or rows, and
// otherwise Item's JSON object, its members in the order and with the
// bytes Item's encoding wrote them, followed by _relations, _truncated and
// _expanded, each only when not empty. An Item that does not then encode as
// a JSON object is an error.
func (r *Row[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if len(r.Relations) == 0 && len(r.Truncated) == 0 && len(r.Expanded) == 0 {
		err := jsonv2.MarshalEncode(enc, &r.Item)
		return err
	}
	item, err := jsonv2.Marshal(&r.Item, enc.Options())
	if err != nil {
		return err
	}
	dec := jsontext.NewDecoder(bytes.NewReader(item))
	kind := dec.PeekKind()
	if kind != '{' {
		err = fmt.Errorf("quarry: a row carrying related keys encodes as a JSON object, and its item encodes as %v", kind)
		return err
	}
	err = engine.CopyMembers(enc, dec)
	if err != nil {
		return err
	}
	err = engine.WriteMember(enc, engine.RowRelationsMember, r.Relations, len(r.Relations))
	if err != nil {
		return err
	}
	err = engine.WriteMember(enc, engine.RowTruncatedMember, r.Truncated, len(r.Truncated))
	if err != nil {
		return err
	}
	err = engine.WriteMember(enc, engine.RowExpandedMember, r.Expanded, len(r.Expanded))
	if err != nil {
		return err
	}
	err = enc.WriteToken(jsontext.EndObject)
	return err
}

// MarshalJSON is the row as encoding/json encodes it (MarshalJSONTo), for
// a row reached by value and an encoder that calls only json.Marshaler.
func (r Row[T]) MarshalJSON() ([]byte, error) {
	data, err := jsonv2.Marshal(&r, json.DefaultOptionsV1())
	return data, err
}

// partialRowOf wraps row, a T, as the *Partial[T] an expansion reads
// under mask; Define gives it to the declaration, which reads expansions
// without T.
func partialRowOf[T any](row reflect.Value, mask *engine.FieldMask) any {
	p := &Partial[T]{mask: mask}
	reflect.ValueOf(&p.Item).Elem().Set(row)
	return p
}
