package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	admin "weif-admin"
)

// adminWebGet asks the real admin host, always without a session.
func (env *adminTestEnv) adminWebGet(t *testing.T, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = adminTestHost
	for key, values := range header {
		req.Header[key] = values
	}
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	return rec
}

func TestAdminPagesServeIndexWithCSP(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	const wantCSP = "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'"
	for _, path := range []string{"/", "/people", "/sign-in"} {
		rec := env.get(t, path, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s: CSP %q", path, got)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex" {
			t.Errorf("%s: X-Robots-Tag %q", path, got)
		}
		if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Errorf("%s: content type %q", path, got)
		}
		if !strings.Contains(rec.Body.String(), `src="/app.js"`) {
			t.Errorf("%s does not load the app", path)
		}
	}
}

func TestAdminPagesSendSignedOutVisitorsToSignIn(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, path := range []string{"/", "/people"} {
		for _, site := range []string{"", "none", "same-origin"} {
			header := http.Header{}
			if site != "" {
				header.Set("Sec-Fetch-Site", site)
			}
			rec := env.adminWebGet(t, path, header)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/sign-in" {
				t.Errorf("%s from %q: status %d, Location %q", path, site, rec.Code, rec.Header().Get("Location"))
			}
		}
		// Browsers hold back the Strict cookie here, so this visitor may be signed in.
		if rec := env.adminWebGet(t, path, http.Header{"Sec-Fetch-Site": {"cross-site"}}); rec.Code != http.StatusOK {
			t.Errorf("%s from another site: status %d", path, rec.Code)
		}
	}
	if rec := env.adminWebGet(t, "/sign-in", nil); rec.Code != http.StatusOK {
		t.Errorf("/sign-in: status %d", rec.Code)
	}
}

func TestAdminPagesAssets(t *testing.T) {
	env := setupAdminTestEnv(t)
	for path, contentType := range map[string]string{
		"/app.js":                "text/javascript; charset=utf-8",
		"/app.css":               "text/css; charset=utf-8",
		"/icon.png":              "image/png",
		"/icon.svg":              "image/svg+xml",
		"/fonts/inter-400.woff2": "font/woff2",
		"/fonts/inter-500.woff2": "font/woff2",
		"/fonts/inter-600.woff2": "font/woff2",
	} {
		rec := env.adminWebGet(t, path, nil)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: status %d, %d bytes", path, rec.Code, rec.Body.Len())
		}
		if got := rec.Header().Get("Content-Type"); got != contentType {
			t.Errorf("%s: content type %q, want %q", path, got, contentType)
		}
	}
	if rec := env.adminWebGet(t, "/fonts/other.woff2", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown font: status %d", rec.Code)
	}
}

// Every module app.js pulls in, directly or not, must be served too.
func TestAdminPagesServeImportedModules(t *testing.T) {
	env := setupAdminTestEnv(t)
	importPath := regexp.MustCompile(`from '\.(/[\w-]+\.js)'`)
	queue, seen := []string{"/app.js"}, map[string]bool{"/app.js": true}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		rec := env.adminWebGet(t, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		for _, match := range importPath.FindAllStringSubmatch(rec.Body.String(), -1) {
			if !seen[match[1]] {
				seen[match[1]] = true
				queue = append(queue, match[1])
			}
		}
	}
	if len(seen) < 2 {
		t.Fatalf("found no imports in app.js")
	}
	// Preloaded, so the browser doesn't find them one round trip at a time.
	index := env.adminWebGet(t, "/sign-in", nil).Body.String()
	if !strings.Contains(index, `<link rel="icon" type="image/svg+xml" href="/icon.svg" />`) {
		t.Error("index.html has no favicon")
	}
	for path := range seen {
		if path != "/app.js" && !strings.Contains(index, `<link rel="modulepreload" href="`+path+`" />`) {
			t.Errorf("index.html does not preload %s", path)
		}
	}
}

// Files revalidate by ETag, so the next page load after a deploy gets the new
// ones. Pages that are already open keep running the old code until then.
func TestAdminPagesRevalidate(t *testing.T) {
	env := setupAdminTestEnv(t)
	first := env.adminWebGet(t, "/app.js", nil)
	etag := first.Header().Get("ETag")
	if etag == "" || first.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("ETag %q, Cache-Control %q", etag, first.Header().Get("Cache-Control"))
	}
	again := env.adminWebGet(t, "/app.js", http.Header{"If-None-Match": {etag}})
	if again.Code != http.StatusNotModified {
		t.Fatalf("revalidation status %d", again.Code)
	}
}

// The server counts characters, not UTF-16 units, so maxlength can't do this.
func TestAdminPagesNoteLimitMatchesServer(t *testing.T) {
	env := setupAdminTestEnv(t)
	if body := env.adminWebGet(t, "/views.js", nil).Body.String(); !strings.Contains(body, fmt.Sprintf("NOTE_MAX_LENGTH = %d;", personaNoteMaxLength)) {
		t.Errorf("views.js doesn't use the server's limit of %d", personaNoteMaxLength)
	}
	if body := env.adminWebGet(t, "/app.js", nil).Body.String(); !strings.Contains(body, "[...note].length > NOTE_MAX_LENGTH") {
		t.Error("app.js doesn't check the note by characters")
	}
}

func TestAdminPagesReasonLimitMatchesServer(t *testing.T) {
	env := setupAdminTestEnv(t)
	if body := env.adminWebGet(t, "/safety.js", nil).Body.String(); !strings.Contains(body, fmt.Sprintf("REASON_MAX_LENGTH = %d;", personaTextMaxLength)) {
		t.Errorf("safety.js doesn't use the server's limit of %d", personaTextMaxLength)
	}
	if body := env.adminWebGet(t, "/app.js", nil).Body.String(); !strings.Contains(body, "[...reason].length > REASON_MAX_LENGTH") {
		t.Error("app.js doesn't check the reason by characters")
	}
}

// The CSP blocks these, and user text must never be parsed as markup.
func TestAdminPagesAvoidInlineAndHTMLSinks(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, path := range []string{"/", "/app.js", "/dom.js", "/parts.js", "/people.js", "/plans.js", "/safety.js", "/views.js"} {
		body := env.adminWebGet(t, path, nil).Body.String()
		for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", " style=", "<style", "onclick=", "onerror="} {
			if strings.Contains(body, banned) {
				t.Errorf("%s contains %q", path, banned)
			}
		}
	}
}

// Ad blockers hide elements by names like ad-field and ad-btn, which once left
// the sign-in page without its form.
func TestAdminPagesAvoidAdBlockerNames(t *testing.T) {
	names := regexp.MustCompile(`\b(ad|ads|advert)[-_][a-z]+`)
	for _, file := range []string{"index.html", "app.css", "app.js", "dom.js", "parts.js", "people.js", "plans.js", "safety.js", "views.js"} {
		content, err := admin.Files.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := names.FindAllString(string(content), 3); found != nil {
			t.Errorf("%s uses names ad blockers hide: %q", file, found)
		}
	}
}
