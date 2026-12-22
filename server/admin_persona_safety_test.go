package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const reportReason = "Sent me abusive messages"

func (env *personaActionsEnv) remove(t *testing.T, eventID, userID int64) *httptest.ResponseRecorder {
	t.Helper()
	return env.act(t, fmt.Sprintf("/events/%d/users/%d/remove", eventID, userID), nil)
}

func (env *personaActionsEnv) report(t *testing.T, eventID, userID int64, reason string) *httptest.ResponseRecorder {
	t.Helper()
	return env.act(t, fmt.Sprintf("/events/%d/users/%d/report-block", eventID, userID), map[string]string{"reason": reason})
}

func (env *personaActionsEnv) deletePlan(t *testing.T, eventID int64) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodDelete, path: fmt.Sprintf("%s/events/%d", personasPath, eventID), origin: adminTestOrigin, cookie: env.cookie})
}

func (env *personaActionsEnv) audited(t *testing.T, action string, targetID int64) int {
	t.Helper()
	return countRows(t, env.repo, `SELECT COUNT(*) FROM admin_persona_audit_logs WHERE admin_user_id = ? AND persona_user_id = ? AND action = ? AND target_id = ?`,
		env.adminID, env.hostID, action, targetID)
}

func (env *personaActionsEnv) blocksOf(t *testing.T, userID int64) int {
	t.Helper()
	return countRows(t, env.repo, `SELECT COUNT(*) FROM user_blocks WHERE blocker_user_id = ? OR blocked_user_id = ?`, userID, userID)
}

func (env *personaActionsEnv) reports(t *testing.T) int {
	t.Helper()
	return countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports`)
}

func expectError(t *testing.T, label string, rec *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	expectStatus(t, label, rec, status)
	if got := decodeBody[map[string]any](t, rec)["error"]; got != message {
		t.Errorf("%s: error %q, want %q", label, got, message)
	}
}

const notInPlanMessage = "This person isn’t in the plan any more."

func TestAdminRemoveMember(t *testing.T) {
	for _, groupType := range []string{"Group", "Single"} {
		t.Run(groupType, func(t *testing.T) {
			env := newPersonaActionsEnv(t)
			eventID, _ := env.joinedChat(t, groupType, futureStart())
			audits := env.auditRows(t)

			expectStatus(t, "remove", env.remove(t, eventID, env.memberID), http.StatusNoContent)
			if n := countRows(t, env.repo, `SELECT COUNT(*) FROM conversation_members cm JOIN conversations c ON c.id = cm.conversation_id WHERE c.event_id = ? AND cm.user_id = ?`, eventID, env.memberID); n != 0 {
				t.Error("still a member")
			}
			waitForPush(t, env.push, "member-phone", NotificationTypeMemberRemoved)
			if n := env.auditRows(t) - audits; n != 1 || env.audited(t, "remove_member", env.memberID) != 1 {
				t.Errorf("%d audit rows", n)
			}

			audits, pushes := env.auditRows(t), len(env.push.getNotifications())
			for label, userID := range map[string]int64{"again": env.memberID, "the host": env.hostID, "a stranger": 999999} {
				rec := env.remove(t, eventID, userID)
				expectCode(t, label, rec, http.StatusConflict, "not_member")
				expectError(t, label, rec, http.StatusConflict, notInPlanMessage)
			}
			env.expectNothingHappened(t, "a refused removal", audits, pushes)
		})
	}
}

func TestAdminReportBlock(t *testing.T) {
	for _, state := range []string{"member", "pending requester"} {
		t.Run(state, func(t *testing.T) {
			env := newPersonaActionsEnv(t)
			second := mustCreatePersona(t, env.repo, env.adminID, "Dublin").ID
			var eventID int64
			if state == "member" {
				eventID, _ = env.joinedChat(t, "Group", futureStart())
			} else {
				eventID = env.plan(t, "Group", futureStart())
				mustRequestJoin(t, env.repo, eventID, env.memberID, "Hello", "")
			}
			audits := env.auditRows(t)

			rec := env.report(t, eventID, env.memberID, "  "+reportReason+"\n")
			expectStatus(t, "report", rec, http.StatusCreated)
			assertContractShape(t, json.RawMessage(rec.Body.Bytes()), reportBlockShape)
			if got := decodeBody[ReportBlockResponse](t, rec); !got.Blocked || got.AlreadyReported {
				t.Errorf("response = %+v", got)
			}
			if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports WHERE event_id = ? AND user_id = ? AND reported_user_id = ? AND reason = ?`,
				eventID, env.hostID, env.memberID, reportReason); n != 1 {
				t.Errorf("%d reports with the trimmed reason", n)
			}
			if n := countRows(t, env.repo, `SELECT COUNT(*) FROM user_blocks WHERE (blocker_user_id = ? AND blocked_user_id = ?) OR (blocker_user_id = ? AND blocked_user_id = ?)`,
				env.hostID, env.memberID, env.memberID, env.hostID); n != 2 {
				t.Errorf("%d blocks with this persona", n)
			}
			if n := env.blocksOf(t, second); n != 0 {
				t.Errorf("the operator's other persona has %d blocks", n)
			}
			if state == "pending requester" {
				waitForPush(t, env.push, "member-phone", NotificationTypeJoinRequestDenied)
			}
			if n := env.auditRows(t) - audits; n != 1 || env.audited(t, "report_block", env.memberID) != 1 {
				t.Errorf("%d audit rows", n)
			}

			audits, pushes := env.auditRows(t), len(env.push.getNotifications())
			again := env.report(t, eventID, env.memberID, reportReason)
			expectCode(t, "again", again, http.StatusConflict, "not_member")
			expectError(t, "again", again, http.StatusConflict, notInPlanMessage)
			expectCode(t, "the host", env.report(t, eventID, env.hostID, reportReason), http.StatusConflict, "not_member")
			env.expectNothingHappened(t, "a second report", audits, pushes)
			if n := env.reports(t); n != 1 {
				t.Errorf("%d reports", n)
			}
		})
	}
}

// A report that survived an earlier block answers 201 and says so.
func TestAdminReportAlreadyReported(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID, _ := env.joinedChat(t, "Group", futureStart())
	if _, err := env.repo.CreateMemberReport(t.Context(), eventID, env.hostID, env.memberID, "First"); err != nil {
		t.Fatalf("earlier report: %v", err)
	}
	rec := env.report(t, eventID, env.memberID, reportReason)
	expectStatus(t, "report", rec, http.StatusCreated)
	if got := decodeBody[ReportBlockResponse](t, rec); !got.Blocked || !got.AlreadyReported {
		t.Errorf("response = %+v", got)
	}
	if env.reports(t) != 1 || env.audited(t, "report_block", env.memberID) != 1 {
		t.Error("want the one earlier report and an audit row")
	}
}

func TestAdminReportReasonLimits(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID, _ := env.joinedChat(t, "Group", futureStart())

	audits, pushes := env.auditRows(t), len(env.push.getNotifications())
	for label, tc := range map[string]struct {
		body any
		want string
	}{
		"blank":      {map[string]string{"reason": "   "}, "Add a reason to send this report."},
		"missing":    {map[string]string{}, "Add a reason to send this report."},
		"too long":   {map[string]string{"reason": strings.Repeat("😀", 2001)}, "Keep the reason to 2000 characters or fewer."},
		"wrong type": {map[string]int{"reason": 7}, "The reason couldn’t be read. Shorten it and try again."},
		"oversized":  {map[string]string{"reason": strings.Repeat("x", 1<<20)}, "The reason couldn’t be read. Shorten it and try again."},
	} {
		rec := env.act(t, fmt.Sprintf("/events/%d/users/%d/report-block", eventID, env.memberID), tc.body)
		expectError(t, label, rec, http.StatusBadRequest, tc.want)
	}
	env.expectNothingHappened(t, "a refused reason", audits, pushes)
	if env.reports(t) != 0 || env.blocksOf(t, env.memberID) != 0 {
		t.Error("a refused reason saved a report or a block")
	}

	// The longest reason at its largest on the wire: every emoji as two escapes.
	escaped := json.RawMessage(`{"reason":"` + strings.Repeat(`\ud83d\ude00`, 2000) + `"}`)
	rec := env.act(t, fmt.Sprintf("/events/%d/users/%d/report-block", eventID, env.memberID), escaped)
	expectStatus(t, "longest", rec, http.StatusCreated)
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM event_reports WHERE reason = ?`, strings.Repeat("😀", 2000)); n != 1 {
		t.Error("the longest reason wasn't stored whole")
	}
}

// A slow action can use up its deadline before its audit row is written.
func TestAdminAuditOutlivesTheActionDeadline(t *testing.T) {
	env := newPersonaActionsEnv(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(adminUserIDKey, env.adminID)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	NewAdminPersonasHandler(env.repo, nil).audit(ctx, c, env.hostID, auditReportBlock, env.memberID)
	if env.audited(t, "report_block", env.memberID) != 1 {
		t.Error("no audit row")
	}
}

func TestAdminDeletePlan(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID, _ := env.joinedChat(t, "Group", futureStart())
	audits := env.auditRows(t)

	expectStatus(t, "delete", env.deletePlan(t, eventID), http.StatusNoContent)
	waitForPush(t, env.push, "member-phone", NotificationTypeEventDeleted)
	time.Sleep(100 * time.Millisecond)
	for _, n := range env.push.getNotifications() {
		if n.Token == "persona-phone" && n.Data["type"] == NotificationTypeEventDeleted {
			t.Errorf("the persona was pushed its own deletion: %v", n.Data)
		}
	}
	expectStatus(t, "workspace", env.get(t, workspacePath(eventID), env.cookie), http.StatusNotFound)
	if n := env.auditRows(t) - audits; n != 1 || env.audited(t, "delete_plan", eventID) != 1 {
		t.Errorf("%d audit rows", n)
	}

	audits, pushes := env.auditRows(t), len(env.push.getNotifications())
	expectStatus(t, "again", env.deletePlan(t, eventID), http.StatusNotFound)
	env.expectNothingHappened(t, "a second delete", audits, pushes)
}

func TestAdminSafetyRefusals(t *testing.T) {
	env := newPersonaActionsEnv(t)
	ended, _ := env.joinedChat(t, "Group", time.Now().Add(-time.Hour))
	mine, _ := env.joinedChat(t, "Group", futureStart())
	rival, err := env.repo.CreateUserWithPassword(t.Context(), "Rival", "rival@example.test", "x")
	if err != nil {
		t.Fatal(err)
	}
	rivalHost := mustCreatePersona(t, env.repo, rival.ID, "Dublin").ID
	theirs := mustCreatePlan(t, env.repo, rivalHost, "Group", "Theirs", futureStart())
	mustRequestJoin(t, env.repo, theirs, env.memberID, "Hello", "")
	mustApproveJoin(t, env.repo, theirs, env.memberID, rivalHost)

	routes := map[string]struct {
		method, suffix string
		body           any
	}{
		"remove": {http.MethodPost, fmt.Sprintf("/users/%d/remove", env.memberID), nil},
		"report": {http.MethodPost, fmt.Sprintf("/users/%d/report-block", env.memberID), map[string]string{"reason": reportReason}},
		"delete": {http.MethodDelete, "", nil},
	}
	for _, id := range []int64{ended, mine, theirs} {
		chats := countRows(t, env.repo, `SELECT COUNT(*) FROM conversations WHERE event_id = ?`, id)
		if chats != 1 {
			t.Fatalf("plan %d has %d chats", id, chats)
		}
	}
	time.Sleep(100 * time.Millisecond) // let the setup's pushes go out

	events, members := countRows(t, env.repo, `SELECT COUNT(*) FROM events`), countRows(t, env.repo, `SELECT COUNT(*) FROM conversation_members`)
	audits, pushes := env.auditRows(t), len(env.push.getNotifications())
	for name, route := range routes {
		request := func(plan any) adminRequest {
			return adminRequest{method: route.method, path: fmt.Sprintf("%s/events/%v%s", personasPath, plan, route.suffix), body: route.body, origin: adminTestOrigin, cookie: env.cookie}
		}
		expectStatus(t, name+" another operator's", env.do(t, request(theirs)), http.StatusNotFound)
		expectStatus(t, name+" unknown plan", env.do(t, request(999999)), http.StatusNotFound)
		expectStatus(t, name+" bad plan id", env.do(t, request("x")), http.StatusNotFound)
		expectCode(t, name+" ended", env.do(t, request(ended)), http.StatusGone, "event_ended")
		noOrigin := request(mine)
		noOrigin.origin = ""
		expectStatus(t, name+" no origin", env.do(t, noOrigin), http.StatusForbidden)
		signedOut := request(mine)
		signedOut.cookie = nil
		expectStatus(t, name+" signed out", env.do(t, signedOut), http.StatusUnauthorized)
	}
	for _, path := range []string{"/users/x/remove", "/users/x/report-block"} {
		expectStatus(t, "bad user id", env.act(t, fmt.Sprintf("/events/%d%s", mine, path), map[string]string{"reason": reportReason}), http.StatusNotFound)
	}
	env.expectNothingHappened(t, "a refusal", audits, pushes)
	if countRows(t, env.repo, `SELECT COUNT(*) FROM events`) != events ||
		countRows(t, env.repo, `SELECT COUNT(*) FROM conversation_members`) != members ||
		env.reports(t) != 0 || env.blocksOf(t, env.memberID) != 0 {
		t.Error("a refused request changed something")
	}
}

func TestAdminApproveBlocked409(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID := env.plan(t, "Group", futureStart())
	mustRequestJoin(t, env.repo, eventID, env.memberID, "Hello", "")
	if err := env.repo.CreateMutualBlock(t.Context(), env.hostID, env.memberID); err != nil {
		t.Fatal(err)
	}
	audits, pushes := env.auditRows(t), len(env.push.getNotifications())

	rec := env.decide(t, eventID, "approve")
	expectCode(t, "approve", rec, http.StatusConflict, "blocked")
	expectError(t, "approve", rec, http.StatusConflict, "You blocked this person. Decline their request instead.")
	env.expectNothingHappened(t, "a blocked approval", audits, pushes)
	if got := env.requestStatus(t, eventID); got != "pending" {
		t.Errorf("request is %q", got)
	}
	expectStatus(t, "decline", env.decide(t, eventID, "deny"), http.StatusOK)
}

// Both failures that log during a report are provoked. A report that fails after
// the block is saved still writes its audit row.
func TestAdminSafetyLogsNoReason(t *testing.T) {
	for table, tc := range map[string]struct {
		status, audits int
		logged         string
	}{
		"admin_persona_audit_logs": {http.StatusCreated, 0, "audit row lost"},
		"event_report_messages":    {http.StatusInternalServerError, 1, "submit report"},
	} {
		t.Run(table, func(t *testing.T) {
			env := newPersonaActionsEnv(t)
			eventID, _ := env.joinedChat(t, "Group", futureStart())
			if _, err := env.repo.db.Exec(`DROP TABLE ` + table); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			log.SetOutput(&logs)
			defer log.SetOutput(os.Stderr)

			expectStatus(t, "report", env.report(t, eventID, env.memberID, reportReason), tc.status)
			if got := logs.String(); !strings.Contains(got, tc.logged) || strings.Contains(got, reportReason) || strings.Contains(got, "@") {
				t.Errorf("log = %q", got)
			}
			if tc.audits == 1 && env.audited(t, "report_block", env.memberID) != 1 {
				t.Error("no audit row for the saved block")
			}
		})
	}
}

// closingTab is a request body whose sender leaves once it has been read.
type closingTab struct {
	io.Reader
	leave context.CancelFunc
}

func (body closingTab) Read(p []byte) (int, error) {
	defer body.leave()
	return body.Reader.Read(p)
}

// The block is saved, so its failed report must be logged with nobody left to tell.
func TestAdminLogsFailedReportAfterTabCloses(t *testing.T) {
	env := newPersonaActionsEnv(t)
	eventID, _ := env.joinedChat(t, "Group", futureStart())
	if _, err := env.repo.db.Exec(`DROP TABLE event_report_messages`); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	path := fmt.Sprintf("%s/events/%d/users/%d/report-block", personasPath, eventID, env.memberID)
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	req := httptest.NewRequest(http.MethodPost, path, closingTab{strings.NewReader(`{"reason":"` + reportReason + `"}`), leave}).WithContext(ctx)
	req.Host = adminTestHost
	req.Header.Set("Origin", adminTestOrigin)
	req.AddCookie(env.cookie)
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)

	expectStatus(t, "report", rec, statusClientClosedRequest)
	if env.blocksOf(t, env.memberID) != 2 { // one row each way
		t.Error("the block wasn't saved")
	}
	if got := logs.String(); !strings.Contains(got, "admin personas: POST "+path+": ") || strings.Contains(got, reportReason) || strings.Contains(got, "@") {
		t.Errorf("log = %q", got)
	}
}

// deleteOwnAccount is the app's DELETE /api/profile, signed in as userID.
func (env *adminTestEnv) deleteOwnAccount(t *testing.T, userID int64) *httptest.ResponseRecorder {
	t.Helper()
	user, err := env.repo.GetUserByID(t.Context(), userID)
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	token, _, err := env.auth.signer.issue(user.ID, user.Email)
	if err != nil {
		t.Fatalf("app session: %v", err)
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/profile", nil)
	req.Host = "api.example"
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	env.handler.ServeHTTP(rec, req)
	return rec
}

func TestDeleteProfileRejectedForPersona(t *testing.T) {
	// The protection doesn't depend on which operator manages the account.
	linked := func(t *testing.T, env *adminTestEnv) int64 {
		user, err := env.repo.CreateUserWithPassword(t.Context(), "Linked", "linked@example.test", "x")
		if err != nil {
			t.Fatalf("user: %v", err)
		}
		other := seedNotificationActionUser(t, env.repo, "other")
		if err := env.repo.LinkLegacyPersona(t.Context(), other, user.ID, "Dublin"); err != nil {
			t.Fatalf("link: %v", err)
		}
		return user.ID
	}
	created := func(t *testing.T, env *adminTestEnv) int64 {
		return mustCreatePersona(t, env.repo, env.adminID, "Dublin").ID
	}
	for name, persona := range map[string]func(*testing.T, *adminTestEnv) int64{"created": created, "linked": linked} {
		t.Run(name, func(t *testing.T) {
			env := setupAdminTestEnv(t)
			id := persona(t, env)
			mustCreatePlan(t, env.repo, id, "Group", "Persona plan", futureStart())

			rec := env.deleteOwnAccount(t, id)
			expectCode(t, "delete", rec, http.StatusConflict, "managed_persona")
			expectError(t, "delete", rec, http.StatusConflict, "This account is managed by the weif team and can't be deleted here.")
			if countRows(t, env.repo, `SELECT COUNT(*) FROM users WHERE id = ?`, id) != 1 {
				t.Error("user was deleted")
			}
			if countRows(t, env.repo, `SELECT COUNT(*) FROM events WHERE user_id = ?`, id) != 1 {
				t.Error("plan was deleted")
			}
		})
	}
}

func TestDeleteProfileUnchangedForRegularUser(t *testing.T) {
	for _, state := range []string{"never a persona", "retired persona"} {
		t.Run(state, func(t *testing.T) {
			env := setupAdminTestEnv(t)
			user, err := env.repo.GetUserByEmail(t.Context(), memberTestEmail)
			if err != nil {
				t.Fatalf("member: %v", err)
			}
			if state == "retired persona" {
				if err := env.repo.LinkLegacyPersona(t.Context(), env.adminID, user.ID, "Dublin"); err != nil {
					t.Fatalf("link: %v", err)
				}
				if _, err := env.repo.db.ExecContext(t.Context(), `UPDATE managed_personas SET retired_at = CURRENT_TIMESTAMP WHERE persona_user_id = ?`, user.ID); err != nil {
					t.Fatalf("retire: %v", err)
				}
			}
			expectStatus(t, "delete", env.deleteOwnAccount(t, user.ID), http.StatusOK)
			if countRows(t, env.repo, `SELECT COUNT(*) FROM users WHERE id = ?`, user.ID) != 0 {
				t.Error("user remains")
			}
		})
	}
}

func TestDeleteProfileKeepsAccountWhenPersonaCheckFails(t *testing.T) {
	env := setupAdminTestEnv(t)
	id := mustCreatePersona(t, env.repo, env.adminID, "Dublin").ID
	if _, err := env.repo.db.ExecContext(t.Context(), `DROP TABLE managed_personas`); err != nil {
		t.Fatalf("break the check: %v", err)
	}
	expectStatus(t, "delete", env.deleteOwnAccount(t, id), http.StatusInternalServerError)
	if countRows(t, env.repo, `SELECT COUNT(*) FROM users WHERE id = ?`, id) != 1 {
		t.Error("user was deleted")
	}
}
