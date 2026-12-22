package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Managed personas are ordinary users rows that one operator runs from the
// admin dashboard. Nothing here may reach a public response.

var (
	// ErrNotManaged covers a persona or plan that doesn't exist as well as one
	// the operator doesn't manage, so callers can't tell the two apart.
	ErrNotManaged              = errors.New("persona is not managed by this operator")
	ErrPersonaManagedByAnother = errors.New("account is already managed by another operator")
	ErrNoFreePersonaAlias      = errors.New("no free persona alias")
	ErrInvalidPersonaBaseEmail = errors.New("persona base email is missing or invalid")
)

const (
	personaAliasMaxTries         = 50
	personaWorkspaceMessageLimit = 100

	auditCreatePersona  = "create_persona"
	auditApproveRequest = "approve_request" // target: the requester
	auditDenyRequest    = "deny_request"    // target: the requester
	auditSendMessage    = "send_message"    // target: the conversation
	auditRemoveMember   = "remove_member"   // target: the person removed
	auditReportBlock    = "report_block"    // target: the person reported
	auditDeletePlan     = "delete_plan"     // target: the plan
)

// persona_user_id deliberately has no foreign key, like
// event_reports.reported_user_id: with foreign_keys(1) a plain reference would
// block DELETE /api/profile for the persona, and a cascading one would drop the
// row that keeps its alias number from being handed out again.
const createTableManagedPersonas = `
CREATE TABLE IF NOT EXISTS managed_personas (
    persona_user_id INTEGER PRIMARY KEY,
    manager_user_id INTEGER NOT NULL,
    alias_index INTEGER UNIQUE,
    city_tag TEXT NOT NULL DEFAULT '',
    internal_note TEXT NOT NULL DEFAULT '',
    is_legacy_linked INTEGER NOT NULL DEFAULT 0,
    retired_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

const createManagedPersonasManagerIndex = `
CREATE INDEX IF NOT EXISTS managed_personas_manager_idx
ON managed_personas (manager_user_id);
`

// The audit log outlives the accounts it names, so it has no foreign keys.
const createTableAdminPersonaAuditLogs = `
CREATE TABLE IF NOT EXISTS admin_persona_audit_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    admin_user_id INTEGER NOT NULL,
    persona_user_id INTEGER NOT NULL,
    action TEXT NOT NULL,
    target_id INTEGER,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

func (r *EventRepository) ensurePersonaSchema(ctx context.Context) error {
	for _, query := range []string{
		createTableManagedPersonas,
		createManagedPersonasManagerIndex,
		createTableAdminPersonaAuditLogs,
	} {
		if _, err := r.db.ExecContext(ctx, query); err != nil {
			return fmt.Errorf("create persona schema: %w", err)
		}
	}
	return nil
}

// Persona is one managed account. Ready means onboarding is finished.
type Persona struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	City      string `json:"city"`
	Note      string `json:"note"`
	Legacy    bool   `json:"legacy"`
	Ready     bool   `json:"ready"`
	AvatarURL string `json:"avatar_url"`
}

// PersonaSummary adds what is waiting for the operator, counted over the
// upcoming plans the persona hosts. Chats of plans it only joined are left out,
// because the dashboard has no page that opens them.
type PersonaSummary struct {
	Persona
	PlanCount       int `json:"plan_count"`
	PendingRequests int `json:"pending_requests"`
	UnreadMessages  int `json:"unread_messages"`
}

// PersonaListResponse is GET /api/admin/personas.
type PersonaListResponse struct {
	Personas       []PersonaSummary `json:"personas"`
	NextAliasEmail string           `json:"next_alias_email"`
	BaseEmail      string           `json:"base_email"`
	Cities         []string         `json:"cities"`
}

// PersonaCreatedResponse is POST /api/admin/personas.
type PersonaCreatedResponse struct {
	Persona PersonaSummary `json:"persona"`
}

type PersonaHost struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	City      string `json:"city"`
}

// PersonaEvent is one upcoming plan hosted by a persona. StartsAt is null only
// for old plans stored without scheduled_at.
type PersonaEvent struct {
	ID              int64       `json:"id"`
	Title           string      `json:"title"`
	StartsAt        *time.Time  `json:"starts_at"`
	GroupType       string      `json:"group_type"`
	LocationName    string      `json:"location_name"`
	CoverURL        string      `json:"cover_url"`
	Host            PersonaHost `json:"host"`
	PendingRequests int         `json:"pending_requests"`
	UnreadMessages  int         `json:"unread_messages"`
}

// PersonaEventsResponse is GET /api/admin/personas/events.
type PersonaEventsResponse struct {
	Events []PersonaEvent `json:"events"`
}

// Workspace is GET /api/admin/personas/events/:id/workspace: one plan as its
// host sees it in the app. Guests never carry age or gender.
type Workspace struct {
	Event         WorkspaceEvent          `json:"event"`
	Host          PersonaHost             `json:"host"`
	Members       []WorkspacePerson       `json:"members"`
	Requests      []WorkspaceRequest      `json:"requests"`
	Conversations []WorkspaceConversation `json:"conversations"`
}

// WorkspaceEvent's ShareURL is empty once the plan has ended, because ended
// plans get no new share links.
type WorkspaceEvent struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	StartsAt     *time.Time `json:"starts_at"`
	GroupType    string     `json:"group_type"`
	LocationName string     `json:"location_name"`
	Description  string     `json:"description"`
	AudienceLine string     `json:"audience_line"`
	CoverURL     string     `json:"cover_url"`
	ShareURL     string     `json:"share_url"`
}

type WorkspacePerson struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

type WorkspaceRequest struct {
	User      WorkspacePerson `json:"user"`
	Message   string          `json:"message"`
	FromShare bool            `json:"from_share"`
	CreatedAt time.Time       `json:"created_at"`
}

// WorkspaceConversation's Partner is the guest of a 1:1 plan, null for Group.
type WorkspaceConversation struct {
	ID       int64              `json:"id"`
	Partner  *WorkspacePerson   `json:"partner"`
	Unread   int                `json:"unread"`
	Messages []WorkspaceMessage `json:"messages"`
}

type WorkspaceMessage struct {
	ID        int64       `json:"id"`
	SenderID  int64       `json:"sender_id"`
	Kind      MessageKind `json:"kind"`
	Body      string      `json:"body"`
	CreatedAt time.Time   `json:"created_at"`
}

// personaBaseEmail is the address persona aliases are built from.
func personaBaseEmail() string {
	return normalizeEmail(os.Getenv("PERSONA_BASE_EMAIL"))
}

// aliasEmail returns local+weif{n}@domain, or "" when base is not an address.
func aliasEmail(base string, n int) string {
	normalized := normalizeEmail(base)
	at := strings.LastIndex(normalized, "@")
	if at <= 0 || at == len(normalized)-1 {
		return ""
	}
	return fmt.Sprintf("%s+weif%d%s", normalized[:at], n, normalized[at:])
}

// nextPersonaAlias finds the first unused alias after the highest one handed
// out, skipping addresses that already belong to an account.
func nextPersonaAlias(ctx context.Context, q rowQuery, baseEmail string) (int, string, error) {
	if aliasEmail(baseEmail, 1) == "" {
		return 0, "", ErrInvalidPersonaBaseEmail
	}
	var first int
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(alias_index), 0) + 1 FROM managed_personas;`).Scan(&first); err != nil {
		return 0, "", fmt.Errorf("next persona alias: %w", err)
	}
	for index := first; index < first+personaAliasMaxTries; index++ {
		email := aliasEmail(baseEmail, index)
		var taken bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email = ? COLLATE NOCASE);`, email).Scan(&taken); err != nil {
			return 0, "", fmt.Errorf("check persona alias: %w", err)
		}
		if !taken {
			return index, email, nil
		}
	}
	return 0, "", ErrNoFreePersonaAlias
}

// NextAliasEmail is the address the next CreatePersona call will use.
func (r *EventRepository) NextAliasEmail(ctx context.Context, baseEmail string) (string, error) {
	_, email, err := nextPersonaAlias(ctx, r.db, baseEmail)
	return email, err
}

// CreatePersona creates a new account for the operator to sign in to with an
// email code and set up in the app, together with its audit row. The name stays
// empty: names are public and the email's local part holds the alias, while
// onboarding starts from the stored name and needs one to continue.
func (r *EventRepository) CreatePersona(ctx context.Context, managerID int64, baseEmail, city, note string) (*Persona, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create persona: %w", err)
	}
	defer tx.Rollback()

	city, err = resolvePersonaCity(ctx, tx, managerID, city)
	if err != nil {
		return nil, err
	}
	index, email, err := nextPersonaAlias(ctx, tx, baseEmail)
	if err != nil {
		return nil, err
	}
	persona := &Persona{
		Email: email,
		City:  city,
		Note:  strings.TrimSpace(note),
	}
	res, err := tx.ExecContext(ctx, insertUser, "", email, uuid.NewString())
	if err != nil {
		return nil, fmt.Errorf("insert persona user: %w", err)
	}
	if persona.ID, err = res.LastInsertId(); err != nil {
		return nil, fmt.Errorf("persona user id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO managed_personas (persona_user_id, manager_user_id, alias_index, city_tag, internal_note)
		VALUES (?, ?, ?, ?, ?);
	`, persona.ID, managerID, index, persona.City, persona.Note); err != nil {
		return nil, fmt.Errorf("insert managed persona: %w", err)
	}
	if err := insertAdminAudit(ctx, tx, managerID, persona.ID, auditCreatePersona, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create persona: %w", err)
	}
	return persona, nil
}

// LinkLegacyPersona puts an existing account under the operator's management.
// Linking it again brings a retired persona back and updates the city, unless
// the given one is empty.
func (r *EventRepository) LinkLegacyPersona(ctx context.Context, managerID, userID int64, city string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin link persona: %w", err)
	}
	defer tx.Rollback()

	if err := ensureUserExistsTx(ctx, tx, userID); err != nil {
		return err
	}
	city, err = resolvePersonaCity(ctx, tx, managerID, city)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO managed_personas (persona_user_id, manager_user_id, city_tag, is_legacy_linked)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(persona_user_id) DO UPDATE
		SET city_tag = CASE WHEN excluded.city_tag = '' THEN city_tag ELSE excluded.city_tag END,
		    retired_at = NULL
		WHERE manager_user_id = excluded.manager_user_id;
	`, userID, managerID, city)
	if err != nil {
		return fmt.Errorf("link persona: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("link persona rows: %w", err)
	}
	if affected == 0 {
		return ErrPersonaManagedByAnother
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit link persona: %w", err)
	}
	return nil
}

// The join drops personas whose account was deleted; their row stays behind.
const selectActivePersonas = `
SELECT u.id, u.name, u.email, mp.city_tag, mp.internal_note, mp.is_legacy_linked, u.profile_complete, COALESCE(u.avatar, '')
FROM managed_personas mp
JOIN users u ON u.id = mp.persona_user_id
WHERE mp.manager_user_id = ? AND mp.retired_at IS NULL`

func scanPersona(row interface{ Scan(dest ...any) error }) (Persona, error) {
	var p Persona
	err := row.Scan(&p.ID, &p.Name, &p.Email, &p.City, &p.Note, &p.Legacy, &p.Ready, &p.AvatarURL)
	return p, err
}

// ManagedPersona returns an active persona of this operator, else ErrNotManaged.
func (r *EventRepository) ManagedPersona(ctx context.Context, managerID, personaID int64) (*Persona, error) {
	persona, err := scanPersona(r.db.QueryRowContext(ctx, selectActivePersonas+` AND mp.persona_user_id = ?;`, managerID, personaID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotManaged
	}
	if err != nil {
		return nil, fmt.Errorf("load managed persona: %w", err)
	}
	return &persona, nil
}

// IsManagedPersona reports whether any operator actively manages the account.
func (r *EventRepository) IsManagedPersona(ctx context.Context, userID int64) (bool, error) {
	var managed bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM managed_personas WHERE persona_user_id = ? AND retired_at IS NULL);`, userID).Scan(&managed); err != nil {
		return false, fmt.Errorf("check managed persona: %w", err)
	}
	return managed, nil
}

// ListPersonas returns the operator's active personas in account order.
func (r *EventRepository) ListPersonas(ctx context.Context, managerID int64) ([]PersonaSummary, error) {
	events, err := r.ListPersonaEvents(ctx, managerID, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, selectActivePersonas+` ORDER BY u.id;`, managerID)
	if err != nil {
		return nil, fmt.Errorf("list personas: %w", err)
	}
	defer rows.Close()

	personas := []PersonaSummary{}
	position := map[int64]int{}
	for rows.Next() {
		persona, err := scanPersona(rows)
		if err != nil {
			return nil, fmt.Errorf("scan persona: %w", err)
		}
		position[persona.ID] = len(personas)
		personas = append(personas, PersonaSummary{Persona: persona})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate personas: %w", err)
	}
	for _, event := range events {
		if i, ok := position[event.Host.ID]; ok {
			personas[i].PlanCount++
			personas[i].PendingRequests += event.PendingRequests
			personas[i].UnreadMessages += event.UnreadMessages
		}
	}
	return personas, nil
}

// selectPersonaEvents takes the operator and personaEventsCutoff. The cutoff
// only spares counting for plans that ended long ago; isEventPast decides. Plans
// whose schedule is missing or unreadable are kept for it.
const selectPersonaEvents = `
		SELECT e.id, e.title, e.event_date, e.scheduled_at, e.group_type, e.location, e.cover_key, e.cover_upload_id,
		       u.id, u.name, COALESCE(u.avatar, ''), mp.city_tag,
		       (SELECT COUNT(*) FROM conversation_join_requests jr WHERE jr.event_id = e.id AND jr.status = 'pending'),
		       (SELECT COUNT(*)
		        FROM conversations c
		        JOIN conversation_members cm ON cm.conversation_id = c.id AND cm.user_id = e.user_id
		        LEFT JOIN conversation_read_state rs ON rs.conversation_id = c.id AND rs.user_id = e.user_id
		        JOIN messages m ON m.conversation_id = c.id
		            AND m.id > COALESCE(rs.last_read_message_id, 0)
		            AND m.sender_id <> e.user_id
		            AND m.kind <> 'system'
		        WHERE c.event_id = e.id)
		FROM managed_personas mp
		JOIN users u ON u.id = mp.persona_user_id
		JOIN events e ON e.user_id = u.id
		WHERE mp.manager_user_id = ? AND mp.retired_at IS NULL
		  AND COALESCE(datetime(e.scheduled_at) >= ?, 1)
		ORDER BY COALESCE(datetime(e.scheduled_at), e.event_date), e.id`

// personaEventsCutoff leaves two days of slack, more than any time zone needs.
func personaEventsCutoff(now time.Time) string {
	return sqliteTime(now.Add(-48 * time.Hour))
}

// ListPersonaEvents returns the upcoming plans hosted by the operator's
// personas, soonest first.
func (r *EventRepository) ListPersonaEvents(ctx context.Context, managerID int64, now time.Time) ([]PersonaEvent, error) {
	rows, err := r.db.QueryContext(ctx, selectPersonaEvents, managerID, personaEventsCutoff(now))
	if err != nil {
		return nil, fmt.Errorf("list persona events: %w", err)
	}
	defer rows.Close()

	events := []PersonaEvent{}
	for rows.Next() {
		var evt Event
		var scheduledAt sql.NullString
		var view PersonaEvent
		if err := rows.Scan(
			&view.ID, &view.Title, &evt.EventDate, &scheduledAt, &view.GroupType, &evt.Location, &evt.CoverKey, &evt.CoverUploadID,
			&view.Host.ID, &view.Host.Name, &view.Host.AvatarURL, &view.Host.City,
			&view.PendingRequests, &view.UnreadMessages,
		); err != nil {
			return nil, fmt.Errorf("scan persona event: %w", err)
		}
		if scheduledAt.Valid {
			if parsed, err := parseStoredScheduledAt(scheduledAt.String); err == nil {
				evt.ScheduledAt = &parsed
			}
		}
		if isEventPast(&evt, now) {
			continue
		}
		view.StartsAt = evt.ScheduledAt
		view.LocationName = shareLocationName(evt.Location)
		view.CoverURL = eventCoverPath(&evt)
		events = append(events, view)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate persona events: %w", err)
	}
	return events, nil
}

// parseStoredScheduledAt reads events.scheduled_at in either stored format, as
// GetEventByID does.
func parseStoredScheduledAt(value string) (time.Time, error) {
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, nil
	}
	return time.Parse(sqliteTimeLayout, value)
}

// eventCoverPath is the cover as a same-origin path: the host's upload when
// there is one, else the catalog image.
func eventCoverPath(event *Event) string {
	if path := coverURL(event.CoverUploadID); path != "" {
		return path
	}
	return "/assets/covers/" + coverFileNameForKey(event.CoverKey)
}

func workspacePerson(p ConversationParticipant) WorkspacePerson {
	person := WorkspacePerson{ID: p.ID, Name: p.Name}
	if p.Avatar != nil {
		person.AvatarURL = *p.Avatar
	}
	return person
}

// PersonaPlan returns a plan and the operator's persona hosting it, else
// ErrNotManaged.
func (r *EventRepository) PersonaPlan(ctx context.Context, managerID, eventID int64) (*Event, *Persona, error) {
	event, err := r.GetEventByID(ctx, eventID)
	if errors.Is(err, ErrEventNotFound) {
		return nil, nil, ErrNotManaged
	}
	if err != nil {
		return nil, nil, err
	}
	host, err := r.ManagedPersona(ctx, managerID, event.UserID)
	if err != nil {
		return nil, nil, err
	}
	return event, host, nil
}

// PersonaConversationPlan is PersonaPlan for the plan a chat belongs to.
func (r *EventRepository) PersonaConversationPlan(ctx context.Context, managerID, conversationID int64) (*Event, *Persona, error) {
	eventID, err := r.GetConversationEventID(ctx, conversationID)
	if errors.Is(err, ErrConversationNotFound) || (err == nil && eventID == nil) {
		return nil, nil, ErrNotManaged
	}
	if err != nil {
		return nil, nil, err
	}
	return r.PersonaPlan(ctx, managerID, *eventID)
}

// PersonaWorkspace loads one plan hosted by a persona. It never touches the
// persona's read state.
func (r *EventRepository) PersonaWorkspace(ctx context.Context, managerID, eventID int64) (*Workspace, error) {
	event, host, err := r.PersonaPlan(ctx, managerID, eventID)
	if err != nil {
		return nil, err
	}

	workspace := &Workspace{
		Event: WorkspaceEvent{
			ID:           event.ID,
			Title:        event.Title,
			StartsAt:     event.ScheduledAt,
			GroupType:    event.GroupType,
			LocationName: shareLocationName(event.Location),
			Description:  event.Description,
			AudienceLine: shareAudienceDetailLine(event),
			CoverURL:     eventCoverPath(event),
		},
		Host:          PersonaHost{ID: host.ID, Name: host.Name, AvatarURL: host.AvatarURL, City: host.City},
		Members:       []WorkspacePerson{},
		Conversations: []WorkspaceConversation{},
	}
	if !isEventPast(event, time.Now()) {
		code, err := r.EnsureEventShareCode(ctx, eventID)
		if err != nil {
			return nil, err
		}
		workspace.Event.ShareURL = shareURL(code)
	}

	members, err := r.ListEventMembers(ctx, eventID)
	if err != nil {
		return nil, err
	}
	for _, member := range members {
		if member.ID != host.ID {
			workspace.Members = append(workspace.Members, workspacePerson(member))
		}
	}

	if workspace.Requests, err = r.workspaceRequests(ctx, eventID); err != nil {
		return nil, err
	}

	summaries, err := r.ListConversationsForEvent(ctx, eventID, host.ID)
	if err != nil {
		return nil, err
	}
	for _, summary := range summaries {
		conversation := WorkspaceConversation{ID: summary.ID, Unread: summary.UnreadCount}
		if event.GroupType == "Single" {
			for _, participant := range summary.Participants {
				if participant.ID != host.ID {
					partner := workspacePerson(participant)
					conversation.Partner = &partner
					break
				}
			}
		}
		if conversation.Messages, err = r.workspaceMessages(ctx, summary.ID); err != nil {
			return nil, err
		}
		workspace.Conversations = append(workspace.Conversations, conversation)
	}
	return workspace, nil
}

// workspaceRequests lists pending requests, oldest first, with their origin.
func (r *EventRepository) workspaceRequests(ctx context.Context, eventID int64) ([]WorkspaceRequest, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT u.id, u.name, COALESCE(u.avatar, ''), COALESCE(jr.message, ''), COALESCE(jr.source, '') = ?, jr.created_at
		FROM conversation_join_requests jr
		JOIN users u ON u.id = jr.user_id
		WHERE jr.event_id = ? AND jr.status = 'pending'
		ORDER BY jr.created_at, jr.id;
	`, joinRequestSourceShare, eventID)
	if err != nil {
		return nil, fmt.Errorf("list workspace requests: %w", err)
	}
	defer rows.Close()

	requests := []WorkspaceRequest{}
	for rows.Next() {
		var req WorkspaceRequest
		if err := rows.Scan(&req.User.ID, &req.User.Name, &req.User.AvatarURL, &req.Message, &req.FromShare, &req.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace request: %w", err)
		}
		requests = append(requests, req)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace requests: %w", err)
	}
	return requests, nil
}

// workspaceMessages returns the newest messages, oldest first. Unlike
// ListMessages it breaks created_at ties (whole seconds) by id.
func (r *EventRepository) workspaceMessages(ctx context.Context, conversationID int64) ([]WorkspaceMessage, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, sender_id, kind, body, created_at
		FROM (
			SELECT id, sender_id, kind, body, created_at
			FROM messages
			WHERE conversation_id = ?
			ORDER BY created_at DESC, id DESC
			LIMIT ?
		)
		ORDER BY created_at, id;
	`, conversationID, personaWorkspaceMessageLimit)
	if err != nil {
		return nil, fmt.Errorf("list workspace messages: %w", err)
	}
	defer rows.Close()

	messages := []WorkspaceMessage{}
	for rows.Next() {
		var msg WorkspaceMessage
		if err := rows.Scan(&msg.ID, &msg.SenderID, &msg.Kind, &msg.Body, &msg.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace message: %w", err)
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace messages: %w", err)
	}
	return messages, nil
}

// MarkPersonaConversationRead moves the hosting persona's read cursor up to a
// message in that conversation, and never back. ErrNotManaged covers anything
// that isn't a chat of a plan hosted by one of the operator's personas.
func (r *EventRepository) MarkPersonaConversationRead(ctx context.Context, managerID, conversationID, messageID int64) error {
	result, err := r.db.ExecContext(ctx, `
		INSERT INTO conversation_read_state (conversation_id, user_id, last_read_message_id, updated_at)
		SELECT c.id, e.user_id, m.id, CURRENT_TIMESTAMP
		FROM conversations c
		JOIN events e ON e.id = c.event_id
		JOIN managed_personas mp ON mp.persona_user_id = e.user_id
		JOIN conversation_members cm ON cm.conversation_id = c.id AND cm.user_id = e.user_id
		JOIN messages m ON m.conversation_id = c.id
		WHERE c.id = ? AND m.id = ? AND mp.manager_user_id = ? AND mp.retired_at IS NULL
		ON CONFLICT(conversation_id, user_id) DO UPDATE SET
			last_read_message_id = MAX(last_read_message_id, excluded.last_read_message_id),
			updated_at = CURRENT_TIMESTAMP;
	`, conversationID, messageID, managerID)
	if err != nil {
		return fmt.Errorf("mark persona conversation read: %w", err)
	}
	marked, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark persona conversation read: %w", err)
	}
	if marked == 0 {
		return ErrNotManaged
	}
	return nil
}

// InsertAdminAudit records one operator action. Only ids are stored, never
// message text, reasons or emails.
func (r *EventRepository) InsertAdminAudit(ctx context.Context, adminID, personaID int64, action string, targetID *int64) error {
	return insertAdminAudit(ctx, r.db, adminID, personaID, action, targetID)
}

// insertAdminAudit lets a mutation write its audit row in its own transaction.
func insertAdminAudit(ctx context.Context, execer notificationActionExecer, adminID, personaID int64, action string, targetID *int64) error {
	if _, err := execer.ExecContext(ctx, `
		INSERT INTO admin_persona_audit_logs (admin_user_id, persona_user_id, action, target_id)
		VALUES (?, ?, ?, ?);
	`, adminID, personaID, action, targetID); err != nil {
		return fmt.Errorf("insert admin audit: %w", err)
	}
	return nil
}
