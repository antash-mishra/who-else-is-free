# Persona Dashboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship `admin.weifapp.com`, where one operator creates and runs many seed-persona accounts: adding people, seeing their plans, accepting requests, chatting and moderating as each persona.

**Architecture:** The Go server on Fly serves the dashboard (static HTML/CSS/JS embedded with `go:embed`) and its JSON API, only on the `ADMIN_HOST` hostname. Admin actions call service functions extracted from today's mobile handlers, with the persona as the actor, so real users see exactly what the app would produce. Delivery is four releases. Each one is deployable and useful by itself, and each ends with screenshot proof.

**Tech Stack:** Go 1.x + Gin + SQLite (`server/`), vanilla HTML/CSS/JS (no build step) for the dashboard, Expo app (`src/`) only for the analytics opt-out in Release 4. Playwright for web screenshots, mobile-mcp on the `WEIF_API_36` emulator for app screenshots.

**Spec:** `report/seed-persona-dashboard-plan.html` (product plan, prototype and architecture). The prototype's markup and CSS (`.ad-*` classes) are the visual source for the dashboard.

## Global Constraints

- Admin host from `ADMIN_HOST` (production `admin.weifapp.com`, local `admin.localhost`). Compare hostnames without the port.
- Base address from `PERSONA_BASE_EMAIL`. New persona emails are `local+weif{N}@domain`, with N from `managed_personas.alias_index` (UNIQUE).
- Every persona is a normal `users` row. No `is_dummy` branches in the app. Public responses (`/api/events`, `/api/share/:code`, `/p/:code`) never include persona or admin data.
- Admin routes respond only on `ADMIN_HOST` (404 elsewhere, including `*.fly.dev`). The admin host serves nothing else except two read-only image routes the pages need (`/assets/covers/*`, `/api/event-covers/:id`), and gets no wildcard CORS headers. It is a separate Gin engine; an outer `http.Handler` picks the engine by hostname, so public routing and `setupRouter` stay unchanged. With `ADMIN_HOST` unset the admin host is off.
- Session cookie `__Host-weif_admin`: `HttpOnly; Secure; SameSite=Strict; Path=/`, no `Domain`, 12 h lifetime, stored as a SHA-256 hash, no refresh. Local dev only: `ADMIN_COOKIE_INSECURE=1` uses `weif_admin` without `Secure` and without the prefix. It is ignored, with a logged warning, unless `ADMIN_HOST` is `localhost` or ends in `.localhost`.
- Every mutating admin request must carry `Origin` equal to `https://{ADMIN_HOST}` (or `http://` with `ADMIN_COOKIE_INSECURE=1`). Otherwise 403.
- Every admin action checks `admin_users` plus `managed_personas.manager_user_id = operator` for the plan's host, then runs as `event.UserID`. Every mutation writes one `admin_persona_audit_logs` row.
- Blocks stay per persona: a block is only ever between the acting persona and the target user.
- `managed_personas.persona_user_id` has **no** SQL foreign key. `server/database.go` runs with `foreign_keys(1)`, so a non-cascading FK would break `DELETE /api/profile`. This matches `event_reports.reported_user_id`.
- The dashboard shows requesters and members as hosts see them in the app: name, avatar, intro, and "from a shared link" (`conversation_join_requests.source = 'share'`). No age or gender.
- Never log message bodies, report reasons or emails in admin handlers. `requestLogger` already drops query strings.
- Follow `CLAUDE.md`: Prettier on touched TS files, `go test ./...`, no `console.*` in app code.

## Review Focus

1. **Another operator's persona or plan:** any admin route given a persona/event/conversation the operator doesn't manage returns 404 (not 403) and writes no audit row. Tests in Tasks R1.3, R2.2, R3.2.
2. **Request already decided on a phone:** approving or denying a request that's no longer pending returns 409 `request_not_pending`, sends no push and writes no audit row, and the UI reloads the plan. Test in Task R2.2.
3. **Non-admin email at sign-in:** `/api/session/start` answers `{"status":"sent"}` for any valid address but only emails `admin_users` addresses. `/verify` for a non-admin returns 401 and creates no `users` row. Test in Task R1.2.
4. **Plan ended between polling and clicking:** approve, deny and send on an ended plan return 410 `event_ended`, like the app's notification handling. Tests in Tasks R2.2, R2.3.
5. **Removed member's conversation:** sending into a conversation the persona or partner no longer belongs to returns 403 `not_member`, sends no push, and the composer shows "This chat is closed." Test in Task R2.3.

---

## Releases at a glance

| Release | What the operator can do once it's live | Days |
|---|---|---|
| **R1 · Run personas from the browser** | Sign in at admin.weifapp.com; add people (`+weifN` emails) and see setup steps; see every persona's plans, details, plan link, members, pending requests and chats (read-only). Replying still happens on the phone. | 3–4 |
| **R2 · Reply and decide** | Accept or decline requests and chat as any persona. | 2.5–3 |
| **R3 · Safety** | Remove members, report & block (members and pending requesters), delete plans. Personas can't be deleted from the app by mistake. | 2–3 |
| **R4 · Clean numbers and hardening** | Seeded activity kept out of organic metrics and Firebase; Cloudflare Access in front; unread count in the tab title. | 1.5–2 |

Later (not in this plan): one live socket for all personas, a per-persona blocked list with Unblock, retiring a persona from the UI, web plan creation.

## How each release runs (subagents and proof)

1. **Contract first (main session).** Each release's first task fixes the JSON shapes in `server/admin_api_contract_test.go` as golden tests. Server and web work then proceed in parallel against them.
2. **Parallel tracks (subagents, each in its own worktree per `superpowers:using-git-worktrees`; the main checkout is shared).**
   - *Server agent:* Go tasks, TDD, `cd server && go test ./...`.
   - *Web agent:* dashboard tasks against a local server seeded by the `seed-personas` subcommand (Task R1.1). Ports the prototype's `.ad-*` markup and CSS.
   - *Reviewer agent:* reviews each task's diff before the next starts, plus a whole-branch review before merge.
3. **Verification (main session, sequential: the emulator is shared).** Run the release's proof script, take the listed screenshots, and save them to `report/persona-dashboard-evidence/rN/`. The "Proof" section of the HTML plan shows them. A release isn't done until every listed screenshot exists and shows the stated result.
4. **Ship.** PR to `main` (merges auto-deploy to Fly), then a production smoke test. In R1 the operator (or I, with approval) also does the DNS and certificate step.

Local setup for proof runs:

```sh
cd server && ADMIN_HOST=admin.localhost ADMIN_COOKIE_INSECURE=1 \
  ADMIN_BOOTSTRAP_EMAILS=operator@example.com PERSONA_BASE_EMAIL=operator@example.com \
  DEV_LOGIN_ENABLED=1 EMAIL_LOGIN_DEV_LOG_CODES=1 go run .
# dashboard: http://admin.localhost:8080   app: emulator per CLAUDE.md test-on-device setup
```

`DEV_LOGIN_ENABLED=1` adds `POST /api/session/dev` (admin host only), which issues an admin session for the bootstrap email without a code. The same gate as `/api/dev-login` keeps it out of production.

---

## File structure

| File | Responsibility |
|---|---|
| `server/admin_host.go` | `ADMIN_HOST` config, `onAdminHost`/`notOnAdminHost` middleware, security headers (`X-Robots-Tag: noindex`, CSP, `frame-ancestors 'none'`), origin check |
| `server/admin_session.go` | `admin_sessions` table, start/verify/dev/logout/me handlers, cookie, `adminSessionMiddleware` |
| `server/repository_personas.go` | `managed_personas` + `admin_persona_audit_logs` schema, persona and plan queries, audit insert |
| `server/admin_personas_handler.go` | `/api/admin/personas/*` routes |
| `server/admin_web.go`, `apps/admin/{index.html,app.css,app.js}` | Embedded dashboard (ported prototype) and page routes `/`, `/people`, `/sign-in` |
| `server/chat_services.go` | Extracted services shared by mobile handlers and admin routes |
| `server/persona_commands.go` | Subcommands of the server binary: `seed-personas` (local proof data) and `link-personas` (link existing accounts in production) |
| `server/router.go` | Unchanged; `server/admin_host.go` builds the admin engine and the hostname dispatcher used by `main.go` |
| `server/profile_handler.go` | Reject `DELETE /api/profile` for managed personas (R3) |
| `server/ops_metrics.go`, `server/analytics_handler.go` | Organic vs. seeded splits (R4) |
| `src/services/analytics.ts`, auth/profile mapping | Honour `analytics_opt_out` (R4) |

---

## Release 1 · Run personas from the browser

### Task R1.1: Schema, seed command and API contract

**Files:** Create `server/repository_personas.go`, `server/persona_commands.go`, `server/admin_api_contract_test.go`, and tests beside them. Modify `server/repository_schema.go` (register the migration) and `server/main.go` (dispatch subcommands).

**Interfaces (Produces):**
- Tables, created idempotently:
  - `managed_personas(persona_user_id INTEGER PRIMARY KEY, manager_user_id INTEGER NOT NULL, alias_index INTEGER UNIQUE, city_tag TEXT NOT NULL DEFAULT '', internal_note TEXT NOT NULL DEFAULT '', is_legacy_linked INTEGER NOT NULL DEFAULT 0, retired_at DATETIME, created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`, with no FKs.
  - `admin_persona_audit_logs(id, admin_user_id, persona_user_id, action TEXT, target_id INTEGER, created_at)`.
- `func (r *EventRepository) CreatePersona(ctx, managerID int64, baseEmail, city, note string) (*Persona, error)`: one transaction; `alias_index = COALESCE(MAX(alias_index),0)+1`; inserts `users(name=fallbackNameFromEmail(email), email, password='', profile_complete=0)`; password is a random UUID placeholder like `getOrCreateUserByEmail`; an alias whose email already belongs to a user is skipped and the next index is tried (bounded at 50 tries).
- `func (r *EventRepository) LinkLegacyPersona(ctx, managerID, userID int64, city string) error`
- `func (r *EventRepository) ManagedPersona(ctx, managerID, personaID int64) (*Persona, error)`: returns `ErrNotManaged` otherwise.
- `func (r *EventRepository) ListPersonas(ctx, managerID int64) ([]PersonaSummary, error)`: includes `plan_count`, `pending_requests`, `unread_messages` (unread computed as in `ListConversations` for each persona).
- `func (r *EventRepository) ListPersonaEvents(ctx, managerID int64, now time.Time) ([]PersonaEvent, error)`: upcoming plans only (`!isEventPast`).
- `func (r *EventRepository) PersonaWorkspace(ctx, managerID, eventID int64) (*Workspace, error)`
- `func (r *EventRepository) InsertAdminAudit(ctx, adminID, personaID int64, action string, targetID *int64) error`
- `func aliasEmail(base string, n int) string`
- JSON contract (golden tests):
  - `GET /api/admin/personas` → `{"personas":[{"id","name","email","city","note","legacy","ready","avatar_url","plan_count","pending_requests","unread_messages"}],"next_alias_email","base_email","cities":["Dublin","London","Austin"]}`
  - `POST /api/admin/personas {"city","note"}` → `201 {"persona":{…same fields…}}`
  - `GET /api/admin/personas/events` → `{"events":[{"id","title","starts_at","group_type","location_name","cover_url","host":{"id","name","avatar_url","city"},"pending_requests","unread_messages"}]}`
  - `GET /api/admin/personas/events/:id/workspace` → `{"event":{"id","title","starts_at","group_type","location_name","description","audience_line","cover_url","share_url"},"host":{…},"members":[{"id","name","avatar_url"}],"requests":[{"user":{"id","name","avatar_url"},"message","from_share","created_at"}],"conversations":[{"id","partner":{…}|null,"unread","messages":[{"id","sender_id","kind","body","created_at"}]}]}`
- `go run . seed-personas` (a subcommand, because `server` is `package main` and can't be imported by another command; refuses to run unless `DEV_LOGIN_ENABLED=1`; safe to run twice): creates the operator (bootstrap email), 3 personas (one not set up), 9 upcoming plans (Group and 1:1, covering every state the dashboard shows), 10 pending requests, 7 conversations with messages, all near `SEED_LAT`/`SEED_LNG` (default 12.97, 77.59). Seeds plans at least 24 hours ahead.
- `go run . link-personas -manager <email> [-city <city>] <userID>...`: calls `LinkLegacyPersona` for each id, prints one line per account, keeps the current city when `-city` is left out, exits non-zero if the manager is not an admin or an id doesn't exist. Works in production as `/app/server link-personas`.
- `cover_url` is a same-origin path (`/api/event-covers/{id}` or `/assets/covers/{file}`).

- [x] **Step 1:** Write `TestCreatePersonaAllocatesSequentialAliases` (two calls → `+weif1`, `+weif2`; second user has `profile_complete=0`) and `TestCreatePersonaConcurrent` (20 goroutines → 20 distinct `alias_index`, no error).
- [x] **Step 2:** Write `TestDeleteProfileStillWorksForPersonaUser` (delete the user through `DeleteUserAccount` → succeeds; the `managed_personas` row remains).
- [x] **Step 3:** Write the golden contract tests: build each response from seeded data and compare key sets to the contract above.
- [x] **Step 4:** Run `cd server && go test ./... -run 'Persona|Contract'`. Expected: FAIL (undefined).
- [x] **Step 5:** Implement the schema and repository functions above; `share_url` comes from the existing share-code helper used by `POST /api/events/:id/share`.
- [x] **Step 6:** Run the tests again. Expected: PASS. Run `go run . seed-personas` against a scratch DB and check the row counts it prints.
- [x] **Step 7:** Commit: `feat(server): managed personas schema, queries and seed`.

### Task R1.2: Admin host, sessions and routing

**Files:** Create `server/admin_host.go`, `server/admin_session.go`, `server/admin_session_test.go`. Modify `server/main.go`.

**Interfaces (Produces):**
- `func adminHostname() string` (from `ADMIN_HOST`) and `func isAdminHost(r *http.Request) bool`.
- `func setupAdminRouter(...) *gin.Engine` and `func hostDispatcher(public, admin http.Handler) http.Handler`; `main.go` serves the dispatcher on `PORT` (default 8080).
- Routes on the admin host only:
  - `POST /api/session/start {"email"}` → always `200 {"status":"sent"}`; sends a code only to `admin_users` emails, using the email sender but its own code table and its own per-address and total limits with the same values (1/minute, 5/hour, 10/day per address), so admin sign-in can never cancel an app sign-in code or use up the app's allowance. Only the per-IP limiter is shared with the app. The code is sent in the background and every other outcome (cap reached, send failure, not an admin) also answers `sent` and is only logged without the address, so neither the answer nor its timing reveals who is an admin. The per-minute, per-hour and per-IP limits apply to every address alike and answer 429.
  - `POST /api/session/verify {"email","code"}` → `200 {"user":{"id","name","email"}}` + cookie; otherwise `401 {"error":"Check the code and try again."}`. Never creates a user.
  - `POST /api/session/dev` (only with `DEV_LOGIN_ENABLED=1`).
  - `POST /api/session/logout` → 204 and revokes the session.
  - `GET /api/session` → `{"user"}` or 401.
- `func adminSessionMiddleware(repo) gin.HandlerFunc`: sets `adminUserID`; also re-checks `admin_users` on every request.
- `func requireAdminOrigin() gin.HandlerFunc`: for POST/PUT/DELETE.
- Table `admin_sessions(id, user_id, token_hash UNIQUE, created_at, expires_at, revoked_at)`.

- [x] **Step 1:** Write tests:
  - `TestAdminRoutesNotFoundOnPublicHost` (Host `api.example` → 404 for `/api/session` and `/api/admin/personas`).
  - `TestPublicRoutesNotFoundOnAdminHost` (`/api/events` → 404 on the admin host).
  - `TestAdminHostHasNoWildcardCORS` (no `Access-Control-Allow-Origin` header).
  - `TestSessionStartDoesNotRevealAdmins` (admin and non-admin both get 200 `sent`; only the admin gets an email through the fake sender).
  - `TestVerifyNonAdminCreatesNoUser`.
  - `TestSessionCookieAttributes` (name `__Host-weif_admin`, HttpOnly, Secure, SameSite=Strict, Path=/, Max-Age 43200).
  - `TestMutationRejectedWithoutAdminOrigin` (403).
  - `TestRemovedAdminLosesSession` (delete from `admin_users` → next request 401).
- [x] **Step 2:** Run `go test ./... -run 'Admin|Session'`. Expected: FAIL.
- [x] **Step 3:** Implement the separate admin engine and dispatcher. The admin engine uses the same request logger, recovery and Sentry middleware as the public one.
- [x] **Step 4:** Run the tests again. Expected: PASS. Run all of `go test ./...`. Expected: PASS (public routes unchanged).
- [x] **Step 5:** Commit: `feat(server): admin host routing and email-code admin sessions`.

### Task R1.3: Persona read and create API

**Files:** Create `server/admin_personas_handler.go`, `server/admin_personas_handler_test.go`.

**Interfaces:** Consumes R1.1 repository functions and R1.2 middleware. Produces the four R1 routes in the contract.

- [x] **Step 1:** Write tests:
  - `TestPersonaRoutesRequireSession` (401).
  - `TestPersonasListShape` (matches the contract; `next_alias_email` is `+weif{N+1}`).
  - `TestCreatePersonaWritesAudit` (one `create_persona` row).
  - `TestWorkspaceOfOtherOperatorsPlanIs404` (Review Focus 1).
  - `TestWorkspaceOmitsAgeAndGender` (no `age`/`gender` keys anywhere in the response).
  - `TestPublicEventsHideManagedPersonas` (`GET /api/events` and `/api/share/:code` responses contain no `managed`, `alias`, `persona` keys or `+weif` strings).
- [x] **Step 2:** Run them. Expected: FAIL.
- [x] **Step 3:** Implement the handlers. City is optional free text of at most 60 characters (see `docs/persona-dashboard.md`); longer or with control characters is 400.
- [x] **Step 4:** Run them. Expected: PASS.
- [x] **Step 5:** Commit: `feat(server): admin persona list, create and plan workspace API`.

### Task R1.4: Dashboard web app (read-only + Add person)

**Files:** Create `server/admin_web.go`, `apps/admin/index.html`, `app.css`, `app.js`, `server/admin_web_test.go`.

**Interfaces:** Consumes the R1.2 session routes and R1.3 data routes. Page routes `/`, `/people`, `/sign-in` serve `index.html`; `app.js` routes on `location.pathname`.

- Port the prototype's markup and CSS (`.ad-*`, container queries, the 1120 / 900 / 720 / 400 breakpoints) from `report/seed-persona-dashboard-plan.html` into `app.css`/`app.js`. Swap the sample data for `fetch` calls with `credentials: 'same-origin'`. Fonts come from the existing embedded Inter (`share_fonts.go`), served on the admin host as `/fonts/inter-{400,500,600}.woff2`.
- In R1, Accept, Decline, Report & block and the composer are hidden. A thin note shows "Replying from the dashboard is coming soon. Use the app for now." Hidden, not disabled, so R2 doesn't need a layout change.
- Poll `GET /api/admin/personas/events` every 15 s while the tab is visible (`document.visibilityState`), and the open workspace every 15 s. "Updated just now" shows the age of the last successful poll. After a failed poll it reads "Can't reach the server. Retrying…".
- Build the page with a small DOM helper: user text goes in through `textContent`, never `innerHTML`, and there are no inline `style="…"` attributes (the CSP blocks them; set `element.style` properties from JS where a value is computed, such as avatar colours). The CSP is `default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'`.
- [x] **Step 1:** Write `TestAdminPagesServeIndexWithCSP` (`/`, `/people` and `/sign-in` return 200 with the CSP and `X-Robots-Tag: noindex`; `/app.js` has the JS content type).
- [x] **Step 2:** Implement the pages, then run `go test ./... -run AdminPages`. Expected: PASS.
- [x] **Step 3:** Run the local stack with the seed. In Playwright at 1440 and 390 wide: sign in through `/api/session/dev`, open People, add a person, open a plan. Expected: no console errors; no element wider than the viewport (`document.documentElement.scrollWidth === innerWidth`).
- [x] **Step 4:** Commit: `feat(admin-web): dashboard read-only views and add person`.

### Task R1.5: Go live and prove it

- [x] **Step 1:** Proof run. Save each screenshot to `report/persona-dashboard-evidence/r1/`:
  - `01-sign-in.png`: sign-in page with the code step (web, 1440).
  - `02-people.png`: People table with seeded personas, one "Not set up" (1440).
  - `03-add-person.png` and `04-setup-steps.png`: Add person dialog, then "Account created" with the new `+weifN` email (1440).
  - `05-emulator-onboarding.png`: emulator signed in with that `+weifN` email (code from the server log, `EMAIL_LOGIN_DEV_LOG_CODES=1`), on the onboarding screen.
  - `06-emulator-plan-created.png`: the persona's new plan in the app.
  - `07-plan-appears.png`: the same plan in the dashboard sidebar within 15 s, with details and plan link (1440).
  - `08-requests-readonly.png` and `09-chat-readonly.png`: a seeded pending request and a chat (1440).
  - `10-phone-width.png`: the plan list at 390 wide.
- [x] **Step 2:** Add the R1 screenshots to the HTML plan's Proof section.
- [x] **Step 3:** PR, review, merge. After the Fly deploy: set `ADMIN_HOST` and `PERSONA_BASE_EMAIL` with `fly secrets set`; run `fly certs add admin.weifapp.com`; add the DNS record in the `weifapp.com` Cloudflare zone; grant `admin_users` to the operator; link the 5 legacy accounts with `/app/server link-personas` through `fly ssh console` (the image has no Go toolchain).
- [x] **Step 4:** Production smoke test: sign in at `https://admin.weifapp.com` with a real code; `curl https://<app>.fly.dev/api/admin/personas` → 404; `curl -I https://admin.weifapp.com/api/events` → 404. Screenshot `11-production.png`: the production sign-in page only, because this repository is public and the signed-in pages show real people. Checked on 2026-12-22: `/api/admin/personas` is 404 on `who-else-is-free-server.fly.dev` and 401 signed out on the admin host; `/api/events` is 404 on the admin host.

---

## Release 2 · Reply and decide

**Approved design (2026-12-22).** Accept and decline ship first, replies second, as two pull requests.

- *Approach:* the app's accept, decline and send move into `ChatServices`, used by the app and the dashboard, with today's behaviour pinned by tests first. Rejected: copying the logic (the two would drift) and having the dashboard call the app's API (it would need a login per persona).
- *Accepting from the dashboard leaves a group's unread messages unread.* The app marks the whole group chat read on accept; on the dashboard that would drop a plan from Waiting for you with messages nobody saw. The app is unchanged.
- *No confirmation* on Accept or Decline, like the app. After an answer, focus moves to the tab and the second click of a double-click is ignored, so nobody is answered by accident.
- *A closed 1:1 chat is a 404*, not a 403: the chat is deleted when its guest leaves. The dashboard shows "This chat is closed" for both.
- *Messages* are trimmed and limited to 2,000 characters. Unsent text is kept per chat until the page is reloaded.
- *Out of scope:* chatting once a plan has started. Plans leave the dashboard at their start time, as they leave Messages in the app.
- *Not decided here:* who attends when a real person is accepted into a seeded plan. The owner will settle this separately.

### Task R2.1: Extract approve, deny and send into services (behaviour pinned)

**Files:** Create `server/chat_services.go`, `server/chat_services_test.go`. Modify `server/chat_hub.go` (`approveJoin`, `denyJoin`, `(*ChatClient).handleSend`).

**Interfaces (Produces):**
- `func (s *ChatServices) ApproveJoin(ctx, actorID, eventID, userID int64, markGroupRead bool) (JoinRequestView, int64, error)`: everything `approveJoin` does after auth: `ApproveJoinRequest`, `ResolveJoinRequestNotifications`, `NotifyMembership` (requester, and the host for 1:1), `emitJoinRequestEvent`, the actor's read cursor, and the approval push.
- `func (s *ChatServices) DenyJoin(ctx, actorID, eventID, userID int64) (JoinRequestView, error)`
- `func (s *ChatServices) SendChatMessage(ctx, actorID, conversationID int64, body, tempID string) (*Message, error)`: membership check → `CreateMessage` → `UpdateReadState` → `emitChatMessage` → `sendPushForChatMessage`, exactly as `handleSend`.
- Errors: the repository's own (`ErrNotEventHost`, `ErrJoinRequestNotFound`, `ErrAlreadyConversationMember`, `ErrNotConversationMember`). The admin routes check for an ended plan themselves, because the app's routes don't.
- `ChatServices` holds `repo *EventRepository` and `hub *ChatHub`. Handlers and `ChatClient` call it.

- [x] **Step 1 (before moving code):** Write pinning tests against the current handlers using the hub/HTTP integration setup in `server/notification_ws_integration_test.go` and `server/api_integration_test.go`: `TestApproveJoinSideEffects` (records the membership frames, join-request event, push payload, notification resolution and read cursor), `TestDenyJoinSideEffects`, `TestHandleSendSideEffects`. Run them. Expected: PASS on the current code.
- [x] **Step 2:** Move the logic into `ChatServices`; handlers keep auth and request parsing only.
- [x] **Step 3:** Run `go test ./...`. Expected: all pinning tests and existing tests PASS unchanged.
- [x] **Step 4:** Commit: `refactor(server): extract approve, deny and send into chat services`.

### Task R2.2: Admin approve and deny

**Files:** Modify `server/admin_personas_handler.go` and its test.

**Interfaces:** `POST /api/admin/personas/events/:id/requests/:userId/approve` and `/deny` → `200 {"request":{"user_id","status"}}`. Errors: 404 (not managed), `409 {"code":"request_not_pending"}`, `410 {"code":"event_ended"}`.

- [x] **Step 1:** Write tests:
  - `TestAdminApproveActsAsHost` (the service is called with `actorID == event.UserID`; push sender payload is from the host; audit `approve`).
  - `TestAdminApproveAlreadyDecided409` (Review Focus 2: no push, no audit).
  - `TestAdminApproveEndedPlan410` (Review Focus 4).
  - `TestAdminApproveOtherOperator404`.
- [x] **Step 2:** Implement; run the tests. Expected: PASS.
- [x] **Step 3:** Commit: `feat(server): admin approve and deny as persona`.

### Task R2.3: Admin send and mark-read

**Interfaces:** `POST /api/admin/personas/conversations/:id/messages {"body"}` → `201 {"message":{…contract message…}}`; `POST /api/admin/personas/conversations/:id/read {"message_id"}` → 204 (**shipped in R1**: advances the persona's read state to the newest message the operator was shown; like the app's own chat read, it leaves inbox notifications alone, and as a read it writes no audit row). Body must be non-empty after trimming, the same rule as the socket path, and at most 2,000 characters.

- [x] **Step 1:** Write tests:
  - `TestAdminSendAsPersonaReachesMembers` (hub emits `message:new` from the persona; push goes to the other members, not the persona).
  - `TestAdminSendRemovedConversation403` (Review Focus 5).
  - `TestAdminSendEndedPlan410`.
- [x] **Step 2:** Implement; run the tests. Expected: PASS.
- [x] **Step 3:** Commit: `feat(server): admin chat send and read as persona`.

### Task R2.4: Turn on actions in the dashboard

- Show Accept, Decline and the composer. Optimistic toast ("Accepted Alex Murphy", "Declined …"), then refetch the workspace. On 409 or 410, show the server's state with the toast "Already handled in the app" or "This plan has ended".
- Sending clears the input and keeps focus. Enter sends. A failed send keeps the text and shows "Couldn't send. Try again."
- [x] **Step 1:** Playwright at 1440 and 390: accept, decline and send against the local stack. Expected: toasts, lists update, no console errors.
- [x] **Step 2:** Commit: `feat(admin-web): accept, decline and reply as persona`.

### Task R2.5: Proof and ship

Screenshots to `report/persona-dashboard-evidence/r2/`:
- `01-request-from-app.png`: emulator, signed in as a regular user, sends a join request to a persona's plan.
- `02-request-in-dashboard.png`: it appears under Waiting.
- `03-accepted.png`: dashboard after Accept.
- `04-app-approved.png`: emulator shows the approval (push or Event Details) from the persona.
- `05-reply-dashboard.png` and `06-reply-in-app.png`: a message sent from the dashboard shows in the app's thread as the persona.
- `07-reply-from-app.png` and `08-read-after-opening.png`: the user's reply appears in the dashboard within 15 s, and opening it clears the unread badge.
- `09-phone-reply.png` and `10-phone-requests.png`: a 1:1 reply and the requests at 390 wide.

All ten were taken on 2026-12-22 against a local server.

Then PR, merge and a production smoke test, with one real accept and reply on a test plan. Done: PRs #275 and #276 merged on 2026-12-22, and the owner confirmed a real accept and messages in production.

---

## Release 3 · Safety

> Replaced on 2026-12-23 by the detailed plan in `2026-12-23-persona-dashboard-r3-safety.md`. The outline below is kept for history.
>
> Built on 2026-12-23. The screenshots are in `report/persona-dashboard-evidence/r3/`, named as in the
> detailed plan. Still to do: merge, then the owner's check in production.

### Task R3.1: Extract remove, report-block and delete (behaviour pinned)

**Interfaces (Produces), in `server/chat_services.go` and `server/event_services.go`:**
- `func (s *ChatServices) RemoveMember(ctx, actorID, eventID, userID int64) error`
- `func (s *ChatServices) ReportAndBlock(ctx, actorID, eventID, userID int64, reason string) (*EventReport, error)`: accepted members follow today's `reportMember` path. **New:** a pending requester gets `DenyJoin`, then `insertReportWithSnapshot`, then `CreateMutualBlock(actor, user)`. The mobile `reportMember` handler keeps returning 400 for pending users (it passes `allowPending=false`).
- `func (s *EventServices) DeletePlan(ctx, actorID, eventID int64) error`: everything `deleteEvent` does after auth.

- [x] **Step 1:** Pinning tests on the current handlers: `TestReportMemberSideEffects` (block, report snapshot, membership removed across the host's plans, `removed` frames), `TestRemoveMemberSideEffects`, `TestDeleteEventSideEffects`. Expected: PASS before the move.
- [x] **Step 2:** Move the logic; add `TestReportAndBlockPendingRequester` (request denied, report row with snapshot, block between actor and user only; the user can still request plans from a *different* persona).
- [x] **Step 3:** Run `go test ./...`. Expected: PASS.
- [x] **Step 4:** Commit: `refactor(server): extract remove, report-block and delete services`.

### Task R3.2: Admin safety routes and persona deletion guard

**Interfaces:**
- `POST …/events/:id/users/:userId/remove` → 204.
- `POST …/events/:id/users/:userId/report-block {"reason"}` → 201. Empty reason → `400 {"error":"Add a reason to send this report."}`.
- `DELETE /api/admin/personas/events/:id` → 204.
- `DELETE /api/profile` for a managed persona → `409 {"code":"managed_persona","error":"This account is managed by the weif team and can't be deleted here."}`.

- [x] **Step 1:** Write tests:
  - `TestAdminReportBlockAuditAndScope` (audit `report_block`; no block rows for the operator's other personas).
  - `TestAdminDeletePlanNotifiesMembers`.
  - `TestAdminSafetyOtherOperator404`.
  - `TestDeleteProfileRejectedForPersona`.
  - `TestDeleteProfileUnchangedForRegularUser`.
- [x] **Step 2:** Implement; run the tests. Expected: PASS.
- [x] **Step 3:** Commit: `feat(server): admin remove, report-block, delete plan; guard persona deletion`.

### Task R3.3: Safety in the dashboard, proof, ship

- Enable the member menu (Remove from plan, Report & block), Report & block on requests, and Delete plan, using the prototype's dialog copy.
- Screenshots to `report/persona-dashboard-evidence/r3/`:
  - `01-report-dialog.png`
  - `02-reported-toast.png`
  - `03-app-blocked-user.png`: the emulator as the blocked user no longer sees that persona's plans in Discover.
  - `04-other-persona-visible.png`: the same user still sees another persona's plan.
  - `05-delete-plan.png`
  - `06-app-plan-cancelled.png`
  - `07-persona-delete-blocked.png`: the app's Delete account as a persona shows the error.
- PR, merge, production smoke test.

---

## Release 4 · Clean numbers and hardening

### Task R4.1: Organic vs. seeded metrics

- `ops_metrics.go`: split `pendingSafety` into `pending_safety_organic` and `pending_safety_seeded` (seeded = the reporter or the reported/subject user is in `managed_personas`).
- `analytics_handler.go` summary: exclude persona users from user counts and DAU/WAU/MAU; add `plans_seeded` and `plans_organic`, per city (persona `city_tag`).
- Tests: `TestOpsMetricsSplitsSeededSafety`, `TestAnalyticsSummaryExcludesPersonas` (including retired and deleted persona IDs).

### Task R4.2: Firebase opt-out for personas

- Server: the signed-in user's own profile response (`GET /api/profile` and the session issue payload) gains `analytics_opt_out: true` for managed personas. Test: `TestProfileAnalyticsOptOutOnlyForSelf` (never in other users' views).
- App: when true, call `setAnalyticsCollectionEnabled(false)` in `src/services/analytics.ts`, and turn it back on at sign-out. Jest test in `src/services/__tests__/analytics.test.ts`. Ships with the next store build. Until then, exclude the operator phone's app-instance IDs in GA4 (documented in `docs/persona-dashboard.md`).

### Task R4.3: Cloudflare Access and polish

- Optional Access: `CF_ACCESS_AUD` and `CF_ACCESS_TEAM_DOMAIN` env vars. When set, the admin host requires a valid `Cf-Access-Jwt-Assertion` (keys fetched from `https://{team}/cdn-cgi/access/certs` and cached). Test: `TestAccessJWTRequiredWhenConfigured`.
- Dashboard: tab title `(3) weif admin` with the number of plans waiting.
- Docs: `docs/persona-dashboard.md` (operator guide, env vars, DNS), plus `AGENTS.md`/`CLAUDE.md` one-liners for the admin host and services.
- Proof to `report/persona-dashboard-evidence/r4/`: metrics output before/after, the Access login screen, and the tab title.

---

## Self-review notes

- Every spec item maps to a task: account model (R1.1), admin host (R1.2), web sign-in (R1.2), routes (R1.3, R2.2, R2.3, R3.2), service extraction (R2.1, R3.1), pending-requester block (R3.1), persona read state (R2.3), push handling (the setup step in the UI, plus `upsertPushToken` reassigning tokens on the next sign-in), metrics and Firebase (R4.1, R4.2), seeded-plan policy (product decision, not code).
- "Support Inbox seeded flag" from the spec is covered as an ops-metrics split. There's no safety-report inbox UI to flag, because the Support Inbox lists `help_submissions` only.
- The live socket for all personas, unblock and retire UIs are deliberately deferred.
