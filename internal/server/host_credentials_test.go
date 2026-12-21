package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimehost"
	"github.com/bakes82/silo-bins/internal/service"
	"github.com/bakes82/silo-bins/internal/siloclient"
)

type fakeHostCredentialSource struct {
	credential *runtimehost.HostAPICredential
	err        error
}

func (f *fakeHostCredentialSource) HostAPICredential(context.Context) (*runtimehost.HostAPICredential, error) {
	return f.credential, f.err
}

func TestLegacyCredentialFallbackOnlyForUnsupportedHost(t *testing.T) {
	unavailable := errors.New("host unavailable")
	for _, tc := range []struct {
		name     string
		err      error
		fallback bool
	}{
		{"older host", runtimehost.ErrHostAPIUnsupported, true},
		{"revoked", runtimehost.ErrHostAPINotGranted, false},
		{"unavailable", unavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &fakeHostCredentialSource{err: tc.err}
			provider := credentialsFromHost(func() hostCredentialSource { return source }, "http://legacy", "legacy-key")
			credential, err := provider(context.Background())
			if tc.fallback {
				if err != nil || credential.Token != "legacy-key" || credential.HostManaged {
					t.Fatalf("legacy fallback: %+v %v", credential, err)
				}
			} else if !errors.Is(err, tc.err) || credential.Token != "" {
				t.Fatalf("denied access fell back: %+v %v", credential, err)
			}
		})
	}
}

func TestHostCredentialReplacesConfiguredLegacyKey(t *testing.T) {
	source := &fakeHostCredentialSource{credential: &runtimehost.HostAPICredential{Token: "approved", BaseURL: "http://host", Scopes: []string{"admin:users"}}}
	provider := credentialsFromHost(func() hostCredentialSource { return source }, "http://legacy", "legacy-key")
	credential, err := provider(context.Background())
	if err != nil || credential.Token != "approved" || credential.BaseURL != "http://host" || !credential.HostManaged {
		t.Fatalf("host access: %+v %v", credential, err)
	}
	source.err = runtimehost.ErrHostAPINotGranted
	if credential, err = provider(context.Background()); !errors.Is(err, runtimehost.ErrHostAPINotGranted) || credential.Token != "" {
		t.Fatalf("revoked access: %+v %v", credential, err)
	}
	if !siloclient.IsStatus(err, http.StatusForbidden) || errorResponse(err).StatusCode != http.StatusForbidden {
		t.Errorf("plugin grant denial incorrectly expires viewer authentication: %v", err)
	}
	svc, err := service.New(service.Config{DataDir: t.TempDir(), CredentialProvider: provider})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	resp, err := New(svc).Handle(context.Background(), &pluginv1.HandleHTTPRequest{Method: "GET", Path: "/api/bootstrap", Headers: map[string]string{"X-Silo-User-Id": "1", "X-Silo-User-Role": "admin"}})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("permission refresh lost authenticated bootstrap: %+v, %v", resp, err)
	}
	var boot service.BootstrapResponse
	if err := json.Unmarshal(resp.Body, &boot); err != nil {
		t.Fatal(err)
	}
	if !boot.Configured || boot.Viewer.UserID != 1 || !boot.ServerCapabilities.Checked || boot.ServerCapabilities.Users || boot.ServerCapabilities.Source != "host_denied" {
		t.Fatalf("bootstrap did not preserve viewer with denied plugin grants: %+v", boot)
	}
}
