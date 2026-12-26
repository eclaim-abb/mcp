package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxAuthResponseBytes = 8 << 10

type apiJWT struct {
	value     string
	expiresAt time.Time
}

type apiAuthRequest struct {
	done  chan struct{}
	token *apiJWT
	err   error
}

type apiAuth struct {
	client                       *http.Client
	loginURL, username, password string

	mu       sync.Mutex
	cached   *apiJWT
	inFlight *apiAuthRequest
}

func (a *apiAuth) get(ctx context.Context, rejected *apiJWT) (*apiJWT, error) {
	a.mu.Lock()
	if a.cached == rejected {
		a.cached = nil
	}
	if a.cached != nil && time.Now().Before(a.cached.expiresAt) {
		token := a.cached
		a.mu.Unlock()
		return token, nil
	}
	if pending := a.inFlight; pending != nil {
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-pending.done:
			return pending.token, pending.err
		}
	}
	pending := &apiAuthRequest{done: make(chan struct{})}
	a.inFlight = pending
	a.mu.Unlock()

	pending.token, pending.err = a.login(ctx)

	a.mu.Lock()
	a.cached = pending.token
	a.inFlight = nil
	close(pending.done)
	a.mu.Unlock()
	return pending.token, pending.err
}

func (a *apiAuth) invalidate(rejected *apiJWT) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cached == rejected {
		a.cached = nil
	}
}

func (a *apiAuth) login(ctx context.Context) (*apiJWT, error) {
	form := url.Values{"userId": {a.username}, "password": {a.password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.loginURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errors.New("could not build token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("token request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token request returned HTTP %d", resp.StatusCode)
	}

	var result struct {
		Token   string `json:"token"`
		Expired int64  `json:"expired"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAuthResponseBytes+1))
	if err != nil || len(raw) > maxAuthResponseBytes || json.Unmarshal(raw, &result) != nil {
		return nil, errors.New("invalid token response")
	}
	expiresAt := time.Unix(result.Expired, 0)
	if result.Token == "" || strings.ContainsAny(result.Token, " \t\r\n") || !time.Now().Before(expiresAt) {
		return nil, errors.New("invalid or expired API token")
	}
	return &apiJWT{value: result.Token, expiresAt: expiresAt}, nil
}
