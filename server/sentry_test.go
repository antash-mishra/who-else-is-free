package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-gonic/gin"
)

// captureSentryEvents sends one request full of private values through sentrygin
// with the server's own Sentry options, and returns what would have been sent.
// Only the transport and the sample rate differ from production.
func captureSentryEvents(t *testing.T, handler gin.HandlerFunc) []*sentry.Event {
	t.Helper()
	gin.SetMode(gin.TestMode)

	transport := &sentry.MockTransport{}
	options := sentryClientOptions("https://public@sentry.invalid/1")
	options.Transport = transport
	options.TracesSampleRate = 1
	client, err := sentry.NewClient(options)
	if err != nil {
		t.Fatalf("sentry client: %v", err)
	}
	t.Cleanup(client.Close)

	r := gin.New()
	r.Use(gin.RecoveryWithWriter(io.Discard), sentrygin.New(sentrygin.Options{Repanic: true}))
	r.POST("/api/things/:id", handler)

	req := httptest.NewRequest(http.MethodPost,
		"/api/things/42?input=privatesearch&token=privatequerytoken", strings.NewReader(`{"text":"privatebody"}`))
	req.RemoteAddr = "203.0.113.1:4321"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer privatebearer")
	req.Header.Set("Cookie", "theme=privatecookie")
	req.Header.Set("Referer", "https://example.com/page?q=privatereferer#privatefragment")
	req.Header.Set("X-Forwarded-For", "203.0.113.2")
	req.Header.Set("Fly-Client-IP", "203.0.113.3")
	req.Header.Set("X-Real-IP", "203.0.113.4")
	req = req.WithContext(sentry.SetHubOnContext(req.Context(), sentry.NewHub(client, sentry.NewScope())))
	r.ServeHTTP(httptest.NewRecorder(), req)

	return transport.Events()
}

func assertNoPrivateValues(t *testing.T, event *sentry.Event) {
	t.Helper()
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	for _, value := range []string{
		"privatesearch", "privatequerytoken", "privatebody", "privatebearer",
		"privatecookie", "privatereferer", "privatefragment", "203.0.113.",
	} {
		if strings.Contains(string(raw), value) {
			t.Errorf("%q was sent to Sentry: %s", value, raw)
		}
	}
	if event.Request == nil {
		t.Fatal("event lost its request")
	}
	if event.Request.QueryString != "" {
		t.Errorf("query string = %q, want none", event.Request.QueryString)
	}
	if event.Request.Method != http.MethodPost || !strings.HasSuffix(event.Request.URL, "/api/things/42") {
		t.Errorf("request = %s %s, want the method and path kept", event.Request.Method, event.Request.URL)
	}
	if got := event.Request.Headers["Referer"]; got != "https://example.com/page" {
		t.Errorf("Referer = %q, want it without query or fragment", got)
	}
}

func TestSentryTransactionCarriesNoPrivateValues(t *testing.T) {
	events := captureSentryEvents(t, func(c *gin.Context) {
		_, _ = io.ReadAll(c.Request.Body)
		c.Status(http.StatusAccepted)
	})
	if len(events) != 1 || events[0].Type != "transaction" {
		t.Fatalf("captured %d events, want one transaction", len(events))
	}
	event := events[0]
	assertNoPrivateValues(t, event)

	// The trace still says which route ran, how it ended and how long it took.
	if event.Transaction != "POST /api/things/:id" {
		t.Errorf("transaction = %q", event.Transaction)
	}
	data, _ := event.Contexts["trace"]["data"].(map[string]any)
	if data["http.request.method"] != http.MethodPost || data["http.response.status_code"] != http.StatusAccepted {
		t.Errorf("trace data = %v", data)
	}
	if event.StartTime.IsZero() || event.Timestamp.Before(event.StartTime) {
		t.Errorf("timing = %v to %v", event.StartTime, event.Timestamp)
	}
}

func TestSentryErrorCarriesNoPrivateValues(t *testing.T) {
	events := captureSentryEvents(t, func(c *gin.Context) {
		_, _ = io.ReadAll(c.Request.Body)
		panic("handler failed")
	})
	var found bool
	for _, event := range events {
		assertNoPrivateValues(t, event)
		if event.Type != "transaction" {
			found = true
			if event.Message != "handler failed" {
				t.Errorf("message = %q", event.Message)
			}
		}
	}
	if !found {
		t.Fatal("no error event captured")
	}
}
