package exchangetest

import (
	"bytes"
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/textproto"
)

// Handler is h, a net/http binding's handler, as a Binding: each request
// served in the process as a client sends it, its path escaped as it
// travels, and answered with the header h had set when it wrote the status,
// which is all a client receives.
func Handler(h http.Handler) Binding {
	roundTrip := func(ctx context.Context, req Sent) (Received, error) {
		target := req.Path
		if len(req.Query) > 0 {
			target += "?" + req.Query.Encode()
		}
		r := httptest.NewRequestWithContext(ctx, req.Method, target, bytes.NewReader(req.Body))
		maps.Copy(r.Header, http.Header(req.Header))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		header := sentHeader(rec)
		got := Received{Status: rec.Code, Header: header, Body: rec.Body.Bytes()}
		return got, nil
	}
	binding := BindingFunc(roundTrip)
	return binding
}

// sentHeader is the header of rec's answer as its status was written. The
// recorder's own Header is the handler's map, which holds what the handler
// set after that too.
func sentHeader(rec *httptest.ResponseRecorder) textproto.MIMEHeader {
	answer := rec.Result()
	_ = answer.Body.Close()
	header := textproto.MIMEHeader(answer.Header)
	return header
}
