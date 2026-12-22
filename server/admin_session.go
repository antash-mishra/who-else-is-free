package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	adminSessionTTL = 12 * time.Hour
	// The __Host- prefix makes browsers refuse the cookie unless it is Secure,
	// has Path=/ and no Domain, so another weifapp.com subdomain can't set it.
	adminSessionCookieName         = "__Host-weif_admin"
	adminInsecureSessionCookieName = "weif_admin"
	adminCodeSendTimeout           = 20 * time.Second
	adminSessionMaxBodyBytes       = 4 << 10
	// adminVerifyFailureTime is how long every rejected code takes to answer,
	// or a multiple of it if the work takes longer.
	// Counting an attempt on an open code writes to the database, and only
	// admins have codes, so a faster answer would mean "not an admin".
	adminVerifyFailureTime = 300 * time.Millisecond

	// adminUserIDKey holds the signed-in operator's user ID (int64) behind
	// adminSessionMiddleware: c.GetInt64(adminUserIDKey).
	adminUserIDKey = "adminUserID"
	adminUserKey   = "adminUser"
)

var ErrAdminSessionInvalid = errors.New("admin session is invalid or expired")

const createTableAdminSessions = `
CREATE TABLE IF NOT EXISTS admin_sessions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    created_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL,
    revoked_at DATETIME,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
`

func (r *EventRepository) ensureAdminSessionsTable(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, createTableAdminSessions); err != nil {
		return fmt.Errorf("create admin_sessions table: %w", err)
	}
	return nil
}

// adminSessionUser is the operator as the dashboard sees them.
type adminSessionUser struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// CreateAdminSession returns the raw token; only its hash is stored.
func (r *EventRepository) CreateAdminSession(ctx context.Context, userID int64, now time.Time) (string, error) {
	raw, err := newRefreshTokenValue()
	if err != nil {
		return "", err
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO admin_sessions (user_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?);
	`, userID, hashRefreshToken(raw), sqliteTime(now), sqliteTime(now.Add(adminSessionTTL))); err != nil {
		return "", fmt.Errorf("insert admin session: %w", err)
	}
	return raw, nil
}

// AdminSessionUser returns the operator behind a live session. Joining
// admin_users ends a session as soon as the admin grant is gone.
func (r *EventRepository) AdminSessionUser(ctx context.Context, raw string, now time.Time) (*adminSessionUser, error) {
	var user adminSessionUser
	err := r.db.QueryRowContext(ctx, `
		SELECT u.id, u.name, u.email
		FROM admin_sessions s
		JOIN admin_users a ON a.user_id = s.user_id
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.revoked_at IS NULL AND s.expires_at > ?;
	`, hashRefreshToken(raw), sqliteTime(now)).Scan(&user.ID, &user.Name, &user.Email)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAdminSessionInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("lookup admin session: %w", err)
	}
	return &user, nil
}

// RevokeAdminSession ends a session. Unknown tokens are ignored.
func (r *EventRepository) RevokeAdminSession(ctx context.Context, raw string, now time.Time) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE admin_sessions SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL;
	`, sqliteTime(now), hashRefreshToken(raw)); err != nil {
		return fmt.Errorf("revoke admin session: %w", err)
	}
	return nil
}

func (r *EventRepository) PurgeExpiredAdminSessions(ctx context.Context, now time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?;`, sqliteTime(now))
	if err != nil {
		return 0, fmt.Errorf("purge admin sessions: %w", err)
	}
	return res.RowsAffected()
}

// adminUserByEmail returns nil when the address has no account or its account
// is not an admin.
func (r *EventRepository) adminUserByEmail(ctx context.Context, email string) (*User, error) {
	user, err := r.GetUserByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	isAdmin, err := r.IsAdmin(ctx, user.ID)
	if err != nil || !isAdmin {
		return nil, err
	}
	return user, nil
}

func adminCookieInsecureRequested() bool {
	return strings.TrimSpace(os.Getenv("ADMIN_COOKIE_INSECURE")) == "1"
}

// adminCookieInsecure is for local dev, where the dashboard runs on plain
// http. A real hostname never gets it, whatever the environment says.
func adminCookieInsecure() bool {
	host := adminHostname()
	return adminCookieInsecureRequested() && (host == "localhost" || strings.HasSuffix(host, ".localhost"))
}

// adminSessionCookie has the same attributes when setting and clearing, or
// browsers would refuse to clear it.
func adminSessionCookie(value string, maxAge int) *http.Cookie {
	cookie := &http.Cookie{
		Name:     adminSessionCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	}
	if adminCookieInsecure() {
		cookie.Name = adminInsecureSessionCookieName
		cookie.Secure = false
	}
	return cookie
}

func adminSessionToken(r *http.Request) string {
	name := adminSessionCookieName
	if adminCookieInsecure() {
		name = adminInsecureSessionCookieName
	}
	cookie, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// adminSessionMiddleware lets only signed-in admins through and sets
// adminUserID. The admin grant is checked on every request.
func adminSessionMiddleware(repo *EventRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
		defer cancel()
		user, err := repo.AdminSessionUser(ctx, adminSessionToken(c.Request), time.Now())
		if errors.Is(err, ErrAdminSessionInvalid) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sign in to continue."})
			return
		}
		if err != nil {
			log.Printf("admin session: %v", err)
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong. Please try again."})
			return
		}
		c.Set(adminUserIDKey, user.ID)
		c.Set(adminUserKey, user)
		c.Next()
	}
}

// AdminSessionHandler signs operators in to the admin host. Codes and limits
// are separate from the app's email sign-in, so asking for an admin code never
// affects anyone's app sign-in. Only the per-IP limit is shared.
type AdminSessionHandler struct {
	auth   *AuthHandler
	limits *emailLoginLimits
	// background runs work that must not delay the answer. Tests replace it.
	background func(job func())
	// verifyFailureTime is adminVerifyFailureTime outside tests.
	verifyFailureTime time.Duration
}

func NewAdminSessionHandler(auth *AuthHandler) *AdminSessionHandler {
	if adminCookieInsecure() {
		log.Printf("WARNING: ADMIN_COOKIE_INSECURE is on — admin sessions work over plain http.")
	} else if adminCookieInsecureRequested() {
		log.Printf("WARNING: ignoring ADMIN_COOKIE_INSECURE — it only works when ADMIN_HOST is localhost or ends in .localhost.")
	}
	limits := newEmailLoginLimitsFromEnv()
	limits.perIPHour = auth.emailLimits.perIPHour
	return &AdminSessionHandler{
		auth:              auth,
		limits:            limits,
		background:        func(job func()) { go job() },
		verifyFailureTime: adminVerifyFailureTime,
	}
}

// verifyFailureWait pads a rejected code to the next multiple of floor, so
// work that runs past the floor doesn't show its real duration either.
func verifyFailureWait(elapsed, floor time.Duration) time.Duration {
	if floor <= 0 {
		return 0
	}
	return floor - elapsed%floor
}

// allowStart checks the per-IP limit first: a blocked IP must not go on using
// up the allowance of the addresses it asks for.
func (h *AdminSessionHandler) allowStart(email, clientIP string, now time.Time) bool {
	return h.limits.perIPHour.Allow(clientIP, now) &&
		h.limits.perEmailMinute.Allow(email, now) &&
		h.limits.perEmailHour.Allow(email, now)
}

// RegisterRoutes expects a group at /api/session behind requireAdminOrigin.
func (h *AdminSessionHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("", adminSessionMiddleware(h.auth.repo), h.current)
	group.POST("/start", h.start)
	group.POST("/verify", h.verify)
	group.POST("/logout", h.logout)
	if h.auth.devLoginEnabled {
		group.POST("/dev", h.dev)
	}
}

func (h *AdminSessionHandler) current(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"user": c.MustGet(adminUserKey)})
}

// start answers the same way, and after the same work, for every address:
// everything that depends on who it belongs to happens in the background.
func (h *AdminSessionHandler) start(c *gin.Context) {
	var payload emailLoginStartRequest
	bindAdminSessionJSON(c, &payload)
	email := normalizeEmail(payload.Email)
	if !validLoginEmail(email) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Enter a valid email address."})
		return
	}
	now := h.auth.clock()
	if !h.allowStart(email, c.ClientIP(), now) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many codes requested. Wait a minute and try again."})
		return
	}
	h.background(func() { h.sendCode(email, now) })
	c.JSON(http.StatusOK, gin.H{"status": "sent"})
}

// sendCode emails a code if the address belongs to an admin.
func (h *AdminSessionHandler) sendCode(email string, now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			// The value could hold the address or the code.
			log.Printf("admin session: panic while sending a code (%T)", r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), adminCodeSendTimeout)
	defer cancel()

	repo := h.auth.repo
	user, err := repo.adminUserByEmail(ctx, email)
	if err != nil {
		log.Printf("admin session: %v", err)
		return
	}
	if user == nil {
		log.Printf("admin session: no code sent, not an admin")
		return
	}
	if h.auth.emailSender == nil {
		log.Printf("admin session: no code sent, email sending is not configured")
		return
	}
	sentToday, err := repo.CountRecentEmailLoginCodes(ctx, adminLoginCodes, email, now.Add(-24*time.Hour))
	if err != nil {
		log.Printf("admin session: %v", err)
		return
	}
	if sentToday >= emailCodesPerAddressPerDay {
		log.Printf("admin session: no code sent, daily limit for the address reached")
		return
	}
	if !h.limits.global.Allow("all", now) {
		log.Printf("admin session: no code sent, total daily cap reached")
		return
	}
	code, err := newEmailLoginCode()
	if err != nil {
		log.Printf("admin session: %v", err)
		return
	}
	codeID, err := repo.CreateEmailLoginCode(ctx, adminLoginCodes, email, h.hashCode(email, code), now)
	if err != nil {
		log.Printf("admin session: failed to store code: %v", err)
		return
	}
	if err := h.auth.emailSender.SendLoginCode(ctx, email, code); err != nil {
		log.Printf("admin session: failed to send code: %v", err)
		if err := repo.DeleteEmailLoginCode(context.Background(), adminLoginCodes, codeID); err != nil {
			log.Printf("admin session: failed to delete unsent code: %v", err)
		}
	}
}

func (h *AdminSessionHandler) hashCode(email, code string) string {
	return h.auth.hashLoginCode("admin-login", email, code)
}

// verify gives one answer for every failure and never creates an account.
func (h *AdminSessionHandler) verify(c *gin.Context) {
	var payload emailLoginVerifyRequest
	bindAdminSessionJSON(c, &payload)
	// Only now: the client decides how long sending the body takes.
	started := time.Now()
	email := normalizeEmail(payload.Email)
	code := strings.TrimSpace(payload.Code)

	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	var user *User
	err := ErrEmailCodeInvalid
	if validLoginEmail(email) && emailCodePattern.MatchString(code) {
		err = h.auth.repo.ConsumeEmailLoginCode(ctx, adminLoginCodes, email, h.hashCode(email, code), h.auth.clock())
	}
	if err == nil {
		user, err = h.auth.repo.adminUserByEmail(ctx, email)
	}
	if err != nil && !errors.Is(err, ErrEmailCodeInvalid) && !errors.Is(err, ErrEmailCodeExpired) {
		h.fail(c, err)
		return
	}
	if user == nil {
		time.Sleep(verifyFailureWait(time.Since(started), h.verifyFailureTime))
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Check the code and try again."})
		return
	}
	h.signIn(c, user)
}

// dev signs in the first ADMIN_BOOTSTRAP_EMAILS admin without a code. It is
// registered only when DEV_LOGIN_ENABLED=1.
func (h *AdminSessionHandler) dev(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	for _, email := range parseAdminBootstrapEmails(os.Getenv("ADMIN_BOOTSTRAP_EMAILS")) {
		user, err := h.auth.repo.adminUserByEmail(ctx, email)
		if err != nil {
			h.fail(c, err)
			return
		}
		if user != nil {
			h.signIn(c, user)
			return
		}
	}
	c.JSON(http.StatusUnauthorized, gin.H{"error": "No account in ADMIN_BOOTSTRAP_EMAILS is an admin."})
}

// signIn always issues a new token and ends the session the browser came with.
func (h *AdminSessionHandler) signIn(c *gin.Context, user *User) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	now := h.auth.clock()
	if previous := adminSessionToken(c.Request); previous != "" {
		if err := h.auth.repo.RevokeAdminSession(ctx, previous, now); err != nil {
			h.fail(c, err)
			return
		}
	}
	token, err := h.auth.repo.CreateAdminSession(ctx, user.ID, now)
	if err != nil {
		h.fail(c, err)
		return
	}
	http.SetCookie(c.Writer, adminSessionCookie(token, int(adminSessionTTL/time.Second)))
	c.JSON(http.StatusOK, gin.H{"user": adminSessionUser{ID: user.ID, Name: user.Name, Email: user.Email}})
}

// logout keeps the cookie when revoking fails, so the operator can try again.
func (h *AdminSessionHandler) logout(c *gin.Context) {
	if token := adminSessionToken(c.Request); token != "" {
		ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
		defer cancel()
		if err := h.auth.repo.RevokeAdminSession(ctx, token, h.auth.clock()); err != nil {
			h.fail(c, err)
			return
		}
	}
	http.SetCookie(c.Writer, adminSessionCookie("", -1))
	// Plans and chats are cached so polls can answer 304; a shared computer must not keep them.
	c.Header("Clear-Site-Data", `"cache"`)
	c.Status(http.StatusNoContent)
}

func (h *AdminSessionHandler) fail(c *gin.Context, err error) {
	log.Printf("admin session: %v", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong. Please try again."})
}

// bindAdminSessionJSON leaves the payload empty when the body can't be read,
// which the handlers then treat as a wrong address or code.
func bindAdminSessionJSON(c *gin.Context, payload any) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, adminSessionMaxBodyBytes)
	_ = c.ShouldBindJSON(payload)
}
