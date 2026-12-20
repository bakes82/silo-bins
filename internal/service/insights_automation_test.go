package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type iaFakeSilo struct {
	mu               sync.Mutex
	groups           map[int64]siloclient.AccessGroup
	users            map[int]siloclient.AdminUser
	profiles         map[int][]siloclient.UserProfile
	ownerProfiles    []siloclient.UserProfile
	profileCalls     int
	mediaDetails     map[string]siloclient.RequestMediaDetail // "movie:123" | "series:456"
	detailCalls      map[string]int
	detailProfileHdr []string
	sections         map[string][]siloclient.ProfileSectionSetting // "uid:pid"
	sectionPushes    []sectionPushRecord
	sessions         []siloclient.PlaybackSession
	history          []siloclient.PlaybackHistoryEntry
	requests         []siloclient.MediaRequest
	approvedReqIDs   []string
	declinedReqs     map[string]string
	terminatedSessID []string
}

type sectionPushRecord struct {
	UserID    int
	ProfileID string
	Overrides []map[string]any
}

func floatPtr(v float64) *float64 { return &v }

func newIAFakeSilo(baseNow time.Time) *iaFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	p10 := "10"
	created := baseNow.Add(-90 * 24 * time.Hour).Format(time.RFC3339)

	defaultSections := []siloclient.ProfileSectionSetting{
		{ID: "continue_watching", Title: "Continue Watching", SectionType: "continue_watching", Position: 0},
		{ID: "recently_added", Title: "Recently Added", SectionType: "recently_added", Position: 1},
		{ID: "trending", Title: "Trending", SectionType: "trending", Position: 2},
		{ID: "holiday_picks", Title: "Holiday Picks", SectionType: "holiday_picks", Position: 3},
	}

	return &iaFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Oakwood Bin", GroupMaxStreams: 6, MaxStreams: 4, MaxProfiles: 5, TranscodeAllowed: true, RequestsAllowed: true},
			11: {ID: "11", ParentGroupID: &p10, Name: "Kids Room", GroupMaxStreams: 2, MaxStreams: 1, MaxProfiles: 3, TranscodeAllowed: true, RequestsAllowed: true},
			20: {ID: "20", Name: "Other Bin", GroupMaxStreams: 4, MaxStreams: 2, MaxProfiles: 3, TranscodeAllowed: true, RequestsAllowed: true},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true, CreatedAt: created},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created},
			3: {ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created},
			4: {ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: created},
			5: {ID: "5", Username: "outsider", Role: "user", Enabled: true, AccessGroupID: &g20, CreatedAt: created},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {{ID: "p-david", Name: "David", IsPrimary: true}},
			4: {{ID: "p-maya", Name: "Maya", IsPrimary: true, IsChild: true}},
			5: {{ID: "p-out", Name: "Outsider", IsPrimary: true}},
		},
		ownerProfiles: []siloclient.UserProfile{
			{ID: "p-owner-secondary", Name: "Guest", IsPrimary: false},
			{ID: "p-owner-primary", Name: "Owner", IsPrimary: true},
		},
		mediaDetails: map[string]siloclient.RequestMediaDetail{},
		detailCalls:  map[string]int{},
		sections: map[string][]siloclient.ProfileSectionSetting{
			"2:p-sarah": defaultSections,
			"3:p-david": defaultSections,
			"4:p-maya":  defaultSections,
		},
		declinedReqs: map[string]string{},
	}
}

func (f *iaFakeSilo) handler() http.Handler {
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
			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "sections" && parts[4] == "settings" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2]
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sections[key]})
			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "sections" && r.Method == http.MethodPut:
				var body struct {
					Overrides []map[string]any `json:"overrides"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.sectionPushes = append(f.sectionPushes, sectionPushRecord{
					UserID:    uid,
					ProfileID: parts[2],
					Overrides: body.Overrides,
				})
				w.WriteHeader(http.StatusOK)
			case len(parts) == 2 && parts[1] == "login-sessions" && r.Method == http.MethodDelete:
				_ = json.NewEncoder(w).Encode(map[string]any{"revoked": 2})
			default:
				w.WriteHeader(http.StatusNotFound)
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			items := make([]siloclient.PlaybackSession, len(f.sessions))
			copy(items, f.sessions)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
			f.terminatedSessID = append(f.terminatedSessID, sid)
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			q := r.URL.Query()
			endedAfterStr := q.Get("ended_after")
			uidFilter, _ := strconv.Atoi(q.Get("user_id"))
			var endedAfter time.Time
			if endedAfterStr != "" {
				endedAfter, _ = time.Parse(time.RFC3339, endedAfterStr)
			}
			filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(f.history))
			for _, h := range f.history {
				if uidFilter > 0 && h.NumericUserID() != uidFilter {
					continue
				}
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

		case r.Method == http.MethodGet && p == "/api/v2/admin/requests":
			items := make([]siloclient.MediaRequest, len(f.requests))
			copy(items, f.requests)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/approve"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/approve")
			f.approvedReqIDs = append(f.approvedReqIDs, id)
			for i := range f.requests {
				if f.requests[i].ID == id {
					f.requests[i].Status = "approved"
					f.requests[i].State = "approved"
				}
			}
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/decline"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/decline")
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.declinedReqs[id] = body.Reason
			for i := range f.requests {
				if f.requests[i].ID == id {
					f.requests[i].Status = "declined"
					f.requests[i].State = "declined"
					f.requests[i].Outcome = "declined"
					f.requests[i].OutcomeReason = body.Reason
				}
			}
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && p == "/api/v2/profiles":
			f.profileCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.ownerProfiles})

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/requests/media-detail/"):
			rest := strings.TrimPrefix(p, "/api/v2/admin/requests/media-detail/")
			parts := strings.Split(rest, "/")
			if len(parts) != 2 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			key := parts[0] + ":" + parts[1]
			f.detailCalls[key]++
			f.detailProfileHdr = append(f.detailProfileHdr, r.Header.Get("X-Profile-ID"))
			detail, ok := f.mediaDetails[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(detail)

		case r.Method == http.MethodGet && (p == "/api/v2/admin/invitations" || p == "/api/v2/admin/invite-codes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func setupIAService(t *testing.T, baseNow time.Time) (*Service, *iaFakeSilo, store.Bin, func(time.Time)) {
	t.Helper()
	fake := newIAFakeSilo(baseNow)
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-key",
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
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, fake, bin, setNow
}

func TestFullMemberActivityAndKilledStreamsCorrelation(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 20, 0, 0, 0, time.UTC)
	svc, fake, bin, setNow := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Simulate live session for david and stop it manually -> creates session.stop audit at baseNow-10m.
	stopAt := baseNow.Add(-10 * time.Minute)
	setNow(stopAt)
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:   "sess-manual-kill",
			UserID:      "3",
			Username:    "david",
			ProfileName: "David",
			MediaTitle:  "Dune: Part Two",
			MediaType:   "movie",
			PlayMethod:  "transcode",
			StartedAt:   stopAt.Add(-20 * time.Minute).Format(time.RFC3339),
		},
	}
	if err := svc.StopBinSession(ctx, bin.ID, "sess-manual-kill", "Freeing transcode slot", mgr); err != nil {
		t.Fatalf("StopBinSession: %v", err)
	}

	// Simulate sign-out-all for maya at baseNow-5m.
	setNow(baseNow.Add(-5 * time.Minute))
	fake.sessions = nil
	if _, err := svc.SignOutMemberAllDevices(ctx, bin.ID, 4, mgr); err != nil {
		t.Fatalf("SignOutMemberAllDevices: %v", err)
	}

	// Advance back to baseNow and populate history + 1 active live session.
	setNow(baseNow)
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:      "sess-live-now",
			UserID:         "2",
			Username:       "sarah",
			ProfileName:    "Sarah",
			MediaItemID:    "movie:live",
			MediaTitle:     "Arrival",
			MediaType:      "movie",
			PlayMethod:     "direct_play",
			ClientName:     "Apple TV",
			ClientIP:       "192.168.1.20",
			StreamLocation: "local",
			StartedAt:      baseNow.Add(-15 * time.Minute).Format(time.RFC3339),
			FileDuration:   6960,
		},
	}
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Correlates within ±2m with manual stop audit for david.
		{
			SessionID:         "sess-manual-kill",
			UserID:            "3",
			Username:          "david",
			ProfileName:       "David",
			MediaItemID:       "movie:dune2",
			MediaTitle:        "Dune: Part Two",
			MediaType:         "movie",
			LibraryName:       strPtr("4K Movies"),
			PlayMethod:        "transcode",
			TargetBitrateKbps: intPtr(8000),
			TargetResolution:  strPtr("1080p"),
			SourceResolution:  strPtr("2160p"),
			ClientName:        strPtr("Chrome Web"),
			ClientIP:          strPtr("203.0.113.5"),
			StreamLocation:    strPtr("remote"),
			StartedAt:         stopAt.Add(-20 * time.Minute).Format(time.RFC3339),
			EndedAt:           stopAt.Add(30 * time.Second).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(1200),
			DurationSeconds:   floatPtr(9900),
			EndReason:         strPtr("terminated"),
		},
		// Unmatched core termination (VIP preemption) for sarah 2h ago.
		{
			SessionID:         "sess-core-preempt",
			UserID:            "2",
			Username:          "sarah",
			ProfileName:       "Sarah",
			MediaItemID:       "movie:blade",
			MediaTitle:        "Blade Runner 2049",
			MediaType:         "movie",
			LibraryName:       strPtr("Movies"),
			PlayMethod:        "direct_play",
			SourceBitrateKbps: intPtr(15000),
			ClientName:        strPtr("Nvidia Shield"),
			ClientIP:          strPtr("192.168.1.15"),
			StreamLocation:    strPtr("local"),
			StartedAt:         baseNow.Add(-3 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-2 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(3600),
			DurationSeconds:   floatPtr(9800),
			EndReason:         strPtr("terminated"),
		},
		// Early drop-off for maya (600s watched out of 6000s = 10%, !completed).
		{
			SessionID:       "sess-drop",
			UserID:          "4",
			Username:        "maya",
			ProfileName:     "Maya",
			MediaItemID:     "movie:slow",
			MediaTitle:      "Slow Burn",
			MediaType:       "movie",
			LibraryName:     strPtr("Kids Movies"),
			PlayMethod:      "remux",
			ClientName:      strPtr("iPad"),
			ClientIP:        strPtr("198.51.100.12"),
			StreamLocation:  strPtr("remote"),
			StartedAt:       baseNow.Add(-25 * time.Hour).Format(time.RFC3339),
			EndedAt:         baseNow.Add(-24 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:   floatPtr(600),
			DurationSeconds: floatPtr(6000),
			PausedSeconds:   floatPtr(120),
			Completed:       false,
		},
		// Completed play 45 days ago (only visible in 90d range).
		{
			SessionID:       "sess-old-90d",
			UserID:          "3",
			Username:        "david",
			ProfileName:     "David",
			MediaItemID:     "movie:classic",
			MediaTitle:      "Casablanca",
			MediaType:       "movie",
			LibraryName:     strPtr("Classics"),
			PlayMethod:      "direct_play",
			ClientName:      strPtr("Apple TV"),
			StreamLocation:  strPtr("local"),
			StartedAt:       baseNow.Add(-45 * 24 * time.Hour).Format(time.RFC3339),
			EndedAt:         baseNow.Add(-45*24*time.Hour + 100*time.Minute).Format(time.RFC3339),
			PlayedSeconds:   floatPtr(6000),
			DurationSeconds: floatPtr(6120),
			Completed:       true,
		},
		// Outsider user (must never appear in Oakwood Bin).
		{
			SessionID:       "sess-outsider",
			UserID:          "5",
			Username:        "outsider",
			MediaTitle:      "Secret Outsider Movie",
			PlayMethod:      "direct_play",
			StartedAt:       baseNow.Add(-1 * time.Hour).Format(time.RFC3339),
			EndedAt:         baseNow.Add(-30 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:   floatPtr(1800),
			DurationSeconds: floatPtr(3600),
			EndReason:       strPtr("terminated"),
		},
	}

	// Verify KilledStreams correlation in BinInsightsView.
	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", mgr)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	if len(ins.KilledStreams) != 3 {
		t.Fatalf("expected 3 killed streams (sign_out_all, correlated manual_stop, core_terminated), got %d: %+v", len(ins.KilledStreams), ins.KilledStreams)
	}
	// Sorted newest first: sign_out_all (-5m), manual_stop (-10m), core_terminated (-2h).
	if ins.KilledStreams[0].Source != "sign_out_all" || ins.KilledStreams[0].Username != "maya" {
		t.Fatalf("killed[0] = %+v, want sign_out_all for maya", ins.KilledStreams[0])
	}
	if ins.KilledStreams[1].Source != "manual_stop" || ins.KilledStreams[1].SessionID != "sess-manual-kill" ||
		ins.KilledStreams[1].ClientName != "Chrome Web" || ins.KilledStreams[1].WatchedMinutes != 20.0 ||
		ins.KilledStreams[1].Reason != "Freeing transcode slot" {
		t.Fatalf("killed[1] not enriched properly: %+v", ins.KilledStreams[1])
	}
	if ins.KilledStreams[2].Source != "core_terminated" || ins.KilledStreams[2].ActorUsername != "silo-core" ||
		ins.KilledStreams[2].SessionID != "sess-core-preempt" {
		t.Fatalf("killed[2] = %+v, want core_terminated for sarah", ins.KilledStreams[2])
	}

	// Verify Full Member Activity filters!
	all7d, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "7d"}, mgr)
	if err != nil {
		t.Fatalf("GetBinActivity(7d): %v", err)
	}
	if all7d.TotalMatched != 4 || len(all7d.Items) != 4 {
		t.Fatalf("expected 4 items in 7d (1 live + 3 history, no outsider), got %d", all7d.TotalMatched)
	}
	if !all7d.Items[0].IsLive || all7d.Items[0].SessionID != "sess-live-now" {
		t.Fatalf("expected live session first, got %+v", all7d.Items[0])
	}

	// Filter by outcome=dropped
	dropped, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "7d", Outcome: "dropped"}, mgr)
	if err != nil || dropped.TotalMatched != 1 || dropped.Items[0].SessionID != "sess-drop" {
		t.Fatalf("outcome=dropped: %+v err=%v", dropped, err)
	}

	// Filter by outcome=terminated + check correlated kill_reason
	terminated, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "7d", Outcome: "terminated"}, mgr)
	if err != nil || terminated.TotalMatched != 2 {
		t.Fatalf("outcome=terminated: %+v err=%v", terminated, err)
	}
	if terminated.Items[0].KillReason != "Freeing transcode slot" {
		t.Fatalf("expected correlated kill_reason on manual stop, got %q", terminated.Items[0].KillReason)
	}

	// Filter by user_id + method + location
	davidRemoteTranscode, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{
		Range: "7d", UserID: 3, Method: "transcode", Location: "remote",
	}, mgr)
	if err != nil || davidRemoteTranscode.TotalMatched != 1 || davidRemoteTranscode.Items[0].SessionID != "sess-manual-kill" {
		t.Fatalf("filtered david remote transcode: %+v err=%v", davidRemoteTranscode, err)
	}

	// Filter by q (library_name) + 90d range + limit
	classic90d, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "90d", Query: "Classics"}, mgr)
	if err != nil || classic90d.TotalMatched != 1 || classic90d.Items[0].Title != "Casablanca" {
		t.Fatalf("90d search Classics: %+v err=%v", classic90d, err)
	}

	// Outsider user_id returns empty (Bin isolation).
	outAct, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "7d", UserID: 5}, mgr)
	if err != nil || outAct.TotalMatched != 0 {
		t.Fatalf("outsider activity should be empty, got %+v err=%v", outAct, err)
	}
}

func TestDropOffBufferingRewatchAndBandwidthPeakMbps(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 22, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	t0 := baseNow.Add(-4 * time.Hour)
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Early drop-off #1 on "Heavy Movie" (watched 300s / 3600s = 8.3%) + buffering + heavy pause (420s).
		{
			SessionID:         "h1",
			UserID:            "3",
			Username:          "david",
			MediaItemID:       "m:heavy",
			MediaTitle:        "Heavy Movie",
			MediaType:         "movie",
			PlayMethod:        "transcode",
			TargetBitrateKbps: intPtr(10000), // 10 Mbps remote
			AdaptationReasons: []string{"buffering", "bitrate_limit"},
			ClientName:        strPtr("Chrome Web"),
			StreamLocation:    strPtr("remote"),
			StartedAt:         t0.Format(time.RFC3339),
			EndedAt:           t0.Add(30 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(300),
			DurationSeconds:   floatPtr(3600),
			PausedSeconds:     floatPtr(420),
			Completed:         false,
		},
		// Early drop-off #2 on "Heavy Movie" overlapping remote with h1! (10 + 22 = 32 Mbps peak!)
		{
			SessionID:        "h2",
			UserID:           "4",
			Username:         "maya",
			MediaItemID:      "m:heavy",
			MediaTitle:       "Heavy Movie",
			MediaType:        "movie",
			PlayMethod:       "direct_play",
			SourceResolution: strPtr("2160p"), // inferred 22000 kbps = 22 Mbps remote
			ClientName:       strPtr("Roku"),
			StreamLocation:   strPtr("remote"),
			StartedAt:        t0.Add(10 * time.Minute).Format(time.RFC3339),
			EndedAt:          t0.Add(25 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:    floatPtr(400),
			DurationSeconds:  floatPtr(3600),
			PausedSeconds:    floatPtr(60),
			Completed:        false,
		},
		// Local direct play (must NOT add to PeakRemoteMbps!) + rewatch #1 of "Bluey"
		{
			SessionID:         "h3",
			UserID:            "4",
			Username:          "maya",
			MediaItemID:       "ep:bluey1",
			MediaTitle:        "Sleepytime",
			SeriesTitle:       "Bluey",
			MediaType:         "episode",
			PlayMethod:        "direct_play",
			SourceBitrateKbps: intPtr(8000),
			ClientName:        strPtr("Apple TV"),
			StreamLocation:    strPtr("local"),
			StartedAt:         t0.Add(15 * time.Minute).Format(time.RFC3339),
			EndedAt:           t0.Add(23 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(480),
			DurationSeconds:   floatPtr(480),
			Completed:         true,
		},
		// Rewatch #2 of "Bluey" by maya
		{
			SessionID:         "h4",
			UserID:            "4",
			Username:          "maya",
			MediaItemID:       "ep:bluey1",
			MediaTitle:        "Sleepytime",
			SeriesTitle:       "Bluey",
			MediaType:         "episode",
			PlayMethod:        "direct_play",
			SourceBitrateKbps: intPtr(8000),
			ClientName:        strPtr("Apple TV"),
			StreamLocation:    strPtr("local"),
			StartedAt:         t0.Add(60 * time.Minute).Format(time.RFC3339),
			EndedAt:           t0.Add(68 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(480),
			DurationSeconds:   floatPtr(480),
			Completed:         true,
		},
		// Rewatch #3 of "Bluey" by maya
		{
			SessionID:         "h5",
			UserID:            "4",
			Username:          "maya",
			MediaItemID:       "ep:bluey1",
			MediaTitle:        "Sleepytime",
			SeriesTitle:       "Bluey",
			MediaType:         "episode",
			PlayMethod:        "direct_play",
			SourceBitrateKbps: intPtr(8000),
			ClientName:        strPtr("Apple TV"),
			StreamLocation:    strPtr("local"),
			StartedAt:         t0.Add(90 * time.Minute).Format(time.RFC3339),
			EndedAt:           t0.Add(98 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     floatPtr(480),
			DurationSeconds:   floatPtr(480),
			Completed:         true,
		},
		// Short trailer (<300s duration) stopped early — MUST NOT count as early drop-off.
		{
			SessionID:       "h6",
			UserID:          "2",
			Username:        "sarah",
			MediaItemID:     "clip:trailer",
			MediaTitle:      "Trailer",
			MediaType:       "movie",
			PlayMethod:      "direct_play",
			ClientName:      strPtr("iOS"),
			StartedAt:       t0.Add(100 * time.Minute).Format(time.RFC3339),
			EndedAt:         t0.Add(101 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:   floatPtr(35),
			DurationSeconds: floatPtr(180),
			Completed:       false,
		},
	}

	// Unit-test estimateBitrateKbps resolution fallbacks directly.
	if got := estimateBitrateKbps(siloclient.PlaybackHistoryEntry{PlayMethod: "direct_play", SourceResolution: strPtr("4k")}); got != 22000 {
		t.Fatalf("estimateBitrateKbps 4k = %d, want 22000", got)
	}
	if got := estimateBitrateKbps(siloclient.PlaybackHistoryEntry{PlayMethod: "direct_play", SourceResolution: strPtr("1440p")}); got != 12000 {
		t.Fatalf("estimateBitrateKbps 1440p = %d, want 12000", got)
	}
	if got := estimateBitrateKbps(siloclient.PlaybackHistoryEntry{PlayMethod: "direct_play", SourceResolution: strPtr("1080p")}); got != 7500 {
		t.Fatalf("estimateBitrateKbps 1080p = %d, want 7500", got)
	}
	if got := estimateBitrateKbps(siloclient.PlaybackHistoryEntry{PlayMethod: "transcode", TargetResolution: strPtr("720p")}); got != 3800 {
		t.Fatalf("estimateBitrateKbps 720p = %d, want 3800", got)
	}
	if got := estimateBitrateKbps(siloclient.PlaybackHistoryEntry{PlayMethod: "direct_play"}); got != 6000 {
		t.Fatalf("estimateBitrateKbps default = %d, want 6000", got)
	}

	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", mgr)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}

	// #1 Drop-Off Analytics assertions
	if ins.DropOffs.EarlyDropOffCount != 2 {
		t.Fatalf("EarlyDropOffCount = %d, want 2", ins.DropOffs.EarlyDropOffCount)
	}
	if ins.DropOffs.BufferingEventsCount != 1 {
		t.Fatalf("BufferingEventsCount = %d, want 1", ins.DropOffs.BufferingEventsCount)
	}
	if ins.DropOffs.TotalPausedMinutes != 8.0 {
		t.Fatalf("TotalPausedMinutes = %.1f, want 8.0", ins.DropOffs.TotalPausedMinutes)
	}
	if len(ins.DropOffs.EarlyDropOffs) != 1 || ins.DropOffs.EarlyDropOffs[0].Title != "Heavy Movie" || ins.DropOffs.EarlyDropOffs[0].EarlyStops != 2 {
		t.Fatalf("unexpected EarlyDropOffs: %+v", ins.DropOffs.EarlyDropOffs)
	}
	if len(ins.DropOffs.TopRewatched) < 1 || ins.DropOffs.TopRewatched[0].Title != "Bluey — Sleepytime" ||
		ins.DropOffs.TopRewatched[0].TopRewatcher != "maya" || ins.DropOffs.TopRewatched[0].TopRewatcherPlays != 3 {
		t.Fatalf("unexpected TopRewatched: %+v", ins.DropOffs.TopRewatched)
	}
	if len(ins.DropOffs.BufferingHotspots) != 1 || ins.DropOffs.BufferingHotspots[0].Username != "david" ||
		ins.DropOffs.BufferingHotspots[0].BufferingSessions != 1 || ins.DropOffs.BufferingHotspots[0].HeavyPauseSessions != 1 {
		t.Fatalf("unexpected BufferingHotspots: %+v", ins.DropOffs.BufferingHotspots)
	}

	// #2 Bandwidth assertions
	bw := ins.Bandwidth
	if bw.LocalSessions != 3 || bw.RemoteSessions != 2 || bw.UnknownLocationSessions != 1 {
		t.Fatalf("unexpected bandwidth session counts: %+v", bw)
	}
	if bw.RemotePercent != 40.0 {
		t.Fatalf("RemotePercent = %.1f, want 40.0", bw.RemotePercent)
	}
	if bw.PeakRemoteMbps != 32.0 {
		t.Fatalf("PeakRemoteMbps = %.1f, want 32.0 (10 + 22 overlapping remote)", bw.PeakRemoteMbps)
	}
	// maya remote: 22000 kbps * 1000 / 8 * 400s = 1.10 GB; david remote: 10000 kbps * 1000 / 8 * 300s = 0.38 GB.
	if bw.EstimatedRemoteGB != 1.48 {
		t.Fatalf("EstimatedRemoteGB = %.2f, want 1.48", bw.EstimatedRemoteGB)
	}
	if len(bw.Members) < 2 || bw.Members[0].Username != "maya" || bw.Members[0].RemoteGB != 1.10 {
		t.Fatalf("unexpected bandwidth members ordering: %+v", bw.Members)
	}
}

func TestBinRewindSuperlativesAndMemberHubRewind(t *testing.T) {
	// Saturday 2026-10-17 23:00 UTC
	baseNow := time.Date(2026, 10, 17, 23, 30, 0, 0, time.UTC)
	svc, fake, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Build a 3-day streak (Oct 15, 16, 17), night-owl plays for david, 3 direct plays for sarah, rewatches for maya, remote GB for david.
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Day 1 (Oct 15 20:00) - sarah direct play #1
		{
			SessionID: "r1", UserID: "2", Username: "sarah", MediaItemID: "m:1", MediaTitle: "Interstellar", MediaType: "movie",
			PlayMethod: "direct_play", ClientName: strPtr("Apple TV"), StreamLocation: strPtr("local"),
			StartedAt: "2026-10-15T20:00:00Z", EndedAt: "2026-10-15T22:00:00Z", PlayedSeconds: floatPtr(7200), Completed: true,
		},
		// Day 2 (Oct 16 20:00) - sarah direct play #2
		{
			SessionID: "r2", UserID: "2", Username: "sarah", MediaItemID: "m:2", MediaTitle: "Inception", MediaType: "movie",
			PlayMethod: "direct_play", ClientName: strPtr("Apple TV"), StreamLocation: strPtr("local"),
			StartedAt: "2026-10-16T20:00:00Z", EndedAt: "2026-10-16T22:00:00Z", PlayedSeconds: floatPtr(7200), Completed: true,
		},
		// Day 3 (Oct 17 20:00, Saturday) - sarah direct play #3
		{
			SessionID: "r3", UserID: "2", Username: "sarah", MediaItemID: "m:3", MediaTitle: "Tenet", MediaType: "movie",
			PlayMethod: "direct_play", ClientName: strPtr("Apple TV"), StreamLocation: strPtr("local"),
			StartedAt: "2026-10-17T20:00:00Z", EndedAt: "2026-10-17T21:30:00Z", PlayedSeconds: floatPtr(5400), Completed: true,
		},
		// Day 3 (Oct 17 23:00, Saturday) - david night owl + remote road warrior
		{
			SessionID: "r4", UserID: "3", Username: "david", MediaItemID: "m:4", MediaTitle: "Dune", MediaType: "movie",
			PlayMethod: "transcode", TargetBitrateKbps: intPtr(12000), ClientName: strPtr("iPad"), StreamLocation: strPtr("remote"),
			StartedAt: "2026-10-17T23:00:00Z", EndedAt: "2026-10-17T23:30:00Z", PlayedSeconds: floatPtr(1800), Completed: false,
		},
		// Day 3 (Oct 17 20:15 & 20:45, Saturday) - maya rewatch royalty
		{
			SessionID: "r5", UserID: "4", Username: "maya", MediaItemID: "m:5", MediaTitle: "Frozen", MediaType: "movie",
			PlayMethod: "direct_play", ClientName: strPtr("Roku"), StreamLocation: strPtr("local"),
			StartedAt: "2026-10-17T20:15:00Z", EndedAt: "2026-10-17T20:45:00Z", PlayedSeconds: floatPtr(1800), Completed: true,
		},
		{
			SessionID: "r6", UserID: "4", Username: "maya", MediaItemID: "m:5", MediaTitle: "Frozen", MediaType: "movie",
			PlayMethod: "direct_play", ClientName: strPtr("Roku"), StreamLocation: strPtr("local"),
			StartedAt: "2026-10-17T20:50:00Z", EndedAt: "2026-10-17T21:20:00Z", PlayedSeconds: floatPtr(1800), Completed: true,
		},
	}

	ins, err := svc.GetBinInsights(ctx, bin.ID, "30d", mgr)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	rew := ins.Rewind
	if rew.RangeLabel != "Last 30 Days" || rew.TotalPlays != 6 || rew.CompletedTitles != 5 {
		t.Fatalf("unexpected BinRewindSummary: %+v", rew)
	}
	if rew.BusiestDayOfWeek != "Saturday" || rew.BusiestHourLabel != "8:00 PM" {
		t.Fatalf("unexpected busiest day/hour: day=%q hour=%q", rew.BusiestDayOfWeek, rew.BusiestHourLabel)
	}
	if rew.LongestBinStreakDays != 3 {
		t.Fatalf("LongestBinStreakDays = %d, want 3", rew.LongestBinStreakDays)
	}
	if rew.TopTitle != "Frozen" || rew.TopTitlePlays != 2 {
		t.Fatalf("TopTitle = %q (%d), want Frozen (2)", rew.TopTitle, rew.TopTitlePlays)
	}

	badges := map[string]string{}
	for _, sup := range rew.Superlatives {
		badges[sup.Badge] = sup.Username
	}
	wantBadges := map[string]string{
		"Biggest Binger":       "sarah",
		"Direct Play Champion": "sarah",
		"Night Owl":            "david",
		"Rewatch Royalty":      "maya",
		"Remote Road Warrior":  "david",
	}
	for b, u := range wantBadges {
		if badges[b] != u {
			t.Fatalf("superlative %q = %q, want %q (all=%+v)", b, badges[b], u, rew.Superlatives)
		}
	}

	// MemberHub personal Rewind for sarah (3 plays, 100% Direct Play, 3-day streak -> Direct Play Purist).
	hub, err := svc.GetMemberHub(ctx, Viewer{UserID: 2, UserName: "sarah", AccessGroupID: 10})
	if err != nil {
		t.Fatalf("GetMemberHub(sarah): %v", err)
	}
	if hub.Rewind == nil {
		t.Fatalf("expected non-nil MemberRewind for sarah")
	}
	if hub.Rewind.RangeLabel != "Last 30 Days" || hub.Rewind.TotalPlays != 3 ||
		hub.Rewind.LongestStreakDays != 3 || hub.Rewind.FavoriteClient != "Apple TV" ||
		hub.Rewind.Persona != "Direct Play Purist" {
		t.Fatalf("unexpected sarah MemberRewind: %+v", hub.Rewind)
	}

	// Clear history -> MemberRewind is nil when 0 plays.
	fake.history = nil
	hubEmpty, err := svc.GetMemberHub(ctx, Viewer{UserID: 3, UserName: "david", AccessGroupID: 10})
	if err != nil {
		t.Fatalf("GetMemberHub(david): %v", err)
	}
	if hubEmpty.Rewind != nil {
		t.Fatalf("expected nil MemberRewind with 0 plays, got %+v", hubEmpty.Rewind)
	}
}

func TestOnboardingWizardCRUDCompletionAndMemberHub(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 18, 0, 0, 0, time.UTC)
	svc, _, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}
	member := Viewer{UserID: 3, UserName: "david", AccessGroupID: 10}

	// 1. Default unconfigured onboarding config.
	defCfg, err := svc.GetBinOnboarding(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetBinOnboarding: %v", err)
	}
	if !defCfg.Enabled || defCfg.Headline != "Welcome to Oakwood Bin" || len(defCfg.HouseRules) != 3 || !defCfg.ShowDirectPlayTips || !defCfg.ShowApplyHomeStep {
		t.Fatalf("unexpected default onboarding config: %+v", defCfg)
	}

	// 2. Reject invalid link URL.
	_, err = svc.UpdateBinOnboarding(ctx, bin.ID, mgr, store.BinOnboardingConfig{
		Enabled:        true,
		Headline:       "Hello!",
		CustomAppLinks: []store.OnboardingLink{{Label: "Bad", URL: "javascript:alert(1)"}},
	})
	if err == nil {
		t.Fatalf("expected error for invalid onboarding link URL")
	}

	// 3. Valid update + audit hygiene check.
	saved, err := svc.UpdateBinOnboarding(ctx, bin.ID, mgr, store.BinOnboardingConfig{
		Enabled:            true,
		Headline:           "Welcome Home!",
		WelcomeMessage:     "Enjoy the movies.",
		HouseRules:         []string{"Rule A", "  ", "Rule B"},
		ShowDirectPlayTips: true,
		ShowApplyHomeStep:  true,
		CustomAppLinks:     []store.OnboardingLink{{Label: "Apple TV App", URL: "https://apps.apple.com/silo", Platform: "tvOS"}},
	})
	if err != nil {
		t.Fatalf("UpdateBinOnboarding: %v", err)
	}
	if saved.Headline != "Welcome Home!" || len(saved.HouseRules) != 2 || len(saved.CustomAppLinks) != 1 || saved.UpdatedAt == nil {
		t.Fatalf("unexpected saved onboarding config: %+v", saved)
	}

	// 4. MemberHub shows onboarding incomplete, then completes & resets.
	hubBefore, err := svc.GetMemberHub(ctx, member)
	if err != nil {
		t.Fatalf("GetMemberHub before: %v", err)
	}
	if hubBefore.Onboarding == nil || hubBefore.Onboarding.Completed || hubBefore.Onboarding.Config.Headline != "Welcome Home!" {
		t.Fatalf("unexpected MemberHub onboarding before completion: %+v", hubBefore.Onboarding)
	}

	doneView, err := svc.CompleteMemberOnboarding(ctx, member, true)
	if err != nil || !doneView.Completed || doneView.CompletedAt == "" {
		t.Fatalf("CompleteMemberOnboarding(true): %+v err=%v", doneView, err)
	}
	hubAfter, err := svc.GetMemberHub(ctx, member)
	if err != nil || hubAfter.Onboarding == nil || !hubAfter.Onboarding.Completed {
		t.Fatalf("MemberHub onboarding not marked complete: %+v err=%v", hubAfter.Onboarding, err)
	}

	resetView, err := svc.CompleteMemberOnboarding(ctx, member, false)
	if err != nil || resetView.Completed || resetView.CompletedAt != "" {
		t.Fatalf("CompleteMemberOnboarding(false): %+v err=%v", resetView, err)
	}

	// 5. Explicit Enabled=false stays false (does not revert to default!).
	disabled, err := svc.UpdateBinOnboarding(ctx, bin.ID, mgr, store.BinOnboardingConfig{
		Enabled: false,
	})
	if err != nil || disabled.Enabled {
		t.Fatalf("expected Enabled=false to persist, got %+v err=%v", disabled, err)
	}

	// 6. Per-Sub-Bin onboarding override takes precedence for Sub-Bin members and falls back on reset.
	// Re-enable Bin Default first.
	_, err = svc.UpdateBinOnboarding(ctx, bin.ID, mgr, store.BinOnboardingConfig{
		Enabled:    true,
		Headline:   "Bin Default Welcome",
		HouseRules: []string{"Default Rule"},
	})
	if err != nil {
		t.Fatalf("re-enable default: %v", err)
	}
	subView, err := svc.UpdateSubBinOnboarding(ctx, bin.ID, 11, mgr, store.BinOnboardingConfig{
		Enabled:        true,
		Headline:       "Kids Welcome!",
		WelcomeMessage: "Bedtime is 8 PM on school nights.",
		HouseRules:     []string{"Ask Mom or Dad before requesting PG-13 movies."},
	})
	if err != nil || subView.SubBinOverrides[11].Headline != "Kids Welcome!" {
		t.Fatalf("UpdateSubBinOnboarding: %+v err=%v", subView, err)
	}
	kidViewer := Viewer{UserID: 4, UserName: "emma", AccessGroupID: 11}
	kidHub, err := svc.GetMemberHub(ctx, kidViewer)
	if err != nil || kidHub.Onboarding == nil || kidHub.Onboarding.Config.Headline != "Kids Welcome!" || kidHub.Onboarding.SourceLabel != "Kids Room" {
		t.Fatalf("expected Sub-Bin override for kid in group 11, got %+v err=%v", kidHub.Onboarding, err)
	}
	// Parent-group member (user 3, group 10) still sees Bin Default!
	parentHub, err := svc.GetMemberHub(ctx, member)
	if err != nil || parentHub.Onboarding == nil || parentHub.Onboarding.Config.Headline != "Bin Default Welcome" || parentHub.Onboarding.SourceLabel != "Bin Default" {
		t.Fatalf("expected Bin Default for member in group 10, got %+v err=%v", parentHub.Onboarding, err)
	}
	// Resetting Sub-Bin override returns kid to Bin Default.
	afterReset, err := svc.DeleteSubBinOnboarding(ctx, bin.ID, 11, mgr)
	if err != nil || len(afterReset.SubBinOverrides) != 0 {
		t.Fatalf("DeleteSubBinOnboarding: %+v err=%v", afterReset, err)
	}
	kidHubAfter, err := svc.GetMemberHub(ctx, kidViewer)
	if err != nil || kidHubAfter.Onboarding == nil || kidHubAfter.Onboarding.Config.Headline != "Bin Default Welcome" {
		t.Fatalf("expected kid fallback to Bin Default after reset, got %+v err=%v", kidHubAfter.Onboarding, err)
	}
}

func TestScheduledSeasonalHomeScreensAutoAndManualLifecycle(t *testing.T) {
	baseNow := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, setNow := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Save initial default Home layout.
	defaultRows := []store.HomeRowConfig{
		{ID: "continue_watching", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 0},
		{ID: "recently_added", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true, Position: 1},
	}
	if _, err := svc.SaveHomeLayout(ctx, bin.ID, mgr, HomeLayoutSaveInput{Rows: defaultRows}); err != nil {
		t.Fatalf("SaveHomeLayout: %v", err)
	}

	// Validation: start_date > end_date rejected.
	_, err := svc.CreateScheduledHomeLayout(ctx, bin.ID, mgr, ScheduledHomeLayoutInput{
		Name: "Bad Dates", Enabled: true, StartDate: "2026-11-05", EndDate: "2026-11-01", Timezone: "UTC", Rows: defaultRows,
	})
	if err == nil {
		t.Fatalf("expected error for start_date > end_date")
	}

	// Create Halloween seasonal schedule (Oct 25..Oct 31) with AutoPush=true.
	spookyRows := []store.HomeRowConfig{
		{ID: "holiday_picks", Title: "Spooky Picks", Kind: "section", SectionID: "holiday_picks", Visible: true, Position: 0},
		{ID: "continue_watching", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 1},
	}
	sched, err := svc.CreateScheduledHomeLayout(ctx, bin.ID, mgr, ScheduledHomeLayoutInput{
		Name:      "Halloween Week",
		Enabled:   true,
		StartDate: "2026-10-25",
		EndDate:   "2026-10-31",
		Timezone:  "UTC",
		Rows:      spookyRows,
		AutoPush:  true,
	})
	if err != nil {
		t.Fatalf("CreateScheduledHomeLayout: %v", err)
	}

	// Before Oct 25 -> watchdog does NOT activate.
	svc.RunWatchdogTick(ctx)
	hl, err := svc.GetHomeLayout(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetHomeLayout: %v", err)
	}
	if hl.ActiveScheduleID != "" || len(hl.Schedules) != 1 {
		t.Fatalf("schedule should not activate before StartDate: active=%q len=%d", hl.ActiveScheduleID, len(hl.Schedules))
	}

	// Advance clock into window (Oct 26) -> watchdog auto-activates & auto-pushes!
	setNow(time.Date(2026, 10, 26, 9, 0, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	hl, err = svc.GetHomeLayout(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetHomeLayout on Oct 26: %v", err)
	}
	if hl.ActiveScheduleID != sched.ID {
		t.Fatalf("expected schedule %q auto-activated on Oct 26, got %q", sched.ID, hl.ActiveScheduleID)
	}
	if len(hl.Rows) != 2 || hl.Rows[0].ID != "holiday_picks" {
		t.Fatalf("expected spookyRows active, got %+v", hl.Rows)
	}
	if len(fake.sectionPushes) != 3 {
		t.Fatalf("expected auto-push to 3 Bin members, got %d pushes", len(fake.sectionPushes))
	}

	// Advance clock past EndDate (Nov 1) -> watchdog auto-restores default layout & pushes!
	setNow(time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	hl, err = svc.GetHomeLayout(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetHomeLayout on Nov 1: %v", err)
	}
	if hl.ActiveScheduleID != "" {
		t.Fatalf("expected ActiveScheduleID cleared on Nov 1, got %q", hl.ActiveScheduleID)
	}
	if len(hl.Rows) != 2 || hl.Rows[0].ID != "continue_watching" || hl.Rows[1].ID != "recently_added" {
		t.Fatalf("expected default HomeLayout restored, got %+v", hl.Rows)
	}
	if hl.Schedules[0].LastRestoredAt == nil {
		t.Fatalf("expected LastRestoredAt populated after rollover")
	}
	if len(fake.sectionPushes) != 6 {
		t.Fatalf("expected restore auto-push to 3 more members (total 6), got %d", len(fake.sectionPushes))
	}

	// Manual update, activate, and delete-while-active (must restore default first!).
	updatedSched, err := svc.UpdateScheduledHomeLayout(ctx, bin.ID, sched.ID, mgr, ScheduledHomeLayoutInput{
		Name:      "Winter Holidays",
		Enabled:   true,
		StartDate: "2026-12-20",
		EndDate:   "2026-12-26",
		Timezone:  "UTC",
		Rows:      spookyRows,
		AutoPush:  false,
	})
	if err != nil || updatedSched.Name != "Winter Holidays" {
		t.Fatalf("UpdateScheduledHomeLayout: %+v err=%v", updatedSched, err)
	}
	hlAct, err := svc.ActivateScheduledHomeLayout(ctx, bin.ID, sched.ID, mgr)
	if err != nil || hlAct.ActiveScheduleID != sched.ID || hlAct.Rows[0].ID != "holiday_picks" {
		t.Fatalf("ActivateScheduledHomeLayout: %+v err=%v", hlAct, err)
	}
	// Delete while active -> restores default automatically!
	if err := svc.DeleteScheduledHomeLayout(ctx, bin.ID, sched.ID, mgr); err != nil {
		t.Fatalf("DeleteScheduledHomeLayout: %v", err)
	}
	hlPostDel, err := svc.GetHomeLayout(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetHomeLayout post delete: %v", err)
	}
	if hlPostDel.ActiveScheduleID != "" || len(hlPostDel.Schedules) != 0 || hlPostDel.Rows[0].ID != "continue_watching" {
		t.Fatalf("expected active delete to restore default and remove schedule: %+v", hlPostDel)
	}
}

func TestRequestAutoModerationRulesQuotaAndDecline(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 16, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Rule 1: Auto-decline series requests from Kids Room (sub_group 11).
	kidsDecline, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "No Kids Series",
		Enabled:       true,
		Action:        "decline",
		ScopeKind:     "sub_group",
		TargetGroupID: 11,
		MediaType:     "series",
		DeclineReason: "Ask parents before adding full TV series.",
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule(kidsDecline): %v", err)
	}
	if kidsDecline.TargetLabel != "Kids Room" {
		t.Fatalf("expected TargetLabel=Kids Room, got %q", kidsDecline.TargetLabel)
	}

	// Rule 2: Auto-approve movies for whole Bin, max 2 per week.
	movieApprove, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:       "Auto-Approve Bin Movies",
		Enabled:    true,
		Action:     "approve",
		ScopeKind:  "bin",
		MediaType:  "movie",
		MaxPerWeek: 2,
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule(movieApprove): %v", err)
	}

	// Seed requests:
	// - david (user 3, group 10): 1 already approved 2 days ago + 2 pending movies (req-d1, req-d2)
	//   -> With MaxPerWeek=2, req-d1 should be approved and req-d2 should be skipped!
	// - maya (user 4, group 11): 1 pending series (req-m1) -> should be auto-declined by Rule 1!
	// - outsider (user 5, group 20): 1 pending movie (req-o1) -> untouched (Bin isolation)!
	fake.requests = []siloclient.MediaRequest{
		{
			ID: "req-d-prior", RequestedByUserID: "3", Title: "Already Approved Movie", MediaType: "movie",
			Status: "approved", State: "approved", Outcome: "active", CreatedAt: baseNow.Add(-48 * time.Hour).Format(time.RFC3339),
		},
		{
			ID: "req-d1", RequestedByUserID: "3", Title: "Heat", MediaType: "movie",
			Status: "pending", State: "pending", Outcome: "active", CreatedAt: baseNow.Add(-2 * time.Hour).Format(time.RFC3339),
		},
		{
			ID: "req-d2", RequestedByUserID: "3", Title: "Collateral", MediaType: "movie",
			Status: "pending", State: "pending", Outcome: "active", CreatedAt: baseNow.Add(-1 * time.Hour).Format(time.RFC3339),
		},
		{
			ID: "req-m1", RequestedByUserID: "4", Title: "Long Anime Series", MediaType: "series",
			Status: "pending", State: "pending", Outcome: "active", CreatedAt: baseNow.Add(-30 * time.Minute).Format(time.RFC3339),
		},
		{
			ID: "req-o1", RequestedByUserID: "5", Title: "Outsider Movie", MediaType: "movie",
			Status: "pending", State: "pending", Outcome: "active", CreatedAt: baseNow.Add(-15 * time.Minute).Format(time.RFC3339),
		},
	}

	evalRes, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow: %v", err)
	}
	if evalRes.Checked != 3 || evalRes.Approved != 1 || evalRes.Declined != 1 || evalRes.Skipped != 1 {
		t.Fatalf("unexpected evalRes: %+v", evalRes)
	}
	if len(fake.approvedReqIDs) != 1 || fake.approvedReqIDs[0] != "req-d1" {
		t.Fatalf("approvedReqIDs = %+v, want [req-d1]", fake.approvedReqIDs)
	}
	if gotReason := fake.declinedReqs["req-m1"]; gotReason != "Ask parents before adding full TV series." {
		t.Fatalf("declinedReqs[req-m1] = %q", gotReason)
	}
	if _, touchedOutsider := fake.declinedReqs["req-o1"]; touchedOutsider {
		t.Fatalf("outsider request must never be moderated")
	}

	// Verify MatchCount and LastMatchedAt updated on both rules.
	rules, err := svc.ListRequestAutoRules(ctx, bin.ID, mgr)
	if err != nil || len(rules) != 2 {
		t.Fatalf("ListRequestAutoRules: %+v err=%v", rules, err)
	}
	for _, r := range rules {
		if r.MatchCount != 1 || r.LastMatchedAt == nil {
			t.Fatalf("expected MatchCount=1 & LastMatchedAt on rule %q, got %+v", r.Name, r)
		}
	}

	// Verify Update & Delete CRUD + human-readable audit log (no raw rule/bin IDs!).
	updatedRule, err := svc.UpdateRequestAutoRule(ctx, bin.ID, movieApprove.ID, mgr, RequestAutoRuleInput{
		Name: "Auto-Approve Bin Movies v2", Enabled: false, Action: "approve", ScopeKind: "bin", MediaType: "movie", MaxPerWeek: 5,
	})
	if err != nil || updatedRule.Name != "Auto-Approve Bin Movies v2" || updatedRule.Enabled || updatedRule.MatchCount != 1 {
		t.Fatalf("UpdateRequestAutoRule: %+v err=%v", updatedRule, err)
	}
	if err := svc.DeleteRequestAutoRule(ctx, bin.ID, kidsDecline.ID, mgr); err != nil {
		t.Fatalf("DeleteRequestAutoRule: %v", err)
	}

	// Verify audit entries contain human-readable titles/names and no raw IDs.
	ov, err := svc.GetBinOverview(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetBinOverview: %v", err)
	}
	seenAutoApprove, seenAutoDecline := false, false
	for _, a := range ov.RecentAudit {
		if strings.Contains(a.Target, "rrule_") || strings.Contains(a.Detail, "rrule_") || strings.Contains(a.Target, "req-") {
			t.Fatalf("audit entry leaked raw ID: %+v", a)
		}
		if a.Action == "request.auto_approve" && a.Target == "Heat" {
			seenAutoApprove = true
		}
		if a.Action == "request.auto_decline" && a.Target == "Long Anime Series" {
			seenAutoDecline = true
		}
	}
	if !seenAutoApprove || !seenAutoDecline {
		t.Fatalf("missing auto-moderation audits: approve=%v decline=%v", seenAutoApprove, seenAutoDecline)
	}
}

func TestLegacyTimeRuleBonusBaselineSafeguard(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Create a rule with legacy BonusDate + BonusMinutes and no Adjustments.
	created, err := st.CreateTimeRule(store.TimeRule{
		BinID:             "bin_1",
		Name:              "Kids Bedtime",
		Enabled:           true,
		ScopeKind:         "bin",
		DailyLimitMinutes: 60,
		BonusDate:         "2026-10-15",
		BonusMinutes:      60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Adjustments) != 1 || created.Adjustments[0].ID != "legacy_2026-10-15" ||
		created.Adjustments[0].Minutes != 60 || created.Adjustments[0].ResultBonus != 60 ||
		created.Adjustments[0].ActorUsername != "Manager" {
		t.Fatalf("expected synthetic legacy adjustment baseline, got %+v", created.Adjustments)
	}
	// Re-fetching must NOT duplicate the synthetic entry.
	fetched, err := st.GetTimeRule("bin_1", created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(fetched.Adjustments) != 1 {
		t.Fatalf("expected 1 adjustment without duplication, got %d: %+v", len(fetched.Adjustments), fetched.Adjustments)
	}
}

func TestDeepInsightsRecordsAndLeaderboards(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 22, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Empty state -> slices must be non-nil empty arrays, highlight pointers nil.
	emptyIns, err := svc.GetBinInsights(ctx, bin.ID, "7d", mgr)
	if err != nil {
		t.Fatalf("GetBinInsights(empty): %v", err)
	}
	if emptyIns.Records.LongestBinges == nil || emptyIns.Records.MostPopularSeries == nil ||
		emptyIns.Records.MostPopularMovies == nil || emptyIns.Records.MostPopularEpisodes == nil {
		t.Fatalf("expected non-nil empty slices in Records, got %+v", emptyIns.Records)
	}
	if emptyIns.Records.MostStreamsMember != nil || emptyIns.Records.MostWatchTimeMember != nil ||
		emptyIns.Records.LongestSingleDay != nil || emptyIns.Records.PeakConcurrency != nil {
		t.Fatalf("expected nil highlights when no events, got %+v", emptyIns.Records)
	}

	// Build rich activity across 7d:
	// - sarah (uid 2): 3-episode binge of "Severance" (5m gap, 30m gap -> all 3 merge!),
	//   plus a 4th episode 45m later (>35m gap -> MUST NOT merge into the 3-ep binge!).
	//   Also 2 long movies on 2026-10-14 (total 240m -> LongestSingleDay + MostWatchTimeMember!).
	// - maya (uid 4): 2-episode binge of "Bluey" with -5m overlap (credits autoplay -> merges!),
	//   plus 5 short Bluey plays across days so maya has MORE STREAMS (7 streams) than sarah (6 streams)
	//   while sarah has MORE WATCH TIME!
	// - david (uid 3): 2 late-night sessions (01:15 UTC, 03:45 UTC -> LateNightSessions=2)
	//   plus 1 stream at 23:30 UTC (NOT in 00:00-04:59!).
	// - Peak Concurrency: on 2026-10-15 at 20:10 UTC, sarah (2 concurrent streams?) + david (1) = 3 concurrent streams!
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Sarah Severance 3-ep binge on 2026-10-15:
		// E1: 18:00 - 18:45 (45m)
		{
			SessionID: "b1", UserID: "2", Username: "sarah", MediaItemID: "ep:sev:1",
			MediaTitle: "Good News About Hell", SeriesTitle: "Severance",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(1), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T18:00:00Z", EndedAt: "2026-10-15T18:45:00Z", PlayedSeconds: floatPtr(45 * 60), Completed: true,
		},
		// E2: 18:50 - 19:35 (5m gap <= 35m -> merges!)
		{
			SessionID: "b2", UserID: "2", Username: "sarah", MediaItemID: "ep:sev:2",
			MediaTitle: "Half Loop", SeriesTitle: "Severance",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(2), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T18:50:00Z", EndedAt: "2026-10-15T19:35:00Z", PlayedSeconds: floatPtr(45 * 60), Completed: true,
		},
		// E3: 20:05 - 20:50 (30m gap <= 35m -> merges! Also overlaps peak at 20:10!)
		{
			SessionID: "b3", UserID: "2", Username: "sarah", MediaItemID: "ep:sev:3",
			MediaTitle: "In Perpetuity", SeriesTitle: "Severance",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(3), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T20:05:00Z", EndedAt: "2026-10-15T20:50:00Z", PlayedSeconds: floatPtr(45 * 60), Completed: true,
		},
		// E4: 21:35 - 22:00 (45m gap > 35m -> MUST NOT merge!)
		{
			SessionID: "b4", UserID: "2", Username: "sarah", MediaItemID: "ep:sev:4",
			MediaTitle: "The You You Are", SeriesTitle: "Severance",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(4), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T21:35:00Z", EndedAt: "2026-10-15T22:00:00Z", PlayedSeconds: floatPtr(25 * 60), Completed: true,
		},
		// Sarah marathon day on 2026-10-14: two 120m movies = 240m!
		{
			SessionID: "m1", UserID: "2", Username: "sarah", MediaItemID: "mov:dune",
			MediaTitle: "Dune: Part Two", MediaType: "movie",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-14T15:00:00Z", EndedAt: "2026-10-14T17:00:00Z", PlayedSeconds: floatPtr(120 * 60), Completed: true,
		},
		{
			SessionID: "m2", UserID: "2", Username: "sarah", MediaItemID: "mov:arrival",
			MediaTitle: "Arrival", MediaType: "movie",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-14T18:00:00Z", EndedAt: "2026-10-14T20:00:00Z", PlayedSeconds: floatPtr(120 * 60), Completed: true,
		},
		// Maya: 2-ep Bluey binge with -5m overlap + 5 additional short Bluey plays (total 7 streams, 56m).
		// Also overlaps peak concurrency at 20:10!
		{
			SessionID: "bl1", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:1",
			MediaTitle: "Sleepytime", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(2), EpisodeNumber: intPtr(9), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-15T20:08:00Z", EndedAt: "2026-10-15T20:20:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		{
			SessionID: "bl2", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:2",
			MediaTitle: "Camping", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(43), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-15T20:15:00Z", EndedAt: "2026-10-15T20:25:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		// Additional separate Bluey plays (spread out > 35m apart so not binged, makes Bluey #1 series & Sleepytime #1 episode!)
		{
			SessionID: "bl3", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:1",
			MediaTitle: "Sleepytime", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(2), EpisodeNumber: intPtr(9), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-13T10:00:00Z", EndedAt: "2026-10-13T10:08:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		{
			SessionID: "bl4", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:1",
			MediaTitle: "Sleepytime", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(2), EpisodeNumber: intPtr(9), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-13T12:00:00Z", EndedAt: "2026-10-13T12:08:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		{
			SessionID: "bl5", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:1",
			MediaTitle: "Sleepytime", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(2), EpisodeNumber: intPtr(9), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-13T14:00:00Z", EndedAt: "2026-10-13T14:08:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		{
			SessionID: "bl6", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:2",
			MediaTitle: "Camping", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(43), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-12T10:00:00Z", EndedAt: "2026-10-12T10:08:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		{
			SessionID: "bl7", UserID: "4", Username: "maya", MediaItemID: "ep:bluey:2",
			MediaTitle: "Camping", SeriesTitle: "Bluey",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(43), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("iPadOS"), ClientName: strPtr("iPad"),
			StartedAt: "2026-10-12T12:00:00Z", EndedAt: "2026-10-12T12:08:00Z", PlayedSeconds: floatPtr(8 * 60), Completed: true,
		},
		// David: overlapping movie at 20:10 (4 concurrent streams at 20:15: sarah b3 + maya bl1 + maya bl2 + david d1!),
		// plus 2 late-night sessions (01:15 & 03:45 UTC) and 1 session at 23:30 UTC (not late-night 00:00-04:59).
		{
			SessionID: "d1", UserID: "3", Username: "david", MediaItemID: "mov:dune",
			MediaTitle: "Dune: Part Two", MediaType: "movie",
			PlayMethod: "transcode", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T20:10:00Z", EndedAt: "2026-10-15T21:10:00Z", PlayedSeconds: floatPtr(60 * 60), Completed: false,
		},
		{
			SessionID: "d2", UserID: "3", Username: "david", MediaItemID: "mov:dune",
			MediaTitle: "Dune: Part Two", MediaType: "movie",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T01:15:00Z", EndedAt: "2026-10-15T02:00:00Z", PlayedSeconds: floatPtr(45 * 60), Completed: true,
		},
		{
			SessionID: "d3", UserID: "3", Username: "david", MediaItemID: "ep:sev:1",
			MediaTitle: "Good News About Hell", SeriesTitle: "Severance",
			SeasonNumber: intPtr(1), EpisodeNumber: intPtr(1), MediaType: "episode",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-15T03:45:00Z", EndedAt: "2026-10-15T04:30:00Z", PlayedSeconds: floatPtr(45 * 60), Completed: true,
		},
		{
			SessionID: "d4", UserID: "3", Username: "david", MediaItemID: "mov:arrival",
			MediaTitle: "Arrival", MediaType: "movie",
			PlayMethod: "direct_play", DevicePlatform: strPtr("tvOS"), ClientName: strPtr("Apple TV"),
			StartedAt: "2026-10-13T23:30:00Z", EndedAt: "2026-10-13T23:55:00Z", PlayedSeconds: floatPtr(25 * 60), Completed: false,
		},
	}

	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", mgr)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	rec := ins.Records

	// 1. LongestBinges: Sarah 3-ep Severance binge first (E4 at +45m gap NOT merged), Maya 2-ep Bluey binge second (-5m overlap merged).
	if len(rec.LongestBinges) != 2 {
		t.Fatalf("expected 2 binges, got %d: %+v", len(rec.LongestBinges), rec.LongestBinges)
	}
	b0 := rec.LongestBinges[0]
	if b0.Username != "sarah" || b0.SeriesTitle != "Severance" || b0.EpisodesInARow != 3 || b0.TotalWatchMinutes != 135 {
		t.Fatalf("unexpected top binge: %+v", b0)
	}
	if len(b0.EpisodeTitles) != 3 || b0.EpisodeTitles[0] != "S01E01 — Good News About Hell" || b0.EpisodeTitles[2] != "S01E03 — In Perpetuity" {
		t.Fatalf("unexpected binge episode titles: %+v", b0.EpisodeTitles)
	}
	b1 := rec.LongestBinges[1]
	if b1.Username != "maya" || b1.SeriesTitle != "Bluey" || b1.EpisodesInARow != 2 || b1.TotalWatchMinutes != 16 {
		t.Fatalf("unexpected second binge: %+v", b1)
	}

	// 2. MostPopularSeries: Bluey (7 plays, 1 viewer) > Severance (5 plays, 2 viewers).
	if len(rec.MostPopularSeries) != 2 || rec.MostPopularSeries[0].Title != "Bluey" || rec.MostPopularSeries[0].Plays != 7 ||
		rec.MostPopularSeries[1].Title != "Severance" || rec.MostPopularSeries[1].Plays != 5 || rec.MostPopularSeries[1].UniqueViewers != 2 {
		t.Fatalf("unexpected MostPopularSeries: %+v", rec.MostPopularSeries)
	}

	// 3. MostPopularMovies: Dune: Part Two (3 plays, 2 viewers) > Arrival (2 plays, 2 viewers).
	if len(rec.MostPopularMovies) != 2 || rec.MostPopularMovies[0].Title != "Dune: Part Two" || rec.MostPopularMovies[0].Plays != 3 ||
		rec.MostPopularMovies[0].UniqueViewers != 2 || rec.MostPopularMovies[1].Title != "Arrival" {
		t.Fatalf("unexpected MostPopularMovies: %+v", rec.MostPopularMovies)
	}

	// 4. MostPopularEpisodes: Sleepytime (4 plays) > Camping (3 plays) > Good News About Hell (2 plays, 2 viewers).
	if len(rec.MostPopularEpisodes) < 3 || rec.MostPopularEpisodes[0].Title != "S02E09 — Sleepytime" ||
		rec.MostPopularEpisodes[0].SeriesTitle != "Bluey" || rec.MostPopularEpisodes[0].Plays != 4 {
		t.Fatalf("unexpected MostPopularEpisodes: %+v", rec.MostPopularEpisodes)
	}

	// 5. MostStreamsMember (maya: 7 streams) vs MostWatchTimeMember (sarah: 400 min).
	if rec.MostStreamsMember == nil || rec.MostStreamsMember.Username != "maya" || rec.MostStreamsMember.Streams != 7 {
		t.Fatalf("unexpected MostStreamsMember: %+v", rec.MostStreamsMember)
	}
	if rec.MostWatchTimeMember == nil || rec.MostWatchTimeMember.Username != "sarah" || rec.MostWatchTimeMember.WatchMinutes != 400 {
		t.Fatalf("unexpected MostWatchTimeMember: %+v", rec.MostWatchTimeMember)
	}

	// 6. LongestSingleDay: sarah on 2026-10-14 with 240m (2 plays).
	if rec.LongestSingleDay == nil || rec.LongestSingleDay.Username != "sarah" ||
		rec.LongestSingleDay.Date != "2026-10-14" || rec.LongestSingleDay.WatchMinutes != 240 || rec.LongestSingleDay.Plays != 2 {
		t.Fatalf("unexpected LongestSingleDay: %+v", rec.LongestSingleDay)
	}

	// 7. PeakConcurrency: 4 concurrent streams at 2026-10-15T20:15:00Z across [david, maya, sarah]!
	if rec.PeakConcurrency == nil || rec.PeakConcurrency.ConcurrentStreams != 4 ||
		rec.PeakConcurrency.At != "2026-10-15T20:15:00Z" ||
		strings.Join(rec.PeakConcurrency.ActiveUsernames, ",") != "david,maya,sarah" {
		t.Fatalf("unexpected PeakConcurrency: %+v", rec.PeakConcurrency)
	}
	if ins.Summary.PeakConcurrentStreams != rec.PeakConcurrency.ConcurrentStreams {
		t.Fatalf("Summary.PeakConcurrentStreams (%d) != Records.PeakConcurrency (%d)", ins.Summary.PeakConcurrentStreams, rec.PeakConcurrency.ConcurrentStreams)
	}

	// 8. MostPopularPlatform: tvOS (10 plays) vs iPadOS (7 plays).
	if rec.MostPopularPlatform != "tvOS" || rec.MostPopularPlatformPlays != 10 {
		t.Fatalf("unexpected MostPopularPlatform: %q (%d)", rec.MostPopularPlatform, rec.MostPopularPlatformPlays)
	}

	// 9. Averages & LateNightSessions (00:00-04:59 UTC -> d2 at 01:15, d3 at 03:45 = 2).
	if rec.LateNightSessions != 2 {
		t.Fatalf("LateNightSessions = %d, want 2", rec.LateNightSessions)
	}
	// Total 17 sessions across 7d -> 2.4 daily streams; total watch = 400 + 56 + 175 = 631m / 17 = 37.1m.
	if rec.AvgDailyStreams != 2.4 {
		t.Fatalf("AvgDailyStreams = %.1f, want 2.4", rec.AvgDailyStreams)
	}
	if rec.AvgSessionMinutes != 37.1 {
		t.Fatalf("AvgSessionMinutes = %.1f, want 37.1", rec.AvgSessionMinutes)
	}
}

func TestRichMetadataRequestAutoRulesPriorityAndPreview(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 16, 0, 0, 0, time.UTC)
	svc, fake, bin, setNow := setupIAService(t, baseNow)
	ctx := context.Background()
	mgr := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Validation checks.
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name: "Bad Year Range", Enabled: true, Action: "decline", ScopeKind: "bin", MediaType: "movie",
		MinYear: 2020, MaxYear: 2010,
	}); err == nil {
		t.Fatalf("expected validation error for min_year > max_year")
	}
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name: "Bad Rating Range", Enabled: true, Action: "approve", ScopeKind: "bin", MediaType: "movie",
		MinRating: 8.5, MaxRating: 7.0,
	}); err == nil {
		t.Fatalf("expected validation error for min_rating > max_rating")
	}
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name: "Bad Runtime Range", Enabled: true, Action: "approve", ScopeKind: "bin", MediaType: "movie",
		MinRuntimeMinutes: 180, MaxRuntimeMinutes: 90,
	}); err == nil {
		t.Fatalf("expected validation error for min_runtime > max_runtime")
	}
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name: "Bad Seasons Range", Enabled: true, Action: "approve", ScopeKind: "bin", MediaType: "series",
		MinSeasons: 5, MaxSeasons: 2,
	}); err == nil {
		t.Fatalf("expected validation error for min_seasons > max_seasons")
	}

	// Create rules OUT OF PRIORITY ORDER to verify Priority sorting!
	// Priority 20: Block Pre-1990 (decline max_year 1989)
	blockPre1990, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "Block Pre-1990",
		Enabled:       true,
		Priority:      20,
		Action:        "decline",
		ScopeKind:     "bin",
		MediaType:     "movie",
		MaxYear:       1989,
		DeclineReason: "Pre-1990 movies require manager approval.",
	})
	if err != nil {
		t.Fatalf("create Block Pre-1990: %v", err)
	}

	// Priority 10: Always Allow Keanu Reeves (approve include_actors ["Keanu Reeves"]) -> overrides Block Pre-1990!
	allowKeanu, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "Always Allow Keanu Reeves",
		Enabled:       true,
		Priority:      10,
		Action:        "approve",
		ScopeKind:     "bin",
		MediaType:     "movie",
		IncludeActors: []string{"  keanu reeves ", "Keanu Reeves"},
	})
	if err != nil {
		t.Fatalf("create Always Allow Keanu Reeves: %v", err)
	}
	if len(allowKeanu.IncludeActors) != 1 || allowKeanu.IncludeActors[0] != "keanu reeves" {
		t.Fatalf("expected deduplicated trimmed IncludeActors, got %+v", allowKeanu.IncludeActors)
	}

	// Priority 30: Pixar / Family Approved (genre + certification + studio + rating + runtime + votes + status + exclude horror + keyword)
	approvePixar, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:                  "Approve Highly-Rated Pixar Family",
		Enabled:               true,
		Priority:              30,
		Action:                "approve",
		ScopeKind:             "bin",
		MediaType:             "movie",
		MinRating:             7.0,
		MinVoteCount:          500,
		MinRuntimeMinutes:     80,
		MaxRuntimeMinutes:     130,
		AnimeFilter:           "exclude_anime",
		IncludeGenres:         []string{"Animation", "Family"},
		ExcludeGenres:         []string{"Horror"},
		IncludeCertifications: []string{"G", "PG"},
		IncludeStudios:        []string{"Pixar"},
		IncludeKeywords:       []string{"emotions"},
		ExcludeKeywords:       []string{"gore"},
		ReleaseStatuses:       []string{"Released"},
	})
	if err != nil {
		t.Fatalf("create Approve Pixar: %v", err)
	}

	// Priority 40: Decline Long HBO / Prestige Series (min_seasons: 5, include_directors, include_studios on network)
	declineLongSeries, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:             "Decline Long HBO Series",
		Enabled:          true,
		Priority:         40,
		Action:           "decline",
		ScopeKind:        "bin",
		MediaType:        "series",
		MinSeasons:       5,
		IncludeDirectors: []string{"Vince Gilligan"},
		IncludeStudios:   []string{"AMC"},
	})
	if err != nil {
		t.Fatalf("create Decline Long Series: %v", err)
	}

	// Priority 50 (DISABLED / DRAFT): Auto-Decline Anime -> used to verify include_disabled in Dry-Run Preview!
	draftAnimeRule, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:        "Draft Block Anime",
		Enabled:     false,
		Priority:    50,
		Action:      "decline",
		ScopeKind:   "bin",
		MediaType:   "any",
		AnimeFilter: "only_anime",
	})
	if err != nil {
		t.Fatalf("create Draft Block Anime: %v", err)
	}

	// ListRequestAutoRules MUST return sorted by Priority ascending!
	listed, err := svc.ListRequestAutoRules(ctx, bin.ID, mgr)
	if err != nil || len(listed) != 5 {
		t.Fatalf("ListRequestAutoRules: len=%d err=%v", len(listed), err)
	}
	if listed[0].ID != allowKeanu.ID || listed[1].ID != blockPre1990.ID || listed[2].ID != approvePixar.ID ||
		listed[3].ID != declineLongSeries.ID || listed[4].ID != draftAnimeRule.ID {
		t.Fatalf("rules not sorted by priority asc: %+v", listed)
	}

	// Populate rich TMDB details in fake Silo.
	fake.mediaDetails["movie:1648"] = siloclient.RequestMediaDetail{
		MediaType:           "movie",
		TMDBID:              1648,
		Title:               "Bill & Ted's Excellent Adventure",
		Year:                1989,
		Runtime:             90,
		Genres:              []string{"Adventure", "Comedy", "Science Fiction"},
		VoteAverage:         6.8,
		VoteCount:           1800,
		Status:              "Released",
		ContentRating:       "PG",
		ProductionCompanies: []string{"Orion Pictures"},
		Director:            "Stephen Herek",
		Cast: []siloclient.RequestMediaCastMember{
			{Name: "Keanu Reeves", Character: "Ted Logan", Order: 0},
			{Name: "Alex Winter", Character: "Bill Preston", Order: 1},
		},
	}
	fake.mediaDetails["movie:218"] = siloclient.RequestMediaDetail{
		MediaType:           "movie",
		TMDBID:              218,
		Title:               "The Terminator",
		Year:                1984,
		Runtime:             108,
		Genres:              []string{"Action", "Thriller", "Science Fiction"},
		VoteAverage:         7.7,
		VoteCount:           13000,
		Status:              "Released",
		ContentRating:       "R",
		ProductionCompanies: []string{"Hemdale Film Corporation"},
		Director:            "James Cameron",
		Cast: []siloclient.RequestMediaCastMember{
			{Name: "Arnold Schwarzenegger", Character: "Terminator", Order: 0},
		},
	}
	fake.mediaDetails["movie:1022789"] = siloclient.RequestMediaDetail{
		MediaType:           "movie",
		TMDBID:              1022789,
		Title:               "Inside Out 2",
		Tagline:             "Make room for new emotions.",
		Overview:            "Riley enters puberty and experiences brand new emotions.",
		Year:                2024,
		Runtime:             96,
		Genres:              []string{"Animation", "Family", "Adventure"},
		VoteAverage:         7.5,
		VoteCount:           4200,
		Status:              "Released",
		ContentRating:       "PG",
		ProductionCompanies: []string{"Pixar", "Walt Disney Pictures"},
		Director:            "Kelsey Mann",
		Cast: []siloclient.RequestMediaCastMember{
			{Name: "Amy Poehler", Character: "Joy", Order: 0},
		},
	}
	fake.mediaDetails["series:1396"] = siloclient.RequestMediaDetail{
		MediaType:       "series",
		TMDBID:          1396,
		Title:           "Breaking Bad",
		Year:            2008,
		Genres:          []string{"Drama", "Crime"},
		VoteAverage:     8.9,
		VoteCount:       14000,
		Status:          "Ended",
		ContentRating:   "TV-MA",
		Networks:        []string{"AMC"},
		NumberOfSeasons: 5,
		Creators:        []string{"Vince Gilligan"},
		Cast: []siloclient.RequestMediaCastMember{
			{Name: "Bryan Cranston", Character: "Walter White", Order: 0},
		},
	}
	fake.mediaDetails["series:37854"] = siloclient.RequestMediaDetail{
		MediaType:       "series",
		TMDBID:          37854,
		Title:           "One Piece",
		OriginalTitle:   "ワンピース",
		Year:            1999,
		Genres:          []string{"Animation", "Action & Adventure"},
		VoteAverage:     8.7,
		VoteCount:       4500,
		Status:          "Returning Series",
		ContentRating:   "TV-14",
		Networks:        []string{"Fuji TV"},
		NumberOfSeasons: 21,
	}

	y1989, y1984, y2024, y2008, y1999 := 1989, 1984, 2024, 2008, 1999
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-keanu", RequestedByUserID: "3", Title: "Bill & Ted's Excellent Adventure", MediaType: "movie", TMDBID: 1648, Year: &y1989, Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-term", RequestedByUserID: "3", Title: "The Terminator", MediaType: "movie", TMDBID: 218, Year: &y1984, Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-pixar", RequestedByUserID: "4", Title: "Inside Out 2", MediaType: "movie", TMDBID: 1022789, Year: &y2024, Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-bb", RequestedByUserID: "3", Title: "Breaking Bad", MediaType: "series", TMDBID: 1396, Year: &y2008, Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-anime", RequestedByUserID: "4", Title: "One Piece", MediaType: "series", TMDBID: 37854, Year: &y1999, IsAnime: true, Status: "pending", State: "pending", Outcome: "active"},
		// Unknown year & no TMDB detail -> MUST NOT falsely match Block Pre-1990 or any metadata rule!
		{ID: "req-unknown", RequestedByUserID: "3", Title: "Mystery Film", MediaType: "movie", TMDBID: 999999, Year: nil, Status: "pending", State: "pending", Outcome: "active"},
	}

	// 1. Dry-Run Preview with includeDisabled=true -> MUST NOT mutate requests or MatchCount!
	previewAll, err := svc.PreviewRequestAutoRules(ctx, bin.ID, mgr, true)
	if err != nil {
		t.Fatalf("PreviewRequestAutoRules(includeDisabled=true): %v", err)
	}
	if len(fake.approvedReqIDs) != 0 || len(fake.declinedReqs) != 0 {
		t.Fatalf("preview MUST NOT mutate requests! approved=%v declined=%v", fake.approvedReqIDs, fake.declinedReqs)
	}
	if len(previewAll.Items) != 6 {
		t.Fatalf("expected 6 preview items, got %d", len(previewAll.Items))
	}

	prevByID := map[string]RequestAutoPreviewMatch{}
	for _, it := range previewAll.Items {
		prevByID[it.RequestID] = it
	}
	if m := prevByID["req-keanu"]; m.Action != "approve" || m.MatchedRuleID != allowKeanu.ID || !m.MatchedRuleEnabled {
		t.Fatalf("req-keanu should match Priority 10 Keanu allow rule (overriding Block Pre-1990): %+v", m)
	}
	if m := prevByID["req-term"]; m.Action != "decline" || m.MatchedRuleID != blockPre1990.ID || !m.MatchedRuleEnabled {
		t.Fatalf("req-term should match Priority 20 Block Pre-1990: %+v", m)
	}
	if m := prevByID["req-pixar"]; m.Action != "approve" || m.MatchedRuleID != approvePixar.ID ||
		m.MetadataSummary != "PG · 7.5★ · Animation, Family · Pixar · Amy Poehler" {
		t.Fatalf("req-pixar preview mismatch: %+v", m)
	}
	if m := prevByID["req-bb"]; m.Action != "decline" || m.MatchedRuleID != declineLongSeries.ID {
		t.Fatalf("req-bb should match Decline Long HBO Series: %+v", m)
	}
	if m := prevByID["req-anime"]; m.Action != "decline" || m.MatchedRuleID != draftAnimeRule.ID || m.MatchedRuleEnabled {
		t.Fatalf("req-anime should match draft disabled rule with MatchedRuleEnabled=false: %+v", m)
	}
	if m := prevByID["req-unknown"]; m.Action != "manual" || m.MatchedRuleID != "" {
		t.Fatalf("req-unknown with nil year & missing detail must stay manual: %+v", m)
	}

	// Verify dedicated admin media-detail endpoint was used with ZERO /api/v2/profiles calls and no X-Profile-ID header.
	if fake.profileCalls != 0 {
		t.Fatalf("expected 0 /api/v2/profiles calls with dedicated admin endpoint, got %d", fake.profileCalls)
	}
	for _, hdr := range fake.detailProfileHdr {
		if hdr != "" {
			t.Fatalf("expected empty X-Profile-ID on admin media-detail endpoint, got %q", hdr)
		}
	}

	// 2. Dry-Run Preview with includeDisabled=false -> skips draft anime rule, AND hits 15m TTL cache (0 new detail HTTP calls for cached items!).
	prevCallsBefore := fake.detailCalls["movie:1022789"]
	previewEnabledOnly, err := svc.PreviewRequestAutoRules(ctx, bin.ID, mgr, false)
	if err != nil {
		t.Fatalf("PreviewRequestAutoRules(includeDisabled=false): %v", err)
	}
	if fake.detailCalls["movie:1022789"] != prevCallsBefore {
		t.Fatalf("expected 15m TTL cache hit for movie:1022789, calls went from %d to %d", prevCallsBefore, fake.detailCalls["movie:1022789"])
	}
	for _, it := range previewEnabledOnly.Items {
		if it.RequestID == "req-anime" && it.Action != "manual" {
			t.Fatalf("with includeDisabled=false, req-anime should be manual, got %+v", it)
		}
	}

	// Advance clock by 16 minutes -> cache expires and re-fetches cleanly!
	setNow(baseNow.Add(16 * time.Minute))
	if _, err := svc.PreviewRequestAutoRules(ctx, bin.ID, mgr, false); err != nil {
		t.Fatalf("PreviewRequestAutoRules after TTL expiry: %v", err)
	}
	if fake.detailCalls["movie:1022789"] != prevCallsBefore+1 {
		t.Fatalf("expected cache refresh after 16m, calls=%d want %d", fake.detailCalls["movie:1022789"], prevCallsBefore+1)
	}

	// 3. Execute live evaluation (`RunRequestAutoRulesNow`) -> executes enabled rules in priority order!
	evalRes, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow: %v", err)
	}
	// Checked=6: Approved=2 (req-keanu, req-pixar), Declined=2 (req-term, req-bb), Skipped=2 (req-anime disabled, req-unknown).
	if evalRes.Checked != 6 || evalRes.Approved != 2 || evalRes.Declined != 2 || evalRes.Skipped != 2 {
		t.Fatalf("unexpected evalRes: %+v", evalRes)
	}
	if len(fake.approvedReqIDs) != 2 || fake.approvedReqIDs[0] != "req-keanu" || fake.approvedReqIDs[1] != "req-pixar" {
		t.Fatalf("unexpected approvedReqIDs: %+v", fake.approvedReqIDs)
	}
	if fake.declinedReqs["req-term"] == "" || fake.declinedReqs["req-bb"] == "" {
		t.Fatalf("expected req-term & req-bb declined, got %+v", fake.declinedReqs)
	}
	if _, declinedAnime := fake.declinedReqs["req-anime"]; declinedAnime {
		t.Fatalf("disabled draft rule MUST NOT execute during live evaluation")
	}

	// Verify human-readable audit log contains matched reasons & zero raw IDs!
	ov, err := svc.GetBinOverview(ctx, bin.ID, mgr)
	if err != nil {
		t.Fatalf("GetBinOverview: %v", err)
	}
	seenTermReason, seenKeanuReason := false, false
	for _, a := range ov.RecentAudit {
		if strings.Contains(a.Target, "rrule_") || strings.Contains(a.Detail, "rrule_") || strings.Contains(a.Detail, "req-") {
			t.Fatalf("audit entry leaked raw ID: %+v", a)
		}
		if a.Action == "request.auto_decline" && a.Target == "The Terminator" && strings.Contains(a.Detail, "Year 1984 <= 1989") {
			seenTermReason = true
		}
		if a.Action == "request.auto_approve" && a.Target == "Bill & Ted's Excellent Adventure" && strings.Contains(a.Detail, "Cast: Keanu Reeves") {
			seenKeanuReason = true
		}
	}
	if !seenTermReason || !seenKeanuReason {
		t.Fatalf("expected matched metadata reasons in audit log: term=%v keanu=%v audits=%+v", seenTermReason, seenKeanuReason, ov.RecentAudit)
	}

	// 4. Multi-user targeting (TargetUserIDs) & direct Main Bin sub_group targeting (excluding Sub-Bins).
	multiUserRule, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "VIP Adults Multi-User",
		Enabled:       true,
		Priority:      5,
		Action:        "approve",
		ScopeKind:     "user",
		TargetUserIDs: []int{2, 3, 2}, // sarah + david (deduplicated)
		MediaType:     "any",
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule multi-user: %v", err)
	}
	if len(multiUserRule.TargetUserIDs) != 2 || multiUserRule.TargetUserID != 0 || multiUserRule.TargetLabel != "sarah, david" {
		t.Fatalf("unexpected multi-user rule: %+v", multiUserRule)
	}
	// Reject out-of-Bin user in TargetUserIDs with 400.
	_, err = svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "Bad Outsider Multi-User",
		Enabled:       true,
		Action:        "approve",
		ScopeKind:     "user",
		TargetUserIDs: []int{2, 5}, // 5 is outsider
		MediaType:     "any",
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Main Bin direct group (group 10) via sub_group scope matches david (group 10), NOT maya (Sub-Bin 11)!
	mainGroupRule, err := svc.CreateRequestAutoRule(ctx, bin.ID, mgr, RequestAutoRuleInput{
		Name:          "Main Bin Direct Group Only",
		Enabled:       true,
		Priority:      6,
		Action:        "approve",
		ScopeKind:     "sub_group",
		TargetGroupID: 10,
		MediaType:     "any",
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule main group sub_group: %v", err)
	}
	if mainGroupRule.TargetLabel != "Oakwood Bin" {
		t.Fatalf("mainGroupRule.TargetLabel = %q, want Oakwood Bin", mainGroupRule.TargetLabel)
	}
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-sarah-multi", RequestedByUserID: "2", Title: "Arrival", MediaType: "movie", Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-david-multi", RequestedByUserID: "3", Title: "Interstellar", MediaType: "movie", Status: "pending", State: "pending", Outcome: "active"},
		{ID: "req-maya-sub", RequestedByUserID: "4", Title: "Bluey Movie", MediaType: "movie", Status: "pending", State: "pending", Outcome: "active"},
	}
	multiPrev, err := svc.PreviewRequestAutoRules(ctx, bin.ID, mgr, false)
	if err != nil {
		t.Fatalf("PreviewRequestAutoRules multi-user: %v", err)
	}
	multiByID := map[string]RequestAutoPreviewMatch{}
	for _, it := range multiPrev.Items {
		multiByID[it.RequestID] = it
	}
	if multiByID["req-sarah-multi"].MatchedRuleID != multiUserRule.ID || multiByID["req-david-multi"].MatchedRuleID != multiUserRule.ID {
		t.Fatalf("expected multi-user rule to match both sarah and david, got %+v", multiByID)
	}
	if multiByID["req-maya-sub"].MatchedRuleID != "" {
		t.Fatalf("expected maya (Sub-Bin 11) NOT to match multi-user (2,3) or main-group (10) rule, got %+v", multiByID["req-maya-sub"])
	}
}
