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

type hhWave2FakeSilo struct {
	mu sync.Mutex

	groups      map[int64]siloclient.AccessGroup
	users       map[int]siloclient.AdminUser
	profiles    map[int][]siloclient.UserProfile
	sessions    []siloclient.PlaybackSession
	history     []siloclient.PlaybackHistoryEntry
	requests    []siloclient.MediaRequest
	invitations []siloclient.Invitation
	inviteCodes []siloclient.InviteCode
	catalog     []siloclient.CatalogItem

	approvedReqIDs []string
	declinedReqIDs []string
	nextInviteSeq  int

	listHistoryCalls    atomic.Int64
	listHistory30dCalls atomic.Int64
	clockNow            func() time.Time
}

func newHHWave2FakeSilo() *hhWave2FakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	activeNow := "2026-06-15T18:00:00Z"
	addedRecent := "2026-06-15T12:00:00Z"
	return &hhWave2FakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Family Household", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100, TranscodeAllowed: true},
			11: {ID: "11", ParentGroupID: &g10, Name: "Kids Sub-Bin", GroupMaxStreams: 2, GroupMaxTranscodes: 1, StreamPriority: 100},
			20: {ID: "20", Name: "Other Household", GroupMaxStreams: 2, GroupMaxTranscodes: 1, StreamPriority: 100},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Email: "owner@example.com", Role: "admin", IsOwner: true, Enabled: true, LastActiveAt: &activeNow},
			2: {ID: "2", Username: "sarah", Email: "sarah@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, LastActiveAt: &activeNow, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 3, MaxTranscodes: 2, RequestsAllowed: true}},
			3: {ID: "3", Username: "alex", Email: "alex@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, LastActiveAt: &activeNow, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, RequestsAllowed: true}},
			4: {ID: "4", Username: "outsider", Email: "outsider@example.com", Role: "user", Enabled: true, AccessGroupID: &g20, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			5: {ID: "5", Username: "kidacct", Email: "kid@example.com", Role: "user", Enabled: true, AccessGroupID: &g11, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {
				{ID: "p-sarah", Name: "Sarah", IsPrimary: true, IsChild: false},
				{ID: "p-maya", Name: "Maya", IsPrimary: false, IsChild: true},
				{ID: "p-leo", Name: "Leo", IsPrimary: false, IsChild: true},
			},
			3: {
				{ID: "p-alex", Name: "Alex", IsPrimary: true, IsChild: false},
			},
			4: {
				{ID: "p-outsider", Name: "Outsider", IsPrimary: true, IsChild: false},
			},
			5: {
				{ID: "p-kidacct", Name: "Kiddo", IsPrimary: true, IsChild: true},
			},
		},
		catalog: []siloclient.CatalogItem{
			{ContentID: "movie:secret-thriller", Title: "Secret Thriller Night", Type: "movie", Year: 2025, ContentRating: "PG-13", AddedAt: &addedRecent},
			{ContentID: "movie:cartoon", Title: "Space Penguins", Type: "movie", Year: 2026, ContentRating: "PG", AddedAt: &addedRecent},
		},
	}
}

func (f *hhWave2FakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-hh2"`)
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
		rawID := strings.TrimPrefix(p, "/api/v2/admin/access-groups/")
		gid, _ := strconv.ParseInt(rawID, 10, 64)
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
		rawID := strings.TrimPrefix(p, "/api/v2/admin/users/")
		uid, _ := strconv.Atoi(rawID)
		f.mu.Lock()
		u, ok := f.users[uid]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "user not found"})
			return
		}
		writeJSON(http.StatusOK, u)
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/profiles"):
		rawID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/profiles")
		uid, _ := strconv.Atoi(rawID)
		f.mu.Lock()
		items := append([]siloclient.UserProfile(nil), f.profiles[uid]...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return

	case m == http.MethodGet && strings.Contains(p, "/catalog/recently-added"):
		f.mu.Lock()
		items := append([]siloclient.CatalogItem(nil), f.catalog...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.Contains(p, "/catalog"):
		f.mu.Lock()
		items := append([]siloclient.CatalogItem(nil), f.catalog...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && strings.Contains(p, "/allowed-titles"):
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return

	case m == http.MethodGet && strings.Contains(p, "/allowed-titles"):
		writeJSON(http.StatusOK, map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && (p == "/api/v2/admin/sessions" || p == "/api/v2/sessions"):
		f.mu.Lock()
		items := append([]siloclient.PlaybackSession(nil), f.sessions...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return

	case m == http.MethodGet && p == "/api/v2/admin/playback-history":
		f.listHistoryCalls.Add(1)
		if ea := r.URL.Query().Get("ended_after"); ea != "" {
			if parsed, err := time.Parse(time.RFC3339, ea); err == nil {
				refNow := time.Now().UTC()
				f.mu.Lock()
				if f.clockNow != nil {
					refNow = f.clockNow().UTC()
				}
				f.mu.Unlock()
				// Any query looking back more than 14 days from the active clock counts as a 30-day rewind scan!
				if refNow.Sub(parsed) > 14*24*time.Hour {
					f.listHistory30dCalls.Add(1)
				}
			}
		}
		uidQ, _ := strconv.Atoi(r.URL.Query().Get("user_id"))
		pidQ := strings.TrimSpace(r.URL.Query().Get("profile_id"))
		f.mu.Lock()
		all := append([]siloclient.PlaybackHistoryEntry(nil), f.history...)
		f.mu.Unlock()
		filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(all))
		for _, h := range all {
			if uidQ > 0 && h.NumericUserID() != uidQ {
				continue
			}
			if pidQ != "" && strings.TrimSpace(h.ProfileID) != pidQ {
				continue
			}
			filtered = append(filtered, h)
		}
		writeJSON(http.StatusOK, map[string]any{"items": filtered, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && p == "/api/v2/admin/requests":
		f.mu.Lock()
		items := append([]siloclient.MediaRequest(nil), f.requests...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/approve"):
		reqID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/approve")
		f.mu.Lock()
		f.approvedReqIDs = append(f.approvedReqIDs, reqID)
		for i := range f.requests {
			if f.requests[i].ID == reqID {
				f.requests[i].Status = "approved"
				f.requests[i].State = "approved"
				f.requests[i].Outcome = "approved"
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/decline"):
		reqID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/requests/"), "/decline")
		var body struct {
			Reason string `json:"reason"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.declinedReqIDs = append(f.declinedReqIDs, reqID)
		for i := range f.requests {
			if f.requests[i].ID == reqID {
				f.requests[i].Status = "declined"
				f.requests[i].State = "declined"
				f.requests[i].Outcome = "declined"
				f.requests[i].OutcomeReason = body.Reason
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return

	case m == http.MethodGet && p == "/api/v2/admin/invitations":
		f.mu.Lock()
		items := append([]siloclient.Invitation(nil), f.invitations...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && p == "/api/v2/admin/invitations":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.nextInviteSeq++
		invID := fmt.Sprintf("inv_%d", f.nextInviteSeq)
		gidStr, _ := body["access_group_id"].(string)
		emailStr, _ := body["email"].(string)
		delivStr, _ := body["delivery"].(string)
		noteStr, _ := body["note"].(string)
		inv := siloclient.Invitation{
			ID:            invID,
			Email:         emailStr,
			Delivery:      delivStr,
			Role:          "user",
			AccessGroupID: &gidStr,
			Status:        "pending",
			Note:          noteStr,
			ExpiresAt:     "2026-06-22T18:00:00Z",
		}
		f.invitations = append(f.invitations, inv)
		f.mu.Unlock()
		writeJSON(http.StatusCreated, siloclient.InvitationDelivery{
			Invitation:     inv,
			ClaimURL:       "https://silo.example/invite/" + invID,
			DeliveryStatus: "created",
		})
		return

	case m == http.MethodDelete && strings.HasPrefix(p, "/api/v2/admin/invitations/"):
		invID := strings.TrimPrefix(p, "/api/v2/admin/invitations/")
		f.mu.Lock()
		for i := range f.invitations {
			if f.invitations[i].ID == invID {
				f.invitations[i].Status = "revoked"
			}
		}
		f.mu.Unlock()
		writeJSON(http.StatusNoContent, nil)
		return

	case m == http.MethodGet && p == "/api/v2/admin/invite-codes":
		f.mu.Lock()
		items := append([]siloclient.InviteCode(nil), f.inviteCodes...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && p == "/api/v2/admin/invite-codes":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		codeStr, _ := body["code"].(string)
		labelStr, _ := body["label"].(string)
		gidStr, _ := body["access_group_id"].(string)
		maxUses := 1
		if v, ok := body["max_uses"].(float64); ok && v > 0 {
			maxUses = int(v)
		}
		f.mu.Lock()
		ic := siloclient.InviteCode{
			ID:            "code_" + strings.ToLower(codeStr),
			Code:          codeStr,
			Label:         labelStr,
			AccessGroupID: &gidStr,
			MaxUses:       maxUses,
			UseCount:      0,
			Enabled:       true,
		}
		f.inviteCodes = append(f.inviteCodes, ic)
		f.mu.Unlock()
		writeJSON(http.StatusCreated, ic)
		return

	case m == http.MethodDelete && strings.HasPrefix(p, "/api/v2/admin/invite-codes/"):
		codeID := strings.TrimPrefix(p, "/api/v2/admin/invite-codes/")
		f.mu.Lock()
		kept := make([]siloclient.InviteCode, 0, len(f.inviteCodes))
		for _, c := range f.inviteCodes {
			if c.ID != codeID {
				kept = append(kept, c)
			}
		}
		f.inviteCodes = kept
		f.mu.Unlock()
		writeJSON(http.StatusNoContent, nil)
		return
	}

	writeJSON(http.StatusNotFound, map[string]any{"detail": "not found: " + m + " " + p})
}

func setupHHWave2TestEnv(t *testing.T) (*Service, *hhWave2FakeSilo, store.Bin) {
	t.Helper()
	fake := newHHWave2FakeSilo()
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

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name:                   "Miller Family",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            6,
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

// ============================================================================
// HH-02: Simple Family-Routine Setup Over Existing Time Controls
// ============================================================================

func TestHH02FamilyRoutinesLifecycleIdempotencyAndPreview(t *testing.T) {
	ctx := context.Background()
	svc, _, bin := setupHHWave2TestEnv(t)

	// Fixed Wednesday 2026-06-17 19:00 EDT (23:00 UTC)
	locNY, _ := time.LoadLocation("America/New_York")
	fixedNow := time.Date(2026, 6, 17, 19, 0, 0, 0, locNY).UTC()
	svc.setClock(func() time.Time { return fixedNow })

	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}

	// 1. Pre-create a manually configured custom device rule AND a stricter manual rule.
	customDeviceRule, err := svc.CreateTimeRule(ctx, bin.ID, sarahMgr, TimeRuleInput{
		Name:              "iPad Only Cap",
		Enabled:           true,
		Timezone:          "America/New_York",
		ScopeKind:         "profile",
		TargetUserID:      2,
		TargetProfileID:   "p-maya",
		EnforcementMode:   "stop_all",
		DeviceFilterMode:  store.DeviceFilterInclude,
		DeviceCategories:  []string{store.DeviceCategoryMobileTablet},
		DailyLimitMinutes: 45,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule custom device: %v", err)
	}

	stricterRule, err := svc.CreateTimeRule(ctx, bin.ID, sarahMgr, TimeRuleInput{
		Name:               "Strict School Week Cap",
		Enabled:            true,
		Timezone:           "America/New_York",
		ScopeKind:          "profile",
		TargetUserID:       2,
		TargetProfileID:    "p-maya",
		EnforcementMode:    "stop_all",
		DailyLimitMinutes:  60,
		WeeklyLimitMinutes: 300,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule stricter: %v", err)
	}

	// 2. Helper CANNOT create, edit, or delete routines (403 Forbidden!).
	routineInput := FamilyRoutineInput{
		Name:                "Kids Bedtime",
		Timezone:            "America/New_York",
		Targets:             []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-maya"}, {UserID: 2, ProfileID: "p-leo"}},
		SchoolNights:        []int{0, 1, 2, 3, 4},
		WakeTime:            "07:00",
		SchoolBedtime:       "20:30",
		WeekendBedtime:      "22:00",
		DailyLimitMinutes:   120,
		WeekendLimitMinutes: 180,
	}
	if _, err := svc.CreateFamilyRoutine(ctx, bin.ID, alexHelper, routineInput); err == nil {
		t.Fatal("expected Helper CreateFamilyRoutine to be rejected")
	} else {
		var svcErr *Error
		if !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for Helper CreateFamilyRoutine, got %v", err)
		}
	}

	// 3. Preview detects stricter existing rule conflict, custom device rule note,
	//    Fri/Sat vs Sun-Thu schedule, DST transition, and explains bonus interaction!
	previewWed, err := svc.PreviewFamilyRoutine(ctx, bin.ID, sarahMgr, FamilyRoutinePreviewInput{
		Routine: routineInput,
		UserID:  2,
		ProfileID: "p-maya",
		Date:    "2026-06-17", // Wednesday (school night)
		Time:    "21:00",      // after 8:30 PM school bedtime -> blocked!
	})
	if err != nil {
		t.Fatalf("PreviewFamilyRoutine Wed: %v", err)
	}
	if !strings.Contains(previewWed.PlainSummary, "Maya and Leo") || !strings.Contains(previewWed.PlainSummary, "8:30 PM") {
		t.Fatalf("unexpected plain summary: %q", previewWed.PlainSummary)
	}
	if previewWed.FocusedPerson == nil || previewWed.FocusedPerson.EffectivePolicy.ReasonCode != PolicyReasonBedtime {
		t.Fatalf("expected Wednesday 9:00 PM to be blocked by bedtime, got %+v", previewWed.FocusedPerson)
	}
	if len(previewWed.Conflicts) < 2 {
		t.Fatalf("expected conflict warnings for stricter rule + custom device rule, got %+v", previewWed.Conflicts)
	}
	if !strings.Contains(strings.ToLower(previewWed.BonusInteractionNote), "never override gate hours") ||
		!strings.Contains(strings.ToLower(previewWed.BonusInteractionNote), "weekly") {
		t.Fatalf("expected explicit Gate Hours + weekly bonus interaction note, got %q", previewWed.BonusInteractionNote)
	}

	// Friday 9:00 PM -> allowed until 10:00 PM weekend bedtime!
	previewFri, err := svc.PreviewFamilyRoutine(ctx, bin.ID, sarahMgr, FamilyRoutinePreviewInput{
		Routine:   routineInput,
		UserID:    2,
		ProfileID: "p-leo",
		Date:      "2026-06-19", // Friday
		Time:      "21:00",
	})
	if err != nil {
		t.Fatalf("PreviewFamilyRoutine Fri: %v", err)
	}
	if previewFri.FocusedPerson == nil || previewFri.FocusedPerson.EffectivePolicy.Status != PolicyStatusAllowed {
		t.Fatalf("expected Friday 9:00 PM to be allowed before 10:00 PM weekend bedtime, got %+v", previewFri.FocusedPerson)
	}

	// Overnight window + DST spring-forward date (2026-03-08 America/New_York)
	overnightInput := routineInput
	overnightInput.WeekendBedtime = "00:30"
	previewDST, err := svc.PreviewFamilyRoutine(ctx, bin.ID, sarahMgr, FamilyRoutinePreviewInput{
		Routine:   overnightInput,
		UserID:    2,
		ProfileID: "p-leo",
		Date:      "2026-03-08", // Sunday 00:15 AM (inside Saturday's 07:00 -> 00:30 overnight window!)
		Time:      "00:15",
	})
	if err != nil {
		t.Fatalf("PreviewFamilyRoutine overnight/DST: %v", err)
	}
	if previewDST.FocusedPerson == nil || previewDST.FocusedPerson.EffectivePolicy.Status != PolicyStatusAllowed {
		t.Fatalf("expected Sat->Sun 00:15 inside 00:30 overnight weekend window to be allowed, got %+v", previewDST.FocusedPerson)
	}

	// 4. Create routine -> generates 2 managed rules (Maya & Leo); adults (Sarah, Alex) excluded!
	created, err := svc.CreateFamilyRoutine(ctx, bin.ID, sarahMgr, routineInput)
	if err != nil {
		t.Fatalf("CreateFamilyRoutine: %v", err)
	}
	if len(created.RuleIDs) != 2 {
		t.Fatalf("expected 2 managed rule IDs, got %+v", created.RuleIDs)
	}
	allRules := svc.store.ListTimeRules(bin.ID)
	if len(allRules) != 4 { // 2 manual + 2 managed
		t.Fatalf("expected 4 total rules (2 manual + 2 managed), got %d", len(allRules))
	}
	for _, r := range allRules {
		if r.ManagedByRoutineID == created.ID && (r.TargetProfileID == "p-sarah" || r.TargetUserID == 3) {
			t.Fatalf("adult should NOT have a generated routine rule: %+v", r)
		}
	}

	// 5. Re-saving the routine twice does NOT duplicate rules and preserves rule IDs!
	updated1, err := svc.UpdateFamilyRoutine(ctx, bin.ID, created.ID, sarahMgr, routineInput)
	if err != nil {
		t.Fatalf("UpdateFamilyRoutine #1: %v", err)
	}
	updated2, err := svc.UpdateFamilyRoutine(ctx, bin.ID, created.ID, sarahMgr, routineInput)
	if err != nil {
		t.Fatalf("UpdateFamilyRoutine #2: %v", err)
	}
	if len(svc.store.ListTimeRules(bin.ID)) != 4 {
		t.Fatalf("re-saving routine must NOT duplicate rules, got %d rules", len(svc.store.ListTimeRules(bin.ID)))
	}
	if updated1.RuleIDs[0] != created.RuleIDs[0] || updated2.RuleIDs[0] != created.RuleIDs[0] {
		t.Fatalf("expected managed rule IDs preserved across re-saves: %v -> %v -> %v", created.RuleIDs, updated1.RuleIDs, updated2.RuleIDs)
	}

	// 6. Helper still rejected on Update & Delete (403)
	if _, err := svc.UpdateFamilyRoutine(ctx, bin.ID, created.ID, alexHelper, routineInput); err == nil {
		t.Fatal("expected Helper UpdateFamilyRoutine 403")
	}
	if err := svc.DeleteFamilyRoutine(ctx, bin.ID, created.ID, alexHelper); err == nil {
		t.Fatal("expected Helper DeleteFamilyRoutine 403")
	}

	// 7. Deleting routine removes ONLY its managed rules and keeps manual/custom device rules untouched!
	if err := svc.DeleteFamilyRoutine(ctx, bin.ID, created.ID, sarahMgr); err != nil {
		t.Fatalf("DeleteFamilyRoutine: %v", err)
	}
	remaining := svc.store.ListTimeRules(bin.ID)
	if len(remaining) != 2 {
		t.Fatalf("expected 2 manual rules preserved after deleting routine, got %d", len(remaining))
	}
	ids := map[string]bool{remaining[0].ID: true, remaining[1].ID: true}
	if !ids[customDeviceRule.ID] || !ids[stricterRule.ID] {
		t.Fatalf("manual custom rules were modified or lost: %+v", remaining)
	}

	// 8. Bedtime-only routine (DailyLimitMinutes = 0) skips budgets cleanly!
	bedtimeOnly, err := svc.CreateFamilyRoutine(ctx, bin.ID, sarahMgr, FamilyRoutineInput{
		Name:                "Bedtime Only",
		Timezone:            "America/New_York",
		Targets:             []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-leo"}},
		WakeTime:            "07:00",
		SchoolBedtime:       "20:30",
		DailyLimitMinutes:   0,
		WeekendLimitMinutes: 0,
	})
	if err != nil {
		t.Fatalf("CreateFamilyRoutine bedtime-only: %v", err)
	}
	genRule, err := svc.store.GetTimeRule(bin.ID, bedtimeOnly.RuleIDs[0])
	if err != nil {
		t.Fatalf("GetTimeRule bedtime-only: %v", err)
	}
	if genRule.DailyLimitMinutes != 0 || genRule.WeekendLimitMinutes != 0 || genRule.WeeklyLimitMinutes != 0 {
		t.Fatalf("expected bedtime-only routine to skip budgets, got %+v", genRule)
	}
}

// ============================================================================
// HH-04: Shared Approval Inbox, Decision Receipts, 409 Race & Notifications
// ============================================================================

func TestHH04UnifiedInboxSimultaneousDecisionsReceiptsAndNotifications(t *testing.T) {
	ctx := context.Background()
	svc, fake, bin := setupHHWave2TestEnv(t)

	locNY, _ := time.LoadLocation("America/New_York")
	fixedNow := time.Date(2026, 6, 17, 19, 30, 0, 0, locNY).UTC()
	svc.setClock(func() time.Time { return fixedNow })

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	mayaChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-maya", ProfileName: "Maya", ProfilePrimary: false}

	// Create a routine with bedtime 8:30 PM + 60m daily cap for Maya.
	_, err := svc.CreateFamilyRoutine(ctx, bin.ID, sarahMgr, FamilyRoutineInput{
		Name:              "Maya Routine",
		Timezone:          "America/New_York",
		Targets:           []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-maya"}},
		WakeTime:          "07:00",
		SchoolBedtime:     "20:30",
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateFamilyRoutine: %v", err)
	}

	// Seed a pending media request for Alex + an extra-time ask from Maya + a title pass ask from Maya.
	yr := 2025
	fake.mu.Lock()
	fake.requests = append(fake.requests, siloclient.MediaRequest{
		ID:                   "req_secret_1",
		RequestedByUserID:    "3",
		RequestedByProfileID: "p-alex",
		Title:                "Secret Thriller Night",
		MediaType:            "movie",
		Year:                 &yr,
		Status:               "pending",
		State:                "pending",
		CreatedAt:            fixedNow.Format(time.RFC3339),
	})
	fake.mu.Unlock()

	askExtra, err := svc.CreateMyBinAsk(ctx, mayaChild, MemberAskCreateInput{
		Kind:             store.MemberAskKindExtraTime,
		RequestedMinutes: 15,
		Note:             "Finish my episode please",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk extra_time: %v", err)
	}
	askTitle, err := svc.CreateMyBinAsk(ctx, mayaChild, MemberAskCreateInput{
		Kind:          store.MemberAskKindTitlePass,
		MediaItemID:   "movie:secret-thriller",
		DurationHours: 24,
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk title_pass: %v", err)
	}

	// 1. Unified inbox merges asks + media requests.
	inbox, err := svc.GetBinInbox(ctx, bin.ID, "all", "pending", alexHelper)
	if err != nil {
		t.Fatalf("GetBinInbox: %v", err)
	}
	if inbox.PendingCount != 3 || inbox.PendingAsks != 2 || inbox.PendingMedia != 1 {
		t.Fatalf("unexpected inbox counts: %+v", inbox)
	}

	// 2. Notification privacy & deduplication:
	//    Alex (Helper) received notifications for pending asks; LockScreenPreview omits private title!
	alexNotifs, err := svc.ListMyNotifications(ctx, alexHelper, bin.ID, false)
	if err != nil {
		t.Fatalf("ListMyNotifications alex: %v", err)
	}
	if alexNotifs.UnreadCount < 2 {
		t.Fatalf("expected at least 2 unread approval notifications for helper Alex, got %d", alexNotifs.UnreadCount)
	}
	for _, n := range alexNotifs.Items {
		if n.ItemID == askTitle.ID && strings.Contains(n.LockScreenPreview, "Secret Thriller Night") {
			t.Fatalf("private title MUST be omitted from lock_screen_preview by default, got %q", n.LockScreenPreview)
		}
	}
	// Duplicate delivery with same DedupeKey creates at most 1 visible notification!
	freshBin, _ := svc.store.GetBin(bin.ID)
	svc.enqueueBinNotificationsPostCommit(bin.ID, buildAskPendingNotifications(freshBin, askExtra, fixedNow))
	alexNotifsAfterRetry, _ := svc.ListMyNotifications(ctx, alexHelper, bin.ID, false)
	if len(alexNotifsAfterRetry.Items) != len(alexNotifs.Items) {
		t.Fatalf("expected DedupeKey to prevent duplicate notifications: before=%d after=%d", len(alexNotifs.Items), len(alexNotifsAfterRetry.Items))
	}

	// 3. Simultaneous approve/approve race on extra_time ask -> exactly 1 succeeds,
	//    loser receives 409 Conflict with already_decided=true + committed DecisionReceipt, NEVER double-grants!
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = svc.ApproveBinMemberAsk(ctx, bin.ID, askExtra.ID, sarahMgr, MemberAskResolveInput{ManagerNote: "Sure!"})
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = svc.ApproveBinMemberAsk(ctx, bin.ID, askExtra.ID, alexHelper, MemberAskResolveInput{ManagerNote: "Okay!"})
	}()
	wg.Wait()

	successes := 0
	var conflictErr *Error
	for _, e := range errs {
		if e == nil {
			successes++
		} else if errors.As(e, &conflictErr) && conflictErr.Status == http.StatusConflict {
			// expected
		} else {
			t.Fatalf("unexpected concurrent approval error: %v", e)
		}
	}
	if successes != 1 || conflictErr == nil {
		t.Fatalf("expected 1 success + 1 409 Conflict, got successes=%d errs=%v", successes, errs)
	}
	if conflictErr.Payload["already_decided"] != true {
		t.Fatalf("expected already_decided=true in 409 payload, got %+v", conflictErr.Payload)
	}
	rcpt, ok := conflictErr.Payload["receipt"].(store.DecisionReceipt)
	if !ok || rcpt.ItemID != askExtra.ID || !strings.Contains(rcpt.EffectiveResult, "+15m") || !strings.Contains(rcpt.EffectiveResult, "8:30 PM") {
		t.Fatalf("expected rich DecisionReceipt with bedtime note in 409 payload, got %+v", conflictErr.Payload["receipt"])
	}

	// Verify NOT double-granted (+15m total, NOT +30m!)
	rules := svc.store.ListTimeRules(bin.ID)
	if len(rules) != 1 || rules[0].BonusMinutes != 15 {
		t.Fatalf("expected exactly +15m bonus (no double grant), got %+v", rules)
	}

	// Also approve/decline stale tap returns 409 with committed receipt!
	if _, err := svc.DeclineBinMemberAsk(ctx, bin.ID, askExtra.ID, alexHelper, MemberAskResolveInput{}); err == nil {
		t.Fatal("expected Decline on already-approved ask to return 409")
	} else {
		var ce *Error
		if !errors.As(err, &ce) || ce.Status != http.StatusConflict || ce.Payload["already_decided"] != true {
			t.Fatalf("expected structured 409 on stale decline, got %v", err)
		}
	}

	// 4. Two-stage preapproval labeling (#4) for media requests!
	_, err = svc.UpdateBin(ctx, admin, bin.ID, BinInput{
		Name:                   bin.Name,
		AccessGroupID:          bin.AccessGroupID,
		ManagerUserIDs:         bin.ManagerUserIDs,
		ManagerRoles:           bin.ManagerRoles,
		MaxAccounts:            bin.MaxAccounts,
		BudgetMode:             bin.BudgetMode,
		AllowSubBins:           bin.AllowSubBins,
		AllowSharedCollections: bin.AllowSharedCollections,
		AllowHomeLayout:        bin.AllowHomeLayout,
		AllowStopStreams:       bin.AllowStopStreams,
		AllowRequestModeration: true,
		RequestModerationMode:  store.RequestModerationModeTwoStage,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatalf("UpdateBin two_stage_preapproval: %v", err)
	}
	if err := svc.ModerateBinRequest(ctx, bin.ID, "req_secret_1", "approve", "", sarahMgr); err != nil {
		t.Fatalf("ModerateBinRequest preapprove: %v", err)
	}
	inboxResolved, err := svc.GetBinInbox(ctx, bin.ID, "media", "resolved", sarahMgr)
	if err != nil {
		t.Fatalf("GetBinInbox resolved media: %v", err)
	}
	if inboxResolved.ModerationMode != store.RequestModerationModeTwoStage {
		t.Fatalf("expected two_stage_preapproval mode, got %q", inboxResolved.ModerationMode)
	}
	if len(inboxResolved.Items) != 1 || inboxResolved.Items[0].Receipt == nil ||
		inboxResolved.Items[0].Receipt.Decision != store.ReceiptDecisionPreapproved ||
		!strings.Contains(inboxResolved.Items[0].Receipt.EffectiveResult, "Pre-approved") {
		t.Fatalf("expected preapproved receipt, got %+v", inboxResolved.Items)
	}

	// Second approve on same media request returns 409 with committed preapproved receipt!
	if err := svc.ModerateBinRequest(ctx, bin.ID, "req_secret_1", "approve", "", alexHelper); err == nil {
		t.Fatal("expected second ModerateBinRequest to return 409")
	} else {
		var ce *Error
		if !errors.As(err, &ce) || ce.Status != http.StatusConflict || ce.Payload["already_decided"] != true {
			t.Fatalf("expected structured 409 on duplicate media approval, got %v", err)
		}
	}

	// 5. Removed helper CANNOT read old private Bin notifications!
	firstAlexNotifID := alexNotifs.Items[0].ID
	if _, err := svc.RemoveBinManager(ctx, bin.ID, 3, sarahMgr); err != nil {
		t.Fatalf("RemoveBinManager alex: %v", err)
	}
	afterRemoval, err := svc.ListMyNotifications(ctx, alexHelper, bin.ID, false)
	if err != nil {
		t.Fatalf("ListMyNotifications after removal: %v", err)
	}
	for _, n := range afterRemoval.Items {
		if n.RequiresRole == store.NotificationRoleHelperOrManager {
			t.Fatalf("removed helper must NEVER see helper/manager notifications, got %+v", n)
		}
	}
	if err := svc.MarkNotificationRead(ctx, alexHelper, firstAlexNotifID); err == nil {
		t.Fatal("expected removed helper MarkNotificationRead on manager notification to fail with 403")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for removed helper MarkNotificationRead, got %v", err)
		}
	}
}

// ============================================================================
// HH-13: Guided Family Setup, Checklist, Seat Accuracy & Safe Helper Invites
// ============================================================================

func TestHH13SetupChecklistAndRoleBoundHelperInvites(t *testing.T) {
	ctx := context.Background()
	svc, fake, bin := setupHHWave2TestEnv(t)

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	outsider := Viewer{UserID: 4, UserName: "outsider", ProfileID: "p-outsider", ProfilePrimary: true}
	kidAcct := Viewer{UserID: 5, UserName: "kidacct", ProfileID: "p-kidacct", ProfilePrimary: true}

	// 1. Setup checklist live state & seat summary accuracy.
	cl1, err := svc.GetBinSetupChecklist(ctx, bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetBinSetupChecklist: %v", err)
	}
	if cl1.SeatSummary.UsedAccounts != 3 || cl1.SeatSummary.MaxAccounts != 6 || cl1.SeatSummary.RemainingSeats != 3 {
		t.Fatalf("unexpected seat summary: %+v", cl1.SeatSummary)
	}
	if cl1.CompletedSteps != 2 || cl1.Ready {
		t.Fatalf("expected 2/4 steps initially (adults + people), got %d/%d", cl1.CompletedSteps, cl1.TotalSteps)
	}

	// Persist resumable checklist updates ("no child routines needed" + "approval tested" + dismiss).
	tTrue := true
	cl2, err := svc.UpdateBinSetupChecklist(ctx, bin.ID, sarahMgr, BinSetupChecklistUpdateInput{
		NoChildRoutinesNeeded: &tTrue,
		MarkApprovalTested:    &tTrue,
		Dismissed:             &tTrue,
	})
	if err != nil {
		t.Fatalf("UpdateBinSetupChecklist: %v", err)
	}
	if cl2.CompletedSteps != 4 || !cl2.Ready || !cl2.Dismissed {
		t.Fatalf("expected 4/4 Ready & dismissed, got %+v", cl2)
	}

	// Owner overview exposes compact SetupProgress badge!
	ownerOv, err := svc.GetOwnerOverview(ctx, admin)
	if err != nil {
		t.Fatalf("GetOwnerOverview: %v", err)
	}
	if len(ownerOv.Bins) != 1 || ownerOv.Bins[0].SetupProgress == nil || !ownerOv.Bins[0].SetupProgress.Ready {
		t.Fatalf("expected Ready setup_progress in OwnerOverview, got %+v", ownerOv.Bins)
	}

	// 2. Role-bound Helper invitations security enforcement:
	//    - Cannot grant "manager" or "admin" via invite (403)
	if _, err := svc.CreateBinInvite(ctx, bin.ID, sarahMgr, BinInviteCreateInput{
		Email:         "spouse@example.com",
		Delivery:      "link",
		AccessGroupID: 10,
		IntendedRole:  store.ManagerRoleFull,
	}); err == nil {
		t.Fatal("expected manager intended_role invite to be rejected with 403")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for manager intended_role, got %v", err)
		}
	}

	//    - Helper cannot create helper invites (403)
	if _, err := svc.CreateBinInvite(ctx, bin.ID, alexHelper, BinInviteCreateInput{
		Email:         "spouse@example.com",
		Delivery:      "link",
		AccessGroupID: 10,
		IntendedRole:  store.ManagerRoleHelper,
	}); err == nil {
		t.Fatal("expected helper CreateBinInvite to fail with 403")
	}

	//    - Helper invite targeting a Kids Sub-Bin rejected (400)
	if _, err := svc.CreateBinInvite(ctx, bin.ID, sarahMgr, BinInviteCreateInput{
		Email:         "spouse@example.com",
		Delivery:      "link",
		AccessGroupID: 11,
		IntendedRole:  store.ManagerRoleHelper,
	}); err == nil {
		t.Fatal("expected helper invite on Sub-Bin to be rejected")
	}

	//    - Create valid single-recipient Adult Helper invite for spouse@example.com + generic signup code.
	helperInv, err := svc.CreateBinInvite(ctx, bin.ID, sarahMgr, BinInviteCreateInput{
		Email:         "spouse@example.com",
		Delivery:      "link",
		AccessGroupID: 10,
		IntendedRole:  store.ManagerRoleHelper,
	})
	if err != nil {
		t.Fatalf("CreateBinInvite(helper): %v", err)
	}
	signupCode, err := svc.CreateBinInviteCode(ctx, bin.ID, sarahMgr, BinInviteCodeCreateInput{
		Code:          "FAM-OPEN",
		Label:         "Generic Signup",
		AccessGroupID: 10,
		MaxUses:       2,
	})
	if err != nil {
		t.Fatalf("CreateBinInviteCode: %v", err)
	}

	// Verify seat summary counts 1 pending invite + 2 code uses = 3 reserved -> 0 remaining!
	clSeats, err := svc.GetBinSetupChecklist(ctx, bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetBinSetupChecklist seats: %v", err)
	}
	if clSeats.SeatSummary.PendingInvites != 1 || clSeats.SeatSummary.EnabledCodeUses != 2 || clSeats.SeatSummary.RemainingSeats != 0 {
		t.Fatalf("expected 1 pending invite + 2 code uses -> 0 remaining, got %+v", clSeats.SeatSummary)
	}

	//    - Forged generic signup code ID CANNOT claim Helper role (403)!
	if _, err := svc.CompleteHelperInvite(ctx, bin.ID, signupCode.ID, alexHelper, CompleteHelperInviteInput{}); err == nil {
		t.Fatal("generic signup code must NEVER grant helper authority")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for generic code claim, got %v", err)
		}
	}

	//    - Cross-Bin user CANNOT claim Helper role (403)!
	if _, err := svc.CompleteHelperInvite(ctx, bin.ID, helperInv.Invitation.ID, outsider, CompleteHelperInviteInput{}); err == nil {
		t.Fatal("cross-Bin user must NEVER claim helper authority")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for cross-Bin user claim, got %v", err)
		}
	}

	//    - Child profile / child account CANNOT claim Helper role (403)!
	if _, err := svc.CompleteHelperInvite(ctx, bin.ID, helperInv.Invitation.ID, kidAcct, CompleteHelperInviteInput{}); err == nil {
		t.Fatal("child account must NEVER claim helper authority")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for child account claim, got %v", err)
		}
	}

	//    - Simulate spouse redeeming the invitation in Silo!
	g10 := "10"
	fake.mu.Lock()
	fake.users[6] = siloclient.AdminUser{
		ID:            "6",
		Username:      "spouse",
		Email:         "spouse@example.com",
		Role:          "user",
		Enabled:       true,
		AccessGroupID: &g10,
	}
	fake.profiles[6] = []siloclient.UserProfile{
		{ID: "p-spouse", Name: "Spouse", IsPrimary: true, IsChild: false},
		{ID: "p-spouse-kid", Name: "Tot", IsPrimary: false, IsChild: true},
	}
	for i := range fake.invitations {
		if fake.invitations[i].ID == helperInv.Invitation.ID {
			fake.invitations[i].Status = "accepted"
		}
	}
	fake.mu.Unlock()

	//    - Child profile on spouse's own account CANNOT claim Helper role (403)!
	spouseChildViewer := Viewer{UserID: 6, UserName: "spouse", ProfileID: "p-spouse-kid", ProfilePrimary: false}
	if _, err := svc.CompleteHelperInvite(ctx, bin.ID, helperInv.Invitation.ID, spouseChildViewer, CompleteHelperInviteInput{}); err == nil {
		t.Fatal("child secondary profile must NOT claim helper role")
	}

	//    - Primary adult profile completes Helper handoff cleanly!
	spouseAdultViewer := Viewer{UserID: 6, UserName: "spouse", ProfileID: "p-spouse", ProfilePrimary: true}
	res, err := svc.CompleteHelperInvite(ctx, bin.ID, helperInv.Invitation.ID, spouseAdultViewer, CompleteHelperInviteInput{})
	if err != nil {
		t.Fatalf("CompleteHelperInvite adult: %v", err)
	}
	if res.Role != store.ManagerRoleHelper || res.Status != "activated" || res.UserID != 6 {
		t.Fatalf("unexpected CompleteHelperInvite result: %+v", res)
	}
	updatedBin, _ := svc.store.GetBin(bin.ID)
	if !updatedBin.IsHelper(6) || updatedBin.IsFullManager(6) {
		t.Fatalf("expected user 6 to be Helper (NOT Full Manager), got roles=%+v", updatedBin.ManagerRoles)
	}

	//    - Revoked helper invite can NEVER be claimed even if marked accepted later!
	revInv, err := svc.CreateBinInvite(ctx, bin.ID, sarahMgr, BinInviteCreateInput{
		Email:         "revoked@example.com",
		Delivery:      "link",
		AccessGroupID: 10,
		IntendedRole:  store.ManagerRoleHelper,
	})
	if err != nil {
		// Free up a seat from code first since max_accounts was hit
		_ = svc.DeleteBinInviteCode(ctx, bin.ID, signupCode.ID, sarahMgr)
		revInv, err = svc.CreateBinInvite(ctx, bin.ID, sarahMgr, BinInviteCreateInput{
			Email:         "revoked@example.com",
			Delivery:      "link",
			AccessGroupID: 10,
			IntendedRole:  store.ManagerRoleHelper,
		})
		if err != nil {
			t.Fatalf("CreateBinInvite(revoked): %v", err)
		}
	}
	if err := svc.RevokeBinInvite(ctx, bin.ID, revInv.Invitation.ID, sarahMgr); err != nil {
		t.Fatalf("RevokeBinInvite: %v", err)
	}
	if _, err := svc.CompleteHelperInvite(ctx, bin.ID, revInv.Invitation.ID, sarahMgr, CompleteHelperInviteInput{}); err == nil {
		t.Fatal("revoked helper invite must NEVER be claimable")
	} else {
		var fe *Error
		if !errors.As(err, &fe) || fe.Status != http.StatusForbidden {
			t.Fatalf("expected 403 for revoked helper invite, got %v", err)
		}
	}
}

// ============================================================================
// HH-14: Simplified My Bin — Profile-Scoped Bank Redemption & Lazy Sections
// ============================================================================

func TestHH14MyBinSectionedEndpointsProfileIsolationAndNoRuleRedemption(t *testing.T) {
	ctx := context.Background()
	svc, fake, bin := setupHHWave2TestEnv(t)

	locNY, _ := time.LoadLocation("America/New_York")
	daytime := time.Date(2026, 6, 17, 15, 0, 0, 0, locNY).UTC()
	svc.setClock(func() time.Time { return daytime })
	fake.mu.Lock()
	fake.clockNow = func() time.Time { return svc.now() }
	fake.mu.Unlock()

	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexAdult := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	mayaChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-maya", ProfileName: "Maya", ProfilePrimary: false}
	leoChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-leo", ProfileName: "Leo", ProfilePrimary: false}

	// Create ONE shared user-scoped rule (60m daily + 8:30 PM bedtime) covering Sarah's shared account (Maya + Leo),
	// while Alex (adult) has NO time limits at all!
	_, err := svc.CreateTimeRule(ctx, bin.ID, sarahMgr, TimeRuleInput{
		Name:              "Shared Kids Account Rule",
		Enabled:           true,
		Timezone:          "America/New_York",
		ScopeKind:         "user",
		TargetUserID:      2,
		AllowedWindows:    []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:30"}},
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule shared: %v", err)
	}

	// Enable Screen-Time Bank and deposit 45m for User 2.
	if _, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, sarahMgr, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       true,
		MaxRolloverPerDayMins: 30,
		MaxBankBalanceMins:    180,
		RedeemStepMins:        15,
	}); err != nil {
		t.Fatalf("UpdateBinTimeBankConfig: %v", err)
	}
	if _, err := svc.AdjustBinTimeBank(ctx, bin.ID, sarahMgr, TimeBankAdjustInput{
		UserID:  2,
		Minutes: 45,
		Note:    "Helped clean up",
	}); err != nil {
		t.Fatalf("AdjustBinTimeBank: %v", err)
	}

	// 1. Adult with NO time limits calling /api/my-bin/status:
	//    - Gets "No time limits" (remaining_minutes=nil, can_ask_extra_time=false)
	//    - Triggers ZERO playback history / 30-day rewind scans!
	fake.listHistoryCalls.Store(0)
	fake.listHistory30dCalls.Store(0)

	alexStatus, err := svc.GetMyBinStatus(ctx, alexAdult)
	if err != nil {
		t.Fatalf("GetMyBinStatus adult: %v", err)
	}
	if alexStatus.EffectivePolicy == nil || alexStatus.EffectivePolicy.Headline != "No time limits" || alexStatus.EffectivePolicy.RemainingMinutes != nil {
		t.Fatalf("expected 'No time limits' with nil remaining_minutes for adult, got %+v", alexStatus.EffectivePolicy)
	}
	if alexStatus.QuickActions.CanAskExtraTime {
		t.Fatalf("adult with no time limits should not see Ask Extra Time action")
	}
	if fake.listHistoryCalls.Load() != 0 || fake.listHistory30dCalls.Load() != 0 {
		t.Fatalf("expected 0 history/rewind calls for adult /my-bin/status, got total=%d rewind30d=%d",
			fake.listHistoryCalls.Load(), fake.listHistory30dCalls.Load())
	}

	// 2. Child calling /api/my-bin/status does NOT trigger 30-day rewind history scan!
	fake.listHistory30dCalls.Store(0)
	mayaBefore, err := svc.GetMyBinStatus(ctx, mayaChild)
	if err != nil {
		t.Fatalf("GetMyBinStatus maya before: %v", err)
	}
	if fake.listHistory30dCalls.Load() != 0 {
		t.Fatalf("expected 0 30-day rewind scans on /my-bin/status, got %d", fake.listHistory30dCalls.Load())
	}
	if mayaBefore.EffectivePolicy == nil || mayaBefore.EffectivePolicy.RemainingMinutes == nil || *mayaBefore.EffectivePolicy.RemainingMinutes != 60 {
		t.Fatalf("expected Maya 60m remaining before redeem, got %+v", mayaBefore.EffectivePolicy)
	}

	// 3. Simplified bank redemption WITHOUT rule_id targets ONLY Maya's profile
	//    and NEVER adds minutes to sibling Leo on the SAME shared account!
	redeemHub, err := svc.RedeemMyBinTimeBank(ctx, mayaChild, TimeBankRedeemInput{Minutes: 15})
	if err != nil {
		t.Fatalf("RedeemMyBinTimeBank(no rule_id): %v", err)
	}
	if redeemHub.TimeBank == nil || redeemHub.TimeBank.LastGrantedMinutes != 15 || redeemHub.TimeBank.BalanceMinutes != 30 {
		t.Fatalf("expected 15m granted and 30m balance left, got %+v", redeemHub.TimeBank)
	}

	mayaAfter, err := svc.GetMyBinStatus(ctx, mayaChild)
	if err != nil {
		t.Fatalf("GetMyBinStatus maya after: %v", err)
	}
	leoAfter, err := svc.GetMyBinStatus(ctx, leoChild)
	if err != nil {
		t.Fatalf("GetMyBinStatus leo after: %v", err)
	}
	if mayaAfter.EffectivePolicy == nil || mayaAfter.EffectivePolicy.RemainingMinutes == nil || *mayaAfter.EffectivePolicy.RemainingMinutes != 75 {
		t.Fatalf("expected Maya 75m remaining after +15m bank redeem, got %+v", mayaAfter.EffectivePolicy)
	}
	if leoAfter.EffectivePolicy == nil || leoAfter.EffectivePolicy.RemainingMinutes == nil || *leoAfter.EffectivePolicy.RemainingMinutes != 60 {
		t.Fatalf("sibling Leo MUST stay at 60m (never affected by Maya's redeem!), got %+v", leoAfter.EffectivePolicy)
	}

	// 4. Profile isolation for asks & decision receipts across sibling profiles!
	mayaAsk, err := svc.CreateMyBinAsk(ctx, mayaChild, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 15})
	if err != nil {
		t.Fatalf("CreateMyBinAsk maya: %v", err)
	}
	if _, err := svc.ApproveBinMemberAsk(ctx, bin.ID, mayaAsk.ID, sarahMgr, MemberAskResolveInput{ManagerNote: "Enjoy Maya!"}); err != nil {
		t.Fatalf("ApproveBinMemberAsk maya: %v", err)
	}
	mayaStatusWithReceipt, _ := svc.GetMyBinStatus(ctx, mayaChild)
	leoStatusWithReceipt, _ := svc.GetMyBinStatus(ctx, leoChild)
	if mayaStatusWithReceipt.LatestReceipt == nil || mayaStatusWithReceipt.LatestReceipt.ItemID != mayaAsk.ID {
		t.Fatalf("expected Maya to see her latest receipt, got %+v", mayaStatusWithReceipt.LatestReceipt)
	}
	if leoStatusWithReceipt.LatestReceipt != nil || len(leoStatusWithReceipt.MyAsks) != 0 {
		t.Fatalf("sibling Leo must NOT see Maya's asks or receipts! got receipt=%+v asks=%+v",
			leoStatusWithReceipt.LatestReceipt, leoStatusWithReceipt.MyAsks)
	}

	// 5. During bedtime (9:00 PM), CreateMyBinAsk & RedeemMyBinTimeBank return bedtime caveat!
	bedtimeNow := time.Date(2026, 6, 17, 21, 0, 0, 0, locNY).UTC()
	svc.setClock(func() time.Time { return bedtimeNow })

	bedtimeAsk, err := svc.CreateMyBinAsk(ctx, leoChild, MemberAskCreateInput{Kind: store.MemberAskKindExtraTime, RequestedMinutes: 15})
	if err != nil {
		t.Fatalf("CreateMyBinAsk during bedtime: %v", err)
	}
	if !strings.Contains(strings.ToLower(bedtimeAsk.Caveat), "gate hours") {
		t.Fatalf("expected Gate Hours caveat on ask created during closed hours, got %q", bedtimeAsk.Caveat)
	}

	bedtimeRedeem, err := svc.RedeemMyBinTimeBank(ctx, leoChild, TimeBankRedeemInput{Minutes: 15})
	if err != nil {
		t.Fatalf("RedeemMyBinTimeBank during bedtime: %v", err)
	}
	if bedtimeRedeem.TimeBank == nil || !strings.Contains(strings.ToLower(bedtimeRedeem.TimeBank.Caveat), "gate hours") {
		t.Fatalf("expected Gate Hours caveat on bank redemption during closed hours, got %+v", bedtimeRedeem.TimeBank)
	}

	// 6. Calling /api/my-bin/library lazily runs the 30-day rewind history scan on demand!
	svc.setClock(func() time.Time { return daytime })
	fake.listHistory30dCalls.Store(0)
	libView, err := svc.GetMyBinLibrary(ctx, alexAdult)
	if err != nil {
		t.Fatalf("GetMyBinLibrary: %v", err)
	}
	if fake.listHistory30dCalls.Load() == 0 {
		t.Fatal("expected /api/my-bin/library to perform 30-day rewind scan on demand")
	}
	if libView.PoolMaxStreams != 4 || libView.Bin.ID != bin.ID {
		t.Fatalf("unexpected library view: %+v", libView)
	}
}
