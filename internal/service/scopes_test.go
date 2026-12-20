package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type scopedFakeSilo struct {
	mu                sync.Mutex
	forbiddenScopes   map[string]bool
	fail500Scopes     map[string]bool
	forbiddenHits     []string
	nonProbeRequests  []string
	sectionPuts       int
	revokedLoginUsers []int
	nextUserID        int
	groups            []siloclient.AccessGroup
	users             []siloclient.AdminUser
	profiles          map[int][]siloclient.UserProfile
	sections          []siloclient.ProfileSectionSetting
	sessions          []siloclient.PlaybackSession
	history           []siloclient.PlaybackHistoryEntry
	requests          []siloclient.MediaRequest
	invitations       []siloclient.Invitation
	inviteCodes       []siloclient.InviteCode
	catalogItems      []siloclient.CatalogItem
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
		nextUserID:      100,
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
				TranscodeAllowed:   true,
			},
		},
		users: []siloclient.AdminUser{
			{ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			{ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true}},
			{ID: "3", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {
				{ID: "p-maya", Name: "Maya", IsPrimary: true},
				{ID: "p-kid", Name: "Leo", IsPrimary: false, IsChild: true},
			},
		},
		sections: []siloclient.ProfileSectionSetting{
			{ID: "continue_watching", Title: "Continue Watching", DefaultTitle: "Continue Watching", SectionType: "continue_watching", Position: 0, VisibleToProfile: true},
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

func (f *scopedFakeSilo) resetTracking() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forbiddenHits = nil
	f.nonProbeRequests = nil
	f.sectionPuts = 0
	f.revokedLoginUsers = nil
}

func (f *scopedFakeSilo) snapshotTracking() (forbiddenHits, nonProbeRequests []string, sectionPuts int, revokedLoginUsers []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.forbiddenHits...),
		append([]string(nil), f.nonProbeRequests...),
		f.sectionPuts,
		append([]int(nil), f.revokedLoginUsers...)
}

func (f *scopedFakeSilo) scopeForRequest(method, path, rawQuery string) (scope string, isProbe bool) {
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
	case path == "/api/v2/admin/sessions/summary" && rawQuery == "":
		return siloclient.ScopeAdminSessionsSummaryRead, true
	case path == "/api/v2/admin/sessions/summary":
		return siloclient.ScopeAdminSessionsSummaryRead, false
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
	q := r.URL.RawQuery

	if p == "/api/v2/admin/api-keys/current" {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	sc, isProbe := f.scopeForRequest(m, p, q)
	if !isProbe {
		f.nonProbeRequests = append(f.nonProbeRequests, m+" "+p)
	}
	if sc != "" {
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
	case m == http.MethodPut && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
		id := strings.TrimPrefix(p, "/api/v2/admin/access-groups/")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		for i := range f.groups {
			if f.groups[i].ID == id {
				if name, ok := body["name"].(string); ok && strings.TrimSpace(name) != "" {
					f.groups[i].Name = strings.TrimSpace(name)
				}
				if v, ok := body["max_streams"].(float64); ok {
					f.groups[i].MaxStreams = int(v)
				}
				if v, ok := body["max_transcodes"].(float64); ok {
					f.groups[i].MaxTranscodes = int(v)
				}
				if v, ok := body["group_max_streams"].(float64); ok {
					f.groups[i].GroupMaxStreams = int(v)
				}
				if v, ok := body["group_max_transcodes"].(float64); ok {
					f.groups[i].GroupMaxTranscodes = int(v)
				}
				if v, ok := body["transcode_allowed"].(bool); ok {
					f.groups[i].TranscodeAllowed = v
				}
				w.Header().Set("ETag", `"g-etag-2"`)
				_ = json.NewEncoder(w).Encode(f.groups[i])
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	case m == http.MethodPost && p == "/api/v2/admin/access-groups":
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(siloclient.AccessGroup{ID: "12", Name: "New Bay"})
	case m == http.MethodGet && p == "/api/v2/admin/users":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.users, "page": map[string]any{"has_more": false}})
	case m == http.MethodPost && p == "/api/v2/admin/users":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		uid := f.nextUserID
		f.nextUserID++
		uidStr := strconv.Itoa(uid)
		gidStr, _ := body["access_group_id"].(string)
		if gidStr == "" {
			gidStr = "10"
		}
		var targetGrp siloclient.AccessGroup
		for _, g := range f.groups {
			if g.ID == gidStr {
				targetGrp = g
				break
			}
		}
		effStreams := targetGrp.MaxStreams
		if v, ok := body["max_streams"].(float64); ok && int(v) > 0 {
			effStreams = int(v)
		}
		effTranscodes := targetGrp.MaxTranscodes
		if v, ok := body["max_transcodes"].(float64); ok && int(v) > 0 {
			effTranscodes = int(v)
		}
		effTransAllowed := targetGrp.TranscodeAllowed
		if v, ok := body["transcode_allowed"].(bool); ok {
			effTransAllowed = v
		}
		uname, _ := body["username"].(string)
		email, _ := body["email"].(string)
		gidCopy := gidStr
		newUser := siloclient.AdminUser{
			ID:            uidStr,
			Username:      uname,
			Email:         email,
			Role:          "user",
			Enabled:       true,
			AccessGroupID: &gidCopy,
			EffectivePolicy: siloclient.EffectivePolicy{
				MaxStreams:       effStreams,
				MaxTranscodes:    effTranscodes,
				TranscodeAllowed: effTransAllowed,
			},
		}
		f.users = append(f.users, newUser)
		profName, _ := body["default_profile_name"].(string)
		if profName == "" {
			profName = uname
		}
		f.profiles[uid] = []siloclient.UserProfile{{ID: fmt.Sprintf("p-%d", uid), Name: profName, IsPrimary: true}}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": uidStr})
	case m == http.MethodPut && strings.HasPrefix(p, "/api/v2/admin/users/"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		if len(parts) == 1 {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for i := range f.users {
				if f.users[i].ID == parts[0] {
					if v, ok := body["enabled"].(bool); ok {
						f.users[i].Enabled = v
					}
					if v, ok := body["access_group_id"].(string); ok && v != "" {
						gidCopy := v
						f.users[i].AccessGroupID = &gidCopy
					}
					if v, ok := body["max_streams"].(float64); ok {
						ms := int(v)
						f.users[i].MaxStreams = &ms
						f.users[i].EffectivePolicy.MaxStreams = ms
					}
					if v, ok := body["max_transcodes"].(float64); ok {
						mt := int(v)
						f.users[i].MaxTranscodes = &mt
						f.users[i].EffectivePolicy.MaxTranscodes = mt
					}
					if v, ok := body["transcode_allowed"].(bool); ok {
						ta := v
						f.users[i].TranscodeAllowed = &ta
						f.users[i].EffectivePolicy.TranscodeAllowed = ta
					}
					w.Header().Set("ETag", `"u-etag-2"`)
					_ = json.NewEncoder(w).Encode(f.users[i])
					return
				}
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(parts) == 4 && parts[1] == "profiles" && parts[3] == "sections" {
			f.sectionPuts++
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case m == http.MethodDelete && strings.HasPrefix(p, "/api/v2/admin/users/"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		if len(parts) == 1 {
			kept := f.users[:0]
			found := false
			for _, u := range f.users {
				if u.ID == parts[0] {
					found = true
					continue
				}
				kept = append(kept, u)
			}
			f.users = kept
			if !found {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if len(parts) == 2 && parts[1] == "login-sessions" {
			uid, _ := strconv.Atoi(parts[0])
			f.revokedLoginUsers = append(f.revokedLoginUsers, uid)
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"revoked": 2})
			return
		}
		w.WriteHeader(http.StatusNotFound)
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
		if len(parts) == 5 && parts[1] == "profiles" && parts[3] == "sections" && parts[4] == "settings" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sections})
			return
		}
		if len(parts) >= 4 && parts[3] == "catalog" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.catalogItems, "page": map[string]any{"has_more": false}})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	case m == http.MethodGet && p == "/api/v2/admin/sessions":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sessions, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/sessions/summary":
		summaryItems := make([]map[string]any, 0, len(f.sessions))
		for _, s := range f.sessions {
			summaryItems = append(summaryItems, map[string]any{
				"user_id":      s.UserID,
				"media_title":  s.MediaTitle,
				"media_type":   s.MediaType,
				"series_title": s.SeriesTitle,
				"is_paused":    s.IsPaused,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"count": len(summaryItems), "items": summaryItems})
	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/"):
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	case m == http.MethodGet && p == "/api/v2/admin/requests":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.requests, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/invitations":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.invitations, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/invite-codes":
		_ = json.NewEncoder(w).Encode(map[string]any{"items": f.inviteCodes, "page": map[string]any{"has_more": false}})
	case m == http.MethodGet && p == "/api/v2/admin/playback-history":
		wantUID := r.URL.Query().Get("user_id")
		wantPID := r.URL.Query().Get("profile_id")
		filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(f.history))
		for _, h := range f.history {
			if wantUID != "" && h.UserID != wantUID {
				continue
			}
			if wantPID != "" && h.ProfileID != wantPID {
				continue
			}
			filtered = append(filtered, h)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": filtered, "page": map[string]any{"has_more": false}})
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

func countRequestHits(reqs []string, match func(string) bool) int {
	n := 0
	for _, r := range reqs {
		if match(r) {
			n++
		}
	}
	return n
}

// Finding 1 [P1]: Missing admin:monitor:read must mark quota history degraded
// (enforcing fail_closed and never resetting preserved last-known usage to 0),
// while making zero calls to /api/v2/admin/playback-history.
func TestScopes_Finding1_MissingMonitorReadEnforcesFailClosedAndPreservesUsage(t *testing.T) {
	fixedNow := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	maya := Viewer{UserID: 3, UserName: "maya", ProfileID: "p-kid", ProfileName: "Leo", ProfilePrimary: false}
	ctx := context.Background()

	// Part A: fail_closed 30-minute daily rule with admin:monitor:read DENIED.
	fakeClosed := newScopedFakeSilo(siloclient.ScopeAdminMonitorRead)
	fakeClosed.sessions = nil // no active live session; test purely quota history absence
	srvClosed := httptest.NewServer(fakeClosed)
	defer srvClosed.Close()

	svcClosed, err := New(Config{SiloBaseURL: srvClosed.URL, APIKey: "no-monitor-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svcClosed.Close()
	svcClosed.nowFn = func() time.Time { return fixedNow }

	binClosed, err := svcClosed.CreateBin(ctx, owner, BinInput{
		Name:                 "Oakwood FailClosed",
		AccessGroupID:        10,
		ManagerUserIDs:       []int{2},
		MaxAccounts:          8,
		AllowStopStreams:     true,
		HistoryFailurePolicy: store.HistoryFailurePolicyFailClosed,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	ruleClosed, err := svcClosed.store.CreateTimeRule(store.TimeRule{
		BinID:             binClosed.ID,
		Name:              "Kids 30m Daily",
		Enabled:           true,
		ScopeKind:         "bin",
		Timezone:          "UTC",
		DailyLimitMinutes: 30,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	// Also seed a sub-group rule matching 0 members to verify historyLoader.fetch early return.
	emptySubRule, err := svcClosed.store.CreateTimeRule(store.TimeRule{
		BinID:             binClosed.ID,
		Name:              "Empty SubBin 30m",
		Enabled:           true,
		ScopeKind:         "sub_group",
		TargetGroupID:     999,
		Timezone:          "UTC",
		DailyLimitMinutes: 30,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule empty sub_group: %v", err)
	}

	// Ensure scope probe ran, then reset tracking before evaluating rules.
	_ = svcClosed.ensureServerCapabilities(ctx)
	fakeClosed.resetTracking()

	tcView, err := svcClosed.GetBinTimeControls(ctx, binClosed.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls: %v", err)
	}
	if !tcView.Summary.HistoryDegraded {
		t.Fatalf("expected Summary.HistoryDegraded=true without admin:monitor:read, got %+v", tcView.Summary)
	}
	if len(tcView.Rules) != 2 {
		t.Fatalf("expected 2 rules, got %d", len(tcView.Rules))
	}
	for _, rs := range tcView.Rules {
		if !rs.HistoryDegraded || rs.HistoryError == "" {
			t.Fatalf("rule %q expected HistoryDegraded=true & HistoryError set, got %+v", rs.Name, rs)
		}
		if rs.Status != "blocked_quota" {
			t.Fatalf("rule %q under fail_closed expected status=blocked_quota, got %q", rs.Name, rs.Status)
		}
		if rs.RemainingTodayMinutes == nil || *rs.RemainingTodayMinutes != 0 {
			t.Fatalf("rule %q under fail_closed expected RemainingTodayMinutes=0 (NEVER 30m), got %v", rs.Name, rs.RemainingTodayMinutes)
		}
	}
	_ = ruleClosed
	_ = emptySubRule

	// Verify EffectivePolicy via GetMyBinStatus NEVER reports "allowed" with 30m remaining.
	myStatus, err := svcClosed.GetMyBinStatus(ctx, maya)
	if err != nil {
		t.Fatalf("GetMyBinStatus: %v", err)
	}
	if myStatus.EffectivePolicy.Status == PolicyStatusAllowed {
		t.Fatalf("fail_closed without admin:monitor:read MUST NOT report allowed, got %+v", myStatus.EffectivePolicy)
	}
	if myStatus.EffectivePolicy.Status != PolicyStatusDegraded || myStatus.EffectivePolicy.ReasonCode != PolicyReasonHistoryDegraded {
		t.Fatalf("expected degraded/history_degraded, got status=%q reason=%q", myStatus.EffectivePolicy.Status, myStatus.EffectivePolicy.ReasonCode)
	}
	if myStatus.EffectivePolicy.RemainingMinutes != nil {
		t.Fatalf("expected RemainingMinutes=nil when history degraded (NEVER 30), got %d", *myStatus.EffectivePolicy.RemainingMinutes)
	}

	// Verify EvaluatePlaybackAdmission denies playback cleanly (NEVER allow).
	adm, err := svcClosed.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID:      3,
		ProfileID:   "p-kid",
		MediaItemID: "movie:100",
	})
	if err != nil {
		t.Fatalf("EvaluatePlaybackAdmission: %v", err)
	}
	if adm.Decision != AdmissionDecisionDeny || adm.ReasonCode != PolicyReasonHistoryDegraded {
		t.Fatalf("expected fail_closed admission decision=deny reason=history_degraded, got decision=%q reason=%q", adm.Decision, adm.ReasonCode)
	}

	forbHits, nonProbes, _, _ := fakeClosed.snapshotTracking()
	if len(forbHits) != 0 {
		t.Fatalf("expected zero forbidden hits, got %v", forbHits)
	}
	if n := countRequestHits(nonProbes, func(r string) bool { return strings.Contains(r, "/api/v2/admin/playback-history") }); n != 0 {
		t.Fatalf("expected ZERO calls to /api/v2/admin/playback-history, got %d (%v)", n, nonProbes)
	}

	// Part B: preserve_last_known preserves existing 25m high-water mark instead of resetting to 0.
	fakePreserve := newScopedFakeSilo() // admin:monitor:read initially GRANTED
	fakePreserve.sessions = nil
	watched25m := 25.0 * 60.0
	fakePreserve.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:     "hist-25m",
			UserID:        "3",
			Username:      "maya",
			ProfileID:     "p-kid",
			MediaTitle:    "Bluey",
			PlayMethod:    "direct_play",
			StartedAt:     fixedNow.Add(-35 * time.Minute).Format(time.RFC3339),
			EndedAt:       fixedNow.Add(-10 * time.Minute).Format(time.RFC3339),
			PlayedSeconds: &watched25m,
		},
	}
	srvPreserve := httptest.NewServer(fakePreserve)
	defer srvPreserve.Close()

	svcPreserve, err := New(Config{SiloBaseURL: srvPreserve.URL, APIKey: "preserve-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New preserve: %v", err)
	}
	defer svcPreserve.Close()
	svcPreserve.nowFn = func() time.Time { return fixedNow }

	binPreserve, err := svcPreserve.CreateBin(ctx, owner, BinInput{
		Name:                 "Oakwood Preserve",
		AccessGroupID:        10,
		ManagerUserIDs:       []int{2},
		MaxAccounts:          8,
		AllowStopStreams:     true,
		HistoryFailurePolicy: store.HistoryFailurePolicyPreserve,
	})
	if err != nil {
		t.Fatalf("CreateBin preserve: %v", err)
	}
	_, err = svcPreserve.store.CreateTimeRule(store.TimeRule{
		BinID:             binPreserve.ID,
		Name:              "Kids 30m Preserve",
		Enabled:           true,
		ScopeKind:         "user",
		TargetUserID:      3,
		Timezone:          "UTC",
		DailyLimitMinutes: 30,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule preserve: %v", err)
	}

	// Initial healthy read seeds the 25m high-water mark.
	tcHealthy, err := svcPreserve.GetBinTimeControls(ctx, binPreserve.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls healthy: %v", err)
	}
	if tcHealthy.Summary.HistoryDegraded || tcHealthy.Rules[0].UsedTodayMinutes != 25 {
		t.Fatalf("expected healthy 25m used, got degraded=%v used=%.1f", tcHealthy.Summary.HistoryDegraded, tcHealthy.Rules[0].UsedTodayMinutes)
	}

	// Now revoke admin:monitor:read and refresh scopes.
	fakePreserve.mu.Lock()
	fakePreserve.forbiddenScopes[siloclient.ScopeAdminMonitorRead] = true
	fakePreserve.mu.Unlock()
	if _, err := svcPreserve.RefreshServerCapabilities(ctx, owner); err != nil {
		t.Fatalf("RefreshServerCapabilities: %v", err)
	}
	fakePreserve.resetTracking()

	// Run TWO consecutive evaluations to ensure preserved 25m is NEVER overwritten with 0!
	for attempt := 1; attempt <= 2; attempt++ {
		tcDeg, err := svcPreserve.GetBinTimeControls(ctx, binPreserve.ID, sarah)
		if err != nil {
			t.Fatalf("GetBinTimeControls degraded attempt %d: %v", attempt, err)
		}
		if !tcDeg.Summary.HistoryDegraded || !tcDeg.Rules[0].HistoryDegraded {
			t.Fatalf("attempt %d: expected HistoryDegraded=true, got %+v", attempt, tcDeg)
		}
		if tcDeg.Rules[0].UsedTodayMinutes != 25 {
			t.Fatalf("attempt %d: expected preserved 25m usage (NOT reset to 0), got %.1f", attempt, tcDeg.Rules[0].UsedTodayMinutes)
		}
		if tcDeg.Rules[0].RemainingTodayMinutes == nil || *tcDeg.Rules[0].RemainingTodayMinutes != 5 {
			t.Fatalf("attempt %d: expected 5m remaining from preserved 25m/30m, got %v", attempt, tcDeg.Rules[0].RemainingTodayMinutes)
		}
	}

	forbHits2, nonProbes2, _, _ := fakePreserve.snapshotTracking()
	if len(forbHits2) != 0 {
		t.Fatalf("expected zero forbidden hits after monitor:read revocation, got %v", forbHits2)
	}
	if n := countRequestHits(nonProbes2, func(r string) bool { return strings.Contains(r, "/api/v2/admin/playback-history") }); n != 0 {
		t.Fatalf("expected ZERO playback-history calls after monitor:read revocation, got %d", n)
	}
}

// Finding 2 [P2]: Add Member, Setup Checklist, UpdateMember, and UpdateSubBin
// must work without optional admin:invitations scope, making zero calls to
// /invitations or /invite-codes while still enforcing MaxAccounts and StrictSeats.
func TestScopes_Finding2_AddMemberWithoutInvitationsScope(t *testing.T) {
	fake := newScopedFakeSilo(siloclient.ScopeAdminInvitations)
	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "no-invites-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Fake starts with 2 Bin members (sarah: 2 streams/1 transcode, maya: 1 stream/1 transcode = 3 streams, 2 transcodes).
	// Parent group 10 ceiling: GroupMaxStreams=6, GroupMaxTranscodes=3.
	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:           "Oakwood Strict",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2},
		MaxAccounts:    3,
		BudgetMode:     store.BudgetModeStrictSeats,
		AllowSubBins:   true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	_ = svc.ensureServerCapabilities(ctx)
	fake.resetTracking()

	// 1. GetBinSetupChecklist succeeds without touching /invitations or /invite-codes.
	checklist, err := svc.GetBinSetupChecklist(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinSetupChecklist: %v", err)
	}
	if checklist.SeatSummary.UsedAccounts != 2 || checklist.SeatSummary.PendingInvites != 0 || checklist.SeatSummary.EnabledCodeUses != 0 || checklist.SeatSummary.RemainingSeats != 1 {
		t.Fatalf("unexpected SeatSummary without invitations scope: %+v", checklist.SeatSummary)
	}

	// 2. StrictSeats still blocks adding a member whose streams exceed Bin ceiling (3 + 4 = 7 > 6).
	tooManyStreams := 4
	oneTranscode := 1
	if _, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "overbudget",
		Email:         "over@example.com",
		Password:      "secretpass123",
		AccessGroupID: 10,
		MaxStreams:    &tooManyStreams,
		MaxTranscodes: &oneTranscode,
	}); err == nil {
		t.Fatalf("expected CreateMember exceeding StrictSeats ceiling (3+4 > 6) to fail")
	}

	// 3. Valid CreateMember (2 streams, 1 transcode => total 5/6 streams, 3/3 transcodes, 3/3 accounts) SUCCEEDS!
	twoStreams := 2
	created, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "david",
		Email:         "david@example.com",
		Password:      "secretpass123",
		AccessGroupID: 10,
		MaxStreams:    &twoStreams,
		MaxTranscodes: &oneTranscode,
	})
	if err != nil {
		t.Fatalf("CreateMember should succeed without admin:invitations: %v", err)
	}
	if created.Username != "david" {
		t.Fatalf("unexpected created member: %+v", created)
	}

	// 4. MaxAccounts (3) is still enforced against existing members!
	oneStream := 1
	if _, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "fourth",
		Email:         "fourth@example.com",
		Password:      "secretpass123",
		AccessGroupID: 10,
		MaxStreams:    &oneStream,
		MaxTranscodes: &oneTranscode,
	}); err == nil {
		t.Fatalf("expected 4th member to be rejected by MaxAccounts=3")
	}

	// 5. UpdateSubBin enforces StrictSeats without calling invitations endpoints:
	//    Maya has no explicit MaxStreams override yet, so raising Kids Bay MaxStreams to 4
	//    would allocate sarah(2) + david(2) + maya(4) = 8 > 6 streams -> rejected!
	if _, err := svc.UpdateSubBin(ctx, bin.ID, 11, sarah, SubBinInput{
		Name:               "Kids Bay",
		MaxStreams:         4,
		MaxTranscodes:      1,
		GroupMaxStreams:    4,
		GroupMaxTranscodes: 1,
		MaxProfiles:        3,
		TranscodeAllowed:   true,
	}); err == nil {
		t.Fatalf("expected UpdateSubBin exceeding StrictSeats ceiling (8 > 6) to fail")
	}
	if _, err := svc.UpdateSubBin(ctx, bin.ID, 11, sarah, SubBinInput{
		Name:               "Kids Bay",
		MaxStreams:         2,
		MaxTranscodes:      1,
		GroupMaxStreams:    2,
		GroupMaxTranscodes: 1,
		MaxProfiles:        3,
		TranscodeAllowed:   true,
	}); err != nil {
		t.Fatalf("expected valid UpdateSubBin without admin:invitations to succeed: %v", err)
	}

	// 6. UpdateMember enforces StrictSeats without calling invitations endpoints.
	fourStreams := 4
	if _, err := svc.UpdateMember(ctx, bin.ID, 2, owner, MemberUpdateInput{MaxStreams: &fourStreams}); err == nil {
		t.Fatalf("expected UpdateMember raising Sarah to 4 streams (total 7 > 6) to fail StrictSeats")
	}
	if _, err := svc.UpdateMember(ctx, bin.ID, 3, sarah, MemberUpdateInput{MaxStreams: &twoStreams}); err != nil {
		t.Fatalf("expected valid UpdateMember (Maya to 2 streams, total 6/6) to succeed: %v", err)
	}

	forbHits, nonProbes, _, _ := fake.snapshotTracking()
	if len(forbHits) != 0 {
		t.Fatalf("expected ZERO forbidden hits, got %v", forbHits)
	}
	if n := countRequestHits(nonProbes, func(r string) bool {
		return strings.Contains(r, "/api/v2/admin/invitations") || strings.Contains(r, "/api/v2/admin/invite-codes")
	}); n != 0 {
		t.Fatalf("expected ZERO calls to invitations/invite-codes, got %d (%v)", n, nonProbes)
	}
}

// Finding 3 [P2]: Home auto-apply (ReconcileAll, PushHomeLayout, and new-member
// onboarding) must never trigger collection sync calls when admin:users:collections
// is denied, even when a Home row pins an unmirrored bin_collection.
func TestScopes_Finding3_HomeAutoApplyWithoutCollectionsScope(t *testing.T) {
	fake := newScopedFakeSilo(siloclient.ScopeAdminUsersCollections)
	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "no-collections-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:                   "Oakwood Home",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AutoApplyHomeLayout:    true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	col, err := svc.store.CreateCollection(store.SharedCollection{
		BinID:   bin.ID,
		Title:   "Pinned Family Shelf",
		ItemIDs: []string{"movie:100"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	_, err = svc.store.UpdateBin(bin.ID, func(b *store.Bin) error {
		b.AutoApplyHomeLayout = true
		b.HomeLayout = []store.HomeRowConfig{
			{ID: "row-col", Kind: "bin_collection", BinCollectionID: col.ID, Title: "Pinned Family Shelf", Visible: true},
			{ID: "continue_watching", Kind: "system", SectionID: "continue_watching", Title: "Continue Watching", Visible: true},
		}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateBin: %v", err)
	}

	_ = svc.ensureServerCapabilities(ctx)
	fake.resetTracking()

	// 1. ReconcileAll auto-applies Home sections cleanly with ZERO /collections requests.
	rec, err := svc.ReconcileAll(ctx)
	if err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}
	if rec.HomeLayoutsApplied == 0 {
		t.Fatalf("expected ReconcileAll to apply Home layouts cleanly, got %+v", rec)
	}

	// 2. Direct PushHomeLayout also applies cleanly with ZERO /collections requests.
	pushRes, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	if err != nil {
		t.Fatalf("PushHomeLayout: %v", err)
	}
	if pushRes.Applied == 0 || pushRes.Failed != 0 {
		t.Fatalf("expected PushHomeLayout Applied>0 Failed=0, got %+v", pushRes)
	}

	// 3. CreateMember with AllowSharedCollections+AllowHomeLayout skips collection sync cleanly.
	if _, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "alex",
		Email:         "alex@example.com",
		Password:      "secretpass123",
		AccessGroupID: 10,
	}); err != nil {
		t.Fatalf("CreateMember: %v", err)
	}

	// 4. Defense-in-depth: direct syncCollectionMembersWithOptions refuses cleanly with 403.
	st, cl, scope, sErr := svc.authorizeManager(ctx, bin.ID, sarah, false)
	if sErr != nil {
		t.Fatalf("authorizeManager: %v", sErr)
	}
	if _, syncErr := svc.syncCollectionMembersWithScope(ctx, st, cl, scope, col.ID, scope.members, sarah.UserID); syncErr == nil {
		t.Fatalf("expected syncCollectionMembersWithScope defense-in-depth to fail 403")
	} else {
		assertMissingScope403(t, syncErr, siloclient.ScopeAdminUsersCollections)
	}

	forbHits, nonProbes, sectionPuts, _ := fake.snapshotTracking()
	if sectionPuts == 0 {
		t.Fatalf("expected Home sections PUT calls to succeed, got 0")
	}
	if len(forbHits) != 0 {
		t.Fatalf("expected ZERO forbidden hits, got %v", forbHits)
	}
	if n := countRequestHits(nonProbes, func(r string) bool { return strings.Contains(r, "/collections") }); n != 0 {
		t.Fatalf("expected ZERO /collections requests, got %d (%v)", n, nonProbes)
	}
}

// Finding 4 [P2]: When admin:sessions:summary:read is granted and admin:monitor:read
// is denied, all session reads must go directly to /api/v2/admin/sessions/summary
// and NEVER call /api/v2/admin/sessions.
func TestScopes_Finding4_SummaryOnlySessionsNeverCallsFullSessionsEndpoint(t *testing.T) {
	fake := newScopedFakeSilo(siloclient.ScopeAdminMonitorRead)
	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "summary-only-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	maya := Viewer{UserID: 3, UserName: "maya", ProfileID: "p-kid", ProfileName: "Leo", ProfilePrimary: false}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Oakwood Summary",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	caps := svc.ensureServerCapabilities(ctx)
	if caps.MonitorRead || !caps.SessionsSummary {
		t.Fatalf("expected MonitorRead=false SessionsSummary=true, got %+v", caps)
	}
	fake.resetTracking()
	svc.invalidateReadCache()

	if _, err := svc.GetOwnerOverview(ctx, owner); err != nil {
		t.Fatalf("GetOwnerOverview: %v", err)
	}
	ov, err := svc.GetBinOverview(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinOverview: %v", err)
	}
	if ov.ActiveStreams != 1 || ov.FullSessionTelemetry {
		t.Fatalf("GetBinOverview expected ActiveStreams=1 FullSessionTelemetry=false, got active=%d full=%v", ov.ActiveStreams, ov.FullSessionTelemetry)
	}
	hs, err := svc.GetHouseholdSummary(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetHouseholdSummary: %v", err)
	}
	if hs.Capacity.ActiveStreams != 1 {
		t.Fatalf("GetHouseholdSummary expected Capacity.ActiveStreams=1, got %+v", hs.Capacity)
	}
	svc.invalidateReadCache()
	live, err := svc.GetBinLiveStatus(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinLiveStatus: %v", err)
	}
	if live.ActiveStreams != 1 || live.FullSessionTelemetry {
		t.Fatalf("GetBinLiveStatus expected ActiveStreams=1 FullSessionTelemetry=false, got active=%d full=%v", live.ActiveStreams, live.FullSessionTelemetry)
	}
	myStat, err := svc.GetMyBinStatus(ctx, maya)
	if err != nil {
		t.Fatalf("GetMyBinStatus: %v", err)
	}
	if myStat.EffectivePolicy == nil || myStat.EffectivePolicy.Freshness != PolicyFreshnessLive {
		t.Fatalf("GetMyBinStatus expected live EffectivePolicy from summary sessions, got %+v", myStat.EffectivePolicy)
	}
	_ = svc.RunWatchdogTickWithResult(ctx)
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}

	forbHits, nonProbes, _, _ := fake.snapshotTracking()
	if len(forbHits) != 0 {
		t.Fatalf("expected ZERO forbidden hits under summary-only sessions scope, got %v", forbHits)
	}
	fullCalls := countRequestHits(nonProbes, func(r string) bool { return r == "GET /api/v2/admin/sessions" })
	summaryCalls := countRequestHits(nonProbes, func(r string) bool { return r == "GET /api/v2/admin/sessions/summary" })
	if fullCalls != 0 {
		t.Fatalf("expected ZERO calls to GET /api/v2/admin/sessions, got %d (%v)", fullCalls, nonProbes)
	}
	if summaryCalls == 0 {
		t.Fatalf("expected /api/v2/admin/sessions/summary to be called, got 0 (%v)", nonProbes)
	}
}

// Finding 5 [P2]: Ordinary lifecycle cleanup, SignOutMemberAllDevices, and
// best-effort time-bonus toasts must never call /sessions/*/terminate or
// /sessions/*/message when admin:sessions:control is denied, while still
// disabling/deleting expired members and revoking login sessions.
func TestScopes_Finding5_LifecycleCleanupAndSignOutWithoutSessionsControl(t *testing.T) {
	fixedNow := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	fake := newScopedFakeSilo(siloclient.ScopeAdminSessionsControl)
	g10 := "10"
	fake.users = append(fake.users, siloclient.AdminUser{
		ID:              "4",
		Username:        "guest4",
		Role:            "user",
		Enabled:         true,
		AccessGroupID:   &g10,
		EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true},
	})
	fake.profiles[4] = []siloclient.UserProfile{{ID: "p-guest4", Name: "Guest 4", IsPrimary: true}}
	fake.sessions = append(fake.sessions, siloclient.PlaybackSession{
		SessionID:  "sess-4",
		UserID:     "4",
		Username:   "guest4",
		ProfileID:  "p-guest4",
		MediaTitle: "Dune",
		MediaType:  "movie",
		PlayMethod: "direct_play",
	})
	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "no-control-key", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()
	svc.nowFn = func() time.Time { return fixedNow }

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Oakwood Lifecycle",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	expiredAt := fixedNow.Add(-1 * time.Hour)
	_, err = svc.store.UpdateBin(bin.ID, func(b *store.Bin) error {
		if b.MemberLifecycles == nil {
			b.MemberLifecycles = map[int]store.MemberLifecycle{}
		}
		b.MemberLifecycles[3] = store.MemberLifecycle{
			ExpiresAt:    &expiredAt,
			ExpiryAction: "disable",
		}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateBin lifecycle disable: %v", err)
	}

	_ = svc.ensureServerCapabilities(ctx)
	fake.resetTracking()

	// 1. ReconcileAll disables expired Maya & revokes login sessions without calling /terminate.
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}
	fake.mu.Lock()
	mayaEnabled := true
	for _, u := range fake.users {
		if u.ID == "3" {
			mayaEnabled = u.Enabled
		}
	}
	fake.mu.Unlock()
	if mayaEnabled {
		t.Fatalf("expected ReconcileAll to disable expired member Maya")
	}

	// 2. SweepBinLifecycle deletes expired member guest4 & revokes login sessions without /terminate.
	_, err = svc.store.UpdateBin(bin.ID, func(b *store.Bin) error {
		b.MemberLifecycles[4] = store.MemberLifecycle{
			ExpiresAt:    &expiredAt,
			ExpiryAction: "delete",
		}
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateBin lifecycle delete: %v", err)
	}
	sweepRes, err := svc.SweepBinLifecycle(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("SweepBinLifecycle: %v", err)
	}
	if sweepRes.ExpiredDeleted != 1 {
		t.Fatalf("expected ExpiredDeleted=1, got %+v", sweepRes)
	}

	// 3. SignOutMemberAllDevices revokes Maya's login sessions cleanly with StreamsStopped=0 and zero /terminate calls.
	signOutRes, err := svc.SignOutMemberAllDevices(ctx, bin.ID, 3, sarah)
	if err != nil {
		t.Fatalf("SignOutMemberAllDevices: %v", err)
	}
	if signOutRes.LoginSessionsRevoked == 0 || signOutRes.StreamsStopped != 0 {
		t.Fatalf("expected LoginSessionsRevoked>0 StreamsStopped=0 without sessions:control, got %+v", signOutRes)
	}

	// 4. Awarding extra time via ExecuteHouseholdQuickAction & AdjustTimeRuleBonus skips best-effort /message toasts cleanly.
	rule, err := svc.store.CreateTimeRule(store.TimeRule{
		BinID:             bin.ID,
		Name:              "Maya Daily",
		Enabled:           true,
		ScopeKind:         "user",
		TargetUserID:      3,
		Timezone:          "UTC",
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	if _, err := svc.AdjustTimeRuleBudgetWithNote(ctx, bin.ID, rule.ID, 15, false, "Homework done", sarah); err != nil {
		t.Fatalf("AdjustTimeRuleBudgetWithNote: %v", err)
	}
	if _, err := svc.ExecuteHouseholdQuickAction(ctx, bin.ID, sarah, HouseholdQuickActionInput{
		Action:    "add_time",
		UserID:    3,
		ProfileID: "p-kid",
		Minutes:   15,
	}); err != nil {
		t.Fatalf("ExecuteHouseholdQuickAction(add_time): %v", err)
	}

	forbHits, nonProbes, _, revokedUsers := fake.snapshotTracking()
	if len(revokedUsers) < 3 {
		t.Fatalf("expected login sessions revoked for disabled, deleted, and signed-out members, got %v", revokedUsers)
	}
	if len(forbHits) != 0 {
		t.Fatalf("expected ZERO forbidden hits without admin:sessions:control, got %v", forbHits)
	}
	if n := countRequestHits(nonProbes, func(r string) bool {
		return strings.Contains(r, "/terminate") || strings.Contains(r, "/message")
	}); n != 0 {
		t.Fatalf("expected ZERO calls to /terminate or /message without admin:sessions:control, got %d (%v)", n, nonProbes)
	}
}
