package server

import (
	"context"
	"errors"
	"testing"

	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimehost"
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
}
