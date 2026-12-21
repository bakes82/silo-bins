package siloclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestF14_PaginationTruncationAndCursorAnomalies(t *testing.T) {
	t.Run("ListPlaybackHistory returns ErrPaginationTruncated when has_more stays true at page 10", func(t *testing.T) {
		var calls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			cur := r.URL.Query().Get("cursor")
			next := "cur-" + strconv.Itoa(calls)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []PlaybackHistoryEntry{{SessionID: "s-" + cur + "-" + strconv.Itoa(calls), UserID: "4"}},
				"page": map[string]any{
					"has_more":    true,
					"next_cursor": next,
				},
			})
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		items, err := cl.ListPlaybackHistory(context.Background(), 4, "", time.Now().Add(-24*time.Hour))
		if !errors.Is(err, ErrPaginationTruncated) {
			t.Fatalf("expected ErrPaginationTruncated, got err=%v", err)
		}
		if !IsPaginationIncomplete(err) {
			t.Fatalf("expected IsPaginationIncomplete(err)=true, got false")
		}
		if len(items) != 10 || calls != 10 {
			t.Fatalf("expected 10 pages / 10 partial items before truncation, got items=%d calls=%d", len(items), calls)
		}
	})

	t.Run("ListUsers returns ErrPaginationTruncated at page 50", func(t *testing.T) {
		var calls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []AdminUser{{ID: strconv.Itoa(calls), Username: "u" + strconv.Itoa(calls), Role: "user"}},
				"page": map[string]any{
					"has_more":    true,
					"next_cursor": "u-cur-" + strconv.Itoa(calls),
				},
			})
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		users, err := cl.ListUsers(context.Background())
		if !errors.Is(err, ErrPaginationTruncated) {
			t.Fatalf("expected ErrPaginationTruncated, got %v", err)
		}
		if len(users) != defaultMaxPages {
			t.Fatalf("expected %d partial users, got %d", defaultMaxPages, len(users))
		}
	})

	t.Run("Repeated cursor returns ErrPaginationCursorLoop", func(t *testing.T) {
		pageNum := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pageNum++
			next := "c1"
			if pageNum == 2 {
				next = "c2"
			} else if pageNum >= 3 {
				next = "c1" // repeats earlier cursor!
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []Invitation{{ID: "inv-" + strconv.Itoa(pageNum), Status: "pending"}},
				"page": map[string]any{
					"has_more":    true,
					"next_cursor": next,
				},
			})
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		invs, err := cl.ListInvitations(context.Background())
		if !errors.Is(err, ErrPaginationCursorLoop) {
			t.Fatalf("expected ErrPaginationCursorLoop, got %v", err)
		}
		if !IsPaginationIncomplete(err) {
			t.Fatalf("expected IsPaginationIncomplete=true")
		}
		if len(invs) != 3 {
			t.Fatalf("expected 3 partial invitations before loop detection, got %d", len(invs))
		}
	})

	t.Run("has_more true with empty next_cursor returns ErrPaginationCursorLoop", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []AccessGroup{{ID: "10", Name: "G10"}},
				"page": map[string]any{
					"has_more":    true,
					"next_cursor": "",
				},
			})
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		groups, err := cl.ListAccessGroups(context.Background())
		if !errors.Is(err, ErrPaginationCursorLoop) {
			t.Fatalf("expected ErrPaginationCursorLoop for missing cursor, got %v", err)
		}
		if len(groups) != 1 {
			t.Fatalf("expected 1 partial group, got %d", len(groups))
		}
	})

	t.Run("ListProfileAllowedTitles parses items and handles 404 gracefully", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v2/admin/users/4/profiles/p-maya/allowed-titles" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"item_id": "movie:1"},
						{"content_id": "movie:2"},
					},
					"page": map[string]any{"has_more": false},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		set, supported, err := cl.ListProfileAllowedTitles(context.Background(), 4, "p-maya")
		if err != nil || !supported || !set["movie:1"] || !set["movie:2"] {
			t.Fatalf("unexpected ListProfileAllowedTitles result: set=%v supported=%v err=%v", set, supported, err)
		}

		set404, supported404, err404 := cl.ListProfileAllowedTitles(context.Background(), 4, "p-unsupported")
		if err404 != nil || supported404 || set404 != nil {
			t.Fatalf("expected graceful unsupported on 404, got set=%v supported=%v err=%v", set404, supported404, err404)
		}
	})
}

func TestProbeGrantedScopes(t *testing.T) {
	probeRouteForScope := map[string]struct {
		method string
		path   string
	}{
		ScopeAdminUsers:                 {http.MethodGet, "/api/v2/admin/users/policy-defaults"},
		ScopeAdminAccessGroupsRead:      {http.MethodGet, "/api/v2/admin/access-groups"},
		ScopeAdminUsersProfiles:         {http.MethodGet, "/api/v2/admin/users/0/profiles/0/allowed-titles"},
		ScopeAdminUsersCollections:      {http.MethodGet, "/api/v2/admin/users/0/profiles/0/collections"},
		ScopeAdminUsersSections:         {http.MethodGet, "/api/v2/admin/users/0/profiles/0/sections"},
		ScopeAdminUsersCatalogRead:      {http.MethodGet, "/api/v2/admin/users/0/profiles/0/libraries"},
		ScopeAdminAccessGroupsSubgroups: {http.MethodPut, "/api/v2/admin/access-groups/0"},
		ScopeAdminInvitations:           {http.MethodGet, "/api/v2/admin/invitations/capabilities"},
		ScopeAdminRequestsModerate:      {http.MethodGet, "/api/v2/admin/requests/media-detail/movie/0"},
		ScopeAdminMonitorRead:           {http.MethodGet, "/api/v2/admin/playback-history/capabilities"},
		ScopeAdminSessionsSummaryRead:   {http.MethodGet, "/api/v2/admin/sessions/summary"},
		ScopeAdminSessionsControl:       {http.MethodPost, "/api/v2/admin/sessions/00000000-0000-0000-0000-000000000000/message"},
	}

	t.Run("selectively returning 403 isolates each of the 12 scopes accurately", func(t *testing.T) {
		for _, targetScope := range AllBinScopeKeys {
			targetScope := targetScope
			t.Run(targetScope, func(t *testing.T) {
				spec := probeRouteForScope[targetScope]
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("X-Silo-Rate-Tier", "elevated")
					if r.URL.Path == "/api/v2/admin/api-keys/current" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					if r.Method == spec.method && r.URL.Path == spec.path {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					// Simulate realistic non-403 status codes across endpoints.
					switch {
					case r.URL.Path == "/api/v2/admin/access-groups" && r.Method == http.MethodGet:
						w.WriteHeader(http.StatusOK)
					case r.URL.Path == "/api/v2/admin/access-groups/0" && r.Method == http.MethodPut:
						w.WriteHeader(http.StatusUnprocessableEntity)
					case r.URL.Path == "/api/v2/admin/sessions/00000000-0000-0000-0000-000000000000/message" && r.Method == http.MethodPost:
						w.WriteHeader(http.StatusBadRequest)
					case r.URL.Path == "/api/v2/admin/requests/media-detail/movie/0":
						w.WriteHeader(http.StatusNotFound)
					default:
						w.WriteHeader(http.StatusOK)
					}
				}))
				defer srv.Close()

				cl := New(srv.URL, "scoped-key")
				res, err := cl.ProbeGrantedScopes(context.Background())
				if err != nil {
					t.Fatalf("ProbeGrantedScopes(%s): %v", targetScope, err)
				}
				if res.Source != "endpoint_probe" {
					t.Fatalf("Source = %q, want endpoint_probe", res.Source)
				}
				if res.RateTier != "elevated" {
					t.Fatalf("RateTier = %q, want elevated", res.RateTier)
				}
				if !res.AccessGroupsRead {
					t.Fatalf("expected AccessGroupsRead=true when GET /access-groups returned 200")
				}
				for _, k := range AllBinScopeKeys {
					want := k != targetScope
					if got := res.Scopes[k]; got != want {
						t.Errorf("when %s is 403: Scopes[%s] = %v, want %v", targetScope, k, got, want)
					}
				}
			})
		}
	})

	t.Run("native introspection endpoint short-circuits endpoint probes", func(t *testing.T) {
		var nonIntrospectCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v2/admin/api-keys/current" && r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"scopes": []string{
						ScopeAdminUsers,
						ScopeAdminAccessGroupsRead,
						ScopeAdminMonitorRead,
					},
					"rate_tier": "standard",
				})
				return
			}
			nonIntrospectCalls++
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		cl := New(srv.URL, "introspect-key")
		res, err := cl.ProbeGrantedScopes(context.Background())
		if err != nil {
			t.Fatalf("ProbeGrantedScopes introspection: %v", err)
		}
		if res.Source != "introspection" {
			t.Fatalf("Source = %q, want introspection", res.Source)
		}
		if res.RateTier != "standard" {
			t.Fatalf("RateTier = %q, want standard", res.RateTier)
		}
		if nonIntrospectCalls != 0 {
			t.Fatalf("expected 0 endpoint probe calls after introspection, got %d", nonIntrospectCalls)
		}
		if !res.Scopes[ScopeAdminUsers] || !res.Scopes[ScopeAdminMonitorRead] || res.Scopes[ScopeAdminSessionsSummaryRead] || !res.AccessGroupsRead {
			t.Fatalf("unexpected granted scopes from introspection: %+v", res)
		}
		if res.Scopes[ScopeAdminUsersCollections] || res.Scopes[ScopeAdminSessionsControl] || res.Scopes[ScopeAdminAccessGroupsSubgroups] {
			t.Fatalf("unexpected missing scopes marked true: %+v", res.Scopes)
		}
	})

	t.Run("401 Unauthorized returns APIError with status 401", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		cl := New(srv.URL, "bad-key")
		_, err := cl.ProbeGrantedScopes(context.Background())
		if !IsStatus(err, http.StatusUnauthorized) {
			t.Fatalf("expected 401 APIError, got %v", err)
		}
	})

	t.Run("500 transient error records ProbeErrors while other probes succeed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v2/admin/api-keys/current" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.URL.Path == "/api/v2/admin/users/0/profiles/0/collections" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if r.URL.Path == "/api/v2/admin/invitations/capabilities" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		cl := New(srv.URL, "k")
		res, err := cl.ProbeGrantedScopes(context.Background())
		if err != nil {
			t.Fatalf("ProbeGrantedScopes transient 500: %v", err)
		}
		if res.ProbeErrors[ScopeAdminUsersCollections] == "" {
			t.Fatalf("expected ProbeErrors[%s] populated, got %+v", ScopeAdminUsersCollections, res.ProbeErrors)
		}
		if _, exists := res.Scopes[ScopeAdminUsersCollections]; exists {
			t.Fatalf("expected errored scope absent from definitive Scopes map, got %+v", res.Scopes)
		}
		if res.Scopes[ScopeAdminInvitations] {
			t.Fatalf("expected invitations=false on 403")
		}
		if !res.Scopes[ScopeAdminUsers] || !res.Scopes[ScopeAdminSessionsControl] {
			t.Fatalf("expected non-failing 404 probes to be granted=true, got %+v", res.Scopes)
		}
	})
}
