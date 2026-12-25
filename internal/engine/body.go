package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/url"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/httpjson"
	"github.com/ashtonian/quarry/internal/reqbody"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// The patch media types ParsePatchRequest reads.
const (
	// MediaTypeMergePatch is a JSON Merge Patch (RFC 7396).
	MediaTypeMergePatch = "application/merge-patch+json"
	// MediaTypeJSONPatch is a JSON Patch (RFC 6902).
	MediaTypeJSONPatch = "application/json-patch+json"
)

// requestMedia is the media type contentType, a request's Content-Type,
// names, when it is one of accepted, the types the request's body is read
// in; any other, or none, is E2123 listing them. request names the body
// in the refusal: "patch".
func requestMedia(contentType, request string, accepted ...string) (string, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err == nil && slices.Contains(accepted, media) {
		return media, nil
	}
	message := fmt.Sprintf("a %s body is %s", request, accepted[0])
	if len(accepted) > 1 {
		message = fmt.Sprintf("a %s body is one of %s", request, strings.Join(accepted, ", "))
	}
	refused := quarryerr.NewError(quarryerr.CodeUnsupportedMediaType, message, quarryerr.WithDetail(quarryerr.DetailAccept, slices.Clone(accepted)))
	return "", refused
}

// ParsePatchRequest validates a patch request.
func (a *Resource) ParsePatchRequest(contentType string, body io.Reader, opts ...PatchOption) (*patch.ParsedPatch, error) {
	r := a.Core
	media, err := requestMedia(contentType, "patch", MediaTypeMergePatch, MediaTypeJSONPatch, httpjson.MediaType)
	if err != nil {
		return nil, err
	}
	grammar := a.ParseMergePatch
	if media == MediaTypeJSONPatch {
		grammar = a.ParsePatch
	}
	data, err := r.readBody(body, r.Cfg.PatchBodyLimit(), "patch")
	if err != nil {
		return nil, err
	}
	patchRequest, err := grammar(data, opts...)
	return patchRequest, err
}

// readBody reads body up to limit bytes, which is positive (a request body
// is always bounded: ListBodyLimit, PatchBodyLimit), without reading past
// it (reqbody.Read). A body over limit is E2063; a read that fails is a
// *quarryerr.BodyReadError.
func (r *Core) readBody(body io.Reader, limit int, request string) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	data, err := reqbody.Read(body, limit)
	if errors.Is(err, reqbody.ErrTooLarge) {
		err = quarryerr.NewError(quarryerr.CodeInputTooLarge, fmt.Sprintf("%s body exceeds maximum %d bytes", request, limit))
		return nil, err
	}
	if err != nil {
		err = &quarryerr.BodyReadError{Table: r.Table, Request: request, Err: err}
		return nil, err
	}
	return data, nil
}

// ParseListBody validates a list request sent as one JSON document.
func (a *Resource) ParseListBody(body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	r := a.Core
	data, err := r.readBody(body, r.Cfg.ListBodyLimit(), "list")
	if err != nil {
		return nil, err
	}
	var members map[string]json.RawMessage
	err = r.decoder.Decode(data, &members)
	if err != nil || members == nil {
		err = quarryerr.NewError(quarryerr.CodeInvalidJSON, "a list body is one JSON object, each member named once",
			quarryerr.WithCause(err))
		return nil, err
	}
	var in ListInput
	// Sorted, so a body with several bad members reports the same one each
	// time.
	for _, name := range slices.Sorted(maps.Keys(members)) {
		err = r.listMember(&in, name, members[name])
		if err != nil {
			return nil, err
		}
	}
	listBody, err := a.ParseListInput(in, opts...)
	return listBody, err
}

// listMember decodes one member of a list body into in; null is an absent
// member.
func (r *Core) listMember(in *ListInput, name string, raw json.RawMessage) error {
	// offset is a member on every resource: one without offset paging
	// refuses a value that skips rows, as it does a ListInput's.
	if name != filter.ParamOffset && !filter.IsListParam(name) {
		err := listParamError(name, fmt.Sprintf("a list body has no member %q", name))
		return err
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	decode := func(v any, want string) error {
		err := r.decoder.Decode(raw, v)
		if err != nil {
			err = listParamError(name, fmt.Sprintf("%s must be %s", name, want))
			return err
		}
		return nil
	}
	switch name {
	case filter.ParamFilter:
		var doc map[string]json.RawMessage
		err := decode(&doc, "a filter document (an object)")
		if err != nil {
			return err
		}
		in.Filter = string(raw)
		return nil
	case filter.ParamSort:
		err := decode(&in.Sort, "a string")
		return err
	case filter.ParamCursor:
		err := decode(&in.Cursor, "a string")
		return err
	case filter.ParamSearch:
		err := decode(&in.Search, "a string")
		return err
	case filter.ParamOffset:
		var offset int64
		err := decode(&offset, "a non-negative integer")
		if err != nil {
			return err
		}
		if offset < 0 || int64(int(offset)) != offset {
			err = listParamError(name, fmt.Sprintf("offset must be a non-negative integer, got %d", offset))
			return err
		}
		in.Offset = int(offset)
		return nil
	case filter.ParamPageSize:
		var size int64
		err := decode(&size, "a positive integer, or 0 for no rows")
		if err != nil {
			return err
		}
		if size < 0 || int64(int(size)) != size {
			err = listParamError(name, fmt.Sprintf("page_size must be a positive integer, or 0 for no rows, got %d", size))
			return err
		}
		in.PageSize = int(size)
		in.NoRows = size == 0
		return nil
	case filter.ParamIncludeTotal:
		err := decode(&in.IncludeTotal, `"exact" or "estimated"`)
		return err
	case filter.ParamIncludeDeleted:
		err := decode(&in.IncludeDeleted, "a boolean")
		return err
	case filter.ParamFacets:
		err := decode(&in.Facets, "an array of field names")
		return err
	case filter.ParamInclude:
		err := decode(&in.Include, "an array of field names")
		return err
	case filter.ParamFields:
		err := decode(&in.Fields, "an array of field names")
		return err
	case filter.ParamExpand:
		err := decode(&in.Expand, "an array of field names")
		return err
	case filter.ParamGroupBy:
		err := decode(&in.GroupBy, "an array of group terms")
		return err
	case filter.ParamAggregate:
		err := decode(&in.Aggregate, "an array of field:function aggregates")
		return err
	case filter.ParamGroupSort:
		err := decode(&in.GroupSort, "an array of names")
		return err
	case filter.ParamGroupLimit:
		var limit int
		err := decode(&limit, "a positive integer")
		if err != nil {
			return err
		}
		if limit < 1 {
			err = listParamError(name, fmt.Sprintf("group_limit must be a positive integer, got %d", limit))
			return err
		}
		in.GroupLimit = limit
		return nil
	}
	relation, masks := filter.ExpandFieldsRelation(name)
	if masks {
		var fields []string
		err := decode(&fields, "an array of field names")
		if err != nil {
			return err
		}
		if in.ExpandFields == nil {
			in.ExpandFields = map[string][]string{}
		}
		in.ExpandFields[relation] = fields
	}
	return nil
}

// ParseListPost validates the POST /query compatibility transport.
func (a *Resource) ParseListPost(query url.Values, contentType string, body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	list, err := a.ParseListRequest(query, contentType, body, opts...)
	return list, err
}

// ParseListRequest validates a QUERY or POST list with ParseListBody.
func (a *Resource) ParseListRequest(query url.Values, contentType string, body io.Reader, opts ...ListParseOption) (*ListRequest, error) {
	r := a.Core
	for _, name := range slices.Sorted(maps.Keys(query)) {
		switch {
		case a.Accepts(name):
			continue
		case name == r.searchParam:
			err := listParamError(name, fmt.Sprintf("put the search in body member %q instead of query parameter %q", filter.ParamSearch, name))
			return nil, err
		}
		err := listParamError(name, fmt.Sprintf("put %q in the list body", name))
		return nil, err
	}
	_, err := requestMedia(contentType, "list", httpjson.MediaType)
	if err != nil {
		return nil, err
	}
	list, err := a.ParseListBody(body, opts...)
	return list, err
}

// Accepts reports whether the endpoint reads query parameter name itself.
func (a *Resource) Accepts(name string) bool {
	r := a.Core
	accepts := slices.Contains(r.accepted, name)
	return accepts
}
