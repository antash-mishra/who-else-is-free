package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// These tests pin what the app's accept, decline and send do for everyone
// involved, so the dashboard can share the code without changing the app.

type chatActionsEnv struct {
	*apiTestEnv
	push                 *mockPushSender
	hostID, guestID      int64
	hostToken, guestAuth string
}

func newChatActionsEnv(t *testing.T) *chatActionsEnv {
	t.Helper()
	push := &mockPushSender{}
	env := &chatActionsEnv{apiTestEnv: setupAPITestEnvWithPush(t, push), push: push}
	env.hostToken = env.issueTokenForEmail(t, "ava@example.com")
	env.guestAuth = env.issueTokenForEmail(t, "noah@example.com")
	for email, id := range map[string]*int64{"ava@example.com": &env.hostID, "noah@example.com": &env.guestID} {
		user, err := env.repo.GetUserByEmail(t.Context(), email)
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}
		*id = user.ID
		if err := env.repo.UpsertPushToken(t.Context(), user.ID, "token-"+email, "device-"+email, "android"); err != nil {
			t.Fatalf("push token: %v", err)
		}
	}
	return env
}

// requestedPlan creates a plan hosted by Ava that Noah asked to join.
func (env *chatActionsEnv) requestedPlan(t *testing.T, groupType string) int64 {
	t.Helper()
	eventID := mustCreatePlan(t, env.repo, env.hostID, groupType, "Pinned "+groupType, time.Now().Add(48*time.Hour))
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), env.guestAuth, map[string]string{"message": "Hi, can I come?"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("join request: %d", resp.StatusCode)
	}
	return eventID
}

func (env *chatActionsEnv) decide(t *testing.T, eventID int64, decision string, want int) map[string]any {
	t.Helper()
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests/%d/%s", eventID, env.guestID, decision), env.hostToken, nil)
	if resp.StatusCode != want {
		t.Fatalf("%s: status %d, want %d", decision, resp.StatusCode, want)
	}
	return decodeJSON[map[string]any](t, resp)
}

func (env *chatActionsEnv) dial(t *testing.T, token string) *websocket.Conn {
	t.Helper()
	conn := dialWS(t, env.apiTestEnv, token)
	time.Sleep(100 * time.Millisecond) // let the hub register the socket
	return conn
}

// waitForPush returns the first push of a type sent to a device token.
func waitForPush(t *testing.T, push *mockPushSender, token, kind string) map[string]string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range push.getNotifications() {
			if n.Token == token && n.Data["type"] == kind {
				return n.Data
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %s push to %s", kind, token)
	return nil
}

func expectFields(t *testing.T, label string, got map[string]string, want map[string]string) {
	t.Helper()
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s: %s = %q, want %q", label, key, got[key], value)
		}
	}
}

func readFrame(t *testing.T, conn *websocket.Conn, kind string) map[string]any {
	t.Helper()
	var frame map[string]any
	if err := json.Unmarshal(readWSFrameOfType(t, conn, kind, 3*time.Second), &frame); err != nil {
		t.Fatalf("decode %s: %v", kind, err)
	}
	return frame
}

func readCursor(t *testing.T, repo *EventRepository, conversationID, userID int64) int64 {
	t.Helper()
	var id int64
	if err := repo.db.QueryRow(`SELECT COALESCE(MAX(last_read_message_id), 0) FROM conversation_read_state WHERE conversation_id = ? AND user_id = ?`, conversationID, userID).Scan(&id); err != nil {
		t.Fatalf("read cursor: %v", err)
	}
	return id
}

// unreadFor counts like the app and the dashboard: system notices never count.
func unreadFor(t *testing.T, repo *EventRepository, conversationID, userID int64) int {
	t.Helper()
	return countRows(t, repo, `SELECT COUNT(*) FROM messages WHERE conversation_id = ? AND sender_id <> ? AND kind <> 'system' AND id > ?`,
		conversationID, userID, readCursor(t, repo, conversationID, userID))
}

func (env *chatActionsEnv) requestTaskReason(t *testing.T) (state, reason string) {
	t.Helper()
	if err := env.db.QueryRow(`SELECT action_state, COALESCE(action_reason, '') FROM notifications WHERE user_id = ? AND type = ? ORDER BY id DESC LIMIT 1`, env.hostID, NotificationTypeJoinRequestCreated).Scan(&state, &reason); err != nil {
		t.Fatalf("host's request notification: %v", err)
	}
	return state, reason
}

func TestApproveJoinSideEffects(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		t.Run(groupType, func(t *testing.T) {
			env := newChatActionsEnv(t)
			eventID := env.requestedPlan(t, groupType)
			waitForInboxRow(t, env.apiTestEnv, env.hostToken, NotificationTypeJoinRequestCreated, 3*time.Second)
			host, guest := env.dial(t, env.hostToken), env.dial(t, env.guestAuth)

			body := env.decide(t, eventID, "approve", http.StatusOK)
			conversationID := int64(body["conversationId"].(float64))
			if status := body["request"].(map[string]any)["status"]; status != "approved" {
				t.Errorf("status = %v", status)
			}

			if frame := readFrame(t, guest, "conversation:membership"); frame["action"] != "added" {
				t.Errorf("guest membership frame = %v", frame)
			}
			if groupType == "Single" {
				if frame := readFrame(t, host, "conversation:membership"); frame["action"] != "added" {
					t.Errorf("host membership frame = %v", frame)
				}
				intro := readFrame(t, host, "message:new")["message"].(map[string]any)
				if intro["body"] != "Hi, can I come?" {
					t.Errorf("intro frame = %v", intro)
				}
			} else if frame := readFrame(t, host, "conversation:join_request"); frame["action"] != "approved" {
				t.Errorf("join request frame = %v", frame)
			}
			joined := readFrame(t, host, "message:new")["message"].(map[string]any)
			if joined["body"] != "Noah Smith joined the plan" || joined["kind"] != "system" {
				t.Errorf("announcement frame = %v", joined)
			}

			if n := unreadFor(t, env.repo, conversationID, env.hostID); n != 0 {
				t.Errorf("approving left %d unread for the host", n)
			}
			if groupType == "Group" && readCursor(t, env.repo, conversationID, env.hostID) == 0 {
				t.Error("approving in the app did not move the host's read cursor")
			}
			if state, reason := env.requestTaskReason(t); state != "resolved" || reason != "request_approved" {
				t.Errorf("host's task = %s/%s", state, reason)
			}
			expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", NotificationTypeJoinRequestApproved), map[string]string{
				"eventId": fmt.Sprint(eventID), "conversationId": fmt.Sprint(conversationID), "title": "Pinned " + groupType,
				"body": notificationPushBody(NotificationTypeJoinRequestApproved, "Pinned "+groupType, ""),
			})
			env.decide(t, eventID, "approve", http.StatusConflict)
		})
	}
}

func TestDenyJoinSideEffects(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.requestedPlan(t, "Group")
	waitForInboxRow(t, env.apiTestEnv, env.hostToken, NotificationTypeJoinRequestCreated, 3*time.Second)
	host := env.dial(t, env.hostToken)

	body := env.decide(t, eventID, "deny", http.StatusOK)
	if status := body["request"].(map[string]any)["status"]; status != "denied" {
		t.Errorf("status = %v", status)
	}
	if frame := readFrame(t, host, "conversation:join_request"); frame["action"] != "denied" {
		t.Errorf("join request frame = %v", frame)
	}
	if state, reason := env.requestTaskReason(t); state != "resolved" || reason != "request_denied" {
		t.Errorf("host's task = %s/%s", state, reason)
	}
	expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", NotificationTypeJoinRequestDenied), map[string]string{
		"eventId": fmt.Sprint(eventID), "title": "Pinned Group",
		"body": notificationPushBody(NotificationTypeJoinRequestDenied, "Pinned Group", ""),
	})
	member, err := env.repo.IsConversationMember(context.Background(), mustGroupConversation(t, env.repo, eventID), env.guestID)
	if err != nil || member {
		t.Errorf("declined guest is a member: %v, %v", member, err)
	}
	env.decide(t, eventID, "deny", http.StatusNotFound)
}

func TestHandleSendSideEffects(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := mustCreatePlan(t, env.repo, env.hostID, "Group", "Pinned chat", time.Now().Add(48*time.Hour))
	mustRequestJoin(t, env.repo, eventID, env.guestID, "Hi", "")
	mustApproveJoin(t, env.repo, eventID, env.guestID, env.hostID)
	conversationID := mustGroupConversation(t, env.repo, eventID)
	host := env.dial(t, env.hostToken)

	send := func(body string) {
		t.Helper()
		if err := host.WriteJSON(map[string]any{"type": "message:send", "conversationId": conversationID, "body": body, "tempId": "t1"}); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	send("   ") // ignored
	send(" See you there ")
	frame := readFrame(t, host, "message:new")
	msg := frame["message"].(map[string]any)
	if frame["tempId"] != "t1" || msg["body"] != " See you there " || msg["kind"] != "user" || int64(msg["senderId"].(float64)) != env.hostID {
		t.Errorf("frame = %v", frame)
	}
	expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", "chat.message"), map[string]string{
		"conversationId": fmt.Sprint(conversationID), "eventId": fmt.Sprint(eventID), "senderId": fmt.Sprint(env.hostID),
		"senderName": "Ava Johnson", "title": "Pinned chat", "body": "Ava Johnson:  See you there ",
	})
	if got := readCursor(t, env.repo, conversationID, env.hostID); got != int64(msg["id"].(float64)) {
		t.Errorf("sender read up to %d", got)
	}
	for _, n := range env.push.getNotifications() {
		if n.Token == "token-ava@example.com" {
			t.Errorf("sender got a push: %v", n.Data)
		}
	}
}

// Message times are stored in whole seconds, so messages sent in quick
// succession share one. They must still come back in the order they were sent,
// and opening the chat must mark the last of them as read.
func TestMessagesSentInTheSameSecondKeepTheirOrder(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.requestedPlan(t, "Group")
	env.decide(t, eventID, "approve", http.StatusOK)
	convos, err := env.repo.ListConversations(t.Context(), env.hostID)
	if err != nil {
		t.Fatalf("list conversations: %v", err)
	}
	var conversationID int64
	for _, convo := range convos {
		if convo.EventID != nil && *convo.EventID == eventID {
			conversationID = convo.ID
		}
	}
	for _, body := range []string{"one", "two", "three", "four"} {
		if _, err := env.repo.CreateMessage(t.Context(), CreateMessageParams{
			ConversationID: conversationID, SenderID: env.guestID, Body: body, DeliveryStatus: "sent", Kind: MessageKindUser,
		}); err != nil {
			t.Fatalf("create %s: %v", body, err)
		}
	}
	if _, err := env.repo.db.ExecContext(t.Context(), `UPDATE messages SET created_at = '2026-12-24 02:00:00' WHERE conversation_id = ?`, conversationID); err != nil {
		t.Fatalf("share one second: %v", err)
	}

	type page struct {
		Messages []struct {
			Body string `json:"body"`
		} `json:"messages"`
	}
	var got []string
	for _, query := range []string{"limit=2", "limit=2&offset=2"} {
		resp := env.doRequest(t, http.MethodGet, fmt.Sprintf("/api/conversations/%d/messages?%s", conversationID, query), env.hostToken, nil)
		for _, message := range decodeJSON[page](t, resp).Messages {
			got = append(got, message.Body)
		}
		if query == "limit=2" {
			unread, err := env.repo.ListConversations(t.Context(), env.hostID)
			if err != nil {
				t.Fatalf("list conversations: %v", err)
			}
			for _, convo := range unread {
				if convo.ID == conversationID && convo.UnreadCount != 0 {
					t.Errorf("unread after opening the chat = %d, want 0", convo.UnreadCount)
				}
			}
		}
	}
	if want := "[four three two one]"; fmt.Sprint(got) != want {
		t.Errorf("newest first = %v, want %s", got, want)
	}
}
