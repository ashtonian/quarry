//go:build unit

package client

// The checks of a write against its schema document, held to the server's
// verdicts: quarry's write corpora hold each resource's schema document
// beside bodies and patches, and what the server's parser answers each. The
// TypeScript SDK replays the same create, replace and merge patch corpora.

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

// checkedCase is a corpus case with the verdict a check is held to: the
// first refusal's code and index, and the member each refusal names.
type checkedCase struct {
	Name       string          `json:"name"`
	Input      json.RawMessage `json:"input"`
	Valid      bool            `json:"valid"`
	ErrorCode  Code            `json:"errorCode"`
	ErrorIndex *int            `json:"errorIndex"`
	ErrorPaths []string        `json:"errorPaths"`
	// ClientJudges is false for a refusal the schema document does not
	// state.
	ClientJudges *bool `json:"clientJudges"`
}

// refusalsOf are the *Errors err joins, in order.
func refusalsOf(t *testing.T, err error) []*Error {
	t.Helper()
	if err == nil {
		return nil
	}
	refused, ok := err.(*Error) //nolint:errorlint // err itself: those it joins are read below
	if ok {
		refusals := []*Error{refused}
		return refusals
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		t.Fatalf("%v is no refusal", err)
	}
	var refusals []*Error
	for _, child := range joined.Unwrap() {
		refusals = append(refusals, refusalsOf(t, child)...)
	}
	return refusals
}

func distinct(paths []string) []string {
	sorted := slices.Sorted(slices.Values(paths))
	compacted := slices.Compact(sorted)
	return compacted
}

func TestSchema_ChecksAreTheServersVerdicts(t *testing.T) {
	for _, tt := range []struct {
		path  string
		check func(t *testing.T, schema *Schema, input json.RawMessage) error
	}{
		{createConformancePath, func(_ *testing.T, schema *Schema, input json.RawMessage) error {
			err := schema.CheckCreate(input)
			return err
		}},
		{replaceConformancePath, func(_ *testing.T, schema *Schema, input json.RawMessage) error {
			err := schema.CheckReplace(input)
			return err
		}},
		{patchConformancePath, func(_ *testing.T, schema *Schema, input json.RawMessage) error {
			err := schema.CheckMergePatch(input)
			return err
		}},
		{jsonPatchConformancePath, func(t *testing.T, schema *Schema, input json.RawMessage) error {
			t.Helper()
			err := schema.CheckJSONPatch(operationsOf(t, input))
			return err
		}},
	} {
		var corpus struct {
			Schema *Schema       `json:"schema"`
			Cases  []checkedCase `json:"cases"`
		}
		decodeCorpus(t, tt.path, &corpus)
		for _, c := range corpus.Cases {
			if c.ClientJudges != nil && !*c.ClientJudges {
				continue
			}
			t.Run(tt.path[len("../testdata/"):]+"/"+c.Name, func(t *testing.T) {
				refusals := refusalsOf(t, tt.check(t, corpus.Schema, c.Input))
				check(t, c.Valid, len(refusals) == 0, "refusals ", encode(t, refusals))
				if c.Valid || len(refusals) == 0 {
					return
				}
				check(t, c.ErrorCode, refusals[0].Code)
				check(t, encode(t, c.ErrorIndex), encode(t, refusals[0].Index))
				var paths []string
				for _, refused := range refusals {
					if refused.Path != "" {
						paths = append(paths, refused.Path)
					}
				}
				check(t, encode(t, distinct(c.ErrorPaths)), encode(t, distinct(paths)))
			})
		}
	}
}

// operationsOf are the operations of a JSON Patch document, built as a
// caller builds them.
func operationsOf(t *testing.T, document json.RawMessage) []Operation {
	t.Helper()
	var sent []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		From  string          `json:"from"`
		Value json.RawMessage `json:"value"`
	}
	must(t, json.Unmarshal(document, &sent))
	operations := make([]Operation, len(sent))
	for i, operation := range sent {
		switch operation.Op {
		case patchAdd:
			operations[i] = Add(operation.Path, operation.Value)
		case patchReplace:
			operations[i] = Replace(operation.Path, operation.Value)
		case patchTest:
			operations[i] = Test(operation.Path, operation.Value)
		case patchArrayAppend:
			operations[i] = Append(operation.Path, operation.Value)
		case patchMove:
			operations[i] = Move(operation.From, operation.Path)
		case patchCopy:
			operations[i] = Copy(operation.From, operation.Path)
		case patchRemove:
			operations[i] = Remove(operation.Path)
			if operation.Value != nil {
				operations[i] = RemoveMembers(operation.Path[1:], operation.Value)
			}
		default:
			t.Fatalf("no constructor builds %q", operation.Op)
		}
	}
	return operations
}

// A refusal names the constraint it breaks and its limit, as the server's
// answer details one, and has no Status: nothing was sent.
func TestSchema_CheckNamesTheConstraint(t *testing.T) {
	schema := createSchema(t)
	err := schema.CheckCreate(confWriteCreate{ID: "w1", Name: "a", confDocuments: confDocuments{Sites: Set([]*confAddress{{City: Set("abcdefghi"), Zip: Set("01")}})}})
	refused, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("got %v, want an *Error", err)
	}
	check(t, "/sites/0/city", refused.Path)
	check(t, `{"constraint":"maxlen","limit":"8"}`, encode(t, refused.Details))
	check(t, 0, refused.Status)
	check(t, true, errors.Is(err, CodePatchValueInvalid))
}

// A fixed-size array of another length is a value its type does not take,
// so its refusal says the length the document states and details no
// constraint.
func TestSchema_CheckHoldsAFixedSizeArrayToItsLength(t *testing.T) {
	schema := createSchema(t)
	body := json.RawMessage(`{"id":"w1","name":"a","profile":{"name":"a","home":{"city":"Oslo","zip":"01"},"span":[1,2,3]}}`)
	err := schema.CheckCreate(body)
	refused, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("got %v, want an *Error", err)
	}
	check(t, "/profile/span", refused.Path)
	check(t, `invalid value for path "/profile/span": expected exactly 2 elements, got 3`, refused.Message)
	check(t, 0, len(refused.Details))
	check(t, true, errors.Is(err, CodePatchValueInvalid))
}

// What a check cannot read, it does not judge.
func TestSchema_CheckReturnsAnEncodingError(t *testing.T) {
	schema := createSchema(t)
	err := schema.CheckCreate(make(chan int))
	unsupported, ok := errors.AsType[*json.UnsupportedTypeError](err)
	check(t, true, ok, unsupported)
	err = schema.CheckJSONPatch([]Operation{Replace("/name", make(chan int))})
	check(t, true, errors.Is(err, ErrOperand), err)
}

// A document of a resource that takes no create, replace or patch refuses
// what a body of one names, as the server does.
func TestSchema_CheckOfNoSection(t *testing.T) {
	schema := &Schema{Version: SchemaVersion, Resource: "views"}
	named := map[string]any{"name": "a"}
	check(t, true, errors.Is(schema.CheckCreate(named), CodePatchFieldNotFound))
	check(t, true, errors.Is(schema.CheckReplace(named), CodePatchFieldNotFound))
	check(t, true, errors.Is(schema.CheckMergePatch(named), CodePatchFieldNotFound))
	check(t, true, errors.Is(schema.CheckJSONPatch([]Operation{Replace("/name", "a")}), CodePatchFieldNotFound))
}

func createSchema(t *testing.T) *Schema {
	t.Helper()
	var corpus struct {
		Schema *Schema `json:"schema"`
	}
	decodeCorpus(t, createConformancePath, &corpus)
	return corpus.Schema
}
