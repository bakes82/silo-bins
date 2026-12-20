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

type pfFakeSilo struct {
	mu              sync.Mutex
	groups          map[int64]siloclient.AccessGroup
	users           map[int]siloclient.AdminUser
	profiles        map[int][]siloclient.UserProfile
	profileLibs     map[string][]siloclient.ProfileLibrary // key: "uid:pid"
	allowedTitles   map[string]map[string]bool             // key: "uid:pid" -> set of itemIDs
	allowCalls      []string
	disallowCalls   []string
	inviteCodes     map[string]siloclient.InviteCode
	lastInvitePost  map[string]any
	lastInvitePut   map[string]any
	deletedCodes    []string
	userPutPayloads []map[string]any
	deletedUserIDs  []int
	sessions        []siloclient.PlaybackSession
	history         []siloclient.PlaybackHistoryEntry
	requests        []siloclient.MediaRequest
	nextUserID      int
	nextCodeID      int
}

func newPFFakeSilo(baseNow time.Time) *pfFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	g30 := "30"
	p10 := "10"
	created := baseNow.Add(-30 * 24 * time.Hour).Format(time.RFC3339)

	return &pfFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {
				ID:                 "10",
				Name:               "Oakwood Bin",
				LibraryIDs:         []string{"lib-kids", "lib-movies", "lib-tv"},
				MaxPlaybackQuality: "1080p",
				MaxStreams:         4,
				MaxTranscodes:      2,
				GroupMaxStreams:    4,
				GroupMaxTranscodes: 2,
				MaxProfiles:        5,
				TranscodeAllowed:   true,
				DownloadAllowed:    true,
				RequestsAllowed:    true,
			},
			11: {
				ID:                 "11",
				ParentGroupID:      &p10,
				Name:               "Kids Room",
				LibraryIDs:         []string{"lib-kids"},
				MaxPlaybackQuality: "720p",
				MaxStreams:         1,
				MaxTranscodes:      0,
				GroupMaxStreams:    2,
				GroupMaxTranscodes: 0,
				MaxProfiles:        2,
				TranscodeAllowed:   false,
				DownloadAllowed:    false,
				RequestsAllowed:    false,
			},
			20: {
				ID:                 "20",
				Name:               "Warm Bin",
				GroupMaxStreams:    4,
				GroupMaxTranscodes: 2,
				MaxStreams:         4,
				MaxProfiles:        4,
				TranscodeAllowed:   true,
			},
			30: {
				ID:                 "30",
				Name:               "Healthy Bin",
				GroupMaxStreams:    8,
				GroupMaxTranscodes: 4,
				MaxStreams:         4,
				MaxProfiles:        4,
				TranscodeAllowed:   true,
			},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true, CreatedAt: created},
			2: {
				ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created,
				EffectivePolicy: siloclient.EffectivePolicy{
					LibraryIDs: []string{"lib-kids", "lib-movies", "lib-tv"}, MaxStreams: 4, MaxTranscodes: 2, TranscodeAllowed: true, DownloadAllowed: true, RequestsAllowed: true,
				},
			},
			3: {
				ID: "3", Username: "david", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: created,
				EffectivePolicy: siloclient.EffectivePolicy{
					LibraryIDs: nil, MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true,
				},
			},
			4: {
				ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: created,
				EffectivePolicy: siloclient.EffectivePolicy{
					LibraryIDs: []string{"lib-kids"}, MaxStreams: 1, MaxTranscodes: 0, TranscodeAllowed: false, DownloadAllowed: false, MaxPlaybackQuality: "720p",
				},
			},
			5: {
				ID: "5", Username: "warmuser", Role: "user", Enabled: true, AccessGroupID: &g20, CreatedAt: created,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 4, TranscodeAllowed: true},
			},
			6: {
				ID: "6", Username: "healthyuser", Role: "user", Enabled: true, AccessGroupID: &g30, CreatedAt: created,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 4, TranscodeAllowed: true},
			},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {{ID: "p-sarah", Name: "Sarah", IsPrimary: true}},
			3: {{ID: "p-david", Name: "David", IsPrimary: true}},
			4: {{ID: "p-maya", Name: "Maya", IsPrimary: true, IsChild: true}},
			5: {{ID: "p-warm", Name: "Warm", IsPrimary: true}},
			6: {{ID: "p-healthy", Name: "Healthy", IsPrimary: true}},
		},
		profileLibs: map[string][]siloclient.ProfileLibrary{
			"2:p-sarah": {
				{ID: "lib-tv", Name: "TV Shows", Type: "shows"},
				{ID: "lib-kids", Name: "Kids", Type: "movies"},
				{ID: "lib-movies", Name: "Movies", Type: "movies"},
				{ID: "lib-secret", Name: "Admin Only", Type: "movies"},
			},
		},
		allowedTitles: map[string]map[string]bool{},
		inviteCodes:   map[string]siloclient.InviteCode{},
		nextUserID:    60,
		nextCodeID:    1,
	}
}

func (f *pfFakeSilo) handler() http.Handler {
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
			f.profiles[f.nextUserID] = []siloclient.UserProfile{{ID: "p-u-" + u.ID, Name: u.Username, IsPrimary: true}}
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
				f.userPutPayloads = append(f.userPutPayloads, body)

				if v, exists := body["enabled"]; exists {
					if b, ok := v.(bool); ok {
						u.Enabled = b
					}
				}
				if v, exists := body["access_group_id"]; exists {
					if v == nil {
						u.AccessGroupID = nil
					} else if s, ok := v.(string); ok {
						u.AccessGroupID = &s
					}
				}
				if v, exists := body["library_ids"]; exists {
					if v == nil {
						u.LibraryIDs = nil
					} else if arr, ok := v.([]any); ok {
						libs := make([]string, 0, len(arr))
						for _, item := range arr {
							if s, ok := item.(string); ok {
								libs = append(libs, s)
							}
						}
						u.LibraryIDs = libs
					}
				}
				if v, exists := body["transcode_allowed"]; exists {
					if v == nil {
						u.TranscodeAllowed = nil
					} else if b, ok := v.(bool); ok {
						u.TranscodeAllowed = &b
					}
				}
				if v, exists := body["download_allowed"]; exists {
					if v == nil {
						u.DownloadAllowed = nil
					} else if b, ok := v.(bool); ok {
						u.DownloadAllowed = &b
					}
				}
				if v, exists := body["requests_allowed"]; exists {
					if v == nil {
						u.RequestsAllowed = nil
					} else if b, ok := v.(bool); ok {
						u.RequestsAllowed = &b
					}
				}
				if v, exists := body["max_streams"]; exists {
					if v == nil {
						u.MaxStreams = nil
					} else if n, ok := v.(float64); ok {
						i := int(n)
						u.MaxStreams = &i
					}
				}
				if v, exists := body["max_transcodes"]; exists {
					if v == nil {
						u.MaxTranscodes = nil
					} else if n, ok := v.(float64); ok {
						i := int(n)
						u.MaxTranscodes = &i
					}
				}
				if v, exists := body["stream_priority"]; exists {
					if v == nil {
						u.StreamPriority = nil
					} else if n, ok := v.(float64); ok {
						i := int(n)
						u.StreamPriority = &i
					}
				}
				if v, exists := body["max_playback_quality"]; exists {
					if v == nil {
						u.MaxPlaybackQuality = nil
					} else if s, ok := v.(string); ok {
						u.MaxPlaybackQuality = &s
					}
				}
				f.users[uid] = u
				w.WriteHeader(http.StatusOK)

			case len(parts) == 1 && r.Method == http.MethodDelete:
				delete(f.users, uid)
				f.deletedUserIDs = append(f.deletedUserIDs, uid)
				w.WriteHeader(http.StatusNoContent)

			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})

			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "libraries" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2]
				items := f.profileLibs[key]
				if items == nil {
					items = []siloclient.ProfileLibrary{}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

			case len(parts) == 4 && parts[1] == "profiles" && parts[3] == "allowed-titles" && r.Method == http.MethodGet:
				key := strconv.Itoa(uid) + ":" + parts[2]
				items := make([]map[string]any, 0, len(f.allowedTitles[key]))
				for itemID := range f.allowedTitles[key] {
					items = append(items, map[string]any{"item_id": itemID})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "page": map[string]any{"has_more": false}})

			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "allowed-titles" && r.Method == http.MethodPut:
				key := strconv.Itoa(uid) + ":" + parts[2]
				itemID := parts[4]
				if f.allowedTitles[key] == nil {
					f.allowedTitles[key] = map[string]bool{}
				}
				f.allowedTitles[key][itemID] = true
				f.allowCalls = append(f.allowCalls, key+":"+itemID)
				w.WriteHeader(http.StatusNoContent)

			case len(parts) == 5 && parts[1] == "profiles" && parts[3] == "allowed-titles" && r.Method == http.MethodDelete:
				key := strconv.Itoa(uid) + ":" + parts[2]
				itemID := parts[4]
				if f.allowedTitles[key] != nil {
					delete(f.allowedTitles[key], itemID)
				}
				f.disallowCalls = append(f.disallowCalls, key+":"+itemID)
				w.WriteHeader(http.StatusNoContent)

			default:
				w.WriteHeader(http.StatusNotFound)
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/invite-codes":
			items := make([]siloclient.InviteCode, 0, len(f.inviteCodes))
			for _, c := range f.inviteCodes {
				items = append(items, c)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && p == "/api/v2/admin/invite-codes":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.lastInvitePost = body
			id := "code-" + strconv.Itoa(f.nextCodeID)
			f.nextCodeID++
			c := siloclient.InviteCode{
				ID:       id,
				Code:     body["code"].(string),
				Label:    body["label"].(string),
				MaxUses:  int(body["max_uses"].(float64)),
				UseCount: 0,
				Enabled:  true,
			}
			if note, ok := body["note"].(string); ok {
				c.Note = note
			}
			if gid, ok := body["access_group_id"].(string); ok && gid != "" {
				c.AccessGroupID = &gid
			}
			f.inviteCodes[id] = c
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(c)

		case r.Method == http.MethodPut && strings.HasPrefix(p, "/api/v2/admin/invite-codes/"):
			id := strings.TrimPrefix(p, "/api/v2/admin/invite-codes/")
			c, ok := f.inviteCodes[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.lastInvitePut = body
			if lbl, ok := body["label"].(string); ok {
				c.Label = lbl
			}
			if note, ok := body["note"].(string); ok {
				c.Note = note
			}
			if gid, ok := body["access_group_id"].(string); ok {
				c.AccessGroupID = &gid
			}
			if mu, ok := body["max_uses"].(float64); ok {
				c.MaxUses = int(mu)
			}
			if en, ok := body["enabled"].(bool); ok {
				c.Enabled = en
			}
			f.inviteCodes[id] = c
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/api/v2/admin/invite-codes/"):
			id := strings.TrimPrefix(p, "/api/v2/admin/invite-codes/")
			if _, ok := f.inviteCodes[id]; !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			delete(f.inviteCodes, id)
			f.deletedCodes = append(f.deletedCodes, id)
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			items := make([]siloclient.PlaybackSession, len(f.sessions))
			copy(items, f.sessions)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			items := make([]siloclient.PlaybackHistoryEntry, len(f.history))
			copy(items, f.history)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": items,
				"page":  map[string]any{"has_more": false, "next_cursor": ""},
			})

		case r.Method == http.MethodGet && p == "/api/v2/admin/requests":
			items := make([]siloclient.MediaRequest, len(f.requests))
			copy(items, f.requests)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodGet && p == "/api/v2/admin/invitations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func setupPFService(t *testing.T, baseNow time.Time) (*Service, *pfFakeSilo, store.Bin, *time.Time) {
	t.Helper()
	fake := newPFFakeSilo(baseNow)
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "pf-test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	nowVal := baseNow
	svc.setClock(func() time.Time { return nowVal })

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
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
	return svc, fake, bin, &nowVal
}

func intPtr(v int) *int       { return &v }
func int64Ptr(v int64) *int64 { return &v }
func boolPtr(v bool) *bool    { return &v }

func TestInviteCodesUpdateDeleteGroupAndNote(t *testing.T) {
	baseNow := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Create invite code defaulting to parent group (10) + note.
	c1, err := svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{
		Code:    "OAKWOOD-2026",
		Label:   "Holiday Invites",
		Note:    "For cousins visiting in April",
		MaxUses: 5,
	})
	if err != nil {
		t.Fatalf("CreateBinInviteCode default group: %v", err)
	}
	if c1.AccessGroupID == nil || *c1.AccessGroupID != "10" {
		t.Fatalf("expected default access_group_id 10, got %+v", c1.AccessGroupID)
	}
	if c1.Note != "For cousins visiting in April" {
		t.Fatalf("expected note preserved, got %q", c1.Note)
	}
	if fake.lastInvitePost["access_group_id"] != "10" || fake.lastInvitePost["note"] != "For cousins visiting in April" {
		t.Fatalf("unexpected POST body: %+v", fake.lastInvitePost)
	}

	// 2. Attempting to stack a second invite code exceeding remaining Bin seats (3 members + 5 c1 + 2 c2 = 10 > 8) fails with 400.
	_, err = svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{
		Code:          "KIDS-PASS",
		Label:         "Kids Sub-Bin",
		AccessGroupID: 11,
		MaxUses:       2,
	})
	assertStatus(t, err, http.StatusBadRequest)

	// Simulate 3 redemptions on c1 (now 2 uses remaining -> 3 members + 2 c1 = 5 committed, 3 seats free).
	fake.mu.Lock()
	cur := fake.inviteCodes[c1.ID]
	cur.UseCount = 3
	fake.inviteCodes[c1.ID] = cur
	fake.mu.Unlock()

	// Creating invite code targeting Sub-Bin (11) now fits within remaining seats (3 + 2 + 2 = 7 <= 8); outside group (20) returns 403.
	c2, err := svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{
		Code:          "KIDS-PASS",
		Label:         "Kids Sub-Bin",
		AccessGroupID: 11,
		MaxUses:       2,
	})
	if err != nil {
		t.Fatalf("CreateBinInviteCode sub-bin: %v", err)
	}
	if c2.AccessGroupID == nil || *c2.AccessGroupID != "11" {
		t.Fatalf("expected sub-bin access_group_id 11, got %+v", c2.AccessGroupID)
	}
	_, err = svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{
		Code:          "OUTSIDE-NOPE",
		AccessGroupID: 20,
		MaxUses:       1,
	})
	assertStatus(t, err, http.StatusForbidden)

	// 3. Decreasing max_uses below current use_count (3) MUST fail with 400.
	_, err = svc.UpdateBinInviteCode(ctx, bin.ID, c1.ID, BinInviteCodeUpdateInput{
		MaxUses: intPtr(2),
	}, sarah)
	assertStatus(t, err, http.StatusBadRequest)
	if !strings.Contains(err.Error(), "Max uses cannot be lower than current uses (3).") {
		t.Fatalf("unexpected error message: %v", err)
	}

	// 4. Increasing max_uses beyond remaining Bin seat quota (3 members, max 8 -> max 5 remaining -> max_uses <= 8) fails with 400.
	_, err = svc.UpdateBinInviteCode(ctx, bin.ID, c1.ID, BinInviteCodeUpdateInput{
		MaxUses: intPtr(9),
	}, sarah)
	assertStatus(t, err, http.StatusBadRequest)

	// 5. Updating access_group_id to outside group (20) returns 403.
	_, err = svc.UpdateBinInviteCode(ctx, bin.ID, c1.ID, BinInviteCodeUpdateInput{
		AccessGroupID: int64Ptr(20),
	}, sarah)
	assertStatus(t, err, http.StatusForbidden)

	// 6. Valid -1 use (5 -> 4), disable, change group to Sub-Bin (11), update note.
	updated, err := svc.UpdateBinInviteCode(ctx, bin.ID, c1.ID, BinInviteCodeUpdateInput{
		MaxUses:       intPtr(4),
		Enabled:       boolPtr(false),
		AccessGroupID: int64Ptr(11),
		Note:          strPtr("Moved to Kids Room"),
	}, sarah)
	if err != nil {
		t.Fatalf("UpdateBinInviteCode: %v", err)
	}
	if updated.MaxUses != 4 || updated.Enabled || updated.Note != "Moved to Kids Room" || updated.AccessGroupID == nil || *updated.AccessGroupID != "11" {
		t.Fatalf("unexpected updated invite code: %+v", updated)
	}

	// Re-enable code.
	reenabled, err := svc.UpdateBinInviteCode(ctx, bin.ID, c1.ID, BinInviteCodeUpdateInput{
		Enabled: boolPtr(true),
	}, sarah)
	if err != nil || !reenabled.Enabled {
		t.Fatalf("re-enable failed: %+v err=%v", reenabled, err)
	}

	// 7. Delete invite code removes it from Silo and bin.InviteCodeIDs.
	if err := svc.DeleteBinInviteCode(ctx, bin.ID, c1.ID, sarah); err != nil {
		t.Fatalf("DeleteBinInviteCode: %v", err)
	}
	if !slices.Contains(fake.deletedCodes, c1.ID) {
		t.Fatalf("expected DELETE call for %s, got %v", c1.ID, fake.deletedCodes)
	}
	storedBin, _ := svc.store.GetBin(bin.ID)
	if slices.Contains(storedBin.InviteCodeIDs, c1.ID) {
		t.Fatalf("deleted code ID still present in bin.InviteCodeIDs: %v", storedBin.InviteCodeIDs)
	}

	// Audit entries use code string, never raw code ID.
	audits := svc.store.ListAudit(bin.ID, 10)
	foundDelete := false
	for _, a := range audits {
		if strings.Contains(a.Target, c1.ID) || strings.Contains(a.Detail, c1.ID) {
			t.Fatalf("raw code ID leaked in audit: %+v", a)
		}
		if a.Action == "invite_code.delete" && a.Target == "OAKWOOD-2026" {
			foundDelete = true
		}
	}
	if !foundDelete {
		t.Fatalf("expected human-readable invite_code.delete audit entry, got %+v", audits)
	}
}

func TestTimedPassTitleUnlockRevokeAndWatchdogExpiry(t *testing.T) {
	baseNow := time.Date(2026, 4, 10, 14, 0, 0, 0, time.UTC)
	svc, fake, bin, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	maya := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya", ProfilePrimary: true, AccessGroupID: 11, ParentAccessGroupID: 10}

	// Configure webhook to assert pass_expired notification on automatic expiry.
	var whMu sync.Mutex
	var whEvents []string
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		whMu.Lock()
		if ev, ok := body["event"].(string); ok {
			whEvents = append(whEvents, ev)
		}
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	svc.setAllowPrivateWebhooksForTest(true)
	_, err := svc.UpdateBinWebhooks(ctx, bin.ID, sarah, BinWebhookInput{
		Enabled:           true,
		URL:               whSrv.URL,
		Format:            "generic",
		NotifyPassExpired: true,
	})
	if err != nil {
		t.Fatalf("UpdateBinWebhooks: %v", err)
	}

	// 1. Create title_unlock pass for Maya's profile.
	pass1, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:spider-verse",
		TitleName:     "Spider-Man: Across the Spider-Verse",
		TitleRating:   "PG-13",
		DurationHours: 4,
		Reason:        "Friday movie night",
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass title_unlock: %v", err)
	}
	if !pass1.IsActive || pass1.RemainingSeconds <= 0 || pass1.ProfileName != "Maya" {
		t.Fatalf("unexpected pass1 view: %+v", pass1)
	}
	if !fake.allowedTitles["4:p-maya"]["movie:spider-verse"] {
		t.Fatalf("expected PUT allowed-titles called, got %+v", fake.allowedTitles)
	}

	// Overview ActivePassesCount and MemberHub ActivePasses reflect the pass.
	ov, err := svc.GetBinOverview(ctx, bin.ID, sarah)
	if err != nil || ov.ActivePassesCount != 1 {
		t.Fatalf("ActivePassesCount = %d, want 1 (err=%v)", ov.ActivePassesCount, err)
	}
	hub, err := svc.GetMemberHub(ctx, maya)
	if err != nil || len(hub.ActivePasses) != 1 || hub.ActivePasses[0].ID != pass1.ID {
		t.Fatalf("MemberHub ActivePasses = %+v, err=%v", hub.ActivePasses, err)
	}

	// 2. Manual revoke calls DELETE .../allowed-titles/{item}.
	revoked, err := svc.RevokeBinTimedPass(ctx, bin.ID, pass1.ID, sarah)
	if err != nil {
		t.Fatalf("RevokeBinTimedPass: %v", err)
	}
	if revoked.Status != "revoked" || revoked.IsActive || revoked.RevertedAt == nil {
		t.Fatalf("unexpected revoked pass: %+v", revoked)
	}
	if fake.allowedTitles["4:p-maya"]["movie:spider-verse"] {
		t.Fatal("expected title allowance deleted on revoke")
	}

	// 3. Create second title_unlock pass, advance clock past expiry, trigger watchdog tick.
	pass2, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:jurassic-park",
		TitleName:     "Jurassic Park",
		DurationHours: 2,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass pass2: %v", err)
	}
	if !fake.allowedTitles["4:p-maya"]["movie:jurassic-park"] {
		t.Fatal("expected jurassic-park allowed")
	}

	*nowPtr = baseNow.Add(3 * time.Hour)
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	if fake.allowedTitles["4:p-maya"]["movie:jurassic-park"] {
		t.Fatal("expected watchdog tick to revoke expired title allowance")
	}
	stored, err := svc.store.GetTimedPass(pass2.ID)
	if err != nil || stored.Status != "expired" || stored.RevertedAt == nil {
		t.Fatalf("expected expired status, got %+v err=%v", stored, err)
	}

	whMu.Lock()
	gotEvents := slices.Clone(whEvents)
	whMu.Unlock()
	if !slices.Contains(gotEvents, WebhookEventTimedPass) {
		t.Fatalf("expected %q webhook notification, got %v", WebhookEventTimedPass, gotEvents)
	}
}

func TestTimedPassPolicyBoostClampingSnapshotRestoreAndOverlap(t *testing.T) {
	baseNow := time.Date(2026, 4, 10, 15, 0, 0, 0, time.UTC)
	svc, fake, bin, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. ListBinLibraries filters out admin-only library and sorts alphabetically.
	libs, err := svc.ListBinLibraries(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("ListBinLibraries: %v", err)
	}
	if len(libs) != 3 || libs[0].Name != "Kids" || libs[1].Name != "Movies" || libs[2].Name != "TV Shows" {
		t.Fatalf("unexpected Bin libraries: %+v", libs)
	}

	// 2. Member with unrestricted libraries (David has empty EffectivePolicy.LibraryIDs & LibraryIDs) gets 400.
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID: 3,
		Kind:   "policy_boost",
		Overrides: store.TimedPassOverrideSpec{
			AddLibraryIDs: []string{"lib-movies"},
		},
	})
	assertStatus(t, err, http.StatusBadRequest)
	if !strings.Contains(err.Error(), "This member already has access to all Bin libraries.") {
		t.Fatalf("unexpected error: %v", err)
	}

	// 3. Requesting library outside parent Bin's allowed libraries returns 403.
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID: 4,
		Kind:   "policy_boost",
		Overrides: store.TimedPassOverrideSpec{
			AddLibraryIDs: []string{"lib-secret"},
		},
	})
	assertStatus(t, err, http.StatusForbidden)

	// 4. Create Pass 1 for Maya (Kids Room): +lib-movies, transcode=true, max_streams=99 (clamped to 4), quality=4k (clamped to 1080p).
	pass1, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 6,
		Overrides: store.TimedPassOverrideSpec{
			AddLibraryIDs:      []string{"lib-movies"},
			TranscodeAllowed:   boolPtr(true),
			MaxStreams:         intPtr(99),
			MaxPlaybackQuality: strPtr("4k"),
		},
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass pass1: %v", err)
	}
	if pass1.Overrides.MaxStreams == nil || *pass1.Overrides.MaxStreams != 4 {
		t.Fatalf("expected MaxStreams clamped to 4, got %+v", pass1.Overrides.MaxStreams)
	}
	if pass1.Overrides.MaxPlaybackQuality == nil || *pass1.Overrides.MaxPlaybackQuality != "1080p" {
		t.Fatalf("expected MaxPlaybackQuality clamped to 1080p, got %+v", pass1.Overrides.MaxPlaybackQuality)
	}
	if !slices.Equal(pass1.Overrides.AddLibraryNames, []string{"Movies"}) {
		t.Fatalf("expected resolved library name Movies, got %v", pass1.Overrides.AddLibraryNames)
	}
	if !strings.Contains(pass1.Summary, "+Library: Movies") {
		t.Fatalf("expected human-readable summary with Movies, got %q", pass1.Summary)
	}

	// Verify Maya's user record received merged libraries & clamped fields.
	fake.mu.Lock()
	mayaAfter1 := fake.users[4]
	fake.mu.Unlock()
	if !slices.Equal(mayaAfter1.LibraryIDs, []string{"lib-kids", "lib-movies"}) {
		t.Fatalf("expected merged library_ids [lib-kids lib-movies], got %v", mayaAfter1.LibraryIDs)
	}
	if mayaAfter1.TranscodeAllowed == nil || !*mayaAfter1.TranscodeAllowed {
		t.Fatalf("expected transcode_allowed=true, got %+v", mayaAfter1.TranscodeAllowed)
	}
	if mayaAfter1.MaxStreams == nil || *mayaAfter1.MaxStreams != 4 {
		t.Fatalf("expected max_streams=4, got %+v", mayaAfter1.MaxStreams)
	}

	// 5. Create overlapping Pass 2 on Maya modifying DIFFERENT fields (DownloadAllowed + StreamPriority).
	pass2, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 12,
		Overrides: store.TimedPassOverrideSpec{
			DownloadAllowed: boolPtr(true),
			StreamPriority:  intPtr(180),
		},
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass pass2: %v", err)
	}

	// 6. Revoke Pass 1 -> MUST restore Pass 1 fields to null (inherited) WITHOUT clobbering Pass 2's fields!
	if _, err := svc.RevokeBinTimedPass(ctx, bin.ID, pass1.ID, sarah); err != nil {
		t.Fatalf("RevokeBinTimedPass pass1: %v", err)
	}
	fake.mu.Lock()
	mayaAfterRevoke1 := fake.users[4]
	lastPut := fake.userPutPayloads[len(fake.userPutPayloads)-1]
	fake.mu.Unlock()

	if _, hasLib := lastPut["library_ids"]; !hasLib || lastPut["library_ids"] != nil {
		t.Fatalf("expected explicit library_ids: null restore, got %+v", lastPut)
	}
	if _, hasDl := lastPut["download_allowed"]; hasDl {
		t.Fatalf("Pass 1 revoke must NOT touch Pass 2's download_allowed! payload=%+v", lastPut)
	}
	if mayaAfterRevoke1.LibraryIDs != nil || mayaAfterRevoke1.TranscodeAllowed != nil || mayaAfterRevoke1.MaxStreams != nil || mayaAfterRevoke1.MaxPlaybackQuality != nil {
		t.Fatalf("expected Pass 1 overrides restored to nil, got %+v", mayaAfterRevoke1)
	}
	if mayaAfterRevoke1.DownloadAllowed == nil || !*mayaAfterRevoke1.DownloadAllowed || mayaAfterRevoke1.StreamPriority == nil || *mayaAfterRevoke1.StreamPriority != 180 {
		t.Fatalf("expected Pass 2 overrides preserved, got dl=%v prio=%v", mayaAfterRevoke1.DownloadAllowed, mayaAfterRevoke1.StreamPriority)
	}

	// 7. Advance clock past Pass 2 expiry and run ReconcileAll -> reverts Pass 2 cleanly!
	*nowPtr = baseNow.Add(13 * time.Hour)
	rec, err := svc.ReconcileAll(ctx)
	if err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}
	if rec.TimedPassesReverted != 1 {
		t.Fatalf("TimedPassesReverted = %d, want 1", rec.TimedPassesReverted)
	}
	fake.mu.Lock()
	mayaAfterExp2 := fake.users[4]
	fake.mu.Unlock()
	if mayaAfterExp2.DownloadAllowed != nil || mayaAfterExp2.StreamPriority != nil {
		t.Fatalf("expected Pass 2 overrides restored to nil, got %+v", mayaAfterExp2)
	}
	storedP2, _ := svc.store.GetTimedPass(pass2.ID)
	if storedP2.Status != "expired" {
		t.Fatalf("expected pass2 status=expired, got %q", storedP2.Status)
	}

	// 8. Test explicit baseline restoration + overlapping passes touching the SAME field.
	fake.mu.Lock()
	u4 := fake.users[4]
	origStreams := 1
	u4.MaxStreams = &origStreams
	u4.LibraryIDs = []string{"lib-kids"}
	fake.users[4] = u4
	fake.mu.Unlock()

	pA, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{
			MaxStreams:    intPtr(3),
			AddLibraryIDs: []string{"lib-movies"},
		},
	})
	if err != nil {
		t.Fatalf("pA: %v", err)
	}
	*nowPtr = nowPtr.Add(5 * time.Minute)
	pB, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 4,
		Overrides: store.TimedPassOverrideSpec{
			MaxStreams: intPtr(4),
		},
	})
	if err != nil {
		t.Fatalf("pB: %v", err)
	}

	// Expire pA first while pB still holds max_streams -> library_ids restores to explicit ["lib-kids"], max_streams stays 4!
	*nowPtr = pA.ExpiresAt.Add(time.Minute)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected 1 reverted pass, got %d", n)
	}
	fake.mu.Lock()
	uMid := fake.users[4]
	fake.mu.Unlock()
	if !slices.Equal(uMid.LibraryIDs, []string{"lib-kids"}) {
		t.Fatalf("expected explicit baseline [lib-kids] restored, got %v", uMid.LibraryIDs)
	}
	if uMid.MaxStreams == nil || *uMid.MaxStreams != 4 {
		t.Fatalf("expected pB's max_streams=4 untouched, got %v", uMid.MaxStreams)
	}

	// Expire pB next -> max_streams restores to the TRUE original baseline (1), not pA's boosted 3!
	*nowPtr = pB.ExpiresAt.Add(time.Minute)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected 1 reverted pass for pB, got %d", n)
	}
	fake.mu.Lock()
	uFinal := fake.users[4]
	fake.mu.Unlock()
	if uFinal.MaxStreams == nil || *uFinal.MaxStreams != 1 {
		t.Fatalf("expected true original max_streams=1 restored, got %v", uFinal.MaxStreams)
	}
}

func TestCreateGuestPassAutoCredsExpiryAndSeatQuota(t *testing.T) {
	baseNow := time.Date(2026, 4, 10, 18, 0, 0, 0, time.UTC)
	svc, fake, bin, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Tighten Bin MaxAccounts to 4 (currently 3 members: sarah, david, maya -> 1 seat left).
	_, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:          bin.Name,
		AccessGroupID: bin.AccessGroupID,
		ManagerUserIDs: []int{2},
		MaxAccounts:   4,
		BudgetMode:    store.BudgetModeOversubscribed,
		AllowInsights: true,
	})
	if err != nil {
		t.Fatalf("UpdateBin: %v", err)
	}

	// 1. Create instant guest pass with auto username & password.
	res, err := svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label:         "Weekend Cabin Guest",
		AccessGroupID: 11,
		DurationHours: 48,
	})
	if err != nil {
		t.Fatalf("CreateGuestPass: %v", err)
	}
	if !strings.HasPrefix(res.Username, "guest-") {
		t.Fatalf("expected auto guest- username, got %q", res.Username)
	}
	if len(res.Password) != 12 {
		t.Fatalf("expected 12-char password, got len %d", len(res.Password))
	}
	if res.ExpiryAction != "delete" || res.SubGroupName != "Kids Room" || res.Label != "Weekend Cabin Guest" {
		t.Fatalf("unexpected guest pass result: %+v", res)
	}
	if res.Member.ExpiresAt == nil || *res.Member.ExpiresAt != res.ExpiresAt {
		t.Fatalf("expected member view expiry %s, got %+v", res.ExpiresAt, res.Member.ExpiresAt)
	}

	// 2. Second guest pass fails because Bin seat quota (4/4) is full!
	_, err = svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label: "Too Many Guests",
	})
	assertStatus(t, err, http.StatusBadRequest)

	// 3. Advancing clock past 48h and sweeping auto-deletes the guest account!
	*nowPtr = baseNow.Add(49 * time.Hour)
	sweep, err := svc.SweepBinLifecycle(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("SweepBinLifecycle: %v", err)
	}
	if sweep.ExpiredDeleted != 1 || !slices.Contains(sweep.AffectedUsers, res.Username) {
		t.Fatalf("expected guest auto-deleted, got %+v", sweep)
	}
	if !slices.Contains(fake.deletedUserIDs, res.Member.NumericID()) {
		t.Fatalf("expected Silo DeleteUser called for guest %d, got %v", res.Member.NumericID(), fake.deletedUserIDs)
	}
}

func TestTranscodeCoachTipsAndMemberHub(t *testing.T) {
	baseNow := time.Date(2026, 4, 12, 20, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	david := Viewer{UserID: 3, UserName: "david", ProfileID: "p-david", ProfilePrimary: true, AccessGroupID: 10}

	dur := 1800.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:         "h1",
			UserID:            "3",
			Username:          "david",
			MediaTitle:        "Dune: Part Two",
			PlayMethod:        "transcode",
			VideoDecision:     strPtr("transcode"),
			AdaptationReasons: []string{"subtitle_burn_in_pgs"},
			ClientName:        strPtr("Chrome Web"),
			StartedAt:         baseNow.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-90 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     &dur,
		},
		{
			SessionID:         "h2",
			UserID:            "3",
			Username:          "david",
			MediaTitle:        "Blade Runner 2049",
			PlayMethod:        "transcode",
			VideoDecision:     strPtr("transcode"),
			AdaptationReasons: []string{"subtitle_burn_in"},
			ClientName:        strPtr("Chrome Web"),
			StartedAt:         baseNow.Add(-5 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-4 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:     &dur,
		},
		{
			SessionID:         "h3",
			UserID:            "3",
			Username:          "david",
			MediaTitle:        "Arrival",
			PlayMethod:        "direct_play",
			ClientName:        strPtr("Apple TV"),
			StartedAt:         baseNow.Add(-8 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-7 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:     &dur,
		},
		{
			SessionID:         "h4",
			UserID:            "4",
			Username:          "maya",
			MediaTitle:        "Inside Out 2",
			PlayMethod:        "transcode",
			VideoDecision:     strPtr("transcode"),
			SourceVideoCodec:  strPtr("hevc"),
			AdaptationReasons: []string{"video_codec_unsupported"},
			ClientName:        strPtr("Firefox"),
			StartedAt:         baseNow.Add(-3 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-2 * time.Hour).Format(time.RFC3339),
			PlayedSeconds:     &dur,
		},
		{
			SessionID:         "h5",
			UserID:            "2",
			Username:          "sarah",
			MediaTitle:        "Interstellar",
			PlayMethod:        "transcode",
			VideoDecision:     strPtr("copy"),
			AudioDecision:     strPtr("transcode"),
			AdaptationReasons: []string{"audio_channels_exceeded"},
			ClientName:        strPtr("iPhone"),
			StartedAt:         baseNow.Add(-1 * time.Hour).Format(time.RFC3339),
			EndedAt:           baseNow.Add(-30 * time.Minute).Format(time.RFC3339),
			PlayedSeconds:     &dur,
		},
	}
	fake.mu.Unlock()

	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	if len(ins.TranscodeCoach) != 3 {
		t.Fatalf("expected 3 TranscodeCoach tips, got %d: %+v", len(ins.TranscodeCoach), ins.TranscodeCoach)
	}
	// David (2 transcodes) comes first with subtitle_burn_in!
	if ins.TranscodeCoach[0].Username != "david" || ins.TranscodeCoach[0].PrimaryReason != "subtitle_burn_in" || ins.TranscodeCoach[0].TranscodeSessions != 2 {
		t.Fatalf("unexpected top tip: %+v", ins.TranscodeCoach[0])
	}
	// Verify Maya (video_codec with HEVC) and Sarah (audio_transcode).
	byUser := map[string]TranscodeCoachTip{}
	for _, tip := range ins.TranscodeCoach {
		byUser[tip.Username] = tip
	}
	if byUser["maya"].PrimaryReason != "video_codec" || !strings.Contains(byUser["maya"].ReasonLabel, "HEVC") {
		t.Fatalf("unexpected maya tip: %+v", byUser["maya"])
	}
	if byUser["sarah"].PrimaryReason != "audio_transcode" {
		t.Fatalf("unexpected sarah tip: %+v", byUser["sarah"])
	}

	// MemberHub includes David's personal TranscodeTip!
	hub, err := svc.GetMemberHub(ctx, david)
	if err != nil {
		t.Fatalf("GetMemberHub: %v", err)
	}
	if hub.TranscodeTip == nil || hub.TranscodeTip.PrimaryReason != "subtitle_burn_in" || hub.TranscodeTip.TranscodeSessions != 2 {
		t.Fatalf("expected david's personal transcode_tip in MemberHub, got %+v", hub.TranscodeTip)
	}

	// Also verify bitrate_limit classification directly.
	rk, _, _ := classifyTranscodeReason(insightEvent{
		playMethod:        "transcode",
		adaptationReasons: []string{"remote_bitrate_exceeded"},
	})
	if rk != "bitrate_limit" {
		t.Fatalf("expected bitrate_limit, got %q", rk)
	}
}

func TestSharingAndDeviceSprawlDetector(t *testing.T) {
	baseNow := time.Date(2026, 4, 12, 21, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	dur := 3600.0
	fake.mu.Lock()
	// David: overlapping history across 2 distinct IPs (>=30s) + 6 distinct IPs total + 5 distinct devices!
	// Maya: sequential (non-overlapping) plays from 2 IPs -> should NOT trigger simultaneous_multi_ip or sprawl!
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "d1", UserID: "3", Username: "david", MediaTitle: "Movie A", PlayMethod: "direct_play",
			ClientIP: strPtr("203.0.113.1"), DeviceID: strPtr("dev-1"), ClientName: strPtr("Apple TV"),
			StartedAt: baseNow.Add(-3 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-2 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "d2", UserID: "3", Username: "david", MediaTitle: "Movie B", PlayMethod: "direct_play",
			ClientIP: strPtr("198.51.100.2"), DeviceID: strPtr("dev-2"), ClientName: strPtr("iPhone"),
			StartedAt: baseNow.Add(-150 * time.Minute).Format(time.RFC3339), // overlaps d1 by 30 min!
			EndedAt:   baseNow.Add(-90 * time.Minute).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "d3", UserID: "3", Username: "david", MediaTitle: "Movie C", PlayMethod: "direct_play",
			ClientIP: strPtr("192.0.2.3"), DeviceID: strPtr("dev-3"), ClientName: strPtr("iPad"),
			StartedAt: baseNow.Add(-24 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-23 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "d4", UserID: "3", Username: "david", MediaTitle: "Movie D", PlayMethod: "direct_play",
			ClientIP: strPtr("192.0.2.4"), DeviceID: strPtr("dev-4"), ClientName: strPtr("Roku"),
			StartedAt: baseNow.Add(-48 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-47 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "d5", UserID: "3", Username: "david", MediaTitle: "Movie E", PlayMethod: "direct_play",
			ClientIP: strPtr("192.0.2.5"), DeviceID: strPtr("dev-5"), ClientName: strPtr("Android TV"),
			StartedAt: baseNow.Add(-72 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-71 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "d6", UserID: "3", Username: "david", MediaTitle: "Movie F", PlayMethod: "direct_play",
			ClientIP: strPtr("192.0.2.6"), DeviceID: strPtr("dev-5"), ClientName: strPtr("Android TV"),
			StartedAt: baseNow.Add(-96 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-95 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		// Maya sequential plays from 2 IPs (no overlap).
		{
			SessionID: "m1", UserID: "4", Username: "maya", MediaTitle: "Bluey", PlayMethod: "direct_play",
			ClientIP: strPtr("10.0.0.1"), DeviceID: strPtr("ipad-maya"), ClientName: strPtr("iPad"),
			StartedAt: baseNow.Add(-6 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-5 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
		{
			SessionID: "m2", UserID: "4", Username: "maya", MediaTitle: "Bluey", PlayMethod: "direct_play",
			ClientIP: strPtr("10.0.0.2"), DeviceID: strPtr("ipad-maya"), ClientName: strPtr("iPad"),
			StartedAt: baseNow.Add(-4 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-3 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
	}
	fake.mu.Unlock()

	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	kinds := map[string]SharingAlert{}
	for _, al := range ins.SharingAlerts {
		if al.Username == "maya" {
			t.Fatalf("did not expect any alert for maya, got %+v", al)
		}
		kinds[al.Kind] = al
	}
	if al, ok := kinds["simultaneous_multi_ip"]; !ok || al.Severity != "high" {
		t.Fatalf("expected high simultaneous_multi_ip alert, got %+v", kinds)
	}
	if al, ok := kinds["ip_sprawl"]; !ok || al.Severity != "high" || al.DistinctIPs != 6 {
		t.Fatalf("expected high ip_sprawl (6 IPs), got %+v", kinds)
	}
	if al, ok := kinds["device_sprawl"]; !ok || al.Severity != "medium" || al.DistinctDevices != 5 {
		t.Fatalf("expected medium device_sprawl (5 devices), got %+v", kinds)
	}
}

func TestOwnerUpgradeRadarAndContentionSampling(t *testing.T) {
	baseNow := time.Date(2026, 4, 12, 19, 0, 0, 0, time.UTC)
	svc, fake, binHot, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}

	// Create Warm Bin (group 20: 4 max streams) and Healthy Bin (group 30: 8 max streams).
	binWarm, err := svc.CreateBin(ctx, owner, BinInput{
		Name:          "Warm Bin",
		AccessGroupID: 20,
		MaxAccounts:   8,
		AllowInsights: true,
	})
	if err != nil {
		t.Fatalf("CreateBin warm: %v", err)
	}
	binHealthy, err := svc.CreateBin(ctx, owner, BinInput{
		Name:          "Healthy Bin",
		AccessGroupID: 30,
		MaxAccounts:   10,
		AllowInsights: true,
	})
	if err != nil {
		t.Fatalf("CreateBin healthy: %v", err)
	}

	// Simulate Oakwood Bin (4 max streams) hitting 4/4 twice (>=10m apart) and Warm Bin peaking at 3/4 (75%).
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "s1", UserID: "2", PlayMethod: "direct_play"},
		{SessionID: "s2", UserID: "3", PlayMethod: "transcode"},
		{SessionID: "s3", UserID: "4", PlayMethod: "transcode"},
		{SessionID: "s4", UserID: "2", PlayMethod: "direct_play"},
		// Warm Bin: 3 streams of 4 (75% -> warm).
		{SessionID: "w1", UserID: "5", PlayMethod: "direct_play"},
		{SessionID: "w2", UserID: "5", PlayMethod: "direct_play"},
		{SessionID: "w3", UserID: "5", PlayMethod: "direct_play"},
		// Healthy Bin: 1 stream of 8 (12.5% -> healthy).
		{SessionID: "h1", UserID: "6", PlayMethod: "direct_play"},
	}
	fake.mu.Unlock()

	svc.RunWatchdogTick(ctx)
	// Running again within 10 minutes should NOT duplicate the saturation sample.
	*nowPtr = baseNow.Add(3 * time.Minute)
	svc.RunWatchdogTick(ctx)

	// Running 12 minutes later appends a second saturation hit!
	*nowPtr = baseNow.Add(15 * time.Minute)
	svc.RunWatchdogTick(ctx)

	// Clear live sessions to confirm 7-day persisted contention history drives radar status.
	fake.mu.Lock()
	fake.sessions = nil
	fake.mu.Unlock()

	ov, err := svc.GetOwnerOverview(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerOverview: %v", err)
	}
	if len(ov.UpgradeRadar) != 3 {
		t.Fatalf("expected 3 radar rows, got %d", len(ov.UpgradeRadar))
	}
	// Sorted hot -> warm -> healthy!
	if ov.UpgradeRadar[0].BinID != binHot.ID || ov.UpgradeRadar[0].Status != "hot" || ov.UpgradeRadar[0].StreamSaturationHits7d != 2 || ov.UpgradeRadar[0].PeakStreams7d != 4 {
		t.Fatalf("unexpected row 0 (hot): %+v", ov.UpgradeRadar[0])
	}
	if ov.UpgradeRadar[1].BinID != binWarm.ID || ov.UpgradeRadar[1].Status != "warm" || ov.UpgradeRadar[1].PeakStreamPct != 75 {
		t.Fatalf("unexpected row 1 (warm): %+v", ov.UpgradeRadar[1])
	}
	if ov.UpgradeRadar[2].BinID != binHealthy.ID || ov.UpgradeRadar[2].Status != "healthy" {
		t.Fatalf("unexpected row 2 (healthy): %+v", ov.UpgradeRadar[2])
	}
}

func TestPerBinWebhooksFormattingTestAndWeeklyDigest(t *testing.T) {
	// Sunday 2026-04-12 18:00 UTC
	baseNow := time.Date(2026, 4, 12, 18, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Verify auto-detection helper for Silo-native providers ONLY (discord & generic).
	if got := detectWebhookFormat("auto", "https://discord.com/api/webhooks/123/abc"); got != "discord" {
		t.Fatalf("discord detect = %q", got)
	}
	if got := detectWebhookFormat("auto", "https://discordapp.com/api/webhooks/123/abc"); got != "discord" {
		t.Fatalf("discordapp detect = %q", got)
	}
	if got := detectWebhookFormat("auto", "https://hooks.slack.com/services/T0/B0/XYZ"); got != "generic" {
		t.Fatalf("non-discord URL should detect as generic, got %q", got)
	}
	if got := detectWebhookFormat("auto", "https://example.com/hook"); got != "generic" {
		t.Fatalf("generic detect = %q", got)
	}

	// Seed playback history for the Weekly "Bin Wrapped" Digest.
	dur := 3600.0
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "w-1", UserID: "3", Username: "david", MediaTitle: "Dune: Part Two", PlayMethod: "direct_play",
			StartedAt: baseNow.Add(-24 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-23 * time.Hour).Format(time.RFC3339), PlayedSeconds: &dur,
		},
	}
	fake.mu.Unlock()

	type capturedWebhook struct {
		Path           string
		ContentType    string
		EventHeader    string
		DeliveryHeader string
		Body           string
	}
	var capMu sync.Mutex
	var captured []capturedWebhook

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		capMu.Lock()
		captured = append(captured, capturedWebhook{
			Path:           r.URL.Path,
			ContentType:    r.Header.Get("Content-Type"),
			EventHeader:    r.Header.Get("X-Silo-Event"),
			DeliveryHeader: r.Header.Get("X-Silo-Delivery-Id"),
			Body:           string(raw),
		})
		capMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	defer svc.Close()
	svc.setAllowPrivateWebhooksForTest(true)
	svc.SetWebhookHTTPClient(whSrv.Client())

	// Reject non-Silo providers (e.g., slack / ntfy).
	for _, badFmt := range []string{"slack", "ntfy"} {
		_, err := svc.UpdateBinWebhooks(ctx, bin.ID, sarah, BinWebhookInput{
			Enabled: true, URL: whSrv.URL + "/" + badFmt, Format: badFmt,
		})
		assertStatus(t, err, http.StatusBadRequest)
	}

	// 1. Test both Silo-native formats (discord & generic) via TestBinWebhook.
	for _, format := range []string{"discord", "generic"} {
		svc.setAllowPrivateWebhooksForTest(true)
		_, err := svc.UpdateBinWebhooks(ctx, bin.ID, sarah, BinWebhookInput{
			Enabled:             true,
			URL:                 whSrv.URL + "/" + format,
			Format:              format,
			NotifyPoolFull:      true,
			NotifySharingAlert:  true,
			NotifyNewRequest:    true,
			WeeklyDigestEnabled: true,
			DigestDay:           0, // Sunday
			DigestHour:          18,
			DigestTimezone:      "UTC",
		})
		if err != nil {
			t.Fatalf("UpdateBinWebhooks(%s): %v", format, err)
		}
		res, err := svc.TestBinWebhook(ctx, bin.ID, sarah)
		if err != nil || !res.OK || res.FormatUsed != format {
			t.Fatalf("TestBinWebhook(%s) = %+v err=%v", format, res, err)
		}
	}

	capMu.Lock()
	if len(captured) != 2 {
		t.Fatalf("expected 2 captured test webhooks, got %d", len(captured))
	}
	// Discord: username "Silo Bins" + embeds + allowed_mentions
	var discPayload map[string]any
	if err := json.Unmarshal([]byte(captured[0].Body), &discPayload); err != nil || discPayload["username"] != "Silo Bins" {
		t.Fatalf("unexpected discord payload: %s", captured[0].Body)
	}
	if _, ok := discPayload["embeds"]; !ok {
		t.Fatalf("discord missing embeds: %s", captured[0].Body)
	}
	// Generic: event, delivery_id, bin_id, bin_name, title, message, timestamp, fields + X-Silo-* headers
	var genPayload map[string]any
	if err := json.Unmarshal([]byte(captured[1].Body), &genPayload); err != nil {
		t.Fatalf("generic JSON error: %v", err)
	}
	for _, key := range []string{"event", "delivery_id", "bin_id", "bin_name", "title", "message", "timestamp", "fields"} {
		if _, ok := genPayload[key]; !ok {
			t.Fatalf("generic payload missing %q: %s", key, captured[1].Body)
		}
	}
	if captured[1].EventHeader != "test" || captured[1].DeliveryHeader == "" {
		t.Fatalf("expected X-Silo-Event & X-Silo-Delivery-Id headers, got %+v", captured[1])
	}
	captured = nil
	capMu.Unlock()

	// 2. SendBinWeeklyDigestNow returns digest & delivers webhook.
	digRes, err := svc.SendBinWeeklyDigestNow(ctx, bin.ID, sarah)
	if err != nil || !digRes.OK || digRes.Digest == nil {
		t.Fatalf("SendBinWeeklyDigestNow = %+v err=%v", digRes, err)
	}
	if digRes.Digest.TotalSessions != 1 || digRes.Digest.TopViewerName != "david" || !slices.Contains(digRes.Digest.TopTitles, "Dune: Part Two") {
		t.Fatalf("unexpected weekly digest: %+v", digRes.Digest)
	}

	view, err := svc.GetBinWebhooks(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks: %v", err)
	}
	if view.Config.LastSentAt == nil || view.Config.LastDigestSentAt == nil || !strings.Contains(view.Config.LastStatus, "200") {
		t.Fatalf("expected persisted last_sent_at/last_digest_sent_at/last_status, got %+v", view.Config)
	}

	// 3. Test automatic watchdog notifications: pool_saturated + sharing_alert + new_request!
	capMu.Lock()
	captured = nil
	capMu.Unlock()

	// Seed baseline request so first tick initializes seenPendingReqs, then add a new request.
	fake.mu.Lock()
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-old", RequestedByUserID: "3", Title: "Old Request", State: "pending", Status: "pending"},
	}
	fake.mu.Unlock()
	svc.RunWatchdogTick(ctx)

	fake.mu.Lock()
	fake.requests = append(fake.requests, siloclient.MediaRequest{
		ID: "req-new", RequestedByUserID: "3", Title: "The Wild Robot", State: "pending", Status: "pending",
	})
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "s1", UserID: "3", ClientIP: "203.0.113.10", PlayMethod: "direct_play"},
		{SessionID: "s2", UserID: "3", ClientIP: "198.51.100.20", PlayMethod: "direct_play"},
		{SessionID: "s3", UserID: "2", ClientIP: "203.0.113.10", PlayMethod: "direct_play"},
		{SessionID: "s4", UserID: "4", ClientIP: "203.0.113.10", PlayMethod: "direct_play"},
	}
	fake.mu.Unlock()
	svc.RunWatchdogTick(ctx)
	_ = svc.FlushWebhooks(ctx)

	capMu.Lock()
	events := make([]string, 0, len(captured))
	for _, c := range captured {
		var m map[string]any
		if json.Unmarshal([]byte(c.Body), &m) == nil {
			if ev, ok := m["event"].(string); ok {
				events = append(events, ev)
			}
		}
	}
	capMu.Unlock()
	for _, want := range []string{WebhookEventPoolSaturated, WebhookEventSharingAlert, WebhookEventNewRequest} {
		if !slices.Contains(events, want) {
			t.Fatalf("expected automatic %q webhook event, got %v", want, events)
		}
	}
}
