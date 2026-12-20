package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func assertServiceStatus(t *testing.T, err error, wantStatus int) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with status %d, got nil", wantStatus)
	}
	var svcErr *Error
	if !errors.As(err, &svcErr) {
		t.Fatalf("expected *service.Error with status %d, got %T: %v", wantStatus, err, err)
	}
	if svcErr.Status != wantStatus {
		t.Fatalf("expected status %d, got %d (%s)", wantStatus, svcErr.Status, svcErr.Message)
	}
}

func TestC1_WebhookSSRFAndSanitizedErrors(t *testing.T) {
	// 1. IP classification unit checks.
	disallowedIPs := []string{
		"127.0.0.1", "127.255.255.254", "::1", "::ffff:127.0.0.1",
		"10.0.0.1", "172.16.0.1", "192.168.1.50", "fc00::1", "fd12:3456::1",
		"169.254.169.254", "fe80::1", "100.64.0.1", "100.127.255.254",
		"0.0.0.0", "0.1.2.3", "::", "224.0.0.1", "ff02::1", "255.255.255.255",
		"64:ff9b::127.0.0.1", "::ffff:10.0.0.5",
	}
	for _, raw := range disallowedIPs {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("ParseAddr(%q): %v", raw, err)
		}
		if !isDisallowedWebhookIP(addr) {
			t.Fatalf("expected %s to be disallowed", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		addr, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatalf("ParseAddr(%q): %v", raw, err)
		}
		if isDisallowedWebhookIP(addr) {
			t.Fatalf("expected public IP %s to be allowed", raw)
		}
	}

	// 2. validateWebhookURL blocks private/loopback/internal hosts and embedded userinfo.
	badURLs := []string{
		"http://127.0.0.1:8080/hook",
		"http://[::1]:8080/hook",
		"http://[::ffff:127.0.0.1]/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/internal",
		"http://172.16.5.4/internal",
		"http://192.168.1.1/admin",
		"http://100.64.0.10/cgnat",
		"http://0.0.0.0/zero",
		"http://localhost:9000/hook",
		"https://sub.localhost/hook",
		"https://printer.local/hook",
		"https://metadata.google.internal/hook",
		"http://2130706433/hook",
		"http://0x7f000001/hook",
		"https://user:pass@hooks.example.com/hook",
	}
	svc, err := New(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range badURLs {
		if _, err := svc.validateWebhookURL(u); err == nil {
			t.Fatalf("validateWebhookURL(%q) unexpectedly succeeded", u)
		}
	}
	if _, err := svc.validateWebhookURL("https://hooks.example.com/bin"); err != nil {
		t.Fatalf("validateWebhookURL(public) failed: %v", err)
	}

	// 3. Dial-time SSRF block + sanitized error (no raw IP/port leak).
	localTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer localTarget.Close()

	// Verify DialContext itself blocks 127.0.0.1 with errWebhookBlocked even if URL host check were bypassed.
	safeClient := newSafeWebhookHTTPClient()
	if resp, dialErr := safeClient.Get(localTarget.URL); dialErr == nil {
		resp.Body.Close()
		t.Fatalf("safeClient unexpectedly connected to loopback %s", localTarget.URL)
	} else if !errors.Is(dialErr, errWebhookBlocked) {
		t.Fatalf("expected errWebhookBlocked from DialContext, got: %v", dialErr)
	}

	// Verify sendWebhookHTTP returns sanitized status with zero raw IP/port leak.
	_, res := svc.sendWebhookHTTP(context.Background(), localTarget.URL, "json", webhookMessage{
		Event: "test", Title: "Test", BinName: "Oakwood",
	})
	if res.OK {
		t.Fatalf("expected dial-time block against loopback, got OK: %+v", res)
	}
	if res.Status != "Delivery blocked (private/disallowed host)" {
		t.Fatalf("expected sanitized block status, got %q", res.Status)
	}
	if strings.Contains(res.Status, "127.0.0.1") {
		t.Fatalf("status leaked internal address: %q", res.Status)
	}

	// 4. Redirect blocking (does NOT follow 302 to metadata/loopback).
	redirectFollowed := false
	secretSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectFollowed = true
		w.WriteHeader(http.StatusOK)
	}))
	defer secretSrv.Close()

	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, secretSrv.URL, http.StatusFound)
	}))
	defer redirSrv.Close()

	svc.setAllowPrivateWebhooksForTest(true)
	_, resRedir := svc.sendWebhookHTTP(context.Background(), redirSrv.URL, "json", webhookMessage{
		Event: "test", Title: "Test", BinName: "Oakwood",
	})
	if resRedir.OK {
		t.Fatalf("expected redirect to be blocked, got OK: %+v", resRedir)
	}
	if redirectFollowed {
		t.Fatalf("webhook client followed HTTP redirect!")
	}
	if resRedir.Status != "Delivery blocked (redirect not allowed)" {
		t.Fatalf("expected sanitized redirect status, got %q", resRedir.Status)
	}

	// 5. Sanitized 5xx / 4xx / network error messages.
	srv502 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("SECRET_INTERNAL_STACKTRACE"))
	}))
	defer srv502.Close()
	_, res502 := svc.sendWebhookHTTP(context.Background(), srv502.URL, "json", webhookMessage{
		Event: "test", Title: "Test",
	})
	if res502.OK || res502.Status != "Webhook returned HTTP 5xx" || strings.Contains(res502.Status, "SECRET") {
		t.Fatalf("unexpected 5xx status: %+v", res502)
	}

	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	_, res404 := svc.sendWebhookHTTP(context.Background(), srv404.URL, "json", webhookMessage{
		Event: "test", Title: "Test",
	})
	if res404.OK || res404.Status != "Webhook returned HTTP 4xx" {
		t.Fatalf("unexpected 4xx status: %+v", res404)
	}
}

func TestC2_CoManagerAccountTakeoverBlocked(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name:           "Oakwood Bin",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2, 3}, // sarah + david are co-managers
		MaxAccounts:    8,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Admin creates a timed pass for co-manager david so we can test revoke protection too.
	ms3 := 3
	davidPass, err := svc.CreateBinTimedPass(context.Background(), bin.ID, admin, TimedPassCreateInput{
		UserID: 3, Kind: "policy_boost", DurationHours: 4,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms3},
	})
	if err != nil {
		t.Fatalf("admin CreateBinTimedPass for co-manager: %v", err)
	}

	// Co-manager sarah (2) must NOT be able to mutate co-manager david (3).
	disabled := false
	newPwd := "HackedPass123!"
	_, err = svc.UpdateMember(context.Background(), bin.ID, 3, sarah, MemberUpdateInput{Enabled: &disabled, Password: &newPwd})
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.CreateMemberProfile(context.Background(), bin.ID, 3, sarah, ProfileCreateInput{Name: "Rogue"})
	assertServiceStatus(t, err, http.StatusForbidden)

	newName := "Tampered"
	_, err = svc.UpdateMemberProfile(context.Background(), bin.ID, 3, "p-david", sarah, ProfileUpdateInput{Name: &newName})
	assertServiceStatus(t, err, http.StatusForbidden)

	err = svc.DeleteMemberProfile(context.Background(), bin.ID, 3, "p-david", sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 3, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms3},
	})
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.RevokeBinTimedPass(context.Background(), bin.ID, davidPass.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.UpdateMemberLifecycle(context.Background(), bin.ID, 3, sarah, MemberLifecycleInput{Note: strPtr("tampered")})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Co-manager sarah CAN still manage her own account (2) and non-manager maya (4).
	if _, err := svc.UpdateMemberLifecycle(context.Background(), bin.ID, 2, sarah, MemberLifecycleInput{Note: strPtr("self")}); err != nil {
		t.Fatalf("self update should be allowed: %v", err)
	}
	if _, err := svc.UpdateMemberLifecycle(context.Background(), bin.ID, 4, sarah, MemberLifecycleInput{Note: strPtr("kid")}); err != nil {
		t.Fatalf("non-manager update should be allowed: %v", err)
	}
}

func TestC3_TimedPassReversionSkipsPromotedOrMovedUser(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	curNow := now
	svc.nowFn = func() time.Time { return curNow }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pass 1: policy_boost on maya (4)
	ms2 := 2
	p1, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 1,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms2},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pass 2: title_unlock on maya (4)
	p2, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, ProfileID: "p-maya", Kind: "title_unlock", TitleID: "movie:99", TitleName: "Dune", DurationHours: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Pass 3: policy_boost on david (3)
	ms4 := 4
	p3, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 3, Kind: "policy_boost", DurationHours: 1,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms4},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate maya being promoted to admin and david moving out to group 20.
	fake.mu.Lock()
	u4 := fake.users[4]
	u4.Role = "admin"
	fake.users[4] = u4
	u3 := fake.users[3]
	g20 := "20"
	u3.AccessGroupID = &g20
	fake.users[3] = u3
	putsBefore := len(fake.userPutPayloads)
	disallowsBefore := len(fake.disallowCalls)
	fake.mu.Unlock()

	// Expire all three passes.
	curNow = now.Add(2 * time.Hour)
	reverted := svc.SweepExpiredTimedPasses(context.Background())
	if reverted != 3 {
		t.Fatalf("expected 3 passes processed on expiry, got %d", reverted)
	}

	fake.mu.Lock()
	putsAfter := len(fake.userPutPayloads)
	disallowsAfter := len(fake.disallowCalls)
	u4After := fake.users[4]
	fake.mu.Unlock()

	if putsAfter != putsBefore {
		t.Fatalf("expected ZERO Silo user PUT calls for promoted/moved users, got %d", putsAfter-putsBefore)
	}
	if disallowsAfter != disallowsBefore {
		t.Fatalf("expected ZERO DisallowProfileTitle calls for promoted user, got %d", disallowsAfter-disallowsBefore)
	}
	if u4After.Role != "admin" {
		t.Fatalf("promoted user role was modified: %q", u4After.Role)
	}

	// Verify all passes marked expired and clear audit entries written.
	for _, id := range []string{p1.ID, p2.ID, p3.ID} {
		tp, err := svc.store.GetTimedPass(id)
		if err != nil || tp.Status != "expired" {
			t.Fatalf("expected pass %s expired, got %+v (err=%v)", id, tp, err)
		}
	}
	audits := svc.store.ListAudit(bin.ID, 20)
	untouchedCount := 0
	for _, a := range audits {
		if a.Action == "pass.expire" && strings.Contains(a.Detail, "Silo untouched") {
			untouchedCount++
		}
	}
	if untouchedCount < 3 {
		t.Fatalf("expected >= 3 pass.expire audit entries noting Silo untouched, got %d (%+v)", untouchedCount, audits)
	}
}

func TestC4_ParentCeilingQualityLibrariesAndTimedPassClamps(t *testing.T) {
	// 1. stricterQuality unit checks.
	if got := stricterQuality("sd", "720p"); got != "sd" {
		t.Fatalf("stricterQuality(sd, 720p) = %q, want sd", got)
	}
	if got := stricterQuality("original", "1080p"); got != "1080p" {
		t.Fatalf("stricterQuality(original, 1080p) = %q, want 1080p", got)
	}
	if got := stricterQuality("1080p", "original"); got != "1080p" {
		t.Fatalf("stricterQuality(1080p, original) = %q, want 1080p", got)
	}
	if got := stricterQuality("original", ""); got != "original" {
		t.Fatalf("stricterQuality(original, '') = %q, want original", got)
	}
	if _, err := validatePlaybackQuality("8k"); err == nil {
		t.Fatalf("expected unknown quality '8k' to fail validation")
	}

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	var createdGroupBodies []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/admin/access-groups", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdGroupBodies = append(createdGroupBodies, body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(siloclient.AccessGroup{
				ID: "99", Name: body["name"].(string),
			})
			return
		}
		fake.handler().ServeHTTP(w, r)
	})
	mux.Handle("/", fake.handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Bin 10 has restricted libraries ["lib-kids", "lib-movies", "lib-tv"] & MaxPlaybackQuality "1080p".
	binRestricted, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8, AllowSubBins: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Bin 20 has unrestricted libraries ([]).
	binUnrestricted, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Warm Bin", AccessGroupID: 20, ManagerUserIDs: []int{5}, MaxAccounts: 8, AllowSubBins: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Restricted parent rejects unauthorized library with 403 instead of returning [].
	_, err = svc.CreateSubBin(context.Background(), binRestricted.ID, sarah, SubBinInput{
		Name: "Bad Sub", LibraryIDs: []string{"lib-secret"},
	})
	assertServiceStatus(t, err, http.StatusForbidden)

	// Unknown quality rejected with 400 in Sub-Bin, UpdateMember, and TimedPass.
	_, err = svc.CreateSubBin(context.Background(), binRestricted.ID, sarah, SubBinInput{
		Name: "Bad Qual", MaxPlaybackQuality: "8k",
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	badQ := "8k"
	_, err = svc.UpdateMember(context.Background(), binRestricted.ID, 4, sarah, MemberUpdateInput{MaxPlaybackQuality: &badQ})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateBinTimedPass(context.Background(), binRestricted.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{MaxPlaybackQuality: &badQ},
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Unrestricted parent (LibraryIDs == nil) preserves requested Kids subset!
	warmMgr := Viewer{UserID: 5, UserName: "warmuser", ProfilePrimary: true}
	if _, err := svc.CreateSubBin(context.Background(), binUnrestricted.ID, warmMgr, SubBinInput{
		Name: "Kids Subset", LibraryIDs: []string{"lib-kids"}, MaxPlaybackQuality: "sd",
	}); err != nil {
		t.Fatalf("CreateSubBin on unrestricted parent failed: %v", err)
	}
	if len(createdGroupBodies) != 1 {
		t.Fatalf("expected 1 created sub-group, got %d", len(createdGroupBodies))
	}
	libsRaw, _ := createdGroupBodies[0]["library_ids"].([]any)
	if len(libsRaw) != 1 || libsRaw[0] != "lib-kids" {
		t.Fatalf("expected Kids subset [lib-kids] preserved under unrestricted parent, got %#v", createdGroupBodies[0]["library_ids"])
	}

	// TimedPass clamps MaxTranscodes=0 -> capTr (2), StreamPriority=9999 -> 1000, MaxPlaybackQuality="original" -> "1080p".
	zeroTr := 0
	hugePrio := 9999
	origQ := "original"
	pass, err := svc.CreateBinTimedPass(context.Background(), binRestricted.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{
			MaxTranscodes:      &zeroTr,
			StreamPriority:     &hugePrio,
			MaxPlaybackQuality: &origQ,
		},
	})
	if err != nil {
		t.Fatalf("CreateBinTimedPass failed: %v", err)
	}
	if pass.Overrides.MaxTranscodes == nil || *pass.Overrides.MaxTranscodes != 2 {
		t.Fatalf("expected MaxTranscodes 0 clamped to parent cap 2, got %v", pass.Overrides.MaxTranscodes)
	}
	if pass.Overrides.StreamPriority == nil || *pass.Overrides.StreamPriority != 1000 {
		t.Fatalf("expected StreamPriority 9999 clamped to 1000, got %v", pass.Overrides.StreamPriority)
	}
	if pass.Overrides.MaxPlaybackQuality == nil || *pass.Overrides.MaxPlaybackQuality != "1080p" {
		t.Fatalf("expected MaxPlaybackQuality original clamped to 1080p, got %v", pass.Overrides.MaxPlaybackQuality)
	}
}

func TestC5_OverlappingPolicyBoostPassesRecomputeEffectiveState(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	curNow := now
	svc.nowFn = func() time.Time { return curNow }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pass A (long, 6h): MaxStreams=2, +lib-movies, quality=1080p
	ms2 := 2
	q1080 := "1080p"
	passA, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 6,
		Overrides: store.TimedPassOverrideSpec{
			MaxStreams:         &ms2,
			AddLibraryIDs:      []string{"lib-movies"},
			MaxPlaybackQuality: &q1080,
		},
	})
	if err != nil {
		t.Fatalf("Create Pass A: %v", err)
	}

	// Pass B (short, 1h): higher privileges MaxStreams=4, +lib-tv, MaxTranscodes=2
	ms4 := 4
	mt2 := 2
	passB, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 1,
		Overrides: store.TimedPassOverrideSpec{
			MaxStreams:    &ms4,
			MaxTranscodes: &mt2,
			AddLibraryIDs: []string{"lib-tv"},
		},
	})
	if err != nil {
		t.Fatalf("Create Pass B: %v", err)
	}

	fake.mu.Lock()
	uActive := fake.users[4]
	fake.mu.Unlock()
	if uActive.MaxStreams == nil || *uActive.MaxStreams != 4 {
		t.Fatalf("expected MaxStreams=4 while Pass B active, got %v", uActive.MaxStreams)
	}
	if !slices.Contains(uActive.LibraryIDs, "lib-tv") || !slices.Contains(uActive.LibraryIDs, "lib-movies") {
		t.Fatalf("expected both lib-movies & lib-tv while overlapping, got %v", uActive.LibraryIDs)
	}

	// Advance 2h: Pass B expires while Pass A remains active!
	curNow = now.Add(2 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(context.Background()); n != 1 {
		t.Fatalf("expected 1 expired pass (Pass B), got %d", n)
	}

	fake.mu.Lock()
	uStepDown := fake.users[4]
	fake.mu.Unlock()
	if uStepDown.MaxStreams == nil || *uStepDown.MaxStreams != 2 {
		t.Fatalf("expected immediate step-down to Pass A MaxStreams=2, got %v", uStepDown.MaxStreams)
	}
	if uStepDown.MaxTranscodes != nil {
		t.Fatalf("expected Pass B MaxTranscodes reverted to baseline nil, got %v", *uStepDown.MaxTranscodes)
	}
	if slices.Contains(uStepDown.LibraryIDs, "lib-tv") {
		t.Fatalf("expected Pass B lib-tv removed on expiry, still got %v", uStepDown.LibraryIDs)
	}
	if !slices.Contains(uStepDown.LibraryIDs, "lib-movies") || !slices.Contains(uStepDown.LibraryIDs, "lib-kids") {
		t.Fatalf("expected Pass A libraries [lib-kids, lib-movies] preserved, got %v", uStepDown.LibraryIDs)
	}
	if uStepDown.MaxPlaybackQuality == nil || *uStepDown.MaxPlaybackQuality != "1080p" {
		t.Fatalf("expected Pass A MaxPlaybackQuality=1080p preserved, got %v", uStepDown.MaxPlaybackQuality)
	}

	// Also verify Pass B is expired and Pass A is still active with intact snapshot.
	if tpB, _ := svc.store.GetTimedPass(passB.ID); tpB.Status != "expired" {
		t.Fatalf("expected Pass B expired, got %s", tpB.Status)
	}
	if tpA, _ := svc.store.GetTimedPass(passA.ID); tpA.Status != "active" {
		t.Fatalf("expected Pass A active, got %s", tpA.Status)
	}

	// Advance 5h more: Pass A expires -> full restoration back to baseline!
	curNow = now.Add(7 * time.Hour)
	if n := svc.SweepExpiredTimedPasses(context.Background()); n != 1 {
		t.Fatalf("expected 1 expired pass (Pass A), got %d", n)
	}
	fake.mu.Lock()
	uRestored := fake.users[4]
	fake.mu.Unlock()
	if uRestored.MaxStreams != nil || uRestored.LibraryIDs != nil || uRestored.MaxPlaybackQuality != nil || uRestored.MaxTranscodes != nil {
		t.Fatalf("expected full baseline restoration (all nil overrides), got streams=%v libs=%v qual=%v trans=%v",
			uRestored.MaxStreams, uRestored.LibraryIDs, uRestored.MaxPlaybackQuality, uRestored.MaxTranscodes)
	}
}

func TestH1_AllowFeatureFlagsEnforced(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newILFakeSilo(now)
	fake.loginSessions[3] = []siloclient.LoginSession{{ID: "ls-1", DeviceName: "Phone"}}
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-1", UserID: "3", Username: "david", ProfileID: "p-david", ProfileName: "David",
			MediaTitle: "Secret Watch", PlayMethod: "direct_play",
			StartedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-1 * time.Hour).Format(time.RFC3339),
			PlayedSeconds: floatPtr(3600),
		},
	}
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-1", UserID: "3", Username: "david", ProfileID: "p-david", ProfileName: "David", MediaTitle: "Movie"},
	}
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name:                   "Locked Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowSharedCollections: false,
		AllowInsights:          false,
		AllowStopStreams:       false,
		providedFields:         map[string]bool{"allow_insights": true},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Admin creates a collection and time rule so manager can attempt to operate on them.
	col, err := svc.CreateCollection(context.Background(), bin.ID, admin, SharedCollectionInput{
		Title: "Admin Col", ItemIDs: []string{"m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := svc.CreateTimeRule(context.Background(), bin.ID, admin, TimeRuleInput{
		Name: "Bedtime", Enabled: true, Timezone: "UTC", ScopeKind: "user", TargetUserID: 3,
		DailyLimitMinutes: 60, EnforcementMode: "stop_all",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. SyncCollection blocked when AllowSharedCollections=false.
	_, err = svc.SyncCollection(context.Background(), bin.ID, col.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 2. Insights-gated endpoints blocked or preview omitted when AllowInsights=false.
	_, err = svc.SendBinWeeklyDigestNow(context.Background(), bin.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.GetTimeRuleLog(context.Background(), bin.ID, rule.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	whView, err := svc.GetBinWebhooks(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks should still work for manager: %v", err)
	}
	if whView.DigestPreview.SummaryText != "" || whView.DigestPreview.TotalSessions != 0 || whView.DigestPreview.TotalWatchMinutes != 0 {
		t.Fatalf("expected DigestPreview insights omitted when AllowInsights=false, got %+v", whView.DigestPreview)
	}
	whUpd, err := svc.UpdateBinWebhooks(context.Background(), bin.ID, sarah, BinWebhookInput{
		Enabled: true, URL: "https://hooks.example.com/bin", Format: "generic",
	})
	if err != nil {
		t.Fatalf("UpdateBinWebhooks failed: %v", err)
	}
	if whUpd.DigestPreview.SummaryText != "" || whUpd.DigestPreview.TotalSessions != 0 || whUpd.DigestPreview.TotalWatchMinutes != 0 {
		t.Fatalf("expected UpdateBinWebhooks DigestPreview insights omitted when AllowInsights=false, got %+v", whUpd.DigestPreview)
	}
	// Admin still sees full insights preview.
	whAdmin, err := svc.GetBinWebhooks(context.Background(), bin.ID, admin)
	if err != nil || whAdmin.DigestPreview.TotalSessions == 0 || whAdmin.DigestPreview.SummaryText == "" {
		t.Fatalf("expected admin GetBinWebhooks to include full digest preview, got %+v err=%v", whAdmin.DigestPreview, err)
	}

	// 3. Stop-stream-gated actions blocked when AllowStopStreams=false.
	_, err = svc.SetTimeRuleFreeze(context.Background(), bin.ID, rule.ID, 60, "test", sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	_, err = svc.EnforceBinTimeControls(context.Background(), bin.ID, sarah)
	assertServiceStatus(t, err, http.StatusForbidden)

	// 4. SignOutMemberAllDevices revokes login sessions but skips stopping streams when AllowStopStreams=false!
	signOutRes, err := svc.SignOutMemberAllDevices(context.Background(), bin.ID, 3, sarah)
	if err != nil {
		t.Fatalf("SignOutMemberAllDevices failed: %v", err)
	}
	if signOutRes.LoginSessionsRevoked != 1 || signOutRes.StreamsStopped != 0 {
		t.Fatalf("expected 1 login session revoked and 0 streams stopped, got %+v", signOutRes)
	}
	fake.mu.Lock()
	termCount := len(fake.terminations)
	fake.mu.Unlock()
	if termCount != 0 {
		t.Fatalf("expected 0 TerminateSession calls when AllowStopStreams=false, got %d", termCount)
	}
}

func TestH2_IgnoreClientGroupHeadersAndRequirePrimaryProfile(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newIAFakeSilo(now)
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8, AllowHomeLayout: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveHomeLayout(context.Background(), bin.ID, admin, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{{ID: "continue_watching", SectionID: "continue_watching", Title: "Continue Watching", Visible: true}},
	}); err != nil {
		t.Fatal(err)
	}

	// Outsider (user 5 in group 20) spoofs AccessGroupID=10 & ParentAccessGroupID=10.
	spoofedOutsider := Viewer{
		UserID: 5, UserName: "outsider", ProfileID: "p-out", ProfilePrimary: true,
		AccessGroupID: 10, ParentAccessGroupID: 10,
	}
	boot, err := svc.Bootstrap(context.Background(), spoofedOutsider)
	if err != nil {
		t.Fatal(err)
	}
	if boot.MemberBin != nil {
		t.Fatalf("spoofed headers granted MemberBin=%+v to outsider", boot.MemberBin)
	}
	_, err = svc.GetMemberHub(context.Background(), spoofedOutsider)
	assertServiceStatus(t, err, http.StatusNotFound)
	_, err = svc.CompleteMemberOnboarding(context.Background(), spoofedOutsider, true)
	assertServiceStatus(t, err, http.StatusNotFound)
	_, err = svc.ApplyMemberHomeLayout(context.Background(), spoofedOutsider)
	assertServiceStatus(t, err, http.StatusNotFound)

	// Non-primary profile of actual member sarah (2) is rejected on ApplyMemberHomeLayout!
	sarahChildProfile := Viewer{
		UserID: 2, UserName: "sarah", ProfileID: "p-child", ProfilePrimary: false,
	}
	_, err = svc.ApplyMemberHomeLayout(context.Background(), sarahChildProfile)
	assertServiceStatus(t, err, http.StatusForbidden)

	// Primary profile succeeds even when group headers are omitted (resolved from Silo).
	sarahPrimary := Viewer{
		UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true,
	}
	if _, err := svc.ApplyMemberHomeLayout(context.Background(), sarahPrimary); err != nil {
		t.Fatalf("primary profile ApplyMemberHomeLayout failed: %v", err)
	}
}

func TestH3_MaxAccountsCommittedSeatsStrictSeatsAndConcurrency(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	var invMu sync.Mutex
	invitations := []siloclient.Invitation{}
	failInvList := false
	nextInv := 1

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/admin/invitations", func(w http.ResponseWriter, r *http.Request) {
		invMu.Lock()
		defer invMu.Unlock()
		if r.Method == http.MethodGet {
			if failInvList {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": invitations})
			return
		}
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gid, _ := body["access_group_id"].(string)
			email, _ := body["email"].(string)
			inv := siloclient.Invitation{
				ID:            "inv-" + strconv.Itoa(nextInv),
				Email:         email,
				AccessGroupID: &gid,
				Status:        "pending",
			}
			nextInv++
			invitations = append(invitations, inv)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(siloclient.InvitationDelivery{Invitation: inv})
			return
		}
	})
	mux.Handle("/", fake.handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	// Give Bin 10 generous stream/transcode headroom while testing MaxAccounts
	// committed seats (since F11 now also enforces Strict Seats on invites/codes).
	fake.mu.Lock()
	g10Init := fake.groups[10]
	g10Init.GroupMaxStreams = 20
	g10Init.GroupMaxTranscodes = 10
	fake.groups[10] = g10Init
	fake.mu.Unlock()

	// Bin 10 already has 3 members (sarah, david, maya); MaxAccounts=5 -> 2 remaining seats.
	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 5, BudgetMode: "strict_seats",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Consume 1 seat via pending invitation and 1 seat via invite code.
	if _, err := svc.CreateBinInvite(context.Background(), bin.ID, sarah, BinInviteCreateInput{
		Email: "a@example.com", Delivery: "link",
	}); err != nil {
		t.Fatalf("first invite: %v", err)
	}
	code1, err := svc.CreateBinInviteCode(context.Background(), bin.ID, sarah, BinInviteCodeCreateInput{
		Code: "SEAT-1", Label: "Seat 1", MaxUses: 1,
	})
	if err != nil {
		t.Fatalf("first invite code: %v", err)
	}

	// 0 seats remaining: invite, new code, and top-up MUST all fail with 400!
	_, err = svc.CreateBinInvite(context.Background(), bin.ID, sarah, BinInviteCreateInput{Email: "b@example.com", Delivery: "link"})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.CreateBinInviteCode(context.Background(), bin.ID, sarah, BinInviteCodeCreateInput{Code: "SEAT-2", MaxUses: 1})
	assertServiceStatus(t, err, http.StatusBadRequest)

	_, err = svc.TopUpBinInviteCode(context.Background(), bin.ID, code1.ID, 1, sarah)
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Disable code1 -> frees 1 seat -> create second invite -> try re-enabling code1 -> MUST fail with 400!
	disabled := false
	if _, err := svc.UpdateBinInviteCode(context.Background(), bin.ID, code1.ID, BinInviteCodeUpdateInput{Enabled: &disabled}, sarah); err != nil {
		t.Fatalf("disable code1: %v", err)
	}
	if _, err := svc.CreateBinInvite(context.Background(), bin.ID, sarah, BinInviteCreateInput{Email: "c@example.com", Delivery: "link"}); err != nil {
		t.Fatalf("second invite after disabling code1: %v", err)
	}
	enabled := true
	_, err = svc.UpdateBinInviteCode(context.Background(), bin.ID, code1.ID, BinInviteCodeUpdateInput{Enabled: &enabled}, sarah)
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Fail closed when listing invitations errors.
	invMu.Lock()
	failInvList = true
	invMu.Unlock()
	_, err = svc.CreateBinInviteCode(context.Background(), bin.ID, sarah, BinInviteCodeCreateInput{Code: "FAILCLOSED", MaxUses: 1})
	if err == nil {
		t.Fatalf("expected CreateBinInviteCode to fail closed when invitations listing errors")
	}
	invMu.Lock()
	failInvList = false
	invMu.Unlock()

	// StrictSeats check in CreateBinTimedPass (tighten group to 4 streams total; existing members sum 4+2+1=7 > 4).
	fake.mu.Lock()
	g10Tight := fake.groups[10]
	g10Tight.GroupMaxStreams = 4
	g10Tight.GroupMaxTranscodes = 2
	fake.groups[10] = g10Tight
	fake.mu.Unlock()
	ms4 := 4
	_, err = svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms4},
	})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// StrictSeats in UpdateMember when max_streams omitted (uses EffectivePolicy.MaxStreams).
	// Set GroupMaxStreams=6 and members effective streams sum: sarah=4, david=1, maya=1 (total 6).
	fake.mu.Lock()
	g10 := fake.groups[10]
	g10.GroupMaxStreams = 6
	fake.groups[10] = g10
	u3 := fake.users[3]
	u3.EffectivePolicy.MaxStreams = 2 // 4 + 2 + 1 = 7 > 6
	fake.users[3] = u3
	fake.mu.Unlock()
	// Updating david without max_streams must NOT silently count david as 0 and bypass StrictSeats!
	_, err = svc.UpdateMember(context.Background(), bin.ID, 3, sarah, MemberUpdateInput{Enabled: &enabled})
	assertServiceStatus(t, err, http.StatusBadRequest)

	// Concurrency smoke test under -race: parallel RunWatchdogTick + ReconcileAll + bin reads/writes.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.RunWatchdogTick(context.Background())
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = svc.ReconcileAll(context.Background())
	}()
	wg.Wait()
}

func TestH4_TranscodeOnlyTimeRuleIgnoresDirectPlayAndChecksVideoDecision(t *testing.T) {
	now := time.Date(2026, 7, 10, 15, 0, 0, 0, time.UTC)
	fake := newTCFakeSilo()
	// 120 min of Direct Play + 10 min of Transcode in history today.
	fake.history = []siloclient.PlaybackHistoryEntry{
		{
			SessionID: "h-dp", UserID: "3", ProfileID: "p-maya", ProfileName: "Maya", MediaTitle: "Direct Play Movie",
			StartedAt: now.Add(-3 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-1 * time.Hour).Format(time.RFC3339),
			PlayedSeconds: floatPtr(7200), PlayMethod: "direct_play",
		},
		{
			SessionID: "h-tr", UserID: "3", ProfileID: "p-maya", ProfileName: "Maya", MediaTitle: "Transcoded Show",
			StartedAt: now.Add(-2 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-110 * time.Minute).Format(time.RFC3339),
			PlayedSeconds: floatPtr(600), PlayMethod: "transcode",
		},
	}
	// Two live sessions:
	// - sess-dp: pure Direct Play (should NOT count and should NOT be killed)
	// - sess-vtr: PlayMethod="direct_play" but VideoDecision="transcode" (SHOULD count via IsTranscoding() and BE killed!)
	fake.sessions = []siloclient.PlaybackSession{
		{
			SessionID: "sess-dp", UserID: "3", Username: "kidacct", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Direct Live", PlayMethod: "direct_play", VideoDecision: "copy",
			StartedAt: now.Add(-25 * time.Minute).Format(time.RFC3339),
		},
		{
			SessionID: "sess-vtr", UserID: "3", Username: "kidacct", ProfileID: "p-maya", ProfileName: "Maya",
			MediaTitle: "Video Transcode Live", PlayMethod: "direct_play", VideoDecision: "transcode",
			StartedAt: now.Add(-25 * time.Minute).Format(time.RFC3339),
		},
	}

	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Household Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
		AllowStopStreams: true, AllowInsights: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	rule, err := svc.CreateTimeRule(context.Background(), bin.ID, sarah, TimeRuleInput{
		Name: "Transcode Cap", Enabled: true, Timezone: "UTC",
		ScopeKind: "user", TargetUserID: 3,
		EnforcementMode: "transcode_only", DailyLimitMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify log includes ONLY transcode entries (10m history + 25m live = 35m, NOT 120m direct play).
	logView, err := svc.GetTimeRuleLog(context.Background(), bin.ID, rule.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if len(logView.WatchLog) != 2 {
		t.Fatalf("expected 2 transcode entries (1 history + 1 live), got %d: %+v", len(logView.WatchLog), logView.WatchLog)
	}
	if logView.Rule.UsedTodayMinutes < 34 || logView.Rule.UsedTodayMinutes > 36 {
		t.Fatalf("expected ~35m transcode usage (excluding 120m direct play), got %.2f", logView.Rule.UsedTodayMinutes)
	}

	// Enforce: should terminate ONLY sess-vtr, leaving sess-dp untouched.
	res, err := svc.EnforceBinTimeControls(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionsStopped != 1 {
		t.Fatalf("expected 1 transcoding session stopped, got %+v", res)
	}
	fake.mu.Lock()
	terms := append([]recordedTermination(nil), fake.terminations...)
	fake.mu.Unlock()
	if len(terms) != 1 || terms[0].SessionID != "sess-vtr" {
		t.Fatalf("expected only sess-vtr terminated, got %+v", terms)
	}
}

func TestH5_FailClosedAutoRulesAnimeDetectionFIFOAndMediaScopedQuota(t *testing.T) {
	// 1. detailLooksAnime accuracy (no false positives on Chinese Han characters or live-action Japanese dramas).
	if detailLooksAnime(&siloclient.RequestMediaDetail{
		Title: "Ne Zha", OriginalTitle: "哪吒之魔童降世", OriginalLanguage: "zh", OriginCountries: []string{"CN"}, Genres: []string{"Animation", "Fantasy"},
	}) {
		t.Fatalf("Chinese animation should NOT be classified as Japanese anime")
	}
	if detailLooksAnime(&siloclient.RequestMediaDetail{
		Title: "Shoplifters", OriginalTitle: "万引き家族", OriginalLanguage: "ja", Genres: []string{"Drama"},
	}) {
		t.Fatalf("Live-action Japanese drama should NOT be classified as anime")
	}
	if !detailLooksAnime(&siloclient.RequestMediaDetail{
		Title: "Spirited Away", OriginalLanguage: "ja", Genres: []string{"Animation"},
	}) {
		t.Fatalf("Japanese Animation (OriginalLanguage=ja) should be classified as anime")
	}
	if !detailLooksAnime(&siloclient.RequestMediaDetail{
		Title: "Suzume", OriginalTitle: "すずめの戸締まり", Genres: []string{"Animation"},
	}) {
		t.Fatalf("Animation with Japanese Kana OriginalTitle should be classified as anime")
	}
	if !detailLooksAnime(&siloclient.RequestMediaDetail{
		Title: "Castlevania", Genres: []string{"Anime"},
	}) {
		t.Fatalf("Explicit Anime genre should be classified as anime")
	}

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newIAFakeSilo(now)
	// Movie 1001: clean metadata; Movie 1002: clean metadata; Movie 1003: empty genres; Movie 9999: missing (404/error).
	fake.mediaDetails["movie:1001"] = siloclient.RequestMediaDetail{Title: "Old Movie", Genres: []string{"Drama"}, VoteAverage: 8.1, Year: 2022, OriginalLanguage: "en"}
	fake.mediaDetails["movie:1002"] = siloclient.RequestMediaDetail{Title: "New Movie", Genres: []string{"Comedy"}, VoteAverage: 8.0, Year: 2023, OriginalLanguage: "en"}
	fake.mediaDetails["movie:1003"] = siloclient.RequestMediaDetail{Title: "No Genre Movie", Genres: nil, VoteAverage: 8.5, Year: 2024, OriginalLanguage: "en"}
	// Deliberately omit movie:9999 so GET /api/v2/admin/requests/media-detail/movie/9999 returns 404 (detail lookup error).

	fake.requests = []siloclient.MediaRequest{
		// Already-approved SERIES this week should NOT consume a "movie" rule's max_per_week=1 quota!
		{
			ID: "req-prev-series", RequestedByUserID: "3", MediaType: "series", Title: "Approved Show",
			TMDBID: 500, Status: "approved", CreatedAt: now.Add(-24 * time.Hour).Format(time.RFC3339),
		},
		// Out-of-order pending requests: newer listed BEFORE older to verify FIFO sort!
		{
			ID: "req-newer", RequestedByUserID: "3", MediaType: "movie", Title: "New Movie",
			TMDBID: 1002, Status: "pending", CreatedAt: now.Add(-1 * time.Hour).Format(time.RFC3339),
		},
		{
			ID: "req-older", RequestedByUserID: "3", MediaType: "movie", Title: "Old Movie",
			TMDBID: 1001, Status: "pending", CreatedAt: now.Add(-3 * time.Hour).Format(time.RFC3339),
		},
		// Empty genres request (must fail closed on ExcludeGenres).
		{
			ID: "req-nogenre", RequestedByUserID: "4", MediaType: "movie", Title: "No Genre Movie",
			TMDBID: 1003, Status: "pending", CreatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
		},
		// Failed TMDB detail request (must fail closed).
		{
			ID: "req-failtmdb", RequestedByUserID: "4", MediaType: "movie", Title: "Missing TMDB",
			TMDBID: 9999, Status: "pending", CreatedAt: now.Add(-4 * time.Hour).Format(time.RFC3339),
		},
	}

	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8, AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Disabled higher-priority Drama rule (priority 10) matches req-older (Drama) in preview,
	// and MUST NOT burn david's weekly quota for subsequent enabled Safe Movies matching req-newer (Comedy)!
	if _, err := svc.CreateRequestAutoRule(context.Background(), bin.ID, sarah, RequestAutoRuleInput{
		Name: "Draft Rule", Enabled: false, Priority: 10, Action: "approve",
		ScopeKind: "bin", MediaType: "movie", MaxPerWeek: 1, IncludeGenres: []string{"Drama"},
	}); err != nil {
		t.Fatal(err)
	}

	// Enabled rule with Priority=0 (must normalize to 100), media_type="movie", max_per_week=1, ExcludeGenres=["Horror"].
	r, err := svc.CreateRequestAutoRule(context.Background(), bin.ID, sarah, RequestAutoRuleInput{
		Name: "Safe Movies", Enabled: true, Priority: 0, Action: "approve",
		ScopeKind: "bin", MediaType: "movie", MaxPerWeek: 1,
		ExcludeGenres: []string{"Horror"}, AnimeFilter: "exclude_anime",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Priority != 100 {
		t.Fatalf("expected Priority=0 normalized to 100, got %d", r.Priority)
	}

	// Preview with includeDisabled=true: disabled rule must NOT exhaust david's quota for the enabled rule!
	prev, err := svc.PreviewRequestAutoRules(context.Background(), bin.ID, sarah, true)
	if err != nil {
		t.Fatal(err)
	}
	// Disabled Draft Rule matches req-older first in includeDisabled=true mode, and because it is disabled,
	// it must NOT exhaust david's quota for enabled Safe Movies matching req-newer!
	// Let's verify enabled rule matches req-newer while req-nogenre & req-failtmdb stay manual.
	byReq := map[string]RequestAutoPreviewMatch{}
	for _, item := range prev.Items {
		byReq[item.RequestID] = item
	}
	if byReq["req-older"].MatchedRuleName != "Draft Rule" || byReq["req-older"].MatchedRuleEnabled {
		t.Fatalf("expected req-older matched by disabled Draft Rule in preview, got %+v", byReq["req-older"])
	}
	if byReq["req-newer"].MatchedRuleName != "Safe Movies" || !byReq["req-newer"].MatchedRuleEnabled {
		t.Fatalf("expected disabled Draft Rule NOT to consume quota for enabled Safe Movies on req-newer, got %+v", byReq["req-newer"])
	}
	if byReq["req-nogenre"].Action != "manual" || byReq["req-failtmdb"].Action != "manual" {
		t.Fatalf("expected fail-closed manual for empty genres & missing TMDB, got nogenre=%+v failtmdb=%+v", byReq["req-nogenre"], byReq["req-failtmdb"])
	}

	// Run evaluation now.
	evalRes, err := svc.RunRequestAutoRulesNow(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if evalRes.Approved != 1 || evalRes.Declined != 0 {
		t.Fatalf("expected Approved=1 Declined=0, got %+v", evalRes)
	}
	fake.mu.Lock()
	approved := append([]string(nil), fake.approvedReqIDs...)
	fake.mu.Unlock()
	if !slices.Equal(approved, []string{"req-older"}) {
		t.Fatalf("expected ONLY req-older approved (FIFO + fail-closed on empty genres & TMDB error), got %v", approved)
	}
}

func TestH6_DormantReenableGraceAndActiveSessionTeardown(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newILFakeSilo(now)
	fake.loginSessions[4] = []siloclient.LoginSession{{ID: "ls-maya-1", DeviceName: "iPad"}}
	fake.sessions = []siloclient.PlaybackSession{
		{SessionID: "sess-maya-1", UserID: "4", Username: "maya", ProfileID: "p-maya", ProfileName: "Maya", MediaTitle: "Bluey"},
	}

	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	curNow := now
	svc.nowFn = func() time.Time { return curNow }

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8, DormantAutoDisableDays: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	// First sweep disables dormant maya (45d inactive), revokes her login sessions, and terminates her live stream!
	res1, err := svc.SweepBinLifecycle(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if res1.DormantDisabled != 1 {
		t.Fatalf("expected 1 dormant member disabled, got %+v", res1)
	}
	fake.mu.Lock()
	mayaDisabled := !fake.users[4].Enabled
	mayaLoginRemaining := len(fake.loginSessions[4])
	mayaTerms := len(fake.terminations)
	fake.mu.Unlock()
	if !mayaDisabled {
		t.Fatalf("expected maya disabled after sweep")
	}
	if mayaLoginRemaining != 0 {
		t.Fatalf("expected maya login sessions revoked on auto-disable, %d remaining", mayaLoginRemaining)
	}
	if mayaTerms != 1 {
		t.Fatalf("expected maya active stream terminated on auto-disable, got %d terminations", mayaTerms)
	}

	// Manager re-enables maya -> ReenabledAt recorded -> immediate re-sweep MUST NOT disable her again!
	enableTrue := true
	if _, err := svc.UpdateMember(context.Background(), bin.ID, 4, sarah, MemberUpdateInput{Enabled: &enableTrue}); err != nil {
		t.Fatalf("re-enable maya: %v", err)
	}
	curNow = now.Add(24 * time.Hour)
	res2, err := svc.SweepBinLifecycle(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if res2.DormantDisabled != 0 {
		t.Fatalf("expected re-enabled member to receive dormancy grace, but %d disabled", res2.DormantDisabled)
	}
	fake.mu.Lock()
	mayaStillEnabled := fake.users[4].Enabled
	fake.mu.Unlock()
	if !mayaStillEnabled {
		t.Fatalf("maya was wrongly re-disabled right after manager re-enabled her")
	}
}

func TestContractAndMiscHardeningFixes(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	fake := newPFFakeSilo(now)
	var lastProfilePut map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/admin/users/4/profiles/p-maya", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch || r.Method == http.MethodPut {
			_ = json.NewDecoder(r.Body).Decode(&lastProfilePut)
			_ = json.NewEncoder(w).Encode(siloclient.UserProfile{ID: "p-maya", Name: "Maya", IsPrimary: true})
			return
		}
		fake.handler().ServeHTTP(w, r)
	})
	mux.Handle("/", fake.handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dataDir := t.TempDir()
	svc, err := New(Config{SiloBaseURL: srv.URL, APIKey: "k", DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	svc.nowFn = func() time.Time { return now }

	// 1. Configure with identical DataDir reuses existing *store.Store.
	origStore := svc.store
	if err := svc.Configure(Config{SiloBaseURL: srv.URL, APIKey: "k2", DataDir: dataDir}); err != nil {
		t.Fatal(err)
	}
	if svc.store != origStore {
		t.Fatalf("expected Configure with unchanged DataDir to reuse *store.Store")
	}

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	sarah := Viewer{UserID: 2, UserName: "sarah", ProfilePrimary: true}

	bin, err := svc.CreateBin(context.Background(), admin, BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8,
		AllowHomeLayout: true, AllowStopStreams: true, AllowInsights: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. MemberUpdateInput forwards explicit JSON null for boolean policy overrides.
	var muIn MemberUpdateInput
	if err := json.Unmarshal([]byte(`{"transcode_allowed":null,"download_allowed":null,"requests_allowed":null}`), &muIn); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateMember(context.Background(), bin.ID, 4, sarah, muIn); err != nil {
		t.Fatalf("UpdateMember null booleans: %v", err)
	}
	fake.mu.Lock()
	lastUserPut := fake.userPutPayloads[len(fake.userPutPayloads)-1]
	fake.mu.Unlock()
	for _, k := range []string{"transcode_allowed", "download_allowed", "requests_allowed"} {
		v, exists := lastUserPut[k]
		if !exists || v != nil {
			t.Fatalf("expected explicit JSON null for %q in user PUT, got exists=%v val=%#v", k, exists, v)
		}
	}

	// 3. ProfileUpdateInput forwards explicit JSON null for max_content_rating & max_advisory_age.
	var puIn ProfileUpdateInput
	if err := json.Unmarshal([]byte(`{"max_content_rating":null,"max_advisory_age":null}`), &puIn); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateMemberProfile(context.Background(), bin.ID, 4, "p-maya", sarah, puIn); err != nil {
		t.Fatalf("UpdateMemberProfile null caps: %v", err)
	}
	for _, k := range []string{"max_content_rating", "max_advisory_age"} {
		v, exists := lastProfilePut[k]
		if !exists || v != nil {
			t.Fatalf("expected explicit JSON null for %q in profile PUT, got exists=%v val=%#v", k, exists, v)
		}
	}

	// 4. TimedPassView JSON omits previous_snapshot.
	ms2 := 2
	tpView, err := svc.CreateBinTimedPass(context.Background(), bin.ID, sarah, TimedPassCreateInput{
		UserID: 4, Kind: "policy_boost", DurationHours: 2,
		Overrides: store.TimedPassOverrideSpec{MaxStreams: &ms2},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawTP, err := json.Marshal(tpView)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawTP), "previous_snapshot") {
		t.Fatalf("TimedPassView leaked previous_snapshot in JSON: %s", string(rawTP))
	}

	// 5. Neither BinOverview nor GetBinWebhooks leaks stored webhook URL or signing secret.
	secretURL := "https://hooks.example.com/super-secret-token"
	if _, err := svc.UpdateBinWebhooks(context.Background(), bin.ID, sarah, BinWebhookInput{
		Enabled: true, URL: secretURL, Format: "generic",
	}); err != nil {
		t.Fatal(err)
	}
	ov, err := svc.GetBinOverview(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatal(err)
	}
	if ov.Bin.Webhook.URL != "" {
		t.Fatalf("BinOverview leaked webhook URL: %q", ov.Bin.Webhook.URL)
	}
	for _, d := range ov.Bin.WebhookDestinations {
		if d.URL != "" || d.SigningSecret != "" {
			t.Fatalf("BinOverview leaked destination secret/url: %+v", d)
		}
	}
	wh, err := svc.GetBinWebhooks(context.Background(), bin.ID, sarah)
	if err != nil {
		t.Fatalf("GetBinWebhooks: %v", err)
	}
	if wh.Config.URL != "" {
		t.Fatalf("GetBinWebhooks leaked full webhook URL in config: %q", wh.Config.URL)
	}
	if len(wh.Destinations) != 1 || wh.Destinations[0].URLHost != "hooks.example.com" || !wh.Destinations[0].HasURL {
		t.Fatalf("expected destination url_host=hooks.example.com & has_url=true, got %+v", wh.Destinations)
	}

	// 6. SaveHomeLayout updates SavedDefaultHomeLayout while a scheduled layout is active.
	_, err = svc.store.UpdateBin(bin.ID, func(p *store.Bin) error {
		p.ActiveHomeScheduleID = "sched-1"
		p.SavedDefaultHomeLayout = []store.HomeRowConfig{{ID: "old", SectionID: "old", Visible: true}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	updatedBin, err := svc.SaveHomeLayout(context.Background(), bin.ID, sarah, HomeLayoutSaveInput{
		Rows: []store.HomeRowConfig{{ID: "continue_watching", SectionID: "continue_watching", Visible: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updatedBin.SavedDefaultHomeLayout) != 1 || updatedBin.SavedDefaultHomeLayout[0].SectionID != "continue_watching" {
		t.Fatalf("expected SavedDefaultHomeLayout updated while schedule active, got %+v", updatedBin.SavedDefaultHomeLayout)
	}

	// 7. CreateGuestPass rejects invalid custom usernames.
	for _, badUser := range []string{"bad user!", "../root", "a", "-leading"} {
		_, err := svc.CreateGuestPass(context.Background(), bin.ID, sarah, GuestPassCreateInput{
			Label: "Guest", Username: badUser, DurationHours: 12,
		})
		assertServiceStatus(t, err, http.StatusBadRequest)
	}

	// 8. TimeControls: start==end (24h window), SetTimeRuleFreeze > 525600 rejected, clamped dock uses appliedDelta.
	sched := evaluateSchedule([]store.ScheduleWindow{{Days: []int{1}, StartTime: "08:00", EndTime: "08:00"}}, "UTC", time.Date(2026, 7, 13, 10, 0, 0, 0, time.UTC)) // Monday 10:00
	if !sched.InAllowedWindow {
		t.Fatalf("expected 08:00..08:00 to evaluate as a 24h allowed window, got %+v", sched)
	}
	schedNextMorning := evaluateSchedule([]store.ScheduleWindow{{Days: []int{1}, StartTime: "08:00", EndTime: "08:00"}}, "UTC", time.Date(2026, 7, 14, 7, 30, 0, 0, time.UTC)) // Tuesday 07:30 (still within Mon 08:00 -> Tue 08:00)
	if !schedNextMorning.InAllowedWindow {
		t.Fatalf("expected Mon 08:00..08:00 to remain open at Tue 07:30, got %+v", schedNextMorning)
	}
	rule, err := svc.CreateTimeRule(context.Background(), bin.ID, sarah, TimeRuleInput{
		Name: "Daily Cap", Enabled: true, Timezone: "UTC", ScopeKind: "user", TargetUserID: 4,
		DailyLimitMinutes: 60, EnforcementMode: "stop_all",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.SetTimeRuleFreeze(context.Background(), bin.ID, rule.ID, 600000, "too long", sarah)
	assertServiceStatus(t, err, http.StatusBadRequest)
	if _, err := svc.AdjustTimeRuleBudgetWithNote(context.Background(), bin.ID, rule.ID, -999, false, "clamped", sarah); err != nil {
		t.Fatal(err)
	}
	audits := svc.store.ListAudit(bin.ID, 5)
	if len(audits) == 0 || !strings.Contains(audits[0].Detail, "Removed 1h") || !strings.Contains(audits[0].Detail, "-60m") || strings.Contains(audits[0].Detail, "999") {
		t.Fatalf("expected clamped dock audit to report appliedDelta (1h / -60m), got %+v", audits)
	}

	// 9. Insights: transcode targetRes checked before sourceBitrateKbps; binge profile split & <3m filter & dedupe; multi-stream sign_out_all kill correlation; decaying 7d peaks.
	if kbps := estimateBitrateKbpsFromFields("transcode", 0, 40000, "720p", "2160p"); kbps != 3800 {
		t.Fatalf("expected transcode 720p target bitrate 3800 kbps (ignoring 40Mbps source), got %d", kbps)
	}
	baseT := now.Add(-4 * time.Hour)
	bingeEvents := []insightEvent{
		// Profile A: 3 distinct episodes >= 3m + 1 duplicate mediaItemID + 1 short 60s preview
		{sessionID: "e1", userID: 4, username: "maya", profileName: "KidA", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 1", mediaItemID: "m1", startedAt: baseT, endedAt: baseT.Add(10 * time.Minute), watchedSec: 600},
		{sessionID: "e1-dup", userID: 4, username: "maya", profileName: "KidA", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 1", mediaItemID: "m1", startedAt: baseT.Add(15 * time.Minute), endedAt: baseT.Add(25 * time.Minute), watchedSec: 600},
		{sessionID: "e2", userID: 4, username: "maya", profileName: "KidA", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 2", mediaItemID: "m2", startedAt: baseT.Add(30 * time.Minute), endedAt: baseT.Add(40 * time.Minute), watchedSec: 600},
		{sessionID: "e3-short", userID: 4, username: "maya", profileName: "KidA", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 3", mediaItemID: "m3", startedAt: baseT.Add(45 * time.Minute), endedAt: baseT.Add(46 * time.Minute), watchedSec: 60},
		{sessionID: "e4", userID: 4, username: "maya", profileName: "KidA", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 4", mediaItemID: "m4", startedAt: baseT.Add(50 * time.Minute), endedAt: baseT.Add(60 * time.Minute), watchedSec: 600},
		// Profile B same user: only 2 episodes -> must NOT merge with Profile A!
		{sessionID: "b1", userID: 4, username: "maya", profileName: "KidB", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 5", mediaItemID: "m5", startedAt: baseT.Add(55 * time.Minute), endedAt: baseT.Add(65 * time.Minute), watchedSec: 600},
		{sessionID: "b2", userID: 4, username: "maya", profileName: "KidB", mediaType: "episode", seriesTitle: "Bluey", title: "Ep 6", mediaItemID: "m6", startedAt: baseT.Add(70 * time.Minute), endedAt: baseT.Add(80 * time.Minute), watchedSec: 600},
	}
	insightRecs := buildBinInsightRecords(bingeEvents, nil, nil, "7d", now.Add(-7*24*time.Hour), now)
	if len(insightRecs.LongestBinges) != 2 ||
		insightRecs.LongestBinges[0].EpisodesInARow != 3 ||
		!slices.Equal(insightRecs.LongestBinges[0].EpisodeTitles, []string{"Ep 1", "Ep 2", "Ep 4"}) ||
		insightRecs.LongestBinges[1].EpisodesInARow != 2 ||
		!slices.Equal(insightRecs.LongestBinges[1].EpisodeTitles, []string{"Ep 5", "Ep 6"}) {
		t.Fatalf("expected 2 split binge streaks (KidA=3 [Ep 1,Ep 2,Ep 4], KidB=2 [Ep 5,Ep 6]), got %+v", insightRecs.LongestBinges)
	}

	// Multi-stream sign_out_all kill correlation.
	svc.store.RecordAudit(store.AuditEntry{
		BinID: bin.ID, Action: "member.sign_out_all", Target: "maya", ActorUsername: "sarah",
		Detail: "Signed out maya from all devices", Timestamp: now,
	})
	killScope := &binScope{
		bin:     bin,
		members: []siloclient.AdminUser{{ID: "4", Username: "maya"}},
	}
	kills, _ := buildKilledStreams(
		svc.store,
		killScope,
		[]insightEvent{
			{sessionID: "k1", userID: 4, username: "maya", profileName: "Maya", title: "Movie A", endReason: "terminated", startedAt: now.Add(-10 * time.Minute), endedAt: now, watchedSec: 600},
			{sessionID: "k2", userID: 4, username: "maya", profileName: "Maya", title: "Movie B", endReason: "terminated", startedAt: now.Add(-10 * time.Minute), endedAt: now, watchedSec: 600},
		},
		now.Add(-24*time.Hour),
		now,
	)
	if len(kills) != 2 || kills[0].Source != "sign_out_all" || kills[1].Source != "sign_out_all" {
		t.Fatalf("expected both streams correlated to member.sign_out_all, got %+v", kills)
	}

	// Decaying 7d PeakStreams7d in store.
	svc.store.RecordBinContentionSample(bin.ID, now.Add(-10*24*time.Hour), 9, 5, 4, 2)
	svc.store.RecordBinContentionSample(bin.ID, now, 3, 1, 4, 2)
	pAfterDecay, _ := svc.store.GetBin(bin.ID)
	if pAfterDecay.Contention.PeakStreams7d != 3 || pAfterDecay.Contention.PeakTranscodes7d != 1 {
		t.Fatalf("expected 7d peaks decayed to 3/1 after 10d-old sample pruned, got %+v", pAfterDecay.Contention)
	}
}
