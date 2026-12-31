//go:build unit

package quarryclient

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ashtonian/quarry/client"
)

func TestListPostRedirect(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv, rec := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/devices/query" {
					http.Redirect(w, r, "/moved", status)
					return
				}
				answer(http.StatusOK, jsonMediaType, `{"items":[],"page_info":{"has_next_page":false,"has_prev_page":false},"facets":{}}`)(w, r)
			})
			httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
			api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1}, httpClient)
			must(t, err)
			devices := newClient[device, device, devicePatch](t, api, "devices")
			params := client.ListParams[device]{Search: "pump"}
			verify := func(callErr error) {
				t.Helper()
				if status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
					must(t, callErr)
					return
				}
				refusal := errorAs[*client.Error](t, callErr)
				check(t, status, refusal.Status)
			}
			_, err = devices.List(t.Context(), params)
			verify(err)
			for _, walkErr := range devices.Pages(t.Context(), params) {
				verify(walkErr)
			}
			_, err = devices.Facets(t.Context(), FacetParams[device]{Search: "pump", Facets: []string{"name"}})
			verify(err)
			sent := rec.sent()
			if status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
				check(t, 6, len(sent))
				for i := 0; i < len(sent); i += 2 {
					check(t, http.MethodPost, sent[i+1].method)
					check(t, sent[i].body, sent[i+1].body)
				}
				return
			}
			check(t, 3, len(sent))
		})
	}
}

func TestListPostHonorsRedirectVeto(t *testing.T) {
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/moved", http.StatusTemporaryRedirect)
	})
	veto := errors.New("redirect refused")
	httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return veto }}
	api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1}, httpClient)
	must(t, err)
	devices := newClient[device, device, devicePatch](t, api, "devices")
	_, err = devices.List(t.Context(), client.ListParams[device]{Search: "pump"})
	checkErrorIs(t, err, veto)
}

func TestListPostRefusesAnotherOrigin(t *testing.T) {
	destination, requests := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	srv, _ := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	})
	httpClient := &http.Client{Timeout: 10 * time.Second}
	api, err := NewAPI(Config{BaseURL: srv.URL, MaxURLLength: 1}, httpClient)
	must(t, err)
	devices := newClient[device, device, devicePatch](t, api, "devices")
	_, err = devices.List(t.Context(), client.ListParams[device]{Search: "pump"})
	refusal := errorAs[*client.Error](t, err)
	check(t, http.StatusTemporaryRedirect, refusal.Status)
	sent := requests.sent()
	check(t, 0, len(sent))
}

// An origin is the same with its scheme's port written out or left out, and
// in either case of its host.
func TestListPostRedirect_ComparesOrigins(t *testing.T) {
	policy := listRedirect(nil)
	for _, tt := range []struct {
		from, to string
		follows  bool
	}{
		{"https://api.test/devices/query", "https://api.test:443/moved", true},
		{"http://api.test:80/devices/query", "http://API.test/moved", true},
		{"https://api.test/devices/query", "https://api.test:8443/moved", false},
		{"https://api.test/devices/query", "http://api.test/moved", false},
		{"https://api.test/devices/query", "https://user:secret@api.test/moved", false},
	} {
		t.Run(tt.to, func(t *testing.T) {
			from, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tt.from, strings.NewReader("{}"))
			must(t, err)
			next, err := http.NewRequestWithContext(t.Context(), http.MethodPost, tt.to, strings.NewReader("{}"))
			must(t, err)
			next.Response = &http.Response{StatusCode: http.StatusTemporaryRedirect, Request: from}
			err = policy(next, []*http.Request{from})
			if tt.follows {
				must(t, err)
				return
			}
			checkErrorIs(t, err, http.ErrUseLastResponse)
		})
	}
}
