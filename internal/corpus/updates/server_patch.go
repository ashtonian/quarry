//go:build integration

package updates

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// serverSpec is a typed document of a serverSetting.
type serverSpec struct {
	A int64 `json:"a"`
	B int64 `json:"b"`
}

// serverSetting is a row of sp_settings: documents, typed and not, beside
// scalars a patch clears, may not clear, or only the server writes.
type serverSetting struct {
	ID       string         `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string         `json:"tenant_id" db:"tenant_id"`
	Name     string         `json:"name"      db:"name"      quarry:"filter,patch"`
	Note     *string        `json:"note"      db:"note"      quarry:"patch"`
	Kept     *string        `json:"kept"      db:"kept"      quarry:"patch"        patch_ops:"replace"`
	Spec     map[string]any `json:"spec"      db:"spec"      quarry:"patch"`
	Typed    *serverSpec    `json:"typed"     db:"typed"     quarry:"patch"        filter_ops:"$eq"`
	Secret   *string        `json:"secret"    db:"secret"    quarry:"server"`
	Tags     []string       `json:"tags"      db:"-"         quarry:"filter,patch" relation:"sp_setting_tags,setting_id,tag_id,id,tenant_id" indexed:"true"`
}

// openServerSettings seeds sp_settings with one row of t1 for each id of ids.
func openServerSettings(t *testing.T, b kit.SQLBackend, ids ...string) (*quarry.Resource[serverSetting], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	rows, tags := [][]any{}, [][]any{}
	for _, id := range ids {
		rows = append(rows, []any{id, "t1", "one", "noted", "kept", `{"a":0,"b":2,"c":{"d":1}}`, `{"a":7,"b":8}`, nil})
		tags = append(tags, []any{id, "red", "t1"})
	}
	b.Load(t, db, kit.SQLTable{Name: "sp_settings", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[string]("note"), kit.Column[string]("kept"),
		kit.Column[map[string]any]("spec"), kit.Column[map[string]any]("typed"), kit.Column[string]("secret"),
	}}, rows)
	b.Load(t, db, kit.SQLTable{Name: "sp_setting_tags", Key: []string{"setting_id", "tag_id", "tenant_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("setting_id").Required(), kit.Column[string]("tag_id").Required(), kit.Column[string]("tenant_id").Required(),
	}}, tags)
	settings, err := quarry.New[serverSetting](p, "sp_settings", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	return settings, db
}

// serverPatchWritesWholeMembers: a server's patch of a map writes each member
// it names whole, an object in place of the document its field holds where a
// merge of the same map merges into it, clears one it gives nil, and leaves
// the rest.
func serverPatchWritesWholeMembers(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		settings, db := openServerSettings(t, b, "whole", "merged", "typed", "cleared", "tagged", "untagged")
		table := settings.Table()
		stored := serverSetting{TenantID: "t1", Name: "one", Note: new("noted"), Kept: new("kept"),
			Spec: map[string]any{"a": json.Number("0"), "b": json.Number("2"), "c": map[string]any{"d": json.Number("1")}}, Typed: &serverSpec{A: 7, B: 8}}
		for _, tt := range []struct {
			id     string
			parse  func(map[string]any) (*patch.ParsedPatch, error)
			values map[string]any
			want   func(*serverSetting)
			tagged string
		}{
			{"whole", table.ServerPatchMap, map[string]any{"spec": map[string]any{"a": 1}, "secret": "s", "note": "x"}, func(s *serverSetting) {
				s.Spec, s.Secret, s.Note = map[string]any{"a": json.Number("1")}, new("s"), new("x")
			}, "red"},
			{"merged", table.ServerMergePatchMap, map[string]any{"spec": map[string]any{"a": 1}}, func(s *serverSetting) {
				s.Spec = map[string]any{"a": json.Number("1"), "b": json.Number("2"), "c": map[string]any{"d": json.Number("1")}}
			}, "red"},
			{"typed", table.ServerPatchMap, map[string]any{"typed": map[string]any{"a": 1}, "spec": map[string]any{"c": nil}}, func(s *serverSetting) {
				s.Typed, s.Spec = &serverSpec{A: 1}, map[string]any{"c": nil}
			}, "red"},
			{"cleared", table.ServerPatchMap, map[string]any{"spec": nil, "note": (*string)(nil), "typed": nil}, func(s *serverSetting) {
				// A map field clears to the empty map.
				s.Spec, s.Note, s.Typed = map[string]any{}, nil, nil
			}, "red"},
			{"tagged", table.ServerPatchMap, map[string]any{"tags": []string{"blue"}}, func(*serverSetting) {}, "blue"},
			{"untagged", table.ServerPatchMap, map[string]any{"tags": nil}, func(*serverSetting) {}, ""},
		} {
			t.Run(tt.id, func(t *testing.T) {
				parsed, err := tt.parse(tt.values)
				require.NoError(t, err)
				t1 := quarry.Scope{Tenant: "t1"}
				res, err := settings.Update(t.Context(), parsed, quarry.ByID(tt.id), t1)
				require.NoError(t, err)
				require.Len(t, res.Changed, 1)
				want := stored
				want.ID = tt.id
				tt.want(&want)
				assert.Equal(t, want, res.Changed[0])

				applied, err := settings.ApplyValidatedPatch(parsed, withSettingID(stored, tt.id))
				require.NoError(t, err)
				applied.Tags = nil
				assert.Equal(t, want, applied, "the applier agrees with the database")

				for _, tag := range []string{"red", "blue"} {
					held, parseErr := table.ParseList(url.Values{"filter": {`{"id":{"$eq":"` + tt.id + `"},"tags":{"$eq":"` + tag + `"}}`}})
					require.NoError(t, parseErr)
					page, listErr := settings.List(t.Context(), held, t1)
					require.NoError(t, listErr)
					assert.Equal(t, tag == tt.tagged, len(page.Items) == 1, tag)
				}
			})
		}
		for _, row := range b.TableRows(t, db, "sp_settings", "id", "note", "typed") {
			cleared := kit.ColumnText(t, row[0]) == "cleared"
			assert.Equal(t, cleared, row[1] == nil && row[2] == nil, "a cleared column holds NULL: %v", row)
		}
	})
}

func withSettingID(s serverSetting, id string) serverSetting {
	s.ID = id
	return s
}

// serverPatchRefusesByMember: a member a server's patch may not write is
// refused with the code a server's merge of it has, naming its path and no
// index.
func serverPatchRefusesByMember(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		settings, _ := openServerSettings(t, b, "a")
		table := settings.Table()
		for _, tt := range []struct {
			name   string
			values map[string]any
			code   quarryerr.Code
			path   string
		}{
			{"no field", map[string]any{"name": "n", "other": 1}, quarryerr.CodePatchFieldNotFound, "/other"},
			{"no write sets it", map[string]any{"tenant_id": "t2"}, quarryerr.CodePatchFieldNotFound, "/tenant_id"},
			{"another type", map[string]any{"name": 5}, quarryerr.CodePatchValueInvalid, "/name"},
			{"null in a field that holds none", map[string]any{"name": nil}, quarryerr.CodePatchValueInvalid, "/name"},
			{"null in a field that allows no remove", map[string]any{"kept": nil}, quarryerr.CodeOpNotAllowed, "/kept"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, err := table.ServerPatchMap(tt.values)
				require.ErrorIs(t, err, tt.code)
				refused, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok)
				assert.Equal(t, tt.path, refused.Path)
				assert.Nil(t, refused.Index)
				_, err = table.ServerMergePatchMap(tt.values)
				require.ErrorIs(t, err, tt.code)
			})
		}
		_, err := table.ServerPatchMap(nil)
		require.ErrorIs(t, err, quarryerr.CodeInvalidJSON)
	})
}

// keyedWrite is a write of keys that RequireAll holds to a row each.
type keyedWrite struct {
	name string
	// deleted has the write's rows stored soft-deleted.
	deleted bool
	run     func(ctx context.Context, f leaseFixture, target quarry.Target, s quarry.Scope, opts ...quarry.TargetOption) (written int, err error)
}

func keyedWrites() []keyedWrite {
	update := func(raw string) func(context.Context, leaseFixture, quarry.Target, quarry.Scope, ...quarry.TargetOption) (int, error) {
		run := func(ctx context.Context, f leaseFixture, target quarry.Target, s quarry.Scope, opts ...quarry.TargetOption) (int, error) {
			parsed, err := f.Tagged.Table().ParseMergePatch([]byte(raw))
			if err != nil {
				return 0, err
			}
			res, err := f.Tagged.Update(ctx, parsed, target, s, updatesOf(opts)...)
			written := len(res.Changed)
			return written, err
		}
		return run
	}
	deleting := func(hard ...quarry.DeleteOption) func(context.Context, leaseFixture, quarry.Target, quarry.Scope, ...quarry.TargetOption) (int, error) {
		run := func(ctx context.Context, f leaseFixture, target quarry.Target, s quarry.Scope, opts ...quarry.TargetOption) (int, error) {
			deletes := hard
			for _, opt := range opts {
				deletes = append(deletes[:len(deletes):len(deletes)], opt)
			}
			res, err := f.Plain.Delete(ctx, target, s, deletes...)
			written := len(res.Deleted)
			return written, err
		}
		return run
	}
	writes := []keyedWrite{
		{name: "update", run: update(`{"name":"renamed"}`)},
		{name: "update of memberships", run: update(`{"tags":["blue"]}`)},
		{name: "restore", deleted: true, run: func(ctx context.Context, f leaseFixture, target quarry.Target, s quarry.Scope, opts ...quarry.TargetOption) (int, error) {
			res, err := f.Plain.Restore(ctx, target, s, updatesOf(opts)...)
			written := len(res.Changed)
			return written, err
		}},
		{name: "soft delete", run: deleting()},
		{name: "hard delete", run: deleting(quarry.Hard())},
	}
	return writes
}

func updatesOf(opts []quarry.TargetOption) []quarry.UpdateOption {
	updates := make([]quarry.UpdateOption, len(opts))
	for i, opt := range opts {
		updates[i] = opt
	}
	return updates
}

// requireAllRefusesAMissingKey: under RequireAll, an update, a restore and a
// delete of keys one of which the scope reaches no row of, since none holds
// it, another tenant does or the policy hides it, is ErrNotFound naming that
// key's index, and writes nothing. Without it the same call writes the rest.
func requireAllRefusesAMissingKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		hiding := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "id", Operator: filter.OpNe, Value: "hidden"},
		}}}
		for _, w := range keyedWrites() {
			t.Run(w.name, func(t *testing.T) {
				ids := []string{"a", "b", "hidden"}
				f := openLeases(t, b, ids, nil)
				if w.deleted {
					f = openLeases(t, b, nil, ids)
				}
				before := f.states(t, b)
				for _, missing := range []string{"absent", "o1", "hidden"} {
					_, err := w.run(t.Context(), f, quarry.ByIDs("b", missing, "a"), hiding, quarry.RequireAll())
					require.ErrorIs(t, err, quarry.ErrNotFound, missing)
					require.ErrorContains(t, err, "target key 1 names no row", missing)
					_, err = w.run(t.Context(), f, quarry.ByID(missing), hiding, quarry.RequireAll())
					require.ErrorIs(t, err, quarry.ErrNotFound, missing)
					require.ErrorContains(t, err, "target key 0 names no row", missing)
				}
				assert.Equal(t, before, f.states(t, b), "a refused write writes nothing")

				written, err := w.run(t.Context(), f, quarry.ByIDs("a", "absent"), hiding)
				require.NoError(t, err)
				assert.Equal(t, 1, written, "without RequireAll the rest are written")
				written, err = w.run(t.Context(), f, quarry.ByIDs("b", "b"), hiding, quarry.RequireAll())
				require.NoError(t, err)
				assert.Equal(t, 1, written, "a key spelled twice is one row")
			})
		}
	})
}

// requireAllSendsNoStatementMore: RequireAll of one key reads nothing the
// write does not read without it. Several keys are judged on the rows their
// lock returned, before the write, so a missing one leaves them unwritten.
func requireAllSendsNoStatementMore(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, w := range keyedWrites() {
			t.Run(w.name, func(t *testing.T) {
				ids := []string{"a", "b", "c", "d"}
				f := openLeases(t, b, ids, nil)
				if w.deleted {
					f = openLeases(t, b, nil, ids)
				}
				t1 := quarry.Scope{Tenant: "t1"}
				_, err := w.run(t.Context(), f, quarry.ByID("absent"), t1)
				require.NoError(t, err)
				recorder.Take(t)

				_, err = w.run(t.Context(), f, quarry.ByID("a"), t1)
				require.NoError(t, err)
				plain := kit.StageNames(recorder.Take(t))
				_, err = w.run(t.Context(), f, quarry.ByID("b"), t1, quarry.RequireAll())
				require.NoError(t, err)
				assert.Equal(t, plain, kit.StageNames(recorder.Take(t)))

				if w.name == "hard delete" || w.name == "update of memberships" {
					return
				}
				_, err = w.run(t.Context(), f, quarry.ByIDs("c", "absent", "d"), t1, quarry.RequireAll())
				require.ErrorIs(t, err, quarry.ErrNotFound)
				assert.NotContains(t, kit.StageNames(recorder.Take(t)), "owner", "nothing is written before the keys are judged")
			})
		}
	}, kit.Observing(recorder))
}

// requireAllPassesWhatNamesNoKey: a filter's target names no key, so
// RequireAll refuses none of it, and a build of statements, which runs none,
// refuses the option.
func requireAllPassesWhatNamesNoKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a"}, nil)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		table := f.Plain.Table()
		none, err := table.ParseFilter(`{"name":{"$eq":"absent"}}`)
		require.NoError(t, err)
		renamed, err := table.ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		updated, err := f.Plain.Update(ctx, renamed, quarry.ByFilter(none), t1, quarry.RequireAll())
		require.NoError(t, err)
		assert.Empty(t, updated.Changed)
		restored, err := f.Plain.Restore(ctx, quarry.ByFilter(none), t1, quarry.RequireAll())
		require.NoError(t, err)
		assert.Empty(t, restored.Changed)

		judged := false
		judge := quarry.Judge(func(context.Context, []quarry.JudgedRow[lease]) error {
			judged = true
			return nil
		})
		_, err = f.Plain.Update(ctx, renamed, quarry.ByIDs("a", "absent"), t1, quarry.RequireAll(), judge)
		require.ErrorIs(t, err, quarry.ErrNotFound)
		assert.False(t, judged, "a refused target is not judged")

		_, updateErr := quarryplan.Update(table, renamed, quarry.ByID("a"), t1, quarry.RequireAll())
		require.ErrorIs(t, updateErr, quarryerr.ErrUnsupported)
		_, restoreErr := quarryplan.Restore(table, quarry.ByID("a"), t1, quarry.RequireAll())
		require.ErrorIs(t, restoreErr, quarryerr.ErrUnsupported)
	})
}
