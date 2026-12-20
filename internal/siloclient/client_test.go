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
