package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestDeviceClassificationAndKey(t *testing.T) {
	cases := []struct {
		name     string
		deviceID string
		client   string
		platform string
		want     string
	}{
		{"Android TV must be TV not mobile", "dev-1", "Silo Android TV", "Android TV", store.DeviceCategoryTV},
		{"Fire TV must be TV not mobile", "fire-stick", "Silo Fire TV", "Android", store.DeviceCategoryTV},
		{"Apple TV", "atv-lr", "Apple TV", "tvOS", store.DeviceCategoryTV},
		{"Roku", "roku-1", "Roku Ultra", "Roku", store.DeviceCategoryTV},
		{"Samsung Tizen", "tv-01", "Samsung TV", "Tizen", store.DeviceCategoryTV},
		{"PlayStation 5", "ps5-lr", "PS5", "PlayStation", store.DeviceCategoryTV},
		{"iPad", "ipad-emma", "Silo iPad", "iOS", store.DeviceCategoryMobileTablet},
		{"iPhone", "iphone-15", "Silo iPhone", "iOS", store.DeviceCategoryMobileTablet},
		{"Android Phone", "pixel-8", "Silo Mobile", "Android", store.DeviceCategoryMobileTablet},
		{"Windows Desktop", "win-pc", "Silo Desktop", "Windows", store.DeviceCategoryDesktop},
		{"macOS Electron", "mac-pro", "Silo", "macOS", store.DeviceCategoryDesktop},
		{"Chrome Web", "web-1", "Chrome", "Web", store.DeviceCategoryWeb},
		{"Safari Web", "", "Safari", "Browser", store.DeviceCategoryWeb},
		{"Unknown fallback", "", "", "", store.DeviceCategoryWeb},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyDeviceCategory(tc.deviceID, tc.client, tc.platform)
			if got != tc.want {
				t.Fatalf("ClassifyDeviceCategory(%q, %q, %q) = %q, want %q", tc.deviceID, tc.client, tc.platform, got, tc.want)
			}
		})
	}

	if got := BuildDeviceKey(3, "  iPad-Emma/Bedroom \n", "Silo iPad", "iOS"); got != "3:ipad-emma_bedroom" {
		t.Fatalf("BuildDeviceKey with deviceID = %q, want 3:ipad-emma_bedroom", got)
	}
	if got := BuildDeviceKey(3, "   ", "Silo iPad", "iOS"); got != "3:silo_ipad|ios" {
		t.Fatalf("BuildDeviceKey fallback = %q, want 3:silo_ipad|ios", got)
	}
	if got := BuildDeviceKey(3, "", "", ""); got != "3:unknown" {
		t.Fatalf("BuildDeviceKey empty = %q, want 3:unknown", got)
	}
	longID := strings.Repeat("a", 200)
	longKey := BuildDeviceKey(7, longID, "", "")
	if len(longKey) != len("7:")+120 {
		t.Fatalf("BuildDeviceKey length cap failed: len=%d key=%q", len(longKey), longKey)
	}

	if got := formatRawDeviceName("550e8400-e29b-41d4-a716-446655440000", "Silo iPad", "iOS"); got != "Silo iPad (iOS)" {
		t.Fatalf("formatRawDeviceName = %q, want Silo iPad (iOS)", got)
	}
	if got := formatRawDeviceName("550e8400-e29b-41d4-a716-446655440000", "Chrome", "Web"); got != "Chrome (Web)" {
		t.Fatalf("formatRawDeviceName = %q, want Chrome (Web)", got)
	}
}

func setupDevicesBankTestEnv(t *testing.T, initialNow time.Time) (
	*Service, *tcFakeSilo, store.Bin, Viewer, Viewer, Viewer, func(time.Time),
) {
	t.Helper()
	svc, fake, bin1, _, setNow := setupTCService(t, initialNow)
	ctx := context.Background()

	// Add user #5 ("helper") into Household Bin (group 10) and register as Bin Helper.
	g10 := "10"
	fake.mu.Lock()
	fake.users[5] = siloclient.AdminUser{
		ID: "5", Username: "helper", Role: "user", Enabled: true, AccessGroupID: &g10,
	}
	fake.profiles[5] = []siloclient.UserProfile{
		{ID: "p-helper", Name: "Helper", IsPrimary: true},
	}
	fake.mu.Unlock()

	st, _, err := svc.deps()
	if err != nil {
		t.Fatalf("deps: %v", err)
	}
	bin1, err = st.UpdateBin(bin1.ID, func(p *store.Bin) error {
		p.ManagerUserIDs = []int{2, 5}
		p.ManagerRoles = map[int]string{
			2: store.ManagerRoleFull,
			5: store.ManagerRoleHelper,
		}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateBin managers: %v", err)
	}

	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	helper := Viewer{UserID: 5, UserName: "helper", ProfileID: "p-helper", ProfilePrimary: true}
	kid := Viewer{UserID: 3, UserName: "kidacct", ProfileID: "p-maya", ProfilePrimary: true}
	_ = ctx
	return svc, fake, bin1, manager, helper, kid, setNow
}

func TestTimeControlDeviceFilteringAndHelperPermissions(t *testing.T) {
	// Friday 20:30 UTC (after 8:00 PM curfew)
	now := time.Date(2026, 7, 10, 20, 30, 0, 0, time.UTC)
	svc, fake, bin, manager, helper, kid, _ := setupDevicesBankTestEnv(t, now)
	ctx := context.Background()

	// 1. Validation checks on device filter fields.
	_, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:             "Bad Filter Mode",
		Enabled:          true,
		ScopeKind:        "bin",
		DeviceFilterMode: "invalid_mode",
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:             "Bad Category",
		Enabled:          true,
		ScopeKind:        "bin",
		DeviceFilterMode: store.DeviceFilterInclude,
		DeviceCategories: []string{"smart_fridge"},
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:             "Empty Include",
		Enabled:          true,
		ScopeKind:        "bin",
		DeviceFilterMode: store.DeviceFilterInclude,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Helper CANNOT create Time Rules (403).
	_, err = svc.CreateTimeRule(ctx, bin.ID, helper, TimeRuleInput{
		Name:      "Helper Attempt",
		Enabled:   true,
		ScopeKind: "bin",
	})
	assertServiceStatus(t, err, http.StatusForbidden)

	// 2. "No Bedroom Tablets After 8 PM": include=["mobile_tablet"], allowed 07:00-20:00.
	tabletRule, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:             "No Bedroom Tablets After 8 PM",
		Enabled:          true,
		Timezone:         "UTC",
		ScopeKind:        "user",
		TargetUserID:     3,
		DeviceFilterMode: store.DeviceFilterInclude,
		DeviceCategories: []string{store.DeviceCategoryMobileTablet},
		AllowedWindows: []store.ScheduleWindow{
			{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"},
		},
		DailyLimitMinutes: 90,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule tabletRule: %v", err)
	}
	if tabletRule.DeviceFilterMode != store.DeviceFilterInclude || !slices.Equal(tabletRule.DeviceCategories, []string{store.DeviceCategoryMobileTablet}) {
		t.Fatalf("unexpected device filter on created rule: mode=%q cats=%v", tabletRule.DeviceFilterMode, tabletRule.DeviceCategories)
	}

	// Helper CANNOT update or delete rule, CAN grant bonus, freeze, and enforce!
	_, err = svc.UpdateTimeRule(ctx, bin.ID, tabletRule.ID, helper, TimeRuleInput{
		Name: "Renamed By Helper", Enabled: true, ScopeKind: "user", TargetUserID: 3,
	})
	assertServiceStatus(t, err, http.StatusForbidden)
	assertServiceStatus(t, svc.DeleteTimeRule(ctx, bin.ID, tabletRule.ID, helper), http.StatusForbidden)

	bonusRes, err := svc.AdjustTimeRuleBudgetWithNote(ctx, bin.ID, tabletRule.ID, 30, false, "Finished homework", helper)
	if err != nil {
		t.Fatalf("Helper AdjustTimeRuleBudgetWithNote: %v", err)
	}
	if bonusRes.BonusMinutes != 30 {
		t.Fatalf("expected helper +30m bonus, got %d", bonusRes.BonusMinutes)
	}
	if _, err := svc.SetTimeRuleFreeze(ctx, bin.ID, tabletRule.ID, 15, "Dinner time", helper); err != nil {
		t.Fatalf("Helper SetTimeRuleFreeze: %v", err)
	}
	if _, err := svc.SetTimeRuleFreeze(ctx, bin.ID, tabletRule.ID, 0, "", helper); err != nil {
		t.Fatalf("Helper unfreeze: %v", err)
	}

	// Set up two simultaneous streams for kidacct at 20:30:
	// - sess-ipad: iPad (mobile_tablet) -> MUST be terminated!
	// - sess-atv: Apple TV (tv_living_room) -> MUST stay running!
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:      "sess-ipad",
			UserID:         "3",
			Username:       "kidacct",
			ProfileID:      "p-maya",
			ProfileName:    "Maya",
			MediaTitle:     "Cartoon",
			PlayMethod:     "direct_play",
			DeviceID:       "dev-ipad-01",
			ClientName:     "Silo iPad",
			DevicePlatform: "iOS",
			StartedAt:      now.Add(-15 * time.Minute).Format(time.RFC3339),
		},
		{
			SessionID:      "sess-atv",
			UserID:         "3",
			Username:       "kidacct",
			ProfileID:      "p-maya",
			ProfileName:    "Maya",
			MediaTitle:     "Family Movie",
			PlayMethod:     "direct_play",
			DeviceID:       "dev-atv-01",
			ClientName:     "Apple TV",
			DevicePlatform: "tvOS",
			StartedAt:      now.Add(-20 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()
	fake.resetRecorded()

	// Helper runs enforcement now!
	enfRes, err := svc.EnforceBinTimeControls(ctx, bin.ID, helper)
	if err != nil {
		t.Fatalf("Helper EnforceBinTimeControls: %v", err)
	}
	if enfRes.SessionsStopped != 1 {
		t.Fatalf("expected 1 session stopped (iPad only), got %+v", enfRes)
	}
	terms := fake.snapshotTerminations()
	if len(terms) != 1 || terms[0].SessionID != "sess-ipad" {
		t.Fatalf("expected ONLY sess-ipad terminated, got %+v", terms)
	}

	// Verify watch-time aggregation & GetTimeRuleLog exclude the Apple TV session!
	logView, err := svc.GetTimeRuleLog(ctx, bin.ID, tabletRule.ID, manager)
	if err != nil {
		t.Fatalf("GetTimeRuleLog: %v", err)
	}
	if len(logView.WatchLog) != 1 || logView.WatchLog[0].SessionID != "sess-ipad" {
		t.Fatalf("expected WatchLog to contain only sess-ipad, got %+v", logView.WatchLog)
	}
	if logView.WatchLog[0].DeviceCategory != store.DeviceCategoryMobileTablet {
		t.Fatalf("expected WatchLog device_category=%q, got %q", store.DeviceCategoryMobileTablet, logView.WatchLog[0].DeviceCategory)
	}

	// Verify MemberHub exposes RuleID & device filter metadata.
	hub, err := svc.GetMemberHub(ctx, kid)
	if err != nil {
		t.Fatalf("GetMemberHub: %v", err)
	}
	if len(hub.TimeStatuses) != 1 || hub.TimeStatuses[0].RuleID != tabletRule.ID || hub.TimeStatuses[0].DeviceFilterMode != store.DeviceFilterInclude {
		t.Fatalf("unexpected MemberHub TimeStatuses: %+v", hub.TimeStatuses)
	}

	// 3. Test exclude: ["tv_living_room"] leaves living-room TV untouched while enforcing non-TV!
	if err := svc.DeleteTimeRule(ctx, bin.ID, tabletRule.ID, manager); err != nil {
		t.Fatalf("DeleteTimeRule: %v", err)
	}
	excludeTVRule, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:             "Non-TV Quota",
		Enabled:          true,
		Timezone:         "UTC",
		ScopeKind:        "user",
		TargetUserID:     3,
		DeviceFilterMode: store.DeviceFilterExclude,
		DeviceCategories: []string{store.DeviceCategoryTV},
		DailyLimitMinutes: 10,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule excludeTVRule: %v", err)
	}
	fake.resetRecorded()
	if _, err := svc.EnforceBinTimeControls(ctx, bin.ID, manager); err != nil {
		t.Fatalf("EnforceBinTimeControls excludeTVRule: %v", err)
	}
	terms = fake.snapshotTerminations()
	if len(terms) != 1 || terms[0].SessionID != "sess-ipad" {
		t.Fatalf("exclude tv_living_room should stop ONLY sess-ipad and spare Apple TV, got %+v", terms)
	}
	if err := svc.DeleteTimeRule(ctx, bin.ID, excludeTVRule.ID, manager); err != nil {
		t.Fatalf("DeleteTimeRule excludeTVRule: %v", err)
	}

	// 4. Test nickname pattern matching ("Emma's iPad") against renamed device!
	// Observe devices first via ListBinDevices, then rename dev-ipad-01 to "Emma's iPad".
	devsView, err := svc.ListBinDevices(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("ListBinDevices: %v", err)
	}
	ipadKey := BuildDeviceKey(3, "dev-ipad-01", "Silo iPad", "iOS")
	if _, err := svc.UpdateBinDevice(ctx, bin.ID, ipadKey, helper, BinDeviceUpdateInput{
		Nickname: strPtr("Emma's iPad"),
	}); err != nil {
		t.Fatalf("UpdateBinDevice nickname: %v", err)
	}
	_ = devsView

	// Add a second iPad that is NOT nicknamed "Emma's iPad".
	fake.mu.Lock()
	fake.sessions = append(fake.sessions, siloclient.PlaybackSession{
		SessionID:      "sess-other-ipad",
		UserID:         "3",
		Username:       "kidacct",
		ProfileID:      "p-maya",
		ProfileName:    "Maya",
		MediaTitle:     "Science Show",
		PlayMethod:     "direct_play",
		DeviceID:       "dev-ipad-kitchen",
		ClientName:     "Silo iPad",
		DevicePlatform: "iOS",
		StartedAt:      now.Add(-20 * time.Minute).Format(time.RFC3339),
	})
	fake.mu.Unlock()

	nickRule, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:              "Emma's iPad Limit",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "user",
		TargetUserID:      3,
		DeviceFilterMode:  store.DeviceFilterInclude,
		DevicePatterns:    []string{"Emma's iPad"},
		DailyLimitMinutes: 10,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule nickRule: %v", err)
	}
	fake.resetRecorded()
	if _, err := svc.EnforceBinTimeControls(ctx, bin.ID, manager); err != nil {
		t.Fatalf("EnforceBinTimeControls nickRule: %v", err)
	}
	terms = fake.snapshotTerminations()
	if len(terms) != 1 || terms[0].SessionID != "sess-ipad" {
		t.Fatalf("nickname pattern rule should match ONLY renamed dev-ipad-01, got %+v", terms)
	}

	nickLog, err := svc.GetTimeRuleLog(ctx, bin.ID, nickRule.ID, manager)
	if err != nil {
		t.Fatalf("GetTimeRuleLog nickRule: %v", err)
	}
	if len(nickLog.WatchLog) != 1 || nickLog.WatchLog[0].DeviceNickname != "Emma's iPad" {
		t.Fatalf("expected WatchLog entry with DeviceNickname=\"Emma's iPad\", got %+v", nickLog.WatchLog)
	}
}

func TestDeviceNicknamesAndNewDeviceAlerts(t *testing.T) {
	now := time.Date(2026, 7, 11, 14, 0, 0, 0, time.UTC)
	svc, fake, bin, manager, helper, _, setNow := setupDevicesBankTestEnv(t, now)
	ctx := context.Background()

	// Capture webhook deliveries.
	type capturedWH struct {
		Event string
		Body  map[string]any
	}
	var whMu sync.Mutex
	var deliveries []capturedWH
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		whMu.Lock()
		deliveries = append(deliveries, capturedWH{
			Event: r.Header.Get("X-Silo-Event"),
			Body:  parsed,
		})
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	if _, err := svc.CreateWebhookDestination(ctx, bin.ID, manager, WebhookDestinationInput{
		Name:                 "Device Security Alerts",
		Type:                 WebhookTypeGeneric,
		URL:                  whSrv.URL + "/devices",
		Enabled:              true,
		Events:               []string{WebhookEventNewDeviceLogin},
		WeeklyDigestTimezone: "UTC",
	}); err != nil {
		t.Fatalf("CreateWebhookDestination: %v", err)
	}

	// Seed baseline with 1 live Apple TV session & 1 historical Chrome session.
	histDev := "dev-chrome-hist"
	histClient := "Chrome"
	histPlat := "Web"
	histIP := "192.168.1.50"
	played := 600.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:      "h-base",
			UserID:         "2",
			Username:       "sarah",
			ProfileID:      "p-sarah",
			MediaTitle:     "Old Movie",
			DeviceID:       &histDev,
			ClientName:     &histClient,
			DevicePlatform: &histPlat,
			ClientIP:       &histIP,
			StartedAt:      now.Add(-48 * time.Hour).Format(time.RFC3339),
			EndedAt:        now.Add(-47 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:  &played,
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:      "s-atv",
			UserID:         "3",
			Username:       "kidacct",
			ProfileID:      "p-maya",
			MediaTitle:     "Show",
			DeviceID:       "dev-atv-lr",
			ClientName:     "Apple TV",
			DevicePlatform: "tvOS",
			ClientIP:       "192.168.1.20",
			StreamLocation: "LAN",
			StartedAt:      now.Add(-5 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()

	// 1. First scan baselines quietly: 0 webhooks, 2 trusted devices, alerts enabled.
	view1, err := svc.ListBinDevices(ctx, bin.ID, helper)
	if err != nil {
		t.Fatalf("ListBinDevices baseline: %v", err)
	}
	if !view1.NewDeviceAlertsEnabled || view1.AlertOnNewIP {
		t.Fatalf("expected default alerts enabled=true, newIP=false after baseline, got %+v", view1)
	}
	if len(view1.Items) != 2 {
		t.Fatalf("expected 2 baselined devices (live + history), got %d: %+v", len(view1.Items), view1.Items)
	}
	for _, d := range view1.Items {
		if !d.Trusted {
			t.Fatalf("expected baselined device %q to be trusted", d.Key)
		}
	}
	whMu.Lock()
	if len(deliveries) != 0 {
		t.Fatalf("expected 0 webhooks on initial baseline, got %+v", deliveries)
	}
	whMu.Unlock()

	// 2. Second scan with a brand-new iPhone -> fires device_new_login webhook + audit!
	setNow(now.Add(2 * time.Minute))
	fake.mu.Lock()
	fake.sessions = append(fake.sessions, siloclient.PlaybackSession{
		SessionID:      "s-iphone",
		UserID:         "3",
		Username:       "kidacct",
		ProfileID:      "p-maya",
		MediaTitle:     "Show 2",
		DeviceID:       "dev-iphone-new",
		ClientName:     "Silo iPhone",
		DevicePlatform: "iOS",
		ClientIP:       "203.0.113.50",
		StreamLocation: "Remote",
		StartedAt:      now.Add(1 * time.Minute).Format(time.RFC3339),
	})
	fake.mu.Unlock()

	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	whMu.Lock()
	if len(deliveries) != 1 || deliveries[0].Event != WebhookEventNewDeviceLogin {
		t.Fatalf("expected 1 device_new_login webhook on brand-new device, got %+v", deliveries)
	}
	deliveries = nil
	whMu.Unlock()

	// Third scan with same device + same IP -> 0 additional webhooks.
	setNow(now.Add(4 * time.Minute))
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)
	whMu.Lock()
	if len(deliveries) != 0 {
		t.Fatalf("expected 0 duplicate webhooks for already-known device, got %+v", deliveries)
	}
	whMu.Unlock()

	// 3. Helper permission gating:
	//    - Helper CAN rename & trust device (200)
	//    - Helper CANNOT change alert settings (403)
	//    - Helper CANNOT delete/forget device (403)
	iphoneKey := BuildDeviceKey(3, "dev-iphone-new", "Silo iPhone", "iOS")
	renamed, err := svc.UpdateBinDevice(ctx, bin.ID, iphoneKey, helper, BinDeviceUpdateInput{
		Nickname: strPtr("Maya's iPhone"),
		Trusted:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("Helper UpdateBinDevice: %v", err)
	}
	if renamed.Nickname != "Maya's iPhone" || !renamed.Trusted {
		t.Fatalf("unexpected renamed device: %+v", renamed)
	}

	_, err = svc.UpdateBinDeviceAlertSettings(ctx, bin.ID, helper, BinDeviceAlertSettingsInput{
		NewDeviceAlertsEnabled: true,
		AlertOnNewIP:           true,
	})
	assertServiceStatus(t, err, http.StatusForbidden)
	assertServiceStatus(t, svc.DeleteBinDevice(ctx, bin.ID, iphoneKey, helper), http.StatusForbidden)

	// 4. Full Manager enables AlertOnNewIP -> known device from new IP fires webhook!
	settingsView, err := svc.UpdateBinDeviceAlertSettings(ctx, bin.ID, manager, BinDeviceAlertSettingsInput{
		NewDeviceAlertsEnabled: true,
		AlertOnNewIP:           true,
	})
	if err != nil {
		t.Fatalf("Manager UpdateBinDeviceAlertSettings: %v", err)
	}
	if !settingsView.AlertOnNewIP {
		t.Fatalf("expected AlertOnNewIP=true, got %+v", settingsView)
	}

	setNow(now.Add(10 * time.Minute))
	fake.mu.Lock()
	fake.sessions[1].ClientIP = "198.51.100.77"
	fake.mu.Unlock()
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	whMu.Lock()
	if len(deliveries) != 1 || deliveries[0].Event != WebhookEventNewDeviceLogin {
		t.Fatalf("expected 1 device_new_login webhook on new IP, got %+v", deliveries)
	}
	if title, _ := deliveries[0].Body["title"].(string); !strings.Contains(title, "New IP") {
		t.Fatalf("expected New IP webhook title, got %q", title)
	}
	whMu.Unlock()

	// 5. Full Manager forgets device cleanly.
	if err := svc.DeleteBinDevice(ctx, bin.ID, iphoneKey, manager); err != nil {
		t.Fatalf("Manager DeleteBinDevice: %v", err)
	}
	fake.mu.Lock()
	fake.sessions = fake.sessions[:1] // stop iPhone session so ListBinDevices doesn't re-observe it
	fake.mu.Unlock()
	afterDel, err := svc.ListBinDevices(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("ListBinDevices after delete: %v", err)
	}
	for _, d := range afterDel.Items {
		if d.Key == iphoneKey {
			t.Fatalf("expected %q to be deleted, still present", iphoneKey)
		}
	}
}

func TestTimeBankRewardsRedemptionAndRollover(t *testing.T) {
	// Saturday July 11, 2026 12:00 UTC -> yesterday is Friday July 10 (weekday)
	now := time.Date(2026, 7, 11, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, manager, helper, kid, setNow := setupDevicesBankTestEnv(t, now)
	ctx := context.Background()

	// Capture time_bank webhook events.
	var whMu sync.Mutex
	var bankEvents []string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whMu.Lock()
		bankEvents = append(bankEvents, r.Header.Get("X-Silo-Event"))
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	if _, err := svc.CreateWebhookDestination(ctx, bin.ID, manager, WebhookDestinationInput{
		Name:                 "Family Rewards Webhook",
		Type:                 WebhookTypeGeneric,
		URL:                  whSrv.URL + "/bank",
		Enabled:              true,
		Events:               []string{WebhookEventTimeBank},
		WeeklyDigestTimezone: "UTC",
	}); err != nil {
		t.Fatalf("CreateWebhookDestination: %v", err)
	}

	// Create daily-capped Time Control rule for kidacct (60m weekday / 90m weekend).
	kidRule, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name:                "Maya Daily Cap",
		Enabled:             true,
		Timezone:            "UTC",
		ScopeKind:           "user",
		TargetUserID:        3,
		DailyLimitMinutes:   60,
		WeekendLimitMinutes: 90,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule kidRule: %v", err)
	}

	// 1. Helper CANNOT update Time Bank config (403).
	_, err = svc.UpdateBinTimeBankConfig(ctx, bin.ID, helper, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       true,
		MaxRolloverPerDayMins: 30,
		MaxBankBalanceMins:    60,
		RedeemStepMins:        15,
	})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Bounds validation checks (400).
	_, err = svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled: true, MaxRolloverPerDayMins: 300, MaxBankBalanceMins: 180, RedeemStepMins: 15,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)
	_, err = svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled: true, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 10, RedeemStepMins: 15,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)
	_, err = svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled: true, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 180, RedeemStepMins: 2,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Full Manager enables Screen-Time Bank (max rollover 30m/day, max balance 60m, step 15m).
	cfgView, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       true,
		MaxRolloverPerDayMins: 30,
		MaxBankBalanceMins:    60,
		RedeemStepMins:        15,
	})
	if err != nil {
		t.Fatalf("UpdateBinTimeBankConfig: %v", err)
	}
	if !cfgView.Config.Enabled || !cfgView.Config.RolloverEnabled || cfgView.Config.MaxBankBalanceMins != 60 {
		t.Fatalf("unexpected bank config: %+v", cfgView.Config)
	}

	// 2. Helper deposits +30m ("Cleaned bedroom") for kidacct!
	adjView, err := svc.AdjustBinTimeBank(ctx, bin.ID, helper, TimeBankAdjustInput{
		UserID:  3,
		Minutes: 30,
		Note:    "Cleaned bedroom",
	})
	if err != nil {
		t.Fatalf("Helper AdjustBinTimeBank: %v", err)
	}
	var kidBank *MemberScreenTimeBankView
	for i := range adjView.Members {
		if adjView.Members[i].UserID == 3 {
			kidBank = &adjView.Members[i]
			break
		}
	}
	if kidBank == nil || kidBank.BalanceMinutes != 30 || len(kidBank.Transactions) != 1 {
		t.Fatalf("unexpected kid bank after deposit: %+v", kidBank)
	}
	if kidBank.Transactions[0].Kind != store.TimeBankTxDeposit || kidBank.Transactions[0].Note != "Cleaned bedroom" {
		t.Fatalf("unexpected deposit tx: %+v", kidBank.Transactions[0])
	}
	if !slices.Contains(kidBank.EligibleRuleIDs, kidRule.ID) {
		t.Fatalf("expected kidRule %q in EligibleRuleIDs, got %v", kidRule.ID, kidBank.EligibleRuleIDs)
	}

	// 3. Member redeems +15m onto active Time Control rule!
	// Over-redemption returns 400 and leaves balance unchanged.
	_, err = svc.RedeemMyBinTimeBank(ctx, kid, TimeBankRedeemInput{Minutes: 90, RuleID: kidRule.ID})
	assertServiceStatus(t, err, http.StatusBadRequest)

	hubAfterRedeem, err := svc.RedeemMyBinTimeBank(ctx, kid, TimeBankRedeemInput{
		Minutes: 15,
		RuleID:  kidRule.ID,
	})
	if err != nil {
		t.Fatalf("RedeemMyBinTimeBank: %v", err)
	}
	if hubAfterRedeem.TimeBank == nil || hubAfterRedeem.TimeBank.BalanceMinutes != 15 {
		t.Fatalf("expected MemberHub TimeBank balance=15 after redeem, got %+v", hubAfterRedeem.TimeBank)
	}
	if len(hubAfterRedeem.TimeBank.Transactions) != 2 || hubAfterRedeem.TimeBank.Transactions[0].Kind != store.TimeBankTxRedeem || hubAfterRedeem.TimeBank.Transactions[0].Minutes != -15 {
		t.Fatalf("unexpected redeem tx ledger: %+v", hubAfterRedeem.TimeBank.Transactions)
	}

	// Verify Time Control rule bonus increased by +15m with adjustment note!
	st, _, _ := svc.deps()
	updatedRule, err := st.GetTimeRule(bin.ID, kidRule.ID)
	if err != nil {
		t.Fatalf("GetTimeRule: %v", err)
	}
	if updatedRule.BonusMinutes != 15 {
		t.Fatalf("expected rule BonusMinutes=15, got %d", updatedRule.BonusMinutes)
	}
	if len(updatedRule.Adjustments) == 0 || !strings.Contains(updatedRule.Adjustments[len(updatedRule.Adjustments)-1].Note, "Time Reserve") {
		t.Fatalf("expected adjustment note mentioning Time Reserve, got %+v", updatedRule.Adjustments)
	}

	// Verify audit entries & time_bank webhooks were recorded for both deposit & redeem.
	_ = svc.FlushWebhooks(ctx)
	whMu.Lock()
	if len(bankEvents) != 2 || bankEvents[0] != WebhookEventTimeBank || bankEvents[1] != WebhookEventTimeBank {
		t.Fatalf("expected 2 time_bank webhooks (deposit + redeem), got %+v", bankEvents)
	}
	whMu.Unlock()

	audits := st.ListAudit(bin.ID, 20)
	var sawAdjustAudit, sawRedeemAudit bool
	for _, a := range audits {
		if a.Action == "time_bank.adjust" {
			sawAdjustAudit = true
		}
		if a.Action == "time_bank.redeem" {
			sawRedeemAudit = true
		}
	}
	if !sawAdjustAudit || !sawRedeemAudit {
		t.Fatalf("expected both time_bank.adjust and time_bank.redeem audits, got %+v", audits)
	}

	// 4. Automatic daily rollover:
	//    Yesterday (Friday July 10): 60m weekday limit, kidacct watched 15m -> 45m unused.
	//    MaxRolloverPerDayMins=30 -> credits +30m (balance 15 -> 45).
	played15m := 15 * 60.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:     "h-fri",
			UserID:        "3",
			Username:      "kidacct",
			ProfileID:     "p-maya",
			MediaTitle:    "Friday Cartoon",
			StartedAt:     time.Date(2026, 7, 10, 16, 0, 0, 0, time.UTC).Format(time.RFC3339),
			EndedAt:       time.Date(2026, 7, 10, 16, 15, 0, 0, time.UTC).Format(time.RFC3339),
			PlayedSeconds: &played15m,
		},
	}
	fake.mu.Unlock()

	svc.RunWatchdogTick(ctx)

	bankAfterRoll1, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("GetBinTimeBank after rollover 1: %v", err)
	}
	var kidAfter1 MemberScreenTimeBankView
	for _, m := range bankAfterRoll1.Members {
		if m.UserID == 3 {
			kidAfter1 = m
			break
		}
	}
	if kidAfter1.BalanceMinutes != 45 || kidAfter1.LastRolloverDate != "2026-07-10" {
		t.Fatalf("expected balance=45 and last_rollover_date=2026-07-10, got %+v", kidAfter1)
	}
	if len(kidAfter1.Transactions) != 3 || kidAfter1.Transactions[0].Kind != store.TimeBankTxRollover || kidAfter1.Transactions[0].Minutes != 30 {
		t.Fatalf("expected rollover +30m tx, got %+v", kidAfter1.Transactions)
	}

	// Idempotency: running watchdog again on the SAME day must NOT double-credit!
	setNow(now.Add(2 * time.Hour))
	svc.RunWatchdogTick(ctx)
	bankAfterRepeat, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("GetBinTimeBank after repeat tick: %v", err)
	}
	for _, m := range bankAfterRepeat.Members {
		if m.UserID == 3 && (m.BalanceMinutes != 45 || len(m.Transactions) != 3) {
			t.Fatalf("rollover double-credited on same day! got %+v", m)
		}
	}

	// 5. Next day (Sunday July 12): yesterday was Saturday July 11 (WeekendLimitMinutes=90).
	//    kidacct watched 70m on Saturday -> 20m unused (< MaxRolloverPerDayMins 30),
	//    AND MaxBankBalanceMins=60 leaves only 15m of room (45 -> 60)!
	played70m := 70 * 60.0
	fake.mu.Lock()
	fake.history = append(fake.history, siloclient.PlaybackHistoryEntry{
		SessionID:     "h-sat",
		UserID:        "3",
		Username:      "kidacct",
		ProfileID:     "p-maya",
		MediaTitle:    "Saturday Movie",
		StartedAt:     time.Date(2026, 7, 11, 15, 0, 0, 0, time.UTC).Format(time.RFC3339),
		EndedAt:       time.Date(2026, 7, 11, 16, 10, 0, 0, time.UTC).Format(time.RFC3339),
		PlayedSeconds: &played70m,
	})
	fake.mu.Unlock()

	setNow(time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)

	bankAfterSat, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("GetBinTimeBank after Saturday rollover: %v", err)
	}
	var kidAfterSat MemberScreenTimeBankView
	for _, m := range bankAfterSat.Members {
		if m.UserID == 3 {
			kidAfterSat = m
			break
		}
	}
	// If WeekendLimitMinutes (90) hadn't been used, 60-70 = 0 unused!
	// Because WeekendLimitMinutes=90 was used: 90-70=20 unused, clamped by room (60-45=15) -> +15m!
	if kidAfterSat.BalanceMinutes != 60 || kidAfterSat.LastRolloverDate != "2026-07-11" {
		t.Fatalf("expected weekend rollover capped at MaxBankBalanceMins=60 (date 2026-07-11), got %+v", kidAfterSat)
	}
	if len(kidAfterSat.Transactions) != 4 || kidAfterSat.Transactions[0].Kind != store.TimeBankTxRollover || kidAfterSat.Transactions[0].Minutes != 15 {
		t.Fatalf("expected weekend rollover +15m tx, got %+v", kidAfterSat.Transactions)
	}
}

func TestTimeBankRewardNotePresetsNormalizationAndPersistence(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	svc, _, bin, manager, _, _, _ := setupDevicesBankTestEnv(t, now)
	defer svc.Close()
	ctx := context.Background()

	longNote := strings.Repeat("a", 95)
	expectedTruncated := strings.Repeat("a", store.MaxRewardNotePresetLength)

	input := []string{
		"   ",
		"",
		"  Movie night reward  ",
		"Finished homework",
		"movie night reward",
		"FINISHED HOMEWORK",
		"Helped with dinner",
		longNote,
	}
	// Add extra entries past MaxRewardNotePresets (20) to verify the cap is enforced.
	for i := 1; i <= 25; i++ {
		input = append(input, fmt.Sprintf("Custom preset %02d", i))
	}

	updated, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       true,
		MaxRolloverPerDayMins: 30,
		MaxBankBalanceMins:    180,
		RedeemStepMins:        15,
		RewardNotePresets:     input,
	})
	if err != nil {
		t.Fatalf("UpdateBinTimeBankConfig: %v", err)
	}

	presets := updated.Config.RewardNotePresets
	if len(presets) != store.MaxRewardNotePresets {
		t.Fatalf("expected %d presets after cap, got %d: %v", store.MaxRewardNotePresets, len(presets), presets)
	}
	wantPrefix := []string{
		"Movie night reward",
		"Finished homework",
		"Helped with dinner",
		expectedTruncated,
		"Custom preset 01",
	}
	if !slices.Equal(presets[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("unexpected normalized preset prefix:\ngot:  %v\nwant: %v", presets[:len(wantPrefix)], wantPrefix)
	}

	// Mutating the returned slice must not corrupt store state.
	presets[0] = "MUTATED"

	fetched, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatalf("GetBinTimeBank: %v", err)
	}
	if len(fetched.Config.RewardNotePresets) != store.MaxRewardNotePresets || fetched.Config.RewardNotePresets[0] != "Movie night reward" {
		t.Fatalf("expected persisted presets intact after round-trip, got %v", fetched.Config.RewardNotePresets)
	}

	// Clearing presets (only empty/whitespace entries) persists cleanly as empty.
	cleared, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       false,
		MaxRolloverPerDayMins: 0,
		MaxBankBalanceMins:    180,
		RedeemStepMins:        15,
		RewardNotePresets:     []string{"", "   "},
	})
	if err != nil {
		t.Fatalf("UpdateBinTimeBankConfig clear: %v", err)
	}
	if len(cleared.Config.RewardNotePresets) != 0 {
		t.Fatalf("expected cleared presets to be empty, got %v", cleared.Config.RewardNotePresets)
	}
}
