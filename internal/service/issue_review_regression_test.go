package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestAdmissionQuotaSnapshotFreshness(t *testing.T) {
	now := time.Date(2050, 7, 11, 12, 0, 0, 0, time.UTC)
	rule := store.TimeRule{ID: "quota", Enabled: true, ScopeKind: "profile", TargetUserID: 2, TargetProfileID: "child", Timezone: "UTC", DailyLimitMinutes: 60, WeeklyLimitMinutes: 300}
	for _, tc := range []struct {
		name      string
		at        time.Time
		day, week string
		degraded  bool
	}{
		{name: "cold", degraded: true},
		{"fresh", now, "2050-07-11", "2050-07-11", false},
		{"stale", now.Add(-10 * time.Minute), "2050-07-11", "2050-07-11", true},
		{"day rollover", now, "2050-07-10", "2050-07-11", true},
		{"week rollover", now, "2050-07-11", "2050-07-04", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{}
			if !tc.at.IsZero() {
				svc.recordKnownRuleUsage(rule.ID, tc.day, tc.week, 600, 600, 900, 900, tc.at)
			}
			ev := svc.evaluateRuleFromCachedSnapshot(rule, store.Bin{}, 2, "child", now)
			if ev.historyDegraded != tc.degraded {
				t.Fatalf("historyDegraded = %v, want %v", ev.historyDegraded, tc.degraded)
			}
		})
	}
}

func TestAdmissionDoesNotChargeUnrelatedLiveSample(t *testing.T) {
	now := time.Date(2050, 7, 11, 12, 0, 0, 0, time.UTC)
	svc := &Service{}
	rule := store.TimeRule{ID: "quota", Enabled: true, ScopeKind: "user", TargetUserID: 2, Timezone: "UTC", DailyLimitMinutes: 60, DeviceFilterMode: "include", DevicePatterns: []string{"tv"}}
	svc.recordKnownRuleUsage(rule.ID, "2050-07-11", "2050-07-11", 0, 0, 0, 0, now)
	// The aggregate evaluator excluded this mobile session; raw tracking has no device metadata.
	svc.liveTracked["phone"] = liveWatchSample{UserID: 2, ProfileID: "child", AccumulatedSec: 7200}
	ev := svc.evaluateRuleFromCachedSnapshot(rule, store.Bin{}, 2, "child", now)
	if ev.rawDailyExceeded || ev.usedTodaySec != 0 {
		t.Fatalf("unrelated live session charged to TV rule: %+v", ev)
	}
}

func TestAdmissionEnforcesTranscodeOnlySchedule(t *testing.T) {
	now := time.Date(2050, 7, 11, 21, 0, 0, 0, time.UTC)
	svc, _, bin, _, _, _ := setupHHWave4TestEnv(t, now)
	owner := Viewer{UserID: 1, Admin: true, ProfilePrimary: true}
	_, err := svc.CreateTimeRule(context.Background(), bin.ID, owner, TimeRuleInput{
		Name: "Transcode bedtime", Enabled: true, Timezone: "UTC", ScopeKind: "profile", TargetUserID: 2, TargetProfileID: "p-emma", EnforcementMode: "transcode_only",
		AllowedWindows: []store.ScheduleWindow{{Days: []int{0, 1, 2, 3, 4, 5, 6}, StartTime: "07:00", EndTime: "20:00"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, transcoding := range []bool{false, true} {
		got, err := svc.EvaluatePlaybackAdmission(context.Background(), owner, PlaybackAdmissionRequest{UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", IsTranscoding: transcoding})
		if err != nil {
			t.Fatal(err)
		}
		want := AdmissionDecisionAllow
		if transcoding {
			want = AdmissionDecisionDeny
		}
		if got.Decision != want {
			t.Fatalf("transcoding=%v: got %+v, want %s", transcoding, got, want)
		}
	}
}

func TestFinishExceptionRequiresPlayerBinding(t *testing.T) {
	now := time.Now().UTC()
	for _, ex := range []store.FinishCurrentItemException{
		{ProfileID: "child", PlaybackLineageID: "lineage"},
		{ProfileID: "child", SessionID: "session"},
		{ProfileID: "child", DeviceID: "tv"},
	} {
		ex.UserID, ex.MediaItemID, ex.Status, ex.MaxEndAt = 2, "episode", store.FinishExceptionStatusActive, now.Add(time.Hour)
		if _, ok := matchFinishExceptionForPlayback(store.Bin{FinishExceptions: []store.FinishCurrentItemException{ex}}, 2, "child", "episode", "", "", "", false, now); ok {
			t.Fatalf("missing player binding matched %+v", ex)
		}
	}
}

func TestPlaybackCompletionCannotConsumeOtherPlayerExceptions(t *testing.T) {
	now := time.Date(2050, 7, 11, 21, 0, 0, 0, time.UTC)
	svc, _, bin, _, _, _ := setupHHWave4TestEnv(t, now)
	owner := Viewer{UserID: 1, Admin: true, ProfilePrimary: true}
	for _, pid := range []string{"p-emma", "p-leo"} {
		_, err := svc.CreateFinishCurrentItemException(context.Background(), bin.ID, owner, FinishCurrentItemCreateInput{
			UserID: 2, ProfileID: pid, MediaItemID: "ep-1", DeviceID: "tv-" + pid, DurationMinutes: 20,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, req := range []PlaybackCompleteRequest{
		{UserID: 2, MediaItemID: "ep-1"},
		{UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1"},
		{UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-p-leo"},
	} {
		got, err := svc.CompletePlaybackAdmission(context.Background(), owner, req)
		if err != nil || got.ConsumedCount != 0 {
			t.Fatalf("incomplete/wrong identity consumed exceptions: %+v err=%v", got, err)
		}
	}
	req := PlaybackCompleteRequest{UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1", DeviceID: "tv-p-emma"}
	got, err := svc.CompletePlaybackAdmission(context.Background(), owner, req)
	if err != nil || got.ConsumedCount != 1 {
		t.Fatalf("expected exactly Emma's exception consumed: %+v %v", got, err)
	}
	got, err = svc.CompletePlaybackAdmission(context.Background(), owner, req)
	if err != nil || got.ConsumedCount != 0 {
		t.Fatalf("duplicate completion must not consume sibling: %+v %v", got, err)
	}
}

func TestDiagnosticRedactionStructuredSecrets(t *testing.T) {
	for _, in := range []string{
		`{"api_key": "sensitive-value", "password": "secret with spaces", "cookie": "one=sensitive-value; two=sensitive-value"}`,
		"Cookie: one=sensitive-value; two=sensitive-value\nPlayback stopped",
		"Authorization: Basic sensitive-value\nPlayback stopped",
		`{"Authorization": "Basic sensitive-value"}`,
		"https://example.test/help#sensitive-value",
		"HTTPS://example.test/help?opaque=sensitive-value",
	} {
		out := redactDiagnosticText(in, nil)
		if strings.Contains(out, "sensitive-value") || strings.Contains(out, "secret with spaces") {
			t.Errorf("secret survived: %q -> %q", in, out)
		}
	}
}

func TestShelfPreviewDoesNotInventAccessFromCatalogSample(t *testing.T) {
	fake := newHHWave3FakeSilo()
	fake.collections["2:p-sarah"] = []siloclient.PersonalCollection{{ID: "source", ProfileID: "p-sarah", CreatorProfileID: "p-sarah", Name: "Picks", CollectionType: "manual", ItemCount: 1}}
	fake.collectionItems["source"] = []siloclient.ProfileCollectionItem{{ID: "not-in-sample", Title: "Missing from sample"}}
	svc, _, bin := newHHWave3Harness(t, fake, time.Now().UTC())
	manager := Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}
	in := FamilyShelfPreviewInput{SourceCollectionID: "source", TargetScopeKind: "bin"}
	for _, hasSample := range []bool{false, true} {
		if hasSample {
			fake.catalogByProf["3:p-alex"] = []siloclient.CatalogItem{{ContentID: "unrelated", Title: "Another movie"}}
		}
		preview, err := svc.PreviewFamilyShelf(context.Background(), bin.ID, manager, in)
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range preview.AffectedPeople {
			if rec.IncludedCount != 0 || rec.SkippedCount != 0 {
				t.Errorf("sample=%v: unverified title counted as accessible/blocked: %+v", hasSample, rec)
			}
		}
	}
	_, err := svc.ShareFamilyShelf(context.Background(), bin.ID, manager, FamilyShelfShareInput{FamilyShelfPreviewInput: in, ExpectedPreviewVersion: "outdated-preview"})
	var svcErr *Error
	if !errors.As(err, &svcErr) || svcErr.Status != http.StatusConflict {
		t.Fatalf("stale preview must be rejected before mutation, got %v", err)
	}
}

func TestFinishGrantRejectsContradictorySessionIdentity(t *testing.T) {
	svc, fake, bin, _, _, _ := setupHHWave4TestEnv(t, time.Now().UTC())
	fake.sessions = []siloclient.PlaybackSession{{SessionID: "active", UserID: "2", ProfileID: "p-emma", DeviceID: "tv", MediaItemID: "ep-1", FileDuration: 1800}}
	owner := Viewer{UserID: 1, Admin: true, ProfilePrimary: true}
	for _, input := range []FinishCurrentItemCreateInput{
		{UserID: 2, ProfileID: "p-leo", SessionID: "active", DurationMinutes: 20},
		{UserID: 2, ProfileID: "p-emma", SessionID: "active", MediaItemID: "ep-2", DurationMinutes: 20},
		{UserID: 2, ProfileID: "p-emma", SessionID: "active", DeviceID: "phone", DurationMinutes: 20},
	} {
		if _, err := svc.CreateFinishCurrentItemException(context.Background(), bin.ID, owner, input); err == nil {
			t.Errorf("contradictory session input accepted: %+v", input)
		}
	}
}

func TestAdmissionLookupHonorsCallerDeadline(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer upstream.Close()
	svc, err := New(Config{SiloBaseURL: upstream.URL, APIKey: "test", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	got, err := svc.EvaluatePlaybackAdmission(ctx, Viewer{UserID: 1, Admin: true}, PlaybackAdmissionRequest{UserID: 2, ProfileID: "p-emma", MediaItemID: "ep-1"})
	if err != nil || got.Decision != AdmissionDecisionUnavailable {
		t.Fatalf("expected unavailable: %+v %v", got, err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("admission ignored 50ms caller deadline: %v", elapsed)
	}
}

func TestAdmissionHolidayBudgetNeedsUsageSnapshot(t *testing.T) {
	now := time.Date(2050, 7, 11, 12, 0, 0, 0, time.UTC)
	svc := &Service{}
	rule := store.TimeRule{ID: "schedule-only", Timezone: "UTC", Enabled: true}
	bin := store.Bin{RoutineExceptions: []store.RoutineException{{
		ID: "holiday", Targets: []store.RoutineTarget{{UserID: 2, ProfileID: "child"}},
		Timezone: "UTC", StartDate: "2050-07-11", EndDate: "2050-07-11", OverrideBudget: true, DailyLimitMinutes: 60,
	}}}
	ev := svc.evaluateRuleFromCachedSnapshot(rule, bin, 2, "child", now)
	if !ev.hasDailyCap || !ev.historyDegraded {
		t.Fatalf("new holiday budget must not invent unused allowance: %+v", ev)
	}
}
