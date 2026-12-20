package service

import (
	"context"
	"encoding/json"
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

type ptFakeSilo struct {
	mu            sync.Mutex
	groups        map[int64]siloclient.AccessGroup
	users         map[int]siloclient.AdminUser
	profiles      map[int][]siloclient.UserProfile
	collections   map[string]siloclient.PersonalCollection // "uid:pid:cid"
	colItems      map[string][]string                      // "uid:pid:cid"
	sections      map[string][]map[string]any              // "uid:pid"
	sectionPushes map[string]int                           // "uid:pid"
	sessions      []siloclient.PlaybackSession
	history       []siloclient.PlaybackHistoryEntry
	requests      []siloclient.MediaRequest
	approvedReqs  []string
	declinedReqs  map[string]string
	nextColID     int
}

func newPTFakeSilo(baseNow time.Time) *ptFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	p10 := "10"
	pg13 := "PG-13"
	age10 := 10
	created := baseNow.Add(-30 * 24 * time.Hour).Format(time.RFC3339)

	return &ptFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Oakwood Bin", GroupMaxStreams: 10, MaxStreams: 4, MaxProfiles: 5, TranscodeAllowed: true, RequestsAllowed: true},
			11: {ID: "11", ParentGroupID: &p10, Name: "Family Kids", GroupMaxStreams: 4, MaxStreams: 2, MaxProfiles: 5, TranscodeAllowed: true, RequestsAllowed: true},
			20: {ID: "20", Name: "Outside Bin", GroupMaxStreams: 4, MaxStreams: 2, MaxProfiles: 3},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true, CreatedAt: created},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 4}},
			3: {ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2}},
			4: {ID: "4", Username: "outsider", Role: "user", Enabled: true, AccessGroupID: &g20, CreatedAt: created, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2}},
			5: {ID: "5", Username: "emma", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: created, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {
				{ID: "p-sarah", Name: "Sarah", IsPrimary: true, IsChild: false},
				{ID: "p-sarah-kid", Name: "Leo", IsPrimary: false, IsChild: true},
				{ID: "p-sarah-teen", Name: "Teen", IsPrimary: false, IsChild: false, MaxContentRating: &pg13},
			},
			3: {
				{ID: "p-david", Name: "David", IsPrimary: true, IsChild: false},
			},
			4: {
				{ID: "p-out", Name: "Outsider", IsPrimary: true, IsChild: false},
			},
			5: {
				{ID: "p-emma", Name: "Emma", IsPrimary: true, IsChild: false},
				{ID: "p-emma-kid", Name: "Junior", IsPrimary: false, IsChild: false, MaxAdvisoryAge: &age10},
			},
		},
		collections:   map[string]siloclient.PersonalCollection{},
		colItems:      map[string][]string{},
		sections:      map[string][]map[string]any{},
		sectionPushes: map[string]int{},
		declinedReqs:  map[string]string{},
		nextColID:     1,
	}
}

func (f *ptFakeSilo) handler() http.Handler {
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
			case len(parts) == 1 && r.Method == http.MethodDelete:
				delete(f.users, uid)
				delete(f.profiles, uid)
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			case len(parts) == 3 && parts[1] == "profiles" && r.Method == http.MethodDelete:
				pid := parts[2]
				kept := make([]siloclient.UserProfile, 0, len(f.profiles[uid]))
				for _, prof := range f.profiles[uid] {
					if prof.ID != pid {
						kept = append(kept, prof)
					}
				}
				f.profiles[uid] = kept
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodGet:
				pid := parts[2]
				userPrefix := strconv.Itoa(uid) + ":"
				out := []siloclient.PersonalCollection{}
				for k, c := range f.collections {
					if !strings.HasPrefix(k, userPrefix) {
						continue
					}
					if strings.HasPrefix(k, userPrefix+pid+":") || c.IsShared {
						c.ItemCount = len(f.colItems[k])
						out = append(out, c)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": out})
			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodPost:
				pid := parts[2]
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.nextColID++
				cid := "c-" + strconv.Itoa(f.nextColID)
				name, _ := body["name"].(string)
				desc, _ := body["description"].(string)
				isShared, _ := body["is_shared"].(bool)
				c := siloclient.PersonalCollection{
					ID:               cid,
					ProfileID:        pid,
					CreatorProfileID: pid,
					Name:             name,
					Description:      desc,
					CollectionType:   "manual",
					IsShared:         isShared,
				}
				f.collections[strconv.Itoa(uid)+":"+pid+":"+cid] = c
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodGet:
				pid := parts[2]
				cid := parts[4]
				key := strconv.Itoa(uid) + ":" + pid + ":" + cid
				c, ok := f.collections[key]
				if !ok {
					// Check account-wide is_shared collections created by another profile on the same user.
					userPrefix := strconv.Itoa(uid) + ":"
					for k, candidate := range f.collections {
						if strings.HasPrefix(k, userPrefix) && candidate.ID == cid && candidate.IsShared {
							c = candidate
							key = k
							ok = true
							break
						}
					}
				}
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				c.ItemCount = len(f.colItems[key])
				w.Header().Set("ETag", `"etag-c"`)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodPatch:
				pid := parts[2]
				cid := parts[4]
				key := strconv.Itoa(uid) + ":" + pid + ":" + cid
				c, ok := f.collections[key]
				if !ok {
					userPrefix := strconv.Itoa(uid) + ":"
					for k, candidate := range f.collections {
						if strings.HasPrefix(k, userPrefix) && candidate.ID == cid && candidate.IsShared {
							w.WriteHeader(http.StatusForbidden)
							_, _ = w.Write([]byte(`{"detail":"Only the creator can edit this collection"}`))
							return
						}
					}
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if c.CreatorProfileID != "" && c.CreatorProfileID != pid {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"detail":"Only the creator can edit this collection"}`))
					return
				}
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if name, ok := body["name"].(string); ok {
					c.Name = name
				}
				if desc, ok := body["description"].(string); ok {
					c.Description = desc
				}
				if isShared, ok := body["is_shared"].(bool); ok {
					c.IsShared = isShared
				}
				f.collections[key] = c
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodDelete:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				delete(f.collections, key)
				delete(f.colItems, key)
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 6 && parts[3] == "collections" && parts[5] == "items" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				items := make([]map[string]any, 0, len(f.colItems[key]))
				for _, id := range f.colItems[key] {
					items = append(items, map[string]any{"media_item_id": id})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			case len(parts) == 7 && parts[3] == "collections" && parts[5] == "items" && parts[6] == "batch" && r.Method == http.MethodPut:
				pid := parts[2]
				cid := parts[4]
				key := strconv.Itoa(uid) + ":" + pid + ":" + cid
				c, ok := f.collections[key]
				if !ok {
					userPrefix := strconv.Itoa(uid) + ":"
					for k, candidate := range f.collections {
						if strings.HasPrefix(k, userPrefix) && candidate.ID == cid && candidate.IsShared {
							w.WriteHeader(http.StatusForbidden)
							_, _ = w.Write([]byte(`{"detail":"Only the creator can edit this collection"}`))
							return
						}
					}
				} else if c.CreatorProfileID != "" && c.CreatorProfileID != pid {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"detail":"Only the creator can edit this collection"}`))
					return
				}
				var body struct {
					ItemIDs []string `json:"item_ids"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.colItems[key] = append(f.colItems[key], body.ItemIDs...)
				_ = json.NewEncoder(w).Encode(map[string]any{"added": body.ItemIDs, "already_present": []string{}, "skipped": []any{}})
			case len(parts) == 7 && parts[3] == "collections" && parts[5] == "items" && r.Method == http.MethodDelete:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				targetItem := parts[6]
				kept := make([]string, 0, len(f.colItems[key]))
				for _, id := range f.colItems[key] {
					if id != targetItem {
						kept = append(kept, id)
					}
				}
				f.colItems[key] = kept
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 5 && parts[3] == "sections" && parts[4] == "settings" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
					{"id": "sec-cw", "section_type": "continue_watching", "title": "Continue Watching", "position": 0},
					{"id": "sec-ra", "section_type": "recently_added", "title": "Recently Added", "position": 1},
					{"id": "sec-tr", "section_type": "trending", "title": "Trending", "position": 2},
				}})
			case len(parts) == 4 && parts[3] == "sections" && r.Method == http.MethodPut:
				var body struct {
					Overrides []map[string]any `json:"overrides"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				secKey := strconv.Itoa(uid) + ":" + parts[2]
				f.sections[secKey] = body.Overrides
				f.sectionPushes[secKey]++
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sessions})

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.history, "page": map[string]any{"has_more": false}})

		case r.Method == http.MethodGet && p == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.requests})

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/approve"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/approve")
			f.approvedReqs = append(f.approvedReqs, id)
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/decline"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/decline")
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.declinedReqs[id] = body.Reason
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && p == "/api/v2/admin/invitations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && p == "/api/v2/admin/invite-codes":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func setupPTService(t *testing.T, baseNow time.Time) (*Service, *ptFakeSilo, store.Bin) {
	t.Helper()
	fake := newPTFakeSilo(baseNow)
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.nowFn = func() time.Time { return baseNow }

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            10,
		BudgetMode:             store.BudgetModeOversubscribed,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	return svc, fake, bin
}

func TestHomeLayoutProfileTargetingPrecedenceAndPush(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin := setupPTService(t, now)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. ListBinMemberProfiles returns all Bin members' profiles (6 total, excluding outside user 4).
	opts, err := svc.ListBinMemberProfiles(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("ListBinMemberProfiles: %v", err)
	}
	if len(opts) != 6 {
		t.Fatalf("expected 6 Bin member profiles, got %d: %+v", len(opts), opts)
	}
	keys := make([]string, 0, len(opts))
	for _, o := range opts {
		keys = append(keys, o.Key)
		if o.UserID == 4 {
			t.Fatalf("outside-Bin user leaked into ListBinMemberProfiles: %+v", o)
		}
	}
	for _, wantKey := range []string{"2:p-sarah", "2:p-sarah-kid", "2:p-sarah-teen", "3:p-david", "5:p-emma", "5:p-emma-kid"} {
		if !slices.Contains(keys, wantKey) {
			t.Fatalf("missing profile key %q in %v", wantKey, keys)
		}
	}

	// 2. Validation: invalid profile_scope returns 400; missing/unknown target_profile_id returns 400; outside user returns 403.
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		ProfileScope: "bogus",
		Rows:         []store.HomeRowConfig{{ID: "cw", Title: "CW", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:    "profile",
		TargetUserID: 2,
		Rows:         []store.HomeRowConfig{{ID: "cw", Title: "CW", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:       "profile",
		TargetUserID:    2,
		TargetProfileID: "p-does-not-exist",
		Rows:            []store.HomeRowConfig{{ID: "cw", Title: "CW", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:       "profile",
		TargetUserID:    4,
		TargetProfileID: "p-out",
		Rows:            []store.HomeRowConfig{{ID: "cw", Title: "CW", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusForbidden)

	// 3. Save Bin Default with profile_scope="child" -> PushHomeLayout hits ONLY child/maturity-capped profiles (Leo, Teen, Junior)!
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply:    true,
		ApplyMode:    store.HomeApplyModeOnce,
		ProfileScope: store.HomeProfileScopeChild,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout child: %v", err)
	}
	resChild, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	if err != nil || resChild.Applied != 3 || resChild.Failed != 0 {
		t.Fatalf("PushHomeLayout(child) = %+v err=%v, want Applied=3", resChild, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["2:p-sarah-kid"] != 1 || fake.sectionPushes["2:p-sarah-teen"] != 1 || fake.sectionPushes["5:p-emma-kid"] != 1 {
		t.Fatalf("expected child/rated/age-capped profiles pushed, got %+v", fake.sectionPushes)
	}
	if fake.sectionPushes["2:p-sarah"] != 0 || fake.sectionPushes["3:p-david"] != 0 || fake.sectionPushes["5:p-emma"] != 0 {
		t.Fatalf("expected adult profiles NOT pushed for child scope, got %+v", fake.sectionPushes)
	}
	fake.sections = map[string][]map[string]any{}
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()

	// 4. Switch Bin Default to profile_scope="all" (CW only).
	//    Add Sub-Bin 11 override with profile_scope="child" (RA only).
	//    Add Member override for Emma (user 5) with profile_scope="all" (TR only).
	//    Add Profile override for Emma / Junior (5:p-emma-kid) with mode="always" (CW + RA).
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply:    true,
		ApplyMode:    store.HomeApplyModeOnce,
		ProfileScope: store.HomeProfileScopeAll,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout all: %v", err)
	}
	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:    "sub_group",
		TargetGroupID: 11,
		ProfileScope: store.HomeProfileScopeChild,
		ApplyMode:    store.HomeApplyModeOnce,
		Rows: []store.HomeRowConfig{
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("UpsertScopedHomeLayout sub_group: %v", err)
	}
	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:    "user",
		TargetUserID: 5,
		ProfileScope: store.HomeProfileScopeAll,
		ApplyMode:    store.HomeApplyModeOnce,
		Rows: []store.HomeRowConfig{
			{ID: "tr", Title: "Trending", Kind: "system", SectionID: "trending", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("UpsertScopedHomeLayout user: %v", err)
	}
	view, err := svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:       "profile",
		TargetUserID:    5,
		TargetProfileID: "p-emma-kid",
		ApplyMode:       store.HomeApplyModeAlways,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("UpsertScopedHomeLayout profile: %v", err)
	}
	if view.ProfileScope != store.HomeProfileScopeAll {
		t.Fatalf("HomeLayoutView.ProfileScope = %q, want all", view.ProfileScope)
	}
	var profScope ScopedHomeLayoutView
	for _, sl := range view.ScopedLayouts {
		if sl.ScopeKind == "profile" {
			profScope = sl
		}
	}
	if profScope.TargetLabel != "emma / Junior" || profScope.ProfileScope != "" || profScope.TargetProfileID != "p-emma-kid" {
		t.Fatalf("unexpected profile scoped layout view: %+v", profScope)
	}

	// Re-upserting same profile updates in-place (still 3 total scoped layouts).
	view2, err := svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:       "profile",
		TargetUserID:    5,
		TargetProfileID: "p-emma-kid",
		ApplyMode:       store.HomeApplyModeAlways,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil || len(view2.ScopedLayouts) != 3 {
		t.Fatalf("expected 3 scoped layouts after profile re-upsert, got len=%d err=%v", len(view2.ScopedLayouts), err)
	}

	// 5. Verify MemberHub precedence per acting profile: Profile > Member > Sub-Bin > Bin Default.
	juniorHub, err := svc.GetMemberHub(ctx, Viewer{UserID: 5, UserName: "emma", ProfileID: "p-emma-kid", ProfilePrimary: false})
	if err != nil || juniorHub.HomeLayoutSource != "Profile: Junior" || juniorHub.HomeLayoutApplyMode != store.HomeApplyModeAlways {
		t.Fatalf("junior hub = source:%q mode:%q err=%v", juniorHub.HomeLayoutSource, juniorHub.HomeLayoutApplyMode, err)
	}
	emmaHub, err := svc.GetMemberHub(ctx, Viewer{UserID: 5, UserName: "emma", ProfileID: "p-emma", ProfilePrimary: true})
	if err != nil || emmaHub.HomeLayoutSource != "Personal Override" || emmaHub.HomeLayoutApplyMode != store.HomeApplyModeOnce {
		t.Fatalf("emma hub = source:%q mode:%q err=%v", emmaHub.HomeLayoutSource, emmaHub.HomeLayoutApplyMode, err)
	}
	leoHub, err := svc.GetMemberHub(ctx, Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah-kid", ProfilePrimary: false})
	if err != nil || leoHub.HomeLayoutSource != "Bin Default" {
		t.Fatalf("leo hub = source:%q err=%v", leoHub.HomeLayoutSource, err)
	}

	// 6. PushHomeLayout pushes all 6 profiles respecting exact precedence!
	pushAll, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	if err != nil || pushAll.Applied != 6 || pushAll.Failed != 0 {
		t.Fatalf("PushHomeLayout(all) = %+v err=%v, want Applied=6", pushAll, err)
	}
	fake.mu.Lock()
	juniorSecs := fake.sections["5:p-emma-kid"]
	emmaSecs := fake.sections["5:p-emma"]
	davidSecs := fake.sections["3:p-david"]
	fake.mu.Unlock()
	// Junior gets Profile Override (2 rows: sec-cw, sec-ra)
	if len(juniorSecs) != 2 || juniorSecs[0]["section_id"] != "sec-cw" || juniorSecs[1]["section_id"] != "sec-ra" {
		t.Fatalf("junior sections = %+v, want [sec-cw, sec-ra]", juniorSecs)
	}
	// Emma primary gets Member Override (1 row: sec-tr)
	if len(emmaSecs) != 1 || emmaSecs[0]["section_id"] != "sec-tr" {
		t.Fatalf("emma sections = %+v, want [sec-tr]", emmaSecs)
	}
	// David gets Bin Default (1 row: sec-cw)
	if len(davidSecs) != 1 || davidSecs[0]["section_id"] != "sec-cw" {
		t.Fatalf("david sections = %+v, want [sec-cw]", davidSecs)
	}

	// 7. ReconcileAll re-applies ONLY Junior (mode="always"), leaving Emma primary (mode="once") untouched!
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()
	rec, err := svc.ReconcileAll(ctx)
	if err != nil || rec.HomeLayoutsApplied != 1 {
		t.Fatalf("ReconcileAll = %+v err=%v, want HomeLayoutsApplied=1", rec, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["5:p-emma-kid"] != 1 || fake.sectionPushes["5:p-emma"] != 0 || fake.sectionPushes["2:p-sarah"] != 0 {
		t.Fatalf("unexpected ReconcileAll pushes: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	// 8. PushScopedHomeLayout on profile scope hits ONLY Junior!
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()
	profPush, err := svc.PushScopedHomeLayout(ctx, bin.ID, profScope.ID, sarah)
	if err != nil || profPush.Applied != 1 {
		t.Fatalf("PushScopedHomeLayout(profile) = %+v err=%v", profPush, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["5:p-emma-kid"] != 1 || fake.sectionPushes["5:p-emma"] != 0 {
		t.Fatalf("PushScopedHomeLayout(profile) hit wrong profiles: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	// 9. ApplyMemberHomeLayout: non-primary Junior applies to Junior ONLY (never mutating Emma primary);
	//    non-primary viewer spoofing primary profile is forbidden (403)!
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()
	applyJunior, err := svc.ApplyMemberHomeLayout(ctx, Viewer{UserID: 5, UserName: "emma", ProfileID: "p-emma-kid", ProfilePrimary: false})
	if err != nil || applyJunior.Applied != 1 {
		t.Fatalf("ApplyMemberHomeLayout(junior) = %+v err=%v", applyJunior, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["5:p-emma-kid"] != 1 || fake.sectionPushes["5:p-emma"] != 0 {
		t.Fatalf("ApplyMemberHomeLayout(junior) mutated wrong profile: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	_, err = svc.ApplyMemberHomeLayout(ctx, Viewer{UserID: 5, UserName: "emma", ProfileID: "p-emma", ProfilePrimary: false})
	assertStatus(t, err, http.StatusForbidden)

	// 10. DeleteMemberProfile cleans up Junior's profile-scoped Home layout and applied tracking!
	if err := svc.DeleteMemberProfile(ctx, bin.ID, 5, "p-emma-kid", sarah); err != nil {
		t.Fatalf("DeleteMemberProfile: %v", err)
	}
	storedBin, err := svc.store.GetBin(bin.ID)
	if err != nil {
		t.Fatalf("GetBin: %v", err)
	}
	if _, exists := storedBin.AppliedHomeProfiles["5:p-emma-kid"]; exists {
		t.Fatal("expected deleted profile removed from AppliedHomeProfiles")
	}
	for _, sl := range storedBin.ScopedHomeLayouts {
		if sl.ScopeKind == "profile" && sl.TargetProfileID == "p-emma-kid" {
			t.Fatalf("expected deleted profile scoped home layout removed, got %+v", sl)
		}
		if _, exists := sl.AppliedProfiles["5:p-emma-kid"]; exists {
			t.Fatalf("expected deleted profile removed from sl.AppliedProfiles, got %+v", sl)
		}
	}
}

func TestSharedCollectionProfileTargetingAndSameAccountSharing(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin := setupPTService(t, now)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Validation checks.
	_, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Bad Mode",
		TargetProfileMode: "invalid",
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Empty Specific",
		TargetProfileMode: store.CollectionProfileModeSpecific,
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Outside Specific",
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"4:p-out"},
	})
	assertStatus(t, err, http.StatusForbidden)

	_, err = svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Missing Profile",
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"2:p-missing"},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// 2. target_profile_mode: "all" mirrors to ALL 6 profiles across Bin members.
	allCol, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Everyone Watchlist",
		ItemIDs:           []string{"movie:1", "movie:2"},
		TargetProfileMode: store.CollectionProfileModeAll,
	})
	if err != nil {
		t.Fatalf("CreateCollection(all): %v", err)
	}
	if len(allCol.Mirrors) != 6 {
		t.Fatalf("expected 6 mirrors for mode=all, got %d: %+v", len(allCol.Mirrors), allCol.Mirrors)
	}

	// 3. target_profile_mode: "child" mirrors ONLY to child / maturity-capped profiles (Leo, Teen, Junior).
	childCol, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Kids Corner",
		ItemIDs:           []string{"movie:paddington"},
		TargetProfileMode: store.CollectionProfileModeChild,
	})
	if err != nil {
		t.Fatalf("CreateCollection(child): %v", err)
	}
	if len(childCol.Mirrors) != 3 {
		t.Fatalf("expected 3 child/capped mirrors, got %d: %+v", len(childCol.Mirrors), childCol.Mirrors)
	}
	for _, wantKey := range []string{"2:p-sarah-kid", "2:p-sarah-teen", "5:p-emma-kid"} {
		if m, ok := childCol.Mirrors[wantKey]; !ok || m.SyncedItems != 1 {
			t.Fatalf("missing or unsynced child mirror %q: %+v", wantKey, childCol.Mirrors)
		}
	}

	// 4. target_profile_mode: "specific" mirrors ONLY selected keys (even with empty TargetSubGroupIDs) & dedupes keys.
	specCol, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Special Picks",
		ItemIDs:           []string{"movie:totoro"},
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"2:p-sarah-kid", "2:p-sarah-kid", "5:p-emma-kid"},
	})
	if err != nil {
		t.Fatalf("CreateCollection(specific): %v", err)
	}
	if len(specCol.TargetProfileKeys) != 2 || len(specCol.Mirrors) != 2 {
		t.Fatalf("expected 2 deduped keys and 2 mirrors, got keys=%v mirrors=%+v", specCol.TargetProfileKeys, specCol.Mirrors)
	}
	if _, hasDavid := specCol.Mirrors["3:p-david"]; hasDavid {
		t.Fatalf("unexpected mirror for david in specific mode: %+v", specCol.Mirrors)
	}

	// 5. Same-account native sharing: Sarah shares her primary profile's account-shared
	//    collection (is_shared: true, creator_profile_id: "p-sarah") directly to sarah / Leo!
	//    Silo returns src-family in Leo's collection list as read-only; Bins MUST NOT adopt
	//    src-family and MUST create a profile-private mirror (is_shared: false) owned by Leo.
	fake.mu.Lock()
	fake.collections["2:p-sarah:src-family"] = siloclient.PersonalCollection{
		ID:               "src-family",
		ProfileID:        "p-sarah",
		CreatorProfileID: "p-sarah",
		Name:             "Weekend Cartoons",
		Description:      "Curated by Mom",
		CollectionType:   "manual",
		IsShared:         true,
	}
	fake.colItems["2:p-sarah:src-family"] = []string{"movie:bluey", "movie:wall-e"}
	fake.mu.Unlock()

	shared, err := svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{
		SourceUserID:       2,
		SourceProfileID:    "p-sarah",
		SourceCollectionID: "src-family",
		Enabled:            true,
		TargetProfileMode:  store.CollectionProfileModeSpecific,
		TargetProfileKeys:  []string{"2:p-sarah-kid"},
		PinToHome:          true,
	})
	if err != nil {
		t.Fatalf("ToggleSourceCollectionShare same-account: %v", err)
	}
	if shared.TargetProfileMode != store.CollectionProfileModeSpecific || len(shared.TargetProfileKeys) != 1 {
		t.Fatalf("unexpected source share targeting fields: %+v", shared)
	}
	if _, hasSarahPrimary := shared.Mirrors["2:p-sarah"]; hasSarahPrimary {
		t.Fatalf("source profile 2:p-sarah must NOT be mirrored onto itself: %+v", shared.Mirrors)
	}
	leoMirror, hasLeo := shared.Mirrors["2:p-sarah-kid"]
	if !hasLeo || leoMirror.SyncedItems != 2 || leoMirror.ProfileName != "Leo" || leoMirror.LastError != "" {
		t.Fatalf("expected same-account mirror for 2:p-sarah-kid with 2 items and no error, got %+v", shared.Mirrors)
	}
	if leoMirror.CollectionID == "src-family" {
		t.Fatalf("mirror must NOT adopt source collection ID src-family")
	}
	fake.mu.Lock()
	leoCol, hasLeoCol := fake.collections["2:p-sarah-kid:"+leoMirror.CollectionID]
	fake.mu.Unlock()
	if !hasLeoCol || leoCol.IsShared || leoCol.CreatorProfileID != "p-sarah-kid" {
		t.Fatalf("expected profile-private mirror owned by p-sarah-kid (is_shared=false), got %+v (present=%v)", leoCol, hasLeoCol)
	}
	if _, hasDavid := shared.Mirrors["3:p-david"]; hasDavid {
		t.Fatalf("unexpected mirror for david: %+v", shared.Mirrors)
	}

	// Pin Weekend Cartoons onto Bin Default (profile_scope="all") and push ->
	// Sarah primary pins src-family; Leo pins leoMirror.CollectionID; David does NOT get it!
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		ProfileScope: store.HomeProfileScopeAll,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "pin-cartoons", Title: "Weekend Cartoons", Kind: "bin_collection", BinCollectionID: shared.BinCollectionID, Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout: %v", err)
	}
	if _, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah); err != nil {
		t.Fatalf("PushHomeLayout: %v", err)
	}
	fake.mu.Lock()
	sarahSecs := fake.sections["2:p-sarah"]
	leoSecs := fake.sections["2:p-sarah-kid"]
	davidSecs := fake.sections["3:p-david"]
	fake.mu.Unlock()
	if len(sarahSecs) != 2 || sarahSecs[1]["user_config"].(map[string]any)["user_collection_id"] != "src-family" {
		t.Fatalf("expected sarah primary to pin src-family directly, got %+v", sarahSecs)
	}
	if len(leoSecs) != 2 || leoSecs[1]["user_config"].(map[string]any)["user_collection_id"] != leoMirror.CollectionID {
		t.Fatalf("expected leo to pin mirror %s, got %+v", leoMirror.CollectionID, leoSecs)
	}
	if len(davidSecs) != 1 {
		t.Fatalf("expected david not to pin collection outside specific profile targets, got %+v", davidSecs)
	}

	// Updating mode from "all" -> "primary" cleans up non-primary mirror entries.
	narrowed, err := svc.UpdateCollection(ctx, bin.ID, allCol.ID, sarah, SharedCollectionInput{
		Title:             allCol.Title,
		ItemIDs:           allCol.ItemIDs,
		TargetProfileMode: store.CollectionProfileModePrimary,
	})
	if err != nil {
		t.Fatalf("UpdateCollection primary: %v", err)
	}
	if len(narrowed.Mirrors) != 3 {
		t.Fatalf("expected 3 primary mirrors after narrowing from all->primary, got %d: %+v", len(narrowed.Mirrors), narrowed.Mirrors)
	}
	if _, stillLeo := narrowed.Mirrors["2:p-sarah-kid"]; stillLeo {
		t.Fatalf("expected stale non-primary mirror removed on mode change, got %+v", narrowed.Mirrors)
	}

	// DeleteMemberProfile prunes TargetProfileKeys and Mirrors for the deleted profile.
	if err := svc.DeleteMemberProfile(ctx, bin.ID, 5, "p-emma-kid", sarah); err != nil {
		t.Fatalf("DeleteMemberProfile: %v", err)
	}
	specAfterDel, err := svc.store.GetCollection(bin.ID, specCol.ID)
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if slices.Contains(specAfterDel.TargetProfileKeys, "5:p-emma-kid") {
		t.Fatalf("expected deleted profile key pruned from TargetProfileKeys, got %v", specAfterDel.TargetProfileKeys)
	}
	if _, exists := specAfterDel.Mirrors["5:p-emma-kid"]; exists {
		t.Fatalf("expected deleted profile mirror pruned, got %+v", specAfterDel.Mirrors)
	}
}

func TestRequestAutoRuleProfileTargeting(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin := setupPTService(t, now)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Validation checks for profile-scoped request rules.
	_, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:      "Empty Profiles",
		Enabled:   true,
		Action:    "decline",
		ScopeKind: "profile",
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:              "Bad Format",
		Enabled:           true,
		Action:            "decline",
		ScopeKind:         "profile",
		TargetProfileKeys: []string{"not-a-key"},
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:              "Outside User",
		Enabled:           true,
		Action:            "decline",
		ScopeKind:         "profile",
		TargetProfileKeys: []string{"4:p-out"},
	})
	assertStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:              "Missing Profile",
		Enabled:           true,
		Action:            "decline",
		ScopeKind:         "profile",
		TargetProfileKeys: []string{"2:p-missing"},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// 2. Create valid profile-scoped rule targeting sarah / Leo and emma / Junior (with duplicate key to test dedupe).
	rule, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:              "Kids Ask Parent First",
		Enabled:           true,
		Priority:          10,
		Action:            "decline",
		ScopeKind:         "profile",
		TargetProfileKeys: []string{"2:p-sarah-kid", "2:p-sarah-kid", "5:p-emma-kid"},
		MediaType:         "any",
		DeclineReason:     "Ask a parent before requesting.",
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule(profile): %v", err)
	}
	if len(rule.TargetProfileKeys) != 2 {
		t.Fatalf("expected 2 deduped profile keys, got %v", rule.TargetProfileKeys)
	}
	if rule.TargetLabel != "sarah / Leo, emma / Junior" {
		t.Fatalf("TargetLabel = %q, want %q", rule.TargetLabel, "sarah / Leo, emma / Junior")
	}

	// 3. Seed 3 pending requests from the SAME login (user 2 = sarah):
	//    - req-leo (from p-sarah-kid): MUST match & decline!
	//    - req-sarah (from p-sarah primary): MUST NOT match!
	//    - req-noprof (empty RequestedByProfileID): MUST NOT match!
	fake.mu.Lock()
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-leo", RequestedByUserID: "2", RequestedByProfileID: "p-sarah-kid", Title: "Deadpool", MediaType: "movie", State: "pending", Status: "pending", CreatedAt: now.Format(time.RFC3339)},
		{ID: "req-sarah", RequestedByUserID: "2", RequestedByProfileID: "p-sarah", Title: "Dune Part Two", MediaType: "movie", State: "pending", Status: "pending", CreatedAt: now.Format(time.RFC3339)},
		{ID: "req-noprof", RequestedByUserID: "2", RequestedByProfileID: "", Title: "Arrival", MediaType: "movie", State: "pending", Status: "pending", CreatedAt: now.Format(time.RFC3339)},
	}
	fake.mu.Unlock()

	preview, err := svc.PreviewRequestAutoRules(ctx, bin.ID, sarah, false)
	if err != nil {
		t.Fatalf("PreviewRequestAutoRules: %v", err)
	}
	byID := map[string]RequestAutoPreviewMatch{}
	for _, m := range preview.Items {
		byID[m.RequestID] = m
	}
	if byID["req-leo"].Action != "decline" || byID["req-leo"].MatchedRuleID != rule.ID {
		t.Fatalf("expected req-leo declined by profile rule, got %+v", byID["req-leo"])
	}
	if byID["req-sarah"].Action != "manual" {
		t.Fatalf("expected req-sarah (same account, different profile) to stay manual, got %+v", byID["req-sarah"])
	}
	if byID["req-noprof"].Action != "manual" {
		t.Fatalf("expected req-noprof to stay manual, got %+v", byID["req-noprof"])
	}

	eval, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow: %v", err)
	}
	if eval.Checked != 3 || eval.Declined != 1 || eval.Approved != 0 || eval.Skipped != 2 {
		t.Fatalf("unexpected eval result: %+v", eval)
	}
	fake.mu.Lock()
	if _, declinedLeo := fake.declinedReqs["req-leo"]; !declinedLeo {
		t.Fatalf("expected req-leo declined, got %+v", fake.declinedReqs)
	}
	if _, declinedSarah := fake.declinedReqs["req-sarah"]; declinedSarah {
		t.Fatalf("req-sarah must NOT be declined, got %+v", fake.declinedReqs)
	}
	fake.mu.Unlock()

	// 4. DeleteMemberProfile prunes deleted profile key from rule.TargetProfileKeys.
	if err := svc.DeleteMemberProfile(ctx, bin.ID, 5, "p-emma-kid", sarah); err != nil {
		t.Fatalf("DeleteMemberProfile: %v", err)
	}
	rulesAfter, err := svc.ListRequestAutoRules(ctx, bin.ID, sarah)
	if err != nil || len(rulesAfter) != 1 {
		t.Fatalf("ListRequestAutoRules after delete = %+v err=%v", rulesAfter, err)
	}
	if len(rulesAfter[0].TargetProfileKeys) != 1 || rulesAfter[0].TargetProfileKeys[0] != "2:p-sarah-kid" {
		t.Fatalf("expected 5:p-emma-kid pruned from TargetProfileKeys, got %v", rulesAfter[0].TargetProfileKeys)
	}
}

func TestBinActivityProfileNameFilter(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin := setupPTService(t, now)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	played := 1800.0
	dur := 3600.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:       "h-sarah",
			UserID:          "2",
			Username:        "sarah",
			ProfileID:       "p-sarah",
			ProfileName:     "Sarah",
			MediaItemID:     "m1",
			MediaTitle:      "Oppenheimer",
			MediaType:       "movie",
			PlayMethod:      "direct_play",
			StartedAt:       now.Add(-3 * time.Hour).Format(time.RFC3339),
			EndedAt:         now.Add(-2 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:   &played,
			DurationSeconds: &dur,
		},
		{
			SessionID:       "h-leo",
			UserID:          "2",
			Username:        "sarah",
			ProfileID:       "p-sarah-kid",
			ProfileName:     "Leo",
			MediaItemID:     "m2",
			MediaTitle:      "Bluey",
			MediaType:       "episode",
			PlayMethod:      "direct_play",
			StartedAt:       now.Add(-90 * time.Minute).Format(time.RFC3339),
			EndedAt:         now.Add(-60 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:   &played,
			DurationSeconds: &dur,
		},
		{
			SessionID:       "h-david",
			UserID:          "3",
			Username:        "david",
			ProfileID:       "p-david",
			ProfileName:     "David",
			MediaItemID:     "m3",
			MediaTitle:      "Heat",
			MediaType:       "movie",
			PlayMethod:      "direct_play",
			StartedAt:       now.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:         now.Add(-1 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:   &played,
			DurationSeconds: &dur,
		},
	}
	fake.mu.Unlock()

	// Case-insensitive match on "leo" returns ONLY Leo's session!
	view, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{
		Range:       "7d",
		ProfileName: "leo",
	}, sarah)
	if err != nil {
		t.Fatalf("GetBinActivity(profile_name=leo): %v", err)
	}
	if view.TotalMatched != 1 || len(view.Items) != 1 || view.Items[0].SessionID != "h-leo" || view.Items[0].ProfileName != "Leo" {
		t.Fatalf("unexpected filtered activity: %+v", view)
	}

	// Empty ProfileName returns all 3 Bin sessions.
	allView, err := svc.GetBinActivity(ctx, bin.ID, BinActivityQuery{Range: "7d"}, sarah)
	if err != nil || allView.TotalMatched != 3 {
		t.Fatalf("expected 3 total sessions without profile filter, got %+v err=%v", allView, err)
	}
}
