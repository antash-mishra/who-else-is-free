package main

import (
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"

	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-gonic/gin"
)

// adminContentSecurityPolicy allows no inline script or style. Avatars may be
// remote or data URLs, so images are the one thing loaded from elsewhere.
const adminContentSecurityPolicy = "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'"

// adminHostname is the hostname the admin dashboard answers on, from
// ADMIN_HOST. Empty means the dashboard is off, which is also what a value that
// is not a hostname gets.
func adminHostname() string {
	value := strings.TrimSpace(os.Getenv("ADMIN_HOST"))
	if !isHostWithOptionalPort(value) {
		return ""
	}
	return hostnameOf(value)
}

// hostnamePattern is dot-separated labels, with an optional trailing dot.
var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\.?$`)

// isHostWithOptionalPort rejects URLs, paths and anything else that no Host
// header would ever equal.
func isHostWithOptionalPort(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		host = value
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return false
	}
	return hostnamePattern.MatchString(host) || net.ParseIP(host) != nil
}

// logAdminHost says once, at startup, what ADMIN_HOST did.
func logAdminHost() {
	switch host := adminHostname(); {
	case host != "":
		log.Printf("admin dashboard served on host %q", host)
	case strings.TrimSpace(os.Getenv("ADMIN_HOST")) != "":
		log.Printf("WARNING: admin dashboard is off: ADMIN_HOST must be a hostname with an optional port, like admin.example.com or admin.localhost:8080, without a scheme or path.")
	}
}

// hostnameOf lowercases a Host value and drops its port.
func hostnameOf(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = host
	}
	return strings.ToLower(hostport)
}

// isAdminHost only looks at the Host the request was sent to. Forwarding
// headers are the client's to choose, so they never count.
func isAdminHost(r *http.Request) bool {
	admin := adminHostname()
	return admin != "" && hostnameOf(r.Host) == admin
}

// hostDispatcher keeps the two sites apart: neither engine ever sees a request
// for the other's hostname.
func hostDispatcher(public, admin http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAdminHost(r) {
			admin.ServeHTTP(w, r)
			return
		}
		public.ServeHTTP(w, r)
	})
}

// setupAdminRouter builds everything the admin host serves. Security headers
// and the origin check cover the whole engine, so new routes get both.
func setupAdminRouter(sessions *AdminSessionHandler, hub *ChatHub) *gin.Engine {
	logAdminHost()
	r := newEngine()
	// Gin answers trailing-slash redirects without running middleware.
	r.RedirectTrailingSlash = false
	r.Use(
		requestLogger(gin.DefaultWriter), adminRecovery(), sentrygin.New(sentrygin.Options{Repanic: true}),
		adminSecurityHeaders(), requireAdminOrigin(),
	)
	repo := sessions.auth.repo

	sessions.RegisterRoutes(r.Group("/api/session"))
	// Read-only images the dashboard shows; the public host serves them too.
	r.Static("/assets/covers", coverAssetsDir())
	r.GET("/api/event-covers/:id", newEventCoverHandler(repo).serve)

	NewAdminPersonasHandler(repo, hub).RegisterRoutes(r.Group("/api/admin/personas", adminSessionMiddleware(repo)))
	registerAdminWebRoutes(r)

	return r
}

// adminRecovery replaces gin.Recovery, which logs request headers and so the
// session cookie. The panic value is left out too, because it can hold request
// data; its type and the stack are enough to find the cause.
func adminRecovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			value := recover()
			if value == nil {
				return
			}
			if value == http.ErrAbortHandler {
				panic(value) // net/http's signal to drop the connection quietly
			}
			method, path := c.Request.Method, c.Request.URL.Path
			if err, ok := value.(error); ok && (errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)) {
				log.Printf("admin: client went away: %s %q", method, path)
				c.Abort()
				return
			}
			log.Printf("admin: panic recovered: %s %q (%T)\n%s", method, path, value, debug.Stack())
			if c.Writer.Written() {
				c.Abort()
				return
			}
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong. Please try again."})
		}()
		c.Next()
	}
}

func adminSecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Robots-Tag", "noindex")
		c.Header("Content-Security-Policy", adminContentSecurityPolicy)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/session") || strings.HasPrefix(path, "/api/admin/") {
			c.Header("Cache-Control", "no-store")
		}
		c.Next()
	}
}

// requireAdminOrigin rejects every request that could change something unless
// the browser says it came from the dashboard itself.
func requireAdminOrigin() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		origins := c.Request.Header.Values("Origin")
		if len(origins) != 1 || adminHostname() == "" || origins[0] != adminOrigin(c.Request) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "This request must come from the dashboard."})
			return
		}
		c.Next()
	}
}

// adminOrigin is the only accepted Origin. Local dev runs on plain http and
// any port, so there it follows the port the request came in on.
func adminOrigin(r *http.Request) string {
	if !adminCookieInsecure() {
		return "https://" + adminHostname()
	}
	if _, port, err := net.SplitHostPort(r.Host); err == nil && port != "" {
		return "http://" + net.JoinHostPort(adminHostname(), port)
	}
	return "http://" + adminHostname()
}
