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
	"sync/atomic"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type hhWave3FakeSilo struct {
	mu sync.Mutex

	groups        map[int64]siloclient.AccessGroup
	users         map[int]siloclient.AdminUser
	profiles      map[int][]siloclient.UserProfile
	sessions      []siloclient.PlaybackSession
	loginSessions map[int][]siloclient.LoginSession
	requests      []siloclient.MediaRequest
	mediaDetails  map[string]siloclient.RequestMediaDetail
	catalogByProf map[string][]siloclient.CatalogItem // "<uid>:<pid>" -> items
	allowedTitles map[string]map[string]bool          // "<uid>:<pid>" -> itemID -> bool

	// Collections & Home sections
	collections     map[string][]siloclient.PersonalCollection    // "<uid>:<pid>" -> cols
	collectionItems map[string][]siloclient.ProfileCollectionItem // colID -> items
	homeSections    map[string][]siloclient.ProfileSectionSetting // "<uid>:<pid>" -> sections
	homePushed      map[string][]map[string]any                   // "<uid>:<pid>" -> last overrides

	// Failure injection & call counters
	failDisallowTitle  bool
	failMirrorForUser  map[int]bool
	terminatedSessions []string
	revokedLogins      []string
	catalogCalls       atomic.Int64
	profileCalls       atomic.Int64
	nextColSeq         int
}

func newHHWave3FakeSilo() *hhWave3FakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	pgCap := "PG"
	activeNow := "2026-07-01T18:00:00Z"
	lastSeen := "2026-07-01T17:55:00Z"

	return &hhWave3FakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {
				ID: "10", Name: "Family Household",
				GroupMaxStreams: 4, GroupMaxTranscodes: 2, MaxStreams: 3, StreamPriority: 100,
				TranscodeAllowed: true, DownloadAllowed: true, RequestsAllowed: true,
			},
			11: {
				ID: "11", ParentGroupID: &g10, Name: "Kids Sub-Bin",
				GroupMaxStreams: 2, GroupMaxTranscodes: 1, MaxStreams: 2, StreamPriority: 100,
				TranscodeAllowed: true, DownloadAllowed: false, RequestsAllowed: true,
			},
			20: {
				ID: "20", Name: "Other Household",
				GroupMaxStreams: 2, GroupMaxTranscodes: 1, MaxStreams: 2, StreamPriority: 100,
			},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Email: "owner@example.com", Role: "admin", IsOwner: true, Enabled: true, LastActiveAt: &activeNow},
			2: {ID: "2", Username: "sarah", Email: "sarah@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, LastActiveAt: &activeNow, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 2, DownloadAllowed: false, TranscodeAllowed: true, RequestsAllowed: true}},
			3: {ID: "3", Username: "alex", Email: "alex@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, LastActiveAt: &activeNow, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, DownloadAllowed: false, TranscodeAllowed: true, RequestsAllowed: true}},
			4: {ID: "4", Username: "outsider", Email: "outsider@example.com", Role: "user", Enabled: true, AccessGroupID: &g20, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			5: {ID: "5", Username: "kidacct", Email: "kid@example.com", Role: "user", Enabled: true, AccessGroupID: &g11, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, DownloadAllowed: false, RequestsAllowed: true}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {
				{ID: "p-sarah", Name: "Sarah", IsPrimary: true, IsChild: false},
				{ID: "p-emma", Name: "Emma", IsPrimary: false, IsChild: true, MaxContentRating: &pgCap},
				{ID: "p-leo", Name: "Leo", IsPrimary: false, IsChild: true, MaxContentRating: &pgCap},
			},
			3: {
				{ID: "p-alex", Name: "Alex", IsPrimary: true, IsChild: false},
			},
			4: {
				{ID: "p-outsider", Name: "Outsider", IsPrimary: true, IsChild: false},
			},
			5: {
				{ID: "p-kid", Name: "Kiddo", IsPrimary: true, IsChild: true, MaxContentRating: &pgCap},
			},
		},
		loginSessions: map[int][]siloclient.LoginSession{
			2: {
				{ID: "ls-sarah-web", DeviceName: "MacBook Safari", DevicePlatform: "Web", IPAddress: "203.0.113.10", CreatedAt: "2026-06-28T10:00:00Z", LastSeenAt: &lastSeen, Current: true},
				{ID: "ls-sarah-tv", DeviceName: "Living Room Apple TV", DevicePlatform: "tvOS", IPAddress: "203.0.113.11", CreatedAt: "2026-06-25T10:00:00Z", LastSeenAt: &lastSeen, Current: false},
				{ID: "ls-sarah-old", DeviceName: "Old Hotel Fire TV", DevicePlatform: "Android TV", IPAddress: "198.51.100.77", CreatedAt: "2026-05-10T10:00:00Z", Current: false},
			},
			3: {
				{ID: "ls-alex-phone", DeviceName: "Alex iPhone", DevicePlatform: "iOS", IPAddress: "203.0.113.55", CreatedAt: "2026-06-30T10:00:00Z", Current: true},
			},
		},
		mediaDetails:      map[string]siloclient.RequestMediaDetail{},
		catalogByProf:     map[string][]siloclient.CatalogItem{},
		allowedTitles:     map[string]map[string]bool{},
		collections:       map[string][]siloclient.PersonalCollection{},
		collectionItems:   map[string][]siloclient.ProfileCollectionItem{},
		homeSections:      map[string][]siloclient.ProfileSectionSetting{},
		homePushed:        map[string][]map[string]any{},
		failMirrorForUser: map[int]bool{},
	}
}

func (f *hhWave3FakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-hh3"`)
		w.WriteHeader(status)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}

	switch {
	case m == http.MethodGet && p == "/api/v2/admin/access-groups":
		f.mu.Lock()
		items := make([]siloclient.AccessGroup, 0, len(f.groups))
		for _, g := range f.groups {
			items = append(items, g)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
		gid, _ := strconv.ParseInt(strings.TrimPrefix(p, "/api/v2/admin/access-groups/"), 10, 64)
		f.mu.Lock()
		g, ok := f.groups[gid]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "group not found"})
			return
		}
		writeJSON(http.StatusOK, g)
		return

	case m == http.MethodGet && p == "/api/v2/admin/users":
		f.mu.Lock()
		items := make([]siloclient.AdminUser, 0, len(f.users))
		for _, u := range f.users {
			items = append(items, u)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && !strings.Contains(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/"):
		uid, _ := strconv.Atoi(strings.TrimPrefix(p, "/api/v2/admin/users/"))
		f.mu.Lock()
		u, ok := f.users[uid]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "user not found"})
			return
		}
		writeJSON(http.StatusOK, u)
		return

	case m == http.MethodPut && strings.HasPrefix(p, "/api/v2/admin/users/") && !strings.Contains(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/"):
		uid, _ := strconv.Atoi(strings.TrimPrefix(p, "/api/v2/admin/users/"))
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		u, ok := f.users[uid]
		if ok {
			if v, exists := body["download_allowed"]; exists {
				if v == nil {
					u.DownloadAllowed = nil
					u.EffectivePolicy.DownloadAllowed = false
				} else if b, isBool := v.(bool); isBool {
					u.DownloadAllowed = &b
					u.EffectivePolicy.DownloadAllowed = b
				}
			}
			if v, exists := body["max_streams"]; exists {
				if v == nil {
					u.MaxStreams = nil
					u.EffectivePolicy.MaxStreams = 2
				} else if num, isNum := v.(float64); isNum {
					iv := int(num)
					u.MaxStreams = &iv
					u.EffectivePolicy.MaxStreams = iv
				}
			}
			f.users[uid] = u
		}
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "user not found"})
			return
		}
		writeJSON(http.StatusOK, u)
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/profiles"):
		uid, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/profiles"))
		f.profileCalls.Add(1)
		f.mu.Lock()
		items := append([]siloclient.UserProfile(nil), f.profiles[uid]...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return

	case strings.Contains(p, "/allowed-titles"):
		// /api/v2/admin/users/{uid}/profiles/{pid}/allowed-titles[/{itemID}]
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		key := fmt.Sprintf("%d:%s", uid, pid)
		f.mu.Lock()
		if m == http.MethodGet {
			ids := make([]string, 0, len(f.allowedTitles[key]))
			for id := range f.allowedTitles[key] {
				ids = append(ids, id)
			}
			f.mu.Unlock()
			writeJSON(http.StatusOK, map[string]any{"items": ids, "page": map[string]any{"has_more": false}})
			return
		}
		if len(parts) >= 5 {
			itemID := parts[4]
			if m == http.MethodPut {
				if f.allowedTitles[key] == nil {
					f.allowedTitles[key] = map[string]bool{}
				}
				f.allowedTitles[key][itemID] = true
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
			if m == http.MethodDelete {
				if f.failDisallowTitle {
					f.mu.Unlock()
					writeJSON(http.StatusServiceUnavailable, map[string]any{"detail": "upstream temporarily unavailable"})
					return
				}
				delete(f.allowedTitles[key], itemID)
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusNotFound, map[string]any{"detail": "not found"})
		return

	case m == http.MethodGet && strings.Contains(p, "/profiles/") && strings.HasSuffix(p, "/catalog"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		f.catalogCalls.Add(1)
		f.mu.Lock()
		src := f.catalogByProf[fmt.Sprintf("%d:%s", uid, pid)]
		items := make([]siloclient.CatalogItem, 0, len(src))
		for _, it := range src {
			if q == "" || strings.Contains(strings.ToLower(it.Title), q) || strings.Contains(strings.ToLower(it.SeriesTitle), q) {
				items = append(items, it)
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case strings.Contains(p, "/login-sessions"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		f.mu.Lock()
		if m == http.MethodGet {
			items := append([]siloclient.LoginSession(nil), f.loginSessions[uid]...)
			f.mu.Unlock()
			writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
			return
		}
		if m == http.MethodDelete && len(parts) >= 3 {
			sid := parts[2]
			f.revokedLogins = append(f.revokedLogins, fmt.Sprintf("%d:%s", uid, sid))
			kept := make([]siloclient.LoginSession, 0)
			found := false
			for _, ls := range f.loginSessions[uid] {
				if ls.ID == sid {
					found = true
					continue
				}
				kept = append(kept, ls)
			}
			f.loginSessions[uid] = kept
			f.mu.Unlock()
			if !found {
				writeJSON(http.StatusNotFound, map[string]any{"detail": "login session not found"})
				return
			}
			writeJSON(http.StatusNoContent, nil)
			return
		}
		f.mu.Unlock()
		writeJSON(http.StatusNotFound, map[string]any{"detail": "not found"})
		return

	case m == http.MethodGet && p == "/api/v2/admin/sessions":
		f.mu.Lock()
		items := append([]siloclient.PlaybackSession(nil), f.sessions...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
		sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
		f.mu.Lock()
		f.terminatedSessions = append(f.terminatedSessions, sid)
		kept := make([]siloclient.PlaybackSession, 0, len(f.sessions))
		found := false
		for _, s := range f.sessions {
			if s.SessionID == sid {
				found = true
				continue
			}
			kept = append(kept, s)
		}
		f.sessions = kept
		f.mu.Unlock()
		if !found {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "session ended"})
			return
		}
		writeJSON(http.StatusNoContent, nil)
		return

	case m == http.MethodGet && p == "/api/v2/admin/requests":
		f.mu.Lock()
		items := append([]siloclient.MediaRequest(nil), f.requests...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/requests/media-detail/"):
		key := strings.TrimPrefix(p, "/api/v2/admin/requests/media-detail/")
		f.mu.Lock()
		d, ok := f.mediaDetails[key]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "media detail not found"})
			return
		}
		writeJSON(http.StatusOK, d)
		return

	case strings.Contains(p, "/collections"):
		// /api/v2/admin/users/{uid}/profiles/{pid}/collections[/{colID}[/items[/batch|/{itemID}]]]
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		profKey := fmt.Sprintf("%d:%s", uid, pid)

		f.mu.Lock()
		defer f.mu.Unlock()

		if len(parts) == 4 && parts[3] == "collections" {
			if m == http.MethodGet {
				items := append([]siloclient.PersonalCollection(nil), f.collections[profKey]...)
				writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
				return
			}
			if m == http.MethodPost {
				if f.failMirrorForUser[uid] {
					writeJSON(http.StatusInternalServerError, map[string]any{"detail": "simulated mirror failure"})
					return
				}
				var body struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.nextColSeq++
				col := siloclient.PersonalCollection{
					ID:               fmt.Sprintf("col_mir_%d", f.nextColSeq),
					ProfileID:        pid,
					CreatorProfileID: pid,
					Name:             body.Name,
					Description:      body.Description,
					CollectionType:   "manual",
				}
				f.collections[profKey] = append(f.collections[profKey], col)
				writeJSON(http.StatusCreated, col)
				return
			}
		}

		if len(parts) == 5 && parts[3] == "collections" {
			colID := parts[4]
			for i, c := range f.collections[profKey] {
				if c.ID == colID {
					if m == http.MethodGet {
						writeJSON(http.StatusOK, c)
						return
					}
					if m == http.MethodPatch {
						var body struct {
							Name        string `json:"name"`
							Description string `json:"description"`
						}
						_ = json.NewDecoder(r.Body).Decode(&body)
						f.collections[profKey][i].Name = body.Name
						f.collections[profKey][i].Description = body.Description
						writeJSON(http.StatusOK, f.collections[profKey][i])
						return
					}
				}
			}
			writeJSON(http.StatusNotFound, map[string]any{"detail": "collection not found"})
			return
		}

		if len(parts) == 6 && parts[3] == "collections" && parts[5] == "items" && m == http.MethodGet {
			colID := parts[4]
			raw := f.collectionItems[colID]
			out := make([]map[string]any, 0, len(raw))
			for _, it := range raw {
				out = append(out, map[string]any{"media_item_id": it.ID, "content_id": it.ID, "title": it.Title})
			}
			writeJSON(http.StatusOK, map[string]any{"items": out, "page": map[string]any{"has_more": false}})
			return
		}

		if len(parts) == 7 && parts[3] == "collections" && parts[5] == "items" && parts[6] == "batch" && m == http.MethodPut {
			colID := parts[4]
			var body struct {
				ItemIDs []string `json:"item_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			// Mirror real Silo filtering: only items present in this profile's catalog are added; others skipped!
			allowedInCat := make(map[string]bool)
			for _, ci := range f.catalogByProf[profKey] {
				allowedInCat[ci.ContentID] = true
			}
			var added []string
			var skipped []map[string]string
			for _, id := range body.ItemIDs {
				if len(allowedInCat) > 0 && !allowedInCat[id] {
					skipped = append(skipped, map[string]string{"item_id": id, "reason": "not_found"})
					continue
				}
				added = append(added, id)
				f.collectionItems[colID] = append(f.collectionItems[colID], siloclient.ProfileCollectionItem{ID: id})
			}
			writeJSON(http.StatusOK, map[string]any{"added": added, "already_present": []string{}, "skipped": skipped})
			return
		}

	case strings.Contains(p, "/sections"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		profKey := fmt.Sprintf("%d:%s", uid, pid)
		f.mu.Lock()
		defer f.mu.Unlock()
		if m == http.MethodGet {
			items := append([]siloclient.ProfileSectionSetting(nil), f.homeSections[profKey]...)
			if len(items) == 0 {
				items = []siloclient.ProfileSectionSetting{
					{ID: "continue_watching", Title: "Continue Watching", SectionType: "system", Position: 0, VisibleToProfile: true},
					{ID: "recently_added", Title: "Recently Added", SectionType: "system", Position: 1, VisibleToProfile: true},
				}
			}
			// Also expose profile's personal collections as sections
			for idx, col := range f.collections[profKey] {
				items = append(items, siloclient.ProfileSectionSetting{
					ID:               "collection:" + col.ID,
					Title:            col.Name,
					SectionType:      "collection",
					Position:         10 + idx,
					VisibleToProfile: true,
				})
			}
			writeJSON(http.StatusOK, map[string]any{"items": items})
			return
		}
		if m == http.MethodPut {
			var body struct {
				Overrides []map[string]any `json:"overrides"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.homePushed[profKey] = body.Overrides
			writeJSON(http.StatusNoContent, nil)
			return
		}
	}

	writeJSON(http.StatusOK, map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
}

func newHHWave3Harness(t *testing.T, fake *hhWave3FakeSilo, now time.Time) (*Service, *store.Store, store.Bin) {
	t.Helper()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.nowFn = func() time.Time { return now }
	st, _, err := svc.deps()
	if err != nil {
		t.Fatalf("deps: %v", err)
	}
	bin, err := st.CreateBin(store.Bin{
		Name:                   "Family Household",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
		InsightsConfigured:     true,
		HomeLayout: []store.HomeRowConfig{
			{ID: "continue_watching", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 0},
			{ID: "recently_added", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true, Position: 1},
		},
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	return svc, st, bin
}

// ============================================================================
// HH-05: Stage Mapping, Follow Subscriptions, Cross-Bin Isolation & Ready Alerts
// ============================================================================

func TestHH05_StageMappingHonestTruth(t *testing.T) {
	yr := 2025
	catMovie := &siloclient.CatalogItem{ContentID: "movie:603", Title: "The Matrix", Type: "movie", Year: 2025, ContentRating: "R"}

	// 1. Direct approval pending
	p := MapRequestProgressStage(siloclient.MediaRequest{ID: "r1", Title: "The Matrix", Status: "pending"}, store.RequestModerationModeDirect, nil, nil, false, false)
	if p.Stage != RequestStageWaitingFamilyApproval || p.Playable || p.PlayableURL != "" {
		t.Fatalf("direct pending got %+v", p)
	}

	// 2. Two-stage preapproved -> waiting_server_approval
	rcpt := &store.DecisionReceipt{Decision: store.ReceiptDecisionPreapproved}
	p = MapRequestProgressStage(siloclient.MediaRequest{ID: "r1", Title: "The Matrix", Status: "pending"}, store.RequestModerationModeTwoStage, rcpt, nil, false, false)
	if p.Stage != RequestStageWaitingServerApproval || p.Playable {
		t.Fatalf("two-stage preapproved got %+v", p)
	}

	// 3. Approved / processing MUST NEVER equate to Ready!
	for _, st := range []string{"approved", "processing", "downloading", "queued"} {
		p = MapRequestProgressStage(siloclient.MediaRequest{ID: "r2", Title: "The Matrix", Status: st}, store.RequestModerationModeDirect, nil, catMovie, true, true)
		if p.Stage != RequestStageGettingTitle || p.Playable || p.PlayableURL != "" {
			t.Fatalf("status=%q must map to getting_title & non-playable, got %+v", st, p)
		}
	}

	// 4. Partial series availability (accessible vs blocked child profile)
	catSeries := &siloclient.CatalogItem{ContentID: "series:100", Title: "Space Tales", Type: "series", ContentRating: "PG-13"}
	p = MapRequestProgressStage(siloclient.MediaRequest{ID: "r3", Title: "Space Tales", MediaType: "series", Status: "partially_available"}, store.RequestModerationModeDirect, nil, catSeries, true, true)
	if p.Stage != RequestStagePartiallyAvailable || !p.Playable || p.PlayableURL == "" {
		t.Fatalf("accessible partial series got %+v", p)
	}
	pBlocked := MapRequestProgressStage(siloclient.MediaRequest{ID: "r3", Title: "Space Tales", MediaType: "series", Status: "partially_available"}, store.RequestModerationModeDirect, nil, nil, true, false)
	if pBlocked.Playable || pBlocked.PlayableURL != "" || pBlocked.Stage == RequestStageReady || pBlocked.Stage == RequestStagePartiallyAvailable {
		t.Fatalf("blocked partial series must NOT be playable, got %+v", pBlocked)
	}

	// 5. Ready (verified accessible vs rating-blocked child profile)
	pReady := MapRequestProgressStage(siloclient.MediaRequest{ID: "r4", Title: "The Matrix", Year: &yr, Status: "available"}, store.RequestModerationModeDirect, nil, catMovie, true, true)
	if pReady.Stage != RequestStageReady || !pReady.Playable || !strings.HasPrefix(pReady.PlayableURL, "/media/") {
		t.Fatalf("verified ready got %+v", pReady)
	}
	pChildBlocked := MapRequestProgressStage(siloclient.MediaRequest{ID: "r4", Title: "The Matrix", Year: &yr, Status: "available"}, store.RequestModerationModeDirect, nil, nil, true, false)
	if pChildBlocked.Stage == RequestStageReady || pChildBlocked.Playable || pChildBlocked.PlayableURL != "" {
		t.Fatalf("rating-blocked profile MUST NOT see ready/playable, got %+v", pChildBlocked)
	}

	// 6. Declined / Failed / Cancelled / Unknown -> status_unavailable
	pDec := MapRequestProgressStage(siloclient.MediaRequest{ID: "r5", Status: "declined", OutcomeReason: "Too scary"}, store.RequestModerationModeDirect, nil, nil, false, false)
	if pDec.Stage != RequestStageDeclined || pDec.NextAction == "" {
		t.Fatalf("declined got %+v", pDec)
	}
	pFail := MapRequestProgressStage(siloclient.MediaRequest{ID: "r6", Status: "failed"}, store.RequestModerationModeDirect, nil, nil, false, false)
	if pFail.Stage != RequestStageFailed || pFail.NextAction == "" {
		t.Fatalf("failed got %+v", pFail)
	}
	pCan := MapRequestProgressStage(siloclient.MediaRequest{ID: "r7", Status: "cancelled"}, store.RequestModerationModeDirect, nil, nil, false, false)
	if pCan.Stage != RequestStageCancelled || pCan.NextAction == "" {
		t.Fatalf("cancelled got %+v", pCan)
	}
	pUnk := MapRequestProgressStage(siloclient.MediaRequest{ID: "r8", Status: "mystery_telemetry"}, store.RequestModerationModeDirect, nil, nil, false, false)
	if pUnk.Stage != RequestStageStatusUnavailable || pUnk.Playable {
		t.Fatalf("unknown telemetry must map to status_unavailable, got %+v", pUnk)
	}
}

func TestHH05_FollowUnfollowCrossBinAndReadyNotificationDedupe(t *testing.T) {
	now := time.Date(2026, 7, 1, 18, 0, 0, 0, time.UTC)
	fake := newHHWave3FakeSilo()
	yr := 2026
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-pg", RequestedByUserID: "2", RequestedByProfileID: "p-sarah", Title: "Space Penguins", MediaType: "movie", TMDBID: 1001, Year: &yr, Status: "approved", CreatedAt: "2026-07-01T15:00:00Z"},
		{ID: "req-r", RequestedByUserID: "2", RequestedByProfileID: "p-sarah", Title: "Midnight Horror", MediaType: "movie", TMDBID: 1002, Year: &yr, Status: "available", CreatedAt: "2026-07-01T16:00:00Z"},
		{ID: "req-other-bin", RequestedByUserID: "4", RequestedByProfileID: "p-outsider", Title: "Outsider Film", MediaType: "movie", TMDBID: 9999, Year: &yr, Status: "approved", CreatedAt: "2026-07-01T17:00:00Z"},
	}
	fake.mediaDetails["movie/1001"] = siloclient.RequestMediaDetail{MediaType: "movie", TMDBID: 1001, Title: "Space Penguins", ContentRating: "PG"}
	fake.mediaDetails["movie/1002"] = siloclient.RequestMediaDetail{MediaType: "movie", TMDBID: 1002, Title: "Midnight Horror", ContentRating: "R"}
	// Sarah & Alex see both titles; Emma (PG child) only sees Space Penguins (not Midnight Horror!)
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "movie:1001", Title: "Space Penguins", Type: "movie", Year: 2026, ContentRating: "PG"},
		{ContentID: "movie:1002", Title: "Midnight Horror", Type: "movie", Year: 2026, ContentRating: "R"},
	}
	fake.catalogByProf["3:p-alex"] = []siloclient.CatalogItem{
		{ContentID: "movie:1001", Title: "Space Penguins", Type: "movie", Year: 2026, ContentRating: "PG"},
		{ContentID: "movie:1002", Title: "Midnight Horror", Type: "movie", Year: 2026, ContentRating: "R"},
	}
	fake.catalogByProf["2:p-emma"] = []siloclient.CatalogItem{
		{ContentID: "movie:1001", Title: "Space Penguins", Type: "movie", Year: 2026, ContentRating: "PG"},
		// Even if upstream mistakenly included Midnight Horror, our rating guard blocks R for Emma!
		{ContentID: "movie:1002", Title: "Midnight Horror", Type: "movie", Year: 2026, ContentRating: "R"},
	}

	svc, st, bin := newHHWave3Harness(t, fake, now)
	ctx := context.Background()

	alexViewer := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfileName: "Alex", ProfilePrimary: true}
	emmaViewer := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfileName: "Emma", ProfilePrimary: false}

	// Alex sees household active requests from THIS Bin ONLY (never Outsider Film!)
	alexView, err := svc.GetMyBinRequests(ctx, alexViewer)
	if err != nil {
		t.Fatalf("GetMyBinRequests(alex): %v", err)
	}
	for _, it := range append(alexView.MyRequests, alexView.HouseholdActive...) {
		if it.RequestID == "req-other-bin" {
			t.Fatal("cross-Bin request leaked into Alex's MyBinRequests!")
		}
	}
	if len(alexView.HouseholdActive) != 2 {
		t.Fatalf("expected 2 household active requests for Alex, got %d", len(alexView.HouseholdActive))
	}

	// Emma (PG child) MUST NOT see R-rated Midnight Horror in household active discovery!
	emmaView, err := svc.GetMyBinRequests(ctx, emmaViewer)
	if err != nil {
		t.Fatalf("GetMyBinRequests(emma): %v", err)
	}
	for _, it := range emmaView.HouseholdActive {
		if it.RequestID == "req-r" {
			t.Fatal("R-rated household request leaked into PG child profile's discovery list!")
		}
	}

	// Cross-Bin follow rejected 404
	if _, err := svc.FollowMyBinRequest(ctx, alexViewer, FollowRequestInput{RequestID: "req-other-bin"}); err == nil {
		t.Fatal("expected cross-Bin follow to fail")
	}

	// Child profile blocked from following R-rated household request (403)
	if _, err := svc.FollowMyBinRequest(ctx, emmaViewer, FollowRequestInput{RequestID: "req-r"}); err == nil {
		t.Fatal("expected PG child profile to be forbidden from following R-rated request")
	}

	// Idempotent follow for Alex & Emma on Space Penguins (currently approved / getting_title)
	subAlex1, err := svc.FollowMyBinRequest(ctx, alexViewer, FollowRequestInput{RequestID: "req-pg"})
	if err != nil {
		t.Fatalf("Follow(alex #1): %v", err)
	}
	subAlex2, err := svc.FollowMyBinRequest(ctx, alexViewer, FollowRequestInput{RequestID: "req-pg"})
	if err != nil || subAlex2.ID != subAlex1.ID {
		t.Fatalf("Follow must be idempotent: #1=%s #2=%s err=%v", subAlex1.ID, subAlex2.ID, err)
	}
	subEmma, err := svc.FollowMyBinRequest(ctx, emmaViewer, FollowRequestInput{RequestID: "req-pg"})
	if err != nil {
		t.Fatalf("Follow(emma): %v", err)
	}

	// Also test blocked rating readiness: manually subscribe Emma to req-r -> reconciliation MUST NOT notify ready!
	_, _ = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.RequestSubscriptions = append(p.RequestSubscriptions, store.RequestSubscription{
			ID: "rsub_blocked_r", RequestID: "req-r", CanonicalMediaKey: "movie:1002", MediaType: "movie", Title: "Midnight Horror",
			UserID: 2, ProfileID: "p-emma", ProfileName: "Emma", CreatedAt: now,
		})
		return nil
	})

	// While req-pg is still "approved", reconciliation MUST emit 0 ready notifications!
	sentBefore := svc.ReconcileRequestReadiness(ctx)
	if sentBefore != 0 {
		t.Fatalf("expected 0 ready notifications while still approved (and blocked R), got %d", sentBefore)
	}

	// Transition req-pg to "available" -> reconciliation verifies playability & sends EXACTLY ONE per eligible sub!
	fake.mu.Lock()
	fake.requests[0].Status = "available"
	fake.mu.Unlock()
	fake.catalogCalls.Store(0)

	sent1 := svc.ReconcileRequestReadiness(ctx)
	if sent1 != 2 {
		t.Fatalf("expected 2 ready notifications (Alex + Emma), got %d", sent1)
	}
	if calls := fake.catalogCalls.Load(); calls > 3 {
		t.Fatalf("expected bounded batched catalog lookups (<=3), got %d", calls)
	}

	// Second reconciliation tick MUST emit 0 duplicate notifications!
	sent2 := svc.ReconcileRequestReadiness(ctx)
	if sent2 != 0 {
		t.Fatalf("expected 0 duplicate ready notifications on second tick, got %d", sent2)
	}

	// Verify Alex received notification with exact dedupe key "req-ready:" + subAlex1.ID
	feedAlex, err := svc.ListMyNotifications(ctx, alexViewer, bin.ID, false)
	if err != nil {
		t.Fatalf("ListMyNotifications: %v", err)
	}
	foundReady := 0
	for _, n := range feedAlex.Items {
		if n.DedupeKey == "req-ready:"+subAlex1.ID {
			foundReady++
		}
	}
	if foundReady != 1 {
		t.Fatalf("expected exactly 1 deduplicated ready notification for Alex, got %d", foundReady)
	}

	// Unfollow authorization: Alex cannot unfollow Emma's subscription!
	if err := svc.UnfollowMyBinRequest(ctx, alexViewer, subEmma.ID); err == nil {
		t.Fatal("expected Alex to be forbidden from unfollowing Emma's subscription")
	}
	if err := svc.UnfollowMyBinRequest(ctx, alexViewer, subAlex1.ID); err != nil {
		t.Fatalf("Unfollow(alex): %v", err)
	}
}

// ============================================================================
// HH-06: Member-Safe My Devices & Active-Playback View
// ============================================================================

func TestHH06_MemberDevicesPrimarySecondaryIsolationAndActions(t *testing.T) {
	now := time.Date(2026, 7, 1, 18, 0, 0, 0, time.UTC)
	fake := newHHWave3FakeSilo()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-sarah", UserID: "2", Username: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah", MediaTitle: "Adult Drama", DeviceID: "appletv-lr", ClientName: "Apple TV", DevicePlatform: "tvOS", ClientIP: "203.0.113.11", StartedAt: "2026-07-01T17:50:00Z"},
		{SessionID: "sess-emma", UserID: "2", Username: "sarah", ProfileID: "p-emma", ProfileName: "Emma", MediaTitle: "Space Penguins", DeviceID: "ipad-emma", ClientName: "Silo iOS", DevicePlatform: "iPadOS", ClientIP: "203.0.113.12", StartedAt: "2026-07-01T17:55:00Z"},
		{SessionID: "sess-leo", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo", MediaTitle: "Dino Squad", DeviceID: "ipad-leo", ClientName: "Silo iOS", DevicePlatform: "iPadOS", ClientIP: "203.0.113.13", StartedAt: "2026-07-01T17:56:00Z"},
		{SessionID: "sess-alex", UserID: "3", Username: "alex", ProfileID: "p-alex", ProfileName: "Alex", MediaTitle: "Sci-Fi Epic", DeviceID: "alex-tv", ClientName: "Shield", DevicePlatform: "Android TV", ClientIP: "203.0.113.55", StartedAt: "2026-07-01T17:40:00Z"},
	}

	svc, st, bin := newHHWave3Harness(t, fake, now)
	ctx := context.Background()

	// Seed known devices with nicknames & IP addresses (must NEVER leak IPs!)
	sarahDevKey := BuildDeviceKey(2, "appletv-lr", "Apple TV", "tvOS")
	alexDevKey := BuildDeviceKey(3, "alex-tv", "Shield", "Android TV")
	_, _ = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.KnownDevices = map[string]store.BinDeviceRecord{
			sarahDevKey: {Key: sarahDevKey, UserID: 2, Username: "sarah", DeviceID: "appletv-lr", RawName: "Apple TV (tvOS)", Nickname: "Living Room TV", Category: store.DeviceCategoryTV, LastIP: "203.0.113.11", KnownIPs: []string{"203.0.113.11"}, LastSeenAt: now},
			alexDevKey:  {Key: alexDevKey, UserID: 3, Username: "alex", DeviceID: "alex-tv", RawName: "Shield (Android TV)", Nickname: "Alex Den TV", Category: store.DeviceCategoryTV, LastIP: "203.0.113.55", KnownIPs: []string{"203.0.113.55"}, LastSeenAt: now},
		}
		return nil
	})

	sarahPrimary := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah", ProfilePrimary: true}
	emmaChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfileName: "Emma", ProfilePrimary: false}

	// 1. Secondary profile (Emma): sees ONLY her own playback, ZERO login sessions, ZERO saved account devices!
	emmaView, err := svc.GetMyBinDevices(ctx, emmaChild, 25, 0)
	if err != nil {
		t.Fatalf("GetMyBinDevices(emma): %v", err)
	}
	if len(emmaView.ActivePlayback) != 1 || emmaView.ActivePlayback[0].SessionID != "sess-emma" {
		t.Fatalf("Emma should see ONLY sess-emma, got %+v", emmaView.ActivePlayback)
	}
	if len(emmaView.LoginSessions) != 0 || emmaView.Capabilities.CanSignOutDevices {
		t.Fatalf("secondary profile must NOT see or revoke login sessions, got %+v", emmaView)
	}
	if len(emmaView.KnownDevices) != 0 {
		t.Fatalf("secondary profile should not see shared account device list, got %+v", emmaView.KnownDevices)
	}

	// 2. Emma CANNOT stop Leo's sibling stream or Alex's stream (403!), nor sign out login sessions (403!)
	var svcErr *Error
	if _, err := svc.StopMyPlaybackSession(ctx, emmaChild, "sess-leo"); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 stopping sibling session, got %v", err)
	}
	if _, err := svc.StopMyPlaybackSession(ctx, emmaChild, "sess-alex"); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 stopping another user's session, got %v", err)
	}
	if _, err := svc.SignOutMyDevice(ctx, emmaChild, MemberSignOutInput{LoginSessionID: "ls-sarah-tv"}); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for secondary profile sign-out, got %v", err)
	}

	// Emma CAN stop her own playback, and repeating it is idempotent 200!
	stopRes1, err := svc.StopMyPlaybackSession(ctx, emmaChild, "sess-emma")
	if err != nil || !stopRes1.Stopped {
		t.Fatalf("Emma stop own playback failed: %+v err=%v", stopRes1, err)
	}
	stopRes2, err := svc.StopMyPlaybackSession(ctx, emmaChild, "sess-emma")
	if err != nil || !stopRes2.AlreadyEnded {
		t.Fatalf("repeat stop should be idempotent already_ended=true: %+v err=%v", stopRes2, err)
	}

	// 3. Primary profile (Sarah): pagination + ZERO IP leaks in JSON!
	page1, err := svc.GetMyBinDevices(ctx, sarahPrimary, 2, 0)
	if err != nil {
		t.Fatalf("GetMyBinDevices(sarah page1): %v", err)
	}
	if len(page1.LoginSessions) != 2 || !page1.LoginPage.HasMore || page1.LoginPage.Total != 3 {
		t.Fatalf("expected paginated login sessions 2/3 hasMore=true, got %+v", page1.LoginPage)
	}
	rawJSON, _ := json.Marshal(page1)
	if strings.Contains(string(rawJSON), "203.0.113") || strings.Contains(string(rawJSON), "198.51.100") {
		t.Fatalf("My Devices JSON leaked raw IP address! %s", string(rawJSON))
	}

	// 4. Forged login session ID belonging to Alex is rejected 403 without calling upstream revoke!
	if _, err := svc.SignOutMyDevice(ctx, sarahPrimary, MemberSignOutInput{LoginSessionID: "ls-alex-phone"}); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 revoking another user's login session, got %v", err)
	}

	// 5. Sarah signs out her old TV login, and duplicate sign-out is idempotent!
	so1, err := svc.SignOutMyDevice(ctx, sarahPrimary, MemberSignOutInput{LoginSessionID: "ls-sarah-old"})
	if err != nil || so1.RevokedCount != 1 {
		t.Fatalf("SignOutMyDevice failed: %+v err=%v", so1, err)
	}
	so2, err := svc.SignOutMyDevice(ctx, sarahPrimary, MemberSignOutInput{LoginSessionID: "ls-sarah-old"})
	if err != nil || !so2.AlreadySignedOut {
		t.Fatalf("duplicate SignOutMyDevice expected idempotent already_signed_out, got %+v err=%v", so2, err)
	}

	// 6. Forget display name clears ONLY nickname and explicitly does NOT revoke login authentication!
	beforeRevokes := len(fake.revokedLogins)
	forgetRes, err := svc.ForgetMyDeviceNickname(ctx, sarahPrimary, sarahDevKey)
	if err != nil || !forgetRes.NicknameCleared || forgetRes.AuthRevoked {
		t.Fatalf("ForgetMyDeviceNickname unexpected: %+v err=%v", forgetRes, err)
	}
	if len(fake.revokedLogins) != beforeRevokes {
		t.Fatal("ForgetMyDeviceNickname MUST NOT call RevokeUserLoginSession!")
	}
	// Cannot forget another user's device nickname (403)
	if _, err := svc.ForgetMyDeviceNickname(ctx, sarahPrimary, alexDevKey); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 forgetting another user's device nickname, got %v", err)
	}
}

// ============================================================================
// HH-15: Person-Focused Temporary Access Preview, Revert-Failed & Superseded Edits
// ============================================================================

func TestHH15_PassPreviewRevertFailedRetryAndSupersededEdits(t *testing.T) {
	now := time.Date(2026, 7, 1, 18, 0, 0, 0, time.UTC)
	fake := newHHWave3FakeSilo()
	svc, st, bin := newHHWave3Harness(t, fake, now)
	ctx := context.Background()

	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Preview title unlock clearly distinguishes profile scope & Title Permission vs Extra Time
	prev, err := svc.PreviewTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        2,
		ProfileID:     "p-emma",
		Kind:          "title_unlock",
		TitleID:       "movie:martian",
		TitleName:     "The Martian",
		TitleRating:   "PG-13",
		DurationHours: 4,
	})
	if err != nil {
		t.Fatalf("PreviewTimedPass: %v", err)
	}
	if prev.TargetScopeKind != "profile" || !strings.Contains(prev.TargetScopeLabel, "Emma") {
		t.Fatalf("expected profile scope for Emma, got %+v", prev)
	}
	if !strings.Contains(strings.ToLower(prev.SummaryLine), "does not extend gate hours") {
		t.Fatalf("expected preview to distinguish title permission from Gate Hours/watch time, got %q", prev.SummaryLine)
	}

	// 2. Grant title unlock pass, expire it while Silo fails DisallowProfileTitle -> revert_failed truthful!
	created, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        2,
		ProfileID:     "p-emma",
		Kind:          "title_unlock",
		TitleID:       "movie:martian",
		TitleName:     "The Martian",
		TitleRating:   "PG-13",
		DurationHours: 1,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass: %v", err)
	}

	// Advance past expiry and inject upstream failure during sweep
	fake.mu.Lock()
	fake.failDisallowTitle = true
	fake.mu.Unlock()
	svc.nowFn = func() time.Time { return now.Add(2 * time.Hour) }
	_ = svc.SweepExpiredTimedPasses(ctx)

	listed, err := svc.ListBinTimedPasses(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("ListBinTimedPasses: %v", err)
	}
	if len(listed) != 1 || listed[0].EffectiveState != TimedPassEffectiveStateRevertFailed || !listed[0].CanRetryRevert {
		t.Fatalf("expected truthful revert_failed with can_retry_revert=true, got %+v", listed)
	}

	// 3. Upstream recovers -> RetryTimedPassRevert completes rollback cleanly without duplicates!
	fake.mu.Lock()
	fake.failDisallowTitle = false
	fake.mu.Unlock()
	retried, err := svc.RetryTimedPassRevert(ctx, bin.ID, created.ID, sarah)
	if err != nil {
		t.Fatalf("RetryTimedPassRevert: %v", err)
	}
	if retried.EffectiveState != TimedPassEffectiveStateExpired || retried.RevertError != "" || retried.CanRetryRevert {
		t.Fatalf("expected clean expired state after retry-revert, got %+v", retried)
	}

	// 4. Superseded permanent edits preserved & reported accurately on policy_boost!
	svc.nowFn = func() time.Time { return now.Add(3 * time.Hour) }
	dlTrue := true
	streams := 3
	boost, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        5, // kidacct
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{
			DownloadAllowed: &dlTrue,
			MaxStreams:      &streams,
		},
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass(policy_boost): %v", err)
	}
	// Simulate permanent edit to max_streams directly in Silo while pass is active (supersedes max_streams!)
	fake.mu.Lock()
	u5 := fake.users[5]
	permStreams := 1
	u5.MaxStreams = &permStreams
	u5.EffectivePolicy.MaxStreams = 1
	fake.users[5] = u5
	fake.mu.Unlock()

	revoked, err := svc.RevokeBinTimedPass(ctx, bin.ID, boost.ID, sarah)
	if err != nil {
		t.Fatalf("RevokeBinTimedPass: %v", err)
	}
	if !revoked.HasSupersededEdits || !strings.Contains(strings.ToLower(revoked.SupersededSummary), "stream") {
		t.Fatalf("expected superseded permanent edit to be reported accurately, got %+v", revoked)
	}
	if got := *fake.users[5].MaxStreams; got != 1 {
		t.Fatalf("permanent edit max_streams=1 should be preserved, got %d", got)
	}
	_ = st
}

// ============================================================================
// HH-16: Connected Family Shelves & Permission-Filtered Home Screen Preview
// ============================================================================

func TestHH16_FamilyShelvesPreviewSyncPinPartialFailureAndBatching(t *testing.T) {
	now := time.Date(2026, 7, 1, 18, 0, 0, 0, time.UTC)
	fake := newHHWave3FakeSilo()

	// Seed Sarah's source collection "Family Movie Picks" with 2 PG movies + 1 PG-13 movie
	fake.collections["2:p-sarah"] = []siloclient.PersonalCollection{
		{ID: "src-col-1", ProfileID: "p-sarah", CreatorProfileID: "p-sarah", Name: "Family Movie Picks", Description: "Weekend picks", CollectionType: "manual", ItemCount: 3},
	}
	fake.collectionItems["src-col-1"] = []siloclient.ProfileCollectionItem{
		{ID: "m-pg-1", Title: "Space Penguins"},
		{ID: "m-pg-2", Title: "Robot Dog"},
		{ID: "m-pg13-1", Title: "The Martian"},
	}
	// Seed Alex's UNRELATED personal collection with the EXACT SAME NAME ("Family Movie Picks")
	// to verify regression: personal collections are NEVER clobbered!
	fake.collections["3:p-alex"] = []siloclient.PersonalCollection{
		{ID: "alex-personal-same-name", ProfileID: "p-alex", CreatorProfileID: "p-alex", Name: "Family Movie Picks", Description: "My personal list", CollectionType: "manual"},
	}

	// Catalog visibility per profile
	all3 := []siloclient.CatalogItem{
		{ContentID: "m-pg-1", Title: "Space Penguins", Type: "movie", ContentRating: "PG"},
		{ContentID: "m-pg-2", Title: "Robot Dog", Type: "movie", ContentRating: "PG"},
		{ContentID: "m-pg13-1", Title: "The Martian", Type: "movie", ContentRating: "PG-13"},
	}
	pgOnly := []siloclient.CatalogItem{
		{ContentID: "m-pg-1", Title: "Space Penguins", Type: "movie", ContentRating: "PG"},
		{ContentID: "m-pg-2", Title: "Robot Dog", Type: "movie", ContentRating: "PG"},
	}
	fake.catalogByProf["2:p-sarah"] = all3
	fake.catalogByProf["3:p-alex"] = all3
	fake.catalogByProf["2:p-emma"] = pgOnly
	fake.catalogByProf["2:p-leo"] = pgOnly
	fake.catalogByProf["5:p-kid"] = pgOnly

	svc, _, bin := newHHWave3Harness(t, fake, now)
	ctx := context.Background()

	sarahManager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}

	// 1. Helper gets 403 on ShareFamilyShelf (manager/admin only!)
	var svcErr *Error
	if _, err := svc.ShareFamilyShelf(ctx, bin.ID, alexHelper, FamilyShelfShareInput{
		FamilyShelfPreviewInput: FamilyShelfPreviewInput{
			SourceCollectionID: "src-col-1",
			SourceUserID:       2,
			TargetScopeKind:    "bin",
			PinToHome:          true,
		},
	}); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for helper calling ShareFamilyShelf, got %v", err)
	}

	// 2. PreviewFamilyShelf matches child vs adult filtering AND uses bounded upstream calls!
	fake.profileCalls.Store(0)
	fake.catalogCalls.Store(0)
	preview, err := svc.PreviewFamilyShelf(ctx, bin.ID, sarahManager, FamilyShelfPreviewInput{
		SourceCollectionID: "src-col-1",
		TargetScopeKind:    "bin",
		PinToHome:          true,
	})
	if err != nil {
		t.Fatalf("PreviewFamilyShelf: %v", err)
	}
	// Expected recipients: Emma, Leo, Alex, Kiddo (Sarah's source profile skipped) = 4
	if preview.TotalRecipients != 4 {
		t.Fatalf("expected 4 recipients, got %d (%+v)", preview.TotalRecipients, preview.AffectedPeople)
	}
	// Bounded batched profile calls: 3 Bin users (2, 3, 5) -> at most 3 ListUserProfiles calls!
	if pCalls := fake.profileCalls.Load(); pCalls > 3 {
		t.Fatalf("expected batched profile lookups (<=3), got %d", pCalls)
	}
	// Verify PG child (Emma) sees 2 included + 1 skipped ("1 title above PG ceiling"), Alex sees 3 included + 0 skipped!
	var emmaPrev, alexPrev *FamilyShelfRecipientPreview
	for i := range preview.AffectedPeople {
		p := &preview.AffectedPeople[i]
		if p.ProfileID == "p-emma" {
			emmaPrev = p
		}
		if p.ProfileID == "p-alex" {
			alexPrev = p
		}
	}
	if emmaPrev == nil || emmaPrev.IncludedCount != 2 || emmaPrev.SkippedCount != 1 {
		t.Fatalf("Emma preview mismatch: %+v", emmaPrev)
	}
	if len(emmaPrev.SkippedReasons) == 0 || !strings.Contains(emmaPrev.SkippedReasons[0], "PG ceiling") {
		t.Fatalf("expected PG ceiling skipped reason for Emma, got %+v", emmaPrev.SkippedReasons)
	}
	if alexPrev == nil || alexPrev.IncludedCount != 3 || alexPrev.SkippedCount != 0 {
		t.Fatalf("Alex preview mismatch: %+v", alexPrev)
	}

	// 3. Partial failure during ShareFamilyShelf (user 5 fails mirror creation) MUST surface partial_failure=true!
	fake.mu.Lock()
	fake.failMirrorForUser[5] = true
	fake.mu.Unlock()

	shareRes, err := svc.ShareFamilyShelf(ctx, bin.ID, sarahManager, FamilyShelfShareInput{
		ExpectedPreviewVersion: preview.PreviewVersion,
		FamilyShelfPreviewInput: FamilyShelfPreviewInput{
			SourceCollectionID: "src-col-1",
			TargetScopeKind:    "bin",
			PinToHome:          true,
		},
	})
	if err != nil {
		t.Fatalf("ShareFamilyShelf: %v", err)
	}
	if !shareRes.PartialFailure || shareRes.FailedCount != 1 || shareRes.SyncedCount != 3 || shareRes.RetryCollectionID == "" {
		t.Fatalf("expected truthful partial failure (3 synced, 1 failed), got %+v", shareRes)
	}
	// Verify actual synced counts match preview (Emma=2, Alex=3) AND Alex's personal collection was preserved untouched!
	for _, rec := range shareRes.Recipients {
		if rec.ProfileID == "p-emma" && (rec.SyncedItems != 2 || rec.SkippedItems != 1 || !rec.HomePinned) {
			t.Fatalf("Emma actual sync must match preview & pin to Home: %+v", rec)
		}
		if rec.ProfileID == "p-alex" && (rec.SyncedItems != 3 || rec.SkippedItems != 0 || !rec.HomePinned) {
			t.Fatalf("Alex actual sync must match preview & pin to Home: %+v", rec)
		}
	}
	// Alex's personal collection with identical name must still exist intact (NOT overwritten!)
	fake.mu.Lock()
	alexCols := fake.collections["3:p-alex"]
	fake.mu.Unlock()
	foundPersonal := false
	for _, c := range alexCols {
		if c.ID == "alex-personal-same-name" && c.Description == "My personal list" {
			foundPersonal = true
		}
	}
	if !foundPersonal || len(alexCols) < 2 {
		t.Fatalf("Alex's personal collection with identical name must be preserved alongside owned mirror: %+v", alexCols)
	}
}

// ============================================================================
// HH-17: Operational Household Activity Feed, Correlation, Cursor & Safe Undo
// ============================================================================

func TestHH17_HouseholdActivityFeedCorrelationPaginationUndoAndPrivacy(t *testing.T) {
	now := time.Date(2026, 7, 1, 18, 0, 0, 0, time.UTC)
	fake := newHHWave3FakeSilo()
	svc, st, bin := newHHWave3Harness(t, fake, now)
	ctx := context.Background()

	// Create a second Bin to verify strict cross-Bin isolation & disable Insights on bin1!
	binOther, _ := st.CreateBin(store.Bin{Name: "Other Bin", AccessGroupID: 20, ManagerUserIDs: []int{4}})
	_, _ = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.AllowInsights = false
		p.InsightsConfigured = true
		return nil
	})

	// Seed an Owner Delegated Audit entry & a viewing-device IP alert (MUST NOT appear in Household Activity!)
	_ = svc.recordAudit(st, store.AuditEntry{
		Timestamp: now.Add(-10 * time.Minute), BinID: "owner", ActorUsername: "owner",
		Action: "bin.update", Target: "Owner Secret", Detail: "Owner-only audit",
	})
	_ = svc.recordAudit(st, store.AuditEntry{
		Timestamp: now.Add(-9 * time.Minute), BinID: bin.ID, ActorUsername: "device-monitor",
		Action: "device.new_login", Target: "sarah", Detail: "New device from 203.0.113.99",
	})

	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	outsider := Viewer{UserID: 4, UserName: "outsider", ProfileID: "p-outsider", ProfilePrimary: true}

	// 1. Pause Emma via QuickAction (writes BOTH PersonFreeze AND AuditEntry sharing same OperationID!)
	pauseRes, err := svc.ExecuteHouseholdQuickAction(ctx, bin.ID, sarah, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-emma",
		Action:      "pause",
		Minutes:     60,
		Note:        "Homework time",
		OperationID: "op-pause-emma-1",
	})
	if err != nil {
		t.Fatalf("QuickAction pause: %v", err)
	}
	_ = pauseRes

	// 2. Grant an active TimedPass on kidacct (user 5) so both adults can see & revoke it
	svc.nowFn = func() time.Time { return now.Add(1 * time.Minute) }
	passView, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        5,
		ProfileID:     "p-kid",
		Kind:          "title_unlock",
		TitleID:       "movie:martian",
		TitleName:     "The Martian",
		DurationHours: 4,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass: %v", err)
	}

	// 3. Add a non-reversible destructive member.update audit entry
	svc.nowFn = func() time.Time { return now.Add(2 * time.Minute) }
	_ = svc.recordAudit(st, store.AuditEntry{
		Timestamp: now.Add(2 * time.Minute), BinID: bin.ID, ActorUserID: 2, ActorUsername: "sarah",
		Action: "member.update", Target: "kidacct", Detail: "Updated policy",
	})

	// 4. Activity feed works EVEN when allow_insights=false, leaks ZERO owner audit or IP telemetry,
	//    correlates op-pause-emma-1 & passView into 1 card each, and translates raw member.update!
	feed, err := svc.GetHouseholdActivityFeed(ctx, bin.ID, 25, "", alexHelper)
	if err != nil {
		t.Fatalf("GetHouseholdActivityFeed(insights disabled): %v", err)
	}
	pauseCards := 0
	passCards := 0
	for _, ev := range feed.Events {
		if strings.Contains(ev.Summary, "member.update") || strings.Contains(ev.Summary, "Owner Secret") || strings.Contains(ev.Detail, "203.0.113.99") {
			t.Fatalf("raw audit code, owner audit, or IP leaked in activity feed: %+v", ev)
		}
		if ev.OperationID == "op-pause-emma-1" {
			pauseCards++
			if !ev.CanUndo || ev.UndoAction != "end_freeze" {
				t.Fatalf("active pause event should be undoable via end_freeze: %+v", ev)
			}
		}
		if ev.ID == "pass:"+passView.ID {
			passCards++
			if !ev.CanUndo || ev.UndoAction != "revoke_pass" {
				t.Fatalf("active pass event should be undoable via revoke_pass: %+v", ev)
			}
		}
		if strings.HasPrefix(ev.ID, "aud:") && ev.CanUndo {
			t.Fatalf("non-reversible audit event MUST NEVER have can_undo=true: %+v", ev)
		}
	}
	if pauseCards != 1 || passCards != 1 {
		t.Fatalf("operation-ID correlation failed: expected 1 pause card & 1 pass card, got pause=%d pass=%d", pauseCards, passCards)
	}

	// 5. Cursor pagination yields clean non-overlapping pages
	p1, err := svc.GetHouseholdActivityFeed(ctx, bin.ID, 2, "", sarah)
	if err != nil || len(p1.Events) != 2 || !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("page 1 pagination failed: %+v err=%v", p1, err)
	}
	p2, err := svc.GetHouseholdActivityFeed(ctx, bin.ID, 2, p1.NextCursor, sarah)
	if err != nil || len(p2.Events) == 0 {
		t.Fatalf("page 2 pagination failed: %+v err=%v", p2, err)
	}
	if p1.Events[0].ID == p2.Events[0].ID || p1.Events[1].ID == p2.Events[0].ID {
		t.Fatalf("cursor pagination returned duplicate events across pages: p1=%+v p2=%+v", p1.Events, p2.Events)
	}

	// 6. Safe compensating undo tests:
	// (a) Cross-Bin / unauthorized outsider rejected 403
	var svcErr *Error
	if _, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pfreeze:profile:p-emma", HouseholdActivityUndoInput{}, outsider); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider undo, got %v", err)
	}
	// (b) Cross-Bin pass ID rejected 404
	if _, err := svc.UndoHouseholdActivityEvent(ctx, binOther.ID, "pass:"+passView.ID, HouseholdActivityUndoInput{}, outsider); !errors.As(err, &svcErr) || svcErr.Status != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-Bin pass undo, got %v", err)
	}
	// (c) Non-reversible event rejected 400
	if _, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "aud:some_id", HouseholdActivityUndoInput{}, sarah); !errors.As(err, &svcErr) || svcErr.Status != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-reversible audit event undo, got %v", err)
	}
	// (d) Superseded expected_operation_id rejected 409!
	if _, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pfreeze:profile:p-emma", HouseholdActivityUndoInput{ExpectedOperationID: "op-older-stale"}, sarah); !errors.As(err, &svcErr) || svcErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 for superseded pause undo, got %v", err)
	}
	// (e) Valid end_freeze undo succeeds & duplicate undo is idempotent 200!
	undo1, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pfreeze:profile:p-emma", HouseholdActivityUndoInput{ExpectedOperationID: "op-pause-emma-1"}, alexHelper)
	if err != nil || !undo1.Undone || undo1.AlreadyUndone {
		t.Fatalf("valid end_freeze undo failed: %+v err=%v", undo1, err)
	}
	undoDup, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pfreeze:profile:p-emma", HouseholdActivityUndoInput{ExpectedOperationID: "op-pause-emma-1"}, alexHelper)
	if err != nil || !undoDup.AlreadyUndone {
		t.Fatalf("duplicate undo expected idempotent already_undone=true, got %+v err=%v", undoDup, err)
	}
	// (f) Valid revoke_pass undo succeeds!
	undoPass, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pass:"+passView.ID, HouseholdActivityUndoInput{}, sarah)
	if err != nil || !undoPass.Undone {
		t.Fatalf("valid revoke_pass undo failed: %+v err=%v", undoPass, err)
	}
	// (g) Removed helper loses undo permission immediately (403)!
	_, _ = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.ManagerUserIDs = []int{2}
		delete(p.ManagerRoles, 3)
		return nil
	})
	if _, err := svc.UndoHouseholdActivityEvent(ctx, bin.ID, "pfreeze:profile:p-emma", HouseholdActivityUndoInput{}, alexHelper); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("removed helper must get 403 on undo, got %v", err)
	}
}
