package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestContentRatingAllowedMatchesSiloCore(t *testing.T) {
	cases := []struct {
		rating  string
		ceiling string
		want    bool
	}{
		// Empty ceiling allows everything.
		{"NC-17", "", true},
		{"banana", "", true},
		{"", "", true},

		// US tier equivalence (matches Silo Core internal/access/rating.go):
		// TV-Y7 (age 7) belongs to US tier 1 (max age 8) -> permits PG & TV-PG!
		{"PG", "TV-Y7", true},
		{"TV-PG", "TV-Y7", true},
		{"TV-Y7", "PG", true},
		{"PG-13", "TV-Y7", false},
		{"TV-14", "PG-13", true},
		{"PG-13", "PG-13", true},
		{"R", "PG-13", false},
		{"NC-17", "R", true},
		{"TV-MA", "R", true},
		{"R18+", "R", true},

		// Cross-system / international ladders (FSK, BBFC, ACB, country-prefixed, bare ages).
		{"R", "FSK 12", false},
		{"PG-13", "FSK 12", false},
		{"PG", "FSK 12", true},
		{"12A", "FSK 12", true},
		{"15", "FSK 16", true},
		{"PG-13", "FSK 16", true},
		{"TV-MA", "FSK 16", false},
		{"FSK 18", "15", false},
		{"FSK 18", "TV-14", false},
		{"12A", "TV-14", true},
		{"MA15+", "R", true},
		{"15", "PG-13", false},
		{"DE:16", "FSK 16", true},
		{"DE-16", "FSK 12", false},
		{"Rated R for strong language", "FSK 12", false},
		{"Rated PG for mild peril", "TV-Y7", true},

		// Unrated / unrecognized / whitespace-only deny-all ceiling fail closed.
		{"NR", "R", false},
		{"Unrated", "FSK 12", false},
		{"", "FSK 12", false},
		{"banana", "R", false},
		{"R", "NR", false},
		{"R", "banana", false},
		{"G", " ", false},
		{"G", "\t", false},
	}

	for _, tc := range cases {
		if got := contentRatingAllowed(tc.rating, tc.ceiling); got != tc.want {
			t.Errorf("contentRatingAllowed(%q, %q) = %v, want %v", tc.rating, tc.ceiling, got, tc.want)
		}
	}
}

func TestCreateMovieNightRatingGuardParityWithSiloCore(t *testing.T) {
	ctx := context.Background()
	fake := newHHWave4FakeSilo()

	tvy7Cap := "TV-Y7"
	fsk12Cap := "FSK 12"
	fake.profiles[2] = []siloclient.UserProfile{
		{ID: "p-sarah", Name: "Sarah", IsPrimary: true, IsChild: false},
		{ID: "p-y7", Name: "KiddoY7", IsPrimary: false, IsChild: true, MaxContentRating: &tvy7Cap},
		{ID: "p-fsk12", Name: "KiddoFSK12", IsPrimary: false, IsChild: true, MaxContentRating: &fsk12Cap},
	}
	fake.catalogByProf["2:p-sarah"] = []siloclient.CatalogItem{
		{ContentID: "movie-pg", Title: "Galaxy Quest", Type: "movie", Year: 1999, ContentRating: "PG"},
		{ContentID: "movie-r", Title: "Blade Runner 2049", Type: "movie", Year: 2017, ContentRating: "R"},
		{ContentID: "movie-unrated", Title: "Home Video", Type: "movie", Year: 2020, ContentRating: ""},
	}
	fake.allowedTitles["2:p-y7"] = map[string]bool{}
	fake.allowedTitles["2:p-fsk12"] = map[string]bool{}

	srv := httptest.NewServer(fake)
	defer srv.Close()

	svc, err := New(Config{
		SiloBaseURL: srv.URL,
		APIKey:      "silo_test_key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	defer svc.Close()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, Admin: false, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	binA, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Rating Parity Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      5,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	// 1. PG title under TV-Y7 cap: Silo Core permits PG under TV-Y7 (both tier 1 / age 8).
	// Preview MUST NOT require unlock and CreateMovieNight MUST succeed with unlock_title=false.
	prevPG, err := svc.PreviewMovieNight(ctx, binA.ID, sarah, MovieNightPreviewInput{
		MediaItemID:     "movie-pg",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-y7"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
	})
	if err != nil {
		t.Fatalf("PreviewMovieNight PG under TV-Y7: %v", err)
	}
	if len(prevPG.Recipients) != 1 || prevPG.Recipients[0].NeedsTitleUnlock || !prevPG.Recipients[0].AlreadyPermitted {
		t.Fatalf("expected PG under TV-Y7 to be already permitted without unlock, got %+v", prevPG.Recipients)
	}
	mvnPG, err := svc.CreateMovieNight(ctx, binA.ID, sarah, MovieNightCreateInput{
		MediaItemID:     "movie-pg",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-y7"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
		IdempotencyKey:  "parity-pg-tvy7",
	})
	if err != nil {
		t.Fatalf("expected CreateMovieNight PG under TV-Y7 with unlock_title=false to succeed, got %v", err)
	}
	if len(fake.allowCalls) != 0 {
		t.Fatalf("expected 0 AllowProfileTitle calls when unlock_title=false, got %v", fake.allowCalls)
	}
	_, _ = svc.CancelMovieNight(ctx, binA.ID, mvnPG.ID, sarah)

	// 2. R title under FSK 12 cap: Silo Core blocks R (17) under FSK 12 (12).
	// Preview MUST flag NeedsTitleUnlock=true and CreateMovieNight with unlock_title=false MUST reject!
	prevR, err := svc.PreviewMovieNight(ctx, binA.ID, sarah, MovieNightPreviewInput{
		MediaItemID:     "movie-r",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-fsk12"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
	})
	if err != nil {
		t.Fatalf("PreviewMovieNight R under FSK 12: %v", err)
	}
	if len(prevR.Recipients) != 1 || !prevR.Recipients[0].NeedsTitleUnlock || prevR.Recipients[0].AlreadyPermitted {
		t.Fatalf("expected R under FSK 12 to require title unlock, got %+v", prevR.Recipients)
	}
	if _, err := svc.CreateMovieNight(ctx, binA.ID, sarah, MovieNightCreateInput{
		MediaItemID:     "movie-r",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-fsk12"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
		IdempotencyKey:  "parity-r-fsk12-blocked",
	}); err == nil || !strings.Contains(err.Error(), "KiddoFSK12") || !strings.Contains(err.Error(), "FSK 12") {
		t.Fatalf("expected 400 rating-blocked error for KiddoFSK12 (FSK 12) on R title, got err=%v", err)
	}
	if len(fake.allowCalls) != 0 {
		t.Fatalf("rejected FSK 12 Movie Night MUST NOT call AllowProfileTitle, calls=%v", fake.allowCalls)
	}

	// Enabling unlock_title=true allows the R title under FSK 12 via a temporary title pass.
	mvnR, err := svc.CreateMovieNight(ctx, binA.ID, sarah, MovieNightCreateInput{
		MediaItemID:     "movie-r",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-fsk12"}},
		DurationMinutes: 120,
		UnlockTitle:     true,
		IdempotencyKey:  "parity-r-fsk12-unlocked",
	})
	if err != nil {
		t.Fatalf("expected CreateMovieNight R under FSK 12 with unlock_title=true to succeed, got %v", err)
	}
	if len(fake.allowCalls) != 1 {
		t.Fatalf("expected 1 AllowProfileTitle call when unlock_title=true, got %v", fake.allowCalls)
	}
	_, _ = svc.CancelMovieNight(ctx, binA.ID, mvnR.ID, sarah)

	// 3. Unrated title ("") under FSK 12 cap also fails closed cleanly with "(unrated)" in error.
	if _, err := svc.CreateMovieNight(ctx, binA.ID, sarah, MovieNightCreateInput{
		MediaItemID:     "movie-unrated",
		Targets:         []FamilyRoutineTargetInput{{UserID: 2, ProfileID: "p-fsk12"}},
		DurationMinutes: 120,
		UnlockTitle:     false,
		IdempotencyKey:  "parity-unrated-fsk12",
	}); err == nil || !strings.Contains(err.Error(), "(unrated)") {
		t.Fatalf("expected 400 error mentioning (unrated) for unrated title under FSK 12, got err=%v", err)
	}
}

func TestBroadcastAndSessionMessagesHonorConfiguredTerminology(t *testing.T) {
	ctx := context.Background()

	type capturedMessage struct {
		SessionID string
		Title     string
		Message   string
	}
	var (
		mu       sync.Mutex
		captured []capturedMessage
	)

	fake := newHHWave4FakeSilo()
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID:   "sess-live-1",
			UserID:      "2",
			Username:    "sarah",
			ProfileID:   "p-emma",
			ProfileName: "Emma",
			MediaTitle:  "Galaxy Quest",
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v2/admin/sessions/") && strings.HasSuffix(r.URL.Path, "/message") {
			sid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v2/admin/sessions/"), "/message")
			var body struct {
				Title   string `json:"title"`
				Message string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			captured = append(captured, capturedMessage{
				SessionID: sid,
				Title:     body.Title,
				Message:   body.Message,
			})
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fake.ServeHTTP(w, r)
	}))
	defer srv.Close()

	svc, err := New(Config{
		SiloBaseURL: srv.URL,
		APIKey:      "silo_test_key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	defer svc.Close()

	owner := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, Admin: false, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}

	binA, err := svc.CreateBin(ctx, owner, BinInput{
		Name:             "Broadcast Terms Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      5,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	assertTitles := func(wantTitle string) {
		t.Helper()
		mu.Lock()
		captured = nil
		mu.Unlock()

		// 1. Broadcast
		res, err := svc.BroadcastBinMessage(ctx, binA.ID, sarah, BinBroadcastInput{Message: "Dinner soon!"})
		if err != nil || res.Sent != 1 {
			t.Fatalf("BroadcastBinMessage (want %q): res=%+v err=%v", wantTitle, res, err)
		}
		// 2. Direct session message
		if err := svc.MessageBinSession(ctx, binA.ID, "sess-live-1", "Direct hello!", sarah); err != nil {
			t.Fatalf("MessageBinSession (want %q): %v", wantTitle, err)
		}
		// 3. Quick-action add_time toast
		if _, err := svc.ExecuteHouseholdQuickAction(ctx, binA.ID, sarah, HouseholdQuickActionInput{
			UserID:    2,
			ProfileID: "p-emma",
			Action:    "add_time",
			Minutes:   15,
		}); err != nil {
			t.Fatalf("ExecuteHouseholdQuickAction add_time (want %q): %v", wantTitle, err)
		}

		mu.Lock()
		got := append([]capturedMessage(nil), captured...)
		mu.Unlock()
		if len(got) != 3 {
			t.Fatalf("expected 3 session messages (broadcast, direct, quick-action), got %d: %+v", len(got), got)
		}
		for i, m := range got {
			if m.Title != wantTitle {
				t.Errorf("message[%d] (%q) title = %q, want %q", i, m.Message, m.Title, wantTitle)
			}
		}
	}

	// Default preset: Silo Farm -> "Bin Steward"
	assertTitles("Bin Steward")

	// Generic preset -> "Bin Manager"
	if _, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{
		Preset: store.TerminologyPresetGeneric,
	}, owner); err != nil {
		t.Fatalf("UpdateTerminology generic: %v", err)
	}
	assertTitles("Bin Manager")

	// Custom preset -> custom ManagerRole ("Crew Captain")
	if _, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{
		Preset:     store.TerminologyPresetCustom,
		BasePreset: store.TerminologyPresetGeneric,
		Custom: store.TerminologyTerms{
			ManagerRole: "Crew Captain",
		},
	}, owner); err != nil {
		t.Fatalf("UpdateTerminology custom: %v", err)
	}
	assertTitles("Crew Captain")
}
