package main

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// These tests pin what the app's remove, leave, report and delete plan do for
// everyone involved, so the dashboard can share the code without changing the app.

// joinedPlan creates a plan hosted by Ava that Noah asked to join and was accepted into.
func (env *chatActionsEnv) joinedPlan(t *testing.T, groupType string) int64 {
	t.Helper()
	eventID := env.requestedPlan(t, groupType)
	env.decide(t, eventID, "approve", http.StatusOK)
	return eventID
}

func (env *chatActionsEnv) call(t *testing.T, method, path, token string, body any, want int) map[string]any {
	t.Helper()
	resp := env.doRequest(t, method, path, token, body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d", method, path, resp.StatusCode, want)
	}
	if want == http.StatusNoContent {
		resp.Body.Close()
		return nil
	}
	return decodeJSON[map[string]any](t, resp)
}

func (env *chatActionsEnv) pushCount(token, kind string) int {
	n := 0
	for _, sent := range env.push.getNotifications() {
		if sent.Token == token && sent.Data["type"] == kind {
			n++
		}
	}
	return n
}

// removedFrames reads until count membership frames about userID have arrived
// and returns their conversation ids. A socket also hears about other members.
func removedFrames(t *testing.T, conn *websocket.Conn, userID int64, count int) map[int64]bool {
	t.Helper()
	seen := map[int64]bool{}
	for len(seen) < count {
		frame := readFrame(t, conn, "conversation:membership")
		if int64(frame["userId"].(float64)) != userID {
			continue
		}
		if frame["action"] != "removed" {
			t.Errorf("membership frame = %v", frame)
		}
		seen[int64(frame["conversationId"].(float64))] = true
	}
	return seen
}

func memberRows(t *testing.T, repo *EventRepository, eventID, userID int64) int {
	t.Helper()
	return countRows(t, repo, `SELECT COUNT(*) FROM conversation_members m JOIN conversations c ON c.id = m.conversation_id WHERE c.event_id = ? AND m.user_id = ?`, eventID, userID)
}

func conversationOf(t *testing.T, repo *EventRepository, eventID, userID int64) int64 {
	t.Helper()
	convo, err := repo.findUserConversationForEventPublic(t.Context(), eventID, userID)
	if err != nil {
		t.Fatalf("conversation of %d in plan %d: %v", userID, eventID, err)
	}
	return convo.ID
}

func TestRemoveMemberSideEffects(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		t.Run(groupType, func(t *testing.T) {
			env := newChatActionsEnv(t)
			eventID := env.joinedPlan(t, groupType)
			conversationID := conversationOf(t, env.repo, eventID, env.guestID)
			guest := env.dial(t, env.guestAuth)
			path := fmt.Sprintf("/api/events/%d/chat/members/%d", eventID, env.guestID)

			env.call(t, http.MethodDelete, path, env.hostToken, nil, http.StatusNoContent)

			if seen := removedFrames(t, guest, env.guestID, 1); !seen[conversationID] {
				t.Errorf("removed from %v, want %d", seen, conversationID)
			}
			expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", NotificationTypeMemberRemoved), map[string]string{
				"eventId": fmt.Sprint(eventID), "title": "Pinned " + groupType,
				"removedUserId": fmt.Sprint(env.guestID), "removedByUserId": fmt.Sprint(env.hostID),
				"body": notificationPushBody(NotificationTypeMemberRemoved, "Pinned "+groupType, ""),
			})
			if n := countRows(t, env.repo, `SELECT COUNT(*) FROM conversation_join_requests WHERE event_id = ? AND user_id = ?`, eventID, env.guestID); n != 0 {
				t.Errorf("%d join requests left", n)
			}
			wantChats := 1
			if groupType == "Single" {
				wantChats = 0
			}
			if n := countRows(t, env.repo, `SELECT COUNT(*) FROM conversations WHERE id = ?`, conversationID); n != wantChats {
				t.Errorf("%d chats left, want %d", n, wantChats)
			}
			env.call(t, http.MethodDelete, path, env.hostToken, nil, http.StatusNotFound)
		})
	}
}

func TestLeavePlanSendsNoRemovedPush(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")

	env.call(t, http.MethodDelete, fmt.Sprintf("/api/events/%d/chat/members/%d", eventID, env.guestID), env.guestAuth, nil, http.StatusNoContent)

	time.Sleep(300 * time.Millisecond)
	if n := env.pushCount("token-noah@example.com", NotificationTypeMemberRemoved); n != 0 {
		t.Errorf("leaving sent %d removed pushes", n)
	}
	if n := memberRows(t, env.repo, eventID, env.guestID); n != 0 {
		t.Errorf("still a member")
	}
}

func TestReportMemberSideEffects(t *testing.T) {
	env := newChatActionsEnv(t)
	startsAt := time.Now().Add(48 * time.Hour)
	join := func(hostID, userID int64, title string) int64 {
		eventID := mustCreatePlan(t, env.repo, hostID, "Group", title, startsAt)
		mustRequestJoin(t, env.repo, eventID, userID, "Hi", "")
		mustApproveJoin(t, env.repo, eventID, userID, hostID)
		return eventID
	}
	first := join(env.hostID, env.guestID, "First")
	second := join(env.hostID, env.guestID, "Second")
	reverse := join(env.guestID, env.hostID, "Reverse")
	firstChat := mustGroupConversation(t, env.repo, first)
	secondChat := mustGroupConversation(t, env.repo, second)
	reverseChat := mustGroupConversation(t, env.repo, reverse)
	host, guest := env.dial(t, env.hostToken), env.dial(t, env.guestAuth)

	body := env.call(t, http.MethodPost, fmt.Sprintf("/api/events/%d/members/%d/report", first, env.guestID), env.hostToken, map[string]string{"reason": "Rude"}, http.StatusCreated)

	if body["blocked"] != true || body["already_reported"] != false || body["report"] == nil {
		t.Errorf("body = %v", body)
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports`); n != 1 {
		t.Errorf("%d reports", n)
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM user_blocks`); n != 2 {
		t.Errorf("%d blocks", n)
	}
	for _, m := range []struct{ eventID, userID int64 }{{first, env.guestID}, {second, env.guestID}, {reverse, env.hostID}} {
		if n := memberRows(t, env.repo, m.eventID, m.userID); n != 0 {
			t.Errorf("user %d still in plan %d", m.userID, m.eventID)
		}
	}
	if seen := removedFrames(t, guest, env.guestID, 2); !seen[firstChat] || !seen[secondChat] {
		t.Errorf("guest removed from %v", seen)
	}
	if seen := removedFrames(t, host, env.hostID, 1); !seen[reverseChat] {
		t.Errorf("host removed from %v", seen)
	}
	time.Sleep(300 * time.Millisecond)
	if n := env.pushCount("token-noah@example.com", NotificationTypeMemberRemoved) + env.pushCount("token-ava@example.com", NotificationTypeMemberRemoved); n != 0 {
		t.Errorf("report sent %d removed pushes", n)
	}
}

func TestReportPendingMemberStays400InApp(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.requestedPlan(t, "Group")

	body := env.call(t, http.MethodPost, fmt.Sprintf("/api/events/%d/members/%d/report", eventID, env.guestID), env.hostToken, map[string]string{"reason": "Rude"}, http.StatusBadRequest)

	if body["error"] != "member is not in accepted state" {
		t.Errorf("body = %v", body)
	}
	if n := countRows(t, env.repo, `SELECT (SELECT COUNT(*) FROM user_blocks) + (SELECT COUNT(*) FROM event_reports)`); n != 0 {
		t.Errorf("%d blocks and reports", n)
	}
}

func TestDeleteEventSideEffects(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")
	conversationID := mustGroupConversation(t, env.repo, eventID)
	guest := env.dial(t, env.guestAuth)

	body := env.call(t, http.MethodDelete, fmt.Sprintf("/api/events/%d", eventID), env.hostToken, nil, http.StatusOK)

	if body["message"] != "event deleted" {
		t.Errorf("body = %v", body)
	}
	if seen := removedFrames(t, guest, env.guestID, 1); !seen[conversationID] {
		t.Errorf("removed from %v", seen)
	}
	expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", NotificationTypeEventDeleted), map[string]string{
		"eventId": fmt.Sprint(eventID), "title": "Pinned Group",
		"body": notificationPushBody(NotificationTypeEventDeleted, "Pinned Group", ""),
	})
	time.Sleep(300 * time.Millisecond)
	if n := env.pushCount("token-noah@example.com", NotificationTypeEventDeleted); n != 1 {
		t.Errorf("guest got %d deleted pushes", n)
	}
	if n := env.pushCount("token-ava@example.com", NotificationTypeEventDeleted); n != 0 {
		t.Errorf("host got %d deleted pushes", n)
	}
}

func TestSafetyServicesRefuseTheWrongActor(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")
	// Every refusal comes before the hub is needed.
	services := &ChatServices{repo: env.repo}

	if err := services.RemoveMember(t.Context(), env.guestID, eventID, env.hostID); !errors.Is(err, ErrNotEventHost) {
		t.Errorf("guest removing the host: %v", err)
	}
	if _, _, err := services.ReportAndBlock(t.Context(), env.guestID, eventID, env.hostID, "Rude"); !errors.Is(err, ErrNotEventHost) {
		t.Errorf("guest reporting the host: %v", err)
	}
	if _, _, err := services.ReportAndBlock(t.Context(), env.hostID, eventID, env.hostID, "Rude"); !errors.Is(err, ErrNotReportable) {
		t.Errorf("host reporting themselves: %v", err)
	}
	if err := services.DeletePlan(t.Context(), env.guestID, eventID); !errors.Is(err, ErrEventNotFound) {
		t.Errorf("guest deleting the plan: %v", err)
	}
	if n := countRows(t, env.repo, `SELECT (SELECT COUNT(*) FROM user_blocks) + (SELECT COUNT(*) FROM event_reports)`); n != 0 {
		t.Errorf("%d blocks and reports", n)
	}
	if n := memberRows(t, env.repo, eventID, env.hostID) + memberRows(t, env.repo, eventID, env.guestID); n != 2 {
		t.Errorf("%d members left", n)
	}
}
