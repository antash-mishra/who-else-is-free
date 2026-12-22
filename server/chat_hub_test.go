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

// A new 1:1 chat's intro follows the membership updates that subscribe both
// people to it, so a broadcast must never overtake an update queued before it.
func TestHubAppliesMembershipBeforeBroadcast(t *testing.T) {
	const (
		rounds   = 200
		userID   = int64(1)
		openChat = int64(1)
		newChat  = int64(2)
	)
	missed := 0
	for range rounds {
		hub := NewChatHub(nil, nil, nil)
		client := &ChatClient{hub: hub, userID: userID, send: make(chan []byte, 64), subscriptions: map[int64]struct{}{openChat: {}}}
		hub.attachClient(client)
		hub.subscriptions[openChat] = map[*ChatClient]struct{}{client: {}}

		// The update for the new chat waits behind others, so the old hub had to
		// win many coin tosses in a row.
		for i := range int64(10) {
			hub.NotifyMembership(100+i, userID, "added")
		}
		hub.NotifyMembership(newChat, userID, "added")
		go hub.Run()
		hub.broadcast <- chatBroadcast{conversationID: newChat, payload: []byte("intro")}
		hub.broadcast <- chatBroadcast{conversationID: openChat, payload: []byte("end")}

		got := false
		for frame := range client.send {
			if string(frame) == "intro" {
				got = true
			}
			if string(frame) == "end" {
				break
			}
		}
		if !got {
			missed++
		}
	}
	if missed > 0 {
		t.Errorf("the new member missed the message in %d of %d rounds", missed, rounds)
	}
}

// Join request frames carry the requester's name, photo and intro.
func TestJoinRequestFramesReachOnlyTheHost(t *testing.T) {
	for _, tc := range []struct{ groupType, action string }{
		{"Group", "created"}, {"Group", "approved"}, {"Group", "denied"}, {"Single", "denied"},
	} {
		t.Run(tc.groupType+" "+tc.action, func(t *testing.T) {
			env := newChatActionsEnv(t)
			// Noah is already in the plan; Mia asks to join it.
			eventID := env.joinedPlan(t, tc.groupType)
			conversationID := conversationOf(t, env.repo, eventID, env.guestID)
			miaID := seedNotificationActionUser(t, env.repo, "mia")
			miaAuth := env.issueTokenForEmail(t, "mia@notification-actions.test")
			requests := fmt.Sprintf("/api/events/%d/chat/requests", eventID)
			ask := func() {
				t.Helper()
				env.call(t, http.MethodPost, requests, miaAuth, map[string]string{"message": "Secret intro"}, http.StatusCreated)
			}
			if tc.action != "created" {
				ask()
			}
			host, guest, mia := env.dial(t, env.hostToken), env.dial(t, env.guestAuth), env.dial(t, miaAuth)

			switch tc.action {
			case "created":
				ask()
			case "approved":
				env.call(t, http.MethodPost, fmt.Sprintf("%s/%d/approve", requests, miaID), env.hostToken, nil, http.StatusOK)
			case "denied":
				env.call(t, http.MethodPost, fmt.Sprintf("%s/%d/deny", requests, miaID), env.hostToken, nil, http.StatusOK)
			}

			frame := readFrame(t, host, "conversation:join_request")
			request := frame["request"].(map[string]any)
			if frame["action"] != tc.action || int64(frame["conversationId"].(float64)) != conversationID ||
				int64(request["userId"].(float64)) != miaID || request["message"] != "Secret intro" {
				t.Errorf("host frame = %v", frame)
			}

			// A later message proves nothing is still on its way to the others.
			if _, err := env.services().SendChatMessage(t.Context(), env.hostID, conversationID, "The end", ""); err != nil {
				t.Fatalf("send: %v", err)
			}
			expectNoJoinRequestFrame(t, "member", guest)
			if tc.action == "approved" {
				expectNoJoinRequestFrame(t, "accepted person", mia)
			}
		})
	}
}

// Whether to push is decided outside the hub's goroutine, while sockets come and
// go. The race detector fails this test if the two share a map without a lock.
func TestPushCheckWhileSocketsChange(t *testing.T) {
	env := newChatActionsEnv(t)
	conversationID := conversationOf(t, env.repo, env.joinedPlan(t, "Group"), env.guestID)
	sent := make(chan error, 1)
	go func() {
		for range 15 {
			if _, err := env.services().SendChatMessage(context.Background(), env.hostID, conversationID, "Hello", ""); err != nil {
				sent <- err
				return
			}
		}
		sent <- nil
	}()

	for {
		guest := dialWS(t, env.apiTestEnv, env.guestAuth)
		for _, active := range []int64{conversationID, 0, conversationID} {
			if err := guest.WriteJSON(map[string]any{"type": "presence:active_conversation", "conversationId": active}); err != nil {
				t.Fatalf("presence: %v", err)
			}
		}
		guest.Close()
		select {
		case err := <-sent:
			if err != nil {
				t.Errorf("send: %v", err)
			}
			return
		default:
		}
	}
}

// expectNoJoinRequestFrame reads up to the chat message "The end".
func expectNoJoinRequestFrame(t *testing.T, who string, conn *websocket.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	for {
		var frame struct {
			Type    string `json:"type"`
			Message struct {
				Body string `json:"body"`
			} `json:"message"`
		}
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatalf("%s: decode %s: %v", who, raw, err)
		}
		if frame.Type == "conversation:join_request" {
			t.Errorf("%s got %s", who, raw)
		}
		if frame.Message.Body == "The end" {
			return
		}
	}
}
