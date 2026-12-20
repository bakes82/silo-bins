package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

var (
	ErrBinNotFound                = errors.New("bin not found")
	ErrTemplateNotFound           = errors.New("bin template not found")
	ErrDuplicateTemplateName      = errors.New("a bin template with that name already exists")
	ErrCollectionNotFound         = errors.New("shared collection not found")
	ErrTimeRuleNotFound           = errors.New("time rule not found")
	ErrFamilyRoutineNotFound      = errors.New("family routine not found")
	ErrNotificationNotFound       = errors.New("notification not found")
	ErrTimedPassNotFound          = errors.New("timed pass not found")
	ErrHomeScheduleNotFound       = errors.New("scheduled home layout not found")
	ErrScopedHomeLayoutNotFound   = errors.New("scoped home layout not found")
	ErrRequestRuleNotFound        = errors.New("request auto-moderation rule not found")
	ErrWebhookDestinationNotFound = errors.New("webhook destination not found")
	ErrMemberAskNotFound           = errors.New("member ask not found")
	ErrRequestSubscriptionNotFound = errors.New("request subscription not found")
	ErrDeviceNotFound              = errors.New("device not found")
	ErrMaintenanceNoticeNotFound   = errors.New("maintenance notice not found")
	ErrRoutineExceptionNotFound    = errors.New("routine exception not found")
	ErrFinishExceptionNotFound     = errors.New("finish-item exception not found")
	ErrMovieNightNotFound          = errors.New("movie night event not found")
	ErrDuplicateBinGroup           = errors.New("an existing bin already manages this access group")
	ErrCorruptState               = errors.New("corrupt bins state file")
	ErrDataDirUnavailable         = errors.New("bins data directory unavailable")
	ErrNoChange                   = errors.New("no state change")
)

const (
	BudgetModeOversubscribed      = "oversubscribed"
	BudgetModeStrictSeats         = "strict_seats"
	HomeApplyModeOnce             = "once"
	HomeApplyModeAlways           = "always"
	HomeProfileScopePrimary       = "primary"
	HomeProfileScopeAll           = "all"
	HomeProfileScopeChild         = "child"
	HomeProfileScopeAdult         = "adult"
	CollectionProfileModePrimary  = "primary"
	CollectionProfileModeAll      = "all"
	CollectionProfileModeChild    = "child"
	CollectionProfileModeSpecific = "specific"

	ManagerRoleFull   = "manager"
	ManagerRoleHelper = "helper"

	DeviceFilterAny            = "any"
	DeviceFilterInclude        = "include"
	DeviceFilterExclude        = "exclude"
	DeviceCategoryMobileTablet = "mobile_tablet"
	DeviceCategoryTV           = "tv_living_room"
	DeviceCategoryWeb          = "web"
	DeviceCategoryDesktop      = "desktop"

	MemberAskKindExtraTime     = "extra_time"
	MemberAskKindTitlePass     = "title_pass"
	MemberAskKindRewardRequest = "reward_request"
	MemberAskStatusPending     = "pending"
	MemberAskStatusApproved    = "approved"
	MemberAskStatusDeclined    = "declined"

	TimeBankTxDeposit  = "deposit"
	TimeBankTxDeduct   = "deduct"
	TimeBankTxRollover = "rollover"
	TimeBankTxRedeem   = "redeem"

	TimedPassStatusApplying = "applying"
	TimedPassStatusActive   = "active"
	TimedPassStatusExpired  = "expired"
	TimedPassStatusRevoked  = "revoked"
	TimedPassStatusFailed   = "failed"

	DetachedLifecyclePending   = "pending"
	DetachedLifecycleCompleted = "completed"

	HistoryFailurePolicyPreserve   = "preserve_last_known"
	HistoryFailurePolicyFailClosed = "fail_closed"

	RequestModerationModeDirect    = "direct"
	RequestModerationModeTwoStage  = "two_stage_preapproval"

	ReceiptItemKindExtraTimeAsk     = "extra_time_ask"
	ReceiptItemKindTitlePassAsk     = "title_pass_ask"
	ReceiptItemKindRewardRequestAsk = "reward_request_ask"
	ReceiptItemKindMediaRequest     = "media_request"

	MaintenanceNoticeStatusScheduled = "scheduled"
	MaintenanceNoticeStatusActive    = "active"
	MaintenanceNoticeStatusCancelled = "cancelled"

	FinishExceptionStatusActive   = "active"
	FinishExceptionStatusConsumed = "consumed"
	FinishExceptionStatusRevoked  = "revoked"
	FinishExceptionStatusExpired  = "expired"

	MovieNightStatusActive    = "active"
	MovieNightStatusEnded     = "ended"
	MovieNightStatusCancelled = "cancelled"

	ReceiptDecisionApproved    = "approved"
	ReceiptDecisionPreapproved = "preapproved"
	ReceiptDecisionDeclined    = "declined"
	ReceiptDecisionCancelled   = "cancelled"

	NotificationCategoryApprovalNeeded = "approval_needed"
	NotificationCategoryRequestOutcome = "request_outcome"

	NotificationRoleHelperOrManager = "helper_or_manager"

	TerminologyPresetSiloFarm = "silo_farm"
	TerminologyPresetGeneric  = "generic"
	TerminologyPresetCustom   = "custom"

	MaxTerminologyTermRunes = 36

	maxAuditEntries         = 500
	maxMemberAsks           = 200
	maxApprovalReceipts     = 200
	maxBinNotifications     = 200
	maxRequestSubscriptions = 300
	maxMaintenanceNotices   = 100
	maxSupportReports       = 100
	maxRoutineExceptions    = 100
	maxFinishExceptions     = 100
	maxMovieNights          = 100
	maxTimeBankTxs          = 60
	maxKnownDeviceIPs    = 25
	maxKnownBinDevices   = 250
)

type TerminologyTerms struct {
	GroupSingular      string `json:"group_singular"`
	GroupPlural        string `json:"group_plural"`
	SubgroupSingular   string `json:"subgroup_singular"`
	SubgroupPlural     string `json:"subgroup_plural"`
	ManagerRole        string `json:"manager_role"`
	HelperRole         string `json:"helper_role"`
	Schedules          string `json:"schedules"`
	ScheduleClosed     string `json:"schedule_closed"`
	DateException      string `json:"date_exception"`
	PassSingular       string `json:"pass_singular"`
	PassPlural         string `json:"pass_plural"`
	GroupWatchPass     string `json:"group_watch_pass"`
	GuestPass          string `json:"guest_pass"`
	TimeBank           string `json:"time_bank"`
	Reward             string `json:"reward"`
	CollectionSingular string `json:"collection_singular"`
	CollectionPlural   string `json:"collection_plural"`
	NewArrivals        string `json:"new_arrivals"`
	Insights           string `json:"insights"`
	ActivityFeed       string `json:"activity_feed"`
	Broadcast          string `json:"broadcast"`
	Capacity           string `json:"capacity"`
	ApprovalInbox      string `json:"approval_inbox"`
}

type TerminologyConfig struct {
	Preset     string           `json:"preset"`
	BasePreset string           `json:"base_preset"`
	Custom     TerminologyTerms `json:"custom,omitempty"`
	UpdatedAt  *time.Time       `json:"updated_at,omitempty"`
	UpdatedBy  string           `json:"updated_by,omitempty"`
}

type ResolvedTerminology struct {
	Preset     string           `json:"preset"`
	BasePreset string           `json:"base_preset"`
	Terms      TerminologyTerms `json:"terms"`
	UpdatedAt  *time.Time       `json:"updated_at,omitempty"`
	UpdatedBy  string           `json:"updated_by,omitempty"`
}

func SiloFarmTerms() TerminologyTerms {
	return TerminologyTerms{
		GroupSingular:      "Bin",
		GroupPlural:        "Bins",
		SubgroupSingular:   "Bay",
		SubgroupPlural:     "Bays",
		ManagerRole:        "Bin Steward",
		HelperRole:         "Bin Helper",
		Schedules:          "Gate Hours",
		ScheduleClosed:     "Gate Closed",
		DateException:      "Open-Gate Exception",
		PassSingular:       "Gate Pass",
		PassPlural:         "Gate Passes",
		GroupWatchPass:     "Group Gate Pass",
		GuestPass:          "Guest Pass",
		TimeBank:           "Time Reserve",
		Reward:             "Reward",
		CollectionSingular: "Crate",
		CollectionPlural:   "Crates",
		NewArrivals:        "Fresh Harvest",
		Insights:           "Almanac",
		ActivityFeed:       "Bin Ledger",
		Broadcast:          "Town Crier",
		Capacity:           "Flow Ceiling",
		ApprovalInbox:      "Dispatch Queue",
	}
}

func GenericTerms() TerminologyTerms {
	return TerminologyTerms{
		GroupSingular:      "Bin",
		GroupPlural:        "Bins",
		SubgroupSingular:   "Sub-Bin",
		SubgroupPlural:     "Sub-Bins",
		ManagerRole:        "Bin Manager",
		HelperRole:         "Bin Helper",
		Schedules:          "Schedules & Limits",
		ScheduleClosed:     "Quiet Hours",
		DateException:      "Date Exception",
		PassSingular:       "Temporary Pass",
		PassPlural:         "Temporary Passes",
		GroupWatchPass:     "Group Watch Pass",
		GuestPass:          "Guest Pass",
		TimeBank:           "Time Bank",
		Reward:             "Reward",
		CollectionSingular: "Shared Collection",
		CollectionPlural:   "Shared Collections",
		NewArrivals:        "New This Week",
		Insights:           "Insights",
		ActivityFeed:       "Bin Activity",
		Broadcast:          "Broadcast",
		Capacity:           "Stream Pool",
		ApprovalInbox:      "Approval Inbox",
	}
}

// NormalizeTerminologyTerm removes control characters, collapses whitespace,
// trims, and caps the term to MaxTerminologyTermRunes (36) runes.
func NormalizeTerminologyTerm(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := false
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) {
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	s := strings.TrimSpace(b.String())
	if runes := []rune(s); len(runes) > MaxTerminologyTermRunes {
		s = strings.TrimSpace(string(runes[:MaxTerminologyTermRunes]))
	}
	return s
}

func NormalizeTerminologyTerms(t TerminologyTerms) TerminologyTerms {
	return TerminologyTerms{
		GroupSingular:      NormalizeTerminologyTerm(t.GroupSingular),
		GroupPlural:        NormalizeTerminologyTerm(t.GroupPlural),
		SubgroupSingular:   NormalizeTerminologyTerm(t.SubgroupSingular),
		SubgroupPlural:     NormalizeTerminologyTerm(t.SubgroupPlural),
		ManagerRole:        NormalizeTerminologyTerm(t.ManagerRole),
		HelperRole:         NormalizeTerminologyTerm(t.HelperRole),
		Schedules:          NormalizeTerminologyTerm(t.Schedules),
		ScheduleClosed:     NormalizeTerminologyTerm(t.ScheduleClosed),
		DateException:      NormalizeTerminologyTerm(t.DateException),
		PassSingular:       NormalizeTerminologyTerm(t.PassSingular),
		PassPlural:         NormalizeTerminologyTerm(t.PassPlural),
		GroupWatchPass:     NormalizeTerminologyTerm(t.GroupWatchPass),
		GuestPass:          NormalizeTerminologyTerm(t.GuestPass),
		TimeBank:           NormalizeTerminologyTerm(t.TimeBank),
		Reward:             NormalizeTerminologyTerm(t.Reward),
		CollectionSingular: NormalizeTerminologyTerm(t.CollectionSingular),
		CollectionPlural:   NormalizeTerminologyTerm(t.CollectionPlural),
		NewArrivals:        NormalizeTerminologyTerm(t.NewArrivals),
		Insights:           NormalizeTerminologyTerm(t.Insights),
		ActivityFeed:       NormalizeTerminologyTerm(t.ActivityFeed),
		Broadcast:          NormalizeTerminologyTerm(t.Broadcast),
		Capacity:           NormalizeTerminologyTerm(t.Capacity),
		ApprovalInbox:      NormalizeTerminologyTerm(t.ApprovalInbox),
	}
}

func NormalizeTerminologyConfig(cfg TerminologyConfig) TerminologyConfig {
	switch strings.ToLower(strings.TrimSpace(cfg.Preset)) {
	case TerminologyPresetGeneric:
		cfg.Preset = TerminologyPresetGeneric
	case TerminologyPresetCustom:
		cfg.Preset = TerminologyPresetCustom
	default:
		cfg.Preset = TerminologyPresetSiloFarm
	}
	switch strings.ToLower(strings.TrimSpace(cfg.BasePreset)) {
	case TerminologyPresetGeneric:
		cfg.BasePreset = TerminologyPresetGeneric
	default:
		cfg.BasePreset = TerminologyPresetSiloFarm
	}
	if cfg.Preset == TerminologyPresetSiloFarm || cfg.Preset == TerminologyPresetGeneric {
		cfg.BasePreset = cfg.Preset
	}
	cfg.Custom = NormalizeTerminologyTerms(cfg.Custom)
	cfg.UpdatedAt = cloneTimePtr(cfg.UpdatedAt)
	cfg.UpdatedBy = strings.TrimSpace(cfg.UpdatedBy)
	return cfg
}

func overlayTerm(base, custom string) string {
	if c := NormalizeTerminologyTerm(custom); c != "" {
		return c
	}
	return base
}

// ResolveTerminology returns the active effective terms for cfg, falling back
// to BasePreset (SiloFarmTerms or GenericTerms) for any blank custom field.
func ResolveTerminology(cfg TerminologyConfig) ResolvedTerminology {
	norm := NormalizeTerminologyConfig(cfg)
	base := SiloFarmTerms()
	if norm.BasePreset == TerminologyPresetGeneric {
		base = GenericTerms()
	}
	resolved := base
	if norm.Preset == TerminologyPresetCustom {
		c := norm.Custom
		resolved = TerminologyTerms{
			GroupSingular:      overlayTerm(base.GroupSingular, c.GroupSingular),
			GroupPlural:        overlayTerm(base.GroupPlural, c.GroupPlural),
			SubgroupSingular:   overlayTerm(base.SubgroupSingular, c.SubgroupSingular),
			SubgroupPlural:     overlayTerm(base.SubgroupPlural, c.SubgroupPlural),
			ManagerRole:        overlayTerm(base.ManagerRole, c.ManagerRole),
			HelperRole:         overlayTerm(base.HelperRole, c.HelperRole),
			Schedules:          overlayTerm(base.Schedules, c.Schedules),
			ScheduleClosed:     overlayTerm(base.ScheduleClosed, c.ScheduleClosed),
			DateException:      overlayTerm(base.DateException, c.DateException),
			PassSingular:       overlayTerm(base.PassSingular, c.PassSingular),
			PassPlural:         overlayTerm(base.PassPlural, c.PassPlural),
			GroupWatchPass:     overlayTerm(base.GroupWatchPass, c.GroupWatchPass),
			GuestPass:          overlayTerm(base.GuestPass, c.GuestPass),
			TimeBank:           overlayTerm(base.TimeBank, c.TimeBank),
			Reward:             overlayTerm(base.Reward, c.Reward),
			CollectionSingular: overlayTerm(base.CollectionSingular, c.CollectionSingular),
			CollectionPlural:   overlayTerm(base.CollectionPlural, c.CollectionPlural),
			NewArrivals:        overlayTerm(base.NewArrivals, c.NewArrivals),
			Insights:           overlayTerm(base.Insights, c.Insights),
			ActivityFeed:       overlayTerm(base.ActivityFeed, c.ActivityFeed),
			Broadcast:          overlayTerm(base.Broadcast, c.Broadcast),
			Capacity:           overlayTerm(base.Capacity, c.Capacity),
			ApprovalInbox:      overlayTerm(base.ApprovalInbox, c.ApprovalInbox),
		}
	}
	return ResolvedTerminology{
		Preset:     norm.Preset,
		BasePreset: norm.BasePreset,
		Terms:      resolved,
		UpdatedAt:  cloneTimePtr(norm.UpdatedAt),
		UpdatedBy:  norm.UpdatedBy,
	}
}

type HomeRowConfig struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	Kind              string `json:"kind"` // "system" | "bin_collection" | "section"
	SectionID         string `json:"section_id,omitempty"`
	BinCollectionID   string `json:"bin_collection_id,omitempty"`
	Visible           bool   `json:"visible"`
	Position          int    `json:"position"`
}

type ScopedHomeLayout struct {
	ID                 string            `json:"id"`         // "hl_<hex>"
	ScopeKind          string            `json:"scope_kind"` // "sub_group" | "user" | "profile"
	TargetGroupID      int64             `json:"target_group_id,omitempty"`
	TargetUserID       int               `json:"target_user_id,omitempty"`
	TargetProfileID    string            `json:"target_profile_id,omitempty"`
	ProfileScope       string            `json:"profile_scope,omitempty"` // "primary" | "all" | "child" | "adult"
	TargetLabel        string            `json:"target_label,omitempty"`
	Rows               []HomeRowConfig   `json:"rows"`
	ApplyMode          string            `json:"apply_mode,omitempty"` // "once" | "always"
	AutoApplyNewMember bool              `json:"auto_apply_new_member"`
	AppliedUsers       map[int]string    `json:"applied_users,omitempty"`
	AppliedProfiles    map[string]string `json:"applied_profiles,omitempty"` // "<uid>:<profileID>" -> RFC3339
	UpdatedAt          time.Time         `json:"updated_at"`
}

type MemberLifecycle struct {
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryAction string     `json:"expiry_action,omitempty"` // "disable" | "delete"
	Note         string     `json:"note,omitempty"`
	ExpiredAt    *time.Time `json:"expired_at,omitempty"`
	DormantAt    *time.Time `json:"dormant_at,omitempty"`
	ReenabledAt  *time.Time `json:"reenabled_at,omitempty"`
}

type ContentionSample struct {
	At               time.Time `json:"at"`
	ActiveStreams    int       `json:"active_streams"`
	ActiveTranscodes int       `json:"active_transcodes"`
	StreamFull       bool      `json:"stream_full,omitempty"`
	TranscodeFull    bool      `json:"transcode_full,omitempty"`
}

type BinContentionStats struct {
	Samples          []ContentionSample `json:"samples,omitempty"`
	PeakStreams7d    int                `json:"peak_streams_7d,omitempty"`
	PeakTranscodes7d int                `json:"peak_transcodes_7d,omitempty"`
	LastSaturatedAt  *time.Time         `json:"last_saturated_at,omitempty"`
}

type BinWebhookConfig struct {
	Enabled             bool       `json:"enabled"`
	URL                 string     `json:"url"`
	Format              string     `json:"format"` // "auto" | "discord" | "generic"
	NotifyPoolFull      bool       `json:"notify_pool_full"`
	NotifyNewRequest    bool       `json:"notify_new_request"`
	NotifyPassExpired   bool       `json:"notify_pass_expired"`
	NotifyGuestExpired  bool       `json:"notify_guest_expired"`
	NotifySharingAlert  bool       `json:"notify_sharing_alert"`
	WeeklyDigestEnabled bool       `json:"weekly_digest_enabled"`
	DigestDay           int        `json:"digest_day"`      // 0=Sun..6=Sat
	DigestHour          int        `json:"digest_hour"`     // 0..23
	DigestTimezone      string     `json:"digest_timezone"` // IANA TZ, default "UTC"
	LastSentAt          *time.Time `json:"last_sent_at,omitempty"`
	LastStatus          string     `json:"last_status,omitempty"`
	LastDigestSentAt    *time.Time `json:"last_digest_sent_at,omitempty"`
}

type BinWebhookDestination struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	Type                 string     `json:"type"` // "discord" | "generic"
	URL                  string     `json:"url,omitempty"`
	URLHost              string     `json:"url_host,omitempty"`
	SigningSecret        string     `json:"signing_secret,omitempty"`
	Enabled              bool       `json:"enabled"`
	Events               []string   `json:"events"`
	WeeklyDigestEnabled  bool       `json:"weekly_digest_enabled"`
	WeeklyDigestDay      int        `json:"weekly_digest_day"`      // 0=Sun..6=Sat
	WeeklyDigestHour     int        `json:"weekly_digest_hour"`     // 0..23
	WeeklyDigestTimezone string     `json:"weekly_digest_timezone,omitempty"`
	ConsecutiveFailures  int        `json:"consecutive_failures"`
	LastSentAt           *time.Time `json:"last_sent_at,omitempty"`
	LastStatus           string     `json:"last_status,omitempty"`
	LastError            string     `json:"last_error,omitempty"`
	LastDigestSentAt     *time.Time `json:"last_digest_sent_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

type TimedPassOverrideSpec struct {
	AddLibraryIDs      []string `json:"add_library_ids,omitempty"`
	AddLibraryNames    []string `json:"add_library_names,omitempty"`
	TranscodeAllowed   *bool    `json:"transcode_allowed,omitempty"`
	DownloadAllowed    *bool    `json:"download_allowed,omitempty"`
	RequestsAllowed    *bool    `json:"requests_allowed,omitempty"`
	MaxStreams         *int     `json:"max_streams,omitempty"`
	MaxTranscodes      *int     `json:"max_transcodes,omitempty"`
	StreamPriority     *int     `json:"stream_priority,omitempty"`
	MaxPlaybackQuality *string  `json:"max_playback_quality,omitempty"`
	AccessGroupID      *int64   `json:"access_group_id,omitempty"`
	AccessGroupName    string   `json:"access_group_name,omitempty"`
}

type TimedPassSnapshot struct {
	ChangedFields         []string `json:"changed_fields,omitempty"`
	HadExplicitLibraryIDs bool     `json:"had_explicit_library_ids,omitempty"`
	LibraryIDs            []string `json:"library_ids,omitempty"`
	TranscodeAllowed      *bool    `json:"transcode_allowed,omitempty"`
	DownloadAllowed       *bool    `json:"download_allowed,omitempty"`
	RequestsAllowed       *bool    `json:"requests_allowed,omitempty"`
	MaxStreams            *int     `json:"max_streams,omitempty"`
	MaxTranscodes         *int     `json:"max_transcodes,omitempty"`
	StreamPriority        *int     `json:"stream_priority,omitempty"`
	MaxPlaybackQuality    *string  `json:"max_playback_quality,omitempty"`
	AccessGroupID         *int64   `json:"access_group_id,omitempty"`
}

type TimedPass struct {
	ID                 string                `json:"id"`
	OperationID        string                `json:"operation_id,omitempty"`
	AskID              string                `json:"ask_id,omitempty"`
	BinID              string                `json:"bin_id"`
	OriginalGroupID    int64                 `json:"original_group_id,omitempty"`
	Detached           bool                  `json:"detached,omitempty"`
	DetachedReason     string                `json:"detached_reason,omitempty"`
	UserID             int                   `json:"user_id"`
	Username           string                `json:"username"`
	ProfileID          string                `json:"profile_id,omitempty"`
	ProfileName        string                `json:"profile_name,omitempty"`
	Kind               string                `json:"kind"` // "title_unlock" | "policy_boost"
	Label              string                `json:"label"`
	Summary            string                `json:"summary"`
	Reason             string                `json:"reason,omitempty"`
	Status             string                `json:"status"` // "applying" | "active" | "expired" | "revoked" | "failed"
	TitleID            string                `json:"title_id,omitempty"`
	TitleName          string                `json:"title_name,omitempty"`
	TitleRating        string                `json:"title_rating,omitempty"`
	PreExistingAllowed bool                  `json:"pre_existing_allowed,omitempty"`
	Overrides          TimedPassOverrideSpec `json:"overrides,omitempty"`
	AppliedLibraryIDs  []string              `json:"applied_library_ids,omitempty"`
	PreviousSnapshot   TimedPassSnapshot     `json:"previous_snapshot,omitempty"`
	SupersededFields   []string              `json:"superseded_fields,omitempty"`
	RevertConflicts    []string              `json:"revert_conflicts,omitempty"`
	CreatedByUserID    int                   `json:"created_by_user_id"`
	CreatedByName      string                `json:"created_by_name"`
	CreatedAt          time.Time             `json:"created_at"`
	ExpiresAt          time.Time             `json:"expires_at"`
	RevertedAt         *time.Time            `json:"reverted_at,omitempty"`
	RevertError        string                `json:"revert_error,omitempty"`
}

func IsLiveTimedPassStatus(status string) bool {
	return status == TimedPassStatusActive || status == TimedPassStatusApplying
}

type PendingGuestIntent struct {
	ID              string    `json:"id"`
	OperationID     string    `json:"operation_id"`
	BinID           string    `json:"bin_id"`
	BinName         string    `json:"bin_name,omitempty"`
	OriginalGroupID int64     `json:"original_group_id"`
	TargetGroupID   int64     `json:"target_group_id"`
	Username        string    `json:"username"`
	Email           string    `json:"email"`
	ExpiresAt       time.Time `json:"expires_at"`
	ExpiryAction    string    `json:"expiry_action"` // "disable" | "delete"
	Note            string    `json:"note,omitempty"`
	UserID          int       `json:"user_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	LastError       string    `json:"last_error,omitempty"`
}

type DetachedGuestLifecycle struct {
	ID              string     `json:"id"`
	OriginBinID     string     `json:"origin_bin_id"`
	OriginBinName   string     `json:"origin_bin_name,omitempty"`
	OriginalGroupID int64      `json:"original_group_id"`
	UserID          int        `json:"user_id"`
	Username        string     `json:"username,omitempty"`
	ExpiresAt       time.Time  `json:"expires_at"`
	ExpiryAction    string     `json:"expiry_action"` // "disable" | "delete"
	Note            string     `json:"note,omitempty"`
	Reason          string     `json:"reason,omitempty"` // "bin_deleted" | "bin_rebound" | "pending_reconcile"
	Status          string     `json:"status"`           // "pending" | "completed"
	CreatedAt       time.Time  `json:"created_at"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
}

type OnboardingLink struct {
	Label    string `json:"label"`
	URL      string `json:"url"`
	Platform string `json:"platform,omitempty"`
}

type BinOnboardingConfig struct {
	Enabled            bool             `json:"enabled"`
	Headline           string           `json:"headline"`
	WelcomeMessage     string           `json:"welcome_message"`
	HouseRules         []string         `json:"house_rules"`
	ShowDirectPlayTips bool             `json:"show_direct_play_tips"`
	ShowApplyHomeStep  bool             `json:"show_apply_home_step"`
	CustomAppLinks     []OnboardingLink `json:"custom_app_links,omitempty"`
	UpdatedAt          *time.Time       `json:"updated_at,omitempty"`
}

type ScheduledHomeLayout struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Enabled         bool            `json:"enabled"`
	StartDate       string          `json:"start_date"` // "YYYY-MM-DD"
	EndDate         string          `json:"end_date"`   // "YYYY-MM-DD"
	Timezone        string          `json:"timezone"`
	Rows            []HomeRowConfig `json:"rows"`
	AutoPush        bool            `json:"auto_push"`
	LastActivatedAt *time.Time      `json:"last_activated_at,omitempty"`
	LastRestoredAt  *time.Time      `json:"last_restored_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type RequestAutoRule struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	Enabled               bool       `json:"enabled"`
	Priority              int        `json:"priority"`
	Action                string     `json:"action"`     // "approve" | "decline"
	ScopeKind             string     `json:"scope_kind"` // "bin" | "sub_group" | "user" | "profile"
	TargetGroupID         int64      `json:"target_group_id,omitempty"`
	TargetUserID          int        `json:"target_user_id,omitempty"`
	TargetUserIDs         []int      `json:"target_user_ids,omitempty"`
	TargetProfileKeys     []string   `json:"target_profile_keys,omitempty"`
	TargetLabel           string     `json:"target_label,omitempty"`
	MediaType             string     `json:"media_type"` // "any" | "movie" | "series"
	MaxPerWeek            int        `json:"max_per_week"`
	DeclineReason         string     `json:"decline_reason,omitempty"`
	MinYear               int        `json:"min_year,omitempty"`
	MaxYear               int        `json:"max_year,omitempty"`
	MinRating             float64    `json:"min_rating,omitempty"`
	MaxRating             float64    `json:"max_rating,omitempty"`
	MinVoteCount          int        `json:"min_vote_count,omitempty"`
	MinRuntimeMinutes     int        `json:"min_runtime_minutes,omitempty"`
	MaxRuntimeMinutes     int        `json:"max_runtime_minutes,omitempty"`
	MinSeasons            int        `json:"min_seasons,omitempty"`
	MaxSeasons            int        `json:"max_seasons,omitempty"`
	AnimeFilter           string     `json:"anime_filter,omitempty"` // "" | "any" | "only_anime" | "exclude_anime"
	IncludeGenres         []string   `json:"include_genres,omitempty"`
	ExcludeGenres         []string   `json:"exclude_genres,omitempty"`
	IncludeCertifications []string   `json:"include_certifications,omitempty"`
	ExcludeCertifications []string   `json:"exclude_certifications,omitempty"`
	IncludeActors         []string   `json:"include_actors,omitempty"`
	IncludeDirectors      []string   `json:"include_directors,omitempty"`
	IncludeStudios        []string   `json:"include_studios,omitempty"`
	IncludeKeywords       []string   `json:"include_keywords,omitempty"`
	ExcludeKeywords       []string   `json:"exclude_keywords,omitempty"`
	ReleaseStatuses       []string   `json:"release_statuses,omitempty"`
	MatchCount            int        `json:"match_count"`
	LastMatchedAt         *time.Time `json:"last_matched_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type BinDeviceRecord struct {
	Key          string    `json:"key"` // "<userID>:<normalizedFingerprint>"
	UserID       int       `json:"user_id"`
	Username     string    `json:"username"`
	DeviceID     string    `json:"device_id,omitempty"`
	RawName      string    `json:"raw_name"`
	ClientName   string    `json:"client_name,omitempty"`
	Platform     string    `json:"platform,omitempty"`
	Category     string    `json:"category"` // "mobile_tablet" | "tv_living_room" | "web" | "desktop"
	Nickname     string    `json:"nickname,omitempty"`
	Trusted      bool      `json:"trusted"`
	KnownIPs     []string  `json:"known_ips,omitempty"`
	LastIP       string    `json:"last_ip,omitempty"`
	LastLocation string    `json:"last_location,omitempty"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
}

const (
	MaxRewardNotePresets      = 20
	MaxRewardNotePresetLength = 80
)

type ScreenTimeBankConfig struct {
	Enabled               bool     `json:"enabled"`
	RolloverEnabled       bool     `json:"rollover_enabled"`
	MaxRolloverPerDayMins int      `json:"max_rollover_per_day_minutes"` // default 30
	MaxBankBalanceMins    int      `json:"max_bank_balance_minutes"`     // default 180
	RedeemStepMins        int      `json:"redeem_step_minutes"`          // default 15
	RewardNotePresets     []string `json:"reward_note_presets,omitempty"`
}

// NormalizeRewardNotePresets trims whitespace, drops empty entries, caps each
// entry to 80 runes and the list to 20 presets, and deduplicates
// case-insensitively while preserving original casing and order.
func NormalizeRewardNotePresets(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, min(len(in), MaxRewardNotePresets))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if runes := []rune(s); len(runes) > MaxRewardNotePresetLength {
			s = strings.TrimSpace(string(runes[:MaxRewardNotePresetLength]))
			if s == "" {
				continue
			}
		}
		key := strings.ToLower(s)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
		if len(out) >= MaxRewardNotePresets {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type ScreenTimeBankTx struct {
	ID             string    `json:"id"`
	Timestamp      time.Time `json:"timestamp"`
	Kind           string    `json:"kind"` // "deposit" | "deduct" | "rollover" | "redeem"
	Minutes        int       `json:"minutes"`
	BalanceAfter   int       `json:"balance_after"`
	ProfileID      string    `json:"profile_id,omitempty"`
	ProfileName    string    `json:"profile_name,omitempty"`
	Note           string    `json:"note,omitempty"`
	ActorUserID    int       `json:"actor_user_id,omitempty"`
	ActorUsername  string    `json:"actor_username,omitempty"`
	TargetRuleID   string    `json:"target_rule_id,omitempty"`
	TargetRuleName string    `json:"target_rule_name,omitempty"`
}

type MemberScreenTimeBank struct {
	UserID           int                `json:"user_id"`
	Username         string             `json:"username,omitempty"`
	BalanceMinutes   int                `json:"balance_minutes"`
	ProfileBalances  map[string]int     `json:"profile_balances,omitempty"` // keyed by "profile:<profileID>"
	LastRolloverDate string             `json:"last_rollover_date,omitempty"` // "YYYY-MM-DD"
	Transactions     []ScreenTimeBankTx `json:"transactions,omitempty"`
}

type MemberAsk struct {
	ID                 string     `json:"id"` // "ask_<hex>"
	BinID              string     `json:"bin_id"`
	UserID             int        `json:"user_id"`
	Username           string     `json:"username"`
	ProfileID          string     `json:"profile_id,omitempty"`
	ProfileName        string     `json:"profile_name,omitempty"`
	IsPrimaryProfile   bool       `json:"is_primary_profile,omitempty"`
	Kind               string     `json:"kind"`   // "extra_time" | "title_pass" | "reward_request"
	Status             string     `json:"status"` // "pending" | "approved" | "declined"
	RequestedMinutes   int        `json:"requested_minutes,omitempty"`
	TargetRuleID       string     `json:"target_rule_id,omitempty"`
	TargetRuleName     string     `json:"target_rule_name,omitempty"`
	MediaItemID        string     `json:"media_item_id,omitempty"`
	MediaTitle         string     `json:"media_title,omitempty"`
	MediaType          string     `json:"media_type,omitempty"`
	MediaYear          int        `json:"media_year,omitempty"`
	ContentRating      string     `json:"content_rating,omitempty"`
	DurationHours      int        `json:"duration_hours,omitempty"`
	RewardPresetLabel  string     `json:"reward_preset_label,omitempty"`
	RequestedNote      string     `json:"requested_note,omitempty"`
	ApprovedMinutes    int        `json:"approved_minutes,omitempty"`
	CreditedMinutes    int        `json:"credited_minutes,omitempty"`
	Note               string     `json:"note,omitempty"`
	Caveat             string     `json:"caveat,omitempty"`
	ManagerNote        string     `json:"manager_note,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	ResolvedAt         *time.Time `json:"resolved_at,omitempty"`
	ResolvedByUserID   int        `json:"resolved_by_user_id,omitempty"`
	ResolvedByUsername string     `json:"resolved_by_username,omitempty"`
	GrantedPassID      string     `json:"granted_pass_id,omitempty"`
}

type PersonFreeze struct {
	UserID        int       `json:"user_id,omitempty"`
	Until         time.Time `json:"until"`
	Reason        string    `json:"reason,omitempty"`
	ActorUsername string    `json:"actor_username,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	OperationID   string    `json:"operation_id,omitempty"`
}

type QuickActionOpRecord struct {
	OperationID        string    `json:"operation_id"`
	TargetKey          string    `json:"target_key"`
	Action             string    `json:"action"`
	Minutes            int       `json:"minutes,omitempty"`
	AffectedScopeLabel string    `json:"affected_scope_label,omitempty"`
	Message            string    `json:"message,omitempty"`
	Caveat             string    `json:"caveat,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// --- HH-02: Simple Family Routines over Time Controls ---

type RoutineTarget struct {
	UserID      int    `json:"user_id"`
	ProfileID   string `json:"profile_id,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

type FamilyRoutine struct {
	ID                  string          `json:"id"`
	Name                string          `json:"name"`
	Version             int             `json:"version"`
	Enabled             bool            `json:"enabled"`
	Timezone            string          `json:"timezone"`
	Targets             []RoutineTarget `json:"targets"`
	SchoolNights        []int           `json:"school_nights"` // default [0,1,2,3,4] (Sun-Thu)
	WakeTime            string          `json:"wake_time"`     // e.g. "07:00"
	SchoolBedtime       string          `json:"school_bedtime,omitempty"`
	WeekendBedtime      string          `json:"weekend_bedtime,omitempty"`
	DailyLimitMinutes   int             `json:"daily_limit_minutes"`   // 0 = bedtime only
	WeekendLimitMinutes int             `json:"weekend_limit_minutes"` // 0 = same/none
	GraceMinutes        int             `json:"grace_minutes"`         // default 15
	RuleIDs             []string        `json:"rule_ids,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// --- HH-04: Shared Household Approval Inbox, Receipts & In-App Notifications ---

type DecisionReceipt struct {
	ID                string    `json:"id"`
	OperationID       string    `json:"operation_id,omitempty"`
	ItemKind          string    `json:"item_kind"` // "extra_time_ask" | "title_pass_ask" | "media_request"
	ItemID            string    `json:"item_id"`
	Subject           string    `json:"subject"`
	TargetUserID      int       `json:"target_user_id"`
	TargetUsername    string    `json:"target_username,omitempty"`
	TargetProfileID   string    `json:"target_profile_id,omitempty"`
	TargetProfileName string    `json:"target_profile_name,omitempty"`
	Decision          string    `json:"decision"` // "approved" | "preapproved" | "declined" | "cancelled"
	DecidedByUserID   int       `json:"decided_by_user_id"`
	DecidedByUsername string    `json:"decided_by_username"`
	DecidedAt         time.Time `json:"decided_at"`
	ReplyNote         string    `json:"reply_note,omitempty"`
	EffectiveResult   string    `json:"effective_result"`
	Caveat            string    `json:"caveat,omitempty"`
	StillEffective    bool      `json:"still_effective"`
}

type InAppNotification struct {
	ID                 string     `json:"id"`
	BinID              string     `json:"bin_id"`
	DedupeKey          string     `json:"dedupe_key"`
	RecipientUserID    int        `json:"recipient_user_id"`
	RecipientProfileID string     `json:"recipient_profile_id,omitempty"`
	RequiresRole       string     `json:"requires_role,omitempty"` // "" | "helper_or_manager"
	Category           string     `json:"category"`                // "approval_needed" | "request_outcome"
	Title              string     `json:"title"`
	Body               string     `json:"body"`
	LockScreenPreview  string     `json:"lock_screen_preview"`
	DeepLink           string     `json:"deep_link,omitempty"`
	ItemKind           string     `json:"item_kind,omitempty"`
	ItemID             string     `json:"item_id,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	ReadAt             *time.Time `json:"read_at,omitempty"`
}

type NotificationPreferences struct {
	InAppApprovals   bool      `json:"in_app_approvals"`
	RequestOutcomes  bool      `json:"request_outcomes"`
	QuietHoursActive bool      `json:"quiet_hours_active"`
	QuietHoursStart  string    `json:"quiet_hours_start,omitempty"`
	QuietHoursEnd    string    `json:"quiet_hours_end,omitempty"`
	ShowTitlePreview bool      `json:"show_title_preview,omitempty"`
	UpdatedAt        time.Time `json:"updated_at,omitempty"`
}

func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{
		InAppApprovals:   true,
		RequestOutcomes:  true,
		QuietHoursActive: false,
		QuietHoursStart:  "22:00",
		QuietHoursEnd:    "07:00",
		ShowTitlePreview: false,
	}
}

// --- HH-13: Resumable Family Setup & Role-Bound Invite Intent ---

type SetupChecklistState struct {
	Dismissed             bool       `json:"dismissed,omitempty"`
	NoChildRoutinesNeeded bool       `json:"no_child_routines_needed,omitempty"`
	RoutineReviewedAt     *time.Time `json:"routine_reviewed_at,omitempty"`
	FirstApprovalTestedAt *time.Time `json:"first_approval_tested_at,omitempty"`
	UpdatedAt             time.Time  `json:"updated_at,omitempty"`
}

type BinInviteMeta struct {
	InviteID        string     `json:"invite_id"`
	BinID           string     `json:"bin_id"`
	TargetEmail     string     `json:"target_email,omitempty"`
	IntendedRole    string     `json:"intended_role"` // "" | "member" | "helper"
	AccessGroupID   int64      `json:"access_group_id"`
	CreatedByUserID int        `json:"created_by_user_id"`
	CreatedAt       time.Time  `json:"created_at"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	ClaimedAt       *time.Time `json:"claimed_at,omitempty"`
	ClaimedByUserID int        `json:"claimed_by_user_id,omitempty"`
}

// --- HH-18: Durable Scheduled Maintenance Notices ---

type MaintenanceNotice struct {
	ID                string    `json:"id"`
	Revision          int64     `json:"revision"`
	Title             string    `json:"title"`
	Message           string    `json:"message"`
	StartsAt          time.Time `json:"starts_at"`
	EndsAt            time.Time `json:"ends_at"`
	Timezone          string    `json:"timezone"`
	AudienceBinIDs    []string  `json:"audience_bin_ids,omitempty"` // empty = all households
	Status            string    `json:"status"`                     // "scheduled" | "active" | "cancelled"
	CreatedByUsername string    `json:"created_by_username"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// --- HH-19: Date-Bounded Holiday & One-Day Routine Exceptions ---

type RoutineException struct {
	ID                string          `json:"id"`
	OperationID       string          `json:"operation_id,omitempty"`
	Name              string          `json:"name"`
	Targets           []RoutineTarget `json:"targets"`
	Timezone          string          `json:"timezone"`
	StartDate         string          `json:"start_date"` // "YYYY-MM-DD" inclusive
	EndDate           string          `json:"end_date"`   // "YYYY-MM-DD" inclusive
	OverrideSchedule  bool            `json:"override_schedule"`
	WakeTime          string          `json:"wake_time,omitempty"`
	Bedtime           string          `json:"bedtime,omitempty"`
	OverrideBudget    bool            `json:"override_budget"`
	DailyLimitMinutes int             `json:"daily_limit_minutes"`
	UseWeekendRoutine bool            `json:"use_weekend_routine"`
	CreatedByUsername string          `json:"created_by_username"`
	CreatedAt         time.Time       `json:"created_at"`
	CancelledAt       *time.Time      `json:"cancelled_at,omitempty"`
}

// --- HH-20: Bounded Redacted Support Reports ---

type DiagnosticSummary struct {
	CorrelationID          string    `json:"correlation_id"`
	PluginVersion          string    `json:"plugin_version"`
	EvaluatedAt            time.Time `json:"evaluated_at"`
	PolicyStatus           string    `json:"policy_status"`
	PolicyReasonCode       string    `json:"policy_reason_code"`
	PolicyHeadline         string    `json:"policy_headline"`
	Freshness              string    `json:"freshness"`
	ServiceHealthStatus    string    `json:"service_health_status"`
	OptionalDeviceLabel    string    `json:"optional_device_label,omitempty"`
	OptionalTitleLabel     string    `json:"optional_title_label,omitempty"`
	ActiveMaintenanceTitle string    `json:"active_maintenance_title,omitempty"`
}

type SupportReport struct {
	ID                string            `json:"id"`
	IdempotencyKey    string            `json:"idempotency_key,omitempty"`
	BinID             string            `json:"bin_id"`
	BinName           string            `json:"bin_name"`
	ReporterUserID    int               `json:"reporter_user_id"`
	ReporterUsername  string            `json:"reporter_username"`
	ReporterProfileID string            `json:"reporter_profile_id,omitempty"`
	ReporterProfile   string            `json:"reporter_profile_name,omitempty"`
	Description       string            `json:"description,omitempty"`
	Diagnostic        DiagnosticSummary `json:"diagnostic"`
	Status            string            `json:"status"` // "open" | "acknowledged"
	CreatedAt         time.Time         `json:"created_at"`
}

// --- HH-03 & HH-09: Bounded Playback Exceptions & Movie Night Events ---

type FinishCurrentItemException struct {
	ID                string     `json:"id"`
	OperationID       string     `json:"operation_id,omitempty"`
	BinID             string     `json:"bin_id"`
	UserID            int        `json:"user_id"`
	Username          string     `json:"username,omitempty"`
	ProfileID         string     `json:"profile_id,omitempty"`
	ProfileName       string     `json:"profile_name,omitempty"`
	MediaItemID       string     `json:"media_item_id"`
	MediaTitle        string     `json:"media_title,omitempty"`
	SessionID         string     `json:"session_id,omitempty"`
	DeviceID          string     `json:"device_id,omitempty"`
	PlaybackLineageID string     `json:"playback_lineage_id,omitempty"`
	Status            string     `json:"status"` // "active" | "consumed" | "revoked" | "expired"
	GrantedByUserID   int        `json:"granted_by_user_id"`
	GrantedByUsername string     `json:"granted_by_username"`
	GrantedAt         time.Time  `json:"granted_at"`
	MaxEndAt          time.Time  `json:"max_end_at"`
	ConsumedAt        *time.Time `json:"consumed_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	RevokedByUsername string     `json:"revoked_by_username,omitempty"`
}

type MovieNightRecipient struct {
	UserID        int    `json:"user_id"`
	Username      string `json:"username,omitempty"`
	ProfileID     string `json:"profile_id,omitempty"`
	ProfileName   string `json:"profile_name,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	TimeRelaxed   bool   `json:"time_relaxed"`
	TitleUnlocked bool   `json:"title_unlocked"`
	TimedPassID   string `json:"timed_pass_id,omitempty"`
	Status        string `json:"status"` // "active" | "failed" | "revoked" | "expired"
	Error         string `json:"error,omitempty"`
}

type MovieNightEvent struct {
	ID                string                `json:"id"`
	OperationID       string                `json:"operation_id,omitempty"`
	BinID             string                `json:"bin_id"`
	Title             string                `json:"title"`
	MediaItemID       string                `json:"media_item_id"`
	MediaTitle        string                `json:"media_title"`
	MediaType         string                `json:"media_type,omitempty"`
	ContentRating     string                `json:"content_rating,omitempty"`
	UnlockTitle       bool                  `json:"unlock_title"`
	Timezone          string                `json:"timezone"`
	StartsAt          time.Time             `json:"starts_at"`
	EndsAt            time.Time             `json:"ends_at"`
	Status            string                `json:"status"` // "active" | "ended" | "cancelled"
	Recipients        []MovieNightRecipient `json:"recipients"`
	CreatedByUserID   int                   `json:"created_by_user_id"`
	CreatedByUsername string                `json:"created_by_username"`
	CreatedAt         time.Time             `json:"created_at"`
	EndedAt           *time.Time            `json:"ended_at,omitempty"`
	EndedByUsername   string                `json:"ended_by_username,omitempty"`
}

// --- HH-05: Durable Media-Request Follow Subscriptions ---

type RequestSubscription struct {
	ID                string     `json:"id"`
	RequestID         string     `json:"request_id,omitempty"`
	CanonicalMediaKey string     `json:"canonical_media_key"` // e.g. "movie:603" | "series:1399" | "req:<id>"
	MediaType         string     `json:"media_type,omitempty"`
	Title             string     `json:"title,omitempty"`
	SeasonScope       string     `json:"season_scope,omitempty"` // e.g. "" | "all" | "S1,S2"
	UserID            int        `json:"user_id"`
	ProfileID         string     `json:"profile_id,omitempty"`
	ProfileName       string     `json:"profile_name,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	NotifiedReadyAt   *time.Time `json:"notified_ready_at,omitempty"`
	LastKnownStage    string     `json:"last_known_stage,omitempty"`
}

// AppendApprovalReceipt prepends a durable DecisionReceipt to bin.ApprovalReceipts
// (replacing any prior entry for the same ItemKind+ItemID if present) and caps
// retention to maxApprovalReceipts.
func AppendApprovalReceipt(b *Bin, r DecisionReceipt) DecisionReceipt {
	if b == nil {
		return r
	}
	if strings.TrimSpace(r.ID) == "" {
		r.ID = NewDecisionReceiptID()
	}
	if r.DecidedAt.IsZero() {
		r.DecidedAt = time.Now().UTC()
	} else {
		r.DecidedAt = r.DecidedAt.UTC()
	}
	kept := make([]DecisionReceipt, 0, min(len(b.ApprovalReceipts)+1, maxApprovalReceipts))
	kept = append(kept, r)
	for _, existing := range b.ApprovalReceipts {
		if existing.ItemKind == r.ItemKind && existing.ItemID == r.ItemID && r.ItemID != "" {
			continue
		}
		kept = append(kept, existing)
		if len(kept) >= maxApprovalReceipts {
			break
		}
	}
	b.ApprovalReceipts = kept
	return r
}

// EnqueueInAppNotification prepends a notification into bin.InAppNotifications
// deduplicated strictly by (RecipientUserID, DedupeKey) so retries and duplicate
// deliveries yield at most one visible notification per recipient/event.
func EnqueueInAppNotification(b *Bin, n InAppNotification) bool {
	if b == nil || n.RecipientUserID <= 0 {
		return false
	}
	n.DedupeKey = strings.TrimSpace(n.DedupeKey)
	if n.DedupeKey != "" {
		for _, ex := range b.InAppNotifications {
			if ex.RecipientUserID == n.RecipientUserID && ex.DedupeKey == n.DedupeKey {
				return false
			}
		}
	}
	if strings.TrimSpace(n.ID) == "" {
		n.ID = NewNotificationID()
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	} else {
		n.CreatedAt = n.CreatedAt.UTC()
	}
	if strings.TrimSpace(n.BinID) == "" {
		n.BinID = b.ID
	}
	next := make([]InAppNotification, 0, min(len(b.InAppNotifications)+1, maxBinNotifications))
	next = append(next, n)
	next = append(next, b.InAppNotifications...)
	if len(next) > maxBinNotifications {
		next = next[:maxBinNotifications]
	}
	b.InAppNotifications = next
	return true
}

// PersonTargetKey returns the canonical override key for a person:
// "profile:<profileID>" when a profile ID is present, or "user:<userID>" otherwise.
func PersonTargetKey(userID int, profileID string) string {
	if pid := strings.TrimSpace(profileID); pid != "" {
		return "profile:" + pid
	}
	return fmt.Sprintf("user:%d", userID)
}

// PruneBinPersonOverrides removes stale PersonBonuses (>7 days old), expired
// PersonFreezes, and stale RecentQuickOps (>24 hours old or >100 entries).
// Returns true if any entry was removed.
func PruneBinPersonOverrides(b *Bin, now time.Time) bool {
	if b == nil {
		return false
	}
	nowUTC := now.UTC()
	cutoffDay := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -7)
	changed := false

	for targetKey, byDay := range b.PersonBonuses {
		for dayKey, mins := range byDay {
			parsed, err := time.Parse("2006-01-02", strings.TrimSpace(dayKey))
			if err != nil || parsed.Before(cutoffDay) || mins == 0 {
				delete(byDay, dayKey)
				changed = true
			}
		}
		if len(byDay) == 0 {
			delete(b.PersonBonuses, targetKey)
			changed = true
		}
	}
	if len(b.PersonBonuses) == 0 && b.PersonBonuses != nil {
		b.PersonBonuses = nil
		changed = true
	}

	for targetKey, fr := range b.PersonFreezes {
		if fr.Until.IsZero() || !nowUTC.Before(fr.Until) {
			delete(b.PersonFreezes, targetKey)
			changed = true
		}
	}
	if len(b.PersonFreezes) == 0 && b.PersonFreezes != nil {
		b.PersonFreezes = nil
		changed = true
	}

	if len(b.RecentQuickOps) > 0 {
		opCutoff := nowUTC.Add(-24 * time.Hour)
		kept := make([]QuickActionOpRecord, 0, len(b.RecentQuickOps))
		for _, op := range b.RecentQuickOps {
			if strings.TrimSpace(op.OperationID) == "" || op.CreatedAt.Before(opCutoff) {
				changed = true
				continue
			}
			kept = append(kept, op)
		}
		if len(kept) > 100 {
			kept = kept[len(kept)-100:]
			changed = true
		}
		if len(kept) == 0 {
			b.RecentQuickOps = nil
		} else {
			b.RecentQuickOps = kept
		}
	}

	return changed
}

type Bin struct {
	ID                     string                       `json:"id"`
	Revision               int64                        `json:"revision,omitempty"`
	TemplateID             string                       `json:"template_id,omitempty"`
	Name                   string                       `json:"name"`
	Description            string                       `json:"description"`
	AccessGroupID          int64                        `json:"access_group_id"`
	ManagerUserIDs         []int                        `json:"manager_user_ids"`
	ManagerRoles           map[int]string               `json:"manager_roles,omitempty"` // userID -> "manager" | "helper"
	ProtectedManagerIDs    []int                        `json:"protected_manager_ids,omitempty"`
	MaxAccounts            int                          `json:"max_accounts"`
	BudgetMode             string                       `json:"budget_mode"`
	AllowSubBins           bool                         `json:"allow_sub_bins"`
	AllowSharedCollections bool                         `json:"allow_shared_collections"`
	AllowHomeLayout        bool                         `json:"allow_home_layout"`
	AllowStopStreams       bool                         `json:"allow_stop_streams"`
	AllowRequestModeration bool                         `json:"allow_request_moderation"`
	AllowInsights          bool                         `json:"allow_insights"`
	InsightsConfigured     bool                         `json:"insights_configured,omitempty"`
	HistoryFailurePolicy   string                       `json:"history_failure_policy,omitempty"` // "preserve_last_known" | "fail_closed"
	AutoApplyHomeLayout    bool                         `json:"auto_apply_home_layout"`
	DormantAutoDisableDays int                          `json:"dormant_auto_disable_days,omitempty"`
	MemberLifecycles       map[int]MemberLifecycle      `json:"member_lifecycles,omitempty"`
	HomeLayout             []HomeRowConfig              `json:"home_layout"`
	HomeApplyMode          string                       `json:"home_apply_mode,omitempty"`       // "once" | "always"
	HomeProfileScope       string                       `json:"home_profile_scope,omitempty"`    // "primary" | "all" | "child" | "adult"
	AppliedHomeUsers       map[int]string               `json:"applied_home_users,omitempty"`    // userID -> RFC3339
	AppliedHomeProfiles    map[string]string            `json:"applied_home_profiles,omitempty"` // "<uid>:<profileID>" -> RFC3339
	ScopedHomeLayouts      []ScopedHomeLayout           `json:"scoped_home_layouts,omitempty"`
	ScheduledHomeLayouts   []ScheduledHomeLayout        `json:"scheduled_home_layouts,omitempty"`
	ActiveHomeScheduleID   string                       `json:"active_home_schedule_id,omitempty"`
	SavedDefaultHomeLayout []HomeRowConfig              `json:"saved_default_home_layout,omitempty"`
	Onboarding             BinOnboardingConfig          `json:"onboarding,omitempty"`
	SubBinOnboardings      map[int64]BinOnboardingConfig `json:"sub_bin_onboardings,omitempty"` // subGroupID -> override
	OnboardingCompleted    map[int]string               `json:"onboarding_completed,omitempty"` // userID -> RFC3339
	RequestAutoRules       []RequestAutoRule            `json:"request_auto_rules,omitempty"`
	InviteCodeIDs          []string                     `json:"invite_code_ids,omitempty"`
	Contention             BinContentionStats           `json:"contention,omitempty"`
	Webhook                BinWebhookConfig             `json:"webhook,omitempty"`
	WebhookDestinations    []BinWebhookDestination      `json:"webhook_destinations,omitempty"`
	KnownDevices           map[string]BinDeviceRecord   `json:"known_devices,omitempty"`
	NewDeviceAlertsEnabled bool                         `json:"new_device_alerts_enabled,omitempty"`
	AlertOnNewIP           bool                         `json:"alert_on_new_ip,omitempty"`
	DevicesBaselineReady   bool                         `json:"devices_baseline_ready,omitempty"`
	TimeBankConfig         ScreenTimeBankConfig         `json:"time_bank_config,omitempty"`
	TimeBanks              map[int]MemberScreenTimeBank `json:"time_banks,omitempty"`
	MemberAsks             []MemberAsk                  `json:"member_asks,omitempty"`
	PersonBonuses          map[string]map[string]int    `json:"person_bonuses,omitempty"`
	PersonFreezes          map[string]PersonFreeze      `json:"person_freezes,omitempty"`
	RecentQuickOps         []QuickActionOpRecord        `json:"recent_quick_ops,omitempty"`
	FamilyRoutines         []FamilyRoutine              `json:"family_routines,omitempty"`
	RoutineExceptions      []RoutineException           `json:"routine_exceptions,omitempty"`
	FinishExceptions       []FinishCurrentItemException `json:"finish_exceptions,omitempty"`
	MovieNights            []MovieNightEvent            `json:"movie_nights,omitempty"`
	ApprovalReceipts       []DecisionReceipt            `json:"approval_receipts,omitempty"`
	InAppNotifications     []InAppNotification          `json:"in_app_notifications,omitempty"`
	RequestSubscriptions   []RequestSubscription        `json:"request_subscriptions,omitempty"`
	RequestModerationMode  string                       `json:"request_moderation_mode,omitempty"`
	SetupChecklist         SetupChecklistState          `json:"setup_checklist,omitempty"`
	InviteMeta             map[string]BinInviteMeta     `json:"invite_meta,omitempty"`
	CreatedAt              time.Time                    `json:"created_at"`
	UpdatedAt              time.Time                    `json:"updated_at"`
}

func (p Bin) EffectiveRequestModerationMode() string {
	if strings.EqualFold(strings.TrimSpace(p.RequestModerationMode), RequestModerationModeTwoStage) {
		return RequestModerationModeTwoStage
	}
	return RequestModerationModeDirect
}

func (p Bin) RoleForUser(userID int) string {
	if !slices.Contains(p.ManagerUserIDs, userID) {
		return ""
	}
	if p.ManagerRoles != nil {
		if strings.EqualFold(strings.TrimSpace(p.ManagerRoles[userID]), ManagerRoleHelper) {
			return ManagerRoleHelper
		}
	}
	return ManagerRoleFull
}

func (p Bin) IsFullManager(userID int) bool {
	return p.RoleForUser(userID) == ManagerRoleFull
}

func (p Bin) IsHelper(userID int) bool {
	return p.RoleForUser(userID) == ManagerRoleHelper
}

func (p Bin) EffectiveHistoryFailurePolicy() string {
	if strings.EqualFold(strings.TrimSpace(p.HistoryFailurePolicy), HistoryFailurePolicyFailClosed) {
		return HistoryFailurePolicyFailClosed
	}
	return HistoryFailurePolicyPreserve
}

type BinTemplate struct {
	ID                            string    `json:"id"`
	Name                          string    `json:"name"`
	Description                   string    `json:"description"`
	MaxAccounts                   int       `json:"max_accounts"`
	BudgetMode                    string    `json:"budget_mode"`
	AllowSubBins                  bool      `json:"allow_sub_bins"`
	AllowSharedCollections        bool      `json:"allow_shared_collections"`
	AllowHomeLayout               bool      `json:"allow_home_layout"`
	AllowStopStreams              bool      `json:"allow_stop_streams"`
	AllowRequestModeration        bool      `json:"allow_request_moderation"`
	AllowInsights                 bool      `json:"allow_insights"`
	InsightsConfigured            bool      `json:"insights_configured,omitempty"`
	AutoApplyHomeLayout           bool      `json:"auto_apply_home_layout"`
	DormantAutoDisableDays        int       `json:"dormant_auto_disable_days,omitempty"`
	RecommendedGroupMaxStreams    int       `json:"recommended_group_max_streams,omitempty"`
	RecommendedGroupMaxTranscodes int       `json:"recommended_group_max_transcodes,omitempty"`
	CreatedAt                     time.Time `json:"created_at"`
	UpdatedAt                     time.Time `json:"updated_at"`
}

type SkippedCollectionItem struct {
	ItemID string `json:"item_id"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type MirrorState struct {
	UserID             int                     `json:"user_id"`
	Username           string                  `json:"username"`
	ProfileID          string                  `json:"profile_id"`
	ProfileName        string                  `json:"profile_name"`
	CollectionID       string                  `json:"collection_id"`
	SyncedItems        int                     `json:"synced_items"`
	FilteredItems      int                     `json:"filtered_items"`
	SkippedItems       []SkippedCollectionItem `json:"skipped_items,omitempty"`
	ContentFingerprint string                  `json:"content_fingerprint,omitempty"`
	LastSyncedAt       time.Time               `json:"last_synced_at"`
	LastError          string                  `json:"last_error,omitempty"`
	LastErrorAt        *time.Time              `json:"last_error_at,omitempty"`
}

type SharedCollectionSyncSummary struct {
	TotalTargets   int       `json:"total_targets"`
	SyncedMirrors  int       `json:"synced_mirrors"`
	SkippedMirrors int       `json:"skipped_mirrors"`
	FailedMirrors  int       `json:"failed_mirrors"`
	PartialFailure bool      `json:"partial_failure"`
	LastError      string    `json:"last_error,omitempty"`
	LastSyncedAt   time.Time `json:"last_synced_at"`
}

type PendingMirrorCleanup struct {
	ID                 string     `json:"id"`
	BinID              string     `json:"bin_id"`
	OriginalGroupID    int64      `json:"original_group_id,omitempty"`
	CollectionID       string     `json:"collection_id"`
	CollectionTitle    string     `json:"collection_title,omitempty"`
	UserID             int        `json:"user_id"`
	Username           string     `json:"username,omitempty"`
	ProfileID          string     `json:"profile_id"`
	RemoteCollectionID string     `json:"remote_collection_id"`
	Reason             string     `json:"reason,omitempty"` // "retargeted" | "collection_deleted" | "collection_unshared" | "bin_deleted"
	CreatedAt          time.Time  `json:"created_at"`
	LastAttemptAt      *time.Time `json:"last_attempt_at,omitempty"`
	LastError          string     `json:"last_error,omitempty"`
	Attempts           int        `json:"attempts,omitempty"`
}

type SharedCollection struct {
	ID                 string                       `json:"id"`
	BinID              string                       `json:"bin_id"`
	Title              string                       `json:"title"`
	Description        string                       `json:"description"`
	ItemIDs            []string                     `json:"item_ids"`
	TargetSubGroupIDs  []int64                      `json:"target_sub_group_ids,omitempty"`
	TargetProfileMode  string                       `json:"target_profile_mode,omitempty"` // "primary" | "all" | "child" | "specific"
	TargetProfileKeys  []string                     `json:"target_profile_keys,omitempty"` // "<userID>:<profileID>"
	PinToHome          bool                         `json:"pin_to_home"`
	SourceUserID       int                          `json:"source_user_id,omitempty"`
	SourceUsername     string                       `json:"source_username,omitempty"`
	SourceProfileID    string                       `json:"source_profile_id,omitempty"`
	SourceCollectionID string                       `json:"source_collection_id,omitempty"`
	CollectionType     string                       `json:"collection_type,omitempty"`
	Mirrors            map[string]MirrorState       `json:"mirrors,omitempty"` // key: "<userID>:<profileID>"
	LastSyncSummary    *SharedCollectionSyncSummary `json:"last_sync_summary,omitempty"`
	CreatedAt          time.Time                    `json:"created_at"`
	UpdatedAt          time.Time                    `json:"updated_at"`
}

type ScheduleWindow struct {
	Days      []int  `json:"days"`       // 0=Sun .. 6=Sat
	StartTime string `json:"start_time"` // "HH:MM" 24h
	EndTime   string `json:"end_time"`   // "HH:MM" 24h
}

type TimeAdjustmentEntry struct {
	ID            string    `json:"id"`
	Timestamp     time.Time `json:"timestamp"`
	Date          string    `json:"date"`
	Minutes       int       `json:"minutes"`
	ResultBonus   int       `json:"result_bonus"`
	Reset         bool      `json:"reset,omitempty"`
	Note          string    `json:"note,omitempty"`
	ActorUserID   int       `json:"actor_user_id"`
	ActorUsername string    `json:"actor_username"`
}

type TimeRule struct {
	ID                    string                `json:"id"`
	BinID                 string                `json:"bin_id"`
	Name                  string                `json:"name"`
	ManagedByRoutineID    string                `json:"managed_by_routine_id,omitempty"`
	ManagedRoutineVersion int                   `json:"managed_routine_version,omitempty"`
	Enabled               bool                  `json:"enabled"`
	Timezone              string                `json:"timezone"`
	ScopeKind             string                `json:"scope_kind"` // "bin" | "sub_group" | "user" | "profile"
	TargetGroupID         int64                 `json:"target_group_id,omitempty"`
	TargetUserID          int                   `json:"target_user_id,omitempty"`
	TargetProfileID       string                `json:"target_profile_id,omitempty"`
	TargetLabel           string                `json:"target_label,omitempty"`
	EnforcementMode       string                `json:"enforcement_mode,omitempty"`   // "stop_all" | "transcode_only"
	DeviceFilterMode      string                `json:"device_filter_mode,omitempty"` // "any" | "include" | "exclude"
	DeviceCategories      []string              `json:"device_categories,omitempty"`  // "mobile_tablet" | "tv_living_room" | "web" | "desktop"
	DevicePatterns        []string              `json:"device_patterns,omitempty"`    // case-insensitive patterns matched against device/client/platform/nickname
	AllowedWindows        []ScheduleWindow      `json:"allowed_windows"`
	DailyLimitMinutes     int                   `json:"daily_limit_minutes"`
	WeekendLimitMinutes   int                   `json:"weekend_limit_minutes"`
	WeeklyLimitMinutes    int                   `json:"weekly_limit_minutes"`
	WarnMilestonesMinutes []int                 `json:"warn_milestones_minutes"`
	FinishEpisodeGraceMin int                   `json:"finish_episode_grace_minutes"`
	FrozenUntil           *time.Time            `json:"frozen_until,omitempty"`
	FreezeReason          string                `json:"freeze_reason,omitempty"`
	BonusDate             string                `json:"bonus_date,omitempty"`
	BonusMinutes          int                   `json:"bonus_minutes,omitempty"`
	Adjustments           []TimeAdjustmentEntry `json:"adjustments,omitempty"`
	CreatedAt             time.Time             `json:"created_at"`
	UpdatedAt             time.Time             `json:"updated_at"`
}

type AuditEntry struct {
	ID            string    `json:"id"`
	OperationID   string    `json:"operation_id,omitempty"`
	Timestamp     time.Time `json:"timestamp"`
	BinID         string    `json:"bin_id"`
	BinName       string    `json:"bin_name,omitempty"`
	ActorUserID   int       `json:"actor_user_id"`
	ActorUsername string    `json:"actor_username"`
	Action        string    `json:"action"`
	Target        string    `json:"target"`
	Detail        string    `json:"detail"`
}

// State is the full persistent state committed atomically by Store.
type State struct {
	Bins                  []Bin                    `json:"bins"`
	BinTemplates          []BinTemplate            `json:"bin_templates,omitempty"`
	Collections           []SharedCollection       `json:"collections"`
	TimeRules             []TimeRule               `json:"time_rules,omitempty"`
	TimedPasses           []TimedPass              `json:"timed_passes,omitempty"`
	PendingGuests         []PendingGuestIntent     `json:"pending_guests,omitempty"`
	DetachedLifecycles    []DetachedGuestLifecycle `json:"detached_lifecycles,omitempty"`
	PendingMirrorCleanups []PendingMirrorCleanup          `json:"pending_mirror_cleanups,omitempty"`
	MaintenanceNotices    []MaintenanceNotice             `json:"maintenance_notices,omitempty"`
	SupportReports        []SupportReport                 `json:"support_reports,omitempty"`
	UserNotificationPrefs map[int]NotificationPreferences `json:"user_notification_prefs,omitempty"`
	Terminology           TerminologyConfig               `json:"terminology,omitempty"`
	Audit                 []AuditEntry                    `json:"audit"`
}

// AppendAudit prepends a normalized audit entry to st.Audit within a BatchUpdate.
func (st *State) AppendAudit(entry AuditEntry) {
	entry.ID = newID("aud")
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	} else {
		entry.Timestamp = entry.Timestamp.UTC()
	}
	if strings.TrimSpace(entry.BinName) == "" {
		if entry.BinID == "owner" {
			entry.BinName = "Owner / Templates"
		} else {
			for _, p := range st.Bins {
				if p.ID == entry.BinID {
					entry.BinName = p.Name
					break
				}
			}
		}
	}
	next := make([]AuditEntry, 0, min(len(st.Audit)+1, maxAuditEntries))
	next = append(next, entry)
	next = append(next, st.Audit...)
	if len(next) > maxAuditEntries {
		next = next[:maxAuditEntries]
	}
	st.Audit = next
}

// UpsertPendingMirrorCleanup inserts or updates a cleanup tombstone inside a BatchUpdate,
// deduplicating by (UserID, ProfileID, RemoteCollectionID).
func (st *State) UpsertPendingMirrorCleanup(c PendingMirrorCleanup) {
	cp := clonePendingMirrorCleanup(c)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewMirrorCleanupID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	for i := range st.PendingMirrorCleanups {
		ex := st.PendingMirrorCleanups[i]
		if ex.ID == cp.ID || (ex.UserID == cp.UserID && ex.ProfileID == cp.ProfileID && ex.RemoteCollectionID == cp.RemoteCollectionID) {
			cp.ID = ex.ID
			if !ex.CreatedAt.IsZero() {
				cp.CreatedAt = ex.CreatedAt
			}
			st.PendingMirrorCleanups[i] = cp
			return
		}
	}
	st.PendingMirrorCleanups = append(st.PendingMirrorCleanups, cp)
}

// PersistHooks allows tests to observe exact durability call ordering and
// inject write, file-sync, rename, or parent-directory-sync failures.
type PersistHooks struct {
	WriteFile func(f *os.File, data []byte) error
	FileSync  func(f *os.File) error
	Rename    func(oldPath, newPath string) error
	DirSync   func(dir string) error
}

// Store provides thread-safe, atomic JSON persistence for Bins with in-memory
// secondary indexes and transactional batch updates.
type Store struct {
	mu     sync.RWMutex
	termMu sync.RWMutex
	path   string
	state  State
	hooks  PersistHooks

	// Dedicated snapshot of TerminologyConfig guarded by termMu so read-only
	// GetTerminology() calls can NEVER deadlock when invoked from inside a
	// Store write callback (UpdateBin / BatchUpdate / RedeemTimeBankAtomic).
	terminology TerminologyConfig

	// Secondary lookup indexes maintained atomically under mu.
	binByID       map[string]int
	binByGroupID  map[int64]int
	colByID       map[string]int
	timeRuleByID  map[string]int
	timedPassByID map[string]int
}

// SetPersistHooks configures optional persistence hooks for testing crash
// durability ordering and persistence failure handling.
func (s *Store) SetPersistHooks(h PersistHooks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = h
}

func isDirUnavailableErr(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EROFS)
}

func probeDirWritable(dataDir string) error {
	f, err := os.CreateTemp(dataDir, ".bins.probe.*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

func defaultSyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %q for sync: %w", dir, err)
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return fmt.Errorf("sync dir %q: %w", dir, syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close dir %q after sync: %w", dir, closeErr)
	}
	return nil
}

func Open(dataDir string) (*Store, error) {
	if dataDir == "" {
		dataDir = "/var/lib/silo/silo-bins"
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		if isDirUnavailableErr(err) {
			return nil, fmt.Errorf("create bins data dir %q: %w: %w", dataDir, ErrDataDirUnavailable, err)
		}
		return nil, fmt.Errorf("create bins data dir %q: %w", dataDir, err)
	}
	s := &Store{path: filepath.Join(dataDir, "bins.json")}
	if raw, err := os.ReadFile(s.path); err == nil {
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &s.state); err != nil {
				return nil, fmt.Errorf("decode %q: %w: %w", s.path, ErrCorruptState, err)
			}
			for i := range s.state.Bins {
				s.state.Bins[i] = normalizeBin(s.state.Bins[i])
			}
			for i := range s.state.Collections {
				s.state.Collections[i] = cloneCollection(s.state.Collections[i])
			}
			for i := range s.state.BinTemplates {
				if !s.state.BinTemplates[i].InsightsConfigured {
					s.state.BinTemplates[i].AllowInsights = true
					s.state.BinTemplates[i].InsightsConfigured = true
				}
			}
			for i := range s.state.PendingMirrorCleanups {
				s.state.PendingMirrorCleanups[i] = clonePendingMirrorCleanup(s.state.PendingMirrorCleanups[i])
			}
			for i := range s.state.MaintenanceNotices {
				s.state.MaintenanceNotices[i] = cloneMaintenanceNotice(s.state.MaintenanceNotices[i])
			}
			for i := range s.state.SupportReports {
				s.state.SupportReports[i] = cloneSupportReport(s.state.SupportReports[i])
			}
			s.state.Terminology = NormalizeTerminologyConfig(s.state.Terminology)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if probeErr := probeDirWritable(dataDir); probeErr != nil {
			if isDirUnavailableErr(probeErr) {
				return nil, fmt.Errorf("bins data dir %q is not writable: %w: %w", dataDir, ErrDataDirUnavailable, probeErr)
			}
			return nil, fmt.Errorf("bins data dir %q is not writable: %w", dataDir, probeErr)
		}
	} else {
		return nil, fmt.Errorf("read %q: %w", s.path, err)
	}
	s.state.Terminology = NormalizeTerminologyConfig(s.state.Terminology)
	s.setTerminologySnapshot(s.state.Terminology)
	s.rebuildIndexesLocked()
	return s, nil
}

func (s *Store) rebuildIndexesLocked() {
	s.binByID = make(map[string]int, len(s.state.Bins))
	s.binByGroupID = make(map[int64]int, len(s.state.Bins))
	for i, b := range s.state.Bins {
		s.binByID[b.ID] = i
		if b.AccessGroupID > 0 {
			s.binByGroupID[b.AccessGroupID] = i
		}
	}
	s.colByID = make(map[string]int, len(s.state.Collections))
	for i, c := range s.state.Collections {
		s.colByID[c.ID] = i
	}
	s.timeRuleByID = make(map[string]int, len(s.state.TimeRules))
	for i, r := range s.state.TimeRules {
		s.timeRuleByID[r.ID] = i
	}
	s.timedPassByID = make(map[string]int, len(s.state.TimedPasses))
	for i, p := range s.state.TimedPasses {
		s.timedPassByID[p.ID] = i
	}
}

func (s *Store) bumpBinRevisionLocked(binID string) (int, int64) {
	idx, ok := s.binByID[binID]
	if !ok || idx < 0 || idx >= len(s.state.Bins) {
		return -1, 0
	}
	prev := s.state.Bins[idx].Revision
	s.state.Bins[idx].Revision++
	return idx, prev
}

// saveLocked persists state atomically with full crash durability on POSIX
// filesystems: compact JSON encode -> write temp file -> fsync temp file ->
// close -> atomic rename -> fsync parent directory.
func (s *Store) saveLocked() error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	f, err := os.CreateTemp(dir, ".bins.json.tmp.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if s.hooks.WriteFile != nil {
		if err := s.hooks.WriteFile(f, raw); err != nil {
			cleanup()
			return err
		}
	} else if _, err := f.Write(raw); err != nil {
		cleanup()
		return err
	}
	if s.hooks.FileSync != nil {
		if err := s.hooks.FileSync(f); err != nil {
			cleanup()
			return err
		}
	} else if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if s.hooks.Rename != nil {
		if err := s.hooks.Rename(tmp, s.path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	} else if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if s.hooks.DirSync != nil {
		if err := s.hooks.DirSync(dir); err != nil {
			return err
		}
	} else if err := defaultSyncDir(dir); err != nil {
		return err
	}
	return nil
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func NewAdjustmentID() string {
	return newID("adj")
}

func NewHomeScheduleID() string {
	return newID("hsch")
}

func NewScopedHomeLayoutID() string {
	return newID("hl")
}

func NewRequestRuleID() string {
	return newID("rrule")
}

func NewWebhookDestinationID() string {
	return newID("wh")
}

func NewMemberAskID() string {
	return newID("ask")
}

func NewTimeBankTxID() string {
	return newID("tbtx")
}

func NewTimedPassID() string {
	return newID("pass")
}

func NewOperationID() string {
	return newID("op")
}

func NewPendingGuestID() string {
	return newID("pg")
}

func NewDetachedLifecycleID() string {
	return newID("dlc")
}

func NewMirrorCleanupID() string {
	return newID("mcln")
}

func NewFamilyRoutineID() string {
	return newID("fr")
}

func NewDecisionReceiptID() string {
	return newID("rcpt")
}

func NewNotificationID() string {
	return newID("ntf")
}

func NewRequestSubscriptionID() string {
	return newID("rsub")
}

func NewMaintenanceNoticeID() string {
	return newID("mnt")
}

func NewRoutineExceptionID() string {
	return newID("rexc")
}

func NewSupportReportID() string {
	return newID("sup")
}

func NewFinishExceptionID() string {
	return newID("fex")
}

func NewMovieNightID() string {
	return newID("mvn")
}

func cloneMaintenanceNotice(n MaintenanceNotice) MaintenanceNotice {
	n.Title = strings.TrimSpace(n.Title)
	n.Message = strings.TrimSpace(n.Message)
	if strings.TrimSpace(n.Timezone) == "" {
		n.Timezone = "UTC"
	} else {
		n.Timezone = strings.TrimSpace(n.Timezone)
	}
	if n.Revision <= 0 {
		n.Revision = 1
	}
	n.AudienceBinIDs = slices.Clone(n.AudienceBinIDs)
	return n
}

func cloneSupportReport(r SupportReport) SupportReport {
	r.Description = strings.TrimSpace(r.Description)
	if strings.TrimSpace(r.Status) == "" {
		r.Status = "open"
	}
	return r
}

func cloneRoutineException(e RoutineException) RoutineException {
	e.Name = strings.TrimSpace(e.Name)
	if strings.TrimSpace(e.Timezone) == "" {
		e.Timezone = "UTC"
	} else {
		e.Timezone = strings.TrimSpace(e.Timezone)
	}
	e.StartDate = strings.TrimSpace(e.StartDate)
	e.EndDate = strings.TrimSpace(e.EndDate)
	e.WakeTime = strings.TrimSpace(e.WakeTime)
	e.Bedtime = strings.TrimSpace(e.Bedtime)
	e.Targets = slices.Clone(e.Targets)
	e.CancelledAt = cloneTimePtr(e.CancelledAt)
	return e
}

func cloneFinishException(f FinishCurrentItemException) FinishCurrentItemException {
	f.ConsumedAt = cloneTimePtr(f.ConsumedAt)
	f.RevokedAt = cloneTimePtr(f.RevokedAt)
	return f
}

func cloneMovieNightEvent(m MovieNightEvent) MovieNightEvent {
	m.Recipients = slices.Clone(m.Recipients)
	m.EndedAt = cloneTimePtr(m.EndedAt)
	if strings.TrimSpace(m.Timezone) == "" {
		m.Timezone = "UTC"
	}
	return m
}

func clonePendingMirrorCleanup(c PendingMirrorCleanup) PendingMirrorCleanup {
	c.LastAttemptAt = cloneTimePtr(c.LastAttemptAt)
	return c
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneMemberLifecycle(lc MemberLifecycle) MemberLifecycle {
	lc.ExpiresAt = cloneTimePtr(lc.ExpiresAt)
	lc.ExpiredAt = cloneTimePtr(lc.ExpiredAt)
	lc.DormantAt = cloneTimePtr(lc.DormantAt)
	lc.ReenabledAt = cloneTimePtr(lc.ReenabledAt)
	return lc
}

func cloneTimedPass(p TimedPass) TimedPass {
	p.Overrides.AddLibraryIDs = slices.Clone(p.Overrides.AddLibraryIDs)
	p.Overrides.AddLibraryNames = slices.Clone(p.Overrides.AddLibraryNames)
	p.Overrides.TranscodeAllowed = cloneBoolPtr(p.Overrides.TranscodeAllowed)
	p.Overrides.DownloadAllowed = cloneBoolPtr(p.Overrides.DownloadAllowed)
	p.Overrides.RequestsAllowed = cloneBoolPtr(p.Overrides.RequestsAllowed)
	p.Overrides.MaxStreams = cloneIntPtr(p.Overrides.MaxStreams)
	p.Overrides.MaxTranscodes = cloneIntPtr(p.Overrides.MaxTranscodes)
	p.Overrides.StreamPriority = cloneIntPtr(p.Overrides.StreamPriority)
	p.Overrides.MaxPlaybackQuality = cloneStringPtr(p.Overrides.MaxPlaybackQuality)
	p.Overrides.AccessGroupID = cloneInt64Ptr(p.Overrides.AccessGroupID)

	p.PreviousSnapshot.ChangedFields = slices.Clone(p.PreviousSnapshot.ChangedFields)
	p.PreviousSnapshot.LibraryIDs = slices.Clone(p.PreviousSnapshot.LibraryIDs)
	p.PreviousSnapshot.TranscodeAllowed = cloneBoolPtr(p.PreviousSnapshot.TranscodeAllowed)
	p.PreviousSnapshot.DownloadAllowed = cloneBoolPtr(p.PreviousSnapshot.DownloadAllowed)
	p.PreviousSnapshot.RequestsAllowed = cloneBoolPtr(p.PreviousSnapshot.RequestsAllowed)
	p.PreviousSnapshot.MaxStreams = cloneIntPtr(p.PreviousSnapshot.MaxStreams)
	p.PreviousSnapshot.MaxTranscodes = cloneIntPtr(p.PreviousSnapshot.MaxTranscodes)
	p.PreviousSnapshot.StreamPriority = cloneIntPtr(p.PreviousSnapshot.StreamPriority)
	p.PreviousSnapshot.MaxPlaybackQuality = cloneStringPtr(p.PreviousSnapshot.MaxPlaybackQuality)
	p.PreviousSnapshot.AccessGroupID = cloneInt64Ptr(p.PreviousSnapshot.AccessGroupID)

	p.AppliedLibraryIDs = slices.Clone(p.AppliedLibraryIDs)
	p.SupersededFields = slices.Clone(p.SupersededFields)
	p.RevertConflicts = slices.Clone(p.RevertConflicts)
	p.RevertedAt = cloneTimePtr(p.RevertedAt)
	return p
}

func clonePendingGuestIntent(g PendingGuestIntent) PendingGuestIntent {
	return g
}

func cloneDetachedGuestLifecycle(dl DetachedGuestLifecycle) DetachedGuestLifecycle {
	dl.CompletedAt = cloneTimePtr(dl.CompletedAt)
	return dl
}

func parseWebhookURLHost(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(parsed.Hostname()))
}

func isDiscordWebhookURL(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Hostname())) {
	case "discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com":
		return strings.HasPrefix(strings.ToLower(parsed.Path), "/api/webhooks/")
	default:
		return false
	}
}

func normalizeHomeProfileScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HomeProfileScopeAll:
		return HomeProfileScopeAll
	case HomeProfileScopeChild:
		return HomeProfileScopeChild
	case HomeProfileScopeAdult:
		return HomeProfileScopeAdult
	default:
		return HomeProfileScopePrimary
	}
}

func normalizeCollectionProfileMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case CollectionProfileModeAll:
		return CollectionProfileModeAll
	case CollectionProfileModeChild:
		return CollectionProfileModeChild
	case CollectionProfileModeSpecific:
		return CollectionProfileModeSpecific
	default:
		return CollectionProfileModePrimary
	}
}

func normalizeBin(p Bin) Bin {
	if !p.InsightsConfigured {
		p.AllowInsights = true
		p.InsightsConfigured = true
	}
	if strings.EqualFold(strings.TrimSpace(p.HomeApplyMode), HomeApplyModeAlways) {
		p.HomeApplyMode = HomeApplyModeAlways
	} else {
		p.HomeApplyMode = HomeApplyModeOnce
	}
	p.HomeProfileScope = normalizeHomeProfileScope(p.HomeProfileScope)
	if len(p.ScopedHomeLayouts) > 0 {
		scoped := make([]ScopedHomeLayout, len(p.ScopedHomeLayouts))
		for i, sl := range p.ScopedHomeLayouts {
			if strings.EqualFold(strings.TrimSpace(sl.ApplyMode), HomeApplyModeAlways) {
				sl.ApplyMode = HomeApplyModeAlways
			} else {
				sl.ApplyMode = HomeApplyModeOnce
			}
			if strings.EqualFold(strings.TrimSpace(sl.ScopeKind), "profile") {
				sl.ScopeKind = "profile"
				sl.ProfileScope = ""
			} else {
				sl.ProfileScope = normalizeHomeProfileScope(sl.ProfileScope)
			}
			if sl.Rows == nil {
				sl.Rows = []HomeRowConfig{}
			} else {
				sl.Rows = slices.Clone(sl.Rows)
			}
			if sl.AppliedUsers != nil {
				cp := make(map[int]string, len(sl.AppliedUsers))
				for k, v := range sl.AppliedUsers {
					cp[k] = v
				}
				sl.AppliedUsers = cp
			}
			if sl.AppliedProfiles != nil {
				cp := make(map[string]string, len(sl.AppliedProfiles))
				for k, v := range sl.AppliedProfiles {
					cp[k] = v
				}
				sl.AppliedProfiles = cp
			}
			scoped[i] = sl
		}
		p.ScopedHomeLayouts = scoped
	}
	// Automatic legacy migration: promote single BinWebhookConfig into WebhookDestinations[0].
	if len(p.WebhookDestinations) == 0 && strings.TrimSpace(p.Webhook.URL) != "" {
		rawURL := strings.TrimSpace(p.Webhook.URL)
		destType := "generic"
		if strings.EqualFold(strings.TrimSpace(p.Webhook.Format), "discord") || isDiscordWebhookURL(rawURL) {
			destType = "discord"
		}
		events := make([]string, 0, 5)
		if p.Webhook.NotifyNewRequest {
			events = append(events, "new_request")
		}
		if p.Webhook.NotifyPoolFull {
			events = append(events, "pool_saturated")
		}
		if p.Webhook.NotifySharingAlert {
			events = append(events, "sharing_alert")
		}
		if p.Webhook.NotifyGuestExpired {
			events = append(events, "member_lifecycle")
		}
		if p.Webhook.NotifyPassExpired {
			events = append(events, "timed_pass")
		}
		tz := strings.TrimSpace(p.Webhook.DigestTimezone)
		if tz == "" {
			tz = "UTC"
		}
		destID := "wh_legacy"
		if suffix := strings.TrimPrefix(strings.TrimSpace(p.ID), "bin_"); suffix != "" {
			destID = "wh_legacy_" + suffix
		}
		name := "Primary Webhook"
		if destType == "discord" {
			name = "Discord Webhook"
		}
		createdAt := p.CreatedAt
		if createdAt.IsZero() {
			createdAt = time.Now().UTC()
		}
		updatedAt := p.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = createdAt
		}
		p.WebhookDestinations = []BinWebhookDestination{
			{
				ID:                   destID,
				Name:                 name,
				Type:                 destType,
				URL:                  rawURL,
				URLHost:              parseWebhookURLHost(rawURL),
				Enabled:              p.Webhook.Enabled,
				Events:               events,
				WeeklyDigestEnabled:  p.Webhook.WeeklyDigestEnabled,
				WeeklyDigestDay:      p.Webhook.DigestDay,
				WeeklyDigestHour:     p.Webhook.DigestHour,
				WeeklyDigestTimezone: tz,
				LastSentAt:           cloneTimePtr(p.Webhook.LastSentAt),
				LastStatus:           p.Webhook.LastStatus,
				LastDigestSentAt:     cloneTimePtr(p.Webhook.LastDigestSentAt),
				CreatedAt:            createdAt,
				UpdatedAt:            updatedAt,
			},
		}
	}
	if len(p.WebhookDestinations) > 0 {
		dests := make([]BinWebhookDestination, len(p.WebhookDestinations))
		for i, d := range p.WebhookDestinations {
			if strings.ToLower(strings.TrimSpace(d.Type)) == "discord" {
				d.Type = "discord"
			} else {
				d.Type = "generic"
			}
			if d.Events == nil {
				d.Events = []string{}
			} else {
				d.Events = slices.Clone(d.Events)
			}
			if strings.TrimSpace(d.URLHost) == "" && strings.TrimSpace(d.URL) != "" {
				d.URLHost = parseWebhookURLHost(d.URL)
			}
			if strings.TrimSpace(d.WeeklyDigestTimezone) == "" {
				d.WeeklyDigestTimezone = "UTC"
			}
			d.LastSentAt = cloneTimePtr(d.LastSentAt)
			d.LastDigestSentAt = cloneTimePtr(d.LastDigestSentAt)
			dests[i] = d
		}
		p.WebhookDestinations = dests
	}
	if len(p.ManagerRoles) > 0 {
		roles := make(map[int]string, len(p.ManagerRoles))
		for uid, role := range p.ManagerRoles {
			if !slices.Contains(p.ManagerUserIDs, uid) {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(role), ManagerRoleHelper) {
				roles[uid] = ManagerRoleHelper
			} else {
				roles[uid] = ManagerRoleFull
			}
		}
		p.ManagerRoles = roles
	}
	// Normalize owner-controlled protected manager IDs: preserve explicit
	// protected IDs and ensure every current Full Manager is protected.
	{
		seen := make(map[int]bool, len(p.ProtectedManagerIDs)+len(p.ManagerUserIDs))
		protected := make([]int, 0, len(p.ProtectedManagerIDs)+len(p.ManagerUserIDs))
		for _, uid := range p.ProtectedManagerIDs {
			if uid > 0 && !seen[uid] {
				seen[uid] = true
				protected = append(protected, uid)
			}
		}
		for _, uid := range p.ManagerUserIDs {
			if uid > 0 && p.IsFullManager(uid) && !seen[uid] {
				seen[uid] = true
				protected = append(protected, uid)
			}
		}
		if len(protected) > 0 {
			p.ProtectedManagerIDs = protected
		} else {
			p.ProtectedManagerIDs = nil
		}
	}
	if p.TimeBankConfig.MaxRolloverPerDayMins <= 0 {
		p.TimeBankConfig.MaxRolloverPerDayMins = 30
	}
	if p.TimeBankConfig.MaxBankBalanceMins <= 0 {
		p.TimeBankConfig.MaxBankBalanceMins = 180
	}
	if p.TimeBankConfig.RedeemStepMins <= 0 {
		p.TimeBankConfig.RedeemStepMins = 15
	}
	p.TimeBankConfig.RewardNotePresets = NormalizeRewardNotePresets(p.TimeBankConfig.RewardNotePresets)
	if len(p.PersonBonuses) > 0 {
		cleaned := make(map[string]map[string]int, len(p.PersonBonuses))
		for rawKey, byDay := range p.PersonBonuses {
			k := strings.TrimSpace(rawKey)
			if k == "" || len(byDay) == 0 {
				continue
			}
			days := make(map[string]int, len(byDay))
			for rawDay, mins := range byDay {
				d := strings.TrimSpace(rawDay)
				if d == "" || mins == 0 {
					continue
				}
				if mins < -1440 {
					mins = -1440
				} else if mins > 1440 {
					mins = 1440
				}
				days[d] = mins
			}
			if len(days) > 0 {
				cleaned[k] = days
			}
		}
		if len(cleaned) > 0 {
			p.PersonBonuses = cleaned
		} else {
			p.PersonBonuses = nil
		}
	} else {
		p.PersonBonuses = nil
	}
	if len(p.PersonFreezes) > 0 {
		cleaned := make(map[string]PersonFreeze, len(p.PersonFreezes))
		for rawKey, fr := range p.PersonFreezes {
			k := strings.TrimSpace(rawKey)
			if k == "" || fr.Until.IsZero() {
				continue
			}
			fr.Reason = strings.TrimSpace(fr.Reason)
			fr.ActorUsername = strings.TrimSpace(fr.ActorUsername)
			fr.OperationID = strings.TrimSpace(fr.OperationID)
			cleaned[k] = fr
		}
		if len(cleaned) > 0 {
			p.PersonFreezes = cleaned
		} else {
			p.PersonFreezes = nil
		}
	} else {
		p.PersonFreezes = nil
	}
	if len(p.RecentQuickOps) > 0 {
		ops := slices.Clone(p.RecentQuickOps)
		if len(ops) > 100 {
			ops = ops[len(ops)-100:]
		}
		p.RecentQuickOps = ops
	} else {
		p.RecentQuickOps = nil
	}
	if len(p.FamilyRoutines) > 0 {
		routines := make([]FamilyRoutine, len(p.FamilyRoutines))
		for i, fr := range p.FamilyRoutines {
			fr.Name = strings.TrimSpace(fr.Name)
			if strings.TrimSpace(fr.Timezone) == "" {
				fr.Timezone = "UTC"
			} else {
				fr.Timezone = strings.TrimSpace(fr.Timezone)
			}
			if fr.Version <= 0 {
				fr.Version = 1
			}
			if fr.Targets == nil {
				fr.Targets = []RoutineTarget{}
			} else {
				fr.Targets = slices.Clone(fr.Targets)
			}
			if len(fr.SchoolNights) == 0 {
				fr.SchoolNights = []int{0, 1, 2, 3, 4}
			} else {
				fr.SchoolNights = slices.Clone(fr.SchoolNights)
			}
			if strings.TrimSpace(fr.WakeTime) == "" {
				fr.WakeTime = "07:00"
			}
			fr.RuleIDs = slices.Clone(fr.RuleIDs)
			routines[i] = fr
		}
		p.FamilyRoutines = routines
	} else {
		p.FamilyRoutines = nil
	}
	if len(p.ApprovalReceipts) > 0 {
		recs := slices.Clone(p.ApprovalReceipts)
		if len(recs) > maxApprovalReceipts {
			recs = recs[:maxApprovalReceipts]
		}
		p.ApprovalReceipts = recs
	} else {
		p.ApprovalReceipts = nil
	}
	if len(p.InAppNotifications) > 0 {
		notifs := make([]InAppNotification, 0, min(len(p.InAppNotifications), maxBinNotifications))
		for _, n := range p.InAppNotifications {
			n.ReadAt = cloneTimePtr(n.ReadAt)
			notifs = append(notifs, n)
			if len(notifs) >= maxBinNotifications {
				break
			}
		}
		p.InAppNotifications = notifs
	} else {
		p.InAppNotifications = nil
	}
	if len(p.RequestSubscriptions) > 0 {
		subs := make([]RequestSubscription, 0, min(len(p.RequestSubscriptions), maxRequestSubscriptions))
		for _, sub := range p.RequestSubscriptions {
			sub.ID = strings.TrimSpace(sub.ID)
			sub.RequestID = strings.TrimSpace(sub.RequestID)
			sub.CanonicalMediaKey = strings.TrimSpace(sub.CanonicalMediaKey)
			sub.MediaType = strings.ToLower(strings.TrimSpace(sub.MediaType))
			sub.Title = strings.TrimSpace(sub.Title)
			sub.SeasonScope = strings.TrimSpace(sub.SeasonScope)
			sub.ProfileID = strings.TrimSpace(sub.ProfileID)
			sub.ProfileName = strings.TrimSpace(sub.ProfileName)
			sub.LastKnownStage = strings.TrimSpace(sub.LastKnownStage)
			sub.NotifiedReadyAt = cloneTimePtr(sub.NotifiedReadyAt)
			if sub.ID == "" || sub.UserID <= 0 || (sub.CanonicalMediaKey == "" && sub.RequestID == "") {
				continue
			}
			subs = append(subs, sub)
			if len(subs) >= maxRequestSubscriptions {
				break
			}
		}
		if len(subs) > 0 {
			p.RequestSubscriptions = subs
		} else {
			p.RequestSubscriptions = nil
		}
	} else {
		p.RequestSubscriptions = nil
	}
	if strings.EqualFold(strings.TrimSpace(p.RequestModerationMode), RequestModerationModeTwoStage) {
		p.RequestModerationMode = RequestModerationModeTwoStage
	} else {
		p.RequestModerationMode = ""
	}
	p.SetupChecklist.RoutineReviewedAt = cloneTimePtr(p.SetupChecklist.RoutineReviewedAt)
	p.SetupChecklist.FirstApprovalTestedAt = cloneTimePtr(p.SetupChecklist.FirstApprovalTestedAt)
	if len(p.InviteMeta) > 0 {
		cleaned := make(map[string]BinInviteMeta, len(p.InviteMeta))
		for id, meta := range p.InviteMeta {
			k := strings.TrimSpace(id)
			if k == "" {
				continue
			}
			meta.InviteID = k
			if strings.TrimSpace(meta.BinID) == "" {
				meta.BinID = p.ID
			}
			meta.TargetEmail = strings.TrimSpace(meta.TargetEmail)
			role := strings.ToLower(strings.TrimSpace(meta.IntendedRole))
			if role != ManagerRoleHelper && role != "member" {
				role = ""
			}
			meta.IntendedRole = role
			meta.ExpiresAt = cloneTimePtr(meta.ExpiresAt)
			meta.RevokedAt = cloneTimePtr(meta.RevokedAt)
			meta.ClaimedAt = cloneTimePtr(meta.ClaimedAt)
			cleaned[k] = meta
		}
		if len(cleaned) > 0 {
			p.InviteMeta = cleaned
		} else {
			p.InviteMeta = nil
		}
	} else {
		p.InviteMeta = nil
	}
	if len(p.RoutineExceptions) > 0 {
		excs := make([]RoutineException, 0, min(len(p.RoutineExceptions), maxRoutineExceptions))
		for _, e := range p.RoutineExceptions {
			excs = append(excs, cloneRoutineException(e))
			if len(excs) >= maxRoutineExceptions {
				break
			}
		}
		p.RoutineExceptions = excs
	} else {
		p.RoutineExceptions = nil
	}
	if len(p.FinishExceptions) > 0 {
		fexs := make([]FinishCurrentItemException, 0, min(len(p.FinishExceptions), maxFinishExceptions))
		for _, f := range p.FinishExceptions {
			fexs = append(fexs, cloneFinishException(f))
			if len(fexs) >= maxFinishExceptions {
				break
			}
		}
		p.FinishExceptions = fexs
	} else {
		p.FinishExceptions = nil
	}
	if len(p.MovieNights) > 0 {
		mns := make([]MovieNightEvent, 0, min(len(p.MovieNights), maxMovieNights))
		for _, m := range p.MovieNights {
			mns = append(mns, cloneMovieNightEvent(m))
			if len(mns) >= maxMovieNights {
				break
			}
		}
		p.MovieNights = mns
	} else {
		p.MovieNights = nil
	}
	return p
}

func cloneBin(p Bin) Bin {
	p = normalizeBin(p)
	p.ManagerUserIDs = slices.Clone(p.ManagerUserIDs)
	p.ProtectedManagerIDs = slices.Clone(p.ProtectedManagerIDs)
	p.TimeBankConfig.RewardNotePresets = slices.Clone(p.TimeBankConfig.RewardNotePresets)
	p.HomeLayout = slices.Clone(p.HomeLayout)
	p.SavedDefaultHomeLayout = slices.Clone(p.SavedDefaultHomeLayout)
	p.InviteCodeIDs = slices.Clone(p.InviteCodeIDs)
	p.Contention.Samples = slices.Clone(p.Contention.Samples)
	p.Contention.LastSaturatedAt = cloneTimePtr(p.Contention.LastSaturatedAt)
	p.Webhook.LastSentAt = cloneTimePtr(p.Webhook.LastSentAt)
	p.Webhook.LastDigestSentAt = cloneTimePtr(p.Webhook.LastDigestSentAt)
	p.Onboarding.HouseRules = slices.Clone(p.Onboarding.HouseRules)
	p.Onboarding.CustomAppLinks = slices.Clone(p.Onboarding.CustomAppLinks)
	p.Onboarding.UpdatedAt = cloneTimePtr(p.Onboarding.UpdatedAt)
	if p.SubBinOnboardings != nil {
		cp := make(map[int64]BinOnboardingConfig, len(p.SubBinOnboardings))
		for gid, cfg := range p.SubBinOnboardings {
			cfg.HouseRules = slices.Clone(cfg.HouseRules)
			cfg.CustomAppLinks = slices.Clone(cfg.CustomAppLinks)
			cfg.UpdatedAt = cloneTimePtr(cfg.UpdatedAt)
			cp[gid] = cfg
		}
		p.SubBinOnboardings = cp
	}
	if len(p.ScheduledHomeLayouts) > 0 {
		scheds := make([]ScheduledHomeLayout, len(p.ScheduledHomeLayouts))
		for i, sc := range p.ScheduledHomeLayouts {
			sc.Rows = slices.Clone(sc.Rows)
			sc.LastActivatedAt = cloneTimePtr(sc.LastActivatedAt)
			sc.LastRestoredAt = cloneTimePtr(sc.LastRestoredAt)
			scheds[i] = sc
		}
		p.ScheduledHomeLayouts = scheds
	}
	if len(p.RequestAutoRules) > 0 {
		rules := make([]RequestAutoRule, len(p.RequestAutoRules))
		for i, rr := range p.RequestAutoRules {
			rr.TargetUserIDs = slices.Clone(rr.TargetUserIDs)
			rr.TargetProfileKeys = slices.Clone(rr.TargetProfileKeys)
			rr.IncludeGenres = slices.Clone(rr.IncludeGenres)
			rr.ExcludeGenres = slices.Clone(rr.ExcludeGenres)
			rr.IncludeCertifications = slices.Clone(rr.IncludeCertifications)
			rr.ExcludeCertifications = slices.Clone(rr.ExcludeCertifications)
			rr.IncludeActors = slices.Clone(rr.IncludeActors)
			rr.IncludeDirectors = slices.Clone(rr.IncludeDirectors)
			rr.IncludeStudios = slices.Clone(rr.IncludeStudios)
			rr.IncludeKeywords = slices.Clone(rr.IncludeKeywords)
			rr.ExcludeKeywords = slices.Clone(rr.ExcludeKeywords)
			rr.ReleaseStatuses = slices.Clone(rr.ReleaseStatuses)
			rr.LastMatchedAt = cloneTimePtr(rr.LastMatchedAt)
			rules[i] = rr
		}
		p.RequestAutoRules = rules
	}
	if p.AppliedHomeUsers != nil {
		cp := make(map[int]string, len(p.AppliedHomeUsers))
		for k, v := range p.AppliedHomeUsers {
			cp[k] = v
		}
		p.AppliedHomeUsers = cp
	}
	if p.AppliedHomeProfiles != nil {
		cp := make(map[string]string, len(p.AppliedHomeProfiles))
		for k, v := range p.AppliedHomeProfiles {
			cp[k] = v
		}
		p.AppliedHomeProfiles = cp
	}
	if p.OnboardingCompleted != nil {
		cp := make(map[int]string, len(p.OnboardingCompleted))
		for k, v := range p.OnboardingCompleted {
			cp[k] = v
		}
		p.OnboardingCompleted = cp
	}
	if p.MemberLifecycles != nil {
		cp := make(map[int]MemberLifecycle, len(p.MemberLifecycles))
		for k, v := range p.MemberLifecycles {
			cp[k] = cloneMemberLifecycle(v)
		}
		p.MemberLifecycles = cp
	}
	if p.ManagerRoles != nil {
		cp := make(map[int]string, len(p.ManagerRoles))
		for k, v := range p.ManagerRoles {
			cp[k] = v
		}
		p.ManagerRoles = cp
	}
	if p.KnownDevices != nil {
		cp := make(map[string]BinDeviceRecord, len(p.KnownDevices))
		for k, v := range p.KnownDevices {
			v.KnownIPs = slices.Clone(v.KnownIPs)
			cp[k] = v
		}
		p.KnownDevices = cp
	}
	if p.TimeBanks != nil {
		cp := make(map[int]MemberScreenTimeBank, len(p.TimeBanks))
		for k, v := range p.TimeBanks {
			v.Transactions = slices.Clone(v.Transactions)
			if v.ProfileBalances != nil {
				pb := make(map[string]int, len(v.ProfileBalances))
				for pk, pv := range v.ProfileBalances {
					pb[pk] = pv
				}
				v.ProfileBalances = pb
			}
			cp[k] = v
		}
		p.TimeBanks = cp
	}
	if len(p.MemberAsks) > 0 {
		asks := make([]MemberAsk, len(p.MemberAsks))
		for i, a := range p.MemberAsks {
			a.ResolvedAt = cloneTimePtr(a.ResolvedAt)
			asks[i] = a
		}
		p.MemberAsks = asks
	}
	if p.PersonBonuses != nil {
		cp := make(map[string]map[string]int, len(p.PersonBonuses))
		for k, byDay := range p.PersonBonuses {
			inner := make(map[string]int, len(byDay))
			for d, mins := range byDay {
				inner[d] = mins
			}
			cp[k] = inner
		}
		p.PersonBonuses = cp
	}
	if p.PersonFreezes != nil {
		cp := make(map[string]PersonFreeze, len(p.PersonFreezes))
		for k, fr := range p.PersonFreezes {
			cp[k] = fr
		}
		p.PersonFreezes = cp
	}
	if len(p.RecentQuickOps) > 0 {
		p.RecentQuickOps = slices.Clone(p.RecentQuickOps)
	}
	if len(p.FamilyRoutines) > 0 {
		routines := make([]FamilyRoutine, len(p.FamilyRoutines))
		for i, fr := range p.FamilyRoutines {
			fr.Targets = slices.Clone(fr.Targets)
			fr.SchoolNights = slices.Clone(fr.SchoolNights)
			fr.RuleIDs = slices.Clone(fr.RuleIDs)
			routines[i] = fr
		}
		p.FamilyRoutines = routines
	}
	if len(p.RoutineExceptions) > 0 {
		excs := make([]RoutineException, len(p.RoutineExceptions))
		for i, e := range p.RoutineExceptions {
			excs[i] = cloneRoutineException(e)
		}
		p.RoutineExceptions = excs
	}
	if len(p.FinishExceptions) > 0 {
		fexs := make([]FinishCurrentItemException, len(p.FinishExceptions))
		for i, f := range p.FinishExceptions {
			fexs[i] = cloneFinishException(f)
		}
		p.FinishExceptions = fexs
	}
	if len(p.MovieNights) > 0 {
		mns := make([]MovieNightEvent, len(p.MovieNights))
		for i, m := range p.MovieNights {
			mns[i] = cloneMovieNightEvent(m)
		}
		p.MovieNights = mns
	}
	if len(p.ApprovalReceipts) > 0 {
		p.ApprovalReceipts = slices.Clone(p.ApprovalReceipts)
	}
	if len(p.InAppNotifications) > 0 {
		notifs := make([]InAppNotification, len(p.InAppNotifications))
		for i, n := range p.InAppNotifications {
			n.ReadAt = cloneTimePtr(n.ReadAt)
			notifs[i] = n
		}
		p.InAppNotifications = notifs
	}
	if len(p.RequestSubscriptions) > 0 {
		subs := make([]RequestSubscription, len(p.RequestSubscriptions))
		for i, sub := range p.RequestSubscriptions {
			sub.NotifiedReadyAt = cloneTimePtr(sub.NotifiedReadyAt)
			subs[i] = sub
		}
		p.RequestSubscriptions = subs
	}
	p.SetupChecklist.RoutineReviewedAt = cloneTimePtr(p.SetupChecklist.RoutineReviewedAt)
	p.SetupChecklist.FirstApprovalTestedAt = cloneTimePtr(p.SetupChecklist.FirstApprovalTestedAt)
	if p.InviteMeta != nil {
		cp := make(map[string]BinInviteMeta, len(p.InviteMeta))
		for k, v := range p.InviteMeta {
			v.ExpiresAt = cloneTimePtr(v.ExpiresAt)
			v.RevokedAt = cloneTimePtr(v.RevokedAt)
			v.ClaimedAt = cloneTimePtr(v.ClaimedAt)
			cp[k] = v
		}
		p.InviteMeta = cp
	}
	return p
}

func cloneBinTemplate(t BinTemplate) BinTemplate {
	if !t.InsightsConfigured {
		t.AllowInsights = true
		t.InsightsConfigured = true
	}
	return t
}

func cloneCollection(c SharedCollection) SharedCollection {
	c.ItemIDs = slices.Clone(c.ItemIDs)
	c.TargetSubGroupIDs = slices.Clone(c.TargetSubGroupIDs)
	c.TargetProfileMode = normalizeCollectionProfileMode(c.TargetProfileMode)
	c.TargetProfileKeys = slices.Clone(c.TargetProfileKeys)
	if c.Mirrors != nil {
		cp := make(map[string]MirrorState, len(c.Mirrors))
		for k, v := range c.Mirrors {
			v.SkippedItems = slices.Clone(v.SkippedItems)
			v.LastErrorAt = cloneTimePtr(v.LastErrorAt)
			cp[k] = v
		}
		c.Mirrors = cp
	}
	if c.LastSyncSummary != nil {
		s := *c.LastSyncSummary
		c.LastSyncSummary = &s
	}
	return c
}

func cloneState(in State) State {
	out := State{
		Bins:                  make([]Bin, len(in.Bins)),
		BinTemplates:          make([]BinTemplate, len(in.BinTemplates)),
		Collections:           make([]SharedCollection, len(in.Collections)),
		TimeRules:             make([]TimeRule, len(in.TimeRules)),
		TimedPasses:           make([]TimedPass, len(in.TimedPasses)),
		PendingGuests:         make([]PendingGuestIntent, len(in.PendingGuests)),
		DetachedLifecycles:    make([]DetachedGuestLifecycle, len(in.DetachedLifecycles)),
		PendingMirrorCleanups: make([]PendingMirrorCleanup, len(in.PendingMirrorCleanups)),
		MaintenanceNotices:    make([]MaintenanceNotice, len(in.MaintenanceNotices)),
		SupportReports:        make([]SupportReport, len(in.SupportReports)),
		Terminology:           NormalizeTerminologyConfig(in.Terminology),
		Audit:                 slices.Clone(in.Audit),
	}
	for i, b := range in.Bins {
		out.Bins[i] = cloneBin(b)
	}
	for i, t := range in.BinTemplates {
		out.BinTemplates[i] = cloneBinTemplate(t)
	}
	for i, c := range in.Collections {
		out.Collections[i] = cloneCollection(c)
	}
	for i, r := range in.TimeRules {
		out.TimeRules[i] = cloneTimeRule(r)
	}
	for i, p := range in.TimedPasses {
		out.TimedPasses[i] = cloneTimedPass(p)
	}
	for i, g := range in.PendingGuests {
		out.PendingGuests[i] = clonePendingGuestIntent(g)
	}
	for i, d := range in.DetachedLifecycles {
		out.DetachedLifecycles[i] = cloneDetachedGuestLifecycle(d)
	}
	for i, m := range in.PendingMirrorCleanups {
		out.PendingMirrorCleanups[i] = clonePendingMirrorCleanup(m)
	}
	for i, n := range in.MaintenanceNotices {
		out.MaintenanceNotices[i] = cloneMaintenanceNotice(n)
	}
	for i, r := range in.SupportReports {
		out.SupportReports[i] = cloneSupportReport(r)
	}
	if len(in.UserNotificationPrefs) > 0 {
		cp := make(map[int]NotificationPreferences, len(in.UserNotificationPrefs))
		for uid, pref := range in.UserNotificationPrefs {
			cp[uid] = pref
		}
		out.UserNotificationPrefs = cp
	}
	return out
}

// BatchUpdate executes fn against a copy-on-write clone of persistent state and
// commits all resulting changes in ONE atomic saveLocked() + fsync write.
// If fn returns ErrNoChange, no disk write is performed and nil is returned.
// If fn returns any other error or saveLocked fails, in-memory state and
// secondary indexes remain completely unchanged.
func (s *Store) BatchUpdate(fn func(state *State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.state
	candidate := cloneState(prev)

	prevUpdated := make(map[string]time.Time, len(prev.Bins))
	prevRev := make(map[string]int64, len(prev.Bins))
	for _, b := range prev.Bins {
		prevUpdated[b.ID] = b.UpdatedAt
		prevRev[b.ID] = b.Revision
	}

	if err := fn(&candidate); err != nil {
		if errors.Is(err, ErrNoChange) {
			return nil
		}
		return err
	}

	for i := range candidate.Bins {
		b := normalizeBin(candidate.Bins[i])
		if oldUpdated, ok := prevUpdated[b.ID]; ok {
			if !b.UpdatedAt.Equal(oldUpdated) && b.Revision <= prevRev[b.ID] {
				b.Revision = prevRev[b.ID] + 1
			}
		} else if b.Revision <= 0 {
			b.Revision = 1
		}
		candidate.Bins[i] = b
	}
	for i := range candidate.Collections {
		candidate.Collections[i] = cloneCollection(candidate.Collections[i])
	}
	for i := range candidate.PendingMirrorCleanups {
		candidate.PendingMirrorCleanups[i] = clonePendingMirrorCleanup(candidate.PendingMirrorCleanups[i])
	}

	s.state = candidate
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state = prev
		s.rebuildIndexesLocked()
		return err
	}
	s.setTerminologySnapshot(candidate.Terminology)
	return nil
}

func normalizeTimeRule(r TimeRule) TimeRule {
	if strings.TrimSpace(r.Timezone) == "" {
		r.Timezone = "UTC"
	} else {
		r.Timezone = strings.TrimSpace(r.Timezone)
	}
	mode := strings.TrimSpace(r.EnforcementMode)
	if mode == "" {
		mode = "stop_all"
	}
	r.EnforcementMode = mode
	switch strings.ToLower(strings.TrimSpace(r.DeviceFilterMode)) {
	case DeviceFilterInclude:
		r.DeviceFilterMode = DeviceFilterInclude
	case DeviceFilterExclude:
		r.DeviceFilterMode = DeviceFilterExclude
	default:
		r.DeviceFilterMode = DeviceFilterAny
	}
	if r.WarnMilestonesMinutes == nil {
		r.WarnMilestonesMinutes = []int{15, 5, 1}
	}
	if r.AllowedWindows == nil {
		r.AllowedWindows = []ScheduleWindow{}
	}
	for i := range r.AllowedWindows {
		if r.AllowedWindows[i].Days == nil {
			r.AllowedWindows[i].Days = []int{}
		}
	}
	if r.BonusDate != "" && r.BonusMinutes != 0 {
		hasDateEntry := false
		for _, a := range r.Adjustments {
			if a.Date == r.BonusDate {
				hasDateEntry = true
				break
			}
		}
		if !hasDateEntry {
			adj := make([]TimeAdjustmentEntry, len(r.Adjustments), len(r.Adjustments)+1)
			copy(adj, r.Adjustments)
			r.Adjustments = append(adj, TimeAdjustmentEntry{
				ID:            "legacy_" + r.BonusDate,
				Timestamp:     r.UpdatedAt,
				Date:          r.BonusDate,
				Minutes:       r.BonusMinutes,
				ResultBonus:   r.BonusMinutes,
				Note:          "Prior adjustment (before adjustment log)",
				ActorUsername: "Manager",
			})
		}
	}
	return r
}

func cloneTimeRule(r TimeRule) TimeRule {
	r = normalizeTimeRule(r)
	windows := make([]ScheduleWindow, len(r.AllowedWindows))
	for i, w := range r.AllowedWindows {
		days := make([]int, len(w.Days))
		copy(days, w.Days)
		windows[i] = ScheduleWindow{
			Days:      days,
			StartTime: w.StartTime,
			EndTime:   w.EndTime,
		}
	}
	r.AllowedWindows = windows
	milestones := make([]int, len(r.WarnMilestonesMinutes))
	copy(milestones, r.WarnMilestonesMinutes)
	r.WarnMilestonesMinutes = milestones
	if r.FrozenUntil != nil {
		t := *r.FrozenUntil
		r.FrozenUntil = &t
	}
	if len(r.Adjustments) > 0 {
		adj := make([]TimeAdjustmentEntry, len(r.Adjustments))
		copy(adj, r.Adjustments)
		r.Adjustments = adj
	}
	r.DeviceCategories = slices.Clone(r.DeviceCategories)
	r.DevicePatterns = slices.Clone(r.DevicePatterns)
	return r
}

func (s *Store) ListBins() []Bin {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Bin, 0, len(s.state.Bins))
	for _, p := range s.state.Bins {
		out = append(out, cloneBin(p))
	}
	return out
}

func (s *Store) GetBin(id string) (Bin, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.binByID[id]; ok && idx >= 0 && idx < len(s.state.Bins) && s.state.Bins[idx].ID == id {
		return cloneBin(s.state.Bins[idx]), nil
	}
	return Bin{}, ErrBinNotFound
}

func (s *Store) FindBinByGroup(groupID, parentGroupID int64) (Bin, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if groupID > 0 {
		if idx, ok := s.binByGroupID[groupID]; ok && idx >= 0 && idx < len(s.state.Bins) && s.state.Bins[idx].AccessGroupID == groupID {
			return cloneBin(s.state.Bins[idx]), true
		}
	}
	if parentGroupID > 0 {
		if idx, ok := s.binByGroupID[parentGroupID]; ok && idx >= 0 && idx < len(s.state.Bins) && s.state.Bins[idx].AccessGroupID == parentGroupID {
			return cloneBin(s.state.Bins[idx]), true
		}
	}
	return Bin{}, false
}

func (s *Store) CreateBin(p Bin) (Bin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.AccessGroupID > 0 {
		if _, exists := s.binByGroupID[p.AccessGroupID]; exists {
			return Bin{}, ErrDuplicateBinGroup
		}
	} else {
		for _, existing := range s.state.Bins {
			if existing.AccessGroupID == p.AccessGroupID {
				return Bin{}, ErrDuplicateBinGroup
			}
		}
	}
	now := time.Now().UTC()
	p.ID = newID("bin")
	p.Revision = 1
	if p.BudgetMode == "" {
		p.BudgetMode = BudgetModeOversubscribed
	}
	if p.MaxAccounts <= 0 {
		p.MaxAccounts = 8
	}
	if len(p.HomeLayout) == 0 {
		p.HomeLayout = []HomeRowConfig{
			{ID: "continue_watching", Title: "Continue Watching", Kind: "system", SectionID: "continue_watching", Visible: true, Position: 0},
			{ID: "recently_added", Title: "Recently Added", Kind: "system", SectionID: "recently_added", Visible: true, Position: 1},
		}
	}
	p.CreatedAt = now
	p.UpdatedAt = now
	stored := cloneBin(p)
	s.state.Bins = append(s.state.Bins, stored)
	idx := len(s.state.Bins) - 1
	s.binByID[stored.ID] = idx
	if stored.AccessGroupID > 0 {
		s.binByGroupID[stored.AccessGroupID] = idx
	}
	if err := s.saveLocked(); err != nil {
		s.state.Bins = s.state.Bins[:idx]
		s.rebuildIndexesLocked()
		return Bin{}, err
	}
	return cloneBin(stored), nil
}

func (s *Store) UpdateBin(id string, mutate func(*Bin) error) (Bin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.binByID[id]
	if !ok || i < 0 || i >= len(s.state.Bins) || s.state.Bins[i].ID != id {
		return Bin{}, ErrBinNotFound
	}
	prev := s.state.Bins[i]
	candidate := cloneBin(prev)
	if err := mutate(&candidate); err != nil {
		return Bin{}, err
	}
	for j := range s.state.Bins {
		if j != i && s.state.Bins[j].AccessGroupID == candidate.AccessGroupID {
			return Bin{}, ErrDuplicateBinGroup
		}
	}
	now := time.Now().UTC()
	candidate.UpdatedAt = now
	candidate.Revision = prev.Revision + 1
	prevPasses := slices.Clone(s.state.TimedPasses)
	prevDetached := slices.Clone(s.state.DetachedLifecycles)

	// If the Bin is rebound to a different Access Group, detach active/applying
	// timed passes and expiring guest lifecycles into durable cleanup tombstones
	// keyed to the original Access Group so temporary access still expires cleanly.
	if candidate.AccessGroupID != prev.AccessGroupID {
		for pi := range s.state.TimedPasses {
			tp := s.state.TimedPasses[pi]
			if tp.BinID == id && !tp.Detached && IsLiveTimedPassStatus(tp.Status) {
				tp = cloneTimedPass(tp)
				tp.Detached = true
				tp.DetachedReason = "bin_rebound"
				if tp.OriginalGroupID <= 0 {
					tp.OriginalGroupID = prev.AccessGroupID
				}
				s.state.TimedPasses[pi] = tp
			}
		}
		for uid, lc := range candidate.MemberLifecycles {
			if lc.ExpiresAt != nil && (lc.ExpiredAt == nil || lc.ExpiresAt.After(*lc.ExpiredAt)) {
				action := lc.ExpiryAction
				if action == "" {
					action = "disable"
				}
				s.state.DetachedLifecycles = append(s.state.DetachedLifecycles, DetachedGuestLifecycle{
					ID:              NewDetachedLifecycleID(),
					OriginBinID:     prev.ID,
					OriginBinName:   prev.Name,
					OriginalGroupID: prev.AccessGroupID,
					UserID:          uid,
					ExpiresAt:       lc.ExpiresAt.UTC(),
					ExpiryAction:    action,
					Note:            lc.Note,
					Reason:          "bin_rebound",
					Status:          DetachedLifecyclePending,
					CreatedAt:       now,
				})
				delete(candidate.MemberLifecycles, uid)
			}
		}
	}

	s.state.Bins[i] = candidate
	if candidate.AccessGroupID != prev.AccessGroupID {
		s.rebuildIndexesLocked()
	}
	if err := s.saveLocked(); err != nil {
		s.state.Bins[i] = prev
		s.state.TimedPasses = prevPasses
		s.state.DetachedLifecycles = prevDetached
		s.rebuildIndexesLocked()
		return Bin{}, err
	}
	return cloneBin(candidate), nil
}

func (s *Store) DeleteBin(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, ok := s.binByID[id]
	if !ok || idx < 0 || idx >= len(s.state.Bins) || s.state.Bins[idx].ID != id {
		return ErrBinNotFound
	}
	deletedBin := cloneBin(s.state.Bins[idx])
	now := time.Now().UTC()
	prevBins := slices.Clone(s.state.Bins)
	prevCols := slices.Clone(s.state.Collections)
	prevRules := slices.Clone(s.state.TimeRules)
	prevPasses := slices.Clone(s.state.TimedPasses)
	prevDetached := slices.Clone(s.state.DetachedLifecycles)

	s.state.Bins = append(s.state.Bins[:idx], s.state.Bins[idx+1:]...)
	kept := make([]SharedCollection, 0, len(s.state.Collections))
	for _, c := range s.state.Collections {
		if c.BinID != id {
			kept = append(kept, c)
		}
	}
	s.state.Collections = kept
	keptRules := make([]TimeRule, 0, len(s.state.TimeRules))
	for _, r := range s.state.TimeRules {
		if r.BinID != id {
			keptRules = append(keptRules, r)
		}
	}
	s.state.TimeRules = keptRules

	// Preserve live (active/applying) timed passes as detached cleanup tombstones
	// instead of dropping them when the Bin is deleted.
	keptPasses := make([]TimedPass, 0, len(s.state.TimedPasses))
	for _, tp := range s.state.TimedPasses {
		if tp.BinID != id {
			keptPasses = append(keptPasses, tp)
			continue
		}
		if IsLiveTimedPassStatus(tp.Status) {
			cp := cloneTimedPass(tp)
			cp.Detached = true
			cp.DetachedReason = "bin_deleted"
			if cp.OriginalGroupID <= 0 {
				cp.OriginalGroupID = deletedBin.AccessGroupID
			}
			keptPasses = append(keptPasses, cp)
		}
	}
	s.state.TimedPasses = keptPasses

	// Preserve expiring guest lifecycles as independent durable cleanup tombstones.
	for uid, lc := range deletedBin.MemberLifecycles {
		if lc.ExpiresAt != nil && (lc.ExpiredAt == nil || lc.ExpiresAt.After(*lc.ExpiredAt)) {
			action := lc.ExpiryAction
			if action == "" {
				action = "disable"
			}
			s.state.DetachedLifecycles = append(s.state.DetachedLifecycles, DetachedGuestLifecycle{
				ID:              NewDetachedLifecycleID(),
				OriginBinID:     deletedBin.ID,
				OriginBinName:   deletedBin.Name,
				OriginalGroupID: deletedBin.AccessGroupID,
				UserID:          uid,
				ExpiresAt:       lc.ExpiresAt.UTC(),
				ExpiryAction:    action,
				Note:            lc.Note,
				Reason:          "bin_deleted",
				Status:          DetachedLifecyclePending,
				CreatedAt:       now,
			})
		}
	}

	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.Bins = prevBins
		s.state.Collections = prevCols
		s.state.TimeRules = prevRules
		s.state.TimedPasses = prevPasses
		s.state.DetachedLifecycles = prevDetached
		s.rebuildIndexesLocked()
		return err
	}
	return nil
}

// --- Timed Passes ---

func (s *Store) ListTimedPasses(binID string) []TimedPass {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TimedPass, 0)
	for _, p := range s.state.TimedPasses {
		if binID == "" || p.BinID == binID {
			out = append(out, cloneTimedPass(p))
		}
	}
	return out
}

func (s *Store) ListAllTimedPasses() []TimedPass {
	return s.ListTimedPasses("")
}

func (s *Store) GetTimedPass(id string) (TimedPass, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.timedPassByID[id]; ok && idx >= 0 && idx < len(s.state.TimedPasses) && s.state.TimedPasses[idx].ID == id {
		return cloneTimedPass(s.state.TimedPasses[idx]), nil
	}
	return TimedPass{}, ErrTimedPassNotFound
}

func (s *Store) UpsertTimedPass(p TimedPass) (TimedPass, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneTimedPass(p)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("pass")
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	prev := slices.Clone(s.state.TimedPasses)
	if idx, ok := s.timedPassByID[cp.ID]; ok && idx >= 0 && idx < len(s.state.TimedPasses) && s.state.TimedPasses[idx].ID == cp.ID {
		s.state.TimedPasses[idx] = cp
	} else {
		s.state.TimedPasses = append(s.state.TimedPasses, cp)
		s.timedPassByID[cp.ID] = len(s.state.TimedPasses) - 1
	}
	if err := s.saveLocked(); err != nil {
		s.state.TimedPasses = prev
		s.rebuildIndexesLocked()
		return TimedPass{}, err
	}
	return cloneTimedPass(cp), nil
}

func (s *Store) DeleteTimedPassesForBin(binID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.TimedPasses)
	kept := make([]TimedPass, 0, len(s.state.TimedPasses))
	changed := false
	for _, p := range s.state.TimedPasses {
		if p.BinID == binID {
			changed = true
			continue
		}
		kept = append(kept, p)
	}
	if !changed {
		return nil
	}
	s.state.TimedPasses = kept
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.TimedPasses = prev
		s.rebuildIndexesLocked()
		return err
	}
	return nil
}

func (s *Store) DeleteTimedPass(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.TimedPasses)
	kept := make([]TimedPass, 0, len(s.state.TimedPasses))
	changed := false
	for _, p := range s.state.TimedPasses {
		if p.ID == id {
			changed = true
			continue
		}
		kept = append(kept, p)
	}
	if !changed {
		return nil
	}
	s.state.TimedPasses = kept
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.TimedPasses = prev
		s.rebuildIndexesLocked()
		return err
	}
	return nil
}

func (s *Store) FindTimedPassByAskID(askID string) (TimedPass, bool) {
	askID = strings.TrimSpace(askID)
	if askID == "" {
		return TimedPass{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.state.TimedPasses {
		if p.AskID == askID {
			return cloneTimedPass(p), true
		}
	}
	return TimedPass{}, false
}

func (s *Store) FindTimedPassByOperationID(opID string) (TimedPass, bool) {
	opID = strings.TrimSpace(opID)
	if opID == "" {
		return TimedPass{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.state.TimedPasses {
		if p.OperationID == opID {
			return cloneTimedPass(p), true
		}
	}
	return TimedPass{}, false
}

// MarkTimedPassesSuperseded records fields that were permanently modified on
// userID so expiring policy_boost passes never overwrite newer permanent edits.
func (s *Store) MarkTimedPassesSuperseded(userID int, fields []string) error {
	if userID <= 0 || len(fields) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.TimedPasses)
	changed := false
	for i := range s.state.TimedPasses {
		tp := s.state.TimedPasses[i]
		if tp.UserID != userID || tp.Kind != "policy_boost" || !IsLiveTimedPassStatus(tp.Status) {
			continue
		}
		cp := cloneTimedPass(tp)
		passChanged := false
		for _, f := range fields {
			if slices.Contains(cp.PreviousSnapshot.ChangedFields, f) && !slices.Contains(cp.SupersededFields, f) {
				cp.SupersededFields = append(cp.SupersededFields, f)
				passChanged = true
			}
		}
		if passChanged {
			s.state.TimedPasses[i] = cp
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		s.state.TimedPasses = prev
		return err
	}
	return nil
}

func (s *Store) PruneOldTimedPasses(cutoff time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.TimedPasses)
	kept := make([]TimedPass, 0, len(s.state.TimedPasses))
	removed := 0
	for _, p := range s.state.TimedPasses {
		if !IsLiveTimedPassStatus(p.Status) {
			ref := p.ExpiresAt
			if p.RevertedAt != nil {
				ref = *p.RevertedAt
			}
			if !ref.IsZero() && ref.Before(cutoff) {
				removed++
				continue
			}
		}
		kept = append(kept, p)
	}
	if removed == 0 {
		return 0
	}
	s.state.TimedPasses = kept
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.TimedPasses = prev
		s.rebuildIndexesLocked()
		return 0
	}
	return removed
}

// --- Pending Guest Intents & Detached Guest Lifecycle Tombstones ---

func (s *Store) ListPendingGuests() []PendingGuestIntent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PendingGuestIntent, 0, len(s.state.PendingGuests))
	for _, g := range s.state.PendingGuests {
		out = append(out, clonePendingGuestIntent(g))
	}
	return out
}

func (s *Store) UpsertPendingGuest(g PendingGuestIntent) (PendingGuestIntent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := clonePendingGuestIntent(g)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewPendingGuestID()
	}
	if strings.TrimSpace(cp.OperationID) == "" {
		cp.OperationID = NewOperationID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	prev := slices.Clone(s.state.PendingGuests)
	replaced := false
	for i := range s.state.PendingGuests {
		if s.state.PendingGuests[i].ID == cp.ID {
			s.state.PendingGuests[i] = cp
			replaced = true
			break
		}
	}
	if !replaced {
		s.state.PendingGuests = append(s.state.PendingGuests, cp)
	}
	if err := s.saveLocked(); err != nil {
		s.state.PendingGuests = prev
		return PendingGuestIntent{}, err
	}
	return clonePendingGuestIntent(cp), nil
}

func (s *Store) DeletePendingGuest(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.PendingGuests)
	kept := make([]PendingGuestIntent, 0, len(s.state.PendingGuests))
	changed := false
	for _, g := range s.state.PendingGuests {
		if g.ID == id {
			changed = true
			continue
		}
		kept = append(kept, g)
	}
	if !changed {
		return nil
	}
	s.state.PendingGuests = kept
	if err := s.saveLocked(); err != nil {
		s.state.PendingGuests = prev
		return err
	}
	return nil
}

// FinalizePendingGuest atomically attaches the guest's MemberLifecycle to binID
// and removes the write-ahead PendingGuestIntent in one saveLocked() commit.
func (s *Store) FinalizePendingGuest(binID, intentID string, userID int, lc MemberLifecycle) (Bin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	binIdx := -1
	for i := range s.state.Bins {
		if s.state.Bins[i].ID == binID {
			binIdx = i
			break
		}
	}
	if binIdx == -1 {
		return Bin{}, ErrBinNotFound
	}
	prevBin := s.state.Bins[binIdx]
	prevPending := slices.Clone(s.state.PendingGuests)

	candBin := cloneBin(prevBin)
	if candBin.MemberLifecycles == nil {
		candBin.MemberLifecycles = make(map[int]MemberLifecycle)
	}
	candBin.MemberLifecycles[userID] = cloneMemberLifecycle(lc)
	candBin.UpdatedAt = time.Now().UTC()
	candBin.Revision = prevBin.Revision + 1
	s.state.Bins[binIdx] = candBin

	kept := make([]PendingGuestIntent, 0, len(s.state.PendingGuests))
	for _, g := range s.state.PendingGuests {
		if g.ID != intentID {
			kept = append(kept, g)
		}
	}
	s.state.PendingGuests = kept

	if err := s.saveLocked(); err != nil {
		s.state.Bins[binIdx] = prevBin
		s.state.PendingGuests = prevPending
		return Bin{}, err
	}
	return cloneBin(candBin), nil
}

// DetachPendingGuest atomically moves a PendingGuestIntent into
// DetachedLifecycles when its origin Bin was deleted or rebound.
func (s *Store) DetachPendingGuest(intentID string, userID int, username, reason string) (DetachedGuestLifecycle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prevPending := slices.Clone(s.state.PendingGuests)
	prevDetached := slices.Clone(s.state.DetachedLifecycles)

	var found *PendingGuestIntent
	kept := make([]PendingGuestIntent, 0, len(s.state.PendingGuests))
	for _, g := range s.state.PendingGuests {
		if g.ID == intentID {
			cp := clonePendingGuestIntent(g)
			found = &cp
			continue
		}
		kept = append(kept, g)
	}
	if found == nil {
		return DetachedGuestLifecycle{}, nil
	}
	action := found.ExpiryAction
	if action == "" {
		action = "disable"
	}
	if strings.TrimSpace(username) == "" {
		username = found.Username
	}
	dl := DetachedGuestLifecycle{
		ID:              NewDetachedLifecycleID(),
		OriginBinID:     found.BinID,
		OriginBinName:   found.BinName,
		OriginalGroupID: found.OriginalGroupID,
		UserID:          userID,
		Username:        username,
		ExpiresAt:       found.ExpiresAt.UTC(),
		ExpiryAction:    action,
		Note:            found.Note,
		Reason:          reason,
		Status:          DetachedLifecyclePending,
		CreatedAt:       time.Now().UTC(),
	}
	s.state.PendingGuests = kept
	s.state.DetachedLifecycles = append(s.state.DetachedLifecycles, dl)
	if err := s.saveLocked(); err != nil {
		s.state.PendingGuests = prevPending
		s.state.DetachedLifecycles = prevDetached
		return DetachedGuestLifecycle{}, err
	}
	return cloneDetachedGuestLifecycle(dl), nil
}

func (s *Store) ListDetachedLifecycles() []DetachedGuestLifecycle {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]DetachedGuestLifecycle, 0, len(s.state.DetachedLifecycles))
	for _, dl := range s.state.DetachedLifecycles {
		out = append(out, cloneDetachedGuestLifecycle(dl))
	}
	return out
}

func (s *Store) UpsertDetachedLifecycle(dl DetachedGuestLifecycle) (DetachedGuestLifecycle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneDetachedGuestLifecycle(dl)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewDetachedLifecycleID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	prev := slices.Clone(s.state.DetachedLifecycles)
	replaced := false
	for i := range s.state.DetachedLifecycles {
		if s.state.DetachedLifecycles[i].ID == cp.ID {
			s.state.DetachedLifecycles[i] = cp
			replaced = true
			break
		}
	}
	if !replaced {
		s.state.DetachedLifecycles = append(s.state.DetachedLifecycles, cp)
	}
	if err := s.saveLocked(); err != nil {
		s.state.DetachedLifecycles = prev
		return DetachedGuestLifecycle{}, err
	}
	return cloneDetachedGuestLifecycle(cp), nil
}

func (s *Store) PruneOldDetachedLifecycles(cutoff time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.DetachedLifecycles)
	kept := make([]DetachedGuestLifecycle, 0, len(s.state.DetachedLifecycles))
	removed := 0
	for _, dl := range s.state.DetachedLifecycles {
		if dl.Status == DetachedLifecycleCompleted {
			ref := dl.ExpiresAt
			if dl.CompletedAt != nil {
				ref = *dl.CompletedAt
			}
			if !ref.IsZero() && ref.Before(cutoff) {
				removed++
				continue
			}
		}
		kept = append(kept, dl)
	}
	if removed == 0 {
		return 0
	}
	s.state.DetachedLifecycles = kept
	if err := s.saveLocked(); err != nil {
		s.state.DetachedLifecycles = prev
		return 0
	}
	return removed
}

// --- Atomic Cross-Entity Store Transactions (F06 & F15) ---

// ApproveExtraTimeAskAtomic commits a TimeRule bonus adjustment, marks the
// MemberAsk approved, and allows atomic Bin-level updates (e.g. DecisionReceipt)
// in one saveLocked() commit.
func (s *Store) ApproveExtraTimeAskAtomic(
	binID, askID, ruleID string,
	mutateRule func(*TimeRule) (int, error),
	mutateAsk func(*Bin, *MemberAsk, TimeRule, int) error,
) (TimeRule, MemberAsk, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	binIdx := -1
	for i := range s.state.Bins {
		if s.state.Bins[i].ID == binID {
			binIdx = i
			break
		}
	}
	if binIdx == -1 {
		return TimeRule{}, MemberAsk{}, 0, ErrBinNotFound
	}
	ruleIdx := -1
	for i := range s.state.TimeRules {
		if s.state.TimeRules[i].BinID == binID && s.state.TimeRules[i].ID == ruleID {
			ruleIdx = i
			break
		}
	}
	if ruleIdx == -1 {
		return TimeRule{}, MemberAsk{}, 0, ErrTimeRuleNotFound
	}

	prevBin := s.state.Bins[binIdx]
	prevRule := s.state.TimeRules[ruleIdx]
	candBin := cloneBin(prevBin)
	candRule := cloneTimeRule(prevRule)

	askIdx := -1
	for i := range candBin.MemberAsks {
		if candBin.MemberAsks[i].ID == askID {
			askIdx = i
			break
		}
	}
	if askIdx == -1 {
		return TimeRule{}, MemberAsk{}, 0, ErrMemberAskNotFound
	}

	appliedDelta, err := mutateRule(&candRule)
	if err != nil {
		return TimeRule{}, MemberAsk{}, 0, err
	}
	now := time.Now().UTC()
	candRule = cloneTimeRule(candRule)
	candRule.UpdatedAt = now

	if err := mutateAsk(&candBin, &candBin.MemberAsks[askIdx], candRule, appliedDelta); err != nil {
		return TimeRule{}, MemberAsk{}, 0, err
	}
	candBin.UpdatedAt = now
	candBin.Revision = prevBin.Revision + 1

	s.state.TimeRules[ruleIdx] = candRule
	s.state.Bins[binIdx] = candBin
	if err := s.saveLocked(); err != nil {
		s.state.TimeRules[ruleIdx] = prevRule
		s.state.Bins[binIdx] = prevBin
		return TimeRule{}, MemberAsk{}, 0, err
	}
	savedAsk := candBin.MemberAsks[askIdx]
	savedAsk.ResolvedAt = cloneTimePtr(savedAsk.ResolvedAt)
	return cloneTimeRule(candRule), savedAsk, appliedDelta, nil
}

// CompleteTitlePassAskAtomic atomically activates a write-ahead TimedPass,
// marks its MemberAsk approved, and allows atomic Bin-level updates (e.g.
// DecisionReceipt) in one saveLocked() commit.
func (s *Store) CompleteTitlePassAskAtomic(
	binID, askID string,
	pass TimedPass,
	mutateAsk func(*Bin, *MemberAsk, TimedPass) error,
) (TimedPass, MemberAsk, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	binIdx := -1
	for i := range s.state.Bins {
		if s.state.Bins[i].ID == binID {
			binIdx = i
			break
		}
	}
	if binIdx == -1 {
		return TimedPass{}, MemberAsk{}, ErrBinNotFound
	}

	prevBin := s.state.Bins[binIdx]
	prevPasses := slices.Clone(s.state.TimedPasses)
	candBin := cloneBin(prevBin)

	askIdx := -1
	for i := range candBin.MemberAsks {
		if candBin.MemberAsks[i].ID == askID {
			askIdx = i
			break
		}
	}
	if askIdx == -1 {
		return TimedPass{}, MemberAsk{}, ErrMemberAskNotFound
	}

	cpPass := cloneTimedPass(pass)
	if strings.TrimSpace(cpPass.ID) == "" {
		cpPass.ID = NewTimedPassID()
	}
	if cpPass.CreatedAt.IsZero() {
		cpPass.CreatedAt = time.Now().UTC()
	}
	if err := mutateAsk(&candBin, &candBin.MemberAsks[askIdx], cpPass); err != nil {
		return TimedPass{}, MemberAsk{}, err
	}
	candBin.UpdatedAt = time.Now().UTC()
	candBin.Revision = prevBin.Revision + 1

	replaced := false
	for i := range s.state.TimedPasses {
		if s.state.TimedPasses[i].ID == cpPass.ID {
			s.state.TimedPasses[i] = cpPass
			replaced = true
			break
		}
	}
	if !replaced {
		s.state.TimedPasses = append(s.state.TimedPasses, cpPass)
		s.timedPassByID[cpPass.ID] = len(s.state.TimedPasses) - 1
	}
	s.state.Bins[binIdx] = candBin

	if err := s.saveLocked(); err != nil {
		s.state.Bins[binIdx] = prevBin
		s.state.TimedPasses = prevPasses
		s.rebuildIndexesLocked()
		return TimedPass{}, MemberAsk{}, err
	}
	savedAsk := candBin.MemberAsks[askIdx]
	savedAsk.ResolvedAt = cloneTimePtr(savedAsk.ResolvedAt)
	return cloneTimedPass(cpPass), savedAsk, nil
}

// RedeemTimeBankAtomic atomically applies a TimeRule daily bonus adjustment and
// deducts the exact applied delta from the member's Screen-Time Bank in one
// saveLocked() commit, rolling back both on persistence failure.
func (s *Store) RedeemTimeBankAtomic(
	binID, ruleID string,
	mutateRule func(*TimeRule) (int, error),
	mutateBin func(*Bin, TimeRule, int) error,
) (Bin, TimeRule, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	binIdx := -1
	for i := range s.state.Bins {
		if s.state.Bins[i].ID == binID {
			binIdx = i
			break
		}
	}
	if binIdx == -1 {
		return Bin{}, TimeRule{}, 0, ErrBinNotFound
	}
	ruleIdx := -1
	for i := range s.state.TimeRules {
		if s.state.TimeRules[i].BinID == binID && s.state.TimeRules[i].ID == ruleID {
			ruleIdx = i
			break
		}
	}
	if ruleIdx == -1 {
		return Bin{}, TimeRule{}, 0, ErrTimeRuleNotFound
	}

	prevBin := s.state.Bins[binIdx]
	prevRule := s.state.TimeRules[ruleIdx]
	candBin := cloneBin(prevBin)
	candRule := cloneTimeRule(prevRule)

	appliedDelta, err := mutateRule(&candRule)
	if err != nil {
		return Bin{}, TimeRule{}, 0, err
	}
	now := time.Now().UTC()
	candRule = cloneTimeRule(candRule)
	candRule.UpdatedAt = now

	if err := mutateBin(&candBin, candRule, appliedDelta); err != nil {
		return Bin{}, TimeRule{}, 0, err
	}
	candBin.UpdatedAt = now
	candBin.Revision = prevBin.Revision + 1

	s.state.TimeRules[ruleIdx] = candRule
	s.state.Bins[binIdx] = candBin
	if err := s.saveLocked(); err != nil {
		s.state.TimeRules[ruleIdx] = prevRule
		s.state.Bins[binIdx] = prevBin
		return Bin{}, TimeRule{}, 0, err
	}
	return cloneBin(candBin), cloneTimeRule(candRule), appliedDelta, nil
}

func (s *Store) CleanupMemberState(binID string, userID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := fmt.Sprintf("%d:", userID)
	changed := false
	prevBins := slices.Clone(s.state.Bins)
	prevCols := slices.Clone(s.state.Collections)

	for i := range s.state.Bins {
		if s.state.Bins[i].ID != binID {
			continue
		}
		p := cloneBin(s.state.Bins[i])
		binChanged := false
		if _, ok := p.MemberLifecycles[userID]; ok {
			delete(p.MemberLifecycles, userID)
			binChanged = true
		}
		if _, ok := p.OnboardingCompleted[userID]; ok {
			delete(p.OnboardingCompleted, userID)
			binChanged = true
		}
		if _, ok := p.AppliedHomeUsers[userID]; ok {
			delete(p.AppliedHomeUsers, userID)
			binChanged = true
		}
		for k := range p.AppliedHomeProfiles {
			if strings.HasPrefix(k, prefix) {
				delete(p.AppliedHomeProfiles, k)
				binChanged = true
			}
		}
		if len(p.ScopedHomeLayouts) > 0 {
			keptScopes := make([]ScopedHomeLayout, 0, len(p.ScopedHomeLayouts))
			for _, sl := range p.ScopedHomeLayouts {
				if (sl.ScopeKind == "user" || sl.ScopeKind == "profile") && sl.TargetUserID == userID {
					binChanged = true
					continue
				}
				if _, ok := sl.AppliedUsers[userID]; ok {
					delete(sl.AppliedUsers, userID)
					binChanged = true
				}
				for k := range sl.AppliedProfiles {
					if strings.HasPrefix(k, prefix) {
						delete(sl.AppliedProfiles, k)
						binChanged = true
					}
				}
				keptScopes = append(keptScopes, sl)
			}
			p.ScopedHomeLayouts = keptScopes
		}
		if len(p.RequestAutoRules) > 0 {
			for idx := range p.RequestAutoRules {
				if len(p.RequestAutoRules[idx].TargetProfileKeys) == 0 {
					continue
				}
				keptKeys := make([]string, 0, len(p.RequestAutoRules[idx].TargetProfileKeys))
				for _, k := range p.RequestAutoRules[idx].TargetProfileKeys {
					if strings.HasPrefix(k, prefix) {
						binChanged = true
						continue
					}
					keptKeys = append(keptKeys, k)
				}
				p.RequestAutoRules[idx].TargetProfileKeys = keptKeys
			}
		}
		if slices.Contains(p.ManagerUserIDs, userID) {
			keptMgrs := make([]int, 0, len(p.ManagerUserIDs))
			for _, mid := range p.ManagerUserIDs {
				if mid != userID {
					keptMgrs = append(keptMgrs, mid)
				}
			}
			p.ManagerUserIDs = keptMgrs
			binChanged = true
		}
		if _, ok := p.ManagerRoles[userID]; ok {
			delete(p.ManagerRoles, userID)
			binChanged = true
		}
		if slices.Contains(p.ProtectedManagerIDs, userID) {
			keptProt := make([]int, 0, len(p.ProtectedManagerIDs))
			for _, pid := range p.ProtectedManagerIDs {
				if pid != userID {
					keptProt = append(keptProt, pid)
				}
			}
			p.ProtectedManagerIDs = keptProt
			binChanged = true
		}
		if _, ok := p.TimeBanks[userID]; ok {
			delete(p.TimeBanks, userID)
			binChanged = true
		}
		userKey := PersonTargetKey(userID, "")
		if _, ok := p.PersonBonuses[userKey]; ok {
			delete(p.PersonBonuses, userKey)
			binChanged = true
		}
		if _, ok := p.PersonFreezes[userKey]; ok {
			delete(p.PersonFreezes, userKey)
			binChanged = true
		}
		for fk, fr := range p.PersonFreezes {
			if fr.UserID == userID {
				delete(p.PersonFreezes, fk)
				binChanged = true
			}
		}
		for dk, dev := range p.KnownDevices {
			if dev.UserID == userID || strings.HasPrefix(dk, prefix) {
				delete(p.KnownDevices, dk)
				binChanged = true
			}
		}
		if len(p.MemberAsks) > 0 {
			keptAsks := make([]MemberAsk, 0, len(p.MemberAsks))
			for _, a := range p.MemberAsks {
				if a.UserID == userID && a.Status == MemberAskStatusPending {
					binChanged = true
					continue
				}
				keptAsks = append(keptAsks, a)
			}
			p.MemberAsks = keptAsks
		}
		if binChanged {
			p.UpdatedAt = time.Now().UTC()
			p.Revision++
			s.state.Bins[i] = p
			changed = true
		}
		break
	}
	for i := range s.state.Collections {
		if s.state.Collections[i].BinID != binID {
			continue
		}
		if len(s.state.Collections[i].Mirrors) == 0 && len(s.state.Collections[i].TargetProfileKeys) == 0 {
			continue
		}
		col := cloneCollection(s.state.Collections[i])
		colChanged := false
		for k, ms := range col.Mirrors {
			if ms.UserID == userID || strings.HasPrefix(k, prefix) {
				delete(col.Mirrors, k)
				colChanged = true
			}
		}
		if len(col.TargetProfileKeys) > 0 {
			keptKeys := make([]string, 0, len(col.TargetProfileKeys))
			for _, k := range col.TargetProfileKeys {
				if strings.HasPrefix(k, prefix) {
					colChanged = true
					continue
				}
				keptKeys = append(keptKeys, k)
			}
			col.TargetProfileKeys = keptKeys
		}
		if colChanged {
			col.UpdatedAt = time.Now().UTC()
			s.state.Collections[i] = col
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		s.state.Bins = prevBins
		s.state.Collections = prevCols
		return err
	}
	return nil
}

func (s *Store) CleanupProfileState(binID string, userID int, profileID string) error {
	pid := strings.TrimSpace(profileID)
	if pid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	profKey := fmt.Sprintf("%d:%s", userID, pid)
	changed := false
	prevBins := slices.Clone(s.state.Bins)
	prevCols := slices.Clone(s.state.Collections)

	for i := range s.state.Bins {
		if s.state.Bins[i].ID != binID {
			continue
		}
		p := cloneBin(s.state.Bins[i])
		binChanged := false
		if _, ok := p.AppliedHomeProfiles[profKey]; ok {
			delete(p.AppliedHomeProfiles, profKey)
			binChanged = true
		}
		personProfKey := PersonTargetKey(userID, pid)
		if _, ok := p.PersonBonuses[personProfKey]; ok {
			delete(p.PersonBonuses, personProfKey)
			binChanged = true
		}
		if _, ok := p.PersonFreezes[personProfKey]; ok {
			delete(p.PersonFreezes, personProfKey)
			binChanged = true
		}
		if tb, ok := p.TimeBanks[userID]; ok && tb.ProfileBalances != nil {
			if _, hasBal := tb.ProfileBalances[personProfKey]; hasBal {
				delete(tb.ProfileBalances, personProfKey)
				p.TimeBanks[userID] = tb
				binChanged = true
			}
		}
		if len(p.ScopedHomeLayouts) > 0 {
			keptScopes := make([]ScopedHomeLayout, 0, len(p.ScopedHomeLayouts))
			for _, sl := range p.ScopedHomeLayouts {
				if sl.ScopeKind == "profile" && sl.TargetUserID == userID && sl.TargetProfileID == pid {
					binChanged = true
					continue
				}
				if _, ok := sl.AppliedProfiles[profKey]; ok {
					delete(sl.AppliedProfiles, profKey)
					binChanged = true
				}
				keptScopes = append(keptScopes, sl)
			}
			p.ScopedHomeLayouts = keptScopes
		}
		if len(p.RequestAutoRules) > 0 {
			for idx := range p.RequestAutoRules {
				if len(p.RequestAutoRules[idx].TargetProfileKeys) == 0 {
					continue
				}
				keptKeys := make([]string, 0, len(p.RequestAutoRules[idx].TargetProfileKeys))
				for _, k := range p.RequestAutoRules[idx].TargetProfileKeys {
					if k == profKey {
						binChanged = true
						continue
					}
					keptKeys = append(keptKeys, k)
				}
				p.RequestAutoRules[idx].TargetProfileKeys = keptKeys
			}
		}
		if len(p.MemberAsks) > 0 {
			keptAsks := make([]MemberAsk, 0, len(p.MemberAsks))
			for _, a := range p.MemberAsks {
				if a.UserID == userID && a.ProfileID == pid && a.Status == MemberAskStatusPending {
					binChanged = true
					continue
				}
				keptAsks = append(keptAsks, a)
			}
			p.MemberAsks = keptAsks
		}
		if binChanged {
			p.UpdatedAt = time.Now().UTC()
			p.Revision++
			s.state.Bins[i] = p
			changed = true
		}
		break
	}
	for i := range s.state.Collections {
		if s.state.Collections[i].BinID != binID {
			continue
		}
		if len(s.state.Collections[i].Mirrors) == 0 && len(s.state.Collections[i].TargetProfileKeys) == 0 {
			continue
		}
		col := cloneCollection(s.state.Collections[i])
		colChanged := false
		if _, ok := col.Mirrors[profKey]; ok {
			delete(col.Mirrors, profKey)
			colChanged = true
		}
		if len(col.TargetProfileKeys) > 0 {
			keptKeys := make([]string, 0, len(col.TargetProfileKeys))
			for _, k := range col.TargetProfileKeys {
				if k == profKey {
					colChanged = true
					continue
				}
				keptKeys = append(keptKeys, k)
			}
			col.TargetProfileKeys = keptKeys
		}
		if colChanged {
			col.UpdatedAt = time.Now().UTC()
			s.state.Collections[i] = col
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		s.state.Bins = prevBins
		s.state.Collections = prevCols
		return err
	}
	return nil
}

// RecordBinContentionSample updates 7-day decaying peak concurrency from
// timestamped samples and records saturation hits (at most once per 10 minutes
// per Bin), writing to disk only when peaks/samples change and rolling back
// in-memory state if persistence fails.
func (s *Store) RecordBinContentionSample(binID string, now time.Time, activeStreams, activeTranscodes, maxStreams, maxTranscodes int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, ok := s.binByID[binID]
	if !ok || idx < 0 || idx >= len(s.state.Bins) || s.state.Bins[idx].ID != binID {
		return nil
	}
	now = now.UTC()
	cutoff := now.Add(-7 * 24 * time.Hour)
	prev := s.state.Bins[idx]
	candidate := cloneBin(prev)
	p := &candidate

	dirty := false
	kept := make([]ContentionSample, 0, len(p.Contention.Samples))
	var lastSatAt time.Time
	var lastSampleAt time.Time
	peakStreams := 0
	peakTranscodes := 0
	for _, sm := range p.Contention.Samples {
		if sm.At.Before(cutoff) {
			dirty = true
			continue
		}
		kept = append(kept, sm)
		if sm.At.After(lastSampleAt) {
			lastSampleAt = sm.At
		}
		if sm.ActiveStreams > peakStreams {
			peakStreams = sm.ActiveStreams
		}
		if sm.ActiveTranscodes > peakTranscodes {
			peakTranscodes = sm.ActiveTranscodes
		}
		if (sm.StreamFull || sm.TranscodeFull) && sm.At.After(lastSatAt) {
			lastSatAt = sm.At
		}
	}
	p.Contention.Samples = kept

	streamFull := maxStreams > 0 && activeStreams >= maxStreams
	transcodeFull := maxTranscodes > 0 && activeTranscodes >= maxTranscodes
	isNewPeak := activeStreams > peakStreams || activeTranscodes > peakTranscodes
	isSat := streamFull || transcodeFull
	recentSatHit := !lastSatAt.IsZero() && now.Sub(lastSatAt) < 10*time.Minute
	periodicActiveSample := (activeStreams > 0 || activeTranscodes > 0) && (lastSampleAt.IsZero() || now.Sub(lastSampleAt) >= time.Hour)

	shouldAppend := (isSat && !recentSatHit) || isNewPeak || periodicActiveSample
	if shouldAppend {
		sample := ContentionSample{
			At:               now,
			ActiveStreams:    activeStreams,
			ActiveTranscodes: activeTranscodes,
			StreamFull:       streamFull && !recentSatHit,
			TranscodeFull:    transcodeFull && !recentSatHit,
		}
		p.Contention.Samples = append(p.Contention.Samples, sample)
		if len(p.Contention.Samples) > 2000 {
			p.Contention.Samples = p.Contention.Samples[len(p.Contention.Samples)-2000:]
		}
		if activeStreams > peakStreams {
			peakStreams = activeStreams
		}
		if activeTranscodes > peakTranscodes {
			peakTranscodes = activeTranscodes
		}
		if isSat && !recentSatHit {
			stamp := now
			p.Contention.LastSaturatedAt = &stamp
		}
		dirty = true
	}

	if p.Contention.PeakStreams7d != peakStreams {
		p.Contention.PeakStreams7d = peakStreams
		dirty = true
	}
	if p.Contention.PeakTranscodes7d != peakTranscodes {
		p.Contention.PeakTranscodes7d = peakTranscodes
		dirty = true
	}
	if p.Contention.LastSaturatedAt != nil && p.Contention.LastSaturatedAt.Before(cutoff) {
		p.Contention.LastSaturatedAt = nil
		dirty = true
	}

	if dirty {
		candidate.Revision = prev.Revision + 1
		s.state.Bins[idx] = candidate
		if err := s.saveLocked(); err != nil {
			s.state.Bins[idx] = prev
			return fmt.Errorf("persist contention sample for bin %q: %w", binID, err)
		}
	}
	return nil
}

func (s *Store) ListCollections(binID string) []SharedCollection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SharedCollection, 0)
	for _, c := range s.state.Collections {
		if c.BinID == binID {
			out = append(out, cloneCollection(c))
		}
	}
	return out
}

func (s *Store) GetCollection(binID, colID string) (SharedCollection, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.colByID[colID]; ok && idx >= 0 && idx < len(s.state.Collections) {
		c := s.state.Collections[idx]
		if c.BinID == binID && c.ID == colID {
			return cloneCollection(c), nil
		}
	}
	return SharedCollection{}, ErrCollectionNotFound
}

func (s *Store) CreateCollection(c SharedCollection) (SharedCollection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	c.ID = newID("col")
	if c.ItemIDs == nil {
		c.ItemIDs = []string{}
	}
	if c.Mirrors == nil {
		c.Mirrors = map[string]MirrorState{}
	}
	c.CreatedAt = now
	c.UpdatedAt = now
	stored := cloneCollection(c)
	s.state.Collections = append(s.state.Collections, stored)
	idx := len(s.state.Collections) - 1
	s.colByID[stored.ID] = idx
	binIdx, prevBinRev := s.bumpBinRevisionLocked(c.BinID)
	if err := s.saveLocked(); err != nil {
		s.state.Collections = s.state.Collections[:idx]
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		s.rebuildIndexesLocked()
		return SharedCollection{}, err
	}
	return cloneCollection(stored), nil
}

func (s *Store) UpdateCollection(binID, colID string, mutate func(*SharedCollection) error) (SharedCollection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.colByID[colID]
	if !ok || i < 0 || i >= len(s.state.Collections) || s.state.Collections[i].BinID != binID || s.state.Collections[i].ID != colID {
		return SharedCollection{}, ErrCollectionNotFound
	}
	candidate := cloneCollection(s.state.Collections[i])
	if err := mutate(&candidate); err != nil {
		return SharedCollection{}, err
	}
	candidate.UpdatedAt = time.Now().UTC()
	prev := s.state.Collections[i]
	s.state.Collections[i] = candidate
	binIdx, prevBinRev := s.bumpBinRevisionLocked(binID)
	if err := s.saveLocked(); err != nil {
		s.state.Collections[i] = prev
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		return SharedCollection{}, err
	}
	return cloneCollection(candidate), nil
}

func (s *Store) DeleteCollection(binID, colID string) error {
	return s.DeleteCollectionAtomicWithCleanups(binID, colID, nil)
}

// DeleteCollectionAtomicWithCleanups atomically persists any retryable
// PendingMirrorCleanup tombstones and removes the SharedCollection definition
// in one atomic saveLocked() commit so failed upstream deletions never lose
// their remote collection IDs.
func (s *Store) DeleteCollectionAtomicWithCleanups(binID, colID string, cleanups []PendingMirrorCleanup) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.colByID[colID]
	if !ok || i < 0 || i >= len(s.state.Collections) || s.state.Collections[i].BinID != binID || s.state.Collections[i].ID != colID {
		return ErrCollectionNotFound
	}
	prevCols := slices.Clone(s.state.Collections)
	prevCleanups := slices.Clone(s.state.PendingMirrorCleanups)
	for _, cln := range cleanups {
		s.state.UpsertPendingMirrorCleanup(cln)
	}
	s.state.Collections = append(s.state.Collections[:i], s.state.Collections[i+1:]...)
	binIdx, prevBinRev := s.bumpBinRevisionLocked(binID)
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.Collections = prevCols
		s.state.PendingMirrorCleanups = prevCleanups
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		s.rebuildIndexesLocked()
		return err
	}
	return nil
}

// --- Pending Collection Mirror Cleanup Tombstones (F19 & F20) ---

func (s *Store) ListPendingMirrorCleanups(binID string) []PendingMirrorCleanup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PendingMirrorCleanup, 0, len(s.state.PendingMirrorCleanups))
	for _, c := range s.state.PendingMirrorCleanups {
		if binID == "" || c.BinID == binID {
			out = append(out, clonePendingMirrorCleanup(c))
		}
	}
	return out
}

func (s *Store) UpsertPendingMirrorCleanup(c PendingMirrorCleanup) (PendingMirrorCleanup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.PendingMirrorCleanups)
	cp := clonePendingMirrorCleanup(c)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewMirrorCleanupID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	s.state.UpsertPendingMirrorCleanup(cp)
	if err := s.saveLocked(); err != nil {
		s.state.PendingMirrorCleanups = prev
		return PendingMirrorCleanup{}, err
	}
	for _, saved := range s.state.PendingMirrorCleanups {
		if saved.UserID == cp.UserID && saved.ProfileID == cp.ProfileID && saved.RemoteCollectionID == cp.RemoteCollectionID {
			return clonePendingMirrorCleanup(saved), nil
		}
	}
	return cp, nil
}

func (s *Store) DeletePendingMirrorCleanup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.state.PendingMirrorCleanups)
	kept := make([]PendingMirrorCleanup, 0, len(s.state.PendingMirrorCleanups))
	changed := false
	for _, c := range s.state.PendingMirrorCleanups {
		if c.ID == id {
			changed = true
			continue
		}
		kept = append(kept, c)
	}
	if !changed {
		return nil
	}
	s.state.PendingMirrorCleanups = kept
	if err := s.saveLocked(); err != nil {
		s.state.PendingMirrorCleanups = prev
		return err
	}
	return nil
}

func (s *Store) ListTimeRules(binID string) []TimeRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TimeRule, 0)
	for _, r := range s.state.TimeRules {
		if binID == "" || r.BinID == binID {
			out = append(out, cloneTimeRule(r))
		}
	}
	return out
}

func (s *Store) GetTimeRule(binID, ruleID string) (TimeRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if idx, ok := s.timeRuleByID[ruleID]; ok && idx >= 0 && idx < len(s.state.TimeRules) {
		r := s.state.TimeRules[idx]
		if r.BinID == binID && r.ID == ruleID {
			return cloneTimeRule(r), nil
		}
	}
	return TimeRule{}, ErrTimeRuleNotFound
}

func (s *Store) CreateTimeRule(r TimeRule) (TimeRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	r = cloneTimeRule(r)
	r.ID = newID("tr")
	r.CreatedAt = now
	r.UpdatedAt = now
	stored := cloneTimeRule(r)
	s.state.TimeRules = append(s.state.TimeRules, stored)
	idx := len(s.state.TimeRules) - 1
	s.timeRuleByID[stored.ID] = idx
	binIdx, prevBinRev := s.bumpBinRevisionLocked(r.BinID)
	if err := s.saveLocked(); err != nil {
		s.state.TimeRules = s.state.TimeRules[:idx]
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		s.rebuildIndexesLocked()
		return TimeRule{}, err
	}
	return cloneTimeRule(stored), nil
}

func (s *Store) UpdateTimeRule(binID, ruleID string, mutate func(*TimeRule) error) (TimeRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.timeRuleByID[ruleID]
	if !ok || i < 0 || i >= len(s.state.TimeRules) || s.state.TimeRules[i].BinID != binID || s.state.TimeRules[i].ID != ruleID {
		return TimeRule{}, ErrTimeRuleNotFound
	}
	candidate := cloneTimeRule(s.state.TimeRules[i])
	if err := mutate(&candidate); err != nil {
		return TimeRule{}, err
	}
	candidate = cloneTimeRule(candidate)
	candidate.UpdatedAt = time.Now().UTC()
	prev := s.state.TimeRules[i]
	s.state.TimeRules[i] = candidate
	binIdx, prevBinRev := s.bumpBinRevisionLocked(binID)
	if err := s.saveLocked(); err != nil {
		s.state.TimeRules[i] = prev
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		return TimeRule{}, err
	}
	return cloneTimeRule(candidate), nil
}

func (s *Store) DeleteTimeRule(binID, ruleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.timeRuleByID[ruleID]
	if !ok || i < 0 || i >= len(s.state.TimeRules) || s.state.TimeRules[i].BinID != binID || s.state.TimeRules[i].ID != ruleID {
		return ErrTimeRuleNotFound
	}
	prev := slices.Clone(s.state.TimeRules)
	s.state.TimeRules = append(s.state.TimeRules[:i], s.state.TimeRules[i+1:]...)
	binIdx, prevBinRev := s.bumpBinRevisionLocked(binID)
	s.rebuildIndexesLocked()
	if err := s.saveLocked(); err != nil {
		s.state.TimeRules = prev
		if binIdx >= 0 {
			s.state.Bins[binIdx].Revision = prevBinRev
		}
		s.rebuildIndexesLocked()
		return err
	}
	return nil
}

func (s *Store) ListBinTemplates() []BinTemplate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]BinTemplate, 0, len(s.state.BinTemplates))
	for _, t := range s.state.BinTemplates {
		out = append(out, cloneBinTemplate(t))
	}
	return out
}

func (s *Store) GetBinTemplate(id string) (BinTemplate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.state.BinTemplates {
		if t.ID == id {
			return cloneBinTemplate(t), nil
		}
	}
	return BinTemplate{}, ErrTemplateNotFound
}

func (s *Store) CreateBinTemplate(t BinTemplate) (BinTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t = cloneBinTemplate(t)
	t.Name = strings.TrimSpace(t.Name)
	for _, existing := range s.state.BinTemplates {
		if strings.EqualFold(existing.Name, t.Name) {
			return BinTemplate{}, ErrDuplicateTemplateName
		}
	}
	now := time.Now().UTC()
	t.ID = newID("tpl")
	if t.BudgetMode == "" {
		t.BudgetMode = BudgetModeOversubscribed
	}
	if t.MaxAccounts <= 0 {
		t.MaxAccounts = 8
	}
	if !t.AllowHomeLayout {
		t.AutoApplyHomeLayout = false
	}
	if t.RecommendedGroupMaxStreams < 0 {
		t.RecommendedGroupMaxStreams = 0
	}
	if t.RecommendedGroupMaxTranscodes < 0 {
		t.RecommendedGroupMaxTranscodes = 0
	}
	t.CreatedAt = now
	t.UpdatedAt = now
	s.state.BinTemplates = append(s.state.BinTemplates, t)
	if err := s.saveLocked(); err != nil {
		s.state.BinTemplates = s.state.BinTemplates[:len(s.state.BinTemplates)-1]
		return BinTemplate{}, err
	}
	return t, nil
}

func (s *Store) UpdateBinTemplate(id string, mutate func(*BinTemplate) error) (BinTemplate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.BinTemplates {
		if s.state.BinTemplates[i].ID != id {
			continue
		}
		candidate := cloneBinTemplate(s.state.BinTemplates[i])
		if err := mutate(&candidate); err != nil {
			return BinTemplate{}, err
		}
		candidate = cloneBinTemplate(candidate)
		candidate.Name = strings.TrimSpace(candidate.Name)
		for j, other := range s.state.BinTemplates {
			if j != i && strings.EqualFold(other.Name, candidate.Name) {
				return BinTemplate{}, ErrDuplicateTemplateName
			}
		}
		if candidate.BudgetMode == "" {
			candidate.BudgetMode = BudgetModeOversubscribed
		}
		if candidate.MaxAccounts <= 0 {
			candidate.MaxAccounts = 8
		}
		if !candidate.AllowHomeLayout {
			candidate.AutoApplyHomeLayout = false
		}
		if candidate.RecommendedGroupMaxStreams < 0 {
			candidate.RecommendedGroupMaxStreams = 0
		}
		if candidate.RecommendedGroupMaxTranscodes < 0 {
			candidate.RecommendedGroupMaxTranscodes = 0
		}
		candidate.UpdatedAt = time.Now().UTC()
		prev := s.state.BinTemplates[i]
		s.state.BinTemplates[i] = candidate
		if err := s.saveLocked(); err != nil {
			s.state.BinTemplates[i] = prev
			return BinTemplate{}, err
		}
		return candidate, nil
	}
	return BinTemplate{}, ErrTemplateNotFound
}

func (s *Store) DeleteBinTemplate(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.BinTemplates {
		if s.state.BinTemplates[i].ID == id {
			prev := slices.Clone(s.state.BinTemplates)
			s.state.BinTemplates = append(s.state.BinTemplates[:i], s.state.BinTemplates[i+1:]...)
			if err := s.saveLocked(); err != nil {
				s.state.BinTemplates = prev
				return err
			}
			return nil
		}
	}
	return ErrTemplateNotFound
}

func (s *Store) resolveBinNameLocked(binID string) string {
	if binID == "owner" {
		return "Owner / Templates"
	}
	if idx, ok := s.binByID[binID]; ok && idx >= 0 && idx < len(s.state.Bins) && s.state.Bins[idx].ID == binID {
		return s.state.Bins[idx].Name
	}
	return ""
}

func (s *Store) RecordAudit(entry AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry.ID = newID("aud")
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now().UTC()
	} else {
		entry.Timestamp = entry.Timestamp.UTC()
	}
	if strings.TrimSpace(entry.BinName) == "" {
		entry.BinName = s.resolveBinNameLocked(entry.BinID)
	}
	prev := slices.Clone(s.state.Audit)
	next := make([]AuditEntry, 0, min(len(s.state.Audit)+1, maxAuditEntries))
	next = append(next, entry)
	next = append(next, s.state.Audit...)
	if len(next) > maxAuditEntries {
		next = next[:maxAuditEntries]
	}
	s.state.Audit = next
	if err := s.saveLocked(); err != nil {
		s.state.Audit = prev
		return fmt.Errorf("persist audit entry %q: %w", entry.Action, err)
	}
	return nil
}

func (s *Store) ListAudit(binID string, limit int) []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 {
		limit = 50
	}
	out := make([]AuditEntry, 0, limit)
	for _, a := range s.state.Audit {
		if binID == "" || a.BinID == binID {
			if strings.TrimSpace(a.BinName) == "" {
				a.BinName = s.resolveBinNameLocked(a.BinID)
			}
			out = append(out, a)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func (s *Store) GetUserNotificationPrefs(userID int) NotificationPreferences {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if pref, ok := s.state.UserNotificationPrefs[userID]; ok {
		if strings.TrimSpace(pref.QuietHoursStart) == "" {
			pref.QuietHoursStart = "22:00"
		}
		if strings.TrimSpace(pref.QuietHoursEnd) == "" {
			pref.QuietHoursEnd = "07:00"
		}
		return pref
	}
	return DefaultNotificationPreferences()
}

func (s *Store) SetUserNotificationPrefs(userID int, pref NotificationPreferences) (NotificationPreferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := make(map[int]NotificationPreferences, len(s.state.UserNotificationPrefs))
	for k, v := range s.state.UserNotificationPrefs {
		prev[k] = v
	}
	if s.state.UserNotificationPrefs == nil {
		s.state.UserNotificationPrefs = make(map[int]NotificationPreferences)
	}
	if strings.TrimSpace(pref.QuietHoursStart) == "" {
		pref.QuietHoursStart = "22:00"
	}
	if strings.TrimSpace(pref.QuietHoursEnd) == "" {
		pref.QuietHoursEnd = "07:00"
	}
	pref.UpdatedAt = time.Now().UTC()
	s.state.UserNotificationPrefs[userID] = pref
	if err := s.saveLocked(); err != nil {
		s.state.UserNotificationPrefs = prev
		return NotificationPreferences{}, err
	}
	return pref, nil
}

// --- HH-18: Durable Maintenance Notices ---

func (s *Store) ListMaintenanceNotices() []MaintenanceNotice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]MaintenanceNotice, 0, len(s.state.MaintenanceNotices))
	for _, n := range s.state.MaintenanceNotices {
		out = append(out, cloneMaintenanceNotice(n))
	}
	return out
}

func (s *Store) GetMaintenanceNotice(id string) (MaintenanceNotice, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.state.MaintenanceNotices {
		if n.ID == id {
			return cloneMaintenanceNotice(n), nil
		}
	}
	return MaintenanceNotice{}, ErrMaintenanceNoticeNotFound
}

func (s *Store) CreateMaintenanceNotice(n MaintenanceNotice) (MaintenanceNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	cp := cloneMaintenanceNotice(n)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewMaintenanceNoticeID()
	}
	cp.Revision = 1
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	if strings.TrimSpace(cp.Status) == "" {
		cp.Status = MaintenanceNoticeStatusScheduled
	}
	prev := slices.Clone(s.state.MaintenanceNotices)
	next := make([]MaintenanceNotice, 0, min(len(s.state.MaintenanceNotices)+1, maxMaintenanceNotices))
	next = append(next, cp)
	next = append(next, s.state.MaintenanceNotices...)
	if len(next) > maxMaintenanceNotices {
		next = next[:maxMaintenanceNotices]
	}
	s.state.MaintenanceNotices = next
	if err := s.saveLocked(); err != nil {
		s.state.MaintenanceNotices = prev
		return MaintenanceNotice{}, err
	}
	return cloneMaintenanceNotice(cp), nil
}

func (s *Store) UpdateMaintenanceNotice(id string, mutate func(*MaintenanceNotice) error) (MaintenanceNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.MaintenanceNotices {
		if s.state.MaintenanceNotices[i].ID != id {
			continue
		}
		prev := s.state.MaintenanceNotices[i]
		cand := cloneMaintenanceNotice(prev)
		if err := mutate(&cand); err != nil {
			return MaintenanceNotice{}, err
		}
		cand = cloneMaintenanceNotice(cand)
		cand.ID = prev.ID
		cand.CreatedAt = prev.CreatedAt
		cand.Revision = prev.Revision + 1
		cand.UpdatedAt = time.Now().UTC()
		s.state.MaintenanceNotices[i] = cand
		if err := s.saveLocked(); err != nil {
			s.state.MaintenanceNotices[i] = prev
			return MaintenanceNotice{}, err
		}
		return cloneMaintenanceNotice(cand), nil
	}
	return MaintenanceNotice{}, ErrMaintenanceNoticeNotFound
}

// --- HH-20: Bounded Redacted Support Reports ---

func (s *Store) ListSupportReports(binID string) []SupportReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SupportReport, 0, len(s.state.SupportReports))
	for _, r := range s.state.SupportReports {
		if binID == "" || r.BinID == binID {
			out = append(out, cloneSupportReport(r))
		}
	}
	return out
}

func (s *Store) CreateSupportReport(rep SupportReport) (SupportReport, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idem := strings.TrimSpace(rep.IdempotencyKey)
	if idem != "" {
		for _, existing := range s.state.SupportReports {
			if existing.BinID == rep.BinID &&
				existing.ReporterUserID == rep.ReporterUserID &&
				existing.IdempotencyKey == idem {
				return cloneSupportReport(existing), true, nil
			}
		}
	}
	cp := cloneSupportReport(rep)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = NewSupportReportID()
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(cp.Status) == "" {
		cp.Status = "open"
	}
	prev := slices.Clone(s.state.SupportReports)
	next := make([]SupportReport, 0, min(len(s.state.SupportReports)+1, maxSupportReports))
	next = append(next, cp)
	next = append(next, s.state.SupportReports...)
	if len(next) > maxSupportReports {
		next = next[:maxSupportReports]
	}
	s.state.SupportReports = next
	if err := s.saveLocked(); err != nil {
		s.state.SupportReports = prev
		return SupportReport{}, false, err
	}
	return cloneSupportReport(cp), false, nil
}

// --- Server-Wide Variable Terminology ---

func (s *Store) setTerminologySnapshot(cfg TerminologyConfig) {
	norm := NormalizeTerminologyConfig(cfg)
	s.termMu.Lock()
	s.terminology = norm
	s.termMu.Unlock()
}

func (s *Store) GetTerminology() TerminologyConfig {
	s.termMu.RLock()
	cfg := s.terminology
	s.termMu.RUnlock()
	return NormalizeTerminologyConfig(cfg)
}

func (s *Store) UpdateTerminology(cfg TerminologyConfig) (TerminologyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := NormalizeTerminologyConfig(s.state.Terminology)
	next := NormalizeTerminologyConfig(cfg)
	if next.UpdatedAt == nil || next.UpdatedAt.IsZero() {
		now := time.Now().UTC()
		next.UpdatedAt = &now
	} else {
		u := next.UpdatedAt.UTC()
		next.UpdatedAt = &u
	}
	s.state.Terminology = next
	if err := s.saveLocked(); err != nil {
		s.state.Terminology = prev
		return TerminologyConfig{}, err
	}
	s.setTerminologySnapshot(next)
	return NormalizeTerminologyConfig(next), nil
}
