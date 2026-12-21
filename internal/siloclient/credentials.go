package siloclient

import (
	"context"
	"fmt"
	"strings"
)

// Credential is an in-memory connection resolved before each host operation.
// HostManaged scopes are authoritative, so scope discovery need not probe mutations.
type Credential struct {
	BaseURL     string
	Token       string
	Scopes      []string
	HostManaged bool
}

type CredentialProvider func(context.Context) (Credential, error)

func NewWithCredentials(provider CredentialProvider) *Client {
	c := New("", "")
	c.credentials = provider
	return c
}

func (c *Client) credential(ctx context.Context) (Credential, error) {
	credential := Credential{BaseURL: c.baseURL, Token: c.apiKey}
	if c.credentials != nil {
		var err error
		credential, err = c.credentials(ctx)
		if err != nil {
			return Credential{}, err
		}
	}
	credential.BaseURL = strings.TrimRight(strings.TrimSpace(credential.BaseURL), "/")
	credential.Token = strings.TrimSpace(credential.Token)
	if credential.BaseURL == "" || credential.Token == "" {
		return Credential{}, fmt.Errorf("Bins has no approved Silo API access; review the plugin permissions")
	}
	return credential, nil
}
