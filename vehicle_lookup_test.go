package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestVehicleLookupOverMCP(t *testing.T) {
	const matchList = `[{"claim_loss_date":"2026-01-01","claim_reg_id":"REG123"},{"claim_loss_date":"2026-06-11","claim_reg_id":"REG456"}]`
	trackingByValue := map[string]string{
		"B 1234 XY": "license",
		"CH001-ABC": "chasis",
		"EN001-ABC": "engine",
		"NO MATCH":  "license",
		"BAD INPUT": "license",
		"API DOWN":  "engine",
	}
	var trackingCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth":
			_, _ = fmt.Fprintf(w, `{"token":"api-test-token","expired":%d}`, time.Now().Add(time.Minute).Unix())
		case trackingPath:
			trackingCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			value := r.PostForm.Get("params_data_tracking")
			trackingType := trackingByValue[value]
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer api-test-token" ||
				r.PostForm.Get("params_data_client") != "42" || r.PostForm.Has("params_verify_token") ||
				trackingType == "" || trackingType != r.PostForm.Get("params_tracking_type") {
				t.Errorf("unexpected lookup request: %v", r.PostForm)
			}
			switch value {
			case "NO MATCH":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"Data claim not found!","data":null}`)
			case "BAD INPUT":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"Invalid lookup","data":null}`)
			case "API DOWN":
				w.WriteHeader(http.StatusInternalServerError)
			default:
				_, _ = io.WriteString(w, `{"data":{"claim_reg_ids":`+matchList+`,"client":[{"ClaimStatus":"PROGRESS"}]}}`)
			}
		default:
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	cfg := config{
		apiURL: api.URL, clientID: "42", token: strings.Repeat("x", 32), timeout: 5 * time.Second,
		apiUsername: "api-test-user", apiPassword: "api-test-password",
	}
	server := httptest.NewServer(newHandler(cfg))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             server.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: testBearer{token: cfg.token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	const license = "get_claim_status_by_license"
	const chasis = "get_claim_status_by_chasis"
	const engine = "get_claim_status_by_engine"
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTools := map[string]bool{"get_claim_status": true, license: true, chasis: true, engine: true}
	for _, tool := range tools.Tools {
		if !wantTools[tool.Name] || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("unexpected tool: %+v", tool)
		}
		delete(wantTools, tool.Name)
	}
	if len(wantTools) != 0 {
		t.Fatalf("missing tools: %v", wantTools)
	}

	for _, tt := range []struct {
		name, tool, param, value string
		wantJSON, wantError      string
	}{
		{name: "license", tool: license, param: "license_number", value: " B 1234 XY ", wantJSON: matchList},
		{name: "chasis", tool: chasis, param: "chasis_number", value: "CH001-ABC", wantJSON: matchList},
		{name: "engine", tool: engine, param: "engine_number", value: "EN001-ABC", wantJSON: matchList},
		{name: "no match", tool: license, param: "license_number", value: "NO MATCH", wantJSON: `[]`},
		{name: "blank input", tool: chasis, param: "chasis_number", value: "  ", wantError: "INVALID_INPUT"},
		{name: "other bad request", tool: license, param: "license_number", value: "BAD INPUT", wantError: "SERVICE_UNAVAILABLE"},
		{name: "upstream failure", tool: engine, param: "engine_number", value: "API DOWN", wantError: "SERVICE_UNAVAILABLE"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := trackingCalls.Load()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{
				Name: tt.tool, Arguments: map[string]string{tt.param: tt.value},
			})
			if err != nil {
				t.Fatal(err)
			}
			wantCalls := int32(1)
			if tt.wantError == "INVALID_INPUT" {
				wantCalls = 0
			}
			if calls := trackingCalls.Load() - before; calls != wantCalls {
				t.Fatalf("tracking calls = %d, want %d", calls, wantCalls)
			}
			if tt.wantError != "" {
				if !result.IsError || len(result.Content) != 1 || result.Content[0].(*mcp.TextContent).Text != tt.wantError || result.StructuredContent != nil {
					t.Fatalf("want tool error %s, got %+v", tt.wantError, result)
				}
				return
			}
			got, err := json.Marshal(result.StructuredContent, json.Deterministic(true))
			want := `{"claim_reg_ids":` + tt.wantJSON + `}`
			if err != nil || result.IsError || string(got) != want {
				t.Fatalf("result = %s, want %s, error = %v", got, want, err)
			}
		})
	}
}
