# Shareable plan links (server)

Product plan: `report/share-plan-links.html`. This page covers the Go server half.

Links look like `https://weifapp.com/p/{code}/{slug}`. `code` is 8 random base62 characters
(`crypto/rand`) stored in `events.share_code` (unique among non-NULL values) and assigned the
first time anyone shares the plan. The slug is cosmetic and ignored when resolving, so renaming
a plan never breaks a link. Deleting a plan deletes its code with it.

## Routes

| Route                                         | Auth    | What it does                                                                                                                                                                                                                                                                      |
| --------------------------------------------- | ------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `POST /api/events/:id/share`                  | public  | Idempotently assigns a code; `200 {"code","url"}`, `404 {"code":"event_not_found"}`, or `404 {"code":"event_ended"}` for an ended plan (only upcoming plans get new codes, so past plans cannot be listed by ID; existing links keep working). Rate limited to 60/min per client IP (`429 {"code":"rate_limited"}`).                                                                                                                        |
| `GET /api/share/:code`                        | public  | `200 {"code","url","state":"live"\|"ended","event":{...}}`. `event` is one item of `GET /api/events` plus `host_first_name` and `host_avatar_url` (short remote URL or empty). Unknown code or deleted plan: `404 {"code":"share_unavailable"}`. Never members, requests or chat. |
| `POST /api/events/:id/chat/requests`          | session | Optional `"source"`; only `"share"` is stored (`conversation_join_requests.source`), anything else is NULL.                                                                                                                                                                       |
| `GET /p/:code`, `GET /p/:code/:slug`          | public  | Server-rendered page (live, ended, unavailable with 404). Open Graph tags, Smart App Banner, platform-aware "Request to join".                                                                                                                                                    |
| `GET /p/:code/card.png`                       | public  | 1200x630 preview image, cached in `/data/share-cards` (`server/.data/share-cards` locally, `SHARE_CARDS_DIR` overrides). Falls back to the gradient when the cover file is missing.                                                                                               |
| `GET /p/:code/cover`                          | public  | The plan's cover (uploaded photo or catalog cover) for the page, so the Worker only forwards `/p/*`.                                                                                                                                                                              |
| `GET /p/:code/get?platform=ios\|android`      | public  | Counts a store tap, then 302s to the App Store, or Play with `referrer=plan%3D{code}`.                                                                                                                                                                                            |
| `GET /.well-known/apple-app-site-association` | public  | applinks for `{APPLE_TEAM_ID}.com.whoelseisfree.app`, `/p/*`. 404 without `APPLE_TEAM_ID`.                                                                                                                                                                                        |
| `GET /.well-known/assetlinks.json`            | public  | `com.whoelseisfree.app` with `ANDROID_CERT_SHA256`. 404 without a valid fingerprint.                                                                                                                                                                                              |

The weifapp.com Cloudflare Worker must forward `/p/*` and `/.well-known/*` to the Fly server.

The page shows the plan the way the app does: date and time come from the host-entered
`event_date`/`time` (the host's wall clock, no timezone conversion), the full address, and the
Event Details audience line (`formatEventDetailAudienceLine`). A restricted audience also gets a
plain statement such as "This plan is for women aged 20–35". `og:description` uses the event-card
meta line (`formatEventCardMetaLine`). The card's `?v=` is a hash of everything drawn on it (events
have no `updated_at`), so editing a plan changes the image URL and new shares get a new card.

The button target depends on the user agent: iOS goes to `/p/:code/get?platform=ios` (never a
same-site link the app could claim; the Smart App Banner handles "Open"), Android uses an
`intent://` URL that opens the app if installed and otherwise falls back to the Play redirect,
and desktop shows both store buttons.

On iOS the button also copies the canonical `https://weifapp.com/p/{code}` link to the clipboard,
as both `text/uri-list` and `text/plain` (the app checks `UIPasteboard.hasURLs`, which a plain-text
copy does not satisfy), inside the click handler with errors swallowed and navigation never
waiting, so the app can offer the plan on its first launch after install. Android does not copy:
the Play install referrer carries the code.

iOS has no install referrer, so the page copies the plan URL to the clipboard when the App Store
button is tapped. On the first launch after install (iOS 16+), Discover asks
`Clipboard.hasUrlAsync()` (no paste alert, contents not read) and, if a URL is there and no plan link
opened the app, shows a "Open the plan you were looking at?" sheet with the system Paste button
(`ClipboardPasteButton`). A pasted weif plan link opens like a universal link and is counted as
`plan_link_open` with `via: "clipboard"`; anything else is ignored. The check runs once per install.

## Counting

`share_link_events(code, kind, platform, created_at)` with `kind` in `page_view`/`store_click`.
No IP, user agent or user id is stored. Link-preview crawlers (WhatsApp, Facebook, bots) are not
counted as page views. `GET /api/admin/analytics/summary` reports `shares.page_views`,
`shares.store_clicks`, `shares.store_clicks_by_platform` and `shares.join_requests_from_share`.

## Environment

All optional. Set them on Fly with `fly secrets set NAME=value -a who-else-is-free-server`
(none is secret, but this keeps them out of the public repo's `fly.toml` until the values are final).

| Variable              | Default               | Used for                                                                                                          |
| --------------------- | --------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `PUBLIC_WEB_BASE_URL` | `https://weifapp.com` | Share URLs, `og:url`/`og:image`, Android intent host.                                                             |
| `APP_STORE_ID`        | unset                 | Numeric App Store id: Smart App Banner and iOS store redirect. Unset: no banner, iOS buttons go to the website.   |
| `APPLE_TEAM_ID`       | unset                 | 10-character team id for the AASA file. Unset: 404.                                                               |
| `ANDROID_CERT_SHA256` | unset                 | Comma-separated SHA-256 signing-cert fingerprints (`AB:CD:...`), Play app signing key and upload key. Unset: 404. |
| `SHARE_CARDS_DIR`     | `/data/share-cards`   | Card cache directory (tests).                                                                                     |

Fonts: Inter Bold and Medium are embedded from `server/share_assets/` under the SIL Open Font
License (`server/share_assets/OFL.txt`).
