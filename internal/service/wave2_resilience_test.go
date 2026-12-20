package service

import (
	"context"
	"encoding/json"
	"errors"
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

// --- F06: Durable Write-Ahead Records for Timed Passes, Guests & Ask Approvals ---

func TestF06_DurableWriteAheadTemporaryGrantsGuestsAndAsks(t *testing.T) {
	baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	dataDir := t.TempDir()
	fake := newPFFakeSilo(baseNow)

	// Wrap pfFakeSilo to also serve catalog lookup for title_pass asks.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/catalog/") {
			itemID := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			_ = json.NewEncoder(w).Encode(siloclient.CatalogItem{
				ContentID:     itemID,
				Title:         "Inception",
				Type:          "movie",
				Year:          2010,
				ContentRating: "PG-13",
			})
			return
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	now := baseNow
	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	svc.setClock(func() time.Time { return now })
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	maya := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Oakwood Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      10,
		AllowStopStreams: true,
		AllowInsights:    true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	// 1. Policy timed pass: fail 2nd store write (right AFTER write-ahead "applying"
	//    AND Silo UpdateUser succeed) -> restart -> sweep expires and reverts Silo!
	var writeCount atomic.Int32
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			if writeCount.Add(1) == 2 {
				return errors.New("simulated crash after Silo UpdateUser")
			}
			_, err := f.Write(data)
			return err
		},
	})
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{
			DownloadAllowed: boolPtr(true),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "simulated crash after Silo UpdateUser") {
		t.Fatalf("expected simulated crash error when post-Silo activation save fails, got %v", err)
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	// Also test title_unlock timed pass write-ahead crash recovery!
	writeCount.Store(0)
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			if writeCount.Add(1) == 2 {
				return errors.New("simulated crash after Silo AllowProfileTitle")
			}
			_, err := f.Write(data)
			return err
		},
	})
	_, err = svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:crash-unlock",
		TitleName:     "Crash Unlock",
		DurationHours: 2,
	})
	if err == nil || !strings.Contains(err.Error(), "simulated crash after Silo AllowProfileTitle") {
		t.Fatalf("expected simulated crash error on title_unlock pass, got %v", err)
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	// Verify Silo received BOTH mutations AND write-ahead "applying" records survived on disk.
	fake.mu.Lock()
	if fake.users[4].DownloadAllowed == nil || !*fake.users[4].DownloadAllowed {
		fake.mu.Unlock()
		t.Fatal("expected Silo user 4 to have download_allowed=true after Silo call")
	}
	if !fake.allowedTitles["4:p-maya"]["movie:crash-unlock"] {
		fake.mu.Unlock()
		t.Fatal("expected Silo allowedTitles to contain movie:crash-unlock after Silo call")
	}
	fake.mu.Unlock()

	// Simulate process restart by opening a fresh Service on the same dataDir.
	restarted, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: dataDir})
	if err != nil {
		t.Fatalf("reopen service after crash: %v", err)
	}
	now = baseNow.Add(3 * time.Hour)
	restarted.setClock(func() time.Time { return now })

	if n := restarted.SweepExpiredTimedPasses(ctx); n != 2 {
		t.Fatalf("expected restarted sweep to revert 2 applying passes (policy+title), got %d", n)
	}
	fake.mu.Lock()
	if fake.users[4].DownloadAllowed != nil {
		fake.mu.Unlock()
		t.Fatalf("expected user 4 download_allowed reverted to nil after restart+expiry, got %v", *fake.users[4].DownloadAllowed)
	}
	if fake.allowedTitles["4:p-maya"]["movie:crash-unlock"] {
		fake.mu.Unlock()
		t.Fatal("expected movie:crash-unlock revoked in Silo after restart+expiry")
	}
	fake.mu.Unlock()

	// 2. Guest creation: fail 2nd store write (right AFTER PendingGuestIntent write-ahead
	//    AND Silo CreateUser succeed, before FinalizePendingGuest completes).
	svc = restarted
	writeCount.Store(0)
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			if writeCount.Add(1) == 2 {
				return errors.New("simulated crash after Silo CreateUser")
			}
			_, err := f.Write(data)
			return err
		},
	})
	_, err = svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label:         "Crash Guest",
		Username:      "guest-crash",
		AccessGroupID: 11,
		DurationHours: 4,
		ExpiryAction:  "delete",
	})
	if err == nil {
		t.Fatal("expected CreateGuestPass to fail when FinalizePendingGuest fails")
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	// Confirm guest-crash exists in Silo right now.
	var guestUID int
	fake.mu.Lock()
	for uid, u := range fake.users {
		if u.Username == "guest-crash" {
			guestUID = uid
			break
		}
	}
	fake.mu.Unlock()
	if guestUID == 0 {
		t.Fatal("expected orphan guest-crash account to exist in Silo")
	}

	// Restart service, advance past guest expiry, and run SweepAllLifecycles.
	restarted2, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: dataDir})
	if err != nil {
		t.Fatalf("reopen service after guest crash: %v", err)
	}
	now = now.Add(5 * time.Hour)
	restarted2.setClock(func() time.Time { return now })

	sweepRes, err := restarted2.SweepAllLifecycles(ctx)
	if err != nil {
		t.Fatalf("SweepAllLifecycles: %v", err)
	}
	if sweepRes.ExpiredDeleted != 1 {
		t.Fatalf("expected orphan guest reconciled and deleted (ExpiredDeleted=1), got %+v", sweepRes)
	}
	fake.mu.Lock()
	_, stillExists := fake.users[guestUID]
	fake.mu.Unlock()
	if stillExists {
		t.Fatalf("expected orphan guest user %d deleted from Silo", guestUID)
	}
	if got := restarted2.store.ListPendingGuests(); len(got) != 0 {
		t.Fatalf("expected PendingGuests empty after recovery, got %+v", got)
	}

	// 3. Extra-time Member Ask approval: atomic single-commit (bonus + ask status).
	svc = restarted2
	rule, err := svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name:              "Maya Daily",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "user",
		TargetUserID:      4,
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	extraAsk, err := svc.CreateMyBinAsk(ctx, maya, MemberAskCreateInput{
		Kind:             store.MemberAskKindExtraTime,
		RequestedMinutes: 30,
		TargetRuleID:     rule.ID,
		Note:             "Please 30 more mins",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk extra_time: %v", err)
	}

	// Fail the atomic save -> NEITHER bonus NOR ask status may change!
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			return errors.New("injected atomic ask failure")
		},
	})
	if _, err := svc.ApproveBinMemberAsk(ctx, bin.ID, extraAsk.ID, sarah, MemberAskResolveInput{}); err == nil {
		t.Fatal("expected ApproveBinMemberAsk(extra_time) to fail on store write error")
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	ruleAfterFail, err := svc.store.GetTimeRule(bin.ID, rule.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ruleAfterFail.BonusMinutes != 0 {
		t.Fatalf("expected bonus rolled back to 0 on failed ask approval, got %d", ruleAfterFail.BonusMinutes)
	}
	// Retry approval succeeds exactly once, and a second attempt returns 409 Conflict!
	approvedExtra, err := svc.ApproveBinMemberAsk(ctx, bin.ID, extraAsk.ID, sarah, MemberAskResolveInput{})
	if err != nil || approvedExtra.Status != store.MemberAskStatusApproved {
		t.Fatalf("retry ApproveBinMemberAsk(extra_time): %+v err=%v", approvedExtra, err)
	}
	ruleAfterOK, _ := svc.store.GetTimeRule(bin.ID, rule.ID)
	if ruleAfterOK.BonusMinutes != 30 {
		t.Fatalf("expected exactly +30 bonus minutes after retry, got %d", ruleAfterOK.BonusMinutes)
	}
	_, err = svc.ApproveBinMemberAsk(ctx, bin.ID, extraAsk.ID, sarah, MemberAskResolveInput{})
	assertServiceStatus(t, err, http.StatusConflict)

	// 4. Title-pass Member Ask approval: fail commit after Silo AllowProfileTitle ->
	//    retry reconciles idempotently WITHOUT double-granting or creating a duplicate pass!
	titleAsk, err := svc.CreateMyBinAsk(ctx, maya, MemberAskCreateInput{
		Kind:          store.MemberAskKindTitlePass,
		MediaItemID:   "movie:inception",
		DurationHours: 4,
		Note:          "Movie night",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk title_pass: %v", err)
	}
	fake.mu.Lock()
	allowBefore := len(fake.allowCalls)
	fake.mu.Unlock()

	writeCount.Store(0)
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			// Save #1 is write-ahead "applying" pass; fail Save #2 (CompleteTitlePassAskAtomic).
			if writeCount.Add(1) == 2 {
				return errors.New("simulated failure after AllowProfileTitle")
			}
			_, err := f.Write(data)
			return err
		},
	})
	if _, err := svc.ApproveBinMemberAsk(ctx, bin.ID, titleAsk.ID, sarah, MemberAskResolveInput{}); err == nil {
		t.Fatal("expected ApproveBinMemberAsk(title_pass) to fail when atomic completion fails")
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	fake.mu.Lock()
	allowAfterFirst := len(fake.allowCalls)
	fake.mu.Unlock()
	if allowAfterFirst-allowBefore != 1 {
		t.Fatalf("expected 1 Silo AllowProfileTitle call on first attempt, got %d", allowAfterFirst-allowBefore)
	}

	// Retry approval -> reconciles existing applying pass, sends ZERO extra AllowProfileTitle calls,
	// creates ZERO duplicate passes, and marks ask approved!
	approvedTitle, err := svc.ApproveBinMemberAsk(ctx, bin.ID, titleAsk.ID, sarah, MemberAskResolveInput{})
	if err != nil || approvedTitle.Status != store.MemberAskStatusApproved || approvedTitle.GrantedPassID == "" {
		t.Fatalf("retry ApproveBinMemberAsk(title_pass): %+v err=%v", approvedTitle, err)
	}
	fake.mu.Lock()
	allowAfterRetry := len(fake.allowCalls)
	fake.mu.Unlock()
	if allowAfterRetry != allowAfterFirst {
		t.Fatalf("retry must NOT call AllowProfileTitle again! before=%d after=%d", allowAfterFirst, allowAfterRetry)
	}
	passCountForAsk := 0
	for _, tp := range svc.store.ListAllTimedPasses() {
		if tp.AskID == titleAsk.ID {
			passCountForAsk++
		}
	}
	if passCountForAsk != 1 {
		t.Fatalf("expected exactly 1 timed pass for ask %s, got %d", titleAsk.ID, passCountForAsk)
	}
}

// --- F07: Deleting or Rebinding a Bin Preserves Temporary-Access Cleanup ---

func TestF07_DeletingOrRebindingBinPreservesTemporaryAccessCleanup(t *testing.T) {
	runScenario := func(t *testing.T, mode string) {
		baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
		fake := newPFFakeSilo(baseNow)
		var failMutations atomic.Bool

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failMutations.Load() && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fake.handler().ServeHTTP(w, r)
		}))
		defer srv.Close()

		now := baseNow
		svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		svc.setClock(func() time.Time { return now })
		ctx := context.Background()

		owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
		sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

		bin, err := svc.CreateBin(ctx, owner, BinInput{
			Name:           "Oakwood Bin",
			AccessGroupID:  10,
			ManagerUserIDs: []int{2},
			MaxAccounts:    8,
		})
		if err != nil {
			t.Fatalf("CreateBin: %v", err)
		}

		// 1. Policy pass on Maya (download_allowed=true)
		polPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
			UserID:        4,
			Kind:          "policy_boost",
			DurationHours: 2,
			Overrides:     store.TimedPassOverrideSpec{DownloadAllowed: boolPtr(true)},
		})
		if err != nil {
			t.Fatalf("policy pass: %v", err)
		}
		// 2. Title pass on Maya
		titlePass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
			UserID:        4,
			ProfileID:     "p-maya",
			Kind:          "title_unlock",
			TitleID:       "movie:orphan-test",
			TitleName:     "Orphan Test",
			DurationHours: 2,
		})
		if err != nil {
			t.Fatalf("title pass: %v", err)
		}
		// 3. Expiring guest pass
		expiryAction := "delete"
		if mode == "rebind" {
			expiryAction = "disable"
		}
		guest, err := svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
			Label:         "Temp Guest",
			Username:      "guest-detach",
			AccessGroupID: 11,
			DurationHours: 2,
			ExpiryAction:  expiryAction,
		})
		if err != nil {
			t.Fatalf("guest pass: %v", err)
		}
		guestUID := guest.Member.NumericID()

		// Delete or rebind the Bin BEFORE expiry!
		if mode == "delete" {
			if err := svc.DeleteBin(ctx, owner, bin.ID); err != nil {
				t.Fatalf("DeleteBin: %v", err)
			}
		} else {
			if _, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
				Name:           bin.Name,
				AccessGroupID:  20, // rebind to Warm Bin's access group
				ManagerUserIDs: []int{2},
				MaxAccounts:    8,
			}); err != nil {
				t.Fatalf("UpdateBin rebind: %v", err)
			}
		}

		// Advance past expiry, inject transient Silo 500 -> cleanup MUST remain pending & retryable!
		now = baseNow.Add(3 * time.Hour)
		failMutations.Store(true)
		if n := svc.SweepExpiredTimedPasses(ctx); n != 0 {
			t.Fatalf("expected 0 passes reverted during Silo 500, got %d", n)
		}
		if res, err := svc.SweepAllLifecycles(ctx); err != nil || res.SweptExpired != 0 {
			t.Fatalf("expected 0 lifecycles swept during Silo 500, got %+v err=%v", res, err)
		}
		// Confirm tombstones are still live/pending with recorded error.
		p1, _ := svc.store.GetTimedPass(polPass.ID)
		p2, _ := svc.store.GetTimedPass(titlePass.ID)
		if !store.IsLiveTimedPassStatus(p1.Status) || !store.IsLiveTimedPassStatus(p2.Status) {
			t.Fatalf("passes must stay live on transient error: p1=%+v p2=%+v", p1, p2)
		}

		// Clear transient Silo 500 -> next sweep MUST revert ALL THREE temporary rights!
		failMutations.Store(false)
		if n := svc.SweepExpiredTimedPasses(ctx); n != 2 {
			t.Fatalf("expected 2 detached passes reverted after recovery, got %d", n)
		}
		res, err := svc.SweepAllLifecycles(ctx)
		if err != nil {
			t.Fatalf("SweepAllLifecycles: %v", err)
		}
		if res.SweptExpired != 1 {
			t.Fatalf("expected 1 detached guest expired, got %+v", res)
		}

		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.users[4].DownloadAllowed != nil {
			t.Fatalf("expected policy pass reverted (download_allowed=nil), got %v", *fake.users[4].DownloadAllowed)
		}
		if fake.allowedTitles["4:p-maya"]["movie:orphan-test"] {
			t.Fatal("expected title pass revoked in Silo")
		}
		if mode == "delete" {
			if _, exists := fake.users[guestUID]; exists {
				t.Fatalf("expected detached guest %d deleted in Silo", guestUID)
			}
		} else {
			if u, exists := fake.users[guestUID]; !exists || u.Enabled {
				t.Fatalf("expected detached guest %d disabled in Silo, got exists=%v enabled=%v", guestUID, exists, u.Enabled)
			}
		}
	}

	t.Run("DeleteBin preserves cleanup tombstones", func(t *testing.T) { runScenario(t, "delete") })
	t.Run("RebindBin preserves cleanup tombstones", func(t *testing.T) { runScenario(t, "rebind") })
}

// --- F08: Pass Expiry Never Overwrites Newer Permanent Policy Changes ---

func TestF08_PassExpiryPreservesNewerPermanentPolicyChanges(t *testing.T) {
	baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Add second Sub-Bin (group 12) under parent group 10 for group-move test.
	p10 := "10"
	fake.mu.Lock()
	fake.groups[12] = siloclient.AccessGroup{
		ID: "12", ParentGroupID: &p10, Name: "Teens Room",
		MaxStreams: 2, GroupMaxStreams: 4, MaxTranscodes: 1, GroupMaxTranscodes: 2,
		TranscodeAllowed: true, DownloadAllowed: true, RequestsAllowed: true, MaxPlaybackQuality: "1080p",
	}
	// Give David (user 3) explicit downloads enabled and max_streams=1 initially.
	u3 := fake.users[3]
	u3.DownloadAllowed = boolPtr(true)
	u3.MaxStreams = intPtr(1)
	u3.EffectivePolicy.DownloadAllowed = true
	u3.EffectivePolicy.MaxStreams = 1
	fake.users[3] = u3
	// Put Maya (user 4) in Kids Room (11).
	fake.mu.Unlock()

	// Case 1: Start with downloads enabled on David -> grant temporary disabling pass ->
	//         permanently disable downloads via UpdateMember -> expiry MUST NOT restore downloads!
	dlPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        3,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides:     store.TimedPassOverrideSpec{DownloadAllowed: boolPtr(false)},
	})
	if err != nil {
		t.Fatalf("create disabling pass: %v", err)
	}
	if _, err := svc.UpdateMember(ctx, bin.ID, 3, sarah, MemberUpdateInput{
		DownloadAllowed: boolPtr(false),
	}); err != nil {
		t.Fatalf("permanent UpdateMember disable downloads: %v", err)
	}
	*nowPtr = baseNow.Add(3 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected 1 expired pass, got %d", n)
	}
	fake.mu.Lock()
	davidDL := fake.users[3].DownloadAllowed
	fake.mu.Unlock()
	if davidDL == nil || *davidDL {
		t.Fatalf("expected permanent DownloadAllowed=false preserved after pass expiry, got %v", davidDL)
	}
	storedDLPass, _ := svc.store.GetTimedPass(dlPass.ID)
	if !slices.Contains(storedDLPass.RevertConflicts, "download_allowed") {
		t.Fatalf("expected download_allowed recorded in RevertConflicts, got %v", storedDLPass.RevertConflicts)
	}

	// Case 2: External permanent stream-limit change directly in Silo during a stream-boost pass!
	streamPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        3,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides:     store.TimedPassOverrideSpec{MaxStreams: intPtr(4)},
	})
	if err != nil {
		t.Fatalf("create stream-boost pass: %v", err)
	}
	// Owner edits David's max_streams permanently to 2 directly in Silo (bypassing UpdateMember).
	fake.mu.Lock()
	u3 = fake.users[3]
	u3.MaxStreams = intPtr(2)
	u3.EffectivePolicy.MaxStreams = 2
	fake.users[3] = u3
	fake.mu.Unlock()

	*nowPtr = nowPtr.Add(3 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected stream pass expired, got %d", n)
	}
	fake.mu.Lock()
	davidStreams := fake.users[3].MaxStreams
	fake.mu.Unlock()
	if davidStreams == nil || *davidStreams != 2 {
		t.Fatalf("expected permanent MaxStreams=2 preserved after pass expiry, got %v", davidStreams)
	}
	storedStreamPass, _ := svc.store.GetTimedPass(streamPass.ID)
	if !slices.Contains(storedStreamPass.RevertConflicts, "max_streams") {
		t.Fatalf("expected max_streams recorded in RevertConflicts, got %v", storedStreamPass.RevertConflicts)
	}

	// Case 3: Permanent Sub-Bin move during a temporary group-move pass!
	// Maya starts in group 11 -> temporary move to group 10 -> permanent move to group 12.
	grpPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides:     store.TimedPassOverrideSpec{AccessGroupID: int64Ptr(10)},
	})
	if err != nil {
		t.Fatalf("create group-move pass: %v", err)
	}
	if _, err := svc.UpdateMember(ctx, bin.ID, 4, sarah, MemberUpdateInput{
		AccessGroupID: int64Ptr(12),
	}); err != nil {
		t.Fatalf("permanent UpdateMember move to group 12: %v", err)
	}
	*nowPtr = nowPtr.Add(3 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected group-move pass expired, got %d", n)
	}
	fake.mu.Lock()
	mayaGID := fake.users[4].NumericGroupID()
	fake.mu.Unlock()
	if mayaGID != 12 {
		t.Fatalf("expected Maya to remain in permanent group 12 after pass expiry, got %d", mayaGID)
	}
	storedGrpPass, _ := svc.store.GetTimedPass(grpPass.ID)
	if !slices.Contains(storedGrpPass.RevertConflicts, "access_group_id") {
		t.Fatalf("expected access_group_id in RevertConflicts, got %v", storedGrpPass.RevertConflicts)
	}

	// Case 4: Ceiling revalidation on restore (tightened parent ceiling clamps restored baseline).
	fake.mu.Lock()
	u3 = fake.users[3]
	u3.MaxStreams = intPtr(4)
	fake.users[3] = u3
	fake.mu.Unlock()

	capPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        3,
		Kind:          "policy_boost",
		DurationHours: 2,
		Overrides:     store.TimedPassOverrideSpec{MaxStreams: intPtr(2)},
	})
	if err != nil {
		t.Fatalf("capPass: %v", err)
	}
	// Tighten parent group 10 ceiling to 3 while pass is active.
	fake.mu.Lock()
	g10 := fake.groups[10]
	g10.MaxStreams = 3
	g10.GroupMaxStreams = 3
	fake.groups[10] = g10
	fake.mu.Unlock()

	*nowPtr = capPass.ExpiresAt.Add(time.Minute)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected capPass expired, got %d", n)
	}
	fake.mu.Lock()
	restoredStreams := fake.users[3].MaxStreams
	fake.mu.Unlock()
	if restoredStreams == nil || *restoredStreams != 3 {
		t.Fatalf("expected restored MaxStreams clamped to tightened ceiling 3, got %v", restoredStreams)
	}
}

// --- F09: Title-Pass Expiry Preserves Pre-Existing Permanent Title Permission ---

func TestF09_TitlePassExpiryPreservesPreExistingPermanentPermission(t *testing.T) {
	baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	svc, fake, bin, nowPtr := setupPFService(t, baseNow)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Pre-seed a permanent title allowance outside the plugin.
	fake.mu.Lock()
	fake.allowedTitles["4:p-maya"] = map[string]bool{
		"movie:permanent-classic": true,
	}
	fake.mu.Unlock()

	permPass, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:permanent-classic",
		TitleName:     "Permanent Classic",
		DurationHours: 1,
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass for pre-existing title: %v", err)
	}
	if !permPass.PreExistingAllowed {
		t.Fatalf("expected PreExistingAllowed=true, got %+v", permPass)
	}

	*nowPtr = baseNow.Add(2 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected 1 pass expired, got %d", n)
	}
	fake.mu.Lock()
	stillAllowed := fake.allowedTitles["4:p-maya"]["movie:permanent-classic"]
	disallows := slices.Clone(fake.disallowCalls)
	fake.mu.Unlock()
	if !stillAllowed {
		t.Fatal("pre-existing permanent title permission was wrongly removed on pass expiry!")
	}
	for _, call := range disallows {
		if strings.Contains(call, "movie:permanent-classic") {
			t.Fatalf("expected ZERO DisallowProfileTitle calls for pre-existing title, got %v", disallows)
		}
	}

	// 2. Overlapping passes on a NON-pre-existing title:
	//    Pass 1 (1h) grants it; Pass 2 (3h) created while Pass 1 is active MUST inherit
	//    PreExistingAllowed=false so expiring Pass 1 keeps it allowed and expiring Pass 2 removes it!
	p1, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:temp-overlap",
		TitleName:     "Temp Overlap",
		DurationHours: 1,
	})
	if err != nil {
		t.Fatalf("p1: %v", err)
	}
	p2, err := svc.CreateBinTimedPass(ctx, bin.ID, sarah, TimedPassCreateInput{
		UserID:        4,
		ProfileID:     "p-maya",
		Kind:          "title_unlock",
		TitleID:       "movie:temp-overlap",
		TitleName:     "Temp Overlap",
		DurationHours: 3,
	})
	if err != nil {
		t.Fatalf("p2: %v", err)
	}
	if p1.PreExistingAllowed || p2.PreExistingAllowed {
		t.Fatalf("neither overlapping temporary pass should be PreExistingAllowed: p1=%v p2=%v", p1.PreExistingAllowed, p2.PreExistingAllowed)
	}

	*nowPtr = p1.ExpiresAt.Add(10 * time.Minute)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected p1 expired, got %d", n)
	}
	fake.mu.Lock()
	midAllowed := fake.allowedTitles["4:p-maya"]["movie:temp-overlap"]
	fake.mu.Unlock()
	if !midAllowed {
		t.Fatal("expected title to remain allowed while overlapping p2 is still active")
	}

	*nowPtr = p2.ExpiresAt.Add(10 * time.Minute)
	if n := svc.SweepExpiredTimedPasses(ctx); n != 1 {
		t.Fatalf("expected p2 expired, got %d", n)
	}
	fake.mu.Lock()
	finalAllowed := fake.allowedTitles["4:p-maya"]["movie:temp-overlap"]
	fake.mu.Unlock()
	if finalAllowed {
		t.Fatal("expected temporary title allowance removed once final overlapping pass expired")
	}
}

// --- F10: Direct Member & Guest Creation Enforce Committed Account Seats ---

func TestF10_DirectMemberAndGuestCreationEnforceCommittedSeats(t *testing.T) {
	baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(baseNow)

	var invMu sync.Mutex
	invitations := []siloclient.Invitation{}
	nextInv := 1
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/admin/invitations", func(w http.ResponseWriter, r *http.Request) {
		invMu.Lock()
		defer invMu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": invitations})
		case http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gid, _ := body["access_group_id"].(string)
			email, _ := body["email"].(string)
			inv := siloclient.Invitation{ID: "inv-" + strconv.Itoa(nextInv), Email: email, AccessGroupID: &gid, Status: "pending"}
			nextInv++
			invitations = append(invitations, inv)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(siloclient.InvitationDelivery{Invitation: inv})
		}
	})
	mux.HandleFunc("/api/v2/admin/invitations/", func(w http.ResponseWriter, r *http.Request) {
		invMu.Lock()
		defer invMu.Unlock()
		id := strings.TrimPrefix(r.URL.Path, "/api/v2/admin/invitations/")
		if r.Method == http.MethodDelete {
			kept := invitations[:0]
			for _, inv := range invitations {
				if inv.ID != id {
					kept = append(kept, inv)
				}
			}
			invitations = kept
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.Handle("/", fake.handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.setClock(func() time.Time { return baseNow })
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 3 existing members (sarah, david, maya), MaxAccounts=5 -> 2 free seats.
	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name: "Oakwood", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Fill the remaining 2 seats with 1 pending invitation + 1 active invite code (1 use).
	invDel, err := svc.CreateBinInvite(ctx, bin.ID, sarah, BinInviteCreateInput{Email: "seat4@example.com", Delivery: "link"})
	if err != nil {
		t.Fatalf("CreateBinInvite: %v", err)
	}
	if _, err := svc.CreateBinInviteCode(ctx, bin.ID, sarah, BinInviteCodeCreateInput{Code: "SEAT5", MaxUses: 1}); err != nil {
		t.Fatalf("CreateBinInviteCode: %v", err)
	}

	// Both CreateMember AND CreateGuestPass MUST reject (5/5 committed)!
	_, err = svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "overseat", Email: "overseat@example.com", Password: "Password123!", AccessGroupID: 10,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label: "Blocked Guest", AccessGroupID: 11, DurationHours: 24,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Revoke the pending invitation -> frees 1 seat -> CreateGuestPass succeeds (now 5/5),
	// and next CreateMember rejects again!
	if err := svc.RevokeBinInvite(ctx, bin.ID, invDel.Invitation.ID, sarah); err != nil {
		t.Fatalf("RevokeBinInvite: %v", err)
	}
	if _, err := svc.CreateGuestPass(ctx, bin.ID, sarah, GuestPassCreateInput{
		Label: "Allowed Guest", AccessGroupID: 11, DurationHours: 24,
	}); err != nil {
		t.Fatalf("CreateGuestPass after releasing invite seat: %v", err)
	}
	_, err = svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "overseat2", Email: "overseat2@example.com", Password: "Password123!", AccessGroupID: 10,
	})
	assertServiceStatus(t, err, http.StatusBadRequest)
}

// --- F11: Strict Seats Across Invitations, Invite Codes, Sub-Bin Edits & max_transcodes=0 ---

func TestF11_StrictSeatsAcrossInvitesSubBinsAndZeroTranscodes(t *testing.T) {
	baseNow := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	p40 := "40"
	g40Str := "40"
	g41Str := "41"

	var mu sync.Mutex
	groups := map[int64]siloclient.AccessGroup{
		40: {
			ID: "40", Name: "Strict Family",
			MaxStreams: 2, GroupMaxStreams: 4,
			MaxTranscodes: 2, GroupMaxTranscodes: 2,
			MaxProfiles: 4, TranscodeAllowed: true, DownloadAllowed: true, RequestsAllowed: true, MaxPlaybackQuality: "1080p",
		},
		41: {
			ID: "41", ParentGroupID: &p40, Name: "Strict Kids",
			MaxStreams: 1, GroupMaxStreams: 4,
			MaxTranscodes: 1, GroupMaxTranscodes: 2,
			MaxProfiles: 2, TranscodeAllowed: true, MaxPlaybackQuality: "720p",
		},
	}
	users := map[int]siloclient.AdminUser{
		1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
	}
	invitations := []siloclient.Invitation{}
	inviteCodes := map[string]siloclient.InviteCode{}
	nextUID := 10
	nextInv := 1
	nextCode := 1

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups":
			items := make([]siloclient.AccessGroup, 0, len(groups))
			for _, g := range groups {
				items = append(items, g)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case strings.HasPrefix(p, "/api/v2/admin/access-groups/"):
			gid, _ := strconv.ParseInt(strings.TrimPrefix(p, "/api/v2/admin/access-groups/"), 10, 64)
			if r.Method == http.MethodGet {
				g, ok := groups[gid]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("ETag", `"g-etag"`)
				_ = json.NewEncoder(w).Encode(g)
				return
			}
			if r.Method == http.MethodPut {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				g := groups[gid]
				if v, ok := body["max_streams"].(float64); ok {
					g.MaxStreams = int(v)
				}
				if v, ok := body["max_transcodes"].(float64); ok {
					g.MaxTranscodes = int(v)
				}
				groups[gid] = g
				_ = json.NewEncoder(w).Encode(g)
				return
			}
		case r.Method == http.MethodGet && p == "/api/v2/admin/users":
			items := make([]siloclient.AdminUser, 0, len(users))
			for _, u := range users {
				items = append(items, u)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodPost && p == "/api/v2/admin/users":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			nextUID++
			gidStr, _ := body["access_group_id"].(string)
			u := siloclient.AdminUser{
				ID: strconv.Itoa(nextUID), Username: body["username"].(string), Email: body["email"].(string),
				Role: "user", Enabled: true, AccessGroupID: &gidStr,
			}
			if v, ok := body["max_streams"].(float64); ok {
				iv := int(v)
				u.MaxStreams = &iv
				u.EffectivePolicy.MaxStreams = iv
			}
			if v, ok := body["max_transcodes"].(float64); ok {
				iv := int(v)
				u.MaxTranscodes = &iv
				u.EffectivePolicy.MaxTranscodes = iv
			}
			if v, ok := body["transcode_allowed"].(bool); ok {
				u.TranscodeAllowed = &v
				u.EffectivePolicy.TranscodeAllowed = v
			}
			users[nextUID] = u
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": u.ID})
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/"):
			rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
			parts := strings.Split(rest, "/")
			uid, _ := strconv.Atoi(parts[0])
			if len(parts) == 1 {
				w.Header().Set("ETag", `"u-etag"`)
				_ = json.NewEncoder(w).Encode(users[uid])
				return
			}
			if len(parts) == 2 && parts[1] == "profiles" {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []siloclient.UserProfile{{ID: "p-" + parts[0], Name: "Primary", IsPrimary: true}}})
				return
			}
		case r.Method == http.MethodGet && p == "/api/v2/admin/invitations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": invitations})
		case r.Method == http.MethodPost && p == "/api/v2/admin/invitations":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gid, _ := body["access_group_id"].(string)
			inv := siloclient.Invitation{ID: "inv-" + strconv.Itoa(nextInv), AccessGroupID: &gid, Status: "pending"}
			nextInv++
			invitations = append(invitations, inv)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(siloclient.InvitationDelivery{Invitation: inv})
		case r.Method == http.MethodGet && p == "/api/v2/admin/invite-codes":
			items := make([]siloclient.InviteCode, 0, len(inviteCodes))
			for _, c := range inviteCodes {
				items = append(items, c)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodPost && p == "/api/v2/admin/invite-codes":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gid, _ := body["access_group_id"].(string)
			code := siloclient.InviteCode{
				ID: "ic-" + strconv.Itoa(nextCode), Code: body["code"].(string),
				AccessGroupID: &gid, MaxUses: int(body["max_uses"].(float64)), Enabled: true,
			}
			nextCode++
			inviteCodes[code.ID] = code
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(code)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.setClock(func() time.Time { return baseNow })
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name: "Strict Family", AccessGroupID: 40, MaxAccounts: 10,
		BudgetMode: store.BudgetModeStrictSeats, AllowSubBins: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Subcase A: 4-stream pool, 2-stream inherited group default (group 40, transcode cap=4 so stream cap governs):
	// First 2 signup seats succeed (2+2=4 streams); 3rd signup seat MUST reject!
	mu.Lock()
	g40 := groups[40]
	g40.GroupMaxTranscodes = 6
	groups[40] = g40
	mu.Unlock()

	if _, err := svc.CreateBinInvite(ctx, bin.ID, owner, BinInviteCreateInput{Email: "s1@example.com", Delivery: "link", AccessGroupID: 40}); err != nil {
		t.Fatalf("1st invite seat: %v", err)
	}
	code1, err := svc.CreateBinInviteCode(ctx, bin.ID, owner, BinInviteCodeCreateInput{Code: "S2", MaxUses: 1, AccessGroupID: 40})
	if err != nil {
		t.Fatalf("2nd invite-code seat: %v", err)
	}
	_, err = svc.CreateBinInvite(ctx, bin.ID, owner, BinInviteCreateInput{Email: "s3@example.com", Delivery: "link", AccessGroupID: 40})
	assertServiceStatus(t, err, http.StatusBadRequest)
	_, err = svc.TopUpBinInviteCode(ctx, bin.ID, code1.ID, 1, owner)
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Clear invites/codes for Subcase B & C.
	mu.Lock()
	invitations = nil
	inviteCodes = map[string]siloclient.InviteCode{}
	// Subcase B: 3 existing members inheriting from Sub-Bin 41 (MaxStreams=1 -> 3 <= 4).
	users[20] = siloclient.AdminUser{ID: "20", Username: "k1", Role: "user", Enabled: true, AccessGroupID: &g41Str, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true}}
	users[21] = siloclient.AdminUser{ID: "21", Username: "k2", Role: "user", Enabled: true, AccessGroupID: &g41Str, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true}}
	users[22] = siloclient.AdminUser{ID: "22", Username: "k3", Role: "user", Enabled: true, AccessGroupID: &g41Str, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 1, MaxTranscodes: 1, TranscodeAllowed: true}}
	mu.Unlock()

	// Raising Sub-Bin 41's inherited MaxStreams from 1 -> 2 would allocate 3*2=6 > 4 -> MUST reject!
	_, err = svc.UpdateSubBin(ctx, bin.ID, 41, owner, SubBinInput{
		Name: "Strict Kids", MaxStreams: 2, GroupMaxStreams: 4, MaxTranscodes: 1, GroupMaxTranscodes: 4,
		TranscodeAllowed: true, MaxPlaybackQuality: "720p",
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Subcase C: Transcode pool is FULL (GroupMaxTranscodes=2; existing user allocates 2 transcodes).
	// Creating a new member with max_transcodes=0 MUST reject instead of clamping 0 -> 2!
	mu.Lock()
	g40 = groups[40]
	g40.GroupMaxStreams = 10
	g40.MaxStreams = 4
	g40.GroupMaxTranscodes = 2
	g40.MaxTranscodes = 2
	groups[40] = g40
	users = map[int]siloclient.AdminUser{
		1:  {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
		30: {ID: "30", Username: "heavy", Role: "user", Enabled: true, AccessGroupID: &g40Str, MaxStreams: intPtr(2), MaxTranscodes: intPtr(2), TranscodeAllowed: boolPtr(true), EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 2, TranscodeAllowed: true}},
	}
	mu.Unlock()

	_, err = svc.CreateMember(ctx, bin.ID, owner, MemberCreateInput{
		Username:         "zerobypass",
		Email:            "zero@example.com",
		Password:         "Password123!",
		AccessGroupID:    40,
		MaxStreams:       intPtr(1),
		MaxTranscodes:    intPtr(0),
		TranscodeAllowed: boolPtr(true),
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Creating with TranscodeAllowed=false & MaxTranscodes=0 succeeds cleanly (uses 0 transcode seats).
	if _, err := svc.CreateMember(ctx, bin.ID, owner, MemberCreateInput{
		Username:         "directplayonly",
		Email:            "dp@example.com",
		Password:         "Password123!",
		AccessGroupID:    40,
		MaxStreams:       intPtr(1),
		MaxTranscodes:    intPtr(0),
		TranscodeAllowed: boolPtr(false),
	}); err != nil {
		t.Fatalf("expected transcode-disabled member creation to succeed, got %v", err)
	}
}

// --- F13: History Failures Never Silently Reset Quota Accounting ---

func TestF13_HistoryFailurePreservesQuotaAndReportsDegraded(t *testing.T) {
	now := time.Date(2026, 7, 10, 18, 0, 0, 0, time.UTC)
	fake := newTCFakeSilo()
	var historyStatus atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/admin/playback-history" {
			if code := historyStatus.Load(); code >= 400 {
				w.WriteHeader(int(code))
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": fmt.Sprintf("history error %d", code)})
				return
			}
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.setClock(func() time.Time { return now })
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Oakwood",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name:              "Maya 2h Daily",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "user",
		TargetUserID:      3,
		DailyLimitMinutes: 120,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: Maya has already watched 120m today -> quota exhausted!
	fake.mu.Lock()
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:     "h-exhaust",
			UserID:        "3",
			ProfileID:     "p-maya",
			MediaTitle:    "Long Movie",
			StartedAt:     now.Add(-3 * time.Hour).Format(time.RFC3339),
			EndedAt:       now.Add(-1 * time.Hour).Format(time.RFC3339),
			PlayedSeconds: floatPtr(7200),
		},
	}
	fake.mu.Unlock()

	tc1, err := svc.GetBinTimeControls(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls tick 1: %v", err)
	}
	if tc1.Summary.HistoryDegraded || len(tc1.Rules) != 1 || tc1.Rules[0].Status != "blocked_quota" || tc1.Rules[0].UsedTodayMinutes < 120 {
		t.Fatalf("unexpected healthy exhausted state: %+v", tc1)
	}

	// Tick 2: Silo playback history starts returning 403 AND Maya starts a new session!
	historyStatus.Store(http.StatusForbidden)
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:  "sess-after-403",
			UserID:     "3",
			Username:   "maya",
			ProfileID:  "p-maya",
			MediaTitle: "Sneaky Movie",
			StartedAt:  now.Add(-10 * time.Second).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()

	tc2, err := svc.GetBinTimeControls(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls during 403: %v", err)
	}
	if !tc2.Summary.HistoryDegraded || !tc2.Rules[0].HistoryDegraded || tc2.Rules[0].HistoryError == "" {
		t.Fatalf("expected HistoryDegraded=true and HistoryError set during 403, got summary=%+v rule=%+v", tc2.Summary, tc2.Rules[0])
	}
	if tc2.Rules[0].UsedTodayMinutes < 120 || tc2.Rules[0].Status != "blocked_quota" {
		t.Fatalf("history 403 must NOT reset quota usage to 0! got used=%.1f status=%q", tc2.Rules[0].UsedTodayMinutes, tc2.Rules[0].Status)
	}

	// EnforceTimeControls MUST terminate Maya's new session instead of granting a fresh budget!
	res, err := svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatalf("EnforceTimeControls during 403: %v", err)
	}
	if res.SessionsStopped != 1 {
		t.Fatalf("expected new session terminated using preserved exhausted quota, got %+v", res)
	}

	// Also verify explicit fail_closed policy blocks even a rule with 0 prior usage when history returns 500!
	if _, err := svc.UpdateBin(ctx, owner, bin.ID, BinInput{
		Name:                 bin.Name,
		AccessGroupID:        bin.AccessGroupID,
		ManagerUserIDs:       []int{2},
		MaxAccounts:          8,
		AllowStopStreams:     true,
		HistoryFailurePolicy: store.HistoryFailurePolicyFailClosed,
	}); err != nil {
		t.Fatalf("UpdateBin fail_closed: %v", err)
	}
	// Clear cached known usage by simulating next day & 500 error.
	now = now.Add(24 * time.Hour)
	historyStatus.Store(http.StatusInternalServerError)
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:  "sess-fail-closed",
			UserID:     "3",
			Username:   "maya",
			ProfileID:  "p-maya",
			MediaTitle: "Morning Cartoon",
			StartedAt:  now.Add(-10 * time.Second).Format(time.RFC3339),
		},
	}
	fake.mu.Unlock()

	resFC, err := svc.EnforceTimeControls(ctx)
	if err != nil {
		t.Fatalf("EnforceTimeControls fail_closed: %v", err)
	}
	if resFC.SessionsStopped != 1 {
		t.Fatalf("expected fail_closed policy to stop quota-limited playback during history 500, got %+v", resFC)
	}
}

// --- F14: Per-Member Scoped History Avoids Global Cutoff & Truncation Is Never Silent Success ---

func TestF14_PerMemberHistoryScopingAndIncompleteResultSignaling(t *testing.T) {
	now := time.Date(2026, 7, 10, 18, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)

	// Build 2,500 unrelated server-wide history records for user 999 BEFORE Maya's (user 4) 90m record!
	// An unfiltered global query capped at 10x200=2,000 rows would NEVER see Maya's record.
	var globalHistory []siloclient.PlaybackHistoryEntry
	for i := 0; i < 2500; i++ {
		globalHistory = append(globalHistory, siloclient.PlaybackHistoryEntry{
			SessionID:     fmt.Sprintf("noise-%d", i),
			UserID:        "999",
			ProfileID:     "p-noise",
			MediaTitle:    "Unrelated Show",
			StartedAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:       now.Add(-1 * time.Hour).Format(time.RFC3339),
			PlayedSeconds: floatPtr(600),
		})
	}
	globalHistory = append(globalHistory, siloclient.PlaybackHistoryEntry{
		SessionID:     "maya-real-session",
		UserID:        "4",
		Username:      "maya",
		ProfileID:     "p-maya",
		ProfileName:   "Maya",
		MediaTitle:    "Maya Movie",
		MediaType:     "movie",
		PlayMethod:    "direct_play",
		StartedAt:     now.Add(-2 * time.Hour).Format(time.RFC3339),
		EndedAt:       now.Add(-30 * time.Minute).Format(time.RFC3339),
		PlayedSeconds: floatPtr(5400), // 90m
	})

	var truncateMaya atomic.Bool
	var truncateInvites atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history" {
			q := r.URL.Query()
			uidStr := q.Get("user_id")
			if uidStr == "4" && truncateMaya.Load() {
				cur := q.Get("cursor")
				pageIdx, _ := strconv.Atoi(cur)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []siloclient.PlaybackHistoryEntry{{
						SessionID: "trunc-" + strconv.Itoa(pageIdx), UserID: "4", ProfileID: "p-maya",
						StartedAt: now.Add(-1 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-50 * time.Minute).Format(time.RFC3339),
						PlayedSeconds: floatPtr(60),
					}},
					"page": map[string]any{"has_more": true, "next_cursor": strconv.Itoa(pageIdx + 1)},
				})
				return
			}
			var matching []siloclient.PlaybackHistoryEntry
			for _, h := range globalHistory {
				if uidStr == "" || h.UserID == uidStr {
					matching = append(matching, h)
				}
			}
			// Paginate in chunks of 200.
			offset, _ := strconv.Atoi(q.Get("cursor"))
			if offset > len(matching) {
				offset = len(matching)
			}
			end := offset + 200
			if end > len(matching) {
				end = len(matching)
			}
			hasMore := end < len(matching)
			nextCur := ""
			if hasMore {
				nextCur = strconv.Itoa(end)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": matching[offset:end],
				"page":  map[string]any{"has_more": hasMore, "next_cursor": nextCur},
			})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invitations" && truncateInvites.Load() {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []siloclient.Invitation{{ID: "inv-loop", Status: "pending"}},
				"page":  map[string]any{"has_more": true, "next_cursor": "same-cursor"},
			})
			return
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.setClock(func() time.Time { return now })
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(ctx, owner, BinInput{
		Name: "Oakwood", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
		AllowStopStreams: true, AllowInsights: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create a Bin-wide rule (previously fetched global userID=0 history!).
	if _, err := svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name: "Bin Wide Daily", Enabled: true, Timezone: "UTC", ScopeKind: "bin", DailyLimitMinutes: 120,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Scoped per-member history finds Maya's 90m record cleanly despite 2,500 noisy server records!
	tc, err := svc.GetBinTimeControls(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls: %v", err)
	}
	if tc.Summary.HistoryDegraded || tc.Rules[0].UsedTodayMinutes != 90 {
		t.Fatalf("expected per-member scoped query to find 90m cleanly, got degraded=%v used=%.1f", tc.Summary.HistoryDegraded, tc.Rules[0].UsedTodayMinutes)
	}
	ins, err := svc.GetBinInsights(ctx, bin.ID, "7d", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights: %v", err)
	}
	if ins.Incomplete || ins.Summary.TotalWatchMinutes != 90 {
		t.Fatalf("expected complete insights with 90m watch time, got incomplete=%v mins=%.1f", ins.Incomplete, ins.Summary.TotalWatchMinutes)
	}

	// 2. When Maya's own history truncates past page 10 -> Insights marks Incomplete=true
	//    AND TimeControls marks HistoryDegraded=true (never silent complete success!).
	truncateMaya.Store(true)
	insTrunc, err := svc.GetBinInsights(ctx, bin.ID, "7d", sarah)
	if err != nil {
		t.Fatalf("GetBinInsights truncated: %v", err)
	}
	if !insTrunc.Incomplete || insTrunc.IncompleteReason == "" {
		t.Fatalf("expected Incomplete=true on truncated insights, got %+v", insTrunc)
	}
	tcTrunc, err := svc.GetBinTimeControls(ctx, bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinTimeControls truncated: %v", err)
	}
	if !tcTrunc.Summary.HistoryDegraded || !tcTrunc.Rules[0].HistoryDegraded {
		t.Fatalf("expected HistoryDegraded=true on truncated history, got %+v", tcTrunc)
	}

	// 3. Cursor anomaly on invitations listing fails seat checks closed!
	truncateInvites.Store(true)
	_, err = svc.CreateMember(ctx, bin.ID, sarah, MemberCreateInput{
		Username: "blocked", Email: "b@example.com", Password: "Password123!", AccessGroupID: 10,
	})
	if err == nil || !siloclient.IsPaginationIncomplete(err) {
		t.Fatalf("expected pagination incomplete error on CreateMember seat check, got %v", err)
	}
}

// --- F15: Atomic Time-Bank Redemption Charging Only Actual Granted Minutes ---

func TestF15_TimeBankRedemptionCapAtomicChargeAndRollback(t *testing.T) {
	now := time.Date(2026, 7, 10, 15, 0, 0, 0, time.UTC)
	svc, _, bin, manager, _, kid, _ := setupDevicesBankTestEnv(t, now)
	ctx := context.Background()

	if _, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled: true, RolloverEnabled: false, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 180, RedeemStepMins: 15,
	}); err != nil {
		t.Fatal(err)
	}
	rule, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name: "Kid Daily", Enabled: true, Timezone: "UTC", ScopeKind: "user", TargetUserID: 3, DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdjustBinTimeBank(ctx, bin.ID, manager, TimeBankAdjustInput{UserID: 3, Minutes: 100, Note: "Movie night reward"}); err != nil {
		t.Fatal(err)
	}

	// Seed today's rule bonus to 1,430 (only 10m headroom below the 1,440 cap!).
	todayKey := now.Format("2006-01-02")
	if _, err := svc.store.UpdateTimeRule(bin.ID, rule.ID, func(r *store.TimeRule) error {
		r.BonusDate = todayKey
		r.BonusMinutes = 1430
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Failure during atomic commit preserves exact original bonus (1430) and balance (100)!
	svc.store.SetPersistHooks(store.PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			return errors.New("injected disk error during bank redeem")
		},
	})
	if _, err := svc.RedeemMyBinTimeBank(ctx, kid, TimeBankRedeemInput{Minutes: 30, RuleID: rule.ID}); err == nil {
		t.Fatal("expected RedeemMyBinTimeBank to fail on injected store error")
	}
	svc.store.SetPersistHooks(store.PersistHooks{})

	rAfterErr, _ := svc.store.GetTimeRule(bin.ID, rule.ID)
	bAfterErr, _ := svc.store.GetBin(bin.ID)
	if rAfterErr.BonusMinutes != 1430 || bAfterErr.TimeBanks[3].BalanceMinutes != 100 {
		t.Fatalf("rollback corrupted state! bonus=%d (want 1430) balance=%d (want 100)", rAfterErr.BonusMinutes, bAfterErr.TimeBanks[3].BalanceMinutes)
	}

	// 2. Redeem 30m at bonus=1430 -> grants ONLY 10m AND charges ONLY 10m (granted == charged == 10)!
	hub, err := svc.RedeemMyBinTimeBank(ctx, kid, TimeBankRedeemInput{Minutes: 30, RuleID: rule.ID})
	if err != nil {
		t.Fatalf("RedeemMyBinTimeBank at 1430: %v", err)
	}
	if hub.TimeBank == nil || hub.TimeBank.LastGrantedMinutes != 10 || hub.TimeBank.LastChargedMinutes != 10 {
		t.Fatalf("expected LastGrantedMinutes=10 LastChargedMinutes=10, got %+v", hub.TimeBank)
	}
	rAfterCap, _ := svc.store.GetTimeRule(bin.ID, rule.ID)
	bAfterCap, _ := svc.store.GetBin(bin.ID)
	if rAfterCap.BonusMinutes != 1440 {
		t.Fatalf("expected rule bonus clamped to 1440, got %d", rAfterCap.BonusMinutes)
	}
	if bAfterCap.TimeBanks[3].BalanceMinutes != 90 {
		t.Fatalf("expected bank balance 90 (charged only 10m), got %d", bAfterCap.TimeBanks[3].BalanceMinutes)
	}
	if len(bAfterCap.TimeBanks[3].Transactions) == 0 || bAfterCap.TimeBanks[3].Transactions[0].Minutes != -10 {
		t.Fatalf("expected -10m redeem ledger tx, got %+v", bAfterCap.TimeBanks[3].Transactions)
	}

	// 3. Redeem 30m at bonus=1440 (already at cap) -> rejects with 400, 0 granted & 0 charged!
	_, err = svc.RedeemMyBinTimeBank(ctx, kid, TimeBankRedeemInput{Minutes: 30, RuleID: rule.ID})
	assertServiceStatus(t, err, http.StatusBadRequest)
	rAtCap, _ := svc.store.GetTimeRule(bin.ID, rule.ID)
	bAtCap, _ := svc.store.GetBin(bin.ID)
	if rAtCap.BonusMinutes != 1440 || bAtCap.TimeBanks[3].BalanceMinutes != 90 {
		t.Fatalf("cap rejection must not mutate bonus/balance: bonus=%d balance=%d", rAtCap.BonusMinutes, bAtCap.TimeBanks[3].BalanceMinutes)
	}
}

// --- F16: Member Bank Choices Scoped Strictly to Acting Profile ---

func TestF16_MemberBankChoicesScopedToActingProfile(t *testing.T) {
	now := time.Date(2026, 7, 10, 15, 0, 0, 0, time.UTC)
	svc, fake, bin, _ := setupPFService(t, now)
	ctx := context.Background()
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Give Maya (user 4) two profiles: A (primary) and B (secondary child).
	fake.mu.Lock()
	fake.profiles[4] = []siloclient.UserProfile{
		{ID: "p-maya-a", Name: "Maya Adult", IsPrimary: true},
		{ID: "p-maya-b", Name: "Maya Kid", IsPrimary: false, IsChild: true},
	}
	fake.mu.Unlock()

	if _, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, sarah, store.ScreenTimeBankConfig{
		Enabled: true, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 180, RedeemStepMins: 15,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdjustBinTimeBank(ctx, bin.ID, sarah, TimeBankAdjustInput{UserID: 4, Minutes: 60}); err != nil {
		t.Fatal(err)
	}

	// Create Profile A's rule FIRST, Profile B's rule SECOND.
	ruleA, err := svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name: "Profile A Private Rule", Enabled: true, Timezone: "UTC",
		ScopeKind: "profile", TargetUserID: 4, TargetProfileID: "p-maya-a", DailyLimitMinutes: 90,
	})
	if err != nil {
		t.Fatal(err)
	}
	ruleB, err := svc.CreateTimeRule(ctx, bin.ID, sarah, TimeRuleInput{
		Name: "Profile B Kid Rule", Enabled: true, Timezone: "UTC",
		ScopeKind: "profile", TargetUserID: 4, TargetProfileID: "p-maya-b", DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Fetch Member Hub as Profile B -> MUST list ONLY Profile B's rule (never disclosing Profile A's rule!).
	viewerB := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-b", ProfileName: "Maya Kid", ProfilePrimary: false}
	hubB, err := svc.GetMemberHub(ctx, viewerB)
	if err != nil {
		t.Fatalf("GetMemberHub(B): %v", err)
	}
	if hubB.TimeBank == nil || len(hubB.TimeBank.EligibleRules) != 1 {
		t.Fatalf("expected exactly 1 eligible rule for Profile B, got %+v", hubB.TimeBank)
	}
	if hubB.TimeBank.EligibleRules[0].ID != ruleB.ID || hubB.TimeBank.EligibleRules[0].Name != "Profile B Kid Rule" {
		t.Fatalf("expected Profile B's rule %s, got %+v", ruleB.ID, hubB.TimeBank.EligibleRules[0])
	}

	// Redeeming against the first offered rule choice MUST succeed!
	if _, err := svc.RedeemMyBinTimeBank(ctx, viewerB, TimeBankRedeemInput{
		Minutes: 15,
		RuleID:  hubB.TimeBank.EligibleRules[0].ID,
	}); err != nil {
		t.Fatalf("RedeemMyBinTimeBank using first hub choice failed: %v", err)
	}

	// Profile A's hub MUST list ONLY Profile A's rule (never Profile B's!).
	viewerA := Viewer{UserID: 4, UserName: "maya", ProfileID: "p-maya-a", ProfileName: "Maya Adult", ProfilePrimary: true}
	hubA, err := svc.GetMemberHub(ctx, viewerA)
	if err != nil {
		t.Fatalf("GetMemberHub(A): %v", err)
	}
	if hubA.TimeBank == nil || len(hubA.TimeBank.EligibleRules) != 1 || hubA.TimeBank.EligibleRules[0].ID != ruleA.ID {
		t.Fatalf("expected only Profile A's rule %s in Profile A hub, got %+v", ruleA.ID, hubA.TimeBank)
	}
}

// --- F17: Rollover Credits Account for Cross-Midnight Live Sessions & History Failures ---

func TestF17_RolloverAccountsForCrossMidnightLiveSessionsAndHistoryFailures(t *testing.T) {
	// Start at 2026-07-11 00:05 UTC (just past midnight after July 10).
	startNow := time.Date(2026, 7, 11, 0, 5, 0, 0, time.UTC)
	svc, fake, bin, manager, _, _, setNow := setupDevicesBankTestEnv(t, startNow)
	ctx := context.Background()

	if _, err := svc.UpdateBinTimeBankConfig(ctx, bin.ID, manager, store.ScreenTimeBankConfig{
		Enabled: true, RolloverEnabled: true, MaxRolloverPerDayMins: 30, MaxBankBalanceMins: 180, RedeemStepMins: 15,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateTimeRule(ctx, bin.ID, manager, TimeRuleInput{
		Name: "Kid 2h Daily", Enabled: true, Timezone: "UTC",
		ScopeKind: "user", TargetUserID: 3, DailyLimitMinutes: 120,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Kid started watching at 22:00 on July 10 (consuming entire 2h daily allowance)
	//    and is STILL playing at 00:05 on July 11 (not in completed history yet!).
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:       "sess-midnight-full",
			UserID:          "3",
			Username:        "kidacct",
			ProfileID:       "p-kid",
			MediaTitle:      "Midnight Marathon",
			StartedAt:       time.Date(2026, 7, 10, 22, 0, 0, 0, time.UTC).Format(time.RFC3339),
			PositionSeconds: 7500,
		},
	}
	fake.mu.Unlock()

	// Run rollover BEFORE session completes -> MUST NOT grant unearned credit!
	svc.RunWatchdogTick(ctx)
	bankBefore, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range bankBefore.Members {
		if m.UserID == 3 {
			if m.BalanceMinutes != 0 || m.LastRolloverDate != "" {
				t.Fatalf("expected 0 credit and deferred LastRolloverDate while cross-midnight session active, got %+v", m)
			}
		}
	}

	// Complete session at 00:15 UTC -> appears in completed history (22:00..00:15, 135m total -> 120m yesterday).
	fake.mu.Lock()
	fake.sessions = nil
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:     "sess-midnight-full",
			UserID:        "3",
			ProfileID:     "p-kid",
			MediaTitle:    "Midnight Marathon",
			StartedAt:     time.Date(2026, 7, 10, 22, 0, 0, 0, time.UTC).Format(time.RFC3339),
			EndedAt:       time.Date(2026, 7, 11, 0, 15, 0, 0, time.UTC).Format(time.RFC3339),
			PlayedSeconds: floatPtr(8100),
		},
	}
	fake.mu.Unlock()

	setNow(time.Date(2026, 7, 11, 0, 16, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	bankAfter, err := svc.GetBinTimeBank(ctx, bin.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range bankAfter.Members {
		if m.UserID == 3 {
			if m.BalanceMinutes != 0 || m.LastRolloverDate != "2026-07-10" {
				t.Fatalf("expected 0 unearned credit and LastRolloverDate=2026-07-10 after completion, got %+v", m)
			}
		}
	}

	// 2. Partial cross-midnight session: started 23:30 July 11 (only 30m yesterday), still playing at 00:05 July 12.
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:       "sess-midnight-partial",
			UserID:          "3",
			Username:        "kidacct",
			ProfileID:       "p-kid",
			MediaTitle:      "Short Show",
			StartedAt:       time.Date(2026, 7, 11, 23, 30, 0, 0, time.UTC).Format(time.RFC3339),
			PositionSeconds: 2100,
		},
	}
	fake.mu.Unlock()
	setNow(time.Date(2026, 7, 12, 0, 5, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	bMid, _ := svc.store.GetBin(bin.ID)
	if bMid.TimeBanks[3].BalanceMinutes != 0 || bMid.TimeBanks[3].LastRolloverDate != "2026-07-10" {
		t.Fatalf("expected rollover deferred while partial cross-midnight session active, got %+v", bMid.TimeBanks[3])
	}

	// Complete partial session -> credits exact unused rollover (min(120-30, 30)=30m) and advances date!
	fake.mu.Lock()
	fake.sessions = nil
	fake.history = append(fake.history, siloclient.PlaybackHistoryEntry{
		SessionID:     "sess-midnight-partial",
		UserID:        "3",
		ProfileID:     "p-kid",
		MediaTitle:    "Short Show",
		StartedAt:     time.Date(2026, 7, 11, 23, 30, 0, 0, time.UTC).Format(time.RFC3339),
		EndedAt:       time.Date(2026, 7, 12, 0, 10, 0, 0, time.UTC).Format(time.RFC3339),
		PlayedSeconds: floatPtr(2400),
	})
	fake.mu.Unlock()
	setNow(time.Date(2026, 7, 12, 0, 11, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	bDone, _ := svc.store.GetBin(bin.ID)
	if bDone.TimeBanks[3].BalanceMinutes != 30 || bDone.TimeBanks[3].LastRolloverDate != "2026-07-11" {
		t.Fatalf("expected +30m credit and LastRolloverDate=2026-07-11 after completion, got %+v", bDone.TimeBanks[3])
	}

	// 3. History failure on July 13 MUST NOT advance LastRolloverDate!
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/admin/playback-history" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		fake.handler().ServeHTTP(w, r)
	}))
	defer errSrv.Close()
	if err := svc.Configure(Config{SiloBaseURL: errSrv.URL, APIKey: "k", DataDir: svc.cfg.DataDir}); err != nil {
		t.Fatal(err)
	}
	setNow(time.Date(2026, 7, 13, 10, 0, 0, 0, time.UTC))
	svc.RunWatchdogTick(ctx)
	bErr, _ := svc.store.GetBin(bin.ID)
	if bErr.TimeBanks[3].LastRolloverDate != "2026-07-11" || bErr.TimeBanks[3].BalanceMinutes != 30 {
		t.Fatalf("history failure must NOT advance LastRolloverDate or credit time! got %+v", bErr.TimeBanks[3])
	}
}
