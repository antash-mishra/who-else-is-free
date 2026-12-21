package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

const personaTestBase = "operator@example.test"

// newPersonaTestRepo returns a repo whose user 1 ("tester") is the operator.
func newPersonaTestRepo(t *testing.T) (*EventRepository, int64) {
	t.Helper()
	repo := newNotificationsTestRepo(t)
	if err := repo.GrantAdmin(context.Background(), 1, nil); err != nil {
		t.Fatalf("grant admin: %v", err)
	}
	return repo, 1
}

func mustCreatePersona(t *testing.T, repo *EventRepository, managerID int64, city string) *Persona {
	t.Helper()
	persona, err := repo.CreatePersona(context.Background(), managerID, personaTestBase, city, "")
	if err != nil {
		t.Fatalf("create persona: %v", err)
	}
	return persona
}

func mustCreatePlan(t *testing.T, repo *EventRepository, hostID int64, groupType, title string, startsAt time.Time) int64 {
	t.Helper()
	date, clock, label := deriveLegacyFields(startsAt, time.Now())
	id, err := repo.Create(context.Background(), CreateEventParams{
		UserID: hostID, Title: title, Location: "Riverside Cafe, 1 Quay Street", Time: clock, EventDate: date, DateLabel: label,
		Description: "Bring a friend", Gender: "Any", AgeSelectionMode: "range", MinAge: 20, MaxAge: 40,
		GroupType: groupType, CoverKey: defaultCoverKey, ScheduledAt: formatScheduledAtUTC(startsAt),
	})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}
	return id
}

func mustRequestJoin(t *testing.T, repo *EventRepository, eventID, userID int64, message, source string) {
	t.Helper()
	if _, err := repo.CreateJoinRequestWithSource(context.Background(), eventID, userID, message, source); err != nil {
		t.Fatalf("request to join: %v", err)
	}
}

func mustApproveJoin(t *testing.T, repo *EventRepository, eventID, userID, hostID int64) {
	t.Helper()
	if _, err := repo.ApproveJoinRequest(context.Background(), eventID, userID, hostID); err != nil {
		t.Fatalf("approve join: %v", err)
	}
}

func mustSendMessage(t *testing.T, repo *EventRepository, conversationID, senderID int64, body string, kind MessageKind) int64 {
	t.Helper()
	msg, err := repo.CreateMessage(context.Background(), CreateMessageParams{
		ConversationID: conversationID, SenderID: senderID, Body: body, DeliveryStatus: "sent", Kind: kind,
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	return msg.ID
}

func mustGroupConversation(t *testing.T, repo *EventRepository, eventID int64) int64 {
	t.Helper()
	convo, err := repo.GetConversationByEventID(context.Background(), eventID)
	if err != nil {
		t.Fatalf("conversation for event: %v", err)
	}
	return convo.ID
}

func TestAliasEmail(t *testing.T) {
	for _, tc := range []struct {
		base string
		n    int
		want string
	}{
		{"operator@example.test", 1, "operator+weif1@example.test"},
		{" Operator@Example.test ", 12, "operator+weif12@example.test"},
		{"not-an-email", 1, ""},
		{"@example.test", 1, ""},
		{"operator@", 1, ""},
		{"", 1, ""},
	} {
		if got := aliasEmail(tc.base, tc.n); got != tc.want {
			t.Errorf("aliasEmail(%q, %d) = %q, want %q", tc.base, tc.n, got, tc.want)
		}
	}
}

func TestPersonaSchemaIsIdempotent(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	mustCreatePersona(t, repo, operator, "Dublin")
	if err := repo.Init(context.Background()); err != nil {
		t.Fatalf("second init: %v", err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas`); n != 1 {
		t.Fatalf("managed_personas rows = %d, want 1", n)
	}
}

func TestCreatePersonaAllocatesSequentialAliases(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()

	first, err := repo.CreatePersona(ctx, operator, personaTestBase, " Dublin ", " Runs hikes ")
	if err != nil {
		t.Fatalf("first persona: %v", err)
	}
	second := mustCreatePersona(t, repo, operator, "London")

	if first.Email != "operator+weif1@example.test" || second.Email != "operator+weif2@example.test" {
		t.Fatalf("emails = %q, %q", first.Email, second.Email)
	}
	if first.City != "Dublin" || first.Note != "Runs hikes" || first.Legacy || first.Ready {
		t.Fatalf("unexpected first persona: %+v", first)
	}
	user, err := repo.GetUserByID(ctx, second.ID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if user.ProfileComplete || user.Name != "" || user.Email != second.Email {
		t.Fatalf("unexpected user row: complete=%v name=%q", user.ProfileComplete, user.Name)
	}
	if user.Password == "" {
		t.Fatal("password must be an unguessable placeholder, not empty")
	}
}

func TestCreatePersonaSkipsTakenAliases(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	if _, err := repo.CreateUserWithPassword(ctx, "Taken", "Operator+WEIF1@example.test", "pw"); err != nil {
		t.Fatalf("seed taken alias: %v", err)
	}
	next, err := repo.NextAliasEmail(ctx, personaTestBase)
	if err != nil || next != "operator+weif2@example.test" {
		t.Fatalf("next alias = %q, %v", next, err)
	}
	if got := mustCreatePersona(t, repo, operator, "").Email; got != next {
		t.Fatalf("created %q, promised %q", got, next)
	}
	if n := countRows(t, repo, `SELECT alias_index FROM managed_personas`); n != 2 {
		t.Fatalf("alias_index = %d, want 2", n)
	}
}

func TestCreatePersonaGivesUpAfterBoundedTries(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	for i := 1; i <= personaAliasMaxTries; i++ {
		if _, err := repo.CreateUserWithPassword(ctx, "Taken", aliasEmail(personaTestBase, i), "pw"); err != nil {
			t.Fatalf("seed alias %d: %v", i, err)
		}
	}
	if _, err := repo.CreatePersona(ctx, operator, personaTestBase, "", ""); !errors.Is(err, ErrNoFreePersonaAlias) {
		t.Fatalf("err = %v, want ErrNoFreePersonaAlias", err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas`); n != 0 {
		t.Fatalf("managed_personas rows = %d, want 0", n)
	}
}

func TestCreatePersonaRejectsInvalidBaseEmail(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	if _, err := repo.CreatePersona(context.Background(), operator, "", "", ""); !errors.Is(err, ErrInvalidPersonaBaseEmail) {
		t.Fatalf("err = %v, want ErrInvalidPersonaBaseEmail", err)
	}
}

func TestCreatePersonaConcurrent(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const workers = 20
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.CreatePersona(ctx, operator, personaTestBase, "Dublin", "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent create: %v", err)
		}
	}
	if n := countRows(t, repo, `SELECT COUNT(DISTINCT alias_index) FROM managed_personas`); n != workers {
		t.Fatalf("distinct aliases = %d, want %d", n, workers)
	}
}

func TestDeleteProfileStillWorksForPersonaUser(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	persona := mustCreatePersona(t, repo, operator, "Dublin")

	if _, err := repo.DeleteUserAccount(ctx, persona.ID); err != nil {
		t.Fatalf("delete persona account: %v", err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas WHERE persona_user_id = ?`, persona.ID); n != 1 {
		t.Fatalf("managed_personas rows = %d, want 1", n)
	}
	list, err := repo.ListPersonas(ctx, operator)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("list = %#v, %v; want an empty, non-nil list", list, err)
	}
	if _, err := repo.ManagedPersona(ctx, operator, persona.ID); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("err = %v, want ErrNotManaged", err)
	}
	// The deleted persona's alias is never handed out again.
	if got := mustCreatePersona(t, repo, operator, "").Email; got != "operator+weif2@example.test" {
		t.Fatalf("next persona email = %q", got)
	}
}

func TestManagedPersonaIsScopedToItsManager(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	other := seedNotificationActionUser(t, repo, "other")
	persona := mustCreatePersona(t, repo, operator, "Dublin")

	got, err := repo.ManagedPersona(ctx, operator, persona.ID)
	if err != nil || *got != *persona {
		t.Fatalf("ManagedPersona = %+v, %v; want %+v", got, err, persona)
	}
	for name, ids := range map[string][2]int64{
		"another operator": {other, persona.ID},
		"ordinary user":    {operator, other},
		"missing user":     {operator, 9999},
	} {
		if _, err := repo.ManagedPersona(ctx, ids[0], ids[1]); !errors.Is(err, ErrNotManaged) {
			t.Errorf("%s: err = %v, want ErrNotManaged", name, err)
		}
	}
}

func TestLinkLegacyPersona(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	other := seedNotificationActionUser(t, repo, "other")
	legacy := seedNotificationActionUser(t, repo, "legacy")

	for _, city := range []string{"Dublin", "London"} { // relinking updates the city
		if err := repo.LinkLegacyPersona(ctx, operator, legacy, city); err != nil {
			t.Fatalf("link to %s: %v", city, err)
		}
	}
	persona, err := repo.ManagedPersona(ctx, operator, legacy)
	if err != nil || !persona.Legacy || persona.City != "London" || persona.Name != "legacy" {
		t.Fatalf("persona = %+v, %v", persona, err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas WHERE alias_index IS NULL`); n != 1 {
		t.Fatalf("legacy rows without alias = %d, want 1", n)
	}
	if err := repo.LinkLegacyPersona(ctx, other, legacy, "Austin"); !errors.Is(err, ErrPersonaManagedByAnother) {
		t.Fatalf("err = %v, want ErrPersonaManagedByAnother", err)
	}
	if err := repo.LinkLegacyPersona(ctx, operator, 9999, "Austin"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("err = %v, want ErrUserNotFound", err)
	}
}

func TestListPersonasCounts(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	idle := mustCreatePersona(t, repo, operator, "London")
	guest := seedNotificationActionUser(t, repo, "guest")
	waiting := seedNotificationActionUser(t, repo, "waiting")
	soon := time.Now().Add(48 * time.Hour)

	upcoming := mustCreatePlan(t, repo, host.ID, "Group", "Upcoming", soon)
	past := mustCreatePlan(t, repo, host.ID, "Group", "Past", time.Now().Add(-48*time.Hour))
	joined := mustCreatePlan(t, repo, guest, "Group", "Somebody else's plan", soon)

	mustRequestJoin(t, repo, upcoming, guest, "", "")
	mustApproveJoin(t, repo, upcoming, guest, host.ID)
	mustRequestJoin(t, repo, upcoming, waiting, "", "")
	mustRequestJoin(t, repo, past, waiting, "", "") // ended plans don't count
	mustRequestJoin(t, repo, joined, host.ID, "", "")
	mustApproveJoin(t, repo, joined, host.ID, guest)

	chat := mustGroupConversation(t, repo, upcoming)
	read := mustSendMessage(t, repo, chat, guest, "already read", MessageKindUser)
	if err := repo.UpdateReadState(ctx, chat, host.ID, read); err != nil {
		t.Fatalf("read state: %v", err)
	}
	mustSendMessage(t, repo, chat, guest, "unread", MessageKindUser)
	mustSendMessage(t, repo, chat, guest, "guest joined the plan", MessageKindSystem)
	mustSendMessage(t, repo, chat, host.ID, "own message", MessageKindUser)
	mustSendMessage(t, repo, mustGroupConversation(t, repo, joined), guest, "unread elsewhere", MessageKindUser)
	mustSendMessage(t, repo, mustGroupConversation(t, repo, past), waiting, "ended plan", MessageKindUser)

	list, err := repo.ListPersonas(ctx, operator)
	if err != nil {
		t.Fatalf("list personas: %v", err)
	}
	if len(list) != 2 || list[0].ID != host.ID || list[1].ID != idle.ID {
		t.Fatalf("unexpected personas: %+v", list)
	}
	if got := list[0]; got.PlanCount != 1 || got.PendingRequests != 1 || got.UnreadMessages != 1 {
		t.Fatalf("host counts = %+v", got)
	}
	if got := list[1]; got.PlanCount != 0 || got.PendingRequests != 0 || got.UnreadMessages != 0 {
		t.Fatalf("idle counts = %+v", got)
	}
}

// The People number must be something the operator can open under Plans.
func TestPersonaUnreadMatchesPlansList(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	guest := seedNotificationActionUser(t, repo, "guest")
	soon := time.Now().Add(48 * time.Hour)

	hosted := mustCreatePlan(t, repo, host.ID, "Group", "Hosted", soon)
	ended := mustCreatePlan(t, repo, host.ID, "Group", "Ended", time.Now().Add(-time.Hour))
	joined := mustCreatePlan(t, repo, guest, "Group", "Joined", soon)
	for _, plan := range []int64{hosted, ended} {
		mustRequestJoin(t, repo, plan, guest, "", "")
		mustApproveJoin(t, repo, plan, guest, host.ID)
	}
	mustRequestJoin(t, repo, joined, host.ID, "", "")
	mustApproveJoin(t, repo, joined, host.ID, guest)
	for _, plan := range []int64{hosted, ended, joined} {
		mustSendMessage(t, repo, mustGroupConversation(t, repo, plan), guest, "unread", MessageKindUser)
	}

	personas, err := repo.ListPersonas(ctx, operator)
	if err != nil || len(personas) != 1 {
		t.Fatalf("personas = %+v, %v", personas, err)
	}
	events, err := repo.ListPersonaEvents(ctx, operator, time.Now())
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	plansUnread := 0
	for _, event := range events {
		plansUnread += event.UnreadMessages
	}
	if plansUnread != 1 || personas[0].UnreadMessages != plansUnread {
		t.Fatalf("people unread = %d, plans unread = %d, want 1 and 1", personas[0].UnreadMessages, plansUnread)
	}
}

func TestListPersonaEvents(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	now := time.Now()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	retired := mustCreatePersona(t, repo, operator, "London")
	guest := seedNotificationActionUser(t, repo, "guest")

	empty, err := repo.ListPersonaEvents(ctx, operator, now)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("events = %#v, %v; want an empty, non-nil list", empty, err)
	}

	later := mustCreatePlan(t, repo, host.ID, "Single", "Later", now.Add(72*time.Hour))
	sooner := mustCreatePlan(t, repo, host.ID, "Group", "Sooner", now.Add(48*time.Hour))
	mustCreatePlan(t, repo, host.ID, "Group", "Past", now.Add(-time.Hour))
	mustCreatePlan(t, repo, guest, "Group", "Not managed", now.Add(48*time.Hour))
	mustCreatePlan(t, repo, retired.ID, "Group", "Retired host", now.Add(48*time.Hour))
	if _, err := repo.db.Exec(`UPDATE managed_personas SET retired_at = CURRENT_TIMESTAMP WHERE persona_user_id = ?`, retired.ID); err != nil {
		t.Fatalf("retire: %v", err)
	}
	mustRequestJoin(t, repo, sooner, guest, "", "")
	mustSendMessage(t, repo, mustGroupConversation(t, repo, sooner), guest, "hi", MessageKindUser)
	if _, err := repo.db.Exec(`INSERT INTO event_cover_uploads(id, user_id) VALUES ('upload-1', ?)`, host.ID); err != nil {
		t.Fatalf("cover upload: %v", err)
	}
	if _, err := repo.db.Exec(`UPDATE events SET cover_upload_id = 'upload-1' WHERE id = ?`, later); err != nil {
		t.Fatalf("set cover: %v", err)
	}

	events, err := repo.ListPersonaEvents(ctx, operator, now)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(events) != 2 || events[0].ID != sooner || events[1].ID != later {
		t.Fatalf("unexpected events: %+v", events)
	}
	got := events[0]
	if got.PendingRequests != 1 || got.UnreadMessages != 1 || got.GroupType != "Group" || got.LocationName != "Riverside Cafe" {
		t.Fatalf("unexpected event: %+v", got)
	}
	if got.CoverURL != "/assets/covers/"+coverFileNameForKey(defaultCoverKey) || events[1].CoverURL != "/api/event-covers/upload-1" {
		t.Fatalf("cover urls = %q, %q", got.CoverURL, events[1].CoverURL)
	}
	if got.Host.ID != host.ID || got.Host.City != "Dublin" || got.StartsAt == nil {
		t.Fatalf("unexpected host or start: %+v", got)
	}

	personas, err := repo.ListPersonas(ctx, operator)
	if err != nil || len(personas) != 1 {
		t.Fatalf("personas = %+v, %v; want the retired one left out", personas, err)
	}
	if _, err := repo.ManagedPersona(ctx, operator, retired.ID); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("retired persona: err = %v, want ErrNotManaged", err)
	}
}

// The counts are worked out per row the query returns, so long-ended plans must
// not be among them. Only the query itself can show that.
func TestPersonaEventsQuerySkipsLongEndedPlans(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	now := time.Now()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	mustCreatePlan(t, repo, host.ID, "Group", "Long ended", now.Add(-72*time.Hour))
	mustCreatePlan(t, repo, host.ID, "Group", "Just ended", now.Add(-time.Hour))
	mustCreatePlan(t, repo, host.ID, "Group", "Upcoming", now.Add(48*time.Hour))
	unscheduled := mustCreatePlan(t, repo, host.ID, "Group", "No schedule", now.Add(24*time.Hour))
	unreadable := mustCreatePlan(t, repo, host.ID, "Group", "Unreadable schedule", now.Add(24*time.Hour))
	sqliteFormat := mustCreatePlan(t, repo, host.ID, "Group", "SQLite format", now.Add(72*time.Hour))
	for id, value := range map[int64]any{unscheduled: nil, unreadable: "soon", sqliteFormat: sqliteTime(now.Add(72 * time.Hour))} {
		if _, err := repo.db.Exec(`UPDATE events SET scheduled_at = ? WHERE id = ?`, value, id); err != nil {
			t.Fatalf("set schedule: %v", err)
		}
	}

	if n := countRows(t, repo, `SELECT COUNT(*) FROM (`+selectPersonaEvents+`)`, operator, personaEventsCutoff(now)); n != 5 {
		t.Fatalf("query returned %d plans, want all but the long-ended one (5)", n)
	}
	events, err := repo.ListPersonaEvents(context.Background(), operator, now)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	titles := map[string]bool{}
	for _, event := range events {
		titles[event.Title] = true
	}
	if len(events) != 4 || titles["Just ended"] || titles["Long ended"] {
		t.Fatalf("listed %v, want the four that haven't ended", titles)
	}
}

func TestPersonaWorkspaceGroup(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	member := seedNotificationActionUser(t, repo, "member")
	waiting := seedNotificationActionUser(t, repo, "waiting")
	denied := seedNotificationActionUser(t, repo, "denied")
	eventID := mustCreatePlan(t, repo, host.ID, "Group", "Hike", time.Now().Add(48*time.Hour))

	mustRequestJoin(t, repo, eventID, member, "", "")
	mustApproveJoin(t, repo, eventID, member, host.ID)
	mustRequestJoin(t, repo, eventID, denied, "", "")
	if _, err := repo.DenyJoinRequest(ctx, eventID, denied, host.ID); err != nil {
		t.Fatalf("deny: %v", err)
	}
	mustRequestJoin(t, repo, eventID, waiting, "Can I come?", joinRequestSourceShare)
	chat := mustGroupConversation(t, repo, eventID)
	for i := 1; i <= personaWorkspaceMessageLimit+5; i++ {
		mustSendMessage(t, repo, chat, member, fmt.Sprintf("m%d", i), MessageKindUser)
	}
	if err := repo.UpdateReadState(ctx, chat, host.ID, 1); err != nil {
		t.Fatalf("read state: %v", err)
	}
	const readStateQuery = `SELECT COUNT(*) * 1000000 + COALESCE(SUM(last_read_message_id), 0) FROM conversation_read_state`
	before := countRows(t, repo, readStateQuery)

	ws, err := repo.PersonaWorkspace(ctx, operator, eventID)
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if after := countRows(t, repo, readStateQuery); after != before {
		t.Fatalf("reading the workspace changed read state: %d -> %d", before, after)
	}
	if ws.Host.ID != host.ID || ws.Host.City != "Dublin" {
		t.Fatalf("host = %+v", ws.Host)
	}
	if len(ws.Members) != 1 || ws.Members[0].ID != member {
		t.Fatalf("members = %+v, want only the accepted guest", ws.Members)
	}
	if len(ws.Requests) != 1 || ws.Requests[0].User.ID != waiting || ws.Requests[0].Message != "Can I come?" || !ws.Requests[0].FromShare {
		t.Fatalf("requests = %+v", ws.Requests)
	}
	if ws.Event.AudienceLine != "Group · All genders · 20 - 40" || ws.Event.Description != "Bring a friend" {
		t.Fatalf("event = %+v", ws.Event)
	}
	code, err := repo.EnsureEventShareCode(ctx, eventID)
	if err != nil || ws.Event.ShareURL != shareURL(code) {
		t.Fatalf("share url = %q, want %q (%v)", ws.Event.ShareURL, shareURL(code), err)
	}
	if len(ws.Conversations) != 1 {
		t.Fatalf("conversations = %d, want 1", len(ws.Conversations))
	}
	convo := ws.Conversations[0]
	if convo.ID != chat || convo.Partner != nil || convo.Unread != personaWorkspaceMessageLimit+4 {
		t.Fatalf("conversation id=%d partner=%+v unread=%d", convo.ID, convo.Partner, convo.Unread)
	}
	// All sent within the same second or two: order must follow ids, not luck.
	if n := len(convo.Messages); n != personaWorkspaceMessageLimit {
		t.Fatalf("messages = %d, want %d", n, personaWorkspaceMessageLimit)
	}
	for i, msg := range convo.Messages {
		if want := fmt.Sprintf("m%d", i+6); msg.Body != want {
			t.Fatalf("message %d = %q, want %q", i, msg.Body, want)
		}
	}
}

func TestPersonaWorkspaceSingle(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	host := mustCreatePersona(t, repo, operator, "Dublin")
	first := seedNotificationActionUser(t, repo, "first")
	second := seedNotificationActionUser(t, repo, "second")
	eventID := mustCreatePlan(t, repo, host.ID, "Single", "Coffee", time.Now().Add(48*time.Hour))

	ws, err := repo.PersonaWorkspace(ctx, operator, eventID)
	if err != nil {
		t.Fatalf("empty workspace: %v", err)
	}
	if ws.Members == nil || ws.Requests == nil || ws.Conversations == nil {
		t.Fatalf("empty lists must not be nil: %+v", ws)
	}

	for _, guest := range []int64{first, second} {
		mustRequestJoin(t, repo, eventID, guest, "hello", "")
		mustApproveJoin(t, repo, eventID, guest, host.ID)
	}
	ws, err = repo.PersonaWorkspace(ctx, operator, eventID)
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if len(ws.Members) != 2 || len(ws.Conversations) != 2 {
		t.Fatalf("members = %d, conversations = %d", len(ws.Members), len(ws.Conversations))
	}
	partners := map[int64]bool{}
	for _, convo := range ws.Conversations {
		if convo.Partner == nil {
			t.Fatalf("1:1 conversation %d has no partner", convo.ID)
		}
		partners[convo.Partner.ID] = true
		if convo.Unread != 1 || len(convo.Messages) != 1 || convo.Messages[0].SenderID != convo.Partner.ID {
			t.Fatalf("unexpected conversation: %+v", convo)
		}
	}
	if !partners[first] || !partners[second] {
		t.Fatalf("partners = %v", partners)
	}
}

func TestPersonaWorkspaceNotManaged(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	other := seedNotificationActionUser(t, repo, "other")
	persona := mustCreatePersona(t, repo, operator, "")
	soon := time.Now().Add(48 * time.Hour)
	managed := mustCreatePlan(t, repo, persona.ID, "Group", "Managed", soon)
	unmanaged := mustCreatePlan(t, repo, other, "Group", "Unmanaged", soon)

	for name, ids := range map[string][2]int64{
		"another operator": {other, managed},
		"unmanaged host":   {operator, unmanaged},
		"missing plan":     {operator, 9999},
	} {
		if _, err := repo.PersonaWorkspace(ctx, ids[0], ids[1]); !errors.Is(err, ErrNotManaged) {
			t.Errorf("%s: err = %v, want ErrNotManaged", name, err)
		}
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM events WHERE share_code IS NOT NULL`); n != 0 {
		t.Fatalf("refused lookups created %d share codes", n)
	}
}

func TestPersonaWorkspaceEndedPlanGetsNoNewShareLink(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	persona := mustCreatePersona(t, repo, operator, "")
	eventID := mustCreatePlan(t, repo, persona.ID, "Group", "Past", time.Now().Add(-48*time.Hour))
	ws, err := repo.PersonaWorkspace(context.Background(), operator, eventID)
	if err != nil || ws.Event.ShareURL != "" {
		t.Fatalf("workspace = %+v, %v; want an empty share_url", ws, err)
	}
}

func TestInsertAdminAudit(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	target := int64(42)
	if err := repo.InsertAdminAudit(ctx, operator, 7, "create_persona", nil); err != nil {
		t.Fatalf("audit: %v", err)
	}
	if err := repo.InsertAdminAudit(ctx, operator, 7, "approve_request", &target); err != nil {
		t.Fatalf("audit with target: %v", err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM admin_persona_audit_logs WHERE admin_user_id = ? AND persona_user_id = 7 AND created_at IS NOT NULL AND ((action = 'create_persona' AND target_id IS NULL) OR (action = 'approve_request' AND target_id = 42))`, operator); n != 2 {
		t.Fatalf("audit rows = %d, want 2", n)
	}
}

func TestPersonaConfigFromEnv(t *testing.T) {
	t.Setenv("PERSONA_CITIES", "")
	if got := strings.Join(personaCities(), "|"); got != "Dublin|London|Austin" {
		t.Fatalf("default cities = %q", got)
	}
	t.Setenv("PERSONA_CITIES", " Paris, ,New York ")
	if got := strings.Join(personaCities(), "|"); got != "Paris|New York" {
		t.Fatalf("cities = %q", got)
	}
	t.Setenv("PERSONA_BASE_EMAIL", " Operator@Example.test ")
	if got := personaBaseEmail(); got != personaTestBase {
		t.Fatalf("base email = %q", got)
	}
}
