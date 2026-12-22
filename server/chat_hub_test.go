package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

// slowClient is in two chats and has a full send buffer.
func slowClient(hub *ChatHub, conn *websocket.Conn) *ChatClient {
	client := &ChatClient{hub: hub, conn: conn, userID: 1, send: make(chan []byte, 1), subscriptions: map[int64]struct{}{1: {}, 2: {}}}
	client.send <- []byte("unread")
	hub.attachClient(client)
	for chat := range client.subscriptions {
		hub.subscriptions[chat] = map[*ChatClient]struct{}{client: {}}
	}
	return client
}

// expectClosed drains a send channel and fails if it is still open.
func expectClosed(t *testing.T, send <-chan []byte) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case _, open := <-send:
			if !open {
				return
			}
		case <-timeout:
			t.Fatal("the send channel is still open")
		}
	}
}

func TestSlowSocketLeavesEveryChatAtOnce(t *testing.T) {
	for name, push := range map[string]func(*ChatHub){
		"chat message":   func(hub *ChatHub) { hub.pushToConversation(1, []byte("hello")) },
		"per-user frame": func(hub *ChatHub) { hub.pushToUser(1, []byte("hello")) },
	} {
		t.Run(name, func(t *testing.T) {
			hub := NewChatHub(nil, nil, nil)
			client := slowClient(hub, nil)

			// The later frames arrive before the socket unregisters.
			push(hub)
			hub.pushToConversation(1, []byte("again"))
			hub.pushToConversation(2, []byte("other chat"))
			hub.pushToUser(1, []byte("inbox"))

			expectClosed(t, client.send)
			if len(hub.subscriptions) != 0 || len(hub.clientsByUser) != 0 {
				t.Errorf("still in chats %v, users %v", hub.subscriptions, hub.clientsByUser)
			}
		})
	}
}

// The read goroutine may have to answer after the hub dropped the socket, or
// while its buffer is full.
func TestReplyToSlowOrDroppedSocket(t *testing.T) {
	ping := map[string]any{"type": "ping"}
	overLimit := map[string]any{"type": "message:send", "conversationId": 1, "body": "One too many"}
	for _, tc := range []struct {
		name    string
		frame   map[string]any
		dropped bool
	}{
		{"ping slow", ping, false}, {"ping dropped", ping, true},
		{"rate limit slow", overLimit, false}, {"rate limit dropped", overLimit, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conns := make(chan *websocket.Conn, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					t.Errorf("upgrade: %v", err)
				}
				conns <- conn
			}))
			defer server.Close()
			phone, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			defer phone.Close()

			hub := NewChatHub(nil, nil, nil)
			client := slowClient(hub, <-conns)
			for range messageRateLimit {
				client.messageHistory = append(client.messageHistory, time.Now())
			}
			if tc.dropped {
				hub.pushToConversation(1, []byte("hello"))
			}
			go hub.Run()
			done := make(chan struct{})
			go func() {
				client.readPump()
				close(done)
			}()

			if err := phone.WriteJSON(tc.frame); err != nil {
				t.Fatalf("write: %v", err)
			}
			phone.Close()

			select {
			case <-done: // the hub took the socket's unregister too
			case <-time.After(3 * time.Second):
				t.Fatal("the read goroutine is stuck")
			}
			expectClosed(t, client.send)
		})
	}
}

func TestPingGetsPong(t *testing.T) {
	env := newChatActionsEnv(t)
	host := env.dial(t, env.hostToken)
	if err := host.WriteJSON(map[string]string{"type": "ping"}); err != nil {
		t.Fatalf("ping: %v", err)
	}
	readFrame(t, host, "pong")
}

func TestTooManyMessagesGetsRateLimited(t *testing.T) {
	env := newChatActionsEnv(t)
	host := env.dial(t, env.hostToken)
	// Messages to a chat the sender isn't in count too, and are never saved.
	for range messageRateLimit + 1 {
		if err := host.WriteJSON(map[string]any{"type": "message:send", "conversationId": 999999, "body": "Hello"}); err != nil {
			t.Fatalf("send: %v", err)
		}
	}
	if frame := readFrame(t, host, "system:error"); len(frame) != 2 || frame["code"] != "rate_limited" {
		t.Errorf("frame = %v", frame)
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
