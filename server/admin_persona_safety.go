package main

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Removing, report-blocking and deleting as a persona, checked and audited like
// the actions in admin_persona_actions.go.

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
	reason, ok := readPersonaText(c, &payload, &payload.Reason, textWording{noun: "reason", empty: "Add a reason to send this report."})
	if !ok {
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

// failSafety is fail for the actions aimed at one person.
func (h *AdminPersonasHandler) failSafety(c *gin.Context, err error) {
	if errors.Is(err, ErrNotReportable) || errors.Is(err, ErrNotConversationMember) || errors.Is(err, ErrCannotRemoveHost) {
		c.JSON(http.StatusConflict, gin.H{"code": "not_member", "error": "This person isn’t in the plan any more."})
		return
	}
	h.fail(c, err)
}
