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
	"sync/atomic"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type hhWave4FakeSilo struct {
	mu sync.Mutex

	groups        map[int64]siloclient.AccessGroup
	users         map[int]siloclient.AdminUser
	profiles      map[int][]siloclient.UserProfile
	sessions      []siloclient.PlaybackSession
	history       []siloclient.PlaybackHistoryEntry
	catalogByProf map[string][]siloclient.CatalogItem
	allowedTitles map[string]map[string]bool
	terminatedIDs []string
	messagedIDs   []string
	allowCalls    []string
	disallowCalls []string
	historyCalls  atomic.Int64
	failSessions  bool
	failHistory   bool
}

func newHHWave4FakeSilo() *hhWave4FakeSilo {
	g10 := "10"
	g20 := "20"
	pgCap := "PG"
	return &hhWave4FakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {
				ID: "10", Name: "Oak Street Family",
				GroupMaxStreams: 4, GroupMaxTranscodes: 2, MaxStreams: 3, StreamPriority: 100,
				TranscodeAllowed: true, DownloadAllowed: true, RequestsAllowed: true,
			},
			20: {
				ID: "20", Name: "Maple House Secret",
				GroupMaxStreams: 2, GroupMaxTranscodes: 1, MaxStreams: 2, StreamPriority: 100,
			},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Email: "owner@example.com", Role: "admin", IsOwner: true, Enabled: true},
			2: {ID: "2", Username: "sarah", Email: "sarah@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 3, MaxTranscodes: 2, TranscodeAllowed: true, RequestsAllowed: true}},
			3: {ID: "3", Username: "alex", Email: "alex@example.com", Role: "user", Enabled: true, AccessGroupID: &g10, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1, TranscodeAllowed: true, RequestsAllowed: true}},
			4: {ID: "4", Username: "outsider", Email: "out@example.com", Role: "user", Enabled: true, AccessGroupID: &g20, EffectivePolicy: siloclient.EffectivePolicy{MaxStreams: 2, MaxTranscodes: 1}},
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
		},
		catalogByProf: map[string][]siloclient.CatalogItem{
			"2:p-sarah": {
				{ContentID: "movie-101", Title: "Galaxy Quest", Type: "movie", Year: 1999, ContentRating: "PG"},
				{ContentID: "movie-pg13", Title: "Jurassic Park", Type: "movie", Year: 1993, ContentRating: "PG-13"},
				{ContentID: "ep-1", Title: "Episode 1", SeriesTitle: "Adventure", Type: "episode", ContentRating: "TV-PG"},
				{ContentID: "ep-2", Title: "Episode 2", SeriesTitle: "Adventure", Type: "episode", ContentRating: "TV-PG"},
			},
		},
		allowedTitles: map[string]map[string]bool{
			"2:p-emma": {"movie-pg13": true}, // Emma ALREADY has permanent title grant for Jurassic Park!
			"2:p-leo":  {},
		},
	}
}

func (f *hhWave4FakeSilo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method
	writeJSON := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-w4"`)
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
			writeJSON(http.StatusNotFound, map[string]any{"detail": "not found"})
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

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && strings.HasSuffix(p, "/profiles"):
		rest := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/users/"), "/profiles")
		uid, _ := strconv.Atoi(rest)
		f.mu.Lock()
		items := append([]siloclient.UserProfile(nil), f.profiles[uid]...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items})
		return

	case strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/profiles/") && strings.Contains(p, "/allowed-titles"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		// <uid>/profiles/<pid>/allowed-titles[/<itemID>]
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		key := strconv.Itoa(uid) + ":" + pid
		if m == http.MethodGet && len(parts) == 4 {
			f.mu.Lock()
			var items []string
			for id, ok := range f.allowedTitles[key] {
				if ok {
					items = append(items, id)
				}
			}
			f.mu.Unlock()
			writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
			return
		}
		if len(parts) == 5 {
			itemID := parts[4]
			f.mu.Lock()
			if f.allowedTitles[key] == nil {
				f.allowedTitles[key] = map[string]bool{}
			}
			if m == http.MethodPut {
				f.allowedTitles[key][itemID] = true
				f.allowCalls = append(f.allowCalls, key+":"+itemID)
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
			if m == http.MethodDelete {
				delete(f.allowedTitles[key], itemID)
				f.disallowCalls = append(f.disallowCalls, key+":"+itemID)
				f.mu.Unlock()
				writeJSON(http.StatusNoContent, nil)
				return
			}
			f.mu.Unlock()
		}

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/") && strings.Contains(p, "/profiles/") && strings.Contains(p, "/catalog"):
		rest := strings.TrimPrefix(p, "/api/v2/admin/users/")
		parts := strings.Split(rest, "/")
		uid, _ := strconv.Atoi(parts[0])
		pid := parts[2]
		key := strconv.Itoa(uid) + ":" + pid
		f.mu.Lock()
		items := append([]siloclient.CatalogItem(nil), f.catalogByProf[key]...)
		f.mu.Unlock()
		if len(parts) == 5 {
			want := parts[4]
			for _, it := range items {
				if it.ContentID == want {
					writeJSON(http.StatusOK, it)
					return
				}
			}
			writeJSON(http.StatusNotFound, map[string]any{"detail": "item not found"})
			return
		}
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && strings.HasPrefix(p, "/api/v2/admin/users/"):
		uid, _ := strconv.Atoi(strings.TrimPrefix(p, "/api/v2/admin/users/"))
		f.mu.Lock()
		u, ok := f.users[uid]
		f.mu.Unlock()
		if !ok {
			writeJSON(http.StatusNotFound, map[string]any{"detail": "not found"})
			return
		}
		writeJSON(http.StatusOK, u)
		return

	case m == http.MethodGet && (p == "/api/v2/admin/sessions" || p == "/api/v2/admin/sessions/summary"):
		f.mu.Lock()
		fail := f.failSessions
		items := append([]siloclient.PlaybackSession(nil), f.sessions...)
		f.mu.Unlock()
		if fail {
			writeJSON(http.StatusServiceUnavailable, map[string]any{"detail": "sessions upstream offline"})
			return
		}
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
		sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
		f.mu.Lock()
		f.terminatedIDs = append(f.terminatedIDs, sid)
		f.mu.Unlock()
		writeJSON(http.StatusNoContent, nil)
		return

	case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
		sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/message")
		f.mu.Lock()
		f.messagedIDs = append(f.messagedIDs, sid)
		f.mu.Unlock()
		writeJSON(http.StatusNoContent, nil)
		return

	case m == http.MethodGet && p == "/api/v2/admin/playback-history":
		f.historyCalls.Add(1)
		f.mu.Lock()
		fail := f.failHistory
		items := append([]siloclient.PlaybackHistoryEntry(nil), f.history...)
		f.mu.Unlock()
		if fail {
			writeJSON(http.StatusServiceUnavailable, map[string]any{"detail": "history backend down"})
			return
		}
		writeJSON(http.StatusOK, map[string]any{"items": items, "page": map[string]any{"has_more": false}})
		return

	case m == http.MethodGet && p == "/api/v2/admin/requests":
		writeJSON(http.StatusOK, map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		return
	}

	writeJSON(http.StatusNotFound, map[string]any{"detail": "unhandled " + m + " " + p})
}

func setupHHWave4TestEnv(t *testing.T, startNow time.Time) (*Service, *hhWave4FakeSilo, store.Bin, store.Bin, string, func(time.Time)) {
	t.Helper()
	fake := newHHWave4FakeSilo()
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)

	dataDir := t.TempDir()
	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "silo_sk_testwave4secretkey999",
		DataDir:     dataDir,
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	var clockMu sync.Mutex
	cur := startNow.UTC()
	svc.setClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	})
	setNow := func(next time.Time) {
		clockMu.Lock()
		cur = next.UTC()
		clockMu.Unlock()
	}

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	binA, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:                   "Oak Street Family",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            8,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
	})
	if err != nil {
		t.Fatalf("CreateBin A: %v", err)
	}
	binB, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:             "Maple House Secret",
		AccessGroupID:    20,
		ManagerUserIDs:   []int{4},
		MaxAccounts:      5,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin B: %v", err)
	}
	return svc, fake, binA, binB, dataDir, setNow
}

// =========================================================================
// PART 1 — HH-18: Service Health & Scheduled Maintenance Notices
// =========================================================================

func TestHH18_MaintenanceNoticesPersistenceExpiryAudienceAndHealth(t *testing.T) {
	start := time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC)
	svc, fake, binA, binB, dataDir, setNow := setupHHWave4TestEnv(t, start)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	emma := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfilePrimary: false}
	outsider := Viewer{UserID: 4, UserName: "outsider", ProfileID: "p-outsider", ProfilePrimary: true}

	// Non-owner cannot view owner health or create maintenance notices.
	if _, err := svc.GetOwnerServiceHealth(ctx, sarah); err == nil {
		t.Fatalf("expected 403 for non-owner health diagnostics")
	}
	if _, err := svc.CreateMaintenanceNotice(ctx, sarah, MaintenanceNoticeInput{
		Title: "Unauthorized", Message: "nope",
		StartsAt: start.Add(time.Hour).Format(time.RFC3339),
		EndsAt:   start.Add(2 * time.Hour).Format(time.RFC3339),
	}); err == nil {
		t.Fatalf("expected 403 for non-owner creating maintenance notice")
	}

	// Create 1 global notice and 1 Bin-A-only notice (including a harmless deleted Bin ID).
	globalNotice, err := svc.CreateMaintenanceNotice(ctx, owner, MaintenanceNoticeInput{
		Title:    "Saturday Upgrade",
		Message:  "Server restarting briefly between 2 and 3 AM.",
		StartsAt: start.Add(-10 * time.Minute).Format(time.RFC3339), // active now
		EndsAt:   start.Add(50 * time.Minute).Format(time.RFC3339),
		Timezone: "America/New_York",
	})
	if err != nil {
		t.Fatalf("CreateMaintenanceNotice global: %v", err)
	}
	if globalNotice.Revision != 1 || globalNotice.EffectiveState != "active" {
		t.Fatalf("unexpected globalNotice: %+v", globalNotice)
	}

	scopedNotice, err := svc.CreateMaintenanceNotice(ctx, owner, MaintenanceNoticeInput{
		Title:          "Oak Street Storage Check",
		Message:        "Checking Oak Street library metadata.",
		StartsAt:       start.Add(2 * time.Hour).Format(time.RFC3339),
		EndsAt:         start.Add(3 * time.Hour).Format(time.RFC3339),
		Timezone:       "America/New_York",
		AudienceBinIDs: []string{binA.ID, "bin_deleted_ghost"},
	})
	if err != nil {
		t.Fatalf("CreateMaintenanceNotice scoped: %v", err)
	}

	// Update global notice -> revision must increment!
	updatedGlobal, err := svc.UpdateMaintenanceNotice(ctx, owner, globalNotice.ID, MaintenanceNoticeInput{
		Title:    "Saturday Upgrade (Extended)",
		Message:  "Server restarting briefly between 2 and 3:30 AM.",
		StartsAt: start.Add(-10 * time.Minute).Format(time.RFC3339),
		EndsAt:   start.Add(80 * time.Minute).Format(time.RFC3339),
		Timezone: "America/New_York",
	})
	if err != nil || updatedGlobal.Revision != 2 {
		t.Fatalf("UpdateMaintenanceNotice expected rev=2, got %+v err=%v", updatedGlobal, err)
	}

	// Audience scoping: Bin A sees BOTH notices; Bin B sees ONLY global notice!
	statusA, err := svc.GetBinServiceStatus(ctx, binA.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinServiceStatus A: %v", err)
	}
	if len(statusA.Notices) != 2 {
		t.Fatalf("Bin A expected 2 notices, got %d: %+v", len(statusA.Notices), statusA.Notices)
	}
	statusB, err := svc.GetBinServiceStatus(ctx, binB.ID, outsider)
	if err != nil {
		t.Fatalf("GetBinServiceStatus B: %v", err)
	}
	if len(statusB.Notices) != 1 || statusB.Notices[0].ID != globalNotice.ID {
		t.Fatalf("Bin B expected ONLY global notice, got %+v", statusB.Notices)
	}
	// Outsider cannot read Bin A's service status.
	if _, err := svc.GetBinServiceStatus(ctx, binA.ID, outsider); err == nil {
		t.Fatalf("expected 403 for outsider reading Bin A service-status")
	}

	// Restart persistence: reopen service on same dataDir and verify notices survived!
	svcRestarted, err := New(Config{
		SiloBaseURL: svc.cfg.SiloBaseURL,
		APIKey:      svc.cfg.APIKey,
		DataDir:     dataDir,
	})
	if err != nil {
		t.Fatalf("restart New: %v", err)
	}
	defer func() { _ = svcRestarted.Close() }()
	svcRestarted.setClock(func() time.Time { return start })

	statusAfterRestart, err := svcRestarted.GetBinServiceStatus(ctx, binA.ID, emma)
	if err != nil || len(statusAfterRestart.Notices) != 2 {
		t.Fatalf("expected 2 persisted notices after restart, got %+v err=%v", statusAfterRestart, err)
	}
	for _, n := range statusAfterRestart.Notices {
		if !n.Informational {
			t.Fatalf("maintenance notices must be strictly informational")
		}
	}

	// Maintenance notice NEVER stops active playback streams!
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-1", UserID: "2", ProfileID: "p-emma", MediaItemID: "movie-101", MediaTitle: "Galaxy Quest", FileDuration: 3600, PositionSeconds: 600},
	}
	fake.mu.Unlock()
	tickRes := svc.RunWatchdogTickWithResult(ctx)
	if tickRes.TimeSessionsStopped != 0 {
		t.Fatalf("maintenance notice must NEVER stop streams, stopped=%d", tickRes.TimeSessionsStopped)
	}

	// Real component health detection:
	// 1. Healthy right after watchdog tick
	hHealthy, err := svc.GetOwnerServiceHealth(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerServiceHealth healthy: %v", err)
	}
	if hHealthy.Watchdog.Status != HealthStatusHealthy || hHealthy.PlaybackAdmission.Supported || hHealthy.PlaybackAdmission.Mode != "watchdog_only" {
		t.Fatalf("expected healthy watchdog + truthful watchdog_only admission, got %+v", hHealthy)
	}

	// 2. Stale watchdog (>3m without tick) + failed persistence -> degraded!
	setNow(start.Add(5 * time.Minute))
	svc.recordMaintenancePersistenceError("test_store_write", errors.New("ENOSPC secret_path=/var/lib/silo/token=abc123"))

	hDegraded, err := svc.GetOwnerServiceHealth(ctx, owner)
	if err != nil {
		t.Fatalf("GetOwnerServiceHealth degraded: %v", err)
	}
	if hDegraded.Watchdog.Status != HealthStatusStale {
		t.Fatalf("expected stale watchdog after 5m, got %+v", hDegraded.Watchdog)
	}
	if hDegraded.Storage.Status != HealthStatusDegraded || hDegraded.Storage.MaintenanceWriteFailures != 1 {
		t.Fatalf("expected degraded storage health, got %+v", hDegraded.Storage)
	}

	// Role-filtered member projection hides technical errors/secrets!
	myStatus, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil {
		t.Fatalf("GetMyBinStatus: %v", err)
	}
	if myStatus.ServiceStatus == nil || !myStatus.ServiceStatus.ControlsDegraded {
		t.Fatalf("expected ControlsDegraded=true on member status, got %+v", myStatus.ServiceStatus)
	}
	rawMemberJSON, _ := json.Marshal(myStatus.ServiceStatus)
	if strings.Contains(string(rawMemberJSON), "ENOSPC") || strings.Contains(string(rawMemberJSON), "secret_path") || strings.Contains(string(rawMemberJSON), "abc123") {
		t.Fatalf("member ServiceStatus MUST NEVER leak technical error strings or secrets: %s", string(rawMemberJSON))
	}

	// Cancel scoped notice -> immediately hidden!
	if _, err := svc.CancelMaintenanceNotice(ctx, owner, scopedNotice.ID); err != nil {
		t.Fatalf("CancelMaintenanceNotice: %v", err)
	}
	// Advance clock past global notice EndsAt -> auto-expires cleanly!
	setNow(start.Add(2 * time.Hour))
	statusExpired, err := svc.GetBinServiceStatus(ctx, binA.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinServiceStatus expired: %v", err)
	}
	if len(statusExpired.Notices) != 0 {
		t.Fatalf("expected 0 notices after expiry + cancel, got %+v", statusExpired.Notices)
	}
}

// =========================================================================
// PART 2 — HH-19: Holiday & One-Day Routine Exceptions
// =========================================================================

func TestHH19_HolidayRoutineExceptionsDynamicCompositionDSTAndPermanentEdits(t *testing.T) {
	// Start on Friday 2026-03-06 20:30 America/New_York (EST, right before spring-forward DST on Sunday 2026-03-08!)
	nyLoc, _ := time.LoadLocation("America/New_York")
	start := time.Date(2026, 3, 6, 20, 30, 0, 0, nyLoc).UTC()
	svc, _, binA, _, _, setNow := setupHHWave4TestEnv(t, start)
	ctx := context.Background()

	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	emma := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfilePrimary: false}

	// Base school-night rule for Emma: 07:00-20:00 every day, 60m daily limit.
	baseRule, err := svc.CreateTimeRule(ctx, binA.ID, sarah, TimeRuleInput{
		Name: "Emma School Routine", Enabled: true, Timezone: "America/New_York",
		ScopeKind: "profile", TargetUserID: 2, TargetProfileID: "p-emma",
		AllowedWindows:    []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"}},
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	// Verify Emma is blocked by bedtime at 20:30 before exception!
	stBefore, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || stBefore.EffectivePolicy.ReasonCode != PolicyReasonBedtime {
		t.Fatalf("expected bedtime block at 20:30 before holiday exception, got %+v err=%v", stBefore.EffectivePolicy, err)
	}

	// Helper MUST get 403 on creating routine exceptions!
	if _, err := svc.CreateRoutineException(ctx, binA.ID, alexHelper, RoutineExceptionInput{
		Name: "Helper Attempt", Targets: []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}},
		Timezone: "America/New_York", StartDate: "2026-03-06", EndDate: "2026-03-09",
		OverrideSchedule: true, Bedtime: "22:00",
	}); err == nil {
		t.Fatalf("expected 403 for Helper creating routine exception")
	}

	// Reject >60-day or open-ended routine exception!
	if _, err := svc.CreateRoutineException(ctx, binA.ID, sarah, RoutineExceptionInput{
		Name: "Too Long", Targets: []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}},
		Timezone: "America/New_York", StartDate: "2026-03-06", EndDate: "2026-06-01",
		OverrideSchedule: true, Bedtime: "22:00",
	}); err == nil {
		t.Fatalf("expected 400 rejecting >60-day exception")
	}

	// Manager creates Spring Break exception spanning DST spring-forward (2026-03-06 through 2026-03-09):
	// Later bedtime 22:00 and higher daily budget 180m!
	exc, err := svc.CreateRoutineException(ctx, binA.ID, sarah, RoutineExceptionInput{
		Name:              "Spring Break",
		Targets:           []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}},
		Timezone:          "America/New_York",
		StartDate:         "2026-03-06",
		EndDate:           "2026-03-09",
		OverrideSchedule:  true,
		WakeTime:          "07:00",
		Bedtime:           "22:00",
		OverrideBudget:    true,
		DailyLimitMinutes: 180,
	})
	if err != nil {
		t.Fatalf("CreateRoutineException: %v", err)
	}
	if exc.ReturnToNormalDate != "2026-03-10" || exc.Status != "active" {
		t.Fatalf("unexpected RoutineExceptionView: %+v", exc)
	}

	// Helper has read-only visibility!
	helperList, err := svc.ListRoutineExceptions(ctx, binA.ID, alexHelper)
	if err != nil || len(helperList) != 1 {
		t.Fatalf("expected helper read-only visibility of routine exceptions, got %+v err=%v", helperList, err)
	}
	if err := svc.CancelRoutineException(ctx, binA.ID, exc.ID, alexHelper); err == nil {
		t.Fatalf("expected 403 for helper cancelling routine exception")
	}

	// Base rule MUST remain completely untouched on disk!
	persistedRule, _ := svc.store.GetTimeRule(binA.ID, baseRule.ID)
	if persistedRule.DailyLimitMinutes != 60 || persistedRule.AllowedWindows[0].EndTime != "20:00" {
		t.Fatalf("base TimeRule MUST NEVER be overwritten by holiday exception: %+v", persistedRule)
	}

	// During Spring Break at 20:30 EST -> Emma is ALLOWED with 180m allowance!
	stDuring, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || stDuring.EffectivePolicy.Status != PolicyStatusAllowed {
		t.Fatalf("expected Emma allowed at 20:30 during Spring Break, got %+v err=%v", stDuring.EffectivePolicy, err)
	}
	if stDuring.EffectivePolicy.RemainingMinutes == nil || *stDuring.EffectivePolicy.RemainingMinutes != 180 {
		t.Fatalf("expected 180m remaining during Spring Break, got %+v", stDuring.EffectivePolicy.RemainingMinutes)
	}

	// After DST spring-forward (Monday 2026-03-09 21:30 EDT = last inclusive day) -> still ALLOWED!
	setNow(time.Date(2026, 3, 9, 21, 30, 0, 0, nyLoc).UTC())
	stDST, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || stDST.EffectivePolicy.Status != PolicyStatusAllowed {
		t.Fatalf("expected Emma allowed on last inclusive holiday day (21:30 EDT after DST), got %+v err=%v", stDST.EffectivePolicy, err)
	}

	// Explicit Freeze STILL overrides active Holiday Routine Exception!
	if _, err := svc.ExecuteHouseholdQuickAction(ctx, binA.ID, sarah, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-emma", Action: "pause", Minutes: 60, Note: "Dinner",
	}); err != nil {
		t.Fatalf("pause during holiday: %v", err)
	}
	stFrozen, _ := svc.GetMyBinStatus(ctx, emma)
	if stFrozen.EffectivePolicy.ReasonCode != PolicyReasonFrozen {
		t.Fatalf("explicit freeze MUST override holiday exception, got %+v", stFrozen.EffectivePolicy)
	}
	_, _ = svc.ExecuteHouseholdQuickAction(ctx, binA.ID, sarah, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-emma", Action: "unpause",
	})

	// Make a PERMANENT edit to base rule DURING the break (change daily limit from 60m -> 90m, bedtime 20:30)!
	if _, err := svc.UpdateTimeRule(ctx, binA.ID, baseRule.ID, sarah, TimeRuleInput{
		Name: "Emma School Routine", Enabled: true, Timezone: "America/New_York",
		ScopeKind: "profile", TargetUserID: 2, TargetProfileID: "p-emma",
		AllowedWindows:    []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:30"}},
		DailyLimitMinutes: 90,
	}); err != nil {
		t.Fatalf("permanent edit during holiday: %v", err)
	}

	// Advance clock to Tuesday 2026-03-10 20:45 EDT (past EndDate, zero background tick required!):
	// Exception automatically expires AND permanent edit (20:30 bedtime, 90m limit) is intact!
	setNow(time.Date(2026, 3, 10, 20, 45, 0, 0, nyLoc).UTC())
	stAfterBed, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || stAfterBed.EffectivePolicy.ReasonCode != PolicyReasonBedtime {
		t.Fatalf("expected automatic expiry back to 20:30 bedtime on Mar 10 20:45, got %+v err=%v", stAfterBed.EffectivePolicy, err)
	}
	if stAfterBed.EffectivePolicy.RemainingMinutes == nil || *stAfterBed.EffectivePolicy.RemainingMinutes != 90 {
		t.Fatalf("permanent edit made during holiday (90m limit) MUST remain intact after expiry, got %+v", stAfterBed.EffectivePolicy.RemainingMinutes)
	}
}

// =========================================================================
// PART 3 — HH-20: Playback Help Flow & Redacted Diagnostic Summary
// =========================================================================

func TestHH20_PlaybackHelpDiagnosisRedactionDedupeAndIsolation(t *testing.T) {
	start := time.Date(2026, 7, 10, 21, 30, 0, 0, time.UTC)
	svc, _, binA, binB, _, _ := setupHHWave4TestEnv(t, start)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	emma := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfilePrimary: false}
	outsider := Viewer{UserID: 4, UserName: "outsider", ProfileID: "p-outsider", ProfilePrimary: true}

	// Bedtime rule blocking Emma at 21:30 UTC
	if _, err := svc.CreateTimeRule(ctx, binA.ID, sarah, TimeRuleInput{
		Name: "Emma Bedtime", Enabled: true, Timezone: "UTC",
		ScopeKind: "profile", TargetUserID: 2, TargetProfileID: "p-emma",
		AllowedWindows: []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Diagnose surfaces known bedtime cause immediately!
	diag, err := svc.DiagnoseMyBinPlaybackHelp(ctx, emma, PlaybackHelpDiagnoseInput{
		DeviceLabel: "Living Room TV 192.168.1.44",
		TitleLabel:  "Galaxy Quest",
	})
	if err != nil {
		t.Fatalf("DiagnoseMyBinPlaybackHelp: %v", err)
	}
	if diag.KnownCause != PolicyReasonBedtime {
		t.Fatalf("expected known_cause=bedtime, got %+v", diag)
	}
	if strings.Contains(diag.Diagnostic.OptionalDeviceLabel, "192.168.1.44") {
		t.Fatalf("IP address leaked into DiagnosticSummary: %+v", diag.Diagnostic)
	}

	// 2. Description >500 runes rejected!
	if _, err := svc.SubmitMyBinSupportReport(ctx, emma, SupportReportSubmitInput{
		Description: strings.Repeat("x", 501),
	}); err == nil {
		t.Fatalf("expected 400 rejecting >500-char description")
	}

	// 3. Submit report containing EVERY secret pattern + unrelated household & sibling names -> ALL scrubbed!
	dirtyText := "Error with Bearer superSecretToken12345 and api_key=MY_SECRET_KEY cookie=sessid999 " +
		"at https://user:pass@silo.local/play?token=abc&api_key=xyz from 203.0.113.55 and 2001:db8::1 " +
		"while Maple House Secret and Leo were mentioned with silo_sk_abcdef1234567890"

	sub1, err := svc.SubmitMyBinSupportReport(ctx, emma, SupportReportSubmitInput{
		Description:        dirtyText,
		IncludeDeviceLabel: false, // explicitly omitted!
		IncludeTitleLabel:  true,
		DeviceLabel:        "Secret iPad",
		TitleLabel:         "Galaxy Quest",
		IdempotencyKey:     "idem-help-1",
	})
	if err != nil {
		t.Fatalf("SubmitMyBinSupportReport: %v", err)
	}
	if sub1.Deduplicated {
		t.Fatalf("first report should not be deduplicated")
	}
	if sub1.Report.Diagnostic.OptionalDeviceLabel != "" {
		t.Fatalf("expected omitted device label when IncludeDeviceLabel=false, got %q", sub1.Report.Diagnostic.OptionalDeviceLabel)
	}
	for _, leaked := range []string{
		"superSecretToken12345",
		"MY_SECRET_KEY",
		"sessid999",
		"user:pass",
		"token=abc",
		"203.0.113.55",
		"2001:db8::1",
		"Maple House Secret",
		"Leo",
		"silo_sk_abcdef1234567890",
	} {
		if strings.Contains(sub1.Report.Description, leaked) {
			t.Fatalf("sensitive string %q leaked into stored support report description: %q", leaked, sub1.Report.Description)
		}
	}

	// 4. Retry with same idempotency_key deduplicates cleanly!
	sub2, err := svc.SubmitMyBinSupportReport(ctx, emma, SupportReportSubmitInput{
		Description:    dirtyText,
		IdempotencyKey: "idem-help-1",
	})
	if err != nil || !sub2.Deduplicated || sub2.Report.ID != sub1.Report.ID {
		t.Fatalf("expected deduplicated report matching %s, got %+v err=%v", sub1.Report.ID, sub2, err)
	}

	// 5. Submitting report NEVER changes access policy!
	stAfter, _ := svc.GetMyBinStatus(ctx, emma)
	if stAfter.EffectivePolicy.ReasonCode != PolicyReasonBedtime {
		t.Fatalf("submitting help report must NEVER alter policy, got %+v", stAfter.EffectivePolicy)
	}

	// 6. Cross-Bin isolation & role authorization:
	binAReports, err := svc.ListBinSupportReports(ctx, binA.ID, sarah)
	if err != nil || len(binAReports) != 1 {
		t.Fatalf("Bin A manager expected 1 report, got %+v err=%v", binAReports, err)
	}
	binBReports, err := svc.ListBinSupportReports(ctx, binB.ID, outsider)
	if err != nil || len(binBReports) != 0 {
		t.Fatalf("Bin B MUST NOT see Bin A's reports, got %+v err=%v", binBReports, err)
	}
	if _, err := svc.ListBinSupportReports(ctx, binA.ID, alexHelper); err == nil {
		t.Fatalf("helper MUST NOT view Bin support reports")
	}
	if _, err := svc.ListOwnerSupportReports(ctx, sarah); err == nil {
		t.Fatalf("non-owner MUST NOT view owner support reports")
	}
	ownerReports, err := svc.ListOwnerSupportReports(ctx, owner)
	if err != nil || len(ownerReports) != 1 {
		t.Fatalf("owner expected 1 report, got %+v err=%v", ownerReports, err)
	}
}

// =========================================================================
// PART 4 — HH-21: Optional Reward Requests & Profile-Scoped Balances
// =========================================================================

func TestHH21_RewardRequestsIsolationAdultAuthorityAndConcurrentApprove(t *testing.T) {
	start := time.Date(2026, 7, 10, 21, 0, 0, 0, time.UTC)
	svc, _, binA, _, _, _ := setupHHWave4TestEnv(t, start)
	ctx := context.Background()

	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	emma := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-emma", ProfilePrimary: false}
	leo := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-leo", ProfilePrimary: false}

	// Bedtime + daily limit rules for Emma & Leo
	for _, pid := range []string{"p-emma", "p-leo"} {
		if _, err := svc.CreateTimeRule(ctx, binA.ID, sarah, TimeRuleInput{
			Name: "Rule " + pid, Enabled: true, Timezone: "UTC",
			ScopeKind: "profile", TargetUserID: 2, TargetProfileID: pid,
			AllowedWindows:    []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"}},
			DailyLimitMinutes: 60,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. When Screen-Time Bank is DISABLED: hidden in QuickActions & blocked (403) on POST!
	stDisabled, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || stDisabled.QuickActions.CanRequestReward {
		t.Fatalf("reward request must be hidden when bank disabled, got %+v err=%v", stDisabled.QuickActions, err)
	}
	if _, err := svc.CreateMyBinAsk(ctx, emma, MemberAskCreateInput{
		Kind: store.MemberAskKindRewardRequest, RequestedNote: "Finished homework",
	}); err == nil {
		t.Fatalf("expected 403 when creating reward_request while bank disabled")
	}

	// Enable Screen-Time Bank with max cap 45m and reward presets!
	if _, err := svc.UpdateBinTimeBankConfig(ctx, binA.ID, sarah, store.ScreenTimeBankConfig{
		Enabled:               true,
		RolloverEnabled:       true,
		MaxRolloverPerDayMins: 30,
		MaxBankBalanceMins:    45,
		RedeemStepMins:        15,
		RewardNotePresets:     []string{"Finished homework", "Practiced piano"},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Emma submits reward_request trying to sneak RequestedMinutes=999 -> MUST BE IGNORED!
	emmaAsk, err := svc.CreateMyBinAsk(ctx, emma, MemberAskCreateInput{
		Kind:              store.MemberAskKindRewardRequest,
		RequestedMinutes:  999, // untrusted child-supplied amount!
		RewardPresetLabel: "Finished homework",
		RequestedNote:     "Math worksheet done",
	})
	if err != nil {
		t.Fatalf("CreateMyBinAsk reward_request: %v", err)
	}
	if emmaAsk.RequestedMinutes != 0 {
		t.Fatalf("child-supplied requested_minutes MUST be ignored (0), got %d", emmaAsk.RequestedMinutes)
	}

	// 3. Concurrent double-approve race (Sarah & Helper Alex approve simultaneously):
	//    EXACTLY ONE succeeds, credits bank ONCE, second gets 409 already_decided!
	var wg sync.WaitGroup
	errs := make([]error, 2)
	approved := make([]store.MemberAsk, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		approved[0], errs[0] = svc.ApproveBinMemberAsk(ctx, binA.ID, emmaAsk.ID, sarah, MemberAskResolveInput{
			RewardMinutes: 30, ManagerNote: "Great job!",
		})
	}()
	go func() {
		defer wg.Done()
		approved[1], errs[1] = svc.ApproveBinMemberAsk(ctx, binA.ID, emmaAsk.ID, alexHelper, MemberAskResolveInput{
			RewardMinutes: 30, ManagerNote: "Nice work!",
		})
	}()
	wg.Wait()

	successCount := 0
	conflictCount := 0
	var winner store.MemberAsk
	for i, e := range errs {
		if e == nil {
			successCount++
			winner = approved[i]
		} else {
			var svcErr *Error
			if errors.As(e, &svcErr) && svcErr.Status == http.StatusConflict && svcErr.Payload["already_decided"] == true {
				conflictCount++
			} else {
				t.Fatalf("unexpected error in concurrent approve #%d: %v", i, e)
			}
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("expected 1 success + 1 already_decided conflict, got ok=%d conflict=%d", successCount, conflictCount)
	}
	if winner.CreditedMinutes != 30 {
		t.Fatalf("expected exactly +30m credited once, got %+v", winner)
	}
	if !strings.Contains(strings.ToLower(winner.Caveat), "gate hours") {
		t.Fatalf("expected explicit Gate Hours caveat on reward approval during closed hours, got %q", winner.Caveat)
	}

	// 4. Sibling isolation on shared account:
	//    Emma has 30m in ProfileBalances["profile:p-emma"]; Leo MUST have 0m!
	emmaStatus, err := svc.GetMyBinStatus(ctx, emma)
	if err != nil || emmaStatus.TimeBank.BalanceMinutes != 30 {
		t.Fatalf("expected Emma isolated balance=30, got %+v err=%v", emmaStatus.TimeBank, err)
	}
	leoStatus, err := svc.GetMyBinStatus(ctx, leo)
	if err != nil || leoStatus.TimeBank.BalanceMinutes != 0 {
		t.Fatalf("sibling Leo MUST have isolated balance=0 (never pooled with Emma!), got %+v err=%v", leoStatus.TimeBank, err)
	}
	if len(leoStatus.TimeBank.Transactions) != 0 {
		t.Fatalf("sibling Leo MUST NOT see Emma's reward transactions, got %+v", leoStatus.TimeBank.Transactions)
	}

	// Leo earns +20m separately -> Emma stays 30m, Leo becomes 20m!
	leoAsk, err := svc.CreateMyBinAsk(ctx, leo, MemberAskCreateInput{
		Kind: store.MemberAskKindRewardRequest, RewardPresetLabel: "Practiced piano",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApproveBinMemberAsk(ctx, binA.ID, leoAsk.ID, alexHelper, MemberAskResolveInput{RewardMinutes: 20}); err != nil {
		t.Fatalf("approve Leo reward: %v", err)
	}
	emmaStatus2, _ := svc.GetMyBinStatus(ctx, emma)
	leoStatus2, _ := svc.GetMyBinStatus(ctx, leo)
	if emmaStatus2.TimeBank.BalanceMinutes != 30 || leoStatus2.TimeBank.BalanceMinutes != 20 {
		t.Fatalf("expected strictly separate balances Emma=30 Leo=20, got Emma=%d Leo=%d",
			emmaStatus2.TimeBank.BalanceMinutes, leoStatus2.TimeBank.BalanceMinutes)
	}

	// Clamping test: Emma submits another reward request; adult approves +30m -> clamped to +15m (45m cap)!
	emmaAsk2, err := svc.CreateMyBinAsk(ctx, emma, MemberAskCreateInput{
		Kind: store.MemberAskKindRewardRequest, RequestedNote: "Helped set table",
	})
	if err != nil {
		t.Fatal(err)
	}
	clampedAsk, err := svc.ApproveBinMemberAsk(ctx, binA.ID, emmaAsk2.ID, sarah, MemberAskResolveInput{RewardMinutes: 30})
	if err != nil {
		t.Fatalf("approve clamped reward: %v", err)
	}
	if clampedAsk.ApprovedMinutes != 30 || clampedAsk.CreditedMinutes != 15 {
		t.Fatalf("expected approved=30 clamped credited=15 (cap 45m), got %+v", clampedAsk)
	}
	emmaStatus3, _ := svc.GetMyBinStatus(ctx, emma)
	if emmaStatus3.TimeBank.BalanceMinutes != 45 {
		t.Fatalf("expected Emma clamped balance=45, got %d", emmaStatus3.TimeBank.BalanceMinutes)
	}
}

// =========================================================================
// PART 5 — HH-08 / HH-03 / HH-09: Admission, Finish Episode & Movie Night
// =========================================================================

func TestHH08_HH03_HH09_PlaybackAdmissionFinishItemAndMovieNight(t *testing.T) {
	start := time.Date(2026, 7, 10, 20, 30, 0, 0, time.UTC) // past 20:00 bedtime!
	svc, fake, binA, _, _, setNow := setupHHWave4TestEnv(t, start)
	ctx := context.Background()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	alexHelper := Viewer{UserID: 3, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}

	// Bedtime rule (07:00-20:00) for both Emma & Leo.
	for _, pid := range []string{"p-emma", "p-leo"} {
		if _, err := svc.CreateTimeRule(ctx, binA.ID, sarah, TimeRuleInput{
			Name: "Bedtime " + pid, Enabled: true, Timezone: "UTC",
			ScopeKind: "profile", TargetUserID: 2, TargetProfileID: pid,
			AllowedWindows: []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Baseline admission at 20:30 -> DENIED by bedtime with ZERO history pagination calls!
	fake.historyCalls.Store(0)
	baseDec, err := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
	})
	if err != nil {
		t.Fatalf("EvaluatePlaybackAdmission baseline: %v", err)
	}
	if baseDec.Decision != AdmissionDecisionDeny || baseDec.ReasonCode != PolicyReasonBedtime {
		t.Fatalf("expected bedtime deny at 20:30, got %+v", baseDec)
	}
	if fake.historyCalls.Load() != 0 {
		t.Fatalf("pre-play admission hot path MUST make 0 history pagination calls, made %d", fake.historyCalls.Load())
	}

	// 2. HH-03: Reject live streams / unknown runtime cleanly!
	if _, err := svc.CreateFinishCurrentItemException(ctx, binA.ID, alexHelper, FinishCurrentItemCreateInput{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "live-ch-1", DeviceID: "tv-living", IsLive: true, DurationMinutes: 30,
	}); err == nil {
		t.Fatalf("expected 400 rejecting live stream for FinishCurrentItemException")
	}
	if _, err := svc.CreateFinishCurrentItemException(ctx, binA.ID, alexHelper, FinishCurrentItemCreateInput{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living", // unknown runtime (no max_end_at or duration_minutes)!
	}); err == nil {
		t.Fatalf("expected 400 rejecting unknown runtime for FinishCurrentItemException")
	}

	// Grant valid FinishCurrentItemException for Emma's ep-1 on tv-living until +25m.
	fex, err := svc.CreateFinishCurrentItemException(ctx, binA.ID, alexHelper, FinishCurrentItemCreateInput{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", MediaTitle: "Adventure — Ep 1",
		SessionID: "sess-ep1", DeviceID: "tv-living", PlaybackLineageID: "lin-1",
		MaxEndAt: start.Add(25 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("CreateFinishCurrentItemException: %v", err)
	}

	// Matching item + device -> ALLOWED!
	decAllow, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living", PlaybackLineageID: "lin-1",
	})
	if decAllow.Decision != AdmissionDecisionAllow || decAllow.MatchedException != "finish_current_item" || decAllow.ExceptionID != fex.ID {
		t.Fatalf("expected allow via finish_current_item, got %+v", decAllow)
	}

	// Next-episode autoplay -> DENIED!
	decAutoplay, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-2", DeviceID: "tv-living", IsAutoplay: true,
	})
	if decAutoplay.Decision != AdmissionDecisionDeny {
		t.Fatalf("next-episode autoplay MUST be denied, got %+v", decAutoplay)
	}

	// Content substitution (different item on same device, non-autoplay) -> DENIED!
	decSub, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-2", DeviceID: "tv-living",
	})
	if decSub.Decision != AdmissionDecisionDeny {
		t.Fatalf("content substitution MUST be denied, got %+v", decSub)
	}

	// Different device reuse -> DENIED!
	decOtherDev, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "ipad-bedroom",
	})
	if decOtherDev.Decision != AdmissionDecisionDeny {
		t.Fatalf("different device reuse MUST be denied, got %+v", decOtherDev)
	}

	// Watchdog honors active FinishCurrentItemException for exact live session (does NOT terminate)!
	fake.mu.Lock()
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-ep1", UserID: "2", ProfileID: "p-emma", MediaItemID: "ep-1", MediaTitle: "Ep 1", DeviceID: "tv-living", FileDuration: 1500, PositionSeconds: 300},
	}
	fake.terminatedIDs = nil
	fake.mu.Unlock()
	wdRes, err := svc.EnforceTimeControls(ctx)
	if err != nil || wdRes.SessionsStopped != 0 {
		t.Fatalf("watchdog MUST honor active FinishCurrentItemException, stopped=%d err=%v", wdRes.SessionsStopped, err)
	}

	// Explicit Freeze OVERRIDES FinishCurrentItemException!
	if _, err := svc.ExecuteHouseholdQuickAction(ctx, binA.ID, sarah, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-emma", Action: "pause", Minutes: 60, Note: "Time for bed now",
	}); err != nil {
		t.Fatal(err)
	}
	decFrozen, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
	})
	if decFrozen.Decision != AdmissionDecisionDeny || decFrozen.ReasonCode != PolicyReasonFrozen {
		t.Fatalf("explicit freeze MUST override FinishCurrentItemException, got %+v", decFrozen)
	}
	_, _ = svc.ExecuteHouseholdQuickAction(ctx, binA.ID, sarah, HouseholdQuickActionInput{
		UserID: 2, ProfileID: "p-emma", Action: "unpause",
	})

	// Disabled Account OVERRIDES FinishCurrentItemException!
	fake.mu.Lock()
	u2 := fake.users[2]
	u2.Enabled = false
	fake.users[2] = u2
	fake.mu.Unlock()
	svc.invalidateReadCache()
	decDisabled, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
	})
	if decDisabled.Decision != AdmissionDecisionDeny || decDisabled.ReasonCode != PolicyReasonAccountDisabled {
		t.Fatalf("disabled account MUST override FinishCurrentItemException, got %+v", decDisabled)
	}
	fake.mu.Lock()
	u2.Enabled = true
	fake.users[2] = u2
	fake.mu.Unlock()
	svc.invalidateReadCache()

	// Playback completion consumes FinishCurrentItemException -> replay immediately DENIED!
	comp, err := svc.CompletePlaybackAdmission(ctx, owner, PlaybackCompleteRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living", PlaybackLineageID: "lin-1",
	})
	if err != nil || comp.ConsumedCount != 1 {
		t.Fatalf("CompletePlaybackAdmission expected 1 consumed, got %+v err=%v", comp, err)
	}
	decReplay, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
	})
	if decReplay.Decision != AdmissionDecisionDeny {
		t.Fatalf("post-consumption replay MUST be denied, got %+v", decReplay)
	}

	// 3. HH-09: Movie Night preview, opt-in unlock_title, sibling isolation, and permanent-grant preservation!
	// Preview with unlock_title=false keeps rating warning separate and never unlocks title!
	prev, err := svc.PreviewMovieNight(ctx, binA.ID, alexHelper, MovieNightPreviewInput{
		MediaItemID:     "movie-pg13",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}, {UserID: 2, ProfileID: "p-leo"}},
		DurationMinutes: 150,
		UnlockTitle:     false,
	})
	if err != nil {
		t.Fatalf("PreviewMovieNight: %v", err)
	}
	if prev.MediaTitle != "Jurassic Park" || prev.ContentRating != "PG-13" || len(prev.Recipients) != 2 {
		t.Fatalf("unexpected MovieNightPreview: %+v", prev)
	}
	if !prev.Recipients[0].AlreadyPermitted || !prev.Recipients[1].NeedsTitleUnlock {
		t.Fatalf("expected Emma already permitted (permanent grant) and Leo needing title unlock, got %+v", prev.Recipients)
	}

	// Attempting to start Movie Night on a PG-13 title with unlock_title=false while Leo (PG cap) is selected MUST be rejected!
	if _, err := svc.CreateMovieNight(ctx, binA.ID, alexHelper, MovieNightCreateInput{
		MediaItemID:     "movie-pg13",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}, {UserID: 2, ProfileID: "p-leo"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
		IdempotencyKey:  "mvn-key-rating-blocked",
	}); err == nil || !strings.Contains(err.Error(), "Leo") || strings.Contains(err.Error(), "Emma") || !strings.Contains(err.Error(), "content rating") {
		t.Fatalf("expected 400 rating-blocked error naming Leo (not Emma) with unlock_title=false, got err=%v", err)
	}
	if len(fake.allowCalls) != 0 {
		t.Fatalf("rejected rating-blocked Movie Night MUST NOT call AllowProfileTitle, calls=%v", fake.allowCalls)
	}

	// Emma already has a permanent allowance for movie-pg13, so starting for Emma alone with unlock_title=false MUST succeed!
	mvnPerm, err := svc.CreateMovieNight(ctx, binA.ID, alexHelper, MovieNightCreateInput{
		MediaItemID:     "movie-pg13",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}},
		DurationMinutes: 90,
		UnlockTitle:     false,
		IdempotencyKey:  "mvn-key-perm-emma",
	})
	if err != nil {
		t.Fatalf("expected CreateMovieNight for permanently-allowed Emma on movie-pg13 to succeed without unlock_title, got %v", err)
	}
	if len(fake.allowCalls) != 0 {
		t.Fatalf("unlock_title=false for permanently-allowed profile MUST NOT call AllowProfileTitle, calls=%v", fake.allowCalls)
	}
	_, _ = svc.CancelMovieNight(ctx, binA.ID, mvnPerm.ID, alexHelper)

	// Start Movie Night ONLY for Emma with unlock_title=false (Leo is NOT selected!):
	mvn1, err := svc.CreateMovieNight(ctx, binA.ID, alexHelper, MovieNightCreateInput{
		MediaItemID:     "movie-101",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
		IdempotencyKey:  "mvn-key-1",
	})
	if err != nil {
		t.Fatalf("CreateMovieNight (no title unlock): %v", err)
	}
	if len(fake.allowCalls) != 0 {
		t.Fatalf("unlock_title=false MUST NOT call AllowProfileTitle, calls=%v", fake.allowCalls)
	}

	// Emma allowed for movie-101; Emma denied for different movie or autoplay; unselected sibling Leo DENIED!
	decEmmaMvn, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "movie-101",
	})
	if decEmmaMvn.Decision != AdmissionDecisionAllow || decEmmaMvn.MatchedException != "movie_night" {
		t.Fatalf("expected Emma allowed for Movie Night movie-101, got %+v", decEmmaMvn)
	}
	decEmmaOther, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1",
	})
	if decEmmaOther.Decision != AdmissionDecisionDeny {
		t.Fatalf("Movie Night MUST NOT unlock unrelated titles, got %+v", decEmmaOther)
	}
	decLeoUnselected, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-leo", MediaItemID: "movie-101",
	})
	if decLeoUnselected.Decision != AdmissionDecisionDeny {
		t.Fatalf("unselected sibling Leo MUST stay under normal bedtime rules, got %+v", decLeoUnselected)
	}
	_, _ = svc.CancelMovieNight(ctx, binA.ID, mvn1.ID, alexHelper)

	// Start Movie Night for BOTH Emma (has permanent PG-13 grant!) and Leo (no grant!) with unlock_title=true:
	mvn2, err := svc.CreateMovieNight(ctx, binA.ID, alexHelper, MovieNightCreateInput{
		MediaItemID:     "movie-pg13",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-emma"}, {UserID: 2, ProfileID: "p-leo"}},
		DurationMinutes: 150,
		UnlockTitle:     true,
		IdempotencyKey:  "mvn-key-2",
	})
	if err != nil {
		t.Fatalf("CreateMovieNight (unlock_title=true): %v", err)
	}
	// Leo MUST have received temporary AllowProfileTitle; Emma already had permanent grant!
	fake.mu.Lock()
	leoAllowedNow := fake.allowedTitles["2:p-leo"]["movie-pg13"]
	emmaAllowedNow := fake.allowedTitles["2:p-emma"]["movie-pg13"]
	fake.mu.Unlock()
	if !leoAllowedNow || !emmaAllowedNow {
		t.Fatalf("expected both Emma and Leo allowed for Jurassic Park during Movie Night")
	}

	// Cancel Movie Night -> revokes Leo's temporary title pass, PRESERVES Emma's pre-existing permanent grant!
	if _, err := svc.CancelMovieNight(ctx, binA.ID, mvn2.ID, sarah); err != nil {
		t.Fatalf("CancelMovieNight: %v", err)
	}
	fake.mu.Lock()
	leoAllowedAfter := fake.allowedTitles["2:p-leo"]["movie-pg13"]
	emmaAllowedAfter := fake.allowedTitles["2:p-emma"]["movie-pg13"]
	fake.mu.Unlock()
	if leoAllowedAfter {
		t.Fatalf("Leo's temporary Movie Night title pass MUST be revoked on cancel")
	}
	if !emmaAllowedAfter {
		t.Fatalf("Emma's pre-existing PERMANENT title permission MUST be preserved when Movie Night is cancelled!")
	}

	// Capability flag truthfulness: default false -> set true -> reflected on HouseholdSummary!
	sumDefault, err := svc.GetHouseholdSummary(ctx, binA.ID, sarah)
	if err != nil || sumDefault.Capabilities.FinishEpisodeSupported {
		t.Fatalf("expected FinishEpisodeSupported=false by default, got %+v err=%v", sumDefault.Capabilities, err)
	}
	svc.SetPlaybackAdmissionSupported(true)
	sumEnabled, err := svc.GetHouseholdSummary(ctx, binA.ID, sarah)
	if err != nil || !sumEnabled.Capabilities.FinishEpisodeSupported {
		t.Fatalf("expected FinishEpisodeSupported=true after host capability enabled, got %+v err=%v", sumEnabled.Capabilities, err)
	}
	// Time-expiry verification (HH-03 & HH-09): create fresh exceptions and advance clock past hard end time!
	fexExp, err := svc.CreateFinishCurrentItemException(ctx, binA.ID, alexHelper, FinishCurrentItemCreateInput{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
		MaxEndAt: start.Add(15 * time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("CreateFinishCurrentItemException for expiry test: %v", err)
	}
	mvnExp, err := svc.CreateMovieNight(ctx, binA.ID, alexHelper, MovieNightCreateInput{
		MediaItemID:     "movie-101",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-leo"}},
		DurationMinutes: 60,
		UnlockTitle:     false,
		IdempotencyKey:  "mvn-expiry-test",
	})
	if err != nil {
		t.Fatalf("CreateMovieNight for expiry test: %v", err)
	}
	// Advance clock past FinishCurrentItemException (+20m) -> ep-1 denied, while Leo's 60m Movie Night still active!
	setNow(start.Add(20 * time.Minute))
	decFexExpired, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-living",
	})
	if decFexExpired.Decision != AdmissionDecisionDeny || decFexExpired.ExceptionID == fexExp.ID {
		t.Fatalf("expired FinishCurrentItemException MUST be denied, got %+v", decFexExpired)
	}
	decMvnStillActive, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-leo", MediaItemID: "movie-101",
	})
	if decMvnStillActive.Decision != AdmissionDecisionAllow || decMvnStillActive.ExceptionID != mvnExp.ID {
		t.Fatalf("Movie Night should still be active at +20m, got %+v", decMvnStillActive)
	}
	// Advance clock past Movie Night end (+65m) -> Leo denied automatically!
	setNow(start.Add(65 * time.Minute))
	decMvnExpired, _ := svc.EvaluatePlaybackAdmission(ctx, owner, PlaybackAdmissionRequest{
		UserID: 2, ProfileID: "p-leo", MediaItemID: "movie-101",
	})
	if decMvnExpired.Decision != AdmissionDecisionDeny {
		t.Fatalf("expired Movie Night MUST automatically deny playback, got %+v", decMvnExpired)
	}
}
