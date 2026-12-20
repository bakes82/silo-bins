package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// --- F01: Co-Manager Removal/Demotion Bypass Blocked ---

func TestF01_CoManagerRemovalBypassBlocked(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	mgrA := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Owner creates Bin with Full Managers A (2) and B (3).
	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Oakwood Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2, 3},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	if !slices.Contains(bin.ProtectedManagerIDs, 2) || !slices.Contains(bin.ProtectedManagerIDs, 3) {
		t.Fatalf("expected both full managers in ProtectedManagerIDs, got %v", bin.ProtectedManagerIDs)
	}

	// 1. Non-admin Full Manager A MUST NOT be able to remove or demote Full Manager B.
	_, err = svc.RemoveBinManager(ctx, bin.ID, 3, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.UpdateBinManagerRole(ctx, bin.ID, 3, store.ManagerRoleHelper, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.AddBinManager(ctx, bin.ID, 3, store.ManagerRoleHelper, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 2. Direct account takeover attempts by A against B must remain forbidden.
	newPwd := "Takeover123!"
	_, err = svc.UpdateMember(ctx, bin.ID, 3, mgrA, MemberUpdateInput{Password: &newPwd})
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.UpdateMemberProfile(ctx, bin.ID, 3, "p-david", mgrA, ProfileUpdateInput{ClearPIN: true})
	assertServiceStatus(t, err, http.StatusForbidden)

	err = svc.DeleteMember(ctx, bin.ID, 3, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	err = svc.RevokeMemberLoginSession(ctx, bin.ID, 3, "ls-1", mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.SignOutMemberAllDevices(ctx, bin.ID, 3, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 3. Defense-in-depth: even if B were no longer in ManagerUserIDs (e.g. self-step-down)
	//    while still in owner-controlled ProtectedManagerIDs, A STILL cannot take over B!
	if _, err := svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.ManagerUserIDs = []int{2}
		delete(p.ManagerRoles, 3)
		return nil
	}); err != nil {
		t.Fatalf("simulate B stepping down: %v", err)
	}
	_, err = svc.UpdateMember(ctx, bin.ID, 3, mgrA, MemberUpdateInput{Password: &newPwd})
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateMemberProfile(ctx, bin.ID, 3, "p-david", mgrA, ProfileUpdateInput{ClearPIN: true})
	assertServiceStatus(t, err, http.StatusForbidden)
	err = svc.DeleteMember(ctx, bin.ID, 3, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)
	err = svc.RevokeMemberLoginSession(ctx, bin.ID, 3, "ls-1", mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.SignOutMemberAllDevices(ctx, bin.ID, 3, mgrA)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 4. Server Admin CAN restore and remove B cleanly (removing B from ProtectedManagerIDs too).
	if _, err := svc.AddBinManager(ctx, bin.ID, 3, store.ManagerRoleFull, owner); err != nil {
		t.Fatalf("owner re-add B: %v", err)
	}
	afterOwnerRemove, err := svc.RemoveBinManager(ctx, bin.ID, 3, owner)
	if err != nil {
		t.Fatalf("owner RemoveBinManager(B): %v", err)
	}
	if slices.Contains(afterOwnerRemove.ManagerUserIDs, 3) || slices.Contains(afterOwnerRemove.ProtectedManagerIDs, 3) {
		t.Fatalf("expected owner removal to clear B from managers & protected IDs, got mgrs=%v prot=%v",
			afterOwnerRemove.ManagerUserIDs, afterOwnerRemove.ProtectedManagerIDs)
	}
}

// --- F02: Fresh ETag Paired With Fresh Object Revalidation ---

func TestF02_FreshETagRevalidatesUserAndSubgroupAndLifecycle(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	g10 := "10"
	g11 := "11"
	g20 := "20"

	type raceFake struct {
		mu             sync.Mutex
		listGroups     []siloclient.AccessGroup
		detailGroups   map[int64]siloclient.AccessGroup
		listUsers      []siloclient.AdminUser
		detailUsers    map[int]siloclient.AdminUser
		userMutations  int
		groupMutations int
	}

	rf := &raceFake{
		listGroups: []siloclient.AccessGroup{
			{ID: "10", Name: "Oakwood", MaxStreams: 4, GroupMaxStreams: 6, TranscodeAllowed: true},
			{ID: "11", ParentGroupID: &g10, Name: "Oakwood Kids", MaxStreams: 2, GroupMaxStreams: 2, TranscodeAllowed: true},
			{ID: "20", Name: "Outside Bin", MaxStreams: 4, GroupMaxStreams: 6, TranscodeAllowed: true},
		},
		detailGroups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Oakwood", MaxStreams: 4, GroupMaxStreams: 6, TranscodeAllowed: true},
			11: {ID: "11", ParentGroupID: &g10, Name: "Oakwood Kids", MaxStreams: 2, GroupMaxStreams: 2, TranscodeAllowed: true},
			20: {ID: "20", Name: "Outside Bin", MaxStreams: 4, GroupMaxStreams: 6, TranscodeAllowed: true},
		},
		listUsers: []siloclient.AdminUser{
			{ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			{ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10},
			{ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11, CreatedAt: now.Add(-120 * 24 * time.Hour).Format(time.RFC3339)},
			{ID: "5", Username: "guest-del", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)},
			{ID: "6", Username: "guest-dis", Role: "user", Enabled: true, AccessGroupID: &g10, CreatedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)},
			{ID: "7", Username: "disabled-mem", Role: "user", Enabled: false, AccessGroupID: &g10, CreatedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)},
		},
		detailUsers: make(map[int]siloclient.AdminUser),
	}
	for _, u := range rf.listUsers {
		rf.detailUsers[u.NumericID()] = u
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rf.mu.Lock()
		defer rf.mu.Unlock()
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": rf.listGroups, "page": map[string]any{"has_more": false}})
			return
		case strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
			gid, _ := strconv.ParseInt(strings.TrimPrefix(p, "/api/v2/admin/access-groups/"), 10, 64)
			if r.Method == http.MethodGet {
				g, ok := rf.detailGroups[gid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("ETag", `"g-fresh"`)
				_ = json.NewEncoder(w).Encode(g)
				return
			}
			if gid <= 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			rf.groupMutations++
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(rf.detailGroups[gid])
			return
		case r.Method == http.MethodGet && p == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": rf.listUsers, "page": map[string]any{"has_more": false}})
			return
		case strings.HasPrefix(p, "/api/v2/admin/users/"):
			parts := strings.Split(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/")
			uid, _ := strconv.Atoi(parts[0])
			if len(parts) == 1 && r.Method == http.MethodGet {
				u, ok := rf.detailUsers[uid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("ETag", `"u-fresh"`)
				_ = json.NewEncoder(w).Encode(u)
				return
			}
			if len(parts) == 1 && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
				rf.userMutations++
				w.WriteHeader(http.StatusNoContent)
				return
			}
		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:                   "Oakwood",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            10,
		AllowSubBins:           true,
		DormantAutoDisableDays: 30,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	// Seed expired lifecycles for users 5 (delete) and 6 (disable).
	past := now.Add(-1 * time.Hour)
	if _, err := svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.MemberLifecycles = map[int]store.MemberLifecycle{
			5: {ExpiresAt: &past, ExpiryAction: "delete"},
			6: {ExpiresAt: &past, ExpiryAction: "disable"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Case 1: Between ListUsers and GetUser, maya (4) is promoted to admin!
	rf.mu.Lock()
	rf.detailUsers[4] = siloclient.AdminUser{ID: "4", Username: "maya", Role: "admin", Enabled: true, AccessGroupID: &g11}
	rf.mu.Unlock()

	ms2 := 2
	_, err = svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{MaxStreams: &ms2})
	assertServiceStatus(t, err, http.StatusForbidden)
	err = svc.DeleteMember(ctx, bin.ID, 4, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms2},
	})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Case 2: Between ListUsers and GetUser, maya (4) and disabled-mem (7) are moved to outside group 20!
	rf.mu.Lock()
	rf.detailUsers[4] = siloclient.AdminUser{ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g20}
	rf.detailUsers[7] = siloclient.AdminUser{ID: "7", Username: "disabled-mem", Role: "user", Enabled: false, AccessGroupID: &g20}
	rf.mu.Unlock()

	_, err = svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{MaxStreams: &ms2})
	assertServiceStatus(t, err, http.StatusForbidden)
	err = svc.DeleteMember(ctx, bin.ID, 4, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateMemberLifecycle(ctx, bin.ID, 7, sarah, MemberLifecycleInput{ExtendDays: 7})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Case 3: Between ListAccessGroups and GetAccessGroup, subgroup 11 is reparented to outside group 20!
	rf.mu.Lock()
	rf.detailUsers[4] = siloclient.AdminUser{ID: "4", Username: "maya", Role: "user", Enabled: true, AccessGroupID: &g11}
	rf.detailGroups[11] = siloclient.AccessGroup{ID: "11", ParentGroupID: &g20, Name: "Oakwood Kids", MaxStreams: 2}
	rf.mu.Unlock()

	_, err = svc.UpdateSubBin(ctx, bin.ID, 11, sarah, SubBinInput{Name: "Hijacked"})
	assertServiceStatus(t, err, http.StatusForbidden)
	err = svc.DeleteSubBin(ctx, bin.ID, 11, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)
	_, err = svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{MaxStreams: &ms2})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Case 4: Lifecycle sweep when GetUser shows:
	//   - user 5 (expiry=delete) promoted to admin
	//   - user 6 (expiry=disable) moved to outside group 20
	//   - user 4 (dormant=120d) in reparented subgroup 11
	rf.mu.Lock()
	rf.detailUsers[5] = siloclient.AdminUser{ID: "5", Username: "guest-del", Role: "admin", Enabled: true, AccessGroupID: &g10}
	rf.detailUsers[6] = siloclient.AdminUser{ID: "6", Username: "guest-dis", Role: "user", Enabled: true, AccessGroupID: &g20}
	rf.mu.Unlock()

	sweepRes, err := svc.SweepBinLifecycle(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("SweepBinLifecycle: %v", err)
	}
	if sweepRes.ExpiredDeleted != 0 || sweepRes.ExpiredDisabled != 0 || sweepRes.DormantDisabled != 0 {
		t.Fatalf("expected ZERO lifecycle mutations for promoted/moved/reparented targets, got %+v", sweepRes)
	}

	rf.mu.Lock()
	uMut, gMut := rf.userMutations, rf.groupMutations
	rf.mu.Unlock()
	if uMut != 0 || gMut != 0 {
		t.Fatalf("expected ZERO upstream user/group mutations across all stale-auth races, got user=%d group=%d", uMut, gMut)
	}
}

// --- F03: Time Rules Respect AllowStopStreams ---

func TestF03_TimeRulesRespectAllowStopStreams(t *testing.T) {
	// 14:00 UTC -> outside a 02:00-03:00 window (immediately blocking).
	now := time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC)
	fake := newTCFakeSilo()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:   "sess-maya-active",
			UserID:      "3",
			Username:    "kidacct",
			ProfileID:   "p-maya",
			ProfileName: "Maya",
			MediaTitle:  "Bluey",
			MediaType:   "episode",
			PlayMethod:  "direct_play",
			StartedAt:   now.Add(-20 * time.Minute).Format(time.RFC3339),
		},
	}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// 1. Create Bin with AllowStopStreams: false.
	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "No Stream Controls Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: false,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	blockingInput := TimeRuleInput{
		Name:      "Always Blocking Curfew",
		Enabled:   true,
		Timezone:  "UTC",
		ScopeKind: "bin",
		AllowedWindows: []store.ScheduleWindow{
			{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "02:00", EndTime: "03:00"},
		},
	}

	// Non-admin manager CANNOT create a Time Rule when AllowStopStreams=false.
	_, err = svc.CreateTimeRule(ctx, bin.ID, sarah, blockingInput)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 2. Simulate a pre-existing blocking rule created while AllowStopStreams was true,
	//    followed by Owner disabling AllowStopStreams.
	if _, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:             bin.Name,
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	}); err != nil {
		t.Fatalf("enable AllowStopStreams: %v", err)
	}
	createdRule, err := svc.CreateTimeRule(ctx, bin.ID, sarah, blockingInput)
	if err != nil {
		t.Fatalf("CreateTimeRule while enabled: %v", err)
	}
	if _, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:             bin.Name,
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: false,
	}); err != nil {
		t.Fatalf("disable AllowStopStreams: %v", err)
	}

	// Non-admin manager CANNOT update the rule now that AllowStopStreams=false.
	_, err = svc.UpdateTimeRule(ctx, bin.ID, createdRule.ID, sarah, blockingInput)
	assertServiceStatus(t, err, http.StatusForbidden)

	// Run watchdog tick + EnforceTimeControls + ReconcileAll: ZERO TerminateSession / MessageSession calls!
	svc.RunWatchdogTick(ctx)
	enfRes, err := svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatalf("EnforceTimeControls: %v", err)
	}
	if enfRes.SessionsStopped != 0 || enfRes.WarningsSent != 0 {
		t.Fatalf("expected 0 stops/warnings with AllowStopStreams=false, got %+v", enfRes)
	}
	if _, err := svc.ReconcileAll(ctx); err != nil {
		t.Fatalf("ReconcileAll: %v", err)
	}

	fake.mu.Lock()
	terms := append([]recordedTermination(nil), fake.terminations...)
	msgs := append([]recordedSessionMsg(nil), fake.messages...)
	fake.mu.Unlock()
	if len(terms) != 0 || len(msgs) != 0 {
		t.Fatalf("expected ZERO TerminateSession/MessageSession calls when AllowStopStreams=false, got terms=%+v msgs=%+v", terms, msgs)
	}
}

// --- F04: Authoritative Title Metadata on Member Asks ---

func TestF04_MemberAskAuthoritativeCatalogMetadata(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	mayaKid := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-kid", ProfileName: "Leo", ProfilePrimary: false}

	// Seed Bin A's catalog with Deadpool (R) and Bluey (TV-G).
	fake.mu.Lock()
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "movie:deadpool", Title: "Deadpool", Type: "movie", Year: 2016, ContentRating: "R"},
		{ContentID: "series:bluey", Title: "Bluey", Type: "series", Year: 2018, ContentRating: "TV-G"},
	}
	fake.mu.Unlock()

	// 1. Member submits media_item_id for Deadpool (R) with forged title "Bluey" and rating "TV-G"!
	ask, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{
		Kind:          store.MemberAskKindTitlePass,
		MediaItemID:   "movie:deadpool",
		MediaTitle:    "Bluey",
		MediaType:     "series",
		MediaYear:     2024,
		ContentRating: "TV-G",
		DurationHours: 24,
		Note:          "Totally harmless cartoon!",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk(forged metadata): %v", err)
	}
	if ask.MediaItemID != "movie:deadpool" || ask.MediaTitle != "Deadpool" || ask.ContentRating != "R" || ask.MediaYear != 2016 || ask.MediaType != "movie" {
		t.Fatalf("expected authoritative Silo metadata (Deadpool, R, 2016, movie), got %+v", ask)
	}
	if ask.Note != "Totally harmless cartoon!" {
		t.Fatalf("expected member note preserved separately, got %q", ask.Note)
	}

	// 2. Member submits nonexistent / out-of-Bin media_item_id -> rejected with 404!
	_, err = svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{
		Kind:          store.MemberAskKindTitlePass,
		MediaItemID:   "movie:restricted-outside-bin",
		MediaTitle:    "Bluey",
		ContentRating: "TV-G",
	})
	assertServiceStatus(t, err, http.StatusNotFound)

	// 3. Even if stored ask metadata were stale/tampered before approval, approval
	//    revalidates against Silo's authoritative catalog and grants with true metadata!
	if _, err := svc.store.UpdateBin(binA.ID, func(p *store.Bin) error {
		for i := range p.MemberAsks {
			if p.MemberAsks[i].ID == ask.ID {
				p.MemberAsks[i].MediaTitle = "Tampered Bluey"
				p.MemberAsks[i].ContentRating = "TV-Y"
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	approved, err := svc.ApproveBinMemberAsk(ctx, binA.ID, ask.ID, alexHelper, MemberAskResolveInput{ManagerNote: "Checked"})
	if err != nil {
		t.Fatalf("ApproveBinMemberAsk: %v", err)
	}
	if approved.MediaTitle != "Deadpool" || approved.ContentRating != "R" {
		t.Fatalf("expected approval to refresh authoritative metadata, got %+v", approved)
	}
	passes, err := svc.ListBinTimedPasses(ctx, binA.ID, alexHelper)
	if err != nil || len(passes) != 1 || passes[0].TitleName != "Deadpool" || passes[0].TitleRating != "R" {
		t.Fatalf("expected granted TimedPass with authoritative Deadpool (R), got %+v err=%v", passes, err)
	}

	// 4. If an item is removed from the Bin's allowed catalog between creation and approval,
	//    approval MUST reject and send ZERO AllowProfileTitle calls!
	ask2, err := svc.CreateMyBinAsk(ctx, mayaKid, MemberAskCreateInput{
		Kind:        store.MemberAskKindTitlePass,
		MediaItemID: "movie:deadpool",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk #2: %v", err)
	}
	fake.mu.Lock()
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "series:bluey", Title: "Bluey", Type: "series", Year: 2018, ContentRating: "TV-G"},
	}
	allowedBefore := len(fake.allowedTitles)
	fake.mu.Unlock()

	_, err = svc.ApproveBinMemberAsk(ctx, binA.ID, ask2.ID, alexHelper, MemberAskResolveInput{})
	assertServiceStatus(t, err, http.StatusNotFound)
	fake.mu.Lock()
	allowedAfter := len(fake.allowedTitles)
	fake.mu.Unlock()
	if allowedAfter != allowedBefore {
		t.Fatalf("expected ZERO AllowProfileTitle calls when item is no longer in Bin catalog, got %d", allowedAfter-allowedBefore)
	}
}

// --- F05: Member Hub Secondary Profile Isolation ---

func TestF05_MemberHubSecondaryProfileIsolation(t *testing.T) {
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	svc, fake, binA, _ := setupARRService(t, now)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	parentViewer := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya", ProfileName: "Maya", ProfilePrimary: true}
	childViewer := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-kid", ProfileName: "Leo", ProfilePrimary: false}

	// Track profile_id query parameter sent to /api/v2/admin/playback-history.
	var histProfileQueries []string
	var qMu sync.Mutex
	wrappedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/admin/playback-history" {
			qMu.Lock()
			histProfileQueries = append(histProfileQueries, r.URL.Query().Get("profile_id"))
			qMu.Unlock()
			// Intentionally return BOTH profiles' history entries even when filtered,
			// to verify BOTH query scoping AND local defense-in-depth filtering!
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer wrappedSrv.Close()
	if err := svc.Configure(Config{SiloBaseURL: wrappedSrv.URL, APIKey: "k", DataDir: svc.cfg.DataDir}); err != nil {
		t.Fatal(err)
	}

	played3600 := 3600.0
	played1800 := 1800.0
	transcodeDecision := "transcode"
	directDecision := "direct_play"
	chromeClient := "Chrome Web"
	atvClient := "Apple TV"

	fake.mu.Lock()
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "movie:parasite", Title: "Parasite Secret", Type: "movie", Year: 2019, ContentRating: "R"},
		{ContentID: "movie:spiderverse", Title: "Spider-Verse", Type: "movie", Year: 2018, ContentRating: "PG"},
	}
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:     "h-parent-1",
			UserID:        "4",
			Username:      "maya",
			ProfileID:     "p-maya",
			ProfileName:   "Maya",
			MediaItemID:   "m:oppenheimer",
			MediaTitle:    "Oppenheimer Private",
			MediaType:     "movie",
			PlayMethod:    "transcode",
			VideoDecision: &transcodeDecision,
			ClientName:    &chromeClient,
			StartedAt:     now.Add(-4 * time.Hour).Format(time.RFC3339),
			EndedAt:       now.Add(-3 * time.Hour).Format(time.RFC3339),
			PlayedSeconds: &played3600,
			Completed:     true,
		},
		{
			SessionID:     "h-child-1",
			UserID:        "4",
			Username:      "maya",
			ProfileID:     "p-maya-kid",
			ProfileName:   "Leo",
			MediaItemID:   "m:bluey",
			MediaTitle:    "Bluey Sleepytime",
			MediaType:     "episode",
			PlayMethod:    "direct_play",
			VideoDecision: &directDecision,
			ClientName:    &atvClient,
			StartedAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:       now.Add(-90 * time.Minute).Format(time.RFC3339),
			PlayedSeconds: &played1800,
			Completed:     true,
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:     "live-parent-1",
			UserID:        "4",
			Username:      "maya",
			ProfileID:     "p-maya",
			ProfileName:   "Maya",
			MediaItemID:   "m:succession",
			MediaTitle:    "Succession Private Live",
			MediaType:     "episode",
			PlayMethod:    "transcode",
			VideoDecision: "transcode",
			ClientName:    "Chrome Web",
			StartedAt:     now.Add(-10 * time.Minute).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()

	// Seed active timed passes: parent title unlock, child title unlock, and account-wide boost.
	if _, err := svc.CreateBinTimedPass(ctx, binA.ID, owner, TimedPassCreateInput{
		UserID: 4, ProfileID: "p-maya", Kind: "title_unlock",
		TitleID: "movie:parasite", TitleName: "Parasite Secret", DurationHours: 24,
	}); err != nil {
		t.Fatalf("parent title pass: %v", err)
	}
	if _, err := svc.CreateBinTimedPass(ctx, binA.ID, owner, TimedPassCreateInput{
		UserID: 4, ProfileID: "p-maya-kid", Kind: "title_unlock",
		TitleID: "movie:spiderverse", TitleName: "Spider-Verse", DurationHours: 24,
	}); err != nil {
		t.Fatalf("child title pass: %v", err)
	}
	// Seed an account-wide policy_boost directly in store (no ProfileID).
	if _, err := svc.store.UpsertTimedPass(store.TimedPass{
		BinID: binA.ID, UserID: 4, Username: "maya", Kind: "policy_boost",
		Label: "Weekend Stream Boost", Summary: "Max Streams: 3", Status: "active",
		CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("account policy pass: %v", err)
	}

	// Seed asks from parent and child profiles.
	parentAsk, err := svc.CreateMyBinAsk(ctx, parentViewer, MemberAskCreateInput{
		Kind: store.MemberAskKindExtraTime, RequestedMinutes: 30, Note: "Parent private ask note",
	})
	if err != nil {
		t.Fatalf("parent ask: %v", err)
	}
	if _, err := svc.CreateMyBinAsk(ctx, childViewer, MemberAskCreateInput{
		Kind: store.MemberAskKindExtraTime, RequestedMinutes: 15, Note: "Child homework done",
	}); err != nil {
		t.Fatalf("child ask: %v", err)
	}

	// Fetch Member Hub as secondary profile (Child = Leo).
	childHub, err := svc.GetMemberHub(ctx, childViewer)
	if err != nil {
		t.Fatalf("GetMemberHub(child): %v", err)
	}
	rawChildJSON, err := json.Marshal(childHub)
	if err != nil {
		t.Fatal(err)
	}
	childBody := string(rawChildJSON)

	// Assert ZERO leak of parent's watched title, live session, title pass, or ask note!
	for _, forbidden := range []string{
		"Oppenheimer Private",
		"Succession Private Live",
		"Parasite Secret",
		"Parent private ask note",
	} {
		if strings.Contains(childBody, forbidden) {
			t.Fatalf("secondary profile MemberHub leaked parent data %q: %s", forbidden, childBody)
		}
	}

	// Assert child DOES see its own history, title pass, account-wide policy boost, and ask!
	if childHub.Rewind == nil || childHub.Rewind.TopTitle != "Bluey Sleepytime" || childHub.Rewind.TotalPlays != 1 {
		t.Fatalf("expected child rewind scoped strictly to Bluey Sleepytime (1 play), got %+v", childHub.Rewind)
	}
	if len(childHub.ActivePasses) != 2 {
		t.Fatalf("expected 2 passes for child (own title_unlock + account policy_boost), got %+v", childHub.ActivePasses)
	}
	if len(childHub.MyAsks) != 1 || childHub.MyAsks[0].Note != "Child homework done" {
		t.Fatalf("expected only child's ask, got %+v", childHub.MyAsks)
	}
	qMu.Lock()
	gotHistProfs := append([]string(nil), histProfileQueries...)
	qMu.Unlock()
	if len(gotHistProfs) == 0 || gotHistProfs[len(gotHistProfs)-1] != "p-maya-kid" {
		t.Fatalf("expected ListPlaybackHistory called with profile_id=p-maya-kid, got %v", gotHistProfs)
	}

	// Child MUST NOT be able to cancel parent's ask!
	assertServiceStatus(t, svc.CancelMyBinAsk(ctx, childViewer, parentAsk.ID), http.StatusForbidden)

	// Primary profile (Parent) retains account-wide visibility.
	parentHub, err := svc.GetMemberHub(ctx, parentViewer)
	if err != nil {
		t.Fatalf("GetMemberHub(parent): %v", err)
	}
	if len(parentHub.MyAsks) != 2 || len(parentHub.ActivePasses) != 3 {
		t.Fatalf("expected primary profile to see account-wide asks(2) and passes(3), got asks=%d passes=%d",
			len(parentHub.MyAsks), len(parentHub.ActivePasses))
	}
}

// --- F12: Fail-Closed Request Automation ---

func TestF12_AutomationFailClosedOnEvalAndActionFailure(t *testing.T) {
	baseNow := time.Date(2026, 10, 15, 18, 0, 0, 0, time.UTC)
	fake := newIAFakeSilo(baseNow)

	var declineFail atomic.Bool
	var detailFail atomic.Bool
	var approveCalls atomic.Int32
	var declineAttempts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/requests/media-detail/") && detailFail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/decline") {
			declineAttempts.Add(1)
			if declineFail.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		if r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/requests/") && strings.HasSuffix(p, "/approve") {
			approveCalls.Add(1)
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return baseNow }
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:                   "Oakwood",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Priority 10: Decline R-rated movies (requires TMDB metadata).
	declineRule, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:                  "Block R-Rated",
		Enabled:               true,
		Priority:              10,
		Action:                "decline",
		ScopeKind:             "bin",
		MediaType:             "movie",
		IncludeCertifications: []string{"R"},
		DeclineReason:         "R-rated content requires manual approval",
	})
	if err != nil {
		t.Fatalf("create decline rule: %v", err)
	}
	// Priority 20: Catch-all approve all movies (requires NO metadata!).
	if _, err := svc.CreateRequestAutoRule(ctx, bin.ID, sarah, RequestAutoRuleInput{
		Name:      "Approve All Other Movies",
		Enabled:   true,
		Priority:  20,
		Action:    "approve",
		ScopeKind: "bin",
		MediaType: "movie",
	}); err != nil {
		t.Fatalf("create catch-all approve rule: %v", err)
	}

	y2016 := 2016
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-r", RequestedByUserID: "4", Title: "Deadpool", MediaType: "movie", TMDBID: 293660, Year: &y2016, Status: "pending", State: "pending", Outcome: "active"},
	}
	fake.mediaDetails["movie:293660"] = siloclient.RequestMediaDetail{
		MediaType:     "movie",
		TMDBID:        293660,
		Title:         "Deadpool",
		Year:          2016,
		ContentRating: "R",
	}

	// Subtest A: Metadata lookup fails -> MUST fail closed (NO fall-through to Priority-20 approve!).
	detailFail.Store(true)

	prev, err := svc.PreviewRequestAutoRules(ctx, bin.ID, sarah, false)
	if err != nil {
		t.Fatalf("PreviewRequestAutoRules(metadata fail): %v", err)
	}
	if len(prev.Items) != 1 {
		t.Fatalf("expected 1 preview item, got %d", len(prev.Items))
	}
	if prev.Items[0].Action != "manual" || prev.Items[0].MatchedRuleID != "" || prev.Items[0].BlockedByRuleID != declineRule.ID || prev.Items[0].DeferredReason == "" {
		t.Fatalf("expected fail-closed manual preview blocked by %q, got %+v", declineRule.ID, prev.Items[0])
	}

	evalRes, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow(metadata fail): %v", err)
	}
	if approveCalls.Load() != 0 || evalRes.Approved != 0 || evalRes.Declined != 0 || evalRes.Deferred != 1 || evalRes.Skipped != 1 {
		t.Fatalf("metadata failure fell through! approveCalls=%d evalRes=%+v", approveCalls.Load(), evalRes)
	}

	// Subtest B: Metadata succeeds (Deadpool is R -> matches Priority 10 Decline),
	//            but DeclineRequest returns 500 -> MUST NOT fall through to Priority-20 approve!
	detailFail.Store(false)
	declineFail.Store(true)
	// Clear negative metadata cache by advancing clock > 60s.
	svc.nowFn = func() time.Time { return baseNow.Add(2 * time.Minute) }

	evalResB, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow(decline fail): %v", err)
	}
	if declineAttempts.Load() != 1 {
		t.Fatalf("expected 1 DeclineRequest attempt, got %d", declineAttempts.Load())
	}
	if approveCalls.Load() != 0 || evalResB.Approved != 0 || evalResB.Declined != 0 || evalResB.ActionErrors != 1 || evalResB.Deferred != 1 {
		t.Fatalf("decline failure fell through to approve! approveCalls=%d evalRes=%+v", approveCalls.Load(), evalResB)
	}

	// Subtest C: Control — G-rated movie deterministically does NOT match Priority 10,
	//            so Priority 20 catch-all approve DOES approve it cleanly.
	declineFail.Store(false)
	y2018 := 2018
	fake.requests = []siloclient.MediaRequest{
		{ID: "req-g", RequestedByUserID: "4", Title: "Paddington 2", MediaType: "movie", TMDBID: 346648, Year: &y2018, Status: "pending", State: "pending", Outcome: "active"},
	}
	fake.mediaDetails["movie:346648"] = siloclient.RequestMediaDetail{
		MediaType:     "movie",
		TMDBID:        346648,
		Title:         "Paddington 2",
		Year:          2018,
		ContentRating: "PG",
	}
	evalResC, err := svc.RunRequestAutoRulesNow(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("RunRequestAutoRulesNow(control): %v", err)
	}
	if evalResC.Approved != 1 || approveCalls.Load() != 1 {
		t.Fatalf("expected PG movie approved by Priority 20 catch-all, got evalRes=%+v approveCalls=%d", evalResC, approveCalls.Load())
	}
}

// --- F25: Bounded Ref-Counted Bin Mutex Table ---

func TestF25_BoundedBinMutexMapUnderDeniedRequests(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	attacker := Viewer{UserID: 4, UserName: "maya", ProfilePrimary: true}

	// 1. Fire 5,000 denied mutations with distinct nonexistent Bin IDs (sequential + concurrent).
	const totalDenied = 5000
	var wg sync.WaitGroup
	workers := 16
	perWorker := totalDenied / workers
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				fakeBinID := fmt.Sprintf("nonexistent-bin-%d-%d", workerID, i)
				_ = svc.DeleteMember(ctx, fakeBinID, 3, attacker)
			}
		}(w)
	}
	wg.Wait()

	if got := svc.lockBinCount(); got != 0 {
		t.Fatalf("expected lockBinCount == 0 after %d denied mutations, got %d", totalDenied, got)
	}

	// 2. Concurrent lock/wait/evict mutual exclusion stress test on the SAME Bin ID.
	var inCritical atomic.Int32
	var overlapDetected atomic.Bool
	var sharedCounter int
	var stressWG sync.WaitGroup
	for g := 0; g < 32; g++ {
		stressWG.Add(1)
		go func() {
			defer stressWG.Done()
			for iter := 0; iter < 50; iter++ {
				unlock := svc.lockBin("hot-bin-id")
				if inCritical.Add(1) != 1 {
					overlapDetected.Store(true)
				}
				sharedCounter++
				inCritical.Add(-1)
				unlock()
				// Calling unlock twice must be safe (no panic, no ref underflow).
				unlock()
			}
		}()
	}
	stressWG.Wait()

	if overlapDetected.Load() {
		t.Fatalf("keyedBinLocker allowed overlapping critical sections!")
	}
	if sharedCounter != 32*50 {
		t.Fatalf("expected sharedCounter=%d, got %d", 32*50, sharedCounter)
	}
	if got := svc.lockBinCount(); got != 0 {
		t.Fatalf("expected lockBinCount == 0 after concurrent stress test, got %d", got)
	}
}

// --- F27: Propagate Lifecycle, Cleanup, Home-Tracking & Audit Persistence Errors ---

func TestF27_PropagateLifecycleCleanupAndAuditPersistenceErrors(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sections") {
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"id": "continue_watching", "title": "Continue Watching", "visible_to_profile": true},
						{"id": "recently_added", "title": "Recently Added", "visible_to_profile": true},
					},
				})
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:            "Oakwood",
		AccessGroupID:   10,
		ManagerUserIDs:  []int{2},
		MaxAccounts:     8,
		AllowHomeLayout: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed an initial expiry for maya (4) so we can verify an expiry extension failure
	// does NOT claim success and does NOT silently diverge in-memory state.
	oldExp := now.Add(24 * time.Hour)
	if _, err := svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.MemberLifecycles = map[int]store.MemberLifecycle{
			4: {ExpiresAt: &oldExp, ExpiryAction: "delete"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Inject store persistence failure!
	diskErr := errors.New("injected store write failure ENOSPC")
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(*os.File, []byte) error {
			return diskErr
		},
	})

	// (a) UpdateMember with expiry extension MUST return 500 error (never claim success!).
	newExpStr := now.Add(14 * 24 * time.Hour).Format(time.RFC3339)
	_, err = svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{
		ExpiresAt:    &newExpStr,
		ExpiryAction: "disable",
	})
	assertServiceStatus(t, err, http.StatusInternalServerError)
	if !strings.Contains(err.Error(), "lifecycle") {
		t.Fatalf("expected error to explain local lifecycle persistence failure, got: %v", err)
	}
	gotBin, _ := svc.store.GetBin(bin.ID)
	if gotBin.MemberLifecycles[4].ExpiryAction != "delete" || !gotBin.MemberLifecycles[4].ExpiresAt.Equal(oldExp) {
		t.Fatalf("in-memory lifecycle diverged from disk after write failure: %+v", gotBin.MemberLifecycles[4])
	}

	// (b) DeleteMember local cleanup failure MUST propagate error instead of hiding it!
	err = svc.DeleteMember(ctx, bin.ID, 4, sarah)
	assertServiceStatus(t, err, http.StatusInternalServerError)
	if !strings.Contains(err.Error(), "cleaning up local Bin state failed") {
		t.Fatalf("expected error explaining local cleanup failure, got: %v", err)
	}

	// (c) ApplyMemberHomeLayout persistence failure on applied-layout tracking MUST propagate error!
	david := Viewer{UserID: 3, UserName: "david", ProfileID: "p-david", ProfilePrimary: true}
	_, err = svc.ApplyMemberHomeLayout(ctx, david)
	assertServiceStatus(t, err, http.StatusInternalServerError)
	if !strings.Contains(err.Error(), "applied-layout tracking failed") {
		t.Fatalf("expected error explaining applied-layout tracking failure, got: %v", err)
	}

	// (d) RecordAudit returns error, rolls back memory, and updates PersistenceHealth!
	auditsBefore := len(svc.store.ListAudit(bin.ID, 100))
	auditErr := svc.recordAudit(svc.store, store.AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   2,
		ActorUsername: "sarah",
		Action:        "member.test_audit",
		Target:        "maya",
		Detail:        "should fail durably",
	})
	if !errors.Is(auditErr, diskErr) {
		t.Fatalf("expected recordAudit to return diskErr, got %v", auditErr)
	}
	if len(svc.store.ListAudit(bin.ID, 100)) != auditsBefore {
		t.Fatalf("in-memory audit log mutated despite failed persistence!")
	}
	health := svc.PersistenceHealth()
	if health.AuditWriteFailures < 1 || health.MaintenanceWriteFailures < 3 || !strings.Contains(health.LastPersistenceError, "ENOSPC") {
		t.Fatalf("expected observable persistence failure counters, got %+v", health)
	}
}

// --- F30: Startup Rejects Corrupt State and Never Substitutes /tmp ---

func TestF30_StartupRejectsCorruptStateAndAvoidsTmpFallback(t *testing.T) {
	// Ensure we verify /tmp/silo-bins is not created by our startup paths.
	tmpLegacy := "/tmp/silo-bins"
	_, existedBefore := os.Stat(tmpLegacy)

	// (a) Malformed JSON in bins.json -> NewStartup fails loudly with ErrCorruptState!
	corruptDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corruptDir, "bins.json"), []byte(`{"bins": [BROKEN`), 0o600); err != nil {
		t.Fatal(err)
	}
	svcCorrupt, err := NewStartup(corruptDir)
	if err == nil || svcCorrupt != nil {
		t.Fatalf("expected NewStartup on corrupt JSON to fail loudly, got svc=%v err=%v", svcCorrupt, err)
	}
	if !errors.Is(err, store.ErrCorruptState) {
		t.Fatalf("expected store.ErrCorruptState, got: %v", err)
	}

	// (b) Unwritable pre-config default directory -> distinct observable awaiting-config state
	//     (NO /tmp/silo-bins fallback!), then Configure with real writable dir succeeds!
	var unavailablePath string
	if os.Geteuid() != 0 {
		roParent := t.TempDir()
		if err := os.Chmod(roParent, 0o555); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(roParent, 0o755) }()
		unavailablePath = filepath.Join(roParent, "silo-bins")
	} else {
		unavailablePath = "/sys/silo-bins-startup-test"
	}

	svc, err := NewStartup(unavailablePath)
	if err != nil {
		t.Fatalf("expected NewStartup on pre-config unavailable dir to enter awaiting-config state, got err=%v", err)
	}
	if !svc.AwaitingConfiguration() {
		t.Fatalf("expected AwaitingConfiguration() == true")
	}
	if !errors.Is(svc.StartupError(), store.ErrDataDirUnavailable) {
		t.Fatalf("expected StartupError() to retain ErrDataDirUnavailable, got: %v", svc.StartupError())
	}
	if svc.Configured() || svc.store != nil {
		t.Fatalf("expected unconfigured nil store while awaiting configuration, configured=%v store=%v", svc.Configured(), svc.store)
	}

	// Bootstrap reports unconfigured cleanly without creating /tmp/silo-bins.
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	boot, err := svc.Bootstrap(context.Background(), owner)
	if err != nil || boot.Configured || boot.DefaultMode != "owner" {
		t.Fatalf("unexpected Bootstrap while awaiting config: %+v err=%v", boot, err)
	}
	// Durable operations refuse with 503 while awaiting configuration.
	_, err = svc.CreateBin(context.Background(), owner, BinInput{Name: "Early", AccessGroupID: 10})
	assertServiceStatus(t, err, http.StatusServiceUnavailable)

	// Now Silo pushes Configure with a real writable directory -> transitions cleanly!
	realDir := t.TempDir()
	fake := newPFFakeSilo(time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC))
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	if err := svc.Configure(Config{
		SiloBaseURL: srv.URL,
		APIKey:      "test-key",
		DataDir:     realDir,
	}); err != nil {
		t.Fatalf("Configure(realDir): %v", err)
	}
	if svc.AwaitingConfiguration() || svc.StartupError() != nil || !svc.Configured() {
		t.Fatalf("expected clean active state after Configure, awaiting=%v err=%v cfg=%v",
			svc.AwaitingConfiguration(), svc.StartupError(), svc.Configured())
	}
	created, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name: "Real Durable Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
	})
	if err != nil || created.ID == "" {
		t.Fatalf("CreateBin after Configure: %+v err=%v", created, err)
	}
	if _, statErr := os.Stat(filepath.Join(realDir, "bins.json")); statErr != nil {
		t.Fatalf("expected bins.json written in realDir %q: %v", realDir, statErr)
	}
	if existedBefore != nil {
		if _, afterErr := os.Stat(tmpLegacy); afterErr == nil {
			t.Fatalf("startup unexpectedly created legacy %q!", tmpLegacy)
		}
	}
}
