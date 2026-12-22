# Persona Dashboard Release 3 (Safety) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the operator remove members, report and block people, and delete plans from `admin.weifapp.com`, and stop persona accounts being deleted from the app.

**Architecture:** The app's remove, report and delete code moves out of its HTTP handlers into `ChatServices`, with today's behaviour pinned by tests first. New admin routes call the same services with the persona as the actor. The dashboard gets menus and confirmation dialogs in one new file, `apps/admin/safety.js`.

**Tech Stack:** Go + Gin + SQLite (`server/`), plain HTML/CSS/ES modules (`apps/admin/`), Playwright and the `WEIF_API_36` emulator for proof.

**Spec:** `docs/superpowers/specs/2026-12-23-persona-dashboard-r3-safety-design.md`

This replaces the Release 3 section of `2026-12-22-persona-dashboard.md`. That plan's Global Constraints still apply.

## Global Constraints

- An account, plan or person the operator doesn't manage is a 404 and writes no audit row.
- Admin handlers never log emails, message text, intros or report reasons, and never return age or gender.
- Admin routes are registered on the admin engine only.
- The app's status codes and JSON for remove, report and delete don't change.
- File the report before removing anyone or declining their request; the snapshot reads live rows.
- A report reason is trimmed, required, and at most 2,000 characters (counted as runes) on the dashboard.
- Dashboard class names start with `wa-`, never `ad-`. No inline styles, no `innerHTML`.
- User-written text is only ever rendered as text.
- Run Go tests from `server/`; use Prettier on touched JS and CSS.

## Review Focus

1. **Accepted on a phone while the report dialog is open:** the person is now a member; they are still reported, blocked and removed. Test in Task 2.
2. **The person asked to join several of the host's plans, one already ended:** every upcoming request is declined; the ended plan sends no stale "declined" notification. Test in Task 2.
3. **Report submitted twice, or retried after a lost answer:** one report, one block, no second push; the retry says the person isn't in the plan. Test in Task 3.
4. **A reason of only spaces, or 2,000 emoji:** the first is refused with nothing saved, the second is accepted. Test in Task 3.
5. **Deleting a plan someone was reported in:** the report and saved intro stay. Test in Task 2.

## Pull requests

| PR                                         | Branch                               | Tasks   |
| ------------------------------------------ | ------------------------------------ | ------- |
| 1. Server groundwork                       | `feat/persona-dashboard-r3-services` | 1, 2    |
| 2. Dashboard routes and the deletion guard | `feat/persona-dashboard-r3-routes`   | 7, 3, 4 |
| 3. Dashboard screens and proof             | `feat/persona-dashboard-r3-ui`       | 5, 6    |

The branches are stacked, each on the one before. On 2026-12-23 the owner asked to open all three, then merge them together once everything is done. Merging deploys to production. PR 2 starts with Task 7, the fixes found while reviewing PR 1.

## File structure

| File                                                                   | Change                                                               |
| ---------------------------------------------------------------------- | -------------------------------------------------------------------- |
| `server/safety_services.go` (new)                                      | `RemoveMember`, `ReportAndBlock`, `DeletePlan` on `ChatServices`     |
| `server/safety_services_test.go` (new)                                 | Pinning tests and the new behaviour                                  |
| `server/chat_hub.go`, `server/handler.go`                              | Handlers keep auth, parsing and status codes only                    |
| `server/repository_chat.go`                                            | Block check on approve; list a person's pending requests to one host |
| `server/repository_report_retention.go`, `server/repository_schema.go` | `event_reports.subject_intro`                                        |
| `server/admin_persona_safety.go` (new) and its test                    | The three admin routes                                               |
| `server/admin_personas_handler.go`, `server/repository_personas.go`    | Route registration, audit names, `IsManagedPersona`                  |
| `server/profile_handler.go`                                            | The deletion guard                                                   |
| `apps/admin/safety.js` (new)                                           | Menus and confirmation dialogs                                       |
| `apps/admin/{app,plans,views}.js`, `app.css`, `index.html`             | Buttons, actions, styles, the `more` icon                            |
| `server/admin_web.go`, `server/admin_web_test.go`                      | Serve and check `safety.js`                                          |

---

### Task 1: Move remove, report and delete into services

No behaviour change in this task.

**Files:** Create `server/safety_services.go`, `server/safety_services_test.go`. Modify `server/chat_hub.go` (`removeMember`, `reportMember`), `server/handler.go` (`deleteEvent`).

**Interfaces:**

- Consumes: `chatActionsEnv`, `waitForPush`, `readFrame` from `server/chat_services_test.go`; `mustCreatePlan`, `mustRequestJoin`, `mustApproveJoin` from `server/repository_personas_test.go`.
- Produces:
  - `func (s *ChatServices) RemoveMember(ctx context.Context, actorID, eventID, userID int64) error`. Also covers leaving (`actorID == userID`), which uses `NotificationReasonMemberLeft` and sends no push. Returns `ErrNotEventHost` when the actor is neither the host nor the person, otherwise the repository's errors.
  - `func (s *ChatServices) ReportAndBlock(ctx context.Context, actorID, eventID, userID int64, reason string) (*EventReport, bool, error)`. The bool is "already reported", and then the report is nil. Task 2 adds a parameter.
  - `func (s *ChatServices) DeletePlan(ctx context.Context, actorID, eventID int64) error`. Returns `ErrEventNotFound` when the actor isn't the host.
  - `var ErrNotReportable = errors.New("person is not in the plan")`.

- [ ] **Step 1: Write pinning tests against the current handlers**, called over HTTP:
  - `TestRemoveMemberSideEffects` (Group and Single): 204; the guest's socket gets `conversation:membership` with `action == "removed"`; push `NotificationTypeMemberRemoved` to `token-noah@example.com` with `eventId`, `title`, `removedUserId`, `removedByUserId`; the guest's join request row is gone; a Single chat is deleted; a second call is 404.
  - `TestLeavePlanSendsNoRemovedPush`: the guest removes themselves; 204 and no `NotificationTypeMemberRemoved` push.
  - `TestReportMemberSideEffects`: Noah is in two of Ava's plans, and Ava is in one of Noah's. Expect 201 with `blocked: true` and `already_reported: false`; one `event_reports` row; two `user_blocks` rows; all three memberships gone; a `removed` frame per membership; no `NotificationTypeMemberRemoved` push.
  - `TestReportPendingMemberStays400InApp`: 400 `member is not in accepted state`, with no block and no report.
  - `TestDeleteEventSideEffects`: 200; the member gets a `removed` frame and one `NotificationTypeEventDeleted` push; the host gets none.
- [ ] **Step 2: Run them on the unchanged code.** Run: `go test ./... -run 'RemoveMember|LeavePlan|ReportMember|ReportPending|DeleteEvent'`. Expected: PASS. Fix the test, not the code, if one fails.
- [ ] **Step 3: Move the logic** into `safety_services.go`. Handlers map errors to today's codes and messages. Keep the order: block, report, then removals in both directions. `EventHandler`'s hub is optional, so `DeletePlan` keeps the nil check.
- [ ] **Step 4: Run everything.** Run: `go test ./...`. Expected: PASS with no existing test edited.
- [ ] **Step 5: Commit** `refactor(server): move remove, report and delete plan into services`

### Task 2: Save the intro, decline waiting requests, refuse blocked approvals

**Files:** Modify `server/safety_services.go`, `server/repository_chat.go`, `server/repository_report_retention.go`, `server/repository_schema.go`, `server/chat_hub.go`, `docs/safety-report-retention.md`. Test: `server/safety_services_test.go`, `server/event_report_retention_test.go`.

**Interfaces:**

- Consumes: Task 1's services; `DenyJoin` from `server/chat_services.go`.
- Produces:
  - `ReportAndBlock(ctx, actorID, eventID, userID int64, reason string, allowPending bool) (*EventReport, bool, error)`. The app passes `false`, the dashboard `true`.
  - `func (r *EventRepository) ListHostPendingRequestEventIDs(ctx context.Context, hostID, requesterID int64) ([]int64, error)`
  - `ApproveJoinRequest` returns the existing `ErrUsersBlocked` when either person blocked the other.
  - Column `event_reports.subject_intro TEXT`, nullable.

- [ ] **Step 1: Write the failing tests:**
  - `TestReportSavesIntro`: for a group member and for a pending requester, `subject_intro` equals their request message, and still does after `DeletePlan` and after `DeleteUserAccount` of the reported person (Review Focus 5).
  - `TestPlanReportHasNoIntro`: `subject_intro IS NULL`.
  - `TestSubjectIntroColumnIsAddedToExistingDatabase`: drop the column, run `Init` twice; no error, the column exists and old reports are kept.
  - `TestReportAndBlockPendingRequester`: the request is `denied`; one report; the pair is blocked; the requester gets `NotificationTypeJoinRequestDenied`; asking again returns `ErrUsersBlocked`; asking a different host works.
  - `TestReportDeclinesOtherRequests`: three pending requests to the host, one on an ended plan. Both upcoming ones are `denied` with one push each; the ended one gets no push (Review Focus 2). A pending request to another host is untouched. Run it with `allowPending` false for a member as well.
  - `TestReportAfterAcceptedElsewhere`: approve the request, then call with `allowPending` true; the person is blocked and no longer a member (Review Focus 1).
  - `TestApproveRefusedWhenBlocked` (Group and Single): 403 in the app; the request stays `pending`, nobody is added and no push goes out.
- [ ] **Step 2: Run them.** Run: `go test ./... -run 'Intro|ReportAndBlock|ReportDeclines|ReportAfter|ApproveRefused'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Schema: add the column to `createTableEventReports`, and with `ALTER TABLE` when `tableHasColumn` says it's missing, straight after `ensureRetainedEventReportsSchema`.
  - `insertReportWithSnapshot` fills it from the subject's newest `conversation_join_requests` row for that plan, in the same transaction.
  - `ReportAndBlock` order: check the person is a member, or pending when allowed (else `ErrNotReportable`); block; report; decline pending requests; remove memberships. List the memberships last, so an acceptance that slipped in is removed too.
  - Skip requests on plans where `isEventPast` is true. Log other decline failures with ids only and carry on, as the membership loop does.
  - An error after the block is saved wraps `errDecisionSaved`. Reword that error to "the action was saved, but a later step failed".
  - `approveJoin` in `chat_hub.go` maps `ErrUsersBlocked` to 403 `interaction blocked between users`, as `requestJoin` does.
- [ ] **Step 4: Run everything.** Run: `go test ./...`. Expected: PASS.
- [ ] **Step 5: Update `docs/safety-report-retention.md`:** add `subject_intro` to "What is kept" (same 12 months). Don't change the privacy policy, in the app or elsewhere: the owner decided this on 2026-12-23.
- [ ] **Step 6: Commit** `feat(server): keep the intro in reports and close a blocked person's requests`, then open PR 1.

### Task 3: Dashboard routes

**Files:** Create `server/admin_persona_safety.go`, `server/admin_persona_safety_test.go`. Modify `server/admin_personas_handler.go` (`RegisterRoutes`), `server/repository_personas.go` (audit names), `server/admin_persona_actions.go` (`decide`), `server/admin_api_contract_test.go`.

**Interfaces:**

- Consumes: `PersonaPlan`, `actionContext`, `failEnded`, `h.audit`, `h.fail`, and Task 2's `ReportAndBlock`.
- Produces, under `/api/admin/personas`:

| Route                                                           | Success                                        | Audit action, target        |
| --------------------------------------------------------------- | ---------------------------------------------- | --------------------------- |
| `POST /events/:id/users/:userId/remove`                         | 204                                            | `remove_member`, the person |
| `POST /events/:id/users/:userId/report-block` with `{"reason"}` | 201 `{"blocked":true,"already_reported":bool}` | `report_block`, the person  |
| `DELETE /events/:id`                                            | 204                                            | `delete_plan`, the plan     |

| Case                                    | Answer                                                                   |
| --------------------------------------- | ------------------------------------------------------------------------ |
| Not managed, or a bad id                | 404                                                                      |
| Plan has started                        | 410 `event_ended`                                                        |
| Not in the plan, or the host themselves | 409 `not_member`, "This person isn’t in the plan any more."              |
| Empty reason                            | 400 "Add a reason to send this report."                                  |
| Reason too long                         | 400 "Keep the reason to 2000 characters or fewer."                       |
| Accepting a blocked person (`/approve`) | 409 `blocked`, "You blocked this person. Decline their request instead." |

- [ ] **Step 1: Write the failing tests**, using `newPersonaActionsEnv`:
  - `TestAdminRemoveMember`: 204, membership gone, push to `member-phone`, one audit row; a second call is 409 `not_member` and passes `expectNothingHappened`.
  - `TestAdminReportBlock` for a member and for a pending requester: 201 and contract shape; blocked with this persona only, and a second persona of the same operator has no `user_blocks` row; one audit row; a second call is 409 `not_member` with still one report and no push (Review Focus 3).
  - `TestAdminReportReasonLimits`: `"   "` is 400 with no block, report or audit row; 2,000 emoji is 201; 2,001 is 400 (Review Focus 4).
  - `TestAdminDeletePlan`: 204; push `NotificationTypeEventDeleted` to the member and none to `persona-phone`; the workspace is 404; one audit row.
  - `TestAdminSafetyRefusals`: for all three routes, another operator's plan and an unknown plan are 404, an ended plan is 410, a missing `Origin` is 403, no session is 401; each passes `expectNothingHappened`.
  - `TestAdminApproveBlocked409`.
  - `TestAdminSafetyLogsNoReason`: capture the log during a report; the reason isn't in it.
- [ ] **Step 2: Run them.** Run: `go test ./... -run TestAdmin`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Limit the body as `send` does. Write the audit row on success or `errDecisionSaved`, like `decide`.
- [ ] **Step 4: Run everything.** Run: `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): remove, report and delete plan from the dashboard`

### Task 4: Protect persona accounts from deletion

**Files:** Modify `server/profile_handler.go`, `server/repository_personas.go`. Test: `server/admin_persona_safety_test.go`.

**Interfaces:** Produces `func (r *EventRepository) IsManagedPersona(ctx context.Context, userID int64) (bool, error)`, true for a `managed_personas` row with `retired_at IS NULL`.

- [ ] **Step 1: Write the failing tests:**
  - `TestDeleteProfileRejectedForPersona`, for a created persona and one linked with `LinkLegacyPersona`: `DELETE /api/profile` is 409 with `{"code":"managed_persona","error":"This account is managed by the weif team and can't be deleted here."}`; the user and their plans remain.
  - `TestDeleteProfileUnchangedForRegularUser`: 200 and the user is gone.
- [ ] **Step 2: Run them.** Run: `go test ./... -run TestDeleteProfile`. Expected: the first FAILS.
- [ ] **Step 3: Implement the check in `DeleteProfile`**, before `DeleteUserAccount`. If the check itself fails, answer 500 and delete nothing. `DeleteUserAccount` stays as it is.
- [ ] **Step 4: Run everything.** Run: `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): refuse to delete managed persona accounts`, then open PR 2.

### Task 5: Dashboard buttons and dialogs

**Files:** Create `apps/admin/safety.js`. Modify `apps/admin/app.js`, `plans.js`, `views.js`, `app.css`, `index.html`, `server/admin_web.go`, `server/admin_web_test.go`.

**Interfaces:**

- Consumes: Task 3's routes; `openDialog`, `closeDialog`, `reloadPlan`, `toast`, `copyLink` in `app.js`; `h`, `icon`, `button`, `firstName`, `nameOf`.
- Produces: `safety.js` exports `SAFETY_DIALOGS`, with keys `planMenu`, `memberMenu`, `removeMember`, `report`, `deletePlan`. `views.js` spreads it into `DIALOGS`. Each dialog keeps its own `{ type, event, host, user?, pending?, busy, error }`, so a refresh behind it can't change who it is about.

To avoid an import cycle, move `dialogTitle` from `views.js` to `parts.js`.

**Where the buttons go:**

- Request card: a quiet `Report & block` after Decline.
- Going list: a `more` icon button on every member except the host, labelled `Options for {name}`.
- Plan header: a `more` icon button labelled `Plan options`, once the workspace has loaded.

**Copy:**

| Dialog             | Title                  | Text                                                                                                                               | Buttons                                                |
| ------------------ | ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------ |
| Plan menu          | {plan title}           |                                                                                                                                    | Copy plan link (when there is one) · Delete plan (red) |
| Member menu        | {name}                 |                                                                                                                                    | Remove from plan · Report & block                      |
| Remove             | Remove {name}?         | They leave this plan and its chat. They can still ask to join {host}’s plans.                                                      | Cancel · Remove ("Removing…")                          |
| Report a member    | Report & block {name}? | They’re removed from all of {host}’s plans and can’t join them again. Your other people aren’t affected. You can’t undo this here. | Cancel · Report & block ("Sending…")                   |
| Report a requester | Report & block {name}? | Their requests to {host} are declined and they can’t ask again. Your other people aren’t affected. You can’t undo this here.       | the same                                               |
| Delete             | Delete this plan?      | Everyone who joined is told it was deleted, and its chat closes. This can’t be undone.                                             | Cancel · Delete plan ("Deleting…")                     |

{host} is a first name. The reason box is a `textarea` labelled "What happened?". Toasts: `Removed {name}`, `Reported and blocked {name}`, `Deleted {plan title}`.

- [ ] **Step 1: Add `/safety.js`** to the script list in `admin_web.go`, and `safety.js` to the lists in `TestAdminPagesAvoidInlineAndHTMLSinks` and `TestAdminPagesAvoidAdBlockerNames`. Add `TestAdminPagesReasonLimitMatchesServer`, modelled on the note-limit test: `REASON_MAX_LENGTH = 2000;` in `safety.js`, counted with `[...reason].length` in `app.js`.
- [ ] **Step 2: Run it.** Run: `go test ./... -run TestAdminPages`. Expected: FAIL (`safety.js` doesn't exist).
- [ ] **Step 3: Build the buttons, dialogs and actions.** Behaviour the copy doesn't settle:
  - While busy, the dialog can't be closed or sent twice, like Add person.
  - Success, 404, 409 or 410 closes the dialog, shows a toast and reloads the plan. For 404: "This plan isn’t available". For 410: "This plan has ended". For 409: the server's message.
  - Any other failure keeps the dialog and the typed reason, and reloads the plan behind it. No answer at all shows "No answer from the server. Check the plan before trying again."; otherwise "That didn’t work. Try again."
  - After deleting, forget the plan's drafts and its `{ plan: id }` history state, then reload. A desktop opens the next plan as `openFirst` does; a phone returns to the list.
  - `decide` shows the server's message for a 409 with code `blocked`. `ApiError` gains a `code`.
  - Focus returns to the button that opened the dialog, or to the selected tab when that button is gone.
- [ ] **Step 4: Check.** Run: `go test ./... -run TestAdminPages` and `npx prettier --check ../apps/admin`. Expected: PASS.
- [ ] **Step 5: Try it with Playwright** at 1440 and 390 wide against a `seed-personas` server (see `docs/persona-dashboard.md`):
  - Each action works for a group and a 1:1 plan, with no console errors and nothing cut off.
  - A double-click sends one request. A reason typed across a 15-second refresh survives.
  - Escape, the backdrop and the keyboard work. The long seeded name wraps.
  - With the network off, the dialog and the reason stay.
- [ ] **Step 6: Commit** `feat(admin): remove, report and delete from the dashboard`

### Task 6: Proof, docs and release

**Files:** Create `report/persona-dashboard-evidence/r3/*.png`. Modify `docs/persona-dashboard.md`, `CLAUDE.md`, `AGENTS.md`, `report/seed-persona-dashboard-plan.html`, `docs/superpowers/plans/2026-12-22-persona-dashboard.md`.

- [ ] **Step 1: Take the screenshots** against a local server and the emulator:
  1. `01-report-dialog.png`: the reason box filled in.
  2. `02-reported.png`: the toast, with the request gone.
  3. `03-app-blocked-user.png`: the blocked person's Discover without that persona's plans.
  4. `04-other-persona-visible.png`: the same person still sees another persona's plan.
  5. `05-remove-member.png`: the member menu and the plan after removal.
  6. `06-delete-plan.png`: the confirmation.
  7. `07-app-plan-deleted.png`: the member's notification in the app.
  8. `08-persona-delete-refused.png`: the app's error, with the persona still able to sign in.
  9. `09-phone-report.png`: the report dialog at 390 wide.
- [ ] **Step 2: Update the docs.** `docs/persona-dashboard.md` gets a "Keeping plans safe" section (the three actions, block scope, no undo, the deletion guard) and loses the line saying these happen in the app. `CLAUDE.md` and `AGENTS.md` add remove, report and delete to the persona dashboard bullet, and `subject_intro` to the safety-report bullet. Tick Release 3 in the main plan and in the HTML plan's Proof section.
- [ ] **Step 3: Full check.** Run: `cd server && go vet ./... && go test ./...`. Expected: PASS.
- [ ] **Step 4: Open PR 3.** After the owner merges it, they test in production with their own test account: report a pending request, remove a member, delete a test plan. A test block stays in place, so don't use an account that needs to meet that persona again.

### Task 7: Fixes found while reviewing PR 1

Built before Task 3, on the PR 2 branch.

**Files:** Modify `server/chat_hub.go`, `server/chat_services.go`, `server/safety_services.go`, `server/repository_chat.go`. Test: `server/safety_services_test.go`, `server/chat_services_test.go`, `server/event_report_retention_test.go`, and a hub test in `server/chat_hub_test.go` (create it if it doesn't exist).

**Interfaces:**

- Produces: `func (h *ChatHub) emitJoinRequestEvent(hostID, conversationID int64, action string, view JoinRequestView)`, which reaches the host's sockets only. The frame's JSON is unchanged.

- [ ] **Step 1: Write the failing tests:**
  - `TestJoinRequestFramesReachOnlyTheHost`: for `created`, `approved` and `denied` on a Group plan, the host's socket gets `conversation:join_request` and another member's socket gets none. For `denied` on a Single plan with an accepted guest, the guest gets none.
  - `TestHubAppliesMembershipBeforeBroadcast`: an "added" update queued before a broadcast to that conversation is always applied first, so the new member gets the message. Repeat it at least 200 times, with no sleeps; it must fail reliably on the old hub.
  - `TestReportFinishesAfterCallerDisconnects`: cancel the caller's context right after the block and report are saved; the declines and removals in every plan still happen.
  - `TestApproveChecksBlockInsideTransaction` (Group and Single): a block saved after the first check but before the approval commits still stops it. If this can't be forced without a hook in production code, don't add a hook; say so in the report and rely on `TestApproveRefusedWhenBlocked`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Join request frames go through the hub's per-user path, not the conversation broadcast. Keep today's rule on when a frame is sent.
  - In `ChatHub.Run`, before handling a broadcast, apply every membership update already waiting in the channel, without blocking.
  - In `ReportAndBlock`, once the block is saved, continue on `context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)`. Remove the reported plan last, so a retry is still possible if something fails.
  - Move the block check into both approval transactions, reading through `tx`. Keep it in one place per path.
- [ ] **Step 4: Fill the two test gaps:** assert `coverKey` on the removed push and `coverKey` and `coverUrl` on the deleted push; assert `subject_intro IS NULL` on the rows in `TestEventReportsRebuildMigratesLegacyRows`.
- [ ] **Step 5: Run everything**, plus `TestApproveJoinSideEffects` 100 times. Expected: PASS every time.
- [ ] **Step 6: Commit** `fix(server): keep join requests private to the host and finish interrupted reports`
