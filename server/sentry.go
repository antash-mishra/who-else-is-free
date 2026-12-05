package main

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
)

// initSentry configures Sentry error & trace reporting for the Go Gin server
// when SENTRY_DSN is set. Strictly strips PII, tokens, query strings, and
// sensitive chat/safety/help request bodies before any event leaves the host.
func initSentry() func() {
	dsn := strings.TrimSpace(os.Getenv("SENTRY_DSN"))
	if dsn == "" {
		return nil
	}

	env := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT"))
	if env == "" {
		env = "production"
	}

	err := sentry.Init(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      env,
		Release:          strings.TrimSpace(os.Getenv("SENTRY_RELEASE")),
		SendDefaultPII:   false,
		EnableTracing:    true,
		TracesSampleRate: 0.1,
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			if event.Request != nil {
				// Strip query strings (chat ?token=..., place searches) and auth headers.
				event.Request.QueryString = ""
				event.Request.Cookies = ""
				if event.Request.Headers != nil {
					for k := range event.Request.Headers {
						lower := strings.ToLower(k)
						if lower == "authorization" || lower == "cookie" || lower == "x-forwarded-for" {
							delete(event.Request.Headers, k)
						}
					}
				}
				// Never forward request bodies from user messages, auth, or safety/help reports.
				event.Request.Data = ""
			}
			event.User = sentry.User{}
			return event
		},
	})
	if err != nil {
		log.Printf("sentry init skipped: %v", err)
		return nil
	}

	return func() {
		sentry.Flush(2 * time.Second)
	}
}
