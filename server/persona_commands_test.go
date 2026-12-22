package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newSeededPersonaRepo(t *testing.T) (*EventRepository, int64) {
	t.Helper()
	repo, operator := newPersonaTestRepo(t)
	if _, err := seedPersonas(context.Background(), repo, testSeedConfig(), time.Now()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return repo, operator
}

func testSeedConfig() personaSeedConfig {
	return personaSeedConfig{
		operatorEmail: "tester@example.test", // user 1 of the test repo
		baseEmail:     personaTestBase,
		cities:        []string{"Dublin", "London", "Austin"},
		latitude:      12.97,
		longitude:     77.59,
	}
}

func TestSeedPersonasIsRepeatable(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	now := time.Now()
	want := personaSeedCounts{Personas: 3, Plans: 9, PendingRequests: 10, Conversations: 7}
	if got := expectedSeedCounts(); got != want {
		t.Fatalf("expected counts = %+v, want %+v", got, want)
	}

	var users, messages int
	for run := 1; run <= 2; run++ {
		got, err := seedPersonas(ctx, repo, testSeedConfig(), now)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		if got != want {
			t.Fatalf("run %d: counts = %+v, want %+v", run, got, want)
		}
		u, m := countRows(t, repo, `SELECT COUNT(*) FROM users`), countRows(t, repo, `SELECT COUNT(*) FROM messages`)
		if run == 2 && (u != users || m != messages) {
			t.Fatalf("second run added rows: users %d -> %d, messages %d -> %d", users, u, messages, m)
		}
		users, messages = u, m
	}

	isAdmin, err := repo.IsAdmin(ctx, operator)
	if err != nil || !isAdmin {
		t.Fatalf("operator admin = %v, %v", isAdmin, err)
	}
	personas, err := repo.ListPersonas(ctx, operator)
	if err != nil {
		t.Fatalf("personas: %v", err)
	}
	ready := 0
	for _, persona := range personas {
		if persona.Ready {
			ready++
		}
	}
	if ready != 2 {
		t.Fatalf("ready personas = %d, want 2", ready)
	}
	for _, plan := range seedPlans {
		if !isValidCoverKey(plan.coverKey) {
			t.Errorf("%q uses unknown cover %q", plan.title, plan.coverKey)
		}
	}
	events, err := repo.ListPersonaEvents(ctx, operator, now)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	types := map[string]int{}
	for _, event := range events {
		types[event.GroupType]++
		if event.StartsAt.Before(now.Add(24 * time.Hour)) {
			t.Errorf("%q starts less than 24 hours ahead", event.Title)
		}
	}
	if types["Group"] == 0 || types["Single"] == 0 {
		t.Fatalf("group types = %v, want both", types)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM events WHERE abs(latitude - 12.97) < 0.05 AND abs(longitude - 77.59) < 0.05`); n != 9 {
		t.Fatalf("plans near the seed location = %d, want 9", n)
	}

	// Once the plans have ended, a rerun tops them up instead of doing nothing.
	if _, err := repo.db.Exec(`UPDATE events SET scheduled_at = '2020-01-01T00:00:00Z'`); err != nil {
		t.Fatalf("end plans: %v", err)
	}
	if got, err := seedPersonas(ctx, repo, testSeedConfig(), now); err != nil || got != want {
		t.Fatalf("rerun after plans ended: %+v, %v", got, err)
	}
}

// Server startup runs EnsureSeedData, which adds users 2-4 to event 1's chat
// when it has one. Seeded plans must not be altered by it.
func TestSeedPersonasSurvivesServerStartup(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "seed.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	repo := NewEventRepository(db)
	ctx := context.Background()
	if err := repo.Init(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}
	if _, err := seedPersonas(ctx, repo, testSeedConfig(), time.Now()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	operator, err := repo.GetUserByEmail(ctx, testSeedConfig().operatorEmail)
	if err != nil {
		t.Fatalf("operator: %v", err)
	}
	before, err := repo.ListPersonas(ctx, operator.ID)
	if err != nil {
		t.Fatalf("personas: %v", err)
	}
	members := countRows(t, repo, `SELECT COUNT(*) FROM conversation_members cm JOIN conversations c ON c.id = cm.conversation_id WHERE c.event_id IS NOT NULL`)
	if err := repo.EnsureSeedData(ctx); err != nil {
		t.Fatalf("startup seed: %v", err)
	}
	after, err := repo.ListPersonas(ctx, operator.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("startup changed personas: %+v -> %+v (%v)", before, after, err)
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM conversation_members cm JOIN conversations c ON c.id = cm.conversation_id WHERE c.event_id IS NOT NULL`); n != members {
		t.Fatalf("startup changed plan members: %d -> %d", members, n)
	}
}

func TestPersonaSeedConfigFromEnv(t *testing.T) {
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "op@example.test,second@example.test")
	t.Setenv("PERSONA_BASE_EMAIL", "")
	t.Setenv("SEED_LAT", "")
	t.Setenv("SEED_LNG", "")
	cfg, err := personaSeedConfigFromEnv()
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.operatorEmail != "op@example.test" || cfg.baseEmail != "op@example.test" || cfg.latitude != 12.97 || cfg.longitude != 77.59 {
		t.Fatalf("config = %+v", cfg)
	}
	t.Setenv("SEED_LAT", "north")
	if _, err := personaSeedConfigFromEnv(); err == nil {
		t.Fatal("want an error for a malformed SEED_LAT")
	}
	t.Setenv("SEED_LAT", "")
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "")
	if _, err := personaSeedConfigFromEnv(); err == nil {
		t.Fatal("want an error without ADMIN_BOOTSTRAP_EMAILS")
	}
}

func TestSeedPersonasCommandNeedsDevLogin(t *testing.T) {
	t.Setenv("DEV_LOGIN_ENABLED", "0")
	path := filepath.Join(t.TempDir(), "never-created.sqlite")
	var stdout, stderr bytes.Buffer
	if code := runServerCommand([]string{"seed-personas"}, path, &stdout, &stderr); code == 0 {
		t.Fatal("seed-personas ran without DEV_LOGIN_ENABLED=1")
	}
	if !strings.Contains(stderr.String(), "DEV_LOGIN_ENABLED=1") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if matches, _ := filepath.Glob(path + "*"); len(matches) != 0 {
		t.Fatalf("refused command touched the database: %v", matches)
	}
}

func TestSeedPersonasCommandPrintsCounts(t *testing.T) {
	t.Setenv("DEV_LOGIN_ENABLED", "1")
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "op@example.test")
	t.Setenv("PERSONA_BASE_EMAIL", "op@example.test")
	t.Setenv("SEED_LAT", "")
	t.Setenv("SEED_LNG", "")
	var stdout, stderr bytes.Buffer
	if code := runServerCommand([]string{"seed-personas"}, filepath.Join(t.TempDir(), "seed.sqlite"), &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %q", code, stderr.String())
	}
	if want := "3 personas, 9 upcoming plans, 10 pending requests, 7 conversations with messages"; !strings.Contains(stdout.String(), want) {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
	if strings.Contains(stdout.String()+stderr.String(), "@") {
		t.Fatalf("output contains an email: %q %q", stdout.String(), stderr.String())
	}
}

// A run that stopped halfway leaves plans a rerun takes for complete.
func TestSeedPersonasCommandWarnsWhenDataIsMissing(t *testing.T) {
	t.Setenv("DEV_LOGIN_ENABLED", "1")
	t.Setenv("ADMIN_BOOTSTRAP_EMAILS", "op@example.test")
	t.Setenv("PERSONA_BASE_EMAIL", "op@example.test")
	path := filepath.Join(t.TempDir(), "seed.sqlite")
	var stdout, stderr bytes.Buffer
	if code := runServerCommand([]string{"seed-personas"}, path, &stdout, &stderr); code != 0 {
		t.Fatalf("first run: exit = %d, stderr = %q", code, stderr.String())
	}
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM conversation_join_requests WHERE status = 'pending'`); err != nil {
		t.Fatalf("delete requests: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	stdout.Reset()
	if code := runServerCommand([]string{"seed-personas"}, path, &stdout, &stderr); code == 0 {
		t.Fatal("an incomplete seed must fail the command")
	}
	if !strings.Contains(stdout.String(), "0 pending requests") {
		t.Errorf("stdout = %q, want the counts", stdout.String())
	}
	if got := stderr.String(); !strings.Contains(got, "warning") || !strings.Contains(got, "interrupted") || !strings.Contains(got, "approved or denied") || !strings.Contains(got, "delete the scratch database and seed again") {
		t.Errorf("stderr = %q", got)
	}
}

func TestUnknownServerCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runServerCommand([]string{"seed-persona"}, "unused.sqlite", &stdout, &stderr); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestLinkPersonasCity(t *testing.T) {
	repo, _ := newPersonaTestRepo(t)
	ctx := context.Background()
	alpha := seedNotificationActionUser(t, repo, "alpha")
	beta := seedNotificationActionUser(t, repo, "beta")
	run := func(id int64, flags ...string) (string, error) {
		var out bytes.Buffer
		args := append([]string{"-manager", "tester@example.test"}, flags...)
		err := linkPersonas(ctx, repo, append(args, fmt.Sprint(id)), &out)
		return out.String(), err
	}
	expect := func(label string, id int64, city string, flags ...string) {
		t.Helper()
		out, err := run(id, flags...)
		line := fmt.Sprintf("user %d: linked", id)
		if city != "" {
			line += " (" + city + ")"
		}
		if err != nil || out != line+"\n" {
			t.Fatalf("%s: out = %q, %v; want %q", label, out, err, line)
		}
		if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas WHERE persona_user_id = ? AND city_tag = ?`, id, city); n != 1 {
			t.Fatalf("%s: %q was not stored", label, city)
		}
	}

	expect("no city", alpha, "")
	expect("new city", alpha, "New York", "-city", "  New   York ")
	expect("relink without city", alpha, "New York")
	expect("existing spelling", beta, "New York", "-city", "nEW yORK")
	expect("update", alpha, "Málaga", "-city", "Málaga")
	expect("non-ASCII spelling", beta, "Málaga", "-city", "MÁLAGA")
	expect("blank keeps", beta, "Málaga", "-city", " ")

	if _, err := run(alpha, "-city", strings.Repeat("a", 61)); err == nil || !strings.Contains(err.Error(), "60") {
		t.Fatalf("long city: err = %v", err)
	}
	if _, err := run(alpha, "-city", "a\x07b"); err == nil || !strings.Contains(err.Error(), "control") {
		t.Fatalf("control city: err = %v", err)
	}
}

func TestLinkPersonas(t *testing.T) {
	repo, operator := newPersonaTestRepo(t)
	ctx := context.Background()
	a := seedNotificationActionUser(t, repo, "alpha")
	b := seedNotificationActionUser(t, repo, "beta")
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := linkPersonas(ctx, repo, args, &out)
		return out.String(), err
	}
	ids := []string{fmt.Sprint(a), "9999", fmt.Sprint(b)}

	for name, args := range map[string][]string{
		"non-admin manager": append([]string{"-manager", "alpha@notification-actions.test", "-city", "Dublin"}, ids...),
		"unknown manager":   append([]string{"-manager", "nobody@example.test", "-city", "Dublin"}, ids...),
		"no ids":            {"-manager", "tester@example.test", "-city", "Dublin"},
		"malformed id":      {"-manager", "tester@example.test", "-city", "Dublin", fmt.Sprint(a), "x"},
	} {
		if _, err := run(args...); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if n := countRows(t, repo, `SELECT COUNT(*) FROM managed_personas`); n != 0 {
		t.Fatalf("rejected runs linked %d accounts", n)
	}

	out, err := run(append([]string{"-manager", "tester@example.test", "-city", "Dublin"}, ids...)...)
	if err == nil {
		t.Fatal("a missing id must fail the command")
	}
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 3 {
		t.Fatalf("output = %q, want one line per account", out)
	}
	if strings.Contains(out+err.Error(), "@") {
		t.Fatalf("output contains an email: %q %v", out, err)
	}
	personas, err := repo.ListPersonas(ctx, operator)
	if err != nil || len(personas) != 2 {
		t.Fatalf("personas = %+v, %v; want both existing accounts", personas, err)
	}
	if _, err := run("-manager", "tester@example.test", "-city", "Dublin", fmt.Sprint(a), fmt.Sprint(b)); err != nil {
		t.Fatalf("relinking: %v", err)
	}
}
