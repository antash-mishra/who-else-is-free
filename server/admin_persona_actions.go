package main

import (
	"context"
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

// The dashboard's actions as a persona. Each checks that the operator runs the
// plan's host, acts through ChatServices like the app, then writes an audit row.

const (
	personaMessageMaxLength    = 2000
	personaMessageMaxBodyBytes = 32 << 10 // room for the longest message in escaped JSON
)

type RequestDecidedResponse struct {
	Request DecidedRequest `json:"request"`
}

type DecidedRequest struct {
	UserID int64  `json:"user_id"`
	Status string `json:"status"`
}

type MessageSentResponse struct {
	Message WorkspaceMessage `json:"message"`
}

// actionContext outlives the browser's connection, so closing the tab can't
// stop an action between saving it and telling the people involved.
func actionContext(c *gin.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.Request.Context()), requestTimeout)
}

func (h *AdminPersonasHandler) approve(c *gin.Context) {
	h.decide(c, auditApproveRequest, func(ctx context.Context, hostID, eventID, userID int64) (JoinRequestView, error) {
		view, _, err := h.chat.ApproveJoin(ctx, hostID, eventID, userID, false)
		return view, err
	})
}

func (h *AdminPersonasHandler) deny(c *gin.Context) {
	h.decide(c, auditDenyRequest, h.chat.DenyJoin)
}

func (h *AdminPersonasHandler) decide(
	c *gin.Context, action string,
	run func(ctx context.Context, hostID, eventID, userID int64) (JoinRequestView, error),
) {
	eventID, eventErr := strconv.ParseInt(c.Param("id"), 10, 64)
	userID, userErr := strconv.ParseInt(c.Param("userId"), 10, 64)
	if eventErr != nil || userErr != nil {
		h.fail(c, ErrNotManaged)
		return
	}
	ctx, cancel := actionContext(c)
	defer cancel()
	event, host, err := h.repo.PersonaPlan(ctx, c.GetInt64(adminUserIDKey), eventID)
	if err != nil {
		h.fail(c, err)
		return
	}
	if isEventPast(event, time.Now()) {
		failEnded(c)
		return
	}
	view, err := run(ctx, host.ID, eventID, userID)
	if errors.Is(err, ErrJoinRequestNotFound) || errors.Is(err, ErrAlreadyConversationMember) {
		c.JSON(http.StatusConflict, gin.H{"code": "request_not_pending", "error": "This request was already handled."})
		return
	}
	if errors.Is(err, ErrUsersBlocked) {
		c.JSON(http.StatusConflict, gin.H{"code": "blocked", "error": "You blocked this person. Decline their request instead."})
		return
	}
	if err == nil || errors.Is(err, errDecisionSaved) {
		h.audit(ctx, c, host.ID, action, userID)
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, RequestDecidedResponse{Request: DecidedRequest{UserID: userID, Status: view.Status}})
}

// send posts to a plan's chat as its host. A 1:1 chat is deleted when its guest
// leaves, so that one is a 404.
func (h *AdminPersonasHandler) send(c *gin.Context) {
	var payload struct {
		Body string `json:"body"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, personaMessageMaxBodyBytes)
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The message couldn't be read. Shorten it and try again."})
		return
	}
	body := strings.TrimSpace(payload.Body)
	if body == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Write a message first."})
		return
	}
	if utf8.RuneCountInString(body) > personaMessageMaxLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Keep the message to %d characters or fewer.", personaMessageMaxLength)})
		return
	}
	conversationID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, ErrNotManaged)
		return
	}

	ctx, cancel := actionContext(c)
	defer cancel()
	event, host, err := h.repo.PersonaConversationPlan(ctx, c.GetInt64(adminUserIDKey), conversationID)
	if err != nil {
		h.fail(c, err)
		return
	}
	if isEventPast(event, time.Now()) {
		failEnded(c)
		return
	}
	msg, err := h.chat.SendChatMessage(ctx, host.ID, conversationID, body, "")
	if errors.Is(err, ErrNotConversationMember) {
		c.JSON(http.StatusForbidden, gin.H{"code": "not_member", "error": "This chat is closed."})
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.audit(ctx, c, host.ID, auditSendMessage, conversationID)
	c.JSON(http.StatusCreated, MessageSentResponse{Message: WorkspaceMessage{
		ID: msg.ID, SenderID: msg.SenderID, Kind: msg.Kind, Body: msg.Body, CreatedAt: msg.CreatedAt,
	}})
}

func failEnded(c *gin.Context) {
	c.JSON(http.StatusGone, gin.H{"code": "event_ended", "error": "This plan has ended."})
}

// audit runs after the action, which can't be undone, so a failure is logged
// with the ids the row would have held instead of being reported as a failed action.
func (h *AdminPersonasHandler) audit(ctx context.Context, c *gin.Context, personaID int64, action string, targetID int64) {
	adminID := c.GetInt64(adminUserIDKey)
	if err := h.repo.InsertAdminAudit(ctx, adminID, personaID, action, &targetID); err != nil {
		log.Printf("admin personas: audit row lost: admin %d, persona %d, %s, target %d: %v", adminID, personaID, action, targetID, err)
	}
}
