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
		r.Handle(method, "/.well-known/apple-app-site-association", appleAppSiteAssociation)
		r.Handle(method, "/.well-known/assetlinks.json", androidAssetLinks)
	}
}

func (h *ShareWebHandler) subresource(c *gin.Context) {
	// /p/fonts/* never collides with a plan: codes are 8 characters.
	if c.Param("code") == "fonts" {
		serveShareFont(c)
		return
	}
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

const appURLScheme = "weif"

// iosSchemeURL opens the installed iOS app directly on the shared plan when
// universal links did not intercept (Chrome, in-app browsers, pasted URLs).
func iosSchemeURL(code string) string {
	return appURLScheme + "://p/" + code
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
	PageTitle     string
	OGTitle       string
	OGDescription string
	OGImage       string
	OGURL         string
	SmartBanner   string
	CoverURL      string
	HasCover      bool
	Title         string
	HostFirstName string
	DateTime      string
	Location      string
	Audience      string
	Description   string
	Notice        string
	PrimaryLabel  string
	PrimaryHref   template.URL
	// AppLink is the custom-scheme URL tried first on iOS live pages before
	// falling back to PrimaryHref (the App Store redirect).
	AppLink string
	// CopyLink is copied to the clipboard when the iOS CTA is tapped, so a
	// new install can reopen the plan on first launch.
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
	// /p/app never collides with a plan: codes are 8 characters.
	if code == shareAppPath {
		appStoreRedirect(c)
		return
	}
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
		State:         sharePageStateLive,
		PageTitle:     event.Title + " · weif",
		OGTitle:       event.Title,
		OGDescription: ogDescription,
		OGImage:       publicWebBaseURL() + sharePagePath(code) + "/card.jpg?v=" + shareCardVersion(event),
		OGURL:         link,
		CoverURL:      sharePagePath(code) + "/cover",
		Title:         event.Title,
		HostFirstName: firstName,
		DateTime:      schedule.pageDateTime(),
		Location:      strings.TrimSpace(event.Location),
		Audience:      shareAudienceDetailLine(event),
		Description:   strings.TrimSpace(event.Description),
		PrimaryLabel:  "Request to join",
	}
	if id := appStoreID(); id != "" {
		data.SmartBanner = "app-id=" + id + ", app-argument=" + link
	}

	if shareEventState(event, now) == shareStateEnded {
		data.State = sharePageStateEnded
		data.PrimaryLabel = "See what's on"
	}

	switch platform {
	case sharePlatformIOS:
		data.PrimaryHref = template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformIOS)
		if data.State == sharePageStateLive {
			data.AppLink = iosSchemeURL(code)
			data.CopyLink = publicWebBaseURL() + sharePagePath(code)
		}
	case sharePlatformAndroid:
		data.PrimaryHref = template.URL(androidIntentURL(code))
	default:
		data.Desktop = true
		data.QRSVG = shareQRSVG(publicWebBaseURL() + sharePagePath(code))
		data.QRCaption = "Scan with your phone camera to open this plan"
		if data.State == sharePageStateEnded {
			// Nothing left to open: a scan goes straight to the store.
			data.QRSVG = shareQRSVG(publicWebBaseURL() + sharePagePath(shareAppPath))
			data.QRCaption = "Scan with your phone camera to get weif"
		}
		data.PrimaryLabel = ""
		data.StoreButtons = []shareStoreButton{
			{Label: "App Store", Href: template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformIOS)},
			{Label: "Google Play", Href: template.URL(sharePagePath(code) + "/get?platform=" + sharePlatformAndroid)},
		}
		if data.State == sharePageStateLive {
			data.Footnote = "Get weif on your phone to request to join."
		} else {
			data.Footnote = "This plan has ended. Get weif to see what else is on near you."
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
		// A scan goes straight to the phone's store, not the website.
		data.QRSVG = shareQRSVG(publicWebBaseURL() + sharePagePath(shareAppPath))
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

// shareAppPath is /p/app, the "get weif" link: the unavailable page's QR
// code points at it so a scan lands straight in the right store.
const shareAppPath = "app"

// appStoreRedirect sends a phone to its store (iPhone: App Store, Android:
// Google Play) and anything else to the website. It needs no plan, so it
// records nothing.
func appStoreRedirect(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Vary", "User-Agent")
	switch detectSharePlatform(c.GetHeader("User-Agent")) {
	case sharePlatformIOS:
		c.Redirect(http.StatusFound, appStoreURL())
	case sharePlatformAndroid:
		c.Redirect(http.StatusFound, playStoreURL(""))
	default:
		c.Redirect(http.StatusFound, publicWebBaseURL())
	}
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
@font-face{font-family:Inter;font-weight:400;font-display:swap;src:url(/p/fonts/inter-400.woff2) format("woff2")}
@font-face{font-family:Inter;font-weight:500;font-display:swap;src:url(/p/fonts/inter-500.woff2) format("woff2")}
@font-face{font-family:Inter;font-weight:600;font-display:swap;src:url(/p/fonts/inter-600.woff2) format("woff2")}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;background:#fff;color:#000;font:16px/1.4 Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif}
a{-webkit-tap-highlight-color:transparent}
.hero{--pad:36px;--logo-gap:24px;--cover:200px;--hero-h:calc(2 * var(--pad) + 20px + var(--logo-gap) + var(--cover));position:relative;overflow:hidden;--splash:linear-gradient(180deg,#4798f3 0%,#5097ea 25%,#3b81ea 45%,#2961e4 72%,#2151df 100%);background:var(--splash)}
.hero .bg{position:absolute;inset:-48px;width:calc(100% + 96px);height:calc(100% + 96px);object-fit:cover;filter:blur(28px) saturate(1.15) brightness(.62)}
.hero .art{position:absolute;top:calc(var(--pad) + 20px + var(--logo-gap));left:50%;height:calc(100% - 2 * var(--pad) - 20px - var(--logo-gap));aspect-ratio:1/1;width:auto;transform:translateX(-50%);object-fit:cover;border-radius:18px;box-shadow:0 12px 32px rgba(0,0,0,.35)}
/* No cover: the app's loading screen instead, the white logo centred on its
   blue gradient (colours sampled from it, top to bottom). */
.hero .splash{position:absolute;inset:0;display:flex;align-items:center;justify-content:center;background:var(--splash)}
.hero .splash svg{display:block;width:min(184px,50%);height:auto}
.brand{position:absolute;top:var(--pad);left:50%;transform:translateX(-50%);line-height:0;filter:drop-shadow(0 1px 6px rgba(0,0,0,.3))}
.brand svg{display:block;width:56px;height:20px}
.info{padding:16px 20px 0}
/* Title, host line and Plan details follow the app's Event Details
   (EventDetailsScreen.styles.ts) and use its icons (assets/event-details). */
h1{margin:0;font-size:29px;line-height:36px;font-weight:600;letter-spacing:-.5px;overflow-wrap:anywhere;text-wrap:balance;display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.host{margin:6px 0 0;color:#707070;font-size:15px;line-height:20px;letter-spacing:-.3px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.details{margin-top:20px;padding-top:24px;border-top:1px solid #e6e6e6}
.details h2{margin:0;font-size:17px;line-height:20px;font-weight:500;letter-spacing:-.3px}
.rows{list-style:none;margin:0;padding:12px 0 0}
.rows li{display:flex;align-items:flex-start;gap:4px;padding:4px 0;font-size:15px;line-height:22px;letter-spacing:-.4px;color:#000;min-width:0}
/* 24x22 box centres the 20px icon on the first line; the shift puts the
   artwork's left edge on the text edge, as in the app. */
.rows .ic{flex:none;display:flex;align-items:center;justify-content:center;width:24px;height:22px;transform:translateX(-4.4px)}
.rows .ic svg{display:block;width:20px;height:20px}
.rows .text{min-width:0;overflow-wrap:anywhere}
.clamp{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.desc{white-space:pre-line}
/* The two-line clamp is for plan titles; a fixed message always shows in full. */
h1.full{display:block;overflow:visible}
/* The unavailable message is a status, not a plan name: smaller than a title. */
.unavailable h1.full{font-size:22px;line-height:28px;letter-spacing:-.4px}
/* Ended: a light frosted "Plan ended" chip centred at the bottom of the
   greyed cover (the cover ends --pad above the hero's bottom), and a line
   above the button saying what to do next. */
.badge{position:absolute;bottom:calc(var(--pad) + 10px);left:50%;transform:translateX(-50%);padding:5px 12px;border-radius:999px;background:rgba(255,255,255,.65);-webkit-backdrop-filter:blur(20px) saturate(1.4);backdrop-filter:blur(20px) saturate(1.4);color:#000;font-size:13px;line-height:18px;font-weight:500;letter-spacing:-.1px;white-space:nowrap}
.endnote{margin:0 0 10px;text-align:center;color:#707070;font-size:13px;line-height:18px;letter-spacing:-.1px}
.lead{margin:8px 0 0;color:#707070;font-size:15px;letter-spacing:-.3px;text-wrap:balance}
.ended .hero .bg,.ended .hero .art{filter:grayscale(.7)}
.ended .hero .bg{filter:blur(28px) grayscale(.7) brightness(.62)}
.ended .details{opacity:.55}
.cta{display:block;padding:16px;border-radius:999px;background:#000;color:#fff;text-align:center;font-weight:500;font-size:16px;line-height:20px;letter-spacing:-.3px;text-decoration:none}
.stores{display:flex;gap:10px}
.stores a{flex:1;padding:13px 10px;border-radius:999px;background:#000;color:#fff;text-align:center;font-weight:500;font-size:15px;letter-spacing:-.3px;text-decoration:none;white-space:nowrap}
.foot{margin:8px 0 0;text-align:center;color:#707070;font-size:13px;letter-spacing:-.2px}
/* Phone: the cover keeps its fixed size (--hero-h, a 200px cover) on every
   screen. The button stays pinned to the bottom; when the screen is too
   short for everything, the cover and details scroll beneath it. */
.phone{display:flex;flex-direction:column;min-height:100vh;min-height:100dvh;max-width:520px;margin:0 auto;background:#fff}
.phone .hero{flex:none;height:var(--hero-h)}
.phone .info{flex:none;padding-bottom:40px}
.phone .actions{flex:none;position:sticky;bottom:0;margin-top:auto;padding:12px 20px calc(14px + env(safe-area-inset-bottom));background:#fff}
.phone.unavailable .info{padding-top:28px;text-align:center}
/* Unavailable: little to read, so the button follows the message instead of
   sitting pinned at the bottom with a gap above it. */
.phone.unavailable .info{padding-bottom:0}
.phone.unavailable .actions{position:static;margin-top:0;padding-top:24px;text-align:center}
.phone.unavailable .cta{display:inline-block;padding:16px 32px}
@media (min-width:600px){body:has(.phone){background:#f4f4f5}}
/* Desktop: the plan on the left, the QR code and store buttons on the right. */
body:has(.desk){background:#f4f4f5}
.desk{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:40px 24px}
.desk .card{display:grid;grid-template-columns:minmax(0,1fr) 340px;width:100%;max-width:920px;background:#fff;border-radius:28px;overflow:hidden;box-shadow:0 10px 40px rgba(0,0,0,.08)}
.desk .hero{height:var(--hero-h)}
.desk .info{padding:22px 28px 28px}
.desk .clamp{-webkit-line-clamp:3}
.desk .desc{-webkit-line-clamp:4}
.desk.unavailable .info{padding:32px 28px;text-align:center}
.get{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:0;padding:36px 32px;background:#fafafa;border-left:1px solid #f0f0f2;text-align:center}
.get h2{margin:0;font-size:20px;font-weight:600;letter-spacing:-.5px}
.qr{display:block;width:196px;height:196px;margin:20px 0 14px;border-radius:12px;box-shadow:0 0 0 1px #ececef}
.scan{margin:0 0 22px;color:#707070;font-size:14px;letter-spacing:-.3px;max-width:220px}
.get .stores{width:100%;max-width:340px}
@media (max-width:760px){.desk{padding:20px 12px}.desk .card{grid-template-columns:1fr}.desk .hero{height:var(--hero-h)}.get{border-left:0;border-top:1px solid #f0f0f2}}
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
{{- if eq .State "ended"}}
<p class="endnote">This plan has ended. See what else is on near you.</p>
{{- end}}
{{- if .PrimaryLabel}}
<a class="cta" href="{{.PrimaryHref}}"{{if .CopyLink}} data-copy-link="{{.CopyLink}}"{{end}}{{if .AppLink}} data-app-link="{{.AppLink}}"{{end}}>{{.PrimaryLabel}}</a>
{{- end}}
{{- if .CopyLink}}
<script>
document.querySelectorAll("a[data-copy-link]").forEach(function (a) {
  a.addEventListener("click", function (e) {
    // Write the link as a URL (text/uri-list) as well as plain text: the app
    // checks UIPasteboard.hasURLs, which a plain-text copy does not satisfy.
    var link = a.getAttribute("data-copy-link");
    var c = navigator.clipboard;
    if (c && link) {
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
    }

    var appLink = a.getAttribute("data-app-link");
    var storeHref = a.getAttribute("href");
    if (!appLink) return;
    e.preventDefault();
    // Try the custom scheme once: if the app is not installed (or the prompt
    // was cancelled) and the browser blocks the delayed redirect, a second tap
    // goes straight to the App Store.
    a.removeAttribute("data-app-link");

    var opened = false;
    var timer = null;
    var cleanup = function () {
      document.removeEventListener("visibilitychange", onHide);
      document.removeEventListener("webkitvisibilitychange", onHide);
      window.removeEventListener("pagehide", markOpened);
      window.removeEventListener("blur", markOpened);
    };
    var markOpened = function () {
      opened = true;
      if (timer) clearTimeout(timer);
      cleanup();
    };
    var onHide = function () {
      if (document.hidden || document.webkitHidden) markOpened();
    };

    document.addEventListener("visibilitychange", onHide);
    document.addEventListener("webkitvisibilitychange", onHide);
    window.addEventListener("pagehide", markOpened);
    window.addEventListener("blur", markOpened);
    timer = setTimeout(function () {
      cleanup();
      if (!opened && !document.hidden && !document.webkitHidden && storeHref) {
        window.location.href = storeHref;
      }
    }, 2000);
    window.location.href = appLink;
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
{{- define "logo"}}<svg width="56" height="20" aria-hidden="true" focusable="false" viewBox="0 0 187 67" fill="none" xmlns="http://www.w3.org/2000/svg"><path fill-rule="evenodd" clip-rule="evenodd" d="M128.981 2.46868C126.351 1.97565 123.168 5.28881 120.375 11.0743C117.582 16.8598 115.023 25.7397 113.741 34.0227C112.46 42.3056 112.495 50.2389 113.383 56.2539C114.27 62.2689 115.986 66.4049 118.582 66.8316C121.178 67.2583 124.719 64.1065 127.546 58.5846C130.374 53.0626 132.686 44.9285 134.001 36.7119C135.315 28.4953 135.637 20.0421 134.718 13.7636C133.798 7.48504 131.611 2.96171 128.981 2.46868Z" fill="white"/><path d="M0.34295 23.4412C1.39535 13.2524 2.85292 1.03066 9.30715 1.03066C15.7614 1.03066 14.4167 21.729 19.3471 21.8276C24.2774 21.9262 25.8013 0.413177 35.7356 1.03066C42.4747 1.44954 39.5488 22.8674 42.4747 23.2619C45.4006 23.6563 48.9302 -3.03022 58.8052 0.285274C64.8738 2.32281 61.4941 26.0125 56.8174 39.0389C52.8409 50.115 44.9345 61.9011 39.2476 64.4972C33.5607 67.0932 30.6957 56.4778 26.3893 56.6087C22.0829 56.7396 19.8365 64.5904 15.7614 65.2143C11.6863 65.8382 6.39737 64.2677 3.57006 56.6087C0.742753 48.9497 -0.709447 33.6299 0.34295 23.4412Z" fill="white"/><path fill-rule="evenodd" clip-rule="evenodd" d="M182.715 2.0283C178.64 0.253391 169.385 -1.12172 163.173 1.31117C156.961 3.74405 152.774 8.19567 148.83 15.2953C144.886 22.395 141.79 31.1942 141.659 40.0365C141.528 48.8788 144.925 59.5785 148.113 63.5227C151.301 67.467 155.5 65.6598 159.049 61.5506C162.599 57.4414 163.662 45.8776 167.476 41.1122C171.289 36.3469 176.96 37.5374 179.846 35.5544C182.732 33.5714 182.349 28.9745 179.129 26.7695C175.909 24.5645 167.042 24.8207 168.193 21.9288C169.344 19.037 182.742 14.6409 185.404 10.9925C188.066 7.34407 186.79 3.80321 182.715 2.0283Z" fill="white"/><path fill-rule="evenodd" clip-rule="evenodd" d="M102.432 2.12285C97.7655 0.118457 89.574 0.25292 83.4282 3.73641C77.2823 7.2199 72.1924 13.009 68.9062 21.127C65.6199 29.2449 64.0529 40.1311 65.4998 48.0196C66.9466 55.9081 71.963 61.2633 76.7947 64.1551C81.6264 67.047 86.7593 66.1954 91.8545 63.7966C96.9498 61.3977 102.513 55.5369 104.584 51.0674C106.654 46.5978 106.253 41.0962 103.149 39.4139C100.046 37.7316 90.6318 41.4488 90.5995 39.7725C90.5673 38.0962 103.687 34.0354 102.97 30.2704C103.149 25.6987 92.2041 24.5244 93.2888 21.6648C94.3735 18.8052 107.289 18.9548 108.886 14.6727C110.484 10.3906 107.099 4.12725 102.432 2.12285Z" fill="white"/></svg>{{end}}
{{- define "plan"}}
<div class="hero">
{{- if .HasCover}}
<img class="bg" src="{{.CoverURL}}" alt="" aria-hidden="true">
<img class="art" src="{{.CoverURL}}" alt="">
<div class="brand" role="img" aria-label="weif">{{template "logo"}}</div>
{{- else}}
<div class="splash" role="img" aria-label="weif">{{template "logo"}}</div>
{{- end}}
{{- if eq .State "ended"}}
<span class="badge">Plan ended</span>
{{- end}}
</div>
<div class="info">
{{- if eq .State "unavailable"}}
<h1 class="full">{{.Notice}}</h1>
<p class="lead">See what people near you are up to on weif.</p>
{{- else}}
<h1>{{.Title}}</h1>
{{- if .HostFirstName}}
<p class="host">Hosted by {{.HostFirstName}}</p>
{{- end}}
<div class="details">
<h2>Plan details</h2>
<ul class="rows">
{{- if .Location}}<li><span class="ic"><svg width="20" height="20" aria-hidden="true" focusable="false" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M10.7139 17.6021C14.2445 15.8017 17 12.8204 17 9.19531C17 5.32932 13.866 2.19531 10 2.19531C6.134 2.19531 3 5.32932 3 9.19531C3 12.8204 5.75545 15.8017 9.28609 17.6021C9.7347 17.8308 10.2653 17.8308 10.7139 17.6021Z" stroke="#707070" stroke-width="1.58308" stroke-linecap="round" stroke-linejoin="round"/><path d="M12.625 9.19531C12.625 10.6451 11.4498 11.8203 10 11.8203C8.55021 11.8203 7.375 10.6451 7.375 9.19531C7.375 7.74557 8.55021 6.57031 10 6.57031C11.4498 6.57031 12.625 7.74557 12.625 9.19531Z" stroke="#707070" stroke-width="1.58308" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span class="text clamp">{{.Location}}</span></li>{{end}}
{{- if .DateTime}}<li><span class="ic"><svg width="20" height="20" aria-hidden="true" focusable="false" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M10 17C13.866 17 17 13.866 17 10C17 6.13401 13.866 3 10 3C6.13401 3 3 6.13401 3 10C3 13.866 6.13401 17 10 17Z" stroke="#707070" stroke-width="1.58667"/><path d="M10 6.11328V10.0015L11.9441 11.1682" stroke="#707070" stroke-width="1.58667" stroke-linecap="round" stroke-linejoin="round"/></svg></span><span class="text">{{.DateTime}}</span></li>{{end}}
{{- if .Audience}}<li><span class="ic"><svg width="20" height="20" aria-hidden="true" focusable="false" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M16.8 14.6559C16.8 16.4053 14.7546 17.8235 10.0501 17.8235C5.3455 17.8235 3.30005 16.4053 3.30005 14.6559C3.30005 12.9065 6.32214 11.4883 10.0501 11.4883C13.778 11.4883 16.8 12.9065 16.8 14.6559Z" stroke="#707070" stroke-width="1.59" stroke-linecap="round" stroke-linejoin="round"/><circle cx="10.05" cy="5.30387" r="3.132" stroke="#707070" stroke-width="1.5876"/></svg></span><span class="text">{{.Audience}}</span></li>{{end}}
{{- if .Description}}<li><span class="ic"><svg width="20" height="20" aria-hidden="true" focusable="false" viewBox="0 0 20 20" fill="none" xmlns="http://www.w3.org/2000/svg"><path d="M3.5 5.69922H15.5" stroke="#707070" stroke-width="1.71189" stroke-linecap="round"/><path d="M3.5 10H15.5" stroke="#707070" stroke-width="1.71189" stroke-linecap="round"/><path d="M3.5 14.3008H11.6818" stroke="#707070" stroke-width="1.71189" stroke-linecap="round"/></svg></span><span class="text clamp desc">{{.Description}}</span></li>{{end}}
</ul>
</div>
{{- end}}
</div>
{{- end}}
`))
