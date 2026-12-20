package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/bakes82/silo-bins/internal/service"
	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseConfigAndSPARoutes(t *testing.T) {
	st, err := structpb.NewStruct(map[string]any{
		"silo_base_url": "http://127.0.0.1:8080",
		"api_key":       "secret-key-123",
		"data_dir":      t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := ParseConfig([]*pluginv1.ConfigEntry{{Key: "connection", Value: st}})
	if cfg.SiloBaseURL != "http://127.0.0.1:8080" || cfg.APIKey != "secret-key-123" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}

	svc, err := service.New(service.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)

	// Embedded SPA routes ("/" and "/owner") return HTML with Cache-Control: no-store.
	for _, route := range []string{"/", "/owner", "/bins/bin_123"} {
		htmlResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
			Method: "GET",
			Path:   route,
		})
		if err != nil || htmlResp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %+v, err=%v", route, htmlResp, err)
		}
		if got := htmlResp.Headers["Content-Type"]; got != "text/html; charset=utf-8" {
			t.Fatalf("GET %s Content-Type = %q, want text/html; charset=utf-8", route, got)
		}
		if got := htmlResp.Headers["Cache-Control"]; got != "no-store" {
			t.Fatalf("GET %s Cache-Control = %q, want no-store", route, got)
		}
		if !strings.Contains(strings.ToLower(string(htmlResp.Body)), "<html") {
			t.Fatalf("GET %s body does not look like HTML: %q", route, string(htmlResp.Body))
		}
	}

	// API bootstrap reads trusted X-Silo-* proxy headers including group headers.
	bootResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET",
		Path:   "/api/bootstrap",
		Headers: map[string]string{
			"X-Silo-User-Id":                "2",
			"X-Silo-User-Role":              "user",
			"X-Silo-User-Name":              "sarah",
			"X-Silo-Profile-Id":             "p-sarah",
			"X-Silo-Profile-Primary":        "true",
			"X-Silo-Access-Group-Id":        "11",
			"X-Silo-Parent-Access-Group-Id": "10",
		},
	})
	if err != nil || bootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/bootstrap = %+v, err=%v", bootResp, err)
	}
	var boot service.BootstrapResponse
	if err := json.Unmarshal(bootResp.Body, &boot); err != nil {
		t.Fatal(err)
	}
	if boot.Viewer.UserID != 2 || boot.Viewer.AccessGroupID != 11 || boot.Viewer.ParentAccessGroupID != 10 {
		t.Fatalf("unexpected viewer parsed from headers: %+v", boot.Viewer)
	}

	// Unauthenticated API call gets 401.
	unauth, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET",
		Path:   "/api/bootstrap",
	})
	if err != nil || unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %+v err=%v", unauth, err)
	}
}

func TestStaticAssetsAndSPAFallback(t *testing.T) {
	svc, err := service.New(service.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)
	srv.uiFS = fstest.MapFS{
		"index.html":          {Data: []byte("<!doctype html><html><body>SPA</body></html>")},
		"favicon.svg":         {Data: []byte("<svg></svg>")},
		"assets/app-123.js":   {Data: []byte("console.log('bins');")},
		"assets/mod-123.mjs":  {Data: []byte("export default 1;")},
		"assets/style-123.css": {Data: []byte("body{color:#fff}")},
		"assets/font.woff2":   {Data: []byte("wOF2")},
		"assets/logo.png":     {Data: []byte{0x89, 'P', 'N', 'G'}},
	}

	tests := []struct {
		name      string
		path      string
		wantCT    string
		wantCC    string
		wantBody  string
	}{
		{
			name:     "root SPA route",
			path:     "/",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
		{
			name:     "nested SPA route falls back to index.html",
			path:     "/owner",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
		{
			name:     "direct index.html gets no-store",
			path:     "/index.html",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
		{
			name:     "hashed JS asset gets immutable cache",
			path:     "/assets/app-123.js",
			wantCT:   "application/javascript; charset=utf-8",
			wantCC:   "public, max-age=31536000, immutable",
			wantBody: "console.log('bins');",
		},
		{
			name:     "hashed MJS asset",
			path:     "/assets/mod-123.mjs",
			wantCT:   "application/javascript; charset=utf-8",
			wantCC:   "public, max-age=31536000, immutable",
			wantBody: "export default 1;",
		},
		{
			name:     "hashed CSS asset",
			path:     "/assets/style-123.css",
			wantCT:   "text/css; charset=utf-8",
			wantCC:   "public, max-age=31536000, immutable",
			wantBody: "body{color:#fff}",
		},
		{
			name:     "woff2 font asset",
			path:     "/assets/font.woff2",
			wantCT:   "font/woff2",
			wantCC:   "public, max-age=31536000, immutable",
			wantBody: "wOF2",
		},
		{
			name:     "png asset",
			path:     "/assets/logo.png",
			wantCT:   "image/png",
			wantCC:   "public, max-age=31536000, immutable",
			wantBody: "\x89PNG",
		},
		{
			name:     "root svg asset",
			path:     "/favicon.svg",
			wantCT:   "image/svg+xml",
			wantCC:   "public, max-age=3600",
			wantBody: "<svg></svg>",
		},
		{
			name:     "directory path falls back to index.html",
			path:     "/assets",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
		{
			name:     "missing asset falls back to index.html",
			path:     "/assets/does-not-exist.js",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
		{
			name:     "path traversal falls back to index.html",
			path:     "/../secret.txt",
			wantCT:   "text/html; charset=utf-8",
			wantCC:   "no-store",
			wantBody: "<!doctype html><html><body>SPA</body></html>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
				Method: "GET",
				Path:   tc.path,
			})
			if err != nil {
				t.Fatalf("Handle(%q) err = %v", tc.path, err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Handle(%q) status = %d, want 200", tc.path, resp.StatusCode)
			}
			if got := resp.Headers["Content-Type"]; got != tc.wantCT {
				t.Fatalf("Handle(%q) Content-Type = %q, want %q", tc.path, got, tc.wantCT)
			}
			if got := resp.Headers["Cache-Control"]; got != tc.wantCC {
				t.Fatalf("Handle(%q) Cache-Control = %q, want %q", tc.path, got, tc.wantCC)
			}
			if got := string(resp.Body); got != tc.wantBody {
				t.Fatalf("Handle(%q) body = %q, want %q", tc.path, got, tc.wantBody)
			}
		})
	}
}

func TestNewInsightsBroadcastAndLifecycleRoutes(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
					{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3":
			w.Header().Set("ETag", `"etag-3"`)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v2/admin/users/3":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"session_id": "s-3", "user_id": "3", "username": "david", "media_title": "Dune", "play_method": "direct_play"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/sessions/s-3/message":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: ts.URL,
		APIKey:      "scoped-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := svc.CreateBin(context.Background(), service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}, service.BinInput{
		Name:             "Oakwood Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2},
		MaxAccounts:      8,
		AllowStopStreams: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/bins/{binId}/insights?range=today
	q, _ := structpb.NewStruct(map[string]any{"range": "today"})
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/bins/" + bin.ID + "/insights",
		Query:   q,
		Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET insights = %+v err=%v", resp, err)
	}
	var ins service.BinInsightsView
	if err := json.Unmarshal(resp.Body, &ins); err != nil || ins.Range != "today" || len(ins.HourlyActivity) != 24 {
		t.Fatalf("unexpected insights payload: %+v err=%v", ins, err)
	}

	// 2. POST /api/bins/{binId}/broadcast
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "POST",
		Path:    "/api/bins/" + bin.ID + "/broadcast",
		Headers: mgrHeaders,
		Body:    []byte(`{"message":"Hello Bin!"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST broadcast = %+v err=%v", resp, err)
	}
	var bc service.BinBroadcastResult
	if err := json.Unmarshal(resp.Body, &bc); err != nil || bc.Sent != 1 {
		t.Fatalf("unexpected broadcast payload: %+v err=%v", bc, err)
	}

	// 3. PUT /api/bins/{binId}/lifecycle
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "PUT",
		Path:    "/api/bins/" + bin.ID + "/lifecycle",
		Headers: mgrHeaders,
		Body:    []byte(`{"dormant_auto_disable_days":30,"sweep_now":false}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT lifecycle = %+v err=%v", resp, err)
	}

	// 4. POST /api/bins/{binId}/lifecycle/sweep
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "POST",
		Path:    "/api/bins/" + bin.ID + "/lifecycle/sweep",
		Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST lifecycle/sweep = %+v err=%v", resp, err)
	}
	var sw service.LifecycleSweepResult
	if err := json.Unmarshal(resp.Body, &sw); err != nil || sw.DormantAutoDisableDays != 30 {
		t.Fatalf("unexpected lifecycle/sweep payload: %+v err=%v", sw, err)
	}

	// 5. PUT /api/bins/{binId}/members/3/lifecycle
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "PUT",
		Path:    "/api/bins/" + bin.ID + "/members/3/lifecycle",
		Headers: mgrHeaders,
		Body:    []byte(`{"expires_at":"2026-12-31","expiry_action":"disable","note":"Holiday guest"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT members/3/lifecycle = %+v err=%v", resp, err)
	}
	var mv service.BinMemberView
	if err := json.Unmarshal(resp.Body, &mv); err != nil || mv.MemberNote != "Holiday guest" || mv.ExpiresAt == nil {
		t.Fatalf("unexpected member lifecycle payload: %+v err=%v", mv, err)
	}
}

func TestPowerFeatureRoutes(t *testing.T) {
	inviteCode := map[string]any{
		"id":              "ic-1",
		"code":            "BIN-HERO",
		"label":           "Oakwood",
		"note":            "Family",
		"access_group_id": "10",
		"max_uses":        4,
		"use_count":       1,
		"enabled":         true,
	}
	codeCreated := false
	codeDeleted := false
	createdUsers := map[string]map[string]any{}

	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "10", "name": "Oakwood Bin", "library_ids": []string{"lib-1"}, "group_max_streams": 4, "max_streams": 4, "transcode_allowed": true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "library_ids": []string{"lib-1"}, "group_max_streams": 4, "max_streams": 4, "transcode_allowed": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			items := []map[string]any{
				{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
				{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
			}
			for _, u := range createdUsers {
				items = append(items, u)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/users":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			u := map[string]any{
				"id":              "99",
				"username":        body["username"],
				"email":           body["email"],
				"role":            "user",
				"enabled":         true,
				"access_group_id": body["access_group_id"],
				"created_at":      "2026-01-01T00:00:00Z",
			}
			createdUsers["99"] = u
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "99"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3":
			w.Header().Set("ETag", `"etag-3"`)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/99":
			_ = json.NewEncoder(w).Encode(createdUsers["99"])
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-2", "name": "Sarah", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-3", "name": "David", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles/p-2/libraries":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "lib-1", "name": "Movies", "type": "movies"}}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v2/admin/users/3/profiles/p-3/allowed-titles/movie:1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v2/admin/users/3/profiles/p-3/allowed-titles/movie:1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invite-codes":
			if !codeCreated || codeDeleted {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{inviteCode}})
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/invite-codes":
			codeCreated = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(inviteCode)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v2/admin/invite-codes/ic-1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for k, v := range body {
				inviteCode[k] = v
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v2/admin/invite-codes/ic-1":
			codeDeleted = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v2/admin/sessions" || r.URL.Path == "/api/v2/admin/requests" || r.URL.Path == "/api/v2/admin/invitations"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	whTarget, _ := url.Parse(whSrv.URL)

	svc, err := service.New(service.Config{
		SiloBaseURL: siloSrv.URL,
		APIKey:      "scoped-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.SetWebhookHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			cloned.URL.Scheme = whTarget.Scheme
			cloned.URL.Host = whTarget.Host
			return whSrv.Client().Transport.RoundTrip(cloned)
		}),
	})
	bin, err := svc.CreateBin(context.Background(), service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}, service.BinInput{
		Name:           "Oakwood Bin",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2},
		MaxAccounts:    8,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. Invite code create, PUT update, DELETE
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/invite-codes", Headers: mgrHeaders,
		Body: []byte(`{"code":"BIN-HERO","label":"Oakwood","note":"Family","max_uses":4}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST invite-codes = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/invite-codes/ic-1", Headers: mgrHeaders,
		Body: []byte(`{"max_uses":3,"enabled":false}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT invite-codes/ic-1 = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/invite-codes/ic-1", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE invite-codes/ic-1 = %+v err=%v", resp, err)
	}

	// 2. Libraries + Timed Passes GET / POST / DELETE
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/libraries", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"Movies"`) {
		t.Fatalf("GET libraries = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/passes", Headers: mgrHeaders,
		Body: []byte(`{"user_id":3,"profile_id":"p-3","kind":"title_unlock","title_id":"movie:1","title_name":"Dune","duration_hours":4}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST passes = %+v err=%v", resp, err)
	}
	var passView service.TimedPassView
	if err := json.Unmarshal(resp.Body, &passView); err != nil || passView.ID == "" {
		t.Fatalf("decode passView: %v (%s)", err, string(resp.Body))
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/passes", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), passView.ID) {
		t.Fatalf("GET passes = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/passes/" + passView.ID, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE passes/{id} = %+v err=%v", resp, err)
	}

	// 3. Guest Pass POST
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/guest-pass", Headers: mgrHeaders,
		Body: []byte(`{"label":"Weekend Guest","duration_hours":24}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST guest-pass = %+v err=%v", resp, err)
	}

	// 4. Webhooks GET / PUT / test / digest-now
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/webhooks", Headers: mgrHeaders,
		Body: []byte(`{"enabled":true,"url":"https://hooks.example.com/bin","format":"generic","weekly_digest_enabled":true,"digest_day":0,"digest_hour":18,"digest_timezone":"UTC"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT webhooks = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/webhooks", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET webhooks = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/test", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"ok":true`) {
		t.Fatalf("POST webhooks/test = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/digest-now", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"ok":true`) {
		t.Fatalf("POST webhooks/digest-now = %+v err=%v", resp, err)
	}

	// 5. ScheduledTask Run includes timed_passes_reverted.
	taskResp, err := srv.Run(context.Background(), &pluginv1.RunScheduledTaskRequest{})
	if err != nil {
		t.Fatalf("Run scheduled task: %v", err)
	}
	if _, ok := taskResp.GetOutput().AsMap()["timed_passes_reverted"]; !ok {
		t.Fatalf("Run output missing timed_passes_reverted: %+v", taskResp.GetOutput().AsMap())
	}
}

func TestDeepInsightsAndAutomationRoutes(t *testing.T) {
	now := time.Now().UTC()
	approved := []string{}

	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
					{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-2", "name": "Sarah", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-3", "name": "David", "is_primary": true}}})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v2/admin/users/2/profiles/p-2/sections/settings" || r.URL.Path == "/api/v2/admin/users/3/profiles/p-3/sections/settings"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "continue_watching", "title": "Continue Watching", "section_type": "continue_watching", "position": 0},
					{"id": "recently_added", "title": "Recently Added", "section_type": "recently_added", "position": 1},
				},
			})
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/sections"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"session_id":          "hist-1",
						"user_id":             "3",
						"username":            "david",
						"profile_name":        "David",
						"media_item_id":       "m:1",
						"media_title":         "Dune",
						"media_type":          "movie",
						"library_name":        "Movies",
						"play_method":         "transcode",
						"target_bitrate_kbps": 8000,
						"client_name":         "Chrome",
						"stream_location":     "remote",
						"started_at":          now.Add(-2 * time.Hour).Format(time.RFC3339),
						"ended_at":            now.Add(-1 * time.Hour).Format(time.RFC3339),
						"played_seconds":      1800,
						"duration_seconds":    7200,
						"end_reason":          "terminated",
					},
				},
				"page": map[string]any{"has_more": false},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":                   "req-1",
						"requested_by_user_id": "3",
						"title":                "Inception",
						"media_type":           "movie",
						"status":               "pending",
						"state":                "pending",
						"outcome":              "active",
						"created_at":           now.Add(-10 * time.Minute).Format(time.RFC3339),
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/requests/req-1/approve":
			approved = append(approved, "req-1")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v2/admin/invitations" || r.URL.Path == "/api/v2/admin/invite-codes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: siloSrv.URL,
		APIKey:      "scoped-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := svc.CreateBin(context.Background(), service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}, service.BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowHomeLayout:        true,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}
	memberHeaders := map[string]string{
		"X-Silo-User-Id":         "3",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "david",
		"X-Silo-Access-Group-Id": "10",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/bins/{binId}/insights?range=90d
	q90, _ := structpb.NewStruct(map[string]any{"range": "90d"})
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/insights", Query: q90, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET insights 90d = %+v err=%v", resp, err)
	}
	var ins service.BinInsightsView
	if err := json.Unmarshal(resp.Body, &ins); err != nil || ins.Range != "90d" || len(ins.KilledStreams) != 1 || ins.Bandwidth.RemoteSessions != 1 {
		t.Fatalf("unexpected 90d insights: %+v err=%v", ins, err)
	}

	// 2. GET /api/bins/{binId}/activity with filters
	qAct, _ := structpb.NewStruct(map[string]any{
		"range": "30d", "user_id": "3", "method": "transcode", "location": "remote", "outcome": "terminated", "q": "Dune", "limit": "50",
	})
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/activity", Query: qAct, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET activity = %+v err=%v", resp, err)
	}
	var act service.BinActivityView
	if err := json.Unmarshal(resp.Body, &act); err != nil || act.TotalMatched != 1 || act.Items[0].SessionID != "hist-1" {
		t.Fatalf("unexpected activity response: %+v err=%v", act, err)
	}

	// 3. Onboarding GET / PUT + Member POST complete + GET /api/member/hub
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/onboarding", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "Welcome to Oakwood Bin") {
		t.Fatalf("GET onboarding = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/onboarding", Headers: mgrHeaders,
		Body: []byte(`{"enabled":true,"headline":"Welcome Aboard","welcome_message":"Enjoy!","house_rules":["Rule 1"],"show_direct_play_tips":true,"show_apply_home_step":true}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "Welcome Aboard") {
		t.Fatalf("PUT onboarding = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/member/onboarding/complete", Headers: memberHeaders,
		Body: []byte(`{"completed":true}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"completed":true`) {
		t.Fatalf("POST member/onboarding/complete = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/member/hub", Headers: memberHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET member/hub = %+v err=%v", resp, err)
	}
	var hub service.MemberHubView
	if err := json.Unmarshal(resp.Body, &hub); err != nil || hub.Onboarding == nil || !hub.Onboarding.Completed || hub.Rewind == nil || hub.Rewind.TotalPlays != 1 {
		t.Fatalf("unexpected member hub onboarding/rewind: %+v err=%v", hub, err)
	}

	// 4. Scheduled Seasonal Home Screens routes
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/home-layout/schedules", Headers: mgrHeaders,
		Body: []byte(`{"name":"Holiday Mode","enabled":true,"start_date":"2026-12-20","end_date":"2026-12-31","timezone":"UTC","auto_push":true,"rows":[{"id":"recently_added","title":"Recently Added","kind":"system","section_id":"recently_added","visible":true,"position":0}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST home-layout/schedules = %+v err=%v", resp, err)
	}
	var sched store.ScheduledHomeLayout
	if err := json.Unmarshal(resp.Body, &sched); err != nil || sched.ID == "" {
		t.Fatalf("decode schedule: %v (%s)", err, string(resp.Body))
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout/schedules/" + sched.ID, Headers: mgrHeaders,
		Body: []byte(`{"name":"Holiday Mode v2","enabled":true,"start_date":"2026-12-20","end_date":"2026-12-31","timezone":"UTC","auto_push":true,"rows":[{"id":"recently_added","title":"Recently Added","kind":"system","section_id":"recently_added","visible":true,"position":0}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT home-layout/schedules/{id} = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/home-layout/schedules/" + sched.ID + "/activate", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), sched.ID) {
		t.Fatalf("POST activate schedule = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/home-layout/schedules/restore-default", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST restore-default = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/home-layout/schedules/" + sched.ID, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE home-layout/schedules/{id} = %+v err=%v", resp, err)
	}

	// 5. Smart Request Auto-Moderation Rules routes
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/request-rules", Headers: mgrHeaders,
		Body: []byte(`{"name":"Auto-approve movies","enabled":true,"action":"approve","scope_kind":"bin","media_type":"movie","max_per_week":3}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST request-rules = %+v err=%v", resp, err)
	}
	var rrule store.RequestAutoRule
	if err := json.Unmarshal(resp.Body, &rrule); err != nil || rrule.ID == "" {
		t.Fatalf("decode request rule: %v (%s)", err, string(resp.Body))
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/request-rules", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), rrule.ID) {
		t.Fatalf("GET request-rules = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/request-rules/" + rrule.ID, Headers: mgrHeaders,
		Body: []byte(`{"name":"Auto-approve movies","enabled":false,"priority":10,"action":"approve","scope_kind":"bin","media_type":"movie","max_per_week":4}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT request-rules/{id} = %+v err=%v", resp, err)
	}
	// Dry-run preview with empty body defaults include_disabled=true (matches draft rule without mutating!).
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/request-rules/preview", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST request-rules/preview (default) = %+v err=%v", resp, err)
	}
	var prevDefault service.RequestAutoPreviewResult
	if err := json.Unmarshal(resp.Body, &prevDefault); err != nil || len(prevDefault.Items) != 1 ||
		prevDefault.Items[0].Action != "approve" || prevDefault.Items[0].MatchedRuleEnabled || len(approved) != 0 {
		t.Fatalf("unexpected default preview: %+v approved=%+v err=%v", prevDefault, approved, err)
	}
	// Dry-run preview with include_disabled=false skips disabled draft rule -> manual!
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/request-rules/preview", Headers: mgrHeaders,
		Body: []byte(`{"include_disabled":false}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST request-rules/preview (enabled only) = %+v err=%v", resp, err)
	}
	var prevEnabledOnly service.RequestAutoPreviewResult
	if err := json.Unmarshal(resp.Body, &prevEnabledOnly); err != nil || len(prevEnabledOnly.Items) != 1 ||
		prevEnabledOnly.Items[0].Action != "manual" {
		t.Fatalf("unexpected enabled-only preview: %+v err=%v", prevEnabledOnly, err)
	}
	// Re-enable rule and run-now.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/request-rules/" + rrule.ID, Headers: mgrHeaders,
		Body: []byte(`{"name":"Auto-approve movies","enabled":true,"priority":10,"action":"approve","scope_kind":"bin","media_type":"movie","max_per_week":4}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT request-rules/{id} re-enable = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/request-rules/run-now", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST request-rules/run-now = %+v err=%v", resp, err)
	}
	var evalRes service.RequestAutoEvalResult
	if err := json.Unmarshal(resp.Body, &evalRes); err != nil || evalRes.Approved != 1 || len(approved) != 1 {
		t.Fatalf("unexpected run-now result: %+v approved=%+v err=%v", evalRes, approved, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/request-rules/" + rrule.ID, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE request-rules/{id} = %+v err=%v", resp, err)
	}

	// 6. ScheduledTask Run reports new counters.
	taskResp, err := srv.Run(context.Background(), &pluginv1.RunScheduledTaskRequest{})
	if err != nil {
		t.Fatalf("Run scheduled task: %v", err)
	}
	outMap := taskResp.GetOutput().AsMap()
	for _, k := range []string{"home_schedules_synced", "requests_auto_approved", "requests_auto_declined"} {
		if _, ok := outMap[k]; !ok {
			t.Fatalf("Run output missing %q: %+v", k, outMap)
		}
	}
}

func TestSanitizedHTTP500ErrorResponse(t *testing.T) {
	// Upstream Silo fails with 500 and a sensitive internal stack trace.
	failingSilo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"pq: secret database credential leak"}`))
	}))
	defer failingSilo.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: failingSilo.URL,
		APIKey:      "k",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET",
		Path:   "/api/owner/overview",
		Headers: map[string]string{
			"X-Silo-User-Id":         "1",
			"X-Silo-User-Role":       "admin",
			"X-Silo-User-Name":       "owner",
			"X-Silo-Profile-Primary": "true",
		},
	})
	if err != nil {
		t.Fatalf("Handle returned transport err: %v", err)
	}
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d (%s)", resp.StatusCode, string(resp.Body))
	}
	var payload map[string]string
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		t.Fatalf("decode error JSON: %v", err)
	}
	if payload["error"] != "Internal server error." {
		t.Fatalf("expected sanitized 500 error message, got %q", payload["error"])
	}
	if strings.Contains(string(resp.Body), "secret") || strings.Contains(string(resp.Body), "pq:") {
		t.Fatalf("500 response leaked upstream internals: %s", string(resp.Body))
	}
}

func TestMultiDestinationWebhookRoutes(t *testing.T) {
	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10", "created_at": "2026-01-01T00:00:00Z"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: siloSrv.URL,
		APIKey:      "k",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var lastSig string
	svc.SetWebhookHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			lastSig = req.Header.Get("X-Silo-Signature")
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
			}, nil
		}),
	})

	owner := service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, service.BinInput{
		Name: "Oakwood Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}, MaxAccounts: 8, AllowInsights: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Id":      "p-sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. POST /api/bins/{binId}/webhooks/destinations (Generic + HMAC)
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/destinations", Headers: mgrHeaders,
		Body: []byte(`{"name":"Ops Hook","type":"generic","url":"https://hooks.example.com/secret-path-123","enabled":true,"events":["time_stop","sharing_alert"],"generate_signing_secret":true,"weekly_digest_enabled":true,"weekly_digest_day":0,"weekly_digest_hour":18,"weekly_digest_timezone":"UTC"}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST destinations = %+v err=%v", resp, err)
	}
	var created service.WebhookDestinationMutationResult
	if err := json.Unmarshal(resp.Body, &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.Destination.ID == "" || created.SigningSecret == "" || !created.Destination.HasSigningSecret || created.Destination.URLHost != "hooks.example.com" {
		t.Fatalf("unexpected created destination: %+v", created)
	}

	// 2. GET /api/bins/{binId}/webhooks -> never exposes signing_secret or full URL!
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/webhooks", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET webhooks = %+v err=%v", resp, err)
	}
	if strings.Contains(string(resp.Body), created.SigningSecret) || strings.Contains(string(resp.Body), "secret-path-123") {
		t.Fatalf("GET webhooks leaked secret/url: %s", string(resp.Body))
	}
	var whView service.BinWebhooksView
	if err := json.Unmarshal(resp.Body, &whView); err != nil {
		t.Fatalf("decode GET webhooks: %v", err)
	}
	if len(whView.Destinations) != 1 || len(whView.EventCatalog) != 17 || !whView.AllowInsights {
		t.Fatalf("unexpected BinWebhooksView: dests=%d catalog=%d allow_insights=%v", len(whView.Destinations), len(whView.EventCatalog), whView.AllowInsights)
	}

	// 3. PUT /api/bins/{binId}/webhooks/destinations/{destId} (blank URL preserves existing)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/webhooks/destinations/" + created.Destination.ID, Headers: mgrHeaders,
		Body: []byte(`{"name":"Ops Hook Updated","type":"generic","url":"","enabled":true,"events":["time_stop"],"weekly_digest_enabled":true,"weekly_digest_day":1,"weekly_digest_hour":12,"weekly_digest_timezone":"UTC"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "Ops Hook Updated") {
		t.Fatalf("PUT destinations/{id} = %+v err=%v", resp, err)
	}

	// 4. POST /api/bins/{binId}/webhooks/destinations/{destId}/test
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/destinations/" + created.Destination.ID + "/test", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"ok":true`) {
		t.Fatalf("POST destinations/{id}/test = %+v err=%v", resp, err)
	}
	if !strings.HasPrefix(lastSig, "sha256=") {
		t.Fatalf("expected X-Silo-Signature header on test, got %q", lastSig)
	}

	// 5. POST /api/bins/{binId}/webhooks/destinations/{destId}/rotate-secret
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/destinations/" + created.Destination.ID + "/rotate-secret", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST rotate-secret = %+v err=%v", resp, err)
	}
	var rotated service.WebhookDestinationMutationResult
	if err := json.Unmarshal(resp.Body, &rotated); err != nil || rotated.SigningSecret == "" || rotated.SigningSecret == created.SigningSecret {
		t.Fatalf("unexpected rotated secret: %+v err=%v", rotated, err)
	}

	// 6. POST /api/bins/{binId}/webhooks/destinations/{destId}/digest/send
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/destinations/" + created.Destination.ID + "/digest/send", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"ok":true`) {
		t.Fatalf("POST destinations/{id}/digest/send = %+v err=%v", resp, err)
	}

	// 7. POST /api/bins/{binId}/webhooks/digest/send (legacy alias)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/webhooks/digest/send", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"ok":true`) {
		t.Fatalf("POST webhooks/digest/send = %+v err=%v", resp, err)
	}

	// 8. DELETE /api/bins/{binId}/webhooks/destinations/{destId}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/webhooks/destinations/" + created.Destination.ID, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE destinations/{id} = %+v err=%v", resp, err)
	}
}

func TestScopedHomeLayoutRoutes(t *testing.T) {
	pushedTo := map[string][]map[string]any{}
	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4},
					{"id": "11", "parent_group_id": "10", "name": "Family Kids", "group_max_streams": 2},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/11":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "11", "parent_group_id": "10", "name": "Family Kids", "group_max_streams": 2})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10"},
					{"id": "3", "username": "david", "role": "user", "enabled": true, "access_group_id": "10"},
					{"id": "5", "username": "emma", "role": "user", "enabled": true, "access_group_id": "11"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/5/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-emma", "name": "Emma", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-david", "name": "David", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-sarah", "name": "Sarah", "is_primary": true}}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sections/settings"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "sec-cw", "section_type": "continue_watching", "title": "Continue Watching", "position": 0},
				{"id": "sec-ra", "section_type": "recently_added", "title": "Recently Added", "position": 1},
			}})
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/sections"):
			var body struct {
				Overrides []map[string]any `json:"overrides"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			pushedTo[r.URL.Path] = body.Overrides
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: siloSrv.URL,
		APIKey:      "k",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := svc.CreateBin(context.Background(), service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}, service.BinInput{
		Name:            "Oakwood Bin",
		AccessGroupID:   10,
		ManagerUserIDs:  []int{2},
		MaxAccounts:     8,
		AllowHomeLayout: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}
	emmaHeaders := map[string]string{
		"X-Silo-User-Id":         "5",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "emma",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/bins/{binId}/home-layout returns default apply_mode="once" and non-nil scoped_layouts=[].
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/home-layout", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET home-layout = %+v err=%v", resp, err)
	}
	if !strings.Contains(string(resp.Body), `"scoped_layouts":[]`) {
		t.Fatalf("expected non-nil empty scoped_layouts array in JSON, got %s", string(resp.Body))
	}

	// 2. PUT /api/bins/{binId}/home-layout saves apply_mode="always".
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout", Headers: mgrHeaders,
		Body: []byte(`{"auto_apply":true,"apply_mode":"always","rows":[{"id":"cw","title":"Continue Watching","kind":"system","section_id":"continue_watching","visible":true}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"home_apply_mode":"always"`) {
		t.Fatalf("PUT home-layout = %+v err=%v", resp, err)
	}

	// 3. PUT /api/bins/{binId}/home-layout/scopes targeting parent group returns 400.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout/scopes", Headers: mgrHeaders,
		Body: []byte(`{"scope_kind":"sub_group","target_group_id":10,"rows":[]}`),
	})
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT scopes parent group = %+v err=%v, want 400", resp, err)
	}

	// 4. PUT /api/bins/{binId}/home-layout/scopes creates Sub-Bin 11 override.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout/scopes", Headers: mgrHeaders,
		Body: []byte(`{"scope_kind":"sub_group","target_group_id":11,"apply_mode":"once","auto_apply_new_member":true,"rows":[{"id":"cw","title":"Continue Watching","kind":"system","section_id":"continue_watching","visible":true},{"id":"ra","title":"Recently Added","kind":"system","section_id":"recently_added","visible":false}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT scopes sub_group = %+v err=%v", resp, err)
	}
	var hlView service.HomeLayoutView
	if err := json.Unmarshal(resp.Body, &hlView); err != nil {
		t.Fatalf("decode HomeLayoutView: %v", err)
	}
	if hlView.ApplyMode != "always" || len(hlView.ScopedLayouts) != 1 || !strings.HasPrefix(hlView.ScopedLayouts[0].ID, "hl_") || hlView.ScopedLayouts[0].TargetLabel != "Family Kids" {
		t.Fatalf("unexpected HomeLayoutView after upsert: %+v", hlView)
	}
	scopeID := hlView.ScopedLayouts[0].ID

	// 5. POST /api/bins/{binId}/home-layout/scopes/{scopeId}/push pushes ONLY to Emma (Sub-Bin 11).
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/home-layout/scopes/" + scopeID + "/push", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST scopes/{id}/push = %+v err=%v", resp, err)
	}
	var pushRes service.HomeLayoutPushResult
	if err := json.Unmarshal(resp.Body, &pushRes); err != nil || pushRes.Applied != 1 || pushRes.Failed != 0 {
		t.Fatalf("unexpected scoped push result: %+v err=%v", pushRes, err)
	}
	if len(pushedTo["/api/v2/admin/users/5/profiles/p-emma/sections"]) != 2 || len(pushedTo["/api/v2/admin/users/3/profiles/p-david/sections"]) != 0 {
		t.Fatalf("unexpected pushed sections map: %+v", pushedTo)
	}

	// 6. GET /api/member/hub for Emma reports Sub-Bin source and apply mode.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/member/hub", Headers: emmaHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET member/hub emma = %+v err=%v", resp, err)
	}
	var emmaHub service.MemberHubView
	if err := json.Unmarshal(resp.Body, &emmaHub); err != nil {
		t.Fatalf("decode emma hub: %v", err)
	}
	if emmaHub.HomeLayoutSource != "Sub-Bin: Family Kids" || emmaHub.HomeLayoutApplyMode != "once" || emmaHub.HomeLayoutAppliedAt == "" {
		t.Fatalf("unexpected emma hub home layout fields: source=%q mode=%q appliedAt=%q", emmaHub.HomeLayoutSource, emmaHub.HomeLayoutApplyMode, emmaHub.HomeLayoutAppliedAt)
	}

	// 7. DELETE /api/bins/{binId}/home-layout/scopes/{scopeId} removes override and returns updated HomeLayoutView.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/home-layout/scopes/" + scopeID, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE scopes/{id} = %+v err=%v", resp, err)
	}
	var afterDel service.HomeLayoutView
	if err := json.Unmarshal(resp.Body, &afterDel); err != nil || len(afterDel.ScopedLayouts) != 0 {
		t.Fatalf("expected 0 scoped layouts after delete, got %+v err=%v", afterDel, err)
	}
}

func TestProfileTargetingRoutes(t *testing.T) {
	now := time.Now().UTC()
	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4},
					{"id": "11", "parent_group_id": "10", "name": "Family Kids", "group_max_streams": 2},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10"},
					{"id": "5", "username": "emma", "role": "user", "enabled": true, "access_group_id": "11"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "p-sarah", "name": "Sarah", "is_primary": true, "is_child": false},
				{"id": "p-sarah-kid", "name": "Leo", "is_primary": false, "is_child": true, "max_content_rating": "PG"},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/5/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "p-emma", "name": "Emma", "is_primary": true, "is_child": false},
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/sections/settings"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "sec-cw", "section_type": "continue_watching", "title": "Continue Watching", "position": 0},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"session_id": "s-sarah", "user_id": "2", "username": "sarah", "profile_id": "p-sarah", "profile_name": "Sarah",
						"media_item_id": "m1", "media_title": "Dune", "media_type": "movie", "play_method": "direct_play",
						"started_at": now.Add(-2 * time.Hour).Format(time.RFC3339), "ended_at": now.Add(-1 * time.Hour).Format(time.RFC3339),
					},
					{
						"session_id": "s-leo", "user_id": "2", "username": "sarah", "profile_id": "p-sarah-kid", "profile_name": "Leo",
						"media_item_id": "m2", "media_title": "Bluey", "media_type": "episode", "play_method": "direct_play",
						"started_at": now.Add(-90 * time.Minute).Format(time.RFC3339), "ended_at": now.Add(-60 * time.Minute).Format(time.RFC3339),
					},
				},
				"page": map[string]any{"has_more": false},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{SiloBaseURL: siloSrv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := svc.CreateBin(context.Background(), service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}, service.BinInput{
		Name:                   "Oakwood Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            8,
		AllowHomeLayout:        true,
		AllowRequestModeration: true,
		AllowInsights:          true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	mgrHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/bins/{binId}/profiles
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/profiles", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET profiles = %+v err=%v", resp, err)
	}
	var profResp struct {
		Items []service.BinMemberProfileOption `json:"items"`
	}
	if err := json.Unmarshal(resp.Body, &profResp); err != nil || len(profResp.Items) != 3 {
		t.Fatalf("expected 3 profile options, got %+v err=%v", profResp, err)
	}

	// 2. PUT /api/bins/{binId}/home-layout with profile_scope="all" and PUT scopes with scope_kind="profile"
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout", Headers: mgrHeaders,
		Body: []byte(`{"auto_apply":true,"apply_mode":"once","profile_scope":"all","rows":[{"id":"cw","title":"Continue Watching","kind":"system","section_id":"continue_watching","visible":true}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"home_profile_scope":"all"`) {
		t.Fatalf("PUT home-layout profile_scope = %+v err=%v", resp, err)
	}

	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/home-layout/scopes", Headers: mgrHeaders,
		Body: []byte(`{"scope_kind":"profile","target_user_id":2,"target_profile_id":"p-sarah-kid","apply_mode":"always","rows":[{"id":"cw","title":"Continue Watching","kind":"system","section_id":"continue_watching","visible":true}]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT home-layout/scopes profile = %+v err=%v", resp, err)
	}
	var hl service.HomeLayoutView
	if err := json.Unmarshal(resp.Body, &hl); err != nil || hl.ProfileScope != "all" || len(hl.ScopedLayouts) != 1 || hl.ScopedLayouts[0].TargetLabel != "sarah / Leo" {
		t.Fatalf("unexpected HomeLayoutView after profile scope upsert: %+v err=%v", hl, err)
	}

	// 3. POST /api/bins/{binId}/request-rules with scope_kind="profile"
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/request-rules", Headers: mgrHeaders,
		Body: []byte(`{"name":"Kids Gate","enabled":true,"priority":10,"action":"decline","scope_kind":"profile","target_profile_keys":["2:p-sarah-kid"],"media_type":"any"}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST request-rules profile = %+v err=%v", resp, err)
	}
	var rule store.RequestAutoRule
	if err := json.Unmarshal(resp.Body, &rule); err != nil || rule.ScopeKind != "profile" || rule.TargetLabel != "sarah / Leo" || len(rule.TargetProfileKeys) != 1 {
		t.Fatalf("unexpected profile request rule: %+v err=%v", rule, err)
	}

	// 4. GET /api/bins/{binId}/activity?profile_name=leo
	q, _ := structpb.NewStruct(map[string]any{"range": "7d", "profile_name": "leo"})
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/activity", Query: q, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET activity?profile_name=leo = %+v err=%v", resp, err)
	}
	var act service.BinActivityView
	if err := json.Unmarshal(resp.Body, &act); err != nil || act.TotalMatched != 1 || len(act.Items) != 1 || act.Items[0].ProfileName != "Leo" {
		t.Fatalf("unexpected activity filtered by profile_name: %+v err=%v", act, err)
	}
}

func TestNewFeatureRoutesDispatchAndUnescapedDeviceKey(t *testing.T) {
	now := time.Now().UTC()
	approvedReqs := []string{}
	allowedTitles := []string{}

	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "10", "name": "Oakwood Bin", "group_max_streams": 4})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10"},
					{"id": "3", "username": "alex", "role": "user", "enabled": true, "access_group_id": "10"},
					{"id": "4", "username": "maya", "role": "user", "enabled": true, "access_group_id": "10"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-2", "name": "Sarah", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "p-3", "name": "Alex", "is_primary": true}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/4/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "p-4", "name": "Maya", "is_primary": true},
				{"id": "p-4-kid", "name": "Leo", "is_primary": false, "is_child": true},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles/p-2/catalog":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"content_id": "movie:martian", "title": "The Martian", "type": "movie", "year": 2015, "content_rating": "PG-13", "added_at": now.Add(-2 * time.Hour).Format(time.RFC3339)},
			}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v2/admin/users/4/profiles/p-4-kid/allowed-titles/movie:martian":
			allowedTitles = append(allowedTitles, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{
					"session_id": "s-4", "user_id": "4", "username": "maya", "profile_id": "p-4", "profile_name": "Maya",
					"media_title": "Dune", "media_type": "movie", "play_method": "direct_play",
					"client_name": "Roku Ultra", "device_id": "roku-lr-1", "device_platform": "Roku", "client_ip": "192.168.1.50",
					"started_at": now.Add(-10 * time.Minute).Format(time.RFC3339),
				},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "req-1", "requested_by_user_id": "4", "title": "Arrival", "media_type": "movie", "tmdb_id": 329865, "status": "pending", "state": "pending", "outcome": "active", "created_at": now.Format(time.RFC3339)},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/requests/req-1/approve":
			approvedReqs = append(approvedReqs, "req-1")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v2/admin/invitations" || r.URL.Path == "/api/v2/admin/invite-codes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{SiloBaseURL: siloSrv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ownerViewer := service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), ownerViewer, service.BinInput{
		Name:             "Oakwood Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2, 3},
		ManagerRoles:     map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:      8,
		AllowStopStreams: true,
		AllowInsights:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := New(svc)
	ownerHeaders := map[string]string{
		"X-Silo-User-Id": "1", "X-Silo-User-Role": "admin", "X-Silo-User-Name": "owner", "X-Silo-Profile-Primary": "true",
	}
	mgrHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Role": "user", "X-Silo-User-Name": "sarah", "X-Silo-Profile-Primary": "true",
	}
	helperHeaders := map[string]string{
		"X-Silo-User-Id": "3", "X-Silo-User-Role": "user", "X-Silo-User-Name": "alex", "X-Silo-Profile-Primary": "true",
	}
	mayaKidHeaders := map[string]string{
		"X-Silo-User-Id": "4", "X-Silo-User-Role": "user", "X-Silo-User-Name": "maya", "X-Silo-Profile-Id": "p-4-kid", "X-Silo-Profile-Name": "Leo", "X-Silo-Profile-Primary": "false",
	}

	// 1. POST /api/owner/demand-radar/approve (non-admin 403, admin 200)
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/owner/demand-radar/approve", Headers: mgrHeaders,
		Body: []byte(`{"request_ids":["req-1"]}`),
	})
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin demand-radar/approve = %+v err=%v, want 403", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/owner/demand-radar/approve", Headers: ownerHeaders,
		Body: []byte(`{"request_ids":["req-1"]}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || len(approvedReqs) != 1 {
		t.Fatalf("admin demand-radar/approve = %+v approved=%+v err=%v", resp, approvedReqs, err)
	}

	// 2. PUT /api/bins/{binId}/managers/{userId}/role (helper 403, full manager 200)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/managers/3/role", Headers: helperHeaders,
		Body: []byte(`{"role":"manager"}`),
	})
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper self-promote = %+v err=%v, want 403", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/managers/3/role", Headers: mgrHeaders,
		Body: []byte(`{"role":"manager"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("full manager promote role = %+v err=%v", resp, err)
	}
	// Full manager CANNOT demote another Full Manager (owner-only per F01); owner CAN.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/managers/3/role", Headers: mgrHeaders,
		Body: []byte(`{"role":"helper"}`),
	})
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("full manager demote peer full manager = %+v err=%v, want 403", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/managers/3/role", Headers: ownerHeaders,
		Body: []byte(`{"role":"helper"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("owner demote role = %+v err=%v", resp, err)
	}

	// 3. Devices routes including URL-escaped deviceKey ("4%3Aroku-lr-1")!
	// First call GET overview to observe live session device.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/overview", Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET overview = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/devices", Headers: helperHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET devices = %+v err=%v", resp, err)
	}
	var devView service.BinDevicesView
	if err := json.Unmarshal(resp.Body, &devView); err != nil || len(devView.Items) != 1 {
		t.Fatalf("expected 1 observed device, got %+v err=%v", devView, err)
	}
	escapedKey := strings.ReplaceAll(url.PathEscape(devView.Items[0].Key), ":", "%3A")
	if !strings.Contains(escapedKey, "%3A") {
		t.Fatalf("expected URL-escaped colon in %q", escapedKey)
	}
	// PUT /api/bins/{binId}/devices/settings (must NOT be shadowed by devices/{deviceKey}!)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/devices/settings", Headers: mgrHeaders,
		Body: []byte(`{"new_device_alerts_enabled":true,"alert_on_new_ip":true}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"alert_on_new_ip":true`) {
		t.Fatalf("PUT devices/settings = %+v err=%v", resp, err)
	}
	// PUT /api/bins/{binId}/devices/{escapedKey} (Helper allowed!)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/devices/" + escapedKey, Headers: helperHeaders,
		Body: []byte(`{"nickname":"Living Room Roku","trusted":true}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "Living Room Roku") {
		t.Fatalf("PUT devices/{escapedKey} = %+v err=%v", resp, err)
	}
	// DELETE /api/bins/{binId}/devices/{escapedKey} (Full Manager allowed, Helper 403)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/devices/" + escapedKey, Headers: helperHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper DELETE device = %+v err=%v, want 403", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/devices/" + escapedKey, Headers: mgrHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE devices/{escapedKey} = %+v err=%v", resp, err)
	}

	// 4. Time Bank routes + /api/my-bin/time-bank/redeem
	// Create a daily Time Control rule for Maya first so redeem has an eligible rule.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/time-controls", Headers: mgrHeaders,
		Body: []byte(`{"name":"Maya Daily","enabled":true,"timezone":"UTC","scope_kind":"user","target_user_id":4,"daily_limit_minutes":60}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST time-controls = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/time-bank/config", Headers: mgrHeaders,
		Body: []byte(`{"enabled":true,"rollover_enabled":true,"max_rollover_per_day_minutes":30,"max_bank_balance_minutes":180,"redeem_step_minutes":15}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT time-bank/config = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/time-bank/adjust", Headers: helperHeaders,
		Body: []byte(`{"user_id":4,"minutes":30,"note":"Movie night reward"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST time-bank/adjust = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/time-bank", Headers: helperHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"balance_minutes":30`) {
		t.Fatalf("GET time-bank = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/time-bank/redeem", Headers: mayaKidHeaders,
		Body: []byte(`{"minutes":15}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"balance_minutes":15`) {
		t.Fatalf("POST /api/my-bin/time-bank/redeem = %+v err=%v", resp, err)
	}

	// 5. My Bin Catalog & Member Asks routes (create, list, approve, decline, cancel)
	qCat, _ := structpb.NewStruct(map[string]any{"q": "martian", "limit": "10"})
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin/catalog", Query: qCat, Headers: mayaKidHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "The Martian") {
		t.Fatalf("GET /api/my-bin/catalog = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/asks", Headers: mayaKidHeaders,
		Body: []byte(`{"kind":"title_pass","media_item_id":"movie:martian","media_title":"The Martian","content_rating":"PG-13","duration_hours":24,"note":"Please!"}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/my-bin/asks = %+v err=%v", resp, err)
	}
	var ask1 store.MemberAsk
	if err := json.Unmarshal(resp.Body, &ask1); err != nil || ask1.ID == "" {
		t.Fatalf("decode ask1: %v", err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/asks", Headers: helperHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), ask1.ID) {
		t.Fatalf("GET /api/bins/{binId}/asks = %+v err=%v", resp, err)
	}
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/asks/" + ask1.ID + "/approve", Headers: helperHeaders,
		Body: []byte(`{"manager_note":"Have fun!"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || len(allowedTitles) != 1 {
		t.Fatalf("POST asks/{id}/approve = %+v allowedTitles=%+v err=%v", resp, allowedTitles, err)
	}

	// Create second ask & decline it.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/asks", Headers: mayaKidHeaders,
		Body: []byte(`{"kind":"extra_time","requested_minutes":30}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/my-bin/asks #2 = %+v err=%v", resp, err)
	}
	var ask2 store.MemberAsk
	_ = json.Unmarshal(resp.Body, &ask2)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/asks/" + ask2.ID + "/decline", Headers: helperHeaders,
		Body: []byte(`{"manager_note":"School night"}`),
	})
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), `"status":"declined"`) {
		t.Fatalf("POST asks/{id}/decline = %+v err=%v", resp, err)
	}

	// Create third ask & member cancels it via DELETE /api/my-bin/asks/{askId}.
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/asks", Headers: mayaKidHeaders,
		Body: []byte(`{"kind":"extra_time","requested_minutes":15}`),
	})
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/my-bin/asks #3 = %+v err=%v", resp, err)
	}
	var ask3 store.MemberAsk
	_ = json.Unmarshal(resp.Body, &ask3)
	resp, err = srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/my-bin/asks/" + ask3.ID, Headers: mayaKidHeaders,
	})
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /api/my-bin/asks/{id} = %+v err=%v", resp, err)
	}
}

func TestWave3KeepaliveLiveStatusAndCollectionDeleteRoutes(t *testing.T) {
	var upstreamCalls atomic.Int64
	var failDelete atomic.Bool

	silo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-rt"`)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_, _ = w.Write([]byte(`{"items":[{"id":"10","name":"Family","group_max_streams":4,"group_max_transcodes":2,"stream_priority":100}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_, _ = w.Write([]byte(`{"id":"10","name":"Family","group_max_streams":4,"group_max_transcodes":2,"stream_priority":100}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"1","username":"owner","role":"admin","is_owner":true,"enabled":true},{"id":"2","username":"sarah","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1}},{"id":"3","username":"david","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2":
			_, _ = w.Write([]byte(`{"id":"2","username":"sarah","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3":
			_, _ = w.Write([]byte(`{"id":"3","username":"david","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_, _ = w.Write([]byte(`{"items":[{"session_id":"s-1","user_id":"3","username":"david","profile_id":"p-david","media_title":"Dune","play_method":"direct_play"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/requests":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invitations":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-sarah","name":"Sarah","is_primary":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-david","name":"David","is_primary":true}]}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/collections"):
			w.WriteHeader(http.StatusCreated)
			if strings.Contains(r.URL.Path, "/users/2/") {
				_, _ = w.Write([]byte(`{"id":"m-sarah","name":"Picks"}`))
			} else {
				_, _ = w.Write([]byte(`{"id":"m-david","name":"Picks"}`))
			}
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/items"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/items/batch"):
			_, _ = w.Write([]byte(`{"added":["movie:1"],"already_present":[],"skipped":[]}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/collections/m-"):
			_, _ = w.Write([]byte(`{"id":"m-david","name":"Picks"}`))
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/collections/m-"):
			if failDelete.Load() && strings.HasSuffix(r.URL.Path, "/m-david") {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"upstream 500"}`))
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer silo.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: silo.URL,
		APIKey:      "k",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	defer svc.Close()

	owner := service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, service.BinInput{
		Name:                   "Family",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2},
		MaxAccounts:            6,
		AllowSharedCollections: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	srv := New(svc)
	sarahHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-Username":        "sarah",
		"X-Silo-Profile-Id":      "p-sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/keepalive requires auth (401 without) and makes ZERO upstream Silo calls when authenticated!
	unauthResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/keepalive",
	})
	if err != nil || unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/keepalive = %+v err=%v", unauthResp, err)
	}
	upstreamCalls.Store(0)
	kaResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/keepalive", Headers: sarahHeaders,
	})
	if err != nil || kaResp.StatusCode != http.StatusOK || !strings.Contains(string(kaResp.Body), `"ok":true`) {
		t.Fatalf("GET /api/keepalive = %+v err=%v", kaResp, err)
	}
	if got := upstreamCalls.Load(); got != 0 {
		t.Fatalf("GET /api/keepalive made %d upstream Silo calls (want 0)", got)
	}

	// 2. GET /api/bins/{id}/live-status returns lightweight scoped status with revision & live sessions.
	lsResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/live-status", Headers: sarahHeaders,
	})
	if err != nil || lsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET live-status = %+v err=%v", lsResp, err)
	}
	var live service.BinLiveStatus
	if err := json.Unmarshal(lsResp.Body, &live); err != nil {
		t.Fatalf("decode BinLiveStatus: %v", err)
	}
	if live.BinID != bin.ID || live.BinRevision <= 0 || live.ActiveStreams != 1 || live.MemberCount != 2 {
		t.Fatalf("unexpected BinLiveStatus: %+v", live)
	}

	// 3. DELETE /api/bins/{id}/collections/{colId} surfaces partial cleanup telemetry in 200 JSON!
	col, err := svc.CreateCollection(context.Background(), bin.ID, service.Viewer{UserID: 2, UserName: "sarah", ProfileID: "p-sarah", ProfilePrimary: true}, service.SharedCollectionInput{
		Title:   "Picks",
		ItemIDs: []string{"movie:1"},
	})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	failDelete.Store(true)
	delResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/collections/" + col.ID, Headers: sarahHeaders,
	})
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE collection = %+v err=%v", delResp, err)
	}
	var delOut service.CollectionDeleteResult
	if err := json.Unmarshal(delResp.Body, &delOut); err != nil {
		t.Fatalf("decode CollectionDeleteResult: %v", err)
	}
	if !delOut.PartialCleanupFailure || delOut.DeletedMirrors != 1 || delOut.FailedMirrors != 1 || delOut.PendingCleanupCount != 1 {
		t.Fatalf("unexpected CollectionDeleteResult: %+v", delOut)
	}
}

func TestHouseholdWave1RoutesSummaryQuickActionAndMyBin(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-hh-routes"`)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "10", "name": "Family", "group_max_streams": 4, "group_max_transcodes": 2, "stream_priority": 100},
					{"id": "20", "name": "Other Bin", "group_max_streams": 2, "group_max_transcodes": 1, "stream_priority": 100},
				},
				"page": map[string]any{"has_more": false},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "1", "username": "owner", "role": "admin", "is_owner": true, "enabled": true},
					{"id": "2", "username": "sarah", "role": "user", "enabled": true, "access_group_id": "10", "effective_policy": map[string]any{"max_streams": 3, "max_transcodes": 2}},
					{"id": "3", "username": "bob", "role": "user", "enabled": true, "access_group_id": "10", "effective_policy": map[string]any{"max_streams": 2, "max_transcodes": 1}},
					{"id": "4", "username": "outsider", "role": "user", "enabled": true, "access_group_id": "20", "effective_policy": map[string]any{"max_streams": 2, "max_transcodes": 1}},
				},
				"page": map[string]any{"has_more": false},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "p-sarah", "name": "Sarah", "is_primary": true, "is_child": false},
					{"id": "p-maya", "name": "Maya", "is_primary": false, "is_child": true},
					{"id": "p-leo", "name": "Leo", "is_primary": false, "is_child": true},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "p-bob", "name": "Bob", "is_primary": true, "is_child": false},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/4/profiles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "p-outsider", "name": "Outsider", "is_primary": true, "is_child": false},
				},
			})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v2/admin/sessions" || r.URL.Path == "/api/v2/sessions"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/requests":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invitations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "page": map[string]any{"has_more": false}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer ts.Close()

	svc, err := service.New(service.Config{SiloBaseURL: ts.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("service.New: %v", err)
	}
	defer svc.Close()

	owner := service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), owner, service.BinInput{
		Name:                   "Family",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            8,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	srv := New(svc)
	sarahPrimary := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Id":      "p-sarah",
		"X-Silo-Profile-Primary": "true",
	}
	sarahSecondary := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Id":      "p-maya",
		"X-Silo-Profile-Primary": "false",
	}
	bobHelper := map[string]string{
		"X-Silo-User-Id":         "3",
		"X-Silo-User-Name":       "bob",
		"X-Silo-Profile-Id":      "p-bob",
		"X-Silo-Profile-Primary": "true",
	}
	outsiderHeaders := map[string]string{
		"X-Silo-User-Id":         "4",
		"X-Silo-User-Name":       "outsider",
		"X-Silo-Profile-Id":      "p-outsider",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. GET /api/bins/{id}/household-summary as Manager & Helper succeeds; outsider gets 403.
	resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/household-summary", Headers: bobHelper,
	})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET household-summary (helper) = %+v err=%v", resp, err)
	}
	var summary service.HouseholdSummary
	if err := json.Unmarshal(resp.Body, &summary); err != nil {
		t.Fatalf("decode HouseholdSummary: %v", err)
	}
	if summary.ViewerRole != "helper" || summary.ReadOnly || len(summary.People) != 4 {
		t.Fatalf("unexpected HouseholdSummary: role=%q read_only=%v people=%d", summary.ViewerRole, summary.ReadOnly, len(summary.People))
	}

	outResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/household-summary", Headers: outsiderHeaders,
	})
	if err != nil || outResp.StatusCode != http.StatusForbidden {
		t.Fatalf("outsider GET household-summary expected 403, got %+v err=%v", outResp, err)
	}

	// 2. Helper POST /api/bins/{id}/people/quick-action on child Maya succeeds and deduplicates by operation_id.
	qaBody := []byte(`{"user_id":2,"profile_id":"p-maya","action":"pause","minutes":30,"operation_id":"route-op-1"}`)
	qaResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/people/quick-action", Headers: bobHelper, Body: qaBody,
	})
	if err != nil || qaResp.StatusCode != http.StatusOK {
		t.Fatalf("POST quick-action (helper -> child) = %+v err=%v", qaResp, err)
	}
	var qaOut service.HouseholdQuickActionResult
	if err := json.Unmarshal(qaResp.Body, &qaOut); err != nil {
		t.Fatalf("decode QuickActionResult: %v", err)
	}
	if qaOut.Person.EffectivePolicy == nil || qaOut.Person.EffectivePolicy.ReasonCode != service.PolicyReasonFrozen {
		t.Fatalf("expected frozen policy after pause, got %+v", qaOut.Person.EffectivePolicy)
	}

	// 3. GET /api/my-bin as Maya (child) returns the exact same frozen reason_code!
	myBinResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin", Headers: sarahSecondary,
	})
	if err != nil || myBinResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/my-bin = %+v err=%v", myBinResp, err)
	}
	var hub service.MemberHubView
	if err := json.Unmarshal(myBinResp.Body, &hub); err != nil {
		t.Fatalf("decode MemberHubView: %v", err)
	}
	if hub.EffectivePolicy == nil || hub.EffectivePolicy.ReasonCode != service.PolicyReasonFrozen {
		t.Fatalf("GET /api/my-bin expected frozen effective_policy matching household-summary, got %+v", hub.EffectivePolicy)
	}

	// 4. Secondary profile manager quick action -> 403!
	secResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/people/quick-action", Headers: sarahSecondary,
		Body: []byte(`{"user_id":2,"profile_id":"p-leo","action":"add_time","minutes":15}`),
	})
	if err != nil || secResp.StatusCode != http.StatusForbidden {
		t.Fatalf("secondary profile quick-action expected 403, got %+v err=%v", secResp, err)
	}

	// 5. Helper pausing protected manager Sarah's primary profile -> 403!
	protResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/people/quick-action", Headers: bobHelper,
		Body: []byte(`{"user_id":2,"profile_id":"p-sarah","action":"pause","minutes":30}`),
	})
	if err != nil || protResp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper pausing protected manager primary profile expected 403, got %+v err=%v", protResp, err)
	}

	// 6. Cross-Bin user_id (user 4) rejected even for Full Manager!
	crossResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/people/quick-action", Headers: sarahPrimary,
		Body: []byte(`{"user_id":4,"profile_id":"p-outsider","action":"pause","minutes":30}`),
	})
	if err != nil || crossResp.StatusCode == http.StatusOK {
		t.Fatalf("cross-Bin user_id expected rejection, got %+v err=%v", crossResp, err)
	}
}

func TestHouseholdWave2Routes(t *testing.T) {
	var history30dHits atomic.Int64
	var invStatus atomic.Value
	invStatus.Store("pending")
	fakeSilo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-w2"`)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups":
			_, _ = w.Write([]byte(`{"items":[{"id":"10","name":"Family","group_max_streams":4,"group_max_transcodes":2,"stream_priority":100}],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/access-groups/10":
			_, _ = w.Write([]byte(`{"id":"10","name":"Family","group_max_streams":4,"group_max_transcodes":2,"stream_priority":100}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[
				{"id":"1","username":"owner","email":"owner@example.com","role":"admin","is_owner":true,"enabled":true},
				{"id":"2","username":"sarah","email":"sarah@example.com","role":"user","enabled":true,"access_group_id":"10","last_active_at":"2026-06-15T18:00:00Z","effective_policy":{"max_streams":3,"max_transcodes":2}},
				{"id":"3","username":"bob","email":"bob@example.com","role":"user","enabled":true,"access_group_id":"10","last_active_at":"2026-06-15T18:00:00Z","effective_policy":{"max_streams":2,"max_transcodes":1}},
				{"id":"5","username":"spouse","email":"spouse@example.com","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1}}
			],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v2/admin/users/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/v2/admin/users/"), "/"):
			uid := strings.TrimPrefix(r.URL.Path, "/api/v2/admin/users/")
			_, _ = w.Write([]byte(`{"id":"` + uid + `","username":"user` + uid + `","role":"user","enabled":true,"access_group_id":"10"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-sarah","name":"Sarah","is_primary":true,"is_child":false},{"id":"p-maya","name":"Maya","is_primary":false,"is_child":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/3/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-bob","name":"Bob","is_primary":true,"is_child":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/users/5/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-spouse","name":"Spouse","is_primary":true,"is_child":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/sessions":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/requests":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/playback-history":
			if ea := r.URL.Query().Get("ended_after"); ea != "" {
				if parsed, err := time.Parse(time.RFC3339, ea); err == nil && time.Since(parsed) > 14*24*time.Hour {
					history30dHits.Add(1)
				}
			}
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/catalog"):
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/admin/invitations":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"invitation":{"id":"inv_helper_1","email":"spouse@example.com","delivery":"link","role":"user","access_group_id":"10","status":"pending","expires_at":"2026-12-31T00:00:00Z"},"claim_url":"https://silo.example/invite/inv_helper_1","delivery_status":"created"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invitations":
			stVal, _ := invStatus.Load().(string)
			_, _ = w.Write([]byte(`{"items":[{"id":"inv_helper_1","email":"spouse@example.com","delivery":"link","role":"user","access_group_id":"10","status":"` + stVal + `","expires_at":"2026-12-31T00:00:00Z"}],"page":{"has_more":false}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/admin/invite-codes":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"not found"}`))
		}
	}))
	defer fakeSilo.Close()

	svc, err := service.New(service.Config{
		SiloBaseURL: fakeSilo.URL,
		APIKey:      "test-key",
		DataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	admin := service.Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	bin, err := svc.CreateBin(context.Background(), admin, service.BinInput{
		Name:                   "Wave2 Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		MaxAccounts:            8,
		BudgetMode:             store.BudgetModeOversubscribed,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)

	sarahHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Name": "sarah", "X-Silo-Profile-Id": "p-sarah", "X-Silo-Profile-Primary": "true",
	}
	mayaHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Name": "sarah", "X-Silo-Profile-Id": "p-maya", "X-Silo-Profile-Primary": "false",
	}
	bobHelperHeaders := map[string]string{
		"X-Silo-User-Id": "3", "X-Silo-User-Name": "bob", "X-Silo-Profile-Id": "p-bob", "X-Silo-Profile-Primary": "true",
	}
	spouseHeaders := map[string]string{
		"X-Silo-User-Id": "5", "X-Silo-User-Name": "spouse", "X-Silo-Profile-Id": "p-spouse", "X-Silo-Profile-Primary": "true",
	}

	// 1. HH-02 Routes: preview, create, list, update, delete + helper 403
	prevResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/routines/preview", Headers: sarahHeaders,
		Body: []byte(`{"routine":{"name":"Maya Nights","timezone":"America/New_York","targets":[{"user_id":2,"profile_id":"p-maya"}],"wake_time":"07:00","school_bedtime":"20:30","daily_limit_minutes":90}}`),
	})
	if err != nil || prevResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /routines/preview = %+v err=%v", prevResp, err)
	}

	createRtResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/routines", Headers: sarahHeaders,
		Body: []byte(`{"name":"Maya Nights","timezone":"America/New_York","targets":[{"user_id":2,"profile_id":"p-maya"}],"wake_time":"07:00","school_bedtime":"20:30","daily_limit_minutes":90}`),
	})
	if err != nil || createRtResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /routines = %+v err=%v", createRtResp, err)
	}
	var createdRt service.FamilyRoutineView
	if err := json.Unmarshal(createRtResp.Body, &createdRt); err != nil {
		t.Fatal(err)
	}

	helperRtResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/bins/" + bin.ID + "/routines/" + createdRt.ID, Headers: bobHelperHeaders,
		Body: []byte(`{"name":"Hacked","timezone":"UTC","targets":[{"user_id":2,"profile_id":"p-maya"}],"daily_limit_minutes":60}`),
	})
	if err != nil || helperRtResp.StatusCode != http.StatusForbidden {
		t.Fatalf("helper PUT /routines expected 403, got %+v err=%v", helperRtResp, err)
	}

	// 2. HH-04 Routes: inbox, 409 already_decided with receipt, notifications + preferences
	askResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/asks", Headers: mayaHeaders,
		Body: []byte(`{"kind":"extra_time","requested_minutes":15,"note":"One more episode"}`),
	})
	if err != nil || askResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /my-bin/asks = %+v err=%v", askResp, err)
	}
	var ask store.MemberAsk
	_ = json.Unmarshal(askResp.Body, &ask)

	inboxResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/inbox?status=pending", Headers: bobHelperHeaders,
	})
	if err != nil || inboxResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /inbox = %+v err=%v", inboxResp, err)
	}

	// Approve once -> 200; approve second time -> 409 with already_decided=true & receipt!
	app1, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/asks/" + ask.ID + "/approve", Headers: sarahHeaders,
		Body: []byte(`{"manager_note":"Okay!"}`),
	})
	if err != nil || app1.StatusCode != http.StatusOK {
		t.Fatalf("POST approve #1 = %+v err=%v", app1, err)
	}
	app2, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/asks/" + ask.ID + "/approve", Headers: bobHelperHeaders,
		Body: []byte(`{}`),
	})
	if err != nil || app2.StatusCode != http.StatusConflict {
		t.Fatalf("POST approve #2 expected 409, got %+v err=%v", app2, err)
	}
	var conflictBody map[string]any
	if err := json.Unmarshal(app2.Body, &conflictBody); err != nil {
		t.Fatal(err)
	}
	if conflictBody["already_decided"] != true || conflictBody["receipt"] == nil {
		t.Fatalf("expected already_decided=true and receipt in 409 body, got %s", string(app2.Body))
	}

	// Notifications & preferences routes
	notifResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/notifications", Headers: bobHelperHeaders,
	})
	if err != nil || notifResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/notifications = %+v err=%v", notifResp, err)
	}
	var feed service.NotificationFeedView
	_ = json.Unmarshal(notifResp.Body, &feed)
	if len(feed.Items) == 0 {
		t.Fatalf("expected pending ask notification for helper Bob")
	}
	readResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/notifications/" + feed.Items[0].ID + "/read", Headers: bobHelperHeaders,
	})
	if err != nil || readResp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/notifications/{id}/read = %+v err=%v", readResp, err)
	}
	prefPutResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/notifications/preferences", Headers: bobHelperHeaders,
		Body: []byte(`{"in_app_approvals":true,"request_outcomes":true,"quiet_hours_active":true,"quiet_hours_start":"22:30","quiet_hours_end":"07:00"}`),
	})
	if err != nil || prefPutResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/notifications/preferences = %+v err=%v", prefPutResp, err)
	}

	// 3. HH-13 Routes: setup-checklist & complete-helper
	clResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/setup-checklist", Headers: sarahHeaders,
	})
	if err != nil || clResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /setup-checklist = %+v err=%v", clResp, err)
	}
	invResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/invites", Headers: sarahHeaders,
		Body: []byte(`{"email":"spouse@example.com","delivery":"link","access_group_id":10,"intended_role":"helper"}`),
	})
	if err != nil || invResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /invites(helper) = %+v err=%v", invResp, err)
	}
	invStatus.Store("accepted")
	compResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/invites/inv_helper_1/complete-helper", Headers: spouseHeaders,
		Body: []byte(`{}`),
	})
	if err != nil || compResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /invites/inv_helper_1/complete-helper = %+v err=%v", compResp, err)
	}

	// 4. HH-14 Routes: /api/my-bin/status (0 rewind 30d scans) & /api/my-bin/library (lazy rewind)
	history30dHits.Store(0)
	statusResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin/status", Headers: bobHelperHeaders,
	})
	if err != nil || statusResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/my-bin/status = %+v err=%v", statusResp, err)
	}
	if history30dHits.Load() != 0 {
		t.Fatalf("GET /api/my-bin/status must NOT trigger 30-day rewind scans, got %d", history30dHits.Load())
	}

	libResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin/library", Headers: bobHelperHeaders,
	})
	if err != nil || libResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/my-bin/library = %+v err=%v", libResp, err)
	}
	if history30dHits.Load() == 0 {
		t.Fatal("GET /api/my-bin/library expected to load 30-day rewind on demand")
	}

	// Delete routine cleanly at end
	delRtResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/routines/" + createdRt.ID, Headers: sarahHeaders,
	})
	if err != nil || delRtResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /routines = %+v err=%v", delRtResp, err)
	}
}

func TestHouseholdWave3Routes(t *testing.T) {
	var failDisallow atomic.Bool
	var revokedLogins atomic.Int32
	var terminatedStreams atomic.Int32

	siloTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-w3"`)
		p := r.URL.Path
		m := r.Method
		switch {
		case m == http.MethodGet && p == "/api/v2/admin/access-groups":
			_, _ = w.Write([]byte(`{"items":[{"id":"10","name":"Family Bin","group_max_streams":4,"group_max_transcodes":2,"max_streams":3,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/access-groups/10":
			_, _ = w.Write([]byte(`{"id":"10","name":"Family Bin","group_max_streams":4,"group_max_transcodes":2,"max_streams":3,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}`))
		case m == http.MethodGet && p == "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"2","username":"sarah","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":2,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}},{"id":"3","username":"bob","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1,"transcode_allowed":true,"requests_allowed":true}}],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/2":
			_, _ = w.Write([]byte(`{"id":"2","username":"sarah","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":2,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/3":
			_, _ = w.Write([]byte(`{"id":"3","username":"bob","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1,"transcode_allowed":true,"requests_allowed":true}}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-sarah","name":"Sarah","is_primary":true,"is_child":false},{"id":"p-emma","name":"Emma","is_primary":false,"is_child":true,"max_content_rating":"PG"}]}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/3/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-bob","name":"Bob","is_primary":true,"is_child":false}]}`))
		case m == http.MethodGet && p == "/api/v2/admin/requests":
			_, _ = w.Write([]byte(`{"items":[{"id":"req-1","requested_by_user_id":"2","requested_by_profile_id":"p-sarah","title":"Space Penguins","media_type":"movie","tmdb_id":555,"year":2026,"status":"approved","created_at":"2026-07-01T15:00:00Z"}],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/requests/media-detail/movie/555":
			_, _ = w.Write([]byte(`{"media_type":"movie","tmdb_id":555,"title":"Space Penguins","content_rating":"PG"}`))
		case m == http.MethodGet && p == "/api/v2/admin/sessions":
			_, _ = w.Write([]byte(`{"items":[{"session_id":"sess-s1","user_id":"2","username":"sarah","profile_id":"p-sarah","profile_name":"Sarah","media_title":"Evening Show","device_id":"tv-1","client_name":"Apple TV","device_platform":"tvOS","client_ip":"203.0.113.10","started_at":"2026-07-01T18:00:00Z"},{"session_id":"sess-e1","user_id":"2","username":"sarah","profile_id":"p-emma","profile_name":"Emma","media_title":"Space Penguins","device_id":"ipad-1","client_name":"Silo iOS","device_platform":"iPadOS","client_ip":"203.0.113.11","started_at":"2026-07-01T18:01:00Z"}],"page":{"has_more":false}}`))
		case m == http.MethodPost && strings.HasPrefix(p, "/api/v2/admin/sessions/") && strings.HasSuffix(p, "/terminate"):
			terminatedStreams.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case m == http.MethodGet && p == "/api/v2/admin/users/2/login-sessions":
			_, _ = w.Write([]byte(`{"items":[{"id":"ls-cur","device_name":"Safari","device_platform":"Web","ip_address":"203.0.113.10","created_at":"2026-07-01T10:00:00Z","current":true},{"id":"ls-tv","device_name":"Living Room TV","device_platform":"tvOS","ip_address":"203.0.113.11","created_at":"2026-06-29T10:00:00Z","current":false}],"page":{"has_more":false}}`))
		case m == http.MethodDelete && strings.HasPrefix(p, "/api/v2/admin/users/2/login-sessions/"):
			revokedLogins.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case strings.Contains(p, "/allowed-titles"):
			if m == http.MethodGet {
				_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
			} else if m == http.MethodPut {
				w.WriteHeader(http.StatusNoContent)
			} else if m == http.MethodDelete {
				if failDisallow.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"detail":"silo busy"}`))
				} else {
					w.WriteHeader(http.StatusNoContent)
				}
			}
		case strings.Contains(p, "/catalog"):
			if strings.Contains(p, "/p-emma/") {
				_, _ = w.Write([]byte(`{"items":[{"content_id":"m-pg","title":"Space Penguins","type":"movie","content_rating":"PG"}],"page":{"has_more":false}}`))
			} else {
				_, _ = w.Write([]byte(`{"items":[{"content_id":"m-pg","title":"Space Penguins","type":"movie","content_rating":"PG"},{"content_id":"m-pg13","title":"The Martian","type":"movie","content_rating":"PG-13"}],"page":{"has_more":false}}`))
			}
		case strings.Contains(p, "/collections"):
			if m == http.MethodGet && strings.HasSuffix(p, "/collections/src-1") {
				_, _ = w.Write([]byte(`{"id":"src-1","profile_id":"p-sarah","name":"Family Picks","description":"Fun movies","collection_type":"manual","item_count":2}`))
			} else if m == http.MethodGet && strings.HasSuffix(p, "/collections/src-1/items") {
				_, _ = w.Write([]byte(`{"items":[{"media_item_id":"m-pg","title":"Space Penguins"},{"media_item_id":"m-pg13","title":"The Martian"}],"page":{"has_more":false}}`))
			} else if m == http.MethodGet && strings.HasSuffix(p, "/collections") {
				_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
			} else if m == http.MethodPost {
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"mir-1","name":"Family Picks","collection_type":"manual"}`))
			} else if m == http.MethodGet && strings.HasSuffix(p, "/items") {
				_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
			} else if m == http.MethodPut && strings.HasSuffix(p, "/items/batch") {
				_, _ = w.Write([]byte(`{"added":["m-pg"],"already_present":[],"skipped":[]}`))
			} else {
				_, _ = w.Write([]byte(`{}`))
			}
		case strings.Contains(p, "/sections"):
			if m == http.MethodGet {
				_, _ = w.Write([]byte(`{"items":[{"id":"continue_watching","title":"Continue Watching","section_type":"system","position":0,"visible_to_profile":true}]}`))
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		}
	}))
	defer siloTS.Close()

	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	devKey := service.BuildDeviceKey(2, "tv-1", "Apple TV", "tvOS")
	bin, err := st.CreateBin(store.Bin{
		Name:                   "Family Bin",
		AccessGroupID:          10,
		ManagerUserIDs:         []int{2, 3},
		ManagerRoles:           map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		AllowSharedCollections: true,
		AllowHomeLayout:        true,
		AllowStopStreams:       true,
		AllowRequestModeration: true,
		AllowInsights:          false,
		InsightsConfigured:     true,
		KnownDevices: map[string]store.BinDeviceRecord{
			devKey: {Key: devKey, UserID: 2, Username: "sarah", DeviceID: "tv-1", RawName: "Apple TV (tvOS)", Nickname: "Living Room TV", Category: store.DeviceCategoryTV, LastIP: "203.0.113.10", LastSeenAt: time.Now().UTC()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	svc, err := service.New(service.Config{SiloBaseURL: siloTS.URL, APIKey: "test-key", DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)

	sarahHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Name": "sarah", "X-Silo-User-Admin": "false",
		"X-Silo-Profile-Id": "p-sarah", "X-Silo-Profile-Name": "Sarah", "X-Silo-Profile-Primary": "true",
		"X-Silo-Access-Group-Id": "10",
	}
	emmaHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Name": "sarah", "X-Silo-User-Admin": "false",
		"X-Silo-Profile-Id": "p-emma", "X-Silo-Profile-Name": "Emma", "X-Silo-Profile-Primary": "false",
		"X-Silo-Access-Group-Id": "10",
	}
	bobHelperHeaders := map[string]string{
		"X-Silo-User-Id": "3", "X-Silo-User-Name": "bob", "X-Silo-User-Admin": "false",
		"X-Silo-Profile-Id": "p-bob", "X-Silo-Profile-Name": "Bob", "X-Silo-Profile-Primary": "true",
		"X-Silo-Access-Group-Id": "10",
	}

	// --- HH-05 Routes ---
	rReqs, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin/requests", Headers: bobHelperHeaders,
	})
	if err != nil || rReqs.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/my-bin/requests = %+v err=%v", rReqs, err)
	}
	rFol, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/requests/follow", Headers: bobHelperHeaders,
		Body: []byte(`{"request_id":"req-1"}`),
	})
	if err != nil || rFol.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/my-bin/requests/follow = %+v err=%v", rFol, err)
	}
	var sub store.RequestSubscription
	_ = json.Unmarshal(rFol.Body, &sub)
	rUnfol, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/my-bin/requests/follow/" + sub.ID, Headers: bobHelperHeaders,
	})
	if err != nil || rUnfol.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /api/my-bin/requests/follow/{id} = %+v err=%v", rUnfol, err)
	}

	// --- HH-06 Routes ---
	rDev, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/my-bin/devices?limit=1&offset=0", Headers: sarahHeaders,
	})
	if err != nil || rDev.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/my-bin/devices = %+v err=%v", rDev, err)
	}
	if strings.Contains(string(rDev.Body), "203.0.113") {
		t.Fatalf("GET /api/my-bin/devices leaked IP address: %s", string(rDev.Body))
	}
	// Secondary profile sign-out rejected 403
	rChildSignOut, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/devices/sign-out", Headers: emmaHeaders,
		Body: []byte(`{"login_session_id":"ls-tv"}`),
	})
	if err != nil || rChildSignOut.StatusCode != http.StatusForbidden {
		t.Fatalf("secondary profile sign-out expected 403, got %+v err=%v", rChildSignOut, err)
	}
	// Primary profile stop playback, sign out, and forget nickname (URL-escaped colon!)
	rStop, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/devices/stop-playback", Headers: emmaHeaders,
		Body: []byte(`{"session_id":"sess-e1"}`),
	})
	if err != nil || rStop.StatusCode != http.StatusOK || terminatedStreams.Load() != 1 {
		t.Fatalf("POST /api/my-bin/devices/stop-playback = %+v err=%v", rStop, err)
	}
	rSignOut, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/devices/sign-out", Headers: sarahHeaders,
		Body: []byte(`{"login_session_id":"ls-tv"}`),
	})
	if err != nil || rSignOut.StatusCode != http.StatusOK || revokedLogins.Load() != 1 {
		t.Fatalf("POST /api/my-bin/devices/sign-out = %+v err=%v", rSignOut, err)
	}
	rForget, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/my-bin/devices/" + url.PathEscape(devKey) + "/nickname", Headers: sarahHeaders,
	})
	if err != nil || rForget.StatusCode != http.StatusOK || revokedLogins.Load() != 1 {
		t.Fatalf("DELETE /api/my-bin/devices/{key}/nickname = %+v err=%v", rForget, err)
	}

	// --- HH-15 Routes ---
	rPrevPass, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/timed-passes/preview", Headers: sarahHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","kind":"title_unlock","title_id":"m-pg13","title_name":"The Martian","title_rating":"PG-13","duration_hours":4}`),
	})
	if err != nil || rPrevPass.StatusCode != http.StatusOK {
		t.Fatalf("POST /timed-passes/preview = %+v err=%v", rPrevPass, err)
	}
	rCreatePass, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/passes", Headers: sarahHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","kind":"title_unlock","title_id":"m-pg13","title_name":"The Martian","title_rating":"PG-13","duration_hours":4}`),
	})
	if err != nil || rCreatePass.StatusCode != http.StatusCreated {
		t.Fatalf("POST /passes = %+v err=%v", rCreatePass, err)
	}
	var passOut service.TimedPassView
	_ = json.Unmarshal(rCreatePass.Body, &passOut)

	// Force revoke failure -> then retry-revert succeeds via route!
	failDisallow.Store(true)
	rRevFail, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/passes/" + passOut.ID, Headers: sarahHeaders,
	})
	if rRevFail.StatusCode < 500 {
		t.Fatalf("expected revoke failure while upstream returns 503, got %+v", rRevFail)
	}
	failDisallow.Store(false)
	rRetry, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/timed-passes/" + passOut.ID + "/retry-revert", Headers: sarahHeaders,
		Body: []byte(`{}`),
	})
	if err != nil || rRetry.StatusCode != http.StatusOK {
		t.Fatalf("POST /timed-passes/{id}/retry-revert = %+v err=%v", rRetry, err)
	}

	// --- HH-16 Routes ---
	rShelfPrev, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/shelves/preview", Headers: sarahHeaders,
		Body: []byte(`{"source_collection_id":"src-1","target_scope_kind":"bin","pin_to_home":true}`),
	})
	if err != nil || rShelfPrev.StatusCode != http.StatusOK {
		t.Fatalf("POST /shelves/preview = %+v err=%v", rShelfPrev, err)
	}
	// Helper blocked 403 on share
	rShelfHelper, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/shelves/share", Headers: bobHelperHeaders,
		Body: []byte(`{"source_collection_id":"src-1","source_user_id":2,"target_scope_kind":"bin","pin_to_home":true}`),
	})
	if err != nil || rShelfHelper.StatusCode != http.StatusForbidden {
		t.Fatalf("helper POST /shelves/share expected 403, got %+v err=%v", rShelfHelper, err)
	}
	rShelfShare, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/shelves/share", Headers: sarahHeaders,
		Body: []byte(`{"source_collection_id":"src-1","target_scope_kind":"bin","pin_to_home":true}`),
	})
	if err != nil || rShelfShare.StatusCode != http.StatusOK {
		t.Fatalf("POST /shelves/share = %+v err=%v", rShelfShare, err)
	}

	// --- HH-17 Routes ---
	// Pause Emma via quick-action, inspect activity-feed, then undo via URL-escaped eventId!
	rPause, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/people/quick-action", Headers: sarahHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","action":"pause","minutes":30,"operation_id":"op-w3-pause"}`),
	})
	if err != nil || rPause.StatusCode != http.StatusOK {
		t.Fatalf("POST /people/quick-action = %+v err=%v", rPause, err)
	}
	rFeed, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/activity-feed?limit=10", Headers: bobHelperHeaders,
	})
	if err != nil || rFeed.StatusCode != http.StatusOK {
		t.Fatalf("GET /activity-feed = %+v err=%v", rFeed, err)
	}
	var actFeed service.HouseholdActivityFeedView
	_ = json.Unmarshal(rFeed.Body, &actFeed)
	if len(actFeed.Events) == 0 {
		t.Fatalf("expected activity events in feed, got empty")
	}
	rUndo, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/activity-feed/" + url.PathEscape("pfreeze:profile:p-emma") + "/undo", Headers: bobHelperHeaders,
		Body: []byte(`{"expected_operation_id":"op-w3-pause"}`),
	})
	if err != nil || rUndo.StatusCode != http.StatusOK {
		t.Fatalf("POST /activity-feed/{eventId}/undo = %+v err=%v", rUndo, err)
	}
}

func TestHouseholdWave4Routes(t *testing.T) {
	now := time.Now().UTC()
	siloTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"etag-w4"`)
		p := r.URL.Path
		m := r.Method
		switch {
		case m == http.MethodGet && p == "/api/v2/admin/access-groups":
			_, _ = w.Write([]byte(`{"items":[{"id":"10","name":"Oak Bin","group_max_streams":4,"group_max_transcodes":2,"max_streams":3,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/access-groups/10":
			_, _ = w.Write([]byte(`{"id":"10","name":"Oak Bin","group_max_streams":4,"group_max_transcodes":2,"max_streams":3,"transcode_allowed":true,"download_allowed":true,"requests_allowed":true}`))
		case m == http.MethodGet && p == "/api/v2/admin/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"1","username":"owner","role":"admin","is_owner":true,"enabled":true},{"id":"2","username":"sarah","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":3,"max_transcodes":2,"transcode_allowed":true,"requests_allowed":true}},{"id":"3","username":"bob","role":"user","enabled":true,"access_group_id":"10","effective_policy":{"max_streams":2,"max_transcodes":1,"transcode_allowed":true,"requests_allowed":true}},{"id":"9","username":"outsider","role":"user","enabled":true,"access_group_id":"99"}],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/2/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-sarah","name":"Sarah","is_primary":true,"is_child":false},{"id":"p-emma","name":"Emma","is_primary":false,"is_child":true,"max_content_rating":"PG"}]}`))
		case m == http.MethodGet && p == "/api/v2/admin/users/3/profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p-bob","name":"Bob","is_primary":true,"is_child":false}]}`))
		case m == http.MethodGet && strings.Contains(p, "/catalog"):
			_, _ = w.Write([]byte(`{"items":[{"content_id":"m-family","title":"Galaxy Quest","type":"movie","year":1999,"content_rating":"PG"},{"content_id":"m-pg13","title":"Jurassic Park","type":"movie","year":1993,"content_rating":"PG-13"}],"page":{"has_more":false}}`))
		case strings.Contains(p, "/allowed-titles"):
			if m == http.MethodGet {
				_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
		case m == http.MethodGet && p == "/api/v2/admin/sessions":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		case m == http.MethodGet && p == "/api/v2/admin/playback-history":
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		default:
			_, _ = w.Write([]byte(`{"items":[],"page":{"has_more":false}}`))
		}
	}))
	defer siloTS.Close()

	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	bin, err := st.CreateBin(store.Bin{
		Name:             "Oak Bin",
		AccessGroupID:    10,
		ManagerUserIDs:   []int{2, 3},
		ManagerRoles:     map[int]string{2: store.ManagerRoleFull, 3: store.ManagerRoleHelper},
		AllowStopStreams: true,
		TimeBankConfig: store.ScreenTimeBankConfig{
			Enabled:            true,
			MaxBankBalanceMins: 120,
			RedeemStepMins:     15,
			RewardNotePresets:  []string{"Finished homework"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	svc, err := service.New(service.Config{SiloBaseURL: siloTS.URL, APIKey: "test-key", DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(svc)

	ownerHeaders := map[string]string{
		"X-Silo-User-Id": "1", "X-Silo-User-Role": "admin", "X-Silo-User-Name": "owner", "X-Silo-Profile-Primary": "true",
	}
	sarahHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Role": "user", "X-Silo-User-Name": "sarah",
		"X-Silo-Profile-Id": "p-sarah", "X-Silo-Profile-Name": "Sarah", "X-Silo-Profile-Primary": "true",
		"X-Silo-Access-Group-Id": "10",
	}
	emmaHeaders := map[string]string{
		"X-Silo-User-Id": "2", "X-Silo-User-Role": "user", "X-Silo-User-Name": "sarah",
		"X-Silo-Profile-Id": "p-emma", "X-Silo-Profile-Name": "Emma", "X-Silo-Profile-Primary": "false",
		"X-Silo-Access-Group-Id": "10",
	}
	bobHelperHeaders := map[string]string{
		"X-Silo-User-Id": "3", "X-Silo-User-Role": "user", "X-Silo-User-Name": "bob",
		"X-Silo-Profile-Id": "p-bob", "X-Silo-Profile-Name": "Bob", "X-Silo-Profile-Primary": "true",
		"X-Silo-Access-Group-Id": "10",
	}
	outsiderHeaders := map[string]string{
		"X-Silo-User-Id": "9", "X-Silo-User-Role": "user", "X-Silo-User-Name": "outsider",
		"X-Silo-Profile-Id": "p-out", "X-Silo-Profile-Name": "Outsider", "X-Silo-Profile-Primary": "true",
		"X-Silo-Access-Group-Id": "99",
	}

	// --- HH-18: Owner Health, Maintenance Notices & Bin Service Status ---
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/owner/health", Headers: sarahHeaders,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner GET /api/owner/health expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/owner/health", Headers: ownerHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"playback_admission"`) {
		t.Fatalf("owner GET /api/owner/health = %+v err=%v", r, err)
	}
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/owner/maintenance-notices", Headers: sarahHeaders,
		Body: []byte(`{"title":"No","starts_at":"2026-07-01T00:00:00Z","ends_at":"2026-07-01T01:00:00Z"}`),
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner POST maintenance-notices expected 403, got %+v", r)
	}
	nStart := now.Add(-5 * time.Minute).Format(time.RFC3339)
	nEnd := now.Add(2 * time.Hour).Format(time.RFC3339)
	rNotice, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/owner/maintenance-notices", Headers: ownerHeaders,
		Body: []byte(`{"title":"Storage Upgrade","message":"Brief pauses possible.","starts_at":"` + nStart + `","ends_at":"` + nEnd + `","timezone":"UTC"}`),
	})
	if err != nil || rNotice.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/owner/maintenance-notices = %+v err=%v", rNotice, err)
	}
	var notice store.MaintenanceNotice
	_ = json.Unmarshal(rNotice.Body, &notice)
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "PUT", Path: "/api/owner/maintenance-notices/" + notice.ID, Headers: ownerHeaders,
		Body: []byte(`{"title":"Storage Upgrade v2","message":"Updated.","starts_at":"` + nStart + `","ends_at":"` + nEnd + `","timezone":"UTC"}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "Storage Upgrade v2") {
		t.Fatalf("PUT /api/owner/maintenance-notices/{id} = %+v err=%v", r, err)
	}
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/service-status", Headers: outsiderHeaders,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("outsider GET service-status expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/service-status", Headers: emmaHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "Storage Upgrade v2") {
		t.Fatalf("member GET service-status = %+v err=%v", r, err)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/owner/maintenance-notices/" + notice.ID, Headers: ownerHeaders,
	}); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/owner/maintenance-notices/{id} = %+v err=%v", r, err)
	}

	// --- HH-19: Routine Exceptions ---
	today := now.Format("2006-01-02")
	tomorrow := now.Add(24 * time.Hour).Format("2006-01-02")
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/routine-exceptions", Headers: bobHelperHeaders,
		Body: []byte(`{"name":"No School","targets":[{"user_id":2,"profile_id":"p-emma"}],"timezone":"UTC","start_date":"` + today + `","end_date":"` + tomorrow + `","override_schedule":true,"wake_time":"08:00","bedtime":"22:00"}`),
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("helper POST routine-exceptions expected 403, got %+v", r)
	}
	rREx, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/routine-exceptions", Headers: sarahHeaders,
		Body: []byte(`{"name":"No School","targets":[{"user_id":2,"profile_id":"p-emma"}],"timezone":"UTC","start_date":"` + today + `","end_date":"` + tomorrow + `","override_schedule":true,"wake_time":"08:00","bedtime":"22:00"}`),
	})
	if err != nil || rREx.StatusCode != http.StatusCreated {
		t.Fatalf("POST routine-exceptions = %+v err=%v", rREx, err)
	}
	var rex store.RoutineException
	_ = json.Unmarshal(rREx.Body, &rex)
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/routine-exceptions", Headers: bobHelperHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), rex.ID) {
		t.Fatalf("helper read-only GET routine-exceptions = %+v err=%v", r, err)
	}
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/routine-exceptions/" + rex.ID, Headers: bobHelperHeaders,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("helper DELETE routine-exceptions expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/routine-exceptions/" + rex.ID, Headers: sarahHeaders,
	}); err != nil || r.StatusCode != http.StatusNoContent {
		t.Fatalf("manager DELETE routine-exceptions = %+v err=%v", r, err)
	}

	// --- HH-20: Playback Help Diagnose & Redacted Support Reports ---
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/help/diagnose", Headers: emmaHeaders,
		Body: []byte(`{"device_label":"Apple TV","title_label":"Galaxy Quest"}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"diagnostic"`) {
		t.Fatalf("POST /api/my-bin/help/diagnose = %+v err=%v", r, err)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/help/report", Headers: emmaHeaders,
		Body: []byte(`{"description":"Video stalled with Bearer secretToken999","include_device_label":true,"include_title_label":true,"device_label":"Apple TV","title_label":"Galaxy Quest","idempotency_key":"help-r1"}`),
	}); err != nil || r.StatusCode != http.StatusCreated || strings.Contains(string(r.Body), "secretToken999") {
		t.Fatalf("POST /api/my-bin/help/report = %+v err=%v", r, err)
	}
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/owner/support-reports", Headers: sarahHeaders,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("non-owner GET /api/owner/support-reports expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/owner/support-reports", Headers: ownerHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "Galaxy Quest") {
		t.Fatalf("owner GET /api/owner/support-reports = %+v err=%v", r, err)
	}
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/support-reports", Headers: bobHelperHeaders,
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("helper GET /api/bins/{binId}/support-reports expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/support-reports", Headers: sarahHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), "Galaxy Quest") {
		t.Fatalf("manager GET /api/bins/{binId}/support-reports = %+v err=%v", r, err)
	}

	// --- HH-21: Optional Member Reward Request & Approval ---
	rRewardAsk, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/my-bin/asks", Headers: emmaHeaders,
		Body: []byte(`{"kind":"reward_request","reward_preset_label":"Finished homework","requested_note":"Done!","requested_minutes":500}`),
	})
	if err != nil || rRewardAsk.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/my-bin/asks reward_request = %+v err=%v", rRewardAsk, err)
	}
	var ask store.MemberAsk
	_ = json.Unmarshal(rRewardAsk.Body, &ask)
	if ask.RequestedMinutes != 0 {
		t.Fatalf("member requested_minutes must be ignored, got %d", ask.RequestedMinutes)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/asks/" + ask.ID + "/approve", Headers: bobHelperHeaders,
		Body: []byte(`{"reward_minutes":30,"manager_note":"Well done"}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"credited_minutes":30`) {
		t.Fatalf("POST /asks/{id}/approve reward = %+v err=%v", r, err)
	}

	// --- HH-08 / HH-03 / HH-09: Pre-Play Admission, Finish Item & Movie Night ---
	if r, _ := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/internal/playback/evaluate", Headers: sarahHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","media_item_id":"m-family"}`),
	}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin POST /api/internal/playback/evaluate expected 403, got %+v", r)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/internal/playback/evaluate", Headers: ownerHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","media_item_id":"m-family"}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"decision":"allow"`) {
		t.Fatalf("admin POST /api/internal/playback/evaluate = %+v err=%v", r, err)
	}
	rFinish, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/exceptions/finish-item", Headers: bobHelperHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","media_item_id":"ep-1","device_id":"tv-1","duration_minutes":25}`),
	})
	if err != nil || rFinish.StatusCode != http.StatusOK {
		t.Fatalf("POST /exceptions/finish-item = %+v err=%v", rFinish, err)
	}
	var fex store.FinishCurrentItemException
	_ = json.Unmarshal(rFinish.Body, &fex)
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/internal/playback/complete", Headers: ownerHeaders,
		Body: []byte(`{"user_id":2,"profile_id":"p-emma","media_item_id":"ep-1","device_id":"tv-1"}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"consumed_count":1`) {
		t.Fatalf("POST /api/internal/playback/complete = %+v err=%v", r, err)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/exceptions/" + fex.ID, Headers: bobHelperHeaders,
	}); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /exceptions/{id} = %+v err=%v", r, err)
	}

	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/movie-nights/preview", Headers: bobHelperHeaders,
		Body: []byte(`{"media_item_id":"m-pg13","targets":[{"user_id":2,"profile_id":"p-emma"}],"duration_minutes":120,"unlock_title":false}`),
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), `"Jurassic Park"`) {
		t.Fatalf("POST /movie-nights/preview = %+v err=%v", r, err)
	}
	rMvn, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "POST", Path: "/api/bins/" + bin.ID + "/movie-nights", Headers: bobHelperHeaders,
		Body: []byte(`{"media_item_id":"m-pg13","targets":[{"user_id":2,"profile_id":"p-emma"}],"duration_minutes":120,"unlock_title":true,"idempotency_key":"route-mvn-1"}`),
	})
	if err != nil || rMvn.StatusCode != http.StatusCreated {
		t.Fatalf("POST /movie-nights = %+v err=%v", rMvn, err)
	}
	var mvn store.MovieNightEvent
	_ = json.Unmarshal(rMvn.Body, &mvn)
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "GET", Path: "/api/bins/" + bin.ID + "/movie-nights", Headers: sarahHeaders,
	}); err != nil || r.StatusCode != http.StatusOK || !strings.Contains(string(r.Body), mvn.ID) {
		t.Fatalf("GET /movie-nights = %+v err=%v", r, err)
	}
	if r, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method: "DELETE", Path: "/api/bins/" + bin.ID + "/movie-nights/" + mvn.ID, Headers: sarahHeaders,
	}); err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /movie-nights/{id} = %+v err=%v", r, err)
	}
}

func TestOwnerTerminologyRoutes(t *testing.T) {
	svc, err := service.New(service.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	srv := New(svc)

	ownerHeaders := map[string]string{
		"X-Silo-User-Id":         "1",
		"X-Silo-User-Role":       "admin",
		"X-Silo-User-Name":       "owner",
		"X-Silo-Profile-Primary": "true",
	}
	managerHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// 1. Non-admin gets 403 Forbidden on GET and PUT /api/owner/terminology.
	for _, method := range []string{"GET", "PUT"} {
		resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
			Method:  method,
			Path:    "/api/owner/terminology",
			Headers: managerHeaders,
			Body:    []byte(`{"preset":"generic"}`),
		})
		if err != nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin %s /api/owner/terminology = %+v err=%v, want 403", method, resp, err)
		}
	}

	// 2. Owner GET returns default silo_farm preset & canonical preset catalogs.
	getResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/owner/terminology",
		Headers: ownerHeaders,
	})
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/owner/terminology = %+v err=%v", getResp, err)
	}
	var termResp service.OwnerTerminologyResponse
	if err := json.Unmarshal(getResp.Body, &termResp); err != nil {
		t.Fatalf("unmarshal GET terminology: %v", err)
	}
	if termResp.Resolved.Preset != store.TerminologyPresetSiloFarm ||
		termResp.Resolved.Terms.SubgroupSingular != "Bay" ||
		termResp.Resolved.Terms.Insights != "Almanac" ||
		termResp.Resolved.Terms.Broadcast != "Town Crier" {
		t.Fatalf("unexpected default owner terminology response: %+v", termResp)
	}

	// 3. Owner PUT switches to custom vocabulary & GET /api/bootstrap reflects it for all viewers.
	putResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "PUT",
		Path:    "/api/owner/terminology",
		Headers: ownerHeaders,
		Body:    []byte(`{"preset":"custom","base_preset":"generic","custom":{"group_singular":"Squad","subgroup_singular":"Pod","schedule_closed":"Off Hours","broadcast":"Megaphone"}}`),
	})
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/owner/terminology = %+v err=%v", putResp, err)
	}

	bootResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/bootstrap",
		Headers: managerHeaders,
	})
	if err != nil || bootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/bootstrap = %+v err=%v", bootResp, err)
	}
	var boot service.BootstrapResponse
	if err := json.Unmarshal(bootResp.Body, &boot); err != nil {
		t.Fatalf("unmarshal bootstrap: %v", err)
	}
	if boot.Terminology.Preset != store.TerminologyPresetCustom ||
		boot.Terminology.Terms.GroupSingular != "Squad" ||
		boot.Terminology.Terms.SubgroupSingular != "Pod" ||
		boot.Terminology.Terms.ScheduleClosed != "Off Hours" ||
		boot.Terminology.Terms.Broadcast != "Megaphone" ||
		boot.Terminology.Terms.Insights != "Insights" {
		t.Fatalf("bootstrap terminology mismatch after PUT: %+v", boot.Terminology)
	}
}

func TestOwnerScopesAndRouteGating(t *testing.T) {
	var mu sync.Mutex
	allowCollections := false

	g10 := "10"
	siloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		colsAllowed := allowCollections
		mu.Unlock()

		p := r.URL.Path
		switch {
		case p == "/api/v2/admin/api-keys/current":
			w.WriteHeader(http.StatusNotFound)
		case p == "/api/v2/admin/users/0/profiles/0/collections":
			if !colsAllowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case p == "/api/v2/admin/users/0/profiles/0/sections":
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []siloclient.AccessGroup{{ID: "10", Name: "Oakwood", GroupMaxStreams: 4, MaxStreams: 2}},
				"page":  map[string]any{"has_more": false},
			})
		case r.Method == http.MethodGet && p == "/api/v2/admin/access-groups/10":
			_ = json.NewEncoder(w).Encode(siloclient.AccessGroup{ID: "10", Name: "Oakwood", GroupMaxStreams: 4, MaxStreams: 2})
		case r.Method == http.MethodGet && p == "/api/v2/admin/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []siloclient.AdminUser{
					{ID: "1", Username: "owner", Role: "admin", IsOwner: true, Enabled: true},
					{ID: "2", Username: "sarah", Role: "user", Enabled: true, AccessGroupID: &g10},
				},
				"page": map[string]any{"has_more": false},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siloSrv.Close()

	svc, err := service.New(service.Config{SiloBaseURL: siloSrv.URL, APIKey: "k", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	srv := New(svc)

	ownerHeaders := map[string]string{
		"X-Silo-User-Id":         "1",
		"X-Silo-User-Role":       "admin",
		"X-Silo-User-Name":       "owner",
		"X-Silo-Profile-Primary": "true",
	}
	managerHeaders := map[string]string{
		"X-Silo-User-Id":         "2",
		"X-Silo-User-Role":       "user",
		"X-Silo-User-Name":       "sarah",
		"X-Silo-Profile-Primary": "true",
	}

	// Create a Bin so we can test Bin mutation routes.
	createBinResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "POST",
		Path:    "/api/owner/bins",
		Headers: ownerHeaders,
		Body:    []byte(`{"name":"Oakwood","access_group_id":10,"manager_user_ids":[2],"max_accounts":8,"allow_shared_collections":true,"allow_home_layout":true}`),
	})
	if err != nil || createBinResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/owner/bins = %+v err=%v", createBinResp, err)
	}
	var createdBin store.Bin
	if err := json.Unmarshal(createBinResp.Body, &createdBin); err != nil {
		t.Fatalf("unmarshal createdBin: %v", err)
	}

	// 1. GET /api/bootstrap reports server_capabilities with collections=false, home_sections=false.
	bootResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/bootstrap",
		Headers: managerHeaders,
	})
	if err != nil || bootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/bootstrap = %+v err=%v", bootResp, err)
	}
	var boot service.BootstrapResponse
	if err := json.Unmarshal(bootResp.Body, &boot); err != nil {
		t.Fatalf("unmarshal bootstrap: %v", err)
	}
	if !boot.ServerCapabilities.Checked || boot.ServerCapabilities.Collections || boot.ServerCapabilities.HomeSections || !boot.ServerCapabilities.Users {
		t.Fatalf("unexpected bootstrap server_capabilities: %+v", boot.ServerCapabilities)
	}

	// 2. GET /api/owner/health includes server_capabilities.
	healthResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/owner/health",
		Headers: ownerHeaders,
	})
	if err != nil || healthResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/owner/health = %+v err=%v", healthResp, err)
	}
	var health service.ServiceHealthSummary
	if err := json.Unmarshal(healthResp.Body, &health); err != nil {
		t.Fatalf("unmarshal health: %v", err)
	}
	if !health.ServerCapabilities.Checked || health.ServerCapabilities.Collections || health.ServerCapabilities.HomeSections {
		t.Fatalf("unexpected owner health server_capabilities: %+v", health.ServerCapabilities)
	}

	// 3. Non-admin receives 403 on GET /api/owner/scopes and POST /api/owner/scopes/refresh.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/owner/scopes"},
		{"POST", "/api/owner/scopes/refresh"},
	} {
		resp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
			Method:  tc.method,
			Path:    tc.path,
			Headers: managerHeaders,
		})
		if err != nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("non-admin %s %s = %+v err=%v, want 403", tc.method, tc.path, resp, err)
		}
	}

	// 4. Mutation route returns 403 naming the missing scope.
	colResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "POST",
		Path:    "/api/bins/" + createdBin.ID + "/collections",
		Headers: managerHeaders,
		Body:    []byte(`{"title":"Weekend"}`),
	})
	if err != nil || colResp.StatusCode != http.StatusForbidden || !strings.Contains(string(colResp.Body), siloclient.ScopeAdminUsersCollections) {
		t.Fatalf("POST collections without scope = status=%d body=%s err=%v", colResp.StatusCode, string(colResp.Body), err)
	}

	// 5. Grant collections scope and call POST /api/owner/scopes/refresh -> immediate update!
	mu.Lock()
	allowCollections = true
	mu.Unlock()

	refreshResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "POST",
		Path:    "/api/owner/scopes/refresh",
		Headers: ownerHeaders,
	})
	if err != nil || refreshResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/owner/scopes/refresh = %+v err=%v", refreshResp, err)
	}
	var refreshed service.ServerCapabilities
	if err := json.Unmarshal(refreshResp.Body, &refreshed); err != nil {
		t.Fatalf("unmarshal refreshed caps: %v", err)
	}
	if !refreshed.Collections || refreshed.HomeSections {
		t.Fatalf("expected Collections=true HomeSections=false after refresh, got %+v", refreshed)
	}

	// GET /api/owner/scopes reflects refreshed state.
	getScopesResp, err := srv.Handle(context.Background(), &pluginv1.HandleHTTPRequest{
		Method:  "GET",
		Path:    "/api/owner/scopes",
		Headers: ownerHeaders,
	})
	if err != nil || getScopesResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/owner/scopes = %+v err=%v", getScopesResp, err)
	}
	var gotCaps service.ServerCapabilities
	if err := json.Unmarshal(getScopesResp.Body, &gotCaps); err != nil {
		t.Fatalf("unmarshal GET scopes: %v", err)
	}
	if !gotCaps.Collections {
		t.Fatalf("expected GET /api/owner/scopes Collections=true, got %+v", gotCaps)
	}
}


