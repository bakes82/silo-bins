package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type capturedMultiWebhook struct {
	Path        string
	Headers     http.Header
	RawBody     []byte
	ParsedBody  map[string]any
}

func verifyHMACSignature(t *testing.T, secret string, rawBody []byte, headerVal string) {
	t.Helper()
	if !strings.HasPrefix(headerVal, "sha256=") {
		t.Fatalf("expected X-Silo-Signature with sha256= prefix, got %q", headerVal)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(headerVal), []byte(want)) {
		t.Fatalf("HMAC mismatch: got %q, want %q (body=%s)", headerVal, want, string(rawBody))
	}
}

func TestMultiDestinationWebhooksRoutingHMACRotateRedactionAndSSRF(t *testing.T) {
	baseNow := time.Date(2026, 8, 9, 18, 0, 0, 0, time.UTC) // Sunday 18:00 UTC
	svc, fake, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. SSRF guard blocks private/loopback URLs before allowPrivate is enabled.
	for _, badURL := range []string{
		"http://127.0.0.1:8080/hook",
		"http://localhost/hook",
		"http://10.0.0.5/hook",
		"http://169.254.169.254/latest/meta-data",
		"https://user:pass@discord.com/api/webhooks/1/2",
	} {
		_, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
			Name:    "Blocked",
			Type:    "auto",
			URL:     badURL,
			Enabled: true,
			Events:  []string{WebhookEventNewRequest},
		})
		assertServiceStatus(t, err, http.StatusBadRequest)
	}

	// Reject unsupported provider types (e.g. slack / ntfy).
	for _, badType := range []string{"slack", "ntfy", "telegram"} {
		_, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
			Name:    "Bad Provider",
			Type:    badType,
			URL:     "https://hooks.example.com/bin",
			Enabled: true,
			Events:  []string{WebhookEventNewRequest},
		})
		assertServiceStatus(t, err, http.StatusBadRequest)
	}

	// Spin up local capture server and enable private test webhooks.
	var capMu sync.Mutex
	var captured []capturedMultiWebhook
	failDiscord := false
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		capMu.Lock()
		shouldFail := failDiscord && strings.HasPrefix(r.URL.Path, "/discord")
		captured = append(captured, capturedMultiWebhook{
			Path:       r.URL.Path,
			Headers:    r.Header.Clone(),
			RawBody:    raw,
			ParsedBody: parsed,
		})
		capMu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	// 2. Create Destination #1: Discord for new_request + request_auto_moderated.
	discordURL := whSrv.URL + "/discord/secret-token-xyz"
	genTrue := true
	d1Res, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
		Name:                  "Family Discord",
		Type:                  "discord",
		URL:                   discordURL,
		Enabled:               true,
		Events:                []string{WebhookEventNewRequest, WebhookEventRequestAutoMod},
		GenerateSigningSecret: &genTrue, // ignored for Discord!
		WeeklyDigestEnabled:   false,
		WeeklyDigestDay:       0,
		WeeklyDigestHour:      18,
		WeeklyDigestTimezone:  "UTC",
	})
	if err != nil {
		t.Fatalf("CreateWebhookDestination(discord): %v", err)
	}
	if !strings.HasPrefix(d1Res.Destination.ID, "wh_") || d1Res.Destination.Type != "discord" {
		t.Fatalf("unexpected discord dest: %+v", d1Res.Destination)
	}
	if d1Res.SigningSecret != "" || d1Res.Destination.HasSigningSecret {
		t.Fatalf("Discord destination must not have a signing secret: %+v", d1Res)
	}
	if !d1Res.Destination.HasURL || d1Res.Destination.URLHost != "127.0.0.1" {
		t.Fatalf("expected has_url=true url_host=127.0.0.1, got %+v", d1Res.Destination)
	}

	// Rotate secret on Discord destination MUST return 400!
	_, err = svc.RotateWebhookDestinationSecret(ctx, bin.ID, d1Res.Destination.ID, sarah)
	assertServiceStatus(t, err, http.StatusBadRequest)

	// 3. Create Destination #2: Generic HMAC for time_stop + sharing_alert.
	genericURL := whSrv.URL + "/generic/ops-receiver-secret"
	d2Res, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
		Name:                  "Ops Automation",
		Type:                  "generic",
		URL:                   genericURL,
		Enabled:               true,
		Events:                []string{WebhookEventTimeStop, WebhookEventSharingAlert},
		GenerateSigningSecret: &genTrue,
		WeeklyDigestEnabled:   true,
		WeeklyDigestDay:       0,
		WeeklyDigestHour:      18,
		WeeklyDigestTimezone:  "UTC",
	})
	if err != nil {
		t.Fatalf("CreateWebhookDestination(generic): %v", err)
	}
	origSecret := d2Res.SigningSecret
	if !strings.HasPrefix(origSecret, "whsec_") || !d2Res.Destination.HasSigningSecret {
		t.Fatalf("expected one-time signing secret on generic create, got %+v", d2Res)
	}

	// 4. Verify signing_secret & full URLs NEVER appear in GET /webhooks or BinOverview!
	whView, err := svc.GetBinWebhooks(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks: %v", err)
	}
	if len(whView.Destinations) != 2 {
		t.Fatalf("expected 2 destinations, got %d", len(whView.Destinations))
	}
	if len(whView.EventCatalog) != 17 {
		t.Fatalf("expected 17 real-time events in EventCatalog, got %d", len(whView.EventCatalog))
	}
	rawWH, _ := json.Marshal(whView)
	for _, secret := range []string{origSecret, "secret-token-xyz", "ops-receiver-secret"} {
		if strings.Contains(string(rawWH), secret) {
			t.Fatalf("GetBinWebhooks leaked %q in JSON: %s", secret, string(rawWH))
		}
	}

	ov, err := svc.GetBinOverview(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinOverview: %v", err)
	}
	rawOV, _ := json.Marshal(ov)
	for _, secret := range []string{origSecret, "secret-token-xyz", "ops-receiver-secret"} {
		if strings.Contains(string(rawOV), secret) {
			t.Fatalf("BinOverview leaked %q in JSON: %s", secret, string(rawOV))
		}
	}

	// 5. Verify selective routing:
	//    - request_auto_moderated -> ONLY Discord (#1)
	//    - time_stop & sharing_alert -> ONLY Generic HMAC (#2) with valid HMAC-SHA256!
	svc.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventRequestAutoMod, "req-1", 0, webhookMessage{
		Title:       "Request Auto-Approved: Inception",
		Description: "Auto-approved by rule",
	})
	_ = svc.FlushWebhooks(ctx)
	svc.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventTimeStop, "sess-1", 0, webhookMessage{
		Title:       "Time Controls Stopped Playback: maya",
		Description: "Daily limit reached",
	})
	_ = svc.FlushWebhooks(ctx)
	svc.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventSharingAlert, "live:3", 0, webhookMessage{
		Title:       "Simultaneous Multi-IP Playback: david",
		Description: "2 distinct IPs",
	})
	_ = svc.FlushWebhooks(ctx)

	capMu.Lock()
	batch1 := slices.Clone(captured)
	captured = nil
	capMu.Unlock()

	if len(batch1) != 3 {
		t.Fatalf("expected exactly 3 routed deliveries, got %d: %+v", len(batch1), batch1)
	}
	// Delivery 0: Discord only (request_auto_moderated)
	if batch1[0].Path != "/discord/secret-token-xyz" {
		t.Fatalf("expected request_auto_moderated routed ONLY to discord, got path %q", batch1[0].Path)
	}
	if batch1[0].ParsedBody["username"] != "Silo Bins" {
		t.Fatalf("expected Discord username Silo Bins, got %+v", batch1[0].ParsedBody)
	}
	if am, ok := batch1[0].ParsedBody["allowed_mentions"].(map[string]any); !ok || am["parse"] == nil {
		t.Fatalf("expected Discord allowed_mentions.parse=[], got %+v", batch1[0].ParsedBody)
	}
	// Delivery 1 & 2: Generic HMAC only (time_stop, sharing_alert)
	for idx, wantEv := range []string{WebhookEventTimeStop, WebhookEventSharingAlert} {
		c := batch1[idx+1]
		if c.Path != "/generic/ops-receiver-secret" {
			t.Fatalf("expected %s routed ONLY to generic, got path %q", wantEv, c.Path)
		}
		if c.Headers.Get("X-Silo-Event") != wantEv {
			t.Fatalf("X-Silo-Event = %q, want %q", c.Headers.Get("X-Silo-Event"), wantEv)
		}
		if c.Headers.Get("X-Silo-Delivery-Id") == "" {
			t.Fatalf("missing X-Silo-Delivery-Id header")
		}
		if c.Headers.Get("X-Silo-Webhook-Id") != d2Res.Destination.ID {
			t.Fatalf("X-Silo-Webhook-Id = %q, want %q", c.Headers.Get("X-Silo-Webhook-Id"), d2Res.Destination.ID)
		}
		verifyHMACSignature(t, origSecret, c.RawBody, c.Headers.Get("X-Silo-Signature"))
	}

	// 6. Rotate signing secret and confirm new HMAC signs subsequent payloads!
	rotRes, err := svc.RotateWebhookDestinationSecret(ctx, bin.ID, d2Res.Destination.ID, sarah)
	if err != nil {
		t.Fatalf("RotateWebhookDestinationSecret: %v", err)
	}
	rotatedSecret := rotRes.SigningSecret
	if !strings.HasPrefix(rotatedSecret, "whsec_") || rotatedSecret == origSecret {
		t.Fatalf("expected fresh rotated secret != origSecret, got %q", rotatedSecret)
	}
	testRes, err := svc.TestWebhookDestination(ctx, bin.ID, d2Res.Destination.ID, sarah)
	if err != nil || !testRes.OK || testRes.HTTPStatus != http.StatusOK {
		t.Fatalf("TestWebhookDestination(generic) = %+v err=%v", testRes, err)
	}
	capMu.Lock()
	if len(captured) != 1 {
		t.Fatalf("expected 1 test capture, got %d", len(captured))
	}
	verifyHMACSignature(t, rotatedSecret, captured[0].RawBody, captured[0].Headers.Get("X-Silo-Signature"))
	captured = nil
	capMu.Unlock()

	// 7. Blank URL on UpdateWebhookDestination preserves stored URL; new URL resets failure streak.
	capMu.Lock()
	failDiscord = true
	capMu.Unlock()
	failRes, err := svc.TestWebhookDestination(ctx, bin.ID, d1Res.Destination.ID, sarah)
	if err != nil || failRes.OK || failRes.Destination == nil || failRes.Destination.ConsecutiveFailures != 1 {
		t.Fatalf("expected failed test incrementing ConsecutiveFailures=1, got %+v err=%v", failRes, err)
	}
	// Update name with blank URL -> preserves URL and keeps failure count.
	updKeep, err := svc.UpdateWebhookDestination(ctx, bin.ID, d1Res.Destination.ID, sarah, WebhookDestinationInput{
		Name:                 "Family Discord Renamed",
		Type:                 "discord",
		URL:                  "", // blank preserves existing URL
		Enabled:              true,
		Events:               []string{WebhookEventNewRequest},
		WeeklyDigestDay:      0,
		WeeklyDigestHour:     18,
		WeeklyDigestTimezone: "UTC",
	})
	if err != nil || !updKeep.Destination.HasURL || updKeep.Destination.Name != "Family Discord Renamed" || updKeep.Destination.ConsecutiveFailures != 1 {
		t.Fatalf("blank URL update unexpected: %+v err=%v", updKeep, err)
	}
	// Update with a new URL -> resets ConsecutiveFailures & LastError!
	updNewURL, err := svc.UpdateWebhookDestination(ctx, bin.ID, d1Res.Destination.ID, sarah, WebhookDestinationInput{
		Name:                 "Family Discord Renamed",
		Type:                 "discord",
		URL:                  whSrv.URL + "/discord/rotated-url",
		Enabled:              true,
		Events:               []string{WebhookEventNewRequest},
		WeeklyDigestDay:      0,
		WeeklyDigestHour:     18,
		WeeklyDigestTimezone: "UTC",
	})
	if err != nil || updNewURL.Destination.ConsecutiveFailures != 0 || updNewURL.Destination.LastError != "" {
		t.Fatalf("URL change should reset failure streak, got %+v err=%v", updNewURL, err)
	}

	// 8. Enforce max 10 destinations per Bin cap (we have 2 already -> add 8 more -> 11th fails 400).
	for i := 3; i <= 10; i++ {
		if _, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
			Name:                 "Dest #" + string(rune('0'+i%10)),
			Type:                 "generic",
			URL:                  whSrv.URL + "/extra",
			Enabled:              true,
			Events:               []string{WebhookEventCollectionSync},
			WeeklyDigestTimezone: "UTC",
		}); err != nil {
			t.Fatalf("create dest %d failed: %v", i, err)
		}
	}
	_, err = svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
		Name:                 "Dest #11 Too Many",
		Type:                 "generic",
		URL:                  whSrv.URL + "/extra11",
		Enabled:              true,
		Events:               []string{WebhookEventCollectionSync},
		WeeklyDigestTimezone: "UTC",
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// 9. Suppress unused fake warning while checking AllowInsights gating on digest.
	_ = fake
}

func TestAll15WebhookEventsCoverageAndDigestEnrichment(t *testing.T) {
	// Sunday 2026-08-09 18:00 UTC
	baseNow := time.Date(2026, 8, 9, 18, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(baseNow)
	baseHandler := fake.handler()
	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/api/v2/admin/sessions/") && r.Method == http.MethodPost && (strings.HasSuffix(p, "/terminate") || strings.HasSuffix(p, "/message")):
			w.WriteHeader(http.StatusOK)
			return
		case strings.HasPrefix(p, "/api/v2/admin/requests/") && r.Method == http.MethodPost && (strings.HasSuffix(p, "/approve") || strings.HasSuffix(p, "/decline")):
			id := strings.TrimPrefix(p, "/api/v2/admin/requests/")
			id = strings.TrimSuffix(strings.TrimSuffix(id, "/approve"), "/decline")
			fake.mu.Lock()
			for i := range fake.requests {
				if fake.requests[i].ID == id {
					if strings.HasSuffix(p, "/approve") {
						fake.requests[i].State = "approved"
						fake.requests[i].Status = "approved"
					} else {
						fake.requests[i].State = "declined"
						fake.requests[i].Status = "declined"
					}
				}
			}
			fake.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/collections") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/collections") && r.Method == http.MethodPost && strings.HasSuffix(p, "/items/batch"):
			_ = json.NewEncoder(w).Encode(map[string]any{"added": []string{"movie:1"}, "skipped": []any{}})
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/collections") && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "mcol-1", "name": "Friday Picks"})
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/collections") && (r.Method == http.MethodPut || r.Method == http.MethodPatch):
			w.WriteHeader(http.StatusOK)
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/sections/settings") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "continue_watching", "title": "Continue Watching", "section_type": "continue_watching", "position": 0}},
			})
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/sections") && r.Method == http.MethodPut:
			w.WriteHeader(http.StatusOK)
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/login-sessions") && r.Method == http.MethodDelete:
			_ = json.NewEncoder(w).Encode(map[string]any{"revoked": 1})
			return
		}
		baseHandler.ServeHTTP(w, r)
	}))
	defer siloSrv.Close()

	svc, err := New(Config{
		SiloBaseURL: siloSrv.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	curNow := baseNow
	nowPtr := &curNow
	svc.setClock(func() time.Time { return *nowPtr })

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            12,
		BudgetMode:             store.BudgetModeOversubscribed,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
		DormantAutoDisableDays: 30,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	var capMu sync.Mutex
	var captured []capturedMultiWebhook
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		capMu.Lock()
		captured = append(captured, capturedMultiWebhook{
			Path:       r.URL.Path,
			Headers:    r.Header.Clone(),
			RawBody:    raw,
			ParsedBody: parsed,
		})
		capMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	allEvents := make([]string, 0, 14)
	for _, desc := range WebhookEventCatalog() {
		allEvents = append(allEvents, desc.ID)
	}
	genTrue := true
	destRes, err := svc.CreateWebhookDestination(ctx, bin.ID, sarah, WebhookDestinationInput{
		Name:                  "Firehose Receiver",
		Type:                  "generic",
		URL:                   whSrv.URL + "/all",
		Enabled:               true,
		Events:                allEvents,
		GenerateSigningSecret: &genTrue,
		WeeklyDigestEnabled:   true,
		WeeklyDigestDay:       0,  // Sunday
		WeeklyDigestHour:      18, // 18:00 UTC -> matches baseNow!
		WeeklyDigestTimezone:  "UTC",
	})
	if err != nil {
		t.Fatalf("CreateWebhookDestination: %v", err)
	}

	// Seed rich history for:
	// - TopBingeSummary (3 consecutive episodes of Severance by david)
	// - Repeat heavy transcoder (david has 2 transcode sessions)
	// - Dormant user (maya has CreatedAt 60d ago and no LastLoginAt -> dormant sweep!)
	epDur := 2700.0
	s1, e1, e2, e3 := 1, 1, 2, 3
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "b1", UserID: "3", Username: "david", MediaItemID: "ep-1", MediaType: "episode",
			SeriesTitle: "Severance", MediaTitle: "Good News About Hell", SeasonNumber: &s1, EpisodeNumber: &e1,
			PlayMethod: "transcode", VideoDecision: strPtr("transcode"), AdaptationReasons: []string{"subtitle_burn_in"},
			ClientName: strPtr("Chrome Web"),
			StartedAt:  baseNow.Add(-5 * time.Hour).Format(time.RFC3339),
			EndedAt:    baseNow.Add(-255 * time.Minute).Format(time.RFC3339), PlayedSeconds: &epDur,
		},
		{
			SessionID: "b2", UserID: "3", Username: "david", MediaItemID: "ep-2", MediaType: "episode",
			SeriesTitle: "Severance", MediaTitle: "Half Loop", SeasonNumber: &s1, EpisodeNumber: &e2,
			PlayMethod: "transcode", VideoDecision: strPtr("transcode"), AdaptationReasons: []string{"subtitle_burn_in"},
			ClientName: strPtr("Chrome Web"),
			StartedAt:  baseNow.Add(-250 * time.Minute).Format(time.RFC3339),
			EndedAt:    baseNow.Add(-205 * time.Minute).Format(time.RFC3339), PlayedSeconds: &epDur,
		},
		{
			SessionID: "b3", UserID: "3", Username: "david", MediaItemID: "ep-3", MediaType: "episode",
			SeriesTitle: "Severance", MediaTitle: "In Perpetuity", SeasonNumber: &s1, EpisodeNumber: &e3,
			PlayMethod: "direct_play", ClientName: strPtr("Apple TV"),
			StartedAt:  baseNow.Add(-200 * time.Minute).Format(time.RFC3339),
			EndedAt:    baseNow.Add(-155 * time.Minute).Format(time.RFC3339), PlayedSeconds: &epDur,
		},
	}
	u4 := fake.users[4]
	u4.CreatedAt = baseNow.Add(-60 * 24 * time.Hour).Format(time.RFC3339)
	fake.users[4] = u4
	fake.mu.Unlock()

	// 1. member_joined (CreateMember + CreateGuestPass -> verify 1 event each, no double-fire!)
	if _, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "alice", Email: "alice@example.com", Password: "Password123!", AccessGroupID: 10,
	}); err != nil {
		t.Fatalf("CreateMember: %v", err)
	}
	if _, err := svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label: "Weekend Guest", AccessGroupID: 10, DurationHours: 24,
	}); err != nil {
		t.Fatalf("CreateGuestPass: %v", err)
	}
	_ = svc.FlushWebhooks(ctx)
	capMu.Lock()
	memberJoinedCount := 0
	for _, c := range captured {
		if c.Headers.Get("X-Silo-Event") == WebhookEventMemberJoined {
			memberJoinedCount++
		}
	}
	capMu.Unlock()
	if memberJoinedCount != 2 {
		t.Fatalf("expected exactly 2 member_joined events (1 CreateMember + 1 CreateGuestPass, no duplicate!), got %d", memberJoinedCount)
	}

	// 2. timed_pass (grant + revoke)
	tp, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, ProfileID: "p-maya", Kind: "title_unlock",
		TitleID: "movie:100", TitleName: "Spider-Verse", DurationHours: 2,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass: %v", err)
	}
	if _, err := svc.RevokeBinTimedPass(ctx, bin.ID, tp.ID, sarah); err != nil {
		t.Fatalf("RevokeBinTimedPass: %v", err)
	}

	// 3. time_adjusted (AdjustTimeRuleBudgetWithNote + SetTimeRuleFreeze) & time_stop + time_warning
	tr, err := svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name:                  "Kids Daily Cap",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "user",
		TargetUserID:          4,
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
		EnforcementMode:       "stop_all",
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	if _, err := svc.AdjustTimeRuleBudgetWithNote(ctx, bin.ID, tr.ID, 30, false, "Finished homework", sarah); err != nil {
		t.Fatalf("AdjustTimeRuleBudgetWithNote: %v", err)
	}
	// Trigger time_warning with an active session for maya having 10m left (80m watched out of 90m effective limit).
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-maya-warn", UserID: "4", Username: "maya", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Bluey", PlayMethod: "direct_play", FileDuration: 1800, PositionSeconds: 300,
			StartedAt: baseNow.Add(-80 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()
	if _, err := svc.EnforceBinTimeControls(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("EnforceBinTimeControls (warn): %v", err)
	}
	// Freeze the rule -> triggers time_adjusted (freeze) AND time_stop (terminates sess-maya-warn)!
	if _, err := svc.SetTimeRuleFreeze(ctx, bin.ID, tr.ID, 60, "Dinner time", sarah); err != nil {
		t.Fatalf("SetTimeRuleFreeze: %v", err)
	}
	// Unfreeze the rule.
	if _, err := svc.SetTimeRuleFreeze(ctx, bin.ID, tr.ID, 0, "", sarah); err != nil {
		t.Fatalf("SetTimeRuleFreeze(unfreeze): %v", err)
	}

	// 4. stream_stopped (StopBinSession)
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-david-1", UserID: "3", Username: "david", ProfileID: "p-david",
			MediaTitle: "Dune", PlayMethod: "direct_play",
			StartedAt: baseNow.Add(-10 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()
	if err := svc.StopBinSession(ctx, bin.ID, "sess-david-1", "Bandwidth needed", sarah); err != nil {
		t.Fatalf("StopBinSession: %v", err)
	}

	// 5. home_schedule (activate & restore)
	sched, err := svc.CreateScheduledHomeLayout(ctx, bin.ID, sarah, ScheduledHomeLayoutInput{
		Name: "Halloween", Enabled: true, StartDate: "2026-10-25", EndDate: "2026-11-01", Timezone: "UTC",
		Rows: []store.HomeRowConfig{{ID: "continue_watching", SectionID: "continue_watching", Title: "Continue Watching", Visible: true}},
	})
	if err != nil {
		t.Fatalf("CreateScheduledHomeLayout: %v", err)
	}
	if _, err := svc.ActivateScheduledHomeLayout(ctx, bin.ID, sched.ID, sarah); err != nil {
		t.Fatalf("ActivateScheduledHomeLayout: %v", err)
	}
	if _, err := svc.RestoreDefaultHomeLayout(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("RestoreDefaultHomeLayout: %v", err)
	}

	// 6. collection_sync (CreateCollection + SyncCollection)
	col, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title: "Friday Picks", ItemIDs: []string{"movie:1"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if _, err := svc.SyncCollection(ctx, bin.ID, col.ID, sarah); err != nil {
		t.Fatalf("SyncCollection: %v", err)
	}

	// 7. member_lifecycle (dormant sweep on maya)
	if _, err := svc.SweepBinLifecycle(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("SweepBinLifecycle: %v", err)
	}

	// 8. request_auto_moderated + new_request + pool_saturated + sharing_alert + transcode_coach + weekly_digest!
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name: "Auto-Approve David Movies", Enabled: true, Priority: 10, Action: "approve",
		ScopeKind: "user", TargetUserID: 3, MediaType: "movie",
	}); err != nil {
		t.Fatalf("CreateRequestAutoRule: %v", err)
	}

	// First tick initializes seenPendingReqs with req-old; also fires transcode_coach & weekly_digest!
	fake.mu.Lock()
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-old", RequestedByUserID: "2", MediaType: "series", Title: "Old Series", State: "pending", Status: "pending"},
	}
	fake.sessions = nil
	fake.mu.Unlock()
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	// Second tick: add req-auto (movie by david -> request_auto_moderated), req-manual (series by sarah -> new_request),
	// and saturate pool (4/4 streams) with david streaming from 2 IPs simultaneously (pool_saturated + sharing_alert)!
	fake.mu.Lock()
	fake.requests = append(fake.requests,
		siloclient.MediaRequest{ID: "req-auto", RequestedByUserID: "3", MediaType: "movie", Title: "Arrival", State: "pending", Status: "pending"},
		siloclient.MediaRequest{ID: "req-manual", RequestedByUserID: "2", MediaType: "series", Title: "Silo", State: "pending", Status: "pending"},
	)
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "p1", UserID: "3", ClientIP: "203.0.113.1", PlayMethod: "direct_play"},
		{SessionID: "p2", UserID: "3", ClientIP: "198.51.100.2", PlayMethod: "direct_play"},
		{SessionID: "p3", UserID: "2", ClientIP: "203.0.113.1", PlayMethod: "direct_play"},
		{SessionID: "p4", UserID: "2", ClientIP: "203.0.113.1", PlayMethod: "direct_play"},
	}
	fake.mu.Unlock()
	*nowPtr = baseNow.Add(2 * time.Minute)
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	// Verify ALL 15 events were delivered with valid HMAC signatures!
	seenEvents := make(map[string]int)
	capMu.Lock()
	for _, c := range captured {
		ev := c.Headers.Get("X-Silo-Event")
		seenEvents[ev]++
		verifyHMACSignature(t, destRes.SigningSecret, c.RawBody, c.Headers.Get("X-Silo-Signature"))
	}
	capMu.Unlock()

	wantAll15 := []string{
		WebhookEventNewRequest,
		WebhookEventRequestAutoMod,
		WebhookEventTimeStop,
		WebhookEventTimeWarning,
		WebhookEventTimeAdjusted,
		WebhookEventStreamStopped,
		WebhookEventPoolSaturated,
		WebhookEventSharingAlert,
		WebhookEventTranscodeCoach,
		WebhookEventMemberJoined,
		WebhookEventMemberLifecycle,
		WebhookEventTimedPass,
		WebhookEventHomeSchedule,
		WebhookEventCollectionSync,
		WebhookEventWeeklyDigest,
	}
	for _, ev := range wantAll15 {
		if seenEvents[ev] == 0 {
			t.Errorf("missing expected webhook event %q (got counts: %+v)", ev, seenEvents)
		}
	}
	// Verify transcode_coach obeyed 24h cooldown across two watchdog ticks!
	if seenEvents[WebhookEventTranscodeCoach] != 1 {
		t.Fatalf("expected transcode_coach fired once (24h cooldown), got %d", seenEvents[WebhookEventTranscodeCoach])
	}

	// Verify enriched WeeklyDigestPreview includes TopBingeSummary and KilledStreamsCount!
	whView, err := svc.GetBinWebhooks(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks: %v", err)
	}
	if whView.WeeklyDigestPreview == nil {
		t.Fatalf("expected non-nil WeeklyDigestPreview")
	}
	if !strings.Contains(whView.WeeklyDigestPreview.TopBingeSummary, "Severance") || !strings.Contains(whView.WeeklyDigestPreview.TopBingeSummary, "3 episodes") {
		t.Fatalf("expected enriched TopBingeSummary for Severance binge, got %q", whView.WeeklyDigestPreview.TopBingeSummary)
	}
	if whView.WeeklyDigestPreview.KilledStreamsCount < 2 {
		t.Fatalf("expected KilledStreamsCount >= 2 (freeze stop + manual stop), got %d", whView.WeeklyDigestPreview.KilledStreamsCount)
	}

	// Verify RequiresInsights events (sharing_alert, transcode_coach) are SKIPPED when AllowInsights=false!
	if _, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:          bin.Name,
		AccessGroupID: bin.AccessGroupID,
		ManagerUserIDs: []int{2},
		MaxAccounts:   12,
		AllowInsights: false,
	}); err != nil {
		t.Fatalf("disable AllowInsights: %v", err)
	}
	capMu.Lock()
	captured = nil
	capMu.Unlock()
	svc.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventSharingAlert, "gated-1", 0, webhookMessage{Title: "Should skip"})
	svc.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventTranscodeCoach, "gated-2", 0, webhookMessage{Title: "Should skip"})
	_ = svc.FlushWebhooks(ctx)
	capMu.Lock()
	if len(captured) != 0 {
		t.Fatalf("expected RequiresInsights events skipped when AllowInsights=false, got %d", len(captured))
	}
	capMu.Unlock()
	// Manual digest send on destination also forbidden for non-admin when AllowInsights=false!
	_, err = svc.SendWebhookDestinationDigestNow(ctx, bin.ID, destRes.Destination.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)
}

func TestLegacyWebhookAutoMigrationAndDeletionNoResurrection(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 8, 9, 12, 0, 0, 0, time.UTC)

	// Persist a legacy bins.json with ONLY the old single-webhook config (no webhook_destinations).
	legacyState := map[string]any{
		"bins": []map[string]any{
			{
				"id":              "bin_legacy1",
				"name":            "Legacy Bin",
				"access_group_id": 10,
				"manager_user_ids": []int{2},
				"max_accounts":    8,
				"allow_insights":  true,
				"insights_configured": true,
				"webhook": map[string]any{
					"enabled":               true,
					"url":                   "https://discord.com/api/webhooks/12345/supersecret",
					"format":                "auto",
					"notify_pool_full":      true,
					"notify_new_request":    true,
					"notify_pass_expired":   true,
					"notify_guest_expired":  true,
					"notify_sharing_alert":  true,
					"weekly_digest_enabled": true,
					"digest_day":            0,
					"digest_hour":           18,
					"digest_timezone":       "America/New_York",
				},
				"created_at": now.Format(time.RFC3339),
				"updated_at": now.Format(time.RFC3339),
			},
		},
	}
	raw, err := json.MarshalIndent(legacyState, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "bins.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// Re-open store via Service and inspect migrated destination.
	fake := newPFFakeSilo(now)
	siloSrv := httptest.NewServer(fake.handler())
	defer siloSrv.Close()

	svc, err := New(Config{SiloBaseURL: siloSrv.URL, APIKey: "k", DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	wh, err := svc.GetBinWebhooks(context.Background(), "bin_legacy1", sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks: %v", err)
	}
	if len(wh.Destinations) != 1 {
		t.Fatalf("expected 1 migrated destination, got %d", len(wh.Destinations))
	}
	d := wh.Destinations[0]
	if d.Type != "discord" || d.URLHost != "discord.com" || !d.HasURL || !d.Enabled {
		t.Fatalf("unexpected migrated destination: %+v", d)
	}
	if !d.WeeklyDigestEnabled || d.WeeklyDigestTimezone != "America/New_York" || d.WeeklyDigestHour != 18 {
		t.Fatalf("expected digest schedule preserved, got %+v", d)
	}
	for _, wantEv := range []string{
		WebhookEventNewRequest,
		WebhookEventPoolSaturated,
		WebhookEventSharingAlert,
		WebhookEventMemberLifecycle,
		WebhookEventTimedPass,
	} {
		if !slices.Contains(d.Events, wantEv) {
			t.Fatalf("migrated destination missing %q in %v", wantEv, d.Events)
		}
	}

	// Delete the migrated destination and reopen store from disk -> MUST stay deleted (no resurrection)!
	if err := svc.DeleteWebhookDestination(context.Background(), "bin_legacy1", d.ID, sarah); err != nil {
		t.Fatalf("DeleteWebhookDestination: %v", err)
	}
	reopened, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	binAfter, err := reopened.GetBin("bin_legacy1")
	if err != nil {
		t.Fatalf("GetBin: %v", err)
	}
	if len(binAfter.WebhookDestinations) != 0 || binAfter.Webhook.URL != "" {
		t.Fatalf("deleted legacy destination resurrected! dests=%+v legacy=%+v", binAfter.WebhookDestinations, binAfter.Webhook)
	}
}
