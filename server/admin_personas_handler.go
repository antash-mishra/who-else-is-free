package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const (
	personaNoteMaxLength = 120
	personaMaxBodyBytes  = 4 << 10

	// statusClientClosedRequest is nginx's code for a client that went away. It
	// only shows in the request log.
	statusClientClosedRequest = 499
)

// AdminPersonasHandler is the dashboard's persona API. Everything it returns
// is scoped to the signed-in operator.
type AdminPersonasHandler struct {
	repo *EventRepository
	chat *ChatServices
}

func NewAdminPersonasHandler(repo *EventRepository, hub *ChatHub) *AdminPersonasHandler {
	return &AdminPersonasHandler{repo: repo, chat: &ChatServices{repo: repo, hub: hub}}
}

// RegisterRoutes expects a group at /api/admin/personas behind
// adminSessionMiddleware and requireAdminOrigin.
func (h *AdminPersonasHandler) RegisterRoutes(group *gin.RouterGroup) {
	group.GET("", h.list)
	group.POST("", h.create)
	group.GET("/events", h.events)
	group.GET("/events/:id/workspace", h.workspace)
	group.POST("/events/:id/requests/:userId/approve", h.approve)
	group.POST("/events/:id/requests/:userId/deny", h.deny)
	group.POST("/events/:id/users/:userId/remove", h.removeMember)
	group.POST("/events/:id/users/:userId/report-block", h.reportBlock)
	group.DELETE("/events/:id", h.deletePlan)
	group.POST("/conversations/:id/messages", h.send)
	group.POST("/conversations/:id/read", h.markRead)
}

// usablePersonaBaseEmail is PERSONA_BASE_EMAIL, or "" when sign-in codes could
// not be sent to its aliases.
func usablePersonaBaseEmail() string {
	base := personaBaseEmail()
	if !validLoginEmail(aliasEmail(base, 1)) {
		return ""
	}
	return base
}

func (h *AdminPersonasHandler) list(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	personas, err := h.repo.ListPersonas(ctx, c.GetInt64(adminUserIDKey))
	if err != nil {
		h.fail(c, err)
		return
	}
	response := PersonaListResponse{Personas: personas, BaseEmail: usablePersonaBaseEmail(), Cities: personaCityList(personas)}
	if response.BaseEmail != "" {
		response.NextAliasEmail, err = h.repo.NextAliasEmail(ctx, response.BaseEmail)
		if err != nil && !errors.Is(err, ErrNoFreePersonaAlias) {
			h.fail(c, err)
			return
		}
	}
	h.respondRevalidated(c, response)
}

func (h *AdminPersonasHandler) create(c *gin.Context) {
	base := usablePersonaBaseEmail()
	if base == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Set PERSONA_BASE_EMAIL on the server to add people."})
		return
	}
	var payload struct {
		City string `json:"city"`
		Note string `json:"note"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, personaMaxBodyBytes)
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request couldn't be read. Reload the page and try again."})
		return
	}
	note := strings.TrimSpace(payload.Note)
	if utf8.RuneCountInString(note) > personaNoteMaxLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Keep the note to %d characters or fewer.", personaNoteMaxLength)})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	persona, err := h.repo.CreatePersona(ctx, c.GetInt64(adminUserIDKey), base, payload.City, note)
	if errors.Is(err, ErrPersonaCityTooLong) {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Keep the city to %d characters or fewer.", personaCityMaxLength)})
		return
	}
	if errors.Is(err, ErrPersonaCityControl) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The city can't contain control characters."})
		return
	}
	if errors.Is(err, ErrNoFreePersonaAlias) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "The next addresses for new people are already in use. Change PERSONA_BASE_EMAIL on the server."})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, PersonaCreatedResponse{Persona: PersonaSummary{Persona: *persona}})
}

func (h *AdminPersonasHandler) events(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	events, err := h.repo.ListPersonaEvents(ctx, c.GetInt64(adminUserIDKey), time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	h.respondRevalidated(c, PersonaEventsResponse{Events: events})
}

// workspace answers the same for a plan that doesn't exist and one the
// operator doesn't manage.
func (h *AdminPersonasHandler) workspace(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	eventID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, ErrNotManaged)
		return
	}
	workspace, err := h.repo.PersonaWorkspace(ctx, c.GetInt64(adminUserIDKey), eventID)
	if err != nil {
		h.fail(c, err)
		return
	}
	h.respondRevalidated(c, workspace)
}

// markRead takes the newest message the operator was shown, so one that arrives
// meanwhile stays unread. Every refusal looks the same, as in workspace.
func (h *AdminPersonasHandler) markRead(c *gin.Context) {
	var payload struct {
		MessageID int64 `json:"message_id" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, personaMaxBodyBytes)
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The request couldn't be read. Reload the page and try again."})
		return
	}
	conversationID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, ErrNotManaged)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	if err := h.repo.MarkPersonaConversationRead(ctx, c.GetInt64(adminUserIDKey), conversationID, payload.MessageID); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// fail logs only our own errors, which hold no message text, notes or emails.
func (h *AdminPersonasHandler) fail(c *gin.Context, err error) {
	// ErrEventNotFound: the plan was deleted while it was being read.
	if errors.Is(err, ErrNotManaged) || errors.Is(err, ErrEventNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "This plan isn't available."})
		return
	}
	gone := c.Request.Context().Err() != nil // the client went away
	// What was saved can't be undone, so its failure is logged either way.
	if !gone || errors.Is(err, errDecisionSaved) {
		log.Printf("admin personas: %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
	}
	if gone {
		c.AbortWithStatus(statusClientClosedRequest)
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "Something went wrong. Please try again."})
}

// respondRevalidated answers a polled read. The body can be large, because
// avatars may be inline images, so an unchanged one is answered with a 304.
func (h *AdminPersonasHandler) respondRevalidated(c *gin.Context, response any) {
	body, err := json.Marshal(response)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-cache")
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Header("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(body)))
	c.Request.Header.Del("Range") // ServeContent would answer with a part
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(body))
}
