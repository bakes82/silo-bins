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
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type recordedSessionMsg struct {
	SessionID string
	Title     string
	Message   string
	Actor     string
}

type recordedTermination struct {
	SessionID string
	Reason    string
	Actor     string
}

type tcFakeSilo struct {
	mu           sync.Mutex
	groups       map[int64]siloclient.AccessGroup
	users        map[int]siloclient.AdminUser
	profiles     map[int][]siloclient.UserProfile
	sessions     []siloclient.PlaybackSession
	history      []siloclient.PlaybackHistoryEntry
	historyPageN int // optional page size for pagination tests; 0 = all on 1 page
	messages     []recordedSessionMsg
	terminations []recordedTermination
	autoRemove   bool // if true, TerminateSession removes session from sessions list
}

func newTCFakeSilo() *tcFakeSilo {
	g10 := "10"
	g11 := "11"
	g20 := "20"
	p10 := "10"
	return &tcFakeSilo{
		groups: map[int64]siloclient.AccessGroup{
			10: {ID: "10", Name: "Household Bin", GroupMaxStreams: 6, MaxStreams: 4, MaxProfiles: 5},
			11: {ID: "11", ParentGroupID: &p10, Name: "Kids Sub-Bin", GroupMaxStreams: 2, MaxStreams: 1, MaxProfiles: 3},
			20: {ID: "20", Name: "Friends Bin", GroupMaxStreams: 4, MaxStreams: 2, MaxProfiles: 3},
		},
		users: map[int]siloclient.AdminUser{
			1: {ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
			2: {ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10},
			3: {ID: "3", Username: "kidacct", Role: "user", Enabled: true, AccessGroupID: &g11},
			4: {ID: "4", Username: "alex", Role: "user", Enabled: true, AccessGroupID: &g20},
		},
		profiles: map[int][]siloclient.UserProfile{
			2: {
				{ID: "p-sarah", Name: "Sarah", IsPrimary: true},
				{ID: "p-leo", Name: "Leo", IsPrimary: false, IsChild: true},
			},
			3: {
				{ID: "p-maya", Name: "Maya", IsPrimary: true, IsChild: true},
			},
			4: {
				{ID: "p-alex", Name: "Alex", IsPrimary: true},
			},
		},
	}
}

func (f *tcFakeSilo) handler() http.Handler {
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
				_ = json.NewEncoder(w).Encode(u)
			case len(parts) == 2 && parts[1] == "profiles" && r.Method == http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"items": f.profiles[uid]})
			default:
				w.WriteHeader(http.StatusNotFound)
			}

		case r.Method == http.MethodGet && p == "/api/v2/admin/sessions":
			items := make([]siloclient.PlaybackSession, len(f.sessions))
			copy(items, f.sessions)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/message"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/message")
			var body struct {
				Title   string `json:"title"`
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if sid == "00000000-0000-0000-0000-000000000000" && strings.TrimSpace(body.Message) == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.messages = append(f.messages, recordedSessionMsg{
				SessionID: sid,
				Title:     body.Title,
				Message:   body.Message,
				Actor:     r.Header.Get(siloclient.HeaderActingOnBehalfOf),
			})
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
			sid := strings.TrimSuffix(strings.TrimPrefix(p, "/api/v2/admin/sessions/"), "/terminate")
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.terminations = append(f.terminations, recordedTermination{
				SessionID: sid,
				Reason:    body.Reason,
				Actor:     r.Header.Get(siloclient.HeaderActingOnBehalfOf),
			})
			if f.autoRemove {
				kept := f.sessions[:0]
				for _, s := range f.sessions {
					if s.SessionID != sid {
						kept = append(kept, s)
					}
				}
				f.sessions = kept
			}
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && p == "/api/v2/admin/playback-history":
			q := r.URL.Query()
			filterUID := q.Get("user_id")
			filterPID := q.Get("profile_id")
			endedAfterStr := q.Get("ended_after")
			var endedAfter time.Time
			if endedAfterStr != "" {
				endedAfter, _ = time.Parse(time.RFC3339, endedAfterStr)
			}

			filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(f.history))
			for _, h := range f.history {
				if filterUID != "" && h.UserID != filterUID {
					continue
				}
				if filterPID != "" && h.ProfileID != filterPID {
					continue
				}
				if !endedAfter.IsZero() {
					if t, err := time.Parse(time.RFC3339Nano, h.EndedAt); err == nil && t.Before(endedAfter) {
						continue
					}
				}
				filtered = append(filtered, h)
			}

			startIdx := 0
			if cur := q.Get("cursor"); cur != "" {
				startIdx, _ = strconv.Atoi(cur)
			}
			endIdx := len(filtered)
			hasMore := false
			nextCursor := ""
			if f.historyPageN > 0 && startIdx+f.historyPageN < len(filtered) {
				endIdx = startIdx + f.historyPageN
				hasMore = true
				nextCursor = strconv.Itoa(endIdx)
			}
			if startIdx > len(filtered) {
				startIdx = len(filtered)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": filtered[startIdx:endIdx],
				"page": map[string]any{
					"has_more":    hasMore,
					"next_cursor": nextCursor,
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (f *tcFakeSilo) resetRecorded() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = nil
	f.terminations = nil
}

func (f *tcFakeSilo) snapshotMessages() []recordedSessionMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedSessionMsg, len(f.messages))
	copy(out, f.messages)
	return out
}

func (f *tcFakeSilo) snapshotTerminations() []recordedTermination {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedTermination, len(f.terminations))
	copy(out, f.terminations)
	return out
}

func setupTCService(t *testing.T, now time.Time) (*Service, *tcFakeSilo, store.Bin, store.Bin, func(time.Time)) {
	t.Helper()
	fake := newTCFakeSilo()
	ts := httptest.NewServer(fake.handler())
	t.Cleanup(ts.Close)

	svc, err := New(Config{
		SiloBaseURL: ts.URL,
		APIKey:      "scoped-test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	var clkMu sync.Mutex
	curNow := now
	svc.setClock(func() time.Time {
		clkMu.Lock()
		defer clkMu.Unlock()
		return curNow
	})
	setNow := func(next time.Time) {
		clkMu.Lock()
		curNow = next
		clkMu.Unlock()
	}

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin1, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:             "Household Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bin2, err := svc.CreateBin(context.Background(), owner, BinInput{
		Name:             "Friends Bin",
		AccessGroupID:    20,
		ManagerUserIDs:   []int{4},
		MaxAccounts:      4,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, fake, bin1, bin2, setNow
}

func float64Ptr(v float64) *float64 { return &v }

func TestScheduleWindowsEvaluation(t *testing.T) {
	// Empty windows => always allowed.
	ev := evaluateSchedule(nil, "UTC", time.Date(2026, 7, 7, 15, 0, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != -1 || ev.NextWindowChange != "Always allowed" {
		t.Fatalf("empty windows eval = %+v", ev)
	}

	// Weekday window 07:00-20:30 Mon-Fri in UTC.
	weekdayWin := []store.ScheduleWindow{
		{Days: []int{1, 2, 3, 4, 5}, StartTime: "07:00", EndTime: "20:30"},
	}

	// Tuesday 19:00 UTC => inside, 90m until close.
	ev = evaluateSchedule(weekdayWin, "UTC", time.Date(2026, 7, 7, 19, 0, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != 90 || ev.NextWindowChange != "Closes at 8:30 PM" {
		t.Fatalf("tuesday 19:00 = %+v", ev)
	}

	// Tuesday 21:00 UTC => outside, opens tomorrow 7:00 AM (<24h).
	ev = evaluateSchedule(weekdayWin, "UTC", time.Date(2026, 7, 7, 21, 0, 0, 0, time.UTC))
	if ev.InAllowedWindow || ev.NextWindowChange != "Opens at 7:00 AM" {
		t.Fatalf("tuesday 21:00 = %+v", ev)
	}

	// Saturday 10:00 UTC => outside, opens Mon 7:00 AM (>24h).
	ev = evaluateSchedule(weekdayWin, "UTC", time.Date(2026, 7, 11, 10, 0, 0, 0, time.UTC))
	if ev.InAllowedWindow || ev.NextWindowChange != "Opens Mon 7:00 AM" {
		t.Fatalf("saturday 10:00 = %+v", ev)
	}

	// Overnight window: Fri & Sat 20:00-02:00 (wraps past midnight!).
	overnight := []store.ScheduleWindow{
		{Days: []int{5, 6}, StartTime: "20:00", EndTime: "02:00"},
	}
	// Friday July 10, 2026 23:30 UTC => inside, 150m left, closes at 2:00 AM.
	ev = evaluateSchedule(overnight, "UTC", time.Date(2026, 7, 10, 23, 30, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != 150 || ev.NextWindowChange != "Closes at 2:00 AM" {
		t.Fatalf("friday 23:30 overnight = %+v", ev)
	}
	// Saturday July 11, 2026 01:15 UTC (post-midnight portion of Friday's window) => inside, 45m left.
	ev = evaluateSchedule(overnight, "UTC", time.Date(2026, 7, 11, 1, 15, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != 45 || ev.NextWindowChange != "Closes at 2:00 AM" {
		t.Fatalf("saturday 01:15 overnight = %+v", ev)
	}
	// Saturday July 11, 2026 02:30 UTC => outside, opens at 8:00 PM.
	ev = evaluateSchedule(overnight, "UTC", time.Date(2026, 7, 11, 2, 30, 0, 0, time.UTC))
	if ev.InAllowedWindow || ev.NextWindowChange != "Opens at 8:00 PM" {
		t.Fatalf("saturday 02:30 overnight = %+v", ev)
	}
	// Sunday July 12, 2026 01:30 UTC (post-midnight portion of Saturday's window) => inside, 30m left.
	ev = evaluateSchedule(overnight, "UTC", time.Date(2026, 7, 12, 1, 30, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != 30 {
		t.Fatalf("sunday 01:30 overnight = %+v", ev)
	}
	// Monday July 13, 2026 01:00 UTC (Sunday not enabled) => outside.
	ev = evaluateSchedule(overnight, "UTC", time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC))
	if ev.InAllowedWindow {
		t.Fatalf("monday 01:00 overnight should be outside: %+v", ev)
	}

	// IANA Timezone handling: America/New_York (EDT = UTC-4 in July).
	// 2026-07-08 00:00 UTC is Tuesday 2026-07-07 20:00 EDT => 30m before 20:30 close!
	ev = evaluateSchedule(weekdayWin, "America/New_York", time.Date(2026, 7, 8, 0, 0, 0, 0, time.UTC))
	if !ev.InAllowedWindow || ev.MinutesUntilClose != 30 || ev.NextWindowChange != "Closes at 8:30 PM" {
		t.Fatalf("America/New_York 20:00 EDT = %+v", ev)
	}
	// 2026-07-08 01:00 UTC is Tuesday 2026-07-07 21:00 EDT => outside window!
	ev = evaluateSchedule(weekdayWin, "America/New_York", time.Date(2026, 7, 8, 1, 0, 0, 0, time.UTC))
	if ev.InAllowedWindow || ev.NextWindowChange != "Opens at 7:00 AM" {
		t.Fatalf("America/New_York 21:00 EDT = %+v", ev)
	}
}

func TestWatchTimeAggregationDailyWeekendWeeklyAndLiveSessions(t *testing.T) {
	// Wednesday July 8, 2026 15:00 UTC (Monday of that week is July 6, 2026).
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Force multi-page history pagination (2 entries per page) to also verify cursor paging.
	fake.historyPageN = 2
	fake.history = []siloclient.PlaybackHistoryEntry{
		// Previous week (Sunday July 5) -> excluded from both daily and weekly.
		{
			SessionID: "h-prev-week", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-05T14:00:00Z", EndedAt: "2026-07-05T15:00:00Z",
			PlayedSeconds: float64Ptr(3600),
		},
		// Earlier this week (Monday July 6) -> 40m in weekly, 0 in daily.
		{
			SessionID: "h-mon", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-06T16:00:00Z", EndedAt: "2026-07-06T16:40:00Z",
			PlayedSeconds: float64Ptr(2400),
		},
		// Today with PlayedSeconds=nil -> falls back to EndedAt - StartedAt = 15m.
		{
			SessionID: "h-today-fallback", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T10:00:00Z", EndedAt: "2026-07-08T10:15:00Z",
			PlayedSeconds: nil,
		},
		// Today with PlayedSeconds=600 (10m watched even though span was 30m).
		{
			SessionID: "h-today-measured", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T11:00:00Z", EndedAt: "2026-07-08T11:30:00Z",
			PlayedSeconds: float64Ptr(600),
		},
		// Today on OTHER profile (Sarah) -> excluded from Leo's profile-scoped rule!
		{
			SessionID: "h-sarah", UserID: "2", ProfileID: "p-sarah",
			StartedAt: "2026-07-08T12:00:00Z", EndedAt: "2026-07-08T13:00:00Z",
			PlayedSeconds: float64Ptr(3600),
		},
	}

	// Active live sessions:
	// - sess-leo-live: unpaused, started 20m ago => +20m live!
	// - sess-leo-paused: paused, started 30m ago => +0m (paused ignored!).
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-leo-live", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Bluey", StartedAt: baseNow.Add(-20 * time.Minute).Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 1200, FileDuration: 1800,
		},
		{
			SessionID: "sess-leo-paused", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Paused Movie", StartedAt: baseNow.Add(-30 * time.Minute).Format(time.RFC3339),
			IsPaused: true, PositionSeconds: 100, FileDuration: 5400,
		},
	}

	created, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                "Leo Daily & Weekly",
		Enabled:             true,
		Timezone:            "UTC",
		ScopeKind:           "profile",
		TargetUserID:        2,
		TargetProfileID:     "p-leo",
		DailyLimitMinutes:   60,
		WeekendLimitMinutes: 120,
		WeeklyLimitMinutes:  300,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}

	// Expected today: 15m (fallback) + 10m (measured) + 20m (live unpaused) + 0m (paused) = 45m.
	// Expected week: 40m (Mon) + 45m (today) = 85m.
	if created.UsedTodayMinutes != 45 {
		t.Fatalf("UsedTodayMinutes = %v, want 45", created.UsedTodayMinutes)
	}
	if created.EffectiveTodayLimitMinutes != 60 {
		t.Fatalf("EffectiveTodayLimitMinutes = %d, want 60", created.EffectiveTodayLimitMinutes)
	}
	if created.RemainingTodayMinutes == nil || *created.RemainingTodayMinutes != 15 {
		t.Fatalf("RemainingTodayMinutes = %v, want 15", created.RemainingTodayMinutes)
	}
	if created.UsedWeekMinutes != 85 {
		t.Fatalf("UsedWeekMinutes = %v, want 85", created.UsedWeekMinutes)
	}
	if created.RemainingWeekMinutes == nil || *created.RemainingWeekMinutes != 215 {
		t.Fatalf("RemainingWeekMinutes = %v, want 215", created.RemainingWeekMinutes)
	}

	// Advance clock by 5 minutes while sess-leo-live stays unpaused => +5m (50m today).
	setNow(baseNow.Add(5 * time.Minute))
	view, err := svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rules[0].UsedTodayMinutes != 50 {
		t.Fatalf("after +5m unpaused UsedTodayMinutes = %v, want 50", view.Rules[0].UsedTodayMinutes)
	}

	// Pause sess-leo-live and advance 15 minutes => paused time must NOT count!
	fake.mu.Lock()
	fake.sessions[0].IsPaused = true
	fake.mu.Unlock()
	setNow(baseNow.Add(20 * time.Minute))
	view, err = svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rules[0].UsedTodayMinutes != 50 {
		t.Fatalf("after 15m paused UsedTodayMinutes = %v, want 50 (paused must not count)", view.Rules[0].UsedTodayMinutes)
	}

	// Unpause sess-leo-live at +20m, then advance to +25m => +5m only (55m today).
	fake.mu.Lock()
	fake.sessions[0].IsPaused = false
	fake.mu.Unlock()
	view, err = svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rules[0].UsedTodayMinutes != 50 {
		t.Fatalf("on resume tick UsedTodayMinutes = %v, want 50", view.Rules[0].UsedTodayMinutes)
	}
	setNow(baseNow.Add(25 * time.Minute))
	view, err = svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rules[0].UsedTodayMinutes != 55 {
		t.Fatalf("after +5m post-resume UsedTodayMinutes = %v, want 55", view.Rules[0].UsedTodayMinutes)
	}

	// Move clock to Saturday July 11, 2026 => WeekendLimitMinutes (120m) takes effect!
	fake.mu.Lock()
	fake.sessions = nil
	fake.mu.Unlock()
	setNow(time.Date(2026, 7, 11, 14, 0, 0, 0, time.UTC))
	view, err = svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rules[0].EffectiveTodayLimitMinutes != 120 {
		t.Fatalf("Saturday EffectiveTodayLimitMinutes = %d, want 120", view.Rules[0].EffectiveTodayLimitMinutes)
	}
	if view.Rules[0].RemainingTodayMinutes == nil || *view.Rules[0].RemainingTodayMinutes != 120 {
		t.Fatalf("Saturday RemainingTodayMinutes = %v, want 120", view.Rules[0].RemainingTodayMinutes)
	}
}

func TestSmartWarningDeduplicationExactTimeAndPausedSuppression(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 15m already watched today out of 60m daily limit => 45m remaining.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-1", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T10:00:00Z", EndedAt: "2026-07-08T10:15:00Z",
			PlayedSeconds: float64Ptr(15 * 60),
		},
	}
	// Short 20m episode (fits well within 45m remaining, so no start heads-up).
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-1", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Episode 1", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 20 * 60,
		},
	}

	_, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Limit",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: 45m left => 0 warnings.
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 0 {
		t.Fatalf("expected 0 warnings at 45m left, got res=%+v msgs=%+v", res, fake.snapshotMessages())
	}

	// Advance +30m 10s => 14m 50s left -> crosses 15m milestone once.
	setNow(baseNow.Add(30*time.Minute + 10*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs := fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 1 || !strings.Contains(msgs[0].Message, "15m") {
		t.Fatalf("expected 1 warning at 14m50s left, got res=%+v msgs=%+v", res, msgs)
	}

	// Tick again 30s later (14m 20s left) => must NOT spam 15m again.
	setNow(baseNow.Add(30*time.Minute + 40*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 1 {
		t.Fatalf("15m warning spammed twice! msgs=%+v", fake.snapshotMessages())
	}

	// Advance to 4m 45s left (+40m 15s total elapsed), while PAUSED -> must NOT nag paused stream!
	setNow(baseNow.Add(40*time.Minute + 15*time.Second))
	// First tick unpaused? No, advance while unpaused up to 5m 15s left, then pause at 4m 45s left!
	// Reset by pausing AFTER crossing 4m 45s:
	fake.mu.Lock()
	fake.sessions[0].IsPaused = true
	fake.mu.Unlock()
	// Note: because session became paused on this tick, accumulated stays at 30m 40s (14m 20s left).
	// Instead, let's test paused suppression cleanly by setting history to 55m 15s watched while paused:
	fake.mu.Lock()
	fake.history[0].PlayedSeconds = float64Ptr(24*60 + 35) // 24m35s + 30m40s live = 55m15s => 4m45s left!
	fake.mu.Unlock()

	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 1 {
		t.Fatalf("paused stream must NOT receive countdown warnings! msgs=%+v", fake.snapshotMessages())
	}

	// Unpause stream at 4m 45s left => NOW sends exact-time 4m 45s warning ONCE!
	fake.mu.Lock()
	fake.sessions[0].IsPaused = false
	fake.mu.Unlock()
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs = fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 2 || !strings.Contains(msgs[1].Message, "4m 45s") {
		t.Fatalf("expected exact-time '4m 45s' warning on unpause, got res=%+v msgs=%+v", res, msgs)
	}

	// Tick again 30s later (4m 15s left) => no duplicate!
	setNow(baseNow.Add(40*time.Minute + 45*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 2 {
		t.Fatalf("5m warning spammed twice! msgs=%+v", fake.snapshotMessages())
	}

	// Advance +3m 25s (50s left) => crosses 1m milestone with exact "50s"!
	setNow(baseNow.Add(44*time.Minute + 10*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs = fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 3 || !strings.Contains(msgs[2].Message, "50s") {
		t.Fatalf("expected exact-time '50s' warning at 1m milestone, got res=%+v msgs=%+v", res, msgs)
	}

	// Advance +1m (quota exhausted) => terminates session!
	setNow(baseNow.Add(45*time.Minute + 10*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	terms := fake.snapshotTerminations()
	if res.SessionsStopped != 1 || len(terms) != 1 || !strings.Contains(terms[0].Reason, "Daily watch limit reached (1h)") {
		t.Fatalf("expected quota termination, got res=%+v terms=%+v", res, terms)
	}
}

func TestLateStartExactTimeHeadsUpAndMilestoneSuppression(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// Case 1: Daily budget late start — 55m 40s already watched today, so brand-new session starts with 4m 20s left!
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-earlier", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T12:00:00Z", EndedAt: "2026-07-08T12:55:40Z",
			PlayedSeconds: float64Ptr(55*60 + 40),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-late", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Short Clip", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 180, // 3m clip (< 4m 20s)
		},
	}

	_, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Daily",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: First sight at 4m 20s left => MUST immediately send ONE exact-time heads-up ("4m 20s"), NEVER 15m + 5m!
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs := fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 1 {
		t.Fatalf("expected exactly 1 immediate late-start heads-up, got res=%+v msgs=%+v", res, msgs)
	}
	if !strings.Contains(msgs[0].Message, "4m 20s") || !strings.Contains(msgs[0].Message, "daily limit") {
		t.Fatalf("unexpected late-start message: %q", msgs[0].Message)
	}

	// Tick 2: 30s later (3m 50s left) => 15m and 5m were suppressed, so 0 new messages!
	setNow(baseNow.Add(30 * time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 1 {
		t.Fatalf("expected 15m/5m suppressed after late-start heads-up, got msgs=%+v", fake.snapshotMessages())
	}

	// Tick 3: Advance to 3m 20s elapsed (1m left) => 1m milestone STILL fires normally!
	setNow(baseNow.Add(3*time.Minute + 20*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs = fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 2 || !strings.Contains(msgs[1].Message, "1m") {
		t.Fatalf("expected 1m milestone to still fire after late-start heads-up, got res=%+v msgs=%+v", res, msgs)
	}

	// Case 2: Schedule blackout late start — viewing window ends at 21:00, session starts at 20:55:40 (4m 20s left).
	schedNow := time.Date(2026, 7, 8, 20, 55, 40, 0, time.UTC)
	setNow(schedNow)
	fake.resetRecorded()
	fake.mu.Lock()
	fake.history = nil
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-sched-late", UserID: "3", Username: "kidacct", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Short", StartedAt: schedNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 180,
		},
	}
	fake.mu.Unlock()

	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:          "Kids Bedtime",
		Enabled:       true,
		Timezone:      "UTC",
		ScopeKind:     "sub_group",
		TargetGroupID: 11,
		AllowedWindows: []store.ScheduleWindow{
			{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "21:00"},
		},
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs = fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 1 {
		t.Fatalf("expected 1 schedule late-start notice, got res=%+v msgs=%+v", res, msgs)
	}
	if !strings.Contains(msgs[0].Message, "4m 20s") || !strings.Contains(msgs[0].Message, "9:00 PM") {
		t.Fatalf("unexpected schedule late-start message: %q", msgs[0].Message)
	}
}

func TestTitleLongerThanRemainingBudgetStartHeadsUp(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 22m already watched today out of 60m daily limit => 38m remaining (> 15m max milestone!).
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-earlier", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T10:00:00Z", EndedAt: "2026-07-08T10:22:00Z",
			PlayedSeconds: float64Ptr(22 * 60),
		},
	}
	// Starts a movie with 1h 45m remaining (6300s > 38m budget!).
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-long-movie", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Dune", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 105 * 60,
		},
	}

	_, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Daily",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: Immediately sends ONE heads-up naming remaining budget (38m) AND remaining title runtime (1h 45m)!
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs := fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 1 {
		t.Fatalf("expected 1 start heads-up when title > budget, got res=%+v msgs=%+v", res, msgs)
	}
	if !strings.Contains(msgs[0].Message, "38m") || !strings.Contains(msgs[0].Message, "1h 45m") || !strings.Contains(msgs[0].Message, "daily limit") {
		t.Fatalf("unexpected title-longer heads-up: %q", msgs[0].Message)
	}

	// Tick 2 (1m later, 37m left): does NOT repeat start heads-up!
	setNow(baseNow.Add(1 * time.Minute))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || len(fake.snapshotMessages()) != 1 {
		t.Fatalf("start heads-up should not repeat! msgs=%+v", fake.snapshotMessages())
	}

	// Later at 14m 45s left (+23m 15s elapsed): 15m milestone STILL fires normally!
	setNow(baseNow.Add(23*time.Minute + 15*time.Second))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	msgs = fake.snapshotMessages()
	if res.WarningsSent != 1 || len(msgs) != 2 || !strings.Contains(msgs[1].Message, "15m") {
		t.Fatalf("expected 15m milestone after start heads-up, got res=%+v msgs=%+v", res, msgs)
	}
}

func TestFinishEpisodeGrace(t *testing.T) {
	// 20:01 UTC — 1 minute past 20:00 closing time!
	baseNow := time.Date(2026, 7, 8, 20, 1, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	_, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:      "Bedtime With Grace",
		Enabled:   true,
		Timezone:  "UTC",
		ScopeKind: "bin",
		AllowedWindows: []store.ScheduleWindow{
			{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"},
		},
		FinishEpisodeGraceMin: 10,
	})
	if err != nil {
		t.Fatal(err)
	}

	fake.sessions = []siloclient.PlaybackSession{
		// Session A: unpaused, 8m left (<= 10m grace) => allowed to finish with ONE grace notice!
		{
			SessionID: "sess-grace-ok", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Episode Finale", StartedAt: baseNow.Add(-37 * time.Minute).Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 37 * 60, FileDuration: 45 * 60,
		},
		// Session B: unpaused, 20m left (> 10m grace) => terminated!
		{
			SessionID: "sess-too-long", UserID: "3", Username: "kidacct", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Long Movie", StartedAt: baseNow.Add(-10 * time.Minute).Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 10 * 60, FileDuration: 30 * 60,
		},
		// Session C: paused, 5m left => paused streams never get grace -> terminated!
		{
			SessionID: "sess-paused-cutoff", UserID: "2", Username: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah",
			MediaTitle: "Paused Show", StartedAt: baseNow.Add(-40 * time.Minute).Format(time.RFC3339),
			IsPaused: true, PositionSeconds: 40 * 60, FileDuration: 45 * 60,
		},
	}

	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 2 || res.WarningsSent != 1 {
		t.Fatalf("grace enforcement res = %+v, want 2 stopped and 1 grace notice", res)
	}

	msgs := fake.snapshotMessages()
	if len(msgs) != 1 || msgs[0].SessionID != "sess-grace-ok" || !strings.Contains(msgs[0].Message, "letting this title finish") {
		t.Fatalf("unexpected grace messages: %+v", msgs)
	}
	terms := fake.snapshotTerminations()
	stoppedIDs := map[string]bool{}
	for _, tm := range terms {
		stoppedIDs[tm.SessionID] = true
		if !strings.Contains(tm.Reason, "Viewing hours ended") {
			t.Fatalf("unexpected schedule termination reason: %q", tm.Reason)
		}
	}
	if stoppedIDs["sess-grace-ok"] || !stoppedIDs["sess-too-long"] || !stoppedIDs["sess-paused-cutoff"] {
		t.Fatalf("unexpected stopped sessions: %+v", terms)
	}

	// Second tick: sess-grace-ok must NOT be spammed with grace notice again!
	fake.mu.Lock()
	fake.sessions = fake.sessions[:1]
	fake.mu.Unlock()
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || res.SessionsStopped != 0 {
		t.Fatalf("second tick under grace should send 0 notices and 0 stops, got %+v", res)
	}
}

func TestBonusTimeClearsWarningsPreventsCutoffAndNotifies(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 56m already watched out of 60m => 4m remaining.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-1", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T12:00:00Z", EndedAt: "2026-07-08T12:56:00Z",
			PlayedSeconds: float64Ptr(56 * 60),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-leo", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Episode", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 180,
		},
	}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Daily",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: gets 4m heads-up (suppressing 5m and 15m).
	if _, err := svc.EnforceTimeControls(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.snapshotMessages()) != 1 {
		t.Fatalf("expected 1 warning before bonus, got %+v", fake.snapshotMessages())
	}

	// Grant +30m bonus time!
	bonusStatus, err := svc.GrantTimeRuleBonus(context.Background(), bin1.ID, rule.ID, 30, manager)
	if err != nil {
		t.Fatalf("GrantTimeRuleBonus: %v", err)
	}
	if bonusStatus.EffectiveTodayLimitMinutes != 90 || bonusStatus.BonusMinutes != 30 {
		t.Fatalf("unexpected bonus status: effective=%d bonus=%d", bonusStatus.EffectiveTodayLimitMinutes, bonusStatus.BonusMinutes)
	}
	msgs := fake.snapshotMessages()
	if len(msgs) != 2 || !strings.Contains(msgs[1].Message, "+30m") {
		t.Fatalf("expected bonus notification message, got %+v", msgs)
	}

	// Advance +10m (66m watched > original 60m limit, but < 90m with bonus) => NOT terminated!
	setNow(baseNow.Add(10 * time.Minute))
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 0 {
		t.Fatalf("bonus time should prevent cutoff! res=%+v", res)
	}

	// Advance to +20m elapsed (76m watched, 14m remaining) => 15m milestone fires cleanly again because bonus cleared warnings!
	setNow(baseNow.Add(20 * time.Minute))
	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 1 {
		t.Fatalf("expected 15m warning to fire again after bonus cleared milestones, got res=%+v", res)
	}
}

func TestRemoveAndResetWatchTimeBudget(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 40m watched out of 60m daily limit.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-1", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-08T12:00:00Z", EndedAt: "2026-07-08T12:40:00Z",
			PlayedSeconds: float64Ptr(40 * 60),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-leo", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Movie", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 7200,
		},
	}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Daily",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{15, 5, 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Remove 30m => effective daily cap becomes 30m, which is <= 40m already watched => immediate cutoff!
	docked, err := svc.AdjustTimeRuleBudget(context.Background(), bin1.ID, rule.ID, -30, false, manager)
	if err != nil {
		t.Fatalf("AdjustTimeRuleBudget(-30): %v", err)
	}
	if docked.EffectiveTodayLimitMinutes != 30 || docked.BonusMinutes != -30 || docked.Status != "blocked_quota" {
		t.Fatalf("unexpected docked status: effective=%d bonus=%d status=%q", docked.EffectiveTodayLimitMinutes, docked.BonusMinutes, docked.Status)
	}
	if docked.RemainingTodayMinutes == nil || *docked.RemainingTodayMinutes != 0 {
		t.Fatalf("expected 0m remaining after docking, got %v", docked.RemainingTodayMinutes)
	}
	if terms := fake.snapshotTerminations(); len(terms) != 1 || terms[0].SessionID != "sess-leo" {
		t.Fatalf("expected immediate termination when docked below watched time, got %+v", terms)
	}

	// Docking another 60m clamps cleanly to -60 (effective limit 0m, still blocked_quota — never treated as unlimited!).
	dockedZero, err := svc.AdjustTimeRuleBudget(context.Background(), bin1.ID, rule.ID, -60, false, manager)
	if err != nil {
		t.Fatalf("AdjustTimeRuleBudget(-60): %v", err)
	}
	if dockedZero.EffectiveTodayLimitMinutes != 0 || dockedZero.BonusMinutes != -60 || dockedZero.Status != "blocked_quota" {
		t.Fatalf("expected 0m effective cap and blocked_quota, got effective=%d bonus=%d status=%q", dockedZero.EffectiveTodayLimitMinutes, dockedZero.BonusMinutes, dockedZero.Status)
	}
	if dockedZero.RemainingTodayMinutes == nil || *dockedZero.RemainingTodayMinutes != 0 {
		t.Fatalf("expected non-nil 0m remaining at 0m cap, got %v", dockedZero.RemainingTodayMinutes)
	}

	// Reset restores the base 60m limit cleanly.
	resetStatus, err := svc.AdjustTimeRuleBudget(context.Background(), bin1.ID, rule.ID, 0, true, manager)
	if err != nil {
		t.Fatalf("AdjustTimeRuleBudget(reset): %v", err)
	}
	if resetStatus.EffectiveTodayLimitMinutes != 60 || resetStatus.BonusMinutes != 0 || resetStatus.Status != "ok" {
		t.Fatalf("expected restored 60m limit and ok status, got effective=%d bonus=%d status=%q", resetStatus.EffectiveTodayLimitMinutes, resetStatus.BonusMinutes, resetStatus.Status)
	}
}

func TestFreezeAndUnfreeze(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupTCService(t, baseNow)
	fake.autoRemove = true
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:            "Leo Profile",
		Enabled:         true,
		Timezone:        "UTC",
		ScopeKind:       "profile",
		TargetUserID:    2,
		TargetProfileID: "p-leo",
	})
	if err != nil {
		t.Fatal(err)
	}

	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-leo-active", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Cartoon", StartedAt: baseNow.Format(time.RFC3339), IsPaused: false,
		},
		{
			SessionID: "sess-leo-paused", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Paused Cartoon", StartedAt: baseNow.Format(time.RFC3339), IsPaused: true,
		},
		{
			SessionID: "sess-sarah-other", UserID: "2", Username: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah",
			MediaTitle: "Movie", StartedAt: baseNow.Format(time.RFC3339), IsPaused: false,
		},
	}

	// Freeze for 60 minutes => immediately terminates both Leo sessions (even paused!) and leaves Sarah untouched.
	frozen, err := svc.SetTimeRuleFreeze(context.Background(), bin1.ID, rule.ID, 60, "Homework Pause", manager)
	if err != nil {
		t.Fatalf("SetTimeRuleFreeze: %v", err)
	}
	if !frozen.IsFrozen || frozen.Status != "frozen" || frozen.FreezeReason != "Homework Pause" {
		t.Fatalf("unexpected frozen status: %+v", frozen)
	}
	terms := fake.snapshotTerminations()
	if len(terms) != 2 {
		t.Fatalf("expected 2 terminated sessions on freeze, got %+v", terms)
	}
	for _, tm := range terms {
		if tm.SessionID == "sess-sarah-other" {
			t.Fatalf("freeze must not terminate non-matching profile session!")
		}
		if !strings.Contains(tm.Reason, "Homework Pause") {
			t.Fatalf("expected freeze reason in termination, got %q", tm.Reason)
		}
	}

	// Unfreeze (duration=0) restores normal status and allows new Leo sessions.
	unfrozen, err := svc.SetTimeRuleFreeze(context.Background(), bin1.ID, rule.ID, 0, "", manager)
	if err != nil {
		t.Fatalf("unfreeze: %v", err)
	}
	if unfrozen.IsFrozen || unfrozen.Status != "ok" || unfrozen.FrozenUntil != nil {
		t.Fatalf("unexpected unfrozen status: %+v", unfrozen)
	}

	fake.resetRecorded()
	fake.mu.Lock()
	fake.sessions = append(fake.sessions, siloclient.PlaybackSession{
		SessionID: "sess-leo-resumed", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
		MediaTitle: "Cartoon 2", StartedAt: baseNow.Format(time.RFC3339), IsPaused: false,
	})
	fake.mu.Unlock()
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 0 {
		t.Fatalf("unfrozen rule must not stop sessions! res=%+v", res)
	}

	// Indefinite freeze (duration < 0) sets FrozenUntil far in the future (>= 2100) and immediately stops streams.
	indef, err := svc.SetTimeRuleFreeze(context.Background(), bin1.ID, rule.ID, -1, "Grounded", manager)
	if err != nil {
		t.Fatal(err)
	}
	if !indef.IsFrozen || indef.FrozenUntil == nil || indef.FrozenUntil.UTC().Year() < 2100 {
		t.Fatalf("expected indefinite freeze >= year 2100, got %+v", indef.FrozenUntil)
	}
	if len(fake.snapshotTerminations()) != 1 || fake.snapshotTerminations()[0].SessionID != "sess-leo-resumed" {
		t.Fatalf("expected indefinite freeze to stop active matching session, got %+v", fake.snapshotTerminations())
	}
}

func TestTimeControlsAuthorizationAndMemberHub(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, _, bin1, bin2, _ := setupTCService(t, baseNow)

	bin1ManagerPrimary := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	bin1ManagerSecondary := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-leo", ProfilePrimary: false}
	bin2Manager := Viewer{UserID: 4, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true}
	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: false}

	assertStatus := func(err error, want int) {
		t.Helper()
		var svcErr *Error
		if !errors.As(err, &svcErr) || svcErr.Status != want {
			t.Fatalf("got err=%v, want HTTP %d", err, want)
		}
	}

	// Primary profile manager creates a Bin-wide rule and a Profile rule.
	binRule, err := svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerPrimary, TimeRuleInput{
		Name:              "Family Limit",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "bin",
		DailyLimitMinutes: 180,
	})
	if err != nil {
		t.Fatalf("CreateTimeRule by primary manager failed: %v", err)
	}

	// Silent rule (explicit empty milestones slice) must remain empty, not defaulted to [15, 5, 1].
	silentRule, err := svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerPrimary, TimeRuleInput{
		Name:                  "Leo Quiet",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		DailyLimitMinutes:     60,
		WarnMilestonesMinutes: []int{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(silentRule.WarnMilestonesMinutes) != 0 {
		t.Fatalf("expected empty milestones for silent rule, got %v", silentRule.WarnMilestonesMinutes)
	}

	// Disabled rule must NOT show in MemberHub.
	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerPrimary, TimeRuleInput{
		Name:              "Disabled Rule",
		Enabled:           false,
		Timezone:          "UTC",
		ScopeKind:         "bin",
		DailyLimitMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-primary profile of Bin 1 manager: can READ, but gets 403 on ALL writes!
	if _, err := svc.GetBinTimeControls(context.Background(), bin1.ID, bin1ManagerSecondary); err != nil {
		t.Fatalf("secondary profile read should succeed: %v", err)
	}
	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerSecondary, TimeRuleInput{Name: "X", ScopeKind: "bin"})
	assertStatus(err, http.StatusForbidden)
	_, err = svc.UpdateTimeRule(context.Background(), bin1.ID, binRule.ID, bin1ManagerSecondary, TimeRuleInput{Name: "X", ScopeKind: "bin"})
	assertStatus(err, http.StatusForbidden)
	assertStatus(svc.DeleteTimeRule(context.Background(), bin1.ID, binRule.ID, bin1ManagerSecondary), http.StatusForbidden)
	_, err = svc.GrantTimeRuleBonus(context.Background(), bin1.ID, binRule.ID, 30, bin1ManagerSecondary)
	assertStatus(err, http.StatusForbidden)
	_, err = svc.SetTimeRuleFreeze(context.Background(), bin1.ID, binRule.ID, 30, "no", bin1ManagerSecondary)
	assertStatus(err, http.StatusForbidden)
	_, err = svc.EnforceBinTimeControls(context.Background(), bin1.ID, bin1ManagerSecondary)
	assertStatus(err, http.StatusForbidden)

	// Cross-Bin isolation: Bin 2 manager gets 403 on Bin 1's Time Controls!
	_, err = svc.GetBinTimeControls(context.Background(), bin1.ID, bin2Manager)
	assertStatus(err, http.StatusForbidden)
	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, bin2Manager, TimeRuleInput{Name: "Cross", ScopeKind: "bin"})
	assertStatus(err, http.StatusForbidden)
	_, err = svc.GrantTimeRuleBonus(context.Background(), bin1.ID, binRule.ID, 30, bin2Manager)
	assertStatus(err, http.StatusForbidden)
	_, err = svc.SetTimeRuleFreeze(context.Background(), bin1.ID, binRule.ID, 30, "hack", bin2Manager)
	assertStatus(err, http.StatusForbidden)

	// Cross-Bin target validation: Bin 1 manager cannot target Bin 2 user (#4) or Bin 2 group (#20)!
	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerPrimary, TimeRuleInput{
		Name:         "Cross User",
		Enabled:      true,
		ScopeKind:    "user",
		TargetUserID: 4,
	})
	assertStatus(err, http.StatusForbidden)
	_, err = svc.CreateTimeRule(context.Background(), bin1.ID, bin1ManagerPrimary, TimeRuleInput{
		Name:          "Cross Group",
		Enabled:       true,
		ScopeKind:     "sub_group",
		TargetGroupID: 20,
	})
	assertStatus(err, http.StatusForbidden)

	// MemberHub: Leo sees both Bin-wide rule AND Leo's profile rule (not disabled rule).
	leoHub, err := svc.GetMemberHub(context.Background(), Viewer{
		UserID: 2, UserName: "sarah", ProfileID: "p-leo", AccessGroupID: 10,
	})
	if err != nil {
		t.Fatalf("GetMemberHub(leo): %v", err)
	}
	if len(leoHub.TimeStatuses) != 2 {
		t.Fatalf("Leo MemberHub TimeStatuses = %+v, want 2", leoHub.TimeStatuses)
	}

	// MemberHub: Sarah's primary profile sees only Bin-wide rule (not Leo's profile rule).
	sarahHub, err := svc.GetMemberHub(context.Background(), Viewer{
		UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true, AccessGroupID: 10,
	})
	if err != nil {
		t.Fatalf("GetMemberHub(sarah): %v", err)
	}
	if len(sarahHub.TimeStatuses) != 1 || sarahHub.TimeStatuses[0].RuleName != "Family Limit" {
		t.Fatalf("Sarah MemberHub TimeStatuses = %+v, want [Family Limit]", sarahHub.TimeStatuses)
	}

	// MemberHub on Bin 2 (no rules): TimeStatuses must be non-nil empty slice ([] in JSON).
	alexHub, err := svc.GetMemberHub(context.Background(), Viewer{
		UserID: 4, UserName: "alex", ProfileID: "p-alex", ProfilePrimary: true, AccessGroupID: 20,
	})
	if err != nil {
		t.Fatalf("GetMemberHub(alex): %v", err)
	}
	if alexHub.TimeStatuses == nil || len(alexHub.TimeStatuses) != 0 {
		t.Fatalf("Alex MemberHub TimeStatuses should be non-nil empty slice, got %#v", alexHub.TimeStatuses)
	}

	// Watchdog starts and stops cleanly under -race.
	wdCtx, wdCancel := context.WithCancel(context.Background())
	svc.StartWatchdog(wdCtx, 15*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	wdCancel()
	time.Sleep(25 * time.Millisecond)

	// Admin can delete Bin 1 and its time rules are cleaned up in store.
	if err := svc.DeleteBin(context.Background(), owner, bin1.ID); err != nil {
		t.Fatalf("DeleteBin: %v", err)
	}
	if remaining := svc.store.ListTimeRules(bin1.ID); len(remaining) != 0 {
		t.Fatalf("expected 0 time rules after DeleteBin, got %d", len(remaining))
	}
	_ = bin2
}

func TestSilentRuleWeeklyLimitQuotaGraceAndReconcile(t *testing.T) {
	baseNow := time.Date(2026, 7, 8, 15, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, setNow := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	// 1. Silent rule (empty warn milestones) with weekly limit 100m, 96m already watched earlier this week.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-week", UserID: "2", ProfileID: "p-leo",
			StartedAt: "2026-07-06T12:00:00Z", EndedAt: "2026-07-06T13:36:00Z",
			PlayedSeconds: float64Ptr(96 * 60),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-weekly", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Movie", StartedAt: baseNow.Format(time.RFC3339),
			IsPaused: false, PositionSeconds: 0, FileDuration: 7200,
		},
	}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                  "Leo Weekly Silent",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		WeeklyLimitMinutes:    100,
		WarnMilestonesMinutes: []int{}, // silent mode
		FinishEpisodeGraceMin: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Silent rule with 4m left and 2h movie sends 0 warnings!
	res, err := svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.WarningsSent != 0 || res.SessionsStopped != 0 {
		t.Fatalf("silent rule should send 0 warnings, got %+v", res)
	}

	// Enable finish-episode grace (10m) via UpdateTimeRule and test quota grace when 5m remain in file.
	updated, err := svc.UpdateTimeRule(context.Background(), bin1.ID, rule.ID, manager, TimeRuleInput{
		Name:                  "Leo Weekly With Grace",
		Enabled:               true,
		Timezone:              "UTC",
		ScopeKind:             "profile",
		TargetUserID:          2,
		TargetProfileID:       "p-leo",
		WeeklyLimitMinutes:    100,
		WarnMilestonesMinutes: []int{},
		FinishEpisodeGraceMin: 10,
	})
	if err != nil || updated.FinishEpisodeGraceMin != 10 {
		t.Fatalf("UpdateTimeRule failed: %+v err=%v", updated, err)
	}

	fake.mu.Lock()
	fake.sessions[0].PositionSeconds = 1500
	fake.sessions[0].FileDuration = 1800 // 5m left in file (<= 10m grace)
	fake.mu.Unlock()
	setNow(baseNow.Add(5 * time.Minute)) // 101m used > 100m weekly limit!

	res, err = svc.EnforceTimeControls(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 0 || res.WarningsSent != 1 {
		t.Fatalf("expected quota finish-episode grace to allow finish with 1 notice, got %+v", res)
	}
	if msgs := fake.snapshotMessages(); len(msgs) != 1 || !strings.Contains(msgs[0].Message, "letting this title finish") {
		t.Fatalf("unexpected quota grace message: %+v", msgs)
	}

	// Now make remaining file time 25m (> 10m grace) and run ReconcileAll -> must enforce & terminate with weekly limit reason!
	fake.mu.Lock()
	fake.sessions[0].PositionSeconds = 0
	fake.sessions[0].FileDuration = 1500
	fake.mu.Unlock()
	rec, err := svc.ReconcileAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rec.TimeSessionsStopped != 1 {
		t.Fatalf("expected ReconcileAll to enforce weekly cutoff, got %+v", rec)
	}
	if terms := fake.snapshotTerminations(); len(terms) != 1 || !strings.Contains(terms[0].Reason, "Weekly watch limit reached") {
		t.Fatalf("unexpected weekly termination: %+v", terms)
	}

	// DeleteTimeRule removes the rule cleanly.
	if err := svc.DeleteTimeRule(context.Background(), bin1.ID, rule.ID, manager); err != nil {
		t.Fatalf("DeleteTimeRule: %v", err)
	}
	view, err := svc.GetBinTimeControls(context.Background(), bin1.ID, manager)
	if err != nil || len(view.Rules) != 0 {
		t.Fatalf("expected 0 rules after delete, got %+v err=%v", view.Rules, err)
	}
}

func TestTimeRuleWatchLogAndNotedAdjustments(t *testing.T) {
	baseNow := time.Date(2026, 7, 11, 16, 0, 0, 0, time.UTC) // Saturday
	svc, fake, bin1, _, _ := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:                "Kids Pool",
		Enabled:             true,
		Timezone:            "UTC",
		ScopeKind:           "bin",
		DailyLimitMinutes:   120,
		WeekendLimitMinutes: 180,
	})
	if err != nil {
		t.Fatal(err)
	}

	played30 := 1800.0
	played60 := 3600.0
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-today-1", UserID: "2", Username: "sarah", ProfileID: "p-sarah", ProfileName: "Sarah",
			MediaTitle: "Toy Story", MediaType: "movie", PlayMethod: "direct",
			StartedAt: baseNow.Add(-2 * time.Hour).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-90 * time.Minute).Format(time.RFC3339),
			PlayedSeconds: &played30,
		},
		{
			SessionID: "h-today-2", UserID: "3", Username: "billy", ProfileID: "p-billy", ProfileName: "Billy",
			MediaTitle: "Finding Nemo", MediaType: "movie", PlayMethod: "transcode",
			StartedAt: baseNow.Add(-90 * time.Minute).Format(time.RFC3339),
			EndedAt:   baseNow.Add(-30 * time.Minute).Format(time.RFC3339),
			PlayedSeconds: &played60,
		},
	}

	// Add +30m with note, then remove 1h with note.
	st1, err := svc.AdjustTimeRuleBudgetWithNote(context.Background(), bin1.ID, rule.ID, 30, false, "For cleaning room", manager)
	if err != nil {
		t.Fatalf("Adjust(+30): %v", err)
	}
	if st1.BaseTodayLimitMinutes != 180 || st1.EffectiveTodayLimitMinutes != 210 || len(st1.TodayAdjustments) != 1 || st1.TodayAdjustments[0].Note != "For cleaning room" {
		t.Fatalf("unexpected st1: base=%d eff=%d adjs=%+v", st1.BaseTodayLimitMinutes, st1.EffectiveTodayLimitMinutes, st1.TodayAdjustments)
	}
	if len(st1.MemberUsageToday) != 2 {
		t.Fatalf("expected 2 members in pooled breakdown, got %+v", st1.MemberUsageToday)
	}

	st2, err := svc.AdjustTimeRuleBudgetWithNote(context.Background(), bin1.ID, rule.ID, -60, false, "Failed test", manager)
	if err != nil {
		t.Fatalf("Adjust(-60): %v", err)
	}
	if st2.EffectiveTodayLimitMinutes != 150 || st2.BonusMinutes != -30 {
		t.Fatalf("expected net -30 (eff 150), got eff=%d bonus=%d", st2.EffectiveTodayLimitMinutes, st2.BonusMinutes)
	}

	logView, err := svc.GetTimeRuleLog(context.Background(), bin1.ID, rule.ID, manager)
	if err != nil {
		t.Fatalf("GetTimeRuleLog: %v", err)
	}
	if len(logView.MemberBreakdown) != 2 || logView.MemberBreakdown[0].Username != "kidacct" || logView.MemberBreakdown[0].MinutesToday != 60 {
		t.Fatalf("unexpected member breakdown: %+v", logView.MemberBreakdown)
	}
	if len(logView.WatchLog) != 2 {
		t.Fatalf("expected 2 watch log entries, got %+v", logView.WatchLog)
	}
	if len(logView.Adjustments) != 2 || logView.Adjustments[0].Note != "Failed test" || logView.Adjustments[1].Note != "For cleaning room" {
		t.Fatalf("unexpected adjustments order/notes: %+v", logView.Adjustments)
	}
}

func TestTimeRuleWatchLogOverLimitFlagging(t *testing.T) {
	// Wednesday July 8, 2026 16:00 UTC.
	baseNow := time.Date(2026, 7, 8, 16, 0, 0, 0, time.UTC)
	svc, fake, bin1, _, _ := setupTCService(t, baseNow)
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	rule, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:              "Leo 60m Cap",
		Enabled:           true,
		Timezone:          "UTC",
		ScopeKind:         "profile",
		TargetUserID:      2,
		TargetProfileID:   "p-leo",
		DailyLimitMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}

	fake.history = []siloclient.PlaybackHistoryEntry{
		// Earlier this week (Tuesday July 7) -> IsToday=false, never flagged over daily limit.
		{
			SessionID: "h-yesterday", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Yesterday Ep", MediaType: "episode", PlayMethod: "direct",
			StartedAt:     "2026-07-07T18:00:00Z",
			EndedAt:       "2026-07-07T19:30:00Z",
			PlayedSeconds: float64Ptr(90 * 60),
		},
		// Cross-midnight session (23:45 Jul 7 -> 00:15 Jul 8, 30m total, 15m today-clipped!).
		// Cum today = 15m (<= 60m).
		{
			SessionID: "h-midnight", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Midnight Movie", MediaType: "movie", PlayMethod: "direct",
			StartedAt:     "2026-07-07T23:45:00Z",
			EndedAt:       "2026-07-08T00:15:00Z",
			PlayedSeconds: float64Ptr(30 * 60),
		},
		// Today session 2 (10:00-10:35, 35m). Cum today = 50m (<= 60m).
		{
			SessionID: "h-morning", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Morning Cartoon", MediaType: "episode", PlayMethod: "direct",
			StartedAt:     "2026-07-08T10:00:00Z",
			EndedAt:       "2026-07-08T10:35:00Z",
			PlayedSeconds: float64Ptr(35 * 60),
		},
		// Today session 3 (14:00-14:25, 25m). Cum today = 75m (> 60m) -> CROSSED LIMIT by 15m!
		{
			SessionID: "h-crossed", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Afternoon Show", MediaType: "episode", PlayMethod: "transcode",
			StartedAt:     "2026-07-08T14:00:00Z",
			EndedAt:       "2026-07-08T14:25:00Z",
			PlayedSeconds: float64Ptr(25 * 60),
		},
	}

	// Today live session 4 (started 10m ago, unpaused). Cum today = 85m (already over -> over_limit_by=10m, crossed=false).
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-live-over", UserID: "2", Username: "sarah", ProfileID: "p-leo", ProfileName: "Leo",
			MediaTitle: "Live Episode", MediaType: "episode", PlayMethod: "direct",
			StartedAt: baseNow.Add(-10 * time.Minute).Format(time.RFC3339),
			IsPaused:  false,
		},
	}

	logView, err := svc.GetTimeRuleLog(context.Background(), bin1.ID, rule.ID, manager)
	if err != nil {
		t.Fatalf("GetTimeRuleLog: %v", err)
	}
	if logView.OverLimitSessionsCount != 2 {
		t.Fatalf("OverLimitSessionsCount = %d, want 2", logView.OverLimitSessionsCount)
	}
	if len(logView.WatchLog) != 5 {
		t.Fatalf("expected 5 watch log entries, got %d", len(logView.WatchLog))
	}
	// Display ordering: live session first, then newest finished first.
	if !logView.WatchLog[0].IsLive || logView.WatchLog[0].SessionID != "sess-live-over" {
		t.Fatalf("expected live session first in display order, got %+v", logView.WatchLog[0])
	}

	byID := make(map[string]TimeRuleWatchLogEntry, len(logView.WatchLog))
	for _, e := range logView.WatchLog {
		byID[e.SessionID] = e
	}

	// Yesterday: not today -> zero over-limit fields.
	yest := byID["h-yesterday"]
	if yest.IsToday || yest.CumulativeTodayMinutes != 0 || yest.WentOverLimit || yest.CrossedLimit || yest.OverLimitByMinutes != 0 {
		t.Fatalf("unexpected yesterday entry: %+v", yest)
	}

	// Cross-midnight: clipped to 15m today (under 60m limit).
	mid := byID["h-midnight"]
	if !mid.IsToday || mid.CumulativeTodayMinutes != 15 || mid.WentOverLimit || mid.CrossedLimit || mid.OverLimitByMinutes != 0 {
		t.Fatalf("unexpected cross-midnight entry: %+v", mid)
	}

	// Morning: 15 + 35 = 50m (under 60m limit).
	morn := byID["h-morning"]
	if morn.CumulativeTodayMinutes != 50 || morn.WentOverLimit || morn.CrossedLimit || morn.OverLimitByMinutes != 0 {
		t.Fatalf("unexpected morning entry: %+v", morn)
	}

	// Afternoon: 50 + 25 = 75m (crossed 60m limit by 15m).
	crossed := byID["h-crossed"]
	if crossed.CumulativeTodayMinutes != 75 || !crossed.WentOverLimit || !crossed.CrossedLimit || crossed.OverLimitByMinutes != 15 {
		t.Fatalf("unexpected crossed-limit entry: %+v", crossed)
	}

	// Live session: 75 + 10 = 85m (already over -> WentOverLimit=true, CrossedLimit=false, OverLimitByMinutes=10).
	live := byID["sess-live-over"]
	if live.CumulativeTodayMinutes != 85 || !live.WentOverLimit || live.CrossedLimit || live.OverLimitByMinutes != 10 {
		t.Fatalf("unexpected live over-limit entry: %+v", live)
	}

	// Rule without a daily cap (only weekly cap) must NOT flag daily over-limit sessions.
	weeklyOnly, err := svc.CreateTimeRule(context.Background(), bin1.ID, manager, TimeRuleInput{
		Name:               "Leo Weekly Only",
		Enabled:            true,
		Timezone:           "UTC",
		ScopeKind:          "profile",
		TargetUserID:       2,
		TargetProfileID:    "p-leo",
		WeeklyLimitMinutes: 300,
	})
	if err != nil {
		t.Fatal(err)
	}
	wLog, err := svc.GetTimeRuleLog(context.Background(), bin1.ID, weeklyOnly.ID, manager)
	if err != nil {
		t.Fatal(err)
	}
	if wLog.OverLimitSessionsCount != 0 {
		t.Fatalf("weekly-only rule should have OverLimitSessionsCount=0, got %d", wLog.OverLimitSessionsCount)
	}
	for _, e := range wLog.WatchLog {
		if e.WentOverLimit || e.CrossedLimit || e.CumulativeTodayMinutes != 0 {
			t.Fatalf("weekly-only rule should not set daily over-limit flags: %+v", e)
		}
	}
}
