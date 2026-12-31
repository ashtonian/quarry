package quarryhttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/httpjson"
)

// Send writes res, exchange's answer to r: its header fields, then its
// status, then its body encoded in the encoding r's Accept prefers among
// JSON and the binding's codecs, JSON when it accepts none of them except
// for QUERY (406), with its Content-Type and Content-Length. A codec that
// refuses the body (an integer beyond MessagePack's 64 bits) is passed over
// for that answer, reported as ErrCodecRefused, and the encoding r prefers
// of the others, or JSON, carries it. The body is encoded before a header
// field is set or anything is written, or, JSON text already
// (exchange.JSONText) answered in JSON, written as it is, its length known.
// Header fields add to what the application set before: Vary's values join
// its own, and a Cache-Control it set is kept, since it knows what an answer
// depends on and how long it holds. A 415's accepted media types
// (exchange.Accepted) are sent with each type a codec reads as one of them
// after the route's. A problem whose details do not encode is answered
// without them, reported as ErrUnencodableDetails; any other body that does
// not encode in JSON either is answered as Fail answers a fault of the
// server (500 E2130, after the application's error handler), nothing
// written and the header as the application left it, as is an answer with
// no HTTP status (an empty Response).
func (b *Binding) Send(w http.ResponseWriter, r *http.Request, res exchange.Response) {
	err := b.send(w, r, res)
	if err == nil {
		return
	}
	// An answer that cannot be sent is the server's fault, whatever has
	// ended the request since: it is not read as a cancellation or a
	// deadline.
	ctx := context.WithoutCancel(r.Context())
	b.fail(ctx, w, r, err)
}

// send is Send, but for an answer that cannot be sent: its error comes
// back, nothing written and the header as it was.
func (b *Binding) send(w http.ResponseWriter, r *http.Request, res exchange.Response) error {
	if res.Status < 100 || res.Status > 999 {
		err := fmt.Errorf("quarryhttp: sending an answer of status %d, which HTTP has no code for", res.Status)
		return err
	}
	var body payload
	if res.Body != nil {
		var err error
		body, err = b.payload(r, res.Body)
		if err != nil {
			return err
		}
	}
	// Set once the body is encoded: the answer to an error must not carry
	// the ETag of a row the client does not receive.
	b.setHeader(w.Header(), r, res.Header)
	if res.Body == nil {
		w.WriteHeader(res.Status)
		return nil
	}
	body.setHeader(w.Header())
	w.WriteHeader(res.Status)
	err := body.write(w)
	if err != nil {
		b.reportError(r, fmt.Errorf("quarryhttp: writing %d response: %w", res.Status, err))
	}
	return nil
}

// Fail answers err, an error of r's request that no route answers, for
// Handler and for a handler an application writes around Read and Send.
// The application's error handler (WithErrorHandler) has the first word:
// its own errors, such as its scope function's, are its to answer. What
// it declines, and every such error of a binding without one, is answered
// as exchange.Failure reads it: an error quarry codes by its code, a scope
// function's exchange.Unauthenticated (401 E2139 with WWW-Authenticate) and
// exchange.Forbidden (403 E2140) among them, the
// database's verdict on the request's transaction (500 E2129, or 503
// E2128 with Retry-After), a request that was cancelled (499 E2126) or is
// past its deadline (504 E2127), a body not received whole (400 E2125),
// and 500 E2130 for the rest, each with its catalog message alone. Each
// such failure goes to the reporter under its code, with its cause.
func (b *Binding) Fail(w http.ResponseWriter, r *http.Request, err error) {
	b.fail(r.Context(), w, r, err)
}

// fail is Fail, reading why the request stopped from ctx.
func (b *Binding) fail(ctx context.Context, w http.ResponseWriter, r *http.Request, err error) {
	if b.onError != nil {
		answered := b.onError(w, r, err)
		if answered {
			return
		}
	}
	res, failure := exchange.Failure(ctx, err)
	if failure != nil {
		b.reportError(r, failure)
	}
	unsent := b.send(w, r, res)
	if unsent == nil {
		return
	}
	// The failure's own body did not encode, as under a JSON encoder that
	// refuses it: its status alone answers.
	b.reportError(r, unsent)
	w.WriteHeader(res.Status)
}

// setHeader adds the header fields of an answer to r to what the
// application set in header before.
func (b *Binding) setHeader(header http.Header, r *http.Request, sent exchange.ResponseHeader) {
	if len(b.codecs) > 0 || r.Method == "QUERY" {
		header.Add("Vary", "Accept")
	}
	sent.Accepted.Media = b.accepted(sent.Accepted.Media)
	sent.AcceptQuery = b.accepted(sent.AcceptQuery)
	for name, value := range sent.All() {
		switch name {
		case "Vary":
			header.Add(name, value)
		case "Cache-Control":
			own := header.Values(name)
			if len(own) == 0 {
				header.Set(name, value)
			}
		default:
			header.Set(name, value)
		}
	}
}

// payload is an answer's body as it is sent: data in media or, when text is
// not nil, JSON text already, written as it is without being copied.
type payload struct {
	media string
	data  []byte
	text  exchange.JSONText
}

// textEnd ends an answer that is JSON text already, as json.Encoder ends a
// value.
const textEnd = "\n"

func (p payload) setHeader(header http.Header) {
	length := len(p.data)
	if p.text != nil {
		length = p.text.Len() + len(textEnd)
	}
	header.Set("Content-Type", p.media)
	header.Set("Content-Length", strconv.Itoa(length))
}

func (p payload) write(w io.Writer) error {
	if p.text == nil {
		_, err := w.Write(p.data)
		return err
	}
	_, err := p.text.WriteTo(w)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, textEnd)
	return err
}

// payload is body, an answer to r, in the encoding r prefers of those that
// carry it.
func (b *Binding) payload(r *http.Request, body any) (payload, error) {
	page, isPage := body.(exchange.QueryResult)
	if isPage {
		sent := payload{media: page.Media, data: page.Data}
		return sent, nil
	}
	result, _, refused := b.inCodec(r, body)
	if result.Media != "" {
		b.reportRefused(r, refused)
		sent := payload{media: result.Media, data: result.Data}
		return sent, nil
	}
	sent := payload{media: httpjson.MediaType}
	text, isText := body.(exchange.JSONText)
	if isText {
		b.reportRefused(r, refused)
		sent.text = text
		return sent, nil
	}
	data, err := b.encode(r, encoder{json: b.json}, body)
	if err != nil {
		return payload{}, err
	}
	b.reportRefused(r, refused)
	sent.data = data
	return sent, nil
}

// accepted is media, the types a route reads a body in, then each type a
// codec reads as one of them, codec by codec.
func (b *Binding) accepted(media []string) []string {
	if len(media) == 0 || len(b.codecs) == 0 {
		return media
	}
	all := slices.Clone(media)
	for _, c := range b.codecs {
		for _, jsonMedia := range media {
			carried, ok := c.carries[jsonMedia]
			if ok {
				all = append(all, carried)
			}
		}
	}
	return all
}

// encoder is the encoding an answer is written in: JSON, by json, when
// codec is nil.
type encoder struct {
	json  JSONEncoder
	codec *codec
}

// encode is v in e: as the binding's JSON encoder or the codec writes it.
// A problem whose details do not encode is encoded without the ones that do
// not, and reported.
func (b *Binding) encode(r *http.Request, e encoder, v any) ([]byte, error) {
	body, err := e.encode(v)
	if err == nil {
		return body, nil
	}
	problem, ok := v.(client.Error)
	if !ok || len(problem.Details) == 0 {
		err = fmt.Errorf("quarryhttp: encoding %s: %w", gowalker.TypeText(reflect.TypeOf(v)), err)
		return nil, err
	}
	// Code, Message, Path and Index always encode, so only Details failed.
	kept, dropped := encodableDetails(e, problem.Details)
	problem.Details = kept
	body, keptErr := e.encode(problem)
	if keptErr != nil {
		// Each entry encoded alone but not together: a MarshalJSON that
		// fails only sometimes. Answer without any.
		dropped = errors.Join(dropped, fmt.Errorf("every other entry: %w", keptErr))
		problem.Details = nil
		body, keptErr = e.encode(problem)
	}
	if keptErr != nil {
		err = fmt.Errorf("quarryhttp: encoding a problem without details: %w", keptErr)
		return nil, err
	}
	if dropped == nil {
		// Every entry encoded on the second try; the first failure is the
		// cause.
		dropped = err
	}
	b.reportError(r, fmt.Errorf("quarryhttp: answering %s: %w: %w", string(problem.Code), ErrUnencodableDetails, dropped))
	return body, nil
}

func (e encoder) encode(v any) ([]byte, error) {
	if e.codec != nil {
		body, err := e.codec.Encode(v)
		return body, err
	}
	body, err := e.json.Encode(v)
	return body, err
}

// encodableDetails returns the entries of details e encodes, and an error
// naming each one it does not.
func encodableDetails(e encoder, details map[string]any) (map[string]any, error) {
	kept := make(map[string]any, len(details))
	var dropped []error
	for _, key := range slices.Sorted(maps.Keys(details)) {
		_, err := e.encode(details[key])
		if err != nil {
			dropped = append(dropped, fmt.Errorf("details[%q]: %w", key, err))
			continue
		}
		kept[key] = details[key]
	}
	err := errors.Join(dropped...)
	return kept, err
}

// queryEncoder encodes a QUERY's page for r, as Send does an answer's body,
// but that a page r accepts in no encoding that carries it is a zero
// QueryResult, which exchange answers 406.
func (b *Binding) queryEncoder(r *http.Request) func(any) (exchange.QueryResult, error) {
	encode := func(page any) (exchange.QueryResult, error) {
		result, acceptable, refused := b.inCodec(r, page)
		if result.Media != "" {
			b.reportRefused(r, refused)
			return result, nil
		}
		if !acceptable && len(refused) == 0 {
			return exchange.QueryResult{}, nil
		}
		// Encoded even where r does not accept JSON: a page that does not
		// encode at all is the server's failure and no 406.
		body, err := b.encode(r, encoder{json: b.json}, page)
		if err != nil {
			return exchange.QueryResult{}, err
		}
		b.reportRefused(r, refused)
		if !acceptable {
			return exchange.QueryResult{}, nil
		}
		result = exchange.QueryResult{Media: httpjson.MediaType, Data: body}
		return result, nil
	}
	return encode
}

// inCodec is v in the codec r's Accept prefers of those that carry v, and a
// zero result when the answer is JSON's, with whether r accepts JSON. A
// codec's encoding may hold fewer values than JSON, and one that refuses v
// is no encoding this answer is available in: r is negotiated again without
// it, and its error is in refused.
func (b *Binding) inCodec(r *http.Request, v any) (result exchange.QueryResult, acceptable bool, refused []error) {
	codecs, offers := b.codecs, b.offers
	chosen, acceptable := negotiate(r, offers)
	for chosen > 0 {
		selected := codecs[chosen-1]
		body, err := b.encode(r, encoder{json: b.json, codec: &selected}, v)
		if err == nil {
			result = exchange.QueryResult{Media: selected.ContentType(), Data: body}
			return result, acceptable, refused
		}
		refused = append(refused, fmt.Errorf("%w: %s: %w", ErrCodecRefused, selected.media, err))
		codecs = slices.Concat(codecs[:chosen-1], codecs[chosen:])
		offers = slices.Concat(offers[:chosen], offers[chosen+1:])
		chosen, acceptable = negotiate(r, offers)
	}
	return exchange.QueryResult{}, acceptable, refused
}

// reportRefused hands the reporter each codec's refusal of an answer that
// was then encoded without it.
func (b *Binding) reportRefused(r *http.Request, refused []error) {
	for _, err := range refused {
		b.reportError(r, err)
	}
}

// negotiate is the index of the encoding of offers, JSON's media type and
// then the codecs' in the order they were added, that r's Accept prefers
// (exchange.Negotiate). When none is acceptable it is JSON's, 0, and false:
// a QUERY refuses, and any other method falls back.
func negotiate(r *http.Request, offers []string) (int, bool) {
	if len(offers) == 1 && r.Method != "QUERY" {
		return 0, true
	}
	i, acceptable := exchange.Negotiate(r.Header.Values("Accept"), offers)
	return i, acceptable
}
