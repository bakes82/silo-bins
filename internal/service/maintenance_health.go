package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-18: Household Service Health & Scheduled Maintenance Notices ---

const (
	PluginVersion          = "0.1.0"
	watchdogStaleThreshold = 3 * time.Minute

	HealthStatusHealthy      = "healthy"
	HealthStatusDegraded     = "degraded"
	HealthStatusStale        = "stale"
	HealthStatusIdle         = "idle"
	HealthStatusUnconfigured = "unconfigured"
)

type WatchdogHealth struct {
	EnforcementSuspended bool     `json:"enforcement_suspended"`
	MissingPermissions   []string `json:"missing_permissions,omitempty"`
	Status               string   `json:"status"` // "healthy" | "stale" | "degraded" | "idle"
	Running              bool     `json:"running"`
	IntervalSeconds      int      `json:"interval_seconds"`
	LastTickAt           string   `json:"last_tick_at,omitempty"`
	AgeSeconds           int64    `json:"age_seconds,omitempty"`
	StaleThresholdSec    int      `json:"stale_threshold_seconds"`
	LastError            string   `json:"last_error,omitempty"`
	LastErrorAt          string   `json:"last_error_at,omitempty"`
}

type ExpiryReconciliationHealth struct {
	Status                string `json:"status"` // "healthy" | "degraded"
	RevertFailedPasses    int    `json:"revert_failed_passes"`
	OverdueApplyingPasses int    `json:"overdue_applying_passes"`
	PendingMirrorCleanups int    `json:"pending_mirror_cleanups"`
	PendingGuests         int    `json:"pending_guests"`
	PendingDetached       int    `json:"pending_detached_lifecycles"`
}

type StorageHealth struct {
	Status string `json:"status"` // "healthy" | "degraded"
	PersistenceHealth
}

type UpstreamSiloHealth struct {
	Status          string `json:"status"` // "healthy" | "degraded" | "unconfigured"
	Configured      bool   `json:"configured"`
	LastSuccessAt   string `json:"last_success_at,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	LastErrorAt     string `json:"last_error_at,omitempty"`
	HistoryDegraded bool   `json:"history_degraded,omitempty"`
}

type PlaybackAdmissionHealth struct {
	Supported bool   `json:"supported"`
	Mode      string `json:"mode"` // "pre_play_hook" | "watchdog_only"
	Note      string `json:"note"`
}

type ServiceHealthSummary struct {
	TitleUnlockRecovery  TitleUnlockRecoverySummary `json:"title_unlock_recovery"`
	OverallStatus        string                     `json:"overall_status"` // "healthy" | "degraded" | "stale"
	ObservedAt           time.Time                  `json:"observed_at"`
	PluginVersion        string                     `json:"plugin_version"`
	Watchdog             WatchdogHealth             `json:"watchdog"`
	ExpiryReconciliation ExpiryReconciliationHealth `json:"expiry_reconciliation"`
	Storage              StorageHealth              `json:"storage"`
	UpstreamSilo         UpstreamSiloHealth         `json:"upstream_silo"`
	PlaybackAdmission    PlaybackAdmissionHealth    `json:"playback_admission"`
	ActiveNoticeCount    int                        `json:"active_notice_count"`
	ScheduledNoticeCount int                        `json:"scheduled_notice_count"`
	OpenSupportReports   int                        `json:"open_support_reports"`
	ServerCapabilities   ServerCapabilities         `json:"server_capabilities"`
}

// PublicMaintenanceNotice is the role-filtered, safe maintenance notice shown to
// households and members. Maintenance notices are strictly informational and
// never stop streams or alter viewing policy.
type PublicMaintenanceNotice struct {
	ID             string    `json:"id"`
	Revision       int64     `json:"revision"`
	Title          string    `json:"title"`
	Message        string    `json:"message"`
	StartsAt       time.Time `json:"starts_at"`
	EndsAt         time.Time `json:"ends_at"`
	Timezone       string    `json:"timezone"`
	WindowLabel    string    `json:"window_label"`
	EffectiveState string    `json:"effective_state"` // "active" | "upcoming"
	Informational  bool      `json:"informational"`
}

// HouseholdServiceStatus is the safe, bounded status snapshot surfaced to
// Bin managers, helpers, and members without technical errors or secrets.
type HouseholdServiceStatus struct {
	OverallStatus    string                    `json:"overall_status"` // "healthy" | "degraded"
	ControlsDegraded bool                      `json:"controls_degraded"`
	DegradedMessage  string                    `json:"degraded_message,omitempty"`
	ObservedAt       time.Time                 `json:"observed_at"`
	Notices          []PublicMaintenanceNotice `json:"notices"`
	AdmissionMode    string                    `json:"admission_mode"` // "pre_play_hook" | "watchdog_only"
}

type MaintenanceNoticeView struct {
	store.MaintenanceNotice
	EffectiveState string `json:"effective_state"` // "scheduled" | "active" | "expired" | "cancelled"
	WindowLabel    string `json:"window_label"`
}

type MaintenanceNoticeInput struct {
	Title          string   `json:"title"`
	Message        string   `json:"message"`
	StartsAt       string   `json:"starts_at"` // RFC3339
	EndsAt         string   `json:"ends_at"`   // RFC3339
	Timezone       string   `json:"timezone"`
	AudienceBinIDs []string `json:"audience_bin_ids,omitempty"`
}

func (s *Service) PlaybackAdmissionSupported() bool {
	s.healthMu.RLock()
	defer s.healthMu.RUnlock()
	return s.playbackAdmissionEnabled
}

// SetPlaybackAdmissionSupported declares whether the host Silo server has
// enabled the pre-play admission hook (#1 / HH-08).
func (s *Service) SetPlaybackAdmissionSupported(supported bool) {
	s.healthMu.Lock()
	s.playbackAdmissionEnabled = supported
	s.healthMu.Unlock()
}

func (s *Service) recordWatchdogTickHealth(now time.Time, err error) {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if err != nil {
		s.watchdogLastErr = err.Error()
		s.watchdogLastErrAt = now.UTC()
		return
	}
	s.watchdogLastTickAt = now.UTC()
	s.watchdogLastErr = ""
	s.watchdogLastErrAt = time.Time{}
}

func (s *Service) recordUpstreamHealth(now time.Time, err error) {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if err != nil {
		s.upstreamLastErr = err.Error()
		s.upstreamLastErrAt = now.UTC()
		return
	}
	s.upstreamLastOKAt = now.UTC()
	s.upstreamLastErr = ""
	s.upstreamLastErrAt = time.Time{}
}

func (s *Service) recordHistoryDegradedHealth(degraded bool) {
	s.healthMu.Lock()
	s.historyDegradedObserved = degraded
	s.healthMu.Unlock()
}

func formatMaintenanceWindowLabel(startsAt, endsAt time.Time, tz string) string {
	loc := loadRuleLocation(tz)
	startLocal := startsAt.In(loc)
	endLocal := endsAt.In(loc)
	sameDay := startLocal.Year() == endLocal.Year() && startLocal.YearDay() == endLocal.YearDay()
	if sameDay {
		return fmt.Sprintf("%s, %s – %s", startLocal.Format("Mon Jan 2"), startLocal.Format("3:04 PM"), endLocal.Format("3:04 PM MST"))
	}
	return fmt.Sprintf("%s – %s", startLocal.Format("Mon Jan 2 3:04 PM"), endLocal.Format("Mon Jan 2 3:04 PM MST"))
}

func computeMaintenanceEffectiveState(n store.MaintenanceNotice, now time.Time) string {
	if strings.EqualFold(strings.TrimSpace(n.Status), store.MaintenanceNoticeStatusCancelled) {
		return store.MaintenanceNoticeStatusCancelled
	}
	if !now.Before(n.EndsAt) {
		return "expired"
	}
	if !now.Before(n.StartsAt) {
		return store.MaintenanceNoticeStatusActive
	}
	return store.MaintenanceNoticeStatusScheduled
}

func toMaintenanceNoticeView(n store.MaintenanceNotice, now time.Time) MaintenanceNoticeView {
	return MaintenanceNoticeView{
		MaintenanceNotice: n,
		EffectiveState:    computeMaintenanceEffectiveState(n, now),
		WindowLabel:       formatMaintenanceWindowLabel(n.StartsAt, n.EndsAt, n.Timezone),
	}
}

func (s *Service) computeServiceHealth(st *store.Store, now time.Time) ServiceHealthSummary {
	nowUTC := now.UTC()

	s.tcMu.Lock()
	wdRunning := s.watchdogRunning
	wdInterval := s.watchdogIntervalSec
	lastEnforced := s.lastEnforcedAt
	s.tcMu.Unlock()
	if wdInterval <= 0 {
		wdInterval = int(defaultWatchdogInterval.Seconds())
	}

	s.healthMu.RLock()
	wdLastTick := s.watchdogLastTickAt
	wdLastErr := s.watchdogLastErr
	wdLastErrAt := s.watchdogLastErrAt
	upLastOK := s.upstreamLastOKAt
	upLastErr := s.upstreamLastErr
	upLastErrAt := s.upstreamLastErrAt
	histDegraded := s.historyDegradedObserved
	admissionSupported := s.playbackAdmissionEnabled
	s.healthMu.RUnlock()

	if wdLastTick.IsZero() && !lastEnforced.IsZero() {
		wdLastTick = lastEnforced
	}

	// 1. Watchdog Health
	wd := WatchdogHealth{
		Status:            HealthStatusIdle,
		Running:           wdRunning,
		IntervalSeconds:   wdInterval,
		StaleThresholdSec: int(watchdogStaleThreshold.Seconds()),
		LastError:         wdLastErr,
	}
	if !wdLastErrAt.IsZero() {
		wd.LastErrorAt = wdLastErrAt.UTC().Format(time.RFC3339)
	}
	if !wdLastTick.IsZero() {
		wd.LastTickAt = wdLastTick.UTC().Format(time.RFC3339)
		age := max(int64(nowUTC.Sub(wdLastTick).Seconds()), 0)
		wd.AgeSeconds = age
	}
	switch {
	case wdLastErr != "":
		wd.Status = HealthStatusDegraded
	case !wdLastTick.IsZero() && nowUTC.Sub(wdLastTick) > watchdogStaleThreshold:
		wd.Status = HealthStatusStale
	case !wdLastTick.IsZero():
		wd.Status = HealthStatusHealthy
	case wdRunning:
		wd.Status = HealthStatusHealthy
	default:
		wd.Status = HealthStatusIdle
	}
	s.capMu.RLock()
	missing := timeControlMissingPermissions(s.capCache)
	s.capMu.RUnlock()
	if len(missing) > 0 && hasEnabledTimeControls(st, nowUTC) {
		wd.EnforcementSuspended = true
		wd.MissingPermissions = missing
		wd.Status = HealthStatusDegraded
	}

	// 2. Expiry Reconciliation Health
	exp := ExpiryReconciliationHealth{Status: HealthStatusHealthy}
	if st != nil {
		for _, tp := range st.ListAllTimedPasses() {
			if strings.TrimSpace(tp.RevertError) != "" || (store.IsLiveTimedPassStatus(tp.Status) && !nowUTC.Before(tp.ExpiresAt)) {
				if tp.Status == store.TimedPassStatusApplying {
					exp.OverdueApplyingPasses++
				} else {
					exp.RevertFailedPasses++
				}
			} else if tp.Status == store.TimedPassStatusApplying && nowUTC.Sub(tp.CreatedAt) > 5*time.Minute {
				exp.OverdueApplyingPasses++
			}
		}
		exp.PendingMirrorCleanups = len(st.ListPendingMirrorCleanups(""))
		exp.PendingGuests = len(st.ListPendingGuests())
		for _, dl := range st.ListDetachedLifecycles() {
			if dl.Status == store.DetachedLifecyclePending && !nowUTC.Before(dl.ExpiresAt) {
				exp.PendingDetached++
			}
		}
		if exp.RevertFailedPasses > 0 || exp.OverdueApplyingPasses > 0 || exp.PendingMirrorCleanups > 0 || exp.PendingDetached > 0 {
			exp.Status = HealthStatusDegraded
		}
	}

	// 3. Storage Persistence Health
	ph := s.PersistenceHealth()
	storage := StorageHealth{
		Status:            HealthStatusHealthy,
		PersistenceHealth: ph,
	}
	if ph.AuditWriteFailures > 0 || ph.MaintenanceWriteFailures > 0 {
		storage.Status = HealthStatusDegraded
	}

	// 4. Upstream Silo Connectivity Health
	configured := s.Configured()
	upstream := UpstreamSiloHealth{
		Status:          HealthStatusHealthy,
		Configured:      configured,
		LastError:       upLastErr,
		HistoryDegraded: histDegraded,
	}
	if !upLastOK.IsZero() {
		upstream.LastSuccessAt = upLastOK.UTC().Format(time.RFC3339)
	}
	if !upLastErrAt.IsZero() {
		upstream.LastErrorAt = upLastErrAt.UTC().Format(time.RFC3339)
	}
	switch {
	case !configured:
		upstream.Status = HealthStatusUnconfigured
	case upLastErr != "" || histDegraded:
		upstream.Status = HealthStatusDegraded
	default:
		upstream.Status = HealthStatusHealthy
	}

	// 5. Playback Admission Capability (truthful)
	admission := PlaybackAdmissionHealth{
		Supported: admissionSupported,
		Mode:      "watchdog_only",
		Note:      "Watchdog enforcement only; pre-play admission hook is not active on the host Silo server.",
	}
	if admissionSupported {
		admission.Mode = "pre_play_hook"
		admission.Note = "Pre-play playback admission hook is active; cutoffs and one-item exceptions are enforced before playback starts."
	}

	// 6. Active & scheduled notices + open support reports
	activeNotices, scheduledNotices := 0, 0
	openReports := 0
	if st != nil {
		for _, n := range st.ListMaintenanceNotices() {
			switch computeMaintenanceEffectiveState(n, nowUTC) {
			case store.MaintenanceNoticeStatusActive:
				activeNotices++
			case store.MaintenanceNoticeStatusScheduled:
				scheduledNotices++
			}
		}
		for _, rep := range st.ListSupportReports("") {
			if rep.Status == "" || rep.Status == "open" {
				openReports++
			}
		}
	}

	overall := HealthStatusHealthy
	if storage.Status == HealthStatusDegraded ||
		upstream.Status == HealthStatusDegraded ||
		upstream.Status == HealthStatusUnconfigured ||
		wd.Status == HealthStatusDegraded ||
		exp.Status == HealthStatusDegraded {
		overall = HealthStatusDegraded
	} else if wd.Status == HealthStatusStale {
		overall = HealthStatusStale
	}

	return ServiceHealthSummary{
		TitleUnlockRecovery:  titleUnlockRecovery(st, nowUTC),
		OverallStatus:        overall,
		ObservedAt:           nowUTC,
		PluginVersion:        PluginVersion,
		Watchdog:             wd,
		ExpiryReconciliation: exp,
		Storage:              storage,
		UpstreamSilo:         upstream,
		PlaybackAdmission:    admission,
		ActiveNoticeCount:    activeNotices,
		ScheduledNoticeCount: scheduledNotices,
		OpenSupportReports:   openReports,
	}
}

// buildHouseholdServiceStatus projects a role-filtered, safe status summary for
// a single Bin (used by HouseholdSummary, MyBinStatus, and GET /api/bins/{binId}/service-status).
// Technical error strings, upstream URLs, secrets, and other Bins' IDs are NEVER included.
func (s *Service) buildHouseholdServiceStatus(st *store.Store, binID string, now time.Time) HouseholdServiceStatus {
	nowUTC := now.UTC()
	full := s.computeServiceHealth(st, nowUTC)

	controlsDegraded := full.Watchdog.Status == HealthStatusStale ||
		full.Watchdog.Status == HealthStatusDegraded ||
		full.Storage.Status == HealthStatusDegraded ||
		full.UpstreamSilo.Status == HealthStatusDegraded

	overall := HealthStatusHealthy
	degradedMsg := ""
	if controlsDegraded {
		overall = HealthStatusDegraded
		degradedMsg = "Viewing controls are temporarily degraded; the server owner has been notified."
	}

	notices := make([]PublicMaintenanceNotice, 0)
	if st != nil {
		for _, n := range st.ListMaintenanceNotices() {
			eff := computeMaintenanceEffectiveState(n, nowUTC)
			if eff != store.MaintenanceNoticeStatusActive && eff != store.MaintenanceNoticeStatusScheduled {
				continue
			}
			// Audience scoping: empty AudienceBinIDs = all households; otherwise exact Bin match.
			if len(n.AudienceBinIDs) > 0 && !slices.Contains(n.AudienceBinIDs, binID) {
				continue
			}
			pubState := "upcoming"
			if eff == store.MaintenanceNoticeStatusActive {
				pubState = "active"
			}
			notices = append(notices, PublicMaintenanceNotice{
				ID:             n.ID,
				Revision:       n.Revision,
				Title:          n.Title,
				Message:        n.Message,
				StartsAt:       n.StartsAt.UTC(),
				EndsAt:         n.EndsAt.UTC(),
				Timezone:       n.Timezone,
				WindowLabel:    formatMaintenanceWindowLabel(n.StartsAt, n.EndsAt, n.Timezone),
				EffectiveState: pubState,
				Informational:  true,
			})
		}
	}
	sort.Slice(notices, func(i, j int) bool {
		if notices[i].EffectiveState != notices[j].EffectiveState {
			return notices[i].EffectiveState == "active"
		}
		if !notices[i].StartsAt.Equal(notices[j].StartsAt) {
			return notices[i].StartsAt.Before(notices[j].StartsAt)
		}
		return notices[i].ID < notices[j].ID
	})

	return HouseholdServiceStatus{
		OverallStatus:    overall,
		ControlsDegraded: controlsDegraded,
		DegradedMessage:  degradedMsg,
		ObservedAt:       nowUTC,
		Notices:          notices,
		AdmissionMode:    full.PlaybackAdmission.Mode,
	}
}

// GetOwnerServiceHealth returns full component diagnostics (Admin only).
func (s *Service) GetOwnerServiceHealth(ctx context.Context, viewer Viewer) (ServiceHealthSummary, error) {
	if !viewer.Admin {
		return ServiceHealthSummary{}, errForbidden("Only server administrators can view service health diagnostics.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return ServiceHealthSummary{}, errBadRequest("Bins store is not initialized.")
	}
	var caps ServerCapabilities
	if s.Configured() {
		caps = s.ensureServerCapabilities(ctx)
	}
	summary := s.computeServiceHealth(st, s.now().UTC())
	summary.ServerCapabilities = caps
	return summary, nil
}

func validateMaintenanceNoticeInput(in MaintenanceNoticeInput) (store.MaintenanceNotice, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return store.MaintenanceNotice{}, errBadRequest("Notice title is required.")
	}
	if len([]rune(title)) > 120 {
		return store.MaintenanceNotice{}, errBadRequest("Notice title must be 120 characters or fewer.")
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		return store.MaintenanceNotice{}, errBadRequest("Notice message is required.")
	}
	if len([]rune(msg)) > 600 {
		return store.MaintenanceNotice{}, errBadRequest("Notice message must be 600 characters or fewer.")
	}
	startsAt, err := parseRFC3339Time(in.StartsAt)
	if err != nil {
		return store.MaintenanceNotice{}, errBadRequest("starts_at must be a valid RFC3339 timestamp.")
	}
	endsAt, err := parseRFC3339Time(in.EndsAt)
	if err != nil {
		return store.MaintenanceNotice{}, errBadRequest("ends_at must be a valid RFC3339 timestamp.")
	}
	if !endsAt.After(startsAt) {
		return store.MaintenanceNotice{}, errBadRequest("ends_at must be after starts_at.")
	}
	if endsAt.Sub(startsAt) > 30*24*time.Hour {
		return store.MaintenanceNotice{}, errBadRequest("Maintenance notice window cannot exceed 30 days.")
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return store.MaintenanceNotice{}, errBadRequest(fmt.Sprintf("Invalid IANA timezone %q.", tz))
	}

	var audience []string
	seen := make(map[string]bool, len(in.AudienceBinIDs))
	for _, rawID := range in.AudienceBinIDs {
		id := strings.TrimSpace(rawID)
		if id != "" && !seen[id] {
			seen[id] = true
			audience = append(audience, id)
		}
	}

	return store.MaintenanceNotice{
		Title:          title,
		Message:        msg,
		StartsAt:       startsAt.UTC(),
		EndsAt:         endsAt.UTC(),
		Timezone:       tz,
		AudienceBinIDs: audience,
	}, nil
}

func (s *Service) ListOwnerMaintenanceNotices(_ context.Context, viewer Viewer) ([]MaintenanceNoticeView, error) {
	if !viewer.Admin {
		return nil, errForbidden("Only server administrators can manage maintenance notices.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return nil, errBadRequest("Bins store is not initialized.")
	}
	now := s.now().UTC()
	raw := st.ListMaintenanceNotices()
	out := make([]MaintenanceNoticeView, 0, len(raw))
	for _, n := range raw {
		out = append(out, toMaintenanceNoticeView(n, now))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartsAt.Equal(out[j].StartsAt) {
			return out[i].StartsAt.After(out[j].StartsAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Service) CreateMaintenanceNotice(_ context.Context, viewer Viewer, in MaintenanceNoticeInput) (MaintenanceNoticeView, error) {
	if !viewer.Admin {
		return MaintenanceNoticeView{}, errForbidden("Only server administrators can create maintenance notices.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return MaintenanceNoticeView{}, errBadRequest("Bins store is not initialized.")
	}
	n, err := validateMaintenanceNoticeInput(in)
	if err != nil {
		return MaintenanceNoticeView{}, err
	}
	now := s.now().UTC()
	n.ID = store.NewMaintenanceNoticeID()
	n.CreatedByUsername = strings.TrimSpace(viewer.UserName)
	if n.CreatedByUsername == "" {
		n.CreatedByUsername = "Owner"
	}
	n.CreatedAt = now
	n.UpdatedAt = now
	if !now.Before(n.StartsAt) && now.Before(n.EndsAt) {
		n.Status = store.MaintenanceNoticeStatusActive
	} else {
		n.Status = store.MaintenanceNoticeStatusScheduled
	}

	saved, err := st.CreateMaintenanceNotice(n)
	if err != nil {
		return MaintenanceNoticeView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: n.CreatedByUsername,
		Action:        "maintenance_notice.create",
		Target:        saved.Title,
		Detail:        fmt.Sprintf("Scheduled informational maintenance notice (%s)", formatMaintenanceWindowLabel(saved.StartsAt, saved.EndsAt, saved.Timezone)),
	})
	return toMaintenanceNoticeView(saved, now), nil
}

func (s *Service) UpdateMaintenanceNotice(_ context.Context, viewer Viewer, noticeID string, in MaintenanceNoticeInput) (MaintenanceNoticeView, error) {
	if !viewer.Admin {
		return MaintenanceNoticeView{}, errForbidden("Only server administrators can update maintenance notices.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return MaintenanceNoticeView{}, errBadRequest("Bins store is not initialized.")
	}
	noticeID = strings.TrimSpace(noticeID)
	if noticeID == "" {
		return MaintenanceNoticeView{}, errBadRequest("Notice ID is required.")
	}
	cand, err := validateMaintenanceNoticeInput(in)
	if err != nil {
		return MaintenanceNoticeView{}, err
	}
	now := s.now().UTC()
	saved, err := st.UpdateMaintenanceNotice(noticeID, func(n *store.MaintenanceNotice) error {
		n.Title = cand.Title
		n.Message = cand.Message
		n.StartsAt = cand.StartsAt
		n.EndsAt = cand.EndsAt
		n.Timezone = cand.Timezone
		n.AudienceBinIDs = cand.AudienceBinIDs
		if n.Status != store.MaintenanceNoticeStatusCancelled {
			if !now.Before(n.StartsAt) && now.Before(n.EndsAt) {
				n.Status = store.MaintenanceNoticeStatusActive
			} else {
				n.Status = store.MaintenanceNoticeStatusScheduled
			}
		}
		return nil
	})
	if errors.Is(err, store.ErrMaintenanceNoticeNotFound) {
		return MaintenanceNoticeView{}, errNotFound("Maintenance notice not found.")
	}
	if err != nil {
		return MaintenanceNoticeView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "maintenance_notice.update",
		Target:        saved.Title,
		Detail:        fmt.Sprintf("Updated maintenance notice rev %d (%s)", saved.Revision, formatMaintenanceWindowLabel(saved.StartsAt, saved.EndsAt, saved.Timezone)),
	})
	return toMaintenanceNoticeView(saved, now), nil
}

func (s *Service) CancelMaintenanceNotice(_ context.Context, viewer Viewer, noticeID string) (MaintenanceNoticeView, error) {
	if !viewer.Admin {
		return MaintenanceNoticeView{}, errForbidden("Only server administrators can cancel maintenance notices.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return MaintenanceNoticeView{}, errBadRequest("Bins store is not initialized.")
	}
	noticeID = strings.TrimSpace(noticeID)
	if noticeID == "" {
		return MaintenanceNoticeView{}, errBadRequest("Notice ID is required.")
	}
	now := s.now().UTC()
	saved, err := st.UpdateMaintenanceNotice(noticeID, func(n *store.MaintenanceNotice) error {
		n.Status = store.MaintenanceNoticeStatusCancelled
		return nil
	})
	if errors.Is(err, store.ErrMaintenanceNoticeNotFound) {
		return MaintenanceNoticeView{}, errNotFound("Maintenance notice not found.")
	}
	if err != nil {
		return MaintenanceNoticeView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "maintenance_notice.cancel",
		Target:        saved.Title,
		Detail:        fmt.Sprintf("Cancelled maintenance notice rev %d", saved.Revision),
	})
	return toMaintenanceNoticeView(saved, now), nil
}

// GetBinServiceStatus returns the safe, role-filtered household service status
// and active/upcoming informational maintenance notices for binID.
// Authorized for Admins, Bin Managers, Bin Helpers, or Silo members of binID.
func (s *Service) GetBinServiceStatus(ctx context.Context, binID string, viewer Viewer) (HouseholdServiceStatus, error) {
	st, cl, err := s.deps()
	if err != nil {
		return HouseholdServiceStatus{}, err
	}
	bin, err := st.GetBin(binID)
	if err != nil {
		if errors.Is(err, store.ErrBinNotFound) {
			return HouseholdServiceStatus{}, errNotFound("Bin not found.")
		}
		return HouseholdServiceStatus{}, err
	}

	authorized := viewer.Admin || slices.Contains(bin.ManagerUserIDs, viewer.UserID)
	if !authorized {
		// Verify authoritative Bin membership via Silo.
		groups, gErr := s.cachedListAccessGroups(ctx, cl)
		if gErr != nil {
			return HouseholdServiceStatus{}, errForbidden("You do not have access to this Bin's service status.")
		}
		users, uErr := s.cachedListUsers(ctx, cl)
		if uErr != nil {
			return HouseholdServiceStatus{}, errForbidden("You do not have access to this Bin's service status.")
		}
		if scope, sErr := buildBinScopeFromSnapshot(bin, groups, users); sErr == nil && scope.memberIDSet[viewer.UserID] {
			authorized = true
		}
	}
	if !authorized {
		return HouseholdServiceStatus{}, errForbidden("You do not have access to this Bin's service status.")
	}

	return s.buildHouseholdServiceStatus(st, bin.ID, s.now().UTC()), nil
}
