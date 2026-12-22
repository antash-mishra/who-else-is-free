package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
)

// ChatServices holds the chat actions the app and the admin dashboard share, so
// everyone involved gets the same frames, pushes and inbox rows from both. The
// caller has already established that it may act as actorID.
type ChatServices struct {
	repo *EventRepository
	hub  *ChatHub
}

// ApproveJoin accepts a pending request as the plan's host and returns it with
// the conversation the requester joined.
//
// markGroupRead moves the host's cursor to the end of the group chat, as the app
// does. The dashboard passes false: its operator may not have seen the messages
// already waiting there. A 1:1 chat is new and starts with the intro the host
// just answered, so it always counts as read.
func (s *ChatServices) ApproveJoin(ctx context.Context, actorID, eventID, userID int64, markGroupRead bool) (JoinRequestView, int64, error) {
	req, err := s.repo.ApproveJoinRequest(ctx, eventID, userID, actorID)
	if err != nil {
		return JoinRequestView{}, 0, err
	}
	if err := s.repo.ResolveJoinRequestNotifications(
		ctx,
		eventID,
		req.ID,
		NotificationActionResolved,
		NotificationReasonRequestApproved,
	); err != nil {
		log.Printf("notifications: resolve approved join request %d failed: %v", req.ID, err)
	}

	event, err := s.repo.GetEventByID(ctx, eventID)
	if err != nil {
		return JoinRequestView{}, 0, afterDecision("load event", err)
	}
	single := event.GroupType == "Single"

	var convo *Conversation
	if single {
		convo, err = s.repo.findUserConversationForEventPublic(ctx, eventID, userID)
	} else {
		convo, err = s.repo.GetConversationByEventID(ctx, eventID)
	}
	if err != nil {
		return JoinRequestView{}, 0, afterDecision("load conversation", err)
	}

	view, err := s.buildJoinRequestView(ctx, req)
	if err != nil {
		return JoinRequestView{}, 0, afterDecision("load requester", err)
	}

	s.hub.NotifyMembership(convo.ID, userID, "added")
	if single && event.UserID != userID {
		// The host is already a member in DB; emit membership so host sockets
		// subscribe immediately to the newly created private conversation.
		s.hub.NotifyMembership(convo.ID, event.UserID, "added")
	}
	if single {
		if err := s.emitApprovedIntroMessage(ctx, convo.ID, userID, req.Message); err != nil {
			log.Printf("emit approved intro message failed: %v", err)
		}
	}
	if event.GroupType == "Group" {
		s.hub.emitJoinRequestEvent(event.UserID, convo.ID, "approved", view)
	}
	if err := s.postJoinAnnouncement(ctx, convo.ID, view); err != nil {
		log.Printf("post join announcement failed: %v", err)
	}

	// The approver already read the requester's intro (it was the join
	// request they just accepted) and triggered the announcement, so advance
	// their read cursor past both. Otherwise the conversation surfaces as
	// unread in their inbox for content they authored the decision on.
	if single || markGroupRead {
		if latest, err := s.repo.ListMessages(ctx, convo.ID, 1, 0); err != nil {
			log.Printf("load latest message after approval failed: %v", err)
		} else if len(latest) > 0 {
			if err := s.repo.UpdateReadState(ctx, convo.ID, actorID, latest[0].ID); err != nil {
				log.Printf("update read state after approval failed: %v", err)
			}
		}
	}

	// Push: notify the requester they were approved
	approvedData := map[string]string{
		"type":           NotificationTypeJoinRequestApproved,
		"eventId":        strconv.FormatInt(eventID, 10),
		"conversationId": strconv.FormatInt(convo.ID, 10),
		"joinRequestId":  strconv.FormatInt(req.ID, 10),
		"title":          event.Title,
		"body":           notificationPushBody(NotificationTypeJoinRequestApproved, event.Title, ""),
	}
	setPayloadIfPresent(approvedData, "coverKey", event.CoverKey)
	s.hub.recordAndSendPushToUser(userID, approvedData)

	return view, convo.ID, nil
}

// DenyJoin declines a pending request as the plan's host. Conversation
// membership is untouched.
func (s *ChatServices) DenyJoin(ctx context.Context, actorID, eventID, userID int64) (JoinRequestView, error) {
	req, err := s.repo.DenyJoinRequest(ctx, eventID, userID, actorID)
	if err != nil {
		return JoinRequestView{}, err
	}
	if err := s.repo.ResolveJoinRequestNotifications(
		ctx,
		eventID,
		req.ID,
		NotificationActionResolved,
		NotificationReasonRequestDenied,
	); err != nil {
		log.Printf("notifications: resolve denied join request %d failed: %v", req.ID, err)
	}

	view, err := s.buildJoinRequestView(ctx, req)
	if err != nil {
		return JoinRequestView{}, afterDecision("load requester", err)
	}

	convo, err := s.repo.GetConversationByEventID(ctx, eventID)
	if err == nil {
		s.hub.emitJoinRequestEvent(actorID, convo.ID, "denied", view)
	}

	// Push: notify the requester they were denied
	event, _ := s.repo.GetEventByID(ctx, eventID)
	eventTitle := ""
	eventCoverKey := ""
	if event != nil {
		eventTitle = event.Title
		eventCoverKey = event.CoverKey
	}
	deniedData := map[string]string{
		"type":          NotificationTypeJoinRequestDenied,
		"eventId":       strconv.FormatInt(eventID, 10),
		"joinRequestId": strconv.FormatInt(req.ID, 10),
		"title":         eventTitle,
		"body":          notificationPushBody(NotificationTypeJoinRequestDenied, eventTitle, ""),
	}
	setPayloadIfPresent(deniedData, "coverKey", eventCoverKey)
	s.hub.recordAndSendPushToUser(userID, deniedData)

	return view, nil
}

// errDecisionSaved marks a failure that came after the decision, or a report's
// block, was saved.
var errDecisionSaved = errors.New("the action was saved, but a later step failed")

// afterDecision hides the cause's identity: "event not found" here must not
// read as "nothing happened".
func afterDecision(step string, err error) error {
	return fmt.Errorf("%w: %s: %v", errDecisionSaved, step, err)
}

// SendChatMessage posts a message as actorID and notifies the other members.
// The caller rejects blank bodies.
func (s *ChatServices) SendChatMessage(ctx context.Context, actorID, conversationID int64, body, tempID string) (*Message, error) {
	// Authorize against the DB to ensure the sender is still a member. This keeps
	// the hub's in-memory view honest even if membership changes while the socket
	// was offline or before the hub processed a membership update.
	allowed, err := s.repo.IsConversationMember(ctx, conversationID, actorID)
	if err != nil {
		return nil, fmt.Errorf("membership check: %w", err)
	}
	if !allowed {
		return nil, ErrNotConversationMember
	}

	msg, err := s.repo.CreateMessage(ctx, CreateMessageParams{
		ConversationID: conversationID,
		SenderID:       actorID,
		Body:           body,
		DeliveryStatus: "sent",
		Kind:           MessageKindUser,
	})
	if err != nil {
		return nil, fmt.Errorf("create message: %w", err)
	}

	if err := s.repo.UpdateReadState(ctx, msg.ConversationID, actorID, msg.ID); err != nil {
		log.Printf("update read state after send failed: %v", err)
	}

	s.hub.emitChatMessage(msg, tempID)

	// Send push notifications to offline/inactive conversation members.
	var push chatPushContext
	if sender, err := s.repo.GetUserByID(ctx, actorID); err == nil {
		push.senderName = sender.Name
		push.senderAvatar = payloadAvatar(sender.Avatar)
	}
	// Try to resolve the event title (and cover) for this conversation's push notification.
	if convos, err := s.repo.ListConversations(ctx, actorID); err == nil {
		for _, conv := range convos {
			if conv.ID == msg.ConversationID && conv.Event != nil {
				push.eventTitle = conv.Event.Title
				push.eventCoverKey = conv.Event.CoverKey
				break
			}
		}
	}
	s.hub.sendPushForChatMessage(msg, push)
	return msg, nil
}

func (s *ChatServices) buildJoinRequestView(ctx context.Context, req *ConversationJoinRequest) (JoinRequestView, error) {
	user, err := s.repo.GetUserByID(ctx, req.UserID)
	if err != nil {
		return JoinRequestView{}, err
	}
	return JoinRequestView{
		ConversationJoinRequest: *req,
		Requester: ConversationParticipant{
			ID:     user.ID,
			Name:   user.Name,
			Avatar: user.Avatar,
		},
	}, nil
}

func (s *ChatServices) postJoinAnnouncement(ctx context.Context, conversationID int64, view JoinRequestView) error {
	msgBody := fmt.Sprintf("%s joined the plan", view.Requester.Name)
	msg, err := s.repo.CreateMessage(ctx, CreateMessageParams{
		ConversationID: conversationID,
		SenderID:       view.UserID,
		Body:           msgBody,
		DeliveryStatus: "sent",
		Kind:           MessageKindSystem,
	})
	if err != nil {
		return err
	}
	s.hub.emitChatMessage(msg, "")
	return nil
}

func (s *ChatServices) emitApprovedIntroMessage(ctx context.Context, conversationID, senderID int64, intro string) error {
	trimmed := strings.TrimSpace(intro)
	if trimmed == "" {
		return nil
	}

	// Intro text is persisted during approval; emit the latest persisted row so
	// connected clients see it immediately without a manual refresh.
	messages, err := s.repo.ListMessages(ctx, conversationID, 1, 0)
	if err != nil {
		return err
	}
	if len(messages) == 0 {
		return nil
	}

	latest := messages[0]
	if latest.SenderID != senderID || strings.TrimSpace(latest.Body) != trimmed {
		return nil
	}

	s.hub.emitChatMessage(&latest, "")
	return nil
}
