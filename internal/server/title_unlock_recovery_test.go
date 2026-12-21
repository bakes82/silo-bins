package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

	"github.com/bakes82/silo-bins/internal/service"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestOwnerTitleUnlockRecoveryAfterPermissionRevocation(t *testing.T) {
	var profilesGranted, allowanceRemoved atomic.Bool
	var requests atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v2/admin/users/2":
			_, _ = w.Write([]byte(`{"id":"2","username":"member","role":"user","access_group_id":"10"}`))
		case r.URL.Path == "/api/v2/admin/access-groups/10":
			_, _ = w.Write([]byte(`{"id":"10","name":"Household"}`))
		case r.URL.Path == "/api/v2/admin/access-groups":
			_, _ = w.Write([]byte(`{"items":[{"id":"10","name":"Household"}],"page":{"has_more":false}}`))
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/allowed-titles/"):
			if !profilesGranted.Load() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"detail":"Permission revoked"}`))
				return
			}
			allowanceRemoved.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	dataDir := seedRecoveryPasses(t)
	svc, err := service.New(service.Config{DataDir: dataDir, SiloBaseURL: upstream.URL, APIKey: "synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	srv := New(svc)
	call := func(method, path, role string) *pluginv1.HandleHTTPResponse {
		t.Helper()
		out, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
			Method: method, Path: path,
			Headers: map[string]string{"X-Silo-User-Id": "1", "X-Silo-User-Role": role, "X-Silo-User-Name": "owner"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const recovery = "/api/owner/title-unlock-recovery"
	before := requests.Load()
	assertRecoveryCounts(t, call("GET", recovery, "admin"), 1, 1)
	if requests.Load() != before {
		t.Fatal("local recovery inventory required upstream permission")
	}
	health := call("GET", "/api/owner/health", "admin")
	var healthBody struct {
		Recovery json.RawMessage `json:"title_unlock_recovery"`
	}
	if err := json.Unmarshal(health.Body, &healthBody); err != nil {
		t.Fatal(err)
	}
	assertRecoveryCounts(t, &pluginv1.HandleHTTPResponse{StatusCode: health.StatusCode, Body: healthBody.Recovery}, 1, 1)
	for _, tc := range []struct{ method, path string }{{"GET", recovery}, {"POST", recovery + "/expired/retry"}} {
		if out := call(tc.method, tc.path, "user"); out.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin recovery = %d, want 403", out.StatusCode)
		}
	}
	if svc.SweepExpiredTimedPasses(context.Background()) != 0 || allowanceRemoved.Load() {
		t.Fatal("expiry bypassed revoked profile permission")
	}
	assertRecoveryCounts(t, call("GET", recovery, "admin"), 1, 1)
	if out := call("POST", recovery+"/expired/retry", "admin"); out.StatusCode < 400 || allowanceRemoved.Load() {
		t.Fatal("retry silently succeeded while permission was revoked")
	}
	assertRecoveryCounts(t, call("GET", recovery, "admin"), 1, 1)
	persisted, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := persisted.GetTimedPass("expired")
	if err != nil || pending.Status != store.TimedPassStatusActive || pending.RevertedAt != nil || pending.RevertError == "" {
		t.Fatalf("failed cleanup must remain durable and unreverted: %+v err=%v", pending, err)
	}
	if out := call("POST", recovery+"/active/retry", "admin"); out.StatusCode != http.StatusConflict {
		t.Fatalf("active pass retry = %d, want 409", out.StatusCode)
	}
	profilesGranted.Store(true)
	out := call("POST", recovery+"/expired/retry", "admin")
	var pass service.TimedPassView
	if err := json.Unmarshal(out.Body, &pass); err != nil || out.StatusCode != http.StatusOK || !allowanceRemoved.Load() {
		t.Fatalf("restored-permission retry status=%d err=%v", out.StatusCode, err)
	}
	if pass.Status != store.TimedPassStatusExpired || pass.RevertedAt == nil || pass.RevertError != "" {
		t.Fatalf("recovery did not retain a completed pass history: %+v", pass)
	}
	assertRecoveryCounts(t, call("GET", recovery, "admin"), 1, 0)
	before = requests.Load()
	if out = call("POST", recovery+"/expired/retry", "admin"); out.StatusCode != http.StatusOK || requests.Load() != before {
		t.Fatal("completed recovery retry was not idempotent")
	}
}

func seedRecoveryPasses(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A detached pass must remain recoverable after its Bin was removed.
	now := time.Now().UTC()
	for _, tc := range []struct {
		id        string
		duration  time.Duration
		permanent bool
	}{{"expired", -time.Hour, false}, {"active", time.Hour, false}, {"permanent", time.Hour, true}} {
		_, err = st.UpsertTimedPass(store.TimedPass{
			ID: tc.id, BinID: "removed-bin", OriginalGroupID: 10, Detached: true,
			Kind: "title_unlock", Status: store.TimedPassStatusActive,
			UserID: 2, Username: "member", ProfileID: "child", ProfileName: "Child",
			TitleID: "title-" + tc.id, TitleName: "Synthetic title", PreExistingAllowed: tc.permanent,
			CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(tc.duration),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertRecoveryCounts(t *testing.T, out *pluginv1.HandleHTTPResponse, active, pending int) {
	t.Helper()
	var summary service.TitleUnlockRecoverySummary
	if err := json.Unmarshal(out.Body, &summary); err != nil || out.StatusCode != http.StatusOK {
		t.Fatalf("recovery response status=%d err=%v", out.StatusCode, err)
	}
	if summary.ActiveCount != active || summary.PendingCount != pending || len(summary.Items) != active+pending {
		t.Fatalf("recovery counts=%+v, want active=%d pending=%d", summary, active, pending)
	}
	if pending > 0 && !summary.Items[0].PendingCleanup {
		t.Fatal("pending cleanup must precede future expiry")
	}
}
