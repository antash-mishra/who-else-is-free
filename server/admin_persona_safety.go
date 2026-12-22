package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// Removing, report-blocking and deleting as a persona, checked and audited like
// the actions in admin_persona_actions.go.

const (
	personaReasonMaxLength    = 2000
	personaReasonMaxBodyBytes = 32 << 10 // room for the longest reason in escaped JSON
)

type ReportBlockResponse struct {
	Blocked         bool `json:"blocked"`
	AlreadyReported bool `json:"already_reported"`
}

func (h *AdminPersonasHandler) removeMember(c *gin.Context) {
	eventID, userID, ok := h.planPersonIDs(c)
	if !ok {
		return
	}
	ctx, cancel := actionContext(c)
	defer cancel()
	host, ok := h.upcomingPlanHost(ctx, c, eventID)
	if !ok {
		return
	}
	if err := h.chat.RemoveMember(ctx, host.ID, eventID, userID); err != nil {
		h.failSafety(c, err)
		return
	}
	h.audit(ctx, c, host.ID, auditRemoveMember, userID)
	c.Status(http.StatusNoContent)
}

// reportBlock also takes someone still waiting to join, unlike the app.
func (h *AdminPersonasHandler) reportBlock(c *gin.Context) {
	var payload struct {
		Reason string `json:"reason"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, personaReasonMaxBodyBytes)
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "The reason couldn't be read. Shorten it and try again."})
		return
	}
	reason := strings.TrimSpace(payload.Reason)
	if reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Add a reason to send this report."})
		return
	}
	if utf8.RuneCountInString(reason) > personaReasonMaxLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Keep the reason to %d characters or fewer.", personaReasonMaxLength)})
		return
	}
	eventID, userID, ok := h.planPersonIDs(c)
	if !ok {
		return
	}

	ctx, cancel := actionContext(c)
	defer cancel()
	host, ok := h.upcomingPlanHost(ctx, c, eventID)
	if !ok {
		return
	}
	_, alreadyReported, err := h.chat.ReportAndBlock(ctx, host.ID, eventID, userID, reason, true)
	// errDecisionSaved: the block is in place, though the report failed.
	if err == nil || errors.Is(err, errDecisionSaved) {
		h.audit(ctx, c, host.ID, auditReportBlock, userID)
	}
	if err != nil {
		h.failSafety(c, err)
		return
	}
	c.JSON(http.StatusCreated, ReportBlockResponse{Blocked: true, AlreadyReported: alreadyReported})
}

func (h *AdminPersonasHandler) deletePlan(c *gin.Context) {
	eventID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		h.fail(c, ErrNotManaged)
		return
	}
	ctx, cancel := actionContext(c)
	defer cancel()
	host, ok := h.upcomingPlanHost(ctx, c, eventID)
	if !ok {
		return
	}
	if err := h.chat.DeletePlan(ctx, host.ID, eventID); err != nil {
		h.fail(c, err)
		return
	}
	h.audit(ctx, c, host.ID, auditDeletePlan, eventID)
	c.Status(http.StatusNoContent)
}

// planPersonIDs reads :id and :userId, answering 404 when either is bad.
func (h *AdminPersonasHandler) planPersonIDs(c *gin.Context) (eventID, userID int64, ok bool) {
	eventID, eventErr := strconv.ParseInt(c.Param("id"), 10, 64)
	userID, userErr := strconv.ParseInt(c.Param("userId"), 10, 64)
	if eventErr != nil || userErr != nil {
		h.fail(c, ErrNotManaged)
		return 0, 0, false
	}
	return eventID, userID, true
}

// upcomingPlanHost is the persona hosting the plan. It answers the request
// itself when the operator doesn't run the host or the plan has started.
func (h *AdminPersonasHandler) upcomingPlanHost(ctx context.Context, c *gin.Context, eventID int64) (*Persona, bool) {
	event, host, err := h.repo.PersonaPlan(ctx, c.GetInt64(adminUserIDKey), eventID)
	if err != nil {
		h.fail(c, err)
		return nil, false
	}
	if isEventPast(event, time.Now()) {
		failEnded(c)
		return nil, false
	}
	return host, true
}

// failSafety is fail for the actions aimed at one person.
func (h *AdminPersonasHandler) failSafety(c *gin.Context, err error) {
	if errors.Is(err, ErrNotReportable) || errors.Is(err, ErrNotConversationMember) || errors.Is(err, ErrCannotRemoveHost) {
		c.JSON(http.StatusConflict, gin.H{"code": "not_member", "error": "This person isn’t in the plan any more."})
		return
	}
	h.fail(c, err)
}
