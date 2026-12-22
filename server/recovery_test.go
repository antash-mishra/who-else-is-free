package main

import (
	"bufio"
	"bytes"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// hijackableRecorder notes anything written to it after it was taken over.
type hijackableRecorder struct {
	*httptest.ResponseRecorder
	hijacked, wroteAfter bool
}

func (r *hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	r.hijacked = true
	return nil, nil, nil
}

func (r *hijackableRecorder) WriteHeader(code int) {
	r.wroteAfter = r.wroteAfter || r.hijacked
	r.ResponseRecorder.WriteHeader(code)
}

func (r *hijackableRecorder) Write(data []byte) (int, error) {
	r.wroteAfter = r.wroteAfter || r.hijacked
	return r.ResponseRecorder.Write(data)
}

// The chat socket carries its session token in the query string, so a crash
// log must not hold the request line or the headers.
func TestPublicPanicKeepsSecretsOutOfLogs(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	oldWriter, oldErrorWriter := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter, gin.DefaultErrorWriter = &logs, &logs
	defer func() { gin.DefaultWriter, gin.DefaultErrorWriter = oldWriter, oldErrorWriter }()

	env := setupAdminTestEnv(t)
	gin.SetMode(gin.DebugMode) // gin.Recovery dumps the most in debug mode
	defer gin.SetMode(gin.TestMode)
	hub := NewChatHub(env.repo, env.auth.signer, env.push)
	public := setupRouter(NewEventHandler(env.repo, hub), env.auth, NewProfileHandler(env.repo, hub), hub, NewPushHandler(env.repo, nil), env.auth.signer)
	public.GET("/panic", func(*gin.Context) { panic("panic-value-secret") })
	public.GET("/hijacked", func(c *gin.Context) {
		if _, _, err := c.Writer.Hijack(); err != nil {
			t.Errorf("hijack: %v", err)
		}
		panic("panic-value-secret")
	})
	request := func(path string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, path+"?token=secret-value", nil)
		req.Header.Set("Cookie", "session=cookie-secret")
		return req
	}

	rec := httptest.NewRecorder()
	public.ServeHTTP(rec, request("/panic"))
	expectStatus(t, "panic", rec, http.StatusInternalServerError)

	taken := &hijackableRecorder{ResponseRecorder: httptest.NewRecorder()}
	public.ServeHTTP(taken, request("/hijacked"))
	if !taken.hijacked || taken.wroteAfter || taken.Body.Len() != 0 {
		t.Errorf("after a hijack: hijacked %v, wrote %v, body %q", taken.hijacked, taken.wroteAfter, taken.Body)
	}

	for _, want := range []string{`server: panic recovered: GET "/panic" (string)`, `server: panic recovered: GET "/hijacked" (string)`, "recovery_test.go"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
	for _, secret := range []string{"secret-value", "cookie-secret", "panic-value-secret"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("log contains %q", secret)
		}
	}
}
