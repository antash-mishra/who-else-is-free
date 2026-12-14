package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// The public plan web page behind shared links. The weifapp.com Worker
// forwards /p/* and /.well-known/* here. Pages are plain server-rendered HTML
// with inline CSS so they load fast in WhatsApp's and Instagram's in-app
// browsers, and link-preview crawlers (which run no JavaScript) read the
// Open Graph tags directly.
const (
	sharePlatformIOS     = "ios"
	sharePlatformAndroid = "android"
	sharePlatformDesktop = "desktop"

	sharePageStateLive        = "live"
	sharePageStateEnded       = "ended"
	sharePageStateUnavailable = "unavailable"
)

type ShareWebHandler struct {
	repo *EventRepository
	now  func() time.Time
}

func NewShareWebHandler(repo *EventRepository) *ShareWebHandler {
	return &ShareWebHandler{repo: repo, now: time.Now}
}

func (h *ShareWebHandler) RegisterRoutes(r *gin.Engine) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r.Handle(method, "/p/:code", h.page)
		// One wildcard keeps gin's router free of static/param conflicts:
		// card.jpg (and the older card.png), cover and get are dispatched
		// here; anything else is the cosmetic slug.
		r.Handle(method, "/p/:code/:slug", h.subresource)
	}
	r.GET("/.well-known/apple-app-site-association", appleAppSiteAssociation)
	r.GET("/.well-known/assetlinks.json", androidAssetLinks)
}

func (h *ShareWebHandler) subresource(c *gin.Context) {
	switch c.Param("slug") {
	case "card.jpg", "card.png":
		// card.png is the URL links shared before the JPEG card carry;
		// it serves the same JPEG so their previews keep working.
		h.card(c)
	case "cover":
		h.cover(c)
	case "get":
		h.storeRedirect(c)
	default:
		h.page(c)
	}
}

func appStoreID() string {
	id := strings.TrimSpace(os.Getenv("APP_STORE_ID"))
	if id == "" || strings.ContainsAny(id, " /?&\"'<>") {
		return ""
	}
	return id
}

// appStoreURL falls back to the website while APP_STORE_ID is unset.
func appStoreURL() string {
	if id := appStoreID(); id != "" {
		return "https://apps.apple.com/app/id" + id
	}
	return publicWebBaseURL()
}

// playStoreURL carries plan={code} as the install referrer, which the app
// reads on first launch to open the shared plan.
func playStoreURL(code string) string {
	u := "https://play.google.com/store/apps/details?id=" + appPackageName
	if code != "" {
		u += "&referrer=" + url.QueryEscape("plan="+code)
	}
	return u
}

// androidIntentURL opens the app on the plan when it is installed and
// otherwise falls back to our store redirect (which counts the click).
func androidIntentURL(code string) string {
	base := publicWebBaseURL()
	host := strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	fallback := base + sharePagePath(code) + "/get?platform=" + sharePlatformAndroid
	return "intent://" + host + sharePagePath(code) +
		"#Intent;scheme=https;package=" + appPackageName +
		";S.browser_fallback_url=" + url.QueryEscape(fallback) + ";end"
}

func detectSharePlatform(userAgent string) string {
	switch {
	case strings.Contains(userAgent, "iPhone"), strings.Contains(userAgent, "iPad"), strings.Contains(userAgent, "iPod"):
		return sharePlatformIOS
	case strings.Contains(userAgent, "Android"):
		return sharePlatformAndroid
	default:
		return sharePlatformDesktop
	}
}

var shareBotPattern = regexp.MustCompile(`(?i)bot|crawl|spider|facebookexternalhit|whatsapp/|preview|embedly|skypeuripreview|vkshare|pinterest`)

// isLinkPreviewCrawler keeps link-preview fetches out of page-view counts.
func isLinkPreviewCrawler(userAgent string) bool {
	return userAgent == "" || shareBotPattern.MatchString(userAgent)
}

type shareStoreButton struct {
	Label string
	Href  template.URL
}

type sharePageData struct {
	State string
	// Desktop switches to the two-column card with a QR code; phones get
	// the one-screen layout.
	Desktop bool
	// PageTitle is the browser tab; OGTitle is the link preview, which
	// already shows weifapp.com under it.
	PageTitle         string
	OGTitle           string
	OGDescription     string
	OGImage           string
	OGURL             string
	SmartBanner       string
	CoverURL          string
	HasCover          bool
	Title             string
	HostFirstName     string
	HostInitial       string
	HostAvatarURL     string
	DateTime          string
	Location          string
	Audience          string
	AudienceStatement string
	Description       string
	Notice            string
	PrimaryLabel      string
	PrimaryHref       template.URL
	// CopyLink is copied to the clipboard when the iOS store button is
	// tapped, so the app can reopen the plan on first launch.
	CopyLink     string
	StoreButtons []shareStoreButton
	Footnote     string
	// QRSVG (desktop only) encodes the canonical plan URL, or the website
	// when the plan is unavailable.
	QRSVG     template.HTML
	QRCaption string
}

func (h *ShareWebHandler) page(c *gin.Context) {
	code := c.Param("code")
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()

	userAgent := c.GetHeader("User-Agent")
	platform := detectSharePlatform(userAgent)
	c.Header("Vary", "User-Agent")
	c.Header("Cache-Control", "private, no-cache")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "strict-origin-when-cross-origin")

	event, err := h.repo.GetEventByShareCode(ctx, code)
	if err != nil {
		if !errors.Is(err, ErrEventNotFound) {
			log.Printf("share page: %v", err)
		}
		renderSharePage(c, http.StatusNotFound, unavailableSharePageData(platform))
		return
	}

	if c.Request.Method == http.MethodGet && !isLinkPreviewCrawler(userAgent) {
		if err := h.repo.RecordShareLinkEvent(ctx, code, shareLinkKindPageView, platform); err != nil {
			log.Printf("share page view: %v", err)
		}
	}
	data := buildSharePageData(event, code, platform, h.now())
	data.HasCover = shareCoverExists(event)
	renderSharePage(c, http.StatusOK, data)
}

func buildSharePageData(event *Event, code, platform string, now time.Time) sharePageData {
	schedule := parseShareSchedule(event)
	link := shareURL(code)
	firstName := hostFirstName(event.HostName)
	place := shareLocationName(event.Location)

	descParts := []string{}
	for _, part := range []string{schedule.previewDateTime(), place, shareAudienceCardLine(event)} {
		if part != "" {
			descParts = append(descParts, part)
		}
	}
	// Just the meta line: the host's name is already in the shared message, and
	// adding it made the preview wrap onto a second line.
	ogDescription := strings.Join(descParts, shareInfoSep)

	data := sharePageData{
		State:             sharePageStateLive,
		PageTitle:         event.Title + " · weif",
		OGTitle:           event.Title,
		OGDescription:     ogDescription,
		OGImage:           publicWebBaseURL() + sharePagePath(code) + "/card.jpg?v=" + shareCardVersion(event),
		OGURL:             link,
		CoverURL:          sharePagePath(code) + "/cover",
		Title:             event.Title,
		HostFirstName:     firstName,
		HostAvatarURL:     payloadAvatar(event.HostAvatar),
		DateTime:          schedule.pageDateTime(),
		Location:          strings.TrimSpace(event.Location),
		Audience:          shareAudienceDetailLine(event),
		AudienceStatement: shareAudienceStatement(event),
		Description:       strings.TrimSpace(event.Description),
		PrimaryLabel:      "Request to join",
	}
	if firstName != "" {
		data.HostInitial = strings.ToUpper(string([]rune(firstName)[0]))
	}
	if id := appStoreID(); id != "" {
		data.SmartBanner = "app-id=" + id + ", app-argument=" + link
	}

	if shareEventState(event, now) == shareStateEnded {
		data.State = sharePageStateEnded
		data.Notice = "This plan has ended"
		data.PrimaryLabel = "See what's on"
	}

	switch platform {
	case sharePlatformIOS:
		data.PrimaryHref = template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformIOS)
		data.CopyLink = publicWebBaseURL() + sharePagePath(code)
	case sharePlatformAndroid:
		data.PrimaryHref = template.URL(androidIntentURL(code))
	default:
		data.Desktop = true
		data.QRSVG = shareQRSVG(publicWebBaseURL() + sharePagePath(code))
		data.QRCaption = "Scan with your phone camera to open this plan"
		data.PrimaryLabel = ""
		data.StoreButtons = []shareStoreButton{
			{Label: "App Store", Href: template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformIOS)},
			{Label: "Google Play", Href: template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformAndroid)},
		}
		if data.State == sharePageStateLive {
			data.Footnote = "Get weif on your phone to request to join."
		} else {
			data.Footnote = "Get weif on your phone to see what's on."
		}
	}
	return data
}

// unavailableSharePageData shows no plan data at all, so a deleted plan (or a
// guessed code) reveals nothing, while still offering the app.
func unavailableSharePageData(platform string) sharePageData {
	data := sharePageData{
		State:         sharePageStateUnavailable,
		OGTitle:       "weif",
		OGDescription: "Find people free to hang out.",
		OGURL:         publicWebBaseURL(),
		Notice:        "This plan isn't available anymore",
		PrimaryLabel:  "See what's on",
	}
	if id := appStoreID(); id != "" {
		data.SmartBanner = "app-id=" + id
	}
	switch platform {
	case sharePlatformIOS:
		data.PrimaryHref = template.URL(appStoreURL())
	case sharePlatformAndroid:
		data.PrimaryHref = template.URL(playStoreURL(""))
	default:
		data.Desktop = true
		data.QRSVG = shareQRSVG(publicWebBaseURL())
		data.QRCaption = "Scan with your phone camera to get weif"
		data.PrimaryLabel = ""
		data.StoreButtons = []shareStoreButton{
			{Label: "App Store", Href: template.URL(appStoreURL())},
			{Label: "Google Play", Href: template.URL(playStoreURL(""))},
		}
	}
	return data
}

func renderSharePage(c *gin.Context, status int, data sharePageData) {
	var buf bytes.Buffer
	if err := sharePageTemplate.Execute(&buf, data); err != nil {
		log.Printf("render share page: %v", err)
		c.String(http.StatusInternalServerError, "Something went wrong")
		return
	}
	c.Data(status, "text/html; charset=utf-8", buf.Bytes())
}

func (h *ShareWebHandler) card(c *gin.Context) {
	code := c.Param("code")
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	event, err := h.repo.GetEventByShareCode(ctx, code)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	data, err := shareCardJPEG(event, code)
	if err != nil {
		log.Printf("share card: %v", err)
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.Header("Cache-Control", "public, max-age=86400")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "image/jpeg", data)
}

func (h *ShareWebHandler) cover(c *gin.Context) {
	code := c.Param("code")
	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	event, err := h.repo.GetEventByShareCode(ctx, code)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	path, contentType := shareCoverPath(event)
	if _, err := os.Stat(path); err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=86400")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", contentType)
	c.File(path)
}

// storeRedirect counts a store tap, then sends the visitor to the store. An
// unknown code still reaches the store, without a referrer or a count.
func (h *ShareWebHandler) storeRedirect(c *gin.Context) {
	code := c.Param("code")
	platform := c.Query("platform")
	c.Header("Cache-Control", "no-store")
	if platform != sharePlatformIOS && platform != sharePlatformAndroid {
		c.Redirect(http.StatusFound, sharePagePath(code))
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
	defer cancel()
	known := false
	if _, err := h.repo.GetEventByShareCode(ctx, code); err == nil {
		known = true
		if c.Request.Method == http.MethodGet {
			if err := h.repo.RecordShareLinkEvent(ctx, code, shareLinkKindStoreClick, platform); err != nil {
				log.Printf("share store click: %v", err)
			}
		}
	}

	if platform == sharePlatformIOS {
		c.Redirect(http.StatusFound, appStoreURL())
		return
	}
	referrerCode := ""
	if known {
		referrerCode = code
	}
	c.Redirect(http.StatusFound, playStoreURL(referrerCode))
}

var appleTeamIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// appleAppSiteAssociation lets iOS open /p/* links in the app. Without
// APPLE_TEAM_ID it answers 404 rather than serving an invalid file.
func appleAppSiteAssociation(c *gin.Context) {
	teamID := strings.TrimSpace(os.Getenv("APPLE_TEAM_ID"))
	if !appleTeamIDPattern.MatchString(teamID) {
		c.Status(http.StatusNotFound)
		return
	}
	appID := teamID + "." + appPackageName
	body := gin.H{
		"applinks": gin.H{
			"apps": []string{},
			"details": []gin.H{{
				"appID":  appID,
				"appIDs": []string{appID},
				"paths":  []string{"/p/*"},
				"components": []gin.H{{
					"/":       "/p/*",
					"comment": "Shared plan links",
				}},
			}},
		},
	}
	writeWellKnownJSON(c, body)
}

var sha256FingerprintPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

// androidAssetLinks verifies the app's https://weifapp.com/p/* intent filter.
// ANDROID_CERT_SHA256 is a comma-separated list of signing-certificate
// fingerprints (Play app signing plus upload key); without a valid one it
// answers 404.
func androidAssetLinks(c *gin.Context) {
	fingerprints := []string{}
	for _, raw := range strings.Split(os.Getenv("ANDROID_CERT_SHA256"), ",") {
		fp := strings.ToUpper(strings.TrimSpace(raw))
		if sha256FingerprintPattern.MatchString(fp) {
			fingerprints = append(fingerprints, fp)
		}
	}
	if len(fingerprints) == 0 {
		c.Status(http.StatusNotFound)
		return
	}
	body := []gin.H{{
		"relation": []string{"delegate_permission/common.handle_all_urls"},
		"target": gin.H{
			"namespace":                "android_app",
			"package_name":             appPackageName,
			"sha256_cert_fingerprints": fingerprints,
		},
	}}
	writeWellKnownJSON(c, body)
}

func writeWellKnownJSON(c *gin.Context, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", "public, max-age=3600")
	c.Data(http.StatusOK, "application/json", data)
}

var sharePageTemplate = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>{{if .PageTitle}}{{.PageTitle}}{{else}}{{.OGTitle}}{{end}}</title>
<meta name="description" content="{{.OGDescription}}">
{{- if .SmartBanner}}
<meta name="apple-itunes-app" content="{{.SmartBanner}}">
{{- end}}
<meta property="og:type" content="website">
<meta property="og:site_name" content="weif">
<meta property="og:title" content="{{.OGTitle}}">
<meta property="og:description" content="{{.OGDescription}}">
<meta property="og:url" content="{{.OGURL}}">
{{- if .OGImage}}
<meta property="og:image" content="{{.OGImage}}">
<meta property="og:image:secure_url" content="{{.OGImage}}">
<meta property="og:image:type" content="image/jpeg">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:image:alt" content="{{.Title}}">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:image" content="{{.OGImage}}">
{{- else}}
<meta name="twitter:card" content="summary">
{{- end}}
<meta name="twitter:title" content="{{.OGTitle}}">
<meta name="twitter:description" content="{{.OGDescription}}">
<link rel="canonical" href="{{.OGURL}}">
<meta name="theme-color" content="#ffffff">
<style>
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;background:#fff;color:#111113;font:16px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif}
a{-webkit-tap-highlight-color:transparent}
.hero{position:relative;overflow:hidden;background:linear-gradient(135deg,#ec4899,#6d28d9)}
.hero .bg{position:absolute;inset:-48px;width:calc(100% + 96px);height:calc(100% + 96px);object-fit:cover;filter:blur(28px) saturate(1.15) brightness(.62)}
.hero .art{position:absolute;top:12%;left:50%;height:76%;aspect-ratio:1/1;width:auto;transform:translateX(-50%);object-fit:cover;border-radius:18px;box-shadow:0 12px 32px rgba(0,0,0,.35)}
.hero .blank{display:flex;align-items:center;justify-content:center;background:linear-gradient(135deg,#6d28d9,#ec4899);color:#fff;font-weight:800;font-size:28px;letter-spacing:-.5px}
.brand{position:absolute;top:12px;left:16px;color:#fff;font-weight:800;font-size:20px;letter-spacing:-.4px;text-shadow:0 1px 8px rgba(0,0,0,.3)}
.info{padding:16px 20px 0}
h1{margin:0;font-size:24px;line-height:1.2;letter-spacing:-.4px;overflow-wrap:anywhere;display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.host{display:flex;align-items:center;gap:8px;margin-top:6px;color:#71717a;font-size:14px;min-width:0}
.host span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.host b{color:#3f3f46;font-weight:600}
.avatar{width:22px;height:22px;border-radius:50%;object-fit:cover;flex:none;background:#e4e4e7;display:flex;align-items:center;justify-content:center;font-weight:700;color:#52525b;font-size:11px}
.details{margin-top:14px;padding-top:12px;border-top:1px solid #f0f0f2}
.details h2{margin:0 0 6px;font-size:15px;font-weight:600}
.rows{list-style:none;margin:0;padding:0}
.rows li{display:flex;gap:10px;padding:4px 0;font-size:14.5px;line-height:1.35;color:#3f3f46;min-width:0}
.rows svg{flex:none;width:18px;height:18px;margin-top:1px;stroke:#71717a;fill:none;stroke-width:1.8;stroke-linecap:round;stroke-linejoin:round}
.rows .text{min-width:0;overflow-wrap:anywhere}
.clamp{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.desc{white-space:pre-line}
.statement{display:block;margin-top:2px;color:#71717a;font-size:13px}
.notice{margin:14px 0 0;font-weight:700;font-size:17px;text-align:center}
.lead{margin:8px 0 0;color:#71717a;font-size:15px}
.ended .hero .bg,.ended .hero .art{filter:grayscale(.7)}
.ended .hero .bg{filter:blur(28px) grayscale(.7) brightness(.62)}
.ended .details{opacity:.55}
.cta{display:block;padding:15px 16px;border-radius:999px;background:#111113;color:#fff;text-align:center;font-weight:700;font-size:17px;text-decoration:none}
.stores{display:flex;gap:10px}
.stores a{flex:1;padding:13px 10px;border-radius:999px;background:#111113;color:#fff;text-align:center;font-weight:700;font-size:15px;text-decoration:none;white-space:nowrap}
.foot{margin:8px 0 0;text-align:center;color:#71717a;font-size:13px}
/* Phone: everything on one screen. The hero takes about a third of the
   height and is the only part that shrinks when the screen is short. */
.phone{display:flex;flex-direction:column;height:100vh;height:100dvh;max-width:520px;margin:0 auto;background:#fff}
.phone .hero{flex:0 1 34vh;flex-basis:34dvh;min-height:120px;max-height:360px}
.phone .info{flex:none}
.phone .actions{flex:none;margin-top:auto;padding:12px 20px calc(14px + env(safe-area-inset-bottom))}
.phone.unavailable .info{padding-top:28px;text-align:center}
@media (max-height:560px){.phone .info{padding-top:12px}h1{font-size:21px}.details{margin-top:10px;padding-top:8px}.phone .rows li{padding:2px 0;font-size:14px}}
@media (max-height:420px){.phone{height:auto;min-height:100vh;min-height:100dvh}}
@media (min-width:600px){body:has(.phone){background:#f4f4f5}}
/* Desktop: the plan on the left, the QR code and store buttons on the right. */
body:has(.desk){background:#f4f4f5}
.desk{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:40px 24px}
.desk .card{display:grid;grid-template-columns:minmax(0,1fr) 340px;width:100%;max-width:920px;background:#fff;border-radius:28px;overflow:hidden;box-shadow:0 10px 40px rgba(0,0,0,.08)}
.desk .hero{height:280px}
.desk .info{padding:22px 28px 28px}
.desk h1{font-size:28px}
.desk .clamp{-webkit-line-clamp:3}
.desk .desc{-webkit-line-clamp:4}
.desk.unavailable .info{padding:32px 28px;text-align:center}
.get{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:0;padding:36px 32px;background:#fafafa;border-left:1px solid #f0f0f2;text-align:center}
.get h2{margin:0;font-size:20px;letter-spacing:-.3px}
.qr{display:block;width:196px;height:196px;margin:20px 0 14px;border-radius:12px;box-shadow:0 0 0 1px #ececef}
.scan{margin:0 0 22px;color:#52525b;font-size:14px;max-width:220px}
.get .stores{width:100%;max-width:340px}
@media (max-width:760px){.desk{padding:20px 12px}.desk .card{grid-template-columns:1fr}.desk .hero{height:240px}.get{border-left:0;border-top:1px solid #f0f0f2}}
</style>
</head>
<body>
{{- if .Desktop}}
<main class="desk {{.State}}">
<div class="card">
<section class="plan">{{template "plan" .}}</section>
<aside class="get">
<h2>Get weif on your phone</h2>
{{.QRSVG}}
<p class="scan">{{.QRCaption}}</p>
{{- if .StoreButtons}}
<div class="stores">{{range .StoreButtons}}<a href="{{.Href}}">{{.Label}}</a>{{end}}</div>
{{- end}}
{{- if .Footnote}}
<p class="foot">{{.Footnote}}</p>
{{- end}}
</aside>
</div>
</main>
{{- else}}
<main class="page phone {{.State}}">
{{template "plan" .}}
<div class="actions">
{{- if .PrimaryLabel}}
<a class="cta" href="{{.PrimaryHref}}"{{if .CopyLink}} data-copy-link="{{.CopyLink}}"{{end}}>{{.PrimaryLabel}}</a>
{{- end}}
{{- if .CopyLink}}
<script>
document.querySelectorAll("a[data-copy-link]").forEach(function (a) {
  a.addEventListener("click", function () {
    // Write the link as a URL (text/uri-list) as well as plain text: the app
    // checks UIPasteboard.hasURLs, which a plain-text copy does not satisfy.
    var link = a.getAttribute("data-copy-link");
    var c = navigator.clipboard;
    if (!c) return;
    var plain = function () {
      try {
        var q = c.writeText(link);
        if (q && q.catch) q.catch(function () {});
      } catch (e) {}
    };
    try {
      if (window.ClipboardItem && c.write) {
        var item = new ClipboardItem({
          "text/uri-list": new Blob([link], { type: "text/uri-list" }),
          "text/plain": new Blob([link], { type: "text/plain" })
        });
        var p = c.write([item]);
        if (p && p.catch) p.catch(plain);
      } else {
        plain();
      }
    } catch (e) {
      plain();
    }
  });
});
</script>
{{- end}}
{{- if .StoreButtons}}
<div class="stores">{{range .StoreButtons}}<a href="{{.Href}}">{{.Label}}</a>{{end}}</div>
{{- end}}
{{- if .Footnote}}
<p class="foot">{{.Footnote}}</p>
{{- end}}
</div>
</main>
{{- end}}
</body>
</html>
{{- define "plan"}}
<div class="hero">
{{- if .HasCover}}
<img class="bg" src="{{.CoverURL}}" alt="" aria-hidden="true">
<img class="art" src="{{.CoverURL}}" alt="">
<div class="brand">weif</div>
{{- else}}
<div class="art blank" aria-hidden="true">weif</div>
{{- end}}
</div>
<div class="info">
{{- if eq .State "unavailable"}}
<h1>{{.Notice}}</h1>
<p class="lead">See what people near you are up to on weif.</p>
{{- else}}
<h1>{{.Title}}</h1>
{{- if .HostFirstName}}
<div class="host">{{if .HostAvatarURL}}<img class="avatar" src="{{.HostAvatarURL}}" alt="" referrerpolicy="no-referrer">{{else}}<span class="avatar" aria-hidden="true">{{.HostInitial}}</span>{{end}}<span>Hosted by <b>{{.HostFirstName}}</b></span></div>
{{- end}}
<div class="details">
<h2>Plan details</h2>
<ul class="rows">
{{- if .Location}}<li><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 21s-7-6.1-7-11.5A7 7 0 0 1 19 9.5C19 14.9 12 21 12 21z"/><circle cx="12" cy="9.5" r="2.5"/></svg><span class="text clamp">{{.Location}}</span></li>{{end}}
{{- if .DateTime}}<li><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg><span class="text">{{.DateTime}}</span></li>{{end}}
{{- if .Audience}}<li><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="8" r="3.5"/><path d="M5 20c.8-3.6 3.6-5.5 7-5.5s6.2 1.9 7 5.5"/></svg><span class="text">{{.Audience}}{{if .AudienceStatement}}<span class="statement">{{.AudienceStatement}}</span>{{end}}</span></li>{{end}}
{{- if .Description}}<li><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 7h14M5 12h14M5 17h9"/></svg><span class="text clamp desc">{{.Description}}</span></li>{{end}}
</ul>
</div>
{{- if .Notice}}
<p class="notice">{{.Notice}}</p>
{{- end}}
{{- end}}
</div>
{{- end}}
`))
