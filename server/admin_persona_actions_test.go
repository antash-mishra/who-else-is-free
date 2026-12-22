package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type personaActionsEnv struct {
	*adminTestEnv
	cookie           *http.Cookie
	hostID, memberID int64
}

// newPersonaActionsEnv has one operator, one persona and one ordinary member
// whose phone is registered for pushes.
func newPersonaActionsEnv(t *testing.T) *personaActionsEnv {
	t.Helper()
	env := &personaActionsEnv{adminTestEnv: setupAdminTestEnv(t)}
	env.hostID = mustCreatePersona(t, env.repo, env.adminID, "Dublin").ID
	member, err := env.repo.GetUserByEmail(t.Context(), memberTestEmail)
	if err != nil {
		t.Fatalf("member: %v", err)
	}
	env.memberID = member.ID
	for id, token := range map[int64]string{env.hostID: "persona-phone", env.memberID: "member-phone"} {
		if err := env.repo.UpsertPushToken(t.Context(), id, token, token, "android"); err != nil {
			t.Fatalf("push token: %v", err)
		}
	}
	env.cookie = env.signIn(t)
	return env
}

func (env *personaActionsEnv) plan(t *testing.T, groupType string, startsAt time.Time) int64 {
	t.Helper()
	return mustCreatePlan(t, env.repo, env.hostID, groupType, "Persona plan", startsAt)
}

func (env *personaActionsEnv) act(t *testing.T, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodPost, path: personasPath + path, body: body, origin: adminTestOrigin, cookie: env.cookie})
}

func (env *personaActionsEnv) decide(t *testing.T, eventID int64, decision string) *httptest.ResponseRecorder {
	t.Helper()
	return env.act(t, fmt.Sprintf("/events/%d/requests/%d/%s", eventID, env.memberID, decision), nil)
}

func (env *personaActionsEnv) requestStatus(t *testing.T, eventID int64) string {
	t.Helper()
	var status string
	if err := env.repo.db.QueryRow(`SELECT status FROM conversation_join_requests WHERE event_id = ? AND user_id = ? ORDER BY id DESC`, eventID, env.memberID).Scan(&status); err != nil {
		t.Fatalf("request status: %v", err)
	}
	return status
}

// expectNothingHappened: no audit row, and no push after giving one time to go out.
func (env *personaActionsEnv) expectNothingHappened(t *testing.T, label string, audits, pushes int) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	if n := env.auditRows(t); n != audits {
		t.Errorf("%s wrote %d audit rows", label, n-audits)
	}
	if n := len(env.push.getNotifications()); n != pushes {
		t.Errorf("%s sent %d pushes", label, n-pushes)
	}
}

func expectCode(t *testing.T, label string, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	expectStatus(t, label, rec, status)
	if got := decodeBody[map[string]string](t, rec)["code"]; got != code {
		t.Errorf("%s: code %q, want %q", label, got, code)
	}
}

var futureStart = func() time.Time { return time.Now().Add(48 * time.Hour) }

func TestAdminDecidesAsHost(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		for decision, want := range map[string]struct{ status, action, push string }{
			"approve": {"approved", "approve_request", NotificationTypeJoinRequestApproved},
			"deny":    {"denied", "deny_request", NotificationTypeJoinRequestDenied},
		} {
			t.Run(groupType+" "+decision, func(t *testing.T) {
				env := newPersonaActionsEnv(t)
				eventID := env.plan(t, groupType, futureStart())
				mustRequestJoin(t, env.repo, eventID, env.memberID, "Hello", "")
				audits := env.auditRows(t)

				rec := env.decide(t, eventID, decision)
				expectStatus(t, decision, rec, http.StatusOK)
				assertContractShape(t, json.RawMessage(rec.Body.Bytes()), requestDecidedShape)
				if got := env.requestStatus(t, eventID); got != want.status {
					t.Errorf("status = %q", got)
				}
				var decidedBy int64
				if err := env.repo.db.QueryRow(`SELECT decided_by FROM conversation_join_requests WHERE event_id = ?`, eventID).Scan(&decidedBy); err != nil || decidedBy != env.hostID {
					t.Errorf("decided by %d (%v), want the persona %d", decidedBy, err, env.hostID)
				}
				waitForPush(t, env.push, "member-phone", want.push)
				if n := env.auditRows(t) - audits; n != 1 {
					t.Errorf("%d audit rows", n)
				}
				if n := countRows(t, env.repo, `SELECT COUNT(*) FROM admin_persona_audit_logs WHERE admin_user_id = ? AND persona_user_id = ? AND action = ? AND target_id = ?`,
					env.adminID, env.hostID, want.action, env.memberID); n != 1 {
					t.Errorf("no audit row for %s", want.action)
				}

				// Someone was quicker on the phone.
				audits, pushes := env.auditRows(t), len(env.push.getNotifications())
				for _, late := range []string{"approve", "deny"} {
					expectCode(t, "late "+late, env.decide(t, eventID, late), http.StatusConflict, "request_not_pending")
				}
				env.expectNothingHappened(t, "a late decision", audits, pushes)
			})
		}
	}
}

func TestAdminApproveKeepsGroupMessagesUnread(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID := env.plan(t, "Group", futureStart())
	other, err := env.repo.CreateUserWithPassword(t.Context(), "Other", "other@example.test", "x")
	if err != nil {
		t.Fatal(err)
	}
	mustRequestJoin(t, env.repo, eventID, other.ID, "Hi", "")
	mustApproveJoin(t, env.repo, eventID, other.ID, env.hostID)
	conversationID := mustGroupConversation(t, env.repo, eventID)
	mustSendMessage(t, env.repo, conversationID, other.ID, "Where do we meet?", MessageKindUser)
	mustRequestJoin(t, env.repo, eventID, env.memberID, "Hello", "")

	expectStatus(t, "approve", env.decide(t, eventID, "approve"), http.StatusOK)
	if event := env.firstEvent(t, env.cookie); event.UnreadMessages != 1 || event.PendingRequests != 0 {
		t.Errorf("after accepting: %d unread, %d requests", event.UnreadMessages, event.PendingRequests)
	}
}

func TestAdminApproveSingleLeavesNothingUnread(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID := env.plan(t, "Single", futureStart())
	mustRequestJoin(t, env.repo, eventID, env.memberID, "Hello", "")
	expectStatus(t, "approve", env.decide(t, eventID, "approve"), http.StatusOK)
	if event := env.firstEvent(t, env.cookie); event.UnreadMessages != 0 {
		t.Errorf("the intro just answered counts as %d unread", event.UnreadMessages)
	}
}

func TestAdminDecideRefusals(t *testing.T) {
	env := newPersonaActionsEnv(t)
	ended := env.plan(t, "Group", time.Now().Add(-time.Hour))
	mustRequestJoin(t, env.repo, ended, env.memberID, "Hello", "")

	rival, err := env.repo.CreateUserWithPassword(t.Context(), "Rival", "rival@example.test", "x")
	if err != nil {
		t.Fatal(err)
	}
	theirs := mustCreatePlan(t, env.repo, mustCreatePersona(t, env.repo, rival.ID, "Dublin").ID, "Group", "Theirs", futureStart())
	mustRequestJoin(t, env.repo, theirs, env.memberID, "Hello", "")

	audits, pushes := env.auditRows(t), len(env.push.getNotifications())
	for _, decision := range []string{"approve", "deny"} {
		expectCode(t, "ended "+decision, env.decide(t, ended, decision), http.StatusGone, "event_ended")
		expectStatus(t, "another operator's "+decision, env.decide(t, theirs, decision), http.StatusNotFound)
		expectStatus(t, "missing plan "+decision, env.decide(t, 999999, decision), http.StatusNotFound)
		expectStatus(t, "bad id "+decision, env.act(t, "/events/x/requests/1/"+decision, nil), http.StatusNotFound)
		expectStatus(t, "bad user "+decision, env.act(t, fmt.Sprintf("/events/%d/requests/x/%s", ended, decision), nil), http.StatusNotFound)
		path := fmt.Sprintf("%s/events/%d/requests/%d/%s", personasPath, theirs, env.memberID, decision)
		expectStatus(t, "signed out", env.do(t, adminRequest{method: http.MethodPost, path: path, origin: adminTestOrigin}), http.StatusUnauthorized)
		expectStatus(t, "no origin", env.do(t, adminRequest{method: http.MethodPost, path: path, cookie: env.cookie}), http.StatusForbidden)
	}
	env.expectNothingHappened(t, "a refusal", audits, pushes)
	for _, id := range []int64{ended, theirs} {
		if got := env.requestStatus(t, id); got != "pending" {
			t.Errorf("plan %d: request is %q", id, got)
		}
	}
}
