package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/gin-gonic/gin"
)

const (
	adminTestHost   = "admin.example"
	adminTestOrigin = "https://admin.example"
	adminTestEmail  = "operator@example.test"
	memberTestEmail = "member@example.test"
)

type adminTestEnv struct {
	repo     *EventRepository
	auth     *AuthHandler
	sender   *recordingEmailSender
	sessions *AdminSessionHandler
	engine   *gin.Engine
	handler  http.Handler
	push     *mockPushSender
	adminID  int64
	// pending holds background sends until a test runs them, when hold is set.
	hold    bool
	pending []func()
}

func setupAdminTestEnv(t *testing.T) *adminTestEnv {
	t.Helper()
	t.Setenv("ADMIN_HOST", adminTestHost)
	if _, set := os.LookupEnv("ADMIN_COOKIE_INSECURE"); !set {
		t.Setenv("ADMIN_COOKIE_INSECURE", "")
	}
	if _, set := os.LookupEnv("DEV_LOGIN_ENABLED"); !set {
		t.Setenv("DEV_LOGIN_ENABLED", "")
	}
	base := setupAuthTestEnv(t, nil, nil)
	env := &adminTestEnv{repo: base.repo, auth: base.handler, sender: &recordingEmailSender{}, push: &mockPushSender{}}
	env.auth.emailSender = env.sender

	ctx := context.Background()
	admin, err := env.repo.CreateUserWithPassword(ctx, "Operator", adminTestEmail, "x")
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	env.adminID = admin.ID
	if err := env.repo.GrantAdmin(ctx, admin.ID, nil); err != nil {
		t.Fatalf("grant admin: %v", err)
	}
	if _, err := env.repo.CreateUserWithPassword(ctx, "Member", memberTestEmail, "x"); err != nil {
		t.Fatalf("create member: %v", err)
	}

	sessions := NewAdminSessionHandler(env.auth)
	sessions.background = func(job func()) {
		if env.hold {
			env.pending = append(env.pending, job)
			return
		}
		job()
	}
	sessions.verifyFailureTime = 0
	hub := NewChatHub(env.repo, env.auth.signer, env.push)
	go hub.Run()
	env.sessions, env.engine = sessions, setupAdminRouter(sessions, hub)
	public := setupRouter(NewEventHandler(env.repo, hub), env.auth, NewProfileHandler(env.repo, hub), hub, NewPushHandler(env.repo, nil), env.auth.signer)
	env.handler = hostDispatcher(public, env.engine)
	return env
}

func TestAdminPanicKeepsSessionTokenOutOfLogsAndSentry(t *testing.T) {
	var mu sync.Mutex
	var sentryBodies bytes.Buffer
	sentryServer := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = sentryBodies.ReadFrom(r.Body)
	}))
	defer sentryServer.Close()
	t.Setenv("SENTRY_DSN", strings.Replace(sentryServer.URL, "://", "://key@", 1)+"/1")
	flush := initSentry()
	if flush == nil {
		t.Fatal("sentry did not start")
	}
	defer sentry.CurrentHub().BindClient(nil)

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	oldWriter, oldErrorWriter := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = &logs, &logs
	defer func() { gin.DefaultWriter, gin.DefaultErrorWriter = oldWriter, oldErrorWriter }()

	env := setupAdminTestEnv(t)
	gin.SetMode(gin.DebugMode) // gin.Recovery dumps the most in debug mode
	defer gin.SetMode(gin.TestMode)
	brokenPipe := &net.OpError{Op: "write", Err: os.NewSyscallError("write", syscall.EPIPE)}
	env.engine.GET("/panic", func(*gin.Context) { panic(errors.New("admin panic marker")) })
	env.engine.GET("/broken-pipe", func(*gin.Context) { panic(brokenPipe) })
	env.engine.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })
	cookie := env.signIn(t)

	rec := env.do(t, adminRequest{method: http.MethodGet, path: "/panic?q=query-secret", cookie: cookie})
	expectStatus(t, "panic", rec, http.StatusInternalServerError)
	if !json.Valid(rec.Body.Bytes()) {
		t.Errorf("panic body = %q, want JSON", rec.Body)
	}
	for _, want := range []string{`server: panic recovered: GET "/panic" (*errors.errorString)`, "admin_session_test.go"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
	env.do(t, adminRequest{method: http.MethodGet, path: "/broken-pipe", cookie: cookie})
	if !strings.Contains(logs.String(), `client went away: GET "/broken-pipe"`) {
		t.Errorf("broken pipe not logged:\n%s", logs.String())
	}
	func() {
		defer func() {
			if got := recover(); got != http.ErrAbortHandler {
				t.Errorf("abort panic became %v", got)
			}
		}()
		env.do(t, adminRequest{method: http.MethodGet, path: "/abort", cookie: cookie})
	}()

	flush()
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(sentryBodies.String(), "admin panic marker") {
		t.Fatal("sentry got no event for the panic")
	}
	for name, output := range map[string]string{"log": logs.String(), "sentry": sentryBodies.String()} {
		if strings.Contains(output, cookie.Value) {
			t.Errorf("%s contains the session token", name)
		}
	}
	if strings.Contains(logs.String(), "query-secret") {
		t.Error("log contains the query string")
	}
}

type adminRequest struct {
	method, host, path string
	body               any
	origin             string
	cookie             *http.Cookie
	ip                 string
}

func (env *adminTestEnv) do(t *testing.T, in adminRequest) *httptest.ResponseRecorder {
	t.Helper()
	var payload bytes.Buffer
	if in.body != nil {
		if err := json.NewEncoder(&payload).Encode(in.body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(in.method, in.path, &payload)
	req.Host = in.host
	if req.Host == "" {
		req.Host = adminTestHost
	}
	if in.origin != "" {
		req.Header.Set("Origin", in.origin)
	}
	if in.cookie != nil {
		req.AddCookie(in.cookie)
	}
	if in.ip != "" {
		req.Header.Set("Fly-Client-IP", in.ip)
	}
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	return rec
}

func (env *adminTestEnv) post(t *testing.T, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodPost, path: path, body: body, origin: adminTestOrigin})
}

func (env *adminTestEnv) session(t *testing.T, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodGet, path: "/api/session", cookie: cookie})
}

// storeCode gives email an open code without going through a start request.
func (env *adminTestEnv) storeCode(t *testing.T, email, code string) {
	t.Helper()
	if _, err := env.repo.CreateEmailLoginCode(context.Background(), adminLoginCodes, email, env.sessions.hashCode(email, code), env.auth.clock()); err != nil {
		t.Fatalf("store code: %v", err)
	}
}

func (env *adminTestEnv) signIn(t *testing.T) *http.Cookie {
	t.Helper()
	env.storeCode(t, adminTestEmail, "123456")
	rec := env.post(t, "/api/session/verify", gin.H{"email": adminTestEmail, "code": "123456"})
	if rec.Code != http.StatusOK {
		t.Fatalf("sign in: %d %s", rec.Code, rec.Body)
	}
	return onlyCookie(t, rec)
}

func onlyCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %v, want exactly one", cookies)
	}
	return cookies[0]
}

func expectStatus(t *testing.T, label string, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status = %d (%s), want %d", label, rec.Code, rec.Body, want)
	}
}

const adminVerifyFailedBody = `{"error":"Check the code and try again."}`

func TestAdminRoutesNotFoundOnPublicHost(t *testing.T) {
	t.Setenv("DEV_LOGIN_ENABLED", "1")
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	for _, host := range []string{"api.example", "who-else-is-free-server.fly.dev", "admin.example.evil.test", "xadmin.example", "[::1]:8080"} {
		for _, path := range []string{"/api/session", "/api/admin/personas", "/api/admin/personas/events", "/api/admin/personas/events/1/workspace", "/people", "/sign-in", "/app.js"} {
			rec := env.do(t, adminRequest{method: http.MethodGet, host: host, path: path, cookie: cookie})
			expectStatus(t, host+path, rec, http.StatusNotFound)
		}
		for _, path := range []string{"/api/session/start", "/api/session/verify", "/api/session/dev", "/api/admin/personas"} {
			rec := env.do(t, adminRequest{method: http.MethodPost, host: host, path: path, origin: adminTestOrigin, body: gin.H{}})
			expectStatus(t, host+path, rec, http.StatusNotFound)
		}
	}
}

func TestAdminHostIgnoresForwardedHost(t *testing.T) {
	env := setupAdminTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.Host = "api.example"
	req.Header.Set("X-Forwarded-Host", adminTestHost)
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	expectStatus(t, "forwarded host", rec, http.StatusNotFound)
}

func TestIsAdminHost(t *testing.T) {
	for _, tc := range []struct {
		configured, host string
		want             bool
	}{
		{"admin.example", "admin.example", true},
		{" Admin.Example ", "ADMIN.example:8080", true},
		{"admin.localhost:8080", "admin.localhost", true},
		{"admin.example", "api.example", false},
		{"admin.example", "", false},
		{"", "", false},
		{"", ":8080", false},
		{"", "admin.example", false},
	} {
		t.Setenv("ADMIN_HOST", tc.configured)
		if got := isAdminHost(&http.Request{Host: tc.host}); got != tc.want {
			t.Errorf("ADMIN_HOST=%q Host=%q: got %v, want %v", tc.configured, tc.host, got, tc.want)
		}
	}
}

func TestAdminHostRejectsAnythingButAHostname(t *testing.T) {
	for _, configured := range []string{
		"https://admin.example", "http://admin.localhost:8080", "admin.example/", "admin.example/app",
		"https:", "admin.example:", "admin.example:https", "admin.example:70000", "operator@admin.example",
		"admin example", "admin.example,api.example", ":8080", "admin..example",
	} {
		t.Setenv("ADMIN_HOST", configured)
		if got := adminHostname(); got != "" {
			t.Errorf("ADMIN_HOST=%q: hostname = %q, want the dashboard off", configured, got)
		}
	}
	for configured, want := range map[string]string{
		"admin.localhost": "admin.localhost", "Admin.Example:8443": "admin.example", "localhost": "localhost",
		"127.0.0.1:8080": "127.0.0.1", "[::1]:8080": "::1", "admin-1.example.": "admin-1.example.",
	} {
		t.Setenv("ADMIN_HOST", configured)
		if got := adminHostname(); got != want {
			t.Errorf("ADMIN_HOST=%q: hostname = %q, want %q", configured, got, want)
		}
	}
}

func TestAdminHostIsLoggedAtStartup(t *testing.T) {
	t.Setenv("ADMIN_COOKIE_INSECURE", "")
	auth := setupAuthTestEnv(t, nil, nil).handler
	startup := func(configured string) string {
		t.Setenv("ADMIN_HOST", configured)
		var logs bytes.Buffer
		log.SetOutput(&logs)
		defer log.SetOutput(os.Stderr)
		setupAdminRouter(NewAdminSessionHandler(auth), nil)
		return logs.String()
	}

	got := startup("https://admin.example")
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "WARNING") || !strings.Contains(got, "ADMIN_HOST") ||
		!strings.Contains(got, "admin.example.com") || !strings.Contains(got, "off") {
		t.Errorf("invalid value logged %q, want one warning naming ADMIN_HOST and the expected form", got)
	}
	got = startup(" Admin.Example:8443 ")
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "admin.example") || strings.Contains(got, "WARNING") {
		t.Errorf("valid value logged %q, want one line naming the host", got)
	}
	if got = startup(""); got != "" {
		t.Errorf("unset value logged %q, want nothing", got)
	}
}

func TestPublicRoutesNotFoundOnAdminHost(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, path := range []string{"/api/events", "/health", "/metrics", "/api/ws", "/api/admin/analytics", "/p/abcdefgh", "/.well-known/assetlinks.json"} {
		expectStatus(t, path, env.do(t, adminRequest{method: http.MethodGet, path: path}), http.StatusNotFound)
	}
	for _, path := range []string{"/api/email-login/start", "/api/session/refresh", "/api/event-covers", "/api/dev-login"} {
		expectStatus(t, path, env.post(t, path, gin.H{}), http.StatusNotFound)
	}
	expectStatus(t, "events on public host", env.do(t, adminRequest{method: http.MethodGet, host: "api.example", path: "/api/events"}), http.StatusOK)
}

func TestAdminHostServesCoverImages(t *testing.T) {
	env := setupAdminTestEnv(t)
	dir := t.TempDir()
	t.Setenv("EVENT_COVERS_DIR", dir)
	sessions := NewAdminSessionHandler(env.auth)
	env.handler = hostDispatcher(http.NotFoundHandler(), setupAdminRouter(sessions, nil))

	const id = "0b7c5f0e-7a52-4c39-9d0c-3f2f7e0c1a11"
	if _, err := env.repo.db.Exec(`INSERT INTO event_cover_uploads (id, user_id) VALUES (?, ?)`, id, env.adminID); err != nil {
		t.Fatalf("insert cover: %v", err)
	}
	if err := os.WriteFile(dir+"/"+id+".jpg", []byte("jpeg"), 0o600); err != nil {
		t.Fatalf("write cover: %v", err)
	}
	rec := env.do(t, adminRequest{method: http.MethodGet, path: "/api/event-covers/" + id})
	expectStatus(t, "uploaded cover", rec, http.StatusOK)
	if rec.Body.String() != "jpeg" {
		t.Fatalf("cover body = %q", rec.Body)
	}
	expectStatus(t, "covers listing", env.do(t, adminRequest{method: http.MethodGet, path: "/assets/covers/"}), http.StatusNotFound)

	entries, err := os.ReadDir(coverAssetsDir())
	if err != nil || len(entries) == 0 {
		t.Skip("catalog covers are not downloaded")
	}
	expectStatus(t, "catalog cover", env.do(t, adminRequest{method: http.MethodGet, path: "/assets/covers/" + entries[0].Name()}), http.StatusOK)
}

func TestAdminHostHasNoWildcardCORS(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		for _, path := range []string{"/api/session", "/api/session/start", "/api/admin/personas", "/assets/covers/none.png", "/missing"} {
			rec := env.do(t, adminRequest{method: method, path: path, origin: "https://evil.test"})
			for name := range rec.Header() {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("%s %s: unexpected header %s", method, path, name)
				}
			}
		}
	}
}

func TestAdminSecurityHeaders(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, tc := range []struct {
		method, path string
		status       int
		noStore      bool
	}{
		{http.MethodGet, "/api/session", http.StatusUnauthorized, true},
		{http.MethodPost, "/api/session/start", http.StatusForbidden, true},
		{http.MethodGet, "/api/admin/personas", http.StatusUnauthorized, true},
		{http.MethodGet, "/api/admin/missing", http.StatusNotFound, true},
		{http.MethodGet, "/api/session/", http.StatusNotFound, true},
		{http.MethodGet, "/missing", http.StatusNotFound, false},
	} {
		rec := env.do(t, adminRequest{method: tc.method, path: tc.path})
		expectStatus(t, tc.path, rec, tc.status)
		want := map[string]string{
			"X-Robots-Tag":            "noindex",
			"Content-Security-Policy": "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'",
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "no-referrer",
			"Cache-Control":           "",
		}
		if tc.noStore {
			want["Cache-Control"] = "no-store"
		}
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("%s: %s = %q, want %q", tc.path, name, got, value)
			}
		}
	}
}

func TestSessionStartDoesNotRevealAdmins(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, email := range []string{memberTestEmail, "nobody@example.test", " Operator@Example.test "} {
		rec := env.post(t, "/api/session/start", gin.H{"email": email})
		if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"sent"}` {
			t.Fatalf("%s: %d %s", email, rec.Code, rec.Body)
		}
	}
	if len(env.sender.sent) != 1 || env.sender.sent[0].to != adminTestEmail {
		t.Fatalf("sent = %+v, want one code to the admin", env.sender.sent)
	}
	rec := env.post(t, "/api/session/verify", gin.H{"email": adminTestEmail, "code": env.sender.last(t).code})
	expectStatus(t, "emailed code", rec, http.StatusOK)
}

// The answer must be written before anything that depends on the address runs.
func TestSessionStartAnswersBeforeAnyLookup(t *testing.T) {
	env := setupAdminTestEnv(t)
	env.hold = true
	expectStatus(t, "start", env.post(t, "/api/session/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	if len(env.pending) != 1 || len(env.sender.sent) != 0 || countRows(t, env.repo, `SELECT COUNT(*) FROM admin_login_codes`) != 0 {
		t.Fatal("start did address-specific work before answering")
	}
	env.pending[0]() // the request is over: the job must not depend on its context
	if len(env.sender.sent) != 1 {
		t.Fatal("background job sent no code")
	}
}

func (env *adminTestEnv) app(t *testing.T, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodPost, host: "api.example", path: path, body: body})
}

// Anyone can ask for an admin code for any address. That must not cost the
// owner their app code or any of their app allowance.
func TestAdminStartLeavesAppSignInAlone(t *testing.T) {
	for _, email := range []string{adminTestEmail, memberTestEmail} {
		env := setupAdminTestEnv(t)
		expectStatus(t, "app start", env.app(t, "/api/email-login/start", gin.H{"email": email}), http.StatusOK)
		appCode := env.sender.last(t).code
		expectStatus(t, "admin start", env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusOK)
		if n := countRows(t, env.repo, `SELECT COUNT(*) FROM email_login_codes WHERE email = ?`, email); n != 1 {
			t.Fatalf("%s: app codes = %d, want 1", email, n)
		}
		expectStatus(t, "app verify", env.app(t, "/api/email-login/verify", gin.H{"email": email, "code": appCode}), http.StatusOK)

		env = setupAdminTestEnv(t)
		expectStatus(t, "admin start first", env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusOK)
		expectStatus(t, "app start after it", env.app(t, "/api/email-login/start", gin.H{"email": email}), http.StatusOK)
	}
}

func TestAppStartLeavesAdminCodeAlone(t *testing.T) {
	env := setupAdminTestEnv(t)
	expectStatus(t, "admin start", env.post(t, "/api/session/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	adminCode := env.sender.last(t).code
	expectStatus(t, "app start", env.app(t, "/api/email-login/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	expectStatus(t, "admin verify", env.post(t, "/api/session/verify", gin.H{"email": adminTestEmail, "code": adminCode}), http.StatusOK)
}

func TestSessionCodesAreNotInterchangeableWithAppCodes(t *testing.T) {
	env := setupAdminTestEnv(t)
	expectStatus(t, "app start", env.app(t, "/api/email-login/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	expectStatus(t, "app code at admin verify", env.post(t, "/api/session/verify", gin.H{"email": adminTestEmail, "code": env.sender.last(t).code}), http.StatusUnauthorized)

	env = setupAdminTestEnv(t)
	expectStatus(t, "admin start", env.post(t, "/api/session/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	expectStatus(t, "admin code at app verify", env.app(t, "/api/email-login/verify", gin.H{"email": adminTestEmail, "code": env.sender.last(t).code}), http.StatusUnauthorized)

	if env.sessions.hashCode(adminTestEmail, "123456") == env.auth.hashEmailLoginCode(adminTestEmail, "123456") {
		t.Fatal("app and admin codes hash alike")
	}
}

// After an admin start, no public answer may tell an admin's address from
// another one, however many codes are tried.
func TestSessionStartDoesNotRevealAdminsThroughVerify(t *testing.T) {
	env := setupAdminTestEnv(t)
	answers := func(email string) string {
		var all strings.Builder
		expectStatus(t, "start", env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusOK)
		guess := gin.H{"email": email, "code": "000000"}
		if email == adminTestEmail {
			guess["code"] = wrongCode(env.sender.last(t).code)
		}
		rec := env.app(t, "/api/email-login/verify", guess)
		fmt.Fprintln(&all, "app", rec.Code, rec.Body)
		for range emailCodeMaxAttempts + 1 {
			rec := env.post(t, "/api/session/verify", guess)
			fmt.Fprintln(&all, "admin", rec.Code, rec.Body, rec.Header())
		}
		return all.String()
	}
	admin := answers(adminTestEmail)
	for _, email := range []string{memberTestEmail, "nobody@example.test"} {
		if got := answers(email); got != admin {
			t.Fatalf("%s answers\n%s\nadmin address answers\n%s", email, got, admin)
		}
	}
}

func TestRejectedSessionCodesTakeTheSameTime(t *testing.T) {
	env := setupAdminTestEnv(t)
	env.sessions.verifyFailureTime = 50 * time.Millisecond
	env.storeCode(t, adminTestEmail, "123456")
	for _, email := range []string{adminTestEmail, memberTestEmail, "nobody@example.test", "malformed"} {
		started := time.Now()
		expectStatus(t, email, env.post(t, "/api/session/verify", gin.H{"email": email, "code": "654321"}), http.StatusUnauthorized)
		if took := time.Since(started); took < env.sessions.verifyFailureTime {
			t.Errorf("%s answered after %v, want at least %v", email, took, env.sessions.verifyFailureTime)
		}
	}
}

// A client that holds its body back must not use up the time every rejected
// code takes, which would leave the bare database timing visible.
func TestRejectedSessionCodeTimeStartsAfterTheBody(t *testing.T) {
	env := setupAdminTestEnv(t)
	const floor = 60 * time.Millisecond
	env.sessions.verifyFailureTime = floor
	server := httptest.NewServer(env.handler)
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	body := `{"email":"operator@example.test","code":"654321"}`
	fmt.Fprintf(conn, "POST /api/session/verify HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nContent-Length: %d\r\n\r\n",
		adminTestHost, adminTestOrigin, len(body))
	time.Sleep(floor + floor/2)
	sent := time.Now()
	fmt.Fprint(conn, body)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	took := time.Since(sent)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if took < floor {
		t.Fatalf("answered %v after the body, want at least %v", took, floor)
	}
}

func TestVerifyFailureWait(t *testing.T) {
	const floor = 300 * time.Millisecond
	for elapsed, want := range map[time.Duration]time.Duration{
		0:                      floor,
		2 * time.Millisecond:   298 * time.Millisecond,
		350 * time.Millisecond: 250 * time.Millisecond,
		650 * time.Millisecond: 250 * time.Millisecond,
	} {
		if got := verifyFailureWait(elapsed, floor); got != want {
			t.Errorf("after %v: wait %v, want %v", elapsed, got, want)
		}
	}
	if got := verifyFailureWait(time.Second, 0); got != 0 {
		t.Errorf("without a floor: wait %v", got)
	}
}

func TestBlockedIPDoesNotUseUpAddressAllowance(t *testing.T) {
	env := setupAdminTestEnv(t)
	start := func(ip, email string) *httptest.ResponseRecorder {
		return env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/start", origin: adminTestOrigin, ip: ip, body: gin.H{"email": email}})
	}
	for i := range 20 {
		expectStatus(t, "use up the IP", start("5.6.7.8", fmt.Sprintf("guess%d@example.test", i)), http.StatusOK)
	}
	expectStatus(t, "blocked IP", start("5.6.7.8", adminTestEmail), http.StatusTooManyRequests)
	expectStatus(t, "the admin", start("9.9.9.9", adminTestEmail), http.StatusOK)
}

func TestSessionStartFailedSendKeepsAllowance(t *testing.T) {
	env := setupAdminTestEnv(t)
	env.sender.fails = errors.New("provider down")
	expectStatus(t, "start", env.post(t, "/api/session/start", gin.H{"email": adminTestEmail}), http.StatusOK)
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM admin_login_codes`); n != 0 {
		t.Fatalf("unsent codes kept: %d", n)
	}
}

type panickingEmailSender struct{}

func (panickingEmailSender) SendLoginCode(_ context.Context, to, code string) error {
	panic("cannot send " + code + " to " + to)
}

func TestSessionStartHidesDeliveryProblems(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	for name, arrange := range map[string]func(*adminTestEnv){
		"send fails":         func(env *adminTestEnv) { env.sender.fails = errors.New("provider down") },
		"sender panics":      func(env *adminTestEnv) { env.auth.emailSender = panickingEmailSender{} },
		"no sender":          func(env *adminTestEnv) { env.auth.emailSender = nil },
		"server daily cap":   func(env *adminTestEnv) { env.sessions.limits.global.maxKeys = 0 },
		"database is closed": func(env *adminTestEnv) { env.repo.db.Close() },
		"address daily cap": func(env *adminTestEnv) {
			for range emailCodesPerAddressPerDay {
				env.storeCode(t, adminTestEmail, "111111")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := setupAdminTestEnv(t)
			arrange(env)
			logs.Reset()
			rec := env.post(t, "/api/session/start", gin.H{"email": adminTestEmail})
			if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"sent"}` {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			if len(env.sender.sent) != 0 {
				t.Fatalf("sent %d codes", len(env.sender.sent))
			}
			if !strings.Contains(logs.String(), "admin session") {
				t.Fatal("the failure was not logged")
			}
			if strings.Contains(logs.String(), "@") {
				t.Fatalf("log contains an address: %s", logs.String())
			}
		})
	}
}

func TestSessionStartLimitsApplyToEveryAddress(t *testing.T) {
	for _, email := range []string{adminTestEmail, "nobody@example.test"} {
		env := setupAdminTestEnv(t)
		expectStatus(t, "first", env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusOK)
		expectStatus(t, "second", env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusTooManyRequests)
		now := env.auth.clock()
		for i := 1; i <= 5; i++ {
			want := http.StatusOK
			if i == 5 { // the sixth within the hour, counting the first
				want = http.StatusTooManyRequests
			}
			env.auth.now = func() time.Time { return now.Add(time.Duration(i) * 61 * time.Second) }
			expectStatus(t, fmt.Sprintf("minute %d", i), env.post(t, "/api/session/start", gin.H{"email": email}), want)
		}
	}

	env := setupAdminTestEnv(t)
	for i := range 21 {
		want := http.StatusOK
		if i == 20 {
			want = http.StatusTooManyRequests
		}
		rec := env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/start", origin: adminTestOrigin,
			ip: "5.6.7.8", body: gin.H{"email": fmt.Sprintf("guess%d@example.test", i)}})
		expectStatus(t, fmt.Sprintf("request %d from one address", i), rec, want)
	}
	// The per-IP limit is the one the app shares.
	rec := env.do(t, adminRequest{method: http.MethodPost, host: "api.example", path: "/api/email-login/start",
		ip: "5.6.7.8", body: gin.H{"email": "someone@example.test"}})
	expectStatus(t, "app start from the same address", rec, http.StatusTooManyRequests)
}

func TestSessionStartRejectsInvalidEmail(t *testing.T) {
	env := setupAdminTestEnv(t)
	for _, email := range []string{"", "operator", "Op <operator@example.test>"} {
		expectStatus(t, email, env.post(t, "/api/session/start", gin.H{"email": email}), http.StatusBadRequest)
	}
}

func TestVerifyNonAdminCreatesNoUser(t *testing.T) {
	env := setupAdminTestEnv(t)
	users := countRows(t, env.repo, `SELECT COUNT(*) FROM users`)
	for _, email := range []string{"nobody@example.test", memberTestEmail} {
		env.storeCode(t, email, "123456")
		rec := env.post(t, "/api/session/verify", gin.H{"email": email, "code": "123456"})
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != adminVerifyFailedBody || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("%s: %d %s, cookies %v", email, rec.Code, rec.Body, rec.Result().Cookies())
		}
	}
	if got := countRows(t, env.repo, `SELECT COUNT(*) FROM users`); got != users {
		t.Fatalf("users = %d, want %d", got, users)
	}
	if got := countRows(t, env.repo, `SELECT COUNT(*) FROM admin_sessions`); got != 0 {
		t.Fatalf("sessions = %d, want 0", got)
	}
}

func TestVerifySessionFailuresLookAlike(t *testing.T) {
	env := setupAdminTestEnv(t)
	verify := func(label, email, code string) {
		t.Helper()
		rec := env.post(t, "/api/session/verify", gin.H{"email": email, "code": code})
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != adminVerifyFailedBody {
			t.Fatalf("%s: %d %s", label, rec.Code, rec.Body)
		}
	}
	verify("no code requested", adminTestEmail, "123456")
	verify("malformed code", adminTestEmail, "12")
	verify("empty", "", "")
	env.storeCode(t, adminTestEmail, "123456")
	for range emailCodeMaxAttempts {
		verify("wrong code", adminTestEmail, "654321")
	}
	verify("right code after too many attempts", adminTestEmail, "123456")
	env.storeCode(t, adminTestEmail, "123456")
	if _, err := env.repo.db.Exec(`UPDATE admin_login_codes SET expires_at = '2020-01-01 00:00:00'`); err != nil {
		t.Fatalf("expire code: %v", err)
	}
	verify("expired code", adminTestEmail, "123456")

	env.signIn(t)
	verify("used code", adminTestEmail, "123456")
}

func TestSessionCookieAttributes(t *testing.T) {
	env := setupAdminTestEnv(t)
	env.storeCode(t, adminTestEmail, "123456")
	rec := env.post(t, "/api/session/verify", gin.H{"email": adminTestEmail, "code": "123456"})
	expectStatus(t, "verify", rec, http.StatusOK)
	want := fmt.Sprintf(`{"user":{"id":%d,"name":"Operator","email":"operator@example.test"}}`, env.adminID)
	if rec.Body.String() != want {
		t.Fatalf("body = %s, want %s", rec.Body, want)
	}
	cookie := onlyCookie(t, rec)
	if cookie.Name != "__Host-weif_admin" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.Path != "/" || cookie.MaxAge != 43200 || cookie.Domain != "" {
		t.Fatalf("cookie = %s", rec.Header().Get("Set-Cookie"))
	}
	if countRows(t, env.repo, `SELECT COUNT(*) FROM admin_sessions WHERE token_hash = ?`, cookie.Value) != 0 {
		t.Fatal("the session token is stored unhashed")
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM admin_sessions WHERE token_hash = ? AND user_id = ?
		AND unixepoch(expires_at) - unixepoch(created_at) = 43200`, hashRefreshToken(cookie.Value), env.adminID); n != 1 {
		t.Fatalf("stored sessions = %d, want one lasting 12 hours", n)
	}
	rec = env.session(t, cookie)
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("session = %d %s", rec.Code, rec.Body)
	}
}

func TestInsecureSessionCookieForLocalDev(t *testing.T) {
	t.Setenv("ADMIN_COOKIE_INSECURE", "1")
	env := setupAdminTestEnv(t)
	t.Setenv("ADMIN_HOST", "admin.localhost")
	env.storeCode(t, adminTestEmail, "123456")
	rec := env.do(t, adminRequest{method: http.MethodPost, host: "admin.localhost:8080", path: "/api/session/verify",
		origin: "http://admin.localhost:8080", body: gin.H{"email": adminTestEmail, "code": "123456"}})
	expectStatus(t, "verify", rec, http.StatusOK)
	cookie := onlyCookie(t, rec)
	if cookie.Name != "weif_admin" || cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %s", rec.Header().Get("Set-Cookie"))
	}
	rec = env.do(t, adminRequest{method: http.MethodGet, host: "admin.localhost:8080", path: "/api/session", cookie: cookie})
	expectStatus(t, "session", rec, http.StatusOK)
}

func TestInsecureSessionCookieIgnoredOnRealHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "admin.localhost": true, "Admin.LOCALHOST:8080": true,
		"admin.example": false, "notlocalhost": false, "admin.localhost.example": false, "": false,
	} {
		t.Setenv("ADMIN_COOKIE_INSECURE", "1")
		t.Setenv("ADMIN_HOST", host)
		if got := adminCookieInsecure(); got != want {
			t.Errorf("ADMIN_HOST=%q: insecure = %v, want %v", host, got, want)
		}
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	env := setupAdminTestEnv(t) // sets ADMIN_HOST to a real hostname
	if !strings.Contains(logs.String(), "ignoring ADMIN_COOKIE_INSECURE") {
		t.Fatalf("no warning logged: %s", logs.String())
	}
	if cookie := env.signIn(t); cookie.Name != "__Host-weif_admin" || !cookie.Secure {
		t.Fatalf("cookie = %v", cookie)
	}
	rec := env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/logout", origin: "http://" + adminTestHost})
	expectStatus(t, "http origin", rec, http.StatusForbidden)
}

func TestSessionRejectsUnknownExpiredAndRenamedCookies(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	expectStatus(t, "no cookie", env.session(t, nil), http.StatusUnauthorized)
	expectStatus(t, "unknown", env.session(t, &http.Cookie{Name: cookie.Name, Value: "guess"}), http.StatusUnauthorized)
	expectStatus(t, "hash as token", env.session(t, &http.Cookie{Name: cookie.Name, Value: hashRefreshToken(cookie.Value)}), http.StatusUnauthorized)
	expectStatus(t, "dev cookie name", env.session(t, &http.Cookie{Name: "weif_admin", Value: cookie.Value}), http.StatusUnauthorized)
	expectStatus(t, "valid", env.session(t, cookie), http.StatusOK)

	if _, err := env.repo.db.Exec(`UPDATE admin_sessions SET expires_at = ?`, sqliteTime(time.Now().Add(-time.Second))); err != nil {
		t.Fatalf("expire session: %v", err)
	}
	expectStatus(t, "expired", env.session(t, cookie), http.StatusUnauthorized)
	if n, err := env.repo.PurgeExpiredAdminSessions(context.Background(), time.Now()); err != nil || n != 1 {
		t.Fatalf("purged %d, %v; want 1", n, err)
	}
}

func TestSessionLogoutRevokes(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	other := env.signIn(t)
	rec := env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/logout", origin: adminTestOrigin, cookie: cookie})
	expectStatus(t, "logout", rec, http.StatusNoContent)
	if cleared := onlyCookie(t, rec); cleared.Name != cookie.Name || cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.Secure || cleared.Path != "/" {
		t.Fatalf("cookie not cleared: %s", rec.Header().Get("Set-Cookie"))
	}
	if got := rec.Header().Get("Clear-Site-Data"); got != `"cache"` {
		t.Fatalf("Clear-Site-Data = %q, want the browser cache cleared", got)
	}
	expectStatus(t, "revoked session", env.session(t, cookie), http.StatusUnauthorized)
	expectStatus(t, "other session", env.session(t, other), http.StatusOK)
	expectStatus(t, "logout without a session", env.post(t, "/api/session/logout", nil), http.StatusNoContent)
}

func TestSignInReplacesPresentedSession(t *testing.T) {
	env := setupAdminTestEnv(t)
	old := env.signIn(t)
	env.storeCode(t, adminTestEmail, "123456")
	rec := env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/verify", origin: adminTestOrigin, cookie: old,
		body: gin.H{"email": adminTestEmail, "code": "123456"}})
	expectStatus(t, "verify", rec, http.StatusOK)
	if onlyCookie(t, rec).Value == old.Value {
		t.Fatal("sign-in kept the presented session token")
	}
	expectStatus(t, "old session", env.session(t, old), http.StatusUnauthorized)
}

func TestMutationRejectedWithoutAdminOrigin(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	for _, origin := range []string{"", "null", "https://evil.test", "http://admin.example", "https://admin.example:8080",
		"https://admin.example.evil.test", "https://admin.example/", "https://api.example"} {
		for _, path := range []string{"/api/session/start", "/api/session/verify", "/api/session/logout", "/api/admin/personas"} {
			rec := env.do(t, adminRequest{method: http.MethodPost, path: path, origin: origin, cookie: cookie, body: gin.H{"email": adminTestEmail}})
			expectStatus(t, fmt.Sprintf("%s from %q", path, origin), rec, http.StatusForbidden)
		}
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		expectStatus(t, method, env.do(t, adminRequest{method: method, path: "/api/admin/personas", cookie: cookie}), http.StatusForbidden)
	}
	if len(env.sender.sent) != 0 {
		t.Fatal("a rejected request sent a code")
	}
	expectStatus(t, "session survives rejected logout", env.session(t, cookie), http.StatusOK)

	t.Setenv("ADMIN_COOKIE_INSECURE", "1")
	t.Setenv("ADMIN_HOST", "admin.localhost")
	for origin, want := range map[string]int{
		"http://admin.localhost:8080":  http.StatusNoContent,
		"http://admin.localhost:9999":  http.StatusForbidden,
		"http://admin.localhost":       http.StatusForbidden,
		"https://admin.localhost:8080": http.StatusForbidden,
		"http://evil.test:8080":        http.StatusForbidden,
	} {
		rec := env.do(t, adminRequest{method: http.MethodPost, host: "admin.localhost:8080", path: "/api/session/logout", origin: origin})
		expectStatus(t, "local dev from "+origin, rec, want)
	}
}

func TestRemovedAdminLosesSession(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	expectStatus(t, "before", env.session(t, cookie), http.StatusOK)
	if _, err := env.repo.db.Exec(`DELETE FROM admin_users WHERE user_id = ?`, env.adminID); err != nil {
		t.Fatalf("remove admin: %v", err)
	}
	expectStatus(t, "after", env.session(t, cookie), http.StatusUnauthorized)
}

func TestAdminSessionMiddlewareSetsUserID(t *testing.T) {
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	r := gin.New()
	r.GET("/who", adminSessionMiddleware(env.repo), func(c *gin.Context) {
		c.String(http.StatusOK, "%d", c.GetInt64("adminUserID"))
	})
	req := httptest.NewRequest(http.MethodGet, "/who", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Body.String() != fmt.Sprint(env.adminID) {
		t.Fatalf("adminUserID = %s, want %d", rec.Body, env.adminID)
	}
}

func TestDevSession(t *testing.T) {
	env := setupAdminTestEnv(t)
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", adminTestEmail)
	expectStatus(t, "disabled", env.post(t, "/api/session/dev", nil), http.StatusNotFound)

	t.Setenv("DEV_LOGIN_ENABLED", "1")
	env = setupAdminTestEnv(t)
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "unknown@example.test,"+memberTestEmail)
	expectStatus(t, "no bootstrap admin", env.post(t, "/api/session/dev", nil), http.StatusUnauthorized)
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "unknown@example.test,"+memberTestEmail+", Operator@example.test")
	rec := env.post(t, "/api/session/dev", nil)
	expectStatus(t, "dev sign-in", rec, http.StatusOK)
	expectStatus(t, "session", env.session(t, onlyCookie(t, rec)), http.StatusOK)
	expectStatus(t, "no origin", env.do(t, adminRequest{method: http.MethodPost, path: "/api/session/dev"}), http.StatusForbidden)
}
