package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	testIPhoneUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	testAndroidUA = "Mozilla/5.0 (Linux; Android 14; SM-A556E) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"
	testDesktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	testCrawlerUA = "WhatsApp/2.24.1 A"
)

type shareResponse struct {
	Code  string                     `json:"code"`
	URL   string                     `json:"url"`
	State string                     `json:"state"`
	Event map[string]json.RawMessage `json:"event"`
}

func setupShareTestEnv(t *testing.T) *apiTestEnv {
	t.Helper()
	t.Setenv("PUBLIC_WEB_BASE_URL", "")
	t.Setenv("APP_STORE_ID", "")
	t.Setenv("APPLE_TEAM_ID", "")
	t.Setenv("ANDROID_CERT_SHA256", "")
	t.Setenv("SHARE_CARDS_DIR", t.TempDir())
	t.Setenv("EVENT_COVERS_DIR", t.TempDir())
	return setupAPITestEnv(t)
}

func createShareTestEvent(t *testing.T, env *apiTestEnv, token string, params CreateEventParams) int64 {
	t.Helper()
	if params.Title == "" {
		params.Title = "Sunday walk and talk"
	}
	if params.Location == "" {
		params.Location = "Cubbon Park, Kasturba Rd, Bengaluru"
	}
	if params.Time == "" {
		params.Time = "07:00"
	}
	if params.EventDate == "" {
		params.EventDate = time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	}
	if params.Gender == "" {
		params.Gender = "Any"
	}
	if params.MinAge == 0 {
		params.MinAge, params.MaxAge = 18, 99
		params.AgeSelectionMode = "range"
	}
	if params.GroupType == "" {
		params.GroupType = "Group"
	}
	resp := env.doRequest(t, http.MethodPost, "/api/events", token, params)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("create event: %d %s", resp.StatusCode, body)
	}
	return decodeJSON[createEventResponse](t, resp).ID
}

func shareEvent(t *testing.T, env *apiTestEnv, eventID int64, token string) shareResponse {
	t.Helper()
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/share", eventID), token, nil)
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("share event: status %d", resp.StatusCode)
	}
	return decodeJSON[shareResponse](t, resp)
}

func getWithUA(t *testing.T, env *apiTestEnv, path, userAgent string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, env.server.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("get %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestGenerateShareCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		code, err := generateShareCode()
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if !isValidShareCode(code) {
			t.Fatalf("invalid code %q", code)
		}
		if seen[code] {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = true
	}
	for _, bad := range []string{"", "short", "x7Kq2m9P1", "x7Kq-m9P", "x7Kq2m9É"} {
		if isValidShareCode(bad) {
			t.Fatalf("expected %q to be invalid", bad)
		}
	}
}

func TestShareLinkCreateIsPublicAndIdempotent(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	noahToken := env.issueTokenForEmail(t, "noah@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{})

	first := shareEvent(t, env, eventID, "")
	if !isValidShareCode(first.Code) {
		t.Fatalf("invalid code %q", first.Code)
	}
	if want := "https://weifapp.com/p/" + first.Code; first.URL != want {
		t.Fatalf("url = %q, want %q", first.URL, want)
	}
	for _, token := range []string{avaToken, noahToken, ""} {
		if again := shareEvent(t, env, eventID, token); again.Code != first.Code {
			t.Fatalf("share code changed: %q -> %q", first.Code, again.Code)
		}
	}

	t.Setenv("PUBLIC_WEB_BASE_URL", "https://staging.example.com/")
	if got := shareEvent(t, env, eventID, ""); got.URL != "https://staging.example.com/p/"+first.Code {
		t.Fatalf("base url not applied: %q", got.URL)
	}

	resp := env.doRequest(t, http.MethodPost, "/api/events/999999/share", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown event: status %d", resp.StatusCode)
	}
	if body := decodeJSON[map[string]string](t, resp); body["code"] != "event_not_found" {
		t.Fatalf("unknown event code = %q", body["code"])
	}
}

func TestShareCodeRetriesOnCollision(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	firstID := createShareTestEvent(t, env, avaToken, CreateEventParams{Title: "First"})
	secondID := createShareTestEvent(t, env, avaToken, CreateEventParams{Title: "Second"})

	codes := []string{"AAAAAAAA", "AAAAAAAA", "BBBBBBBB"}
	original := newShareCode
	newShareCode = func() (string, error) {
		code := codes[0]
		codes = codes[1:]
		return code, nil
	}
	t.Cleanup(func() { newShareCode = original })

	if got := shareEvent(t, env, firstID, ""); got.Code != "AAAAAAAA" {
		t.Fatalf("first code = %q", got.Code)
	}
	if got := shareEvent(t, env, secondID, ""); got.Code != "BBBBBBBB" {
		t.Fatalf("second code after collision = %q", got.Code)
	}
}

func TestSharedPlanJSON(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	noahToken := env.issueTokenForEmail(t, "noah@example.com")
	liamToken := env.issueTokenForEmail(t, "liam@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{Description: "Easy 5 km loop"})
	code := shareEvent(t, env, eventID, avaToken).Code

	// A member, a pending request and chat traffic must never reach the share view.
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), noahToken, map[string]string{"message": "secret intro from noah"})
	resp.Body.Close()
	noah, _ := env.repo.GetUserByEmail(context.Background(), "noah@example.com")
	resp = env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests/%d/approve", eventID, noah.ID), avaToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve: %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp = env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), liamToken, map[string]string{"message": "pending intro from liam"})
	resp.Body.Close()

	resp, body := getWithUA(t, env, "/api/share/"+code, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get share: %d %s", resp.StatusCode, body)
	}
	for _, leaked := range []string{"Noah", "Smith", "Liam", "secret intro", "pending intro", "joined the plan", "noah@example.com", "member", "request"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("share view leaks %q: %s", leaked, body)
		}
	}
	var share shareResponse
	if err := json.Unmarshal([]byte(body), &share); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if share.Code != code || share.State != "live" || !strings.HasSuffix(share.URL, "/p/"+code) {
		t.Fatalf("unexpected envelope: %+v", share)
	}
	var location, firstName, avatar string
	_ = json.Unmarshal(share.Event["location"], &location)
	_ = json.Unmarshal(share.Event["host_first_name"], &firstName)
	_ = json.Unmarshal(share.Event["host_avatar_url"], &avatar)
	if location != "Cubbon Park, Kasturba Rd, Bengaluru" {
		t.Fatalf("full address expected, got %q", location)
	}
	if firstName != "Ava" {
		t.Fatalf("host_first_name = %q", firstName)
	}
	if _, ok := share.Event["host_avatar_url"]; !ok {
		t.Fatalf("host_avatar_url missing")
	}

	// Same keys as one item of the public list, plus the two host fields.
	listResp := env.doRequest(t, http.MethodGet, "/api/events", "", nil)
	list := decodeJSON[struct {
		Data []map[string]json.RawMessage `json:"data"`
	}](t, listResp)
	var listItem map[string]json.RawMessage
	for _, item := range list.Data {
		if string(item["id"]) == fmt.Sprint(eventID) {
			listItem = item
		}
	}
	if listItem == nil {
		t.Fatalf("event missing from public list")
	}
	wantKeys := []string{"host_first_name", "host_avatar_url"}
	for key := range listItem {
		wantKeys = append(wantKeys, key)
	}
	gotKeys := []string{}
	for key := range share.Event {
		gotKeys = append(gotKeys, key)
	}
	sort.Strings(wantKeys)
	sort.Strings(gotKeys)
	if strings.Join(wantKeys, ",") != strings.Join(gotKeys, ",") {
		t.Fatalf("event keys differ from list item:\n got %v\nwant %v", gotKeys, wantKeys)
	}
	for key, value := range listItem {
		if key == "date_label" {
			continue
		}
		if string(share.Event[key]) != string(value) {
			t.Fatalf("event[%s] = %s, list has %s", key, share.Event[key], value)
		}
	}

	// Deleting the plan makes the link reveal nothing.
	resp = env.doRequest(t, http.MethodDelete, fmt.Sprintf("/api/events/%d", eventID), avaToken, nil)
	resp.Body.Close()
	resp, body = getWithUA(t, env, "/api/share/"+code, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted plan: status %d", resp.StatusCode)
	}
	if strings.Contains(body, "Sunday") || strings.Contains(body, "Cubbon") || strings.Contains(body, "Ava") {
		t.Fatalf("deleted plan leaks data: %s", body)
	}
	var notFound map[string]string
	_ = json.Unmarshal([]byte(body), &notFound)
	if notFound["code"] != "share_unavailable" {
		t.Fatalf("deleted plan code = %q", notFound["code"])
	}
	if resp, _ := getWithUA(t, env, "/api/share/zzzzzzzz", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown code: status %d", resp.StatusCode)
	}
}

func TestSharedPlanEndedState(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	past := time.Now().Add(-3 * time.Hour).UTC()
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{
		Title:       "Yesterday's run",
		EventDate:   past.Format("2006-01-02"),
		Time:        past.Format("15:04"),
		ScheduledAt: past.Format(time.RFC3339),
	})
	// Ended plans get no new link: the endpoint is public and takes plan IDs.
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/share", eventID), "", nil)
	rejected, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(rejected), `"code":"event_ended"`) {
		t.Fatalf("share ended plan: %d %s", resp.StatusCode, rejected)
	}
	var stored sql.NullString
	if err := env.db.QueryRow(`SELECT share_code FROM events WHERE id = ?;`, eventID).Scan(&stored); err != nil || stored.Valid {
		t.Fatalf("ended plan was given a code: %v %v", stored, err)
	}

	// A link shared while the plan was upcoming keeps working and shows the ended state.
	code := "endedPln"
	if _, err := env.db.Exec(`UPDATE events SET share_code = ? WHERE id = ?;`, code, eventID); err != nil {
		t.Fatalf("set share code: %v", err)
	}

	resp, body := getWithUA(t, env, "/api/share/"+code, "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `"state":"ended"`) {
		t.Fatalf("expected ended state: %d %s", resp.StatusCode, body)
	}
	resp, page := getWithUA(t, env, "/p/"+code, testIPhoneUA)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `<span class="badge">Plan ended</span>`) || !strings.Contains(page, "This plan has ended. See what else is on near you.") || !strings.Contains(page, "See what") {
		t.Fatalf("ended page: %d %s", resp.StatusCode, page)
	}
	if strings.Contains(page, ">Request to join<") {
		t.Fatalf("ended page still offers Request to join")
	}
	if strings.Contains(page, "data-app-link") || strings.Contains(page, "data-copy-link") {
		t.Fatalf("ended iOS page should go straight to the store without reopening or copying the ended plan")
	}
	// On desktop the QR code goes to the store (/p/app), not the ended plan.
	_, desk := getWithUA(t, env, "/p/"+code, testDesktopUA)
	if !strings.Contains(desk, "Scan with your phone camera to get weif") || !strings.Contains(desk, string(shareQRSVG("https://weifapp.com/p/app"))) {
		t.Fatalf("ended desktop QR should point at /p/app")
	}
}

func TestSharePageLiveTagsAndStates(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{
		EventDate:        "2030-12-15",
		Time:             "07:00",
		Description:      "Easy 5 km loop, then filter coffee.",
		Gender:           "Female",
		MinAge:           20,
		MaxAge:           35,
		AgeSelectionMode: "range",
	})
	code := shareEvent(t, env, eventID, "").Code

	resp, page := getWithUA(t, env, "/p/"+code+"/sunday-walk-and-talk", testIPhoneUA)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type %q", ct)
	}
	event, err := env.repo.GetEventByID(context.Background(), eventID)
	if err != nil {
		t.Fatalf("get event: %v", err)
	}
	for _, want := range []string{
		`<meta property="og:title" content="Sunday walk and talk">`,
		`<title>Sunday walk and talk · weif</title>`,
		`<meta property="og:description" content="15 Dec Sun, 7 AM · Cubbon Park · Group plan · Female · 20 - 35">`,
		`<meta property="og:image" content="https://weifapp.com/p/` + code + `/card.jpg?v=` + shareCardVersion(event) + `">`,
		`<meta property="og:image:secure_url" content="https://weifapp.com/p/` + code + `/card.jpg?v=` + shareCardVersion(event) + `">`,
		`<meta property="og:image:type" content="image/jpeg">`,
		`<meta property="og:image:width" content="1200">`,
		`<meta property="og:image:height" content="630">`,
		`<meta property="og:url" content="https://weifapp.com/p/` + code + `">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`Sunday walk and talk</h1>`,
		`<p class="host">Hosted by Ava</p>`,
		`Sun, 15 Dec · 7:00 AM`,
		`Cubbon Park, Kasturba Rd, Bengaluru`,
		`Group · Female · 20 - 35`,
		`Easy 5 km loop, then filter coffee.`,
		`>Request to join</a>`,
		`<main class="page phone live">`,
		`<h2>Plan details</h2>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(page, "apple-itunes-app") {
		t.Errorf("smart banner must be omitted without APP_STORE_ID")
	}
	if strings.Contains(page, "Johnson") {
		t.Errorf("page shows the host's full name")
	}

	t.Setenv("APP_STORE_ID", "6700000000")
	_, page = getWithUA(t, env, "/p/"+code, testIPhoneUA)
	if want := `<meta name="apple-itunes-app" content="app-id=6700000000, app-argument=https://weifapp.com/p/` + code + `">`; !strings.Contains(page, want) {
		t.Errorf("smart banner missing: want %s", want)
	}

	resp, page = getWithUA(t, env, "/p/zzzzzzzz", testIPhoneUA)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(page, "available anymore") {
		t.Fatalf("unavailable page: %d", resp.StatusCode)
	}
	if !strings.Contains(page, `href="https://apps.apple.com/app/id6700000000"`) {
		t.Errorf("unavailable page should still offer the app")
	}
	for _, leaked := range []string{"Sunday", "Cubbon", "Ava", "og:image\""} {
		if strings.Contains(page, leaked) {
			t.Errorf("unavailable page leaks %q", leaked)
		}
	}
}

func TestSharePagePlatformCTA(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{})
	code := shareEvent(t, env, eventID, "").Code

	_, ios := getWithUA(t, env, "/p/"+code, testIPhoneUA)
	if !strings.Contains(ios, `<a class="cta" href="/p/`+code+`/get?platform=ios" data-copy-link="https://weifapp.com/p/`+code+`" data-app-link="weif://p/`+code+`">Request to join</a>`) {
		t.Errorf("iOS CTA missing")
	}
	// Tapping the iOS CTA copies the plan link, tries weif://p/{code} directly,
	// and falls back to the App Store after 2s when the app does not open.
	for _, want := range []string{
		`navigator.clipboard`,
		`getAttribute("data-copy-link")`,
		`getAttribute("data-app-link")`,
		`removeAttribute("data-app-link")`,
		`"text/uri-list"`,
		`writeText(link)`,
		`catch (e)`,
		`2000`,
		`window.location.href = appLink`,
	} {
		if !strings.Contains(ios, want) {
			t.Errorf("iOS page missing app-open/clipboard handoff %q", want)
		}
	}

	_, android := getWithUA(t, env, "/p/"+code, testAndroidUA)
	intent := "intent://weifapp.com/p/" + code + "#Intent;scheme=https;package=com.whoelseisfree.app;S.browser_fallback_url=https%3A%2F%2Fweifapp.com%2Fp%2F" + code + "%2Fget%3Fplatform%3Dandroid;end"
	if !strings.Contains(android, `<a class="cta" href="`+intent+`">Request to join</a>`) {
		t.Errorf("Android intent CTA missing; want %s", intent)
	}

	if strings.Contains(android, "data-copy-link") || strings.Contains(android, "navigator.clipboard") {
		t.Errorf("android page should not copy the link")
	}

	_, desktop := getWithUA(t, env, "/p/"+code, testDesktopUA)
	if strings.Contains(desktop, "navigator.clipboard") {
		t.Errorf("desktop page should not copy the link")
	}
	if strings.Contains(desktop, `class="cta"`) {
		t.Errorf("desktop should show store buttons, not the phone CTA")
	}
	// Desktop gets the two-column card with a QR code for the plan link.
	for _, want := range []string{`<main class="desk live">`, `<aside class="get">`, `Get weif on your phone`, `<svg class="qr"`, `Scan with your phone camera to open this plan`} {
		if !strings.Contains(desktop, want) {
			t.Errorf("desktop missing %q", want)
		}
	}
	for name, page := range map[string]string{"iOS": ios, "Android": android} {
		if strings.Contains(page, `class="qr"`) || strings.Contains(page, `class="desk`) {
			t.Errorf("%s page should not show the desktop QR layout", name)
		}
		if !strings.Contains(page, `<main class="page phone live">`) {
			t.Errorf("%s page missing the phone layout", name)
		}
	}
	for _, want := range []string{`href="/p/` + code + `/get?platform=ios">App Store`, `href="/p/` + code + `/get?platform=android">Google Play`} {
		if !strings.Contains(desktop, want) {
			t.Errorf("desktop missing %q", want)
		}
	}
}

func TestShareStoreRedirectAndCounts(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{})
	code := shareEvent(t, env, eventID, "").Code
	t.Setenv("APP_STORE_ID", "6700000000")

	getWithUA(t, env, "/p/"+code, testIPhoneUA)
	getWithUA(t, env, "/p/"+code, testCrawlerUA)
	getWithUA(t, env, "/p/"+code, "facebookexternalhit/1.1")

	resp, _ := getWithUA(t, env, "/p/"+code+"/get?platform=ios", testIPhoneUA)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://apps.apple.com/app/id6700000000" {
		t.Fatalf("ios redirect: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = getWithUA(t, env, "/p/"+code+"/get?platform=android", testAndroidUA)
	wantPlay := "https://play.google.com/store/apps/details?id=com.whoelseisfree.app&referrer=plan%3D" + code
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != wantPlay {
		t.Fatalf("android redirect: %d %q want %q", resp.StatusCode, resp.Header.Get("Location"), wantPlay)
	}
	resp, _ = getWithUA(t, env, "/p/zzzzzzzz/get?platform=android", testAndroidUA)
	if resp.Header.Get("Location") != "https://play.google.com/store/apps/details?id=com.whoelseisfree.app" {
		t.Fatalf("unknown code redirect: %q", resp.Header.Get("Location"))
	}

	// /p/app (the unavailable page's QR code) picks the store from the phone.
	for ua, want := range map[string]string{
		testIPhoneUA:  "https://apps.apple.com/app/id6700000000",
		testAndroidUA: "https://play.google.com/store/apps/details?id=com.whoelseisfree.app",
		testDesktopUA: "https://weifapp.com",
	} {
		resp, _ = getWithUA(t, env, "/p/app", ua)
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
			t.Errorf("/p/app for %q: %d %q, want %q", ua, resp.StatusCode, resp.Header.Get("Location"), want)
		}
	}

	if got := queryCount(t, env.db, `SELECT COUNT(1) FROM share_link_events WHERE code = ? AND kind = 'page_view'`, code); got != 1 {
		t.Fatalf("page views = %d, want 1 (crawlers excluded)", got)
	}
	if got := queryCount(t, env.db, `SELECT COUNT(1) FROM share_link_events WHERE kind = 'store_click'`); got != 2 {
		t.Fatalf("store clicks = %d, want 2", got)
	}
	if got := queryCount(t, env.db, `SELECT COUNT(1) FROM share_link_events WHERE code = ? AND kind = 'store_click' AND platform = 'android'`, code); got != 1 {
		t.Fatalf("android store clicks = %d", got)
	}

	// The admin analytics summary reports the funnel.
	noahToken := env.issueTokenForEmail(t, "noah@example.com")
	resp = env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), noahToken, map[string]string{"message": "hi", "source": "share"})
	resp.Body.Close()
	window := analyticsQueryWindow{from: time.Now().UTC().AddDate(0, 0, -1), to: time.Now().UTC().AddDate(0, 0, 1)}
	summary, err := env.repo.BackendAnalyticsSummary(context.Background(), window, nil)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary.Shares.PageViews != 1 || summary.Shares.StoreClicks != 2 || summary.Shares.JoinRequestsShare != 1 {
		t.Fatalf("share summary = %+v", summary.Shares)
	}
}

func TestJoinRequestSourceStorage(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	cases := []struct {
		email string
		body  map[string]any
		want  string
	}{
		{"noah@example.com", map[string]any{"message": "hi", "source": "share"}, "share"},
		{"liam@example.com", map[string]any{"message": "hi", "source": "instagram"}, ""},
		{"sophia@example.com", map[string]any{"message": "hi", "source": 7}, ""},
	}
	for _, tc := range cases {
		eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{Title: "Source " + tc.email})
		token := env.issueTokenForEmail(t, tc.email)
		resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), token, tc.body)
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: join request status %d", tc.email, resp.StatusCode)
		}
		resp.Body.Close()
		var source *string
		if err := env.db.QueryRow(`SELECT source FROM conversation_join_requests WHERE event_id = ?`, eventID).Scan(&source); err != nil {
			t.Fatalf("read source: %v", err)
		}
		got := ""
		if source != nil {
			got = *source
		}
		if got != tc.want {
			t.Fatalf("%s: source = %q, want %q", tc.email, got, tc.want)
		}
	}
	// Requests without a source keep working.
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{Title: "No source"})
	resp := env.doRequest(t, http.MethodPost, fmt.Sprintf("/api/events/%d/chat/requests", eventID), env.issueTokenForEmail(t, "noah@example.com"), map[string]string{"message": "hi"})
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		t.Fatalf("no-source join request status %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestShareQRCodeEncodesPlanURL(t *testing.T) {
	svg := string(shareQRSVG("https://weifapp.com/p/AbCd1234"))
	if !strings.HasPrefix(svg, `<svg class="qr" viewBox="0 0 `) || !strings.Contains(svg, `<path fill="#111113" d="M`) {
		t.Fatalf("unexpected QR svg: %.120s", svg)
	}
	// Version 3 (29 modules) plus a 4-module quiet zone on each side.
	if !strings.Contains(svg, `viewBox="0 0 37 37"`) {
		t.Errorf("QR size: %.80s", svg)
	}
	// The top-left finder pattern starts at the quiet zone.
	if !strings.Contains(svg, `d="M4 4h7v1h-7z`) {
		t.Errorf("QR finder pattern missing: %.120s", svg)
	}
}

func TestShareCardJPEG(t *testing.T) {
	logo := loadShareLogo()
	if logo == nil || logo.Bounds().Dy() != shareCardLogoHeight || logo.Bounds().Dx() <= 0 {
		t.Fatalf("expected embedded share logo at height %d, got %v", shareCardLogoHeight, logo)
	}

	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	eventID := createShareTestEvent(t, env, avaToken, CreateEventParams{
		Title: "A really long plan title that has to wrap across several lines on the preview card 🎉",
	})
	code := shareEvent(t, env, eventID, "").Code

	for i := 0; i < 2; i++ { // second request is served from the disk cache
		resp, body := getWithUA(t, env, "/p/"+code+"/card.jpg?v=1", testCrawlerUA)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("card: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if !strings.Contains(resp.Header.Get("Cache-Control"), "max-age") {
			t.Fatalf("card cache-control: %q", resp.Header.Get("Cache-Control"))
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader([]byte(body)))
		if err != nil || cfg.Width != 1200 || cfg.Height != 630 {
			t.Fatalf("card size: %v %dx%d", err, cfg.Width, cfg.Height)
		}
	}
	// Links shared before the JPEG card point at card.png: same image.
	resp, body := getWithUA(t, env, "/p/"+code+"/card.png?v=old", testCrawlerUA)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("legacy card.png: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader([]byte(body))); err != nil {
		t.Fatalf("legacy card.png is not a JPEG: %v", err)
	}
	cached, _ := filepath.Glob(filepath.Join(os.Getenv("SHARE_CARDS_DIR"), code+"-*.jpg"))
	if len(cached) != 1 {
		t.Fatalf("expected one cached card, got %v", cached)
	}
	if resp, _ := getWithUA(t, env, "/p/zzzzzzzz/card.png", testCrawlerUA); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown card: %d", resp.StatusCode)
	}
}

func TestShareWellKnownFiles(t *testing.T) {
	env := setupShareTestEnv(t)

	if resp, _ := getWithUA(t, env, "/.well-known/apple-app-site-association", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("AASA without team id: %d", resp.StatusCode)
	}
	if resp, _ := getWithUA(t, env, "/.well-known/assetlinks.json", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("assetlinks without fingerprints: %d", resp.StatusCode)
	}

	t.Setenv("APPLE_TEAM_ID", "ABCDE12345")
	fp1 := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	fp2 := strings.TrimSuffix(strings.Repeat("0f:", 32), ":")
	t.Setenv("ANDROID_CERT_SHA256", fp1+", "+fp2+",not-a-fingerprint")

	resp, body := getWithUA(t, env, "/.well-known/apple-app-site-association", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("AASA: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var aasa struct {
		Applinks struct {
			Details []struct {
				AppIDs     []string            `json:"appIDs"`
				Components []map[string]string `json:"components"`
			} `json:"details"`
		} `json:"applinks"`
	}
	if err := json.Unmarshal([]byte(body), &aasa); err != nil {
		t.Fatalf("AASA json: %v", err)
	}
	if len(aasa.Applinks.Details) != 1 || aasa.Applinks.Details[0].AppIDs[0] != "ABCDE12345.com.whoelseisfree.app" || aasa.Applinks.Details[0].Components[0]["/"] != "/p/*" {
		t.Fatalf("AASA content: %s", body)
	}

	resp, body = getWithUA(t, env, "/.well-known/assetlinks.json", "")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("assetlinks: %d", resp.StatusCode)
	}
	var links []struct {
		Relation []string `json:"relation"`
		Target   struct {
			Namespace    string   `json:"namespace"`
			PackageName  string   `json:"package_name"`
			Fingerprints []string `json:"sha256_cert_fingerprints"`
		} `json:"target"`
	}
	if err := json.Unmarshal([]byte(body), &links); err != nil {
		t.Fatalf("assetlinks json: %v", err)
	}
	if len(links) != 1 || links[0].Target.PackageName != "com.whoelseisfree.app" || links[0].Target.Namespace != "android_app" ||
		len(links[0].Target.Fingerprints) != 2 || links[0].Target.Fingerprints[1] != strings.ToUpper(fp2) ||
		links[0].Relation[0] != "delegate_permission/common.handle_all_urls" {
		t.Fatalf("assetlinks content: %s", body)
	}
	for _, path := range []string{"/.well-known/apple-app-site-association", "/.well-known/assetlinks.json"} {
		headResp := env.doRequest(t, http.MethodHead, path, "", nil)
		headResp.Body.Close()
		if headResp.StatusCode != http.StatusOK {
			t.Fatalf("HEAD %s = %d, want 200", path, headResp.StatusCode)
		}
	}
}

func TestShareDisplayFormatting(t *testing.T) {
	legacy := &Event{GroupType: "Single", Gender: "Male", MinAge: 18, MaxAge: 60, EventDate: "2026-12-14", Time: "19:30"}
	if got := shareAudienceDetailLine(legacy); got != "1:1 · Male · All ages" {
		t.Errorf("legacy detail = %q", got)
	}
	if got := shareAudienceCardLine(legacy); got != "1:1 plan · Male" {
		t.Errorf("legacy card = %q", got)
	}
	s := parseShareSchedule(legacy)
	if s.pageDateTime() != "Mon, 14 Dec · 7:30 PM" || s.previewDateTime() != "14 Dec Mon, 7:30 PM" {
		t.Errorf("schedule = %q / %q", s.pageDateTime(), s.previewDateTime())
	}

	groups := &Event{GroupType: "Group", Gender: "Any", MinAge: 20, MaxAge: 35, AgeGroupIDs: AgeGroupIDs{"20-25", "30-35"}}
	if got := shareAudienceDetailLine(groups); got != "Group · All genders · 20 to 25 years, 30 to 35 years" {
		t.Errorf("groups detail = %q", got)
	}
	if got := shareAudienceCardLine(groups); got != "Group plan · 20-25, 30-35" {
		t.Errorf("groups card = %q", got)
	}

	openTop := &Event{GroupType: "Group", Gender: "any", MinAge: 25, MaxAge: 99, AgeSelectionMode: "range", Time: "12:00am", EventDate: "bad"}
	if got := shareAudienceDetailLine(openTop); got != "Group · All genders · 25+" {
		t.Errorf("open top detail = %q", got)
	}
	everyone := &Event{GroupType: "Group", Gender: "Any", MinAge: 18, MaxAge: 99, AgeSelectionMode: "range"}
	if shareAudienceCardLine(everyone) != "Group plan" || shareAudienceDetailLine(everyone) != "Group · All genders · All ages" {
		t.Errorf("unrestricted audience: %q / %q", shareAudienceCardLine(everyone), shareAudienceDetailLine(everyone))
	}
	if s := parseShareSchedule(openTop); s.pageDateTime() != "bad · 12:00 AM" {
		t.Errorf("fallback schedule = %q", s.pageDateTime())
	}
}

// WhatsApp drops og:images it considers too heavy, so a card drawn from a
// real catalog cover must stay well under 300 KB.
func TestShareFonts(t *testing.T) {
	env := setupShareTestEnv(t)
	avaToken := env.issueTokenForEmail(t, "ava@example.com")
	code := shareEvent(t, env, createShareTestEvent(t, env, avaToken, CreateEventParams{}), "").Code
	_, page := getWithUA(t, env, "/p/"+code, testIPhoneUA)

	for _, weight := range []string{"400", "500", "600"} {
		path := "/p/fonts/inter-" + weight + ".woff2"
		if !strings.Contains(page, "url("+path+")") {
			t.Errorf("page does not load %s", path)
		}
		resp, body := getWithUA(t, env, path, testIPhoneUA)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "font/woff2" {
			t.Fatalf("%s: %d %q", path, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		if got := resp.Header.Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
			t.Errorf("%s cache-control: %q", path, got)
		}
		if !strings.HasPrefix(body, "wOF2") {
			t.Errorf("%s is not a WOFF2 file", path)
		}
	}
	for _, path := range []string{"/p/fonts/inter-700.woff2", "/p/fonts/missing"} {
		if resp, _ := getWithUA(t, env, path, testIPhoneUA); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, resp.StatusCode)
		}
	}
}

func TestShareCardJPEGSizeWithRealCover(t *testing.T) {
	event := &Event{Title: "Badminton", CoverKey: defaultCoverKey}
	if !shareCoverExists(event) {
		t.Skip("catalog covers not fetched (go run ./cmd/covers-sync -fetch)")
	}
	data, err := renderShareCard(event)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != shareCardWidth || cfg.Height != shareCardHeight {
		t.Fatalf("card: %v %dx%d", err, cfg.Width, cfg.Height)
	}
	if len(data) >= 300*1024 {
		t.Fatalf("card is %d bytes; want < 300 KB", len(data))
	}
	t.Logf("card with cover: %d bytes", len(data))
}
