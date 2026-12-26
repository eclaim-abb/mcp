package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIAuthCoalescesRequestsAndRenewsExpiredToken(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"token":"test-jwt-%d","expired":%d}`, calls.Add(1), time.Now().Add(time.Minute).Unix())
	}))
	defer api.Close()
	auth := apiAuth{
		client: api.Client(), loginURL: api.URL + "/auth",
		cached: &apiJWT{value: "expired", expiresAt: time.Now().Add(-time.Second)},
	}

	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			token, err := auth.get(t.Context(), nil)
			if err != nil || token.value != "test-jwt-1" {
				t.Errorf("did not share the renewed token: %v", err)
			}
		})
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("auth calls = %d, want 1", calls.Load())
	}

	first, err := auth.get(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := auth.get(t.Context(), first)
	if err != nil || second.value != "test-jwt-2" {
		t.Fatalf("failed to replace the rejected token: %v", err)
	}
	staleRetry, err := auth.get(t.Context(), first)
	if err != nil || staleRetry != second || calls.Load() != 2 {
		t.Fatalf("a late rejection invalidated a newer token: %v", err)
	}
}

func TestAPIAuthRejectsMalformedTokenResponses(t *testing.T) {
	for _, tt := range []struct {
		name, body string
	}{
		{name: "not JSON", body: "unavailable"},
		{name: "empty token", body: fmt.Sprintf(`{"token":"","expired":%d}`, time.Now().Add(time.Minute).Unix())},
		{name: "expired", body: `{"token":"test-jwt","expired":1}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprint(w, tt.body)
			}))
			defer api.Close()
			auth := apiAuth{client: api.Client(), loginURL: api.URL + "/auth"}
			for range 2 {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				token, err := auth.get(ctx, nil)
				cancel()
				if token != nil || err == nil {
					t.Fatal("accepted an invalid API token response")
				}
			}
		})
	}
}
