package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	admin "weif-admin"
)

// The persona dashboard: plain HTML, CSS and ES modules with no build step.

// registerAdminWebRoutes serves the dashboard's pages and files. The pages hold
// no data, so they need no session; redirectSignedOut only saves signed-out
// visitors a wait, and app.js sends everyone else without a session to /sign-in.
// Their security headers come from adminSecurityHeaders on the engine.
func registerAdminWebRoutes(r gin.IRouter) {
	const (
		html = "text/html; charset=utf-8"
		css  = "text/css; charset=utf-8"
		js   = "text/javascript; charset=utf-8"
	)
	index := serveAdminWebFile("index.html", html)
	r.GET("/", redirectSignedOut, index)
	r.GET("/people", redirectSignedOut, index)
	r.GET("/sign-in", index)
	r.GET("/app.css", serveAdminWebFile("app.css", css))
	// The same favicon as weifapp.com; the PNG is for phone home screens.
	r.GET("/icon.svg", serveAdminWebFile("icon.svg", "image/svg+xml"))
	r.GET("/icon.png", serveAdminWebFile("icon.png", "image/png"))
	for _, script := range []string{"app.js", "dom.js", "parts.js", "people.js", "plans.js", "safety.js", "views.js"} {
		r.GET("/"+script, serveAdminWebFile(script, js))
	}
	for name, font := range shareFonts {
		r.GET("/fonts/"+name, func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			c.Data(http.StatusOK, "font/woff2", font)
		})
	}
}

// redirectSignedOut goes straight to /sign-in when there is no session cookie.
// A link on another site arrives without the cookie even when signed in, because
// it is SameSite=Strict, so those visitors get the page and app.js decides.
func redirectSignedOut(c *gin.Context) {
	if adminSessionToken(c.Request) == "" && c.GetHeader("Sec-Fetch-Site") != "cross-site" {
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, "/sign-in")
		c.Abort()
	}
}

func serveAdminWebFile(name, contentType string) gin.HandlerFunc {
	content, err := admin.Files.ReadFile(name)
	if err != nil {
		panic(err) // the file is embedded, so this is a wrong name in the code
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(content))
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Header("Content-Type", contentType)
		c.Header("ETag", etag)
		http.ServeContent(c.Writer, c.Request, name, time.Time{}, bytes.NewReader(content))
	}
}
