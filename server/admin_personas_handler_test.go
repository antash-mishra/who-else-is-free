package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

const personasPath = "/api/admin/personas"

func workspacePath(eventID any) string {
	return fmt.Sprintf("%s/events/%v/workspace", personasPath, eventID)
}

// newPersonaAPIEnv returns the real two-host server, seeded, and a signed-in
// operator's cookie.
func newPersonaAPIEnv(t *testing.T) (*adminTestEnv, *http.Cookie) {
	t.Helper()
	t.Setenv("PERSONA_BASE_EMAIL", personaTestBase)
	env := setupAdminTestEnv(t)
	cfg := testSeedConfig()
	cfg.operatorEmail = adminTestEmail
	if _, err := seedPersonas(context.Background(), env.repo, cfg, time.Now()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return env, env.signIn(t)
}

func (env *adminTestEnv) get(t *testing.T, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodGet, path: path, cookie: cookie})
}

func (env *adminTestEnv) createPersona(t *testing.T, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
	t.Helper()
	return env.do(t, adminRequest{method: http.MethodPost, path: personasPath, body: body, origin: adminTestOrigin, cookie: cookie})
}

func (env *adminTestEnv) auditRows(t *testing.T) int {
	t.Helper()
	return countRows(t, env.repo, `SELECT COUNT(*) FROM admin_persona_audit_logs`)
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return out
}

func expectNoStore(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s: Cache-Control = %q, want no-store", label, got)
	}
	if got := rec.Header().Get("ETag"); got != "" {
		t.Errorf("%s: unexpected ETag %q", label, got)
	}
}

func (env *adminTestEnv) firstEvent(t *testing.T, cookie *http.Cookie) PersonaEvent {
	t.Helper()
	rec := env.get(t, personasPath+"/events", cookie)
	expectStatus(t, "events", rec, http.StatusOK)
	events := decodeBody[PersonaEventsResponse](t, rec).Events
	if len(events) == 0 {
		t.Fatal("no events")
	}
	return events[0]
}

func TestPersonaRoutesRequireSession(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	event := env.firstEvent(t, cookie)
	personas, audits := countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`), env.auditRows(t)
	for _, path := range []string{personasPath, personasPath + "/events", workspacePath(event.ID)} {
		rec := env.get(t, path, nil)
		expectStatus(t, path, rec, http.StatusUnauthorized)
		expectNoStore(t, path, rec)
	}
	expectStatus(t, "create", env.createPersona(t, nil, gin.H{"city": "Dublin"}), http.StatusUnauthorized)
	noOrigin := env.do(t, adminRequest{method: http.MethodPost, path: personasPath, cookie: cookie, body: gin.H{"city": "Dublin"}})
	expectStatus(t, "create without origin", noOrigin, http.StatusForbidden)
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`); n != personas || env.auditRows(t) != audits {
		t.Fatal("a refused request changed data")
	}
}

func TestPersonasListShape(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	audits := env.auditRows(t)
	rec := env.get(t, personasPath, cookie)
	expectStatus(t, "list", rec, http.StatusOK)
	assertContractShape(t, json.RawMessage(rec.Body.Bytes()), personaListShape)
	list := decodeBody[PersonaListResponse](t, rec)
	if len(list.Personas) != 3 || list.NextAliasEmail != "operator+weif4@example.test" || list.BaseEmail != personaTestBase {
		t.Fatalf("%d personas, next %q, base %q", len(list.Personas), list.NextAliasEmail, list.BaseEmail)
	}
	if got := strings.Join(list.Cities, "|"); got != "Austin|Dublin|London" {
		t.Fatalf("cities = %q", got)
	}

	rec = env.get(t, personasPath+"/events", cookie)
	expectStatus(t, "events", rec, http.StatusOK)
	assertContractShape(t, json.RawMessage(rec.Body.Bytes()), personaEventsShape)
	if n := env.auditRows(t); n != audits {
		t.Fatalf("reads wrote %d audit rows", n-audits)
	}
}

func TestPersonasListWithoutUsableBaseEmail(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	personas := countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`)
	// Codes can't be sent to the last one, so its accounts would be unreachable.
	for _, base := range []string{"", "not-an-email", "operator@localhost"} {
		t.Setenv("PERSONA_BASE_EMAIL", base)
		rec := env.get(t, personasPath, cookie)
		expectStatus(t, base, rec, http.StatusOK)
		list := decodeBody[PersonaListResponse](t, rec)
		if list.NextAliasEmail != "" || list.BaseEmail != "" || len(list.Personas) != personas {
			t.Errorf("base %q: next %q, base %q, %d personas", base, list.NextAliasEmail, list.BaseEmail, len(list.Personas))
		}
		rec = env.createPersona(t, cookie, gin.H{"city": "Dublin"})
		expectStatus(t, base, rec, http.StatusServiceUnavailable)
		if got := rec.Body.String(); got != `{"error":"Set PERSONA_BASE_EMAIL on the server to add people."}` {
			t.Errorf("base %q: body = %s", base, got)
		}
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`); n != personas {
		t.Fatalf("personas %d -> %d", personas, n)
	}
}

func TestCreatePersonaWritesAudit(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	audits := env.auditRows(t)
	rec := env.createPersona(t, cookie, gin.H{"city": " London ", "note": "  Runs hikes "})
	expectStatus(t, "create", rec, http.StatusCreated)
	expectNoStore(t, "create", rec)
	assertContractShape(t, json.RawMessage(rec.Body.Bytes()), personaCreatedShape)
	persona := decodeBody[PersonaCreatedResponse](t, rec).Persona
	if persona.Name != "" || persona.Email != "operator+weif4@example.test" || persona.City != "London" || persona.Note != "Runs hikes" || persona.Ready || persona.Legacy {
		t.Fatalf("persona = %+v", persona)
	}
	if n := env.auditRows(t) - audits; n != 1 {
		t.Fatalf("audit rows = %d, want 1", n)
	}
	if n := countRows(t, env.repo, `SELECT COUNT(*) FROM admin_persona_audit_logs WHERE admin_user_id = ? AND persona_user_id = ? AND action = 'create_persona'`, env.adminID, persona.ID); n != 1 {
		t.Fatalf("matching audit rows = %d, want 1", n)
	}
	if _, err := env.repo.ManagedPersona(context.Background(), env.adminID, persona.ID); err != nil {
		t.Fatalf("managed persona: %v", err)
	}
}

func TestCreatePersonaAndAuditSucceedOrFailTogether(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	users, personas := countRows(t, env.repo, `SELECT COUNT(*) FROM users`), countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`)
	if _, err := env.repo.db.Exec(`DROP TABLE admin_persona_audit_logs`); err != nil {
		t.Fatalf("drop audit table: %v", err)
	}
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	rec := env.createPersona(t, cookie, gin.H{"city": "Dublin", "note": "private note"})
	expectStatus(t, "create", rec, http.StatusInternalServerError)
	expectNoStore(t, "create", rec)
	if got := rec.Body.String(); got != `{"error":"Something went wrong. Please try again."}` {
		t.Errorf("body = %s", got)
	}
	if countRows(t, env.repo, `SELECT COUNT(*) FROM users`) != users || countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`) != personas {
		t.Error("the persona was created without its audit row")
	}
	if !strings.Contains(logs.String(), "audit") || strings.Contains(logs.String(), "@") || strings.Contains(logs.String(), "private note") {
		t.Errorf("log = %q", logs.String())
	}
}

func TestCreatePersonaRejectsBadInput(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	personas, audits := countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`), env.auditRows(t)
	for name, tc := range map[string]struct {
		body any
		want string
	}{
		"long city":      {gin.H{"city": strings.Repeat("é", 61)}, "60 characters"},
		"control city":   {gin.H{"city": "Dub\x00lin"}, "control"},
		"long note":      {gin.H{"city": "Dublin", "note": strings.Repeat("é", 121)}, "120"},
		"wrong type":     {gin.H{"city": 5}, "read"},
		"not an object":  {"Dublin", "read"},
		"oversized body": {gin.H{"city": "Dublin", "note": strings.Repeat("x", 1<<20)}, "read"},
		"empty body":     {nil, "read"},
	} {
		rec := env.createPersona(t, cookie, tc.body)
		expectStatus(t, name, rec, http.StatusBadRequest)
		expectNoStore(t, name, rec)
		if got := decodeBody[map[string]string](t, rec)["error"]; !strings.Contains(got, tc.want) {
			t.Errorf("%s: error = %q, want it to mention %q", name, got, tc.want)
		}
	}
	if countRows(t, env.repo, `SELECT COUNT(*) FROM managed_personas`) != personas || env.auditRows(t) != audits {
		t.Fatal("a rejected request changed data")
	}
	// Trimmed first, and counted in characters rather than bytes.
	note := strings.Repeat("é", 120)
	expectStatus(t, "longest note", env.createPersona(t, cookie, gin.H{"city": "Dublin", "note": " " + note + " "}), http.StatusCreated)

}

func (env *adminTestEnv) createCity(t *testing.T, cookie *http.Cookie, city string) string {
	t.Helper()
	rec := env.createPersona(t, cookie, gin.H{"city": city})
	expectStatus(t, "create in "+city, rec, http.StatusCreated)
	return decodeBody[PersonaCreatedResponse](t, rec).Persona.City
}

func (env *adminTestEnv) listCities(t *testing.T, cookie *http.Cookie) (string, string) {
	t.Helper()
	rec := env.get(t, personasPath, cookie)
	expectStatus(t, "list", rec, http.StatusOK)
	return strings.Join(decodeBody[PersonaListResponse](t, rec).Cities, "|"), rec.Header().Get("ETag")
}

func TestCreatePersonaTakesAnyCity(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	_, before := env.listCities(t, cookie)
	for _, tc := range []struct{ in, want string }{
		{"  New \t  York ", "New York"}, // new, normalised
		{"new york", "New York"},        // the existing spelling wins
		{" DUBLIN ", "Dublin"},
		{"Málaga", "Málaga"},
		{"MÁLAGA", "Málaga"}, // SQLite's LOWER would miss the Á
		{"", ""},
		{"   ", ""},
		{strings.Repeat("é", 60), strings.Repeat("é", 60)},
	} {
		if got := env.createCity(t, cookie, tc.in); got != tc.want {
			t.Errorf("city %q stored as %q, want %q", tc.in, got, tc.want)
		}
	}
	expectStatus(t, "no city key", env.createPersona(t, cookie, gin.H{"note": "x"}), http.StatusCreated)

	got, after := env.listCities(t, cookie)
	if want := "Austin|Dublin|London|Málaga|New York|" + strings.Repeat("é", 60); got != want {
		t.Errorf("cities = %q, want %q", got, want)
	}
	if after == before {
		t.Error("the ETag did not change with the cities")
	}
}

func TestPersonaCitiesAreSortedIgnoringCaseAndNeverNull(t *testing.T) {
	t.Setenv("PERSONA_BASE_EMAIL", personaTestBase)
	env := setupAdminTestEnv(t)
	cookie := env.signIn(t)
	rec := env.get(t, personasPath, cookie)
	expectStatus(t, "empty list", rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"cities":[]`) {
		t.Fatalf("body = %s", rec.Body)
	}
	env.createCity(t, cookie, "")
	env.createCity(t, cookie, "cork")
	env.createCity(t, cookie, "Berlin")
	env.createCity(t, cookie, "austin")
	if got, _ := env.listCities(t, cookie); got != "austin|Berlin|cork" {
		t.Fatalf("cities = %q", got)
	}
}

func TestPersonaCitiesStayWithTheirOperator(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	ctx := context.Background()
	other, err := env.repo.CreateUserWithPassword(ctx, "Other", "other@example.test", "x")
	if err != nil {
		t.Fatalf("other operator: %v", err)
	}
	mustCreatePersona(t, env.repo, other.ID, "PARIS")
	mustCreatePersona(t, env.repo, other.ID, "Oslo")
	if got := env.createCity(t, cookie, "paris"); got != "paris" {
		t.Errorf("another operator's spelling was used: %q", got)
	}
	if got, _ := env.listCities(t, cookie); got != "Austin|Dublin|London|paris" {
		t.Errorf("cities = %q", got)
	}

	// A retired persona no longer owns a spelling or a list entry.
	if _, err := env.repo.db.Exec(`UPDATE managed_personas SET retired_at = CURRENT_TIMESTAMP WHERE city_tag = 'paris'`); err != nil {
		t.Fatalf("retire: %v", err)
	}
	if got := env.createCity(t, cookie, "Paris"); got != "Paris" {
		t.Errorf("a retired spelling was used: %q", got)
	}
}

func TestWorkspaceOfOtherOperatorsPlanIs404(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	ctx := context.Background()
	other, err := env.repo.CreateUserWithPassword(ctx, "Other", "other@example.test", "x")
	if err != nil {
		t.Fatalf("other operator: %v", err)
	}
	if err := env.repo.GrantAdmin(ctx, other.ID, nil); err != nil {
		t.Fatalf("grant: %v", err)
	}
	soon := time.Now().Add(48 * time.Hour)
	theirs := mustCreatePlan(t, env.repo, mustCreatePersona(t, env.repo, other.ID, "London").ID, "Group", "Theirs", soon)
	ordinary := mustCreatePlan(t, env.repo, other.ID, "Group", "Nobody's persona", soon)

	expectStatus(t, "own plan", env.get(t, workspacePath(env.firstEvent(t, cookie).ID), cookie), http.StatusOK)

	audits := env.auditRows(t)
	missing := env.get(t, workspacePath(999999), cookie)
	expectStatus(t, "missing plan", missing, http.StatusNotFound)
	for name, id := range map[string]any{
		"other operator's plan": theirs, "ordinary plan": ordinary, "not a number": "abc", "zero": 0, "too large": "99999999999999999999",
	} {
		rec := env.get(t, workspacePath(id), cookie)
		expectStatus(t, name, rec, http.StatusNotFound)
		expectNoStore(t, name, rec)
		if rec.Body.String() != missing.Body.String() {
			t.Errorf("%s: body %s differs from a missing plan's %s", name, rec.Body, missing.Body)
		}
	}
	if n := env.auditRows(t); n != audits {
		t.Errorf("refused reads wrote %d audit rows", n-audits)
	}
	for _, path := range []string{personasPath, personasPath + "/events"} {
		if body := env.get(t, path, cookie).Body.String(); strings.Contains(body, "Theirs") || strings.Contains(body, "weif4@") {
			t.Errorf("%s shows another operator's data", path)
		}
	}
}

func TestMarkReadClearsUnread(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	event := env.firstEvent(t, cookie)
	if event.UnreadMessages != 2 {
		t.Fatalf("seeded unread = %d, want 2", event.UnreadMessages)
	}
	chat := decodeBody[Workspace](t, env.get(t, workspacePath(event.ID), cookie)).Conversations[0]
	mark := func(messageID int64) *httptest.ResponseRecorder {
		return env.do(t, adminRequest{
			method: http.MethodPost, path: fmt.Sprintf("%s/conversations/%d/read", personasPath, chat.ID),
			body: map[string]any{"message_id": messageID}, origin: adminTestOrigin, cookie: cookie,
		})
	}
	newest := len(chat.Messages) - 1
	// Up to the message before the newest: the newest stays unread. Going back changes nothing.
	for _, step := range []struct{ message, unread int }{{newest - 1, 1}, {newest, 0}, {0, 0}} {
		expectStatus(t, "read", mark(chat.Messages[step.message].ID), http.StatusNoContent)
		if got := env.firstEvent(t, cookie).UnreadMessages; got != step.unread {
			t.Errorf("after reading message %d: unread = %d, want %d", step.message, got, step.unread)
		}
	}
	expectStatus(t, "no message id", mark(0), http.StatusBadRequest)
	expectStatus(t, "unknown message", mark(999999), http.StatusNotFound)
	elsewhere := 0
	for _, other := range decodeBody[PersonaEventsResponse](t, env.get(t, personasPath+"/events", cookie)).Events {
		workspace := decodeBody[Workspace](t, env.get(t, workspacePath(other.ID), cookie))
		for _, conversation := range workspace.Conversations {
			if conversation.ID != chat.ID && len(conversation.Messages) > 0 {
				expectStatus(t, "another chat's message", mark(conversation.Messages[0].ID), http.StatusNotFound)
				elsewhere++
			}
		}
	}
	if elsewhere == 0 {
		t.Error("the seed has no other chat with messages")
	}
	if _, err := env.repo.db.Exec(`UPDATE managed_personas SET retired_at = CURRENT_TIMESTAMP`); err != nil {
		t.Fatalf("retire: %v", err)
	}
	expectStatus(t, "retired persona", mark(chat.Messages[newest].ID), http.StatusNotFound)
}

func TestMarkReadOnlyWorksForOwnPersonas(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	event := env.firstEvent(t, cookie)
	chat := decodeBody[Workspace](t, env.get(t, workspacePath(event.ID), cookie)).Conversations[0]
	other, err := env.repo.CreateUserWithPassword(context.Background(), "Other", "other@example.test", "x")
	if err != nil {
		t.Fatalf("other operator: %v", err)
	}
	newest := chat.Messages[len(chat.Messages)-1].ID
	if err := env.repo.MarkPersonaConversationRead(context.Background(), other.ID, chat.ID, newest); !errors.Is(err, ErrNotManaged) {
		t.Errorf("another operator: err = %v, want ErrNotManaged", err)
	}
	request := adminRequest{
		method: http.MethodPost, path: fmt.Sprintf("%s/conversations/%d/read", personasPath, chat.ID),
		body: map[string]any{"message_id": newest}, cookie: cookie,
	}
	expectStatus(t, "without the dashboard's origin", env.do(t, request), http.StatusForbidden)
	request.origin, request.cookie = adminTestOrigin, nil
	expectStatus(t, "signed out", env.do(t, request), http.StatusUnauthorized)
	if got := env.firstEvent(t, cookie).UnreadMessages; got != event.UnreadMessages {
		t.Errorf("refused reads changed unread from %d to %d", event.UnreadMessages, got)
	}
}

// Nothing on the server stops an account from hosting or joining before its
// profile is finished, and its email must not show when it does.
func TestPublicResponsesHideAliasOfUnfinishedPersona(t *testing.T) {
	env, _ := newPersonaAPIEnv(t)
	ctx := context.Background()
	soon := time.Now().Add(48 * time.Hour)
	persona := mustCreatePersona(t, env.repo, env.adminID, "Dublin")
	guest, err := env.repo.CreateUserWithPassword(ctx, "Guest", "guest@example.test", "x")
	if err != nil {
		t.Fatalf("guest: %v", err)
	}
	hosted := mustCreatePlan(t, env.repo, persona.ID, "Group", "Hosted before setup", soon)
	joined := mustCreatePlan(t, env.repo, guest.ID, "Group", "Joined before setup", soon)
	mustRequestJoin(t, env.repo, joined, persona.ID, "", "")
	mustApproveJoin(t, env.repo, joined, persona.ID, guest.ID)
	token, _, err := env.auth.signer.issue(guest.ID, guest.Email)
	if err != nil {
		t.Fatalf("app session: %v", err)
	}

	paths := map[string]string{"/api/events": "Hosted before setup"}
	for id, title := range map[int64]string{hosted: "Hosted before setup", joined: "Joined before setup"} {
		code, err := env.repo.EnsureEventShareCode(ctx, id)
		if err != nil {
			t.Fatalf("share code: %v", err)
		}
		paths["/api/share/"+code], paths["/p/"+code] = title, title
		paths[fmt.Sprintf("/api/events/%d", id)] = title
	}
	paths[fmt.Sprintf("/api/events/%d/members", joined)] = fmt.Sprintf(`"id":%d,"name":""`, persona.ID)
	for path, want := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "api.example"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		expectStatus(t, path, rec, http.StatusOK)
		body := html.UnescapeString(rec.Body.String()) // pages write + as &#43;
		if !strings.Contains(body, want) {
			t.Errorf("%s doesn't contain %q", path, want)
		}
		if strings.Contains(body, "+weif") || strings.Contains(body, "operator") {
			t.Errorf("%s shows the persona's alias", path)
		}
	}
}

// Onboarding starts from the stored name and needs one to continue, so an empty
// name makes the operator enter a real one.
func TestNewPersonaSignsInWithEmptyName(t *testing.T) {
	env, _ := newPersonaAPIEnv(t)
	ctx := context.Background()
	persona := mustCreatePersona(t, env.repo, env.adminID, "Dublin")
	if _, err := env.repo.CreateEmailLoginCode(ctx, appLoginCodes, persona.Email, env.auth.hashEmailLoginCode(persona.Email, "123456"), env.auth.clock()); err != nil {
		t.Fatalf("store code: %v", err)
	}
	type session struct {
		User struct {
			ID              int64   `json:"id"`
			Name            *string `json:"name"`
			ProfileComplete *bool   `json:"profile_complete"`
		} `json:"user"`
		Token        string `json:"token"`
		RefreshToken string `json:"refresh_token"`
	}
	post := func(path string, body any) session {
		t.Helper()
		rec := env.do(t, adminRequest{method: http.MethodPost, host: "api.example", path: path, body: body})
		expectStatus(t, path, rec, http.StatusOK)
		got := decodeBody[session](t, rec)
		if got.User.ID != persona.ID || got.User.Name == nil || *got.User.Name != "" || got.User.ProfileComplete == nil || *got.User.ProfileComplete || got.Token == "" {
			t.Fatalf("%s: %s", path, rec.Body)
		}
		return got
	}
	signedIn := post("/api/email-login/verify", gin.H{"email": persona.Email, "code": "123456"})
	refreshed := post("/api/session/refresh", gin.H{"refresh_token": signedIn.RefreshToken})

	finish := func(name string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(gin.H{"name": name, "gender": "Female", "age": 30})
		req := httptest.NewRequest(http.MethodPut, "/api/profile", bytes.NewReader(body))
		req.Host = "api.example"
		req.Header.Set("Authorization", "Bearer "+refreshed.Token)
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		return rec
	}
	expectStatus(t, "finish without a name", finish(""), http.StatusBadRequest)
	expectStatus(t, "finish with a name", finish("Mara"), http.StatusOK)
	got, err := env.repo.ManagedPersona(ctx, env.adminID, persona.ID)
	if err != nil || got.Name != "Mara" || !got.Ready {
		t.Fatalf("persona after onboarding = %+v, %v", got, err)
	}
}

func TestCreatePersonaWithoutFreeAlias(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	for i := 4; i < 4+personaAliasMaxTries; i++ {
		if _, err := env.repo.CreateUserWithPassword(context.Background(), "Taken", aliasEmail(personaTestBase, i), "x"); err != nil {
			t.Fatalf("take alias: %v", err)
		}
	}
	rec := env.get(t, personasPath, cookie)
	expectStatus(t, "list", rec, http.StatusOK)
	if list := decodeBody[PersonaListResponse](t, rec); len(list.Personas) != 3 || list.NextAliasEmail != "" {
		t.Errorf("%d personas, next alias %q", len(list.Personas), list.NextAliasEmail)
	}
	rec = env.createPersona(t, cookie, gin.H{"city": "Dublin"})
	expectStatus(t, "create", rec, http.StatusServiceUnavailable)
	if got := rec.Body.String(); got != `{"error":"The next addresses for new people are already in use. Change PERSONA_BASE_EMAIL on the server."}` {
		t.Errorf("body = %s", got)
	}
}

func TestPersonaFailLogsOnlyRealFailures(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	repo, _ := newPersonaTestRepo(t)
	h := NewAdminPersonasHandler(repo, nil)
	read := func(ctx context.Context) int {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, personasPath, nil).WithContext(ctx)
		h.list(c)
		return c.Writer.Status()
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if status := read(cancelled); status != statusClientClosedRequest || logs.Len() != 0 {
		t.Errorf("cancelled request: status %d, log %q", status, logs.String())
	}
	if err := repo.db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	if status := read(context.Background()); status != http.StatusInternalServerError || !strings.Contains(logs.String(), "admin personas:") {
		t.Errorf("failed request: status %d, log %q", status, logs.String())
	}
}

// jsonKeys calls visit for every object key in value.
func jsonKeys(value any, visit func(key string)) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			jsonKeys(item, visit)
		}
	case map[string]any:
		for key, item := range v {
			visit(key)
			jsonKeys(item, visit)
		}
	}
}

func TestWorkspaceOmitsAgeAndGender(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	events := decodeBody[PersonaEventsResponse](t, env.get(t, personasPath+"/events", cookie)).Events
	audits, people := env.auditRows(t), 0
	for _, event := range events {
		rec := env.get(t, workspacePath(event.ID), cookie)
		expectStatus(t, event.Title, rec, http.StatusOK)
		ws := decodeBody[Workspace](t, rec)
		people += len(ws.Members) + len(ws.Requests)
		if ws.Event.ID != event.ID || ws.Host.ID != event.Host.ID {
			t.Errorf("%q: got plan %d of host %d", event.Title, ws.Event.ID, ws.Host.ID)
		}
		jsonKeys(decodeBody[any](t, rec), func(key string) {
			if key == "age" || strings.HasSuffix(key, "_age") || strings.Contains(key, "gender") || key == "email" {
				t.Errorf("%q: response has key %q", event.Title, key)
			}
		})
	}
	if people == 0 {
		t.Fatal("the seed has no members or requests to check")
	}
	if n := env.auditRows(t); n != audits {
		t.Fatalf("reads wrote %d audit rows", n-audits)
	}
}

func TestPersonaReadsRevalidate(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	server := httptest.NewServer(env.handler)
	defer server.Close()
	event := env.firstEvent(t, cookie)
	fetch := func(path, etag string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		req.Host = adminTestHost
		req.AddCookie(cookie)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer res.Body.Close()
		var body bytes.Buffer
		if _, err := body.ReadFrom(res.Body); err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return res, body.String()
	}

	paths := []string{personasPath, personasPath + "/events", workspacePath(event.ID)}
	etags := map[string]string{}
	for _, path := range paths {
		first, body := fetch(path, "")
		etag := first.Header.Get("ETag")
		if first.StatusCode != http.StatusOK || etag == "" || first.Header.Get("Content-Type") != "application/json; charset=utf-8" || !json.Valid([]byte(body)) {
			t.Fatalf("%s: %d, ETag %q, type %q", path, first.StatusCode, etag, first.Header.Get("Content-Type"))
		}
		etags[path] = etag
		// A proxy that compresses the body turns the ETag into a weak one.
		for _, sent := range []string{etag, "W/" + etag} {
			again, body := fetch(path, sent)
			if again.StatusCode != http.StatusNotModified || body != "" || again.Header.Get("ETag") != etag {
				t.Errorf("%s with %s: %d, %d bytes, ETag %q", path, sent, again.StatusCode, len(body), again.Header.Get("ETag"))
			}
			if got := again.Header.Get("Cache-Control"); got != "private, no-cache" {
				t.Errorf("%s 304: Cache-Control %q", path, got)
			}
		}
		if got := first.Header.Get("Cache-Control"); got != "private, no-cache" {
			t.Errorf("%s: Cache-Control %q", path, got)
		}
	}

	if _, err := env.repo.db.Exec(`UPDATE events SET title = 'Changed title' WHERE id = ?`, event.ID); err != nil {
		t.Fatalf("change plan: %v", err)
	}
	for _, path := range paths[1:] {
		changed, body := fetch(path, etags[path])
		if changed.StatusCode != http.StatusOK || !strings.Contains(body, "Changed title") {
			t.Errorf("%s after a change: %d", path, changed.StatusCode)
		}
	}
}

func TestPublicEventsHideManagedPersonas(t *testing.T) {
	env, cookie := newPersonaAPIEnv(t)
	event := env.firstEvent(t, cookie)
	code, err := env.repo.EnsureEventShareCode(context.Background(), event.ID)
	if err != nil {
		t.Fatalf("share code: %v", err)
	}
	for _, path := range []string{"/api/events", "/api/share/" + code, "/p/" + code} {
		rec := env.do(t, adminRequest{method: http.MethodGet, host: "api.example", path: path})
		expectStatus(t, path, rec, http.StatusOK)
		body := html.UnescapeString(rec.Body.String())
		if !strings.Contains(body, event.Title) {
			t.Fatalf("%s doesn't show the persona's plan", path)
		}
		if strings.Contains(body, "+weif") || strings.Contains(body, "Hikes and coffee") {
			t.Errorf("%s contains an alias or an internal note", path)
		}
		if strings.HasPrefix(path, "/p/") {
			for _, word := range []string{"persona", "managed", "alias"} {
				if strings.Contains(strings.ToLower(body), word) {
					t.Errorf("%s contains %q", path, word)
				}
			}
			continue
		}
		jsonKeys(decodeBody[any](t, rec), func(key string) {
			for _, word := range []string{"persona", "managed", "alias"} {
				if strings.Contains(strings.ToLower(key), word) {
					t.Errorf("%s has key %q", path, key)
				}
			}
		})
	}
}
