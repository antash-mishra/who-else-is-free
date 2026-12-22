package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// Golden shapes of the admin dashboard API. The web app is built against
// these, so a change here is a contract change. Leaves name the JSON type.
const (
	personaShape = `{"id":"number","name":"string","email":"string","city":"string","note":"string","legacy":"bool","ready":"bool","avatar_url":"string","plan_count":"number","pending_requests":"number","unread_messages":"number"}`
	hostShape    = `{"id":"number","name":"string","avatar_url":"string","city":"string"}`
	peerShape    = `{"id":"number","name":"string","avatar_url":"string"}`
	messageShape = `{"id":"number","sender_id":"number","kind":"string","body":"string","created_at":"string"}`

	personaListShape    = `{"personas":[` + personaShape + `],"next_alias_email":"string","base_email":"string","cities":["string"]}`
	personaCreatedShape = `{"persona":` + personaShape + `}`
	requestDecidedShape = `{"request":{"user_id":"number","status":"string"}}`
	messageSentShape    = `{"message":` + messageShape + `}`
	reportBlockShape    = `{"blocked":"bool","already_reported":"bool"}`
	personaEventsShape  = `{"events":[{"id":"number","title":"string","starts_at":"string","group_type":"string","location_name":"string","cover_url":"string","host":` + hostShape + `,"pending_requests":"number","unread_messages":"number"}]}`

	workspaceShapeStart = `{"event":{"id":"number","title":"string","starts_at":"string","group_type":"string","location_name":"string","description":"string","audience_line":"string","cover_url":"string","share_url":"string"},"host":` + hostShape +
		`,"members":[` + peerShape + `],"requests":[{"user":` + peerShape + `,"message":"string","from_share":"bool","created_at":"string"}],"conversations":[{"id":"number","partner":`
	workspaceShapeEnd    = `,"unread":"number","messages":[` + messageShape + `]}]}`
	groupWorkspaceShape  = workspaceShapeStart + `"null"` + workspaceShapeEnd
	singleWorkspaceShape = workspaceShapeStart + peerShape + workspaceShapeEnd
)

// jsonShape replaces every leaf with its type name and every array with one
// element's shape, failing when elements of one array differ.
func jsonShape(t *testing.T, value any) any {
	t.Helper()
	switch v := value.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		if len(v) == 0 {
			return []any{}
		}
		first := jsonShape(t, v[0])
		for _, item := range v[1:] {
			if shape := jsonShape(t, item); !reflect.DeepEqual(shape, first) {
				t.Fatalf("array elements differ: %v vs %v", first, shape)
			}
		}
		return []any{first}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = jsonShape(t, item)
		}
		return out
	default:
		t.Fatalf("unexpected JSON value %T", value)
		return nil
	}
}

func assertContractShape(t *testing.T, response any, golden string) {
	t.Helper()
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded, want any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := json.Unmarshal([]byte(golden), &want); err != nil {
		t.Fatalf("golden is not JSON: %v", err)
	}
	if got := jsonShape(t, decoded); !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		t.Fatalf("shape mismatch\n got: %s\nwant: %s", gotJSON, golden)
	}
}

func TestContractPersonaList(t *testing.T) {
	repo, operator := newSeededPersonaRepo(t)
	ctx := context.Background()
	personas, err := repo.ListPersonas(ctx, operator)
	if err != nil {
		t.Fatalf("personas: %v", err)
	}
	next, err := repo.NextAliasEmail(ctx, personaTestBase)
	if err != nil {
		t.Fatalf("next alias: %v", err)
	}
	assertContractShape(t, PersonaListResponse{
		Personas: personas, NextAliasEmail: next, BaseEmail: personaTestBase, Cities: personaCityList(personas),
	}, personaListShape)
}

func TestContractPersonaCreated(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	persona := mustCreatePersona(t, repo, operator, "Dublin")
	assertContractShape(t, PersonaCreatedResponse{Persona: PersonaSummary{Persona: *persona}}, personaCreatedShape)
}

func TestContractPersonaEvents(t *testing.T) {
	repo, operator := newSeededPersonaRepo(t)
	events, err := repo.ListPersonaEvents(context.Background(), operator, time.Now())
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	assertContractShape(t, PersonaEventsResponse{Events: events}, personaEventsShape)
}

func TestContractPersonaWorkspace(t *testing.T) {
	repo, operator := newSeededPersonaRepo(t)
	ctx := context.Background()
	events, err := repo.ListPersonaEvents(ctx, operator, time.Now())
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	checked := map[string]bool{}
	for _, event := range events {
		ws, err := repo.PersonaWorkspace(ctx, operator, event.ID)
		if err != nil {
			t.Fatalf("workspace %q: %v", event.Title, err)
		}
		if len(ws.Requests) == 0 || len(ws.Conversations) == 0 || len(ws.Conversations[0].Messages) == 0 {
			continue // not enough data to compare the nested shapes
		}
		golden := groupWorkspaceShape
		if event.GroupType == "Single" {
			golden = singleWorkspaceShape
		}
		assertContractShape(t, ws, golden)
		checked[event.GroupType] = true
	}
	if !checked["Group"] || !checked["Single"] {
		t.Fatalf("the seed must include a full Group and 1:1 workspace, checked %v", checked)
	}
}

func TestContractEmptyListsAreArrays(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	persona := mustCreatePersona(t, repo, operator, "")
	eventID := mustCreatePlan(t, repo, persona.ID, "Group", "Quiet plan", time.Now().Add(48*time.Hour))
	ws, err := repo.PersonaWorkspace(ctx, operator, eventID)
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	raw, err := json.Marshal(ws)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got struct {
		Members       json.RawMessage `json:"members"`
		Requests      json.RawMessage `json:"requests"`
		Conversations []struct {
			Messages json.RawMessage `json:"messages"`
		} `json:"conversations"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(got.Members) != "[]" || string(got.Requests) != "[]" || len(got.Conversations) != 1 || string(got.Conversations[0].Messages) != "[]" {
		t.Fatalf("empty lists must marshal as []: %s", raw)
	}
}
