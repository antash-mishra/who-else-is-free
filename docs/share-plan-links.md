# Shareable plan links (server)

Product plan: `report/share-plan-links.html`. This page covers the Go server half.

Links look like `https://weifapp.com/p/{code}`, short enough to stay on one line in a chat. `code` is 8 random base62 characters
(`crypto/rand`) stored in `events.share_code` (unique among non-NULL values) and assigned the
first time anyone shares the plan. Links shared before December 2026 carry a title slug after the
code (`/p/{code}/{slug}`); it is ignored when resolving, so those links keep working. Deleting a plan deletes its code with it.

## Routes

| Route                                         | Auth    | What it does                                                                                                                                                                                                                                                                                                         |
| --------------------------------------------- | ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `POST /api/events/:id/share`                  | public  | Idempotently assigns a code; `200 {"code","url"}`, `404 {"code":"event_not_found"}`, or `404 {"code":"event_ended"}` for an ended plan (only upcoming plans get new codes, so past plans cannot be listed by ID; existing links keep working). Rate limited to 60/min per client IP (`429 {"code":"rate_limited"}`). |
| `GET /api/share/:code`                        | public  | `200 {"code","url","state":"live"\|"ended","event":{...}}`. `event` is one item of `GET /api/events` plus `host_first_name` and `host_avatar_url` (short remote URL or empty). Unknown code or deleted plan: `404 {"code":"share_unavailable"}`. Never members, requests or chat.                                    |
| `POST /api/events/:id/chat/requests`          | session | Optional `"source"`; only `"share"` is stored (`conversation_join_requests.source`), anything else is NULL.                                                                                                                                                                                                          |
| `GET /p/:code`, `GET /p/:code/:slug`          | public  | Server-rendered page (live, ended, unavailable with 404). Open Graph tags, Smart App Banner, platform-aware "Request to join".                                                                                                                                                                                       |
| `GET /p/:code/card.jpg`                       | public  | 1200x630 JPEG preview image (quality 80, about 40-120 KB), cached in `/data/share-cards` (`server/.data/share-cards` locally, `SHARE_CARDS_DIR` overrides). `card.png` serves the same JPEG so links shared before the switch keep their preview. Falls back to the gradient when the cover file is missing.         |
| `GET /p/:code/cover`                          | public  | The plan's cover (uploaded photo or catalog cover) for the page, so the Worker only forwards `/p/*`.                                                                                                                                                                                                                 |
| `GET /p/fonts/inter-{400,500,600}.woff2`      | public  | Inter for the page (the app's font), Latin WOFF2 subsets embedded from `server/share_assets` (`server/share_fonts.go`), cached for a year.                                                                                                                                                                           |
| `GET /p/:code/get?platform=ios\|android`      | public  | Counts a store tap, then 302s to the App Store, or Play with `referrer=plan%3D{code}`.                                                                                                                                                                                                                               |
| `GET /p/app`                                  | public  | 302 to the App Store (iPhone), Google Play (Android) or the website (anything else). The unavailable page's QR code. Not counted.                                                                                                                                                                                    |
| `GET /.well-known/apple-app-site-association` | public  | applinks for `{APPLE_TEAM_ID}.com.whoelseisfree.app`, `/p/*`. 404 without `APPLE_TEAM_ID`.                                                                                                                                                                                                                           |
| `GET /.well-known/assetlinks.json`            | public  | `com.whoelseisfree.app` with `ANDROID_CERT_SHA256`. 404 without a valid fingerprint.                                                                                                                                                                                                                                 |

The weifapp.com Cloudflare Worker must forward `/p/*` and `/.well-known/*` to the Fly server.

The page shows the plan the way the app does: date and time come from the host-entered
`event_date`/`time` (the host's wall clock, no timezone conversion), the full address, and the
Event Details audience line (`formatEventDetailAudienceLine`), with no extra "This plan is for ..."
statement (the audience line already says it). `og:description` uses the event-card
meta line (`formatEventCardMetaLine`) alone, without the host's name (it is already in the
shared message). The card's `?v=` is a hash of everything drawn on it (events
have no `updated_at`), so editing a plan changes the image URL and new shares get a new card.

The preview card carries no text, because WhatsApp shows either the whole wide image or only a
centre square crop of it (where small text was unreadable) and prints `og:title`/`og:description`
itself: the cover, blurred and slightly darkened, fills the frame, the app's white logo
(`server/share_assets/weif-logo-white.png`, a copy of `assets/weif/splash-logo-white.png`) sits centred
at the top with a faint shadow, and the cover itself sits below it as a rounded 460px square with a
soft shadow. Logo and cover stay inside the centre 630px column, so the square crop shows both.
Without a cover file it is the brand gradient with a plain gradient square. `og:title` is the plan
title alone (WhatsApp already prints weifapp.com under it; the browser tab adds " · weif"), and
`og:description` is the meta line, where the type reads "Group plan" or "1:1 plan". It is a
JPEG (the old PNG was ~577 KB, and WhatsApp skipped it for at least one link); the page also sends
`og:image:type` and `og:image:secure_url`. `shareCardDesign` in `share_card.go` is part of the `?v=`
hash: bump it whenever the drawing changes so crawlers fetch the new image.

The title, "Hosted by" line and Plan details use the app's Event Details type, colours and icons
(`EventDetailsScreen.styles.ts`, `assets/event-details/*.svg`) in Inter.

Layout: phones (iOS/Android user agents) get, after the design mock, a hero band sized for a 200px cover (`--hero-h` in `share_page.go`: equal top and bottom
padding, the white weif logo centred above the cover) showing the blurred cover with the cover
centred as a rounded square, then the title (2 lines), "Hosted by",
a compact "Plan details" list (place and description clamped to 2 lines) and the CTA pinned at the
bottom above the safe-area inset. The hero never changes size: when the screen is too short for
everything, the cover and details scroll under the pinned CTA. Without a cover the hero shows the
app's loading screen instead (the white logo on its blue gradient); an ended plan greys the cover
and adds a frosted "Plan ended" chip at its bottom plus a line above the CTA. Desktop user agents get
a centred two-column card: the plan on the left and "Get weif on your phone" on the right, with an
inline SVG QR code of the canonical `https://weifapp.com/p/{code}` link (`server/share_qr.go`,
`rsc.io/qr`, rendered server-side, no JavaScript) and the store buttons; it collapses to one column
below 760px.

The button target depends on the user agent: on iOS live pages the single "Request to join" CTA tries
`weif://p/{code}` first (so Chrome, Instagram and other non-Safari browsers without Smart App Banners
open an installed app straight on the plan) and falls back after 2 seconds (or directly on a retry tap)
to `/p/:code/get?platform=ios` when the app does not open (ended/unavailable iOS pages go straight to
the store), Android uses an `intent://` URL that opens the app if installed and otherwise falls back to
the Play redirect, and desktop shows both store buttons.

On iOS live pages the button also copies the canonical `https://weifapp.com/p/{code}` link to the
clipboard, as both `text/uri-list` and `text/plain` (the app checks `UIPasteboard.hasURLs`, which a
plain-text copy does not satisfy), inside the click handler with errors swallowed while the 2-second
app-open window keeps the page alive before any store redirect, so the app can offer the plan on its
first launch after install. Android does not copy: the Play install referrer carries the code.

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

The card draws no text, so it embeds no font.
