package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type ilFakeSilo struct {
	mu             sync.Mutex
	groups         map[int64]siloclient.AccessGroup
	users          map[int]siloclient.AdminUser
	profiles       map[int][]siloclient.UserProfile
	loginSessions  map[int][]siloclient.LoginSession
	sessions       []siloclient.PlaybackSession
	history        []siloclient.PlaybackHistoryEntry
	sessionsErr    bool
	messages       []recordedSessionMsg
	terminations   []recordedTermination
	updatedUsers   []map[string]any
	deletedUserIDs []int
	nextUserID     int
}

func strPtr(s string) *string { return &s }

func newILFakeSilo(baseNow time.Time) *ilFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	p10 := "10"
	activeRecent := baseNow.Add(-2 * 24 * time.Hour).Format(time.RFC3339)
	activeDormant := baseNow.Add(-45 * 24 * time.Hour).Format(time.RFC3339)
	managerDormant := baseNow.Add(-90 * 24 * time.Hour).Format(time.RFC3339)
	createdOld := baseNow.Add(-60 * 24 * time.Hour).Format(time.RFC3339)
	createdRecent := baseNow.Add(-5 * 24 * time.Hour).Format(time.RFC3339)

	return &ilFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Oakwood Bin", GroupMaxStreams: 6, MaxStreams: 4, MaxProfiles: 5, TranscodeAllowed: true},
			11: {ID: "11", ParentGroupID: &p10, Name: "Kids Room", GroupMaxStreams: 2, MaxStreams: 1, MaxProfiles: 3, TranscodeAllowed: true},
			20: {ID: "20", Name: "Neighbors Bin", GroupMaxStreams: 4, MaxStreams: 2, MaxProfiles: 3, TranscodeAllowed: true},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true, CreatedAt: createdOld},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: createdOld, LastActiveAt: &managerDormant},
			3: {ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: createdOld, LastActiveAt: &activeRecent},
			4: {ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: createdOld, LastActiveAt: &activeDormant},
			5: {ID: "5", Username: "quietguest", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: createdRecent, LastActiveAt: nil},
			6: {ID: "6", Username: "alex", Role: "user", Enabled: true, AccessGroupID: &g20, CreatedAt: createdOld, LastActiveAt: &activeRecent},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {{ID: "p-david", Name: "David", IsPrimary: true}},
			4: {{ID: "p-maya", Name: "Maya", IsPrimary: true, IsChild: true}},
			5: {{ID: "p-quiet", Name: "Quiet Guest", IsPrimary: true}},
			6: {{ID: "p-alex", Name: "Alex", IsPrimary: true}},
		},
		loginSessions: map[int][]siloclient.LoginSession{},
		nextUserID:    50,
	}
}

func (f *ilFakeSilo) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups":
			items := make([]siloclient.AccessGroup, 0, len(f.groups))
			for _, g := range f.groups {
				items = append(items, g)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(p, "/api/v2/admin/access-groups/"), 10, 64)
			g, ok := f.groups[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(g)

		case r.Method == http.MethodGet && p == "/api/v2/admin/users":
			items := make([]siloclient.AdminUser, 0, len(f.users))
			for _, u := range f.users {
				items = append(items, u)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && p == "/api/v2/admin/users":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextUserID++
			gidStr, _ := body["access_group_id"].(string)
			u := siloclient.AdminUser{
				ID:            strconv.Itoa(f.nextUserID),
				Username:      body["username"].(string),
				Email:         body["email"].(string),
				Role:          body["role"].(string),
				Enabled:       true,
				AccessGroupID: &gidStr,
				CreatedAt:     time.Now().UTC().Format(time.RFC3339),
			}
			f.users[f.nextUserID] = u
			f.profiles[f.nextUserID] = []siloclient.UserProfile{{ID: "p-new-" + u.ID, Name: u.Username, IsPrimary: true}}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": u.ID})

		case strings.HasPrefix(p, "/api/v2/admin/users/"):
			rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
			parts := strings.Split(rest, "/")
			uid, _ := strconv.Atoi(parts[0])
			switch {
			case len(parts) == 1 && r.Method == http.MethodGet:
				u, ok := f.users[uid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("ETag", `"etag-u"`)
				_ = json.NewEncoder(w).Encode(u)
			case len(parts) == 1 && r.Method == http.MethodPut:
				u, ok := f.users[uid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if enabled, ok := body["enabled"].(bool); ok {
					u.Enabled = enabled
				}
				if gid, ok := body["access_group_id"].(string); ok {
					u.AccessGroupID = &gid
				}
				f.users[uid] = u
				f.updatedUsers = append(f.updatedUsers, body)
				w.WriteHeader(http.StatusOK)
			case len(parts) == 1 && r.Method == http.MethodDelete:
				if _, ok := f.users[uid]; !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				delete(f.users, uid)
				f.deletedUserIDs = append(f.deletedUserIDs, uid)
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			case len(parts) == 2 && parts[1] == "login-sessions" && r.Method == http.MethodGet:
				items := f.loginSessions[uid]
				if items == nil {
					items = []siloclient.LoginSession{}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			case len(parts) == 2 && parts[1] == "login-sessions" && r.Method == http.MethodDelete:
				n := len(f.loginSessions[uid])
				f.loginSessions[uid] = nil
				_ = json.NewEncoder(w).Encode(map[string]any{"revoked": n})
			case len(parts) == 3 && parts[1] == "login-sessions" && r.Method == http.MethodDelete:
				sid := parts[2]
				kept := make([]siloclient.LoginSession, 0, len(f.loginSessions[uid]))
				for _, ls := range f.loginSessions[uid] {
					if ls.ID != sid {
						kept = append(kept, ls)
					}
				}
				f.loginSessions[uid] = kept
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			if f.sessionsErr {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			items := make([]siloclient.PlaybackSession, len(f.sessions))
			copy(items, f.sessions)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/message")
			var body struct {
				Title   string `json:"title"`
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if sid == "00000000-0000-0000-0000-000000000000" && strings.TrimSpace(body.Message) == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.messages = append(f.messages, recordedSessionMsg{
				SessionID: sid,
				Title:     body.Title,
				Message:   body.Message,
				Actor:     r.Header.Get(siloclient.HeaderActingOnBehalfOf),
			})
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.terminations = append(f.terminations, recordedTermination{
				SessionID: sid,
				Reason:    body.Reason,
				Actor:     r.Header.Get(siloclient.HeaderActingOnBehalfOf),
			})
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			q := r.URL.Query()
			endedAfterStr := q.Get("ended_after")
			var endedAfter time.Time
			if endedAfterStr != "" {
				endedAfter, _ = time.Parse(time.RFC3339, endedAfterStr)
			}
			filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(f.history))
			for _, h := range f.history {
				if !endedAfter.IsZero() {
					if t, err := time.Parse(time.RFC3339Nano, h.EndedAt); err == nil && t.Before(endedAfter) {
						continue
					}
				}
				filtered = append(filtered, h)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": filtered,
				"page":  map[string]any{"has_more": false, "next_cursor": ""},
			})

		case r.Method == http.MethodGet && (p == "/api/v2/admin/requests" || p == "/api/v2/admin/invitations" || p == "/api/v2/admin/invite-codes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func setupILService(t *testing.T, baseNow time.Time) (*Service, *ilFakeSilo, store.Bin, store.Bin, func(time.Time)) {
	t.Helper()
	fake := newILFakeSilo(baseNow)
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-api-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	var clkMu sync.Mutex
	curNow := baseNow
	svc.setClock(func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	})
	setNow := func(next time.Time) {
		clkMu.Lock()
		curNow = next
		clkMu.Unlock()
	}

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin1, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:             "Oakwood Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bin2, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:             "Neighbors Bin",
		AccessGroupID:    20,
		ManagerUserIDs:   []int{6},
		MaxAccounts:      4,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, fake, bin1, bin2, setNow
}

func TestAllowInsightsDefaultsLegacyPersistenceAndTemplateInheritance(t *testing.T) {
	// 1. Legacy bins.json without insights_configured defaults AllowInsights=true on Open().
	dir := t.TempDir()
	legacyJSON := `{
		"bins": [
			{"id": "bin_legacy", "name": "Legacy Bin", "access_group_id": 10, "manager_user_ids": [2], "max_accounts": 8}
		],
		"bin_templates": [
			{"id": "tpl_legacy", "name": "Legacy Tier", "max_accounts": 8}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "bins.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	legBin, err := st.GetBin("bin_legacy")
	if err != nil || !legBin.AllowInsights || !legBin.InsightsConfigured {
		t.Fatalf("legacy bin should default AllowInsights=true, got %+v err=%v", legBin, err)
	}
	legTpl, err := st.GetBinTemplate("tpl_legacy")
	if err != nil || !legTpl.AllowInsights || !legTpl.InsightsConfigured {
		t.Fatalf("legacy template should default AllowInsights=true, got %+v err=%v", legTpl, err)
	}

	// 2. CreateBin without template defaults AllowInsights=true unless JSON explicitly passes false.
	baseNow := time.Date(2026, 7, 15, 18, 0, 0, 0, time.UTC)
	svc, fake, _, _, _ := setupILService(t, baseNow)
	fake.mu.Lock()
	fake.groups[30] = siloclient.AccessGroup{ID: "30", Name: "Group 30", GroupMaxStreams: 4}
	fake.groups[31] = siloclient.AccessGroup{ID: "31", Name: "Group 31", GroupMaxStreams: 4}
	fake.groups[32] = siloclient.AccessGroup{ID: "32", Name: "Group 32", GroupMaxStreams: 4}
	fake.mu.Unlock()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	ctx := context.Background()

	var omitIn BinInput
	_ = json.Unmarshal([]byte(`{"name":"Default Insights Bin","access_group_id":30,"manager_user_ids":[2]}`), &omitIn)
	p30, err := svc.CreateBin(ctx, owner, omitIn)
	if err != nil || !p30.AllowInsights {
		t.Fatalf("bin without allow_insights field should default true, got %+v err=%v", p30, err)
	}

	var falseIn BinInput
	_ = json.Unmarshal([]byte(`{"name":"No Insights Bin","access_group_id":31,"manager_user_ids":[2],"allow_insights":false}`), &falseIn)
	p31, err := svc.CreateBin(ctx, owner, falseIn)
	if err != nil || p31.AllowInsights {
		t.Fatalf("bin with explicit allow_insights=false should stay false, got %+v err=%v", p31, err)
	}

	// 3. Template inheritance for allow_insights and dormant_auto_disable_days.
	tpl, err := svc.CreateBinTemplate(ctx, owner, BinTemplateInput{
		Name:                   "Guest Tier",
		MaxAccounts:            6,
		AllowInsights:          false,
		DormantAutoDisableDays: 45,
	})
	if err != nil {
		t.Fatal(err)
	}
	var fromTpl BinInput
	_ = json.Unmarshal([]byte(`{"template_id":"`+tpl.ID+`","name":"Inherited Bin","access_group_id":32}`), &fromTpl)
	p32, err := svc.CreateBin(ctx, owner, fromTpl)
	if err != nil {
		t.Fatal(err)
	}
	if p32.AllowInsights || p32.DormantAutoDisableDays != 45 {
		t.Fatalf("expected inherited allow_insights=false and dormant=45, got %+v", p32)
	}
}

func TestBinInsightsAggregationRangesIsolationSweepLineAndAuth(t *testing.T) {
	baseNow := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupILService(t, baseNow)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Populate playback history across today, 7d, 30d, >30d, and another Bin (user 6).
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Today: 3 overlapping Bin sessions at 14:00..15:00 -> peak concurrent = 3!
		{
			SessionID: "h1", UserID: "2", Username: "sarah", MediaItemID: "mov-dune", MediaTitle: "Dune", MediaType: "movie",
			PlayMethod: "direct_play", Completed: true, ClientName: strPtr("Apple TV"),
			StartedAt: "2026-07-15T14:00:00Z", EndedAt: "2026-07-15T15:00:00Z", PlayedSeconds: float64Ptr(3600),
		},
		{
			SessionID: "h2", UserID: "3", Username: "david", MediaItemID: "mov-dune", MediaTitle: "Dune", MediaType: "movie",
			PlayMethod: "direct_stream", VideoDecision: strPtr("transcode"), Completed: true, ClientName: strPtr("Web Chrome"),
			StartedAt: "2026-07-15T14:15:00Z", EndedAt: "2026-07-15T14:45:00Z", PlayedSeconds: float64Ptr(1800),
		},
		{
			SessionID: "h3", UserID: "4", Username: "maya", MediaItemID: "ep-bluey-1", MediaTitle: "Keepy Uppy", SeriesTitle: "Bluey", MediaType: "episode",
			PlayMethod: "remux", Completed: false, DevicePlatform: strPtr("iPadOS"),
			StartedAt: "2026-07-15T14:30:00Z", EndedAt: "2026-07-15T14:50:00Z", PlayedSeconds: float64Ptr(1200),
		},
		// Today: back-to-back session starting at exact end of h1 (15:00:00Z) -> must NOT raise peak above 3!
		{
			SessionID: "h4", UserID: "2", Username: "sarah", MediaItemID: "mov-arrival", MediaTitle: "Arrival", MediaType: "movie",
			PlayMethod: "direct_play", Completed: true, ClientName: strPtr("Apple TV"),
			StartedAt: "2026-07-15T15:00:00Z", EndedAt: "2026-07-15T15:30:00Z", PlayedSeconds: float64Ptr(1800),
		},
		// 3 days ago (in 7d, excluded from today):
		{
			SessionID: "h5", UserID: "3", Username: "david", MediaItemID: "mov-dune", MediaTitle: "Dune", MediaType: "movie",
			PlayMethod: "transcode", Completed: false, ClientName: strPtr("Web Chrome"),
			StartedAt: "2026-07-12T10:00:00Z", EndedAt: "2026-07-12T10:30:00Z", PlayedSeconds: float64Ptr(1800),
		},
		// 18 days ago (in 30d, excluded from 7d):
		{
			SessionID: "h6", UserID: "2", Username: "sarah", MediaItemID: "mov-heat", MediaTitle: "Heat", MediaType: "movie",
			PlayMethod: "direct_play", Completed: true, ClientName: strPtr("Apple TV"),
			StartedAt: "2026-06-27T19:00:00Z", EndedAt: "2026-06-27T20:00:00Z", PlayedSeconds: float64Ptr(3600),
		},
		// 45 days ago (excluded from 30d):
		{
			SessionID: "h7", UserID: "2", Username: "sarah", MediaItemID: "mov-old", MediaTitle: "Ancient Film", MediaType: "movie",
			PlayMethod: "direct_play", Completed: true, ClientName: strPtr("Apple TV"),
			StartedAt: "2026-05-31T19:00:00Z", EndedAt: "2026-05-31T20:00:00Z", PlayedSeconds: float64Ptr(3600),
		},
		// Non-Bin user (alex, user 6 in Bin 2) overlapping during 14:35..14:40 -> MUST be completely isolated!
		{
			SessionID: "h-other", UserID: "6", Username: "alex", MediaItemID: "mov-secret", MediaTitle: "Other Bin Secret", MediaType: "movie",
			PlayMethod: "transcode", Completed: true, ClientName: strPtr("Secret Client"),
			StartedAt: "2026-07-15T14:35:00Z", EndedAt: "2026-07-15T14:45:00Z", PlayedSeconds: float64Ptr(600),
		},
	}
	fake.mu.Unlock()

	// 1. Default 7d range.
	v7, err := svc.GetBinInsights(ctx, bin1.ID, "", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights(7d): %v", err)
	}
	if v7.Range != "7d" {
		t.Fatalf("Range = %q, want 7d", v7.Range)
	}
	// 5 Bin sessions in 7d: h1 (60m direct), h2 (30m transcode), h3 (20m remux), h4 (30m direct), h5 (30m transcode) = 170m.
	if v7.Summary.TotalSessions != 5 || v7.Summary.TotalWatchMinutes != 170 {
		t.Fatalf("7d summary sessions/minutes = %d / %v, want 5 / 170", v7.Summary.TotalSessions, v7.Summary.TotalWatchMinutes)
	}
	if v7.Summary.CompletedSessions != 3 || v7.Summary.ActiveViewers != 3 {
		t.Fatalf("7d completed/active = %d / %d, want 3 / 3", v7.Summary.CompletedSessions, v7.Summary.ActiveViewers)
	}
	if v7.Summary.DirectPlaySessions != 2 || v7.Summary.RemuxSessions != 1 || v7.Summary.TranscodeSessions != 2 {
		t.Fatalf("7d play methods = direct:%d remux:%d transcode:%d, want 2/1/2",
			v7.Summary.DirectPlaySessions, v7.Summary.RemuxSessions, v7.Summary.TranscodeSessions)
	}
	if v7.Summary.DirectPlayPercent != 40.0 {
		t.Fatalf("7d DirectPlayPercent = %v, want 40.0", v7.Summary.DirectPlayPercent)
	}
	if v7.Summary.PeakConcurrentStreams != 3 {
		t.Fatalf("7d PeakConcurrentStreams = %d, want 3 (alex excluded, back-to-back not overlapped)", v7.Summary.PeakConcurrentStreams)
	}

	// Members list includes ALL 4 Bin members (including quietguest with 0 minutes!), sorted by watch_minutes desc.
	if len(v7.Members) != 4 {
		t.Fatalf("expected 4 Bin members (including quiet member), got %d: %+v", len(v7.Members), v7.Members)
	}
	if v7.Members[0].Username != "sarah" || v7.Members[0].WatchMinutes != 90 || v7.Members[0].LastTitle != "Arrival" {
		t.Fatalf("unexpected top member: %+v", v7.Members[0])
	}
	if v7.Members[1].Username != "david" || v7.Members[1].WatchMinutes != 60 || v7.Members[1].TranscodePercent != 100.0 {
		t.Fatalf("unexpected second member: %+v", v7.Members[1])
	}
	if v7.Members[2].Username != "maya" || v7.Members[2].SubGroupName != "Kids Room" || v7.Members[2].LastTitle != "Bluey — Keepy Uppy" {
		t.Fatalf("unexpected third member: %+v", v7.Members[2])
	}
	if v7.Members[3].Username != "quietguest" || v7.Members[3].WatchMinutes != 0 || v7.Members[3].Sessions != 0 {
		t.Fatalf("unexpected quiet member: %+v", v7.Members[3])
	}

	// TopTitles: Dune (3 plays, 2 unique viewers), Arrival (1), Bluey — Keepy Uppy (1).
	if len(v7.TopTitles) != 3 {
		t.Fatalf("expected 3 top titles, got %+v", v7.TopTitles)
	}
	if v7.TopTitles[0].MediaItemID != "mov-dune" || v7.TopTitles[0].Plays != 3 || v7.TopTitles[0].UniqueViewers != 2 || v7.TopTitles[0].WatchMinutes != 120 {
		t.Fatalf("unexpected top title[0]: %+v", v7.TopTitles[0])
	}

	// HourlyActivity: always 24 buckets; hour 14 has 3 sessions (110m), hour 15 has 1 session (30m), hour 10 has 1 session (30m).
	if len(v7.HourlyActivity) != 24 {
		t.Fatalf("HourlyActivity len = %d, want 24", len(v7.HourlyActivity))
	}
	if v7.HourlyActivity[14].Sessions != 3 || v7.HourlyActivity[14].WatchMinutes != 110 {
		t.Fatalf("hour 14 bucket = %+v, want 3 sessions / 110m", v7.HourlyActivity[14])
	}
	if v7.HourlyActivity[15].Sessions != 1 || v7.HourlyActivity[15].WatchMinutes != 30 {
		t.Fatalf("hour 15 bucket = %+v, want 1 session / 30m", v7.HourlyActivity[15])
	}

	// Clients: Apple TV (2, 0 transcodes), Web Chrome (2, 2 transcodes), iPadOS (1, 0 transcodes). No Secret Client!
	if len(v7.Clients) != 3 {
		t.Fatalf("expected 3 clients, got %+v", v7.Clients)
	}
	for _, c := range v7.Clients {
		if c.ClientName == "Secret Client" {
			t.Fatalf("non-Bin client leaked into insights: %+v", v7.Clients)
		}
	}

	// 2. "today" range excludes h5 (3 days ago).
	vToday, err := svc.GetBinInsights(ctx, bin1.ID, "today", sarah)
	if err != nil {
		t.Fatal(err)
	}
	if vToday.Range != "today" || vToday.Summary.TotalSessions != 4 || vToday.Summary.TotalWatchMinutes != 140 {
		t.Fatalf("today insights = %+v", vToday.Summary)
	}

	// 3. "30d" range includes h6 (18 days ago) and excludes h7 (45 days ago); also non-fatal if ListSessions errors!
	fake.mu.Lock()
	fake.sessionsErr = true
	fake.mu.Unlock()
	v30, err := svc.GetBinInsights(ctx, bin1.ID, "30d", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights(30d) should tolerate ListSessions failure: %v", err)
	}
	if v30.Range != "30d" || v30.Summary.TotalSessions != 6 || v30.Summary.TotalWatchMinutes != 230 {
		t.Fatalf("30d insights = %+v", v30.Summary)
	}

	// 4. allow_insights=false returns 403 for Bin Manager, while Server Admin can still view!
	_, err = svc.UpdateBin(ctx, owner, bin1.ID, BinInput{
		Name:             bin1.Name,
		AccessGroupID:    bin1.AccessGroupID,
		ManagerUserIDs:   bin1.ManagerUserIDs,
		MaxAccounts:      bin1.MaxAccounts,
		AllowStopStreams: true,
		AllowInsights:    false,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.GetBinInsights(ctx, bin1.ID, "7d", sarah)
	assertStatus(t, err, http.StatusForbidden)

	if _, err := svc.GetBinInsights(ctx, bin1.ID, "7d", owner); err != nil {
		t.Fatalf("admin should still be allowed to view insights when allow_insights=false: %v", err)
	}
}

func TestTranscodeOnlyEnforcementModeScheduleQuotaFreezeAndGrace(t *testing.T) {
	// Wednesday July 15, 2026 19:56 UTC (4m before 20:00 peak-hour blackout!).
	baseNow := time.Date(2026, 7, 15, 19, 56, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupILService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Reject invalid enforcement_mode.
	_, err := svc.CreateTimeRule(ctx, bin1.ID, sarah, TimeRuleInput{
		Name:            "Bad Mode",
		Enabled:         true,
		ScopeKind:       "bin",
		EnforcementMode: "explode_all",
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Create Peak-Hour Direct Play Only rule: allowed 00:00..20:00 (so 20:00..24:00 is Direct Play Only!).
	// Finish-episode grace = 5 minutes.
	rule, err := svc.CreateTimeRule(ctx, bin1.ID, sarah, TimeRuleInput{
		Name:            "Peak-Hour Direct Play Only",
		Enabled:         true,
		Timezone:        "UTC",
		ScopeKind:       "bin",
		EnforcementMode: "transcode_only",
		AllowedWindows: []store.ScheduleWindow{
			{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "00:00", EndTime: "20:00"},
		},
		WarnMilestonesMinutes: []int{15, 5, 1},
		FinishEpisodeGraceMin: 5,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule transcode_only: %v", err)
	}
	if rule.EnforcementMode != "transcode_only" {
		t.Fatalf("EnforcementMode = %q, want transcode_only", rule.EnforcementMode)
	}

	// Verify MemberHub exposes EnforcementMode on MemberTimeStatus!
	davidViewer := Viewer{UserID: 3, UserName: "david", ProfileID: "p-david", AccessGroupID: 10}
	hub, err := svc.GetMemberHub(ctx, davidViewer)
	if err != nil {
		t.Fatalf("GetMemberHub: %v", err)
	}
	if len(hub.TimeStatuses) != 1 || hub.TimeStatuses[0].EnforcementMode != "transcode_only" {
		t.Fatalf("expected transcode_only in MemberHub TimeStatuses, got %+v", hub.TimeStatuses)
	}

	// Active streams at 19:56 UTC (4m before cutoff):
	// - sess-direct: Sarah Direct Playing -> MUST stay completely untouched!
	// - sess-remux: Maya Remuxing -> MUST stay completely untouched!
	// - sess-tc-long: David Transcoding (60m left in movie -> no grace at cutoff)
	// - sess-tc-grace: QuietGuest Transcoding (3m left in episode -> grace applies at cutoff!)
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-direct", UserID: "2", Username: "sarah", ProfileID: "p-sarah",
			MediaTitle: "Dune", PlayMethod: "direct_play", StartedAt: "2026-07-15T19:30:00Z",
			PositionSeconds: 600, FileDuration: 7200,
		},
		{
			SessionID: "sess-remux", UserID: "4", Username: "maya", ProfileID: "p-maya",
			MediaTitle: "Bluey", PlayMethod: "remux", StartedAt: "2026-07-15T19:30:00Z",
			PositionSeconds: 300, FileDuration: 1800,
		},
		{
			SessionID: "sess-tc-long", UserID: "3", Username: "david", ProfileID: "p-david",
			MediaTitle: "Oppenheimer", PlayMethod: "transcode", StartedAt: "2026-07-15T19:30:00Z",
			PositionSeconds: 1800, FileDuration: 5400, // 60m left
		},
		{
			SessionID: "sess-tc-grace", UserID: "5", Username: "quietguest", ProfileID: "p-quiet",
			MediaTitle: "Short Ep", PlayMethod: "direct_play", EffectivePlayMethod: "transcode",
			StartedAt: "2026-07-15T19:30:00Z",
			PositionSeconds: 1620, FileDuration: 1800, // 3m left (<= 5m grace!)
		},
	}
	fake.mu.Unlock()

	// 1. Pre-cutoff tick at 19:56 UTC -> ONLY the 2 transcoding sessions get Direct Play Only heads-up!
	res, err := svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 2 || res.SessionsStopped != 0 {
		t.Fatalf("pre-cutoff enforce = %+v, want 2 warnings / 0 stops", res)
	}
	fake.mu.Lock()
	for _, m := range fake.messages {
		if m.SessionID == "sess-direct" || m.SessionID == "sess-remux" {
			t.Fatalf("Direct Play / Remux stream received warning under transcode_only: %+v", m)
		}
		if !strings.Contains(m.Message, "(Direct Play only — transcoding will pause)") {
			t.Fatalf("expected Direct Play only warning suffix, got %q", m.Message)
		}
	}
	fake.messages = nil
	fake.mu.Unlock()

	// 2. Cutoff tick at 20:01 UTC ->
	// - sess-direct & sess-remux untouched!
	// - sess-tc-long stopped with Peak hours Direct Play only message!
	// - sess-tc-grace gets grace message and stays running!
	setNow(time.Date(2026, 7, 15, 20, 1, 0, 0, time.UTC))
	res, err = svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 1 || res.WarningsSent != 1 {
		t.Fatalf("cutoff enforce = %+v, want 1 stop / 1 grace warning", res)
	}
	fake.mu.Lock()
	if len(fake.terminations) != 1 || fake.terminations[0].SessionID != "sess-tc-long" {
		t.Fatalf("expected only sess-tc-long terminated, got %+v", fake.terminations)
	}
	wantSchedMsg := "Peak hours active (Direct Play only) — transcoding paused. Lower quality or switch to a Direct Play device to keep watching."
	if fake.terminations[0].Reason != wantSchedMsg {
		t.Fatalf("schedule stop reason = %q, want %q", fake.terminations[0].Reason, wantSchedMsg)
	}
	if len(fake.messages) != 1 || fake.messages[0].SessionID != "sess-tc-grace" {
		t.Fatalf("expected grace notice for sess-tc-grace, got %+v", fake.messages)
	}
	fake.messages = nil
	fake.terminations = nil
	fake.mu.Unlock()

	// 3. Quota cutoff with transcode_only: update rule to always-allowed window + 30m daily limit (0m grace).
	setNow(time.Date(2026, 7, 15, 15, 0, 0, 0, time.UTC))
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-q", UserID: "3", ProfileID: "p-david", PlayMethod: "transcode",
			StartedAt: "2026-07-15T12:00:00Z", EndedAt: "2026-07-15T12:35:00Z",
			PlayedSeconds: float64Ptr(35 * 60),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-direct-q", UserID: "2", Username: "sarah", ProfileID: "p-sarah",
			MediaTitle: "Dune", PlayMethod: "direct_play", StartedAt: "2026-07-15T14:55:00Z",
		},
		{
			SessionID: "sess-tc-q", UserID: "3", Username: "david", ProfileID: "p-david",
			MediaTitle: "Heat", PlayMethod: "transcode", StartedAt: "2026-07-15T14:55:00Z",
		},
	}
	fake.mu.Unlock()

	_, err = svc.UpdateTimeRule(ctx, bin1.ID, rule.ID, sarah, TimeRuleInput{
		Name:                  "Transcode Quota",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "bin",
		EnforcementMode:       "transcode_only",
		DailyLimitMinutes:     30,
		FinishEpisodeGraceMin: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err = svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	if res.SessionsStopped != 1 || len(fake.terminations) != 1 || fake.terminations[0].SessionID != "sess-tc-q" {
		t.Fatalf("expected only transcoding session stopped on quota, got res=%+v terms=%+v", res, fake.terminations)
	}
	wantQuotaMsg := "Transcode watch limit reached — Direct Play is still allowed."
	if fake.terminations[0].Reason != wantQuotaMsg {
		t.Fatalf("quota stop reason = %q, want %q", fake.terminations[0].Reason, wantQuotaMsg)
	}
	fake.terminations = nil
	fake.mu.Unlock()

	// 4. Freeze with transcode_only stops transcoding stream only with tailored freeze reason.
	_, err = svc.SetTimeRuleFreeze(ctx, bin1.ID, rule.ID, 60, "Server backup", sarah)
	if err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	if len(fake.terminations) != 1 || fake.terminations[0].SessionID != "sess-tc-q" {
		t.Fatalf("freeze transcode_only should stop only transcoding stream, got %+v", fake.terminations)
	}
	if fake.terminations[0].Reason != "Transcoding paused by Bin Manager: Server backup" {
		t.Fatalf("freeze stop reason = %q", fake.terminations[0].Reason)
	}
	fake.mu.Unlock()
}

func TestMemberLifecycleGuestExpiryExtendDormantAndNotes(t *testing.T) {
	baseNow := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupILService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Create a new guest member with initial YYYY-MM-DD expiry and note.
	created, err := svc.CreateMember(ctx, bin1.ID, sarah, MemberCreateInput{
		Username:     "cousin_tom",
		Email:        "tom@example.com",
		Password:     "password123",
		ExpiresAt:    strPtr("2026-07-17"),
		ExpiryAction: "disable",
		MemberNote:   "Visiting for the weekend",
	})
	if err != nil {
		t.Fatalf("CreateMember with guest pass: %v", err)
	}
	tomID := created.NumericID()

	// Create a second guest with ExpiryAction="delete".
	createdDel, err := svc.CreateMember(ctx, bin1.ID, sarah, MemberCreateInput{
		Username:     "temp_demo",
		Email:        "demo@example.com",
		Password:     "password123",
		ExpiresAt:    strPtr("2026-07-16T12:00:00Z"),
		ExpiryAction: "delete",
		MemberNote:   "24h demo pass",
	})
	if err != nil {
		t.Fatalf("CreateMember delete guest: %v", err)
	}
	demoID := createdDel.NumericID()

	// Reject setting automatic expiry on a Bin Manager (Sarah = user 2).
	_, err = svc.UpdateMemberLifecycle(ctx, bin1.ID, 2, sarah, MemberLifecycleInput{
		ExpiresAt: strPtr("2026-08-01"),
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Setting ONLY a note on a Bin Manager succeeds!
	sarahView, err := svc.UpdateMemberLifecycle(ctx, bin1.ID, 2, sarah, MemberLifecycleInput{
		Note: strPtr("Primary manager"),
	})
	if err != nil || sarahView.MemberNote != "Primary manager" {
		t.Fatalf("expected note update on manager to succeed, got %+v err=%v", sarahView, err)
	}

	// Reject invalid dormant threshold (too low / too high).
	_, err = svc.UpdateBinLifecyclePolicy(ctx, bin1.ID, sarah, BinLifecyclePolicyInput{DormantAutoDisableDays: 3})
	assertStatus(t, err, http.StatusBadRequest)
	_, err = svc.UpdateBinLifecyclePolicy(ctx, bin1.ID, sarah, BinLifecyclePolicyInput{DormantAutoDisableDays: 400})
	assertStatus(t, err, http.StatusBadRequest)

	// Set dormant threshold = 30 days (without sweeping yet) and inspect GetBinOverview!
	polRes, err := svc.UpdateBinLifecyclePolicy(ctx, bin1.ID, sarah, BinLifecyclePolicyInput{
		DormantAutoDisableDays: 30,
		SweepNow:               false,
	})
	if err != nil || polRes.DormantAutoDisableDays != 30 {
		t.Fatalf("UpdateBinLifecyclePolicy = %+v err=%v", polRes, err)
	}

	ov, err := svc.GetBinOverview(ctx, bin1.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]BinMemberView{}
	for _, mv := range ov.Members {
		byName[mv.Username] = mv
	}
	// Sarah (manager) is inactive 90d -> MUST NOT be marked IsDormant!
	if byName["sarah"].IsDormant || byName["sarah"].InactiveDays != 90 {
		t.Fatalf("manager sarah should have InactiveDays=90 and IsDormant=false, got %+v", byName["sarah"])
	}
	// Maya (non-manager) is inactive 45d >= 30d -> IsDormant=true!
	if !byName["maya"].IsDormant || byName["maya"].InactiveDays != 45 {
		t.Fatalf("maya should be dormant (45d), got %+v", byName["maya"])
	}
	// cousin_tom has YYYY-MM-DD parsed to 2026-07-17T23:59:59Z and note preserved.
	if byName["cousin_tom"].ExpiresAt == nil || *byName["cousin_tom"].ExpiresAt != "2026-07-17T23:59:59Z" ||
		byName["cousin_tom"].MemberNote != "Visiting for the weekend" || byName["cousin_tom"].IsExpired {
		t.Fatalf("unexpected cousin_tom view: %+v", byName["cousin_tom"])
	}

	// 2. Advance clock to 2026-07-18T00:00:00Z so BOTH cousin_tom (disable) and temp_demo (delete) are expired,
	// AND maya (45+3=48d inactive) is dormant, while sarah (manager, 93d) must stay enabled!
	setNow(time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC))
	sweep, err := svc.SweepBinLifecycle(ctx, bin1.ID, sarah)
	if err != nil {
		t.Fatalf("SweepBinLifecycle: %v", err)
	}
	if sweep.ExpiredDisabled != 1 || sweep.ExpiredDeleted != 1 || sweep.DormantDisabled != 1 || sweep.SweptExpired != 2 || sweep.SweptDormant != 1 {
		t.Fatalf("unexpected sweep counts: %+v", sweep)
	}

	fake.mu.Lock()
	if !fake.users[2].Enabled {
		t.Fatalf("Bin Manager sarah must NEVER be disabled by dormant sweep!")
	}
	if fake.users[4].Enabled {
		t.Fatalf("dormant member maya should have been disabled")
	}
	if fake.users[tomID].Enabled {
		t.Fatalf("expired guest cousin_tom should have been disabled")
	}
	if _, exists := fake.users[demoID]; exists {
		t.Fatalf("expired delete guest temp_demo should have been deleted")
	}
	if !slices.Contains(fake.deletedUserIDs, demoID) {
		t.Fatalf("expected demoID %d in deletedUserIDs: %+v", demoID, fake.deletedUserIDs)
	}
	fake.mu.Unlock()

	// Re-running sweep immediately is a no-op (already disabled, no duplicate actions).
	sweep2, err := svc.SweepAllLifecycles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sweep2.ExpiredDisabled != 0 || sweep2.ExpiredDeleted != 0 || sweep2.DormantDisabled != 0 {
		t.Fatalf("second sweep should be a no-op, got %+v", sweep2)
	}

	// 3. Extend disabled expired guest cousin_tom by +7d -> sets ExpiresAt = now + 7d AND re-enables!
	extView, err := svc.UpdateMemberLifecycle(ctx, bin1.ID, tomID, sarah, MemberLifecycleInput{
		ExtendDays: 7,
	})
	if err != nil {
		t.Fatalf("extend expired guest: %v", err)
	}
	if !extView.Enabled || extView.IsExpired {
		t.Fatalf("extended guest should be re-enabled and not expired: %+v", extView)
	}
	wantExt := time.Date(2026, 7, 25, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if extView.ExpiresAt == nil || *extView.ExpiresAt != wantExt {
		t.Fatalf("extended ExpiresAt = %v, want %s", extView.ExpiresAt, wantExt)
	}

	// Extending again by +7d extends from existing future expiry (July 25 -> Aug 1)!
	extView2, err := svc.UpdateMemberLifecycle(ctx, bin1.ID, tomID, sarah, MemberLifecycleInput{
		ExtendDays: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantExt2 := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if extView2.ExpiresAt == nil || *extView2.ExpiresAt != wantExt2 {
		t.Fatalf("second extend ExpiresAt = %v, want %s", extView2.ExpiresAt, wantExt2)
	}

	// 4. UpdateMember explicitly clearing expires_at with JSON null removes expiry while preserving note.
	var clearIn MemberUpdateInput
	if err := json.Unmarshal([]byte(`{"expires_at":null}`), &clearIn); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateMember(ctx, bin1.ID, tomID, sarah, clearIn); err != nil {
		t.Fatalf("UpdateMember clear expires_at: %v", err)
	}
	binAfterClear, err := svc.store.GetBin(bin1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if lc := binAfterClear.MemberLifecycles[tomID]; lc.ExpiresAt != nil || lc.Note != "Visiting for the weekend" {
		t.Fatalf("expected cleared expiry and preserved note, got %+v", lc)
	}

	// 5. DeleteMember cleans up MemberLifecycles[tomID].
	if err := svc.DeleteMember(ctx, bin1.ID, tomID, sarah); err != nil {
		t.Fatalf("DeleteMember: %v", err)
	}
	binAfterDel, _ := svc.store.GetBin(bin1.ID)
	if _, exists := binAfterDel.MemberLifecycles[tomID]; exists {
		t.Fatalf("expected lifecycle entry removed on DeleteMember")
	}
}

func TestBroadcastBinMessageTargetingAuthAndAudit(t *testing.T) {
	baseNow := time.Date(2026, 7, 15, 20, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupILService(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "s-sarah", UserID: "2", Username: "sarah", MediaTitle: "Dune"},
		{SessionID: "s-david", UserID: "3", Username: "david", MediaTitle: "Arrival"},
		{SessionID: "s-maya", UserID: "4", Username: "maya", MediaTitle: "Bluey"},
		{SessionID: "", UserID: "5", Username: "quietguest", MediaTitle: "Summary Only"}, // uncontrollable -> Skipped++
		{SessionID: "s-alex", UserID: "6", Username: "alex", MediaTitle: "Other Bin"},   // Bin 2 -> excluded!
	}
	fake.mu.Unlock()

	// Validation: empty & >300 char rejected.
	_, err := svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{Message: "   "})
	assertStatus(t, err, http.StatusBadRequest)
	_, err = svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{Message: strings.Repeat("a", 301)})
	assertStatus(t, err, http.StatusBadRequest)

	// Target group outside Bin rejected with 403.
	_, err = svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{Message: "Hi", TargetGroupID: 20})
	assertStatus(t, err, http.StatusForbidden)

	// 1. Bin-wide broadcast (TargetGroupID == 0).
	res, err := svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{
		Message: "Dinner is ready in 10 minutes!",
	})
	if err != nil {
		t.Fatalf("BroadcastBinMessage bin-wide: %v", err)
	}
	if res.Sent != 3 || res.Skipped != 1 {
		t.Fatalf("bin-wide result = %+v, want Sent=3 Skipped=1", res)
	}
	wantRecipients := []string{"david", "maya", "sarah"}
	if !slices.Equal(res.Recipients, wantRecipients) {
		t.Fatalf("Recipients = %v, want %v", res.Recipients, wantRecipients)
	}

	// Verify audit entry uses Bin name, human usernames, and auto-populated BinName!
	audit := svc.store.ListAudit(bin1.ID, 5)
	if len(audit) == 0 || audit[0].Action != "session.broadcast" {
		t.Fatalf("expected session.broadcast audit entry, got %+v", audit)
	}
	if audit[0].Target != "Oakwood Bin" || audit[0].BinName != "Oakwood Bin" {
		t.Fatalf("unexpected broadcast audit Target/BinName: %+v", audit[0])
	}
	if !strings.Contains(audit[0].Detail, "david, maya, sarah") || !strings.Contains(audit[0].Detail, "Dinner is ready") {
		t.Fatalf("unexpected broadcast audit Detail: %q", audit[0].Detail)
	}

	// 2. Sub-Bin targeted broadcast (TargetGroupID == 11 -> Kids Room -> only maya!).
	fake.mu.Lock()
	fake.messages = nil
	fake.mu.Unlock()
	resSub, err := svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{
		Message:       "Bedtime soon!",
		TargetGroupID: 11,
	})
	if err != nil {
		t.Fatalf("BroadcastBinMessage sub-bin: %v", err)
	}
	if resSub.Sent != 1 || resSub.Skipped != 0 || !slices.Equal(resSub.Recipients, []string{"maya"}) {
		t.Fatalf("sub-bin broadcast result = %+v", resSub)
	}
	audit = svc.store.ListAudit(bin1.ID, 5)
	if audit[0].Target != "Kids Room" || !strings.Contains(audit[0].Detail, "Sent to maya: Bedtime soon!") {
		t.Fatalf("unexpected sub-bin broadcast audit: %+v", audit[0])
	}

	// 3. Disabled AllowStopStreams blocks Bin Manager (403), allows Admin.
	_, err = svc.UpdateBin(ctx, owner, bin1.ID, BinInput{
		Name:             bin1.Name,
		AccessGroupID:    bin1.AccessGroupID,
		ManagerUserIDs:   bin1.ManagerUserIDs,
		MaxAccounts:      bin1.MaxAccounts,
		AllowStopStreams: false,
		AllowInsights:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.BroadcastBinMessage(ctx, bin1.ID, sarah, BinBroadcastInput{Message: "Blocked"})
	assertStatus(t, err, http.StatusForbidden)
	if _, err := svc.BroadcastBinMessage(ctx, bin1.ID, owner, BinBroadcastInput{Message: "Admin override"}); err != nil {
		t.Fatalf("admin should be allowed to broadcast when allow_stop_streams=false: %v", err)
	}

	// 4. Delegated Audit BinName preserved even after DeleteBin, and Owner entries get "Owner / Templates"!
	_, err = svc.CreateBinTemplate(ctx, owner, BinTemplateInput{Name: "Audit Check Tier", MaxAccounts: 5})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteBin(ctx, owner, bin1.ID); err != nil {
		t.Fatal(err)
	}
	allAudit := svc.store.ListAudit("", 20)
	var sawDelete, sawTemplate bool
	for _, a := range allAudit {
		if a.Action == "bin.delete" && a.BinID == bin1.ID {
			sawDelete = true
			if a.BinName != "Oakwood Bin" {
				t.Fatalf("deleted bin audit BinName = %q, want Oakwood Bin", a.BinName)
			}
		}
		if a.Action == "template.create" {
			sawTemplate = true
			if a.BinName != "Owner / Templates" {
				t.Fatalf("owner audit BinName = %q, want Owner / Templates", a.BinName)
			}
		}
	}
	if !sawDelete || !sawTemplate {
		t.Fatalf("expected both bin.delete and template.create entries in audit")
	}
}

func TestMemberLoginSessionsAndSignOutAllDevices(t *testing.T) {
	baseNow := time.Date(2026, 7, 15, 18, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupILService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	fake.mu.Lock()
	fake.loginSessions = map[int][]siloclient.LoginSession{
		3: {
			{ID: "6f1c2a1e-8d3b-4f0e-9a7c-2b5d8e1f3a4c", DeviceName: "Hotel TV", DevicePlatform: "tvOS", IPAddress: "203.0.113.10", CreatedAt: baseNow.Add(-2 * time.Hour).Format(time.RFC3339)},
			{ID: "7a2b3c4d-8d3b-4f0e-9a7c-2b5d8e1f3a4d", DeviceName: "Living Room Apple TV", DevicePlatform: "tvOS", IPAddress: "192.168.1.20", CreatedAt: baseNow.Add(-24 * time.Hour).Format(time.RFC3339)},
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "play-david-1", UserID: "3", Username: "david", MediaTitle: "Inception"},
	}
	fake.mu.Unlock()

	// 1. List member login sessions shows 2 devices + 1 active stream.
	view, err := svc.ListMemberLoginSessions(ctx, bin1.ID, 3, sarah)
	if err != nil {
		t.Fatalf("ListMemberLoginSessions: %v", err)
	}
	if len(view.Sessions) != 2 || view.ActiveStreams != 1 || view.Username != "david" {
		t.Fatalf("unexpected login sessions view: %+v", view)
	}

	// 2. Revoke single session logs human device name (NOT raw UUID).
	if err := svc.RevokeMemberLoginSession(ctx, bin1.ID, 3, "6f1c2a1e-8d3b-4f0e-9a7c-2b5d8e1f3a4c", sarah); err != nil {
		t.Fatalf("RevokeMemberLoginSession: %v", err)
	}
	audit := svc.store.ListAudit(bin1.ID, 5)
	if audit[0].Action != "member.session_revoke" || !strings.Contains(audit[0].Detail, "Hotel TV") || strings.Contains(audit[0].Detail, "6f1c2a1e") {
		t.Fatalf("expected human device name in audit without UUID, got %+v", audit[0])
	}

	// 3. Cannot sign out own account via SignOutMemberAllDevices.
	_, err = svc.SignOutMemberAllDevices(ctx, bin1.ID, 2, sarah)
	assertStatus(t, err, http.StatusBadRequest)

	// 4. Sign out all remaining devices revokes remaining login sessions AND stops active playback streams.
	res, err := svc.SignOutMemberAllDevices(ctx, bin1.ID, 3, sarah)
	if err != nil {
		t.Fatalf("SignOutMemberAllDevices: %v", err)
	}
	if res.LoginSessionsRevoked != 1 || res.StreamsStopped != 1 {
		t.Fatalf("sign out all result = %+v, want revoked=1 stopped=1", res)
	}
	audit = svc.store.ListAudit(bin1.ID, 5)
	if audit[0].Action != "member.sign_out_all" || audit[0].Target != "david" {
		t.Fatalf("unexpected sign_out_all audit: %+v", audit[0])
	}
}
