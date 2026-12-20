package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestHomeLayoutRetriesSkippedCollectionRowsAfterScopeRefresh(t *testing.T) {
	for _, entryPoint := range []string{"reconcile", "manager_push", "scoped_push", "member_apply", "new_member"} {
		t.Run(entryPoint, func(t *testing.T) {
			fake := newScopedFakeSilo(siloclient.ScopeAdminUsersCollections)
			var mu sync.Mutex
			lastOverrides := make(map[string][]map[string]any)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/collections") {
					fake.mu.Lock()
					denied := fake.forbiddenScopes[siloclient.ScopeAdminUsersCollections]
					fake.mu.Unlock()
					if !denied {
						w.WriteHeader(http.StatusCreated)
						_ = json.NewEncoder(w).Encode(map[string]string{"id": "recovered-mirror", "name": "Family Shelf"})
						return
					}
				}
				if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/sections") {
					var body struct {
						Overrides []map[string]any `json:"overrides"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode Home sections: %v", err)
					}
					mu.Lock()
					lastOverrides[r.URL.Path] = body.Overrides
					mu.Unlock()
				}
				fake.ServeHTTP(w, r)
			}))
			defer srv.Close()
			cfg := Config{SiloBaseURL: srv.URL, APIKey: "home-recovery-key", DataDir: t.TempDir()}
			svc, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { svc.Close() }()
			ctx := context.Background()
			owner := Viewer{UserID: 1, Admin: true, ProfilePrimary: true}
			member := Viewer{UserID: 2, ProfileID: "p-sarah", ProfilePrimary: true}
			bin, err := svc.CreateBin(ctx, owner, BinInput{
				Name: "Home Recovery", AccessGroupID: 10, ManagerUserIDs: []int{2},
				AllowSharedCollections: true, AllowHomeLayout: true, AutoApplyHomeLayout: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			col, err := svc.store.CreateCollection(store.SharedCollection{BinID: bin.ID, Title: "Family Shelf"})
			if err != nil {
				t.Fatal(err)
			}
			_, err = svc.store.UpdateBin(bin.ID, func(b *store.Bin) error {
				b.HomeApplyMode = store.HomeApplyModeOnce
				b.HomeLayout = []store.HomeRowConfig{
					{ID: "shelf", Kind: "bin_collection", BinCollectionID: col.ID, Visible: true},
					{ID: "continue_watching", Kind: "system", Visible: true},
				}
				b.AppliedHomeProfiles = map[string]string{"3:p-maya": "already-completed"}
				if entryPoint == "manager_push" || entryPoint == "member_apply" {
					b.AppliedHomeProfiles["2:p-sarah"] = "previously-applied"
					b.AppliedHomeUsers = map[int]string{2: "previously-applied"}
				}
				if entryPoint == "new_member" {
					b.AppliedHomeProfiles["2:p-sarah"] = "already-completed"
				}
				if entryPoint == "scoped_push" {
					b.ScopedHomeLayouts = []store.ScopedHomeLayout{{
						ID: "personal-home", ScopeKind: "user", TargetUserID: 2,
						ProfileScope: store.HomeProfileScopePrimary, Rows: b.HomeLayout,
						ApplyMode: store.HomeApplyModeOnce, AutoApplyNewMember: true,
						AppliedProfiles: map[string]string{"2:p-sarah": "previously-applied"},
						AppliedUsers:    map[int]string{2: "previously-applied"},
					}}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			fake.resetTracking()
			switch entryPoint {
			case "reconcile":
				_, err = svc.ReconcileAll(ctx)
			case "manager_push":
				_, err = svc.PushHomeLayout(ctx, bin.ID, 2, owner)
			case "scoped_push":
				_, err = svc.PushScopedHomeLayout(ctx, bin.ID, "personal-home", owner)
			case "member_apply":
				_, err = svc.ApplyMemberHomeLayout(ctx, member)
			case "new_member":
				var created siloclient.AdminUser
				created, err = svc.CreateMember(ctx, bin.ID, owner, MemberCreateInput{
					Username: "newmember", Email: "new@example.com", Password: "test-password", AccessGroupID: 10,
				})
				member.UserID = created.NumericID()
				member.ProfileID = fmt.Sprintf("p-%d", member.UserID)
			}
			if err != nil {
				t.Fatal(err)
			}
			forbidden, _, puts, _ := fake.snapshotTracking()
			if len(forbidden) != 0 || puts == 0 {
				t.Fatalf("expected partial Home application without forbidden calls: puts=%d forbidden=%v", puts, forbidden)
			}

			// Pending work must survive a process restart, not just live in memory.
			svc.Close()
			svc, err = New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			fake.mu.Lock()
			delete(fake.forbiddenScopes, siloclient.ScopeAdminUsersCollections)
			fake.mu.Unlock()
			if _, err = svc.RefreshServerCapabilities(ctx, owner); err != nil {
				t.Fatal(err)
			}
			fake.resetTracking()
			if _, err = svc.ReconcileAll(ctx); err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("/api/v2/admin/users/%d/profiles/%s/sections", member.UserID, member.ProfileID)
			mu.Lock()
			rows := lastOverrides[path]
			mu.Unlock()
			foundShelf := false
			for _, row := range rows {
				if row["id"] == "bin-col-"+col.ID {
					foundShelf = true
				}
			}
			if !foundShelf {
				t.Fatalf("Home collection row was not restored after scope refresh: %v", rows)
			}
			updated, err := svc.store.GetBin(bin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if updated.AppliedHomeProfiles["3:p-maya"] != "already-completed" {
				t.Fatal("reapplied another profile's completed once-only layout")
			}
			// Once the missing row is restored, normal apply-once semantics resume.
			fake.resetTracking()
			if _, err = svc.ReconcileAll(ctx); err != nil {
				t.Fatal(err)
			}
			_, _, puts, _ = fake.snapshotTracking()
			if puts != 0 {
				t.Fatalf("completed once-only layouts were reapplied: %d section writes", puts)
			}
		})
	}
}
