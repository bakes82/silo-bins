package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestGateHoursRequiresVisibilityAndKeepsSuspendedRules(t *testing.T) {
	fake := newScopedFakeSilo()
	server := httptest.NewServer(fake)
	defer server.Close()
	grants := []string{siloclient.ScopeAdminUsers, siloclient.ScopeAdminAccessGroupsRead, siloclient.ScopeAdminSessionsControl}
	svc, err := New(Config{DataDir: t.TempDir(), CredentialProvider: func(context.Context) (siloclient.Credential, error) {
		return siloclient.Credential{BaseURL: server.URL, Token: "host-grant", Scopes: grants, HostManaged: true}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ctx := context.Background()
	owner := Viewer{UserID: 1, Admin: true, ProfilePrimary: true}
	bin, err := svc.CreateBin(ctx, owner, BinInput{Name: "Rules", AccessGroupID: 10, MaxAccounts: 8, AllowStopStreams: true})
	if err != nil {
		t.Fatal(err)
	}
	in := TimeRuleInput{Name: "Evening", Enabled: true, ScopeKind: "bin", Timezone: "UTC", DailyLimitMinutes: 60}
	if _, err = svc.CreateTimeRule(ctx, bin.ID, owner, in); err == nil {
		t.Error("control-only permission created an unenforceable rule")
	}
	if _, err = svc.ExecuteHouseholdQuickAction(ctx, bin.ID, owner, HouseholdQuickActionInput{Action: "pause", UserID: 2, Minutes: 15}); err == nil {
		t.Error("control-only permission created an unenforceable person freeze")
	}
	saved, err := svc.store.CreateTimeRule(store.TimeRule{BinID: bin.ID, Name: "Saved schedule", Enabled: true, ScopeKind: "bin", Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	svc.RunWatchdogTick(ctx)
	health, err := svc.GetOwnerServiceHealth(ctx, owner)
	if err != nil || health.Watchdog.Status == HealthStatusHealthy || !health.Watchdog.EnforcementSuspended {
		t.Errorf("saved enforcement without visibility was reported healthy: %+v, %v", health.Watchdog, err)
	}
	view, err := svc.GetBinTimeControls(ctx, bin.ID, owner)
	if err != nil || !view.Summary.EnforcementSuspended || len(view.Rules) != 1 || !view.Rules[0].EnforcementSuspended || len(view.Summary.MissingPermissions) != 2 {
		t.Fatalf("saved rules lost their suspension or visibility prerequisites: %+v, %v", view, err)
	}
	log, err := svc.GetTimeRuleLog(ctx, bin.ID, saved.ID, owner)
	if err != nil || !log.Rule.EnforcementSuspended {
		t.Errorf("rule log concealed suspended enforcement: %+v, %v", log.Rule, err)
	}
	grants = append(grants, siloclient.ScopeAdminSessionsSummaryRead)
	if _, err = svc.UpdateTimeRule(ctx, bin.ID, saved.ID, owner, in); err != nil {
		t.Fatalf("control plus summary could not resume saved rule: %v", err)
	}
	view, err = svc.GetBinTimeControls(ctx, bin.ID, owner)
	if err != nil || view.Summary.EnforcementSuspended || view.Rules[0].EnforcementSuspended {
		t.Fatalf("restored visibility left enforcement suspended: %+v, %v", view, err)
	}
	grants[len(grants)-1] = siloclient.ScopeAdminMonitorRead
	if caps := svc.ensureServerCapabilities(ctx); !caps.TimeControls {
		t.Fatal("monitor did not satisfy the visibility alternative")
	}
	if err := svc.store.DeleteTimeRule(bin.ID, saved.ID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.store.UpdateBin(bin.ID, func(bin *store.Bin) error {
		bin.PersonFreezes = map[string]store.PersonFreeze{"u:2": {UserID: 2, Until: svc.now().Add(time.Hour)}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	grants = grants[:2]
	svc.invalidateReadCache()
	view, err = svc.GetBinTimeControls(ctx, bin.ID, owner)
	if err != nil || len(view.Rules) != 0 || !view.Summary.EnforcementSuspended {
		t.Fatalf("person freeze without a schedule concealed suspended enforcement: %+v, %v", view, err)
	}
}

func TestScopeChecklistIncludesEveryManifestPermission(t *testing.T) {
	caps := buildServerCapabilities(siloclient.ScopeProbeResult{Source: "host_grants", Scopes: map[string]bool{
		siloclient.ScopeAdminUsers:            true,
		siloclient.ScopeAdminAccessGroupsRead: true,
		siloclient.ScopeAdminMonitorRead:      true,
	}}, nil, store.SiloFarmTerms())
	if len(caps.ScopeItems) != 12 {
		t.Fatalf("scope checklist has %d rows; manifest declares 12", len(caps.ScopeItems))
	}
	for _, item := range caps.ScopeItems {
		if item.Scope == siloclient.ScopeAdminSessionsSummaryRead && (!item.Granted || item.ExplicitGranted == nil || *item.ExplicitGranted || len(item.EffectiveVia) != 1 || item.EffectiveVia[0] != siloclient.ScopeAdminMonitorRead) {
			t.Fatalf("implied session visibility was mislabeled as explicit consent: %+v", item)
		}
		if item.Scope == siloclient.ScopeAdminAccessGroupsRead && (!item.Required || !item.Granted) {
			t.Fatalf("required Access Group permission was not identified: %+v", item)
		}
	}
}

func TestHostGrantRetrievalFailureDoesNotReuseWarmCapabilities(t *testing.T) {
	fake := newScopedFakeSilo()
	server := httptest.NewServer(fake)
	defer server.Close()
	var grantErr error
	svc, err := New(Config{DataDir: t.TempDir(), CredentialProvider: func(context.Context) (siloclient.Credential, error) {
		return siloclient.Credential{BaseURL: server.URL, Token: "host-grant", Scopes: []string{siloclient.ScopeAdminUsers}, HostManaged: true}, grantErr
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if !svc.hasScope(context.Background(), siloclient.ScopeAdminUsers) {
		t.Fatal("initial grant unavailable")
	}
	grantErr = errors.New("host broker unavailable")
	if svc.hasScope(context.Background(), siloclient.ScopeAdminUsers) {
		t.Fatal("unverifiable grant reused warm capability cache")
	}
	grantErr = &siloclient.APIError{Status: http.StatusForbidden, Detail: "host grant revoked"}
	var denied *Error
	if err := svc.requireScope(context.Background(), siloclient.ScopeAdminUsers, "Accounts"); !errors.As(err, &denied) || denied.Status != http.StatusForbidden {
		t.Errorf("plugin denial did not return permission failure: %v", err)
	}
	grantErr = nil
	if !svc.hasScope(context.Background(), siloclient.ScopeAdminUsers) {
		t.Fatal("recovered broker did not restore capabilities without a restart")
	}
}
