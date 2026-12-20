package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type wave3FakeSilo struct {
	mu sync.Mutex

	groups        map[int64]siloclient.AccessGroup
	users         map[int]siloclient.AdminUser
	profiles      map[int][]siloclient.UserProfile
	collections   map[string]siloclient.PersonalCollection // "<uid>:<pid>:<cid>"
	colItems      map[string][]string                      // "<uid>:<pid>:<cid>"
	allowedTitles map[string]map[string]bool               // "<uid>:<pid>" -> itemID -> bool
	sections      map[string][]map[string]any              // "<uid>:<pid>"
	sessions      []siloclient.PlaybackSession
	history       []siloclient.PlaybackHistoryEntry
	requests      []siloclient.MediaRequest
	invitations   []siloclient.Invitation

	nextColSeq int

	// Fault injection & latency hooks
	failListProfilesForUID map[int]int
	failUpdateColStatus    int
	failRemoveItemStatus   int
	failDeleteColForIDs    map[string]int
	delayCollectionHook    func(method, path string)
	delayListReadCalls     time.Duration

	// Call counters
	listGroupsCalls       atomic.Int64
	listUsersCalls        atomic.Int64
	listSessionsCalls     atomic.Int64
	listRequestsCalls     atomic.Int64
	listInvitationsCalls  atomic.Int64
	listProfilesCalls     atomic.Int64
	listCollectionsCalls  atomic.Int64
	createCollectionCalls atomic.Int64
	updateCollectionCalls atomic.Int64
	listColItemsCalls     atomic.Int64
	addColItemsCalls      atomic.Int64
	removeColItemCalls    atomic.Int64
	deleteCollectionCalls atomic.Int64
	deletedColIDs         []string
	globalHistoryCalls    atomic.Int64
	memberHistoryCalls    atomic.Int64
	stoppedSessionIDs     []string
	approvedRequestIDs    []string
	deletedUserIDs        []int
}

func newWave3FakeSilo() *wave3FakeSilo {
	g10 := "10"
	g20 := "20"
	g30 := "30"
	return &wave3FakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Bin A Group", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100},
			20: {ID: "20", Name: "Bin B Group", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100},
			30: {ID: "30", Name: "Bin C Group", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100},
			99: {ID: "99", Name: "Unrelated Group", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			3: {ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			4: {ID: "4", Username: "emma", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1}},
			5: {ID: "5", Username: "noah", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1}},
			6: {ID: "6", Username: "binb-user", Role: "user", Enabled: true, AccessGroupID: &g20, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			7: {ID: "7", Username: "binc-user", Role: "user", Enabled: true, AccessGroupID: &g30, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {
				{ID: "p-david-1", Name: "David", IsPrimary: true},
				{ID: "p-david-2", Name: "David Kids", IsPrimary: false, IsChild: true},
			},
			4: {{ID: "p-emma", Name: "Emma", IsPrimary: true}},
			5: {{ID: "p-noah", Name: "Noah", IsPrimary: true}},
			6: {{ID: "p-binb", Name: "BinB", IsPrimary: true}},
			7: {{ID: "p-binc", Name: "BinC", IsPrimary: true}},
		},
		collections:            make(map[string]siloclient.PersonalCollection),
		colItems:               make(map[string][]string),
		allowedTitles:          make(map[string]map[string]bool),
		sections:               make(map[string][]map[string]any),
		failListProfilesForUID: make(map[int]int),
		failDeleteColForIDs:    make(map[string]int),
	}
}

func (f *wave3FakeSilo) resetCounters() {
	f.listGroupsCalls.Store(0)
	f.listUsersCalls.Store(0)
	f.listSessionsCalls.Store(0)
	f.listRequestsCalls.Store(0)
	f.listInvitationsCalls.Store(0)
	f.listProfilesCalls.Store(0)
	f.listCollectionsCalls.Store(0)
	f.createCollectionCalls.Store(0)
	f.updateCollectionCalls.Store(0)
	f.listColItemsCalls.Store(0)
	f.addColItemsCalls.Store(0)
	f.removeColItemCalls.Store(0)
	f.deleteCollectionCalls.Store(0)
	f.globalHistoryCalls.Store(0)
	f.memberHistoryCalls.Store(0)
}

func (f *wave3FakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	method := r.Method

	f.mu.Lock()
	readDelay := f.delayListReadCalls
	colHook := f.delayCollectionHook
	f.mu.Unlock()

	if strings.Contains(path, "/collections") && colHook != nil {
		colHook(method, path)
	}

	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-w3"`)
		w.WriteHeader(status)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}

	// Access groups
	if path == "/api/v2/admin/access-groups" && method == http.MethodGet {
		if readDelay > 0 {
			time.Sleep(readDelay)
		}
		f.listGroupsCalls.Add(1)
		f.mu.Lock()
		items := make([]siloclient.AccessGroup, 0, len(f.groups))
		for _, g := range f.groups {
			items = append(items, g)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return
	}
	if strings.HasPrefix(path, "/api/v2/admin/access-groups/") && method == http.MethodGet {
		gid, _ := strconv.ParseInt(strings.TrimPrefix(path, "/api/v2/admin/access-groups/"), 10, 64)
		f.mu.Lock()
		g, ok := f.groups[gid]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"error": "group not found"})
			return
		}
		writeJSON(http.StatusOK, g)
		return
	}

	// Users list
	if path == "/api/v2/admin/users" && method == http.MethodGet {
		if readDelay > 0 {
			time.Sleep(readDelay)
		}
		f.listUsersCalls.Add(1)
		f.mu.Lock()
		items := make([]siloclient.AdminUser, 0, len(f.users))
		for _, u := range f.users {
			items = append(items, u)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return
	}

	// Sessions
	if path == "/api/v2/admin/sessions" && method == http.MethodGet {
		if readDelay > 0 {
			time.Sleep(readDelay)
		}
		f.listSessionsCalls.Add(1)
		f.mu.Lock()
		items := slices.Clone(f.sessions)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return
	}
	if strings.HasPrefix(path, "/api/v2/admin/sessions/") && strings.HasSuffix(path, "/terminate") && method == http.MethodPost {
		sid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v2/admin/sessions/"), "/terminate")
		f.mu.Lock()
		f.stoppedSessionIDs = append(f.stoppedSessionIDs, sid)
		kept := make([]siloclient.PlaybackSession, 0, len(f.sessions))
		for _, s := range f.sessions {
			if s.SessionID != sid {
				kept = append(kept, s)
			}
		}
		f.sessions = kept
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return
	}
	if strings.HasPrefix(path, "/api/v2/admin/sessions/") && strings.HasSuffix(path, "/message") && method == http.MethodPost {
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return
	}

	// Playback history
	if path == "/api/v2/admin/playback-history" && method == http.MethodGet {
		rawUID := strings.TrimSpace(r.URL.Query().Get("user_id"))
		uid, _ := strconv.Atoi(rawUID)
		if uid == 0 {
			f.globalHistoryCalls.Add(1)
		} else {
			f.memberHistoryCalls.Add(1)
		}
		f.mu.Lock()
		out := make([]siloclient.PlaybackHistoryEntry, 0)
		for _, h := range f.history {
			if uid == 0 || h.NumericUserID() == uid {
				out = append(out, h)
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": out})
		return
	}

	// Requests
	if path == "/api/v2/admin/requests" && method == http.MethodGet {
		if readDelay > 0 {
			time.Sleep(readDelay)
		}
		f.listRequestsCalls.Add(1)
		f.mu.Lock()
		items := slices.Clone(f.requests)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return
	}
	if strings.HasPrefix(path, "/api/v2/admin/requests/") && strings.HasSuffix(path, "/approve") && method == http.MethodPost {
		rid := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v2/admin/requests/"), "/approve")
		f.mu.Lock()
		f.approvedRequestIDs = append(f.approvedRequestIDs, rid)
		for i := range f.requests {
			if f.requests[i].ID == rid {
				f.requests[i].Status = "approved"
				f.requests[i].State = "approved"
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return
	}

	// Invitations
	if path == "/api/v2/admin/invitations" && method == http.MethodGet {
		if readDelay > 0 {
			time.Sleep(readDelay)
		}
		f.listInvitationsCalls.Add(1)
		f.mu.Lock()
		items := slices.Clone(f.invitations)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return
	}

	// User detail & sub-resources (/api/v2/admin/users/{uid}...)
	if strings.HasPrefix(path, "/api/v2/admin/users/") {
		rest := strings.TrimPrefix(path, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])

		if len(parts) == 1 {
			switch method {
			case http.MethodGet:
				f.mu.Lock()
				u, ok := f.users[uid]
				f.mu.Unlock()
				if !ok {
					writeJSON(http.StatusNotFound, map[string]any{"error": "user not found"})
					return
				}
				writeJSON(http.StatusOK, u)
				return
			case http.MethodPut:
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.mu.Lock()
				u, ok := f.users[uid]
				if ok {
					if en, ok2 := body["enabled"].(bool); ok2 {
						u.Enabled = en
					}
					if dl, ok2 := body["download_allowed"].(bool); ok2 {
						u.DownloadAllowed = &dl
					} else if _, exists := body["download_allowed"]; exists && body["download_allowed"] == nil {
						u.DownloadAllowed = nil
					}
					if ms, ok2 := body["max_streams"].(float64); ok2 {
						v := int(ms)
						u.MaxStreams = &v
					} else if _, exists := body["max_streams"]; exists && body["max_streams"] == nil {
						u.MaxStreams = nil
					}
					f.users[uid] = u
				}
				f.mu.Unlock()
				writeJSON(http.StatusOK, map[string]any{"ok": true})
				return
			case http.MethodDelete:
				f.mu.Lock()
				f.deletedUserIDs = append(f.deletedUserIDs, uid)
				delete(f.users, uid)
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
		}

		// /users/{uid}/profiles
		if len(parts) == 2 && parts[1] == "profiles" && method == http.MethodGet {
			f.listProfilesCalls.Add(1)
			f.mu.Lock()
			failCode := f.failListProfilesForUID[uid]
			profs := slices.Clone(f.profiles[uid])
			f.mu.Unlock()
			if failCode > 0 {
				writeJSON(failCode, map[string]any{"error": fmt.Sprintf("injected profile list failure (%d)", failCode)})
				return
			}
			writeJSON(http.StatusOK, map[string]any{"items": profs})
			return
		}

		// /users/{uid}/profiles/{pid}/...
		if len(parts) >= 4 && parts[1] == "profiles" {
			pid := parts[2]
			sub := parts[3:]

			// Allowed titles
			if len(sub) == 1 && sub[0] == "allowed-titles" && method == http.MethodGet {
				f.mu.Lock()
				pk := fmt.Sprintf("%d:%s", uid, pid)
				items := make([]map[string]any, 0)
				for id, ok := range f.allowedTitles[pk] {
					if ok {
						items = append(items, map[string]any{"item_id": id})
					}
				}
				f.mu.Unlock()
				writeJSON(http.StatusOK, map[string]any{"items": items})
				return
			}
			if len(sub) == 2 && sub[0] == "allowed-titles" {
				itemID := sub[1]
				pk := fmt.Sprintf("%d:%s", uid, pid)
				f.mu.Lock()
				if f.allowedTitles[pk] == nil {
					f.allowedTitles[pk] = make(map[string]bool)
				}
				if method == http.MethodPut {
					f.allowedTitles[pk][itemID] = true
				} else if method == http.MethodDelete {
					delete(f.allowedTitles[pk], itemID)
				}
				f.mu.Unlock()
				writeJSON(http.StatusOK, map[string]any{"ok": true})
				return
			}

			// Sections
			if len(sub) == 2 && sub[0] == "sections" && sub[1] == "settings" && method == http.MethodGet {
				writeJSON(http.StatusOK, map[string]any{
					"items": []siloclient.ProfileSectionSetting{
						{ID: "continue_watching", Title: "Continue Watching", SectionType: "continue_watching"},
						{ID: "recently_added", Title: "Recently Added", SectionType: "recently_added"},
					},
				})
				return
			}
			if len(sub) == 1 && sub[0] == "sections" && method == http.MethodPut {
				var body struct {
					Sections []map[string]any `json:"sections"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.mu.Lock()
				f.sections[fmt.Sprintf("%d:%s", uid, pid)] = body.Sections
				f.mu.Unlock()
				writeJSON(http.StatusOK, map[string]any{"ok": true})
				return
			}

			// Collections
			if len(sub) == 1 && sub[0] == "collections" {
				switch method {
				case http.MethodGet:
					f.listCollectionsCalls.Add(1)
					prefix := fmt.Sprintf("%d:%s:", uid, pid)
					f.mu.Lock()
					items := make([]siloclient.PersonalCollection, 0)
					for k, c := range f.collections {
						if strings.HasPrefix(k, prefix) {
							c.ItemCount = len(f.colItems[k])
							items = append(items, c)
						}
					}
					f.mu.Unlock()
					writeJSON(http.StatusOK, map[string]any{"items": items})
					return
				case http.MethodPost:
					f.createCollectionCalls.Add(1)
					var body struct {
						Name           string `json:"name"`
						Description    string `json:"description"`
						CollectionType string `json:"collection_type"`
						IsShared       bool   `json:"is_shared"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					f.mu.Lock()
					f.nextColSeq++
					cid := fmt.Sprintf("col-m-%d", f.nextColSeq)
					pc := siloclient.PersonalCollection{
						ID:               cid,
						ProfileID:        pid,
						CreatorProfileID: pid,
						Name:             body.Name,
						Description:      body.Description,
						CollectionType:   body.CollectionType,
						IsShared:         body.IsShared,
					}
					k := fmt.Sprintf("%d:%s:%s", uid, pid, cid)
					f.collections[k] = pc
					f.colItems[k] = []string{}
					f.mu.Unlock()
					writeJSON(http.StatusCreated, pc)
					return
				}
			}

			if len(sub) == 2 && sub[0] == "collections" {
				cid := sub[1]
				k := fmt.Sprintf("%d:%s:%s", uid, pid, cid)
				switch method {
				case http.MethodGet:
					f.mu.Lock()
					pc, ok := f.collections[k]
					f.mu.Unlock()
					if !ok {
						writeJSON(http.StatusNotFound, map[string]any{"error": "collection not found"})
						return
					}
					writeJSON(http.StatusOK, pc)
					return
				case http.MethodPatch:
					f.updateCollectionCalls.Add(1)
					f.mu.Lock()
					failCode := f.failUpdateColStatus
					pc, ok := f.collections[k]
					f.mu.Unlock()
					if failCode > 0 {
						writeJSON(failCode, map[string]any{"error": fmt.Sprintf("injected update failure (%d)", failCode)})
						return
					}
					if !ok {
						writeJSON(http.StatusNotFound, map[string]any{"error": "collection not found"})
						return
					}
					var body struct {
						Name        string `json:"name"`
						Description string `json:"description"`
						IsShared    bool   `json:"is_shared"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					f.mu.Lock()
					pc.Name = body.Name
					pc.Description = body.Description
					pc.IsShared = body.IsShared
					f.collections[k] = pc
					f.mu.Unlock()
					writeJSON(http.StatusOK, pc)
					return
				case http.MethodDelete:
					f.deleteCollectionCalls.Add(1)
					f.mu.Lock()
					failCode := f.failDeleteColForIDs[cid]
					if failCode == 0 {
						failCode = f.failDeleteColForIDs["*"]
					}
					if failCode > 0 {
						f.mu.Unlock()
						writeJSON(failCode, map[string]any{"error": fmt.Sprintf("injected delete failure (%d)", failCode)})
						return
					}
					if _, ok := f.collections[k]; !ok {
						f.mu.Unlock()
						writeJSON(http.StatusNotFound, map[string]any{"error": "not found"})
						return
					}
					delete(f.collections, k)
					delete(f.colItems, k)
					f.deletedColIDs = append(f.deletedColIDs, cid)
					f.mu.Unlock()
					writeJSON(http.StatusNoContent, nil)
					return
				}
			}

			if len(sub) == 3 && sub[0] == "collections" && sub[2] == "items" && method == http.MethodGet {
				cid := sub[1]
				k := fmt.Sprintf("%d:%s:%s", uid, pid, cid)
				f.listColItemsCalls.Add(1)
				f.mu.Lock()
				ids := slices.Clone(f.colItems[k])
				f.mu.Unlock()
				items := make([]map[string]any, 0, len(ids))
				for _, id := range ids {
					items = append(items, map[string]any{"media_item_id": id, "title": id})
				}
				writeJSON(http.StatusOK, map[string]any{"items": items})
				return
			}

			if len(sub) == 4 && sub[0] == "collections" && sub[2] == "items" && sub[3] == "batch" && method == http.MethodPut {
				cid := sub[1]
				k := fmt.Sprintf("%d:%s:%s", uid, pid, cid)
				f.addColItemsCalls.Add(1)
				var body struct {
					ItemIDs []string `json:"item_ids"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				f.mu.Lock()
				cur := f.colItems[k]
				added := make([]string, 0)
				already := make([]string, 0)
				for _, id := range body.ItemIDs {
					if slices.Contains(cur, id) {
						already = append(already, id)
					} else {
						cur = append(cur, id)
						added = append(added, id)
					}
				}
				f.colItems[k] = cur
				f.mu.Unlock()
				writeJSON(http.StatusOK, map[string]any{"added": added, "already_present": already, "skipped": []any{}})
				return
			}

			if len(sub) == 4 && sub[0] == "collections" && sub[2] == "items" && method == http.MethodDelete {
				cid := sub[1]
				itemID := sub[3]
				k := fmt.Sprintf("%d:%s:%s", uid, pid, cid)
				f.removeColItemCalls.Add(1)
				f.mu.Lock()
				failCode := f.failRemoveItemStatus
				if failCode > 0 {
					f.mu.Unlock()
					writeJSON(failCode, map[string]any{"error": fmt.Sprintf("injected remove failure (%d)", failCode)})
					return
				}
				cur := f.colItems[k]
				next := make([]string, 0, len(cur))
				for _, id := range cur {
					if id != itemID {
						next = append(next, id)
					}
				}
				f.colItems[k] = next
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
		}
	}

	writeJSON(http.StatusNotFound, map[string]any{"error": "unhandled wave3 fake route: " + method + " " + path})
}

func setupWave3Service(t *testing.T, baseNow time.Time) (*Service, *wave3FakeSilo, store.Bin, func(time.Time)) {
	t.Helper()
	fake := newWave3FakeSilo()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	var nowMu sync.RWMutex
	now := baseNow
	svc.nowFn = func() time.Time {
		nowMu.RLock()
		defer nowMu.RUnlock()
		return now
	}
	setNow := func(next time.Time) {
		nowMu.Lock()
		now = next
		nowMu.Unlock()
	}

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Family A",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            10,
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
	return svc, fake, bin, setNow
}

// ============================================================================
// F18: Never Adopt Personal Collections by Display Name
// ============================================================================

func TestWave3F18_NeverAdoptPersonalCollectionByDisplayName(t *testing.T) {
	baseNow := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Seed David's personal collection named "Favorites" with his own items & description.
	personalKey := "3:p-david-1:col-personal-fav"
	fake.mu.Lock()
	fake.collections[personalKey] = siloclient.PersonalCollection{
		ID:               "col-personal-fav",
		ProfileID:        "p-david-1",
		CreatorProfileID: "p-david-1",
		Name:             "Favorites",
		Description:      "David's personal movies",
		CollectionType:   "manual",
	}
	fake.colItems[personalKey] = []string{"movie:personal-1", "movie:personal-2"}
	fake.mu.Unlock()

	// 1. Create shared collection #1 also titled "Favorites".
	col1, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:       "Favorites",
		Description: "Shared family favorites #1",
		ItemIDs:     []string{"movie:shared-1"},
	})
	if err != nil {
		t.Fatalf("CreateCollection #1: %v", err)
	}
	m1 := col1.Mirrors["3:p-david-1"]
	if m1.CollectionID == "" || m1.CollectionID == "col-personal-fav" {
		t.Fatalf("shared collection adopted personal collection! mirror=%+v", m1)
	}

	// Personal collection must remain 100% untouched.
	fake.mu.Lock()
	pers := fake.collections[personalKey]
	persItems := slices.Clone(fake.colItems[personalKey])
	mirror1Col := fake.collections["3:p-david-1:"+m1.CollectionID]
	fake.mu.Unlock()
	if pers.Description != "David's personal movies" || !slices.Equal(persItems, []string{"movie:personal-1", "movie:personal-2"}) {
		t.Fatalf("personal Favorites was mutated! col=%+v items=%v", pers, persItems)
	}
	if !hasExactMirrorOwnershipTag(mirror1Col.Description, bin.ID, col1.ID) || mirror1Col.IsShared {
		t.Fatalf("expected plugin ownership tag and is_shared=false on mirror #1, got %+v", mirror1Col)
	}

	// 2. Create a SECOND shared collection ALSO titled "Favorites" -> must get its OWN distinct mirror!
	col2, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:       "Favorites",
		Description: "Shared family favorites #2",
		ItemIDs:     []string{"movie:shared-2"},
	})
	if err != nil {
		t.Fatalf("CreateCollection #2: %v", err)
	}
	m2 := col2.Mirrors["3:p-david-1"]
	if m2.CollectionID == "" || m2.CollectionID == "col-personal-fav" || m2.CollectionID == m1.CollectionID {
		t.Fatalf("second same-title shared collection collided with personal or first mirror! m1=%q m2=%q", m1.CollectionID, m2.CollectionID)
	}
	fake.mu.Lock()
	m1Items := slices.Clone(fake.colItems["3:p-david-1:"+m1.CollectionID])
	m2Items := slices.Clone(fake.colItems["3:p-david-1:"+m2.CollectionID])
	fake.mu.Unlock()
	if !slices.Equal(m1Items, []string{"movie:shared-1"}) || !slices.Equal(m2Items, []string{"movie:shared-2"}) {
		t.Fatalf("distinct same-title mirrors corrupted each other: m1=%v m2=%v", m1Items, m2Items)
	}

	// 3. Delete shared collection #1 -> ONLY mirror #1 is deleted; personal collection & mirror #2 untouched!
	if _, err := svc.DeleteCollectionWithResult(ctx, bin.ID, col1.ID, true, sarah); err != nil {
		t.Fatalf("DeleteCollectionWithResult #1: %v", err)
	}
	fake.mu.Lock()
	_, m1Exists := fake.collections["3:p-david-1:"+m1.CollectionID]
	persAfter, persExists := fake.collections[personalKey]
	persItemsAfter := slices.Clone(fake.colItems[personalKey])
	_, m2Exists := fake.collections["3:p-david-1:"+m2.CollectionID]
	fake.mu.Unlock()
	if m1Exists {
		t.Fatalf("expected mirror #1 %q deleted", m1.CollectionID)
	}
	if !persExists || persAfter.Description != "David's personal movies" || !slices.Equal(persItemsAfter, []string{"movie:personal-1", "movie:personal-2"}) {
		t.Fatalf("personal collection damaged after shared collection delete: exists=%v col=%+v items=%v", persExists, persAfter, persItemsAfter)
	}
	if !m2Exists {
		t.Fatalf("expected second shared collection mirror %q untouched", m2.CollectionID)
	}

	// 4. Clearing saved mirror metadata for col2 re-adopts ONLY its exact tagged mirror (never personal).
	if _, err := svc.store.UpdateCollection(bin.ID, col2.ID, func(c *store.SharedCollection) error {
		c.Mirrors = map[string]store.MirrorState{}
		return nil
	}); err != nil {
		t.Fatalf("clear mirrors: %v", err)
	}
	fake.resetCounters()
	resynced2, err := svc.SyncCollection(ctx, bin.ID, col2.ID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection col2 recovery: %v", err)
	}
	if resynced2.Mirrors["3:p-david-1"].CollectionID != m2.CollectionID {
		t.Fatalf("expected col2 to recover exact tagged mirror %q, got %q", m2.CollectionID, resynced2.Mirrors["3:p-david-1"].CollectionID)
	}
}

// ============================================================================
// F19: Retargeting & Failed Profile Reads Never Abandon Mirrors
// ============================================================================

func TestWave3F19_RetargetingCleanupAndFailedProfileReads(t *testing.T) {
	baseNow := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Create collection targeting ALL profiles (Sarah, David-1, David-2, Emma, Noah).
	col, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Movie Night",
		ItemIDs:           []string{"movie:a"},
		TargetProfileMode: store.CollectionProfileModeAll,
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	david1ColID := col.Mirrors["3:p-david-1"].CollectionID
	david2ColID := col.Mirrors["3:p-david-2"].CollectionID
	emmaColID := col.Mirrors["4:p-emma"].CollectionID
	noahColID := col.Mirrors["5:p-noah"].CollectionID
	if david1ColID == "" || david2ColID == "" || emmaColID == "" || noahColID == "" {
		t.Fatalf("expected mirrors for all targeted profiles, got %+v", col.Mirrors)
	}

	// Move Noah (user 5) OUT of the Bin to unrelated group 99 to test boundary safety!
	g99 := "99"
	fake.mu.Lock()
	noah := fake.users[5]
	noah.AccessGroupID = &g99
	fake.users[5] = noah
	// Inject HTTP 500 when deleting Emma's mirror so we verify durable tombstone queueing.
	fake.failDeleteColForIDs[emmaColID] = http.StatusInternalServerError
	fake.mu.Unlock()

	// Part A: Retarget from "all" to ONLY David's primary profile ("specific": ["3:p-david-1"]).
	retargeted, err := svc.UpdateCollection(ctx, bin.ID, col.ID, sarah, SharedCollectionInput{
		Title:             "Movie Night",
		ItemIDs:           []string{"movie:a"},
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"3:p-david-1"},
	})
	if err != nil {
		t.Fatalf("UpdateCollection retarget: %v", err)
	}
	if len(retargeted.Mirrors) != 1 || retargeted.Mirrors["3:p-david-1"].CollectionID != david1ColID {
		t.Fatalf("expected only 3:p-david-1 mirror retained, got %+v", retargeted.Mirrors)
	}
	fake.mu.Lock()
	_, david2StillExists := fake.collections["3:p-david-2:"+david2ColID]
	_, emmaStillExists := fake.collections["4:p-emma:"+emmaColID]
	_, noahStillExists := fake.collections["5:p-noah:"+noahColID]
	fake.mu.Unlock()
	if david2StillExists {
		t.Fatalf("expected excluded profile mirror 3:p-david-2 (%q) to be deleted upstream", david2ColID)
	}
	if !emmaStillExists {
		t.Fatalf("expected emma mirror (%q) still present upstream due to injected 500", emmaColID)
	}
	if !noahStillExists {
		t.Fatalf("moved-out account Noah's mirror (%q) must NOT be deleted across new authorization boundary", noahColID)
	}

	// Verify durable PendingMirrorCleanup tombstone retained Emma's exact remote ID & error!
	pending := svc.store.ListPendingMirrorCleanups(bin.ID)
	if len(pending) != 1 || pending[0].RemoteCollectionID != emmaColID || pending[0].UserID != 4 || pending[0].LastError == "" {
		t.Fatalf("expected 1 durable PendingMirrorCleanup for emma (%q), got %+v", emmaColID, pending)
	}

	// Clear 500 and run cleanup sweep -> Emma's exact mirror is deleted upstream and tombstone cleared!
	fake.mu.Lock()
	delete(fake.failDeleteColForIDs, emmaColID)
	fake.mu.Unlock()
	cleaned := svc.SweepPendingMirrorCleanups(ctx)
	if cleaned != 1 {
		t.Fatalf("expected 1 mirror cleaned on retry sweep, got %d", cleaned)
	}
	if rem := svc.store.ListPendingMirrorCleanups(bin.ID); len(rem) != 0 {
		t.Fatalf("expected 0 pending cleanups after retry, got %+v", rem)
	}
	fake.mu.Lock()
	_, emmaAfterRetry := fake.collections["4:p-emma:"+emmaColID]
	fake.mu.Unlock()
	if emmaAfterRetry {
		t.Fatalf("expected emma mirror %q deleted after retry sweep", emmaColID)
	}

	// Part B: Inject HTTP 500 on ListUserProfiles for David -> mirror metadata MUST be preserved intact!
	fake.mu.Lock()
	fake.failListProfilesForUID[3] = http.StatusInternalServerError
	fake.mu.Unlock()

	failedSync, err := svc.SyncCollection(ctx, bin.ID, col.ID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection with profile 500 returned hard error: %v", err)
	}
	preserved, ok := failedSync.Mirrors["3:p-david-1"]
	if !ok || preserved.CollectionID != david1ColID {
		t.Fatalf("transient ListUserProfiles 500 dropped/abandoned mirror! mirrors=%+v", failedSync.Mirrors)
	}
	if preserved.LastError == "" || failedSync.LastSyncSummary == nil || !failedSync.LastSyncSummary.PartialFailure {
		t.Fatalf("expected transient profile read failure surfaced in mirror & summary, got mirror=%+v summary=%+v", preserved, failedSync.LastSyncSummary)
	}
	fake.mu.Lock()
	_, david1StillExists := fake.collections["3:p-david-1:"+david1ColID]
	fake.mu.Unlock()
	if !david1StillExists {
		t.Fatalf("david's mirror must not be deleted on transient profile list 500")
	}
}

// ============================================================================
// F20: Collection Sync and Cleanup Surface Upstream Failures
// ============================================================================

func TestWave3F20_CollectionSyncAndCleanupSurfaceUpstreamFailures(t *testing.T) {
	baseNow := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	col, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:             "Sci-Fi",
		ItemIDs:           []string{"movie:dune", "movie:arrival"},
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"3:p-david-1", "4:p-emma"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	davidMirrorID := col.Mirrors["3:p-david-1"].CollectionID
	emmaMirrorID := col.Mirrors["4:p-emma"].CollectionID

	// (a) Inject HTTP 429 on UpdateProfileCollection (rename/description).
	fake.mu.Lock()
	fake.failUpdateColStatus = http.StatusTooManyRequests
	fake.mu.Unlock()

	upd1, err := svc.UpdateCollection(ctx, bin.ID, col.ID, sarah, SharedCollectionInput{
		Title:             "Sci-Fi Renamed",
		ItemIDs:           []string{"movie:dune", "movie:arrival"},
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"3:p-david-1", "4:p-emma"},
	})
	if err != nil {
		t.Fatalf("UpdateCollection under 429: %v", err)
	}
	if upd1.LastSyncSummary == nil || !upd1.LastSyncSummary.PartialFailure || upd1.LastSyncSummary.FailedMirrors != 2 {
		t.Fatalf("expected 429 update failure surfaced in LastSyncSummary, got %+v", upd1.LastSyncSummary)
	}
	for _, k := range []string{"3:p-david-1", "4:p-emma"} {
		ms := upd1.Mirrors[k]
		if !strings.Contains(ms.LastError, "429") || ms.LastErrorAt == nil || ms.ContentFingerprint != "" {
			t.Fatalf("expected 429 error + LastErrorAt + empty fingerprint on %s, got %+v", k, ms)
		}
	}

	// Clear update 429 and inject HTTP 500 on RemoveProfileCollectionItem.
	fake.mu.Lock()
	fake.failUpdateColStatus = 0
	fake.failRemoveItemStatus = http.StatusInternalServerError
	fake.mu.Unlock()

	// (b) Remove movie:arrival from shared collection while upstream remove returns 500.
	upd2, err := svc.UpdateCollection(ctx, bin.ID, col.ID, sarah, SharedCollectionInput{
		Title:             "Sci-Fi Renamed",
		ItemIDs:           []string{"movie:dune"},
		TargetProfileMode: store.CollectionProfileModeSpecific,
		TargetProfileKeys: []string{"3:p-david-1", "4:p-emma"},
	})
	if err != nil {
		t.Fatalf("UpdateCollection remove-item under 500: %v", err)
	}
	if upd2.LastSyncSummary == nil || !upd2.LastSyncSummary.PartialFailure || upd2.LastSyncSummary.FailedMirrors != 2 {
		t.Fatalf("expected remove-item 500 surfaced in LastSyncSummary, got %+v", upd2.LastSyncSummary)
	}
	for _, k := range []string{"3:p-david-1", "4:p-emma"} {
		ms := upd2.Mirrors[k]
		if !strings.Contains(ms.LastError, "remove item movie:arrival") || ms.ContentFingerprint != "" {
			t.Fatalf("expected remove-item failure surfaced & fingerprint cleared on %s, got %+v", k, ms)
		}
	}
	// Verify upstream still has movie:arrival and clearing 500 + SyncCollection removes it cleanly.
	fake.mu.Lock()
	fake.failRemoveItemStatus = 0
	fake.mu.Unlock()
	upd3, err := svc.SyncCollection(ctx, bin.ID, col.ID, sarah)
	if err != nil {
		t.Fatalf("SyncCollection recovery: %v", err)
	}
	if upd3.LastSyncSummary == nil || upd3.LastSyncSummary.PartialFailure || upd3.LastSyncSummary.FailedMirrors != 0 {
		t.Fatalf("expected healthy sync after clearing 500, got %+v", upd3.LastSyncSummary)
	}
	fake.mu.Lock()
	davidItems := slices.Clone(fake.colItems["3:p-david-1:"+davidMirrorID])
	fake.mu.Unlock()
	if !slices.Equal(davidItems, []string{"movie:dune"}) {
		t.Fatalf("expected movie:arrival cleanly removed on retry, got %v", davidItems)
	}

	// (c) Inject HTTP 500 on DeleteProfileCollection for Emma during DeleteCollectionWithResult.
	fake.mu.Lock()
	fake.failDeleteColForIDs[emmaMirrorID] = http.StatusInternalServerError
	fake.mu.Unlock()

	delRes, err := svc.DeleteCollectionWithResult(ctx, bin.ID, col.ID, true, sarah)
	if err != nil {
		t.Fatalf("DeleteCollectionWithResult: %v", err)
	}
	if !delRes.PartialCleanupFailure || delRes.DeletedMirrors != 1 || delRes.FailedMirrors != 1 || delRes.PendingCleanupCount != 1 || len(delRes.CleanupErrors) != 1 {
		t.Fatalf("expected explicit partial cleanup telemetry, got %+v", delRes)
	}
	// Verify durable tombstone retained Emma's exact remote mirror ID!
	pending := svc.store.ListPendingMirrorCleanups(bin.ID)
	if len(pending) != 1 || pending[0].RemoteCollectionID != emmaMirrorID || pending[0].Reason != "collection_deleted" {
		t.Fatalf("expected durable tombstone for %q, got %+v", emmaMirrorID, pending)
	}

	// Clear 500 and retry cleanup -> deletes the exact remaining remote mirror ID!
	fake.mu.Lock()
	delete(fake.failDeleteColForIDs, emmaMirrorID)
	fake.mu.Unlock()
	if cleaned := svc.SweepPendingMirrorCleanups(ctx); cleaned != 1 {
		t.Fatalf("expected SweepPendingMirrorCleanups to delete 1 remaining mirror, got %d", cleaned)
	}
	fake.mu.Lock()
	_, emmaLeft := fake.collections["4:p-emma:"+emmaMirrorID]
	fake.mu.Unlock()
	if emmaLeft || len(svc.store.ListPendingMirrorCleanups(bin.ID)) != 0 {
		t.Fatalf("expected emma mirror %q deleted and tombstones empty", emmaMirrorID)
	}
}

// ============================================================================
// F21: Background Jobs Reload Fresh Bin State & Verify Existence Under Lock
// ============================================================================

func TestWave3F21_BackgroundJobsReloadFreshBinStateAfterAcquiringLock(t *testing.T) {
	baseNow := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// --- Scenario (a): Lifecycle expiry sweep vs concurrent guest expiry extension ---
	expiredAt := baseNow.Add(-1 * time.Hour)
	if _, err := svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		if p.MemberLifecycles == nil {
			p.MemberLifecycles = make(map[int]store.MemberLifecycle)
		}
		p.MemberLifecycles[4] = store.MemberLifecycle{
			ExpiresAt:    &expiredAt,
			ExpiryAction: "delete",
			Note:         "Expiring guest Emma",
		}
		return nil
	}); err != nil {
		t.Fatalf("seed expired guest lifecycle: %v", err)
	}

	lcEntered := make(chan struct{})
	lcResume := make(chan struct{})
	svc.setBeforeBackgroundBinLockHook(func(jobKind, binID string) {
		if jobKind == "lifecycle" && binID == bin.ID {
			close(lcEntered)
			<-lcResume
		}
	})

	lcDone := make(chan LifecycleSweepResult, 1)
	go func() {
		res, _ := svc.SweepAllLifecycles(ctx)
		lcDone <- res
	}()

	<-lcEntered
	// While lifecycle sweep is paused between ListBins() and lockBin(), extend Emma's expiry by +7 days!
	extended := baseNow.Add(7 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{
		ExpiresAt:    &extended,
		ExpiryAction: "delete",
	}); err != nil {
		t.Fatalf("extend guest expiry: %v", err)
	}
	close(lcResume)
	lcRes := <-lcDone
	svc.setBeforeBackgroundBinLockHook(nil)

	fake.mu.Lock()
	deletedUsers := slices.Clone(fake.deletedUserIDs)
	_, emmaStillInSilo := fake.users[4]
	fake.mu.Unlock()
	if lcRes.ExpiredDeleted != 0 || len(deletedUsers) != 0 || !emmaStillInSilo {
		t.Fatalf("stale lifecycle sweep deleted extended guest! res=%+v deleted=%v emmaExists=%v", lcRes, deletedUsers, emmaStillInSilo)
	}

	// --- Scenario (b): Request auto-moderation sweep vs concurrent rule deletion ---
	autoRule, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:      "Auto-approve movies",
		Enabled:   true,
		Priority:  1,
		Action:    "approve",
		ScopeKind: "bin",
		MediaType: "movie",
	})
	if err != nil {
		t.Fatalf("CreateRequestAutoRule: %v", err)
	}
	fake.mu.Lock()
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-f21", RequestedByUserID: "3", Title: "Interstellar", MediaType: "movie", Status: "pending", State: "pending", Outcome: "active"},
	}
	fake.mu.Unlock()

	autoEntered := make(chan struct{})
	autoResume := make(chan struct{})
	svc.setBeforeBackgroundBinLockHook(func(jobKind, binID string) {
		if jobKind == "request_auto" && binID == bin.ID {
			close(autoEntered)
			<-autoResume
		}
	})
	autoDone := make(chan int, 1)
	go func() {
		approved, _ := svc.evaluateAllBinRequestAutoRules(ctx)
		autoDone <- approved
	}()

	<-autoEntered
	// While paused between ListBins() and lockBin(), delete the automation rule!
	if err := svc.DeleteRequestAutoRule(ctx, bin.ID, autoRule.ID, sarah); err != nil {
		t.Fatalf("DeleteRequestAutoRule: %v", err)
	}
	close(autoResume)
	approved := <-autoDone
	svc.setBeforeBackgroundBinLockHook(nil)

	fake.mu.Lock()
	approvedReqs := slices.Clone(fake.approvedRequestIDs)
	fake.mu.Unlock()
	if approved != 0 || len(approvedReqs) != 0 {
		t.Fatalf("stale request automation fired deleted rule! approved=%d ids=%v", approved, approvedReqs)
	}

	// --- Scenario (c): ReconcileAll vs concurrent Bin deletion ---
	if _, err := svc.CreateCollection(ctx, bin.ID, sarah, SharedCollectionInput{
		Title:   "Before Delete",
		ItemIDs: []string{"movie:x"},
	}); err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	fake.resetCounters()

	recEntered := make(chan struct{})
	recResume := make(chan struct{})
	svc.setBeforeBackgroundBinLockHook(func(jobKind, binID string) {
		if jobKind == "reconcile" && binID == bin.ID {
			close(recEntered)
			<-recResume
		}
	})
	recDone := make(chan ReconcileSummary, 1)
	go func() {
		sum, _ := svc.ReconcileAll(ctx)
		recDone <- sum
	}()

	<-recEntered
	// Delete the Bin while ReconcileAll is paused between ListBins() and lockBin()!
	if err := svc.DeleteBin(ctx, owner, bin.ID); err != nil {
		t.Fatalf("DeleteBin: %v", err)
	}
	close(recResume)
	recSum := <-recDone
	svc.setBeforeBackgroundBinLockHook(nil)

	if recSum.BinsProcessed != 0 || recSum.CollectionsSynced != 0 {
		t.Fatalf("deleted Bin should not be processed by ReconcileAll, got %+v", recSum)
	}
	if fake.createCollectionCalls.Load() != 0 || fake.updateCollectionCalls.Load() != 0 || fake.addColItemsCalls.Load() != 0 {
		t.Fatalf("deleted Bin performed upstream collection mutations! create=%d update=%d add=%d",
			fake.createCollectionCalls.Load(), fake.updateCollectionCalls.Load(), fake.addColItemsCalls.Load())
	}
	if _, err := svc.store.GetBin(bin.ID); err != store.ErrBinNotFound {
		t.Fatalf("deleted Bin was resurrected in store! err=%v", err)
	}
}

// ============================================================================
// F22: Independent Safety-Critical Scheduler & Async Non-Blocking Webhooks
// ============================================================================

func TestWave3F22_IndependentSchedulerAndNonBlockingWebhookQueue(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
	svc, fake, binA, setNow := setupWave3Service(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Create Bin B (will have an expired timed pass) & Bin C (will have an exceeded Time Rule quota).
	binB, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Bin B",
		AccessGroupID:    20,
		ManagerUserIDs:   []int{6},
		MaxAccounts:      5,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin B: %v", err)
	}
	binC, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Bin C",
		AccessGroupID:    30,
		ManagerUserIDs:   []int{7},
		MaxAccounts:      5,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin C: %v", err)
	}

	// Set up a stalled webhook server that blocks every delivery for 2.5s (or until release/cancel).
	whRelease := make(chan struct{})
	var whReleaseOnce sync.Once
	releaseWebhooks := func() { whReleaseOnce.Do(func() { close(whRelease) }) }
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-whRelease:
		case <-r.Context().Done():
		case <-time.After(2500 * time.Millisecond):
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(func() {
		releaseWebhooks()
		_ = svc.Close()
		whSrv.Close()
	})
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	// Attach stalled webhook destinations to Bin B (timed_pass) and Bin C (time_stop).
	if _, err := svc.CreateWebhookDestination(ctx, binB.ID, owner, WebhookDestinationInput{
		Name: "Slow B Hook", Type: "generic", URL: whSrv.URL + "/slow-b", Enabled: true,
		Events: []string{WebhookEventTimedPass}, WeeklyDigestTimezone: "UTC",
	}); err != nil {
		t.Fatalf("create slow webhook B: %v", err)
	}
	if _, err := svc.CreateWebhookDestination(ctx, binC.ID, owner, WebhookDestinationInput{
		Name: "Slow C Hook", Type: "generic", URL: whSrv.URL + "/slow-c", Enabled: true,
		Events: []string{WebhookEventTimeStop}, WeeklyDigestTimezone: "UTC",
	}); err != nil {
		t.Fatalf("create slow webhook C: %v", err)
	}

	// Seed Bin A with a shared collection that will stall during ReconcileAll.
	if _, err := svc.CreateCollection(ctx, binA.ID, sarah, SharedCollectionInput{
		Title:   "Slow Collection",
		ItemIDs: []string{"movie:slow"},
	}); err != nil {
		t.Fatalf("CreateCollection A: %v", err)
	}

	// Seed Bin B with a title_unlock TimedPass that expires at baseNow + 1h.
	passB, err := svc.CreateBinTimedPass(ctx, binB.ID, owner, TimedPassCreateInput{
		UserID:        6,
		ProfileID:     "p-binb",
		Kind:          "title_unlock",
		TitleID:       "movie:starwars",
		TitleName:     "Star Wars",
		DurationHours: 1,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass B: %v", err)
	}

	// Seed Bin C with a 30-minute daily TimeRule.
	if _, err := svc.CreateTimeRule(ctx, binC.ID, owner, TimeRuleInput{
		Name:              "Bin C 30m Cap",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "user",
		TargetUserID:      7,
		DailyLimitMinutes: 30,
		EnforcementMode:   "stop_all",
	}); err != nil {
		t.Fatalf("CreateTimeRule C: %v", err)
	}

	// Make Bin A's collection sync stall for 2.5s (until colRelease).
	colStalled := make(chan struct{})
	colRelease := make(chan struct{})
	var colReleaseOnce sync.Once
	releaseCols := func() { colReleaseOnce.Do(func() { close(colRelease) }) }
	var colStalledOnce sync.Once
	fake.mu.Lock()
	fake.delayCollectionHook = func(method, path string) {
		colStalledOnce.Do(func() { close(colStalled) })
		select {
		case <-colRelease:
		case <-time.After(2500 * time.Millisecond):
		}
	}
	fake.mu.Unlock()

	// Clear fingerprint on Bin A's collection so ReconcileAll actively hits upstream collection endpoint.
	for _, c := range svc.store.ListCollections(binA.ID) {
		_, _ = svc.store.UpdateCollection(binA.ID, c.ID, func(sc *store.SharedCollection) error {
			for k, m := range sc.Mirrors {
				m.ContentFingerprint = ""
				sc.Mirrors[k] = m
			}
			return nil
		})
	}

	// Launch ReconcileAll in background at baseNow (before pass B expires or session C starts);
	// wait until ReconcileAll is actively stalled inside Bin A's collection HTTP call!
	recDone := make(chan struct{})
	t.Cleanup(func() {
		releaseCols()
		<-recDone
	})
	go func() {
		_, _ = svc.ReconcileAll(ctx)
		close(recDone)
	}()
	select {
	case <-colStalled:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for ReconcileAll to hit stalled collection call")
	}

	// NOW, while ReconcileAll is stalled on Bin A's collection sync AND webhooks stall 2.5s:
	// advance clock by 2h so Bin B's pass expires AND start Bin C's over-quota session!
	after2h := baseNow.Add(2 * time.Hour)
	setNow(after2h)
	dur45m := 45 * 60.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			UserID:          "7",
			ProfileID:       "p-binc",
			StartedAt:       after2h.Add(-50 * time.Minute).Format(time.RFC3339),
			EndedAt:         after2h.Add(-5 * time.Minute).Format(time.RFC3339),
			DurationSeconds: &dur45m,
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:       "sess-c-over",
			UserID:          "7",
			Username:        "binc-user",
			ProfileID:       "p-binc",
			MediaTitle:      "Over Quota Movie",
			PlayMethod:      "direct_play",
			FileDuration:    7200,
			PositionSeconds: 100,
			StartedAt:       after2h.Add(-2 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()

	// Run RunWatchdogTickWithResult while ReconcileAll is stalled AND webhooks stall 2.5s!
	start := time.Now()
	wdRes := svc.RunWatchdogTickWithResult(ctx)
	elapsed := time.Since(start)

	if wdRes.SkippedBecauseRunning {
		t.Fatalf("watchdog tick was starved/skipped by running ReconcileAll!")
	}
	if wdRes.TimedPassesReverted != 1 {
		t.Fatalf("expected Bin B expired timed pass reverted, got wdRes=%+v", wdRes)
	}
	if wdRes.TimeSessionsStopped != 1 {
		t.Fatalf("expected Bin C over-quota session stopped, got wdRes=%+v", wdRes)
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("safety-critical watchdog took %v (>= 500ms); stalled collection sync or webhooks blocked enforcement!", elapsed)
	}

	// Verify pass B reverted in store and session C terminated in fake Silo!
	storedPass, err := svc.store.GetTimedPass(passB.ID)
	if err != nil || storedPass.Status != store.TimedPassStatusExpired {
		t.Fatalf("expected Bin B pass expired, got %+v err=%v", storedPass, err)
	}
	fake.mu.Lock()
	stopped := slices.Clone(fake.stoppedSessionIDs)
	fake.mu.Unlock()
	if !slices.Contains(stopped, "sess-c-over") {
		t.Fatalf("expected sess-c-over terminated, got %v", stopped)
	}

	// Release stalled ReconcileAll cleanly and verify zero errors on completion.
	releaseCols()
	<-recDone

	// Verify explicit DeadlineExceeded / SkippedBins reporting when tick budget expires.
	expiredCtx, cancelExpired := context.WithDeadline(ctx, time.Now().Add(-time.Millisecond))
	expiredRes := svc.RunWatchdogTickWithResult(expiredCtx)
	cancelExpired()
	if !expiredRes.DeadlineExceeded || len(expiredRes.SkippedBins) == 0 {
		t.Fatalf("expected expired watchdog context to report DeadlineExceeded and SkippedBins, got %+v", expiredRes)
	}

	// Also verify backpressure / dropped metrics when webhook queue is full!
	svc2, err := New(Config{SiloBaseURL: "http://127.0.0.1:1", APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New svc2: %v", err)
	}
	t.Cleanup(func() { _ = svc2.Close() })
	svc2.setWebhookQueueCapacityForTest(2)
	svc2.setAllowPrivateWebhooksForTest(true)
	svc2.SetWebhookHTTPClient(whSrv.Client())
	bDrop, err := svc2.store.CreateBin(store.Bin{
		Name:          "Drop Bin",
		AccessGroupID: 50,
		WebhookDestinations: []store.BinWebhookDestination{
			{ID: "wh-slow", Name: "Slow", Type: "generic", URL: whSrv.URL + "/slow", Enabled: true, Events: []string{WebhookEventTimeStop}},
		},
	})
	if err != nil {
		t.Fatalf("create drop bin: %v", err)
	}
	floodStart := time.Now()
	for i := 0; i < 40; i++ {
		svc2.dispatchBinWebhookEvent(ctx, bDrop.ID, WebhookEventTimeStop, fmt.Sprintf("k-%d", i), 0, webhookMessage{Title: "flood"})
	}
	if floodElapsed := time.Since(floodStart); floodElapsed > 200*time.Millisecond {
		t.Fatalf("webhook flood blocked caller for %v; expected immediate non-blocking drop!", floodElapsed)
	}
	if stats := svc2.WebhookQueueStats(); stats.Dropped == 0 {
		t.Fatalf("expected non-zero Dropped count under queue backpressure, got %+v", stats)
	}
}

// ============================================================================
// F23: Invocation-Scoped Profile/History Cache & Mirror Fingerprinting
// ============================================================================

func TestWave3F23_ProfileCachingFingerprintingAndMultiBinBaseline(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Mark Bin A devices baseline already ready so Part A isolates collection + home profile calls.
	_, _ = svc.store.UpdateBin(binA.ID, func(p *store.Bin) error {
		p.DevicesBaselineReady = true
		return nil
	})

	// Part A: Create 5 shared collections across 4 members (sarah, david, emma, noah) + Home Layout.
	var colIDs []string
	for i := 1; i <= 5; i++ {
		col, err := svc.CreateCollection(ctx, binA.ID, sarah, SharedCollectionInput{
			Title:   fmt.Sprintf("Curated List %d", i),
			ItemIDs: []string{fmt.Sprintf("movie:%d-a", i), fmt.Sprintf("movie:%d-b", i)},
		})
		if err != nil {
			t.Fatalf("CreateCollection %d: %v", i, err)
		}
		colIDs = append(colIDs, col.ID)
	}
	// Clear stored fingerprints so Reconcile #1 performs an active full sync across all 5 collections.
	for _, cid := range colIDs {
		_, _ = svc.store.UpdateCollection(binA.ID, cid, func(c *store.SharedCollection) error {
			for k, m := range c.Mirrors {
				m.ContentFingerprint = ""
				c.Mirrors[k] = m
			}
			return nil
		})
	}

	// Reconcile #1: 5 collections + home layout across 4 members -> ListUserProfiles MUST be <= 4 (O(M), NOT 6*4=24)!
	fake.resetCounters()
	rec1, err := svc.ReconcileAll(ctx)
	if err != nil {
		t.Fatalf("ReconcileAll #1: %v", err)
	}
	if rec1.CollectionsSynced != 5 {
		t.Fatalf("expected 5 collections synced, got %+v", rec1)
	}
	if got := fake.listProfilesCalls.Load(); got > 4 {
		t.Fatalf("Reconcile #1 repeated ListUserProfiles per collection! got %d calls (want <= 4 for 4 members)", got)
	}

	// Reconcile #2 (no-change): ListUserProfiles <= 4 AND ZERO UpdateProfileCollection / item writes!
	fake.resetCounters()
	rec2, err := svc.ReconcileAll(ctx)
	if err != nil {
		t.Fatalf("ReconcileAll #2: %v", err)
	}
	if rec2.CollectionsSynced != 5 {
		t.Fatalf("expected 5 collections evaluated on Reconcile #2, got %+v", rec2)
	}
	if got := fake.listProfilesCalls.Load(); got > 4 {
		t.Fatalf("Reconcile #2 ListUserProfiles = %d, want <= 4", got)
	}
	if fake.updateCollectionCalls.Load() != 0 || fake.listColItemsCalls.Load() != 0 || fake.addColItemsCalls.Load() != 0 || fake.removeColItemCalls.Load() != 0 || fake.createCollectionCalls.Load() != 0 {
		t.Fatalf("no-change Reconcile #2 performed redundant mirror writes! update=%d listItems=%d add=%d remove=%d create=%d",
			fake.updateCollectionCalls.Load(), fake.listColItemsCalls.Load(), fake.addColItemsCalls.Load(), fake.removeColItemCalls.Load(), fake.createCollectionCalls.Load())
	}

	// Explicit manual SyncCollection (force=true) still verifies upstream!
	fake.resetCounters()
	if _, err := svc.SyncCollection(ctx, binA.ID, colIDs[0], sarah); err != nil {
		t.Fatalf("manual SyncCollection: %v", err)
	}
	if fake.updateCollectionCalls.Load() == 0 {
		t.Fatalf("expected explicit SyncCollection (force=true) to verify upstream mirrors")
	}

	// Part B: Multi-Bin initial device baseline performs ZERO global (user_id=0) scans
	// and exactly 1 per-member history call per Bin member (no duplicates)!
	binB, err := svc.CreateBin(ctx, owner, BinInput{
		Name:           "Bin B",
		AccessGroupID:  20,
		ManagerUserIDs: []int{6},
		MaxAccounts:    5,
	})
	if err != nil {
		t.Fatalf("CreateBin B: %v", err)
	}
	binC, err := svc.CreateBin(ctx, owner, BinInput{
		Name:           "Bin C",
		AccessGroupID:  30,
		ManagerUserIDs: []int{7},
		MaxAccounts:    5,
	})
	if err != nil {
		t.Fatalf("CreateBin C: %v", err)
	}
	// Reset Bin A baseline too so all 3 Bins (4 + 1 + 1 = 6 members) initialize in one tick!
	_, _ = svc.store.UpdateBin(binA.ID, func(p *store.Bin) error {
		p.DevicesBaselineReady = false
		return nil
	})
	_ = binB
	_ = binC

	fake.resetCounters()
	svc.RunWatchdogTick(ctx)
	if got := fake.globalHistoryCalls.Load(); got != 0 {
		t.Fatalf("multi-Bin device baseline issued %d global history scans (want 0)", got)
	}
	if got := fake.memberHistoryCalls.Load(); got != 6 {
		t.Fatalf("multi-Bin device baseline issued %d member history calls across 6 members (want 6)", got)
	}
}

// ============================================================================
// F24: Short-TTL Singleflight Coalesced Read Snapshots & Mutation Invalidation
// ============================================================================

func TestWave3F24_CoalescedReadSnapshotsAndMutationInvalidation(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Mark baseline ready so overview doesn't trigger initial baseline history fetches.
	_, _ = svc.store.UpdateBin(binA.ID, func(p *store.Bin) error {
		p.DevicesBaselineReady = true
		return nil
	})

	// Add 40ms upstream read latency so 6 concurrent dashboard consoles truly overlap in flight!
	fake.mu.Lock()
	fake.delayListReadCalls = 40 * time.Millisecond
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-live-1", UserID: "3", Username: "david", ProfileID: "p-david-1", MediaTitle: "Dune", PlayMethod: "direct_play"},
	}
	fake.mu.Unlock()
	fake.resetCounters()
	svc.invalidateReadCache()

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			switch idx % 3 {
			case 0:
				_, err := svc.GetBinOverview(ctx, binA.ID, sarah)
				errs <- err
			case 1:
				_, err := svc.GetBinLiveStatus(ctx, binA.ID, sarah)
				errs <- err
			case 2:
				_, err := svc.Bootstrap(ctx, sarah)
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent dashboard read failed: %v", err)
		}
	}

	// All 6 concurrent consoles MUST coalesce into 1 upstream call per dataset!
	if g, u, s, r, inv := fake.listGroupsCalls.Load(), fake.listUsersCalls.Load(), fake.listSessionsCalls.Load(), fake.listRequestsCalls.Load(), fake.listInvitationsCalls.Load(); g != 1 || u != 1 || s != 1 || r != 1 || inv != 1 {
		t.Fatalf("expected 6 concurrent consoles coalesced to 1 upstream call each, got groups=%d users=%d sessions=%d requests=%d invitations=%d", g, u, s, r, inv)
	}

	// Immediate repeat live-status poll within TTL hits cache (0 extra upstream calls).
	live1, err := svc.GetBinLiveStatus(ctx, binA.ID, sarah)
	if err != nil || live1.ActiveStreams != 1 {
		t.Fatalf("GetBinLiveStatus cached = %+v err=%v", live1, err)
	}
	if fake.listSessionsCalls.Load() != 1 || fake.listUsersCalls.Load() != 1 {
		t.Fatalf("expected cached hit on repeat poll within TTL, got sessions=%d users=%d", fake.listSessionsCalls.Load(), fake.listUsersCalls.Load())
	}

	// Trigger a mutation (StopBinSession) -> invalidates read cache immediately!
	fake.mu.Lock()
	fake.delayListReadCalls = 0
	fake.mu.Unlock()
	if err := svc.StopBinSession(ctx, binA.ID, "sess-live-1", "Done", owner); err != nil {
		t.Fatalf("StopBinSession: %v", err)
	}

	// Next GetBinLiveStatus immediately sees 0 active streams (fresh post-mutation read)!
	live2, err := svc.GetBinLiveStatus(ctx, binA.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinLiveStatus post-mutation: %v", err)
	}
	if live2.ActiveStreams != 0 {
		t.Fatalf("expected cache invalidated immediately after StopBinSession (0 streams), got %d", live2.ActiveStreams)
	}
}

// ============================================================================
// F26: Store Write Coalescing & Fsync Count During Multi-Collection Reconcile
// ============================================================================

func TestWave3F26_ReconcileCoalescesStoreFsyncsToOnePerBin(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 14, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupWave3Service(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Create 5 shared collections across 4 members.
	var colIDs []string
	for i := 1; i <= 5; i++ {
		col, err := svc.CreateCollection(ctx, binA.ID, sarah, SharedCollectionInput{
			Title:   fmt.Sprintf("Batch List %d", i),
			ItemIDs: []string{fmt.Sprintf("movie:b-%d", i)},
		})
		if err != nil {
			t.Fatalf("CreateCollection %d: %v", i, err)
		}
		colIDs = append(colIDs, col.ID)
	}
	// Clear fingerprints and home-applied state so Reconcile #1 updates ALL 5 collections + 4 members' home layouts + devices!
	for _, cid := range colIDs {
		_, _ = svc.store.UpdateCollection(binA.ID, cid, func(c *store.SharedCollection) error {
			for k, m := range c.Mirrors {
				m.ContentFingerprint = ""
				c.Mirrors[k] = m
			}
			return nil
		})
	}
	_, _ = svc.store.UpdateBin(binA.ID, func(p *store.Bin) error {
		p.DevicesBaselineReady = true
		p.HomeApplyMode = store.HomeApplyModeOnce
		p.AutoApplyHomeLayout = true
		p.AppliedHomeProfiles = nil
		p.AppliedHomeUsers = nil
		return nil
	})
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "s-dev-1", UserID: "3", Username: "david", ProfileID: "p-david-1", DeviceID: "tv-1", ClientName: "Apple TV", DevicePlatform: "tvOS", ClientIP: "192.168.1.50"},
	}
	fake.mu.Unlock()

	// Count exact FileSync commits during ReconcileAll!
	var fsyncCount atomic.Int64
	svc.store.SetPersistHooks(store.PersistHooks{
		FileSync: func(f *os.File) error {
			fsyncCount.Add(1)
			return f.Sync()
		},
	})

	// Reconcile #1: 5 collections × 4 members + 4 home layouts + 1 device observation + contention sample.
	// Without batching this did 8+ full-store fsyncs; with BatchUpdate it does <= 2 (1 Bin batch + optional 1 contention sample)!
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll #1: %v", err)
	}
	syncs1 := fsyncCount.Load()
	if syncs1 == 0 || syncs1 > 2 {
		t.Fatalf("expected O(1) fsyncs (1..2) for 5 collections + home layout + device sync, got %d", syncs1)
	}

	// Reconcile #2 (no-change tick): 0 fsyncs!
	fsyncCount.Store(0)
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll #2: %v", err)
	}
	if syncs2 := fsyncCount.Load(); syncs2 != 0 {
		t.Fatalf("expected 0 fsyncs on no-change ReconcileAll #2, got %d", syncs2)
	}
}
