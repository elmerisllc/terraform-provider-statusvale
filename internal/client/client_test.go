package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func slept(c *Client) *int32 {
	var n int32
	c.Sleep = func(context.Context, time.Duration) error { atomic.AddInt32(&n, 1); return nil }
	return &n
}

func TestProblemAnswerBecomesAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(400)
		w.Write([]byte(`{"title":"Bad Request","status":400,"detail":"The request body is invalid.","code":"x_code","errors":[{"pointer":"/interval","detail":"standard probes run every 300 seconds"}]}`))
	}))
	defer srv.Close()
	err := New(srv.URL, "sv_x", "test").Do(context.Background(), "POST", "/products", map[string]any{}, nil)
	e, ok := err.(*APIError)
	if !ok || e.Status != 400 {
		t.Fatalf("want a 400 APIError, got %v", err)
	}
	if e.Code != "x_code" || len(e.Fields) != 1 || e.Fields[0].Pointer != "/interval" || e.RetryAfter != time.Hour {
		t.Fatalf("problem fields not parsed: %+v", e)
	}
	if !HasCode(err, "x_code") || !strings.Contains(err.Error(), "/interval: standard probes run every 300 seconds") {
		t.Fatalf("error text: %v", err)
	}
}

func TestBearerTokenAndNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sv_secret" || r.Header.Get("User-Agent") != "ua" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	err := New(srv.URL, "sv_secret", "ua").Do(context.Background(), "GET", "/products/x", nil, nil)
	if !IsNotFound(err) {
		t.Fatalf("want 404, got %v", err)
	}
}

func TestGetIsRetriedOnServerErrors(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) < 3 {
			w.WriteHeader(502)
			return
		}
		w.Write([]byte(`{"products":[{"id":"p1"}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "t", "")
	sleeps := slept(c)
	ps, err := c.ListProducts(context.Background())
	if err != nil || len(ps) != 1 || n != 3 || *sleeps != 2 {
		t.Fatalf("products=%v err=%v calls=%d sleeps=%d", ps, err, n, *sleeps)
	}
}

func TestGiveUpAfterMaxRetries(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&n, 1); w.WriteHeader(500) }))
	defer srv.Close()
	c := New(srv.URL, "t", "")
	slept(c)
	if err := c.Do(context.Background(), "DELETE", "/products/x", nil, nil); !IsStatus(err, 500) || n != int32(c.MaxRetries)+1 {
		t.Fatalf("err=%v calls=%d", err, n)
	}
}

func TestNoRetryOnClientErrors(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 422, 429} {
		var n int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&n, 1); w.WriteHeader(status) }))
		c := New(srv.URL, "t", "")
		sleeps := slept(c)
		err := c.Do(context.Background(), "GET", "/products", nil, nil)
		srv.Close()
		if !IsStatus(err, status) || n != 1 || *sleeps != 0 {
			t.Fatalf("status %d: err=%v calls=%d sleeps=%d", status, err, n, *sleeps)
		}
	}
}

// location_unavailable answers 503 with Retry-After on POST: the client reports it (with the wait) and never retries or sleeps.
func TestLocationUnavailableIsNotRetried(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(503)
		w.Write([]byte(`{"title":"Service Unavailable","status":503,"detail":"Location not available. Try again later.","code":"location_unavailable"}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "t", "")
	sleeps := slept(c)
	err := c.Do(context.Background(), "POST", "/products/p/services/s/probes", map[string]any{}, nil)
	if !HasCode(err, "location_unavailable") || n != 1 || *sleeps != 0 || err.(*APIError).RetryAfter != time.Hour {
		t.Fatalf("err=%v calls=%d sleeps=%d", err, n, *sleeps)
	}
}

func TestPostIsNeverRepeated(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&n, 1); w.WriteHeader(500) }))
	defer srv.Close()
	c := New(srv.URL, "t", "")
	slept(c)
	if err := c.Do(context.Background(), "POST", "/products", map[string]any{}, nil); !IsStatus(err, 500) || n != 1 {
		t.Fatalf("err=%v calls=%d", err, n)
	}
}

func TestNetworkErrorsAreRetriedForGetOnly(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close() // the connection drops without an answer
	}))
	defer srv.Close()
	c := New(srv.URL, "t", "")
	slept(c)
	if err := c.Do(context.Background(), "GET", "/products", nil, nil); err == nil || n != int32(c.MaxRetries)+1 {
		t.Fatalf("GET: err=%v calls=%d", err, n)
	}
	n = 0
	if err := c.Do(context.Background(), "POST", "/products", map[string]any{}, nil); err == nil || n != 1 {
		t.Fatalf("POST: err=%v calls=%d", err, n)
	}
}

func TestPatchSendsNullToClear(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 200)
		k, _ := r.Body.Read(b)
		got = string(b[:k])
		w.Write([]byte(`{"id":"s1"}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "t", "").PatchService(context.Background(), "p", "s1", map[string]any{"group": nil}); err != nil || got != `{"group":null}` {
		t.Fatalf("err=%v body=%q", err, got)
	}
}
