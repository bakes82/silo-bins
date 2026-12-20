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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type hhWave1FakeSilo struct {
	mu sync.Mutex

	groups   map[int64]siloclient.AccessGroup
	users    map[int]siloclient.AdminUser
	profiles map[int][]siloclient.UserProfile
	sessions []siloclient.PlaybackSession
	history  []siloclient.PlaybackHistoryEntry
	requests []siloclient.MediaRequest

	failHistory      bool
	truncateHistory  bool
	failSessions     bool
	stoppedSessions  []string
	messagedSessions []string

	listGroupsCalls   atomic.Int64
	listUsersCalls    atomic.Int64
	listSessionsCalls atomic.Int64
	listProfilesCalls atomic.Int64
	listRequestsCalls atomic.Int64
	listHistoryCalls  atomic.Int64
}

func newHHWave1FakeSilo() *hhWave1FakeSilo {
	g10 := "10"
	g20 := "20"
	return &hhWave1FakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Family Household", GroupMaxStreams: 4, GroupMaxTranscodes: 2, StreamPriority: 100, TranscodeAllowed: true},
			20: {ID: "20", Name: "Other Bin", GroupMaxStreams: 2, GroupMaxTranscodes: 1, StreamPriority: 100},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 3, MaxTranscodes: 2}},
			3: {ID: "3", Username: "bob", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
			4: {ID: "4", Username: "outsider", Role: "user", Enabled: true, AccessGroupID: &g20, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {
				{ID: "p-sarah", Name: "Sarah", IsPrimary: true, IsChild: false},
				{ID: "p-maya", Name: "Maya", IsPrimary: false, IsChild: true},
				{ID: "p-child2", Name: "Leo", IsPrimary: false, IsChild: true},
			},
			3: {
				{ID: "p-bob", Name: "Bob", IsPrimary: true, IsChild: false},
			},
			4: {
				{ID: "p-outsider", Name: "Outsider", IsPrimary: true, IsChild: false},
			},
		},
	}
}

func (f *hhWave1FakeSilo) resetCounters() {
	f.listGroupsCalls.Store(0)
	f.listUsersCalls.Store(0)
	f.listSessionsCalls.Store(0)
	f.listProfilesCalls.Store(0)
	f.listRequestsCalls.Store(0)
	f.listHistoryCalls.Store(0)
}

func (f *hhWave1FakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-hh1"`)
		w.WriteHeader(status)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}

	switch {
	case m == http.MethodGet && p == "/api/v2/admin/access-groups":
		f.listGroupsCalls.Add(1)
		f.mu.Lock()
		items := make([]siloclient.AccessGroup, 0, len(f.groups))
		for _, g := range f.groups {
			items = append(items, g)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && p == "/api/v2/admin/users":
		f.listUsersCalls.Add(1)
		f.mu.Lock()
		items := make([]siloclient.AdminUser, 0, len(f.users))
		for _, u := range f.users {
			items = append(items, u)
		}
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/profiles"):
		f.listProfilesCalls.Add(1)
		rawID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/profiles")
		uid, _ := strconv.Atoi(rawID)
		f.mu.Lock()
		items := append([]siloclient.UserProfile(nil), f.profiles[uid]...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return

	case m == http.MethodGet && (p == "/api/v2/admin/sessions" || p == "/api/v2/sessions"):
		f.listSessionsCalls.Add(1)
		f.mu.Lock()
		fail := f.failSessions
		items := append([]siloclient.PlaybackSession(nil), f.sessions...)
		f.mu.Unlock()
		if fail {
			writeJSON(http.StatusServiceUnavailable, map[string]any{"detail": "sessions temporarily unavailable"})
			return
		}
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
		sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
		f.mu.Lock()
		f.stoppedSessions = append(f.stoppedSessions, sid)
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

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
		sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/message")
		f.mu.Lock()
		f.messagedSessions = append(f.messagedSessions, sid)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"ok": true})
		return

	case m == http.MethodGet && p == "/api/v2/admin/playback-history":
		f.listHistoryCalls.Add(1)
		f.mu.Lock()
		fail := f.failHistory
		trunc := f.truncateHistory
		all := append([]siloclient.PlaybackHistoryEntry(nil), f.history...)
		f.mu.Unlock()
		if fail {
			writeJSON(http.StatusInternalServerError, map[string]any{"detail": "history store offline"})
			return
		}
		uidQ, _ := strconv.Atoi(r.URL.Query().Get("user_id"))
		pidQ := strings.TrimSpace(r.URL.Query().Get("profile_id"))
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
		if trunc {
			// Return has_more=true with empty next_cursor so client flags ErrPaginationCursorLoop -> degraded!
			writeJSON(http.StatusOK, map[string]any{
				"items": filtered,
				"page":  map[string]any{"has_more": true, "next_cursor": ""},
			})
			return
		}
		writeJSON(http.StatusOK, map[string]any{"items": filtered, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && p == "/api/v2/admin/requests":
		f.listRequestsCalls.Add(1)
		f.mu.Lock()
		items := append([]siloclient.MediaRequest(nil), f.requests...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && p == "/api/v2/admin/invitations":
		writeJSON(http.StatusOK, map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.Contains(p, "/home-layout"):
		writeJSON(http.StatusOK, map[string]any{"sections": []any{}})
		return

	case m == http.MethodGet && strings.Contains(p, "/catalog"):
		writeJSON(http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	writeJSON(http.StatusOK, map[string]any{})
}

func setupHHWave1Service(t *testing.T, fake *hhWave1FakeSilo, fixedNow time.Time) (*Service, store.Bin, string) {
	t.Helper()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)

	dataDir := t.TempDir()
	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "test-key",
		DataDir:     dataDir,
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	t.Cleanup(func() { svc.Close() })
	svc.setClock(func() time.Time { return fixedNow })

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Family Household",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            10,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowSharedCollections: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	return svc, bin, dataDir
}

// ============================================================================
// HH-07: Table-Driven EffectivePolicyStatus, Precedence, DST & Consistency
// ============================================================================

func TestHH07_EvaluateEffectivePolicyTableAndPrecedence(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	// Wednesday 2026-06-10 15:00 EDT (in allowed 07:00-20:30 window)
	wedAfternoon := time.Date(2026, 6, 10, 15, 0, 0, 0, nyLoc)
	// Wednesday 2026-06-10 21:00 EDT (outside 07:00-20:30 -> bedtime until 7:00 AM Thu)
	wedBedtime := time.Date(2026, 6, 10, 21, 0, 0, 0, nyLoc)
	// Saturday 2026-06-13 15:00 EDT (weekend)
	satAfternoon := time.Date(2026, 6, 13, 15, 0, 0, 0, nyLoc)

	allDays := []int{0, 1, 2, 3, 4, 5, 6}
	daytimeWindow := []store.ScheduleWindow{{Days: allDays, StartTime: "07:00", EndTime: "20:30"}}

	baseBin := store.Bin{ID: "bin_hh", Name: "Family"}
	baseParent := siloclient.AccessGroup{ID: "10", Name: "Family", GroupMaxStreams: 4}
	enabledUser := siloclient.AdminUser{
		ID: "2", Username: "sarah", Role: "user", Enabled: true,
		EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 3},
	}
	disabledUser := enabledUser
	disabledUser.Enabled = false

	makeRuleEval := func(id string, now time.Time, opts func(*ruleEval)) ruleEval {
		localNow := now.In(nyLoc)
		todayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, nyLoc)
		daysSinceMon := (int(localNow.Weekday()) + 6) % 7
		weekStart := todayStart.AddDate(0, 0, -daysSinceMon)
		ev := ruleEval{
			rule: store.TimeRule{
				ID:             id,
				Name:           "Rule " + id,
				Enabled:        true,
				Timezone:       "America/New_York",
				ScopeKind:      "profile",
				AllowedWindows: daytimeWindow,
			},
			todayStr:           localNow.Format("2006-01-02"),
			todayStart:         todayStart,
			weekStart:          weekStart,
			isWeekend:          localNow.Weekday() == time.Saturday || localNow.Weekday() == time.Sunday,
			sched:              evaluateSchedule(daytimeWindow, "America/New_York", now),
			dailyRemainingSec:  -1,
			weeklyRemainingSec: -1,
		}
		if opts != nil {
			opts(&ev)
		}
		return ev
	}

	freezeUntil := wedAfternoon.Add(45 * time.Minute)
	binWithFreeze := baseBin
	binWithFreeze.PersonFreezes = map[string]store.PersonFreeze{
		"profile:p-maya": {UserID: 2, Until: freezeUntil, Reason: "Dinner time"},
	}

	tests := []struct {
		name               string
		in                 EffectivePolicyInput
		wantStatus         string
		wantReason         string
		wantRemaining      *int // nil means expect nil
		wantExtraTimeHelps bool
		wantNextAction     string
		wantTransition     bool
		wantHeadlineSubstr string
		wantCaveatSubstr   string
	}{
		{
			name: "account_disabled wins over freeze and bedtime",
			in: EffectivePolicyInput{
				Bin: binWithFreeze, ParentGroup: baseParent, Member: disabledUser, ProfileID: "p-maya",
				ApplicableRules:   []ruleEval{makeRuleEval("r1", wedBedtime, nil)},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedBedtime,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonAccountDisabled,
			wantRemaining:      nil,
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionNone,
			wantHeadlineSubstr: "disabled",
		},
		{
			name: "profile-scoped freeze wins over bedtime and daily limit",
			in: EffectivePolicyInput{
				Bin: binWithFreeze, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedAfternoon, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 0
					e.rawDailyExceeded = true
					e.dailyExceeded = true
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonFrozen,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionEndPause,
			wantTransition:     true,
			wantHeadlineSubstr: "Paused until",
		},
		{
			name: "bedtime wins over exhausted daily limit and sets extra_time_helps=false with caveat",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedBedtime, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 0
					e.rawDailyExceeded = true
					e.dailyExceeded = true
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedBedtime,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonBedtime,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionNone,
			wantTransition:     true,
			wantHeadlineSubstr: "Gate Closed until 7:00 AM",
			wantCaveatSubstr:   "Gate Hours until 7:00 AM",
		},
		{
			name: "daily_limit reached while in allowed window offers ask_extra_time",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedAfternoon, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 0
					e.rawDailyExceeded = true
					e.dailyExceeded = true
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonDailyLimit,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: true,
			wantNextAction:     PolicyNextActionAskExtraTime,
			wantTransition:     true,
			wantHeadlineSubstr: "Daily allowance used",
		},
		{
			name: "weekend_limit reached on Saturday reports weekend_limit",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", satAfternoon, func(e *ruleEval) {
					e.rule.WeekendLimitMinutes = 90
					e.hasDailyCap = true
					e.effectiveDailyLimit = 90
					e.dailyRemainingSec = 0
					e.rawDailyExceeded = true
					e.dailyExceeded = true
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: satAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonWeekendLimit,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: true,
			wantNextAction:     PolicyNextActionAskExtraTime,
			wantTransition:     true,
			wantHeadlineSubstr: "Weekend allowance used",
		},
		{
			name: "weekly_limit reached reports weekly_limit",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedAfternoon, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 25 * 60
					e.hasWeeklyCap = true
					e.effectiveWeeklyLimit = 180
					e.weeklyRemainingSec = 0
					e.rawWeeklyExceeded = true
					e.weeklyExceeded = true
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonWeeklyLimit,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: true,
			wantNextAction:     PolicyNextActionAskExtraTime,
			wantTransition:     true,
			wantHeadlineSubstr: "Weekly allowance used",
		},
		{
			name: "daily_limit AND pool_full disables extra_time_helps with pool caveat",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedAfternoon, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 0
					e.rawDailyExceeded = true
					e.dailyExceeded = true
				})},
				PoolActiveStreams: 4, PersonActiveSessions: 0,
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonDailyLimit,
			wantRemaining:      policyIntPtr(0),
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionViewMyDevices,
			wantTransition:     true,
			wantCaveatSubstr:   "streams are currently in use",
		},
		{
			name: "history_degraded NEVER reports 0m remaining even under fail_closed",
			in: EffectivePolicyInput{
				Bin:         store.Bin{ID: "bin_hh", HistoryFailurePolicy: store.HistoryFailurePolicyFailClosed},
				ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{makeRuleEval("r1", wedAfternoon, func(e *ruleEval) {
					e.hasDailyCap = true
					e.effectiveDailyLimit = 60
					e.dailyRemainingSec = 0 // fail_closed forced 0
					e.dailyExceeded = true  // fail_closed forced exceeded
					e.rawDailyExceeded = false
					e.historyDegraded = true
					e.historyError = "silo pagination truncated"
				})},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusDegraded,
			wantReason:         PolicyReasonHistoryDegraded,
			wantRemaining:      nil,
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionRetry,
			wantHeadlineSubstr: "couldn't check your allowance",
		},
		{
			name: "pool_full parent ceiling omits next_transition_at and links to my devices",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				PoolActiveStreams: 4, PersonActiveSessions: 0,
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusBlocked,
			wantReason:         PolicyReasonPoolFull,
			wantRemaining:      nil,
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionViewMyDevices,
			wantTransition:     false,
			wantHeadlineSubstr: "All Bin streams are currently in use",
		},
		{
			name: "allowed with overlapping rules picks minimum remaining minutes",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-maya",
				ApplicableRules: []ruleEval{
					makeRuleEval("r-daily", wedAfternoon, func(e *ruleEval) {
						e.hasDailyCap = true
						e.effectiveDailyLimit = 60
						e.dailyRemainingSec = 32 * 60
					}),
					makeRuleEval("r-weekly", wedAfternoon, func(e *ruleEval) {
						e.hasWeeklyCap = true
						e.effectiveWeeklyLimit = 180
						e.weeklyRemainingSec = 18 * 60
					}),
				},
				SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusAllowed,
			wantReason:         PolicyReasonAllowed,
			wantRemaining:      policyIntPtr(18),
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionNone,
			wantTransition:     true,
			wantHeadlineSubstr: "18m left",
		},
		{
			name: "allowed with no rules says No time limits",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-sarah",
				SessionsAvailable: true, Freshness: PolicyFreshnessCached, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusAllowed,
			wantReason:         PolicyReasonAllowed,
			wantRemaining:      nil,
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionNone,
			wantHeadlineSubstr: "No time limits",
		},
		{
			name: "unknown availability when sessions fail with a stream cap",
			in: EffectivePolicyInput{
				Bin: baseBin, ParentGroup: baseParent, Member: enabledUser, ProfileID: "p-sarah",
				SessionsAvailable: false, Freshness: PolicyFreshnessDegraded, Now: wedAfternoon,
			},
			wantStatus:         PolicyStatusDegraded,
			wantReason:         PolicyReasonUnknown,
			wantRemaining:      nil,
			wantExtraTimeHelps: false,
			wantNextAction:     PolicyNextActionRetry,
			wantHeadlineSubstr: "couldn't check screen availability",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateEffectivePolicyForPerson(tc.in)
			if got.Version != EffectivePolicyVersion {
				t.Fatalf("Version = %d, want %d", got.Version, EffectivePolicyVersion)
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q (full=%+v)", got.Status, tc.wantStatus, got)
			}
			if got.ReasonCode != tc.wantReason {
				t.Fatalf("ReasonCode = %q, want %q (full=%+v)", got.ReasonCode, tc.wantReason, got)
			}
			if tc.wantRemaining == nil {
				if got.RemainingMinutes != nil {
					t.Fatalf("RemainingMinutes = %d, want nil", *got.RemainingMinutes)
				}
			} else {
				if got.RemainingMinutes == nil || *got.RemainingMinutes != *tc.wantRemaining {
					t.Fatalf("RemainingMinutes = %v, want %d", got.RemainingMinutes, *tc.wantRemaining)
				}
			}
			if got.ExtraTimeHelps != tc.wantExtraTimeHelps {
				t.Fatalf("ExtraTimeHelps = %v, want %v", got.ExtraTimeHelps, tc.wantExtraTimeHelps)
			}
			if got.NextAction != tc.wantNextAction {
				t.Fatalf("NextAction = %q, want %q", got.NextAction, tc.wantNextAction)
			}
			if tc.wantTransition && got.NextTransitionAt == nil {
				t.Fatalf("expected non-nil NextTransitionAt, got nil (full=%+v)", got)
			}
			if !tc.wantTransition && got.NextTransitionAt != nil {
				t.Fatalf("expected nil NextTransitionAt, got %v", got.NextTransitionAt)
			}
			if tc.wantHeadlineSubstr != "" && !strings.Contains(strings.ToLower(got.Headline), strings.ToLower(tc.wantHeadlineSubstr)) {
				t.Fatalf("Headline = %q, want substring %q", got.Headline, tc.wantHeadlineSubstr)
			}
			if tc.wantCaveatSubstr != "" && !strings.Contains(strings.ToLower(got.ExtraTimeCaveat), strings.ToLower(tc.wantCaveatSubstr)) {
				t.Fatalf("ExtraTimeCaveat = %q, want substring %q", got.ExtraTimeCaveat, tc.wantCaveatSubstr)
			}
			if !strings.HasPrefix(got.CorrelationID, "pol_") || len(got.CorrelationID) < 10 {
				t.Fatalf("unexpected CorrelationID: %q", got.CorrelationID)
			}
		})
	}
}

func TestHH07_DSTTransitionsAndMidnightRollover(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	windows := []store.ScheduleWindow{{
		Days:      []int{0, 1, 2, 3, 4, 5, 6},
		StartTime: "07:00",
		EndTime:   "20:30",
	}}
	user := siloclient.AdminUser{ID: "2", Username: "sarah", Role: "user", Enabled: true}
	parent := siloclient.AccessGroup{ID: "10", Name: "Family", GroupMaxStreams: 4}
	bin := store.Bin{ID: "bin_dst", Name: "Family"}

	// Spring-forward: 2026-03-08 01:30 EST -> 07:00 AM EDT (only 4.5 hours later!)
	springNow := time.Date(2026, 3, 8, 1, 30, 0, 0, nyLoc)
	springSched := evaluateSchedule(windows, "America/New_York", springNow)
	gotSpring := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin: bin, ParentGroup: parent, Member: user, ProfileID: "p-maya",
		ApplicableRules: []ruleEval{{
			rule:               store.TimeRule{ID: "r-dst", Enabled: true, Timezone: "America/New_York", ScopeKind: "profile", AllowedWindows: windows},
			sched:              springSched,
			dailyRemainingSec:  -1,
			weeklyRemainingSec: -1,
		}},
		SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: springNow,
	})
	if gotSpring.ReasonCode != PolicyReasonBedtime || gotSpring.NextTransitionAt == nil {
		t.Fatalf("spring-forward expected bedtime with NextTransitionAt, got %+v", gotSpring)
	}
	wantSpringOpen := time.Date(2026, 3, 8, 7, 0, 0, 0, nyLoc)
	if !gotSpring.NextTransitionAt.Equal(wantSpringOpen) {
		t.Fatalf("spring NextTransitionAt = %v, want %v", gotSpring.NextTransitionAt, wantSpringOpen)
	}
	if !strings.Contains(gotSpring.NextTransitionLabel, "7:00 AM EDT") {
		t.Fatalf("spring NextTransitionLabel = %q, want 7:00 AM EDT", gotSpring.NextTransitionLabel)
	}

	// Fall-back: 2026-11-01 00:30 EDT -> 07:00 AM EST (7.5 hours later!)
	fallNow := time.Date(2026, 11, 1, 0, 30, 0, 0, nyLoc)
	fallSched := evaluateSchedule(windows, "America/New_York", fallNow)
	gotFall := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin: bin, ParentGroup: parent, Member: user, ProfileID: "p-maya",
		ApplicableRules: []ruleEval{{
			rule:               store.TimeRule{ID: "r-dst", Enabled: true, Timezone: "America/New_York", ScopeKind: "profile", AllowedWindows: windows},
			sched:              fallSched,
			dailyRemainingSec:  -1,
			weeklyRemainingSec: -1,
		}},
		SessionsAvailable: true, Freshness: PolicyFreshnessLive, Now: fallNow,
	})
	wantFallOpen := time.Date(2026, 11, 1, 7, 0, 0, 0, nyLoc)
	if gotFall.NextTransitionAt == nil || !gotFall.NextTransitionAt.Equal(wantFallOpen) {
		t.Fatalf("fall-back NextTransitionAt = %v, want %v", gotFall.NextTransitionAt, wantFallOpen)
	}
	if !strings.Contains(gotFall.NextTransitionLabel, "7:00 AM EST") {
		t.Fatalf("fall-back NextTransitionLabel = %q, want 7:00 AM EST", gotFall.NextTransitionLabel)
	}
}

func hhFloatPtr(v float64) *float64 {
	return &v
}

func TestHH07_ConsistencyBetweenHouseholdSummaryAndMemberHub(t *testing.T) {
	nyLoc, _ := time.LoadLocation("America/New_York")
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, nyLoc)
	fake := newHHWave1FakeSilo()
	// Maya watched 42 minutes today -> 18 minutes left out of 60m.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:       "hist-1",
			UserID:          "2",
			ProfileID:       "p-maya",
			ProfileName:     "Maya",
			MediaTitle:      "Bluey",
			StartedAt:       fixedNow.Add(-50 * time.Minute).UTC().Format(time.RFC3339),
			EndedAt:         fixedNow.Add(-8 * time.Minute).UTC().Format(time.RFC3339),
			DurationSeconds: hhFloatPtr(42 * 60),
		},
	}

	svc, bin, _ := setupHHWave1Service(t, fake, fixedNow)
	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	bobHelper := Viewer{UserID: 3, UserName: "bob", ProfileID: "p-bob", ProfilePrimary: true}
	mayaChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-maya", ProfileName: "Maya", ProfilePrimary: false}

	_, err := svc.CreateTimeRule(context.Background(), bin.ID, sarahMgr, TimeRuleInput{
		Name:              "Maya Daily",
		Enabled:           true,
		Timezone:          "America/New_York",
		ScopeKind:         "profile",
		TargetUserID:      2,
		TargetProfileID:   "p-maya",
		DailyLimitMinutes: 60,
		AllowedWindows: []store.ScheduleWindow{{
			Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:30",
		}},
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	mgrSummary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetHouseholdSummary(manager): %v", err)
	}
	helperSummary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, bobHelper)
	if err != nil {
		t.Fatalf("GetHouseholdSummary(helper): %v", err)
	}
	childHub, err := svc.GetMemberHub(context.Background(), mayaChild)
	if err != nil {
		t.Fatalf("GetMemberHub(child): %v", err)
	}

	findMaya := func(s HouseholdSummary) *EffectivePolicyStatus {
		for _, p := range s.People {
			if p.ProfileID == "p-maya" {
				return p.EffectivePolicy
			}
		}
		return nil
	}
	mgrPol := findMaya(mgrSummary)
	helperPol := findMaya(helperSummary)
	childPol := childHub.EffectivePolicy
	if mgrPol == nil || helperPol == nil || childPol == nil {
		t.Fatalf("missing effective_policy: mgr=%v helper=%v child=%v", mgrPol, helperPol, childPol)
	}

	compare := func(label string, a, b *EffectivePolicyStatus) {
		if a.Version != b.Version ||
			a.Status != b.Status ||
			a.ReasonCode != b.ReasonCode ||
			a.Headline != b.Headline ||
			a.Detail != b.Detail ||
			a.Timezone != b.Timezone ||
			a.ExtraTimeHelps != b.ExtraTimeHelps ||
			a.ExtraTimeCaveat != b.ExtraTimeCaveat ||
			a.NextAction != b.NextAction ||
			a.CorrelationID != b.CorrelationID ||
			(a.RemainingMinutes == nil) != (b.RemainingMinutes == nil) ||
			(a.RemainingMinutes != nil && *a.RemainingMinutes != *b.RemainingMinutes) {
			t.Fatalf("%s policy mismatch:\n  a=%+v\n  b=%+v", label, a, b)
		}
	}
	compare("manager vs child", mgrPol, childPol)
	compare("helper vs child", helperPol, childPol)
	if mgrPol.ReasonCode != PolicyReasonAllowed || mgrPol.RemainingMinutes == nil || *mgrPol.RemainingMinutes != 18 {
		t.Fatalf("expected allowed with 18m left, got %+v", mgrPol)
	}
}

// ============================================================================
// HH-01: Shared-Account Profile Isolation, Idempotency, Auth & Scaling
// ============================================================================

func TestHH01_SharedAccountProfileIsolationAndWatchdog(t *testing.T) {
	nyLoc, _ := time.LoadLocation("America/New_York")
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, nyLoc)
	fake := newHHWave1FakeSilo()
	// Shared Family Kids rule hits 60m used today. Both Maya & Leo have live streams.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID:       "hist-kids",
			UserID:          "2",
			ProfileID:       "p-maya",
			ProfileName:     "Maya",
			MediaTitle:      "Bluey",
			StartedAt:       fixedNow.Add(-70 * time.Minute).UTC().Format(time.RFC3339),
			EndedAt:         fixedNow.Add(-10 * time.Minute).UTC().Format(time.RFC3339),
			DurationSeconds: hhFloatPtr(60 * 60),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-maya", UserID: "2", Username: "sarah", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Bluey", ClientName: "iPad", StartedAt: fixedNow.Add(-1 * time.Minute).UTC().Format(time.RFC3339),
			Controllable: true,
		},
		{
			SessionID: "sess-leo", UserID: "2", Username: "sarah", ProfileID: "p-child2", ProfileName: "Leo",
			MediaTitle: "Cars", ClientName: "Apple TV", StartedAt: fixedNow.Add(-1 * time.Minute).UTC().Format(time.RFC3339),
			Controllable: true,
		},
	}

	svc, bin, _ := setupHHWave1Service(t, fake, fixedNow)
	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	bobHelper := Viewer{UserID: 3, UserName: "bob", ProfileID: "p-bob", ProfilePrimary: true}

	// Shared rule covering entire Bin (both children on Sarah's shared account).
	rule, err := svc.CreateTimeRule(context.Background(), bin.ID, sarahMgr, TimeRuleInput{
		Name:              "Family Kids",
		Enabled:           true,
		Timezone:          "America/New_York",
		ScopeKind:         "bin",
		DailyLimitMinutes: 60,
		AllowedWindows: []store.ScheduleWindow{{
			Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:30",
		}},
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	// 1. Helper grants +15m ONLY to Maya (Child 1) with an operation_id.
	res1, err := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-maya",
		Action:      "add_time",
		Minutes:     15,
		OperationID: "op-maya-15m",
	})
	if err != nil {
		t.Fatalf("quick add_time Maya: %v", err)
	}
	if res1.Deduplicated {
		t.Fatalf("first tap should not be deduplicated")
	}
	if res1.Person.TodayBonusMinutes != 15 {
		t.Fatalf("Maya TodayBonusMinutes = %d, want 15", res1.Person.TodayBonusMinutes)
	}
	if res1.Person.EffectivePolicy == nil || res1.Person.EffectivePolicy.ReasonCode != PolicyReasonAllowed {
		t.Fatalf("Maya should be allowed after +15m, got %+v", res1.Person.EffectivePolicy)
	}

	// 2. Duplicate tap with the SAME operation_id MUST be idempotent (bonus stays 15, NOT 30!).
	resDup, err := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-maya",
		Action:      "add_time",
		Minutes:     15,
		OperationID: "op-maya-15m",
	})
	if err != nil {
		t.Fatalf("duplicate quick add_time: %v", err)
	}
	if !resDup.Deduplicated {
		t.Fatalf("duplicate operation_id expected Deduplicated=true")
	}
	if resDup.Person.TodayBonusMinutes != 15 {
		t.Fatalf("duplicate tap double-granted! TodayBonusMinutes = %d, want 15", resDup.Person.TodayBonusMinutes)
	}

	// 3. Verify Child 2 (Leo) is COMPLETELY UNAFFECTED and shared rule bonus is still 0!
	summary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetHouseholdSummary: %v", err)
	}
	var mayaCard, leoCard *HouseholdPersonCard
	for i := range summary.People {
		switch summary.People[i].ProfileID {
		case "p-maya":
			mayaCard = &summary.People[i]
		case "p-child2":
			leoCard = &summary.People[i]
		}
	}
	if mayaCard == nil || leoCard == nil {
		t.Fatalf("expected both Maya and Leo cards, got %+v", summary.People)
	}
	if !mayaCard.SharedAccount || !leoCard.SharedAccount {
		t.Fatalf("expected SharedAccount=true on both profiles of Sarah's login")
	}
	if leoCard.TodayBonusMinutes != 0 {
		t.Fatalf("Leo should have 0 bonus minutes, got %d", leoCard.TodayBonusMinutes)
	}
	if leoCard.EffectivePolicy == nil || leoCard.EffectivePolicy.ReasonCode != PolicyReasonDailyLimit {
		t.Fatalf("Leo should still be blocked by daily_limit, got %+v", leoCard.EffectivePolicy)
	}
	storedRule, err := svc.store.GetTimeRule(bin.ID, rule.ID)
	if err != nil || storedRule.BonusMinutes != 0 {
		t.Fatalf("shared Family Kids rule should NOT be mutated (bonus=%d, err=%v)", storedRule.BonusMinutes, err)
	}

	// 4. Watchdog enforcement: MUST stop ONLY Leo's session, NEVER Maya's!
	enforceRes, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatalf("EnforceTimeControls: %v", err)
	}
	if enforceRes.SessionsStopped != 1 {
		t.Fatalf("expected exactly 1 stopped session (Leo), got %d (stopped=%v)", enforceRes.SessionsStopped, fake.stoppedSessions)
	}
	if len(fake.stoppedSessions) != 1 || fake.stoppedSessions[0] != "sess-leo" {
		t.Fatalf("expected only sess-leo stopped, got %v", fake.stoppedSessions)
	}

	// 5. Re-add Leo's session and give Leo +15m too, then PAUSE Maya ONLY:
	//    Pause on Maya MUST terminate ONLY sess-maya and leave sess-leo untouched!
	fake.mu.Lock()
	fake.stoppedSessions = nil
	fake.sessions = append(fake.sessions, siloclient.PlaybackSession{
		SessionID: "sess-leo-2", UserID: "2", Username: "sarah", ProfileID: "p-child2", ProfileName: "Leo",
		MediaTitle: "Cars 2", ClientName: "Apple TV", StartedAt: fixedNow.UTC().Format(time.RFC3339),
		Controllable: true,
	})
	fake.mu.Unlock()

	pauseRes, err := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-maya",
		Action:      "pause",
		Minutes:     30,
		Note:        "Dinner",
		OperationID: "op-pause-maya",
	})
	if err != nil {
		t.Fatalf("quick pause Maya: %v", err)
	}
	if pauseRes.Person.ActiveFreeze == nil || pauseRes.Person.ActiveFreeze.Scope != "person" {
		t.Fatalf("expected active person freeze on Maya, got %+v", pauseRes.Person.ActiveFreeze)
	}
	if pauseRes.Person.EffectivePolicy == nil || pauseRes.Person.EffectivePolicy.ReasonCode != PolicyReasonFrozen {
		t.Fatalf("expected Maya policy frozen, got %+v", pauseRes.Person.EffectivePolicy)
	}
	fake.mu.Lock()
	stoppedAfterPause := append([]string(nil), fake.stoppedSessions...)
	fake.mu.Unlock()
	if len(stoppedAfterPause) != 1 || stoppedAfterPause[0] != "sess-maya" {
		t.Fatalf("expected ONLY sess-maya terminated on Maya pause, got %v", stoppedAfterPause)
	}

	// Verify Leo is NOT frozen!
	summaryAfterPause, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetHouseholdSummary after pause: %v", err)
	}
	for _, p := range summaryAfterPause.People {
		if p.ProfileID == "p-child2" && p.ActiveFreeze != nil {
			t.Fatalf("Leo should NOT be frozen when Maya is paused: %+v", p.ActiveFreeze)
		}
	}

	// 6. Unpause Maya restores Maya cleanly.
	unpauseRes, err := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-maya",
		Action:      "unpause",
		OperationID: "op-unpause-maya",
	})
	if err != nil {
		t.Fatalf("quick unpause Maya: %v", err)
	}
	if unpauseRes.Person.ActiveFreeze != nil || unpauseRes.Person.EffectivePolicy.ReasonCode != PolicyReasonAllowed {
		t.Fatalf("expected Maya resumed & allowed, got freeze=%+v policy=%+v", unpauseRes.Person.ActiveFreeze, unpauseRes.Person.EffectivePolicy)
	}

	// 7. Granting +15m during bedtime stores bonus AND returns explicit bedtime caveat!
	svc.setClock(func() time.Time { return time.Date(2026, 6, 10, 21, 0, 0, 0, nyLoc) })
	bedRes, err := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID:      2,
		ProfileID:   "p-maya",
		Action:      "add_time",
		Minutes:     15,
		OperationID: "op-bedtime-bonus",
	})
	if err != nil {
		t.Fatalf("quick add_time during bedtime: %v", err)
	}
	if bedRes.Person.EffectivePolicy.ReasonCode != PolicyReasonBedtime || bedRes.Person.EffectivePolicy.ExtraTimeHelps {
		t.Fatalf("expected bedtime with ExtraTimeHelps=false, got %+v", bedRes.Person.EffectivePolicy)
	}
	if !strings.Contains(strings.ToLower(bedRes.Caveat), "gate hours") {
		t.Fatalf("expected explicit Gate Hours caveat, got %q", bedRes.Caveat)
	}
}

func TestHH01_AuthorizationSecondaryProfileProtectedManagerAndCrossBin(t *testing.T) {
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, time.UTC)
	fake := newHHWave1FakeSilo()
	svc, bin, _ := setupHHWave1Service(t, fake, fixedNow)

	bobHelper := Viewer{UserID: 3, UserName: "bob", ProfileID: "p-bob", ProfilePrimary: true}
	sarahSecondary := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-maya", ProfilePrimary: false}
	outsider := Viewer{UserID: 4, UserName: "outsider", ProfileID: "p-outsider", ProfilePrimary: true}

	// 1. Secondary-profile Manager sees ReadOnly=true on summary and gets 403 on quick action.
	secSummary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahSecondary)
	if err != nil {
		t.Fatalf("GetHouseholdSummary(secondary): %v", err)
	}
	if !secSummary.ReadOnly || secSummary.Capabilities.CanOperateDaily {
		t.Fatalf("secondary profile must be ReadOnly with CanOperateDaily=false, got %+v", secSummary.Capabilities)
	}
	_, err = svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, sarahSecondary, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-maya", Action: "add_time", Minutes: 15,
	})
	var svcErr *Error
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("secondary profile quick action expected 403, got %v", err)
	}

	// 2. Helper CANNOT pause protected Full Manager Sarah's primary profile or account!
	_, err = svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-sarah", Action: "pause", Minutes: 30,
	})
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("helper pausing protected manager primary profile expected 403, got %v", err)
	}
	_, err = svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID: 2, Action: "pause", Minutes: 30,
	})
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("helper pausing protected manager user-wide expected 403, got %v", err)
	}

	// 3. Helper still CANNOT delete members or create/edit Time Rules (structural permissions unchanged).
	if err := svc.DeleteMember(context.Background(), bin.ID, 2, bobHelper); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("helper DeleteMember expected 403, got %v", err)
	}

	// 4. Cross-Bin target user_id (user 4 in group 20) MUST be rejected!
	_, err = svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID: 4, ProfileID: "p-outsider", Action: "pause", Minutes: 30,
	})
	if err == nil {
		t.Fatalf("expected error for cross-Bin user_id=4")
	}

	// 5. Mismatched profile_id belonging to another user MUST be rejected!
	_, err = svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
		UserID: 3, ProfileID: "p-maya", Action: "add_time", Minutes: 15,
	})
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusBadRequest {
		t.Fatalf("mismatched profile_id expected 400, got %v", err)
	}

	// 6. Outsider cannot read household summary (403).
	if _, err := svc.GetHouseholdSummary(context.Background(), bin.ID, outsider); !errors.As(err, &svcErr) || svcErr.Status != http.StatusForbidden {
		t.Fatalf("outsider GetHouseholdSummary expected 403, got %v", err)
	}
}

func TestHH01_ScalingAndZeroDiskWritesOnRead(t *testing.T) {
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, time.UTC)
	runScaleCase := func(profilesPerAccount int) (peopleCount int, profileCalls, sessionCalls, histCalls int64, diskModified bool) {
		fake := newHHWave1FakeSilo()
		g10 := "10"
		fake.users = map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
		}
		fake.profiles = map[int][]siloclient.UserProfile{}
		// 5 accounts in the Bin, each with `profilesPerAccount` profiles (5 vs 50 total profiles).
		for u := 2; u <= 6; u++ {
			fake.users[u] = siloclient.AdminUser{
				ID: strconv.Itoa(u), Username: fmt.Sprintf("member%d", u), Role: "user", Enabled: true, AccessGroupID: &g10,
				EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1},
			}
			profs := make([]siloclient.UserProfile, 0, profilesPerAccount)
			for p := 0; p < profilesPerAccount; p++ {
				profs = append(profs, siloclient.UserProfile{
					ID:        fmt.Sprintf("p-%d-%d", u, p),
					Name:      fmt.Sprintf("Member%d-P%d", u, p),
					IsPrimary: p == 0,
					IsChild:   p > 0,
				})
			}
			fake.profiles[u] = profs
		}

		svc, bin, dataDir := setupHHWave1Service(t, fake, fixedNow)
		mgr := Viewer{UserID: 2, UserName: "member2", ProfileID: "p-2-0", ProfilePrimary: true}
		// Add a shared Bin daily rule so history loading is exercised too.
		_, err := svc.CreateTimeRule(context.Background(), bin.ID, mgr, TimeRuleInput{
			Name: "Shared Kids", Enabled: true, Timezone: "UTC", ScopeKind: "bin", DailyLimitMinutes: 90,
		})
		if err != nil {
			t.Fatalf("CreateTimeRule: %v", err)
		}

		statePath := filepath.Join(dataDir, "bins.json")
		beforeInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat bins.json before: %v", err)
		}
		beforeBytes, _ := os.ReadFile(statePath)

		svc.invalidateReadCache()
		fake.resetCounters()

		summary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, mgr)
		if err != nil {
			t.Fatalf("GetHouseholdSummary(%d profiles/acct): %v", profilesPerAccount, err)
		}
		afterInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat bins.json after: %v", err)
		}
		afterBytes, _ := os.ReadFile(statePath)
		modified := !beforeInfo.ModTime().Equal(afterInfo.ModTime()) || string(beforeBytes) != string(afterBytes)

		// Second immediate call within TTL must hit coalesced cache (0 additional user/group/session/profile calls!).
		pCalls1 := fake.listProfilesCalls.Load()
		sCalls1 := fake.listSessionsCalls.Load()
		hCalls1 := fake.listHistoryCalls.Load()

		if _, err := svc.GetHouseholdSummary(context.Background(), bin.ID, mgr); err != nil {
			t.Fatalf("second GetHouseholdSummary: %v", err)
		}
		if fake.listProfilesCalls.Load() != pCalls1 {
			t.Fatalf("expected 0 profile calls on cached second read, got +%d", fake.listProfilesCalls.Load()-pCalls1)
		}
		if fake.listSessionsCalls.Load() != sCalls1 {
			t.Fatalf("expected 0 session calls on cached second read, got +%d", fake.listSessionsCalls.Load()-sCalls1)
		}

		return len(summary.People), pCalls1, sCalls1, hCalls1, modified
	}

	people5, prof5, sess5, hist5, mod5 := runScaleCase(1)   // 5 profiles
	people50, prof50, sess50, hist50, mod50 := runScaleCase(10) // 50 profiles

	if people5 != 5 || people50 != 50 {
		t.Fatalf("expected 5 and 50 people cards, got %d and %d", people5, people50)
	}
	if mod5 || mod50 {
		t.Fatalf("GetHouseholdSummary performed disk writes on read! mod5=%v mod50=%v", mod5, mod50)
	}
	// Crucial N+1 check: 50 profiles across 5 accounts MUST make the exact same number
	// of upstream calls as 5 profiles across 5 accounts (zero calls per card!).
	if prof5 != 5 || prof50 != 5 {
		t.Fatalf("ListUserProfiles scaled per card! 5-profiles=%d, 50-profiles=%d (want 5 each)", prof5, prof50)
	}
	if sess5 != 1 || sess50 != 1 {
		t.Fatalf("ListSessions calls = (%d, %d), want (1, 1)", sess5, sess50)
	}
	if hist5 != 5 || hist50 != 5 {
		t.Fatalf("ListPlaybackHistory scaled per card! 5-profiles=%d, 50-profiles=%d (want 5 each)", hist5, hist50)
	}
}

func TestHH01_PruneBinPersonOverrides(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	b := store.Bin{
		PersonBonuses: map[string]map[string]int{
			"profile:p-maya": {
				"2026-06-01": 15, // >7d old -> pruned
				"2026-06-10": 30, // today -> kept
			},
			"profile:p-old": {
				"2026-05-20": 15, // >7d old -> entire target pruned
			},
		},
		PersonFreezes: map[string]store.PersonFreeze{
			"profile:p-expired": {Until: now.Add(-1 * time.Minute)},
			"profile:p-active":  {Until: now.Add(30 * time.Minute)},
		},
	}

	if !store.PruneBinPersonOverrides(&b, now) {
		t.Fatalf("expected PruneBinPersonOverrides to report changed=true")
	}
	if _, ok := b.PersonBonuses["profile:p-old"]; ok {
		t.Fatalf("expected stale profile:p-old bonus map pruned")
	}
	if b.PersonBonuses["profile:p-maya"]["2026-06-01"] != 0 || b.PersonBonuses["profile:p-maya"]["2026-06-10"] != 30 {
		t.Fatalf("unexpected remaining bonuses: %+v", b.PersonBonuses)
	}
	if _, ok := b.PersonFreezes["profile:p-expired"]; ok {
		t.Fatalf("expected expired freeze pruned")
	}
	if _, ok := b.PersonFreezes["profile:p-active"]; !ok {
		t.Fatalf("expected active freeze retained")
	}
	// Second prune must report changed=false (no no-op writes!).
	if store.PruneBinPersonOverrides(&b, now) {
		t.Fatalf("expected second PruneBinPersonOverrides to return changed=false")
	}
}

func TestHH07_TruncatedHistoryEndToEndNeverReportsZeroRemaining(t *testing.T) {
	nyLoc, _ := time.LoadLocation("America/New_York")
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, nyLoc)
	fake := newHHWave1FakeSilo()
	fake.truncateHistory = true

	svc, bin, _ := setupHHWave1Service(t, fake, fixedNow)
	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	mayaChild := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-maya", ProfileName: "Maya", ProfilePrimary: false}

	_, err := svc.CreateTimeRule(context.Background(), bin.ID, sarahMgr, TimeRuleInput{
		Name:              "Maya Daily",
		Enabled:           true,
		Timezone:          "America/New_York",
		ScopeKind:         "profile",
		TargetUserID:      2,
		TargetProfileID:   "p-maya",
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	summary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetHouseholdSummary: %v", err)
	}
	hub, err := svc.GetMemberHub(context.Background(), mayaChild)
	if err != nil {
		t.Fatalf("GetMemberHub: %v", err)
	}

	var mayaPol *EffectivePolicyStatus
	for _, p := range summary.People {
		if p.ProfileID == "p-maya" {
			mayaPol = p.EffectivePolicy
			break
		}
	}
	if mayaPol == nil || hub.EffectivePolicy == nil {
		t.Fatalf("expected effective_policy on both surfaces")
	}
	for label, pol := range map[string]*EffectivePolicyStatus{"summary": mayaPol, "member_hub": hub.EffectivePolicy} {
		if pol.Status != PolicyStatusDegraded || pol.ReasonCode != PolicyReasonHistoryDegraded {
			t.Fatalf("%s expected degraded/history_degraded, got %+v", label, pol)
		}
		if pol.RemainingMinutes != nil {
			t.Fatalf("%s MUST NOT report non-nil RemainingMinutes (%d) when history is truncated", label, *pol.RemainingMinutes)
		}
	}
}

func TestHH01_ConcurrentAdultQuickActionsSerializeCleanly(t *testing.T) {
	fixedNow := time.Date(2026, 6, 10, 16, 0, 0, 0, time.UTC)
	fake := newHHWave1FakeSilo()
	svc, bin, _ := setupHHWave1Service(t, fake, fixedNow)

	sarahMgr := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	bobHelper := Viewer{UserID: 3, UserName: "bob", ProfileID: "p-bob", ProfilePrimary: true}

	_, err := svc.CreateTimeRule(context.Background(), bin.ID, sarahMgr, TimeRuleInput{
		Name: "Family Kids", Enabled: true, Timezone: "UTC", ScopeKind: "bin", DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, e := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, sarahMgr, HouseholdQuickActionInput{
			UserID: 2, ProfileID: "p-maya", Action: "add_time", Minutes: 15, OperationID: "op-concurrent-sarah",
		})
		errs <- e
	}()
	go func() {
		defer wg.Done()
		_, e := svc.ExecuteHouseholdQuickAction(context.Background(), bin.ID, bobHelper, HouseholdQuickActionInput{
			UserID: 2, ProfileID: "p-maya", Action: "add_time", Minutes: 15, OperationID: "op-concurrent-bob",
		})
		errs <- e
	}()
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent quick action failed: %v", e)
		}
	}

	summary, err := svc.GetHouseholdSummary(context.Background(), bin.ID, sarahMgr)
	if err != nil {
		t.Fatalf("GetHouseholdSummary: %v", err)
	}
	for _, p := range summary.People {
		if p.ProfileID == "p-maya" {
			if p.TodayBonusMinutes != 30 {
				t.Fatalf("expected combined +30m bonus after 2 distinct adult actions, got %d", p.TodayBonusMinutes)
			}
			return
		}
	}
	t.Fatalf("Maya card not found in summary")
}
