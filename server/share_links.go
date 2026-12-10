package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Shareable plan links (weifapp.com/p/{code}/{slug}). A plan gets a random
// share code the first time anyone shares it; the code, not the database id,
// is what travels, so links cannot be enumerated by stepping through ids.
const (
	shareCodeLength         = 8
	shareCodeAlphabet       = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	shareCodeMaxAttempts    = 5
	maxShareSlugLength      = 60
	defaultPublicWebBaseURL = "https://weifapp.com"
	appPackageName          = "com.whoelseisfree.app"

	joinRequestSourceShare = "share"

	shareStateLive  = "live"
	shareStateEnded = "ended"

	shareLinkKindPageView   = "page_view"
	shareLinkKindStoreClick = "store_click"
)

var errShareCodeCollision = errors.New("could not assign a unique share code")

// newShareCode is a variable so tests can force collisions.
var newShareCode = generateShareCode

// generateShareCode returns shareCodeLength base62 characters from crypto/rand.
// Bytes >= 248 (the largest multiple of 62 that fits a byte) are rejected so
// every character is uniformly distributed.
func generateShareCode() (string, error) {
	const limit = 256 - 256%len(shareCodeAlphabet)
	out := make([]byte, 0, shareCodeLength)
	buf := make([]byte, shareCodeLength*2)
	for len(out) < shareCodeLength {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		for _, b := range buf {
			if int(b) >= limit {
				continue
			}
			out = append(out, shareCodeAlphabet[int(b)%len(shareCodeAlphabet)])
			if len(out) == shareCodeLength {
				break
			}
		}
	}
	return string(out), nil
}

func isValidShareCode(code string) bool {
	if len(code) != shareCodeLength {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			return false
		}
	}
	return true
}

// shareSlug is the human-readable tail of a share URL. It is cosmetic: links
// resolve by code alone, so renaming a plan never breaks an old link.
func shareSlug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > maxShareSlugLength {
		slug = strings.TrimRight(slug[:maxShareSlugLength], "-")
	}
	return slug
}

// publicWebBaseURL is the origin share links point at (PUBLIC_WEB_BASE_URL,
// default https://weifapp.com), without a trailing slash.
func publicWebBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_WEB_BASE_URL")), "/")
	if base == "" {
		return defaultPublicWebBaseURL
	}
	return base
}

func sharePagePath(code string) string {
	return "/p/" + code
}

func shareURL(code, title string) string {
	url := publicWebBaseURL() + sharePagePath(code)
	if slug := shareSlug(title); slug != "" {
		url += "/" + slug
	}
	return url
}

func normalizeJoinRequestSource(source string) any {
	if source == joinRequestSourceShare {
		return joinRequestSourceShare
	}
	return nil
}

func joinRequestSourceFromBody(value any) string {
	if s, ok := value.(string); ok && s == joinRequestSourceShare {
		return joinRequestSourceShare
	}
	return ""
}

// EnsureEventShareCode returns the event's share code and title, assigning a
// new random code when the event has none. Concurrent callers converge on the
// first code written.
func (r *EventRepository) EnsureEventShareCode(ctx context.Context, eventID int64) (string, string, error) {
	var existing sql.NullString
	var title string
	if err := r.db.QueryRowContext(ctx, `SELECT share_code, title FROM events WHERE id = ?;`, eventID).Scan(&existing, &title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrEventNotFound
		}
		return "", "", fmt.Errorf("load event share code: %w", err)
	}
	if existing.Valid && existing.String != "" {
		return existing.String, title, nil
	}

	for attempt := 0; attempt < shareCodeMaxAttempts; attempt++ {
		code, err := newShareCode()
		if err != nil {
			return "", "", err
		}
		res, err := r.db.ExecContext(ctx, `UPDATE events SET share_code = ? WHERE id = ? AND share_code IS NULL;`, code, eventID)
		if err != nil {
			if isUniqueConstraintError(err) {
				continue
			}
			return "", "", fmt.Errorf("assign share code: %w", err)
		}
		if affected, err := res.RowsAffected(); err == nil && affected == 1 {
			return code, title, nil
		}
		// Another request assigned a code first, or the event was deleted.
		if err := r.db.QueryRowContext(ctx, `SELECT share_code FROM events WHERE id = ?;`, eventID).Scan(&existing); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", "", ErrEventNotFound
			}
			return "", "", fmt.Errorf("reload event share code: %w", err)
		}
		if existing.Valid && existing.String != "" {
			return existing.String, title, nil
		}
	}
	return "", "", errShareCodeCollision
}

func isUniqueConstraintError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// GetEventByShareCode resolves a share code to its event. Malformed or unknown
// codes, and codes of deleted plans, return ErrEventNotFound.
func (r *EventRepository) GetEventByShareCode(ctx context.Context, code string) (*Event, error) {
	if !isValidShareCode(code) {
		return nil, ErrEventNotFound
	}
	var eventID int64
	if err := r.db.QueryRowContext(ctx, `SELECT id FROM events WHERE share_code = ?;`, code).Scan(&eventID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrEventNotFound
		}
		return nil, fmt.Errorf("resolve share code: %w", err)
	}
	return r.GetEventByID(ctx, eventID)
}

// RecordShareLinkEvent counts one anonymous page view or store click. Nothing
// about the visitor (IP, user agent, account) is stored.
func (r *EventRepository) RecordShareLinkEvent(ctx context.Context, code, kind, platform string) error {
	var platformValue any
	if platform != "" {
		platformValue = platform
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO share_link_events (code, kind, platform) VALUES (?, ?, ?);`, code, kind, platformValue); err != nil {
		return fmt.Errorf("record share link event: %w", err)
	}
	return nil
}

// shareEventState uses the same past-event rule as the rest of the server.
func shareEventState(event *Event, now time.Time) string {
	if isEventPast(event, now) {
		return shareStateEnded
	}
	return shareStateLive
}

func hostFirstName(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// sharedEventJSON is the event exactly as one item of GET /api/events, plus
// host_first_name and host_avatar_url (a short remote URL or empty, never an
// inline image). Event has its own MarshalJSON, so the extra keys are merged
// into its output instead of embedding the struct.
func sharedEventJSON(event *Event) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	firstName, _ := json.Marshal(hostFirstName(event.HostName))
	avatar, _ := json.Marshal(payloadAvatar(event.HostAvatar))
	fields["host_first_name"] = firstName
	fields["host_avatar_url"] = avatar
	return fields, nil
}

type ShareHandler struct {
	repo    *EventRepository
	limiter *anonymousHelpRateLimiter
	now     func() time.Time
}

func NewShareHandler(repo *EventRepository) *ShareHandler {
	return &ShareHandler{
		repo:    repo,
		limiter: newAnonymousHelpRateLimiter(60, time.Minute),
		now:     time.Now,
	}
}

func (h *ShareHandler) RegisterRoutes(api *gin.RouterGroup) {
	api.POST("/events/:id/share", h.createShare)
	api.GET("/share/:code", h.getShare)
}

// createShare is public: anyone who can see a plan may share it, signed in or not.
func (h *ShareHandler) createShare(c *gin.Context) {
	eventID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || eventID <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "event not found", "code": "event_not_found"})
		return
	}
	if !h.limiter.Allow(c.ClientIP(), h.now()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many share requests", "code": "rate_limited"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()

	// Only upcoming plans get links: the endpoint is public and takes plan IDs,
	// so issuing codes for ended plans would let anyone list past plans.
	event, err := h.repo.GetEventByID(ctx, eventID)
	if err != nil {
		if errors.Is(err, ErrEventNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "event not found", "code": "event_not_found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create share link"})
		return
	}
	if isEventPast(event, h.now()) {
		c.JSON(http.StatusNotFound, gin.H{"error": "event has ended", "code": "event_ended"})
		return
	}

	code, title, err := h.repo.EnsureEventShareCode(ctx, eventID)
	if err != nil {
		if errors.Is(err, ErrEventNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "event not found", "code": "event_not_found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create share link"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": code, "url": shareURL(code, title)})
}

// getShare is the public plan view for the app. It never includes members,
// join requests or chat, and an unknown or deleted plan reveals nothing.
func (h *ShareHandler) getShare(c *gin.Context) {
	code := c.Param("code")
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()

	event, err := h.repo.GetEventByShareCode(ctx, code)
	if err != nil {
		if errors.Is(err, ErrEventNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "share link unavailable", "code": "share_unavailable"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load share link"})
		return
	}
	view, err := sharedEventJSON(event)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load share link"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":  code,
		"url":   shareURL(code, event.Title),
		"state": shareEventState(event, h.now()),
		"event": view,
	})
}
