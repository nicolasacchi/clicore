package httpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestShouldRetryNetwork(t *testing.T) {
	netErr := errors.New("connection reset")
	cases := []struct {
		name   string
		method string
		err    error
		want   bool
	}{
		{"nil err never retries", http.MethodGet, nil, false},
		{"GET network err retries", http.MethodGet, netErr, true},
		{"PUT/DELETE retry", http.MethodDelete, netErr, true},
		{"POST never retries", http.MethodPost, netErr, false},
		{"PATCH never retries", http.MethodPatch, netErr, false},
		{"permanent err never retries (even GET)", http.MethodGet, context.Canceled, false},
	}
	for _, tc := range cases {
		if got := ShouldRetryNetwork(tc.method, tc.err); got != tc.want {
			t.Errorf("%s: ShouldRetryNetwork(%s) = %v, want %v", tc.name, tc.method, got, tc.want)
		}
	}
}

type noAuth struct{}

func (noAuth) Apply(context.Context, *http.Request, int) error { return nil }
func (noAuth) OnUnauthorized() bool                            { return false }

func TestRetry_429ThenSuccess_AnyMethod(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()))
	_, resp, err := c.Do(context.Background(), http.MethodPost, srv.URL, []byte(`{}`), "application/json")
	if err != nil {
		t.Fatalf("want success after 429 retry, got %v", err)
	}
	if resp.StatusCode != 200 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("want 200 in 2 calls, got %d in %d", resp.StatusCode, atomic.LoadInt32(&calls))
	}
}

// BUG-FIX #2: a POST that fails at the transport layer must NOT be retried —
// the write may already have committed server-side (duplicate-write guard).
func TestRetry_NoRetryOnPostNetworkError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		hj, _ := w.(http.Hijacker) // abruptly close to fake a mid-flight failure
		conn, _, _ := hj.Hijack()
		_ = conn.Close()
	}))
	defer srv.Close()

	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()))
	_, _, err := c.Do(context.Background(), http.MethodPost, srv.URL, []byte(`{}`), "application/json")
	if err == nil {
		t.Fatal("want network error returned, got nil")
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("POST must NOT be retried on network error: want 1 call, got %d", n)
	}
}

// BUG-FIX #2 (positive): a GET IS retried on a network error.
func TestRetry_GetRetriesOnNetworkError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 2 {
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()))
	if _, _, err := c.Do(context.Background(), http.MethodGet, srv.URL, nil, ""); err != nil {
		t.Fatalf("GET should recover after retry: %v", err)
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Fatalf("want 2 calls, got %d", n)
	}
}

// BUG-FIX #3: a cancelled context is permanent and must not be retried.
func TestRetry_NoRetryOnPermanentError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()))
	if _, _, err := c.Do(ctx, http.MethodGet, srv.URL, nil, ""); err == nil {
		t.Fatal("want context.Canceled returned without retry")
	}
}

// OnUnauthorized fires once on a 401 to allow a refresh, then the retry succeeds.
type refreshAuth struct{ refreshed *int32 }

func (refreshAuth) Apply(context.Context, *http.Request, int) error { return nil }
func (a refreshAuth) OnUnauthorized() bool                          { atomic.AddInt32(a.refreshed, 1); return true }

func TestRetry_RefreshOn401(t *testing.T) {
	var calls, refreshed int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(srv.URL, refreshAuth{&refreshed}, WithHTTPClient(srv.Client()))
	if _, _, err := c.Do(context.Background(), http.MethodGet, srv.URL, nil, ""); err != nil {
		t.Fatalf("want success after 401 refresh, got %v", err)
	}
	if r, n := atomic.LoadInt32(&refreshed), atomic.LoadInt32(&calls); r != 1 || n != 2 {
		t.Fatalf("want 1 refresh + 2 calls, got refresh=%d calls=%d", r, n)
	}
}

func TestShouldRetryStatus(t *testing.T) {
	cases := []struct {
		method string
		status int
		ro     bool
		want   bool
	}{
		{"POST", 429, false, true}, {"PATCH", 429, false, true}, {"GET", 429, false, true},
		{"GET", 503, false, true}, {"PUT", 502, false, true}, {"DELETE", 504, false, true},
		{"POST", 502, false, false}, {"PATCH", 500, false, false},
		{"POST", 502, true, true}, {"PATCH", 500, true, false},
		{"GET", 404, false, false}, {"GET", 400, false, false},
	}
	for _, tc := range cases {
		if got := ShouldRetryStatus(tc.method, tc.status, tc.ro); got != tc.want {
			t.Errorf("ShouldRetryStatus(%s,%d,%v)=%v want %v", tc.method, tc.status, tc.ro, got, tc.want)
		}
	}
}

func TestBackoff_RetryAfterCapped(t *testing.T) {
	if d := backoff(0, "3600"); d != maxRetryAfter {
		t.Errorf("Retry-After 3600 should cap at %v, got %v", maxRetryAfter, d)
	}
	if d := backoff(0, "2"); d != 2*time.Second {
		t.Errorf("got %v", d)
	}
}

func serve5xx(calls *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusBadGateway)
	}))
}

func TestRetry_PostNotRetriedOn5xx(t *testing.T) {
	var calls int32
	srv := serve5xx(&calls)
	defer srv.Close()
	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()))
	_, resp, err := c.Do(context.Background(), http.MethodPost, srv.URL, []byte(`{}`), "application/json")
	if err != nil || resp.StatusCode != 502 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("want single call returning 502, got err=%v resp=%v calls=%d", err, resp, calls)
	}
}

func TestRetry_ReadOnlyPostRetriedOn5xx(t *testing.T) {
	var calls int32
	srv := serve5xx(&calls)
	defer srv.Close()
	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()), WithMaxRetries(2),
		WithReadOnlyPOST(func(string) bool { return true }))
	if _, _, err := c.Do(context.Background(), http.MethodPost, srv.URL, []byte(`{}`), "application/json"); err == nil {
		t.Fatal("want error after retries exhausted")
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Fatalf("want 3 calls, got %d", calls)
	}
}

func TestRetry_GetRetriedOn5xx(t *testing.T) {
	var calls int32
	srv := serve5xx(&calls)
	defer srv.Close()
	c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()), WithMaxRetries(1))
	_, _, _ = c.Do(context.Background(), http.MethodGet, srv.URL, nil, "")
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("want 2 calls, got %d", calls)
	}
}

// The token expires while the server is failing: the 401 comes on the last try.
func TestRetry_RefreshOnLastAttempt(t *testing.T) {
	var calls, refreshed int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, refreshAuth{&refreshed}, WithHTTPClient(srv.Client()), WithMaxRetries(1))
	b, resp, err := c.Do(context.Background(), http.MethodGet, srv.URL, nil, "")
	if err != nil || resp == nil || string(b) != "ok" {
		t.Fatalf("body %q, response %v, error %v", b, resp, err)
	}
}

func TestCutOffAnswerIsNotASuccess(t *testing.T) {
	for _, tc := range []struct {
		method string
		calls  int32
	}{{http.MethodGet, 2}, {http.MethodPost, 1}, {http.MethodDelete, 1}} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"a":1`))
		}))
		c := New(srv.URL, noAuth{}, WithHTTPClient(srv.Client()), WithMaxRetries(1))
		b, _, err := c.Do(context.Background(), tc.method, srv.URL, []byte("{}"), "application/json")
		srv.Close()
		if err == nil || b != nil {
			t.Errorf("%s: body %q, error %v; want an error and no body", tc.method, b, err)
		}
		if calls != tc.calls {
			t.Errorf("%s: %d calls, want %d", tc.method, calls, tc.calls)
		}
	}
}
