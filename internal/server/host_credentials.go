package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimehost"
	"github.com/bakes82/silo-bins/internal/siloclient"
)

type hostCredentialSource interface {
	HostAPICredential(context.Context) (*runtimehost.HostAPICredential, error)
}

func hostCredentialProvider(legacyURL, legacyKey string) siloclient.CredentialProvider {
	return credentialsFromHost(func() hostCredentialSource {
		if host := sdkruntime.Host(); host != nil {
			return host
		}
		return nil
	}, legacyURL, legacyKey)
}

func credentialsFromHost(host func() hostCredentialSource, legacyURL, legacyKey string) siloclient.CredentialProvider {
	return func(ctx context.Context) (siloclient.Credential, error) {
		source := host()
		if source == nil {
			return siloclient.Credential{}, fmt.Errorf("Silo host connection is not available yet")
		}
		credential, err := source.HostAPICredential(ctx)
		if err != nil {
			// Only an older host can use an explicitly configured legacy key. A denied
			// grant or an unavailable current host must never escalate to that key.
			if errors.Is(err, runtimehost.ErrHostAPIUnsupported) && strings.TrimSpace(legacyURL) != "" && strings.TrimSpace(legacyKey) != "" {
				return siloclient.Credential{BaseURL: legacyURL, Token: legacyKey}, nil
			}
			if errors.Is(err, runtimehost.ErrHostAPINotGranted) {
				return siloclient.Credential{}, fmt.Errorf("approve Bins permissions in Admin -> Plugins: %w", errors.Join(err, &siloclient.APIError{Status: http.StatusUnauthorized, Detail: "Bins host API access is not granted"}))
			}
			return siloclient.Credential{}, err
		}
		if credential == nil {
			return siloclient.Credential{}, errors.Join(runtimehost.ErrHostAPINotGranted, &siloclient.APIError{Status: http.StatusUnauthorized, Detail: "Bins host API access is not granted"})
		}
		return siloclient.Credential{BaseURL: credential.BaseURL, Token: credential.Token, Scopes: credential.Scopes, HostManaged: true}, nil
	}
}
