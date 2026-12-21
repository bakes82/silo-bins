package service

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const (
	serverCapabilitiesTTL              = 5 * time.Minute
	serverCapabilitiesDegradedRetryTTL = 30 * time.Second
	configureProbeTimeout              = 3 * time.Second
)

// ScopeStatusItem describes a single Silo API key scope for the Owner Setup
// scope checklist and diagnostics.
type ScopeStatusItem struct {
	Scope            string   `json:"scope"`
	Required         bool     `json:"required"`
	Granted          bool     `json:"granted"`
	ExplicitGranted  *bool    `json:"explicit_granted,omitempty"`
	EffectiveVia     []string `json:"effective_via,omitempty"`
	Summary          string   `json:"summary"`
	AffectedFeatures []string `json:"affected_features"`
	Note             string   `json:"note,omitempty"`
}

// ServerCapabilities reports the detected Silo API key scopes and derived
// feature availability for dynamic UI/navigation and backend enforcement.
type ServerCapabilities struct {
	Checked          bool              `json:"checked"`
	CheckedAt        *time.Time        `json:"checked_at,omitempty"`
	Source           string            `json:"source,omitempty"`
	RateTier         string            `json:"rate_tier,omitempty"`
	Scopes           map[string]bool   `json:"scopes,omitempty"`
	ProbeErrors      map[string]string `json:"probe_errors,omitempty"`
	AccessGroupsRead bool              `json:"access_groups_read"`

	// Derived feature flags
	Users            bool `json:"users"`
	Profiles         bool `json:"profiles"`
	Collections      bool `json:"collections"`
	HomeSections     bool `json:"home_sections"`
	CatalogRead      bool `json:"catalog_read"`
	Subgroups        bool `json:"subgroups"`
	Invitations      bool `json:"invitations"`
	RequestsModerate bool `json:"requests_moderate"`
	MonitorRead      bool `json:"monitor_read"`
	SessionsSummary  bool `json:"sessions_summary"`
	SessionsControl  bool `json:"sessions_control"`
	TimeControls     bool `json:"time_controls"`

	ScopeItems []ScopeStatusItem `json:"scope_items,omitempty"`
}

func cloneServerCapabilities(c ServerCapabilities) ServerCapabilities {
	out := c
	if c.CheckedAt != nil {
		t := *c.CheckedAt
		out.CheckedAt = &t
	}
	if c.Scopes != nil {
		out.Scopes = make(map[string]bool, len(c.Scopes))
		for k, v := range c.Scopes {
			out.Scopes[k] = v
		}
	}
	if c.ProbeErrors != nil {
		out.ProbeErrors = make(map[string]string, len(c.ProbeErrors))
		for k, v := range c.ProbeErrors {
			out.ProbeErrors[k] = v
		}
	}
	if c.ScopeItems != nil {
		out.ScopeItems = make([]ScopeStatusItem, len(c.ScopeItems))
		for i, item := range c.ScopeItems {
			cp := item
			if item.ExplicitGranted != nil {
				value := *item.ExplicitGranted
				cp.ExplicitGranted = &value
			}
			cp.EffectiveVia = append([]string(nil), item.EffectiveVia...)
			if item.AffectedFeatures != nil {
				cp.AffectedFeatures = append([]string(nil), item.AffectedFeatures...)
			}
			out.ScopeItems[i] = cp
		}
	}
	return out
}

func buildScopeStatusItems(caps ServerCapabilities, terms store.TerminologyTerms) []ScopeStatusItem {
	t := terms
	if strings.TrimSpace(t.GroupSingular) == "" {
		t = store.SiloFarmTerms()
	}

	probeNote := func(scope string, extra string) string {
		var parts []string
		if extra != "" {
			parts = append(parts, extra)
		}
		if caps.ProbeErrors != nil {
			if msg := strings.TrimSpace(caps.ProbeErrors[scope]); msg != "" {
				parts = append(parts, "Probe warning: "+msg)
			}
		}
		return strings.Join(parts, " ")
	}

	subgroupNote := ""
	if !caps.Subgroups && caps.AccessGroupsRead {
		subgroupNote = fmt.Sprintf(
			"Read-only access group listing is granted via %s; add %s to create, edit, or delete %s.",
			siloclient.ScopeAdminAccessGroupsRead,
			siloclient.ScopeAdminAccessGroupsSubgroups,
			t.SubgroupPlural,
		)
	} else if !caps.Subgroups && !caps.AccessGroupsRead && caps.Checked {
		subgroupNote = fmt.Sprintf(
			"At least %s is required to map %s to Silo Access Groups.",
			siloclient.ScopeAdminAccessGroupsRead,
			t.GroupPlural,
		)
	}

	sessionsSummaryNote := ""
	if caps.MonitorRead && !caps.Scopes[siloclient.ScopeAdminSessionsSummaryRead] {
		sessionsSummaryNote = fmt.Sprintf("Covered automatically by %s.", siloclient.ScopeAdminMonitorRead)
	} else if !caps.MonitorRead && caps.SessionsSummary {
		sessionsSummaryNote = fmt.Sprintf("Provides lightweight live stream counts when %s is omitted.", siloclient.ScopeAdminMonitorRead)
	}

	items := []ScopeStatusItem{
		{
			Scope:    siloclient.ScopeAdminUsers,
			Required: true,
			Granted:  caps.Users,
			Summary:  fmt.Sprintf("Core %s membership, account policy edits, and %s creation.", t.GroupSingular, t.GuestPass),
			AffectedFeatures: []string{
				fmt.Sprintf("%s Members", t.GroupSingular),
				"Account Policy Overrides",
				t.GuestPass,
				"Member Lifecycle",
			},
			Note: probeNote(siloclient.ScopeAdminUsers, ""),
		},
		{
			Scope:            siloclient.ScopeAdminAccessGroupsRead,
			Required:         true,
			Granted:          caps.AccessGroupsRead,
			Summary:          fmt.Sprintf("Read Access Groups to map and authorize %s membership.", t.GroupSingular),
			AffectedFeatures: []string{fmt.Sprintf("%s Setup", t.GroupSingular), "Membership"},
			Note:             probeNote(siloclient.ScopeAdminAccessGroupsRead, ""),
		},
		{
			Scope:    siloclient.ScopeAdminAccessGroupsSubgroups,
			Required: false,
			Granted:  caps.Subgroups,
			Summary:  fmt.Sprintf("Create, edit, and remove nested %s under each %s.", t.SubgroupPlural, t.GroupSingular),
			AffectedFeatures: []string{
				t.SubgroupPlural,
				fmt.Sprintf("%s Policy Ceilings", t.SubgroupSingular),
			},
			Note: probeNote(siloclient.ScopeAdminAccessGroupsSubgroups, subgroupNote),
		},
		{
			Scope:    siloclient.ScopeAdminUsersProfiles,
			Required: false,
			Granted:  caps.Profiles,
			Summary:  fmt.Sprintf("Manage shared member profiles, profile PINs, and title-level %s.", t.PassPlural),
			AffectedFeatures: []string{
				"Shared Profiles & PINs",
				fmt.Sprintf("Title %s", t.PassPlural),
				t.GroupWatchPass,
			},
			Note: probeNote(siloclient.ScopeAdminUsersProfiles, ""),
		},
		{
			Scope:    siloclient.ScopeAdminUsersCollections,
			Required: false,
			Granted:  caps.Collections,
			Summary:  fmt.Sprintf("Share and synchronize %s across %s members.", t.CollectionPlural, t.GroupSingular),
			AffectedFeatures: []string{
				t.CollectionPlural,
				"Mirror Synchronization",
			},
			Note: probeNote(siloclient.ScopeAdminUsersCollections, ""),
		},
		{
			Scope:    siloclient.ScopeAdminUsersSections,
			Required: false,
			Granted:  caps.HomeSections,
			Summary:  fmt.Sprintf("Configure default, scoped, and scheduled Home Screen layouts for %s members.", t.GroupSingular),
			AffectedFeatures: []string{
				"Home Screen Layouts",
				"Scheduled Layouts",
				"Pin on Home Screen",
			},
			Note: probeNote(siloclient.ScopeAdminUsersSections, ""),
		},
		{
			Scope:    siloclient.ScopeAdminUsersCatalogRead,
			Required: false,
			Granted:  caps.CatalogRead,
			Summary:  fmt.Sprintf("Search allowed catalog titles for %s, %s, and %s.", t.NewArrivals, t.PassPlural, t.GroupWatchPass),
			AffectedFeatures: []string{
				t.NewArrivals,
				fmt.Sprintf("Title %s", t.PassPlural),
				t.GroupWatchPass,
				"Filtered Shelf Preview",
			},
			Note: probeNote(siloclient.ScopeAdminUsersCatalogRead, ""),
		},
		{
			Scope:    siloclient.ScopeAdminInvitations,
			Required: false,
			Granted:  caps.Invitations,
			Summary:  fmt.Sprintf("Send invitations, manage invite codes, and onboard %s accounts.", t.HelperRole),
			AffectedFeatures: []string{
				"Invites & Setup",
				"Invite Codes",
				fmt.Sprintf("Invite %s", t.HelperRole),
			},
			Note: probeNote(siloclient.ScopeAdminInvitations, ""),
		},
		{
			Scope:    siloclient.ScopeAdminRequestsModerate,
			Required: false,
			Granted:  caps.RequestsModerate,
			Summary:  "Approve or decline Silo media requests, run auto-moderation rules, and view Demand Radar.",
			AffectedFeatures: []string{
				"Media Requests",
				"Request Auto-Rules",
				"Demand Radar",
			},
			Note: probeNote(siloclient.ScopeAdminRequestsModerate, ""),
		},
		{
			Scope:    siloclient.ScopeAdminMonitorRead,
			Required: false,
			Granted:  caps.MonitorRead,
			Summary:  fmt.Sprintf("Read playback history and full session telemetry for %s, device history, and %s rollovers.", t.Insights, t.TimeBank),
			AffectedFeatures: []string{
				t.Insights,
				"Live Telemetry & Transcodes",
				"Device History",
				fmt.Sprintf("%s Rollovers", t.TimeBank),
			},
			Note: probeNote(siloclient.ScopeAdminMonitorRead, ""),
		},
		{
			Scope:    siloclient.ScopeAdminSessionsSummaryRead,
			Required: false,
			Granted:  caps.SessionsSummary,
			Summary:  fmt.Sprintf("Read lightweight active session summaries for %s usage and active stream pills.", t.Capacity),
			AffectedFeatures: []string{
				"Live Watching Pills",
				fmt.Sprintf("%s Usage", t.Capacity),
			},
			Note: probeNote(siloclient.ScopeAdminSessionsSummaryRead, sessionsSummaryNote),
		},
		{
			Scope:    siloclient.ScopeAdminSessionsControl,
			Required: false,
			Granted:  caps.SessionsControl,
			Summary:  fmt.Sprintf("Stop or message live streams, send %s notices, and enforce %s.", t.Broadcast, t.Schedules),
			AffectedFeatures: []string{
				t.Schedules,
				t.Broadcast,
				"Stop / Pause / Message Streams",
			},
			Note: probeNote(siloclient.ScopeAdminSessionsControl, "Gate Hours also requires admin:sessions:summary:read or admin:monitor:read to find sessions to enforce."),
		},
	}
	for i := range items {
		item := &items[i]
		if caps.Source == "host_grants" || caps.Source == "host_denied" || caps.Source == "introspection" {
			explicit := caps.Scopes[item.Scope]
			item.ExplicitGranted = &explicit
		}
		if item.Scope == siloclient.ScopeAdminSessionsSummaryRead && caps.MonitorRead {
			item.EffectiveVia = []string{siloclient.ScopeAdminMonitorRead}
		}
		if item.Scope == siloclient.ScopeAdminAccessGroupsRead && caps.Subgroups {
			item.EffectiveVia = []string{siloclient.ScopeAdminAccessGroupsSubgroups}
		}
	}
	return items
}

func buildServerCapabilities(
	res siloclient.ScopeProbeResult,
	prev *ServerCapabilities,
	terms store.TerminologyTerms,
) ServerCapabilities {
	scopes := make(map[string]bool, len(siloclient.AllBinScopeKeys))
	for _, key := range siloclient.AllBinScopeKeys {
		if val, ok := res.Scopes[key]; ok {
			scopes[key] = val
			continue
		}
		// Transient probe error for this scope: preserve previous cached value if available,
		// otherwise default conservatively to false (with ProbeErrors noting the warning).
		if prev != nil && prev.Checked && prev.Scopes != nil {
			if prevVal, ok := prev.Scopes[key]; ok {
				scopes[key] = prevVal
				continue
			}
		}
		scopes[key] = false
	}

	accessGroupsRead := res.AccessGroupsRead || scopes[siloclient.ScopeAdminAccessGroupsRead] || scopes[siloclient.ScopeAdminAccessGroupsSubgroups]
	if !accessGroupsRead && res.ProbeErrors != nil && res.ProbeErrors[siloclient.ScopeAdminAccessGroupsRead] != "" {
		if prev != nil && prev.Checked {
			accessGroupsRead = prev.AccessGroupsRead
		}
	}

	checkedAt := res.CheckedAt.UTC()
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}

	var probeErrors map[string]string
	if len(res.ProbeErrors) > 0 {
		probeErrors = make(map[string]string, len(res.ProbeErrors))
		for k, v := range res.ProbeErrors {
			probeErrors[k] = v
		}
	}

	caps := ServerCapabilities{
		Checked:          true,
		CheckedAt:        &checkedAt,
		Source:           res.Source,
		RateTier:         res.RateTier,
		Scopes:           scopes,
		ProbeErrors:      probeErrors,
		AccessGroupsRead: accessGroupsRead,
		Users:            scopes[siloclient.ScopeAdminUsers],
		Profiles:         scopes[siloclient.ScopeAdminUsersProfiles],
		Collections:      scopes[siloclient.ScopeAdminUsersCollections],
		HomeSections:     scopes[siloclient.ScopeAdminUsersSections],
		CatalogRead:      scopes[siloclient.ScopeAdminUsersCatalogRead],
		Subgroups:        scopes[siloclient.ScopeAdminAccessGroupsSubgroups],
		Invitations:      scopes[siloclient.ScopeAdminInvitations],
		RequestsModerate: scopes[siloclient.ScopeAdminRequestsModerate],
		MonitorRead:      scopes[siloclient.ScopeAdminMonitorRead],
		SessionsSummary:  scopes[siloclient.ScopeAdminMonitorRead] || scopes[siloclient.ScopeAdminSessionsSummaryRead],
		SessionsControl:  scopes[siloclient.ScopeAdminSessionsControl],
		TimeControls:     scopes[siloclient.ScopeAdminSessionsControl] && (scopes[siloclient.ScopeAdminMonitorRead] || scopes[siloclient.ScopeAdminSessionsSummaryRead]),
	}
	caps.ScopeItems = buildScopeStatusItems(caps, terms)
	return caps
}

func (s *Service) currentCapabilityKey() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.client == nil || !s.client.Configured() {
		return ""
	}
	return capabilityConfigKey(s.cfg)
}

func (s *Service) resetServerCapabilities() {
	s.capMu.Lock()
	s.capCache = ServerCapabilities{}
	s.capFetchedAt = time.Time{}
	s.capTTL = 0
	s.capCacheKey = ""
	s.capMu.Unlock()
}

func (s *Service) probeServerCapabilitiesBestEffort(ctx context.Context) {
	if !s.Configured() {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, configureProbeTimeout)
	defer cancel()
	_ = s.getServerCapabilities(probeCtx, true)
}

func (s *Service) getServerCapabilities(ctx context.Context, forceRefresh bool) ServerCapabilities {
	s.mu.RLock()
	cl := s.client
	s.mu.RUnlock()
	if cl == nil || !cl.Configured() {
		return ServerCapabilities{}
	}
	cacheKey := s.currentCapabilityKey()
	terms := s.currentTerms()
	// Managed grants can change independently of configuration. Resolve them on
	// every capability decision; only legacy endpoint probes use the TTL cache.
	if res, managed, err := cl.HostGrantedScopes(ctx); managed {
		caps := buildServerCapabilities(res, nil, terms)
		if err != nil {
			caps.Source = "host_unavailable"
			if siloclient.IsStatus(err, http.StatusUnauthorized) || siloclient.IsStatus(err, http.StatusForbidden) {
				caps.Source = "host_denied"
			}
			caps.ProbeErrors = map[string]string{"auth": err.Error()}
			caps.ScopeItems = buildScopeStatusItems(caps, terms)
		}
		s.capMu.Lock()
		changed := !maps.Equal(s.capCache.Scopes, caps.Scopes) || s.capCache.Source != caps.Source
		s.capCache = cloneServerCapabilities(caps)
		s.capFetchedAt = time.Now()
		s.capCacheKey = cacheKey
		s.capMu.Unlock()
		if changed {
			s.invalidateReadCache()
		}
		return caps
	}

	if !forceRefresh {
		s.capMu.RLock()
		if s.capCache.Checked && s.capCacheKey == cacheKey && !s.capFetchedAt.IsZero() {
			ttl := s.capTTL
			if ttl <= 0 {
				ttl = serverCapabilitiesTTL
			}
			if time.Since(s.capFetchedAt) < ttl {
				cached := cloneServerCapabilities(s.capCache)
				s.capMu.RUnlock()
				cached.ScopeItems = buildScopeStatusItems(cached, terms)
				return cached
			}
		}
		s.capMu.RUnlock()
	}

	s.capProbeMu.Lock()
	defer s.capProbeMu.Unlock()

	// Re-check cache after acquiring single-flight lock (unless forcing refresh).
	s.capMu.RLock()
	var prevPtr *ServerCapabilities
	if s.capCache.Checked && s.capCacheKey == cacheKey {
		prevCopy := cloneServerCapabilities(s.capCache)
		prevPtr = &prevCopy
		ttl := s.capTTL
		if ttl <= 0 {
			ttl = serverCapabilitiesTTL
		}
		if !forceRefresh && !s.capFetchedAt.IsZero() && time.Since(s.capFetchedAt) < ttl {
			s.capMu.RUnlock()
			prevCopy.ScopeItems = buildScopeStatusItems(prevCopy, terms)
			return prevCopy
		}
	}
	s.capMu.RUnlock()

	// Re-read client in case Configure ran while waiting.
	s.mu.RLock()
	cl = s.client
	s.mu.RUnlock()
	if cl == nil || !cl.Configured() {
		return ServerCapabilities{}
	}
	cacheKey = s.currentCapabilityKey()

	res, err := cl.ProbeGrantedScopes(ctx)
	if err != nil {
		if siloclient.IsStatus(err, http.StatusUnauthorized) {
			now := time.Now().UTC()
			scopes := make(map[string]bool, len(siloclient.AllBinScopeKeys))
			for _, k := range siloclient.AllBinScopeKeys {
				scopes[k] = false
			}
			caps := ServerCapabilities{
				Checked:     true,
				CheckedAt:   &now,
				Source:      "unauthorized",
				Scopes:      scopes,
				ProbeErrors: map[string]string{"auth": err.Error()},
			}
			caps.ScopeItems = buildScopeStatusItems(caps, terms)
			s.capMu.Lock()
			s.capCache = cloneServerCapabilities(caps)
			s.capFetchedAt = time.Now()
			s.capTTL = serverCapabilitiesDegradedRetryTTL
			s.capCacheKey = cacheKey
			s.capMu.Unlock()
			return caps
		}
		// Non-401 error (e.g. context cancelled / transport error): keep previous cached value if any.
		if prevPtr != nil {
			out := cloneServerCapabilities(*prevPtr)
			if out.ProbeErrors == nil {
				out.ProbeErrors = map[string]string{}
			}
			out.ProbeErrors["probe"] = err.Error()
			out.ScopeItems = buildScopeStatusItems(out, terms)
			return out
		}
		return ServerCapabilities{
			Checked:     false,
			ProbeErrors: map[string]string{"probe": err.Error()},
		}
	}

	// If every single probe suffered a network/5xx error (zero definitive HTTP
	// responses), do NOT mark Checked=true with everything false. Preserve the
	// previous cached state if available; otherwise leave Checked=false so the
	// next request probes cleanly once Silo is reachable.
	if len(res.Scopes) == 0 && !res.AccessGroupsRead && len(res.ProbeErrors) > 0 {
		if prevPtr != nil {
			out := cloneServerCapabilities(*prevPtr)
			out.ProbeErrors = make(map[string]string, len(res.ProbeErrors))
			for k, v := range res.ProbeErrors {
				out.ProbeErrors[k] = v
			}
			out.ScopeItems = buildScopeStatusItems(out, terms)
			s.capMu.Lock()
			s.capCache = cloneServerCapabilities(out)
			s.capFetchedAt = time.Now()
			s.capTTL = serverCapabilitiesDegradedRetryTTL
			s.capCacheKey = cacheKey
			s.capMu.Unlock()
			return out
		}
		return ServerCapabilities{
			Checked:     false,
			Source:      res.Source,
			ProbeErrors: res.ProbeErrors,
		}
	}

	caps := buildServerCapabilities(res, prevPtr, terms)
	ttl := serverCapabilitiesTTL
	if len(caps.ProbeErrors) > 0 {
		ttl = serverCapabilitiesDegradedRetryTTL
		log.Printf("silo-bins: WARNING: scope probe completed with transient errors: %v", caps.ProbeErrors)
	}

	s.capMu.Lock()
	s.capCache = cloneServerCapabilities(caps)
	s.capFetchedAt = time.Now()
	s.capTTL = ttl
	s.capCacheKey = cacheKey
	s.capMu.Unlock()

	return caps
}

func (s *Service) ensureServerCapabilities(ctx context.Context) ServerCapabilities {
	return s.getServerCapabilities(ctx, false)
}

// isScopeConfirmedMissing returns true ONLY when the capability probe
// completed and definitively confirmed that scopeKey is not granted (i.e. not
// merely obscured by a transient 5xx or network error).
func isScopeConfirmedMissing(caps ServerCapabilities, scopeKey string) bool {
	if !caps.Checked {
		return false
	}
	if caps.Source == "unauthorized" {
		return true
	}
	if caps.Scopes == nil {
		return false
	}
	granted, known := caps.Scopes[scopeKey]
	if !known || granted {
		return false
	}
	if caps.ProbeErrors != nil && strings.TrimSpace(caps.ProbeErrors[scopeKey]) != "" {
		return false
	}
	return true
}

// requireScope checks cached Silo API key capabilities (probing lazily if
// unchecked) and returns a clear 403 Forbidden service.Error naming the missing
// scope whenever that scope is confirmed absent.
func (s *Service) requireScope(ctx context.Context, scopeKey, featureLabel string) error {
	if !s.Configured() {
		return nil
	}
	caps := s.ensureServerCapabilities(ctx)
	if !caps.Checked {
		return nil
	}
	if caps.Source == "unauthorized" {
		return &Error{
			Status:  http.StatusUnauthorized,
			Message: "Silo API access is not authorized. Review the plugin permissions.",
		}
	}
	if caps.Source == "host_unavailable" {
		return &Error{Status: http.StatusServiceUnavailable, Message: "Current plugin permissions could not be verified. Try again when Silo is reachable."}
	}
	if caps.Source == "host_denied" {
		return errForbidden("Silo API access has not been granted to Bins. Review the plugin permissions.")
	}
	if isScopeConfirmedMissing(caps, scopeKey) {
		label := strings.TrimSpace(featureLabel)
		if label == "" {
			label = "This feature"
		}
		return errForbidden(fmt.Sprintf("%s requires permission %q, which has not been granted to Bins.", label, scopeKey))
	}
	return nil
}

// hasScope reports whether scopeKey is available for conditional reads and
// background jobs. Returns false only when the scope is confirmed missing so
// transient connectivity blips never silently disable features.
func (s *Service) hasScope(ctx context.Context, scopeKey string) bool {
	if !s.Configured() {
		return false
	}
	cacheKey := s.currentCapabilityKey()
	if ctx == nil || ctx.Err() != nil {
		// Never block or treat a cancelled/expired context as a missing scope;
		// fall back to last known cached value if available.
		s.capMu.RLock()
		defer s.capMu.RUnlock()
		if s.capCache.Checked && s.capCacheKey == cacheKey {
			return !isScopeConfirmedMissing(s.capCache, scopeKey)
		}
		return true
	}

	caps := s.ensureServerCapabilities(ctx)
	return !isScopeConfirmedMissing(caps, scopeKey)
}

func (s *Service) hasSessionsSummaryScope(ctx context.Context) bool {
	return s.hasScope(ctx, siloclient.ScopeAdminMonitorRead) || s.hasScope(ctx, siloclient.ScopeAdminSessionsSummaryRead)
}

func (s *Service) listSessionsByScope(ctx context.Context, cl *siloclient.Client) ([]siloclient.PlaybackSession, bool, error) {
	if s.hasScope(ctx, siloclient.ScopeAdminMonitorRead) {
		return cl.ListSessions(ctx)
	}
	if s.hasScope(ctx, siloclient.ScopeAdminSessionsSummaryRead) {
		sessions, err := cl.ListSessionsSummary(ctx)
		return sessions, false, err
	}
	return nil, false, errForbidden("Session telemetry requires admin:monitor:read or admin:sessions:summary:read.")
}

// GetOwnerServerCapabilities returns the cached (or lazily probed) Silo API key
// capabilities for Server Administrators (GET /api/owner/scopes).
func (s *Service) GetOwnerServerCapabilities(ctx context.Context, viewer Viewer) (ServerCapabilities, error) {
	if !viewer.Admin {
		return ServerCapabilities{}, errForbidden("Only server administrators can inspect Silo permissions.")
	}
	if !s.Configured() {
		return ServerCapabilities{}, nil
	}
	return s.ensureServerCapabilities(ctx), nil
}

// RefreshServerCapabilities forces an immediate fresh Silo API key scope probe
// without restarting the plugin (POST /api/owner/scopes/refresh).
func (s *Service) RefreshServerCapabilities(ctx context.Context, viewer Viewer) (ServerCapabilities, error) {
	if !viewer.Admin {
		return ServerCapabilities{}, errForbidden("Only server administrators can refresh Silo permissions.")
	}
	if !s.Configured() {
		return ServerCapabilities{}, errBadRequest("Bins is not configured yet.")
	}
	caps := s.getServerCapabilities(ctx, true)
	s.invalidateReadCache()
	return caps, nil
}

// CheckConfiguration verifies connectivity and probes Silo API key scopes,
// warming the cached capabilities when the tested configuration matches the
// active plugin configuration.
func (s *Service) CheckConfiguration(ctx context.Context, cfg Config) (bool, string) {
	ok, msg, probeRes, probeOK := testConfigurationWithProbe(ctx, cfg)
	if ok && probeOK && s != nil {
		testedKey := capabilityConfigKey(cfg)
		if testedKey != "" && testedKey == s.currentCapabilityKey() {
			caps := buildServerCapabilities(probeRes, nil, s.currentTerms())
			ttl := serverCapabilitiesTTL
			if len(caps.ProbeErrors) > 0 {
				ttl = serverCapabilitiesDegradedRetryTTL
			}
			s.capMu.Lock()
			s.capCache = cloneServerCapabilities(caps)
			s.capFetchedAt = time.Now()
			s.capTTL = ttl
			s.capCacheKey = testedKey
			s.capMu.Unlock()
		}
	}
	return ok, msg
}

func summarizeOptionalScopeProbe(res siloclient.ScopeProbeResult) string {
	optionalScopes := []string{
		siloclient.ScopeAdminAccessGroupsSubgroups,
		siloclient.ScopeAdminUsersProfiles,
		siloclient.ScopeAdminUsersCollections,
		siloclient.ScopeAdminUsersSections,
		siloclient.ScopeAdminUsersCatalogRead,
		siloclient.ScopeAdminInvitations,
		siloclient.ScopeAdminRequestsModerate,
		siloclient.ScopeAdminMonitorRead,
		siloclient.ScopeAdminSessionsSummaryRead,
		siloclient.ScopeAdminSessionsControl,
	}
	granted := 0
	var missing []string
	var errored []string
	for _, sc := range optionalScopes {
		// admin:monitor:read implies sessions summary access in Silo Core.
		if sc == siloclient.ScopeAdminSessionsSummaryRead && res.Scopes[siloclient.ScopeAdminMonitorRead] {
			granted++
			continue
		}
		if res.Scopes[sc] {
			granted++
			continue
		}
		if res.ProbeErrors != nil && res.ProbeErrors[sc] != "" {
			errored = append(errored, sc)
		} else {
			missing = append(missing, sc)
		}
	}
	sort.Strings(missing)
	sort.Strings(errored)
	total := len(optionalScopes)
	if len(missing) == 0 && len(errored) == 0 {
		return fmt.Sprintf("all %d optional scopes granted", total)
	}
	parts := []string{fmt.Sprintf("%d/%d optional scopes granted", granted, total)}
	if len(missing) > 0 {
		parts = append(parts, "missing: "+strings.Join(missing, ", "))
	}
	if len(errored) > 0 {
		parts = append(parts, "probe warnings: "+strings.Join(errored, ", "))
	}
	return strings.Join(parts, "; ")
}

func capabilityConfigKey(cfg Config) string {
	if cfg.CredentialProvider != nil {
		return "host-managed"
	}
	return strings.TrimRight(strings.TrimSpace(cfg.SiloBaseURL), "/") + "\x00" + strings.TrimSpace(cfg.APIKey)
}

func testConfigurationWithProbe(ctx context.Context, cfg Config) (bool, string, siloclient.ScopeProbeResult, bool) {
	if cfg.CredentialProvider == nil && strings.TrimSpace(cfg.SiloBaseURL) == "" {
		return false, "Silo Server Base URL is required.", siloclient.ScopeProbeResult{}, false
	}
	if cfg.CredentialProvider == nil && strings.TrimSpace(cfg.APIKey) == "" {
		return false, "Scoped API Key is required.", siloclient.ScopeProbeResult{}, false
	}
	cl := siloclient.New(cfg.SiloBaseURL, cfg.APIKey)
	if cfg.CredentialProvider != nil {
		cl = siloclient.NewWithCredentials(cfg.CredentialProvider)
	}
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return false, fmt.Sprintf("Failed to read access groups (%v). Ensure Bins has permission admin:access-groups:subgroups (or admin:access-groups:read).", err), siloclient.ScopeProbeResult{}, false
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return false, fmt.Sprintf("Failed to read accounts (%v). Ensure Bins has permission admin:users.", err), siloclient.ScopeProbeResult{}, false
	}
	probeRes, probeErr := cl.ProbeGrantedScopes(ctx)
	if probeErr != nil {
		if siloclient.IsStatus(probeErr, http.StatusUnauthorized) {
			return false, "Silo API access is not authorized (401 Unauthorized). Review the plugin permissions.", siloclient.ScopeProbeResult{}, false
		}
		return true, fmt.Sprintf("Connected to Silo (%d access groups, %d accounts visible; scope probe warning: %v).", len(groups), len(users), probeErr), siloclient.ScopeProbeResult{}, false
	}
	scopeSummary := summarizeOptionalScopeProbe(probeRes)
	return true, fmt.Sprintf("Connected to Silo (%d access groups, %d accounts visible; %s).", len(groups), len(users), scopeSummary), probeRes, true
}

// A missing visibility grant prevents enforcement even when stopping sessions is allowed.
func timeControlMissingPermissions(caps ServerCapabilities) []string {
	missing := []string{}
	if !caps.Checked {
		return missing
	}
	if !caps.SessionsControl {
		missing = append(missing, siloclient.ScopeAdminSessionsControl)
	}
	if !caps.SessionsSummary {
		missing = append(missing, siloclient.ScopeAdminSessionsSummaryRead, siloclient.ScopeAdminMonitorRead)
	}
	return missing
}

func (s *Service) requireTimeControlScopes(ctx context.Context, feature string) error {
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, feature); err != nil {
		return err
	}
	if !s.hasSessionsSummaryScope(ctx) {
		return errForbidden(feature + " requires admin:sessions:summary:read or admin:monitor:read to find sessions to enforce.")
	}
	return nil
}
