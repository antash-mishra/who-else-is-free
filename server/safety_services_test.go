package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"modernc.org/sqlite"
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
				"coverKey": defaultCoverKey,
				"body":     notificationPushBody(NotificationTypeMemberRemoved, "Pinned "+groupType, ""),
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
	const coverID = "11111111-2222-3333-4444-555555555555"
	if _, err := env.db.Exec(`INSERT INTO event_cover_uploads (id, user_id) VALUES (?, ?)`, coverID, env.hostID); err != nil {
		t.Fatalf("cover upload: %v", err)
	}
	if _, err := env.db.Exec(`UPDATE events SET cover_upload_id = ? WHERE id = ?`, coverID, eventID); err != nil {
		t.Fatalf("custom cover: %v", err)
	}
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
		"body":     notificationPushBody(NotificationTypeEventDeleted, "Pinned Group", ""),
		"coverKey": defaultCoverKey, "coverUrl": "/api/event-covers/" + coverID,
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
	if _, _, err := services.ReportAndBlock(t.Context(), env.guestID, eventID, env.hostID, "Rude", true); !errors.Is(err, ErrNotEventHost) {
		t.Errorf("guest reporting the host: %v", err)
	}
	if _, _, err := services.ReportAndBlock(t.Context(), env.hostID, eventID, env.hostID, "Rude", true); !errors.Is(err, ErrNotReportable) {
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

func (env *chatActionsEnv) services() *ChatServices {
	return &ChatServices{repo: env.repo, hub: env.hub}
}

func (env *chatActionsEnv) requestStatus(t *testing.T, eventID int64) string {
	t.Helper()
	var status string
	if err := env.db.QueryRow(`SELECT status FROM conversation_join_requests WHERE event_id = ? AND user_id = ?`, eventID, env.guestID).Scan(&status); err != nil {
		t.Fatalf("request for plan %d: %v", eventID, err)
	}
	return status
}

func (env *chatActionsEnv) expectBlocked(t *testing.T) {
	t.Helper()
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM user_blocks WHERE (blocker_user_id = ? AND blocked_user_id = ?) OR (blocker_user_id = ? AND blocked_user_id = ?)`, env.hostID, env.guestID, env.guestID, env.hostID); n != 2 {
		t.Errorf("%d block rows, want 2", n)
	}
}

func TestReportSavesIntro(t *testing.T) {
	for name, accepted := range map[string]bool{"member": true, "pending requester": false} {
		t.Run(name, func(t *testing.T) {
			env := newChatActionsEnv(t)
			eventID := env.requestedPlan(t, "Group")
			if accepted {
				env.decide(t, eventID, "approve", http.StatusOK)
			}
			report, _, err := env.services().ReportAndBlock(t.Context(), env.hostID, eventID, env.guestID, "Rude", !accepted)
			if err != nil {
				t.Fatalf("report: %v", err)
			}
			expectIntro := func(when string) {
				t.Helper()
				var intro sql.NullString
				if err := env.db.QueryRow(`SELECT subject_intro FROM event_reports WHERE id = ?`, report.ID).Scan(&intro); err != nil {
					t.Fatalf("%s: %v", when, err)
				}
				if intro.String != "Hi, can I come?" {
					t.Errorf("%s: intro = %v", when, intro)
				}
			}
			expectIntro("after the report")
			if err := env.services().DeletePlan(t.Context(), env.hostID, eventID); err != nil {
				t.Fatalf("delete plan: %v", err)
			}
			expectIntro("after the plan is deleted")
			if _, err := env.repo.DeleteUserAccount(t.Context(), env.guestID); err != nil {
				t.Fatalf("delete account: %v", err)
			}
			expectIntro("after the account is deleted")
		})
	}
}

func TestReportAndBlockPendingRequester(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.requestedPlan(t, "Group")
	otherHost := seedNotificationActionUser(t, env.repo, "otherhost")
	otherPlan := mustCreatePlan(t, env.repo, otherHost, "Group", "Other", time.Now().Add(48*time.Hour))

	report, already, err := env.services().ReportAndBlock(t.Context(), env.hostID, eventID, env.guestID, "Rude", true)
	if err != nil || already || report == nil {
		t.Fatalf("report = %v, already = %v, err = %v", report, already, err)
	}

	if status := env.requestStatus(t, eventID); status != "denied" {
		t.Errorf("request is %s", status)
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports WHERE reported_user_id = ?`, env.guestID); n != 1 {
		t.Errorf("%d reports", n)
	}
	env.expectBlocked(t)
	expectFields(t, "push", waitForPush(t, env.push, "token-noah@example.com", NotificationTypeJoinRequestDenied), map[string]string{"eventId": fmt.Sprint(eventID)})
	if _, err := env.repo.CreateJoinRequest(t.Context(), eventID, env.guestID, "Again"); !errors.Is(err, ErrUsersBlocked) {
		t.Errorf("asking again: %v", err)
	}
	if _, err := env.repo.CreateJoinRequest(t.Context(), otherPlan, env.guestID, "Hi"); err != nil {
		t.Errorf("asking another host: %v", err)
	}
}

func TestReportDeclinesOtherRequests(t *testing.T) {
	for name, member := range map[string]bool{"member": true, "pending requester": false} {
		t.Run(name, func(t *testing.T) {
			env := newChatActionsEnv(t)
			soon := time.Now().Add(48 * time.Hour)
			ask := func(hostID int64, title string, startsAt time.Time) int64 {
				eventID := mustCreatePlan(t, env.repo, hostID, "Group", title, startsAt)
				mustRequestJoin(t, env.repo, eventID, env.guestID, "Hi", "")
				return eventID
			}
			first := ask(env.hostID, "First", soon)
			second := ask(env.hostID, "Second", soon)
			ended := ask(env.hostID, "Ended", time.Now().Add(-48*time.Hour))
			elsewhere := ask(seedNotificationActionUser(t, env.repo, "otherhost"), "Elsewhere", soon)
			reported := first
			if member {
				reported = ask(env.hostID, "Joined", soon)
				mustApproveJoin(t, env.repo, reported, env.guestID, env.hostID)
			}

			if _, _, err := env.services().ReportAndBlock(t.Context(), env.hostID, reported, env.guestID, "Rude", !member); err != nil {
				t.Fatalf("report: %v", err)
			}

			for eventID, want := range map[int64]string{first: "denied", second: "denied", ended: "pending", elsewhere: "pending"} {
				if status := env.requestStatus(t, eventID); status != want {
					t.Errorf("request for plan %d is %s, want %s", eventID, status, want)
				}
			}
			waitForPush(t, env.push, "token-noah@example.com", NotificationTypeJoinRequestDenied)
			time.Sleep(300 * time.Millisecond)
			pushes := map[string]int{}
			for _, sent := range env.push.getNotifications() {
				if sent.Token == "token-noah@example.com" && sent.Data["type"] == NotificationTypeJoinRequestDenied {
					pushes[sent.Data["eventId"]]++
				}
			}
			if len(pushes) != 2 || pushes[fmt.Sprint(first)] != 1 || pushes[fmt.Sprint(second)] != 1 {
				t.Errorf("declined pushes by plan = %v, want one each for %d and %d", pushes, first, second)
			}
			if n := memberRows(t, env.repo, reported, env.guestID); n != 0 {
				t.Errorf("still a member")
			}
		})
	}
}

// The host accepted on a phone while the dashboard's report dialog was open.
func TestReportAfterAcceptedElsewhere(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")

	if _, _, err := env.services().ReportAndBlock(t.Context(), env.hostID, eventID, env.guestID, "Rude", true); err != nil {
		t.Fatalf("report: %v", err)
	}

	env.expectBlocked(t)
	if n := memberRows(t, env.repo, eventID, env.guestID); n != 0 {
		t.Errorf("still a member")
	}
}

func TestApproveRefusedWhenBlocked(t *testing.T) {
	// One direction each: either person's block is enough.
	for _, tc := range []struct {
		groupType   string
		hostBlocked bool
	}{{"Group", true}, {"Single", false}} {
		t.Run(tc.groupType, func(t *testing.T) {
			env := newChatActionsEnv(t)
			eventID := env.requestedPlan(t, tc.groupType)
			blocker, blocked := env.guestID, env.hostID
			if tc.hostBlocked {
				blocker, blocked = env.hostID, env.guestID
			}
			if _, err := env.db.Exec(insertUserBlock, blocker, blocked); err != nil {
				t.Fatalf("block: %v", err)
			}

			body := env.decide(t, eventID, "approve", http.StatusForbidden)

			if body["error"] != "interaction blocked between users" {
				t.Errorf("body = %v", body)
			}
			if status := env.requestStatus(t, eventID); status != "pending" {
				t.Errorf("request is %s", status)
			}
			if n := memberRows(t, env.repo, eventID, env.guestID); n != 0 {
				t.Errorf("requester was added")
			}
			time.Sleep(300 * time.Millisecond)
			if n := env.pushCount("token-noah@example.com", NotificationTypeJoinRequestApproved); n != 0 {
				t.Errorf("%d approved pushes", n)
			}
		})
	}
}

// Removing a Single plan's guest deletes the chat, so the report must copy the
// messages first.
func TestReportKeepsMessagesOfDeletedSingleChat(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Single")
	conversationID := conversationOf(t, env.repo, eventID, env.guestID)
	mustSendMessage(t, env.repo, conversationID, env.guestID, "Something rude", MessageKindUser)

	env.call(t, http.MethodPost, fmt.Sprintf("/api/events/%d/members/%d/report", eventID, env.guestID), env.hostToken, map[string]string{"reason": "Rude"}, http.StatusCreated)

	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM conversations WHERE id = ?`, conversationID); n != 0 {
		t.Errorf("the chat is still there")
	}
	for _, body := range []string{"Hi, can I come?", "Something rude"} {
		if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_report_messages WHERE conversation_id = ? AND body = ?`, conversationID, body); n != 1 {
			t.Errorf("%d copies of %q", n, body)
		}
	}
}

func TestReportAlreadyFiledStillRemoves(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")
	second := mustCreatePlan(t, env.repo, env.hostID, "Group", "Second", time.Now().Add(48*time.Hour))
	mustRequestJoin(t, env.repo, second, env.guestID, "Hi", "")
	mustApproveJoin(t, env.repo, second, env.guestID, env.hostID)
	if _, err := env.repo.CreateMemberReport(t.Context(), eventID, env.hostID, env.guestID, "Rude"); err != nil {
		t.Fatalf("first report: %v", err)
	}

	body := env.call(t, http.MethodPost, fmt.Sprintf("/api/events/%d/members/%d/report", eventID, env.guestID), env.hostToken, map[string]string{"reason": "Rude"}, http.StatusOK)

	if report, present := body["report"]; !present || report != nil || body["already_reported"] != true || body["blocked"] != true {
		t.Errorf("body = %v", body)
	}
	if n := memberRows(t, env.repo, eventID, env.guestID) + memberRows(t, env.repo, second, env.guestID); n != 0 {
		t.Errorf("still in %d plans", n)
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports`); n != 1 {
		t.Errorf("%d reports", n)
	}
}

func TestReportAndBlockFailureAfterBlockIsMarked(t *testing.T) {
	env := newChatActionsEnv(t)
	eventID := env.joinedPlan(t, "Group")
	if _, err := env.db.Exec(`CREATE TRIGGER fail_report BEFORE INSERT ON event_reports BEGIN SELECT RAISE(ABORT, 'no'); END;`); err != nil {
		t.Fatalf("trigger: %v", err)
	}

	_, _, err := env.services().ReportAndBlock(t.Context(), env.hostID, eventID, env.guestID, "Rude", false)
	if !errors.Is(err, errDecisionSaved) {
		t.Errorf("err = %v", err)
	}
	env.expectBlocked(t)

	body := env.call(t, http.MethodPost, fmt.Sprintf("/api/events/%d/members/%d/report", eventID, env.guestID), env.hostToken, map[string]string{"reason": "Rude"}, http.StatusInternalServerError)
	if body["error"] != "failed to submit report" {
		t.Errorf("body = %v", body)
	}
}

// onTestHook runs when a trigger calls test_hook(), which lets a test act at an
// exact point inside a service call.
var onTestHook = func() {}

func init() {
	sqlite.MustRegisterScalarFunction("test_hook", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		onTestHook()
		return nil, nil
	})
}

// A phone that goes offline must not leave the blocked person in other plans.
func TestReportFinishesAfterCallerDisconnects(t *testing.T) {
	for name, trigger := range map[string]string{
		"while the report is saved": `CREATE TRIGGER disconnect AFTER INSERT ON event_reports BEGIN SELECT test_hook(); END;`,
		"right after the report":    `CREATE TRIGGER disconnect BEFORE UPDATE ON conversation_join_requests BEGIN SELECT test_hook(); END;`,
	} {
		t.Run(name, func(t *testing.T) {
			env := newChatActionsEnv(t)
			plan := func(hostID, userID int64, title string, accept bool) int64 {
				t.Helper()
				eventID := mustCreatePlan(t, env.repo, hostID, "Group", title, time.Now().Add(48*time.Hour))
				mustRequestJoin(t, env.repo, eventID, userID, "Hi", "")
				if accept {
					mustApproveJoin(t, env.repo, eventID, userID, hostID)
				}
				return eventID
			}
			reported := plan(env.hostID, env.guestID, "Reported", true)
			second := plan(env.hostID, env.guestID, "Second", true)
			reverse := plan(env.guestID, env.hostID, "Reverse", true)
			waiting := []int64{plan(env.hostID, env.guestID, "Waiting", false), plan(env.hostID, env.guestID, "Waiting too", false)}
			ctx, disconnect := context.WithCancel(t.Context())
			defer disconnect()
			onTestHook = disconnect
			defer func() { onTestHook = func() {} }()
			if _, err := env.db.Exec(trigger); err != nil {
				t.Fatalf("trigger: %v", err)
			}

			report, _, err := env.services().ReportAndBlock(ctx, env.hostID, reported, env.guestID, "Rude", false)

			if ctx.Err() == nil {
				t.Fatal("the caller never disconnected")
			}
			if err != nil || report == nil {
				t.Errorf("report = %v, err = %v", report, err)
			}
			env.expectBlocked(t)
			for _, eventID := range waiting {
				if status := env.requestStatus(t, eventID); status != "denied" {
					t.Errorf("request for plan %d is %s", eventID, status)
				}
			}
			for _, m := range []struct{ eventID, userID int64 }{{reported, env.guestID}, {second, env.guestID}, {reverse, env.hostID}} {
				if n := memberRows(t, env.repo, m.eventID, m.userID); n != 0 {
					t.Errorf("user %d still in plan %d", m.userID, m.eventID)
				}
			}
		})
	}
}

// The app only accepts a retry while the person is still in the reported plan.
func TestReportRemovesReportedPlanLast(t *testing.T) {
	env := newChatActionsEnv(t)
	join := func(hostID, userID int64, title string) int64 {
		eventID := mustCreatePlan(t, env.repo, hostID, "Group", title, time.Now().Add(48*time.Hour))
		mustRequestJoin(t, env.repo, eventID, userID, "Hi", "")
		mustApproveJoin(t, env.repo, eventID, userID, hostID)
		return eventID
	}
	reported := join(env.hostID, env.guestID, "Reported")
	join(env.hostID, env.guestID, "Second")
	join(env.guestID, env.hostID, "Reverse")
	// This hub isn't running, so its queue keeps the order of the removals.
	hub := NewChatHub(env.repo, nil, nil)

	if _, _, err := (&ChatServices{repo: env.repo, hub: hub}).ReportAndBlock(t.Context(), env.hostID, reported, env.guestID, "Rude", false); err != nil {
		t.Fatalf("report: %v", err)
	}

	if n := len(hub.membership); n != 3 {
		t.Fatalf("%d removals, want 3", n)
	}
	var last membershipUpdate
	for len(hub.membership) > 0 {
		last = <-hub.membership
	}
	if want := mustGroupConversation(t, env.repo, reported); last.conversationID != want {
		t.Errorf("last removal is from chat %d, want %d", last.conversationID, want)
	}
}

// The dashboard only accepts a retry while the person still waits to join the
// reported plan, or is in it.
func TestReportDeclinesReportedPlanLast(t *testing.T) {
	env := newChatActionsEnv(t)
	var plans []int64
	for _, title := range []string{"Before", "Reported", "After"} {
		eventID := mustCreatePlan(t, env.repo, env.hostID, "Group", title, time.Now().Add(48*time.Hour))
		mustRequestJoin(t, env.repo, eventID, env.guestID, "Hi", "")
		plans = append(plans, eventID)
	}
	// This hub isn't running, so its queue keeps the order of the declines.
	hub := NewChatHub(env.repo, nil, env.push)

	if _, _, err := (&ChatServices{repo: env.repo, hub: hub}).ReportAndBlock(t.Context(), env.hostID, plans[1], env.guestID, "Rude", true); err != nil {
		t.Fatalf("report: %v", err)
	}

	var declined []int64
	for len(hub.direct) > 0 {
		var frame joinRequestEvent
		if err := json.Unmarshal((<-hub.direct).payload, &frame); err != nil {
			t.Fatalf("decode frame: %v", err)
		}
		if frame.Type == "conversation:join_request" {
			declined = append(declined, frame.Request.EventID)
		}
	}
	if want := []int64{plans[0], plans[2], plans[1]}; !slices.Equal(declined, want) {
		t.Errorf("declined in order %v, want %v", declined, want)
	}
}

// The database has one connection. This test takes it between each of the
// approval's steps and saves the block there, so every gap is covered.
func TestApproveChecksBlockInsideTransaction(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		t.Run(groupType, func(t *testing.T) {
			env := newChatActionsEnv(t)
			hold := func() *sql.Conn {
				t.Helper()
				conn, err := env.db.Conn(t.Context())
				if err != nil {
					t.Fatalf("take the connection: %v", err)
				}
				return conn
			}
			waitFor := func(count int64, done <-chan error) {
				deadline := time.Now().Add(100 * time.Millisecond)
				for env.db.Stats().WaitCount < count && len(done) == 0 && time.Now().Before(deadline) {
					time.Sleep(50 * time.Microsecond)
				}
			}
			for gap := 0; ; gap++ {
				if gap == 50 {
					t.Fatal("the approval never finished")
				}
				eventID := mustCreatePlan(t, env.repo, env.hostID, groupType, fmt.Sprintf("Gap %d", gap), time.Now().Add(48*time.Hour))
				mustRequestJoin(t, env.repo, eventID, env.guestID, "Hi", "")

				conn := hold()
				waits := env.db.Stats().WaitCount
				done := make(chan error, 1)
				go func() {
					_, err := env.repo.ApproveJoinRequest(context.Background(), eventID, env.guestID, env.hostID)
					done <- err
				}()
				waitFor(waits+1, done)
				for range gap {
					waits = env.db.Stats().WaitCount
					conn.Close() // the waiting approval gets the connection
					conn = hold()
					waitFor(waits+2, done)
				}

				var status string
				if err := conn.QueryRowContext(t.Context(), `SELECT status FROM conversation_join_requests WHERE event_id = ?`, eventID).Scan(&status); err != nil {
					t.Fatalf("request: %v", err)
				}
				if status == "approved" {
					conn.Close()
					if err := <-done; err != nil {
						t.Errorf("approval: %v", err)
					}
					if gap == 0 {
						t.Error("the block was never saved before the approval")
					}
					return
				}
				if _, err := conn.ExecContext(t.Context(), insertUserBlock, env.hostID, env.guestID); err != nil {
					t.Fatalf("block: %v", err)
				}
				conn.Close()

				if err := <-done; !errors.Is(err, ErrUsersBlocked) {
					t.Errorf("block saved in gap %d: err = %v", gap, err)
				}
				if n := memberRows(t, env.repo, eventID, env.guestID); n != 0 {
					t.Errorf("block saved in gap %d: the requester was added", gap)
				}
				if _, err := env.db.Exec(`DELETE FROM user_blocks`); err != nil {
					t.Fatalf("unblock: %v", err)
				}
			}
		})
	}
}

// A block is the answer even when the person is already in the plan.
func TestApproveReportsBlockBeforeMembership(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		t.Run(groupType, func(t *testing.T) {
			env := newChatActionsEnv(t)
			eventID := env.joinedPlan(t, groupType)
			env.decide(t, eventID, "approve", http.StatusConflict)
			if err := env.repo.CreateMutualBlock(t.Context(), env.hostID, env.guestID); err != nil {
				t.Fatalf("block: %v", err)
			}
			env.decide(t, eventID, "approve", http.StatusForbidden)
		})
	}
}
