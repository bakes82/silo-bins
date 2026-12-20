package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type fakeSilo struct {
	mu            sync.Mutex
	groups        map[int64]siloclient.AccessGroup
	users         map[int]siloclient.AdminUser
	profiles      map[int][]siloclient.UserProfile
	collections   map[string]siloclient.PersonalCollection // key: "uid:pid:cid"
	colItems      map[string][]string                      // key: "uid:pid:cid"
	colItemTitles map[string]string                        // key: itemID -> title
	skipItems     map[string]bool                          // content IDs skipped per member
	skipReasons   map[string]string                        // optional custom skip reason per "uid:itemID"
	sections      map[string][]map[string]any              // key: "uid:pid"
	sectionPushes map[string]int                           // key: "uid:pid"
	sessions      []siloclient.PlaybackSession
	requests      []siloclient.MediaRequest
	nextGroupID   int64
	nextUserID    int
	nextColID     int
	lastActor     string
	lastCreated   map[string]any
}

func newFakeSilo() *fakeSilo {
	parentID := "10"
	otherID := "20"
	p10 := "10"
	f := &fakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {
				ID:                    "10",
				Name:                  "Core Group",
				MaxPlaybackQuality:    "1080p",
				MaxStreams:            4,
				MaxTranscodes:         2,
				GroupMaxStreams:       10,
				GroupMaxTranscodes:    3,
				StreamPriority:        100,
				GroupEvictionPolicy:   "longest_remaining",
				GroupEvictPausedFirst: true,
				MaxProfiles:           5,
				TranscodeAllowed:      true,
				DownloadAllowed:       true,
				RequestsAllowed:       true,
			},
			11: {
				ID:                    "11",
				ParentGroupID:         &p10,
				Name:                  "Junior Members",
				MaxPlaybackQuality:    "720p",
				MaxStreams:            1,
				MaxTranscodes:         1,
				GroupMaxStreams:       2,
				GroupMaxTranscodes:    1,
				StreamPriority:        50,
				GroupEvictionPolicy:   "longest_remaining",
				GroupEvictPausedFirst: true,
				MaxProfiles:           2,
				TranscodeAllowed:      true,
				DownloadAllowed:       false,
				RequestsAllowed:       false,
			},
			20: {
				ID:                 "20",
				Name:               "Friends Pool",
				MaxPlaybackQuality: "1080p",
				GroupMaxStreams:    4,
				MaxProfiles:        3,
			},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			2: {
				ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &parentID,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 4, MaxTranscodes: 2, TranscodeAllowed: true, StreamPriority: 150, MaxProfiles: 5},
			},
			3: {
				ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &parentID,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 3, MaxTranscodes: 1, TranscodeAllowed: true, StreamPriority: 100, MaxProfiles: 5},
			},
			4: {
				ID: "4", Username: "alex", Role: "user", Enabled: true, AccessGroupID: &otherID,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, StreamPriority: 80},
			},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}, {ID: "p-sarah-kid", Name: "Leo", IsPrimary: false, IsChild: true}},
			3: {{ID: "p-david", Name: "David", IsPrimary: true}},
			4: {{ID: "p-alex", Name: "Alex", IsPrimary: true}},
		},
		collections:   map[string]siloclient.PersonalCollection{},
		colItems:      map[string][]string{},
		colItemTitles: map[string]string{},
		skipItems:     map[string]bool{"3:movie:r-rated": true},
		skipReasons:   map[string]string{},
		sections:      map[string][]map[string]any{},
		sectionPushes: map[string]int{},
		sessions: []siloclient.PlaybackSession{
			{SessionID: "sess-sarah", UserID: "2", Username: "sarah", MediaTitle: "Dune", PlayMethod: "direct_play", PositionSeconds: 600, FileDuration: 9000},
			{SessionID: "sess-david", UserID: "3", Username: "david", MediaTitle: "Arrival", PlayMethod: "transcode", PositionSeconds: 100, FileDuration: 7000, IsPaused: true},
			{SessionID: "sess-alex", UserID: "4", Username: "alex", MediaTitle: "Heat", PlayMethod: "direct_play", PositionSeconds: 300, FileDuration: 10000},
		},
		requests: []siloclient.MediaRequest{
			{ID: "req-1", RequestedByUserID: "3", Title: "Paddington 3", State: "pending", Status: "pending"},
			{ID: "req-2", RequestedByUserID: "4", Title: "Secret Movie", State: "pending", Status: "pending"},
		},
		nextGroupID: 100,
		nextUserID:  50,
		nextColID:   1,
	}
	return f
}

func (f *fakeSilo) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if actor := r.Header.Get(siloclient.HeaderActingOnBehalfOf); actor != "" {
			f.lastActor = actor
		}
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups":
			items := make([]siloclient.AccessGroup, 0, len(f.groups))
			for _, g := range f.groups {
				items = append(items, g)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodPost && p == "/api/v2/admin/access-groups":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.lastCreated = body
			f.nextGroupID++
			idStr := strconv.FormatInt(f.nextGroupID, 10)
			pg, _ := body["parent_group_id"].(string)
			g := siloclient.AccessGroup{
				ID:                 idStr,
				ParentGroupID:      &pg,
				Name:               body["name"].(string),
				MaxPlaybackQuality: body["max_playback_quality"].(string),
				MaxStreams:         int(body["max_streams"].(float64)),
				GroupMaxStreams:    int(body["group_max_streams"].(float64)),
				StreamPriority:     int(body["stream_priority"].(float64)),
			}
			f.groups[f.nextGroupID] = g
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(g)
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
			id, _ := strconv.ParseInt(strings.TrimPrefix(p, "/api/v2/admin/access-groups/"), 10, 64)
			g, ok := f.groups[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"etag-g"`)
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
			f.lastCreated = body
			f.nextUserID++
			gidStr, _ := body["access_group_id"].(string)
			ms := 2
			if v, ok := body["max_streams"].(float64); ok {
				ms = int(v)
			}
			u := siloclient.AdminUser{
				ID:              strconv.Itoa(f.nextUserID),
				Username:        body["username"].(string),
				Email:           body["email"].(string),
				Role:            body["role"].(string),
				Enabled:         true,
				AccessGroupID:   &gidStr,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: ms, StreamPriority: 100},
			}
			f.users[f.nextUserID] = u
			f.profiles[f.nextUserID] = []siloclient.UserProfile{{ID: "p-new", Name: u.Username, IsPrimary: true}}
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
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.lastCreated = body
				w.WriteHeader(http.StatusOK)
			case len(parts) == 1 && r.Method == http.MethodDelete:
				delete(f.users, uid)
				delete(f.profiles, uid)
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodGet:
				pid := parts[2]
				out := []siloclient.PersonalCollection{}
				for k, c := range f.collections {
					if strings.HasPrefix(k, strconv.Itoa(uid)+":"+pid+":") {
						if items, ok := f.colItems[k]; ok {
							c.ItemCount = len(items)
						}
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
				ct, _ := body["collection_type"].(string)
				desc, _ := body["description"].(string)
				c := siloclient.PersonalCollection{ID: cid, Name: body["name"].(string), Description: desc, CollectionType: ct, IsShared: true}
				f.collections[strconv.Itoa(uid)+":"+pid+":"+cid] = c
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				c, ok := f.collections[key]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if items, ok := f.colItems[key]; ok {
					c.ItemCount = len(items)
				}
				w.Header().Set("ETag", `"etag-c"`)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodPatch:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				c, ok := f.collections[key]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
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
				f.collections[key] = c
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(c)
			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "collections" && r.Method == http.MethodDelete:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				if _, ok := f.collections[key]; !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				delete(f.collections, key)
				delete(f.colItems, key)
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 6 && parts[3] == "collections" && parts[5] == "items" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				items := make([]map[string]any, 0)
				for _, cid := range f.colItems[key] {
					entry := map[string]any{"media_item_id": cid}
					if title := f.colItemTitles[cid]; title != "" {
						entry["title"] = title
					}
					items = append(items, entry)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			case len(parts) == 7 && parts[3] == "collections" && parts[5] == "items" && parts[6] == "batch" && r.Method == http.MethodPut:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				var body struct {
					ItemIDs []string `json:"item_ids"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				added := []string{}
				skipped := []map[string]any{}
				for _, itemID := range body.ItemIDs {
					skipKey := strconv.Itoa(uid) + ":" + itemID
					if f.skipItems[skipKey] {
						reason := "not_found"
						if custom := f.skipReasons[skipKey]; custom != "" {
							reason = custom
						}
						skipped = append(skipped, map[string]any{"item_id": itemID, "reason": reason})
						continue
					}
					f.colItems[key] = append(f.colItems[key], itemID)
					added = append(added, itemID)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"added": added, "already_present": []string{}, "skipped": skipped})
			case len(parts) == 7 && parts[3] == "collections" && parts[5] == "items" && r.Method == http.MethodDelete:
				key := strconv.Itoa(uid) + ":" + parts[2] + ":" + parts[4]
				targetItem := parts[6]
				kept := make([]string, 0, len(f.colItems[key]))
				for _, itemID := range f.colItems[key] {
					if itemID != targetItem {
						kept = append(kept, itemID)
					}
				}
				f.colItems[key] = kept
				w.WriteHeader(http.StatusNoContent)
			case len(parts) == 5 && parts[3] == "sections" && parts[4] == "settings" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
					{"id": "sec-cw", "section_type": "continue_watching", "title": "Continue Watching", "position": 0},
					{"id": "sec-ra", "section_type": "recently_added", "title": "Recently Added", "position": 1},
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
				w.WriteHeader(http.StatusOK)
			}
		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.sessions})
		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && p == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": f.requests})
		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/"):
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

func setupTestService(t *testing.T) (*Service, *fakeSilo, store.Bin) {
	t.Helper()
	fake := newFakeSilo()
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
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Core Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            5,
		BudgetMode:             store.BudgetModeStrictSeats,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	return svc, fake, bin
}

func assertStatus(t *testing.T, err error, want int) {
	t.Helper()
	var svcErr *Error
	if !errors.As(err, &svcErr) || svcErr.Status != want {
		t.Fatalf("got err=%v, want status %d", err, want)
	}
}

func TestAuthorizationAndBinIsolation(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()

	sarahPrimary := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	sarahChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah-kid", ProfilePrimary: false}
	davidMember := Viewer{UserID: 3, UserName: "david", ProfileID: "p-david", ProfilePrimary: true}

	// Non-primary profile of Bin Manager can read overview (flagged read-only),
	// but CANNOT mutate anything.
	ov, err := svc.GetBinOverview(ctx, bin.ID, sarahChild)
	if err != nil {
		t.Fatalf("child profile read overview: %v", err)
	}
	if !ov.ReadOnlyProfile {
		t.Fatal("expected ReadOnlyProfile=true for non-primary profile")
	}
	_, err = svc.CreateSubBin(ctx, bin.ID, sarahChild, SubBinInput{Name: "Blocked"})
	assertStatus(t, err, http.StatusForbidden)

	// Regular Bin member cannot access manager overview or moderate requests.
	_, err = svc.GetBinOverview(ctx, bin.ID, davidMember)
	assertStatus(t, err, http.StatusForbidden)

	// Cross-Bin isolation: Sarah CANNOT modify Alex (Bin 20) or Owner (admin),
	// stop Alex's session, or approve Alex's media request.
	_, err = svc.UpdateMember(ctx, bin.ID, 4, sarahPrimary, MemberUpdateInput{})
	assertStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateMember(ctx, bin.ID, 1, sarahPrimary, MemberUpdateInput{})
	assertStatus(t, err, http.StatusForbidden)
	err = svc.StopBinSession(ctx, bin.ID, "sess-alex", "nope", sarahPrimary)
	assertStatus(t, err, http.StatusForbidden)
	err = svc.ModerateBinRequest(ctx, bin.ID, "req-2", "approve", "", sarahPrimary)
	assertStatus(t, err, http.StatusForbidden)

	// In-Bin session stop & request approval succeed and forward X-Silo-Acting-On-Behalf-Of.
	if err := svc.StopBinSession(ctx, bin.ID, "sess-david", "bedtime", sarahPrimary); err != nil {
		t.Fatalf("StopBinSession in-bin: %v", err)
	}
	if fake.lastActor != "2" {
		t.Fatalf("X-Silo-Acting-On-Behalf-Of = %q, want 2", fake.lastActor)
	}
	if err := svc.ModerateBinRequest(ctx, bin.ID, "req-1", "approve", "", sarahPrimary); err != nil {
		t.Fatalf("ModerateBinRequest in-bin: %v", err)
	}
}

func TestClampingStrictSeatsAndEvictionPreview(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Overview should exclude Alex (outside Bin) and mark David's paused/lower-priority
	// stream as the next eviction candidate.
	ov, err := svc.GetBinOverview(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinOverview: %v", err)
	}
	if ov.ActiveStreams != 2 {
		t.Fatalf("ActiveStreams = %d, want 2 (Sarah + David only)", ov.ActiveStreams)
	}
	foundVictim := ""
	for _, s := range ov.LiveSessions {
		if s.IsNextEvictionVictim {
			foundVictim = s.SessionID
		}
	}
	if foundVictim != "sess-david" {
		t.Fatalf("next eviction victim = %q, want sess-david", foundVictim)
	}

	// Sub-Bin clamping: requesting 4k + 50 streams clamps strictly to parent ceiling (1080p, 10 group / 4 per-user).
	sub, err := svc.CreateSubBin(ctx, bin.ID, sarah, SubBinInput{
		Name:               "Teens",
		MaxPlaybackQuality: "4k",
		MaxStreams:         25,
		GroupMaxStreams:    50,
		StreamPriority:     75,
	})
	if err != nil {
		t.Fatalf("CreateSubBin: %v", err)
	}
	if sub.MaxPlaybackQuality != "1080p" || sub.GroupMaxStreams != 10 || sub.MaxStreams != 4 {
		t.Fatalf("sub-bin not clamped to parent: %+v", sub)
	}

	// Strict Seats mode: Sarah (4s/2t) + David (3s/1t) = 7 of 10 streams, 3 of 3 transcodes allocated.
	// Requesting 4 streams must fail (7+4 > 10), requesting transcodes must fail (3+1 > 3),
	// while 2 direct-play streams (transcode_allowed=false) succeeds!
	four := 4
	noTranscode := false
	_, err = svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "emma", Email: "emma@example.com", Password: "password123",
		MaxStreams: &four, TranscodeAllowed: &noTranscode,
	})
	assertStatus(t, err, http.StatusBadRequest)

	two := 2
	oneTranscode := 1
	yesTranscode := true
	_, err = svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "emma", Email: "emma@example.com", Password: "password123",
		MaxStreams: &two, MaxTranscodes: &oneTranscode, TranscodeAllowed: &yesTranscode,
	})
	assertStatus(t, err, http.StatusBadRequest)

	created, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "emma", Email: "emma@example.com", Password: "password123",
		MaxStreams: &two, TranscodeAllowed: &noTranscode,
	})
	if err != nil {
		t.Fatalf("CreateMember within budget: %v", err)
	}
	if created.Username != "emma" || fake.lastCreated["role"] != "user" {
		t.Fatalf("unexpected created member: %+v / %+v", created, fake.lastCreated)
	}
}

func TestSharedCollectionMirrorSyncAndHomeLayoutPush(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	col, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:     "Friday Movie Night",
		ItemIDs:   []string{"movie:paddington", "movie:r-rated"},
		PinToHome: true,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	// Sarah gets both titles; David skips movie:r-rated (simulated library/rating filter).
	sarahMirror := col.Mirrors["2:p-sarah"]
	davidMirror := col.Mirrors["3:p-david"]
	if sarahMirror.SyncedItems != 2 || sarahMirror.FilteredItems != 0 {
		t.Fatalf("sarah mirror = %+v, want 2 synced / 0 filtered", sarahMirror)
	}
	if davidMirror.SyncedItems != 1 || davidMirror.FilteredItems != 1 {
		t.Fatalf("david mirror = %+v, want 1 synced / 1 filtered", davidMirror)
	}

	// Save Home Layout pinning the shared collection at position 1, then push!
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply: true,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "col", Title: "Friday Movie Night", Kind: "bin_collection", BinCollectionID: col.ID, Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: false},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout: %v", err)
	}
	pushRes, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	if err != nil {
		t.Fatalf("PushHomeLayout: %v", err)
	}
	if pushRes.Applied != 2 || pushRes.Failed != 0 {
		t.Fatalf("pushRes = %+v, want applied=2 failed=0", pushRes)
	}
	davidOverrides := fake.sections["3:p-david"]
	if len(davidOverrides) != 3 {
		t.Fatalf("david overrides = %+v, want 3 rows", davidOverrides)
	}
	cfg, _ := davidOverrides[1]["user_config"].(map[string]any)
	if cfg["user_collection_id"] != davidMirror.CollectionID {
		t.Fatalf("pinned user_collection_id = %v, want %s", cfg["user_collection_id"], davidMirror.CollectionID)
	}
}

func TestNativeSourceCollectionSharing(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Also add David (3) as a second Bin Manager so we can verify mirrored copies
	// on another manager's account are NOT re-listed as source collections.
	_, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:                   bin.Name,
		AccessGroupID:          bin.AccessGroupID,
		ManagerUserIDs:         []int{2, 3},
		MaxAccounts:            bin.MaxAccounts,
		BudgetMode:             bin.BudgetMode,
		AllowSubBins:           true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatalf("UpdateBin managers: %v", err)
	}

	// Seed native Silo collections on Sarah and David.
	fake.mu.Lock()
	fake.collections["2:p-sarah:src-smart"] = siloclient.PersonalCollection{
		ID:             "src-smart",
		Name:           "Sci-Fi Picks",
		Description:    "Auto-curated sci-fi",
		CollectionType: "smart",
	}
	fake.colItems["2:p-sarah:src-smart"] = []string{"movie:dune", "movie:arrival"}
	fake.collections["3:p-david:david-private"] = siloclient.PersonalCollection{
		ID:             "david-private",
		Name:           "David Private",
		CollectionType: "manual",
	}
	fake.colItems["3:p-david:david-private"] = []string{"movie:heat"}
	fake.mu.Unlock()

	// 1. ListSourceCollections for Sarah shows her native collection (unshared).
	list, err := svc.ListSourceCollections(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("ListSourceCollections: %v", err)
	}
	if len(list) != 1 || list[0].SourceCollectionID != "src-smart" || list[0].Shared || list[0].CollectionType != "smart" {
		t.Fatalf("unexpected initial source collections: %+v", list)
	}
	if list[0].TargetSubGroupIDs == nil {
		t.Fatal("expected non-nil TargetSubGroupIDs slice")
	}

	// 2. Non-admin manager Sarah CANNOT share David's private collection (403).
	_, err = svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{
		SourceUserID:       3,
		SourceProfileID:    "p-david",
		SourceCollectionID: "david-private",
		Enabled:            true,
	})
	assertStatus(t, err, http.StatusForbidden)

	// 3. Sarah toggles Share ON for her native smart collection.
	shared, err := svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{
		SourceUserID:       2,
		SourceProfileID:    "p-sarah",
		SourceCollectionID: "src-smart",
		Enabled:            true,
		PinToHome:          true,
	})
	if err != nil {
		t.Fatalf("ToggleSourceCollectionShare ON: %v", err)
	}
	if !shared.Shared || shared.BinCollectionID == "" || shared.CollectionType != "smart" {
		t.Fatalf("unexpected shared response: %+v", shared)
	}
	if _, hasSarahMirror := shared.Mirrors["2:p-sarah"]; hasSarahMirror {
		t.Fatalf("expected source owner (sarah) to be skipped from mirrors, got %+v", shared.Mirrors)
	}
	davidMirror, hasDavidMirror := shared.Mirrors["3:p-david"]
	if !hasDavidMirror || davidMirror.SyncedItems != 2 {
		t.Fatalf("expected david mirror with 2 synced items, got %+v", shared.Mirrors)
	}

	// Verify admin ListSourceCollections does NOT re-list David's mirrored copy.
	adminList, err := svc.ListSourceCollections(ctx, bin.ID, owner)
	if err != nil {
		t.Fatalf("admin ListSourceCollections: %v", err)
	}
	if len(adminList) != 2 {
		t.Fatalf("expected 2 native source collections (src-smart + david-private, no mirror), got %+v", adminList)
	}
	for _, it := range adminList {
		if it.SourceCollectionID == davidMirror.CollectionID {
			t.Fatalf("mirrored collection %q should not appear as a source collection", davidMirror.CollectionID)
		}
	}

	// 4. Pushing Home Layout uses src-smart directly for Sarah and mirror ID for David.
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "pin-smart", Title: "Sci-Fi Picks", Kind: "bin_collection", BinCollectionID: shared.BinCollectionID, Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout: %v", err)
	}
	if _, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah); err != nil {
		t.Fatalf("PushHomeLayout: %v", err)
	}
	sarahCfg, _ := fake.sections["2:p-sarah"][1]["user_config"].(map[string]any)
	if sarahCfg["user_collection_id"] != "src-smart" {
		t.Fatalf("sarah pinned user_collection_id = %v, want src-smart", sarahCfg["user_collection_id"])
	}
	davidCfg, _ := fake.sections["3:p-david"][1]["user_config"].(map[string]any)
	if davidCfg["user_collection_id"] != davidMirror.CollectionID {
		t.Fatalf("david pinned user_collection_id = %v, want %s", davidCfg["user_collection_id"], davidMirror.CollectionID)
	}

	// 5. Editing the native source collection in Silo propagates on SyncCollection.
	fake.mu.Lock()
	src := fake.collections["2:p-sarah:src-smart"]
	src.Name = "Top Sci-Fi"
	fake.collections["2:p-sarah:src-smart"] = src
	fake.colItems["2:p-sarah:src-smart"] = []string{"movie:dune", "movie:interstellar"}
	fake.mu.Unlock()

	synced, err := svc.SyncCollection(ctx, bin.ID, shared.BinCollectionID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection: %v", err)
	}
	if synced.Title != "Top Sci-Fi" || len(synced.ItemIDs) != 2 {
		t.Fatalf("synced collection did not refresh from source: %+v", synced)
	}
	fake.mu.Lock()
	davidMirroredCol := fake.collections["3:p-david:"+davidMirror.CollectionID]
	davidMirroredItems := append([]string(nil), fake.colItems["3:p-david:"+davidMirror.CollectionID]...)
	fake.mu.Unlock()
	if davidMirroredCol.Name != "Top Sci-Fi" {
		t.Fatalf("david mirror name = %q, want Top Sci-Fi", davidMirroredCol.Name)
	}
	if len(davidMirroredItems) != 2 || davidMirroredItems[0] != "movie:dune" || davidMirroredItems[1] != "movie:interstellar" {
		t.Fatalf("david mirror items = %v, want [movie:dune movie:interstellar]", davidMirroredItems)
	}

	// 6. Toggling Share OFF cleans up mirrors by default and removes Bin collection.
	unshared, err := svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{
		SourceUserID:       2,
		SourceProfileID:    "p-sarah",
		SourceCollectionID: "src-smart",
		Enabled:            false,
	})
	if err != nil {
		t.Fatalf("ToggleSourceCollectionShare OFF: %v", err)
	}
	if unshared.Shared {
		t.Fatalf("expected Shared=false after unshare, got %+v", unshared)
	}
	fake.mu.Lock()
	_, mirrorStillExists := fake.collections["3:p-david:"+davidMirror.CollectionID]
	fake.mu.Unlock()
	if mirrorStillExists {
		t.Fatalf("expected david mirror %s to be deleted on unshare", davidMirror.CollectionID)
	}
	afterList, err := svc.ListSourceCollections(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("ListSourceCollections after unshare: %v", err)
	}
	if len(afterList) != 1 || afterList[0].Shared {
		t.Fatalf("expected src-smart to be unshared again, got %+v", afterList)
	}
}

func TestSaveHomeLayoutRejectsDuplicates(t *testing.T) {
	svc, _, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Duplicate bin_collection_id rejected with 400.
	_, err := svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{
			{ID: "r1", Title: "Movie Night", Kind: "bin_collection", BinCollectionID: "col_1", Visible: true},
			{ID: "r2", Title: "Movie Night Copy", Kind: "bin_collection", BinCollectionID: "col_1", Visible: true},
		},
	})
	assertStatus(t, err, http.StatusBadRequest)
	if !strings.Contains(err.Error(), "Duplicate row in Home layout") {
		t.Fatalf("unexpected duplicate error message: %v", err)
	}

	// Duplicate non-empty section_id rejected with 400.
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{
			{ID: "r1", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "r2", Title: "Continue Watching 2", Kind: "system", SectionID: "continue_watching", Visible: true},
		},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Duplicate id when section_id == "" rejected with 400.
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{
			{ID: "sec-custom", Title: "Custom A", Kind: "section", Visible: true},
			{ID: "sec-custom", Title: "Custom B", Kind: "section", Visible: true},
		},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Legacy stored duplicates are cleanly deduplicated by GetHomeLayout.
	_, err = svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.HomeLayout = []store.HomeRowConfig{
			{ID: "cw-1", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 0},
			{ID: "cw-2", Title: "Continue Watching Dup", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 1},
			{ID: "col-1", Title: "Picks", Kind: "bin_collection", BinCollectionID: "col_x", Visible: true, Position: 2},
			{ID: "col-2", Title: "Picks Dup", Kind: "bin_collection", BinCollectionID: "col_x", Visible: true, Position: 3},
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed legacy dup layout: %v", err)
	}
	view, err := svc.GetHomeLayout(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetHomeLayout: %v", err)
	}
	if len(view.Rows) != 2 || view.Rows[0].ID != "cw-1" || view.Rows[1].ID != "col-1" || view.Rows[1].Position != 1 {
		t.Fatalf("expected deduplicated 2 rows, got %+v", view.Rows)
	}
}

func TestBinTemplatesCRUDAndCreateBinInheritance(t *testing.T) {
	svc, fake, _ := setupTestService(t)
	fake.mu.Lock()
	fake.groups[30] = siloclient.AccessGroup{
		ID:                 "30",
		Name:               "Smith Family Group",
		GroupMaxStreams:    10,
		GroupMaxTranscodes: 5,
		MaxStreams:         10,
		MaxTranscodes:      5,
	}
	fake.mu.Unlock()

	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, Admin: false, UserName: "sarah", ProfilePrimary: true, AccessGroupID: 10}

	// Non-admin rejected from listing/creating templates.
	_, err := svc.ListBinTemplates(ctx, sarah)
	assertStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateBinTemplate(ctx, sarah, BinTemplateInput{Name: "Plan A"})
	assertStatus(t, err, http.StatusForbidden)

	// Create Plan A template.
	planA, err := svc.CreateBinTemplate(ctx, owner, BinTemplateInput{
		Name:                          "Plan A — 10s/5t",
		Description:                   "Standard household tier",
		MaxAccounts:                   12,
		BudgetMode:                    store.BudgetModeStrictSeats,
		AllowSubBins:                  true,
		AllowSharedCollections:        true,
		AllowHomeLayout:               true,
		AllowStopStreams:              true,
		AllowRequestModeration:        false,
		AutoApplyHomeLayout:           true,
		RecommendedGroupMaxStreams:    10,
		RecommendedGroupMaxTranscodes: 5,
	})
	if err != nil {
		t.Fatalf("CreateBinTemplate: %v", err)
	}
	if planA.ID == "" || planA.MaxAccounts != 12 || planA.RecommendedGroupMaxStreams != 10 {
		t.Fatalf("unexpected template: %+v", planA)
	}

	// Duplicate template name rejected (case-insensitive).
	_, err = svc.CreateBinTemplate(ctx, owner, BinTemplateInput{Name: "plan a — 10s/5t"})
	assertStatus(t, err, http.StatusConflict)

	// OwnerOverview includes saved templates.
	ov, err := svc.GetOwnerOverview(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerOverview: %v", err)
	}
	if len(ov.BinTemplates) != 1 || ov.BinTemplates[0].ID != planA.ID {
		t.Fatalf("expected 1 template in OwnerOverview, got %+v", ov.BinTemplates)
	}

	// API-style minimal CreateBin JSON referencing template_id inherits template defaults
	// while explicit overrides (even false!) take precedence.
	var apiIn BinInput
	raw := `{"template_id":"` + planA.ID + `","name":"Smith Bin","access_group_id":30,"manager_user_ids":[2],"allow_stop_streams":false}`
	if err := json.Unmarshal([]byte(raw), &apiIn); err != nil {
		t.Fatalf("Unmarshal BinInput: %v", err)
	}
	bin, err := svc.CreateBin(ctx, owner, apiIn)
	if err != nil {
		t.Fatalf("CreateBin from template: %v", err)
	}
	if bin.TemplateID != planA.ID || bin.MaxAccounts != 12 || bin.BudgetMode != store.BudgetModeStrictSeats {
		t.Fatalf("expected template defaults on bin, got %+v", bin)
	}
	if bin.Description != "Standard household tier" || !bin.AllowSubBins || !bin.AllowSharedCollections || !bin.AllowHomeLayout || !bin.AutoApplyHomeLayout {
		t.Fatalf("expected inherited template capabilities, got %+v", bin)
	}
	if bin.AllowStopStreams {
		t.Fatalf("expected explicit allow_stop_streams=false override to win over template")
	}

	// Update & delete template.
	updated, err := svc.UpdateBinTemplate(ctx, owner, planA.ID, BinTemplateInput{
		Name:                          "Plan A Plus",
		Description:                   "Updated tier",
		MaxAccounts:                   15,
		BudgetMode:                    store.BudgetModeOversubscribed,
		AllowSubBins:                  true,
		AllowSharedCollections:        true,
		AllowHomeLayout:               false,
		AutoApplyHomeLayout:           true, // should auto-clamp to false when AllowHomeLayout=false
		RecommendedGroupMaxStreams:    12,
		RecommendedGroupMaxTranscodes: 6,
	})
	if err != nil {
		t.Fatalf("UpdateBinTemplate: %v", err)
	}
	if updated.Name != "Plan A Plus" || updated.MaxAccounts != 15 || updated.AutoApplyHomeLayout {
		t.Fatalf("unexpected updated template: %+v", updated)
	}

	if err := svc.DeleteBinTemplate(ctx, owner, planA.ID); err != nil {
		t.Fatalf("DeleteBinTemplate: %v", err)
	}
	remaining, err := svc.ListBinTemplates(ctx, owner)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 templates after delete, got %+v (err=%v)", remaining, err)
	}
}

func TestUpdateMemberResetsNullableOverridesToGroupDefault(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	_, _ = svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.BudgetMode = store.BudgetModeOversubscribed
		return nil
	})

	var in MemberUpdateInput
	raw := `{"access_group_id":10,"stream_priority":null,"max_streams":null,"max_transcodes":null,"max_profiles":null,"max_playback_quality":null}`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatalf("unmarshal MemberUpdateInput: %v", err)
	}
	if _, err := svc.UpdateMember(ctx, bin.ID, 3, sarah, in); err != nil {
		t.Fatalf("UpdateMember: %v", err)
	}
	fake.mu.Lock()
	sent := fake.lastCreated
	fake.mu.Unlock()
	for _, key := range []string{"stream_priority", "max_streams", "max_transcodes", "max_profiles", "max_playback_quality"} {
		val, exists := sent[key]
		if !exists {
			t.Fatalf("expected key %q to be explicitly forwarded as null, body=%+v", key, sent)
		}
		if val != nil {
			t.Fatalf("expected key %q to be nil (null), got %#v", key, val)
		}
	}
}

func TestDetailedSkippedCollectionItems(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	parentID := "10"
	subID := "11"
	pgRating := "PG"
	age13 := 13

	fake.mu.Lock()
	// Add members with every profile/library restriction variant.
	fake.users[5] = siloclient.AdminUser{ID: "5", Username: "emma", Role: "user", Enabled: true, AccessGroupID: &subID}
	fake.profiles[5] = []siloclient.UserProfile{{ID: "p-emma", Name: "Emma", IsPrimary: true, IsChild: true, MaxContentRating: &pgRating}}

	fake.users[6] = siloclient.AdminUser{ID: "6", Username: "leo", Role: "user", Enabled: true, AccessGroupID: &subID}
	fake.profiles[6] = []siloclient.UserProfile{{ID: "p-leo", Name: "Leo", IsPrimary: true, MaxAdvisoryAge: &age13}}

	fake.users[7] = siloclient.AdminUser{ID: "7", Username: "mia", Role: "user", Enabled: true, AccessGroupID: &subID}
	fake.profiles[7] = []siloclient.UserProfile{{ID: "p-mia", Name: "Mia", IsPrimary: true, IsChild: true}}

	fake.users[8] = siloclient.AdminUser{ID: "8", Username: "sam", Role: "user", Enabled: true, AccessGroupID: &parentID, LibraryIDs: []string{"lib-movies"}}
	fake.profiles[8] = []siloclient.UserProfile{{ID: "p-sam", Name: "Sam", IsPrimary: true}}

	// Seed Sarah's native source collection with item titles.
	fake.collections["2:p-sarah:src-family"] = siloclient.PersonalCollection{
		ID:             "src-family",
		Name:           "Weekend Watchlist",
		Description:    "Shared picks",
		CollectionType: "manual",
	}
	fake.colItems["2:p-sarah:src-family"] = []string{"movie:paddington", "movie:r-rated", "movie:archived"}
	fake.colItemTitles["movie:paddington"] = "Paddington 2"
	fake.colItemTitles["movie:r-rated"] = "Deadpool & Wolverine"
	fake.colItemTitles["movie:archived"] = "Archived Classic"

	fake.skipItems["5:movie:r-rated"] = true
	fake.skipItems["6:movie:r-rated"] = true
	fake.skipItems["7:movie:r-rated"] = true
	fake.skipItems["8:movie:r-rated"] = true
	fake.skipItems["3:movie:r-rated"] = true
	fake.skipItems["3:movie:archived"] = true
	fake.skipReasons["3:movie:archived"] = "item_archived"
	fake.mu.Unlock()

	shared, err := svc.ToggleSourceCollectionShare(ctx, bin.ID, sarah, ShareSourceCollectionInput{
		SourceUserID:       2,
		SourceProfileID:    "p-sarah",
		SourceCollectionID: "src-family",
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("ToggleSourceCollectionShare: %v", err)
	}

	// Emma: PG maturity cap.
	emmaMirror := shared.Mirrors["5:p-emma"]
	if emmaMirror.SyncedItems != 2 || emmaMirror.FilteredItems != 1 || len(emmaMirror.SkippedItems) != 1 {
		t.Fatalf("emma mirror = %+v, want 2 synced / 1 skipped detail", emmaMirror)
	}
	if emmaMirror.SkippedItems[0].ItemID != "movie:r-rated" ||
		emmaMirror.SkippedItems[0].Title != "Deadpool & Wolverine" ||
		emmaMirror.SkippedItems[0].Reason != "Filtered by profile maturity cap (PG) or library access" {
		t.Fatalf("unexpected emma skipped item: %+v", emmaMirror.SkippedItems[0])
	}

	// Leo: 13+ advisory age limit.
	leoMirror := shared.Mirrors["6:p-leo"]
	if len(leoMirror.SkippedItems) != 1 || leoMirror.SkippedItems[0].Reason != "Filtered by profile age limit (13+) or library access" {
		t.Fatalf("unexpected leo skipped items: %+v", leoMirror.SkippedItems)
	}

	// Mia: restricted profile without explicit rating/age.
	miaMirror := shared.Mirrors["7:p-mia"]
	if len(miaMirror.SkippedItems) != 1 || miaMirror.SkippedItems[0].Reason != "Filtered by restricted profile settings or library access" {
		t.Fatalf("unexpected mia skipped items: %+v", miaMirror.SkippedItems)
	}

	// Sam: explicit library restriction.
	samMirror := shared.Mirrors["8:p-sam"]
	if len(samMirror.SkippedItems) != 1 || samMirror.SkippedItems[0].Reason != "Not in this member's allowed libraries or unavailable" {
		t.Fatalf("unexpected sam skipped items: %+v", samMirror.SkippedItems)
	}

	// David: generic fallback for not_found AND passthrough custom reason.
	davidMirror := shared.Mirrors["3:p-david"]
	if davidMirror.SyncedItems != 1 || davidMirror.FilteredItems != 2 || len(davidMirror.SkippedItems) != 2 {
		t.Fatalf("david mirror = %+v, want 1 synced / 2 skipped", davidMirror)
	}
	if davidMirror.SkippedItems[0].Title != "Deadpool & Wolverine" ||
		davidMirror.SkippedItems[0].Reason != "Not accessible to this profile (maturity or library filter)" {
		t.Fatalf("unexpected david skip[0]: %+v", davidMirror.SkippedItems[0])
	}
	if davidMirror.SkippedItems[1].Title != "Archived Classic" ||
		davidMirror.SkippedItems[1].Reason != "item_archived" {
		t.Fatalf("unexpected david skip[1]: %+v", davidMirror.SkippedItems[1])
	}

	// Subsequent sync with unchanged source still preserves SkippedItems.
	resynced, err := svc.SyncCollection(ctx, bin.ID, shared.BinCollectionID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection repeat: %v", err)
	}
	if emma2 := resynced.Mirrors["5:p-emma"]; emma2.FilteredItems != 1 || len(emma2.SkippedItems) != 1 || emma2.SkippedItems[0].Title != "Deadpool & Wolverine" {
		t.Fatalf("expected emma skipped details preserved on re-sync, got %+v", emma2)
	}

	// Once restricted titles are removed from source, SkippedItems clears to empty.
	fake.mu.Lock()
	fake.colItems["2:p-sarah:src-family"] = []string{"movie:paddington"}
	fake.mu.Unlock()
	cleared, err := svc.SyncCollection(ctx, bin.ID, shared.BinCollectionID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection after cleanup: %v", err)
	}
	if emma3 := cleared.Mirrors["5:p-emma"]; emma3.FilteredItems != 0 || len(emma3.SkippedItems) != 0 {
		t.Fatalf("expected emma skipped items cleared, got %+v", emma3)
	}

	// Manual collection without source titles falls back cleanly to item_id as title.
	manual, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:   "Manual Picks",
		ItemIDs: []string{"movie:paddington", "movie:r-rated"},
	})
	if err != nil {
		t.Fatalf("CreateCollection manual: %v", err)
	}
	emmaManual := manual.Mirrors["5:p-emma"]
	if len(emmaManual.SkippedItems) != 1 || emmaManual.SkippedItems[0].Title != "movie:r-rated" ||
		emmaManual.SkippedItems[0].Reason != "Filtered by profile maturity cap (PG) or library access" {
		t.Fatalf("unexpected manual skipped items: %+v", emmaManual.SkippedItems)
	}
}

func TestScopedHomeLayoutsPrecedencePushAndReconcileModes(t *testing.T) {
	svc, fake, bin := setupTestService(t)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	david := Viewer{UserID: 3, UserName: "david", ProfileID: "p-david", ProfilePrimary: true}
	emma := Viewer{UserID: 5, UserName: "emma", ProfileID: "p-emma", ProfilePrimary: true}
	noah := Viewer{UserID: 6, UserName: "noah", ProfileID: "p-noah", ProfilePrimary: true}

	subID := "11"
	fake.mu.Lock()
	fake.users[5] = siloclient.AdminUser{
		ID: "5", Username: "emma", Role: "user", Enabled: true, AccessGroupID: &subID,
		EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, StreamPriority: 50},
	}
	fake.profiles[5] = []siloclient.UserProfile{{ID: "p-emma", Name: "Emma", IsPrimary: true}}
	fake.users[6] = siloclient.AdminUser{
		ID: "6", Username: "noah", Role: "user", Enabled: true, AccessGroupID: &subID,
		EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, StreamPriority: 50},
	}
	fake.profiles[6] = []siloclient.UserProfile{{ID: "p-noah", Name: "Noah", IsPrimary: true}}
	fake.mu.Unlock()

	// Switch Bin to oversubscribed so CreateMember tests don't hit strict seats ceiling.
	_, _ = svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.BudgetMode = store.BudgetModeOversubscribed
		p.MaxAccounts = 20
		return nil
	})

	// 1. Validation checks on SaveHomeLayout & UpsertScopedHomeLayout.
	_, err := svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		ApplyMode: "invalid_mode",
		Rows:      []store.HomeRowConfig{{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Targeting the parent group as a sub_group scope must return 400.
	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:     "sub_group",
		TargetGroupID: 10,
		Rows:          []store.HomeRowConfig{{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Targeting an outside-Bin group or user must return 403.
	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:     "sub_group",
		TargetGroupID: 20,
		Rows:          []store.HomeRowConfig{{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusForbidden)
	_, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:    "user",
		TargetUserID: 4,
		Rows:         []store.HomeRowConfig{{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true}},
	})
	assertStatus(t, err, http.StatusForbidden)

	// 2. Save Bin Default (once, auto_apply=true): CW visible, RA visible.
	savedBin, err := svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply: true,
		ApplyMode: store.HomeApplyModeOnce,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil || savedBin.HomeApplyMode != store.HomeApplyModeOnce {
		t.Fatalf("SaveHomeLayout = %+v err=%v", savedBin, err)
	}

	// 3. Upsert Sub-Bin 11 ("Junior Members") override (always, auto_apply_new_member=true):
	//    CW visible, RA hidden (with intentional duplicate row to test deduplication).
	view, err := svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:          "sub_group",
		TargetGroupID:      11,
		ApplyMode:          store.HomeApplyModeAlways,
		AutoApplyNewMember: true,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "cw-dup", Title: "Continue Watching Dup", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: false},
		},
	})
	if err != nil {
		t.Fatalf("UpsertScopedHomeLayout sub_group: %v", err)
	}
	if view.ApplyMode != store.HomeApplyModeOnce || len(view.ScopedLayouts) != 1 {
		t.Fatalf("unexpected HomeLayoutView after sub_group upsert: %+v", view)
	}
	subScope := view.ScopedLayouts[0]
	if !strings.HasPrefix(subScope.ID, "hl_") || subScope.TargetLabel != "Junior Members" ||
		subScope.ApplyMode != store.HomeApplyModeAlways || subScope.TargetMemberCount != 2 ||
		subScope.AppliedCount != 0 || len(subScope.Rows) != 2 {
		t.Fatalf("unexpected sub_group scope view: %+v", subScope)
	}

	// 4. Upsert Member override for Noah (user 6, who is inside Sub-Bin 11!):
	//    RA visible at pos 0, CW hidden at pos 1, mode=once.
	view, err = svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:          "user",
		TargetUserID:       6,
		ApplyMode:          store.HomeApplyModeOnce,
		AutoApplyNewMember: true,
		Rows: []store.HomeRowConfig{
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: false},
		},
	})
	if err != nil {
		t.Fatalf("UpsertScopedHomeLayout user: %v", err)
	}
	if len(view.ScopedLayouts) != 2 {
		t.Fatalf("expected 2 scoped layouts, got %d", len(view.ScopedLayouts))
	}
	var noahScope ScopedHomeLayoutView
	for _, sl := range view.ScopedLayouts {
		if sl.ScopeKind == "user" && sl.TargetUserID == 6 {
			noahScope = sl
		}
	}
	if !strings.HasPrefix(noahScope.ID, "hl_") || noahScope.TargetLabel != "noah" || noahScope.TargetMemberCount != 1 {
		t.Fatalf("unexpected noah scope view: %+v", noahScope)
	}

	// Upserting Noah again updates in-place (still 2 total overrides, preserves ID).
	view2, err := svc.UpsertScopedHomeLayout(ctx, bin.ID, sarah, ScopedHomeLayoutUpsertInput{
		ScopeKind:          "user",
		TargetUserID:       6,
		ApplyMode:          store.HomeApplyModeOnce,
		AutoApplyNewMember: true,
		Rows: []store.HomeRowConfig{
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: false},
		},
	})
	if err != nil || len(view2.ScopedLayouts) != 2 {
		t.Fatalf("re-upsert user scope: len=%d err=%v", len(view2.ScopedLayouts), err)
	}

	// 5. Verify strict Member Hub effective source precedence: Member > Sub-Bin > Bin Default.
	davidHub, err := svc.GetMemberHub(ctx, david)
	if err != nil || davidHub.HomeLayoutSource != "Bin Default" || davidHub.HomeLayoutApplyMode != store.HomeApplyModeOnce {
		t.Fatalf("david hub home = source:%q mode:%q err=%v", davidHub.HomeLayoutSource, davidHub.HomeLayoutApplyMode, err)
	}
	emmaHub, err := svc.GetMemberHub(ctx, emma)
	if err != nil || emmaHub.HomeLayoutSource != "Sub-Bin: Junior Members" || emmaHub.HomeLayoutApplyMode != store.HomeApplyModeAlways {
		t.Fatalf("emma hub home = source:%q mode:%q err=%v", emmaHub.HomeLayoutSource, emmaHub.HomeLayoutApplyMode, err)
	}
	noahHub, err := svc.GetMemberHub(ctx, noah)
	if err != nil || noahHub.HomeLayoutSource != "Personal Override" || noahHub.HomeLayoutApplyMode != store.HomeApplyModeOnce {
		t.Fatalf("noah hub home = source:%q mode:%q err=%v", noahHub.HomeLayoutSource, noahHub.HomeLayoutApplyMode, err)
	}

	// 6. PushHomeLayout (Push to All Members) respects overrides and never clobbers Sub-Bin or Member overrides!
	pushRes, err := svc.PushHomeLayout(ctx, bin.ID, 0, sarah)
	if err != nil || pushRes.Applied != 4 || pushRes.Failed != 0 {
		t.Fatalf("PushHomeLayout all = %+v err=%v", pushRes, err)
	}
	fake.mu.Lock()
	davidSecs := fake.sections["3:p-david"]
	emmaSecs := fake.sections["5:p-emma"]
	noahSecs := fake.sections["6:p-noah"]
	fake.mu.Unlock()
	// David (Bin Default): sec-cw hidden=false, sec-ra hidden=false
	if len(davidSecs) != 2 || davidSecs[0]["section_id"] != "sec-cw" || davidSecs[1]["hidden"] != false {
		t.Fatalf("david sections mismatch: %+v", davidSecs)
	}
	// Emma (Sub-Bin override): sec-cw hidden=false, sec-ra hidden=true
	if len(emmaSecs) != 2 || emmaSecs[0]["section_id"] != "sec-cw" || emmaSecs[1]["section_id"] != "sec-ra" || emmaSecs[1]["hidden"] != true {
		t.Fatalf("emma sections mismatch (clobbered by Bin Default?): %+v", emmaSecs)
	}
	// Noah (Member override): sec-ra hidden=false at pos 0, sec-cw hidden=true at pos 1
	if len(noahSecs) != 2 || noahSecs[0]["section_id"] != "sec-ra" || noahSecs[0]["hidden"] != false || noahSecs[1]["section_id"] != "sec-cw" || noahSecs[1]["hidden"] != true {
		t.Fatalf("noah sections mismatch (clobbered by Sub-Bin?): %+v", noahSecs)
	}

	// 7. ReconcileAll: `once` skips already-applied members (Sarah, David, Noah),
	//    while `always` re-applies Emma on every tick!
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()

	rec1, err := svc.ReconcileAll(ctx)
	if err != nil {
		t.Fatalf("ReconcileAll #1: %v", err)
	}
	if rec1.HomeLayoutsApplied != 1 {
		t.Fatalf("ReconcileAll #1 HomeLayoutsApplied = %d, want 1 (Emma only)", rec1.HomeLayoutsApplied)
	}
	fake.mu.Lock()
	if fake.sectionPushes["5:p-emma"] != 1 || fake.sectionPushes["2:p-sarah"] != 0 || fake.sectionPushes["3:p-david"] != 0 || fake.sectionPushes["6:p-noah"] != 0 {
		t.Fatalf("unexpected pushes on ReconcileAll #1: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	// Second reconcile still re-applies Emma (always) and skips Sarah/David/Noah (once).
	rec2, err := svc.ReconcileAll(ctx)
	if err != nil || rec2.HomeLayoutsApplied != 1 {
		t.Fatalf("ReconcileAll #2 = %+v err=%v, want HomeLayoutsApplied=1", rec2, err)
	}

	// Switch Bin Default to `always` -> Sarah, David, and Emma are re-applied; Noah (`once`) stays skipped!
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply: true,
		ApplyMode: store.HomeApplyModeAlways,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout always: %v", err)
	}
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()

	rec3, err := svc.ReconcileAll(ctx)
	if err != nil || rec3.HomeLayoutsApplied != 3 {
		t.Fatalf("ReconcileAll #3 = %+v err=%v, want HomeLayoutsApplied=3", rec3, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["2:p-sarah"] != 1 || fake.sectionPushes["3:p-david"] != 1 || fake.sectionPushes["5:p-emma"] != 1 || fake.sectionPushes["6:p-noah"] != 0 {
		t.Fatalf("unexpected pushes on ReconcileAll #3: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	// 8. PushScopedHomeLayout pushes ONLY the target scope's members and records AppliedUsers.
	fake.mu.Lock()
	fake.sectionPushes = map[string]int{}
	fake.mu.Unlock()
	scopedPush, err := svc.PushScopedHomeLayout(ctx, bin.ID, subScope.ID, sarah)
	if err != nil || scopedPush.Applied != 2 || scopedPush.Failed != 0 {
		t.Fatalf("PushScopedHomeLayout sub_group = %+v err=%v", scopedPush, err)
	}
	fake.mu.Lock()
	if fake.sectionPushes["5:p-emma"] != 1 || fake.sectionPushes["6:p-noah"] != 1 || fake.sectionPushes["3:p-david"] != 0 {
		t.Fatalf("PushScopedHomeLayout hit wrong members: %+v", fake.sectionPushes)
	}
	fake.mu.Unlock()

	// 9. ApplyMemberHomeLayout applies Noah's effective layout (Personal Override).
	applyRes, err := svc.ApplyMemberHomeLayout(ctx, noah)
	if err != nil || applyRes.Applied != 1 {
		t.Fatalf("ApplyMemberHomeLayout noah = %+v err=%v", applyRes, err)
	}
	fake.mu.Lock()
	noahAfterSelf := fake.sections["6:p-noah"]
	fake.mu.Unlock()
	if len(noahAfterSelf) != 2 || noahAfterSelf[0]["section_id"] != "sec-ra" || noahAfterSelf[1]["hidden"] != true {
		t.Fatalf("ApplyMemberHomeLayout did not apply Noah's Personal Override: %+v", noahAfterSelf)
	}

	// 10. CreateMember resolves effective layout: Sub-Bin auto_apply_new_member applies even when Bin Default auto_apply=false!
	_, err = svc.SaveHomeLayout(ctx, bin.ID, sarah, HomeLayoutSaveInput{
		AutoApply: false,
		ApplyMode: store.HomeApplyModeOnce,
		Rows: []store.HomeRowConfig{
			{ID: "cw", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true},
			{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true},
		},
	})
	if err != nil {
		t.Fatalf("SaveHomeLayout disable auto_apply: %v", err)
	}
	lily, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "lily",
		Email:         "lily@example.com",
		Password:      "password123",
		AccessGroupID: 11,
	})
	if err != nil {
		t.Fatalf("CreateMember lily: %v", err)
	}
	bob, err := svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username:      "bob",
		Email:         "bob@example.com",
		Password:      "password123",
		AccessGroupID: 10,
	})
	if err != nil {
		t.Fatalf("CreateMember bob: %v", err)
	}
	fake.mu.Lock()
	lilySecs := fake.sections[lily.ID+":p-new"]
	bobSecs := fake.sections[bob.ID+":p-new"]
	fake.mu.Unlock()
	if len(lilySecs) != 2 || lilySecs[1]["hidden"] != true {
		t.Fatalf("expected new Sub-Bin member lily to auto-receive Sub-Bin layout, got %+v", lilySecs)
	}
	if len(bobSecs) != 0 {
		t.Fatalf("expected new parent member bob not to auto-receive layout when Bin auto_apply=false, got %+v", bobSecs)
	}

	// 11. Active Scheduled Home Screen takes precedence over Scoped Overrides, then restores cleanly.
	sched, err := svc.CreateScheduledHomeLayout(ctx, bin.ID, sarah, ScheduledHomeLayoutInput{
		Name:      "Winter Break",
		Enabled:   true,
		StartDate: "2026-12-20",
		EndDate:   "2026-12-31",
		Timezone:  "UTC",
		AutoPush:  false,
		Rows:      []store.HomeRowConfig{{ID: "ra", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true}},
	})
	if err != nil {
		t.Fatalf("CreateScheduledHomeLayout: %v", err)
	}
	if _, err := svc.ActivateScheduledHomeLayout(ctx, bin.ID, sched.ID, sarah); err != nil {
		t.Fatalf("ActivateScheduledHomeLayout: %v", err)
	}
	noahSchedHub, err := svc.GetMemberHub(ctx, noah)
	if err != nil || noahSchedHub.HomeLayoutSource != "Scheduled: Winter Break" || noahSchedHub.HomeLayoutApplyMode != store.HomeApplyModeOnce {
		t.Fatalf("expected scheduled layout precedence for noah, got source=%q mode=%q err=%v", noahSchedHub.HomeLayoutSource, noahSchedHub.HomeLayoutApplyMode, err)
	}
	if _, err := svc.RestoreDefaultHomeLayout(ctx, bin.ID, sarah); err != nil {
		t.Fatalf("RestoreDefaultHomeLayout: %v", err)
	}

	// 12. DeleteMember removes Noah's user ScopedHomeLayout AND strips uid=6 from AppliedUsers maps.
	if err := svc.DeleteMember(ctx, bin.ID, 6, sarah); err != nil {
		t.Fatalf("DeleteMember noah: %v", err)
	}
	storedBin, err := svc.store.GetBin(bin.ID)
	if err != nil {
		t.Fatalf("GetBin after delete: %v", err)
	}
	if _, stillApplied := storedBin.AppliedHomeUsers[6]; stillApplied {
		t.Fatal("expected deleted member removed from AppliedHomeUsers")
	}
	for _, sl := range storedBin.ScopedHomeLayouts {
		if sl.ScopeKind == "user" && sl.TargetUserID == 6 {
			t.Fatalf("expected deleted member's scoped Home layout to be cleaned up, got %+v", sl)
		}
		if _, exists := sl.AppliedUsers[6]; exists {
			t.Fatalf("expected deleted member removed from scoped AppliedUsers, got %+v", sl.AppliedUsers)
		}
	}

	// 13. DeleteScopedHomeLayout removes Sub-Bin 11 override and Emma falls back to Bin Default.
	afterDel, err := svc.DeleteScopedHomeLayout(ctx, bin.ID, subScope.ID, sarah)
	if err != nil {
		t.Fatalf("DeleteScopedHomeLayout: %v", err)
	}
	if len(afterDel.ScopedLayouts) != 0 {
		t.Fatalf("expected 0 scoped layouts remaining, got %+v", afterDel.ScopedLayouts)
	}
	emmaAfterDel, err := svc.GetMemberHub(ctx, emma)
	if err != nil || emmaAfterDel.HomeLayoutSource != "Bin Default" {
		t.Fatalf("expected emma to revert to Bin Default, got source=%q err=%v", emmaAfterDel.HomeLayoutSource, err)
	}
}
