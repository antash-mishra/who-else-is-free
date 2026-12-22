# Persona dashboard (`admin.weifapp.com`)

One operator runs several seed accounts ("personas") from one web page: adding accounts, answering
join requests, chatting as each persona, removing or reporting people and deleting plans. Plan and
later releases:
`docs/superpowers/plans/2026-12-22-persona-dashboard.md`.

## What Waiting for you means

- A plan waits for you while it has a join request nobody answered or a message its persona hasn't
  read. Its icons say which: a person for a request, a speech bubble for messages. The number next to
  Plans counts these plans; everything else is under Up to date.
- Opening the chat marks it read for the persona, as in the app; in a 1:1 plan each chat counts
  separately. Messages below the part you scrolled to stay unread. Once
  everything is read and answered, the plan moves to Up to date and stays open. A chat the page opened by itself
  counts as read only once you click the plan or one of its tabs.
- A join request waits until it is accepted or declined, here or in the app. Accepting someone here
  leaves a group's unread messages unread; the app marks them read.
- The page on screen refreshes every 15 seconds while the browser tab is visible, and at once on return.
- The browser tab shows the same number, like `(3) Plans · weif admin`. A hidden tab checks for it about
  once a minute.

## Answering as a persona

- Accept, Decline and messages act as the plan's host. The people involved get exactly what the app
  sends them, because both use `server/chat_services.go`. There is no undo, as in the app.
- If a request was already answered in the app, the dashboard says so and refreshes.
- Enter sends, Shift+Enter starts a new line. A message can have 2,000 characters. Unsent text stays
  with its chat until the page is reloaded.
- A plan leaves the dashboard when it starts, and its chat closes with it.
- Every answer and message writes a row to `admin_persona_audit_logs` (`approve_request`,
  `deny_request`, `send_message`) with ids only, never the text.

## Keeping plans safe

- **Remove from plan**, in the menu next to a member: they leave the plan and its chat and get the app's
  usual notification. They can ask to join again.
- **Report & block**, in the same menu and on a waiting request: needs a reason of up to 2,000
  characters, which is saved with the report. Their waiting requests to that persona's upcoming plans
  are declined, and they are taken out of all its plans. A declined request sends the usual
  "no longer available to you" notification; a member who is taken out gets none. Nothing they receive
  mentions the report.
- **Delete plan**, in the plan's own menu: members get the app's usual notification and the chat closes.
- A block is between that persona and that person only: neither sees the other's plans, and neither can
  join them. The operator's other personas are unaffected.
- All three ask first and have no undo. There is no unblock button, here or in the app, so a mistaken
  block needs a manual fix.
- They act as the plan's host through `server/safety_services.go`, which the app uses too, and stop
  working once the plan starts. Each writes an audit row (`remove_member`, `report_block`,
  `delete_plan`) with ids only, never the reason.
- A persona's account can't be deleted from the app: the server answers 409 `managed_persona`. Until the
  next app release the app shows its generic "Couldn't delete account. Please try again."

## How it is served

The Go server picks a separate Gin engine by hostname (`server/admin_host.go`). `ADMIN_HOST` unset
means the dashboard is off. The admin host serves only its pages, `/api/session*`,
`/api/admin/personas*`, `/assets/covers/*` and `/api/event-covers/:id`; every other path is 404
there, and the persona and session routes are 404 on the public hosts. The page is plain HTML, CSS and JS in
`apps/admin/`, embedded in the binary, with no build step.

Sign-in is an emailed 6-digit code for accounts in `admin_users`. The session is an HttpOnly,
Secure, SameSite=Strict cookie valid for 12 hours, and changes also need a matching `Origin`.

## Cities

A persona's city is optional free text: trimmed, inner whitespace collapsed, at most 60
characters, no control characters. If one of the operator's active personas already uses the
same city (ignoring case), that spelling is stored. Add person offers the cities in use as
buttons; there is no city filter.

## Environment

| Name                     | Meaning                                                                                                                                                |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `ADMIN_HOST`             | Hostname of the dashboard, e.g. `admin.weifapp.com`, with an optional port. Unset, or a value with a scheme or path (logged at startup), turns it off. |
| `PERSONA_BASE_EMAIL`     | Inbox behind the `+weifN` addresses. Unset disables Add person.                                                                                        |
| `ADMIN_BOOTSTRAP_EMAILS` | Existing: grants initial admins.                                                                                                                       |
| `ADMIN_COOKIE_INSECURE`  | Local only: `1` allows http, and only when `ADMIN_HOST` is `localhost` or `*.localhost`.                                                               |

Changing `PERSONA_BASE_EMAIL` affects new people only: existing accounts keep their address, and their
sign-in codes keep going to the old inbox. A person belongs to the admin who added or linked them and
can't be moved to another admin yet, so add and link people as the admin who will run them.

Never set `DEV_LOGIN_ENABLED`, `EMAIL_LOGIN_DEV_LOG_CODES` or `ADMIN_COOKIE_INSECURE` in production.

## Commands

Both are subcommands of the server binary, because the production image has no Go toolchain.

- `link-personas -manager <email> [-city <city>] <userID>...` puts existing accounts under an operator.
  `-city` sets their city; without it, an account that is already linked keeps its own.
- `seed-personas` fills a local database with sample personas. It refuses to run unless
  `DEV_LOGIN_ENABLED=1`. `SEED_LAT`/`SEED_LNG` place the plans.

## Try it locally

Use a scratch folder so no real database is touched:

```sh
cd server && mkdir -p /tmp/weif-admin && go build -o /tmp/weif-admin/weif-server .
ln -sfn "$PWD/assets" /tmp/weif-admin/assets
ln -sfn "$PWD/covers_catalog.json" /tmp/weif-admin/covers_catalog.json
cd /tmp/weif-admin
export PORT=8085 ADMIN_HOST=admin.localhost ADMIN_COOKIE_INSECURE=1 DEV_LOGIN_ENABLED=1 \
  EMAIL_LOGIN_DEV_LOG_CODES=1 ADMIN_BOOTSTRAP_EMAILS=operator@example.com \
  PERSONA_BASE_EMAIL=operator@example.com
./weif-server seed-personas && ./weif-server
```

Open `http://admin.localhost:8085`, sign in as `operator@example.com` and take the code from the
server log. Screenshots of each release are in `report/persona-dashboard-evidence/`.
