package main

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
)

// initSentry configures Sentry error & trace reporting for the Go Gin server
// when SENTRY_DSN is set. See sentryClientOptions for what is stripped first.
func initSentry() func() {
	dsn := strings.TrimSpace(os.Getenv("SENTRY_DSN"))
	if dsn == "" {
		return nil
	}

	if err := sentry.Init(sentryClientOptions(dsn)); err != nil {
		log.Printf("sentry init skipped: %v", err)
		return nil
	}

	return func() {
		sentry.Flush(2 * time.Second)
	}
}

// sentryClientOptions returns the options the server runs Sentry with. Strictly
// strips PII, tokens, query strings, and sensitive chat/safety/help request
// bodies before any event leaves the host.
func sentryClientOptions(dsn string) sentry.ClientOptions {
	env := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT"))
	if env == "" {
		env = "production"
	}

	return sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      env,
		Release:          strings.TrimSpace(os.Getenv("SENTRY_RELEASE")),
		SendDefaultPII:   false,
		EnableTracing:    true,
		TracesSampleRate: 0.1,
		BeforeSend:       scrubSentryEvent,
		// The SDK never passes transactions (sampled traces) to BeforeSend.
		BeforeSendTransaction: scrubSentryEvent,
	}
}

// scrubSentryEvent removes request details that can identify a person or carry
// what they typed. The route, method, status and timing stay.
func scrubSentryEvent(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	if event.Request != nil {
		// Strip query strings (chat ?token=..., place searches) and auth headers.
		event.Request.QueryString = ""
		event.Request.Cookies = ""
		for k, v := range event.Request.Headers {
			switch strings.ToLower(k) {
			case "authorization", "cookie", "x-forwarded-for":
				delete(event.Request.Headers, k)
			case "referer":
				// A referring URL carries its own query string.
				if i := strings.IndexAny(v, "?#"); i >= 0 {
					event.Request.Headers[k] = v[:i]
				}
			}
		}
		// Never forward request bodies from user messages, auth, or safety/help reports.
		event.Request.Data = ""
	}
	event.User = sentry.User{}
	return event
}
