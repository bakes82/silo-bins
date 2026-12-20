package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type arrFakeSilo struct {
	mu             sync.Mutex
	groups         map[int64]siloclient.AccessGroup
	users          map[int]siloclient.AdminUser
	profiles       map[int][]siloclient.UserProfile
	catalogByProf  map[string][]siloclient.CatalogItem // "<uid>:<pid>" -> items
	episodesByProf map[string][]siloclient.CatalogItem // "<uid>:<pid>" -> episode items
	sessions       []siloclient.PlaybackSession
	history        []siloclient.PlaybackHistoryEntry
	requests       []siloclient.MediaRequest
	approvedReqs   []string
	declinedReqs   []string
	allowedTitles  []string // "<uid>:<pid>:<itemID>"
	revokedTitles  []string
	stoppedSess    []string
	messagedSess   []string
	catalogCalls   []string // "<uid>:<pid>:<q>:<type>"
}

func newARRFakeSilo(now time.Time) *arrFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	g10Parent := "10"
	pg := "PG"
	return &arrFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {
				ID: g10, Name: "Oakwood Bin", LibraryIDs: []string{"lib-movies", "lib-shows"},
				MaxStreams: 4, MaxTranscodes: 2, GroupMaxStreams: 6, GroupMaxTranscodes: 3,
				MaxProfiles: 5, TranscodeAllowed: true, RequestsAllowed: true, MaxPlaybackQuality: "4k",
			},
			11: {
				ID: g11, ParentGroupID: &g10Parent, Name: "Oakwood Kids", LibraryIDs: []string{"lib-movies", "lib-shows"},
				MaxStreams: 2, MaxTranscodes: 1, GroupMaxStreams: 2, GroupMaxTranscodes: 1,
				MaxProfiles: 3, TranscodeAllowed: true, RequestsAllowed: true, MaxPlaybackQuality: "1080p",
			},
			20: {
				ID: g20, Name: "Maple Bin", LibraryIDs: []string{"lib-movies"},
				MaxStreams: 4, MaxTranscodes: 2, GroupMaxStreams: 4, GroupMaxTranscodes: 2,
				MaxProfiles: 4, TranscodeAllowed: true, RequestsAllowed: true, MaxPlaybackQuality: "4k",
			},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", Enabled: true, IsOwner: true, CreatedAt: now.Add(-60 * 24 * time.Hour).Format(time.RFC3339)},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: now.Add(-30 * 24 * time.Hour).Format(time.RFC3339), EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true, RequestsAllowed: true}},
			3: {ID: "3", Username: "alex", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: now.Add(-20 * 24 * time.Hour).Format(time.RFC3339), EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true, RequestsAllowed: true}},
			4: {ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: now.Add(-15 * 24 * time.Hour).Format(time.RFC3339), EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true, RequestsAllowed: true}},
			6: {ID: "6", Username: "carlos", Role: "user", Enabled: true, AccessGroupID: &g20, CreatedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339), EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true, RequestsAllowed: true}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {{ID: "p-alex", Name: "Alex", IsPrimary: true}},
			4: {
				{ID: "p-maya", Name: "Maya", IsPrimary: true},
				{ID: "p-maya-kid", Name: "Leo", IsPrimary: false, IsChild: true, MaxContentRating: &pg},
			},
			6: {{ID: "p-carlos", Name: "Carlos", IsPrimary: true}},
		},
		catalogByProf:  make(map[string][]siloclient.CatalogItem),
		episodesByProf: make(map[string][]siloclient.CatalogItem),
	}
}

func (f *arrFakeSilo) handler() http.Handler {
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
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "page": map[string]any{"has_more": false}})
			return

		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
			idStr := strings.TrimPrefix(p, "/api/v2/admin/access-groups/")
			gid, _ := strconv.ParseInt(idStr, 10, 64)
			g, ok := f.groups[gid]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"g-etag"`)
			_ = json.NewEncoder(w).Encode(g)
			return

		case r.Method == http.MethodGet && p == "/api/v2/admin/users":
			items := make([]siloclient.AdminUser, 0, len(f.users))
			for _, u := range f.users {
				items = append(items, u)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "page": map[string]any{"has_more": false}})
			return

		case strings.HasPrefix(p, "/api/v2/admin/users/"):
			rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
			parts := strings.Split(rest, "/")
			uid, _ := strconv.Atoi(parts[0])

			if len(parts) == 1 && r.Method == http.MethodGet {
				u, ok := f.users[uid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("ETag", `"u-etag"`)
				_ = json.NewEncoder(w).Encode(u)
				return
			}
			if len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
				return
			}
			if len(parts) == 4 && parts[1] == "profiles" && parts[3] == "catalog" && r.Method == http.MethodGet {
				pid := parts[2]
				q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
				mt := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
				key := strconv.Itoa(uid) + ":" + pid
				f.catalogCalls = append(f.catalogCalls, key+":"+q+":"+mt)
				var src []siloclient.CatalogItem
				if mt == "episode" {
					src = f.episodesByProf[key]
				} else {
					src = f.catalogByProf[key]
				}
				items := make([]siloclient.CatalogItem, 0, len(src))
				for _, it := range src {
					if q != "" && !strings.Contains(strings.ToLower(it.Title+" "+it.SeriesTitle), q) {
						continue
					}
					items = append(items, it)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
				return
			}
			if len(parts) == 5 && parts[1] == "profiles" && parts[3] == "allowed-titles" {
				pid := parts[2]
				itemID := parts[4]
				key := strconv.Itoa(uid) + ":" + pid + ":" + itemID
				if r.Method == http.MethodPut {
					f.allowedTitles = append(f.allowedTitles, key)
					w.WriteHeader(http.StatusNoContent)
					return
				}
				if r.Method == http.MethodDelete {
					f.revokedTitles = append(f.revokedTitles, key)
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sessions, "page": map[string]any{"has_more": false}})
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
			f.stoppedSess = append(f.stoppedSess, sid)
			w.WriteHeader(http.StatusOK)
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/message")
			f.messagedSess = append(f.messagedSess, sid)
			w.WriteHeader(http.StatusOK)
			return

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.history, "page": map[string]any{"has_more": false}})
			return

		case r.Method == http.MethodGet && p == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.requests, "page": map[string]any{"has_more": false}})
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/approve"):
			rid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/approve")
			f.approvedReqs = append(f.approvedReqs, rid)
			for i := range f.requests {
				if f.requests[i].ID == rid {
					f.requests[i].Status = "approved"
					f.requests[i].State = "approved"
				}
			}
			w.WriteHeader(http.StatusOK)
			return

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/decline"):
			rid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/decline")
			f.declinedReqs = append(f.declinedReqs, rid)
			for i := range f.requests {
				if f.requests[i].ID == rid {
					f.requests[i].Status = "declined"
					f.requests[i].State = "declined"
					f.requests[i].Outcome = "declined"
				}
			}
			w.WriteHeader(http.StatusOK)
			return

		case r.Method == http.MethodGet && (p == "/api/v2/admin/invitations" || p == "/api/v2/admin/invite-codes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
			return
		}

		w.WriteHeader(http.StatusNotFound)
	})
}

func setupARRService(t *testing.T, baseNow time.Time) (*Service, *arrFakeSilo, store.Bin, store.Bin) {
	t.Helper()
	fake := newARRFakeSilo(baseNow)
	srv := httptest.NewServer(fake.handler())
	t.Cleanup(srv.Close)

	svc, err := New(Config{
		SiloBaseURL: srv.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	svc.setClock(func() time.Time { return baseNow })

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	binA, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            10,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatalf("CreateBin A: %v", err)
	}
	binB, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Maple Bin",
		AccessGroupID:          20,
		ManagerUserIDs:         []int{6},
		MaxAccounts:            8,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatalf("CreateBin B: %v", err)
	}
	return svc, fake, binA, binB
}

func TestNewInYourBinThisWeekFeedAndWeeklyDigest(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC) // Sunday
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	added3h := now.Add(-3 * time.Hour).Format(time.RFC3339)
	added1d := now.Add(-24 * time.Hour).Format(time.RFC3339)
	added2d := now.Add(-48 * time.Hour).Format(time.RFC3339)
	added4d := now.Add(-96 * time.Hour).Format(time.RFC3339)
	added14d := now.Add(-14 * 24 * time.Hour).Format(time.RFC3339)

	// Adult profile (sarah) sees PG-13 movies + old movie (must be filtered out) + Bluey episode.
	fake.mu.Lock()
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "m:martian", Title: "The Martian", Type: "movie", Year: 2015, ContentRating: "PG-13", AddedAt: &added2d},
		{ContentID: "m:dune", Title: "Dune", Type: "movie", Year: 2021, ContentRating: "PG-13", AddedAt: &added3h},
		{ContentID: "m:old", Title: "Old Classic", Type: "movie", Year: 1995, ContentRating: "PG", AddedAt: &added14d},
	}
	fake.episodesByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "ep:bluey-1-10", Title: "Hotel", SeriesTitle: "Bluey", SeasonNumber: intPtr(1), EpisodeNumber: intPtr(10), Type: "episode", ContentRating: "TV-Y", AddedAt: &added1d},
		// Duplicate ContentID already in catalogByProf should dedupe cleanly.
		{ContentID: "m:dune", Title: "Dune", Type: "movie", Year: 2021, ContentRating: "PG-13", AddedAt: &added3h},
	}
	// Kid profile (Leo on Maya's account) is maturity-capped by Silo to PG/G only.
	fake.catalogByProf["4:p-maya-kid"] = []siloclient.CatalogItem{
		{ContentID: "m:toystory", Title: "Toy Story", Type: "movie", Year: 1995, ContentRating: "G", AddedAt: &added4d},
		{ContentID: "m:old-kid", Title: "Too Old Movie", Type: "movie", Year: 1990, ContentRating: "G", AddedAt: &added14d},
	}
	fake.episodesByProf["4:p-maya-kid"] = []siloclient.CatalogItem{
		{ContentID: "ep:bluey-1-10", Title: "Hotel", SeriesTitle: "Bluey", SeasonNumber: intPtr(1), EpisodeNumber: intPtr(10), Type: "episode", ContentRating: "TV-Y", AddedAt: &added1d},
	}
	fake.mu.Unlock()

	// 1. Kid profile in My Bin gets ONLY PG/G items within 7 days, newest-first.
	kidViewer := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-kid", ProfileName: "Leo", ProfilePrimary: false}
	kidHub, err := svc.GetMemberHub(ctx, kidViewer)
	if err != nil {
		t.Fatalf("GetMemberHub(kid): %v", err)
	}
	if len(kidHub.NewThisWeek) != 2 {
		t.Fatalf("expected 2 kid arrivals within 7d, got %d: %+v", len(kidHub.NewThisWeek), kidHub.NewThisWeek)
	}
	if kidHub.NewThisWeek[0].DisplayTitle != "Bluey — S1E10 Hotel" {
		t.Fatalf("expected formatted episode display title first, got %q", kidHub.NewThisWeek[0].DisplayTitle)
	}
	if kidHub.NewThisWeek[1].ContentID != "m:toystory" {
		t.Fatalf("expected Toy Story second, got %+v", kidHub.NewThisWeek[1])
	}

	// 2. Adult manager profile gets deduped 3 recent items (newest first), excluding 14d-old item.
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah", ProfilePrimary: true}
	adultHub, err := svc.GetMemberHub(ctx, sarah)
	if err != nil {
		t.Fatalf("GetMemberHub(sarah): %v", err)
	}
	if len(adultHub.NewThisWeek) != 3 {
		t.Fatalf("expected 3 adult arrivals, got %d: %+v", len(adultHub.NewThisWeek), adultHub.NewThisWeek)
	}
	if adultHub.NewThisWeek[0].Title != "Dune" || adultHub.NewThisWeek[1].DisplayTitle != "Bluey — S1E10 Hotel" || adultHub.NewThisWeek[2].Title != "The Martian" {
		t.Fatalf("unexpected ordering/content: %+v", adultHub.NewThisWeek)
	}

	// 3. Weekly Digest preview & Discord + Generic JSON payloads include "New in Your Bin This Week"!
	var mu sync.Mutex
	payloads := map[string]map[string]any{}
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		mu.Lock()
		payloads[r.URL.Path] = parsed
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	dDiscord, err := svc.CreateWebhookDestination(ctx, binA.ID, sarah, WebhookDestinationInput{
		Name: "Family Discord", Type: "discord", URL: whSrv.URL + "/discord", Enabled: true,
		Events: []string{WebhookEventMemberAsk}, WeeklyDigestEnabled: true, WeeklyDigestDay: 0, WeeklyDigestHour: 18, WeeklyDigestTimezone: "UTC",
	})
	if err != nil {
		t.Fatalf("create discord dest: %v", err)
	}
	dGeneric, err := svc.CreateWebhookDestination(ctx, binA.ID, sarah, WebhookDestinationInput{
		Name: "Ops JSON", Type: "generic", URL: whSrv.URL + "/generic", Enabled: true,
		Events: []string{WebhookEventMemberAsk}, WeeklyDigestEnabled: true, WeeklyDigestDay: 0, WeeklyDigestHour: 18, WeeklyDigestTimezone: "UTC",
	})
	if err != nil {
		t.Fatalf("create generic dest: %v", err)
	}

	resD, err := svc.SendWebhookDestinationDigestNow(ctx, binA.ID, dDiscord.Destination.ID, sarah)
	if err != nil || !resD.OK || resD.Digest == nil {
		t.Fatalf("send discord digest: %+v err=%v", resD, err)
	}
	if resD.Digest.NewThisWeekCount != 3 || len(resD.Digest.NewThisWeekTitles) != 3 {
		t.Fatalf("expected 3 new this week titles in digest, got count=%d titles=%+v", resD.Digest.NewThisWeekCount, resD.Digest.NewThisWeekTitles)
	}
	if resD.Digest.NewThisWeekTitles[0] != "Dune (PG-13)" || resD.Digest.NewThisWeekTitles[1] != "Bluey — S1E10 Hotel" || resD.Digest.NewThisWeekTitles[2] != "The Martian (PG-13)" {
		t.Fatalf("unexpected digest titles: %+v", resD.Digest.NewThisWeekTitles)
	}

	resG, err := svc.SendWebhookDestinationDigestNow(ctx, binA.ID, dGeneric.Destination.ID, sarah)
	if err != nil || !resG.OK {
		t.Fatalf("send generic digest: %+v err=%v", resG, err)
	}

	mu.Lock()
	discordRaw, _ := json.Marshal(payloads["/discord"])
	genericBody := payloads["/generic"]
	genericRaw, _ := json.Marshal(genericBody)
	mu.Unlock()

	if !strings.Contains(string(discordRaw), "New in Your Bin This Week") || !strings.Contains(string(discordRaw), "The Martian (PG-13)") || !strings.Contains(string(discordRaw), "Bluey — S1E10 Hotel") {
		t.Fatalf("Discord embed missing New in Your Bin This Week field: %s", string(discordRaw))
	}
	if !strings.Contains(string(genericRaw), "New in Your Bin This Week") || genericBody["new_this_week_count"] != float64(3) {
		t.Fatalf("Generic JSON digest missing new_this_week payload: %s", string(genericRaw))
	}
}

func TestCrossBinRequestDemandRadarAndOwnerBulkApprove(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	y2026 := 2026
	fake.mu.Lock()
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-a1", RequestedByUserID: "3", Title: "Dune: Part Three", MediaType: "movie", TMDBID: 99999, Year: &y2026, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339)},
		{ID: "req-a2", RequestedByUserID: "4", Title: "Dune: Part Three", MediaType: "movie", TMDBID: 99999, Year: &y2026, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-1 * time.Hour).Format(time.RFC3339)},
		{ID: "req-b1", RequestedByUserID: "6", Title: "Dune: Part Three", MediaType: "movie", TMDBID: 99999, Year: &y2026, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-30 * time.Minute).Format(time.RFC3339)},
		{ID: "req-dec", RequestedByUserID: "4", Title: "Declined Flick", MediaType: "movie", TMDBID: 77777, Status: "declined", State: "declined", Outcome: "declined", CreatedAt: now.Add(-15 * time.Minute).Format(time.RFC3339)},
		{ID: "req-single", RequestedByUserID: "3", Title: "Single Bin Series", MediaType: "series", TMDBID: 88888, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-10 * time.Minute).Format(time.RFC3339)},
		{ID: "req-notmdb-a", RequestedByUserID: "3", Title: "Indie Gem", MediaType: "movie", TMDBID: 0, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-3 * time.Hour).Format(time.RFC3339)},
		{ID: "req-notmdb-b", RequestedByUserID: "6", Title: "indie gem", MediaType: "movie", TMDBID: 0, Status: "pending", State: "pending", Outcome: "active", CreatedAt: now.Add(-20 * time.Minute).Format(time.RFC3339)},
	}
	fake.mu.Unlock()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Non-admin CANNOT access Owner Overview or ApproveCrossBinDemand.
	_, err := svc.GetOwnerOverview(ctx, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.ApproveCrossBinDemand(ctx, sarah, []string{"req-a1"})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Bin A manager is 100% blind to Bin B's requests!
	invReqs, err := svc.GetBinInvitesAndRequests(ctx, binA.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinInvitesAndRequests: %v", err)
	}
	for _, r := range invReqs.Requests {
		if r.ID == "req-b1" || r.ID == "req-notmdb-b" {
			t.Fatalf("Bin A manager saw Bin B request %q!", r.ID)
		}
	}

	// Owner sees cross-bin Demand Radar sorted multi-Bin first, excluding declined requests.
	ov, err := svc.GetOwnerOverview(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerOverview: %v", err)
	}
	if len(ov.DemandRadar) != 3 {
		t.Fatalf("expected 3 demand radar items (declined excluded), got %d: %+v", len(ov.DemandRadar), ov.DemandRadar)
	}
	top := ov.DemandRadar[0]
	if top.Key != "movie:99999" || top.BinCount != 2 || top.MemberCount != 3 || top.RequestCount != 3 || top.PendingCount != 3 || len(top.PendingReqIDs) != 3 {
		t.Fatalf("unexpected top demand item: %+v", top)
	}
	if ov.DemandRadar[1].Key != "movie:indie gem" || ov.DemandRadar[1].BinCount != 2 || ov.DemandRadar[1].MemberCount != 2 {
		t.Fatalf("unexpected fallback-key multi-bin item: %+v", ov.DemandRadar[1])
	}
	if ov.DemandRadar[2].Key != "series:88888" || ov.DemandRadar[2].BinCount != 1 {
		t.Fatalf("unexpected single-bin item: %+v", ov.DemandRadar[2])
	}

	// Owner bulk approves all 3 pending requests for Dune: Part Three.
	res, err := svc.ApproveCrossBinDemand(ctx, owner, top.PendingReqIDs)
	if err != nil {
		t.Fatalf("ApproveCrossBinDemand: %v", err)
	}
	if res.Approved != 3 || res.Failed != 0 {
		t.Fatalf("expected Approved=3 Failed=0, got %+v", res)
	}

	// Second call skips already-approved requests!
	res2, err := svc.ApproveCrossBinDemand(ctx, owner, top.PendingReqIDs)
	if err != nil || res2.Approved != 0 {
		t.Fatalf("expected 0 newly approved on replay, got %+v err=%v", res2, err)
	}

	// Verify Owner audit entry recorded.
	st, _, _ := svc.deps()
	foundAudit := false
	for _, a := range st.ListAudit("owner", 20) {
		if a.Action == "owner.demand_radar.approve" {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected owner.demand_radar.approve audit entry")
	}
}

func TestMemberAsksSelfServiceFlowRateLimitCancelAndWebhooks(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	mayaKid := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-kid", ProfileName: "Leo", ProfilePrimary: false}

	// Seed catalog on manager Sarah's adult profile so kid Leo can discover PG-13 titles to request a pass!
	fake.mu.Lock()
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "movie:martian", Title: "The Martian", Type: "movie", Year: 2015, ContentRating: "PG-13"},
	}
	fake.mu.Unlock()

	// Capture member_ask webhooks.
	var whMu sync.Mutex
	var whEvents []string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whMu.Lock()
		whEvents = append(whEvents, r.Header.Get("X-Silo-Event"))
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	if _, err := svc.CreateWebhookDestination(ctx, binA.ID, sarah, WebhookDestinationInput{
		Name: "Ask Hook", Type: "generic", URL: whSrv.URL + "/asks", Enabled: true,
		Events: []string{WebhookEventMemberAsk}, WeeklyDigestTimezone: "UTC",
	}); err != nil {
		t.Fatalf("CreateWebhookDestination: %v", err)
	}

	// Create active Time Control rule covering Maya.
	rule, err := svc.CreateTimeRule(ctx, binA.ID, sarah, TimeRuleInput{
		Name:              "Kids Daily",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "user",
		TargetUserID:      4,
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	// 1. Kid profile searches Bin catalog for a Title Pass (uses Bin Manager primary profile).
	foundItems, err := svc.SearchMyBinCatalogForPass(ctx, mayaKid, "martian", 10)
	if err != nil || len(foundItems) != 1 || foundItems[0].ContentID != "movie:martian" {
		t.Fatalf("SearchMyBinCatalogForPass = %+v err=%v", foundItems, err)
	}

	// 2. Maya asks for extra time (default 30m) -> Helper Alex approves with override 45m!
	askTime, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{
		Kind: store.MemberAskKindExtraTime,
		Note: "Finish movie night!",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk(extra_time): %v", err)
	}
	if askTime.RequestedMinutes != 30 || askTime.TargetRuleID != rule.ID || askTime.Status != store.MemberAskStatusPending {
		t.Fatalf("unexpected extra_time ask: %+v", askTime)
	}

	ov, err := svc.GetBinOverview(ctx, binA.ID, alexHelper)
	if err != nil || ov.PendingAsksCount != 1 {
		t.Fatalf("expected PendingAsksCount=1, got %+v err=%v", ov.PendingAsksCount, err)
	}

	approvedTime, err := svc.ApproveBinMemberAsk(ctx, binA.ID, askTime.ID, alexHelper, MemberAskResolveInput{
		OverrideMinutes: 45,
		ManagerNote:     "Sure, 45m extra!",
	})
	if err != nil {
		t.Fatalf("ApproveBinMemberAsk(extra_time): %v", err)
	}
	if approvedTime.Status != store.MemberAskStatusApproved || approvedTime.RequestedMinutes != 45 || approvedTime.ResolvedByUsername != "alex" {
		t.Fatalf("unexpected approved extra_time ask: %+v", approvedTime)
	}

	st, _, _ := svc.deps()
	updatedRule, err := st.GetTimeRule(binA.ID, rule.ID)
	if err != nil || updatedRule.BonusMinutes != 45 {
		t.Fatalf("expected TimeRule BonusMinutes=45 after approval, got %+v err=%v", updatedRule, err)
	}

	// 3. Kid Leo asks for 24h Title Pass -> Helper Alex approves -> creates real TimedPass on p-maya-kid!
	askPass, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{
		Kind:          store.MemberAskKindTitlePass,
		MediaItemID:   "movie:martian",
		MediaTitle:    "The Martian",
		MediaType:     "movie",
		MediaYear:     2015,
		ContentRating: "PG-13",
		Note:          "For science class",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk(title_pass): %v", err)
	}
	if askPass.ProfileID != "p-maya-kid" || askPass.DurationHours != 24 {
		t.Fatalf("unexpected title_pass ask: %+v", askPass)
	}

	approvedPass, err := svc.ApproveBinMemberAsk(ctx, binA.ID, askPass.ID, alexHelper, MemberAskResolveInput{
		ManagerNote: "Enjoy!",
	})
	if err != nil {
		t.Fatalf("ApproveBinMemberAsk(title_pass): %v", err)
	}
	if approvedPass.Status != store.MemberAskStatusApproved || approvedPass.GrantedPassID == "" {
		t.Fatalf("expected approved title_pass with GrantedPassID, got %+v", approvedPass)
	}
	fake.mu.Lock()
	allowedCopy := append([]string(nil), fake.allowedTitles...)
	fake.mu.Unlock()
	if len(allowedCopy) != 1 || allowedCopy[0] != "4:p-maya-kid:movie:martian" {
		t.Fatalf("expected Silo AllowProfileTitle on p-maya-kid, got %+v", allowedCopy)
	}
	passes, err := svc.ListBinTimedPasses(ctx, binA.ID, alexHelper)
	if err != nil || len(passes) != 1 || passes[0].ID != approvedPass.GrantedPassID || passes[0].Kind != "title_unlock" {
		t.Fatalf("expected active title_unlock TimedPass, got %+v err=%v", passes, err)
	}

	// Verify webhooks fired for create + approve events.
	_ = svc.FlushWebhooks(ctx)
	whMu.Lock()
	gotEvents := append([]string(nil), whEvents...)
	whMu.Unlock()
	if len(gotEvents) != 4 {
		t.Fatalf("expected 4 member_ask webhooks (2 creates + 2 approves), got %d: %+v", len(gotEvents), gotEvents)
	}

	// 4. Decline ask + MemberHub shows asks.
	askDec, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 60})
	if err != nil {
		t.Fatalf("create ask for decline: %v", err)
	}
	declined, err := svc.DeclineBinMemberAsk(ctx, binA.ID, askDec.ID, alexHelper, MemberAskResolveInput{ManagerNote: "Bedtime!"})
	if err != nil || declined.Status != store.MemberAskStatusDeclined || declined.ManagerNote != "Bedtime!" {
		t.Fatalf("DeclineBinMemberAsk = %+v err=%v", declined, err)
	}
	// Cannot cancel resolved ask.
	assertServiceStatus(t, svc.CancelMyBinAsk(ctx, mayaKid, askDec.ID), http.StatusConflict)

	// 5. Rate limit: 5 pending max; 6th returns 429; member can cancel one to free a slot.
	var pendingIDs []string
	for i := 0; i < 5; i++ {
		a, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 15})
		if err != nil {
			t.Fatalf("create pending ask #%d: %v", i+1, err)
		}
		pendingIDs = append(pendingIDs, a.ID)
	}
	_, err = svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 15})
	assertServiceStatus(t, err, http.StatusTooManyRequests)

	// Another member cannot cancel Maya's ask.
	assertServiceStatus(t, svc.CancelMyBinAsk(ctx, alexHelper, pendingIDs[0]), http.StatusForbidden)
	// Maya cancels her own pending ask -> succeeds, and a new ask is allowed!
	if err := svc.CancelMyBinAsk(ctx, mayaKid, pendingIDs[0]); err != nil {
		t.Fatalf("CancelMyBinAsk: %v", err)
	}
	if _, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 20}); err != nil {
		t.Fatalf("expected ask after cancel to succeed: %v", err)
	}

	hub, err := svc.GetMemberHub(ctx, mayaKid)
	if err != nil || len(hub.MyAsks) < 5 {
		t.Fatalf("expected MyAsks populated in MemberHub, got %d err=%v", len(hub.MyAsks), err)
	}
}

func TestCoManagerScopedPermissionsManagerVsHelperAndDeviceEnrichment(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarahFull := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}

	// Seed live session, playback history, and pending media request for Maya (user 4).
	clientStr := "Roku Ultra"
	platStr := "Roku"
	devIDStr := "roku-lr-1"
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:      "sess-maya-1",
			UserID:         "4",
			Username:       "maya",
			ProfileID:      "p-maya",
			ProfileName:    "Maya",
			MediaTitle:     "Interstellar",
			MediaType:      "movie",
			PlayMethod:     "direct_play",
			ClientName:     clientStr,
			ClientIP:       "192.168.1.50",
			DeviceID:       devIDStr,
			DevicePlatform: platStr,
			StartedAt:      now.Add(-15 * time.Minute).Format(time.RFC3339),
			Controllable:   true,
		},
	}
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:      "hist-maya-1",
			UserID:         "4",
			Username:       "maya",
			ProfileID:      "p-maya",
			ProfileName:    "Maya",
			MediaItemID:    "m:interstellar",
			MediaTitle:     "Interstellar",
			MediaType:      "movie",
			PlayMethod:     "direct_play",
			ClientName:     &clientStr,
			DeviceID:       &devIDStr,
			DevicePlatform: &platStr,
			StartedAt:      now.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:        now.Add(-1 * time.Hour).Format(time.RFC3339),
		},
	}
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-m1", RequestedByUserID: "4", Title: "Arrival", MediaType: "movie", Status: "pending", State: "pending", Outcome: "active"},
	}
	fake.mu.Unlock()

	// 1. ViewerRole & MemberView.ManagerRole populated accurately.
	ovOwner, err := svc.GetBinOverview(ctx, binA.ID, owner)
	if err != nil || ovOwner.ViewerRole != "admin" {
		t.Fatalf("owner ViewerRole = %q err=%v", ovOwner.ViewerRole, err)
	}
	ovFull, err := svc.GetBinOverview(ctx, binA.ID, sarahFull)
	if err != nil || ovFull.ViewerRole != store.ManagerRoleFull {
		t.Fatalf("sarah ViewerRole = %q err=%v", ovFull.ViewerRole, err)
	}
	ovHelper, err := svc.GetBinOverview(ctx, binA.ID, alexHelper)
	if err != nil || ovHelper.ViewerRole != store.ManagerRoleHelper {
		t.Fatalf("alex ViewerRole = %q err=%v", ovHelper.ViewerRole, err)
	}
	rolesByUser := map[string]string{}
	for _, m := range ovHelper.Members {
		rolesByUser[m.Username] = m.ManagerRole
	}
	if rolesByUser["sarah"] != "manager" || rolesByUser["alex"] != "helper" || rolesByUser["maya"] != "" {
		t.Fatalf("unexpected member manager_roles: %+v", rolesByUser)
	}

	// Setup Time Rule & Time Bank (as Full Manager) so Helper can exercise bonus/bank/device/pass actions.
	rule, err := svc.CreateTimeRule(ctx, binA.ID, sarahFull, TimeRuleInput{
		Name: "Maya Limit", Enabled: true, Timezone: "UTC", ScopeKind: "user", TargetUserID: 4, DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	if _, err := svc.UpdateBinTimeBankConfig(ctx, binA.ID, sarahFull, store.ScreenTimeBankConfig{
		Enabled: true, RolloverEnabled: true, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 180, RedeemStepMins: 15,
	}); err != nil {
		t.Fatalf("UpdateBinTimeBankConfig: %v", err)
	}

	// 2. Helper CAN perform all allowed day-to-day actions!
	if err := svc.ModerateBinRequest(ctx, binA.ID, "req-m1", "approve", "", alexHelper); err != nil {
		t.Fatalf("Helper ModerateBinRequest failed: %v", err)
	}
	if err := svc.MessageBinSession(ctx, binA.ID, "sess-maya-1", "Dinner in 5!", alexHelper); err != nil {
		t.Fatalf("Helper MessageBinSession failed: %v", err)
	}
	if _, err := svc.BroadcastBinMessage(ctx, binA.ID, alexHelper, BinBroadcastInput{Message: "Movie night!"}); err != nil {
		t.Fatalf("Helper BroadcastBinMessage failed: %v", err)
	}
	if err := svc.StopBinSession(ctx, binA.ID, "sess-maya-1", "Bedtime", alexHelper); err != nil {
		t.Fatalf("Helper StopBinSession failed: %v", err)
	}
	if _, err := svc.AdjustTimeRuleBudgetWithNote(ctx, binA.ID, rule.ID, 15, false, "Homework done", alexHelper); err != nil {
		t.Fatalf("Helper AdjustTimeRuleBudgetWithNote failed: %v", err)
	}
	if _, err := svc.SetTimeRuleFreeze(ctx, binA.ID, rule.ID, 30, "Homework", alexHelper); err != nil {
		t.Fatalf("Helper SetTimeRuleFreeze failed: %v", err)
	}
	if _, err := svc.AdjustBinTimeBank(ctx, binA.ID, alexHelper, TimeBankAdjustInput{UserID: 4, Minutes: 20, Note: "Walked dog"}); err != nil {
		t.Fatalf("Helper AdjustBinTimeBank failed: %v", err)
	}
	pass, err := svc.CreateBinTimedPass(ctx, binA.ID, alexHelper, TimedPassCreateInput{
		UserID: 4, ProfileID: "p-maya-kid", Kind: "title_unlock", TitleID: "m:1", TitleName: "Dune", DurationHours: 24,
	})
	if err != nil {
		t.Fatalf("Helper CreateBinTimedPass failed: %v", err)
	}
	if _, err := svc.RevokeBinTimedPass(ctx, binA.ID, pass.ID, alexHelper); err != nil {
		t.Fatalf("Helper RevokeBinTimedPass failed: %v", err)
	}

	// Helper renames observed device -> verify nickname & category appear on LiveBinSession AND BinActivityEntry!
	devs, err := svc.ListBinDevices(ctx, binA.ID, alexHelper)
	if err != nil || len(devs.Items) == 0 {
		t.Fatalf("expected observed device after GetBinOverview, got %+v err=%v", devs, err)
	}
	devKey := devs.Items[0].Key
	nick := "Living Room Roku"
	if _, err := svc.UpdateBinDevice(ctx, binA.ID, devKey, alexHelper, BinDeviceUpdateInput{Nickname: &nick}); err != nil {
		t.Fatalf("Helper UpdateBinDevice failed: %v", err)
	}
	ovEnriched, err := svc.GetBinOverview(ctx, binA.ID, alexHelper)
	if err != nil || len(ovEnriched.LiveSessions) != 1 || ovEnriched.LiveSessions[0].DeviceNickname != "Living Room Roku" || ovEnriched.LiveSessions[0].DeviceCategory != store.DeviceCategoryTV || ovEnriched.LiveSessions[0].DeviceKey != devKey {
		t.Fatalf("expected enriched LiveBinSession device info, got %+v err=%v", ovEnriched.LiveSessions, err)
	}
	act, err := svc.GetBinActivity(ctx, binA.ID, BinActivityQuery{Range: "7d"}, alexHelper)
	if err != nil || len(act.Items) == 0 || act.Items[0].DeviceNickname != "Living Room Roku" || act.Items[0].DeviceCategory != store.DeviceCategoryTV {
		t.Fatalf("expected enriched BinActivityEntry device info, got %+v err=%v", act.Items, err)
	}

	// 3. Helper CANNOT perform ANY destructive / structural action (403 Forbidden)!
	assertServiceStatus(t, svc.DeleteMember(ctx, binA.ID, 4, alexHelper), http.StatusForbidden)
	_, err = svc.CreateMember(ctx, binA.ID, alexHelper, MemberCreateInput{Username: "newkid", Password: "Password123!"})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateSubBin(ctx, binA.ID, alexHelper, SubBinInput{Name: "Teens"})
	assertServiceStatus(t, err, http.StatusForbidden)
	assertServiceStatus(t, svc.DeleteSubBin(ctx, binA.ID, 11, alexHelper), http.StatusForbidden)
	_, err = svc.SaveHomeLayout(ctx, binA.ID, alexHelper, HomeLayoutSaveInput{Rows: []store.HomeRowConfig{}})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateCollection(ctx, binA.ID, alexHelper, SharedCollectionInput{Title: "Picks"})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateWebhookDestination(ctx, binA.ID, alexHelper, WebhookDestinationInput{Name: "X", Type: "generic", URL: "https://hooks.example.com/x"})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateTimeRule(ctx, binA.ID, alexHelper, TimeRuleInput{Name: "Sneaky", ScopeKind: "bin"})
	assertServiceStatus(t, err, http.StatusForbidden)
	assertServiceStatus(t, svc.DeleteTimeRule(ctx, binA.ID, rule.ID, alexHelper), http.StatusForbidden)
	_, err = svc.CreateRequestAutoRule(ctx, binA.ID, alexHelper, RequestAutoRuleInput{Name: "Auto", Action: "approve", ScopeKind: "bin", MediaType: "movie"})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateBinOnboarding(ctx, binA.ID, alexHelper, store.BinOnboardingConfig{Enabled: true})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateGuestPass(ctx, binA.ID, alexHelper, GuestPassCreateInput{Label: "Guest", DurationHours: 24})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateBinTimeBankConfig(ctx, binA.ID, alexHelper, store.ScreenTimeBankConfig{Enabled: false})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateBinDeviceAlertSettings(ctx, binA.ID, alexHelper, BinDeviceAlertSettingsInput{NewDeviceAlertsEnabled: false})
	assertServiceStatus(t, err, http.StatusForbidden)
	assertServiceStatus(t, svc.DeleteBinDevice(ctx, binA.ID, devKey, alexHelper), http.StatusForbidden)
	// Helper CANNOT promote self to Full Manager or demote Sarah!
	_, err = svc.UpdateBinManagerRole(ctx, binA.ID, 3, store.ManagerRoleFull, alexHelper)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateBinManagerRole(ctx, binA.ID, 2, store.ManagerRoleHelper, alexHelper)
	assertServiceStatus(t, err, http.StatusForbidden)

	// Helper CANNOT add or remove managers/helpers!
	_, err = svc.AddBinManager(ctx, binA.ID, 4, store.ManagerRoleHelper, alexHelper)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.RemoveBinManager(ctx, binA.ID, 2, alexHelper)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 4. Full Manager Sarah CANNOT demote or remove the last Full Manager (herself)!
	_, err = svc.UpdateBinManagerRole(ctx, binA.ID, 2, store.ManagerRoleHelper, sarahFull)
	assertServiceStatus(t, err, http.StatusBadRequest)
	_, err = svc.RemoveBinManager(ctx, binA.ID, 2, sarahFull)
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Full Manager Sarah CANNOT add a user outside her Bin (user 6 is in Bin B)!
	_, err = svc.AddBinManager(ctx, binA.ID, 6, store.ManagerRoleHelper, sarahFull)
	assertServiceStatus(t, err, http.StatusForbidden)

	// Full Manager Sarah CAN add an existing Bin member (Emma = 4) as Helper, see them split in My Bin, and remove them!
	addedBin, err := svc.AddBinManager(ctx, binA.ID, 4, store.ManagerRoleHelper, sarahFull)
	if err != nil || !addedBin.IsHelper(4) {
		t.Fatalf("expected Full Manager to add Bin member 4 as Helper, got %+v err=%v", addedBin.ManagerRoles, err)
	}
	hubView, err := svc.GetMemberHub(ctx, Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya", ProfilePrimary: true})
	if err != nil {
		t.Fatalf("GetMemberHub: %v", err)
	}
	if !slices.Contains(hubView.ManagerNames, "sarah") || !slices.Contains(hubView.HelperNames, "alex") || !slices.Contains(hubView.HelperNames, "maya") {
		t.Fatalf("expected My Bin to split managers=[sarah] and helpers=[alex,maya], got managers=%v helpers=%v", hubView.ManagerNames, hubView.HelperNames)
	}
	removedBin, err := svc.RemoveBinManager(ctx, binA.ID, 4, sarahFull)
	if err != nil || slices.Contains(removedBin.ManagerUserIDs, 4) {
		t.Fatalf("expected member 4 removed from managers, got %+v err=%v", removedBin.ManagerUserIDs, err)
	}

	// Full Manager Sarah CAN promote Alex to Full Manager, but ONLY Server Owner
	// can demote or remove another Full Manager (F01 co-manager takeover protection).
	promoted, err := svc.UpdateBinManagerRole(ctx, binA.ID, 3, store.ManagerRoleFull, sarahFull)
	if err != nil || !promoted.IsFullManager(3) {
		t.Fatalf("expected Alex promoted to manager, got %+v err=%v", promoted.ManagerRoles, err)
	}
	_, err = svc.UpdateBinManagerRole(ctx, binA.ID, 3, store.ManagerRoleHelper, sarahFull)
	assertServiceStatus(t, err, http.StatusForbidden)
	demoted, err := svc.UpdateBinManagerRole(ctx, binA.ID, 3, store.ManagerRoleHelper, owner)
	if err != nil || !demoted.IsHelper(3) {
		t.Fatalf("expected Owner to demote Alex back to helper, got %+v err=%v", demoted.ManagerRoles, err)
	}

	// Owner UpdateBin rejecting all-helper roles.
	_, err = svc.UpdateBin(ctx, owner, binA.ID, BinInput{
		Name:           "Oakwood Bin",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2, 3},
		ManagerRoles:   map[int]string{2: store.ManagerRoleHelper, 3: store.ManagerRoleHelper},
		MaxAccounts:    10,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)
}
