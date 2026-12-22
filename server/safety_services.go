package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"time"
)

// Removing, reporting and deleting are shared by the app and the admin
// dashboard, like the rest of ChatServices.

// ErrNotReportable: only people in the plan, or waiting to join it when the
// caller allows that, can be report-blocked.
var ErrNotReportable = errors.New("person is not in the plan")

// These mark which step failed, so the caller can say so.
var (
	errLoadEvent    = errors.New("load event")
	errVerifyMember = errors.New("verify member state")
	errBlockMember  = errors.New("block member")
	errSubmitReport = errors.New("submit report")
)

func stepFailed(step, err error) error {
	return fmt.Errorf("%w: %w", step, err)
}

func (s *ChatServices) loadEvent(ctx context.Context, eventID int64) (*Event, error) {
	event, err := s.repo.GetEventByID(ctx, eventID)
	if err != nil && !errors.Is(err, ErrEventNotFound) {
		return nil, stepFailed(errLoadEvent, err)
	}
	return event, err
}

// RemoveMember takes userID out of the plan's chat. The host can remove anyone
// else; anyone can remove themselves, which is leaving and sends no push.
func (s *ChatServices) RemoveMember(ctx context.Context, actorID, eventID, userID int64) error {
	event, err := s.loadEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if actorID != event.UserID && actorID != userID {
		return ErrNotEventHost
	}

	// Find the user's conversation BEFORE removal so we have the ID for WebSocket notification.
	// This is important for 1:1 events where multiple private conversations can exist.
	convo, _ := s.repo.findUserConversationForEventPublic(ctx, eventID, userID)

	invalidationReason := NotificationReasonAccessRemoved
	if actorID == userID {
		invalidationReason = NotificationReasonMemberLeft
	}
	if err := s.repo.RemoveEventMemberWithReason(ctx, eventID, userID, invalidationReason); err != nil {
		return err
	}

	if convo != nil {
		s.hub.NotifyMembership(convo.ID, userID, "removed")
	}
	if actorID == event.UserID && userID != actorID {
		removedData := map[string]string{
			"type":            NotificationTypeMemberRemoved,
			"eventId":         strconv.FormatInt(eventID, 10),
			"title":           event.Title,
			"body":            notificationPushBody(NotificationTypeMemberRemoved, event.Title, ""),
			"removedUserId":   strconv.FormatInt(userID, 10),
			"removedByUserId": strconv.FormatInt(actorID, 10),
		}
		setPayloadIfPresent(removedData, "coverKey", event.CoverKey)
		s.hub.recordAndSendPushToUser(userID, removedData)
	}
	return nil
}

// ReportAndBlock reports a member as the plan's host, blocks the two from each
// other, declines the person's waiting requests to the host's upcoming plans and
// takes each out of the other's plans. allowPending also accepts someone still
// waiting to join; the dashboard passes true, the app false. When the report
// already exists it returns a nil report and true; everything else still happens.
func (s *ChatServices) ReportAndBlock(ctx context.Context, actorID, eventID, userID int64, reason string, allowPending bool) (*EventReport, bool, error) {
	event, err := s.loadEvent(ctx, eventID)
	if err != nil {
		return nil, false, err
	}
	if event.UserID != actorID {
		return nil, false, ErrNotEventHost
	}
	// The host is in their own chat, so the membership check would let them through.
	if userID == actorID {
		return nil, false, ErrNotReportable
	}

	// The request is checked before the membership, so someone accepted between
	// the two checks still counts.
	pending := false
	if allowPending {
		waiting, err := s.repo.ListHostPendingRequestEventIDs(ctx, actorID, userID)
		if err != nil {
			return nil, false, stepFailed(errVerifyMember, err)
		}
		pending = slices.Contains(waiting, eventID)
	}
	if _, err := s.repo.findUserConversationForEventPublic(ctx, eventID, userID); err != nil {
		if !errors.Is(err, ErrConversationNotFound) {
			return nil, false, stepFailed(errVerifyMember, err)
		}
		if !pending {
			return nil, false, ErrNotReportable
		}
	}

	if err := s.repo.CreateMutualBlock(ctx, actorID, userID); err != nil {
		return nil, false, stepFailed(errBlockMember, err)
	}

	// The rest finishes even if the caller goes away, or the blocked person
	// would stay in the other plans.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
	defer cancel()

	// Create the member report (idempotent with block semantics). It comes
	// before the declines and removals because its snapshot reads the live rows.
	report, err := s.repo.CreateMemberReport(ctx, eventID, actorID, userID, reason)
	alreadyReported := errors.Is(err, ErrReportAlreadyExists)
	if alreadyReported {
		report = nil
	} else if err != nil {
		// The cause's identity is hidden, as in afterDecision.
		return nil, false, fmt.Errorf("%w: %w: %v", errDecisionSaved, errSubmitReport, err)
	}

	// Memberships are listed last, so an acceptance that slipped in before its
	// request could be declined is removed too. The reported plan goes last in
	// both: the report can only be sent again while the person is still in that
	// plan or waiting to join it.
	s.declineRequestsToHost(ctx, actorID, userID, eventID)
	s.removeFromHostPlans(ctx, actorID, userID, eventID)
	s.removeFromHostPlans(ctx, userID, actorID, 0)
	s.removeAfterReport(ctx, eventID, userID)

	return report, alreadyReported, nil
}

// declineRequestsToHost declines requesterID's waiting requests to hostID's
// plans, lastEventID's after the others. An ended plan's request is left alone:
// declining it would send a stale push. Failures are logged and skipped: the
// block is already saved.
func (s *ChatServices) declineRequestsToHost(ctx context.Context, hostID, requesterID, lastEventID int64) {
	eventIDs, err := s.repo.ListHostPendingRequestEventIDs(ctx, hostID, requesterID)
	if err != nil {
		log.Printf("failed to list pending requests to host %d from user %d: %v", hostID, requesterID, err)
	}
	if i := slices.Index(eventIDs, lastEventID); i >= 0 {
		eventIDs = append(slices.Delete(eventIDs, i, i+1), lastEventID)
	}
	for _, eventID := range eventIDs {
		event, err := s.repo.GetEventByID(ctx, eventID)
		if err != nil {
			log.Printf("failed to load event %d to decline user %d after report: %v", eventID, requesterID, err)
			continue
		}
		if isEventPast(event, time.Now()) {
			continue
		}
		if _, err := s.DenyJoin(ctx, hostID, eventID, requesterID); err != nil && !errors.Is(err, ErrJoinRequestNotFound) {
			log.Printf("failed to decline user %d for event %d after report: %v", requesterID, eventID, err)
		}
	}
}

// removeFromHostPlans takes memberID out of every plan hostID hosts, except
// skipEventID. Failures are logged and skipped: the block is already saved.
func (s *ChatServices) removeFromHostPlans(ctx context.Context, hostID, memberID, skipEventID int64) {
	eventIDs, err := s.repo.ListHostEventIDsForMember(ctx, hostID, memberID)
	if err != nil {
		log.Printf("failed to list host events for host %d member %d: %v", hostID, memberID, err)
	}
	for _, eventID := range eventIDs {
		if eventID != skipEventID {
			s.removeAfterReport(ctx, eventID, memberID)
		}
	}
}

// removeAfterReport takes memberID out of one plan, if they are in it.
func (s *ChatServices) removeAfterReport(ctx context.Context, eventID, memberID int64) {
	convo, err := s.repo.findUserConversationForEventPublic(ctx, eventID, memberID)
	if err != nil && !errors.Is(err, ErrConversationNotFound) {
		log.Printf("failed to find member conversation for event %d user %d: %v", eventID, memberID, err)
	}

	removeErr := s.repo.RemoveEventMember(ctx, eventID, memberID)
	if removeErr != nil &&
		!errors.Is(removeErr, ErrNotConversationMember) &&
		!errors.Is(removeErr, ErrCannotRemoveHost) {
		log.Printf("failed to remove member %d from event %d after report: %v", memberID, eventID, removeErr)
	}

	if convo != nil {
		s.hub.NotifyMembership(convo.ID, memberID, "removed")
	}
}

// DeletePlan deletes a plan actorID hosts and tells its members. Anyone else
// gets ErrEventNotFound.
func (s *ChatServices) DeletePlan(ctx context.Context, actorID, eventID int64) error {
	event, err := s.loadEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if event.UserID != actorID {
		return ErrEventNotFound
	}

	// Members are read before the delete takes their rows with it.
	members, membersErr := s.repo.ListEventConversationMembers(ctx, eventID)
	if membersErr != nil {
		log.Printf("failed to list event members for deletion notification (event %d): %v", eventID, membersErr)
	}

	affectedMembers := make([]EventConversationMember, 0, len(members))
	recipientIDs := make([]int64, 0, len(members))
	seenRecipients := make(map[int64]struct{}, len(members))
	for _, member := range members {
		if member.UserID == actorID {
			continue
		}
		affectedMembers = append(affectedMembers, member)
		if _, seen := seenRecipients[member.UserID]; seen {
			continue
		}
		seenRecipients[member.UserID] = struct{}{}
		recipientIDs = append(recipientIDs, member.UserID)
	}

	if err := s.repo.Delete(ctx, eventID, actorID); err != nil {
		return err
	}

	// The app's event handler may run without a hub.
	if s.hub == nil {
		return nil
	}
	for _, member := range affectedMembers {
		s.hub.NotifyMembership(member.ConversationID, member.UserID, "removed")
	}
	if len(recipientIDs) > 0 {
		deletedData := map[string]string{
			"type":    NotificationTypeEventDeleted,
			"eventId": strconv.FormatInt(eventID, 10),
			"title":   event.Title,
			"body":    notificationPushBody(NotificationTypeEventDeleted, event.Title, ""),
		}
		setPayloadIfPresent(deletedData, "coverKey", event.CoverKey)
		setPayloadIfPresent(deletedData, "coverUrl", coverURL(event.CoverUploadID))
		s.hub.recordAndSendPushToUsers(recipientIDs, deletedData)
	}
	return nil
}
