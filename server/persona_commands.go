package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const serverCommandTimeout = 30 * time.Second

// runServerCommand runs a subcommand of the server binary instead of the
// server and returns its exit code. They live here because package main can't
// be imported by a separate command.
func runServerCommand(args []string, dbPath string, stdout, stderr io.Writer) int {
	var run func(ctx context.Context, repo *EventRepository) error
	switch args[0] {
	case "seed-personas":
		if strings.TrimSpace(os.Getenv("DEV_LOGIN_ENABLED")) != "1" {
			fmt.Fprintln(stderr, "seed-personas is for local databases only: set DEV_LOGIN_ENABLED=1")
			return 1
		}
		cfg, err := personaSeedConfigFromEnv()
		if err != nil {
			fmt.Fprintln(stderr, "seed-personas:", err)
			return 1
		}
		run = func(ctx context.Context, repo *EventRepository) error {
			if err := repo.Init(ctx); err != nil {
				return err
			}
			counts, err := seedPersonas(ctx, repo, cfg, time.Now())
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%d personas, %d upcoming plans, %d pending requests, %d conversations with messages\n",
				counts.Personas, counts.Plans, counts.PendingRequests, counts.Conversations)
			if counts.below(expectedSeedCounts()) {
				// A plan that exists is never filled in again, so rerunning can't fix either cause.
				return errors.New("warning: some sample data is missing: an earlier run was interrupted, or sample requests were approved or denied since; to get it all back, delete the scratch database and seed again")
			}
			return nil
		}
	case "link-personas":
		// No migrations: in production this runs beside the live server, which
		// already applied them.
		run = func(ctx context.Context, repo *EventRepository) error {
			return linkPersonas(ctx, repo, args[1:], stdout)
		}
	default:
		fmt.Fprintf(stderr, "unknown command %q (want seed-personas or link-personas)\n", args[0])
		return 2
	}

	database, err := openDB(dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", args[0], err)
		return 1
	}
	defer database.Close()
	ctx, cancel := context.WithTimeout(context.Background(), serverCommandTimeout)
	defer cancel()
	if err := run(ctx, NewEventRepository(database)); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", args[0], err)
		return 1
	}
	return 0
}

// linkPersonas implements link-personas -manager <email> [-city <city>] <userID>...
// It links every id it can, prints one line for each, and fails if any failed.
func linkPersonas(ctx context.Context, repo *EventRepository, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("link-personas", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	manager := flags.String("manager", "", "email of the admin who manages the accounts")
	city := flags.String("city", "", "city of the accounts; omitted, a linked account keeps its own")
	const usage = "usage: link-personas -manager <email> [-city <city>] <userID>..."
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if strings.TrimSpace(*manager) == "" || flags.NArg() == 0 {
		return errors.New(usage)
	}
	if _, err := normalizePersonaCity(*city); err != nil {
		return err
	}
	userIDs := make([]int64, 0, flags.NArg())
	for _, arg := range flags.Args() {
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid user id %q\n%s", arg, usage)
		}
		userIDs = append(userIDs, id)
	}

	user, err := repo.GetUserByEmail(ctx, normalizeEmail(*manager))
	if err != nil {
		return fmt.Errorf("manager: %w", err)
	}
	isAdmin, err := repo.IsAdmin(ctx, user.ID)
	if err != nil {
		return err
	}
	if !isAdmin {
		return errors.New("manager is not an admin")
	}

	failed := 0
	for _, id := range userIDs {
		if err := repo.LinkLegacyPersona(ctx, user.ID, id, *city); err != nil {
			failed++
			fmt.Fprintf(out, "user %d: not linked: %v\n", id, err)
			continue
		}
		// Read back, because the stored spelling can differ from the typed one.
		if persona, err := repo.ManagedPersona(ctx, user.ID, id); err == nil && persona.City != "" {
			fmt.Fprintf(out, "user %d: linked (%s)\n", id, persona.City)
		} else {
			fmt.Fprintf(out, "user %d: linked\n", id)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d accounts not linked", failed, len(userIDs))
	}
	return nil
}

type personaSeedConfig struct {
	operatorEmail string
	baseEmail     string
	cities        []string
	latitude      float64
	longitude     float64
}

func personaSeedConfigFromEnv() (personaSeedConfig, error) {
	cfg := personaSeedConfig{baseEmail: personaBaseEmail(), cities: []string{"Dublin", "London", "Austin"}}
	admins := parseAdminBootstrapEmails(os.Getenv("ADMIN_BOOTSTRAP_EMAILS"))
	if len(admins) == 0 {
		return cfg, errors.New("set ADMIN_BOOTSTRAP_EMAILS to the operator's email")
	}
	cfg.operatorEmail = normalizeEmail(admins[0])
	if cfg.baseEmail == "" {
		cfg.baseEmail = cfg.operatorEmail
	}
	var err error
	if cfg.latitude, err = seedCoordinate("SEED_LAT", 12.97, 90); err != nil {
		return cfg, err
	}
	cfg.longitude, err = seedCoordinate("SEED_LNG", 77.59, 180)
	return cfg, err
}

func seedCoordinate(name string, fallback, limit float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(value >= -limit && value <= limit) {
		return 0, fmt.Errorf("%s must be a number between -%g and %g", name, limit, limit)
	}
	return value, nil
}

// personaSeedCounts is what the operator has after seeding, read back from the
// database.
type personaSeedCounts struct {
	Personas        int
	Plans           int
	PendingRequests int
	Conversations   int
}

func (c personaSeedCounts) below(want personaSeedCounts) bool {
	return c.Personas < want.Personas || c.Plans < want.Plans ||
		c.PendingRequests < want.PendingRequests || c.Conversations < want.Conversations
}

type seedPersona struct {
	note string // identifies the persona on a rerun
	name string // empty: account created, app setup not finished
	age  int
	sex  string
}

type seedGuest struct {
	key, name, gender string
	age               int
}

type seedMessage struct {
	guest string // empty: the host
	to    string // for host messages in a 1:1 plan with several chats: whose chat
	body  string
}

type seedRequest struct {
	guest, intro string
	fromShare    bool
}

type seedPlan struct {
	host         int // index into seedPersonaAccounts
	title        string
	groupType    string
	location     string
	description  string
	coverKey     string
	startsIn     time.Duration
	accepted     []seedRequest
	pending      []seedRequest
	conversation []seedMessage
}

var seedPersonaAccounts = []seedPersona{
	{note: "Hikes and coffee", name: "Vicki Moran", age: 29, sex: "Female"},
	{note: "Board games and food", name: "Daniel Reyes", age: 33, sex: "Male"},
	{note: "Austin social host"},
}

var seedGuests = []seedGuest{
	{key: "asha", name: "Asha Verma", gender: "Female", age: 27},
	{key: "tom", name: "Tom Becker", gender: "Male", age: 31},
	{key: "lena", name: "Lena Fischer", gender: "Female", age: 25},
	{key: "omar", name: "Omar Haddad", gender: "Male", age: 35},
	{key: "long", name: "Maximiliana Featherstonehaugh-Cavendish", gender: "Female", age: 30},
}

// The first plan must be a 1:1 plan with nobody accepted: on a fresh database
// it gets event id 1, and EnsureSeedData adds users 2-4 to that event's chat
// at server startup if it has one.
//
// Between them the plans cover each state the dashboard shows: requests only,
// unread messages only, both, neither, several 1:1 chats, and long names.
var seedPlans = []seedPlan{
	{
		host: 0, title: "Coffee and a riverside walk", groupType: "Single",
		location: "Riverside Cafe, 1 Quay Street", description: "An easy hour, then a walk if the weather holds.",
		coverKey: "food-drinks-coffee-1", startsIn: 3 * 24 * time.Hour,
		pending: []seedRequest{{guest: "omar", intro: "New in town and always up for coffee."}},
	},
	{
		host: 0, title: "Sunday morning hike", groupType: "Group",
		location: "North Trailhead, Hill Road", description: "About 8 km at a relaxed pace. Bring water and good shoes.",
		coverKey: "outdoor-nature-hiking-1", startsIn: 2 * 24 * time.Hour,
		accepted: []seedRequest{{guest: "asha", intro: "I hike most weekends."}, {guest: "tom"}},
		pending:  []seedRequest{{guest: "lena", intro: "A friend sent me this. Is there space for one more?", fromShare: true}},
		conversation: []seedMessage{
			{body: "Welcome! Let's meet at the trailhead sign."},
			{guest: "asha", body: "Is there parking nearby?"},
			{guest: "tom", body: "I can bring snacks."},
		},
	},
	{
		host: 1, title: "Board games for two", groupType: "Single",
		location: "The Game Shelf, 12 Market Lane", description: "I'll teach you a favourite, you teach me yours.",
		coverKey: "social-board-games-1", startsIn: 4 * 24 * time.Hour,
		accepted: []seedRequest{{guest: "lena", intro: "I have been looking for someone to play with!"}},
		pending:  []seedRequest{{guest: "tom", intro: "Happy to learn anything new."}},
		conversation: []seedMessage{
			{body: "Great, see you there. Any favourites?"},
			{guest: "lena", body: "Anything cooperative. What time do you want to start?"},
		},
	},
	{
		host: 1, title: "Street food crawl", groupType: "Group",
		location: "Old Market Square", description: "Four stalls, small portions, lots of sharing.",
		coverKey: "food-drinks-brunch-1", startsIn: 5 * 24 * time.Hour,
	},
	{
		host: 0, title: "Picnic in the park", groupType: "Group",
		location: "City Park, East Gate", description: "Bring a blanket and something to share.",
		coverKey: "social-picnic-1", startsIn: 6 * 24 * time.Hour,
		pending: []seedRequest{
			{guest: "asha", intro: "I make a very good lemon cake and I'm happy to bring it. I moved here two months ago and would love to meet a few people outside work."},
			{guest: "tom", intro: "Count me in!", fromShare: true},
			{guest: "lena"},
			{guest: "omar", intro: "Can I bring my dog? He is small and very friendly."},
		},
	},
	{ // requests and unread messages
		host: 0, title: "Sunset photo walk", groupType: "Group",
		location: "Harbour Steps", description: "Phones are fine. We stop wherever the light is good.",
		coverKey: "creative-photography-1", startsIn: 7 * 24 * time.Hour,
		accepted: []seedRequest{{guest: "asha"}},
		pending: []seedRequest{
			{guest: "tom", intro: "I just bought my first camera."},
			{guest: "omar", fromShare: true},
		},
		conversation: []seedMessage{
			{body: "We start at the harbour steps."},
			{guest: "asha", body: "Should I bring a tripod?"},
		},
	},
	{ // unread messages only
		host: 1, title: "Movie night", groupType: "Group",
		location: "Corner Cinema", description: "We vote on the film the day before.",
		coverKey: "entertainment-movie-nights-1", startsIn: 8 * 24 * time.Hour,
		accepted: []seedRequest{{guest: "asha"}, {guest: "tom"}},
		conversation: []seedMessage{
			{body: "Any films you'd like to see?"},
			{guest: "tom", body: "Something funny please."},
			{guest: "asha", body: "I'm happy with anything except horror."},
		},
	},
	{ // a 1:1 plan with two chats, one of them unread, and a request
		host: 0, title: "Museum afternoon", groupType: "Single",
		location: "City Museum", description: "One exhibition, then tea.",
		coverKey: "entertainment-museums-1", startsIn: 9 * 24 * time.Hour,
		accepted: []seedRequest{
			{guest: "omar", intro: "I haven't been in years."},
			{guest: "asha", intro: "Is it the photography exhibition?"},
		},
		pending: []seedRequest{{guest: "lena", intro: "I work nearby, so any time suits me."}},
		conversation: []seedMessage{
			{to: "omar", body: "Then it's about time. See you there!"},
			{to: "asha", body: "Yes, it's on until the end of the month."},
			{guest: "asha", body: "Perfect. Shall we meet at the entrance?"},
		},
	},
	{ // everything read and answered, with a long title and a long name
		host: 1, title: "Slow Sunday brunch with pancakes, crosswords and no phones at the table", groupType: "Group",
		location: "The Little Corner Kitchen and Bakery", description: "Come hungry.",
		coverKey: "food-drinks-brunch-1", startsIn: 10 * 24 * time.Hour,
		accepted: []seedRequest{{guest: "long"}},
		conversation: []seedMessage{
			{guest: "long", body: "I'll bring the crosswords."},
			{body: "Perfect, see you then."},
		},
	},
}

// expectedSeedCounts is what a complete seed holds.
func expectedSeedCounts() personaSeedCounts {
	want := personaSeedCounts{Personas: len(seedPersonaAccounts), Plans: len(seedPlans)}
	for _, plan := range seedPlans {
		want.PendingRequests += len(plan.pending)
		if plan.groupType == "Single" {
			want.Conversations += len(plan.accepted)
		} else if len(plan.conversation) > 0 {
			want.Conversations++
		}
	}
	return want
}

// seedPersonas fills a local database with an operator, personas and plans for
// the dashboard. Rerunning it only adds what is missing, so it also replaces
// plans that have ended since.
func seedPersonas(ctx context.Context, repo *EventRepository, cfg personaSeedConfig, now time.Time) (personaSeedCounts, error) {
	var counts personaSeedCounts
	operatorID, err := ensureSeedUser(ctx, repo, cfg.operatorEmail, UpdateProfileParams{Name: "Operator"})
	if err != nil {
		return counts, err
	}
	if err := repo.GrantAdmin(ctx, operatorID, nil); err != nil {
		return counts, err
	}

	hosts, err := ensureSeedPersonas(ctx, repo, cfg, operatorID)
	if err != nil {
		return counts, err
	}
	guests := make(map[string]*User, len(seedGuests))
	for _, guest := range seedGuests {
		gender, age := guest.gender, guest.age
		id, err := ensureSeedUser(ctx, repo, "seed-"+guest.key+"@example.com", UpdateProfileParams{Name: guest.name, Gender: &gender, Age: &age})
		if err != nil {
			return counts, err
		}
		if guests[guest.key], err = repo.GetUserByID(ctx, id); err != nil {
			return counts, err
		}
	}

	existing, err := repo.ListPersonaEvents(ctx, operatorID, now)
	if err != nil {
		return counts, err
	}
	type planKey struct {
		host  int64
		title string
	}
	have := make(map[planKey]bool, len(existing))
	for _, event := range existing {
		have[planKey{event.Host.ID, event.Title}] = true
	}
	for i, plan := range seedPlans {
		hostID := hosts[plan.host]
		if have[planKey{hostID, plan.title}] {
			continue
		}
		if err := createSeedPlan(ctx, repo, cfg, plan, i, hostID, guests, now); err != nil {
			return counts, fmt.Errorf("seed plan %q: %w", plan.title, err)
		}
	}
	return countSeededPersonas(ctx, repo, operatorID, now)
}

func ensureSeedUser(ctx context.Context, repo *EventRepository, email string, profile UpdateProfileParams) (int64, error) {
	user, err := repo.GetUserByEmail(ctx, email)
	if err == nil {
		return user.ID, nil
	}
	if !errors.Is(err, ErrUserNotFound) {
		return 0, err
	}
	if user, err = repo.CreateUserWithPassword(ctx, profile.Name, email, uuid.NewString()); err != nil {
		return 0, err
	}
	_, err = repo.UpdateUserProfile(ctx, user.ID, profile)
	return user.ID, err
}

// ensureSeedPersonas returns the persona ids in seedPersonaAccounts order.
func ensureSeedPersonas(ctx context.Context, repo *EventRepository, cfg personaSeedConfig, operatorID int64) ([]int64, error) {
	existing, err := repo.ListPersonas(ctx, operatorID)
	if err != nil {
		return nil, err
	}
	byNote := make(map[string]int64, len(existing))
	for _, persona := range existing {
		byNote[persona.Note] = persona.ID
	}
	ids := make([]int64, 0, len(seedPersonaAccounts))
	for i, account := range seedPersonaAccounts {
		id, ok := byNote[account.note]
		if !ok {
			persona, err := repo.CreatePersona(ctx, operatorID, cfg.baseEmail, cfg.cities[i%len(cfg.cities)], account.note)
			if err != nil {
				return nil, err
			}
			id = persona.ID
			if account.name != "" {
				if _, err := repo.UpdateUserProfile(ctx, id, UpdateProfileParams{Name: account.name, Gender: &account.sex, Age: &account.age}); err != nil {
					return nil, err
				}
			}
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func createSeedPlan(ctx context.Context, repo *EventRepository, cfg personaSeedConfig, plan seedPlan, index int, hostID int64, guests map[string]*User, now time.Time) error {
	startsAt := now.Add(plan.startsIn).Truncate(time.Hour)
	date, clock, label := deriveLegacyFields(startsAt, now)
	offset := float64(index+1) * 0.004 // a few hundred metres apart
	eventID, err := repo.Create(ctx, CreateEventParams{
		UserID: hostID, Title: plan.title, Location: plan.location, Description: plan.description,
		Time: clock, EventDate: date, DateLabel: label, ScheduledAt: formatScheduledAtUTC(startsAt),
		Gender: "Any", AgeSelectionMode: "range", MinAge: 20, MaxAge: 40,
		GroupType: plan.groupType, CoverKey: plan.coverKey,
		Latitude: cfg.latitude + offset, Longitude: cfg.longitude + offset,
	})
	if err != nil {
		return err
	}

	request := func(req seedRequest) error {
		source := ""
		if req.fromShare {
			source = joinRequestSourceShare
		}
		_, err := repo.CreateJoinRequestWithSource(ctx, eventID, guests[req.guest].ID, req.intro, source)
		return err
	}
	for _, req := range plan.accepted {
		if err := request(req); err != nil {
			return err
		}
		if _, err := repo.ApproveJoinRequest(ctx, eventID, guests[req.guest].ID, hostID); err != nil {
			return err
		}
	}
	for _, req := range plan.pending {
		if err := request(req); err != nil {
			return err
		}
	}
	if len(plan.conversation) == 0 {
		return nil
	}

	// A group plan has one chat; a 1:1 plan has one with each accepted guest.
	chatWith := func(guest string) (*Conversation, error) {
		if plan.groupType == "Single" {
			return repo.findUserConversationForEvent(ctx, nil, eventID, guests[guest].ID)
		}
		return repo.GetConversationByEventID(ctx, eventID)
	}
	send := func(chat, senderID int64, body string, kind MessageKind) (*Message, error) {
		return repo.CreateMessage(ctx, CreateMessageParams{
			ConversationID: chat, SenderID: senderID, Body: body, DeliveryStatus: "sent", Kind: kind,
		})
	}
	for _, req := range plan.accepted {
		chat, err := chatWith(req.guest)
		if err != nil {
			return err
		}
		guest := guests[req.guest]
		if _, err := send(chat.ID, guest.ID, guest.Name+" joined the plan", MessageKindSystem); err != nil {
			return err
		}
	}
	for _, message := range plan.conversation {
		senderID, chatGuest := hostID, message.to
		if message.guest != "" {
			senderID, chatGuest = guests[message.guest].ID, message.guest
		} else if chatGuest == "" {
			chatGuest = plan.accepted[0].guest
		}
		chat, err := chatWith(chatGuest)
		if err != nil {
			return err
		}
		sent, err := send(chat.ID, senderID, message.body, MessageKindUser)
		if err != nil {
			return err
		}
		if senderID == hostID { // later guest messages stay unread
			if err := repo.UpdateReadState(ctx, chat.ID, hostID, sent.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func countSeededPersonas(ctx context.Context, repo *EventRepository, operatorID int64, now time.Time) (personaSeedCounts, error) {
	var counts personaSeedCounts
	personas, err := repo.ListPersonas(ctx, operatorID)
	if err != nil {
		return counts, err
	}
	events, err := repo.ListPersonaEvents(ctx, operatorID, now)
	if err != nil {
		return counts, err
	}
	counts.Personas, counts.Plans = len(personas), len(events)
	for _, event := range events {
		counts.PendingRequests += event.PendingRequests
		workspace, err := repo.PersonaWorkspace(ctx, operatorID, event.ID)
		if err != nil {
			return counts, err
		}
		for _, conversation := range workspace.Conversations {
			if len(conversation.Messages) > 0 {
				counts.Conversations++
			}
		}
	}
	return counts, nil
}
