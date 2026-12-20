package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type scopedFakeSilo struct {
	mu               sync.Mutex
	forbiddenScopes  map[string]bool
	fail500Scopes    map[string]bool
	forbiddenHits    []string
	groups           []siloclient.AccessGroup
	users            []siloclient.AdminUser
	profiles         map[int][]siloclient.UserProfile
	sessions         []siloclient.PlaybackSession
	requests         []siloclient.MediaRequest
	invitations      []siloclient.Invitation
	inviteCodes      []siloclient.InviteCode
	catalogItems     []siloclient.CatalogItem
}

func newScopedFakeSilo(forbidden ...string) *scopedFakeSilo {
	g10 := "10"
	g11 := "11"
	forb := make(map[string]bool, len(forbidden))
	for _, sc := range forbidden {
		forb[sc] = true
	}
	return &scopedFakeSilo{
		forbiddenScopes: forb,
		fail500Scopes:   map[string]bool{},
		groups: []siloclient.AccessGroup{
			{
				ID:                 "10",
				Name:               "Oakwood",
				MaxStreams:         4,
				MaxTranscodes:      2,
				GroupMaxStreams:    6,
				GroupMaxTranscodes: 3,
				MaxProfiles:        5,
				TranscodeAllowed:   true,
				DownloadAllowed:    true,
				RequestsAllowed:    true,
			},
			{
				ID:                 "11",
				ParentGroupID:      &g10,
				Name:               "Kids Bay",
				MaxStreams:         2,
				MaxTranscodes:      1,
				GroupMaxStreams:    2,
				GroupMaxTranscodes: 1,
				MaxProfiles:        3,
			},
		},
		users: []siloclient.AdminUser{
			{ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			{ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			{ID: "3", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {
				{ID: "p-maya", Name: "Maya", IsPrimary: true},
				{ID: "p-kid", Name: "Leo", IsPrimary: false, IsChild: true},
			},
		},
		sessions: []siloclient.PlaybackSession{
			{SessionID: "sess-1", UserID: "3", Username: "maya", ProfileID: "p-kid", ProfileName: "Leo", MediaTitle: "Bluey", MediaType: "episode", PlayMethod: "direct_play"},
		},
		requests: []siloclient.MediaRequest{
			{ID: "req-1", RequestedByUserID: "3", Title: "Dune", MediaType: "movie", TMDBID: 438631, Status: "pending", State: "pending", Outcome: "pending"},
		},
		invitations: []siloclient.Invitation{
			{ID: "inv-1", Email: "guest@example.com", Status: "pending", AccessGroupID: &g10},
		},
		inviteCodes: []siloclient.InviteCode{
			{ID: "code-1", Code: "OAKWOOD1", Enabled: true, MaxUses: 3, AccessGroupID: &g10},
		},
		catalogItems: []siloclient.CatalogItem{
			{ContentID: "movie:100", Title: "Spider-Verse", Type: "movie", ContentRating: "PG"},
		},
	}
}

func (f *scopedFakeSilo) scopeForRequest(method, path string) (scope string, isProbe bool) {
	switch {
	case path == "/api/v2/admin/users/policy-defaults":
		return siloclient.ScopeAdminUsers, true
	case path == "/api/v2/admin/users/0/profiles/0/allowed-titles":
		return siloclient.ScopeAdminUsersProfiles, true
	case path == "/api/v2/admin/users/0/profiles/0/collections":
		return siloclient.ScopeAdminUsersCollections, true
	case path == "/api/v2/admin/users/0/profiles/0/sections":
		return siloclient.ScopeAdminUsersSections, true
	case path == "/api/v2/admin/users/0/profiles/0/libraries":
		return siloclient.ScopeAdminUsersCatalogRead, true
	case method == http.MethodPut && path == "/api/v2/admin/access-groups/0":
		return siloclient.ScopeAdminAccessGroupsSubgroups, true
	case path == "/api/v2/admin/invitations/capabilities":
		return siloclient.ScopeAdminInvitations, true
	case path == "/api/v2/admin/requests/media-detail/movie/0":
		return siloclient.ScopeAdminRequestsModerate, true
	case path == "/api/v2/admin/playback-history/capabilities":
		return siloclient.ScopeAdminMonitorRead, true
	case path == "/api/v2/admin/sessions/summary":
		return siloclient.ScopeAdminSessionsSummaryRead, true
	case method == http.MethodPost && path == "/api/v2/admin/sessions/00000000-0000-0000-0000-000000000000/message":
		return siloclient.ScopeAdminSessionsControl, true

	// Non-probe operational routes mapped to their Silo scopes:
	case strings.Contains(path, "/collections"):
		return siloclient.ScopeAdminUsersCollections, false
	case strings.Contains(path, "/sections"):
		return siloclient.ScopeAdminUsersSections, false
	case strings.Contains(path, "/catalog") || strings.Contains(path, "/libraries"):
		return siloclient.ScopeAdminUsersCatalogRead, false
	case strings.Contains(path, "/profiles") || strings.Contains(path, "/allowed-titles"):
		return siloclient.ScopeAdminUsersProfiles, false
	case strings.HasPrefix(path, "/api/v2/admin/invitations") || strings.HasPrefix(path, "/api/v2/admin/invite-codes"):
		return siloclient.ScopeAdminInvitations, false
	case strings.HasPrefix(path, "/api/v2/admin/requests"):
		return siloclient.ScopeAdminRequestsModerate, false
	case strings.HasPrefix(path, "/api/v2/admin/playback-history"):
		return siloclient.ScopeAdminMonitorRead, false
	case strings.HasPrefix(path, "/api/v2/admin/sessions/") && method == http.MethodPost:
		return siloclient.ScopeAdminSessionsControl, false
	case path == "/api/v2/admin/sessions":
		return siloclient.ScopeAdminMonitorRead, false
	case strings.HasPrefix(path, "/api/v2/admin/access-groups") && method != http.MethodGet:
		return siloclient.ScopeAdminAccessGroupsSubgroups, false
	}
	return "", false
}

func (f *scopedFakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	p := r.URL.Path
	m := r.Method

	if p == "/api/v2/admin/api-keys/current" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if sc, isProbe := f.scopeForRequest(m, p); sc != "" {
		if f.fail500Scopes[sc] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if f.forbiddenScopes[sc] {
			// In Silo Core, admin:monitor:read also covers /sessions/summary.
			if sc == siloclient.ScopeAdminSessionsSummaryRead && !f.forbiddenScopes[siloclient.ScopeAdminMonitorRead] {
				// allowed via monitor:read
			} else {
				if !isProbe {
					f.forbiddenHits = append(f.forbiddenHits, m+" "+p)
				}
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "missing scope " + sc})
				return
			}
		}
		if isProbe {
			w.WriteHeader(http.StatusNotFound)
			return
		}
	}

	switch {
	case m == http.MethodGet && p == "/api/v2/admin/access-groups":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.groups, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
		id := strings.TrimPrefix(p, "/api/v2/admin/access-groups/")
		for _, g := range f.groups {
			if g.ID == id {
				w.Header().Set("ETag", `"g-etag"`)
				_ = json.NewEncoder(w).Encode(g)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case m == http.MethodPost && p == "/api/v2/admin/access-groups":
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(siloclient.AccessGroup{ID: "12", Name: "New Bay"})
	case m == http.MethodGet && p == "/api/v2/admin/users":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.users, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		if len(parts) == 1 {
			for _, u := range f.users {
				if u.ID == parts[0] {
					w.Header().Set("ETag", `"u-etag"`)
					_ = json.NewEncoder(w).Encode(u)
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(parts) == 2 && parts[1] == "profiles" {
			uid := 0
			for _, u := range f.users {
				if u.ID == parts[0] {
					uid = u.NumericID()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			return
		}
		if len(parts) >= 4 && parts[3] == "catalog" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.catalogItems, "page": map[string]any{"has_more": false}})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	case m == http.MethodGet && (p == "/api/v2/admin/sessions" || p == "/api/v2/admin/sessions/summary"):
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sessions, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/requests":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.requests, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/invitations":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.invitations, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/invite-codes":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.inviteCodes, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/playback-history":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func assertMissingScope403(t *testing.T, err error, expectedScope string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected 403 mentioning %q, got nil", expectedScope)
	}
	var svcErr *Error
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 service.Error mentioning %q, got %T %v", expectedScope, err, err)
	}
	if !strings.Contains(svcErr.Message, expectedScope) {
		t.Fatalf("expected error message to name missing scope %q, got %q", expectedScope, svcErr.Message)
	}
}

func TestScopes_GatingGracefulDegradationRefreshAndJobs(t *testing.T) {
	allOptional := []string{
		siloclient.ScopeAdminAccessGroupsSubgroups,
		siloclient.ScopeAdminUsersProfiles,
		siloclient.ScopeAdminUsersCollections,
		siloclient.ScopeAdminUsersSections,
		siloclient.ScopeAdminUsersCatalogRead,
		siloclient.ScopeAdminInvitations,
		siloclient.ScopeAdminRequestsModerate,
		siloclient.ScopeAdminMonitorRead,
		siloclient.ScopeAdminSessionsSummaryRead,
		siloclient.ScopeAdminSessionsControl,
	}
	fake := newScopedFakeSilo(allOptional...)
	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "min-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	maya := Viewer{UserID: 3, UserName: "maya", ProfileID: "p-kid", ProfileName: "Leo", ProfilePrimary: false}

	// 1. CheckConfiguration returns healthy (core admin:users + access-groups read succeed)
	//    and concisely summarizes missing optional scopes.
	ok, msg := svc.CheckConfiguration(ctx, Config{SiloBaseURL: srv.URL, APIKey: "min-key"})
	if !ok {
		t.Fatalf("CheckConfiguration expected ok=true with core scopes, got ok=%v msg=%q", ok, msg)
	}
	if !strings.Contains(msg, "0/10 optional scopes granted") || !strings.Contains(msg, siloclient.ScopeAdminUsersCollections) {
		t.Fatalf("expected optional scope summary in CheckConfiguration msg, got %q", msg)
	}

	// 2. Create a Bin (needs only core admin:users + access-groups read) and pre-seed
	//    local data to verify background jobs skip forbidden upstream calls cleanly.
	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:                   "Oakwood",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
		AutoApplyHomeLayout:    true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	// Seed a collection, home layout, time rule, request auto-rule, and invite code directly in store
	// to confirm background jobs skip all forbidden work without touching Silo.
	_, _ = svc.store.CreateCollection(store.SharedCollection{
		BinID:   bin.ID,
		Title:   "Family Favorites",
		ItemIDs: []string{"movie:100"},
	})
	_, _ = svc.store.UpdateBin(bin.ID, func(b *store.Bin) error {
		b.HomeLayout = []store.HomeRowConfig{{ID: "continue_watching", Title: "Continue Watching", Kind: "system", Visible: true}}
		b.InviteCodeIDs = []string{"code-1"}
		b.RequestAutoRules = []store.RequestAutoRule{{ID: "rr-1", Name: "Auto", Enabled: true, Action: "approve"}}
		b.TimeBankConfig.Enabled = true
		b.TimeBankConfig.RolloverEnabled = true
		b.TimeBankConfig.MaxRolloverPerDayMins = 30
		return nil
	})
	_, _ = svc.store.CreateTimeRule(store.TimeRule{
		BinID:             bin.ID,
		Name:              "Bedtime",
		Enabled:           true,
		ScopeKind:         "bin",
		Timezone:          "UTC",
		DailyLimitMinutes: 30,
	})

	// 3. Bootstrap & OwnerHealth report accurate ServerCapabilities.
	boot, err := svc.Bootstrap(ctx, owner)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	caps := boot.ServerCapabilities
	if !caps.Checked || !caps.Users || !caps.AccessGroupsRead {
		t.Fatalf("expected Checked=true Users=true AccessGroupsRead=true, got %+v", caps)
	}
	if caps.Collections || caps.HomeSections || caps.Subgroups || caps.Invitations ||
		caps.RequestsModerate || caps.SessionsControl || caps.Profiles || caps.CatalogRead ||
		caps.MonitorRead || caps.SessionsSummary {
		t.Fatalf("expected all optional capabilities false, got %+v", caps)
	}
	if len(caps.ScopeItems) != len(siloclient.AllBinScopeKeys) {
		t.Fatalf("expected %d ScopeItems, got %d", len(siloclient.AllBinScopeKeys), len(caps.ScopeItems))
	}

	health, err := svc.GetOwnerServiceHealth(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerServiceHealth: %v", err)
	}
	if !health.ServerCapabilities.Checked || health.ServerCapabilities.Collections || !health.ServerCapabilities.Users {
		t.Fatalf("unexpected OwnerHealth ServerCapabilities: %+v", health.ServerCapabilities)
	}

	// 4. Every affected mutation returns 403 naming the missing scope.
	// Collections
	_, err = svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{Title: "Weekend"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	_, err = svc.UpdateCollection(ctx, bin.ID, "col-1", sarah, SharedCollectionInput{Title: "Weekend"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	err = svc.DeleteCollection(ctx, bin.ID, "col-1", true, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	_, err = svc.SyncCollection(ctx, bin.ID, "col-1", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	_, err = svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{SourceCollectionID: "sc-1"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	_, err = svc.PreviewFamilyShelf(ctx, bin.ID, sarah, FamilyShelfPreviewInput{SourceCollectionID: "sc-1"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)
	_, err = svc.ShareFamilyShelf(ctx, bin.ID, sarah, FamilyShelfShareInput{FamilyShelfPreviewInput: FamilyShelfPreviewInput{SourceCollectionID: "sc-1"}})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCollections)

	// Home sections
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersSections)
	_, err = svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersSections)
	_, err = svc.ApplyMemberHomeLayout(ctx, maya)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersSections)
	_, err = svc.CreateScheduledHomeLayout(ctx, bin.ID, sarah, ScheduledHomeLayoutInput{Name: "Holiday"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersSections)
	err = svc.DeleteScheduledHomeLayout(ctx, bin.ID, "sched-1", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersSections)

	// Subgroups
	_, err = svc.CreateSubBin(ctx, bin.ID, sarah, SubBinInput{Name: "Teens"})
	assertMissingScope403(t, err, siloclient.ScopeAdminAccessGroupsSubgroups)
	_, err = svc.UpdateSubBin(ctx, bin.ID, 11, sarah, SubBinInput{Name: "Kids Updated"})
	assertMissingScope403(t, err, siloclient.ScopeAdminAccessGroupsSubgroups)
	err = svc.DeleteSubBin(ctx, bin.ID, 11, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminAccessGroupsSubgroups)

	// Invitations
	_, err = svc.CreateBinInvite(ctx, bin.ID, sarah, BinInviteCreateInput{Email: "a@b.com", Delivery: "link"})
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)
	err = svc.RevokeBinInvite(ctx, bin.ID, "inv-1", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)
	_, err = svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{Code: "NEWCODE"})
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)
	_, err = svc.UpdateBinInviteCode(ctx, bin.ID, "code-1", BinInviteCodeUpdateInput{}, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)
	_, err = svc.TopUpBinInviteCode(ctx, bin.ID, "code-1", 2, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)
	err = svc.DeleteBinInviteCode(ctx, bin.ID, "code-1", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminInvitations)

	// Requests moderate
	err = svc.ModerateBinRequest(ctx, bin.ID, "req-1", "approve", "", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminRequestsModerate)
	_, err = svc.ApproveCrossBinDemand(ctx, owner, []string{"req-1"})
	assertMissingScope403(t, err, siloclient.ScopeAdminRequestsModerate)
	_, err = svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{Name: "Movies", Action: "approve"})
	assertMissingScope403(t, err, siloclient.ScopeAdminRequestsModerate)
	_, err = svc.UpdateRequestAutoRule(ctx, bin.ID, "rr-1", sarah, RequestAutoRuleInput{Name: "Movies", Action: "approve"})
	assertMissingScope403(t, err, siloclient.ScopeAdminRequestsModerate)
	_, err = svc.RunRequestAutoRulesNow(ctx, bin.ID, sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminRequestsModerate)

	// Sessions control
	err = svc.StopBinSession(ctx, bin.ID, "sess-1", "Bedtime", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	err = svc.MessageBinSession(ctx, bin.ID, "sess-1", "Dinner!", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.BroadcastBinMessage(ctx, bin.ID, sarah, BinBroadcastInput{Message: "Dinner!"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{Name: "School Night"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.UpdateTimeRule(ctx, bin.ID, "tr-1", sarah, TimeRuleInput{Name: "School Night"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.CreateFamilyRoutine(ctx, bin.ID, sarah, FamilyRoutineInput{Name: "Kids Bedtime"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.UpdateFamilyRoutine(ctx, bin.ID, "rt-1", sarah, FamilyRoutineInput{Name: "Kids Bedtime"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.CreateRoutineException(ctx, bin.ID, sarah, RoutineExceptionInput{Name: "Holiday"})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.ExecuteHouseholdQuickAction(ctx, bin.ID, sarah, HouseholdQuickActionInput{Action: "pause", UserID: 3})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.ExecuteHouseholdQuickAction(ctx, bin.ID, sarah, HouseholdQuickActionInput{Action: "unpause", UserID: 3})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.CreateFinishCurrentItemException(ctx, bin.ID, sarah, FinishCurrentItemCreateInput{UserID: 3})
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)
	_, err = svc.StopMyPlaybackSession(ctx, maya, "sess-1")
	assertMissingScope403(t, err, siloclient.ScopeAdminSessionsControl)

	// Profiles
	_, err = svc.CreateMemberProfile(ctx, bin.ID, 3, sarah, ProfileCreateInput{Name: "Kid 2"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersProfiles)
	_, err = svc.UpdateMemberProfile(ctx, bin.ID, 3, "p-kid", sarah, ProfileUpdateInput{ClearPIN: true})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersProfiles)
	err = svc.DeleteMemberProfile(ctx, bin.ID, 3, "p-kid", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersProfiles)
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{UserID: 3, Kind: "title_unlock", ProfileID: "p-kid", TitleID: "movie:100"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersProfiles)

	// Catalog read
	_, err = svc.SearchBinCatalog(ctx, bin.ID, "spider", sarah)
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCatalogRead)
	_, err = svc.CreateMyBinAsk(ctx, maya, MemberAskCreateInput{Kind: store.MemberAskKindTitlePass, MediaItemID: "movie:100"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCatalogRead)
	_, err = svc.PreviewMovieNight(ctx, bin.ID, sarah, MovieNightPreviewInput{MediaItemID: "movie:100"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCatalogRead)
	_, err = svc.CreateMovieNight(ctx, bin.ID, sarah, MovieNightCreateInput{MediaItemID: "movie:100"})
	assertMissingScope403(t, err, siloclient.ScopeAdminUsersCatalogRead)

	// 5. Dashboard reads degrade gracefully with 200 and ZERO calls to forbidden Silo endpoints!
	fake.mu.Lock()
	fake.forbiddenHits = nil
	fake.mu.Unlock()

	if _, err := svc.GetOwnerOverview(ctx, owner); err != nil {
		t.Fatalf("GetOwnerOverview degraded read failed: %v", err)
	}
	if _, err := svc.GetBinOverview(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("GetBinOverview degraded read failed: %v", err)
	}
	if _, err := svc.GetBinLiveStatus(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("GetBinLiveStatus degraded read failed: %v", err)
	}
	if _, err := svc.GetHouseholdSummary(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("GetHouseholdSummary degraded read failed: %v", err)
	}
	if _, err := svc.GetBinInvitesAndRequests(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("GetBinInvitesAndRequests degraded read failed: %v", err)
	}
	if _, err := svc.GetBinInbox(ctx, bin.ID, "all", "all", sarah); err != nil {
		t.Fatalf("GetBinInbox degraded read failed: %v", err)
	}
	if _, err := svc.GetMemberHub(ctx, maya); err != nil {
		t.Fatalf("GetMemberHub degraded read failed: %v", err)
	}
	if _, err := svc.GetMyBinStatus(ctx, maya); err != nil {
		t.Fatalf("GetMyBinStatus degraded read failed: %v", err)
	}
	if lib, err := svc.GetMyBinLibrary(ctx, maya); err != nil {
		t.Fatalf("GetMyBinLibrary degraded read failed: %v", err)
	} else if len(lib.Collections) != 0 || lib.HomeLayoutAvailable {
		t.Fatalf("expected empty collections & HomeLayoutAvailable=false when scopes missing, got %+v", lib)
	}
	if devs, err := svc.GetMyBinDevices(ctx, maya, 25, 0); err != nil {
		t.Fatalf("GetMyBinDevices degraded read failed: %v", err)
	} else if devs.Capabilities.CanStopOwnPlayback {
		t.Fatalf("expected CanStopOwnPlayback=false without sessions:control")
	}
	if _, err := svc.GetMyBinRequests(ctx, maya); err != nil {
		t.Fatalf("GetMyBinRequests degraded read failed: %v", err)
	}

	// 6. Background jobs skip disabled scope work with ZERO upstream calls to forbidden endpoints!
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll with missing optional scopes: %v", err)
	}
	wdRes := svc.RunWatchdogTickWithResult(ctx)
	if wdRes.TimeSessionsStopped != 0 || wdRes.TimeWarningsSent != 0 || wdRes.MirrorCleanupsDone != 0 {
		t.Fatalf("unexpected watchdog work with missing optional scopes: %+v", wdRes)
	}

	fake.mu.Lock()
	hits := append([]string(nil), fake.forbiddenHits...)
	fake.mu.Unlock()
	if len(hits) != 0 {
		t.Fatalf("expected ZERO upstream calls to forbidden endpoints during degraded reads & background jobs, got: %v", hits)
	}

	// 7. Non-admin cannot call GetOwnerServerCapabilities or RefreshServerCapabilities (403).
	if _, err := svc.GetOwnerServerCapabilities(ctx, sarah); err == nil {
		t.Fatalf("expected non-admin GetOwnerServerCapabilities to fail 403")
	} else {
		assertServiceStatus(t, err, http.StatusForbidden)
	}
	if _, err := svc.RefreshServerCapabilities(ctx, sarah); err == nil {
		t.Fatalf("expected non-admin RefreshServerCapabilities to fail 403")
	} else {
		assertServiceStatus(t, err, http.StatusForbidden)
	}

	// 8. Grant admin:access-groups:subgroups on Silo and call RefreshServerCapabilities:
	//    cached capabilities update immediately and CreateSubBin succeeds without restart!
	fake.mu.Lock()
	delete(fake.forbiddenScopes, siloclient.ScopeAdminAccessGroupsSubgroups)
	fake.mu.Unlock()

	refreshed, err := svc.RefreshServerCapabilities(ctx, owner)
	if err != nil {
		t.Fatalf("RefreshServerCapabilities: %v", err)
	}
	if !refreshed.Subgroups {
		t.Fatalf("expected refreshed.Subgroups=true after granting scope, got %+v", refreshed)
	}
	if refreshed.Collections {
		t.Fatalf("expected refreshed.Collections still false")
	}
	if createdSub, err := svc.CreateSubBin(ctx, bin.ID, sarah, SubBinInput{Name: "Teens"}); err != nil {
		t.Fatalf("expected CreateSubBin to succeed immediately after RefreshServerCapabilities, got %v", err)
	} else if createdSub.ID == "" {
		t.Fatalf("expected created subgroup ID")
	}

	// 9. Transient 500 during subsequent refresh preserves previously cached granted value!
	fake.mu.Lock()
	fake.fail500Scopes[siloclient.ScopeAdminAccessGroupsSubgroups] = true
	fake.mu.Unlock()

	resAfter500, err := svc.RefreshServerCapabilities(ctx, owner)
	if err != nil {
		t.Fatalf("RefreshServerCapabilities under transient 500: %v", err)
	}
	if !resAfter500.Subgroups {
		t.Fatalf("expected previous cached Subgroups=true preserved across transient 500, got %+v", resAfter500)
	}
	if resAfter500.ProbeErrors[siloclient.ScopeAdminAccessGroupsSubgroups] == "" {
		t.Fatalf("expected ProbeErrors to record transient 500 warning, got %+v", resAfter500.ProbeErrors)
	}
	// Verify timestamp populated
	if resAfter500.CheckedAt == nil || time.Since(*resAfter500.CheckedAt) > time.Minute {
		t.Fatalf("expected fresh CheckedAt timestamp, got %v", resAfter500.CheckedAt)
	}
}
