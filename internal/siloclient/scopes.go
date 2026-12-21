package siloclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Canonical Silo Server API v2 least-privilege scope keys used by Silo Bins.
const (
	ScopeAdminUsers                 = "admin:users"
	ScopeAdminUsersProfiles         = "admin:users:profiles"
	ScopeAdminUsersCollections      = "admin:users:collections"
	ScopeAdminUsersSections         = "admin:users:sections"
	ScopeAdminUsersCatalogRead      = "admin:users:catalog:read"
	ScopeAdminAccessGroupsRead      = "admin:access-groups:read"
	ScopeAdminAccessGroupsSubgroups = "admin:access-groups:subgroups"
	ScopeAdminInvitations           = "admin:invitations"
	ScopeAdminRequestsModerate      = "admin:requests:moderate"
	ScopeAdminMonitorRead           = "admin:monitor:read"
	ScopeAdminSessionsSummaryRead   = "admin:sessions:summary:read"
	ScopeAdminSessionsControl       = "admin:sessions:control"
)

// AllBinScopeKeys lists the 12 Silo API key scopes probed by Silo Bins in
// deterministic order.
var AllBinScopeKeys = []string{
	ScopeAdminUsers,
	ScopeAdminAccessGroupsRead,
	ScopeAdminUsersProfiles,
	ScopeAdminUsersCollections,
	ScopeAdminUsersSections,
	ScopeAdminUsersCatalogRead,
	ScopeAdminAccessGroupsSubgroups,
	ScopeAdminInvitations,
	ScopeAdminRequestsModerate,
	ScopeAdminMonitorRead,
	ScopeAdminSessionsSummaryRead,
	ScopeAdminSessionsControl,
}

// ScopeProbeResult reports the detected Silo API key scopes from either native
// introspection or concurrent endpoint probing.
type ScopeProbeResult struct {
	Source           string            `json:"source"` // "introspection" | "endpoint_probe"
	CheckedAt        time.Time         `json:"checked_at"`
	Scopes           map[string]bool   `json:"scopes"`
	AccessGroupsRead bool              `json:"access_groups_read"`
	RateTier         string            `json:"rate_tier,omitempty"`
	ProbeErrors      map[string]string `json:"probe_errors,omitempty"`
}

type scopeProbeSpec struct {
	scope  string
	method string
	path   string
	body   []byte
}

var binScopeProbes = []scopeProbeSpec{
	{
		scope:  ScopeAdminUsers,
		method: http.MethodGet,
		path:   "/api/v2/admin/users/policy-defaults",
	},
	{
		scope:  ScopeAdminUsersProfiles,
		method: http.MethodGet,
		path:   "/api/v2/admin/users/0/profiles/0/allowed-titles",
	},
	{
		scope:  ScopeAdminUsersCollections,
		method: http.MethodGet,
		path:   "/api/v2/admin/users/0/profiles/0/collections",
	},
	{
		scope:  ScopeAdminUsersSections,
		method: http.MethodGet,
		path:   "/api/v2/admin/users/0/profiles/0/sections",
	},
	{
		scope:  ScopeAdminUsersCatalogRead,
		method: http.MethodGet,
		path:   "/api/v2/admin/users/0/profiles/0/libraries",
	},
	{
		scope:  ScopeAdminAccessGroupsSubgroups,
		method: http.MethodPut,
		path:   "/api/v2/admin/access-groups/0",
		body:   []byte(`{}`),
	},
	{
		scope:  ScopeAdminAccessGroupsRead,
		method: http.MethodGet,
		path:   "/api/v2/admin/access-groups",
	},
	{
		scope:  ScopeAdminInvitations,
		method: http.MethodGet,
		path:   "/api/v2/admin/invitations/capabilities",
	},
	{
		scope:  ScopeAdminRequestsModerate,
		method: http.MethodGet,
		path:   "/api/v2/admin/requests/media-detail/movie/0",
	},
	{
		scope:  ScopeAdminMonitorRead,
		method: http.MethodGet,
		path:   "/api/v2/admin/playback-history/capabilities",
	},
	{
		scope:  ScopeAdminSessionsSummaryRead,
		method: http.MethodGet,
		path:   "/api/v2/admin/sessions/summary",
	},
	{
		scope:  ScopeAdminSessionsControl,
		method: http.MethodPost,
		path:   "/api/v2/admin/sessions/00000000-0000-0000-0000-000000000000/message",
		body:   []byte(`{}`),
	},
}

func extractRateTier(h http.Header) string {
	for _, key := range []string{"X-Silo-Rate-Tier", "X-Rate-Tier", "X-RateLimit-Tier"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			return v
		}
	}
	return ""
}

func (c *Client) rawProbe(ctx context.Context, method, path string, body []byte) (status int, rawBody []byte, headers http.Header, err error) {
	if !c.Configured() {
		return 0, nil, nil, fmt.Errorf("silo-bins plugin is not configured (missing silo_base_url or api_key)")
	}
	credential, err := c.credential(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, credential.BaseURL+path, bodyReader)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+credential.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return resp.StatusCode, nil, resp.Header, readErr
	}
	return resp.StatusCode, raw, resp.Header, nil
}

func (c *Client) tryIntrospectScopes(ctx context.Context) (ScopeProbeResult, bool, error) {
	status, raw, headers, err := c.rawProbe(ctx, http.MethodGet, "/api/v2/admin/api-keys/current", nil)
	if err != nil {
		// Fall through to endpoint probing; if network is down, probes will report it cleanly.
		return ScopeProbeResult{}, false, nil
	}
	if status == http.StatusUnauthorized {
		return ScopeProbeResult{}, false, &APIError{
			Status: http.StatusUnauthorized,
			Title:  "Unauthorized",
			Detail: "Silo API key is invalid or expired.",
		}
	}
	if status != http.StatusOK || len(raw) == 0 {
		return ScopeProbeResult{}, false, nil
	}

	var payload struct {
		Scopes   []string `json:"scopes"`
		RateTier string   `json:"rate_tier"`
		APIKey   *struct {
			Scopes   []string `json:"scopes"`
			RateTier string   `json:"rate_tier"`
		} `json:"api_key"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ScopeProbeResult{}, false, nil
	}

	var grantedList []string
	hasScopesField := false
	if payload.Scopes != nil {
		grantedList = payload.Scopes
		hasScopesField = true
	} else if payload.APIKey != nil && payload.APIKey.Scopes != nil {
		grantedList = payload.APIKey.Scopes
		hasScopesField = true
	}
	if !hasScopesField {
		return ScopeProbeResult{}, false, nil
	}

	grantedSet := make(map[string]bool, len(grantedList))
	wildcard := false
	for _, rawScope := range grantedList {
		sc := strings.TrimSpace(rawScope)
		if sc == "" {
			continue
		}
		if sc == "*" || sc == "admin:*" {
			wildcard = true
		}
		grantedSet[sc] = true
	}

	scopes := make(map[string]bool, len(AllBinScopeKeys))
	for _, key := range AllBinScopeKeys {
		scopes[key] = wildcard || grantedSet[key]
	}

	rateTier := strings.TrimSpace(payload.RateTier)
	if rateTier == "" && payload.APIKey != nil {
		rateTier = strings.TrimSpace(payload.APIKey.RateTier)
	}
	if rateTier == "" {
		rateTier = extractRateTier(headers)
	}

	return ScopeProbeResult{
		Source:           "introspection",
		CheckedAt:        time.Now().UTC(),
		Scopes:           scopes,
		AccessGroupsRead: wildcard || grantedSet[ScopeAdminAccessGroupsRead] || scopes[ScopeAdminAccessGroupsSubgroups],
		RateTier:         rateTier,
	}, true, nil
}

// ProbeGrantedScopes detects which least-privilege Silo API key scopes are
// granted to the configured API key. It attempts optional native introspection
// first (GET /api/v2/admin/api-keys/current) and otherwise executes a bounded
// concurrent probe batch against scope-exclusive endpoints.
//
// Because Silo Core's RequireAuth middleware enforces API key scope allowlists
// before routing, 403 Forbidden definitively indicates a missing scope while
// 2xx or validation/not-found 4xx (400, 404, 405, 422, 428) indicates the scope
// passed authentication and is granted. 401 returns an *APIError.
func (c *Client) ProbeGrantedScopes(ctx context.Context) (ScopeProbeResult, error) {
	if !c.Configured() {
		return ScopeProbeResult{}, fmt.Errorf("silo-bins plugin is not configured (missing silo_base_url or api_key)")
	}

	if granted, managed, err := c.HostGrantedScopes(ctx); err != nil {
		return ScopeProbeResult{}, err
	} else if managed {
		return granted, nil
	}
	if introspected, ok, err := c.tryIntrospectScopes(ctx); err != nil {
		return ScopeProbeResult{}, err
	} else if ok {
		return introspected, nil
	}

	const maxConcurrentProbes = 6
	sem := make(chan struct{}, maxConcurrentProbes)

	var (
		mu               sync.Mutex
		wg               sync.WaitGroup
		scopes           = make(map[string]bool, len(AllBinScopeKeys))
		probeErrors      = make(map[string]string)
		accessGroupsRead bool
		rateTier         string
		unauthErr        *APIError
	)

	for _, spec := range binScopeProbes {
		spec := spec
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				probeErrors[spec.scope] = ctx.Err().Error()
				mu.Unlock()
				return
			}

			status, _, headers, err := c.rawProbe(ctx, spec.method, spec.path, spec.body)

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				probeErrors[spec.scope] = err.Error()
				return
			}
			if rateTier == "" {
				rateTier = extractRateTier(headers)
			}

			switch {
			case status == http.StatusUnauthorized:
				if unauthErr == nil {
					unauthErr = &APIError{
						Status: http.StatusUnauthorized,
						Title:  "Unauthorized",
						Detail: "Silo API key is invalid or expired.",
					}
				}
			case status == http.StatusForbidden:
				scopes[spec.scope] = false
			case (status >= 200 && status < 300) ||
				status == http.StatusBadRequest ||
				status == http.StatusNotFound ||
				status == http.StatusMethodNotAllowed ||
				status == http.StatusConflict ||
				status == http.StatusPreconditionFailed ||
				status == http.StatusUnprocessableEntity ||
				status == http.StatusPreconditionRequired:
				scopes[spec.scope] = true
				if spec.scope == ScopeAdminAccessGroupsRead {
					accessGroupsRead = true
				}
			default:
				probeErrors[spec.scope] = fmt.Sprintf("HTTP %d from %s %s", status, spec.method, spec.path)
			}
		}()
	}
	wg.Wait()

	if unauthErr != nil {
		return ScopeProbeResult{}, unauthErr
	}

	if scopes[ScopeAdminAccessGroupsSubgroups] {
		accessGroupsRead = true
	}
	// If admin:monitor:read is granted and admin:sessions:summary:read had a
	// non-403 error or wasn't independently detected, note that in Silo Core
	// admin:monitor:read also allows /api/v2/admin/sessions/summary.
	if len(probeErrors) == 0 {
		probeErrors = nil
	}

	return ScopeProbeResult{
		Source:           "endpoint_probe",
		CheckedAt:        time.Now().UTC(),
		Scopes:           scopes,
		AccessGroupsRead: accessGroupsRead,
		RateTier:         rateTier,
		ProbeErrors:      probeErrors,
	}, nil
}

// HostGrantedScopes resolves the current authoritative grant without endpoint
// probes. Older hosts using explicit legacy credentials return managed=false.
func (c *Client) HostGrantedScopes(ctx context.Context) (ScopeProbeResult, bool, error) {
	if c.credentials == nil {
		return ScopeProbeResult{}, false, nil
	}
	credential, err := c.credential(ctx)
	if err != nil {
		return ScopeProbeResult{}, true, err
	}
	if !credential.HostManaged {
		return ScopeProbeResult{}, false, nil
	}
	scopes := make(map[string]bool, len(AllBinScopeKeys))
	for _, scope := range AllBinScopeKeys {
		scopes[scope] = false
	}
	for _, scope := range credential.Scopes {
		scopes[scope] = true
	}
	return ScopeProbeResult{Scopes: scopes, AccessGroupsRead: scopes[ScopeAdminAccessGroupsRead] || scopes[ScopeAdminAccessGroupsSubgroups], Source: "host_grants", CheckedAt: time.Now().UTC()}, true, nil
}
