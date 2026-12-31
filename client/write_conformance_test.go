//go:build unit

package client

// The client against quarry's create and replace corpora
// (testdata/create_conformance.json and replace_conformance.json). A
// resource client sends a create body of a struct a generated SDK declares,
// and a replace of the row type itself (quarryclient.Client.Replace), so
// every case is classified: the client's body encodes to the case's input,
// or its types cannot say it. A new corpus case fails these tests until it
// is classified.

import (
	"slices"
	"testing"
)

// confWriteCreate is the create body a generated SDK would declare for
// conf_writes: the key and the required member as values, always sent,
// and every other member a create writes absent unless set.
type confWriteCreate struct {
	ID     string               `json:"id"`
	Name   string               `json:"name"`
	Status Nullable[string]     `json:"status,omitzero"`
	Rank   Nullable[int32]      `json:"rank,omitzero"`
	Note   Nullable[string]     `json:"note,omitzero"`
	Pin    Nullable[string]     `json:"pin,omitzero"`
	Kind   Nullable[string]     `json:"kind,omitzero"`
	Tags   Nullable[[]string]   `json:"tags,omitzero"`
	Stops  Nullable[[]confLine] `json:"stops,omitzero"`
	confDocuments
}

// confWriteRow is conf_writes' row as a get answers it, which a replace
// sends whole: every member the resource stores.
type confWriteRow struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Rank   int32    `json:"rank"`
	Note   *string  `json:"note"`
	Pin    *string  `json:"pin"`
	Kind   *string  `json:"kind"`
	Secret *string  `json:"secret"`
	Seen   int64    `json:"seen"`
	Tags   []string `json:"tags"`
	// Log is append-only: a replace holds it as read, or leaves it out.
	Log   []string    `json:"log,omitempty"`
	Stops *[]confLine `json:"stops"`
}

func createBuilt() map[string]any {
	built := map[string]any{
		"required_members":                     confWriteCreate{ID: "w1", Name: "a", Rank: Set[int32](1)},
		"every_member_written":                 confWriteCreate{ID: "w1", Name: "a", Status: Set("closed"), Rank: Set[int32](9), Note: Set("n"), Kind: Set("k"), Tags: Set([]string{"t1", "t2"})},
		"null_clears_nullable":                 confWriteCreate{ID: "w1", Name: "a", Rank: Set[int32](1), Note: Null[string]()},
		"null_of_a_member_that_takes_no_clear": confWriteCreate{ID: "w1", Name: "a", Pin: Null[string]()},
		"left_out_takes_the_default":           confWriteCreate{ID: "w1", Name: "a"},
		"empty_relation":                       confWriteCreate{ID: "w1", Name: "a", Tags: Set([]string{})},
		"err_enum":                             confWriteCreate{ID: "w1", Name: "a", Status: Set("busy")},
		"err_int_max":                          confWriteCreate{ID: "w1", Name: "a", Rank: Set[int32](10)},
		"err_maxlen":                           confWriteCreate{ID: "w1", Name: "abcdefghi"},
		"batch":                                []confWriteCreate{{ID: "w1", Name: "a"}, {ID: "w2", Name: "b", Tags: Set([]string{"t1"})}},
		"batch_at_the_maximum":                 []confWriteCreate{{ID: "w1", Name: "a"}, {ID: "w2", Name: "b"}, {ID: "w3", Name: "c"}},
		"err_batch_past_the_maximum":           []confWriteCreate{{ID: "w1", Name: "a"}, {ID: "w2", Name: "b"}, {ID: "w3", Name: "c"}, {ID: "w4", Name: "d"}},
		"list_of_structs_items_bounds":         confWriteCreate{ID: "w1", Name: "a", Stops: Set([]confLine{{SKU: "a", Qty: 1}, {SKU: "b", Qty: 2}})},
		"byte_bounds":                          confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Set([]byte("abcd"))}},
		"err_byte_maxlen":                      confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Set([]byte("abcdefg"))}},
		"err_byte_maxlen_in_text_of_as_many_characters": confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Set([]byte("abcde"))}},
		"err_byte_minlen":               confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Set([]byte("a"))}},
		"err_byte_empty":                confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Set([]byte{})}},
		"byte_null":                     confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Seal: Null[[]byte]()}},
		"err_list_of_structs_items_min": confWriteCreate{ID: "w1", Name: "a", Stops: Set([]confLine{})},
		"err_list_of_structs_items_max": confWriteCreate{ID: "w1", Name: "a", Stops: Set([]confLine{{SKU: "a", Qty: 1}, {SKU: "b", Qty: 2}, {SKU: "c", Qty: 3}})},
		"fixed_array":                   confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Corner: Set([]int32{1, 2})}},
		"fixed_array_null":              confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Corner: Null[[]int32]()}},
		"err_fixed_array_short":         confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Corner: Set([]int32{1})}},
		"err_fixed_array_long":          confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Corner: Set([]int32{1, 2, 3})}},
	}
	return built
}

// createDocuments are the create corpus's cases that write a typed
// document, built as documentBuilt builds them: a batch as a slice.
func createDocuments(t *testing.T) map[string]any {
	t.Helper()
	batch := "err_batch_document_member"
	classified := append(slices.Concat(names(createBuilt()), names(createInexpressible())), batch)
	built := map[string]any{
		batch: []confWriteCreate{{ID: "w1", Name: "a"}, {ID: "w2", Name: "b", confDocuments: confDocuments{Sites: Set([]*confAddress{{Zip: Set("01")}})}}},
	}
	for name, body := range documentBuilt[confWriteCreate](t, createConformancePath, classified...) {
		built[name] = body
	}
	return built
}

func createInexpressible() map[string]string {
	inexpressible := map[string]string{
		"document_member_named_in_another_case":                  "a body names a member as its struct tags it",
		"err_document_fixed_array_named_in_another_case":         "a body names a member as its struct tags it",
		"err_document_fixed_arrays_named_in_another_case":        "a body names a member as its struct tags it",
		"err_document_members_left_out_named_in_another_case":    "a body names a member as its struct tags it",
		"err_document_member_sent_twice":                         "a body sends a member once",
		"err_document_member_sent_twice_after_a_member_left_out": "a body sends a member once",
		"err_document_member_sent_twice_before_a_constraint":     "a body sends a member once",
		"err_document_member_sent_twice_beside_a_fixed_array":    "a body sends a member once",
		"err_document_member_decimal_scale":                      "Fee's decimal text marshals as a JSON string",
		"err_document_member_type":                               "Mode is a Nullable[string]",
		"err_document_member_unknown":                            "the profile holds declared members only",
		"err_document_list_member_element_null_scalar":           "a []string holds no null",
		"err_required_left_out":                                  "Name is a string, always sent",
		"err_key_left_out":                                       "ID is a string, always sent",
		"err_required_null":                                      "Name is a string",
		"err_server_member":                                      "the create struct holds the members a create writes",
		"err_read_only_member":                                   "the create struct holds the members a create writes",
		"err_append_only_member":                                 "the create struct holds the members a create writes",
		"err_unstored_member":                                    "the create struct holds the members a create writes",
		"err_unknown_member":                                     "the create struct holds declared members only",
		"err_int_type":                                           "Rank is a Nullable[int32]",
		"byte_bounds_across_a_line_break":                        "a []byte marshals its base64 text on one line",
		"err_relation_not_a_list":                                "Tags is a Nullable[[]string]",
		"err_not_an_object":                                      "a create body is a struct",
		"err_batch_row_refused":                                  "Name is a string, always sent",
		"err_batch_element_not_an_object":                        "a batch is a slice of create structs",
	}
	return inexpressible
}

func replaceBuilt() map[string]any {
	k := "k"
	unlogged := confWriteRow{ID: "w1", Name: "a", Status: "open", Rank: 1, Kind: &k, Tags: []string{"t1"}}
	read := unlogged
	read.Log = []string{"e"}
	busy := unlogged
	busy.Status = "busy"
	ranked := unlogged
	ranked.Rank = 10
	long := unlogged
	long.Name = "abcdefghi"
	emptied := unlogged
	emptied.Stops = &[]confLine{}
	crowded := unlogged
	crowded.Stops = &[]confLine{{SKU: "a", Qty: 1}, {SKU: "b", Qty: 2}, {SKU: "c", Qty: 3}}
	built := map[string]any{
		"the_row_as_read":               read,
		"err_enum":                      busy,
		"err_int_max":                   ranked,
		"err_maxlen":                    long,
		"err_list_of_structs_items_min": emptied,
		"err_list_of_structs_items_max": crowded,
	}
	return built
}

func replaceInexpressible(t *testing.T) map[string]string {
	t.Helper()
	whole := "a replace sends the row type whole, every member a get answers"
	inexpressible := map[string]string{
		"writable_members_alone":                        whole,
		"left_out_writable_members_reset":               whole,
		"null_relation_empties_it":                      whole,
		"err_required_left_out":                         whole,
		"err_value_member_left_out":                     whole,
		"err_member_that_takes_no_clear_left_out":       whole,
		"err_unstored_member":                           "the row type holds the members the resource stores",
		"err_unknown_member":                            "the row type holds declared members only",
		"err_not_an_object":                             "a replace body is the row type",
		"fixed_array":                                   whole,
		"fixed_array_null":                              whole,
		"err_fixed_array_short":                         whole,
		"err_fixed_array_long":                          whole,
		"byte_bounds":                                   whole,
		"err_byte_maxlen":                               whole,
		"err_byte_maxlen_in_text_of_as_many_characters": whole,
		"err_byte_minlen":                               whole,
		"err_byte_empty":                                whole,
		"byte_null":                                     whole,
		"byte_bounds_across_a_line_break":               whole,
	}
	for _, c := range readCases(t, replaceConformancePath) {
		if writesDocument(c.Name) {
			inexpressible[c.Name] = whole
		}
	}
	return inexpressible
}

func TestWriteConformance_EveryCaseIsClassified(t *testing.T) {
	classify(t, createConformancePath, map[string][]string{
		"createBuilt":         names(createBuilt()),
		"createDocuments":     names(createDocuments(t)),
		"createInexpressible": names(createInexpressible()),
	})
	classify(t, replaceConformancePath, map[string][]string{
		"replaceBuilt":         names(replaceBuilt()),
		"replaceInexpressible": names(replaceInexpressible(t)),
	})
}

// A body the client builds encodes to the corpus input, so the server's
// verdict on it is the corpus's.
func TestWriteConformance_BodiesAreTheCorpusDocuments(t *testing.T) {
	for _, tt := range []struct {
		path  string
		built map[string]any
	}{
		{createConformancePath, createBuilt()},
		{createConformancePath, createDocuments(t)},
		{replaceConformancePath, replaceBuilt()},
	} {
		for _, c := range readCases(t, tt.path) {
			in, ok := tt.built[c.Name]
			if !ok {
				continue
			}
			checkJSON(t, string(c.Input), encode(t, in), c.Name)
		}
	}
}
