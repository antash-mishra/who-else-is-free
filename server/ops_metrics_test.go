package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestOpsInternalMetricsEndpoint(t *testing.T) {
	t.Setenv("OPS_METRICS_TOKEN", "test-ops-token")
	env := setupAPITestEnv(t)

	// Unauthenticated request must fail with 401.
	unauth := env.doRequest(t, http.MethodGet, "/internal/metrics", "", nil)
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauth.StatusCode)
	}
	unauth.Body.Close()

	// Trigger a couple of API requests (1 ok + 1 404) so persisted hourly counters populate.
	okResp := env.doRequest(t, http.MethodGet, "/api/events", "", nil)
	okResp.Body.Close()
	missResp := env.doRequest(t, http.MethodGet, "/api/does-not-exist", "", nil)
	missResp.Body.Close()

	req, err := http.NewRequest(http.MethodGet, env.server.URL+"/internal/metrics", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer test-ops-token")
	resp, err := env.server.Client().Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with token, got %d", resp.StatusCode)
	}

	var payload struct {
		AppID      string `json:"appId"`
		ByPlatform map[string]struct {
			TotalRequests int64 `json:"totalRequests"`
			Err4xx        int64 `json:"err4xx"`
		} `json:"byPlatform"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.AppID != "who-else-is-free" {
		t.Fatalf("unexpected appId: %q", payload.AppID)
	}
	if payload.ByPlatform["backend"].TotalRequests < 2 {
		t.Fatalf("expected >= 2 persisted requests, got %d", payload.ByPlatform["backend"].TotalRequests)
	}
	if payload.ByPlatform["backend"].Err4xx < 1 {
		t.Fatalf("expected >= 1 persisted 4xx, got %d", payload.ByPlatform["backend"].Err4xx)
	}
}
