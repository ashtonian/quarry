//go:build unit

package quarryclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ashtonian/pkg/httpx"
	"github.com/ashtonian/pkg/httpx/auth"
	"github.com/ashtonian/pkg/httpx/retry"
	"github.com/ashtonian/quarry/client"
)

type device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type devicePatch struct {
	Name client.Nullable[string] `json:"name,omitzero"`
}

// recorded is one request a test server received.
type recorded struct {
	method, path, query, contentType, body string
}

// recorder answers every request with handler after recording it.
type recorder struct {
	mu       sync.Mutex
	requests []recorded
	handler  http.HandlerFunc
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.requests = append(r.requests, recorded{req.Method, req.URL.EscapedPath(), req.URL.RawQuery, req.Header.Get("Content-Type"), string(body)})
	r.mu.Unlock()
	r.handler(w, req)
}

func (r *recorder) sent() []recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	sent := append([]recorded(nil), r.requests...)
	return sent
}

// serve is a test server answering with handler and recording each request.
func serve(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{handler: handler}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	return srv, rec
}

// money writes itself as "1.23" through a method of its pointer, which
// encoding/json calls only for a value it can address.
type money struct{ Cents int64 }

func (m *money) MarshalJSON() ([]byte, error) {
	data := fmt.Appendf(nil, `"%d.%02d"`, m.Cents/100, m.Cents%100)
	return data, nil
}

func (m *money) UnmarshalJSON([]byte) error { return nil }

type pricedDevice struct {
	Price money `json:"price"`
}

// A body is given by value, and its members write themselves all the same.
func TestWrites_EncodeByTheMethodsOfTheirPointers(t *testing.T) {
	srv, rec := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":[{}],"updated":[{}]}`)
	})
	api, err := NewAPI(Config{BaseURL: srv.URL}, srv.Client())
	must(t, err)
	devices, err := NewClient[pricedDevice, pricedDevice, pricedDevice](api, "devices")
	must(t, err)
	ctx, body := t.Context(), pricedDevice{Price: money{Cents: 123}}
	_, err = devices.Create(ctx, body)
	must(t, err)
	_, err = devices.CreateMany(ctx, []pricedDevice{body})
	must(t, err)
	_, err = devices.Replace(ctx, Key{"d1"}, body)
	must(t, err)
	_, err = devices.Patch(ctx, Key{"d1"}, body)
	must(t, err)
	var sent []string
	for _, request := range rec.sent() {
		sent = append(sent, request.body)
	}
	one := `{"price":"1.23"}`
	checkDeep(t, []string{one, "[" + one + "]", one, one}, sent)
}

func TestNewAPI_RefusesAnAPIItCannotReach(t *testing.T) {
	httpClient := &http.Client{}
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"no base URL", Config{}, "not an http or https URL"},
		{"no scheme", Config{BaseURL: "api.example.com"}, "not an http or https URL"},
		{"another scheme", Config{BaseURL: "ftp://example.com"}, "not an http or https URL"},
		{"no host", Config{BaseURL: "https:///api"}, "names no host"},
		{"credentials", Config{BaseURL: "https://user:secret@example.com"}, "credentials"},
		{"a query", Config{BaseURL: "https://example.com/api?tenant=1"}, "query or fragment"},
		{"a fragment", Config{BaseURL: "https://example.com/api#top"}, "query or fragment"},
		{"a dot segment in the schema prefix", Config{BaseURL: "https://example.com", SchemaPrefix: "meta/../x"}, `".." segment`},
		{"a backslash in the schema prefix", Config{BaseURL: "https://example.com", SchemaPrefix: `meta\..\x`}, "no backslash"},
		{"a query in the schema prefix", Config{BaseURL: "https://example.com", SchemaPrefix: "meta?x"}, "query or fragment"},
		{"a control character in the schema prefix", Config{BaseURL: "https://example.com", SchemaPrefix: "meta\tx"}, `control character, and byte 4 is '\t'`},
		{"a list body method quarry does not serve", Config{BaseURL: "https://example.com", ListBodyMethod: http.MethodPut}, `"PUT" is neither POST nor QUERY`},
		{"a list body method in another case", Config{BaseURL: "https://example.com", ListBodyMethod: "query"}, `"query" is neither POST nor QUERY`},
		{"a negative body bound", Config{BaseURL: "https://example.com", MaxResponseBytes: -1}, "negative"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewAPI(tt.cfg, httpClient)
			checkErrorHas(t, err, tt.want)
			msg := err.Error()
			if strings.Contains(msg, "secret") {
				t.Errorf("error %q holds the URL's password", err)
			}
		})
	}
	_, err := NewAPI(Config{BaseURL: "https://example.com"}, nil)
	checkErrorHas(t, err, "*http.Client")
}

// max_response_bytes' default is httpx.DefaultMaxResponseBytes whether the
// loader applies the tag or code leaves the member zero. A tag cannot name
// the constant, so this holds the tag's number to it.
func TestConfig_MaxResponseBytesDefaultsToHttpxs(t *testing.T) {
	field, ok := reflect.TypeFor[Config]().FieldByName("MaxResponseBytes")
	if !ok {
		t.Fatal("Config has no MaxResponseBytes")
	}
	tagged, err := strconv.ParseInt(field.Tag.Get("default"), 10, 64)
	must(t, err, "the default tag")
	check(t, httpx.DefaultMaxResponseBytes, tagged, "the default tag")
	api, err := NewAPI(Config{BaseURL: "https://example.com"}, &http.Client{})
	must(t, err)
	check(t, httpx.DefaultMaxResponseBytes, api.maxBytes, "a Config built in code")
}

func TestNewClient_RefusesAPathNoCollectionIs(t *testing.T) {
	api, err := NewAPI(Config{BaseURL: "https://example.com/api/"}, &http.Client{})
	must(t, err)
	for path, want := range map[string]string{
		"":          "names no collection",
		"/":         "names no collection",
		"a//b":      "empty segment",
		"a/./b":     `"." segment`,
		"a/../b":    `".." segment`,
		"a?b=1":     "query or fragment",
		"a/%zz":     "invalid URL escape",
		"devices#":  "query or fragment",
		"dev\nices": `control character, and byte 3 is '\n'`,
		"a/b\x7f":   `control character, and byte 3 is '\x7f'`,
	} {
		_, err := NewClient[device, device, devicePatch](api, path)
		checkErrorHas(t, err, want)
	}
	_, err = NewClient[device, device, devicePatch](api, "devices", WithSchemaName("a/b"))
	checkErrorHas(t, err, "one path segment")
	_, err = NewClient[device, device, devicePatch](nil, "devices")
	checkErrorHas(t, err, "needs the API")
}

// The schema route is {base}/{prefix}/schemas/{name}, the name the client's
// option or its path's last segment, and the document must be that one's.
func TestClient_SchemaIsTheNamedResourcesDocument(t *testing.T) {
	var served atomic.Value
	served.Store(`{"version":2,"resource":"work_orders"}`)
	srv, rec := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		answer(http.StatusOK, jsonMediaType, served.Load().(string))(w, nil)
	})
	api := newAPI(t, srv, Config{BaseURL: "/api", SchemaPrefix: "/meta/"})
	orders := newClient[device, device, devicePatch](t, api, "tenants/t1/work-orders", WithSchemaName("work_orders"))
	doc, err := orders.Collection().Schema(t.Context())
	must(t, err)
	check(t, "work_orders", doc.Resource)
	check(t, "/api/meta/schemas/work_orders", rec.sent()[0].path)

	devices := newClient[device, device, devicePatch](t, api, "/sites/s1/devices/")
	_, err = devices.Collection().Schema(t.Context())
	refused := errorAs[*SchemaResourceError](t, err)
	checkDeep(t, SchemaResourceError{Requested: "devices", Resource: "work_orders"}, *refused)
	check(t, "/api/meta/schemas/devices", rec.sent()[1].path)

	served.Store(`{"version":3,"resource":"work_orders"}`)
	_, err = orders.Collection().Schema(t.Context())
	check(t, 3, errorAs[*client.SchemaVersionError](t, err).Version)
	check(t, http.StatusOK, errorAs[*ResponseError](t, err).Status, "a version error is an answer the call cannot read")

	served.Store(`{"version":2,"resource":"a","key":["id"]}`)
	_, err = api.Schemas(t.Context())
	checkErrorHas(t, err, "the schema list has no schemas array")
	check(t, "/api/meta/schemas", rec.sent()[3].path)
}

// schemaDocumentPath is the schema document quarry records with every
// member set, member rules among them.
const schemaDocumentPath = "../../testdata/schema_document.json"

// Collection.Schema reads the whole document quarry serves, the rules each
// section holds a typed document's members to included, and keeps every
// member of it.
func TestClient_SchemaReadsTheMemberRules(t *testing.T) {
	recorded := string(readCorpus(t, schemaDocumentPath))
	srv, _ := serve(t, answer(http.StatusOK, jsonMediaType, recorded))
	api := newAPI(t, srv, Config{BaseURL: "/api"})
	entities := newClient[device, device, devicePatch](t, api, "doc_entities")
	doc, err := entities.Collection().Schema(t.Context())
	must(t, err)
	encoded, err := json.Marshal(doc)
	must(t, err)
	checkJSON(t, recorded, string(encoded), "the document as served")
	profile := doc.Create.Fields["profile"]
	check(t, true, profile.Members["name"].Required, "a member required on create")
	checkJSON(t, `"draft"`, string(profile.Members["status"].Default), "a member's default on create")
	check(t, true, doc.Patch.Paths["/profile"].Members["home"].Required, "a member the patch section requires")
	check(t, true, doc.Patch.Paths["/pinned"].Required, "a path required on patch")
}

// A 2xx the call cannot read is a *ResponseError naming the request without
// its query, never an empty page, a patch that matched nothing or a bare
// decoding error.
func TestClient_AnAnswerThatIsNotTheCallsIsAResponseError(t *testing.T) {
	type call func(api *API) error
	list := func(api *API) error {
		_, err := newClient[device, device, devicePatch](t, api, "devices").List(t.Context(), client.ListParams[device]{Search: "pump"})
		return err
	}
	patch := func(api *API) error {
		_, err := newClient[device, device, devicePatch](t, api, "devices").Patch(t.Context(), Key{"d1"}, devicePatch{Name: client.Set("x")})
		return err
	}
	patchMany := func(api *API) error {
		_, err := newClient[device, device, devicePatch](t, api, "devices").PatchMany(t.Context(), []any{"d1"}, devicePatch{Name: client.Set("x")})
		return err
	}
	deleteMany := func(api *API) error {
		_, err := newClient[device, device, devicePatch](t, api, "devices").DeleteMany(t.Context(), []any{"d1"})
		return err
	}
	facets := func(api *API) error {
		_, err := newClient[device, device, devicePatch](t, api, "devices").Facets(t.Context(), FacetParams[device]{Facets: []string{"name"}})
		return err
	}
	cases := []struct {
		name    string
		call    call
		handler http.HandlerFunc
		reason  string
	}{
		{"an empty object for a page", list, answer(http.StatusOK, jsonMediaType, `{}`), "the page has no items array"},
		{"a page without has_next_page", list, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{}}`), "has_next_page"},
		{"a page whose items are null", list, answer(http.StatusOK, jsonMediaType, `{"items":null,"page_info":{"has_next_page":false}}`), "items array"},
		{"a page whose end cursor is a number", list, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":true,"end_cursor":7}}`), "end_cursor is not a string"},
		{"a page that is an array", list, answer(http.StatusOK, jsonMediaType, `[]`), "decoding the answer"},
		{"a 204 for a list", list, answer(http.StatusNoContent, "", ""), "the answer has no body"},
		{"a proxy's page", list, answer(http.StatusOK, "text/html", `<html>ok</html>`), `the body is not JSON (Content-Type "text/html")`},
		{"an item of another type", list, answer(http.StatusOK, jsonMediaType, `{"items":[{"id":7}],"page_info":{"has_next_page":false}}`), "decoding the answer"},
		{"an empty object for a patch", patch, answer(http.StatusOK, jsonMediaType, `{}`), "the patch answer has no updated array"},
		{"a 204 for a patch of one row", patch, answer(http.StatusNoContent, "", ""), "the answer has no body"},
		{"a patch of one row answered with failures", patch, answer(http.StatusOK, jsonMediaType, `{"failed":[{"id":"d1"}]}`), "the patch answer has no updated array"},
		{"an empty object for a batch patch", patchMany, answer(http.StatusOK, jsonMediaType, `{}`), "neither an updated array nor failed keys"},
		{"a batch patch whose updated is null", patchMany, answer(http.StatusOK, jsonMediaType, `{"updated":null,"failed":[{"id":"d1"}]}`), "neither an updated array nor failed keys"},
		{"a batch delete with no failed key", deleteMany, answer(http.StatusOK, jsonMediaType, `{"failed":[]}`), "neither a deleted array nor failed keys"},
		{"facets that are a list", facets, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false},"facets":[]}`), "the page has no facets object"},
		{"no rows without facets", facets, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false}}`), "the page has no facets object"},
		{"facets beside no page", facets, answer(http.StatusOK, jsonMediaType, `{"facets":{}}`), "the page has no items array"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := serve(t, tt.handler)
			err := tt.call(newAPI(t, srv, Config{BaseURL: "/api"}))
			unread := errorAs[*ResponseError](t, err)
			checkErrorHas(t, unread, tt.reason)
			if !strings.HasPrefix(unread.URL, srv.URL+"/api/devices") || strings.Contains(unread.URL, "?") {
				t.Errorf("the error names the URL %q, want the collection's without its query", unread.URL)
			}
		})
	}

	srv, _ := serve(t, answer(http.StatusOK, jsonMediaType, `{"items":[`+strings.Repeat(`{"id":"d1","name":"pump"},`, 20)+`{"id":"d2"}],"page_info":{"has_next_page":false}}`))
	err := list(newAPI(t, srv, Config{BaseURL: "/api", MaxResponseBytes: 64}))
	checkErrorIs(t, err, httpx.ErrResponseTooLarge)
	check(t, http.StatusOK, errorAs[*ResponseError](t, err).Status, "an answer past the bound is an answer the call cannot read")
}

// A refused request is the *client.Error its body holds; a body in no
// quarry shape, or past the bound, leaves the status alone.
func TestClient_ARefusedRequestIsItsStatusAndCode(t *testing.T) {
	srv, _ := serve(t, answer(http.StatusUnprocessableEntity, jsonMediaType, `{"code":"E2072","message":"operator $gt is not allowed on name","details":{"field":"name"}}`))
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	_, err := devices.List(t.Context(), client.ListParams[device]{Filter: client.NewOrdered[device, string]("name").Gt("a")})
	checkErrorIs(t, err, client.CodeInvalidOperator)
	check(t, http.StatusUnprocessableEntity, errorAs[*client.Error](t, err).Status)

	srv, _ = serve(t, answer(http.StatusBadGateway, "text/html", `<html>bad gateway</html>`))
	devices = newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	_, err = devices.Patch(t.Context(), Key{"d1"}, devicePatch{Name: client.Set("x")})
	refused := errorAs[*client.Error](t, err)
	check(t, http.StatusBadGateway, refused.Status)
	check(t, client.Code(""), refused.Code)

	srv, _ = serve(t, answer(http.StatusUnprocessableEntity, jsonMediaType, `{"code":"E2072","message":"`+strings.Repeat("x", 100)+`"}`))
	devices = newClient[device, device, devicePatch](t, newAPI(t, srv, Config{MaxResponseBytes: 32}), "devices")
	_, err = devices.List(t.Context(), client.ListParams[device]{})
	check(t, http.StatusUnprocessableEntity, errorAs[*client.Error](t, err).Status)
	checkErrorIs(t, err, httpx.ErrResponseTooLarge)
}

// A server whose errors are RFC 9457 problems, mapping quarry's codes as
// docs/guides/error-handling.md describes, is asked for them and keeps its codes and
// field errors; a relative problem type resolves against the URL that
// answered, without its query.
func TestClient_ARefusedRequestAnsweredWithAProblemKeepsItsCode(t *testing.T) {
	var accept atomic.Value
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		accept.Store(r.Header.Get("Accept"))
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"type":"/probs/conflict","title":"Conflict","status":409,"detail":"a row with this key exists","code":"E2093","errors":[{"pointer":"/id","detail":"a row with this key exists","code":"E2093"}]}`))
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{BaseURL: "/api"}), "devices")
	_, err := devices.Create(t.Context(), device{ID: "d1"})
	checkErrorIs(t, err, client.CodeConflict)
	refused := errorAs[*client.Error](t, err)
	check(t, http.StatusConflict, refused.Status)
	check(t, "a row with this key exists", refused.Message)
	checkDeep(t, []client.FieldError{{Pointer: "/id", Detail: "a row with this key exists", Code: client.CodeConflict}}, refused.FieldErrors)
	if refused.Problem == nil {
		t.Fatal("the problem document is not kept")
	}
	check(t, srv.URL+"/probs/conflict", refused.Problem.Type)
	check(t, jsonMediaType+", "+client.ProblemMediaType, accept.Load().(string), "the Accept field")

	// A fragment reference keeps its base's query when it resolves.
	srv, _ = serve(t, answer(http.StatusBadRequest, client.ProblemMediaType, `{"type":"#bad-search","title":"Bad Request"}`))
	devices = newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	_, err = devices.List(t.Context(), client.ListParams[device]{Search: "secret-text"})
	refused = errorAs[*client.Error](t, err)
	check(t, client.Code(srv.URL+"/devices#bad-search"), refused.Code, "the code a fragment type resolves to")
}

// A walk ends at the page without a next page, at the caller's break, or
// with a *ResponseError where the server's cursors would not advance.
func TestClient_PagesEndsAWalkItsCursorsWouldNotEnd(t *testing.T) {
	pages := map[string]string{
		"":   `{"items":[{"id":"a"}],"page_info":{"has_next_page":true,"has_prev_page":false,"end_cursor":"c1"}}`,
		"c1": `{"items":[{"id":"b"}],"page_info":{"has_next_page":true,"has_prev_page":true,"end_cursor":"c2"}}`,
		"c2": `{"items":[{"id":"c"}],"page_info":{"has_next_page":false,"has_prev_page":true}}`,
	}
	walk := func(t *testing.T, pages map[string]string) ([]string, []recorded, error) {
		srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
			answer(http.StatusOK, jsonMediaType, pages[r.URL.Query().Get("cursor")])(w, r)
		})
		var ids []string
		for page, err := range newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices").Pages(t.Context(), client.ListParams[device]{PageSize: 1}) {
			if err != nil {
				sent := rec.sent()
				return ids, sent, err
			}
			for _, d := range page.Items {
				ids = append(ids, d.ID)
			}
		}
		sent := rec.sent()
		return ids, sent, nil
	}

	ids, _, err := walk(t, pages)
	must(t, err)
	checkDeep(t, []string{"a", "b", "c"}, ids)

	repeated := map[string]string{"": pages[""], "c1": `{"items":[{"id":"b"}],"page_info":{"has_next_page":true,"has_prev_page":true,"end_cursor":"c1"}}`}
	ids, sent, err := walk(t, repeated)
	checkErrorHas(t, errorAs[*ResponseError](t, err), "repeats the cursor")
	checkDeep(t, []string{"a", "b"}, ids)
	check(t, 2, len(sent))

	endless := map[string]string{"": `{"items":[],"page_info":{"has_next_page":true,"has_prev_page":false}}`}
	_, _, err = walk(t, endless)
	checkErrorHas(t, errorAs[*ResponseError](t, err), "without an end_cursor")

	srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
		answer(http.StatusOK, jsonMediaType, pages[r.URL.Query().Get("cursor")])(w, r)
	})
	walked := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices").Pages(t.Context(), client.ListParams[device]{Cursor: "c1"})
	check(t, 0, len(rec.sent()), "nothing is sent before the first iteration")
	for page, err := range walked {
		must(t, err)
		check(t, "b", page.Items[0].ID, "the walk starts at the cursor")
		break
	}
	check(t, 1, len(rec.sent()), "a break sends no further request")
}

// Each range over a walk starts again from its cursor, and walks ranged at
// once from several goroutines each read every page.
func TestClient_PagesWalksAgainEachRange(t *testing.T) {
	pages := map[string]string{
		"":   `{"items":[{"id":"a"}],"page_info":{"has_next_page":true,"has_prev_page":false,"end_cursor":"c1"}}`,
		"c1": `{"items":[{"id":"b"}],"page_info":{"has_next_page":true,"has_prev_page":true,"end_cursor":"c2"}}`,
		"c2": `{"items":[{"id":"c"}],"page_info":{"has_next_page":false,"has_prev_page":true}}`,
	}
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		answer(http.StatusOK, jsonMediaType, pages[r.URL.Query().Get("cursor")])(w, r)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	params := client.ListParams[device]{PageSize: 1}
	ids := func(walk iter.Seq2[client.Page[device], error]) ([]string, error) {
		var ids []string
		for page, err := range walk {
			if err != nil {
				return ids, err
			}
			for _, d := range page.Items {
				ids = append(ids, d.ID)
			}
		}
		return ids, nil
	}
	want := []string{"a", "b", "c"}
	again := devices.Pages(t.Context(), params)
	for i := range 2 {
		got, err := ids(again)
		must(t, err, "range", i)
		checkDeep(t, want, got, "range", i)
	}

	// A sequence no range has advanced yet, ranged from several goroutines.
	shared := devices.Pages(t.Context(), params)
	const walkers = 4
	got := make([][]string, walkers)
	errs := make([]error, walkers)
	var wg sync.WaitGroup
	for i := range walkers {
		wg.Go(func() { got[i], errs[i] = ids(shared) })
	}
	wg.Wait()
	for i := range walkers {
		must(t, errs[i], "walker", i)
		checkDeep(t, want, got[i], "walker", i)
	}
}

// A walk that starts at an offset skips it once: each later page is asked
// for by its cursor alone.
func TestClient_PagesSendsTheOffsetWithItsFirstPageAlone(t *testing.T) {
	pages := map[string]string{
		"":   `{"items":[{"id":"e"}],"page_info":{"has_next_page":true,"has_prev_page":true,"end_cursor":"c1"}}`,
		"c1": `{"items":[{"id":"f"}],"page_info":{"has_next_page":false,"has_prev_page":true}}`,
	}
	var mu sync.Mutex
	var sent []string
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.URL.Query().Get("cursor")+"@"+r.URL.Query().Get("offset"))
		mu.Unlock()
		answer(http.StatusOK, jsonMediaType, pages[r.URL.Query().Get("cursor")])(w, r)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	for _, err := range devices.Pages(t.Context(), client.ListParams[device]{Offset: 4}) {
		must(t, err)
	}
	mu.Lock()
	defer mu.Unlock()
	checkDeep(t, []string{"@4", "c1@"}, sent)
}

// What the grammar or the key cannot carry fails the call before anything
// is sent.
func TestClient_RefusesWhatItCannotSend(t *testing.T) {
	srv, rec := serve(t, answer(http.StatusOK, jsonMediaType, `{"updated":[]}`))
	api := newAPI(t, srv, Config{})
	devices := newClient[device, device, devicePatch](t, api, "devices")
	type unomitted struct {
		Name client.Nullable[string] `json:"name"`
	}
	loose := newClient[device, device, unomitted](t, api, "devices")
	ctx := t.Context()
	nan := client.Replace("/name", math.NaN())

	_, err := devices.List(ctx, client.ListParams[device]{Filter: client.Or[device]()})
	checkErrorIs(t, err, client.ErrEmptyOr, "a list's filter")
	_, err = devices.Facets(ctx, FacetParams[device]{Filter: client.Not(client.Cond[device]{}), Facets: []string{"name"}})
	checkErrorIs(t, err, client.ErrNegatedEmpty, "a facet request's filter")
	_, err = devices.Patch(ctx, Key{}, devicePatch{})
	checkErrorIs(t, err, client.ErrKeyValue, "a key of no value")
	_, err = devices.Patch(ctx, Key{".."}, devicePatch{})
	checkErrorIs(t, err, client.ErrKeyValue, "a key no path segment carries")
	_, err = loose.Patch(ctx, Key{"d1"}, unomitted{})
	checkErrorIs(t, err, client.ErrAbsentMember, "an absent member without omitzero")
	_, err = devices.PatchOps(ctx, Key{"d1"}, []client.Operation{nan})
	checkErrorIs(t, err, client.ErrOperand, "an operation's value")
	_, err = devices.PatchMany(ctx, nil, devicePatch{})
	checkErrorHas(t, err, "at least one id")
	_, err = devices.PatchManyOps(ctx, []any{"d1", ""}, nil)
	checkErrorIs(t, err, client.ErrKeyValue, "an empty id")
	_, err = devices.PatchMany(ctx, []any{[]string{"w1", "a"}}, devicePatch{})
	checkErrorIs(t, err, client.ErrKeyValue, "a key of several columns in id[]")
	err = devices.Collection().Do(ctx, "", nil, Call{}, nil)
	checkErrorHas(t, err, "names its HTTP method")
	err = devices.Collection().Do(ctx, http.MethodGet, nil, Call{Path: "x?y=1"}, nil)
	checkErrorHas(t, err, "query or fragment")
	err = devices.Collection().Do(ctx, http.MethodGet, nil, Call{Path: "x\r\ny", Query: url.Values{"search": {"secret-text"}}}, nil)
	checkErrorHas(t, err, "control character")
	msg := err.Error()
	if strings.Contains(msg, "secret-text") {
		t.Errorf("error %q holds the call's query", err)
	}
	err = devices.Collection().Do(ctx, http.MethodPost, nil, Call{Body: math.Inf(1)}, nil)
	checkErrorHas(t, err, "encoding the body")
	err = devices.Collection().Do(ctx, http.MethodGet, Key{}, Call{}, nil)
	checkErrorIs(t, err, client.ErrKeyValue, "Do with a key of no value")
	for _, name := range []string{"Accept", "content-type"} {
		err = devices.Collection().Do(ctx, http.MethodPut, Key{"d1"}, Call{Header: http.Header{name: {"text/plain"}}, Body: device{}}, nil)
		checkErrorIs(t, err, ErrCallHeader, name)
	}
	_, err = devices.Get(ctx, Key{}, client.GetParams{})
	checkErrorIs(t, err, client.ErrKeyValue, "a get's key of no value")
	_, err = devices.Replace(ctx, Key{"d1"}, device{ID: "d1"}, IfMatch(""))
	checkErrorIs(t, err, ErrNoETag, "an If-Match of no tag")
	_, err = devices.Delete(ctx, Key{"d1"}, IfMatch(`"t1"`), IfMatch(""))
	checkErrorIs(t, err, ErrNoETag, "one If-Match of no tag among several")
	_, err = devices.Restore(ctx, Key{".."})
	checkErrorIs(t, err, client.ErrKeyValue, "a restore's key no path segment carries")
	_, err = devices.CreateMany(ctx, nil)
	checkErrorHas(t, err, "at least one row")
	_, err = devices.DeleteMany(ctx, nil)
	checkErrorHas(t, err, "at least one id")
	_, err = devices.DeleteMany(ctx, []any{"d1"}, IfMatch(""))
	checkErrorIs(t, err, ErrNoETag, "a batch delete's If-Match of no tag")
	_, err = devices.PatchMany(ctx, []any{"d1"}, devicePatch{}, IfMatch(""))
	checkErrorIs(t, err, ErrNoETag, "a batch patch's If-Match of no tag")
	_, err = devices.DeleteMany(ctx, []any{[]string{"w1", "a"}})
	checkErrorIs(t, err, client.ErrKeyValue, "a key of several columns in a delete's id[]")
	check(t, 0, len(rec.sent()), "requests sent")
}

// requestPathsPath holds paths below a request's target and what each
// sends, or that it is refused before anything is sent; the TypeScript SDK
// holds its request paths to the same file.
const requestPathsPath = "../../testdata/request_paths.json"

// Every path of testdata/request_paths.json is sent below Do's target as
// the file says, or refused before anything is sent.
func TestClient_DoSendsAPathBelowItsTargetOrRefusesIt(t *testing.T) {
	var corpus struct {
		Cases []struct {
			Name    string `json:"name"`
			Path    string `json:"path"`
			Sent    string `json:"sent"`
			Refused bool   `json:"refused"`
		} `json:"cases"`
	}
	err := json.Unmarshal(readCorpus(t, requestPathsPath), &corpus)
	must(t, err)
	for _, c := range corpus.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var paths []string
			var mu sync.Mutex
			srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.EscapedPath())
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			})
			api := newAPI(t, srv, Config{BaseURL: "/v1"})
			devices := newClient[device, device, devicePatch](t, api, "devices")
			call := Call{Path: c.Path}
			belowBase := api.Do(t.Context(), http.MethodPost, call, nil)
			belowCollection := devices.Collection().Do(t.Context(), http.MethodPost, nil, call, nil)
			belowRow := devices.Collection().Do(t.Context(), http.MethodPost, Key{"d1"}, call, nil)
			sends := []struct {
				target string
				err    error
			}{
				{"/v1", belowBase},
				{"/v1/devices", belowCollection},
				{"/v1/devices/d1", belowRow},
			}
			var want []string
			for _, send := range sends {
				if c.Refused {
					if send.err == nil {
						t.Errorf("%s: path %q was sent", send.target, c.Path)
					}
					continue
				}
				must(t, send.err, send.target)
				sent := send.target
				if c.Sent != "" {
					sent += "/" + c.Sent
				}
				want = append(want, sent)
			}
			mu.Lock()
			defer mu.Unlock()
			checkDeep(t, want, paths, "paths sent")
		})
	}
}

// A call's header fields are sent beside the ones the call sets, each
// value as given.
func TestClient_DoSendsTheCallsHeader(t *testing.T) {
	var got atomic.Value
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Clone())
		w.WriteHeader(http.StatusNoContent)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	header := http.Header{"if-match": {`"t1"`}, "Prefer": {"return=minimal", "handling=strict"}}
	must(t, devices.Collection().Do(t.Context(), http.MethodPut, Key{"d1"}, Call{Header: header, Body: device{ID: "d1"}}, nil))
	sent := got.Load().(http.Header)
	checkDeep(t, []string{`"t1"`}, sent.Values("If-Match"))
	checkDeep(t, []string{"return=minimal", "handling=strict"}, sent.Values("Prefer"))
	check(t, acceptMediaTypes, sent.Get("Accept"))
	check(t, jsonMediaType, sent.Get("Content-Type"))
}

// Behind httpx's retry.Transport, a list too long for a URL is retried on a
// retryable status, by POST and by QUERY, as the GET of the same list is: it
// reads and changes nothing. A create, a write the server does not
// deduplicate, is sent once.
func TestClient_RetriesAListBodyAndNotACreate(t *testing.T) {
	for method, sent := range map[string]string{http.MethodPost: "POST /api/devices/query", httpx.MethodQuery: "QUERY /api/devices"} {
		t.Run(method, func(t *testing.T) {
			var mu sync.Mutex
			answered := map[string]bool{}
			srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				route := r.Method + " " + r.URL.Path
				first := !answered[route]
				answered[route] = true
				mu.Unlock()
				if first {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				answer(http.StatusOK, jsonMediaType, onePump)(w, r)
			})
			retrying, err := retry.New(srv.Client().Transport, retry.WithMaxAttempts(2), retry.WithBackoff(time.Millisecond, time.Millisecond, 2))
			must(t, err)
			api, err := NewAPI(Config{BaseURL: srv.URL + "/api", MaxURLLength: 1, ListBodyMethod: method}, &http.Client{Transport: retrying, Timeout: 10 * time.Second})
			must(t, err)
			devices := newClient[device, device, devicePatch](t, api, "devices")

			page, err := devices.List(t.Context(), client.ListParams[device]{Search: "pump"})
			must(t, err, "the list body, retried")
			checkDeep(t, []device{{ID: "d1", Name: "pump"}}, page.Items)
			_, err = devices.Create(t.Context(), device{ID: "d1", Name: "pump"})
			check(t, http.StatusServiceUnavailable, errorAs[*client.Error](t, err).Status, "the create, sent once")

			requests := rec.sent()
			var routes []string
			for _, r := range requests {
				routes = append(routes, r.method+" "+r.path)
			}
			checkDeep(t, []string{sent, sent, "POST /api/devices"}, routes)
			check(t, `{"search":"pump"}`, requests[0].body)
			check(t, requests[0], requests[1], "the retry sends the request again")
		})
	}
}

// onePump is a list's answer of one row and no next page.
const onePump = `{"items":[{"id":"d1","name":"pump"}],"page_info":{"has_next_page":false,"has_prev_page":false}}`

// A 401 to a QUERY refreshes the token and sends the same body again, as it
// does for every list.
func TestClient_ReplaysAQueryWithARefreshedToken(t *testing.T) {
	srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
		authorization := r.Header.Get("Authorization")
		if authorization != "Bearer fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		answer(http.StatusOK, jsonMediaType, onePump)(w, r)
	})
	refresh := func(context.Context) (string, time.Time, error) { return "fresh", time.Time{}, nil }
	tokens, err := auth.NewTokenSource("stale", time.Time{}, refresh)
	must(t, err)
	t.Cleanup(func() { must(t, tokens.Close()) })
	transport, err := auth.NewTokenTransport(srv.Client().Transport, auth.TokenBinding{URL: srv.URL, Source: tokens})
	must(t, err)
	api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1, ListBodyMethod: httpx.MethodQuery}, &http.Client{Transport: transport, Timeout: 10 * time.Second})
	must(t, err)

	page, err := newClient[device, device, devicePatch](t, api, "devices").List(t.Context(), client.ListParams[device]{Search: "pump"})
	must(t, err)
	checkDeep(t, []device{{ID: "d1", Name: "pump"}}, page.Items)
	query := recorded{httpx.MethodQuery, "/devices", "", jsonMediaType, `{"search":"pump"}`}
	checkDeep(t, []recorded{query, query}, rec.sent())
}

// A redirect sends the QUERY on with its body, whichever client the API was
// given, and a 303 reads the result it names by GET. net/http alone, before
// Go 1.28, would follow a 301 or 302 with a GET of the collection, every row
// of it.
func TestClient_FollowsAQuerysRedirect(t *testing.T) {
	built, err := httpx.NewClient()
	must(t, err)
	query := recorded{httpx.MethodQuery, "/moved/devices", "", jsonMediaType, `{"search":"pump"}`}
	for _, tt := range []struct {
		status int
		want   recorded
	}{
		{http.StatusMovedPermanently, query},
		{http.StatusFound, query},
		{http.StatusSeeOther, recorded{method: http.MethodGet, path: "/moved/devices"}},
		{http.StatusTemporaryRedirect, query},
		{http.StatusPermanentRedirect, query},
	} {
		for name, httpClient := range map[string]*http.Client{"a plain client": {Timeout: 10 * time.Second}, "httpx's client": built} {
			t.Run(strconv.Itoa(tt.status)+" through "+name, func(t *testing.T) {
				srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/devices" {
						http.Redirect(w, r, "/moved/devices", tt.status)
						return
					}
					answer(http.StatusOK, jsonMediaType, onePump)(w, r)
				})
				api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1, ListBodyMethod: httpx.MethodQuery}, httpClient)
				must(t, err)
				page, err := newClient[device, device, devicePatch](t, api, "devices").List(t.Context(), client.ListParams[device]{Search: "pump"})
				must(t, err)
				checkDeep(t, []device{{ID: "d1", Name: "pump"}}, page.Items)
				check(t, tt.want, rec.sent()[1])
			})
		}
	}
}

// A redirect that cannot carry the QUERY is an error, never another list's
// rows: one to another origin is the redirect's own status, and one the
// caller's policy let net/http turn into a GET is a *ResponseError. net/http
// turns a 301's QUERY into that GET before Go 1.28 and sends it on with its
// body from then, so what the moved collection was sent says which the call
// answers with.
func TestClient_RefusesARedirectThatLosesTheQuery(t *testing.T) {
	elsewhere, reached := serve(t, answer(http.StatusOK, jsonMediaType, onePump))
	away, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/devices", http.StatusPermanentRedirect)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, away, Config{MaxURLLength: 1, ListBodyMethod: httpx.MethodQuery}), "devices")
	_, err := devices.List(t.Context(), client.ListParams[device]{Search: "pump"})
	check(t, http.StatusPermanentRedirect, errorAs[*client.Error](t, err).Status)
	check(t, 0, len(reached.sent()), "requests to the other origin")

	srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/devices" {
			http.Redirect(w, r, "/moved/devices", http.StatusMovedPermanently)
			return
		}
		answer(http.StatusOK, jsonMediaType, onePump)(w, r)
	})
	lenient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1, ListBodyMethod: httpx.MethodQuery}, lenient)
	must(t, err)
	page, err := newClient[device, device, devicePatch](t, api, "devices").List(t.Context(), client.ListParams[device]{Search: "pump"})
	sent := rec.sent()
	check(t, 2, len(sent), "requests sent")
	moved := sent[1]
	if moved.method != httpx.MethodQuery {
		check(t, recorded{method: http.MethodGet, path: "/moved/devices"}, moved)
		checkErrorHas(t, errorAs[*ResponseError](t, err), "301", "without the QUERY's body", "httpx.CheckQueryRedirect")
		return
	}
	must(t, err)
	check(t, recorded{httpx.MethodQuery, "/moved/devices", "", jsonMediaType, `{"search":"pump"}`}, moved)
	checkDeep(t, []device{{ID: "d1", Name: "pump"}}, page.Items)
}

// The redirect that lost a QUERY is the one net/http followed with another
// method, at any point of the chain; a 303 asks for that, and a 307 or 308
// keeps the QUERY.
func TestDroppedQuery(t *testing.T) {
	query := &http.Request{Method: httpx.MethodQuery}
	// redirected is the request net/http sent with method after status
	// answered from.
	redirected := func(from *http.Request, status int, method string) *http.Request {
		answered := &http.Response{StatusCode: status, Request: from}
		next := &http.Request{Method: method, Response: answered}
		return next
	}
	afterMoved := redirected(query, http.StatusMovedPermanently, http.MethodGet)
	for name, tt := range map[string]struct {
		last *http.Request
		want int
	}{
		"no redirect":                      {query, 0},
		"a 301 followed as a GET":          {afterMoved, http.StatusMovedPermanently},
		"a 302 followed as a GET":          {redirected(query, http.StatusFound, http.MethodGet), http.StatusFound},
		"a 303 followed as a GET":          {redirected(query, http.StatusSeeOther, http.MethodGet), 0},
		"a 301 that kept the QUERY":        {redirected(query, http.StatusMovedPermanently, httpx.MethodQuery), 0},
		"a 307 that kept the QUERY":        {redirected(query, http.StatusTemporaryRedirect, httpx.MethodQuery), 0},
		"a 307 after the 301's GET":        {redirected(afterMoved, http.StatusTemporaryRedirect, http.MethodGet), http.StatusMovedPermanently},
		"a redirect that names no request": {redirected(nil, http.StatusMovedPermanently, http.MethodGet), 0},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, tt.want, droppedQuery(&http.Response{StatusCode: http.StatusOK, Request: tt.last}))
		})
	}
}

// A server or proxy that does not take QUERY is the call's error: nothing
// is sent again by another method.
func TestClient_ARefusedQueryIsNotSentAsAPOST(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		srv, rec := serve(t, answer(status, "text/html", "<html>no</html>"))
		devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{MaxURLLength: 1, ListBodyMethod: httpx.MethodQuery}), "devices")
		_, err := devices.List(t.Context(), client.ListParams[device]{})
		check(t, status, errorAs[*client.Error](t, err).Status)
		check(t, 1, len(rec.sent()), "requests sent")
	}
}

// Patches go to the row's path, or the collection's with an id[] per row:
// a merge patch as application/json, a JSON Patch document as
// application/json-patch+json.
// A number an any receives keeps the digits the server sent in every answer a
// call decodes, the rows of a caller's own route included.
func TestClient_KeepsANumbersDigits(t *testing.T) {
	type labelled struct {
		ID     string         `json:"id"`
		Labels map[string]any `json:"labels"`
	}
	const row = `{"id":"d1","labels":{"serial":9007199254740993}}`
	want := labelled{ID: "d1", Labels: map[string]any{"serial": json.Number("9007199254740993")}}
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", jsonMediaType)
		body := `{"updated":[` + row + `]}`
		switch r.URL.Path {
		case "/api/devices":
			body = `{"items":[` + row + `],"page_info":{"has_next_page":false}}`
		case "/api/devices/d1":
			if r.Method == http.MethodGet {
				body = row
			}
		case "/api/devices/d1/similar":
			body = `[` + row + `]`
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
			body = `{"code":"E2067","message":"m","details":{"limit":9007199254740993}}`
		}
		_, _ = io.WriteString(w, body)
	})
	devices := newClient[labelled, labelled, devicePatch](t, newAPI(t, srv, Config{BaseURL: "/api"}), "devices")
	ctx := t.Context()

	page, err := devices.List(ctx, client.ListParams[labelled]{})
	must(t, err)
	checkDeep(t, []labelled{want}, page.Items)
	got, err := devices.Get(ctx, Key{"d1"}, client.GetParams{})
	must(t, err)
	checkDeep(t, want, got.Item)
	replaced, err := devices.Replace(ctx, Key{"d1"}, want)
	must(t, err)
	checkDeep(t, []labelled{want}, replaced.Updated)
	var similar []labelled
	err = devices.Collection().Do(ctx, http.MethodGet, Key{"d1"}, Call{Path: "similar"}, &similar)
	must(t, err)
	checkDeep(t, []labelled{want}, similar)
	_, err = devices.Get(ctx, Key{"d2"}, client.GetParams{})
	refused, ok := errors.AsType[*client.Error](err)
	if !ok {
		t.Fatalf("got %v, want a *client.Error", err)
	}
	checkDeep(t, map[string]any{"limit": json.Number("9007199254740993")}, refused.Details)
}

func TestClient_PatchesSendTheirDocument(t *testing.T) {
	srv, rec := serve(t, answer(http.StatusOK, jsonMediaType, `{"updated":[{"id":"d1","name":"pump"}]}`))
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{BaseURL: "/api", MaxURLLength: 1}), "devices")
	ctx := t.Context()

	patched, err := devices.PatchOps(ctx, Key{"d/1"}, []client.Operation{client.Replace("/name", "pump"), client.Remove("/note")})
	must(t, err)
	checkDeep(t, []device{{ID: "d1", Name: "pump"}}, patched.Updated)
	_, err = devices.PatchManyOps(ctx, []any{"d1", 7, true}, nil)
	must(t, err)
	_, err = devices.PatchMany(ctx, []any{"a b"}, devicePatch{Name: client.Null[string]()})
	must(t, err)
	_, err = devices.Patch(ctx, Key{"w1", "a/b"}, devicePatch{Name: client.Set("pump")})
	must(t, err)

	sent := rec.sent()
	check(t, 4, len(sent))
	check(t, recorded{http.MethodPatch, "/api/devices/d%2F1", "", jsonPatchMediaType, `[{"op":"replace","path":"/name","value":"pump"},{"op":"remove","path":"/note"}]`}, sent[0])
	check(t, recorded{http.MethodPatch, "/api/devices", "id%5B%5D=d1&id%5B%5D=7&id%5B%5D=true", jsonPatchMediaType, `[]`}, sent[1], "the ids stay in the URL past MaxURLLength")
	check(t, recorded{http.MethodPatch, "/api/devices", "id%5B%5D=a+b", jsonMediaType, `{"name":null}`}, sent[2])
	check(t, recorded{http.MethodPatch, "/api/devices/w1/a%2Fb", "", jsonMediaType, `{"name":"pump"}`}, sent[3])
}

// A row's reads and writes go to its path, a batch's to the collection: a
// get with its parameters, a create's body and a batch's array, a replace
// and the If-Match tags its options name, each as given, and none without
// them. The answers' ETag and Location are read from their header.
func TestClient_RowCallsSendTheirRequests(t *testing.T) {
	var mu sync.Mutex
	var ifMatch [][]string
	srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ifMatch = append(ifMatch, r.Header.Values("If-Match"))
		mu.Unlock()
		w.Header().Set("ETag", `"t9"`)
		w.Header().Set("Location", "/api/devices/d1")
		w.Header().Set("Content-Type", jsonMediaType)
		row := `{"id":"d1","name":"pump"}`
		var body string
		switch {
		case r.Method == http.MethodGet:
			body = `{"id":"d1","name":"pump","_relations":{"tags":["red"]}}`
		case r.Method == http.MethodPost && !strings.HasSuffix(r.URL.Path, "/restore"):
			w.WriteHeader(http.StatusCreated)
			body = `{"created":[` + row + `]}`
		case r.Method == http.MethodDelete:
			body = `{"deleted":[` + row + `]}`
		default:
			body = `{"updated":[` + row + `]}`
		}
		_, _ = io.WriteString(w, body)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{BaseURL: "/api"}), "devices")
	ctx := t.Context()
	pump := device{ID: "d1", Name: "pump"}

	got, err := devices.Get(ctx, Key{"d1"}, client.GetParams{Include: []string{"tags"}, Fields: []string{"id", "name"}})
	must(t, err)
	check(t, pump, got.Item)
	checkDeep(t, map[string][]string{"tags": {"red"}}, got.Relations)
	check(t, `"t9"`, got.ETag)
	made, err := devices.Create(ctx, pump)
	must(t, err)
	checkDeep(t, []device{pump}, made.Created)
	check(t, `"t9"`, made.ETag)
	check(t, "/api/devices/d1", made.Location)
	_, err = devices.CreateMany(ctx, []device{pump, {ID: "d2"}})
	must(t, err)
	replaced, err := devices.Replace(ctx, Key{"d1"}, pump, IfMatch(`"t1"`), IfMatch(`W/"t2"`))
	must(t, err)
	check(t, `"t9"`, replaced.ETag)
	_, err = devices.Patch(ctx, Key{"d1"}, devicePatch{Name: client.Set("pump")}, IfMatch("*"))
	must(t, err)
	_, err = devices.PatchOps(ctx, Key{"d1"}, []client.Operation{client.Remove("/note")}, IfMatch(`"t3"`))
	must(t, err)
	deleted, err := devices.Delete(ctx, Key{"d1"})
	must(t, err)
	checkDeep(t, []device{pump}, deleted.Deleted)
	_, err = devices.DeleteMany(ctx, []any{"d1", 7}, IfMatch("*"))
	must(t, err)
	restored, err := devices.Restore(ctx, Key{"d1"})
	must(t, err)
	checkDeep(t, []device{pump}, restored.Updated)
	_, err = devices.PatchMany(ctx, []any{"d1"}, devicePatch{Name: client.Set("pump")}, IfMatch("*"))
	must(t, err)
	_, err = devices.PatchManyOps(ctx, []any{"d1"}, []client.Operation{client.Remove("/note")}, IfMatch("*"))
	must(t, err)

	sent := rec.sent()
	check(t, 11, len(sent))
	check(t, recorded{http.MethodGet, "/api/devices/d1", "fields=id%2Cname&include=tags", "", ""}, sent[0])
	check(t, recorded{http.MethodPost, "/api/devices", "", jsonMediaType, `{"id":"d1","name":"pump"}`}, sent[1])
	check(t, recorded{http.MethodPost, "/api/devices", "", jsonMediaType, `[{"id":"d1","name":"pump"},{"id":"d2","name":""}]`}, sent[2])
	check(t, recorded{http.MethodPut, "/api/devices/d1", "", jsonMediaType, `{"id":"d1","name":"pump"}`}, sent[3])
	check(t, recorded{http.MethodPatch, "/api/devices/d1", "", jsonMediaType, `{"name":"pump"}`}, sent[4])
	check(t, recorded{http.MethodPatch, "/api/devices/d1", "", jsonPatchMediaType, `[{"op":"remove","path":"/note"}]`}, sent[5])
	check(t, recorded{http.MethodDelete, "/api/devices/d1", "", "", ""}, sent[6])
	check(t, recorded{http.MethodDelete, "/api/devices", "id%5B%5D=d1&id%5B%5D=7", "", ""}, sent[7])
	check(t, recorded{http.MethodPost, "/api/devices/d1/restore", "", "", ""}, sent[8])
	check(t, recorded{http.MethodPatch, "/api/devices", "id%5B%5D=d1", jsonMediaType, `{"name":"pump"}`}, sent[9])
	check(t, recorded{http.MethodPatch, "/api/devices", "id%5B%5D=d1", jsonPatchMediaType, `[{"op":"remove","path":"/note"}]`}, sent[10])
	mu.Lock()
	defer mu.Unlock()
	checkDeep(t, [][]string{nil, nil, nil, {`"t1"`, `W/"t2"`}, {"*"}, {`"t3"`}, nil, {"*"}, nil, {"*"}, {"*"}}, ifMatch)
}

// Do sends the application's own routes through the same transport: below
// the base URL, the collection or a row, with the call's query and body,
// reading the answer the caller asks for.
func TestClient_DoSendsTheApplicationsRoutes(t *testing.T) {
	var status atomic.Int64
	status.Store(http.StatusCreated)
	srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
		code := int(status.Load())
		if code == http.StatusNoContent {
			w.WriteHeader(code)
			return
		}
		answer(code, jsonMediaType, `{"id":"d9","name":"lamp"}`)(w, r)
	})
	api := newAPI(t, srv, Config{BaseURL: "/api"})
	devices := newClient[device, device, devicePatch](t, api, "devices")
	ctx := t.Context()

	var created device
	must(t, devices.Collection().Do(ctx, http.MethodPost, nil, Call{Body: device{Name: "lamp"}}, &created))
	check(t, device{ID: "d9", Name: "lamp"}, created)

	status.Store(http.StatusOK)
	var got device
	must(t, devices.Collection().Do(ctx, http.MethodGet, Key{"d 9"}, Call{Query: map[string][]string{"expand": {"labels"}}}, &got))
	must(t, devices.Collection().Do(ctx, http.MethodPost, Key{"d9"}, Call{Path: "/archive/"}, nil), "a 2xx body nobody reads")

	status.Store(http.StatusNoContent)
	must(t, devices.Collection().Do(ctx, http.MethodDelete, Key{"w1", "a/b"}, Call{}, nil))
	err := devices.Collection().Do(ctx, http.MethodDelete, Key{"d9"}, Call{}, &got)
	checkErrorHas(t, errorAs[*ResponseError](t, err), "the answer has no body")
	must(t, api.Do(ctx, http.MethodGet, Call{Path: "status"}, nil))

	sent := rec.sent()
	check(t, recorded{http.MethodPost, "/api/devices", "", jsonMediaType, `{"id":"","name":"lamp"}`}, sent[0])
	check(t, recorded{http.MethodGet, "/api/devices/d%209", "expand=labels", "", ""}, sent[1])
	check(t, recorded{http.MethodPost, "/api/devices/d9/archive", "", "", ""}, sent[2])
	check(t, recorded{http.MethodDelete, "/api/devices/w1/a%2Fb", "", "", ""}, sent[3])
	check(t, recorded{http.MethodGet, "/api/status", "", "", ""}, sent[5])
}

// A call's context bounds it, and the error names the request without the
// query its filter and search travel in.
func TestClient_ACallEndsWithItsContext(t *testing.T) {
	srv, _ := serve(t, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false}}`))
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := devices.List(ctx, client.ListParams[device]{Search: "secret-text"})
	checkErrorIs(t, err, context.Canceled)
	checkErrorHas(t, err, "GET "+srv.URL+"/devices")
	msg := err.Error()
	if strings.Contains(msg, "secret-text") {
		t.Errorf("error %q holds the request's query", err)
	}
}

// A request that cannot be built fails without the query too, as one the
// transport fails does (above). Every path a call builds is refused a
// control character before this point, so no call builds this URL.
func TestAPI_ARequestThatCannotBeBuiltFailsWithoutItsQuery(t *testing.T) {
	srv, rec := serve(t, answer(http.StatusOK, jsonMediaType, `{}`))
	api := newAPI(t, srv, Config{})
	_, err := api.call(t.Context(), request{method: http.MethodGet, url: srv.URL + "/devices\x00?search=secret-text"}, nil, nil)
	checkErrorHas(t, err, "resource: GET "+srv.URL+"/devices\x00: ", "invalid control character")
	msg := err.Error()
	if strings.Contains(msg, "secret-text") {
		t.Errorf("error %q holds the request's query", err)
	}
	check(t, 0, len(rec.sent()), "requests sent")
}

// The list body a long URL becomes is the one client.ListQuery.Body
// encodes, naming what the query names, sent by the configured method: a
// POST to {collection}/query unless the configuration says QUERY, which goes
// to the collection. Facets are sent the same way, as a list for no rows.
func TestClient_ALongListIsItsBodyByTheConfiguredMethod(t *testing.T) {
	list := client.ListParams[device]{Filter: client.NewField[device, string]("id").In("a", "b"), PageSize: 10, Fields: []string{"id,name"}}
	counts := FacetParams[device]{Filter: list.Filter, Facets: []string{"name"}}
	asList := client.ListParams[device]{Filter: counts.Filter, Facets: counts.Facets, NoRows: true}
	calls := map[string]struct {
		params client.ListParams[device]
		body   string
		send   func(c *Client[device, device, devicePatch]) error
	}{
		"a list": {list, `{"filter":{"id":{"$in":["a","b"]}},"page_size":10,"fields":["id","name"]}`, func(c *Client[device, device, devicePatch]) error {
			_, err := c.List(t.Context(), list)
			return err
		}},
		"facets": {asList, `{"filter":{"id":{"$in":["a","b"]}},"facets":["name"],"page_size":0}`, func(c *Client[device, device, devicePatch]) error {
			answer, err := c.Facets(t.Context(), counts)
			checkDeep(t, []client.FacetBucket{{Key: "a", Count: 2}}, answer.Facets["name"])
			return err
		}},
	}
	methods := map[string]recorded{
		"":                {method: http.MethodPost, path: "/devices/query"},
		http.MethodPost:   {method: http.MethodPost, path: "/devices/query"},
		httpx.MethodQuery: {method: httpx.MethodQuery, path: "/devices"},
	}
	for name, call := range calls {
		for method, want := range methods {
			t.Run(name+" by "+strconv.Quote(method), func(t *testing.T) {
				srv, rec := serve(t, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false},"facets":{"name":[{"key":"a","count":2}]}}`))
				q, err := call.params.Untyped().Values()
				must(t, err)
				limit := len(srv.URL + "/devices?" + q.Encode())
				for _, bound := range []int{-1, limit, limit - 1} {
					devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{MaxURLLength: bound, ListBodyMethod: method}), "devices")
					must(t, call.send(devices))
				}
				sent := rec.sent()
				get := recorded{http.MethodGet, "/devices", q.Encode(), "", ""}
				check(t, get, sent[0], "a negative bound")
				check(t, get, sent[1], "a URL at the bound")
				body, err := call.params.Untyped().Body()
				must(t, err)
				want.contentType, want.body = jsonMediaType, string(body)
				check(t, want, sent[2], "a URL past the bound")
				checkJSON(t, call.body, sent[2].body)
			})
		}
	}
}

// A client whose Config leaves MaxURLLength out sends a list as a GET up to
// 8,000 bytes of URL and as a body past them; a negative length keeps a
// longer one a GET.
func TestClient_ListURLLengthDefaults(t *testing.T) {
	srv, rec := serve(t, answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false}}`))
	list := func(cfg Config, search string) {
		devices := newClient[device, device, devicePatch](t, newAPI(t, srv, cfg), "devices")
		_, err := devices.List(t.Context(), client.ListParams[device]{Search: search})
		must(t, err)
	}
	unsearched := len(srv.URL + "/devices?search=")
	longest := strings.Repeat("a", 8000-unsearched)
	list(Config{}, longest)
	list(Config{}, longest+"a")
	list(Config{MaxURLLength: -1}, longest+"a")
	sent := rec.sent()
	check(t, 3, len(sent))
	check(t, recorded{http.MethodGet, "/devices", "search=" + longest, "", ""}, sent[0], "a URL of 8,000 bytes")
	check(t, recorded{http.MethodPost, "/devices/query", "", jsonMediaType, `{"search":"` + longest + `a"}`}, sent[1], "a URL past them")
	check(t, recorded{http.MethodGet, "/devices", "search=" + longest + "a", "", ""}, sent[2], "a negative length")
}

type roundTrip func(*http.Request) (*http.Response, error)

func (send roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := send(r)
	return resp, err
}

// A refused request's error holds how long its answer asks to wait, a date
// measured from when the answer arrived where it has no Date.
func TestClient_ErrorHoldsRetryAfter(t *testing.T) {
	second, minute := time.Second, time.Minute
	for _, tt := range []struct {
		name       string
		retryAfter func() string
		want       *time.Duration
	}{
		{"seconds", func() string { return "1" }, &second},
		{"a date", func() string {
			at := time.Now().Add(minute).UTC()
			date := at.Format(http.TimeFormat)
			return date
		}, &minute},
		{"none", func() string { return "" }, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				aborted := roundTrip(func(r *http.Request) (*http.Response, error) {
					w := httptest.NewRecorder()
					field := tt.retryAfter()
					if field != "" {
						w.Header().Set("Retry-After", field)
					}
					answer(http.StatusServiceUnavailable, jsonMediaType, `{"code":"E2128","message":"m"}`)(w, r)
					resp := w.Result()
					return resp, nil
				})
				api, err := NewAPI(Config{BaseURL: "https://api.example.com"}, &http.Client{Transport: aborted, Timeout: time.Second})
				must(t, err)
				devices := newClient[device, device, devicePatch](t, api, "devices")
				_, err = devices.Get(t.Context(), Key{"d1"}, client.GetParams{})
				checkErrorIs(t, err, client.CodeTransactionAborted)
				refused, ok := errors.AsType[*client.Error](err)
				check(t, true, ok)
				checkDeep(t, tt.want, refused.RetryAfter)
			})
		})
	}
}

type encodedBatch struct{}

func (encodedBatch) MarshalJSON() ([]byte, error) {
	data := []byte(`[{"id":"d1"},{"id":"d2"}]`)
	return data, nil
}

func TestClient_CreateRejectsNonObjectsAndInvalidConflictOptions(t *testing.T) {
	srv, rec := serve(t, answer(http.StatusCreated, jsonMediaType, `{"created":[]}`))
	api := newAPI(t, srv, Config{})
	devices := newClient[device, any, devicePatch](t, api, "devices", WithWriteChecks())
	for _, body := range []any{[]device{{ID: "d1"}}, json.RawMessage(`[{"id":"d1"}]`), encodedBatch{}, nil, 42} {
		_, err := devices.Create(t.Context(), body)
		checkErrorHas(t, err, "object")
	}
	for _, option := range []CreateOption{OnConflict("", ""), OnConflict("", Merge), OnConflict("id", ""), OnConflict("id", "invalid")} {
		_, err := devices.Create(t.Context(), device{ID: "d1"}, option)
		checkErrorIs(t, err, ErrConflictTarget)
		_, err = devices.CreateMany(t.Context(), []any{device{ID: "d1"}}, option)
		checkErrorIs(t, err, ErrConflictTarget)
	}
	check(t, 0, len(rec.sent()))
}

func TestClient_CreateManyOneRow(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"1"`)
		w.Header().Set("Location", "/devices/d1")
		answer(http.StatusCreated, jsonMediaType, `{"created":[{"id":"d1"}]}`)(w, r)
	})
	devices := newClient[device, device, devicePatch](t, newAPI(t, srv, Config{}), "devices")
	result, err := devices.CreateMany(t.Context(), []device{{ID: "d1"}})
	must(t, err)
	check(t, `"1"`, result.ETag)
	check(t, "/devices/d1", result.Location)
}
