//go:build integration

package relations

import (
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// sharedDoc is a document its owner may share: a UUID owner beside a text
// id, which the shares hold as UUIDs.
type sharedDoc struct {
	OwnerID uuid.UUID `json:"owner_id" db:"owner_id" quarry:"filter"`
	ID      string    `json:"id" db:"id" quarry:"filter,sort"`
}

// docLink belongs to a sharedDoc by its doc_id.
type docLink struct {
	ID    string `json:"id" db:"id" quarry:"filter,sort"`
	DocID string `json:"doc_id" db:"doc_id" quarry:"filter"`
}

// A policy tests a key's columns together against a table of shares: the
// shares (a, x) and (b, y) admit those two documents and neither (a, y) nor
// (b, x), which two memberships of a column each would. The owner is a UUID
// on both sides and the id a text beside the shares' UUIDs, a share counts
// only with the permission its array holds, and a relation that reads the
// documents under an alias admits the same ones.
func membershipOfAKey(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ownerA, ownerB := uuid.MustParse("0190a2b4-0000-7000-8000-00000000000a"), uuid.MustParse("0190a2b4-0000-7000-8000-00000000000b")
		// Each owner has an x and a y, whose ids are distinct as a key's are:
		// the shares name x of a, y of b, and by the other owner's id x of b
		// and y of a.
		const ax, ay, bx, by = "0190a2b4-0000-7000-8000-000000000001", "0190a2b4-0000-7000-8000-000000000002",
			"0190a2b4-0000-7000-8000-000000000003", "0190a2b4-0000-7000-8000-000000000004"
		b.Load(t, db, kit.SQLTable{Name: "shared_docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[uuid.UUID]("owner_id").Required(), kit.Column[string]("id"),
		}}, [][]any{{ownerA, ax}, {ownerA, ay}, {ownerB, bx}, {ownerB, by}})
		b.Load(t, db, kit.SQLTable{Name: "doc_links", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id"), kit.Column[string]("doc_id"),
		}}, [][]any{{"1", ax}, {"2", ay}, {"3", bx}, {"4", by}})
		b.Load(t, db, kit.SQLTable{Name: "doc_shares", Columns: []kit.SQLColumn{
			kit.Column[uuid.UUID]("owner_id"), kit.Column[uuid.UUID]("resource_id"), kit.Column[string]("grantee_id"), kit.Column[[]string]("permissions"),
		}}, [][]any{
			{ownerA, uuid.MustParse(ax), "g", []string{"read", "write"}},
			{ownerB, uuid.MustParse(by), "g", []string{"read"}},
			{ownerB, uuid.MustParse(ay), "g", []string{"read"}},
			{ownerA, uuid.MustParse(bx), "g", []string{"read"}},
			{ownerA, uuid.MustParse(ay), "g", []string{"write"}},
			{ownerB, uuid.MustParse(bx), "other", []string{"read"}},
		})

		shareSchema := &filter.ResourceSchema{Name: "doc_shares", Fields: map[string]*filter.FieldSchema{
			"permissions": {ExternalName: "permissions", Table: "doc_shares", Column: "permissions", DataType: core.FieldTypeArray, Elem: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpContains}},
		}}
		holds := func(permission string) *filter.ParsedFilter {
			ast, err := filter.NewFilterParser(shareSchema, nil).Parse(`{"permissions":{"$contains":["` + permission + `"]}}`)
			require.NoError(t, err)
			parsed := filter.NewParsedFilterFor(shareSchema, ast)
			return parsed
		}
		shared := func(held *filter.ParsedFilter, negate bool) *filter.PolicyConstraints {
			constraints := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{
				Fields: []string{"owner_id", "id"},
				Member: &filter.Lookup{
					Table: "doc_shares", ProjectKey: []string{"owner_id", "resource_id"}, ProjectText: true,
					Where: filter.WhereEq("grantee_id", "g"), Filter: held,
				},
				Negate: negate,
			}}}
			return constraints
		}

		docs := quarry.MustDefine[sharedDoc]("shared_docs")
		links := quarry.MustDefine[docLink]("doc_links")
		model := quarry.MustModel(quarry.Related(links, "doc", quarry.BelongsTo(docs, "doc_id", quarry.PolicyScoped(), quarry.Indexed(), quarry.Unenforced())))
		bound := quarrytest.BindModel(t, model, p)
		for _, tt := range []struct {
			name        string
			policy      *filter.PolicyConstraints
			docs, links []string
		}{
			{"every share", shared(nil, false), []string{ax, ay, by}, []string{"1", "2", "4"}},
			{"shares that hold read", shared(holds("read"), false), []string{ax, by}, []string{"1", "4"}},
			{"shares that hold write", shared(holds("write"), false), []string{ax, ay}, []string{"1", "2"}},
			{"no share that holds read", shared(holds("read"), true), []string{ay, bx}, []string{"2", "3"}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				own := quarry.Of(bound, docs)
				req, err := own.Table().ParseList(url.Values{filter.ParamSort: {"id"}})
				require.NoError(t, err)
				page := kit.ListPage(t, own, req, quarry.Scope{Policy: tt.policy})
				assert.Equal(t, tt.docs, quarrytest.ItemIDs(page.Items, func(row sharedDoc) string { return row.ID }))

				related := quarry.Of(bound, links)
				req, err = related.Table().ParseList(url.Values{filter.ParamFilter: {`{"doc":{"$is":{}}}`}, filter.ParamSort: {"id"}})
				require.NoError(t, err)
				linked := kit.ListPage(t, related, req, quarry.Scope{Related: map[string]*filter.PolicyConstraints{"shared_docs": tt.policy}})
				assert.Equal(t, tt.links, quarrytest.ItemIDs(linked.Items, func(row docLink) string { return row.ID }))
			})
		}
	})
}
