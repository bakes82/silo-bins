package service

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/bakes82/silo-bins/internal/siloclient"
)

func TestConfigurationUsesHostAccessWithoutManualConnection(t *testing.T) {
	fake := newScopedFakeSilo()
	server := httptest.NewServer(fake)
	defer server.Close()
	cfg := Config{DataDir: t.TempDir(), CredentialProvider: func(context.Context) (siloclient.Credential, error) {
		return siloclient.Credential{BaseURL: server.URL, Token: "host-credential", Scopes: []string{siloclient.ScopeAdminUsers, siloclient.ScopeAdminAccessGroupsRead}, HostManaged: true}, nil
	}}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if !svc.Configured() {
		t.Fatal("host access should not require manual connection settings")
	}
	if ok, msg := svc.CheckConfiguration(context.Background(), cfg); !ok {
		t.Fatal(msg)
	}
	caps := svc.getServerCapabilities(context.Background(), true)
	if !caps.Users || !caps.AccessGroupsRead || caps.Profiles || caps.Source != "host_grants" {
		t.Fatalf("capabilities=%+v", caps)
	}
}

func TestRefreshingHostGrantsClearsRemovedOptionalPermissions(t *testing.T) {
	fake := newScopedFakeSilo()
	server := httptest.NewServer(fake)
	defer server.Close()
	grants := []string{siloclient.ScopeAdminUsers, siloclient.ScopeAdminAccessGroupsRead, siloclient.ScopeAdminSessionsControl}
	cfg := Config{DataDir: t.TempDir(), CredentialProvider: func(context.Context) (siloclient.Credential, error) {
		return siloclient.Credential{BaseURL: server.URL, Token: "host-credential", Scopes: grants, HostManaged: true}, nil
	}}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if caps := svc.getServerCapabilities(context.Background(), true); !caps.SessionsControl {
		t.Fatal("initial control grant was not recognized")
	}
	grants = []string{siloclient.ScopeAdminUsers, siloclient.ScopeAdminAccessGroupsRead}
	caps := svc.getServerCapabilities(context.Background(), false)
	if caps.SessionsControl || caps.Scopes[siloclient.ScopeAdminSessionsControl] {
		t.Fatal("removed optional grant remained enabled after refresh")
	}
	if !caps.Users || !caps.AccessGroupsRead {
		t.Fatal("refresh removed retained required grants")
	}
}
