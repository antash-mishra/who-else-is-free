# Persona dashboard Release 3: safety (design)

Approved by the owner on 2026-12-23. Builds on `docs/superpowers/plans/2026-12-22-persona-dashboard.md`
(Release 3) and `report/seed-persona-dashboard-plan.html` (section 5, dialogs).

## Why

Sumit runs several personas from `admin.weifapp.com`. Today, dealing with a bad member or a plan that
can't go ahead means signing in as that persona on a phone. Release 3 moves this to the dashboard, and
stops a persona account being deleted from the app by mistake.

## What the operator can do

- **Remove from plan:** a member leaves the plan and its chat, and gets the app's usual notification.
- **Report & block:** for a member, or for someone whose request is still waiting. Needs a reason.
- **Delete plan:** members get the app's usual notification and the chat closes.

All three ask for confirmation and have no undo. They act as the plan's host and write an audit row.

## Rules

1. A block is between that persona and that person only. The operator's other personas are unaffected.
2. Every member report also keeps the person's intro, from the app too. Today only chat messages are
   kept, so what a requester wrote would be lost.
3. Report & block declines all the person's waiting requests to that host's upcoming plans, and nobody
   can accept a request between two blocked people. This also applies to hosts using the app.
4. A blocked requester gets the normal "declined" notification. Nothing mentions the report.
5. In the app, only accepted members can be reported, as today.
6. Deleting a persona's account from the app is refused by the server. The app shows its generic
   "Couldn't delete account. Please try again." until a later app update.
7. Plans that have started aren't on the dashboard, so none of this works on them there.

## Approaches

- **Chosen: shared services.** Move the app's remove, report and delete code into `ChatServices`, used
  by the app and the dashboard, with today's behaviour pinned by tests first. Same as Release 2.
- _Copy the logic into the dashboard:_ faster, but the two would drift apart.
- _Call the app's API from the dashboard:_ needs a login per persona.

## Not in this release

Any privacy policy change (the owner's decision), unblocking (a mistaken block needs a manual fix), a screen for reading reports, reporting a pending
requester from the app, new app wording for rule 6, and separate metrics (Release 4).
