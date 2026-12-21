package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// Error wraps domain errors with an HTTP status code so routes return clean
// structured error responses.
type Error struct {
	Status  int
	Message string
	Payload map[string]any
}

func (e *Error) Error() string { return e.Message }

func errBadRequest(msg string) error { return &Error{Status: http.StatusBadRequest, Message: msg} }
func errForbidden(msg string) error  { return &Error{Status: http.StatusForbidden, Message: msg} }
func errNotFound(msg string) error   { return &Error{Status: http.StatusNotFound, Message: msg} }
func errConflict(msg string) error   { return &Error{Status: http.StatusConflict, Message: msg} }
func errConflictWithPayload(msg string, payload map[string]any) error {
	return &Error{Status: http.StatusConflict, Message: msg, Payload: payload}
}

// Viewer describes the authenticated Silo user extracted from trusted proxy
// headers injected by Silo's http_proxy.
type Viewer struct {
	UserID              int    `json:"user_id"`
	Admin               bool   `json:"admin"`
	UserName            string `json:"username"`
	ProfileID           string `json:"profile_id"`
	ProfileName         string `json:"profile_name"`
	ProfilePrimary      bool   `json:"profile_primary"`
	Theme               string `json:"theme"`
	AccessGroupID       int64  `json:"access_group_id"`
	ParentAccessGroupID int64  `json:"parent_access_group_id"`
}

// Config is the runtime connection configuration pushed by Silo's Runtime.Configure.
type Config struct {
	SiloBaseURL        string
	APIKey             string
	DataDir            string
	CredentialProvider siloclient.CredentialProvider
}

type cachedMediaDetail struct {
	detail    siloclient.RequestMediaDetail
	failed    bool
	fetchedAt time.Time
}

type keyedBinLockEntry struct {
	ch   chan struct{}
	refs int
}

type keyedBinLocker struct {
	guard sync.Mutex
	locks map[string]*keyedBinLockEntry
}

func newKeyedBinLocker() *keyedBinLocker {
	return &keyedBinLocker{
		locks: make(map[string]*keyedBinLockEntry),
	}
}

func (l *keyedBinLocker) acquireEntry(key string) *keyedBinLockEntry {
	l.guard.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*keyedBinLockEntry)
	}
	entry, ok := l.locks[key]
	if !ok {
		entry = &keyedBinLockEntry{ch: make(chan struct{}, 1)}
		l.locks[key] = entry
	}
	entry.refs++
	l.guard.Unlock()
	return entry
}

func (l *keyedBinLocker) releaseEntryRef(key string, entry *keyedBinLockEntry) {
	l.guard.Lock()
	entry.refs--
	if entry.refs == 0 && l.locks[key] == entry {
		delete(l.locks, key)
	}
	l.guard.Unlock()
}

func (l *keyedBinLocker) makeUnlock(key string, entry *keyedBinLockEntry) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			l.releaseEntryRef(key, entry)
			<-entry.ch
		})
	}
}

func (l *keyedBinLocker) Lock(key string) func() {
	entry := l.acquireEntry(key)
	entry.ch <- struct{}{}
	return l.makeUnlock(key, entry)
}

func (l *keyedBinLocker) TryLock(key string) (func(), bool) {
	entry := l.acquireEntry(key)
	select {
	case entry.ch <- struct{}{}:
		return l.makeUnlock(key, entry), true
	default:
		l.releaseEntryRef(key, entry)
		return nil, false
	}
}

func (l *keyedBinLocker) LockContext(ctx context.Context, key string) (func(), bool) {
	entry := l.acquireEntry(key)
	select {
	case entry.ch <- struct{}{}:
		return l.makeUnlock(key, entry), true
	case <-ctx.Done():
		l.releaseEntryRef(key, entry)
		return nil, false
	}
}

func (l *keyedBinLocker) Len() int {
	l.guard.Lock()
	defer l.guard.Unlock()
	return len(l.locks)
}

// PersistenceHealth reports observable store persistence failures for operator
// diagnostics and regression verification.
type PersistenceHealth struct {
	AuditWriteFailures       int64  `json:"audit_write_failures"`
	MaintenanceWriteFailures int64  `json:"maintenance_write_failures"`
	LastPersistenceError     string `json:"last_persistence_error,omitempty"`
	LastPersistenceErrorAt   string `json:"last_persistence_error_at,omitempty"`
}

type Service struct {
	mu             sync.RWMutex
	cfg            Config
	client         *siloclient.Client
	store          *store.Store
	awaitingConfig bool
	startupErr     error

	// Per-Bin write serialization (ref-counted, bounded, context-cancelable)
	// & independent single-flight guards for bulk reconciliation vs safety-critical watchdog.
	binLocks            *keyedBinLocker
	bulkLocks           *keyedBinLocker
	reconcileRunning    atomic.Bool
	watchdogTickRunning atomic.Bool
	watchdogBinCursor   atomic.Uint64

	// Short-TTL singleflight-coalesced dashboard read snapshot cache (F24)
	readCache *readSnapshotCache

	// Optional synchronization hook for F21 concurrency freshness tests
	hookMu                      sync.RWMutex
	beforeBackgroundBinLockHook func(jobKind, binID string)

	// Observable persistence durability error tracking
	persistMu            sync.RWMutex
	auditPersistFailures int64
	maintPersistFailures int64
	lastPersistErr       string
	lastPersistErrAt     time.Time

	// Time Controls watchdog & runtime enforcement state
	tcMu                sync.Mutex
	sentWarnings        map[string]bool
	greetedSessions     map[string]bool
	liveTracked         map[string]liveWatchSample
	lastKnownRuleUsage  map[string]quotaUsageSnapshot
	lastEnforcedAt      time.Time
	warningsSentToday   int
	stopsToday          int
	statsDay            string
	watchdogRunning     bool
	watchdogIntervalSec int
	nowFn               func() time.Time

	// Webhook delivery client, deduplication state & async bounded delivery queue (F22 & F26)
	whMu                        sync.Mutex
	webhookHTTP                 *http.Client
	allowPrivateWebhooksForTest bool
	whCooldowns                 map[string]time.Time
	seenPendingReqs             map[string]map[string]bool
	whQueueMu                   sync.Mutex
	whQueue                     chan webhookDeliveryJob
	whQueueCap                  int
	whWorkerCtx                 context.Context
	whWorkerCancel              context.CancelFunc
	whWorkersStarted            bool
	whClosed                    bool
	whWG                        sync.WaitGroup
	whPending                   atomic.Int64
	whFlushMu                   sync.Mutex
	whFlushCond                 *sync.Cond
	whCommitMu                  sync.Mutex
	whOutcomeMu                 sync.Mutex
	whPendingOutcomes           []webhookDeliveryOutcome
	whEnqueued                  atomic.Int64
	whDelivered                 atomic.Int64
	whFailed                    atomic.Int64
	whDropped                   atomic.Int64

	// Request metadata detail TTL cache (15 min positive / 60s negative, max 500 entries)
	reqMetaMu    sync.Mutex
	reqMetaCache map[string]cachedMediaDetail

	// Bounded idempotency caches for self-service device sign-out (HH-06) & safe activity undo (HH-17)
	selfRevokeMu            sync.Mutex
	recentSelfRevokedLogins map[string]time.Time
	activityUndoMu          sync.Mutex
	recentActivityUndos     map[string]time.Time

	// Service health & playback admission capability telemetry (HH-18 / HH-08)
	healthMu                 sync.RWMutex
	watchdogLastTickAt       time.Time
	watchdogLastErr          string
	watchdogLastErrAt        time.Time
	upstreamLastOKAt         time.Time
	upstreamLastErr          string
	upstreamLastErrAt        time.Time
	historyDegradedObserved  bool
	playbackAdmissionEnabled bool

	// Silo API key scope detection & capability cache (Issue #1)
	capMu        sync.RWMutex
	capCache     ServerCapabilities
	capFetchedAt time.Time
	capTTL       time.Duration
	capCacheKey  string
	capProbeMu   sync.Mutex
}

func (s *Service) ensureBinLocks() *keyedBinLocker {
	if s.binLocks == nil {
		s.mu.Lock()
		if s.binLocks == nil {
			s.binLocks = newKeyedBinLocker()
		}
		s.mu.Unlock()
	}
	return s.binLocks
}

func (s *Service) ensureBulkLocks() *keyedBinLocker {
	if s.bulkLocks == nil {
		s.mu.Lock()
		if s.bulkLocks == nil {
			s.bulkLocks = newKeyedBinLocker()
		}
		s.mu.Unlock()
	}
	return s.bulkLocks
}

func (s *Service) lockBin(binID string) func() {
	return s.ensureBinLocks().Lock(binID)
}

func (s *Service) tryLockBin(binID string) (func(), bool) {
	return s.ensureBinLocks().TryLock(binID)
}

func (s *Service) lockBinContext(ctx context.Context, binID string) (func(), bool) {
	return s.ensureBinLocks().LockContext(ctx, binID)
}

func (s *Service) lockBinBulk(binID string) func() {
	return s.ensureBulkLocks().Lock(binID)
}

func (s *Service) lockBinCount() int {
	if s.binLocks == nil {
		return 0
	}
	return s.binLocks.Len()
}

func (s *Service) setBeforeBackgroundBinLockHook(fn func(jobKind, binID string)) {
	s.hookMu.Lock()
	s.beforeBackgroundBinLockHook = fn
	s.hookMu.Unlock()
}

func (s *Service) invokeBeforeBackgroundBinLockHook(jobKind, binID string) {
	s.hookMu.RLock()
	fn := s.beforeBackgroundBinLockHook
	s.hookMu.RUnlock()
	if fn != nil {
		fn(jobKind, binID)
	}
}

func (s *Service) recordAudit(st *store.Store, entry store.AuditEntry) error {
	if st == nil {
		return nil
	}
	if err := st.RecordAudit(entry); err != nil {
		s.persistMu.Lock()
		s.auditPersistFailures++
		s.lastPersistErr = err.Error()
		s.lastPersistErrAt = s.now().UTC()
		s.persistMu.Unlock()
		log.Printf("silo-bins: WARNING: failed to persist audit entry action=%q bin=%q: %v", entry.Action, entry.BinID, err)
		return err
	}
	return nil
}

func (s *Service) recordMaintenancePersistenceError(op string, err error) {
	if err == nil {
		return
	}
	s.persistMu.Lock()
	s.maintPersistFailures++
	s.lastPersistErr = fmt.Sprintf("%s: %v", op, err)
	s.lastPersistErrAt = s.now().UTC()
	s.persistMu.Unlock()
	log.Printf("silo-bins: WARNING: persistence failure during %s: %v", op, err)
}

func (s *Service) PersistenceHealth() PersistenceHealth {
	s.persistMu.RLock()
	defer s.persistMu.RUnlock()
	h := PersistenceHealth{
		AuditWriteFailures:       s.auditPersistFailures,
		MaintenanceWriteFailures: s.maintPersistFailures,
		LastPersistenceError:     s.lastPersistErr,
	}
	if !s.lastPersistErrAt.IsZero() {
		h.LastPersistenceErrorAt = s.lastPersistErrAt.UTC().Format(time.RFC3339)
	}
	return h
}

func isProtectedBinManager(bin store.Bin, userID int) bool {
	return slices.Contains(bin.ManagerUserIDs, userID) || slices.Contains(bin.ProtectedManagerIDs, userID)
}

func canMutateCoManager(viewer Viewer, bin store.Bin, targetUserID int) bool {
	if viewer.Admin || targetUserID == viewer.UserID {
		return true
	}
	return !isProtectedBinManager(bin, targetUserID)
}

func fullManagerIDs(mgrIDs []int, mgrRoles map[int]string) []int {
	var out []int
	for _, uid := range mgrIDs {
		if uid <= 0 {
			continue
		}
		if mgrRoles != nil && strings.EqualFold(strings.TrimSpace(mgrRoles[uid]), store.ManagerRoleHelper) {
			continue
		}
		if !slices.Contains(out, uid) {
			out = append(out, uid)
		}
	}
	return out
}

func newBaseService() *Service {
	s := &Service{
		binLocks:                 newKeyedBinLocker(),
		bulkLocks:                newKeyedBinLocker(),
		readCache:                newReadSnapshotCache(),
		sentWarnings:             make(map[string]bool),
		greetedSessions:          make(map[string]bool),
		liveTracked:              make(map[string]liveWatchSample),
		webhookHTTP:              newSafeWebhookHTTPClient(),
		whCooldowns:              make(map[string]time.Time),
		seenPendingReqs:          make(map[string]map[string]bool),
		reqMetaCache:             make(map[string]cachedMediaDetail),
		playbackAdmissionEnabled: strings.EqualFold(strings.TrimSpace(os.Getenv("SILO_PLAYBACK_ADMISSION_ENABLED")), "true") || strings.TrimSpace(os.Getenv("SILO_PLAYBACK_ADMISSION_ENABLED")) == "1",
	}
	s.whFlushCond = sync.NewCond(&s.whFlushMu)
	return s
}

// Close stops background webhook workers and drains in-flight deliveries cleanly.
func (s *Service) Close() error {
	s.closeWebhookWorkers()
	return nil
}

func New(cfg Config) (*Service, error) {
	s := newBaseService()
	if err := s.Configure(cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// NewStartup initializes the service for plugin process startup.
// If defaultDataDir is not yet writable before Silo pushes Runtime.Configure,
// the service enters an explicit awaiting-configuration state (refusing durable
// writes until Configure succeeds) rather than substituting /tmp.
// Corrupt persistent state or unexpected I/O errors fail loudly with the
// wrapped original error.
func NewStartup(defaultDataDir string) (*Service, error) {
	if strings.TrimSpace(defaultDataDir) == "" {
		defaultDataDir = "/var/lib/silo/silo-bins"
	}
	svc, err := New(Config{DataDir: defaultDataDir})
	if err == nil {
		return svc, nil
	}
	if errors.Is(err, store.ErrDataDirUnavailable) && !errors.Is(err, store.ErrCorruptState) {
		s := newBaseService()
		s.cfg = Config{DataDir: filepath.Clean(strings.TrimSpace(defaultDataDir))}
		s.awaitingConfig = true
		s.startupErr = err
		log.Printf("silo-bins: default data dir %q unavailable before Configure (%v); starting in awaiting-configuration state", defaultDataDir, err)
		return s, nil
	}
	return nil, err
}

func (s *Service) AwaitingConfiguration() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.awaitingConfig
}

func (s *Service) StartupError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.startupErr
}

func (s *Service) Configure(cfg Config) error {
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = "/var/lib/silo/silo-bins"
	}
	cleanDir := filepath.Clean(strings.TrimSpace(cfg.DataDir))
	cfg.DataDir = cleanDir

	s.mu.RLock()
	existingStore := s.store
	existingDir := filepath.Clean(strings.TrimSpace(s.cfg.DataDir))
	s.mu.RUnlock()

	var st *store.Store
	if existingStore != nil && existingDir == cleanDir {
		st = existingStore
	} else {
		var err error
		st, err = store.Open(cleanDir)
		if err != nil {
			return err
		}
	}
	var cl *siloclient.Client
	if cfg.CredentialProvider != nil {
		cl = siloclient.NewWithCredentials(cfg.CredentialProvider)
	} else if strings.TrimSpace(cfg.SiloBaseURL) != "" && strings.TrimSpace(cfg.APIKey) != "" {
		cl = siloclient.New(cfg.SiloBaseURL, cfg.APIKey)
	}
	s.mu.Lock()
	s.cfg = cfg
	s.store = st
	s.client = cl
	s.awaitingConfig = false
	s.startupErr = nil
	s.mu.Unlock()
	s.reqMetaMu.Lock()
	s.reqMetaCache = make(map[string]cachedMediaDetail)
	s.reqMetaMu.Unlock()
	s.invalidateReadCache()
	s.resetServerCapabilities()
	if cl != nil && cl.Configured() {
		s.probeServerCapabilitiesBestEffort(context.Background())
	}
	return nil
}

func (s *Service) deps() (*store.Store, *siloclient.Client, error) {
	s.mu.RLock()
	st, cl, awaiting := s.store, s.client, s.awaitingConfig
	s.mu.RUnlock()
	if st == nil {
		if awaiting {
			return nil, nil, &Error{Status: http.StatusServiceUnavailable, Message: "Bins data directory is not configured yet. Configure a writable Bin Data Directory in Admin -> Plugins -> Bins."}
		}
		return nil, nil, &Error{Status: http.StatusServiceUnavailable, Message: "Bin store is not initialized."}
	}
	if cl == nil || !cl.Configured() {
		return st, nil, &Error{Status: http.StatusServiceUnavailable, Message: "Bins is not configured yet. Review the plugin settings and approved permissions in Admin -> Plugins -> Bins."}
	}
	return st, cl, nil
}

func (s *Service) Configured() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client != nil && s.client.Configured()
}

// TestConfiguration verifies connectivity, core read scopes, and probes
// optional least-privilege scopes against Silo.
func TestConfiguration(ctx context.Context, cfg Config) (bool, string) {
	ok, msg, _, _ := testConfigurationWithProbe(ctx, cfg)
	return ok, msg
}

// --- Bootstrap & Role Resolution ---

type BinSummary struct {
	ID                     string                `json:"id"`
	TemplateID             string                `json:"template_id,omitempty"`
	Name                   string                `json:"name"`
	Description            string                `json:"description"`
	AccessGroupID          int64                 `json:"access_group_id"`
	AccessGroupName        string                `json:"access_group_name,omitempty"`
	MaxAccounts            int                   `json:"max_accounts"`
	BudgetMode             string                `json:"budget_mode"`
	GroupMaxStreams        int                   `json:"group_max_streams"`
	GroupMaxTranscodes     int                   `json:"group_max_transcodes"`
	StreamPriority         int                   `json:"stream_priority"`
	GroupEvictionPolicy    string                `json:"group_eviction_policy"`
	GroupEvictPausedFirst  bool                  `json:"group_evict_paused_first"`
	AllowSubBins           bool                  `json:"allow_sub_bins"`
	AllowSharedCollections bool                  `json:"allow_shared_collections"`
	AllowHomeLayout        bool                  `json:"allow_home_layout"`
	AllowStopStreams       bool                  `json:"allow_stop_streams"`
	AllowRequestModeration bool                  `json:"allow_request_moderation"`
	AllowInsights          bool                  `json:"allow_insights"`
	AutoApplyHomeLayout    bool                  `json:"auto_apply_home_layout"`
	DormantAutoDisableDays int                   `json:"dormant_auto_disable_days,omitempty"`
	ManagerUserIDs         []int                 `json:"manager_user_ids"`
	ManagerRoles           map[int]string        `json:"manager_roles,omitempty"`
	MemberCount            int                   `json:"member_count"`
	SubBinCount            int                   `json:"sub_bin_count"`
	ReadOnlyProfile        bool                  `json:"read_only_profile"`
	RequestModerationMode  string                `json:"request_moderation_mode,omitempty"`
	SetupProgress          *SetupProgressSummary `json:"setup_progress,omitempty"`
}

type BootstrapResponse struct {
	Configured         bool                      `json:"configured"`
	Viewer             Viewer                    `json:"viewer"`
	DefaultMode        string                    `json:"default_mode"` // "owner" | "manager" | "member" | "unconfigured" | "none"
	ManagedBins        []BinSummary              `json:"managed_bins"`
	MemberBin          *BinSummary               `json:"member_bin,omitempty"`
	Terminology        store.ResolvedTerminology `json:"terminology"`
	ServerCapabilities ServerCapabilities        `json:"server_capabilities"`
}

func (s *Service) Bootstrap(ctx context.Context, viewer Viewer) (BootstrapResponse, error) {
	resp := BootstrapResponse{
		Configured:  s.Configured(),
		Viewer:      viewer,
		ManagedBins: []BinSummary{},
		Terminology: s.currentResolvedTerminology(),
	}
	st, cl, err := s.deps()
	if st == nil {
		if s.AwaitingConfiguration() {
			if viewer.Admin {
				resp.DefaultMode = "owner"
			} else {
				resp.DefaultMode = "unconfigured"
			}
			return resp, nil
		}
		return resp, err
	}
	if !resp.Configured {
		if viewer.Admin {
			resp.DefaultMode = "owner"
		} else {
			resp.DefaultMode = "unconfigured"
		}
		return resp, nil
	}

	resp.ServerCapabilities = s.ensureServerCapabilities(ctx)

	bins := st.ListBins()
	groups, _ := s.cachedListAccessGroups(ctx, cl)
	users, _ := s.cachedListUsers(ctx, cl)

	groupByID := make(map[int64]siloclient.AccessGroup, len(groups))
	childrenByParent := make(map[int64][]siloclient.AccessGroup)
	for _, g := range groups {
		id := g.NumericID()
		groupByID[id] = g
		if pid := g.NumericParentID(); pid > 0 {
			childrenByParent[pid] = append(childrenByParent[pid], g)
		}
	}

	// Always resolve the viewer's group membership authoritatively from Silo
	// rather than trusting header-supplied AccessGroupID / ParentAccessGroupID.
	viewer.AccessGroupID = 0
	viewer.ParentAccessGroupID = 0
	for _, u := range users {
		if u.NumericID() == viewer.UserID {
			gid := u.NumericGroupID()
			viewer.AccessGroupID = gid
			if g, ok := groupByID[gid]; ok {
				viewer.ParentAccessGroupID = g.NumericParentID()
			}
			break
		}
	}
	resp.Viewer = viewer

	summarize := func(p store.Bin, readOnly bool) BinSummary {
		parent := groupByID[p.AccessGroupID]
		childIDs := map[int64]bool{p.AccessGroupID: true}
		for _, ch := range childrenByParent[p.AccessGroupID] {
			childIDs[ch.NumericID()] = true
		}
		memberCount := 0
		for _, u := range users {
			if u.Role != "admin" && childIDs[u.NumericGroupID()] {
				memberCount++
			}
		}
		return BinSummary{
			ID:                     p.ID,
			TemplateID:             p.TemplateID,
			Name:                   p.Name,
			Description:            p.Description,
			AccessGroupID:          p.AccessGroupID,
			AccessGroupName:        parent.Name,
			MaxAccounts:            p.MaxAccounts,
			BudgetMode:             p.BudgetMode,
			GroupMaxStreams:        parent.GroupMaxStreams,
			GroupMaxTranscodes:     parent.GroupMaxTranscodes,
			StreamPriority:         parent.StreamPriority,
			GroupEvictionPolicy:    parent.GroupEvictionPolicy,
			GroupEvictPausedFirst:  parent.GroupEvictPausedFirst,
			AllowSubBins:           p.AllowSubBins,
			AllowSharedCollections: p.AllowSharedCollections,
			AllowHomeLayout:        p.AllowHomeLayout,
			AllowStopStreams:       p.AllowStopStreams,
			AllowRequestModeration: p.AllowRequestModeration,
			AllowInsights:          p.AllowInsights,
			AutoApplyHomeLayout:    p.AutoApplyHomeLayout,
			DormantAutoDisableDays: p.DormantAutoDisableDays,
			ManagerUserIDs:         p.ManagerUserIDs,
			ManagerRoles:           p.ManagerRoles,
			MemberCount:            memberCount,
			SubBinCount:            len(childrenByParent[p.AccessGroupID]),
			ReadOnlyProfile:        readOnly,
		}
	}

	for _, p := range bins {
		if viewer.Admin || slices.Contains(p.ManagerUserIDs, viewer.UserID) {
			readOnly := !viewer.Admin && !viewer.ProfilePrimary
			resp.ManagedBins = append(resp.ManagedBins, summarize(p, readOnly))
		}
	}

	if memberBin, ok := st.FindBinByGroup(viewer.AccessGroupID, viewer.ParentAccessGroupID); ok {
		sum := summarize(memberBin, false)
		resp.MemberBin = &sum
	}

	switch {
	case viewer.Admin:
		resp.DefaultMode = "owner"
	case len(resp.ManagedBins) > 0:
		resp.DefaultMode = "manager"
	case resp.MemberBin != nil:
		resp.DefaultMode = "member"
	default:
		resp.DefaultMode = "none"
	}
	return resp, nil
}

// --- Owner Setup (Admin Only) ---

type CrossBinDemandBinRef struct {
	BinID        string `json:"bin_id"`
	BinName      string `json:"bin_name"`
	MemberCount  int    `json:"member_count"`
	PendingCount int    `json:"pending_count"`
}

type CrossBinDemandItem struct {
	Key           string                 `json:"key"`
	MediaType     string                 `json:"media_type"`
	TmdbID        int                    `json:"tmdb_id,omitempty"`
	Title         string                 `json:"title"`
	Year          int                    `json:"year,omitempty"`
	BinCount      int                    `json:"bin_count"`
	MemberCount   int                    `json:"member_count"`
	RequestCount  int                    `json:"request_count"`
	PendingCount  int                    `json:"pending_count"`
	PendingReqIDs []string               `json:"pending_request_ids,omitempty"`
	Bins          []CrossBinDemandBinRef `json:"bins"`
	LatestAt      string                 `json:"latest_at"`
}

type CrossBinDemandApproveResult struct {
	Approved int      `json:"approved"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors,omitempty"`
}

type OwnerOverview struct {
	Bins           []BinSummary             `json:"bins"`
	BinTemplates   []store.BinTemplate      `json:"bin_templates"`
	TopLevelGroups []siloclient.AccessGroup `json:"top_level_groups"`
	CandidateUsers []siloclient.AdminUser   `json:"candidate_users"`
	RecentAudit    []store.AuditEntry       `json:"recent_audit"`
	UpgradeRadar   []BinUpgradeRadarRow     `json:"upgrade_radar"`
	DemandRadar    []CrossBinDemandItem     `json:"demand_radar,omitempty"`
}

func isExcludedDemandRequest(r siloclient.MediaRequest) bool {
	for _, v := range []string{r.Outcome, r.State, r.Status} {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "declined", "rejected", "cancelled", "canceled":
			return true
		}
	}
	return false
}

func buildOwnerDemandRadar(
	bins []store.Bin,
	childrenByParent map[int64][]siloclient.AccessGroup,
	nonAdminMembers []siloclient.AdminUser,
	requests []siloclient.MediaRequest,
) []CrossBinDemandItem {
	if len(bins) == 0 || len(requests) == 0 {
		return nil
	}

	binByGroupID := make(map[int64]store.Bin)
	for _, p := range bins {
		binByGroupID[p.AccessGroupID] = p
		for _, ch := range childrenByParent[p.AccessGroupID] {
			binByGroupID[ch.NumericID()] = p
		}
	}
	binByUserID := make(map[int]store.Bin, len(nonAdminMembers))
	for _, u := range nonAdminMembers {
		if u.Role == "admin" || u.IsOwner {
			continue
		}
		if p, ok := binByGroupID[u.NumericGroupID()]; ok {
			binByUserID[u.NumericID()] = p
		}
	}

	type binDemandAcc struct {
		binID        string
		binName      string
		members      map[int]bool
		pendingCount int
	}
	type itemDemandAcc struct {
		key           string
		mediaType     string
		tmdbID        int
		title         string
		year          int
		members       map[int]bool
		requestCount  int
		pendingCount  int
		pendingReqIDs []string
		pendingIDSet  map[string]bool
		bins          map[string]*binDemandAcc
		latestTime    time.Time
		latestRaw     string
	}

	grouped := make(map[string]*itemDemandAcc)
	for _, r := range requests {
		if isExcludedDemandRequest(r) {
			continue
		}
		uid := r.NumericUserID()
		bin, ok := binByUserID[uid]
		if !ok {
			continue
		}
		mt := strings.ToLower(strings.TrimSpace(r.MediaType))
		title := strings.TrimSpace(r.Title)
		if title == "" && r.TMDBID <= 0 {
			continue
		}
		var key string
		if r.TMDBID > 0 {
			key = fmt.Sprintf("%s:%d", mt, r.TMDBID)
		} else {
			key = fmt.Sprintf("%s:%s", mt, strings.ToLower(title))
		}

		acc, exists := grouped[key]
		if !exists {
			acc = &itemDemandAcc{
				key:          key,
				mediaType:    mt,
				tmdbID:       r.TMDBID,
				title:        title,
				members:      make(map[int]bool),
				pendingIDSet: make(map[string]bool),
				bins:         make(map[string]*binDemandAcc),
			}
			grouped[key] = acc
		}
		if acc.title == "" && title != "" {
			acc.title = title
		}
		if acc.tmdbID == 0 && r.TMDBID > 0 {
			acc.tmdbID = r.TMDBID
		}
		if acc.year == 0 && r.Year != nil && *r.Year > 0 {
			acc.year = *r.Year
		}

		acc.members[uid] = true
		acc.requestCount++

		pending := isPendingMediaRequest(r)
		if pending {
			acc.pendingCount++
			if rid := strings.TrimSpace(r.ID); rid != "" && !acc.pendingIDSet[rid] {
				acc.pendingIDSet[rid] = true
				acc.pendingReqIDs = append(acc.pendingReqIDs, rid)
			}
		}

		pAcc, pExists := acc.bins[bin.ID]
		if !pExists {
			pAcc = &binDemandAcc{
				binID:   bin.ID,
				binName: bin.Name,
				members: make(map[int]bool),
			}
			acc.bins[bin.ID] = pAcc
		}
		pAcc.members[uid] = true
		if pending {
			pAcc.pendingCount++
		}

		if rawTS := strings.TrimSpace(r.CreatedAt); rawTS != "" {
			if parsed, err := parseRFC3339Time(rawTS); err == nil {
				u := parsed.UTC()
				if acc.latestTime.IsZero() || u.After(acc.latestTime) {
					acc.latestTime = u
					acc.latestRaw = u.Format(time.RFC3339)
				}
			} else if acc.latestTime.IsZero() && rawTS > acc.latestRaw {
				acc.latestRaw = rawTS
			}
		}
	}

	type sortableDemand struct {
		item       CrossBinDemandItem
		latestTime time.Time
	}
	sortable := make([]sortableDemand, 0, len(grouped))
	for _, acc := range grouped {
		if len(acc.bins) < 1 {
			continue
		}
		binRefs := make([]CrossBinDemandBinRef, 0, len(acc.bins))
		for _, pa := range acc.bins {
			binRefs = append(binRefs, CrossBinDemandBinRef{
				BinID:        pa.binID,
				BinName:      pa.binName,
				MemberCount:  len(pa.members),
				PendingCount: pa.pendingCount,
			})
		}
		sort.Slice(binRefs, func(i, j int) bool {
			if binRefs[i].PendingCount != binRefs[j].PendingCount {
				return binRefs[i].PendingCount > binRefs[j].PendingCount
			}
			if binRefs[i].MemberCount != binRefs[j].MemberCount {
				return binRefs[i].MemberCount > binRefs[j].MemberCount
			}
			return strings.ToLower(binRefs[i].BinName) < strings.ToLower(binRefs[j].BinName)
		})

		sortable = append(sortable, sortableDemand{
			latestTime: acc.latestTime,
			item: CrossBinDemandItem{
				Key:           acc.key,
				MediaType:     acc.mediaType,
				TmdbID:        acc.tmdbID,
				Title:         acc.title,
				Year:          acc.year,
				BinCount:      len(binRefs),
				MemberCount:   len(acc.members),
				RequestCount:  acc.requestCount,
				PendingCount:  acc.pendingCount,
				PendingReqIDs: acc.pendingReqIDs,
				Bins:          binRefs,
				LatestAt:      acc.latestRaw,
			},
		})
	}

	sort.Slice(sortable, func(i, j int) bool {
		a, b := sortable[i], sortable[j]
		if a.item.BinCount != b.item.BinCount {
			return a.item.BinCount > b.item.BinCount
		}
		if a.item.PendingCount != b.item.PendingCount {
			return a.item.PendingCount > b.item.PendingCount
		}
		if a.item.MemberCount != b.item.MemberCount {
			return a.item.MemberCount > b.item.MemberCount
		}
		if !a.latestTime.Equal(b.latestTime) {
			return a.latestTime.After(b.latestTime)
		}
		if a.item.LatestAt != b.item.LatestAt {
			return a.item.LatestAt > b.item.LatestAt
		}
		return strings.ToLower(a.item.Title) < strings.ToLower(b.item.Title)
	})

	if len(sortable) > 40 {
		sortable = sortable[:40]
	}
	out := make([]CrossBinDemandItem, 0, len(sortable))
	for _, s := range sortable {
		out = append(out, s.item)
	}
	return out
}

func (s *Service) ApproveCrossBinDemand(ctx context.Context, viewer Viewer, requestIDs []string) (CrossBinDemandApproveResult, error) {
	if !viewer.Admin {
		return CrossBinDemandApproveResult{}, errForbidden("Only Silo server administrators can approve cross-bin demand.")
	}
	st, cl, err := s.deps()
	if err != nil {
		return CrossBinDemandApproveResult{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Cross-Bin demand approval"); err != nil {
		return CrossBinDemandApproveResult{}, err
	}
	defer s.invalidateReadCache()
	ids := uniqueNonEmptyStrings(requestIDs)
	if len(ids) == 0 {
		return CrossBinDemandApproveResult{}, errBadRequest("At least one request ID is required.")
	}
	if len(ids) > 50 {
		ids = ids[:50]
	}

	reqByID := make(map[string]siloclient.MediaRequest)
	if reqs, rErr := cl.ListRequests(ctx); rErr == nil {
		for _, r := range reqs {
			reqByID[r.ID] = r
		}
	}

	res := CrossBinDemandApproveResult{}
	titleSet := make(map[string]bool)
	titles := make([]string, 0, 4)
	for _, id := range ids {
		if existing, found := reqByID[id]; found {
			if !isPendingMediaRequest(existing) {
				continue
			}
			if t := strings.TrimSpace(existing.Title); t != "" && !titleSet[t] {
				titleSet[t] = true
				titles = append(titles, t)
			}
		}
		if err := cl.ApproveRequest(ctx, id, viewer.UserID); err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, err))
		} else {
			res.Approved++
		}
	}

	target := fmt.Sprintf("%d request(s)", len(ids))
	if len(titles) > 0 {
		if len(titles) > 3 {
			target = strings.Join(titles[:3], ", ") + fmt.Sprintf(" (+%d more)", len(titles)-3)
		} else {
			target = strings.Join(titles, ", ")
		}
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "owner.demand_radar.approve",
		Target:        target,
		Detail:        fmt.Sprintf("Approved %d pending request(s), %d failed", res.Approved, res.Failed),
	})
	return res, nil
}

func (s *Service) GetOwnerOverview(ctx context.Context, viewer Viewer) (OwnerOverview, error) {
	if !viewer.Admin {
		return OwnerOverview{}, errForbidden("Only Silo server administrators can access Owner Setup.")
	}
	st, cl, err := s.deps()
	if err != nil {
		return OwnerOverview{}, err
	}
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return OwnerOverview{}, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return OwnerOverview{}, err
	}

	groupByID := make(map[int64]siloclient.AccessGroup, len(groups))
	childrenByParent := make(map[int64][]siloclient.AccessGroup)
	topLevel := make([]siloclient.AccessGroup, 0)
	for _, g := range groups {
		id := g.NumericID()
		groupByID[id] = g
		if pid := g.NumericParentID(); pid > 0 {
			childrenByParent[pid] = append(childrenByParent[pid], g)
		} else {
			topLevel = append(topLevel, g)
		}
	}

	candidates := make([]siloclient.AdminUser, 0, len(users))
	nonAdminMembers := make([]siloclient.AdminUser, 0, len(users))
	allUsersByID := make(map[int]siloclient.AdminUser, len(users))
	for _, u := range users {
		candidates = append(candidates, u)
		allUsersByID[u.NumericID()] = u
		if u.Role != "admin" {
			nonAdminMembers = append(nonAdminMembers, u)
		}
	}

	bins := st.ListBins()
	summaries := make([]BinSummary, 0, len(bins))
	for _, p := range bins {
		parent := groupByID[p.AccessGroupID]
		groupSet := map[int64]bool{p.AccessGroupID: true}
		for _, ch := range childrenByParent[p.AccessGroupID] {
			groupSet[ch.NumericID()] = true
		}
		binMembers := make([]siloclient.AdminUser, 0)
		for _, u := range nonAdminMembers {
			if groupSet[u.NumericGroupID()] {
				binMembers = append(binMembers, u)
			}
		}
		setupProg := computeBinSetupProgress(st, p, binMembers, allUsersByID)
		summaries = append(summaries, BinSummary{
			ID:                     p.ID,
			TemplateID:             p.TemplateID,
			Name:                   p.Name,
			Description:            p.Description,
			AccessGroupID:          p.AccessGroupID,
			AccessGroupName:        parent.Name,
			MaxAccounts:            p.MaxAccounts,
			BudgetMode:             p.BudgetMode,
			GroupMaxStreams:        parent.GroupMaxStreams,
			GroupMaxTranscodes:     parent.GroupMaxTranscodes,
			StreamPriority:         parent.StreamPriority,
			GroupEvictionPolicy:    parent.GroupEvictionPolicy,
			GroupEvictPausedFirst:  parent.GroupEvictPausedFirst,
			AllowSubBins:           p.AllowSubBins,
			AllowSharedCollections: p.AllowSharedCollections,
			AllowHomeLayout:        p.AllowHomeLayout,
			AllowStopStreams:       p.AllowStopStreams,
			AllowRequestModeration: p.AllowRequestModeration,
			AllowInsights:          p.AllowInsights,
			AutoApplyHomeLayout:    p.AutoApplyHomeLayout,
			DormantAutoDisableDays: p.DormantAutoDisableDays,
			ManagerUserIDs:         p.ManagerUserIDs,
			ManagerRoles:           p.ManagerRoles,
			MemberCount:            len(binMembers),
			SubBinCount:            len(childrenByParent[p.AccessGroupID]),
			RequestModerationMode:  p.EffectiveRequestModerationMode(),
			SetupProgress:          &setupProg,
		})
	}

	var sessions []siloclient.PlaybackSession
	if s.hasSessionsSummaryScope(ctx) {
		sessions, _, _ = s.listSessionsByScope(ctx, cl)
	}
	upgradeRadar := buildOwnerUpgradeRadar(bins, groupByID, childrenByParent, nonAdminMembers, sessions, s.now().UTC())
	var demandRadar []CrossBinDemandItem
	if s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		if reqs, reqErr := cl.ListRequests(ctx); reqErr == nil {
			demandRadar = buildOwnerDemandRadar(bins, childrenByParent, nonAdminMembers, reqs)
		}
	}

	return OwnerOverview{
		Bins:           summaries,
		BinTemplates:   st.ListBinTemplates(),
		TopLevelGroups: topLevel,
		CandidateUsers: candidates,
		RecentAudit:    st.ListAudit("", 40),
		UpgradeRadar:   upgradeRadar,
		DemandRadar:    demandRadar,
	}, nil
}

type BinTemplateInput struct {
	Name                          string `json:"name"`
	Description                   string `json:"description"`
	MaxAccounts                   int    `json:"max_accounts"`
	BudgetMode                    string `json:"budget_mode"`
	AllowSubBins                  bool   `json:"allow_sub_bins"`
	AllowSharedCollections        bool   `json:"allow_shared_collections"`
	AllowHomeLayout               bool   `json:"allow_home_layout"`
	AllowStopStreams              bool   `json:"allow_stop_streams"`
	AllowRequestModeration        bool   `json:"allow_request_moderation"`
	AllowInsights                 bool   `json:"allow_insights"`
	AutoApplyHomeLayout           bool   `json:"auto_apply_home_layout"`
	DormantAutoDisableDays        int    `json:"dormant_auto_disable_days"`
	RecommendedGroupMaxStreams    int    `json:"recommended_group_max_streams"`
	RecommendedGroupMaxTranscodes int    `json:"recommended_group_max_transcodes"`

	providedFields map[string]bool
}

func (p *BinTemplateInput) UnmarshalJSON(data []byte) error {
	type alias BinTemplateInput
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = BinTemplateInput(raw)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		p.providedFields = make(map[string]bool, len(keys))
		for k := range keys {
			p.providedFields[k] = true
		}
	}
	return nil
}

func (p BinTemplateInput) hasField(name string) bool {
	return p.providedFields != nil && p.providedFields[name]
}

func (s *Service) ListBinTemplates(_ context.Context, viewer Viewer) ([]store.BinTemplate, error) {
	if !viewer.Admin {
		return nil, errForbidden("Only Silo server administrators can view Bin templates.")
	}
	st, _, err := s.deps()
	if st == nil {
		return nil, err
	}
	return st.ListBinTemplates(), nil
}

func (s *Service) CreateBinTemplate(_ context.Context, viewer Viewer, in BinTemplateInput) (store.BinTemplate, error) {
	if !viewer.Admin {
		return store.BinTemplate{}, errForbidden("Only Silo server administrators can create Bin templates.")
	}
	st, _, err := s.deps()
	if st == nil {
		return store.BinTemplate{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return store.BinTemplate{}, errBadRequest("Template name is required.")
	}
	if in.BudgetMode != "" && in.BudgetMode != store.BudgetModeOversubscribed && in.BudgetMode != store.BudgetModeStrictSeats {
		return store.BinTemplate{}, errBadRequest("Budget mode must be oversubscribed or strict_seats.")
	}
	if in.MaxAccounts < 0 || in.RecommendedGroupMaxStreams < 0 || in.RecommendedGroupMaxTranscodes < 0 {
		return store.BinTemplate{}, errBadRequest("Numeric limits must be zero or greater.")
	}
	if err := validateDormantDays(in.DormantAutoDisableDays); err != nil {
		return store.BinTemplate{}, err
	}
	allowInsights := in.AllowInsights
	if in.providedFields != nil && !in.hasField("allow_insights") {
		allowInsights = true
	}
	tpl, err := st.CreateBinTemplate(store.BinTemplate{
		Name:                          in.Name,
		Description:                   strings.TrimSpace(in.Description),
		MaxAccounts:                   in.MaxAccounts,
		BudgetMode:                    in.BudgetMode,
		AllowSubBins:                  in.AllowSubBins,
		AllowSharedCollections:        in.AllowSharedCollections,
		AllowHomeLayout:               in.AllowHomeLayout,
		AllowStopStreams:              in.AllowStopStreams,
		AllowRequestModeration:        in.AllowRequestModeration,
		AllowInsights:                 allowInsights,
		InsightsConfigured:            true,
		AutoApplyHomeLayout:           in.AllowHomeLayout && in.AutoApplyHomeLayout,
		DormantAutoDisableDays:        in.DormantAutoDisableDays,
		RecommendedGroupMaxStreams:    in.RecommendedGroupMaxStreams,
		RecommendedGroupMaxTranscodes: in.RecommendedGroupMaxTranscodes,
	})
	if errors.Is(err, store.ErrDuplicateTemplateName) {
		return store.BinTemplate{}, errConflict(err.Error())
	}
	if err != nil {
		return store.BinTemplate{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "template.create",
		Target:        tpl.Name,
		Detail:        fmt.Sprintf("Max accounts %d, mode %s", tpl.MaxAccounts, tpl.BudgetMode),
	})
	return tpl, nil
}

func (s *Service) UpdateBinTemplate(_ context.Context, viewer Viewer, templateID string, in BinTemplateInput) (store.BinTemplate, error) {
	if !viewer.Admin {
		return store.BinTemplate{}, errForbidden("Only Silo server administrators can update Bin templates.")
	}
	st, _, err := s.deps()
	if st == nil {
		return store.BinTemplate{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return store.BinTemplate{}, errBadRequest("Template name is required.")
	}
	if in.BudgetMode != "" && in.BudgetMode != store.BudgetModeOversubscribed && in.BudgetMode != store.BudgetModeStrictSeats {
		return store.BinTemplate{}, errBadRequest("Budget mode must be oversubscribed or strict_seats.")
	}
	if in.MaxAccounts < 0 || in.RecommendedGroupMaxStreams < 0 || in.RecommendedGroupMaxTranscodes < 0 {
		return store.BinTemplate{}, errBadRequest("Numeric limits must be zero or greater.")
	}
	if err := validateDormantDays(in.DormantAutoDisableDays); err != nil {
		return store.BinTemplate{}, err
	}
	updated, err := st.UpdateBinTemplate(templateID, func(t *store.BinTemplate) error {
		t.Name = in.Name
		t.Description = strings.TrimSpace(in.Description)
		t.MaxAccounts = in.MaxAccounts
		if in.BudgetMode != "" {
			t.BudgetMode = in.BudgetMode
		}
		t.AllowSubBins = in.AllowSubBins
		t.AllowSharedCollections = in.AllowSharedCollections
		t.AllowHomeLayout = in.AllowHomeLayout
		t.AllowStopStreams = in.AllowStopStreams
		t.AllowRequestModeration = in.AllowRequestModeration
		if in.providedFields == nil || in.hasField("allow_insights") {
			t.AllowInsights = in.AllowInsights
			t.InsightsConfigured = true
		}
		t.AutoApplyHomeLayout = in.AllowHomeLayout && in.AutoApplyHomeLayout
		if in.providedFields == nil || in.hasField("dormant_auto_disable_days") {
			t.DormantAutoDisableDays = in.DormantAutoDisableDays
		}
		t.RecommendedGroupMaxStreams = in.RecommendedGroupMaxStreams
		t.RecommendedGroupMaxTranscodes = in.RecommendedGroupMaxTranscodes
		return nil
	})
	if errors.Is(err, store.ErrTemplateNotFound) {
		return store.BinTemplate{}, errNotFound("Bin template not found.")
	}
	if errors.Is(err, store.ErrDuplicateTemplateName) {
		return store.BinTemplate{}, errConflict(err.Error())
	}
	if err != nil {
		return store.BinTemplate{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "template.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Max accounts %d, mode %s", updated.MaxAccounts, updated.BudgetMode),
	})
	return updated, nil
}

func (s *Service) DeleteBinTemplate(_ context.Context, viewer Viewer, templateID string) error {
	if !viewer.Admin {
		return errForbidden("Only Silo server administrators can delete Bin templates.")
	}
	st, _, err := s.deps()
	if st == nil {
		return err
	}
	tpl, err := st.GetBinTemplate(templateID)
	if errors.Is(err, store.ErrTemplateNotFound) {
		return errNotFound("Bin template not found.")
	}
	if err != nil {
		return err
	}
	if err := st.DeleteBinTemplate(templateID); err != nil {
		if errors.Is(err, store.ErrTemplateNotFound) {
			return errNotFound("Bin template not found.")
		}
		return err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "template.delete",
		Target:        tpl.Name,
		Detail:        "Removed Bin template",
	})
	return nil
}

type BinInput struct {
	TemplateID             string         `json:"template_id,omitempty"`
	Name                   string         `json:"name"`
	Description            string         `json:"description"`
	AccessGroupID          int64          `json:"access_group_id"`
	ManagerUserIDs         []int          `json:"manager_user_ids"`
	ManagerRoles           map[int]string `json:"manager_roles,omitempty"`
	MaxAccounts            int            `json:"max_accounts"`
	BudgetMode             string         `json:"budget_mode"`
	AllowSubBins           bool           `json:"allow_sub_bins"`
	AllowSharedCollections bool           `json:"allow_shared_collections"`
	AllowHomeLayout        bool           `json:"allow_home_layout"`
	AllowStopStreams       bool           `json:"allow_stop_streams"`
	AllowRequestModeration bool           `json:"allow_request_moderation"`
	RequestModerationMode  string         `json:"request_moderation_mode,omitempty"`
	AllowInsights          bool           `json:"allow_insights"`
	HistoryFailurePolicy   string         `json:"history_failure_policy,omitempty"`
	AutoApplyHomeLayout    bool           `json:"auto_apply_home_layout"`
	DormantAutoDisableDays int            `json:"dormant_auto_disable_days"`

	providedFields map[string]bool
}

func validateRequestModerationMode(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", store.RequestModerationModeDirect:
		return "", nil
	case store.RequestModerationModeTwoStage:
		return store.RequestModerationModeTwoStage, nil
	default:
		return "", errBadRequest("request_moderation_mode must be direct or two_stage_preapproval.")
	}
}

func validateHistoryFailurePolicy(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", store.HistoryFailurePolicyPreserve:
		return v, nil
	case store.HistoryFailurePolicyFailClosed:
		return store.HistoryFailurePolicyFailClosed, nil
	default:
		return "", errBadRequest("history_failure_policy must be preserve_last_known or fail_closed.")
	}
}

func validateAndNormalizeManagerRoles(managerIDs []int, roles map[int]string) (map[int]string, error) {
	if len(managerIDs) == 0 {
		return nil, nil
	}
	if len(roles) == 0 {
		return nil, nil
	}
	out := make(map[int]string, len(managerIDs))
	for uid, raw := range roles {
		if !slices.Contains(managerIDs, uid) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "", store.ManagerRoleFull:
			out[uid] = store.ManagerRoleFull
		case store.ManagerRoleHelper:
			out[uid] = store.ManagerRoleHelper
		default:
			return nil, errBadRequest(fmt.Sprintf("Invalid manager role %q (must be manager or helper).", raw))
		}
	}
	fullCount := 0
	for _, uid := range managerIDs {
		if out[uid] != store.ManagerRoleHelper {
			fullCount++
		}
	}
	if fullCount == 0 {
		return nil, errBadRequest("At least one Full Manager is required for this Bin.")
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func (p *BinInput) UnmarshalJSON(data []byte) error {
	type alias BinInput
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = BinInput(raw)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		p.providedFields = make(map[string]bool, len(keys))
		for k := range keys {
			p.providedFields[k] = true
		}
	}
	return nil
}

func (p BinInput) hasField(name string) bool {
	if p.providedFields == nil {
		return false
	}
	return p.providedFields[name]
}

func (s *Service) CreateBin(ctx context.Context, viewer Viewer, in BinInput) (store.Bin, error) {
	if !viewer.Admin {
		return store.Bin{}, errForbidden("Only Silo server administrators can create Bins.")
	}
	st, cl, err := s.deps()
	if err != nil {
		return store.Bin{}, err
	}
	defer s.invalidateReadCache()
	in.TemplateID = strings.TrimSpace(in.TemplateID)
	var tplName string
	if in.TemplateID != "" {
		tpl, err := st.GetBinTemplate(in.TemplateID)
		if errors.Is(err, store.ErrTemplateNotFound) {
			return store.Bin{}, errNotFound("Bin template not found.")
		}
		if err != nil {
			return store.Bin{}, err
		}
		tplName = tpl.Name
		if !in.hasField("description") && strings.TrimSpace(in.Description) == "" {
			in.Description = tpl.Description
		}
		if !in.hasField("max_accounts") && in.MaxAccounts == 0 {
			in.MaxAccounts = tpl.MaxAccounts
		}
		if !in.hasField("budget_mode") && strings.TrimSpace(in.BudgetMode) == "" {
			in.BudgetMode = tpl.BudgetMode
		}
		if !in.hasField("allow_sub_bins") && !in.AllowSubBins {
			in.AllowSubBins = tpl.AllowSubBins
		}
		if !in.hasField("allow_shared_collections") && !in.AllowSharedCollections {
			in.AllowSharedCollections = tpl.AllowSharedCollections
		}
		if !in.hasField("allow_home_layout") && !in.AllowHomeLayout {
			in.AllowHomeLayout = tpl.AllowHomeLayout
		}
		if !in.hasField("allow_stop_streams") && !in.AllowStopStreams {
			in.AllowStopStreams = tpl.AllowStopStreams
		}
		if !in.hasField("allow_request_moderation") && !in.AllowRequestModeration {
			in.AllowRequestModeration = tpl.AllowRequestModeration
		}
		if !in.hasField("allow_insights") && !in.AllowInsights {
			in.AllowInsights = tpl.AllowInsights
		}
		if !in.hasField("auto_apply_home_layout") && !in.AutoApplyHomeLayout {
			in.AutoApplyHomeLayout = tpl.AutoApplyHomeLayout
		}
		if !in.hasField("dormant_auto_disable_days") && in.DormantAutoDisableDays == 0 {
			in.DormantAutoDisableDays = tpl.DormantAutoDisableDays
		}
	} else {
		if !in.hasField("allow_insights") && !in.AllowInsights {
			in.AllowInsights = true
		}
	}
	if !in.AllowHomeLayout {
		in.AutoApplyHomeLayout = false
	}
	if err := validateDormantDays(in.DormantAutoDisableDays); err != nil {
		return store.Bin{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return store.Bin{}, errBadRequest("Bin name is required.")
	}
	if in.AccessGroupID <= 0 {
		return store.Bin{}, errBadRequest("A top-level Access Group is required.")
	}
	if in.BudgetMode != "" && in.BudgetMode != store.BudgetModeOversubscribed && in.BudgetMode != store.BudgetModeStrictSeats {
		return store.Bin{}, errBadRequest("Budget mode must be oversubscribed or strict_seats.")
	}
	historyPolicy, err := validateHistoryFailurePolicy(in.HistoryFailurePolicy)
	if err != nil {
		return store.Bin{}, err
	}
	grp, _, err := cl.GetAccessGroup(ctx, in.AccessGroupID)
	if err != nil {
		return store.Bin{}, fmt.Errorf("lookup access group %d: %w", in.AccessGroupID, err)
	}
	if grp.NumericParentID() > 0 {
		return store.Bin{}, errBadRequest("A Bin must be bound to a top-level Access Group, not a nested sub-group.")
	}
	mgrIDs := uniquePositiveInts(in.ManagerUserIDs)
	mgrRoles, err := validateAndNormalizeManagerRoles(mgrIDs, in.ManagerRoles)
	if err != nil {
		return store.Bin{}, err
	}
	bin, err := st.CreateBin(store.Bin{
		TemplateID:             in.TemplateID,
		Name:                   in.Name,
		Description:            strings.TrimSpace(in.Description),
		AccessGroupID:          in.AccessGroupID,
		ManagerUserIDs:         mgrIDs,
		ManagerRoles:           mgrRoles,
		ProtectedManagerIDs:    fullManagerIDs(mgrIDs, mgrRoles),
		MaxAccounts:            in.MaxAccounts,
		BudgetMode:             in.BudgetMode,
		AllowSubBins:           in.AllowSubBins,
		AllowSharedCollections: in.AllowSharedCollections,
		AllowHomeLayout:        in.AllowHomeLayout,
		AllowStopStreams:       in.AllowStopStreams,
		AllowRequestModeration: in.AllowRequestModeration,
		RequestModerationMode:  strings.TrimSpace(in.RequestModerationMode),
		AllowInsights:          in.AllowInsights,
		InsightsConfigured:     true,
		HistoryFailurePolicy:   historyPolicy,
		AutoApplyHomeLayout:    in.AutoApplyHomeLayout,
		DormantAutoDisableDays: in.DormantAutoDisableDays,
	})
	if errors.Is(err, store.ErrDuplicateBinGroup) {
		return store.Bin{}, errConflict(err.Error())
	}
	if err != nil {
		return store.Bin{}, err
	}
	detail := fmt.Sprintf("Bound to Access Group %q, max accounts %d, mode %s", grp.Name, bin.MaxAccounts, bin.BudgetMode)
	if tplName != "" {
		detail += fmt.Sprintf(" (from template %q)", tplName)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "bin.create",
		Target:        bin.Name,
		Detail:        detail,
	})
	return redactBinForOverview(bin), nil
}

func (s *Service) UpdateBin(ctx context.Context, viewer Viewer, binID string, in BinInput) (store.Bin, error) {
	if !viewer.Admin {
		return store.Bin{}, errForbidden("Only Silo server administrators can update Bins.")
	}
	unlock := s.lockBin(binID)
	defer unlock()
	defer s.invalidateReadCache()
	st, cl, err := s.deps()
	if err != nil {
		return store.Bin{}, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return store.Bin{}, errBadRequest("Bin name is required.")
	}
	if in.BudgetMode != "" && in.BudgetMode != store.BudgetModeOversubscribed && in.BudgetMode != store.BudgetModeStrictSeats {
		return store.Bin{}, errBadRequest("Budget mode must be oversubscribed or strict_seats.")
	}
	var historyPolicy string
	hasHistoryPolicy := in.hasField("history_failure_policy") || (in.providedFields == nil && strings.TrimSpace(in.HistoryFailurePolicy) != "")
	if hasHistoryPolicy {
		var pErr error
		historyPolicy, pErr = validateHistoryFailurePolicy(in.HistoryFailurePolicy)
		if pErr != nil {
			return store.Bin{}, pErr
		}
	}
	if in.hasField("dormant_auto_disable_days") || (in.providedFields == nil && in.DormantAutoDisableDays != 0) {
		if err := validateDormantDays(in.DormantAutoDisableDays); err != nil {
			return store.Bin{}, err
		}
	}
	if in.AccessGroupID > 0 {
		grp, _, err := cl.GetAccessGroup(ctx, in.AccessGroupID)
		if err != nil {
			return store.Bin{}, err
		}
		if grp.NumericParentID() > 0 {
			return store.Bin{}, errBadRequest("A Bin must be bound to a top-level Access Group.")
		}
	}
	mgrIDs := uniquePositiveInts(in.ManagerUserIDs)
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.Name = strings.TrimSpace(in.Name)
		p.Description = strings.TrimSpace(in.Description)
		if in.AccessGroupID > 0 {
			p.AccessGroupID = in.AccessGroupID
		}
		p.ManagerUserIDs = mgrIDs
		if in.hasField("manager_roles") || in.ManagerRoles != nil {
			mgrRoles, rErr := validateAndNormalizeManagerRoles(mgrIDs, in.ManagerRoles)
			if rErr != nil {
				return rErr
			}
			p.ManagerRoles = mgrRoles
		} else {
			mgrRoles, rErr := validateAndNormalizeManagerRoles(mgrIDs, p.ManagerRoles)
			if rErr != nil {
				return rErr
			}
			p.ManagerRoles = mgrRoles
		}
		p.ProtectedManagerIDs = fullManagerIDs(mgrIDs, p.ManagerRoles)
		if in.MaxAccounts > 0 {
			p.MaxAccounts = in.MaxAccounts
		}
		if in.BudgetMode != "" {
			p.BudgetMode = in.BudgetMode
		}
		p.AllowSubBins = in.AllowSubBins
		p.AllowSharedCollections = in.AllowSharedCollections
		p.AllowHomeLayout = in.AllowHomeLayout
		p.AllowStopStreams = in.AllowStopStreams
		p.AllowRequestModeration = in.AllowRequestModeration
		if in.hasField("request_moderation_mode") || (in.providedFields == nil && strings.TrimSpace(in.RequestModerationMode) != "") {
			mode, mErr := validateRequestModerationMode(in.RequestModerationMode)
			if mErr != nil {
				return mErr
			}
			p.RequestModerationMode = mode
		}
		if in.providedFields == nil || in.hasField("allow_insights") {
			p.AllowInsights = in.AllowInsights
			p.InsightsConfigured = true
		}
		if hasHistoryPolicy {
			p.HistoryFailurePolicy = historyPolicy
		}
		p.AutoApplyHomeLayout = in.AutoApplyHomeLayout
		if in.hasField("dormant_auto_disable_days") || (in.providedFields == nil && in.DormantAutoDisableDays > 0) {
			p.DormantAutoDisableDays = in.DormantAutoDisableDays
		}
		return nil
	})
	if errors.Is(err, store.ErrBinNotFound) {
		return store.Bin{}, errNotFound("Bin not found.")
	}
	if errors.Is(err, store.ErrDuplicateBinGroup) {
		return store.Bin{}, errConflict(err.Error())
	}
	if err != nil {
		return store.Bin{}, err
	}
	managerLabel := "Admins only"
	if len(updated.ManagerUserIDs) > 0 {
		names := make([]string, 0, len(updated.ManagerUserIDs))
		nameByID := make(map[int]string)
		if users, err := cl.ListUsers(ctx); err == nil {
			for _, u := range users {
				nameByID[u.NumericID()] = u.Username
			}
		}
		for _, uid := range updated.ManagerUserIDs {
			if name := nameByID[uid]; name != "" {
				names = append(names, name)
			} else {
				names = append(names, fmt.Sprintf("user #%d", uid))
			}
		}
		managerLabel = strings.Join(names, ", ")
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         updated.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "bin.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Managers: %s · max accounts %d · %s", managerLabel, updated.MaxAccounts, updated.BudgetMode),
	})
	return redactBinForOverview(updated), nil
}

func (s *Service) UpdateBinManagerRole(ctx context.Context, binID string, targetUserID int, role string, viewer Viewer) (store.Bin, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.Bin{}, err
	}
	cleanRole := strings.ToLower(strings.TrimSpace(role))
	if cleanRole != store.ManagerRoleFull && cleanRole != store.ManagerRoleHelper {
		return store.Bin{}, errBadRequest("Manager role must be manager or helper.")
	}
	if !slices.Contains(scope.bin.ManagerUserIDs, targetUserID) {
		return store.Bin{}, errBadRequest("Target user is not assigned as a manager of this Bin.")
	}
	if cleanRole == store.ManagerRoleHelper {
		if !viewer.Admin && targetUserID != viewer.UserID && (scope.bin.IsFullManager(targetUserID) || slices.Contains(scope.bin.ProtectedManagerIDs, targetUserID)) {
			return store.Bin{}, errForbidden("Only a server administrator can demote another Full Manager.")
		}
		otherFull := false
		for _, mid := range scope.bin.ManagerUserIDs {
			if mid != targetUserID && scope.bin.IsFullManager(mid) {
				otherFull = true
				break
			}
		}
		if !otherFull {
			return store.Bin{}, errBadRequest("At least one Full Manager is required for this Bin.")
		}
	}

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if p.ManagerRoles == nil {
			p.ManagerRoles = make(map[int]string, len(p.ManagerUserIDs))
		}
		p.ManagerRoles[targetUserID] = cleanRole
		if cleanRole == store.ManagerRoleFull {
			if !slices.Contains(p.ProtectedManagerIDs, targetUserID) {
				p.ProtectedManagerIDs = append(p.ProtectedManagerIDs, targetUserID)
			}
		} else if viewer.Admin {
			keptProt := make([]int, 0, len(p.ProtectedManagerIDs))
			for _, pid := range p.ProtectedManagerIDs {
				if pid != targetUserID {
					keptProt = append(keptProt, pid)
				}
			}
			p.ProtectedManagerIDs = keptProt
		}
		return nil
	})
	if err != nil {
		return store.Bin{}, err
	}

	targetName := fmt.Sprintf("user #%d", targetUserID)
	if m, ok := scope.memberByID[targetUserID]; ok && strings.TrimSpace(m.Username) != "" {
		targetName = m.Username
	} else if u, _, uErr := cl.GetUser(ctx, targetUserID); uErr == nil && strings.TrimSpace(u.Username) != "" {
		targetName = u.Username
	}
	roleLabel := "Full Manager"
	if cleanRole == store.ManagerRoleHelper {
		roleLabel = "Helper"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "manager.role_update",
		Target:        targetName,
		Detail:        fmt.Sprintf("Set Bin manager role to %s", roleLabel),
	})
	return redactBinForOverview(updated), nil
}

func (s *Service) AddBinManager(ctx context.Context, binID string, targetUserID int, role string, viewer Viewer) (store.Bin, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.Bin{}, err
	}
	if targetUserID <= 0 {
		return store.Bin{}, errBadRequest("Select a Bin member to assign.")
	}
	cleanRole := strings.ToLower(strings.TrimSpace(role))
	if cleanRole == "" {
		cleanRole = store.ManagerRoleHelper
	}
	if cleanRole != store.ManagerRoleFull && cleanRole != store.ManagerRoleHelper {
		return store.Bin{}, errBadRequest("Manager role must be manager or helper.")
	}
	member, inBin := scope.memberByID[targetUserID]
	targetName := ""
	if inBin {
		targetName = member.Username
	} else {
		if !viewer.Admin {
			return store.Bin{}, errForbidden("You can only assign existing members of this Bin as managers or helpers.")
		}
		u, _, uErr := cl.GetUser(ctx, targetUserID)
		if uErr != nil {
			return store.Bin{}, errBadRequest("Target user not found.")
		}
		targetName = u.Username
	}
	if strings.TrimSpace(targetName) == "" {
		targetName = fmt.Sprintf("user #%d", targetUserID)
	}

	alreadyAssigned := slices.Contains(scope.bin.ManagerUserIDs, targetUserID)
	if alreadyAssigned && cleanRole == store.ManagerRoleHelper {
		if !viewer.Admin && targetUserID != viewer.UserID && (scope.bin.IsFullManager(targetUserID) || slices.Contains(scope.bin.ProtectedManagerIDs, targetUserID)) {
			return store.Bin{}, errForbidden("Only a server administrator can demote another Full Manager.")
		}
		otherFull := false
		for _, mid := range scope.bin.ManagerUserIDs {
			if mid != targetUserID && scope.bin.IsFullManager(mid) {
				otherFull = true
				break
			}
		}
		if !otherFull {
			return store.Bin{}, errBadRequest("At least one Full Manager is required for this Bin.")
		}
	}

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if !slices.Contains(p.ManagerUserIDs, targetUserID) {
			p.ManagerUserIDs = append(p.ManagerUserIDs, targetUserID)
		}
		if p.ManagerRoles == nil {
			p.ManagerRoles = make(map[int]string, len(p.ManagerUserIDs))
		}
		p.ManagerRoles[targetUserID] = cleanRole
		if cleanRole == store.ManagerRoleFull {
			if !slices.Contains(p.ProtectedManagerIDs, targetUserID) {
				p.ProtectedManagerIDs = append(p.ProtectedManagerIDs, targetUserID)
			}
		} else if viewer.Admin {
			keptProt := make([]int, 0, len(p.ProtectedManagerIDs))
			for _, pid := range p.ProtectedManagerIDs {
				if pid != targetUserID {
					keptProt = append(keptProt, pid)
				}
			}
			p.ProtectedManagerIDs = keptProt
		}
		return nil
	})
	if err != nil {
		return store.Bin{}, err
	}

	roleLabel := "Full Manager"
	if cleanRole == store.ManagerRoleHelper {
		roleLabel = "Helper"
	}
	action := "manager.add"
	detail := fmt.Sprintf("Added as Bin %s", roleLabel)
	if alreadyAssigned {
		action = "manager.role_update"
		detail = fmt.Sprintf("Set Bin manager role to %s", roleLabel)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        action,
		Target:        targetName,
		Detail:        detail,
	})
	return redactBinForOverview(updated), nil
}

func (s *Service) RemoveBinManager(ctx context.Context, binID string, targetUserID int, viewer Viewer) (store.Bin, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.Bin{}, err
	}
	if !slices.Contains(scope.bin.ManagerUserIDs, targetUserID) {
		return store.Bin{}, errNotFound("Target user is not assigned as a manager or helper of this Bin.")
	}
	if !viewer.Admin && targetUserID != viewer.UserID && (scope.bin.IsFullManager(targetUserID) || slices.Contains(scope.bin.ProtectedManagerIDs, targetUserID)) {
		return store.Bin{}, errForbidden("Only a server administrator can remove another Full Manager.")
	}
	if scope.bin.IsFullManager(targetUserID) {
		otherFull := false
		for _, mid := range scope.bin.ManagerUserIDs {
			if mid != targetUserID && scope.bin.IsFullManager(mid) {
				otherFull = true
				break
			}
		}
		if !otherFull {
			return store.Bin{}, errBadRequest("At least one Full Manager is required for this Bin.")
		}
	}

	prevRoleLabel := "Full Manager"
	if scope.bin.IsHelper(targetUserID) {
		prevRoleLabel = "Helper"
	}

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		kept := make([]int, 0, len(p.ManagerUserIDs))
		for _, mid := range p.ManagerUserIDs {
			if mid != targetUserID {
				kept = append(kept, mid)
			}
		}
		p.ManagerUserIDs = kept
		delete(p.ManagerRoles, targetUserID)
		if viewer.Admin {
			keptProt := make([]int, 0, len(p.ProtectedManagerIDs))
			for _, pid := range p.ProtectedManagerIDs {
				if pid != targetUserID {
					keptProt = append(keptProt, pid)
				}
			}
			p.ProtectedManagerIDs = keptProt
		}
		return nil
	})
	if err != nil {
		return store.Bin{}, err
	}

	targetName := fmt.Sprintf("user #%d", targetUserID)
	if m, ok := scope.memberByID[targetUserID]; ok && strings.TrimSpace(m.Username) != "" {
		targetName = m.Username
	} else if u, _, uErr := cl.GetUser(ctx, targetUserID); uErr == nil && strings.TrimSpace(u.Username) != "" {
		targetName = u.Username
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "manager.remove",
		Target:        targetName,
		Detail:        fmt.Sprintf("Removed as Bin %s", prevRoleLabel),
	})
	return redactBinForOverview(updated), nil
}

func (s *Service) DeleteBin(_ context.Context, viewer Viewer, binID string) error {
	if !viewer.Admin {
		return errForbidden("Only Silo server administrators can delete Bins.")
	}
	unlock := s.lockBin(binID)
	defer unlock()
	defer s.invalidateReadCache()
	st, _, err := s.deps()
	if err != nil {
		return err
	}
	bin, err := st.GetBin(binID)
	if errors.Is(err, store.ErrBinNotFound) {
		return errNotFound("Bin not found.")
	}
	if err != nil {
		return err
	}
	rules := st.ListTimeRules(binID)
	if err := st.DeleteBin(binID); err != nil {
		return err
	}
	for _, r := range rules {
		s.clearRuleState(r.ID)
	}
	s.cleanupBinWebhookState(binID)
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		BinName:       bin.Name,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "bin.delete",
		Target:        bin.Name,
		Detail:        "Deleted Bin configuration (core Access Group and accounts untouched).",
	})
	return nil
}

// --- Bin Scope & Authorization Helpers ---

type binScope struct {
	bin         store.Bin
	parent      siloclient.AccessGroup
	subGroups   []siloclient.AccessGroup
	groupByID   map[int64]siloclient.AccessGroup
	members     []siloclient.AdminUser
	memberByID  map[int]siloclient.AdminUser
	memberIDSet map[int]bool
}

func (ps *binScope) assertGroupInBin(groupID int64) (siloclient.AccessGroup, error) {
	g, ok := ps.groupByID[groupID]
	if !ok {
		return siloclient.AccessGroup{}, errForbidden("Target access group is outside this Bin.")
	}
	return g, nil
}

func (ps *binScope) assertMemberInBin(userID int) (siloclient.AdminUser, error) {
	u, ok := ps.memberByID[userID]
	if !ok {
		return siloclient.AdminUser{}, errForbidden("Target account is not a non-admin member of this Bin.")
	}
	if u.Role == "admin" || u.IsOwner {
		return siloclient.AdminUser{}, errForbidden("Bin Managers cannot modify server administrator accounts.")
	}
	return u, nil
}

// validateFreshGroupInBin revalidates an access group ID against Silo directly
// before mutating, preventing stale ListAccessGroups snapshots from authorizing
// writes across reparented or moved groups.
func validateFreshGroupInBin(
	ctx context.Context,
	cl *siloclient.Client,
	bin store.Bin,
	groupID int64,
) (siloclient.AccessGroup, error) {
	if groupID <= 0 {
		return siloclient.AccessGroup{}, errForbidden("Target access group is outside this Bin.")
	}
	freshGroup, _, err := cl.GetAccessGroup(ctx, groupID)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	if freshGroup.NumericID() != groupID {
		return siloclient.AccessGroup{}, errForbidden("Target access group identity mismatch.")
	}
	if groupID == bin.AccessGroupID {
		if freshGroup.NumericParentID() > 0 {
			return siloclient.AccessGroup{}, errForbidden("Bin parent access group is no longer a top-level group.")
		}
		return freshGroup, nil
	}
	if freshGroup.NumericParentID() != bin.AccessGroupID {
		return siloclient.AccessGroup{}, errForbidden("Target access group is no longer inside this Bin.")
	}
	return freshGroup, nil
}

// validateFreshUserInBin revalidates the fresh AdminUser returned alongside an
// ETag immediately prior to mutation: identity, non-admin/non-owner role, and
// current group membership against the live Silo group hierarchy.
func validateFreshUserInBin(
	ctx context.Context,
	cl *siloclient.Client,
	bin store.Bin,
	expectedUserID int,
	freshUser siloclient.AdminUser,
) (siloclient.AccessGroup, error) {
	if freshUser.NumericID() != expectedUserID {
		return siloclient.AccessGroup{}, errForbidden("Target account identity mismatch.")
	}
	if freshUser.Role != "user" || freshUser.IsOwner {
		return siloclient.AccessGroup{}, errForbidden("Bin Managers cannot modify server administrator accounts.")
	}
	freshGID := freshUser.NumericGroupID()
	if freshGID <= 0 {
		return siloclient.AccessGroup{}, errForbidden("Target account is no longer assigned to this Bin.")
	}
	return validateFreshGroupInBin(ctx, cl, bin, freshGID)
}

func viewerBinRole(bin store.Bin, viewer Viewer) string {
	if viewer.Admin {
		return "admin"
	}
	return bin.RoleForUser(viewer.UserID)
}

func (s *Service) authorizeBinAccess(ctx context.Context, binID string, viewer Viewer, write, allowHelperWrite bool) (*store.Store, *siloclient.Client, *binScope, error) {
	st, cl, err := s.deps()
	if err != nil {
		return nil, nil, nil, err
	}
	bin, err := st.GetBin(binID)
	if errors.Is(err, store.ErrBinNotFound) {
		return nil, nil, nil, errNotFound("Bin not found.")
	}
	if err != nil {
		return nil, nil, nil, err
	}
	role := viewerBinRole(bin, viewer)
	if role == "" {
		return nil, nil, nil, errForbidden("You are not a manager of this Bin.")
	}
	if write && !viewer.Admin && !viewer.ProfilePrimary {
		return nil, nil, nil, errForbidden("Switch to your primary profile to make Bin management changes.")
	}
	if write && role == store.ManagerRoleHelper && !allowHelperWrite {
		return nil, nil, nil, errForbidden("Bin Helpers don't have permission for this action. Ask a primary Bin Manager.")
	}
	scope, err := loadBinScope(ctx, cl, bin)
	if err != nil {
		return nil, nil, nil, err
	}
	return st, cl, scope, nil
}

// authorizeManager requires full Bin Manager (or Server Admin) for write=true,
// while allowing both Full Managers and Helpers for read-only (write=false) views.
func (s *Service) authorizeManager(ctx context.Context, binID string, viewer Viewer, write bool) (*store.Store, *siloclient.Client, *binScope, error) {
	return s.authorizeBinAccess(ctx, binID, viewer, write, false)
}

// authorizeHelper permits Bin Helpers in addition to Full Managers and Server Admins
// for non-destructive day-to-day actions (approving requests/asks, stopping/freezing
// streams, granting time bonuses/reward bank deposits, timed passes, device nicknames).
func (s *Service) authorizeHelper(ctx context.Context, binID string, viewer Viewer, write bool) (*store.Store, *siloclient.Client, *binScope, error) {
	return s.authorizeBinAccess(ctx, binID, viewer, write, true)
}

type siloSnapshot struct {
	groups     []siloclient.AccessGroup
	users      []siloclient.AdminUser
	sessions   []siloclient.PlaybackSession
	sessionsOK bool
	requests   []siloclient.MediaRequest
	requestsOK bool
}

func (s *Service) fetchSiloSnapshot(ctx context.Context, cl *siloclient.Client, needSessions, needRequests bool) (*siloSnapshot, error) {
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return nil, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	snap := &siloSnapshot{
		groups: groups,
		users:  users,
	}
	if needSessions {
		if sessions, _, sErr := s.listSessionsByScope(ctx, cl); sErr == nil {
			snap.sessions = sessions
			snap.sessionsOK = true
		}
	}
	if needRequests {
		if reqs, rErr := cl.ListRequests(ctx); rErr == nil {
			snap.requests = reqs
			snap.requestsOK = true
		}
	}
	return snap, nil
}

func buildBinScopeFromSnapshot(bin store.Bin, groups []siloclient.AccessGroup, users []siloclient.AdminUser) (*binScope, error) {
	ps := &binScope{
		bin:         bin,
		subGroups:   []siloclient.AccessGroup{},
		members:     []siloclient.AdminUser{},
		groupByID:   make(map[int64]siloclient.AccessGroup),
		memberByID:  make(map[int]siloclient.AdminUser),
		memberIDSet: make(map[int]bool),
	}
	foundParent := false
	for _, g := range groups {
		id := g.NumericID()
		if id == bin.AccessGroupID {
			ps.parent = g
			ps.groupByID[id] = g
			foundParent = true
		}
	}
	if !foundParent {
		return nil, errNotFound("The Bin's backing Access Group no longer exists in Silo.")
	}
	for _, g := range groups {
		if g.NumericParentID() == bin.AccessGroupID {
			ps.subGroups = append(ps.subGroups, g)
			ps.groupByID[g.NumericID()] = g
		}
	}
	sort.Slice(ps.subGroups, func(i, j int) bool {
		return strings.ToLower(ps.subGroups[i].Name) < strings.ToLower(ps.subGroups[j].Name)
	})
	for _, u := range users {
		if u.Role == "admin" || u.IsOwner {
			continue
		}
		if _, ok := ps.groupByID[u.NumericGroupID()]; ok {
			ps.members = append(ps.members, u)
			ps.memberByID[u.NumericID()] = u
			ps.memberIDSet[u.NumericID()] = true
		}
	}
	return ps, nil
}

func loadBinScope(ctx context.Context, cl *siloclient.Client, bin store.Bin) (*binScope, error) {
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return nil, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	return buildBinScopeFromSnapshot(bin, groups, users)
}

// --- Bin Overview & Live Streams ---

type LiveBinSession struct {
	siloclient.PlaybackSession
	DeviceKey            string  `json:"device_key,omitempty"`
	DeviceNickname       string  `json:"device_nickname,omitempty"`
	DeviceCategory       string  `json:"device_category,omitempty"`
	DisplayTitle         string  `json:"display_title"`
	SubGroupName         string  `json:"sub_group_name"`
	EffectivePriority    int     `json:"effective_priority"`
	RemainingSeconds     float64 `json:"remaining_seconds"`
	IsTranscoding        bool    `json:"is_transcoding"`
	IsNextEvictionVictim bool    `json:"is_next_eviction_victim"`
}

type BinMemberView struct {
	siloclient.AdminUser
	SubGroupName string  `json:"sub_group_name"`
	IsSubGroup   bool    `json:"is_sub_group"`
	IsManager    bool    `json:"is_manager"`
	ManagerRole  string  `json:"manager_role,omitempty"`
	ExpiresAt    *string `json:"expires_at,omitempty"`
	ExpiryAction string  `json:"expiry_action,omitempty"`
	MemberNote   string  `json:"member_note,omitempty"`
	InactiveDays int     `json:"inactive_days"`
	IsDormant    bool    `json:"is_dormant"`
	IsExpired    bool    `json:"is_expired"`
}

type BinOverview struct {
	Bin                  store.Bin                `json:"bin"`
	ViewerRole           string                   `json:"viewer_role,omitempty"`
	ParentGroup          siloclient.AccessGroup   `json:"parent_group"`
	SubGroups            []siloclient.AccessGroup `json:"sub_groups"`
	Members              []BinMemberView          `json:"members"`
	ActiveStreams        int                      `json:"active_streams"`
	ActiveTranscodes     int                      `json:"active_transcodes"`
	PausedStreams        int                      `json:"paused_streams"`
	AllocatedStreams     int                      `json:"allocated_streams"`
	AllocatedTranscodes  int                      `json:"allocated_transcodes"`
	FullSessionTelemetry bool                     `json:"full_session_telemetry"`
	LiveSessions         []LiveBinSession         `json:"live_sessions"`
	Collections          []store.SharedCollection `json:"collections"`
	PendingRequestsCount int                      `json:"pending_requests_count"`
	PendingAsksCount     int                      `json:"pending_asks_count"`
	PendingInvitesCount  int                      `json:"pending_invites_count"`
	ActivePassesCount    int                      `json:"active_passes_count"`
	RecentAudit          []store.AuditEntry       `json:"recent_audit"`
	ReadOnlyProfile      bool                     `json:"read_only_profile"`
}

// authorizeReadOnlyCached loads Bin scope using the short-TTL singleflight read
// snapshot cache. Only used for read-only dashboard polling (Overview / Live Status);
// write paths always perform fresh authorization and target revalidation.
func (s *Service) authorizeManagerCached(ctx context.Context, binID string, viewer Viewer) (*store.Store, *siloclient.Client, *binScope, error) {
	st, cl, err := s.deps()
	if err != nil {
		return nil, nil, nil, err
	}
	bin, err := st.GetBin(binID)
	if errors.Is(err, store.ErrBinNotFound) {
		return nil, nil, nil, errNotFound("Bin not found.")
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if viewerBinRole(bin, viewer) == "" {
		return nil, nil, nil, errForbidden("You are not a manager of this Bin.")
	}
	groups, err := s.cachedListAccessGroups(ctx, cl)
	if err != nil {
		return nil, nil, nil, err
	}
	users, err := s.cachedListUsers(ctx, cl)
	if err != nil {
		return nil, nil, nil, err
	}
	scope, err := buildBinScopeFromSnapshot(bin, groups, users)
	if err != nil {
		return nil, nil, nil, err
	}
	return st, cl, scope, nil
}

// BinLiveStatus is a lightweight scoped live-polling payload returned by
// GET /api/bins/{id}/live-status so dashboard polling does not repeatedly
// serialize full member rosters, collections, or audit logs.
type BinLiveStatus struct {
	BinID                string           `json:"bin_id"`
	BinRevision          int64            `json:"bin_revision"`
	MemberCount          int              `json:"member_count"`
	AllocatedStreams     int              `json:"allocated_streams"`
	AllocatedTranscodes  int              `json:"allocated_transcodes"`
	ActiveStreams        int              `json:"active_streams"`
	ActiveTranscodes     int              `json:"active_transcodes"`
	PausedStreams        int              `json:"paused_streams"`
	FullSessionTelemetry bool             `json:"full_session_telemetry"`
	LiveSessions         []LiveBinSession `json:"live_sessions"`
	PendingRequestsCount int              `json:"pending_requests_count"`
	PendingAsksCount     int              `json:"pending_asks_count"`
	PendingInvitesCount  int              `json:"pending_invites_count"`
	ActivePassesCount    int              `json:"active_passes_count"`
	UpdatedAt            string           `json:"updated_at"`
}

func (s *Service) buildLiveBinSessions(scope *binScope, sessions []siloclient.PlaybackSession) ([]LiveBinSession, int, int) {
	live := make([]LiveBinSession, 0)
	activeTranscodes := 0
	pausedStreams := 0
	for _, sess := range sessions {
		uid := sess.NumericUserID()
		member, ok := scope.memberByID[uid]
		if !ok {
			continue
		}
		grp := scope.groupByID[member.NumericGroupID()]
		rem := sess.FileDuration - sess.PositionSeconds
		if rem < 0 {
			rem = 0
		}
		tr := sess.IsTranscoding()
		if tr {
			activeTranscodes++
		}
		if sess.IsPaused {
			pausedStreams++
		}
		devKey, devNick, devCat := resolveDeviceDisplayInfo(scope.bin, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform)
		live = append(live, LiveBinSession{
			PlaybackSession:   sess,
			DeviceKey:         devKey,
			DeviceNickname:    devNick,
			DeviceCategory:    devCat,
			DisplayTitle:      sess.DisplayTitle(),
			SubGroupName:      grp.Name,
			EffectivePriority: member.EffectivePolicy.StreamPriority,
			RemainingSeconds:  rem,
			IsTranscoding:     tr,
		})
	}
	markNextEvictionCandidate(live, scope.parent.GroupEvictionPolicy, scope.parent.GroupEvictPausedFirst)
	return live, activeTranscodes, pausedStreams
}

func (s *Service) GetBinLiveStatus(ctx context.Context, binID string, viewer Viewer) (BinLiveStatus, error) {
	st, cl, scope, err := s.authorizeManagerCached(ctx, binID, viewer)
	if err != nil {
		return BinLiveStatus{}, err
	}

	var sessions []siloclient.PlaybackSession
	var fullTelemetry bool
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, fullTelemetry, sessErr = s.cachedListSessions(ctx, cl)
		if sessErr == nil && len(sessions) > 0 {
			if unlock, ok := s.tryLockBin(scope.bin.ID); ok {
				if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
					scope.bin = freshBin
				}
				s.observeBinDevicesLocked(ctx, st, cl, scope, sessions)
				if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
					scope.bin = freshBin
				}
				unlock()
			}
		}
	}

	live, activeTranscodes, pausedStreams := s.buildLiveBinSessions(scope, sessions)
	now := s.now().UTC()
	allocStreams, allocTranscodes := 0, 0
	for _, m := range scope.members {
		allocStreams += m.EffectivePolicy.MaxStreams
		allocTranscodes += m.EffectivePolicy.MaxTranscodes
	}

	pendingReq := 0
	if s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		if reqs, err := s.cachedListRequests(ctx, cl); err == nil {
			for _, r := range reqs {
				if scope.memberIDSet[r.NumericUserID()] && isPendingMediaRequest(r) {
					pendingReq++
				}
			}
		}
	}
	pendingInv := 0
	if s.hasScope(ctx, siloclient.ScopeAdminInvitations) {
		if invs, err := s.cachedListInvitations(ctx, cl); err == nil {
			for _, inv := range invs {
				if _, ok := scope.groupByID[inv.NumericGroupID()]; ok && inv.Status == "pending" {
					pendingInv++
				}
			}
		}
	}

	activePasses := 0
	for _, tp := range st.ListTimedPasses(scope.bin.ID) {
		if !tp.Detached && store.IsLiveTimedPassStatus(tp.Status) && now.Before(tp.ExpiresAt) {
			activePasses++
		}
	}
	pendingAsks := 0
	for _, ask := range scope.bin.MemberAsks {
		if ask.Status == store.MemberAskStatusPending {
			pendingAsks++
		}
	}

	return BinLiveStatus{
		BinID:                scope.bin.ID,
		BinRevision:          scope.bin.Revision,
		MemberCount:          len(scope.members),
		AllocatedStreams:     allocStreams,
		AllocatedTranscodes:  allocTranscodes,
		ActiveStreams:        len(live),
		ActiveTranscodes:     activeTranscodes,
		PausedStreams:        pausedStreams,
		FullSessionTelemetry: fullTelemetry,
		LiveSessions:         live,
		PendingRequestsCount: pendingReq,
		PendingAsksCount:     pendingAsks,
		PendingInvitesCount:  pendingInv,
		ActivePassesCount:    activePasses,
		UpdatedAt:            now.Format(time.RFC3339),
	}, nil
}

func (s *Service) GetBinOverview(ctx context.Context, binID string, viewer Viewer) (BinOverview, error) {
	st, cl, scope, err := s.authorizeManagerCached(ctx, binID, viewer)
	if err != nil {
		return BinOverview{}, err
	}

	var sessions []siloclient.PlaybackSession
	var fullTelemetry bool
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, fullTelemetry, sessErr = s.cachedListSessions(ctx, cl)
	}
	canInvites := s.hasScope(ctx, siloclient.ScopeAdminInvitations)
	needsHelperReconcile := false
	if canInvites {
		for _, meta := range scope.bin.InviteMeta {
			if meta.IntendedRole == store.ManagerRoleHelper && meta.RevokedAt == nil && meta.ClaimedAt == nil {
				needsHelperReconcile = true
				break
			}
		}
	}
	if (sessErr == nil && len(sessions) > 0) || needsHelperReconcile {
		unlock := s.lockBin(scope.bin.ID)
		if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
			scope.bin = freshBin
		}
		if sessErr == nil && len(sessions) > 0 {
			s.observeBinDevicesLocked(ctx, st, cl, scope, sessions)
		}
		if needsHelperReconcile {
			s.reconcilePendingHelperInvitesLocked(ctx, st, cl, scope)
		}
		if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
			scope.bin = freshBin
		}
		unlock()
	}

	live, activeTranscodes, pausedStreams := s.buildLiveBinSessions(scope, sessions)

	now := s.now().UTC()
	memberViews := make([]BinMemberView, 0, len(scope.members))
	allocStreams, allocTranscodes := 0, 0
	for _, m := range scope.members {
		memberViews = append(memberViews, buildBinMemberView(m, scope, now))
		allocStreams += m.EffectivePolicy.MaxStreams
		allocTranscodes += m.EffectivePolicy.MaxTranscodes
	}

	pendingReq := 0
	if s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		if reqs, err := s.cachedListRequests(ctx, cl); err == nil {
			for _, r := range reqs {
				if scope.memberIDSet[r.NumericUserID()] && isPendingMediaRequest(r) {
					pendingReq++
				}
			}
		}
	}
	pendingInv := 0
	if canInvites {
		if invs, err := s.cachedListInvitations(ctx, cl); err == nil {
			for _, inv := range invs {
				if _, ok := scope.groupByID[inv.NumericGroupID()]; ok && inv.Status == "pending" {
					pendingInv++
				}
			}
		}
	}

	activePasses := 0
	for _, tp := range st.ListTimedPasses(scope.bin.ID) {
		if !tp.Detached && store.IsLiveTimedPassStatus(tp.Status) && now.Before(tp.ExpiresAt) {
			activePasses++
		}
	}

	pendingAsks := 0
	for _, ask := range scope.bin.MemberAsks {
		if ask.Status == store.MemberAskStatusPending {
			pendingAsks++
		}
	}

	binView := redactBinForOverview(scope.bin)

	return BinOverview{
		Bin:                  binView,
		ViewerRole:           viewerBinRole(scope.bin, viewer),
		ParentGroup:          scope.parent,
		SubGroups:            scope.subGroups,
		Members:              memberViews,
		ActiveStreams:        len(live),
		ActiveTranscodes:     activeTranscodes,
		PausedStreams:        pausedStreams,
		AllocatedStreams:     allocStreams,
		AllocatedTranscodes:  allocTranscodes,
		FullSessionTelemetry: fullTelemetry,
		LiveSessions:         live,
		Collections:          st.ListCollections(scope.bin.ID),
		PendingRequestsCount: pendingReq,
		PendingAsksCount:     pendingAsks,
		PendingInvitesCount:  pendingInv,
		ActivePassesCount:    activePasses,
		RecentAudit:          st.ListAudit(scope.bin.ID, 30),
		ReadOnlyProfile:      !viewer.Admin && !viewer.ProfilePrimary,
	}, nil
}

func markNextEvictionCandidate(sessions []LiveBinSession, policy string, pausedFirst bool) {
	if len(sessions) == 0 || policy == "" || policy == "none" {
		return
	}
	bestIdx := 0
	for i := 1; i < len(sessions); i++ {
		if sessionMoreEvictable(sessions[i], sessions[bestIdx], policy, pausedFirst) {
			bestIdx = i
		}
	}
	sessions[bestIdx].IsNextEvictionVictim = true
}

func sessionMoreEvictable(a, b LiveBinSession, policy string, pausedFirst bool) bool {
	if a.EffectivePriority != b.EffectivePriority {
		return a.EffectivePriority < b.EffectivePriority
	}
	if pausedFirst && a.IsPaused != b.IsPaused {
		return a.IsPaused
	}
	switch policy {
	case "longest_remaining":
		if a.RemainingSeconds != b.RemainingSeconds {
			return a.RemainingSeconds > b.RemainingSeconds
		}
	case "shortest_remaining":
		if a.RemainingSeconds != b.RemainingSeconds {
			return a.RemainingSeconds < b.RemainingSeconds
		}
	case "newest_started":
		if a.StartedAt != b.StartedAt {
			return a.StartedAt > b.StartedAt
		}
	case "oldest_started":
		if a.StartedAt != b.StartedAt {
			return a.StartedAt < b.StartedAt
		}
	}
	return a.SessionID < b.SessionID
}

func (s *Service) StopBinSession(ctx context.Context, binID, sessionID, reason string, viewer Viewer) error {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return errForbidden("Stopping live streams is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Stopping live streams"); err != nil {
		return err
	}
	defer s.invalidateReadCache()
	sessions, _, err := s.listSessionsByScope(ctx, cl)
	if err != nil {
		return err
	}
	var target *siloclient.PlaybackSession
	for i := range sessions {
		if sessions[i].SessionID == sessionID {
			target = &sessions[i]
			break
		}
	}
	if target == nil {
		return errNotFound("Live playback session not found.")
	}
	member, err := scope.assertMemberInBin(target.NumericUserID())
	if err != nil {
		return err
	}
	if err := cl.TerminateSession(ctx, sessionID, reason, viewer.UserID); err != nil {
		return err
	}
	now := s.now().UTC()
	cleanReason := strings.TrimSpace(reason)
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "session.stop",
		Target:        member.Username,
		Detail:        fmt.Sprintf("Stopped %q (reason: %s)", target.DisplayTitle(), cleanReason),
	})
	fields := []webhookField{
		{Name: "Member", Value: member.Username, Inline: true},
		{Name: "Title", Value: target.DisplayTitle(), Inline: true},
		{Name: "Stopped By", Value: viewer.UserName, Inline: true},
	}
	if cleanReason != "" {
		fields = append(fields, webhookField{Name: "Reason", Value: cleanReason, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventStreamStopped, sessionID, 0, webhookMessage{
		Title:       fmt.Sprintf("Stream Stopped: %s", member.Username),
		Description: fmt.Sprintf("%s stopped %s's stream of %q.", viewer.UserName, member.Username, target.DisplayTitle()),
		Color:       0xef4444,
		Fields:      fields,
		Timestamp:   now,
	})
	return nil
}

func (s *Service) MessageBinSession(ctx context.Context, binID, sessionID, text string, viewer Viewer) error {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return errForbidden("Playback session controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Messaging live sessions"); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errBadRequest("Message text is required.")
	}
	sessions, _, err := s.listSessionsByScope(ctx, cl)
	if err != nil {
		return err
	}
	var target *siloclient.PlaybackSession
	for i := range sessions {
		if sessions[i].SessionID == sessionID {
			target = &sessions[i]
			break
		}
	}
	if target == nil {
		return errNotFound("Live playback session not found.")
	}
	member, err := scope.assertMemberInBin(target.NumericUserID())
	if err != nil {
		return err
	}
	terms := s.currentTerms()
	if err := cl.MessageSessionTitled(ctx, sessionID, terms.ManagerRole, text, viewer.UserID); err != nil {
		return err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "session.message",
		Target:        member.Username,
		Detail:        fmt.Sprintf("Sent message to %q", target.DisplayTitle()),
	})
	return nil
}

// --- Sub-Bins (Child Access Groups) ---

type SubBinInput struct {
	Name                  string   `json:"name"`
	Description           string   `json:"description"`
	LibraryIDs            []string `json:"library_ids,omitempty"`
	MaxPlaybackQuality    string   `json:"max_playback_quality"`
	MaxStreams            int      `json:"max_streams"`
	MaxTranscodes         int      `json:"max_transcodes"`
	GroupMaxStreams       int      `json:"group_max_streams"`
	GroupMaxTranscodes    int      `json:"group_max_transcodes"`
	StreamPriority        int      `json:"stream_priority"`
	GroupEvictionPolicy   string   `json:"group_eviction_policy"`
	GroupEvictPausedFirst bool     `json:"group_evict_paused_first"`
	MaxProfiles           int      `json:"max_profiles"`
	TranscodeAllowed      bool     `json:"transcode_allowed"`
	AudioTranscodeAllowed bool     `json:"audio_transcode_allowed"`
	DownloadAllowed       bool     `json:"download_allowed"`
	RequestsAllowed       bool     `json:"requests_allowed"`
}

func buildClampedSubGroupBody(in SubBinInput, parent siloclient.AccessGroup) (map[string]any, error) {
	cleanQuality, err := validatePlaybackQuality(in.MaxPlaybackQuality)
	if err != nil {
		return nil, err
	}
	clampedLibs, err := validateAndClampLibraryIDs(in.LibraryIDs, parent.LibraryIDs)
	if err != nil {
		return nil, err
	}
	parentIDStr := strconv.FormatInt(parent.NumericID(), 10)
	maxStreams := clampPositive(in.MaxStreams, parent.MaxStreams)
	maxTranscodes := clampPositive(in.MaxTranscodes, parent.MaxTranscodes)
	groupMaxStreams := clampPositive(in.GroupMaxStreams, parent.GroupMaxStreams)
	groupMaxTranscodes := clampPositive(in.GroupMaxTranscodes, parent.GroupMaxTranscodes)
	if groupMaxStreams > 0 && (maxStreams == 0 || maxStreams > groupMaxStreams) {
		maxStreams = groupMaxStreams
	}
	if groupMaxTranscodes > 0 && (maxTranscodes == 0 || maxTranscodes > groupMaxTranscodes) {
		maxTranscodes = groupMaxTranscodes
	}
	maxProfiles := in.MaxProfiles
	if maxProfiles <= 0 {
		maxProfiles = parent.MaxProfiles
	}
	if parent.MaxProfiles > 0 && maxProfiles > parent.MaxProfiles {
		maxProfiles = parent.MaxProfiles
	}
	eviction := strings.TrimSpace(in.GroupEvictionPolicy)
	if eviction == "" {
		eviction = parent.GroupEvictionPolicy
	}
	if eviction == "" {
		eviction = "none"
	}
	body := map[string]any{
		"name":                           strings.TrimSpace(in.Name),
		"description":                    strings.TrimSpace(in.Description),
		"parent_group_id":                parentIDStr,
		"max_playback_quality":           stricterQuality(cleanQuality, parent.MaxPlaybackQuality),
		"max_streams":                    maxStreams,
		"max_transcodes":                 maxTranscodes,
		"group_max_streams":              groupMaxStreams,
		"group_max_transcodes":           groupMaxTranscodes,
		"max_remote_stream_bitrate_kbps": parent.MaxRemoteStreamBitrateKbps,
		"max_local_stream_bitrate_kbps":  parent.MaxLocalStreamBitrateKbps,
		"stream_priority":                clampStreamPriority(in.StreamPriority),
		"group_eviction_policy":          eviction,
		"group_evict_paused_first":       in.GroupEvictPausedFirst,
		"max_profiles":                   max(maxProfiles, 1),
		"transcode_allowed":              in.TranscodeAllowed && parent.TranscodeAllowed,
		"audio_transcode_allowed":        in.AudioTranscodeAllowed && parent.AudioTranscodeAllowed,
		"download_allowed":               in.DownloadAllowed && parent.DownloadAllowed,
		"download_transcode_allowed":     in.DownloadAllowed && parent.DownloadAllowed && parent.DownloadTranscodeAllowed,
		"requests_allowed":               in.RequestsAllowed && parent.RequestsAllowed,
		"is_default":                     false,
	}
	if len(clampedLibs) > 0 {
		body["library_ids"] = clampedLibs
	} else if parent.LibraryIDs != nil {
		body["library_ids"] = parent.LibraryIDs
	}
	if parent.AllowedPermissions != nil {
		body["allowed_permissions"] = parent.AllowedPermissions
	}
	return body, nil
}

func (s *Service) CreateSubBin(ctx context.Context, binID string, viewer Viewer, in SubBinInput) (siloclient.AccessGroup, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSubBins {
		return siloclient.AccessGroup{}, errForbidden("Sub-Bins are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminAccessGroupsSubgroups, "Sub-group management"); err != nil {
		return siloclient.AccessGroup{}, err
	}
	defer s.invalidateReadCache()
	if strings.TrimSpace(in.Name) == "" {
		return siloclient.AccessGroup{}, errBadRequest("Sub-Bin name is required.")
	}
	body, err := buildClampedSubGroupBody(in, scope.parent)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	created, err := cl.CreateAccessGroup(ctx, body, viewer.UserID)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "subbin.create",
		Target:        created.Name,
		Detail:        fmt.Sprintf("Pool %d streams / %d transcodes, priority %d", created.GroupMaxStreams, created.GroupMaxTranscodes, created.StreamPriority),
	})
	return created, nil
}

func (s *Service) UpdateSubBin(ctx context.Context, binID string, subGroupID int64, viewer Viewer, in SubBinInput) (siloclient.AccessGroup, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSubBins {
		return siloclient.AccessGroup{}, errForbidden("Sub-Bins are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminAccessGroupsSubgroups, "Sub-group management"); err != nil {
		return siloclient.AccessGroup{}, err
	}
	defer s.invalidateReadCache()
	if subGroupID == scope.parent.NumericID() {
		return siloclient.AccessGroup{}, errForbidden("Bin Managers cannot modify the parent Access Group ceiling.")
	}
	if _, err := scope.assertGroupInBin(subGroupID); err != nil {
		return siloclient.AccessGroup{}, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return siloclient.AccessGroup{}, errBadRequest("Sub-Bin name is required.")
	}
	freshGroup, etag, err := cl.GetAccessGroup(ctx, subGroupID)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	if freshGroup.NumericID() != subGroupID || freshGroup.NumericParentID() != scope.bin.AccessGroupID {
		return siloclient.AccessGroup{}, errForbidden("Target Sub-Bin is no longer a nested access group of this Bin.")
	}
	freshParent, err := validateFreshGroupInBin(ctx, cl, scope.bin, scope.bin.AccessGroupID)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	body, err := buildClampedSubGroupBody(in, freshParent)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	// F11: Recompute post-update Strict Seats allocations across all existing
	// members and reserved invitations/codes targeting this Sub-Bin.
	if scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		candGroup := freshGroup
		candGroup.MaxStreams, _ = body["max_streams"].(int)
		candGroup.MaxTranscodes, _ = body["max_transcodes"].(int)
		candGroup.GroupMaxStreams, _ = body["group_max_streams"].(int)
		candGroup.GroupMaxTranscodes, _ = body["group_max_transcodes"].(int)
		candGroup.TranscodeAllowed, _ = body["transcode_allowed"].(bool)
		if err := s.checkSubBinStrictSeats(ctx, cl, scope, freshParent, subGroupID, candGroup); err != nil {
			return siloclient.AccessGroup{}, err
		}
	}
	updated, err := cl.UpdateAccessGroup(ctx, subGroupID, etag, body, viewer.UserID)
	if err != nil {
		return siloclient.AccessGroup{}, err
	}
	s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "subbin.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Pool %d streams / %d transcodes, priority %d", updated.GroupMaxStreams, updated.GroupMaxTranscodes, updated.StreamPriority),
	})
	return updated, nil
}

func (s *Service) DeleteSubBin(ctx context.Context, binID string, subGroupID int64, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowSubBins {
		return errForbidden("Sub-Bins are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminAccessGroupsSubgroups, "Sub-group management"); err != nil {
		return err
	}
	defer s.invalidateReadCache()
	if subGroupID == scope.parent.NumericID() {
		return errForbidden("Bin Managers cannot delete the parent Access Group.")
	}
	if _, err := scope.assertGroupInBin(subGroupID); err != nil {
		return err
	}
	freshGroup, etag, err := cl.GetAccessGroup(ctx, subGroupID)
	if err != nil {
		return err
	}
	if freshGroup.NumericID() != subGroupID || freshGroup.NumericParentID() != scope.bin.AccessGroupID {
		return errForbidden("Target Sub-Bin is no longer a nested access group of this Bin.")
	}
	if err := cl.DeleteAccessGroup(ctx, subGroupID, etag, viewer.UserID); err != nil {
		return err
	}
	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		delete(p.SubBinOnboardings, subGroupID)
		if len(p.ScopedHomeLayouts) == 0 {
			return nil
		}
		kept := make([]store.ScopedHomeLayout, 0, len(p.ScopedHomeLayouts))
		for _, sl := range p.ScopedHomeLayouts {
			if sl.ScopeKind == "sub_group" && sl.TargetGroupID == subGroupID {
				continue
			}
			kept = append(kept, sl)
		}
		p.ScopedHomeLayouts = kept
		return nil
	}); err != nil {
		s.recordMaintenancePersistenceError("delete sub-bin local cleanup", err)
		return &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Sub-Bin was deleted in Silo, but cleaning up local Bin state failed: %v", err),
		}
	}
	s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "subbin.delete",
		Target:        freshGroup.Name,
		Detail:        "Deleted Sub-Bin nested access group.",
	})
	return nil
}

// --- Bin Members & Profiles ---

type MemberCreateInput struct {
	Username              string  `json:"username"`
	Email                 string  `json:"email"`
	Password              string  `json:"password"`
	RequirePasswordChange bool    `json:"require_password_change"`
	DefaultProfileName    string  `json:"default_profile_name"`
	AccessGroupID         int64   `json:"access_group_id"`
	MaxStreams            *int    `json:"max_streams"`
	MaxTranscodes         *int    `json:"max_transcodes"`
	StreamPriority        *int    `json:"stream_priority"`
	MaxProfiles           *int    `json:"max_profiles"`
	MaxPlaybackQuality    *string `json:"max_playback_quality"`
	TranscodeAllowed      *bool   `json:"transcode_allowed"`
	DownloadAllowed       *bool   `json:"download_allowed"`
	RequestsAllowed       *bool   `json:"requests_allowed"`
	ExpiresAt             *string `json:"expires_at,omitempty"`
	ExpiryAction          string  `json:"expiry_action,omitempty"`
	MemberNote            string  `json:"member_note,omitempty"`
}

type MemberUpdateInput struct {
	AccessGroupID      *int64  `json:"access_group_id"`
	Enabled            *bool   `json:"enabled"`
	MaxStreams         *int    `json:"max_streams"`
	MaxTranscodes      *int    `json:"max_transcodes"`
	StreamPriority     *int    `json:"stream_priority"`
	MaxProfiles        *int    `json:"max_profiles"`
	MaxPlaybackQuality *string `json:"max_playback_quality"`
	TranscodeAllowed   *bool   `json:"transcode_allowed"`
	DownloadAllowed    *bool   `json:"download_allowed"`
	RequestsAllowed    *bool   `json:"requests_allowed"`
	Password           *string `json:"password,omitempty"`
	ExpiresAt          *string `json:"expires_at,omitempty"`
	ExpiryAction       string  `json:"expiry_action,omitempty"`
	MemberNote         string  `json:"member_note,omitempty"`

	providedFields map[string]bool
}

func (m *MemberUpdateInput) UnmarshalJSON(data []byte) error {
	type alias MemberUpdateInput
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = MemberUpdateInput(raw)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		m.providedFields = make(map[string]bool, len(keys))
		for k := range keys {
			m.providedFields[k] = true
		}
	}
	return nil
}

func (m MemberUpdateInput) hasField(name string) bool {
	return m.providedFields != nil && m.providedFields[name]
}

type committedSeatSnapshot struct {
	members                int
	pendingInvites         int
	enabledCodeUses        int
	invitationsUnavailable bool
	binInvitations         []siloclient.Invitation
	allCodes               []siloclient.InviteCode
	binActiveCodes         []siloclient.InviteCode
}

func (s *Service) getBinCommittedSeatSnapshot(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	excludeCodeID string,
) (committedSeatSnapshot, error) {
	snap := committedSeatSnapshot{
		members: len(scope.members),
	}
	if !s.hasScope(ctx, siloclient.ScopeAdminInvitations) {
		snap.invitationsUnavailable = true
		return snap, nil
	}
	invs, err := cl.ListInvitations(ctx)
	if err != nil {
		return committedSeatSnapshot{}, fmt.Errorf("failed to verify Bin invitations for seat quota: %w", err)
	}
	for _, inv := range invs {
		if _, ok := scope.groupByID[inv.NumericGroupID()]; ok && inv.Status == "pending" {
			snap.pendingInvites++
			snap.binInvitations = append(snap.binInvitations, inv)
		}
	}
	codes, err := cl.ListInviteCodes(ctx)
	if err != nil {
		return committedSeatSnapshot{}, fmt.Errorf("failed to verify Bin invite codes for seat quota: %w", err)
	}
	snap.allCodes = codes
	ownedCodes := make(map[string]bool, len(scope.bin.InviteCodeIDs))
	for _, id := range scope.bin.InviteCodeIDs {
		ownedCodes[id] = true
	}
	for _, c := range codes {
		if c.ID == excludeCodeID || !c.Enabled {
			continue
		}
		_, groupInBin := scope.groupByID[c.NumericGroupID()]
		if !ownedCodes[c.ID] && !groupInBin {
			continue
		}
		if rem := c.MaxUses - c.UseCount; rem > 0 {
			snap.enabledCodeUses += rem
			snap.binActiveCodes = append(snap.binActiveCodes, c)
		}
	}
	return snap, nil
}

// computeClampedMemberSeats resolves the exact post-clamping stream and
// transcode seats a member will consume in targetGroup under parent, matching
// clampMemberPolicyFields so max_transcodes=0 clamping cannot bypass Strict Seats.
func computeClampedMemberSeats(
	group, parent siloclient.AccessGroup,
	reqMaxStreams, reqMaxTranscodes *int,
	reqTranscodeAllowed *bool,
) (effStreams int, effTranscodes int, effTranscodeAllowed bool) {
	streamCap := minPositive(group.MaxStreams, minPositive(group.GroupMaxStreams, parent.GroupMaxStreams))
	if reqMaxStreams != nil {
		effStreams = clampPositive(*reqMaxStreams, streamCap)
	} else {
		effStreams = group.MaxStreams
	}
	effTranscodeAllowed = group.TranscodeAllowed && parent.TranscodeAllowed
	if reqTranscodeAllowed != nil {
		effTranscodeAllowed = *reqTranscodeAllowed && effTranscodeAllowed
	}
	transcodeCap := minPositive(group.MaxTranscodes, minPositive(group.GroupMaxTranscodes, parent.GroupMaxTranscodes))
	if reqMaxTranscodes != nil {
		effTranscodes = clampPositive(*reqMaxTranscodes, transcodeCap)
	} else {
		effTranscodes = group.MaxTranscodes
	}
	return effStreams, effTranscodes, effTranscodeAllowed
}

func strictSeatsAllocatedTotal(
	scope *binScope,
	parent siloclient.AccessGroup,
	snap *committedSeatSnapshot,
	excludeUserID int,
	updatedGroupID int64,
	updatedGroup *siloclient.AccessGroup,
) (usedStreams int, usedTranscodes int, err error) {
	resolveGroup := func(gid int64) siloclient.AccessGroup {
		if updatedGroup != nil && gid == updatedGroupID {
			return *updatedGroup
		}
		if g, ok := scope.groupByID[gid]; ok {
			return g
		}
		return parent
	}

	for _, m := range scope.members {
		if m.NumericID() == excludeUserID {
			continue
		}
		mgid := m.NumericGroupID()
		if updatedGroup != nil && mgid == updatedGroupID {
			ms, mt, mta := computeClampedMemberSeats(*updatedGroup, parent, m.MaxStreams, m.MaxTranscodes, m.TranscodeAllowed)
			if parent.GroupMaxStreams > 0 && ms <= 0 {
				return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive stream limit for member %q.", m.Username))
			}
			usedStreams += ms
			if mta && parent.GroupMaxTranscodes > 0 {
				if mt <= 0 {
					return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive transcode limit for member %q.", m.Username))
				}
				usedTranscodes += mt
			}
			continue
		}
		grp := resolveGroup(mgid)
		ms := m.EffectivePolicy.MaxStreams
		if ms <= 0 && m.MaxStreams != nil {
			ms = *m.MaxStreams
		}
		if ms <= 0 {
			ms = grp.MaxStreams
		}
		usedStreams += ms
		if m.EffectivePolicy.TranscodeAllowed {
			mt := m.EffectivePolicy.MaxTranscodes
			if mt <= 0 && m.MaxTranscodes != nil {
				mt = *m.MaxTranscodes
			}
			if mt <= 0 {
				mt = grp.MaxTranscodes
			}
			usedTranscodes += mt
		}
	}

	if snap != nil {
		for _, inv := range snap.binInvitations {
			grp := resolveGroup(inv.NumericGroupID())
			if parent.GroupMaxStreams > 0 && grp.MaxStreams <= 0 {
				return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive stream limit on group %q for pending invitations.", grp.Name))
			}
			usedStreams += grp.MaxStreams
			if grp.TranscodeAllowed && parent.TranscodeAllowed && parent.GroupMaxTranscodes > 0 {
				if grp.MaxTranscodes <= 0 {
					return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive transcode limit on group %q for pending invitations.", grp.Name))
				}
				usedTranscodes += grp.MaxTranscodes
			}
		}
		for _, c := range snap.binActiveCodes {
			rem := c.MaxUses - c.UseCount
			if rem <= 0 {
				continue
			}
			gid := c.NumericGroupID()
			if gid <= 0 {
				gid = parent.NumericID()
			}
			grp := resolveGroup(gid)
			if parent.GroupMaxStreams > 0 && grp.MaxStreams <= 0 {
				return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive stream limit on group %q for active invite codes.", grp.Name))
			}
			usedStreams += rem * grp.MaxStreams
			if grp.TranscodeAllowed && parent.TranscodeAllowed && parent.GroupMaxTranscodes > 0 {
				if grp.MaxTranscodes <= 0 {
					return 0, 0, errBadRequest(fmt.Sprintf("Strict Seats budget mode requires an explicit positive transcode limit on group %q for active invite codes.", grp.Name))
				}
				usedTranscodes += rem * grp.MaxTranscodes
			}
		}
	}

	return usedStreams, usedTranscodes, nil
}

func (s *Service) checkStrictSeatsWithSnapshot(
	scope *binScope,
	snap *committedSeatSnapshot,
	excludeUserID int,
	targetGroup siloclient.AccessGroup,
	reqMaxStreams, reqMaxTranscodes *int,
	reqTranscodeAllowed *bool,
) error {
	if scope.bin.BudgetMode != store.BudgetModeStrictSeats {
		return nil
	}
	effStreams, effTranscodes, effTranscodeAllowed := computeClampedMemberSeats(targetGroup, scope.parent, reqMaxStreams, reqMaxTranscodes, reqTranscodeAllowed)
	usedStreams, usedTranscodes, err := strictSeatsAllocatedTotal(scope, scope.parent, snap, excludeUserID, 0, nil)
	if err != nil {
		return err
	}
	if scope.parent.GroupMaxStreams > 0 {
		if effStreams <= 0 {
			return errBadRequest("Strict Seats budget mode requires an explicit positive per-member stream limit.")
		}
		if usedStreams+effStreams > scope.parent.GroupMaxStreams {
			return errBadRequest(fmt.Sprintf("Strict Seats budget exceeded: %d allocated + %d requested exceeds Bin ceiling of %d streams.", usedStreams, effStreams, scope.parent.GroupMaxStreams))
		}
	}
	if effTranscodeAllowed && scope.parent.GroupMaxTranscodes > 0 {
		if effTranscodes <= 0 {
			return errBadRequest("Strict Seats budget mode requires an explicit positive per-member transcode limit when transcoding is enabled.")
		}
		if usedTranscodes+effTranscodes > scope.parent.GroupMaxTranscodes {
			return errBadRequest(fmt.Sprintf("Strict Seats transcode budget exceeded: %d allocated + %d requested exceeds Bin ceiling of %d transcodes.", usedTranscodes, effTranscodes, scope.parent.GroupMaxTranscodes))
		}
	}
	return nil
}

func (s *Service) checkStrictSeatsWithCtx(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	excludeUserID int,
	targetGroup siloclient.AccessGroup,
	reqMaxStreams, reqMaxTranscodes *int,
	reqTranscodeAllowed *bool,
) error {
	if scope.bin.BudgetMode != store.BudgetModeStrictSeats {
		return nil
	}
	snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
	if err != nil {
		return err
	}
	return s.checkStrictSeatsWithSnapshot(scope, &snap, excludeUserID, targetGroup, reqMaxStreams, reqMaxTranscodes, reqTranscodeAllowed)
}

func (s *Service) checkStrictSeatsForReservedSeats(
	scope *binScope,
	snap *committedSeatSnapshot,
	targetGroup siloclient.AccessGroup,
	addedSeats int,
) error {
	if scope.bin.BudgetMode != store.BudgetModeStrictSeats || addedSeats <= 0 {
		return nil
	}
	usedStreams, usedTranscodes, err := strictSeatsAllocatedTotal(scope, scope.parent, snap, 0, 0, nil)
	if err != nil {
		return err
	}
	if scope.parent.GroupMaxStreams > 0 {
		if targetGroup.MaxStreams <= 0 {
			return errBadRequest("Strict Seats budget mode requires an explicit positive per-member stream limit on the target group.")
		}
		addStreams := addedSeats * targetGroup.MaxStreams
		if usedStreams+addStreams > scope.parent.GroupMaxStreams {
			return errBadRequest(fmt.Sprintf("Strict Seats budget exceeded: %d allocated + %d requested for %d signup seat(s) exceeds Bin ceiling of %d streams.", usedStreams, addStreams, addedSeats, scope.parent.GroupMaxStreams))
		}
	}
	if targetGroup.TranscodeAllowed && scope.parent.TranscodeAllowed && scope.parent.GroupMaxTranscodes > 0 {
		if targetGroup.MaxTranscodes <= 0 {
			return errBadRequest("Strict Seats budget mode requires an explicit positive per-member transcode limit on the target group when transcoding is enabled.")
		}
		addTranscodes := addedSeats * targetGroup.MaxTranscodes
		if usedTranscodes+addTranscodes > scope.parent.GroupMaxTranscodes {
			return errBadRequest(fmt.Sprintf("Strict Seats transcode budget exceeded: %d allocated + %d requested for %d signup seat(s) exceeds Bin ceiling of %d transcodes.", usedTranscodes, addTranscodes, addedSeats, scope.parent.GroupMaxTranscodes))
		}
	}
	return nil
}

func (s *Service) checkSubBinStrictSeats(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	freshParent siloclient.AccessGroup,
	subGroupID int64,
	candGroup siloclient.AccessGroup,
) error {
	if scope.bin.BudgetMode != store.BudgetModeStrictSeats {
		return nil
	}
	snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
	if err != nil {
		return err
	}
	totalStreams, totalTranscodes, err := strictSeatsAllocatedTotal(scope, freshParent, &snap, 0, subGroupID, &candGroup)
	if err != nil {
		return err
	}
	if freshParent.GroupMaxStreams > 0 && totalStreams > freshParent.GroupMaxStreams {
		return errBadRequest(fmt.Sprintf("Strict Seats budget exceeded: raising Sub-Bin limits would allocate %d streams across members and pending signups, exceeding Bin ceiling of %d streams.", totalStreams, freshParent.GroupMaxStreams))
	}
	if freshParent.GroupMaxTranscodes > 0 && totalTranscodes > freshParent.GroupMaxTranscodes {
		return errBadRequest(fmt.Sprintf("Strict Seats transcode budget exceeded: raising Sub-Bin limits would allocate %d transcodes across members and pending signups, exceeding Bin ceiling of %d transcodes.", totalTranscodes, freshParent.GroupMaxTranscodes))
	}
	return nil
}

func (s *Service) checkStrictSeats(scope *binScope, excludeUserID int, targetGroup siloclient.AccessGroup, reqMaxStreams, reqMaxTranscodes *int, reqTranscodeAllowed *bool) error {
	return s.checkStrictSeatsWithSnapshot(scope, nil, excludeUserID, targetGroup, reqMaxStreams, reqMaxTranscodes, reqTranscodeAllowed)
}

func clampMemberPolicyFields(body map[string]any, group, parent siloclient.AccessGroup, maxStreams, maxTranscodes, streamPriority, maxProfiles *int, quality *string, transcode, download, requests *bool) error {
	streamCap := minPositive(group.MaxStreams, minPositive(group.GroupMaxStreams, parent.GroupMaxStreams))
	transcodeCap := minPositive(group.MaxTranscodes, minPositive(group.GroupMaxTranscodes, parent.GroupMaxTranscodes))
	if maxStreams != nil {
		v := clampPositive(*maxStreams, streamCap)
		body["max_streams"] = v
	}
	if maxTranscodes != nil {
		v := clampPositive(*maxTranscodes, transcodeCap)
		body["max_transcodes"] = v
	}
	if streamPriority != nil {
		body["stream_priority"] = clampStreamPriority(*streamPriority)
	}
	if maxProfiles != nil {
		v := max(*maxProfiles, 1)
		profCap := minPositive(group.MaxProfiles, parent.MaxProfiles)
		if profCap > 0 && v > profCap {
			v = profCap
		}
		body["max_profiles"] = v
	}
	if quality != nil {
		cleanQ, err := validatePlaybackQuality(*quality)
		if err != nil {
			return err
		}
		ceiling := stricterQuality(group.MaxPlaybackQuality, parent.MaxPlaybackQuality)
		body["max_playback_quality"] = stricterQuality(cleanQ, ceiling)
	}
	if transcode != nil {
		body["transcode_allowed"] = *transcode && group.TranscodeAllowed && parent.TranscodeAllowed
	}
	if download != nil {
		body["download_allowed"] = *download && group.DownloadAllowed && parent.DownloadAllowed
	}
	if requests != nil {
		body["requests_allowed"] = *requests && group.RequestsAllowed && parent.RequestsAllowed
	}
	return nil
}

func (s *Service) CreateMember(ctx context.Context, binID string, viewer Viewer, in MemberCreateInput) (siloclient.AdminUser, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	defer s.invalidateReadCache()
	created, err := s.createMemberWithScope(ctx, st, cl, scope, viewer, in)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	grpName := scope.parent.Name
	if g, ok := scope.groupByID[created.NumericGroupID()]; ok && g.Name != "" {
		grpName = g.Name
	}
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventMemberJoined, fmt.Sprintf("member:%d", created.NumericID()), 0, webhookMessage{
		Title:       fmt.Sprintf("Member Added: %s", created.Username),
		Description: fmt.Sprintf("%s added %s to %s (%s).", viewer.UserName, created.Username, scope.bin.Name, grpName),
		Color:       0x10b981,
		Fields: []webhookField{
			{Name: "Member", Value: created.Username, Inline: true},
			{Name: "Group", Value: grpName, Inline: true},
			{Name: "Added By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: s.now().UTC(),
	})
	return created, nil
}

func (s *Service) createMemberWithScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, viewer Viewer, in MemberCreateInput) (siloclient.AdminUser, error) {
	binID := scope.bin.ID
	var seatSnap *committedSeatSnapshot
	if scope.bin.MaxAccounts > 0 || scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
		if err != nil {
			return siloclient.AdminUser{}, err
		}
		seatSnap = &snap
		// F10: Enforce committed seats (existing members + pending invites + active invite code uses)
		// across BOTH direct member creation and guest pass creation.
		if scope.bin.MaxAccounts > 0 && snap.members+snap.pendingInvites+snap.enabledCodeUses >= scope.bin.MaxAccounts {
			if snap.invitationsUnavailable {
				return siloclient.AdminUser{}, errBadRequest(fmt.Sprintf("Bin account limit reached (%d/%d members).", snap.members, scope.bin.MaxAccounts))
			}
			return siloclient.AdminUser{}, errBadRequest(fmt.Sprintf("Bin account limit reached (%d members + %d pending invites + %d invite code uses >= %d max).", snap.members, snap.pendingInvites, snap.enabledCodeUses, scope.bin.MaxAccounts))
		}
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Email = strings.TrimSpace(in.Email)
	if in.Username == "" || in.Email == "" || len(in.Password) < 8 {
		return siloclient.AdminUser{}, errBadRequest("Username, email, and a password of at least 8 characters are required.")
	}
	targetGroupID := in.AccessGroupID
	if targetGroupID <= 0 {
		targetGroupID = scope.parent.NumericID()
	}
	targetGroup, err := scope.assertGroupInBin(targetGroupID)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	var initialLC *store.MemberLifecycle
	if (in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "") || strings.TrimSpace(in.MemberNote) != "" {
		lc := store.MemberLifecycle{
			Note: strings.TrimSpace(in.MemberNote),
		}
		if len(lc.Note) > 500 {
			return siloclient.AdminUser{}, errBadRequest("Member note must be 500 characters or fewer.")
		}
		if in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "" {
			exp, err := parseLifecycleExpiry(*in.ExpiresAt)
			if err != nil {
				return siloclient.AdminUser{}, err
			}
			action, err := validateExpiryAction(in.ExpiryAction, true)
			if err != nil {
				return siloclient.AdminUser{}, err
			}
			lc.ExpiresAt = &exp
			lc.ExpiryAction = action
		}
		initialLC = &lc
	}
	profileName := strings.TrimSpace(in.DefaultProfileName)
	if profileName == "" {
		profileName = in.Username
	}
	body := map[string]any{
		"username":                in.Username,
		"email":                   in.Email,
		"password":                in.Password,
		"require_password_change": in.RequirePasswordChange,
		"role":                    "user",
		"access_group_id":         strconv.FormatInt(targetGroupID, 10),
		"create_default_profile":  true,
		"default_profile_name":    profileName,
	}
	// F11: Clamp policy fields first, then check Strict Seats using the exact
	// clamped values + committed reserved signup seats.
	if err := clampMemberPolicyFields(body, targetGroup, scope.parent, in.MaxStreams, in.MaxTranscodes, in.StreamPriority, in.MaxProfiles, in.MaxPlaybackQuality, in.TranscodeAllowed, in.DownloadAllowed, in.RequestsAllowed); err != nil {
		return siloclient.AdminUser{}, err
	}
	if err := s.checkStrictSeatsWithSnapshot(scope, seatSnap, 0, targetGroup, in.MaxStreams, in.MaxTranscodes, in.TranscodeAllowed); err != nil {
		return siloclient.AdminUser{}, err
	}

	// F06: For expiring guests / temporary members, persist a durable write-ahead
	// PendingGuestIntent BEFORE calling Silo CreateUser so a crash or post-create
	// persistence failure can never strand an unexpiring guest account.
	var pendingIntent *store.PendingGuestIntent
	if initialLC != nil && initialLC.ExpiresAt != nil {
		savedIntent, pErr := st.UpsertPendingGuest(store.PendingGuestIntent{
			ID:              store.NewPendingGuestID(),
			OperationID:     store.NewOperationID(),
			BinID:           binID,
			BinName:         scope.bin.Name,
			OriginalGroupID: scope.bin.AccessGroupID,
			TargetGroupID:   targetGroupID,
			Username:        in.Username,
			Email:           in.Email,
			ExpiresAt:       initialLC.ExpiresAt.UTC(),
			ExpiryAction:    initialLC.ExpiryAction,
			Note:            initialLC.Note,
			CreatedAt:       s.now().UTC(),
		})
		if pErr != nil {
			return siloclient.AdminUser{}, pErr
		}
		pendingIntent = &savedIntent
	}

	newID, err := cl.CreateUser(ctx, body, viewer.UserID)
	if err != nil {
		if pendingIntent != nil && isDeterministicClientRejection(err) {
			_ = st.DeletePendingGuest(pendingIntent.ID)
		}
		return siloclient.AdminUser{}, err
	}
	if initialLC != nil {
		var updatedBin store.Bin
		var lcErr error
		if pendingIntent != nil {
			updatedBin, lcErr = st.FinalizePendingGuest(binID, pendingIntent.ID, newID, *initialLC)
		} else {
			updatedBin, lcErr = st.UpdateBin(binID, func(p *store.Bin) error {
				if p.MemberLifecycles == nil {
					p.MemberLifecycles = make(map[int]store.MemberLifecycle)
				}
				p.MemberLifecycles[newID] = *initialLC
				return nil
			})
		}
		if lcErr != nil {
			s.recordMaintenancePersistenceError("finalize new member lifecycle", lcErr)
			return siloclient.AdminUser{}, lcErr
		}
		scope.bin = updatedBin
	}
	created, _, err := cl.GetUser(ctx, newID)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	scope.members = append(scope.members, created)
	scope.memberByID[newID] = created
	scope.memberIDSet[newID] = true

	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.create",
		Target:        created.Username,
		Detail:        fmt.Sprintf("Added to %q (streams=%d, priority=%d)", targetGroup.Name, created.EffectivePolicy.MaxStreams, created.EffectivePolicy.StreamPriority),
	})

	// Best-effort sync of shared collections & auto-applied home layout for ONLY the new member.
	if scope.bin.AllowSharedCollections && s.hasScope(ctx, siloclient.ScopeAdminUsersCollections) {
		for _, col := range st.ListCollections(binID) {
			_, _ = s.syncCollectionMembersWithScope(ctx, st, cl, scope, col.ID, []siloclient.AdminUser{created}, viewer.UserID)
		}
	}
	if scope.bin.AllowHomeLayout && s.hasScope(ctx, siloclient.ScopeAdminUsersSections) {
		if profs, err := cl.ListUserProfiles(ctx, newID); err == nil && len(profs) > 0 {
			cols := st.ListCollections(binID)
			colByID := make(map[string]store.SharedCollection, len(cols))
			for _, c := range cols {
				colByID[c.ID] = c
			}
			appliedProfiles := map[string]string{}
			appliedUsers := map[int]string{}
			appliedScopedProfiles := map[string]map[string]string{}
			appliedScopedUsers := map[string]map[int]string{}
			for _, prof := range profs {
				effHome, matched := resolveEffectiveHomeLayoutForProfile(scope, newID, created.NumericGroupID(), prof)
				if !matched || len(effHome.Rows) == 0 {
					continue
				}
				if !(effHome.AutoApply || effHome.ApplyMode == store.HomeApplyModeAlways) {
					continue
				}
				if ts, err := s.applyHomeRowsToProfile(ctx, st, cl, scope, created, prof, effHome.Rows, colByID, viewer.UserID); err == nil {
					profKey := fmt.Sprintf("%d:%s", newID, prof.ID)
					appliedProfiles[profKey] = ts
					appliedUsers[newID] = ts
					if effHome.ScopedLayoutID != "" {
						if appliedScopedProfiles[effHome.ScopedLayoutID] == nil {
							appliedScopedProfiles[effHome.ScopedLayoutID] = map[string]string{}
						}
						if appliedScopedUsers[effHome.ScopedLayoutID] == nil {
							appliedScopedUsers[effHome.ScopedLayoutID] = map[int]string{}
						}
						appliedScopedProfiles[effHome.ScopedLayoutID][profKey] = ts
						appliedScopedUsers[effHome.ScopedLayoutID][newID] = ts
					}
				}
			}
			if err := recordAppliedHomeLayouts(st, scope, appliedProfiles, appliedUsers, appliedScopedProfiles, appliedScopedUsers); err != nil {
				s.recordMaintenancePersistenceError("record applied home layouts for new member", err)
			}
		}
	}
	return created, nil
}

func (s *Service) UpdateMember(ctx context.Context, binID string, userID int, viewer Viewer, in MemberUpdateInput) (siloclient.AdminUser, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	defer s.invalidateReadCache()
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return siloclient.AdminUser{}, errForbidden("Only a server administrator can modify another Bin Manager's account.")
	}
	freshUser, etag, err := cl.GetUser(ctx, userID)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	freshCurrentGroup, err := validateFreshUserInBin(ctx, cl, scope.bin, userID, freshUser)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return siloclient.AdminUser{}, errForbidden("Only a server administrator can modify another Bin Manager's account.")
	}
	member = freshUser
	targetGroupID := freshUser.NumericGroupID()
	targetGroup := freshCurrentGroup
	if in.AccessGroupID != nil && *in.AccessGroupID > 0 {
		targetGroupID = *in.AccessGroupID
		if _, err := scope.assertGroupInBin(targetGroupID); err != nil {
			return siloclient.AdminUser{}, err
		}
		targetGroup, err = validateFreshGroupInBin(ctx, cl, scope.bin, targetGroupID)
		if err != nil {
			return siloclient.AdminUser{}, err
		}
	}

	// Resolve effective post-update fields for Strict Seats across explicit
	// values, explicit JSON null resets, group moves, and omitted fields.
	movingGroup := targetGroupID != member.NumericGroupID()
	strictStreams := in.MaxStreams
	if strictStreams == nil && !in.hasField("max_streams") {
		if member.MaxStreams != nil {
			v := *member.MaxStreams
			strictStreams = &v
		} else if !movingGroup && member.EffectivePolicy.MaxStreams > 0 {
			v := member.EffectivePolicy.MaxStreams
			strictStreams = &v
		}
	}
	strictTranscodes := in.MaxTranscodes
	if strictTranscodes == nil && !in.hasField("max_transcodes") {
		if member.MaxTranscodes != nil {
			v := *member.MaxTranscodes
			strictTranscodes = &v
		} else if !movingGroup && member.EffectivePolicy.MaxTranscodes > 0 {
			v := member.EffectivePolicy.MaxTranscodes
			strictTranscodes = &v
		}
	}
	strictTranscodeAllowed := in.TranscodeAllowed
	if strictTranscodeAllowed == nil && !in.hasField("transcode_allowed") {
		if member.TranscodeAllowed != nil {
			v := *member.TranscodeAllowed
			strictTranscodeAllowed = &v
		} else if !movingGroup {
			v := member.EffectivePolicy.TranscodeAllowed
			strictTranscodeAllowed = &v
		}
	}
	if err := s.checkStrictSeatsWithCtx(ctx, cl, scope, userID, targetGroup, strictStreams, strictTranscodes, strictTranscodeAllowed); err != nil {
		return siloclient.AdminUser{}, err
	}
	lcCandidate, lcChanged, err := resolveMemberUpdateLifecycle(scope, member, in, s.now().UTC())
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	body := map[string]any{
		"role":            freshUser.Role,
		"access_group_id": strconv.FormatInt(targetGroupID, 10),
	}
	if in.Enabled != nil {
		if userID == viewer.UserID && !*in.Enabled {
			return siloclient.AdminUser{}, errBadRequest("You cannot disable your own account.")
		}
		body["enabled"] = *in.Enabled
	}
	if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		if len(*in.Password) < 8 {
			return siloclient.AdminUser{}, errBadRequest("Password must be at least 8 characters.")
		}
		body["password"] = *in.Password
	}
	if err := clampMemberPolicyFields(body, targetGroup, scope.parent, in.MaxStreams, in.MaxTranscodes, in.StreamPriority, in.MaxProfiles, in.MaxPlaybackQuality, in.TranscodeAllowed, in.DownloadAllowed, in.RequestsAllowed); err != nil {
		return siloclient.AdminUser{}, err
	}

	// Explicitly forward JSON null overrides so Bin Managers can reset any
	// per-member override back to inheriting the Access Group / Sub-Bin default.
	if in.MaxStreams == nil && in.hasField("max_streams") {
		body["max_streams"] = nil
	}
	if in.MaxTranscodes == nil && in.hasField("max_transcodes") {
		body["max_transcodes"] = nil
	}
	if in.StreamPriority == nil && in.hasField("stream_priority") {
		body["stream_priority"] = nil
	}
	if in.MaxProfiles == nil && in.hasField("max_profiles") {
		body["max_profiles"] = nil
	}
	if in.MaxPlaybackQuality == nil && in.hasField("max_playback_quality") {
		body["max_playback_quality"] = nil
	}
	if in.TranscodeAllowed == nil && in.hasField("transcode_allowed") {
		body["transcode_allowed"] = nil
	}
	if in.DownloadAllowed == nil && in.hasField("download_allowed") {
		body["download_allowed"] = nil
	}
	if in.RequestsAllowed == nil && in.hasField("requests_allowed") {
		body["requests_allowed"] = nil
	}

	if err := cl.UpdateUser(ctx, userID, etag, body, viewer.UserID); err != nil {
		return siloclient.AdminUser{}, err
	}

	// F08: Record any policy fields permanently modified via UpdateMember so
	// active timed passes on this user never overwrite these newer permanent
	// changes when they expire (including permanently locking in a restriction
	// that matched a temporary pass value).
	var touchedPolicyFields []string
	if in.AccessGroupID != nil && *in.AccessGroupID > 0 {
		touchedPolicyFields = append(touchedPolicyFields, "access_group_id")
	}
	if in.MaxStreams != nil || in.hasField("max_streams") {
		touchedPolicyFields = append(touchedPolicyFields, "max_streams")
	}
	if in.MaxTranscodes != nil || in.hasField("max_transcodes") {
		touchedPolicyFields = append(touchedPolicyFields, "max_transcodes")
	}
	if in.StreamPriority != nil || in.hasField("stream_priority") {
		touchedPolicyFields = append(touchedPolicyFields, "stream_priority")
	}
	if in.MaxPlaybackQuality != nil || in.hasField("max_playback_quality") {
		touchedPolicyFields = append(touchedPolicyFields, "max_playback_quality")
	}
	if in.TranscodeAllowed != nil || in.hasField("transcode_allowed") {
		touchedPolicyFields = append(touchedPolicyFields, "transcode_allowed")
	}
	if in.DownloadAllowed != nil || in.hasField("download_allowed") {
		touchedPolicyFields = append(touchedPolicyFields, "download_allowed")
	}
	if in.RequestsAllowed != nil || in.hasField("requests_allowed") {
		touchedPolicyFields = append(touchedPolicyFields, "requests_allowed")
	}
	if len(touchedPolicyFields) > 0 {
		if supErr := st.MarkTimedPassesSuperseded(userID, touchedPolicyFields); supErr != nil {
			s.recordMaintenancePersistenceError("mark timed pass fields superseded on permanent member update", supErr)
		}
	}
	if lcChanged {
		updatedBin, lcErr := st.UpdateBin(binID, func(p *store.Bin) error {
			if p.MemberLifecycles == nil {
				p.MemberLifecycles = make(map[int]store.MemberLifecycle)
			}
			if isMemberLifecycleEmpty(lcCandidate) {
				delete(p.MemberLifecycles, userID)
			} else {
				p.MemberLifecycles[userID] = lcCandidate
			}
			return nil
		})
		if lcErr != nil {
			s.recordMaintenancePersistenceError("save member lifecycle on update", lcErr)
			return siloclient.AdminUser{}, &Error{
				Status:  http.StatusInternalServerError,
				Message: fmt.Sprintf("Silo account was updated, but saving local member lifecycle/expiry failed: %v", lcErr),
			}
		}
		scope.bin = updatedBin
	}
	updated, _, err := cl.GetUser(ctx, userID)
	if err != nil {
		return siloclient.AdminUser{}, err
	}
	s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.update",
		Target:        updated.Username,
		Detail:        fmt.Sprintf("Group=%q, streams=%d, transcodes=%d, priority=%d", targetGroup.Name, updated.EffectivePolicy.MaxStreams, updated.EffectivePolicy.MaxTranscodes, updated.EffectivePolicy.StreamPriority),
	})
	return updated, nil
}

func (s *Service) DeleteMember(ctx context.Context, binID string, userID int, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	defer s.invalidateReadCache()
	if _, err := scope.assertMemberInBin(userID); err != nil {
		return err
	}
	if userID == viewer.UserID {
		return errBadRequest("You cannot delete your own account.")
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return errForbidden("Only a server administrator can remove another Bin Manager.")
	}
	freshUser, etag, err := cl.GetUser(ctx, userID)
	if err != nil {
		return err
	}
	if _, err := validateFreshUserInBin(ctx, cl, scope.bin, userID, freshUser); err != nil {
		return err
	}
	if err := cl.DeleteUser(ctx, userID, etag, viewer.UserID); err != nil {
		return err
	}
	if err := st.CleanupMemberState(binID, userID); err != nil {
		s.recordMaintenancePersistenceError("cleanup deleted member state", err)
		return &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Member account was deleted in Silo, but cleaning up local Bin state failed: %v", err),
		}
	}
	s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.delete",
		Target:        freshUser.Username,
		Detail:        "Deleted member account from Bin.",
	})
	return nil
}

func (s *Service) ListMemberProfiles(ctx context.Context, binID string, userID int, viewer Viewer) ([]siloclient.UserProfile, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	if _, err := scope.assertMemberInBin(userID); err != nil {
		return nil, err
	}
	return cl.ListUserProfiles(ctx, userID)
}

type BinMemberProfileOption struct {
	Key              string  `json:"key"`
	UserID           int     `json:"user_id"`
	Username         string  `json:"username"`
	GroupID          int64   `json:"group_id"`
	GroupName        string  `json:"group_name"`
	ProfileID        string  `json:"profile_id"`
	ProfileName      string  `json:"profile_name"`
	IsPrimary        bool    `json:"is_primary"`
	IsChild          bool    `json:"is_child"`
	MaxContentRating *string `json:"max_content_rating,omitempty"`
	MaxAdvisoryAge   *int    `json:"max_advisory_age,omitempty"`
}

func (s *Service) ListBinMemberProfiles(ctx context.Context, binID string, viewer Viewer) ([]BinMemberProfileOption, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	if len(scope.members) == 0 {
		return []BinMemberProfileOption{}, nil
	}

	jobs := make(chan siloclient.AdminUser, len(scope.members))
	for _, m := range scope.members {
		jobs <- m
	}
	close(jobs)

	workers := min(5, len(scope.members))
	var resMu sync.Mutex
	out := make([]BinMemberProfileOption, 0, len(scope.members))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for m := range jobs {
				uid := m.NumericID()
				profs, pErr := cl.ListUserProfiles(ctx, uid)
				if pErr != nil || len(profs) == 0 {
					continue
				}
				gid := m.NumericGroupID()
				gname := scope.groupByID[gid].Name
				local := make([]BinMemberProfileOption, 0, len(profs))
				for _, prof := range profs {
					local = append(local, BinMemberProfileOption{
						Key:              fmt.Sprintf("%d:%s", uid, prof.ID),
						UserID:           uid,
						Username:         m.Username,
						GroupID:          gid,
						GroupName:        gname,
						ProfileID:        prof.ID,
						ProfileName:      prof.Name,
						IsPrimary:        prof.IsPrimary,
						IsChild:          prof.IsChild,
						MaxContentRating: prof.MaxContentRating,
						MaxAdvisoryAge:   prof.MaxAdvisoryAge,
					})
				}
				resMu.Lock()
				out = append(out, local...)
				resMu.Unlock()
			}
		}()
	}
	wg.Wait()

	sort.Slice(out, func(i, j int) bool {
		ui, uj := strings.ToLower(out[i].Username), strings.ToLower(out[j].Username)
		if ui != uj {
			return ui < uj
		}
		if out[i].UserID != out[j].UserID {
			return out[i].UserID < out[j].UserID
		}
		if out[i].IsPrimary != out[j].IsPrimary {
			return out[i].IsPrimary
		}
		pi, pj := strings.ToLower(out[i].ProfileName), strings.ToLower(out[j].ProfileName)
		if pi != pj {
			return pi < pj
		}
		return out[i].ProfileID < out[j].ProfileID
	})
	return out, nil
}

type ProfileCreateInput struct {
	Name             string  `json:"name"`
	PIN              string  `json:"pin,omitempty"`
	IsChild          bool    `json:"is_child"`
	MaxContentRating *string `json:"max_content_rating,omitempty"`
	MaxAdvisoryAge   *int    `json:"max_advisory_age,omitempty"`
}

type ProfileUpdateInput struct {
	Name             *string `json:"name,omitempty"`
	PIN              *string `json:"pin,omitempty"`
	ClearPIN         bool    `json:"clear_pin,omitempty"`
	IsChild          *bool   `json:"is_child,omitempty"`
	MaxContentRating *string `json:"max_content_rating,omitempty"`
	MaxAdvisoryAge   *int    `json:"max_advisory_age,omitempty"`

	providedFields map[string]bool
}

func (p *ProfileUpdateInput) UnmarshalJSON(data []byte) error {
	type alias ProfileUpdateInput
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*p = ProfileUpdateInput(raw)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		p.providedFields = make(map[string]bool, len(keys))
		for k := range keys {
			p.providedFields[k] = true
		}
	}
	return nil
}

func (p ProfileUpdateInput) hasField(name string) bool {
	return p.providedFields != nil && p.providedFields[name]
}

func (s *Service) CreateMemberProfile(ctx context.Context, binID string, userID int, viewer Viewer, in ProfileCreateInput) (siloclient.UserProfile, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Profile management"); err != nil {
		return siloclient.UserProfile{}, err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return siloclient.UserProfile{}, errForbidden("Only a server administrator can manage another Bin Manager's profiles.")
	}
	if strings.TrimSpace(in.Name) == "" {
		return siloclient.UserProfile{}, errBadRequest("Profile name is required.")
	}
	body := map[string]any{
		"name":     strings.TrimSpace(in.Name),
		"is_child": in.IsChild,
	}
	if strings.TrimSpace(in.PIN) != "" {
		body["pin"] = strings.TrimSpace(in.PIN)
	}
	if in.MaxContentRating != nil && strings.TrimSpace(*in.MaxContentRating) != "" {
		body["max_content_rating"] = strings.TrimSpace(*in.MaxContentRating)
	}
	if in.MaxAdvisoryAge != nil {
		body["max_advisory_age"] = *in.MaxAdvisoryAge
	}
	prof, err := cl.CreateUserProfile(ctx, userID, body, viewer.UserID)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "profile.create",
		Target:        member.Username + "/" + prof.Name,
		Detail:        fmt.Sprintf("Restricted=%v", prof.IsChild),
	})
	return prof, nil
}

func (s *Service) UpdateMemberProfile(ctx context.Context, binID string, userID int, profileID string, viewer Viewer, in ProfileUpdateInput) (siloclient.UserProfile, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Profile management"); err != nil {
		return siloclient.UserProfile{}, err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return siloclient.UserProfile{}, errForbidden("Only a server administrator can manage another Bin Manager's profiles.")
	}
	body := map[string]any{}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		body["name"] = strings.TrimSpace(*in.Name)
	}
	if in.ClearPIN {
		body["pin"] = nil
	} else if in.PIN != nil && strings.TrimSpace(*in.PIN) != "" {
		body["pin"] = strings.TrimSpace(*in.PIN)
	}
	if in.IsChild != nil {
		body["is_child"] = *in.IsChild
	}
	if in.MaxContentRating != nil {
		if v := strings.TrimSpace(*in.MaxContentRating); v == "" {
			body["max_content_rating"] = nil
		} else {
			body["max_content_rating"] = v
		}
	} else if in.hasField("max_content_rating") {
		body["max_content_rating"] = nil
	}
	if in.MaxAdvisoryAge != nil {
		body["max_advisory_age"] = *in.MaxAdvisoryAge
	} else if in.hasField("max_advisory_age") {
		body["max_advisory_age"] = nil
	}
	prof, err := cl.UpdateUserProfile(ctx, userID, profileID, body, viewer.UserID)
	if err != nil {
		return siloclient.UserProfile{}, err
	}
	detail := "Updated profile"
	if in.ClearPIN {
		detail = "Reset/cleared forgotten local PIN"
	} else if in.PIN != nil && *in.PIN != "" {
		detail = "Updated profile PIN"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "profile.update",
		Target:        member.Username + "/" + prof.Name,
		Detail:        detail,
	})
	return prof, nil
}

func (s *Service) DeleteMemberProfile(ctx context.Context, binID string, userID int, profileID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Profile management"); err != nil {
		return err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return errForbidden("Only a server administrator can manage another Bin Manager's profiles.")
	}
	profileLabel := profileID
	if profs, err := cl.ListUserProfiles(ctx, userID); err == nil {
		for _, p := range profs {
			if p.ID == profileID && strings.TrimSpace(p.Name) != "" {
				profileLabel = p.Name
				break
			}
		}
	}
	if err := cl.DeleteUserProfile(ctx, userID, profileID, viewer.UserID); err != nil {
		return err
	}
	if err := st.CleanupProfileState(binID, userID, profileID); err != nil {
		s.recordMaintenancePersistenceError("cleanup deleted profile state", err)
		return &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Profile was deleted in Silo, but cleaning up local Bin state failed: %v", err),
		}
	}
	s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "profile.delete",
		Target:        member.Username + "/" + profileLabel,
		Detail:        "Deleted non-primary profile",
	})
	return nil
}

// --- Shared Collections & Profile-Scoped Catalog Search ---

func (s *Service) SearchBinCatalog(ctx context.Context, binID, query string, viewer Viewer) ([]siloclient.CatalogItem, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCatalogRead, "Catalog search"); err != nil {
		return nil, err
	}
	// Resolve a Bin-scoped profile so the catalog picker strictly enforces
	// the Bin's library ceiling via admin:users:catalog:read.
	searchUserID := 0
	searchProfileID := ""
	if scope.memberIDSet[viewer.UserID] && viewer.ProfileID != "" {
		searchUserID = viewer.UserID
		searchProfileID = viewer.ProfileID
	} else if len(scope.members) > 0 {
		for _, m := range scope.members {
			profs, err := cl.ListUserProfiles(ctx, m.NumericID())
			if err != nil || len(profs) == 0 {
				continue
			}
			searchUserID = m.NumericID()
			searchProfileID = primaryProfileID(profs)
			break
		}
	}
	if searchUserID == 0 || searchProfileID == "" {
		return []siloclient.CatalogItem{}, nil
	}
	return cl.SearchProfileCatalog(ctx, searchUserID, searchProfileID, query, 24)
}

type SharedCollectionInput struct {
	Title             string   `json:"title"`
	Description       string   `json:"description"`
	ItemIDs           []string `json:"item_ids"`
	TargetSubGroupIDs []int64  `json:"target_sub_group_ids,omitempty"`
	TargetProfileMode string   `json:"target_profile_mode,omitempty"`
	TargetProfileKeys []string `json:"target_profile_keys,omitempty"`
	PinToHome         bool     `json:"pin_to_home"`
}

func normalizeCollectionProfileMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case store.CollectionProfileModeAll:
		return store.CollectionProfileModeAll
	case store.CollectionProfileModeChild:
		return store.CollectionProfileModeChild
	case store.CollectionProfileModeSpecific:
		return store.CollectionProfileModeSpecific
	default:
		return store.CollectionProfileModePrimary
	}
}

func validateCollectionProfileTargeting(ctx context.Context, cl *siloclient.Client, scope *binScope, modeRaw string, keysRaw []string) (string, []string, error) {
	mode := strings.ToLower(strings.TrimSpace(modeRaw))
	if mode == "" {
		mode = store.CollectionProfileModePrimary
	}
	switch mode {
	case store.CollectionProfileModePrimary, store.CollectionProfileModeAll, store.CollectionProfileModeChild:
		return mode, nil, nil
	case store.CollectionProfileModeSpecific:
		if len(keysRaw) == 0 {
			return "", nil, errBadRequest("At least one target profile must be selected when target_profile_mode is \"specific\".")
		}
		seen := make(map[string]bool, len(keysRaw))
		out := make([]string, 0, len(keysRaw))
		profsCache := make(map[int][]siloclient.UserProfile)
		for _, rawKey := range keysRaw {
			uidStr, pid, ok := strings.Cut(strings.TrimSpace(rawKey), ":")
			uid, convErr := strconv.Atoi(strings.TrimSpace(uidStr))
			pid = strings.TrimSpace(pid)
			if !ok || convErr != nil || uid <= 0 || pid == "" {
				return "", nil, errBadRequest("Each target_profile_keys entry must use \"<user_id>:<profile_id>\" format.")
			}
			normKey := fmt.Sprintf("%d:%s", uid, pid)
			if seen[normKey] {
				continue
			}
			member, exists := scope.memberByID[uid]
			if !exists || member.Role == "admin" || member.IsOwner {
				return "", nil, errForbidden("Target profile belongs to an account outside this Bin.")
			}
			profs, cached := profsCache[uid]
			if !cached {
				var err error
				profs, err = cl.ListUserProfiles(ctx, uid)
				if err != nil {
					return "", nil, errBadRequest(fmt.Sprintf("Could not verify profiles for %s.", member.Username))
				}
				profsCache[uid] = profs
			}
			foundProf := false
			for _, p := range profs {
				if p.ID == pid {
					foundProf = true
					break
				}
			}
			if !foundProf {
				return "", nil, errBadRequest(fmt.Sprintf("Profile %q was not found on %s's account.", pid, member.Username))
			}
			seen[normKey] = true
			out = append(out, normKey)
		}
		if len(out) == 0 {
			return "", nil, errBadRequest("At least one target profile must be selected when target_profile_mode is \"specific\".")
		}
		return mode, out, nil
	default:
		return "", nil, errBadRequest("target_profile_mode must be \"primary\", \"all\", \"child\", or \"specific\".")
	}
}

func collectionTargetsProfile(col store.SharedCollection, member siloclient.AdminUser, prof siloclient.UserProfile) bool {
	mode := normalizeCollectionProfileMode(col.TargetProfileMode)
	if mode == store.CollectionProfileModeSpecific {
		key := fmt.Sprintf("%d:%s", member.NumericID(), prof.ID)
		return slices.Contains(col.TargetProfileKeys, key)
	}
	if len(col.TargetSubGroupIDs) > 0 && !slices.Contains(col.TargetSubGroupIDs, member.NumericGroupID()) {
		return false
	}
	switch mode {
	case store.CollectionProfileModeAll:
		return true
	case store.CollectionProfileModeChild:
		return profileMatchesScope(prof, store.HomeProfileScopeChild)
	default:
		return prof.IsPrimary
	}
}

func (s *Service) CreateCollection(ctx context.Context, binID string, viewer Viewer, in SharedCollectionInput) (store.SharedCollection, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.SharedCollection{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return store.SharedCollection{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return store.SharedCollection{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return store.SharedCollection{}, errBadRequest("Collection title is required.")
	}
	for _, gid := range in.TargetSubGroupIDs {
		if _, err := scope.assertGroupInBin(gid); err != nil {
			return store.SharedCollection{}, err
		}
	}
	targetProfileMode, targetProfileKeys, err := validateCollectionProfileTargeting(ctx, cl, scope, in.TargetProfileMode, in.TargetProfileKeys)
	if err != nil {
		return store.SharedCollection{}, err
	}
	col, err := st.CreateCollection(store.SharedCollection{
		BinID:             binID,
		Title:             strings.TrimSpace(in.Title),
		Description:       strings.TrimSpace(in.Description),
		ItemIDs:           uniqueNonEmptyStrings(in.ItemIDs),
		TargetSubGroupIDs: in.TargetSubGroupIDs,
		TargetProfileMode: targetProfileMode,
		TargetProfileKeys: targetProfileKeys,
		PinToHome:         in.PinToHome,
	})
	if err != nil {
		return store.SharedCollection{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "collection.create",
		Target:        col.Title,
		Detail:        fmt.Sprintf("%d titles curated", len(col.ItemIDs)),
	})
	// Immediately mirror across Bin members.
	synced, syncErr := s.syncCollectionWithScope(ctx, st, cl, scope, col.ID, viewer.UserID)
	if syncErr == nil {
		return synced, nil
	}
	return col, nil
}

func (s *Service) UpdateCollection(ctx context.Context, binID, colID string, viewer Viewer, in SharedCollectionInput) (store.SharedCollection, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.SharedCollection{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return store.SharedCollection{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return store.SharedCollection{}, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return store.SharedCollection{}, errBadRequest("Collection title is required.")
	}
	for _, gid := range in.TargetSubGroupIDs {
		if _, err := scope.assertGroupInBin(gid); err != nil {
			return store.SharedCollection{}, err
		}
	}
	targetProfileMode, targetProfileKeys, err := validateCollectionProfileTargeting(ctx, cl, scope, in.TargetProfileMode, in.TargetProfileKeys)
	if err != nil {
		return store.SharedCollection{}, err
	}
	updated, err := st.UpdateCollection(binID, colID, func(c *store.SharedCollection) error {
		c.Title = strings.TrimSpace(in.Title)
		c.Description = strings.TrimSpace(in.Description)
		c.ItemIDs = uniqueNonEmptyStrings(in.ItemIDs)
		c.TargetSubGroupIDs = in.TargetSubGroupIDs
		c.TargetProfileMode = targetProfileMode
		c.TargetProfileKeys = targetProfileKeys
		c.PinToHome = in.PinToHome
		return nil
	})
	if errors.Is(err, store.ErrCollectionNotFound) {
		return store.SharedCollection{}, errNotFound("Shared collection not found.")
	}
	if err != nil {
		return store.SharedCollection{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "collection.update",
		Target:        updated.Title,
		Detail:        fmt.Sprintf("%d titles", len(updated.ItemIDs)),
	})
	synced, syncErr := s.syncCollectionWithScope(ctx, st, cl, scope, colID, viewer.UserID)
	if syncErr == nil {
		return synced, nil
	}
	return updated, nil
}

var errMirrorOutOfBoundary = errors.New("mirror owner is outside bin authorization boundary")

type CollectionDeleteResult struct {
	DeletedMirrors        int      `json:"deleted_mirrors"`
	FailedMirrors         int      `json:"failed_mirrors"`
	PendingCleanupCount   int      `json:"pending_cleanup_count"`
	PartialCleanupFailure bool     `json:"partial_cleanup_failure"`
	CleanupErrors         []string `json:"cleanup_errors,omitempty"`
}

// deleteOwnedMirrorSafely validates that the target account still belongs to
// the Bin's authorization boundary (using a fresh GetUser + AccessGroup check)
// before calling DeleteProfileCollection. Returns errMirrorOutOfBoundary when
// the account was moved out or promoted (so callers drop metadata without
// writing across the new boundary), nil when deleted or already 404, or a
// retryable error when upstream fails (e.g. 429/500).
func (s *Service) deleteOwnedMirrorSafely(
	ctx context.Context,
	cl *siloclient.Client,
	checkBin store.Bin,
	userID int,
	profileID string,
	remoteCollectionID string,
	actorUserID int,
) error {
	if strings.TrimSpace(remoteCollectionID) == "" || userID <= 0 || strings.TrimSpace(profileID) == "" {
		return nil
	}
	freshUser, _, err := cl.GetUser(ctx, userID)
	if err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) {
			return nil
		}
		return err
	}
	if _, authErr := validateFreshUserInBin(ctx, cl, checkBin, userID, freshUser); authErr != nil {
		var svcErr *Error
		if errors.As(authErr, &svcErr) && (svcErr.Status == http.StatusForbidden || svcErr.Status == http.StatusNotFound) {
			return errMirrorOutOfBoundary
		}
		if siloclient.IsStatus(authErr, http.StatusNotFound) {
			return errMirrorOutOfBoundary
		}
		return authErr
	}
	if err := cl.DeleteProfileCollection(ctx, userID, profileID, remoteCollectionID, actorUserID); err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) {
			return nil
		}
		return err
	}
	return nil
}

func (s *Service) DeleteCollection(ctx context.Context, binID, colID string, cleanupMirrors bool, viewer Viewer) error {
	_, err := s.DeleteCollectionWithResult(ctx, binID, colID, cleanupMirrors, viewer)
	return err
}

func (s *Service) DeleteCollectionWithResult(ctx context.Context, binID, colID string, cleanupMirrors bool, viewer Viewer) (CollectionDeleteResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return CollectionDeleteResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return CollectionDeleteResult{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return CollectionDeleteResult{}, err
	}
	col, err := st.GetCollection(binID, colID)
	if errors.Is(err, store.ErrCollectionNotFound) {
		return CollectionDeleteResult{}, errNotFound("Shared collection not found.")
	}
	if err != nil {
		return CollectionDeleteResult{}, err
	}

	now := s.now().UTC()
	res := CollectionDeleteResult{}
	var failedCleanups []store.PendingMirrorCleanup
	if cleanupMirrors {
		for _, m := range col.Mirrors {
			if strings.TrimSpace(m.CollectionID) == "" {
				continue
			}
			delErr := s.deleteOwnedMirrorSafely(ctx, cl, scope.bin, m.UserID, m.ProfileID, m.CollectionID, viewer.UserID)
			if delErr == nil {
				res.DeletedMirrors++
				continue
			}
			if errors.Is(delErr, errMirrorOutOfBoundary) {
				// Do not write across a moved-out/promoted account's boundary.
				continue
			}
			res.FailedMirrors++
			res.PartialCleanupFailure = true
			msg := fmt.Sprintf("%s/%s (%s): %v", m.Username, m.ProfileID, m.CollectionID, delErr)
			res.CleanupErrors = append(res.CleanupErrors, msg)
			attemptAt := now
			failedCleanups = append(failedCleanups, store.PendingMirrorCleanup{
				ID:                 store.NewMirrorCleanupID(),
				BinID:              binID,
				OriginalGroupID:    scope.bin.AccessGroupID,
				CollectionID:       col.ID,
				CollectionTitle:    col.Title,
				UserID:             m.UserID,
				Username:           m.Username,
				ProfileID:          m.ProfileID,
				RemoteCollectionID: m.CollectionID,
				Reason:             "collection_deleted",
				CreatedAt:          now,
				LastAttemptAt:      &attemptAt,
				LastError:          delErr.Error(),
				Attempts:           1,
			})
		}
	}
	res.PendingCleanupCount = len(failedCleanups)

	if err := st.DeleteCollectionAtomicWithCleanups(binID, colID, failedCleanups); err != nil {
		return CollectionDeleteResult{}, err
	}
	detail := fmt.Sprintf("cleanup_mirrors=%v", cleanupMirrors)
	if cleanupMirrors {
		detail = fmt.Sprintf("cleanup_mirrors=true, deleted=%d, pending_retry=%d", res.DeletedMirrors, res.PendingCleanupCount)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "collection.delete",
		Target:        col.Title,
		Detail:        detail,
	})
	return res, nil
}

// --- Native Source Collection Sharing ---

type SourceCollectionItem struct {
	SourceUserID       int                                `json:"source_user_id"`
	SourceUsername     string                             `json:"source_username"`
	SourceProfileID    string                             `json:"source_profile_id"`
	SourceCollectionID string                             `json:"source_collection_id"`
	Name               string                             `json:"name"`
	Description        string                             `json:"description"`
	CollectionType     string                             `json:"collection_type"`
	ItemCount          int                                `json:"item_count"`
	Shared             bool                               `json:"shared"`
	BinCollectionID    string                             `json:"bin_collection_id,omitempty"`
	TargetSubGroupIDs  []int64                            `json:"target_sub_group_ids"`
	TargetProfileMode  string                             `json:"target_profile_mode,omitempty"`
	TargetProfileKeys  []string                           `json:"target_profile_keys,omitempty"`
	PinToHome          bool                               `json:"pin_to_home"`
	Mirrors            map[string]store.MirrorState       `json:"mirrors,omitempty"`
	LastSyncSummary    *store.SharedCollectionSyncSummary `json:"last_sync_summary,omitempty"`
	CleanupResult      *CollectionDeleteResult            `json:"cleanup_result,omitempty"`
}

type ShareSourceCollectionInput struct {
	SourceUserID       int      `json:"source_user_id"`
	SourceProfileID    string   `json:"source_profile_id"`
	SourceCollectionID string   `json:"source_collection_id"`
	Enabled            bool     `json:"enabled"`
	TargetSubGroupIDs  []int64  `json:"target_sub_group_ids,omitempty"`
	TargetProfileMode  string   `json:"target_profile_mode,omitempty"`
	TargetProfileKeys  []string `json:"target_profile_keys,omitempty"`
	PinToHome          bool     `json:"pin_to_home"`
	CleanupMirrors     *bool    `json:"cleanup_mirrors,omitempty"` // default true when disabling
}

func resolveUsername(ctx context.Context, cl *siloclient.Client, scope *binScope, viewer Viewer, userID int) string {
	if m, ok := scope.memberByID[userID]; ok && m.Username != "" {
		return m.Username
	}
	if userID == viewer.UserID && viewer.UserName != "" {
		return viewer.UserName
	}
	if u, _, err := cl.GetUser(ctx, userID); err == nil && u.Username != "" {
		return u.Username
	}
	return strconv.Itoa(userID)
}

func (s *Service) ListSourceCollections(ctx context.Context, binID string, viewer Viewer) ([]SourceCollectionItem, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	if !s.hasScope(ctx, siloclient.ScopeAdminUsersCollections) {
		return []SourceCollectionItem{}, nil
	}

	ownerIDs := make([]int, 0, 1+len(scope.bin.ManagerUserIDs))
	seenOwners := make(map[int]bool)
	addOwner := func(uid int) {
		if uid > 0 && !seenOwners[uid] {
			seenOwners[uid] = true
			ownerIDs = append(ownerIDs, uid)
		}
	}
	addOwner(viewer.UserID)
	if viewer.Admin {
		for _, mid := range scope.bin.ManagerUserIDs {
			addOwner(mid)
		}
	}

	existingCols := st.ListCollections(binID)
	mirrorColIDs := make(map[string]bool)
	linkedBySource := make(map[string]store.SharedCollection)
	for _, c := range existingCols {
		if c.SourceUserID > 0 && c.SourceCollectionID != "" {
			linkedBySource[fmt.Sprintf("%d:%s", c.SourceUserID, c.SourceCollectionID)] = c
		}
		for _, ms := range c.Mirrors {
			if ms.CollectionID != "" {
				mirrorColIDs[ms.CollectionID] = true
			}
		}
	}

	out := make([]SourceCollectionItem, 0)
	for _, uid := range ownerIDs {
		profs, err := cl.ListUserProfiles(ctx, uid)
		if err != nil || len(profs) == 0 {
			continue
		}
		primary := primaryProfile(profs)
		pcs, err := cl.ListProfileCollections(ctx, uid, primary.ID)
		if err != nil {
			continue
		}
		username := resolveUsername(ctx, cl, scope, viewer, uid)
		for _, pc := range pcs {
			if pc.CreatorProfileID != "" && pc.CreatorProfileID != primary.ID {
				continue
			}
			sourceKey := fmt.Sprintf("%d:%s", uid, pc.ID)
			linked, isLinked := linkedBySource[sourceKey]
			if !isLinked && (mirrorColIDs[pc.ID] || hasAnyMirrorOwnershipTag(pc.Description)) {
				continue
			}
			item := SourceCollectionItem{
				SourceUserID:       uid,
				SourceUsername:     username,
				SourceProfileID:    primary.ID,
				SourceCollectionID: pc.ID,
				Name:               pc.Name,
				Description:        pc.Description,
				CollectionType:     pc.CollectionType,
				ItemCount:          pc.ItemCount,
				Shared:             isLinked,
				TargetSubGroupIDs:  []int64{},
				TargetProfileMode:  store.CollectionProfileModePrimary,
			}
			if isLinked {
				item.BinCollectionID = linked.ID
				if len(linked.TargetSubGroupIDs) > 0 {
					item.TargetSubGroupIDs = slices.Clone(linked.TargetSubGroupIDs)
				}
				item.TargetProfileMode = normalizeCollectionProfileMode(linked.TargetProfileMode)
				if len(linked.TargetProfileKeys) > 0 {
					item.TargetProfileKeys = slices.Clone(linked.TargetProfileKeys)
				}
				item.PinToHome = linked.PinToHome
				item.Mirrors = linked.Mirrors
				item.LastSyncSummary = linked.LastSyncSummary
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func (s *Service) ToggleSourceCollectionShare(ctx context.Context, binID string, viewer Viewer, in ShareSourceCollectionInput) (SourceCollectionItem, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return SourceCollectionItem{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return SourceCollectionItem{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return SourceCollectionItem{}, err
	}
	if in.SourceUserID == 0 {
		in.SourceUserID = viewer.UserID
	}
	if in.SourceUserID < 0 {
		return SourceCollectionItem{}, errBadRequest("source_user_id must be positive.")
	}
	if !viewer.Admin && in.SourceUserID != viewer.UserID {
		return SourceCollectionItem{}, errForbidden("You can only share collections owned by your own account.")
	}
	in.SourceCollectionID = strings.TrimSpace(in.SourceCollectionID)
	if in.SourceCollectionID == "" {
		return SourceCollectionItem{}, errBadRequest("source_collection_id is required.")
	}
	for _, gid := range in.TargetSubGroupIDs {
		if _, err := scope.assertGroupInBin(gid); err != nil {
			return SourceCollectionItem{}, err
		}
	}

	existingCols := st.ListCollections(binID)
	var linked store.SharedCollection
	hasLinked := false
	mirrorColIDs := make(map[string]bool)
	for _, c := range existingCols {
		if c.SourceUserID == in.SourceUserID && c.SourceCollectionID == in.SourceCollectionID {
			linked = c
			hasLinked = true
		}
		for _, ms := range c.Mirrors {
			if ms.CollectionID != "" {
				mirrorColIDs[ms.CollectionID] = true
			}
		}
	}

	if !in.Enabled {
		cleanup := true
		if in.CleanupMirrors != nil {
			cleanup = *in.CleanupMirrors
		}
		resp := SourceCollectionItem{
			SourceUserID:       in.SourceUserID,
			SourceProfileID:    strings.TrimSpace(in.SourceProfileID),
			SourceCollectionID: in.SourceCollectionID,
			Shared:             false,
			TargetSubGroupIDs:  []int64{},
		}
		if hasLinked {
			if resp.SourceProfileID == "" {
				resp.SourceProfileID = linked.SourceProfileID
			}
			resp.SourceUsername = linked.SourceUsername
			resp.Name = linked.Title
			resp.Description = linked.Description
			resp.CollectionType = linked.CollectionType
			now := s.now().UTC()
			clnRes := CollectionDeleteResult{}
			var failedCleanups []store.PendingMirrorCleanup
			if cleanup {
				for _, m := range linked.Mirrors {
					if strings.TrimSpace(m.CollectionID) == "" {
						continue
					}
					delErr := s.deleteOwnedMirrorSafely(ctx, cl, scope.bin, m.UserID, m.ProfileID, m.CollectionID, viewer.UserID)
					if delErr == nil {
						clnRes.DeletedMirrors++
						continue
					}
					if errors.Is(delErr, errMirrorOutOfBoundary) {
						continue
					}
					clnRes.FailedMirrors++
					clnRes.PartialCleanupFailure = true
					clnRes.CleanupErrors = append(clnRes.CleanupErrors, fmt.Sprintf("%s/%s (%s): %v", m.Username, m.ProfileID, m.CollectionID, delErr))
					attemptAt := now
					failedCleanups = append(failedCleanups, store.PendingMirrorCleanup{
						ID:                 store.NewMirrorCleanupID(),
						BinID:              binID,
						OriginalGroupID:    scope.bin.AccessGroupID,
						CollectionID:       linked.ID,
						CollectionTitle:    linked.Title,
						UserID:             m.UserID,
						Username:           m.Username,
						ProfileID:          m.ProfileID,
						RemoteCollectionID: m.CollectionID,
						Reason:             "collection_unshared",
						CreatedAt:          now,
						LastAttemptAt:      &attemptAt,
						LastError:          delErr.Error(),
						Attempts:           1,
					})
				}
			}
			clnRes.PendingCleanupCount = len(failedCleanups)
			resp.CleanupResult = &clnRes
			if err := st.DeleteCollectionAtomicWithCleanups(binID, linked.ID, failedCleanups); err != nil {
				return SourceCollectionItem{}, err
			}
			unshareDetail := "Kept existing member mirrors"
			if cleanup {
				unshareDetail = fmt.Sprintf("Removed %d member mirror(s); %d pending retry", clnRes.DeletedMirrors, clnRes.PendingCleanupCount)
			}
			_ = s.recordAudit(st, store.AuditEntry{
				BinID:         binID,
				ActorUserID:   viewer.UserID,
				ActorUsername: viewer.UserName,
				Action:        "collection.unshare",
				Target:        linked.Title,
				Detail:        unshareDetail,
			})
		}
		return resp, nil
	}

	if !hasLinked && mirrorColIDs[in.SourceCollectionID] {
		return SourceCollectionItem{}, errBadRequest("Cannot share a mirrored Bin collection.")
	}

	targetProfileMode, targetProfileKeys, err := validateCollectionProfileTargeting(ctx, cl, scope, in.TargetProfileMode, in.TargetProfileKeys)
	if err != nil {
		return SourceCollectionItem{}, err
	}

	sourceProfileID := strings.TrimSpace(in.SourceProfileID)
	if sourceProfileID == "" {
		profs, err := cl.ListUserProfiles(ctx, in.SourceUserID)
		if err != nil {
			return SourceCollectionItem{}, err
		}
		if len(profs) == 0 {
			return SourceCollectionItem{}, errNotFound("No profile found for source collection owner.")
		}
		sourceProfileID = primaryProfile(profs).ID
	}
	sourceUsername := resolveUsername(ctx, cl, scope, viewer, in.SourceUserID)

	srcCol, _, err := cl.GetProfileCollection(ctx, in.SourceUserID, sourceProfileID, in.SourceCollectionID)
	if err != nil {
		list, listErr := cl.ListProfileCollections(ctx, in.SourceUserID, sourceProfileID)
		if listErr != nil {
			return SourceCollectionItem{}, err
		}
		found := false
		for _, pc := range list {
			if pc.ID == in.SourceCollectionID {
				srcCol = pc
				found = true
				break
			}
		}
		if !found {
			return SourceCollectionItem{}, errNotFound("Source collection not found.")
		}
	}

	rawItems, err := cl.ListProfileCollectionItems(ctx, in.SourceUserID, sourceProfileID, in.SourceCollectionID)
	if err != nil {
		return SourceCollectionItem{}, err
	}
	itemIDs := uniqueNonEmptyStrings(rawItems)
	targetSubGroups := uniquePositiveInt64s(in.TargetSubGroupIDs)
	title := strings.TrimSpace(srcCol.Name)
	if title == "" {
		title = in.SourceCollectionID
	}

	var col store.SharedCollection
	if hasLinked {
		col, err = st.UpdateCollection(binID, linked.ID, func(c *store.SharedCollection) error {
			c.Title = title
			c.Description = strings.TrimSpace(srcCol.Description)
			c.ItemIDs = itemIDs
			c.TargetSubGroupIDs = targetSubGroups
			c.TargetProfileMode = targetProfileMode
			c.TargetProfileKeys = targetProfileKeys
			c.PinToHome = in.PinToHome
			c.SourceUserID = in.SourceUserID
			c.SourceUsername = sourceUsername
			c.SourceProfileID = sourceProfileID
			c.SourceCollectionID = in.SourceCollectionID
			c.CollectionType = srcCol.CollectionType
			return nil
		})
	} else {
		col, err = st.CreateCollection(store.SharedCollection{
			BinID:              binID,
			Title:              title,
			Description:        strings.TrimSpace(srcCol.Description),
			ItemIDs:            itemIDs,
			TargetSubGroupIDs:  targetSubGroups,
			TargetProfileMode:  targetProfileMode,
			TargetProfileKeys:  targetProfileKeys,
			PinToHome:          in.PinToHome,
			SourceUserID:       in.SourceUserID,
			SourceUsername:     sourceUsername,
			SourceProfileID:    sourceProfileID,
			SourceCollectionID: in.SourceCollectionID,
			CollectionType:     srcCol.CollectionType,
		})
	}
	if err != nil {
		return SourceCollectionItem{}, err
	}
	shareDetail := fmt.Sprintf("Shared from %s's collection (%d titles)", sourceUsername, len(col.ItemIDs))
	if len(col.TargetSubGroupIDs) > 0 {
		targetNames := make([]string, 0, len(col.TargetSubGroupIDs))
		for _, gid := range col.TargetSubGroupIDs {
			if g, ok := scope.groupByID[gid]; ok && g.Name != "" {
				targetNames = append(targetNames, g.Name)
			}
		}
		if len(targetNames) > 0 {
			shareDetail += " → " + strings.Join(targetNames, ", ")
		}
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "collection.share",
		Target:        col.Title,
		Detail:        shareDetail,
	})

	if synced, syncErr := s.syncCollectionWithScope(ctx, st, cl, scope, col.ID, viewer.UserID); syncErr == nil {
		col = synced
	}

	respTargets := []int64{}
	if len(col.TargetSubGroupIDs) > 0 {
		respTargets = slices.Clone(col.TargetSubGroupIDs)
	}
	return SourceCollectionItem{
		SourceUserID:       col.SourceUserID,
		SourceUsername:     col.SourceUsername,
		SourceProfileID:    col.SourceProfileID,
		SourceCollectionID: col.SourceCollectionID,
		Name:               col.Title,
		Description:        col.Description,
		CollectionType:     col.CollectionType,
		ItemCount:          len(col.ItemIDs),
		Shared:             true,
		BinCollectionID:    col.ID,
		TargetSubGroupIDs:  respTargets,
		TargetProfileMode:  normalizeCollectionProfileMode(col.TargetProfileMode),
		TargetProfileKeys:  slices.Clone(col.TargetProfileKeys),
		PinToHome:          col.PinToHome,
		Mirrors:            col.Mirrors,
		LastSyncSummary:    col.LastSyncSummary,
	}, nil
}

func (s *Service) SyncCollection(ctx context.Context, binID, colID string, viewer Viewer) (store.SharedCollection, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.SharedCollection{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return store.SharedCollection{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return store.SharedCollection{}, err
	}
	synced, err := s.syncCollectionMembersWithOptions(ctx, st, cl, scope, colID, scope.members, viewer.UserID, collectionSyncOptions{force: true})
	if err != nil {
		return store.SharedCollection{}, err
	}
	// Also retry any pending mirror cleanup tombstones for this Bin on explicit sync.
	_ = s.sweepPendingMirrorCleanupsForBinLocked(ctx, st, cl, scope.bin)
	s.notifyCollectionSyncWebhook(ctx, binID, synced, viewer.UserName, 0)
	return synced, nil
}

func (s *Service) notifyCollectionSyncWebhook(ctx context.Context, binID string, col store.SharedCollection, actorName string, cooldown time.Duration) {
	mirrorCount := len(col.Mirrors)
	errCount := 0
	var firstErr string
	for _, ms := range col.Mirrors {
		if strings.TrimSpace(ms.LastError) != "" {
			errCount++
			if firstErr == "" {
				firstErr = fmt.Sprintf("%s: %s", ms.Username, ms.LastError)
			}
		}
	}
	if col.LastSyncSummary != nil && col.LastSyncSummary.FailedMirrors > errCount {
		errCount = col.LastSyncSummary.FailedMirrors
		if firstErr == "" {
			firstErr = col.LastSyncSummary.LastError
		}
	}
	title := fmt.Sprintf("Collection Synced: %s", col.Title)
	desc := fmt.Sprintf("Synced %q (%d title(s)) across %d member mirror(s).", col.Title, len(col.ItemIDs), mirrorCount)
	color := 0x10b981
	if errCount > 0 {
		title = fmt.Sprintf("Collection Sync Errors: %s", col.Title)
		desc = fmt.Sprintf("Collection %q had %d mirror error(s) out of %d member mirror(s).", col.Title, errCount, mirrorCount)
		color = 0xef4444
	}
	fields := []webhookField{
		{Name: "Collection", Value: col.Title, Inline: true},
		{Name: "Titles", Value: strconv.Itoa(len(col.ItemIDs)), Inline: true},
		{Name: "Mirrors", Value: fmt.Sprintf("%d synced / %d error(s)", max(0, mirrorCount-errCount), errCount), Inline: true},
	}
	if strings.TrimSpace(actorName) != "" {
		fields = append(fields, webhookField{Name: "Triggered By", Value: actorName, Inline: true})
	}
	if firstErr != "" {
		fields = append(fields, webhookField{Name: "Error", Value: firstErr, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventCollectionSync, col.ID, cooldown, webhookMessage{
		Title:       title,
		Description: desc,
		Color:       color,
		Fields:      fields,
		Timestamp:   s.now().UTC(),
	})
}

type collectionSyncOptions struct {
	force bool
	cache *reconcileCache
	batch *reconcileBinBatch
}

func (s *Service) syncCollectionWithScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, colID string, actorUserID int) (store.SharedCollection, error) {
	return s.syncCollectionMembersWithOptions(ctx, st, cl, scope, colID, scope.members, actorUserID, collectionSyncOptions{force: true})
}

func describeSkippedCollectionItemReason(rawReason string, primary siloclient.UserProfile, member siloclient.AdminUser) string {
	r := strings.TrimSpace(rawReason)
	if r == "" || r == "not_found" {
		if primary.MaxContentRating != nil && strings.TrimSpace(*primary.MaxContentRating) != "" {
			return fmt.Sprintf("Filtered by profile maturity cap (%s) or library access", strings.TrimSpace(*primary.MaxContentRating))
		}
		if primary.MaxAdvisoryAge != nil && *primary.MaxAdvisoryAge > 0 {
			return fmt.Sprintf("Filtered by profile age limit (%d+) or library access", *primary.MaxAdvisoryAge)
		}
		if primary.IsChild {
			return "Filtered by restricted profile settings or library access"
		}
		if len(member.LibraryIDs) > 0 || len(member.EffectivePolicy.LibraryIDs) > 0 {
			return "Not in this member's allowed libraries or unavailable"
		}
		return "Not accessible to this profile (maturity or library filter)"
	}
	return r
}

func (s *Service) syncCollectionMembersWithScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, colID string, targetMembers []siloclient.AdminUser, actorUserID int) (store.SharedCollection, error) {
	return s.syncCollectionMembersWithOptions(ctx, st, cl, scope, colID, targetMembers, actorUserID, collectionSyncOptions{force: true})
}

func (s *Service) syncCollectionMembersWithOptions(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	colID string,
	targetMembers []siloclient.AdminUser,
	actorUserID int,
	opts collectionSyncOptions,
) (store.SharedCollection, error) {
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared collections"); err != nil {
		return store.SharedCollection{}, err
	}
	col, err := st.GetCollection(scope.bin.ID, colID)
	if errors.Is(err, store.ErrCollectionNotFound) {
		return store.SharedCollection{}, errNotFound("Shared collection not found.")
	}
	if err != nil {
		return store.SharedCollection{}, err
	}

	now := s.now().UTC()
	sourceChanged := false
	// If backed by a native Silo collection, refresh metadata & items from the
	// source collection first so edits in Silo's UI propagate automatically.
	titleByID := make(map[string]string)
	if col.SourceCollectionID != "" && col.SourceUserID > 0 && col.SourceProfileID != "" {
		if pcs, err := cl.ListProfileCollections(ctx, col.SourceUserID, col.SourceProfileID); err == nil {
			for _, pc := range pcs {
				if pc.ID == col.SourceCollectionID {
					if name := strings.TrimSpace(pc.Name); name != "" && name != col.Title {
						col.Title = name
						sourceChanged = true
					}
					if desc := strings.TrimSpace(pc.Description); desc != col.Description {
						col.Description = desc
						sourceChanged = true
					}
					if pc.CollectionType != "" && pc.CollectionType != col.CollectionType {
						col.CollectionType = pc.CollectionType
						sourceChanged = true
					}
					break
				}
			}
		}
		srcItems, srcErr := cl.ListProfileCollectionItemsWithTitles(ctx, col.SourceUserID, col.SourceProfileID, col.SourceCollectionID)
		if srcErr != nil {
			// F14: Never perform destructive mirror cleanup against a truncated/incomplete source collection listing.
			if siloclient.IsPaginationIncomplete(srcErr) {
				return store.SharedCollection{}, fmt.Errorf("source collection listing incomplete: %w", srcErr)
			}
		} else {
			ids := make([]string, 0, len(srcItems))
			for _, it := range srcItems {
				ids = append(ids, it.ID)
				if it.Title != "" {
					titleByID[it.ID] = it.Title
				}
			}
			nextIDs := uniqueNonEmptyStrings(ids)
			if !slices.Equal(nextIDs, col.ItemIDs) {
				col.ItemIDs = nextIDs
				sourceChanged = true
			}
		}
	}

	mirrors := col.Mirrors
	if mirrors == nil {
		mirrors = map[string]store.MirrorState{}
	}
	desired := make(map[string]bool, len(col.ItemIDs))
	for _, id := range col.ItemIDs {
		desired[id] = true
	}

	mode := normalizeCollectionProfileMode(col.TargetProfileMode)
	specificKeys := make(map[string]bool, len(col.TargetProfileKeys))
	if mode == store.CollectionProfileModeSpecific {
		for _, k := range col.TargetProfileKeys {
			specificKeys[k] = true
		}
	}

	// F18: Deterministic ownership marker embedded in every plugin-owned mirror's description.
	mirrorDesc := formatMirrorDescription(col.Description, scope.bin.ID, col.ID)

	// F19: Strictly separate deterministically enumerated members from members whose
	// profile lookup failed so transient errors NEVER drop or abandon existing mirrors.
	enumeratedMemberUIDs := make(map[int]bool, len(targetMembers))
	failedMemberErrs := make(map[int]string)
	keptMirrorKeys := make(map[string]bool)

	totalTargets := 0
	syncedMirrors := 0
	skippedMirrors := 0
	failedMirrors := 0
	firstErr := ""
	recordErr := func(msg string) {
		if firstErr == "" && strings.TrimSpace(msg) != "" {
			firstErr = msg
		}
	}
	mirrorsDirty := sourceChanged

	for _, member := range targetMembers {
		uid := member.NumericID()

		if mode != store.CollectionProfileModeSpecific && len(col.TargetSubGroupIDs) > 0 && !slices.Contains(col.TargetSubGroupIDs, member.NumericGroupID()) {
			enumeratedMemberUIDs[uid] = true
			continue
		}

		profs, err := opts.cache.listUserProfiles(ctx, cl, uid)
		if err != nil {
			// F19: Do NOT mark enumeratedMemberUIDs[uid]; preserve all existing mirror IDs
			// for this member intact and surface the upstream failure in telemetry.
			failedMemberErrs[uid] = err.Error()
			errMsg := fmt.Sprintf("list profiles for %s: %v", member.Username, err)
			recordErr(errMsg)
			matchedExisting := false
			for k, ms := range mirrors {
				if ms.UserID == uid {
					matchedExisting = true
					ms.LastError = errMsg
					errTs := now
					ms.LastErrorAt = &errTs
					ms.ContentFingerprint = ""
					mirrors[k] = ms
					failedMirrors++
					totalTargets++
					mirrorsDirty = true
				}
			}
			if !matchedExisting {
				failedMirrors++
				totalTargets++
				mirrorsDirty = true
			}
			continue
		}

		enumeratedMemberUIDs[uid] = true
		if len(profs) == 0 {
			continue
		}

		var targetProfs []siloclient.UserProfile
		switch mode {
		case store.CollectionProfileModeAll:
			targetProfs = profs
		case store.CollectionProfileModeChild:
			for _, p := range profs {
				if profileMatchesScope(p, store.HomeProfileScopeChild) {
					targetProfs = append(targetProfs, p)
				}
			}
		case store.CollectionProfileModeSpecific:
			for _, p := range profs {
				if specificKeys[fmt.Sprintf("%d:%s", uid, p.ID)] {
					targetProfs = append(targetProfs, p)
				}
			}
		default: // "primary"
			targetProfs = []siloclient.UserProfile{primaryProfile(profs)}
		}

		for _, prof := range targetProfs {
			// Skip ONLY the exact source profile (not the whole member) so a parent
			// on a shared login can share a collection directly to another profile on the same account!
			if col.SourceCollectionID != "" && uid == col.SourceUserID {
				if col.SourceProfileID != "" && prof.ID == col.SourceProfileID {
					continue
				}
				if col.SourceProfileID == "" && prof.IsPrimary {
					continue
				}
			}

			key := fmt.Sprintf("%d:%s", uid, prof.ID)
			keptMirrorKeys[key] = true
			totalTargets++

			state := mirrors[key]
			state.UserID = uid
			state.Username = member.Username
			state.ProfileID = prof.ID
			state.ProfileName = prof.Name

			if state.CollectionID != "" && state.CollectionID == col.SourceCollectionID {
				state.CollectionID = ""
				state.ContentFingerprint = ""
			}

			desiredFingerprint := computeMirrorContentFingerprint(scope.bin.ID, col.ID, col.Title, mirrorDesc, col.ItemIDs, member, prof)

			// F23: Skip redundant metadata/item upstream writes when an already-healthy
			// mirror matches the exact desired content & filter fingerprint.
			if !opts.force && state.CollectionID != "" && strings.TrimSpace(state.LastError) == "" && state.ContentFingerprint != "" && state.ContentFingerprint == desiredFingerprint {
				skippedMirrors++
				mirrors[key] = state
				continue
			}

			mirrorsDirty = true
			var mirrorErrs []string

			// F18: Identify plugin-owned mirrors strictly by saved MirrorState.CollectionID
			// OR by an EXACT matching [silo-bins:mirror=<binID>/<colID>] ownership tag in the
			// description. NEVER adopt an arbitrary personal collection by display name!
			if state.CollectionID == "" {
				existing, listErr := cl.ListProfileCollections(ctx, uid, prof.ID)
				if listErr != nil {
					errMsg := "list profile collections: " + listErr.Error()
					state.LastError = errMsg
					errTs := now
					state.LastErrorAt = &errTs
					state.ContentFingerprint = ""
					state.LastSyncedAt = now
					mirrors[key] = state
					failedMirrors++
					recordErr(fmt.Sprintf("%s/%s: %s", member.Username, prof.Name, errMsg))
					continue
				}
				for _, ec := range existing {
					if ec.ID == col.SourceCollectionID {
						continue
					}
					if ec.CreatorProfileID != "" && ec.CreatorProfileID != prof.ID {
						continue
					}
					if hasExactMirrorOwnershipTag(ec.Description, scope.bin.ID, col.ID) {
						state.CollectionID = ec.ID
						break
					}
				}
			}

			if state.CollectionID == "" {
				created, err := cl.CreateProfileCollection(ctx, uid, prof.ID, col.Title, mirrorDesc, actorUserID)
				if err != nil {
					errMsg := "create mirror: " + err.Error()
					state.LastError = errMsg
					errTs := now
					state.LastErrorAt = &errTs
					state.ContentFingerprint = ""
					state.LastSyncedAt = now
					mirrors[key] = state
					failedMirrors++
					recordErr(fmt.Sprintf("%s/%s: %s", member.Username, prof.Name, errMsg))
					continue
				}
				state.CollectionID = created.ID
			} else {
				if err := cl.UpdateProfileCollection(ctx, uid, prof.ID, state.CollectionID, col.Title, mirrorDesc, actorUserID); err != nil {
					if siloclient.IsStatus(err, http.StatusNotFound) || siloclient.IsStatus(err, http.StatusForbidden) {
						created, err2 := cl.CreateProfileCollection(ctx, uid, prof.ID, col.Title, mirrorDesc, actorUserID)
						if err2 != nil {
							errMsg := "recreate mirror: " + err2.Error()
							state.LastError = errMsg
							errTs := now
							state.LastErrorAt = &errTs
							state.ContentFingerprint = ""
							state.LastSyncedAt = now
							mirrors[key] = state
							failedMirrors++
							recordErr(fmt.Sprintf("%s/%s: %s", member.Username, prof.Name, errMsg))
							continue
						}
						state.CollectionID = created.ID
					} else {
						// F20: Surface non-404/403 rename/description update errors instead of ignoring them!
						mirrorErrs = append(mirrorErrs, "update mirror: "+err.Error())
					}
				}
			}

			currentItems, err := cl.ListProfileCollectionItems(ctx, uid, prof.ID, state.CollectionID)
			if err != nil {
				mirrorErrs = append(mirrorErrs, "list mirror items: "+err.Error())
				errMsg := strings.Join(mirrorErrs, "; ")
				state.LastError = errMsg
				errTs := now
				state.LastErrorAt = &errTs
				state.ContentFingerprint = ""
				state.LastSyncedAt = now
				mirrors[key] = state
				failedMirrors++
				recordErr(fmt.Sprintf("%s/%s: %s", member.Username, prof.Name, errMsg))
				continue
			}
			currentSet := make(map[string]bool, len(currentItems))
			for _, id := range currentItems {
				currentSet[id] = true
			}

			toAdd := make([]string, 0)
			for _, id := range col.ItemIDs {
				if !currentSet[id] {
					toAdd = append(toAdd, id)
				}
			}
			var skippedDetails []store.SkippedCollectionItem
			if len(toAdd) > 0 {
				res, err := cl.AddProfileCollectionItemsBatch(ctx, uid, prof.ID, state.CollectionID, toAdd, actorUserID)
				if err != nil {
					mirrorErrs = append(mirrorErrs, "add items: "+err.Error())
				} else {
					if len(res.Skipped) > 0 {
						skippedDetails = make([]store.SkippedCollectionItem, 0, len(res.Skipped))
						for _, skip := range res.Skipped {
							title := strings.TrimSpace(titleByID[skip.ItemID])
							if title == "" {
								title = skip.ItemID
							}
							skippedDetails = append(skippedDetails, store.SkippedCollectionItem{
								ItemID: skip.ItemID,
								Title:  title,
								Reason: describeSkippedCollectionItemReason(skip.Reason, prof, member),
							})
						}
					}
					for _, addedID := range res.Added {
						currentSet[addedID] = true
					}
				}
			}
			for _, id := range currentItems {
				if !desired[id] {
					// F20: Only update currentSet AFTER confirmed upstream removal (or 404).
					rmErr := cl.RemoveProfileCollectionItem(ctx, uid, prof.ID, state.CollectionID, id, actorUserID)
					if rmErr == nil || siloclient.IsStatus(rmErr, http.StatusNotFound) {
						delete(currentSet, id)
					} else {
						mirrorErrs = append(mirrorErrs, fmt.Sprintf("remove item %s: %v", id, rmErr))
					}
				}
			}

			syncedCount := 0
			for _, id := range col.ItemIDs {
				if currentSet[id] {
					syncedCount++
				}
			}
			state.SyncedItems = syncedCount
			state.FilteredItems = len(skippedDetails)
			state.SkippedItems = skippedDetails
			state.LastSyncedAt = now
			if len(mirrorErrs) > 0 {
				errMsg := strings.Join(mirrorErrs, "; ")
				state.LastError = errMsg
				errTs := now
				state.LastErrorAt = &errTs
				state.ContentFingerprint = ""
				failedMirrors++
				recordErr(fmt.Sprintf("%s/%s: %s", member.Username, prof.Name, errMsg))
			} else {
				state.LastError = ""
				state.LastErrorAt = nil
				state.ContentFingerprint = desiredFingerprint
				syncedMirrors++
			}
			mirrors[key] = state
		}
	}

	// F19: Handle retargeted/deselected mirrors ONLY for members whose profiles were
	// deterministically enumerated (NEVER for members whose profile read failed!).
	// For accounts that are no longer in scope.memberIDSet (moved out of the Bin),
	// drop obsolete local mirror metadata WITHOUT calling DeleteProfileCollection
	// across the account's new authorization boundary.
	var queuedCleanups []store.PendingMirrorCleanup
	for k, ms := range mirrors {
		if keptMirrorKeys[k] {
			continue
		}
		if !scope.memberIDSet[ms.UserID] {
			mirrorsDirty = true
			delete(mirrors, k)
			continue
		}
		if !enumeratedMemberUIDs[ms.UserID] {
			continue
		}
		mirrorsDirty = true
		if strings.TrimSpace(ms.CollectionID) != "" {
			delErr := s.deleteOwnedMirrorSafely(ctx, cl, scope.bin, ms.UserID, ms.ProfileID, ms.CollectionID, actorUserID)
			if delErr != nil && !errors.Is(delErr, errMirrorOutOfBoundary) {
				failedMirrors++
				errMsg := fmt.Sprintf("cleanup retargeted mirror %s/%s (%s): %v", ms.Username, ms.ProfileID, ms.CollectionID, delErr)
				recordErr(errMsg)
				attemptAt := now
				queuedCleanups = append(queuedCleanups, store.PendingMirrorCleanup{
					ID:                 store.NewMirrorCleanupID(),
					BinID:              scope.bin.ID,
					OriginalGroupID:    scope.bin.AccessGroupID,
					CollectionID:       col.ID,
					CollectionTitle:    col.Title,
					UserID:             ms.UserID,
					Username:           ms.Username,
					ProfileID:          ms.ProfileID,
					RemoteCollectionID: ms.CollectionID,
					Reason:             "retargeted",
					CreatedAt:          now,
					LastAttemptAt:      &attemptAt,
					LastError:          delErr.Error(),
					Attempts:           1,
				})
			}
		}
		delete(mirrors, k)
	}

	summary := &store.SharedCollectionSyncSummary{
		TotalTargets:   totalTargets,
		SyncedMirrors:  syncedMirrors,
		SkippedMirrors: skippedMirrors,
		FailedMirrors:  failedMirrors,
		PartialFailure: failedMirrors > 0,
		LastError:      firstErr,
		LastSyncedAt:   now,
	}

	col.Mirrors = mirrors
	col.LastSyncSummary = summary

	// F26: When called inside ReconcileAll with a batch accumulator, stage updates
	// for a single transactional commit per Bin (and skip disk writes entirely on no-op).
	if opts.batch != nil {
		if mirrorsDirty || len(queuedCleanups) > 0 {
			opts.batch.collections[col.ID] = col
			opts.batch.pendingCleanups = append(opts.batch.pendingCleanups, queuedCleanups...)
		}
		return col, nil
	}

	// Standalone call (CreateCollection / UpdateCollection / SyncCollection):
	// commit updated mirrors + any retargeting cleanup tombstones atomically in one save!
	var saved store.SharedCollection
	batchErr := st.BatchUpdate(func(state *store.State) error {
		found := false
		for i := range state.Collections {
			c := &state.Collections[i]
			if c.BinID != scope.bin.ID || c.ID != colID {
				continue
			}
			if col.SourceCollectionID != "" {
				c.Title = col.Title
				c.Description = col.Description
				c.CollectionType = col.CollectionType
				c.ItemIDs = col.ItemIDs
			}
			c.Mirrors = mirrors
			c.LastSyncSummary = summary
			c.UpdatedAt = now
			saved = *c
			found = true
			break
		}
		if !found {
			return store.ErrCollectionNotFound
		}
		for _, cln := range queuedCleanups {
			state.UpsertPendingMirrorCleanup(cln)
		}
		return nil
	})
	if batchErr != nil {
		return store.SharedCollection{}, batchErr
	}
	return saved, nil
}

// SweepPendingMirrorCleanups retries all durable PendingMirrorCleanup tombstones
// across all Bins, enforcing fresh authorization boundaries so moved-out accounts
// are never mutated.
func (s *Service) SweepPendingMirrorCleanups(ctx context.Context) int {
	st, cl, err := s.deps()
	if err != nil {
		return 0
	}
	return s.sweepPendingMirrorCleanupsWithSnapshot(ctx, st, cl)
}

func (s *Service) sweepPendingMirrorCleanupsForBinLocked(ctx context.Context, st *store.Store, cl *siloclient.Client, bin store.Bin) int {
	pending := st.ListPendingMirrorCleanups(bin.ID)
	if len(pending) == 0 {
		return 0
	}
	return s.processMirrorCleanupList(ctx, st, cl, pending)
}

func (s *Service) sweepPendingMirrorCleanupsWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client) int {
	if !s.hasScope(ctx, siloclient.ScopeAdminUsersCollections) {
		return 0
	}
	pending := st.ListPendingMirrorCleanups("")
	if len(pending) == 0 {
		return 0
	}
	return s.processMirrorCleanupList(ctx, st, cl, pending)
}

func (s *Service) processMirrorCleanupList(ctx context.Context, st *store.Store, cl *siloclient.Client, pending []store.PendingMirrorCleanup) int {
	if len(pending) == 0 {
		return 0
	}
	now := s.now().UTC()
	resolvedIDs := make(map[string]bool)
	updatedByID := make(map[string]store.PendingMirrorCleanup)
	cleaned := 0

	for _, item := range pending {
		if ctx.Err() != nil {
			break
		}
		checkBin := store.Bin{ID: item.BinID, AccessGroupID: item.OriginalGroupID}
		if liveBin, err := st.GetBin(item.BinID); err == nil {
			// If Bin still exists and wasn't rebound, use its current group;
			// if it was rebound, retain OriginalGroupID so we only clean within the origin group.
			if checkBin.AccessGroupID <= 0 {
				checkBin.AccessGroupID = liveBin.AccessGroupID
			}
		}
		if checkBin.AccessGroupID <= 0 {
			// Without an authorization boundary group, never mutate upstream.
			resolvedIDs[item.ID] = true
			continue
		}
		delErr := s.deleteOwnedMirrorSafely(ctx, cl, checkBin, item.UserID, item.ProfileID, item.RemoteCollectionID, 0)
		if delErr == nil {
			resolvedIDs[item.ID] = true
			cleaned++
			continue
		}
		if errors.Is(delErr, errMirrorOutOfBoundary) {
			resolvedIDs[item.ID] = true
			continue
		}
		attemptAt := now
		item.Attempts++
		item.LastAttemptAt = &attemptAt
		item.LastError = delErr.Error()
		updatedByID[item.ID] = item
	}

	if len(resolvedIDs) == 0 && len(updatedByID) == 0 {
		return cleaned
	}
	if err := st.BatchUpdate(func(state *store.State) error {
		kept := make([]store.PendingMirrorCleanup, 0, len(state.PendingMirrorCleanups))
		for _, cur := range state.PendingMirrorCleanups {
			if resolvedIDs[cur.ID] {
				continue
			}
			if upd, ok := updatedByID[cur.ID]; ok {
				kept = append(kept, upd)
				continue
			}
			kept = append(kept, cur)
		}
		state.PendingMirrorCleanups = kept
		return nil
	}); err != nil {
		s.recordMaintenancePersistenceError("update pending mirror cleanups", err)
	}
	return cleaned
}

// --- Default Home Screen Designer ---

type ScopedHomeLayoutView struct {
	ID                 string                `json:"id"`
	ScopeKind          string                `json:"scope_kind"` // "sub_group" | "user" | "profile"
	TargetGroupID      int64                 `json:"target_group_id,omitempty"`
	TargetUserID       int                   `json:"target_user_id,omitempty"`
	TargetProfileID    string                `json:"target_profile_id,omitempty"`
	ProfileScope       string                `json:"profile_scope,omitempty"` // "primary" | "all" | "child" | "adult" (for sub_group & user)
	TargetLabel        string                `json:"target_label"`
	Rows               []store.HomeRowConfig `json:"rows"`
	ApplyMode          string                `json:"apply_mode"` // "once" | "always"
	AutoApplyNewMember bool                  `json:"auto_apply_new_member"`
	AppliedCount       int                   `json:"applied_count"`
	TargetMemberCount  int                   `json:"target_member_count"`
	UpdatedAt          time.Time             `json:"updated_at"`
}

type HomeLayoutView struct {
	Rows             []store.HomeRowConfig              `json:"rows"`
	AutoApply        bool                               `json:"auto_apply"`
	ApplyMode        string                             `json:"apply_mode"`    // "once" | "always"
	ProfileScope     string                             `json:"profile_scope"` // "primary" | "all" | "child" | "adult"
	AppliedCount     int                                `json:"applied_count"`
	TotalMembers     int                                `json:"total_members"`
	ServerSections   []siloclient.ProfileSectionSetting `json:"server_sections"`
	BinCollections   []store.SharedCollection           `json:"bin_collections"`
	Schedules        []store.ScheduledHomeLayout        `json:"schedules"`
	ActiveScheduleID string                             `json:"active_schedule_id,omitempty"`
	ScopedLayouts    []ScopedHomeLayoutView             `json:"scoped_layouts"`
}

func (s *Service) GetHomeLayout(ctx context.Context, binID string, viewer Viewer) (HomeLayoutView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return HomeLayoutView{}, err
	}
	return s.buildHomeLayoutView(ctx, st, cl, scope), nil
}

type HomeLayoutSaveInput struct {
	Rows         []store.HomeRowConfig `json:"rows"`
	AutoApply    bool                  `json:"auto_apply"`
	ApplyMode    string                `json:"apply_mode,omitempty"`
	ProfileScope string                `json:"profile_scope"`
}

type ScopedHomeLayoutUpsertInput struct {
	ScopeKind          string                `json:"scope_kind"` // "sub_group" | "user" | "profile"
	TargetGroupID      int64                 `json:"target_group_id,omitempty"`
	TargetUserID       int                   `json:"target_user_id,omitempty"`
	TargetProfileID    string                `json:"target_profile_id,omitempty"`
	ProfileScope       string                `json:"profile_scope,omitempty"` // "primary" | "all" | "child" | "adult"
	Rows               []store.HomeRowConfig `json:"rows"`
	ApplyMode          string                `json:"apply_mode,omitempty"` // "once" | "always"
	AutoApplyNewMember bool                  `json:"auto_apply_new_member"`
}

func normalizeHomeApplyMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), store.HomeApplyModeAlways) {
		return store.HomeApplyModeAlways
	}
	return store.HomeApplyModeOnce
}

func validateHomeApplyMode(raw, fallback string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return normalizeHomeApplyMode(fallback), nil
	}
	if trimmed != store.HomeApplyModeOnce && trimmed != store.HomeApplyModeAlways {
		return "", errBadRequest("apply_mode must be \"once\" or \"always\".")
	}
	return trimmed, nil
}

func normalizeHomeProfileScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case store.HomeProfileScopeAll:
		return store.HomeProfileScopeAll
	case store.HomeProfileScopeChild:
		return store.HomeProfileScopeChild
	case store.HomeProfileScopeAdult:
		return store.HomeProfileScopeAdult
	default:
		return store.HomeProfileScopePrimary
	}
}

func validateHomeProfileScope(raw, fallback string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return normalizeHomeProfileScope(fallback), nil
	}
	switch trimmed {
	case store.HomeProfileScopePrimary, store.HomeProfileScopeAll, store.HomeProfileScopeChild, store.HomeProfileScopeAdult:
		return trimmed, nil
	default:
		return "", errBadRequest("profile_scope must be \"primary\", \"all\", \"child\", or \"adult\".")
	}
}

func profileMatchesScope(prof siloclient.UserProfile, profileScope string) bool {
	switch strings.ToLower(strings.TrimSpace(profileScope)) {
	case store.HomeProfileScopeAll:
		return true
	case store.HomeProfileScopeChild:
		return prof.IsChild ||
			(prof.MaxContentRating != nil && strings.TrimSpace(*prof.MaxContentRating) != "") ||
			(prof.MaxAdvisoryAge != nil && *prof.MaxAdvisoryAge > 0)
	case store.HomeProfileScopeAdult:
		return !profileMatchesScope(prof, store.HomeProfileScopeChild)
	default:
		return prof.IsPrimary
	}
}

func profileAppliedAt(byProfile map[string]string, byUser map[int]string, userID int, prof siloclient.UserProfile) string {
	if prof.ID != "" {
		profKey := fmt.Sprintf("%d:%s", userID, prof.ID)
		if ts := strings.TrimSpace(byProfile[profKey]); ts != "" {
			return ts
		}
	}
	if !prof.IsPrimary {
		return ""
	}
	// Legacy fallback for bins saved before per-profile tracking: only fall back to
	// byUser[userID] if no per-profile entry has been recorded for this user yet.
	prefix := fmt.Sprintf("%d:", userID)
	for k := range byProfile {
		if strings.HasPrefix(k, prefix) {
			return ""
		}
	}
	return strings.TrimSpace(byUser[userID])
}

func scopedHomeLayoutMatchesTarget(sl store.ScopedHomeLayout, scopeKind string, groupID int64, userID int, profileID string) bool {
	if sl.ScopeKind != scopeKind {
		return false
	}
	switch scopeKind {
	case "sub_group":
		return sl.TargetGroupID == groupID
	case "user":
		return sl.TargetUserID == userID
	case "profile":
		return sl.TargetUserID == userID && sl.TargetProfileID == profileID
	default:
		return false
	}
}

type effectiveHomeLayout struct {
	SourceKind     string // "schedule" | "profile" | "user" | "sub_group" | "bin"
	SourceLabel    string
	ScopedLayoutID string
	Rows           []store.HomeRowConfig
	ApplyMode      string // "once" | "always"
	AutoApply      bool
	AlreadyApplied bool
	AppliedAt      string
}

func resolveEffectiveHomeLayoutForProfile(scope *binScope, userID int, groupID int64, prof siloclient.UserProfile) (effectiveHomeLayout, bool) {
	bin := scope.bin
	binProfileScope := normalizeHomeProfileScope(bin.HomeProfileScope)

	// 1. Active Scheduled Home Screen (matches profiles matching bin.HomeProfileScope, or primary if empty).
	if bin.ActiveHomeScheduleID != "" && profileMatchesScope(prof, binProfileScope) {
		schedName := "Seasonal"
		schedAutoPush := false
		for _, sc := range bin.ScheduledHomeLayouts {
			if sc.ID == bin.ActiveHomeScheduleID {
				if strings.TrimSpace(sc.Name) != "" {
					schedName = strings.TrimSpace(sc.Name)
				}
				schedAutoPush = sc.AutoPush
				break
			}
		}
		appliedAt := profileAppliedAt(bin.AppliedHomeProfiles, bin.AppliedHomeUsers, userID, prof)
		return effectiveHomeLayout{
			SourceKind:     "schedule",
			SourceLabel:    "Scheduled: " + schedName,
			Rows:           dedupeHomeRows(bin.HomeLayout),
			ApplyMode:      store.HomeApplyModeOnce,
			AutoApply:      bin.AutoApplyHomeLayout || schedAutoPush,
			AlreadyApplied: appliedAt != "",
			AppliedAt:      appliedAt,
		}, true
	}

	// 2. Profile Override (highest non-scheduled priority).
	if prof.ID != "" {
		for _, sl := range bin.ScopedHomeLayouts {
			if sl.ScopeKind == "profile" && sl.TargetUserID == userID && sl.TargetProfileID == prof.ID {
				profName := strings.TrimSpace(prof.Name)
				if profName == "" {
					if _, after, ok := strings.Cut(sl.TargetLabel, "/"); ok && strings.TrimSpace(after) != "" {
						profName = strings.TrimSpace(after)
					} else if strings.TrimSpace(sl.TargetLabel) != "" {
						profName = strings.TrimSpace(sl.TargetLabel)
					} else {
						profName = "Profile"
					}
				}
				appliedAt := profileAppliedAt(sl.AppliedProfiles, sl.AppliedUsers, userID, prof)
				return effectiveHomeLayout{
					SourceKind:     "profile",
					SourceLabel:    "Profile: " + profName,
					ScopedLayoutID: sl.ID,
					Rows:           dedupeHomeRows(sl.Rows),
					ApplyMode:      normalizeHomeApplyMode(sl.ApplyMode),
					AutoApply:      sl.AutoApplyNewMember,
					AlreadyApplied: appliedAt != "",
					AppliedAt:      appliedAt,
				}, true
			}
		}
	}

	// 3. Member Override (if profile matches override's ProfileScope).
	for _, sl := range bin.ScopedHomeLayouts {
		if sl.ScopeKind == "user" && sl.TargetUserID == userID && profileMatchesScope(prof, sl.ProfileScope) {
			appliedAt := profileAppliedAt(sl.AppliedProfiles, sl.AppliedUsers, userID, prof)
			return effectiveHomeLayout{
				SourceKind:     "user",
				SourceLabel:    "Personal Override",
				ScopedLayoutID: sl.ID,
				Rows:           dedupeHomeRows(sl.Rows),
				ApplyMode:      normalizeHomeApplyMode(sl.ApplyMode),
				AutoApply:      sl.AutoApplyNewMember,
				AlreadyApplied: appliedAt != "",
				AppliedAt:      appliedAt,
			}, true
		}
	}

	// 4. Sub-Bin Override (if profile matches override's ProfileScope).
	if groupID > 0 && groupID != bin.AccessGroupID {
		for _, sl := range bin.ScopedHomeLayouts {
			if sl.ScopeKind == "sub_group" && sl.TargetGroupID == groupID && profileMatchesScope(prof, sl.ProfileScope) {
				label := strings.TrimSpace(sl.TargetLabel)
				if g, ok := scope.groupByID[groupID]; ok && strings.TrimSpace(g.Name) != "" {
					label = strings.TrimSpace(g.Name)
				}
				if label == "" {
					label = "Sub-Bin"
				}
				appliedAt := profileAppliedAt(sl.AppliedProfiles, sl.AppliedUsers, userID, prof)
				return effectiveHomeLayout{
					SourceKind:     "sub_group",
					SourceLabel:    "Sub-Bin: " + label,
					ScopedLayoutID: sl.ID,
					Rows:           dedupeHomeRows(sl.Rows),
					ApplyMode:      normalizeHomeApplyMode(sl.ApplyMode),
					AutoApply:      sl.AutoApplyNewMember,
					AlreadyApplied: appliedAt != "",
					AppliedAt:      appliedAt,
				}, true
			}
		}
	}

	// 5. Bin Default (if profile matches bin.HomeProfileScope).
	if profileMatchesScope(prof, binProfileScope) {
		appliedAt := profileAppliedAt(bin.AppliedHomeProfiles, bin.AppliedHomeUsers, userID, prof)
		return effectiveHomeLayout{
			SourceKind:     "bin",
			SourceLabel:    "Bin Default",
			Rows:           dedupeHomeRows(bin.HomeLayout),
			ApplyMode:      normalizeHomeApplyMode(bin.HomeApplyMode),
			AutoApply:      bin.AutoApplyHomeLayout,
			AlreadyApplied: appliedAt != "",
			AppliedAt:      appliedAt,
		}, true
	}

	return effectiveHomeLayout{}, false
}

// Empty timestamps explicitly clear completion after a partial application so
// an older successful push cannot prevent the missing rows from being retried.
func recordAppliedHomeLayouts(
	st *store.Store,
	scope *binScope,
	appliedProfiles map[string]string,
	appliedUsers map[int]string,
	appliedScopedProfiles map[string]map[string]string,
	appliedScopedUsers map[string]map[int]string,
) error {
	if len(appliedProfiles) == 0 && len(appliedUsers) == 0 {
		return nil
	}
	updatedBin, err := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
		if len(appliedUsers) > 0 {
			if p.AppliedHomeUsers == nil {
				p.AppliedHomeUsers = map[int]string{}
			}
			for uid, ts := range appliedUsers {
				p.AppliedHomeUsers[uid] = ts
			}
		}
		if len(appliedProfiles) > 0 {
			if p.AppliedHomeProfiles == nil {
				p.AppliedHomeProfiles = map[string]string{}
			}
			for key, ts := range appliedProfiles {
				p.AppliedHomeProfiles[key] = ts
			}
		}
		for i := range p.ScopedHomeLayouts {
			id := p.ScopedHomeLayouts[i].ID
			if byUser, ok := appliedScopedUsers[id]; ok {
				if p.ScopedHomeLayouts[i].AppliedUsers == nil {
					p.ScopedHomeLayouts[i].AppliedUsers = map[int]string{}
				}
				for uid, ts := range byUser {
					p.ScopedHomeLayouts[i].AppliedUsers[uid] = ts
				}
			}
			if byProf, ok := appliedScopedProfiles[id]; ok {
				if p.ScopedHomeLayouts[i].AppliedProfiles == nil {
					p.ScopedHomeLayouts[i].AppliedProfiles = map[string]string{}
				}
				for key, ts := range byProf {
					p.ScopedHomeLayouts[i].AppliedProfiles[key] = ts
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	scope.bin = updatedBin
	return nil
}

func buildScopedHomeLayoutViews(scope *binScope) []ScopedHomeLayoutView {
	out := make([]ScopedHomeLayoutView, 0, len(scope.bin.ScopedHomeLayouts))
	for _, sl := range scope.bin.ScopedHomeLayouts {
		label := strings.TrimSpace(sl.TargetLabel)
		targetCount := 0
		appliedCount := 0
		profileScope := ""
		switch sl.ScopeKind {
		case "sub_group":
			profileScope = normalizeHomeProfileScope(sl.ProfileScope)
			if g, ok := scope.groupByID[sl.TargetGroupID]; ok && strings.TrimSpace(g.Name) != "" {
				label = strings.TrimSpace(g.Name)
			}
			if label == "" {
				label = "Sub-Bin"
			}
			for _, m := range scope.members {
				if m.NumericGroupID() == sl.TargetGroupID {
					targetCount++
					if strings.TrimSpace(sl.AppliedUsers[m.NumericID()]) != "" {
						appliedCount++
					}
				}
			}
		case "user":
			profileScope = normalizeHomeProfileScope(sl.ProfileScope)
			if m, ok := scope.memberByID[sl.TargetUserID]; ok {
				if strings.TrimSpace(m.Username) != "" {
					label = strings.TrimSpace(m.Username)
				}
				targetCount = 1
				if strings.TrimSpace(sl.AppliedUsers[sl.TargetUserID]) != "" {
					appliedCount = 1
				}
			}
			if label == "" {
				label = "Member"
			}
		case "profile":
			if m, ok := scope.memberByID[sl.TargetUserID]; ok {
				targetCount = 1
				profKey := fmt.Sprintf("%d:%s", sl.TargetUserID, sl.TargetProfileID)
				if strings.TrimSpace(sl.AppliedProfiles[profKey]) != "" {
					appliedCount = 1
				}
				if label == "" {
					label = fmt.Sprintf("%s / %s", m.Username, sl.TargetProfileID)
				}
			}
			if label == "" {
				label = "Profile"
			}
		}
		out = append(out, ScopedHomeLayoutView{
			ID:                 sl.ID,
			ScopeKind:          sl.ScopeKind,
			TargetGroupID:      sl.TargetGroupID,
			TargetUserID:       sl.TargetUserID,
			TargetProfileID:    sl.TargetProfileID,
			ProfileScope:       profileScope,
			TargetLabel:        label,
			Rows:               dedupeHomeRows(sl.Rows),
			ApplyMode:          normalizeHomeApplyMode(sl.ApplyMode),
			AutoApplyNewMember: sl.AutoApplyNewMember,
			AppliedCount:       appliedCount,
			TargetMemberCount:  targetCount,
			UpdatedAt:          sl.UpdatedAt,
		})
	}
	scopeRank := func(kind string) int {
		switch kind {
		case "sub_group":
			return 0
		case "user":
			return 1
		case "profile":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := scopeRank(out[i].ScopeKind), scopeRank(out[j].ScopeKind)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(out[i].TargetLabel) < strings.ToLower(out[j].TargetLabel)
	})
	return out
}

func homeRowDedupKey(row store.HomeRowConfig) (string, string) {
	if row.Kind == "bin_collection" {
		cid := strings.TrimSpace(row.BinCollectionID)
		if cid != "" {
			label := strings.TrimSpace(row.Title)
			if label == "" {
				label = cid
			}
			return "bin_collection:" + cid, label
		}
	}
	sid := strings.TrimSpace(row.SectionID)
	if sid == "" {
		sid = strings.TrimSpace(row.ID)
	}
	if sid == "" {
		return "", ""
	}
	label := strings.TrimSpace(row.Title)
	if label == "" {
		label = sid
	}
	return "section:" + sid, label
}

func dedupeHomeRows(in []store.HomeRowConfig) []store.HomeRowConfig {
	out := make([]store.HomeRowConfig, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, row := range in {
		key, _ := homeRowDedupKey(row)
		if key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		row.Position = len(out)
		out = append(out, row)
	}
	return out
}

func (s *Service) SaveHomeLayout(ctx context.Context, binID string, viewer Viewer, in HomeLayoutSaveInput) (store.Bin, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.Bin{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return store.Bin{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return store.Bin{}, err
	}
	applyMode, err := validateHomeApplyMode(in.ApplyMode, scope.bin.HomeApplyMode)
	if err != nil {
		return store.Bin{}, err
	}
	profileScope, err := validateHomeProfileScope(in.ProfileScope, scope.bin.HomeProfileScope)
	if err != nil {
		return store.Bin{}, err
	}
	seen := make(map[string]bool, len(in.Rows))
	for i := range in.Rows {
		key, label := homeRowDedupKey(in.Rows[i])
		if key != "" {
			if seen[key] {
				return store.Bin{}, errBadRequest(fmt.Sprintf("Duplicate row in Home layout: %s.", label))
			}
			seen[key] = true
		}
		in.Rows[i].Position = i
	}
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.HomeLayout = in.Rows
		p.AutoApplyHomeLayout = in.AutoApply
		p.HomeApplyMode = applyMode
		p.HomeProfileScope = profileScope
		if p.ActiveHomeScheduleID != "" {
			p.SavedDefaultHomeLayout = slices.Clone(in.Rows)
		}
		return nil
	})
	if err != nil {
		return store.Bin{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.save",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Saved %d Home rows (auto_apply=%v, mode=%s, profiles=%s)", len(in.Rows), in.AutoApply, applyMode, profileScope),
	})
	return redactBinForOverview(updated), nil
}

func (s *Service) UpsertScopedHomeLayout(ctx context.Context, binID string, viewer Viewer, in ScopedHomeLayoutUpsertInput) (HomeLayoutView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutView{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return HomeLayoutView{}, err
	}

	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	var targetGroupID int64
	var targetUserID int
	var targetProfileID string
	var targetLabel string
	var scopeKindLabel string

	switch scopeKind {
	case "sub_group":
		if in.TargetGroupID <= 0 {
			return HomeLayoutView{}, errBadRequest("target_group_id is required for a Sub-Bin Home layout.")
		}
		if in.TargetGroupID == scope.bin.AccessGroupID {
			return HomeLayoutView{}, errBadRequest("Use the Bin Default layout editor to configure the entire Bin's Home screen.")
		}
		grp, err := scope.assertGroupInBin(in.TargetGroupID)
		if err != nil {
			return HomeLayoutView{}, err
		}
		if grp.NumericParentID() != scope.bin.AccessGroupID {
			return HomeLayoutView{}, errBadRequest("Target group must be a nested Sub-Bin of this Bin.")
		}
		targetGroupID = in.TargetGroupID
		targetLabel = strings.TrimSpace(grp.Name)
		if targetLabel == "" {
			targetLabel = "Sub-Bin"
		}
		scopeKindLabel = "Sub-Bin"
	case "user":
		if in.TargetUserID <= 0 {
			return HomeLayoutView{}, errBadRequest("target_user_id is required for a member Home layout.")
		}
		member, err := scope.assertMemberInBin(in.TargetUserID)
		if err != nil {
			return HomeLayoutView{}, err
		}
		targetUserID = in.TargetUserID
		targetLabel = strings.TrimSpace(member.Username)
		if targetLabel == "" {
			targetLabel = "Member"
		}
		scopeKindLabel = "Member"
	case "profile":
		if in.TargetUserID <= 0 {
			return HomeLayoutView{}, errBadRequest("target_user_id is required for a profile Home layout.")
		}
		member, err := scope.assertMemberInBin(in.TargetUserID)
		if err != nil {
			return HomeLayoutView{}, err
		}
		targetProfileID = strings.TrimSpace(in.TargetProfileID)
		if targetProfileID == "" {
			return HomeLayoutView{}, errBadRequest("target_profile_id is required for a profile Home layout.")
		}
		profs, err := cl.ListUserProfiles(ctx, in.TargetUserID)
		if err != nil {
			return HomeLayoutView{}, err
		}
		var matchedProf *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == targetProfileID {
				matchedProf = &profs[i]
				break
			}
		}
		if matchedProf == nil {
			return HomeLayoutView{}, errBadRequest("Target profile was not found on this member's account.")
		}
		targetUserID = in.TargetUserID
		profName := strings.TrimSpace(matchedProf.Name)
		if profName == "" {
			profName = matchedProf.ID
		}
		targetLabel = fmt.Sprintf("%s / %s", member.Username, profName)
		scopeKindLabel = "Profile"
	default:
		return HomeLayoutView{}, errBadRequest("scope_kind must be \"sub_group\", \"user\", or \"profile\".")
	}

	existingMode := store.HomeApplyModeOnce
	existingProfileScope := store.HomeProfileScopePrimary
	for _, sl := range scope.bin.ScopedHomeLayouts {
		if scopedHomeLayoutMatchesTarget(sl, scopeKind, targetGroupID, targetUserID, targetProfileID) {
			existingMode = sl.ApplyMode
			existingProfileScope = sl.ProfileScope
			break
		}
	}
	applyMode, err := validateHomeApplyMode(in.ApplyMode, existingMode)
	if err != nil {
		return HomeLayoutView{}, err
	}
	profileScope := ""
	if scopeKind != "profile" {
		profileScope, err = validateHomeProfileScope(in.ProfileScope, existingProfileScope)
		if err != nil {
			return HomeLayoutView{}, err
		}
	}

	rows := dedupeHomeRows(in.Rows)
	now := s.now().UTC()

	updatedBin, err := st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.ScopedHomeLayouts {
			sl := &p.ScopedHomeLayouts[i]
			if scopedHomeLayoutMatchesTarget(*sl, scopeKind, targetGroupID, targetUserID, targetProfileID) {
				if strings.TrimSpace(sl.ID) == "" {
					sl.ID = store.NewScopedHomeLayoutID()
				}
				sl.TargetLabel = targetLabel
				sl.ProfileScope = profileScope
				sl.Rows = rows
				sl.ApplyMode = applyMode
				sl.AutoApplyNewMember = in.AutoApplyNewMember
				sl.UpdatedAt = now
				return nil
			}
		}
		p.ScopedHomeLayouts = append(p.ScopedHomeLayouts, store.ScopedHomeLayout{
			ID:                 store.NewScopedHomeLayoutID(),
			ScopeKind:          scopeKind,
			TargetGroupID:      targetGroupID,
			TargetUserID:       targetUserID,
			TargetProfileID:    targetProfileID,
			ProfileScope:       profileScope,
			TargetLabel:        targetLabel,
			Rows:               rows,
			ApplyMode:          applyMode,
			AutoApplyNewMember: in.AutoApplyNewMember,
			AppliedUsers:       map[int]string{},
			AppliedProfiles:    map[string]string{},
			UpdatedAt:          now,
		})
		return nil
	})
	if err != nil {
		return HomeLayoutView{}, err
	}
	scope.bin = updatedBin

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.scope_save",
		Target:        targetLabel,
		Detail:        fmt.Sprintf("Saved %s Home layout (%d rows, mode=%s, auto_apply=%v)", scopeKindLabel, len(rows), applyMode, in.AutoApplyNewMember),
	})
	return s.buildHomeLayoutView(ctx, st, cl, scope), nil
}

func (s *Service) DeleteScopedHomeLayout(ctx context.Context, binID, scopeID string, viewer Viewer) (HomeLayoutView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutView{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return HomeLayoutView{}, err
	}

	var removed store.ScopedHomeLayout
	found := false
	updatedBin, err := st.UpdateBin(binID, func(p *store.Bin) error {
		kept := make([]store.ScopedHomeLayout, 0, len(p.ScopedHomeLayouts))
		for _, sl := range p.ScopedHomeLayouts {
			if sl.ID == scopeID {
				removed = sl
				found = true
				continue
			}
			kept = append(kept, sl)
		}
		if !found {
			return store.ErrScopedHomeLayoutNotFound
		}
		p.ScopedHomeLayouts = kept
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrScopedHomeLayoutNotFound) {
			return HomeLayoutView{}, errNotFound("Scoped Home layout not found.")
		}
		return HomeLayoutView{}, err
	}
	scope.bin = updatedBin

	targetLabel := strings.TrimSpace(removed.TargetLabel)
	scopeKindLabel := "Scoped"
	if removed.ScopeKind == "sub_group" {
		scopeKindLabel = "Sub-Bin"
		if g, ok := scope.groupByID[removed.TargetGroupID]; ok && strings.TrimSpace(g.Name) != "" {
			targetLabel = strings.TrimSpace(g.Name)
		}
		if targetLabel == "" {
			targetLabel = "Sub-Bin"
		}
	} else if removed.ScopeKind == "user" {
		scopeKindLabel = "Member"
		if m, ok := scope.memberByID[removed.TargetUserID]; ok && strings.TrimSpace(m.Username) != "" {
			targetLabel = strings.TrimSpace(m.Username)
		}
		if targetLabel == "" {
			targetLabel = "Member"
		}
	} else if removed.ScopeKind == "profile" {
		scopeKindLabel = "Profile"
		if targetLabel == "" {
			targetLabel = "Profile"
		}
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.scope_delete",
		Target:        targetLabel,
		Detail:        fmt.Sprintf("Removed %s Home layout override", scopeKindLabel),
	})
	return s.buildHomeLayoutView(ctx, st, cl, scope), nil
}

func (s *Service) PushScopedHomeLayout(ctx context.Context, binID, scopeID string, viewer Viewer) (HomeLayoutPushResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutPushResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutPushResult{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return HomeLayoutPushResult{}, err
	}

	var targetLayout store.ScopedHomeLayout
	found := false
	for _, sl := range scope.bin.ScopedHomeLayouts {
		if sl.ID == scopeID {
			targetLayout = sl
			found = true
			break
		}
	}
	if !found {
		return HomeLayoutPushResult{}, errNotFound("Scoped Home layout not found.")
	}

	type memberProfileTarget struct {
		member  siloclient.AdminUser
		profile siloclient.UserProfile
	}
	var targets []memberProfileTarget
	targetLabel := strings.TrimSpace(targetLayout.TargetLabel)
	scopeKindLabel := "Scoped"
	switch targetLayout.ScopeKind {
	case "profile":
		scopeKindLabel = "Profile"
		m, ok := scope.memberByID[targetLayout.TargetUserID]
		if !ok {
			return HomeLayoutPushResult{}, errNotFound("Target member is no longer in this Bin.")
		}
		profs, err := cl.ListUserProfiles(ctx, m.NumericID())
		if err != nil {
			return HomeLayoutPushResult{}, err
		}
		var matchedProf *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == targetLayout.TargetProfileID {
				matchedProf = &profs[i]
				break
			}
		}
		if matchedProf == nil {
			return HomeLayoutPushResult{}, errNotFound("Target profile is no longer on this member's account.")
		}
		targets = []memberProfileTarget{{member: m, profile: *matchedProf}}
		if targetLabel == "" {
			targetLabel = fmt.Sprintf("%s / %s", m.Username, matchedProf.Name)
		}
	case "user":
		scopeKindLabel = "Member"
		m, ok := scope.memberByID[targetLayout.TargetUserID]
		if !ok {
			return HomeLayoutPushResult{}, errNotFound("Target member is no longer in this Bin.")
		}
		if strings.TrimSpace(m.Username) != "" {
			targetLabel = strings.TrimSpace(m.Username)
		}
		if targetLabel == "" {
			targetLabel = "Member"
		}
		profs, err := cl.ListUserProfiles(ctx, m.NumericID())
		if err == nil {
			for _, prof := range profs {
				if profileMatchesScope(prof, targetLayout.ProfileScope) {
					targets = append(targets, memberProfileTarget{member: m, profile: prof})
				}
			}
		}
	case "sub_group":
		scopeKindLabel = "Sub-Bin"
		if g, ok := scope.groupByID[targetLayout.TargetGroupID]; ok && strings.TrimSpace(g.Name) != "" {
			targetLabel = strings.TrimSpace(g.Name)
		}
		if targetLabel == "" {
			targetLabel = "Sub-Bin"
		}
		for _, m := range scope.members {
			if m.NumericGroupID() != targetLayout.TargetGroupID {
				continue
			}
			profs, err := cl.ListUserProfiles(ctx, m.NumericID())
			if err != nil {
				continue
			}
			for _, prof := range profs {
				if profileMatchesScope(prof, targetLayout.ProfileScope) {
					targets = append(targets, memberProfileTarget{member: m, profile: prof})
				}
			}
		}
	default:
		return HomeLayoutPushResult{}, errBadRequest("Invalid scoped Home layout kind.")
	}

	cols := st.ListCollections(scope.bin.ID)
	colByID := make(map[string]store.SharedCollection, len(cols))
	for _, c := range cols {
		colByID[c.ID] = c
	}

	rows := dedupeHomeRows(targetLayout.Rows)
	res := HomeLayoutPushResult{}
	appliedUsers := map[int]string{}
	appliedProfiles := map[string]string{}
	appliedScopedUsers := map[string]map[int]string{}
	appliedScopedProfiles := map[string]map[string]string{}
	for _, t := range targets {
		ts, err := s.applyHomeRowsToProfile(ctx, st, cl, scope, t.member, t.profile, rows, colByID, viewer.UserID)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %v", t.member.Username, t.profile.Name, err))
			continue
		}
		res.Applied++
		uid := t.member.NumericID()
		profKey := fmt.Sprintf("%d:%s", uid, t.profile.ID)
		appliedUsers[uid] = ts
		appliedProfiles[profKey] = ts
		if appliedScopedUsers[scopeID] == nil {
			appliedScopedUsers[scopeID] = map[int]string{}
		}
		if appliedScopedProfiles[scopeID] == nil {
			appliedScopedProfiles[scopeID] = map[string]string{}
		}
		appliedScopedUsers[scopeID][uid] = ts
		appliedScopedProfiles[scopeID][profKey] = ts
	}

	if err := recordAppliedHomeLayouts(st, scope, appliedProfiles, appliedUsers, appliedScopedProfiles, appliedScopedUsers); err != nil {
		s.recordMaintenancePersistenceError("record scoped home layout applications", err)
		return res, &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Scoped Home layouts were pushed to Silo, but saving local applied-layout tracking failed: %v", err),
		}
	}

	s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.scope_push",
		Target:        targetLabel,
		Detail:        fmt.Sprintf("Pushed %s Home layout to %d profile(s), %d failed", scopeKindLabel, res.Applied, res.Failed),
	})
	return res, nil
}

type HomeLayoutPushResult struct {
	Applied int      `json:"applied"`
	Failed  int      `json:"failed"`
	Errors  []string `json:"errors,omitempty"`
}

func (s *Service) PushHomeLayout(ctx context.Context, binID string, targetUserID int, viewer Viewer) (HomeLayoutPushResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutPushResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutPushResult{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return HomeLayoutPushResult{}, err
	}
	return s.pushHomeLayoutWithScope(ctx, st, cl, scope, targetUserID, viewer.UserID, viewer.UserName)
}

// applyHomeRowsToProfile returns a completion timestamp only when all collection
// rows targeting this profile have been resolved. An empty timestamp with no
// error means available rows were applied, but the layout must remain eligible
// for retry after missing collection permissions or mirrors become available.
func (s *Service) applyHomeRowsToProfile(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	m siloclient.AdminUser,
	prof siloclient.UserProfile,
	rows []store.HomeRowConfig,
	colByID map[string]store.SharedCollection,
	actorUserID int,
) (string, error) {
	uid := m.NumericID()
	existingSections, err := cl.GetProfileSectionSettings(ctx, uid, prof.ID)
	if err != nil {
		return "", err
	}
	sectionByID := map[string]siloclient.ProfileSectionSetting{}
	sectionByType := map[string]siloclient.ProfileSectionSetting{}
	listedIDs := make([]string, 0, len(existingSections))
	for _, sec := range existingSections {
		sectionByID[sec.ID] = sec
		if !sec.IsCustom && sectionByType[sec.SectionType].ID == "" {
			sectionByType[sec.SectionType] = sec
		}
		listedIDs = append(listedIDs, sec.ID)
	}

	overrides := make([]map[string]any, 0, len(rows))
	usedSectionIDs := map[string]bool{}
	complete := true
	for idx, row := range rows {
		if row.Kind == "bin_collection" && row.BinCollectionID != "" {
			if !row.Visible {
				continue
			}
			col, ok := colByID[row.BinCollectionID]
			if !ok {
				continue
			}
			userCollectionID := ""
			isSourceProf := uid == col.SourceUserID && col.SourceCollectionID != "" &&
				((col.SourceProfileID != "" && prof.ID == col.SourceProfileID) || (col.SourceProfileID == "" && prof.IsPrimary))
			if isSourceProf {
				userCollectionID = col.SourceCollectionID
			} else if collectionTargetsProfile(col, m, prof) {
				mirrorKey := fmt.Sprintf("%d:%s", uid, prof.ID)
				mirror := col.Mirrors[mirrorKey]
				if mirror.CollectionID == "" && s.hasScope(ctx, siloclient.ScopeAdminUsersCollections) {
					if synced, err := s.syncCollectionMembersWithScope(ctx, st, cl, scope, col.ID, []siloclient.AdminUser{m}, actorUserID); err == nil {
						col = synced
						colByID[col.ID] = synced
						mirror = synced.Mirrors[mirrorKey]
					}
				}
				userCollectionID = mirror.CollectionID
				if userCollectionID == "" {
					complete = false
				}
			}
			if userCollectionID == "" {
				continue
			}
			overrideID := "bin-col-" + col.ID
			title := strings.TrimSpace(row.Title)
			if title == "" {
				title = col.Title
			}
			overrides = append(overrides, map[string]any{
				"id":                overrideID,
				"is_user_added":     true,
				"user_section_type": "collection",
				"user_title":        title,
				"user_config":       map[string]any{"user_collection_id": userCollectionID},
				"position":          idx,
				"hidden":            false,
			})
			continue
		}

		// Map system/server section either by exact section ID or section_type fallback.
		secID := row.SectionID
		if secID == "" {
			secID = row.ID
		}
		resolved, ok := sectionByID[secID]
		if !ok {
			resolved, ok = sectionByType[secID]
		}
		if !ok || usedSectionIDs[resolved.ID] {
			continue
		}
		usedSectionIDs[resolved.ID] = true
		overrides = append(overrides, map[string]any{
			"section_id": resolved.ID,
			"position":   idx,
			"hidden":     !row.Visible,
		})
	}

	if err := cl.ReplaceProfileSectionOverrides(ctx, uid, prof.ID, overrides, listedIDs, actorUserID); err != nil {
		return "", err
	}
	if !complete {
		return "", nil
	}
	return s.now().UTC().Format(time.RFC3339), nil
}

func (s *Service) pushHomeLayoutWithScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, targetUserID, actorUserID int, actorName string) (HomeLayoutPushResult, error) {
	targets := scope.members
	if targetUserID > 0 {
		m, err := scope.assertMemberInBin(targetUserID)
		if err != nil {
			return HomeLayoutPushResult{}, err
		}
		targets = []siloclient.AdminUser{m}
	}

	cols := st.ListCollections(scope.bin.ID)
	colByID := make(map[string]store.SharedCollection, len(cols))
	for _, c := range cols {
		colByID[c.ID] = c
	}

	res := HomeLayoutPushResult{}
	appliedUsers := map[int]string{}
	appliedProfiles := map[string]string{}
	appliedScopedUsers := map[string]map[int]string{}
	appliedScopedProfiles := map[string]map[string]string{}
	for _, m := range targets {
		uid := m.NumericID()
		profs, err := cl.ListUserProfiles(ctx, uid)
		if err != nil || len(profs) == 0 {
			res.Failed++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: no profile found", m.Username))
			continue
		}
		for _, prof := range profs {
			eff, matched := resolveEffectiveHomeLayoutForProfile(scope, uid, m.NumericGroupID(), prof)
			if !matched {
				continue
			}
			ts, err := s.applyHomeRowsToProfile(ctx, st, cl, scope, m, prof, eff.Rows, colByID, actorUserID)
			if err != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %v", m.Username, prof.Name, err))
				continue
			}
			res.Applied++
			profKey := fmt.Sprintf("%d:%s", uid, prof.ID)
			appliedUsers[uid] = ts
			appliedProfiles[profKey] = ts
			if eff.ScopedLayoutID != "" {
				if appliedScopedUsers[eff.ScopedLayoutID] == nil {
					appliedScopedUsers[eff.ScopedLayoutID] = map[int]string{}
				}
				if appliedScopedProfiles[eff.ScopedLayoutID] == nil {
					appliedScopedProfiles[eff.ScopedLayoutID] = map[string]string{}
				}
				appliedScopedUsers[eff.ScopedLayoutID][uid] = ts
				appliedScopedProfiles[eff.ScopedLayoutID][profKey] = ts
			}
		}
	}

	if err := recordAppliedHomeLayouts(st, scope, appliedProfiles, appliedUsers, appliedScopedProfiles, appliedScopedUsers); err != nil {
		s.recordMaintenancePersistenceError("record home layout applications", err)
		return res, &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Home layouts were pushed to Silo, but saving local applied-layout tracking failed: %v", err),
		}
	}
	if actorUserID > 0 {
		s.recordAudit(st, store.AuditEntry{
			BinID:         scope.bin.ID,
			ActorUserID:   actorUserID,
			ActorUsername: actorName,
			Action:        "home_layout.push",
			Target:        scope.bin.Name,
			Detail:        fmt.Sprintf("Applied Home layout to %d profile(s), %d failed", res.Applied, res.Failed),
		})
	}
	return res, nil
}

// --- Invitations, Invite Codes & Media Requests ---

type BinInvitesView struct {
	Invitations []siloclient.Invitation        `json:"invitations"`
	InviteCodes []siloclient.InviteCode        `json:"invite_codes"`
	Requests    []BinRequestView               `json:"requests"`
	InviteMeta  map[string]store.BinInviteMeta `json:"invite_meta,omitempty"`
}

type BinRequestView struct {
	siloclient.MediaRequest
	RequesterUsername string               `json:"requester_username"`
	Progress          *RequestProgressInfo `json:"progress,omitempty"`
	FollowerCount     int                  `json:"follower_count,omitempty"`
}

func (s *Service) GetBinInvitesAndRequests(ctx context.Context, binID string, viewer Viewer) (BinInvitesView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinInvitesView{}, err
	}
	canInvites := s.hasScope(ctx, siloclient.ScopeAdminInvitations)
	canRequests := s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate)
	if canInvites && len(scope.bin.InviteMeta) > 0 {
		unlock := s.lockBin(scope.bin.ID)
		if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
			scope.bin = freshBin
		}
		s.reconcilePendingHelperInvitesLocked(ctx, st, cl, scope)
		if freshBin, pErr := st.GetBin(scope.bin.ID); pErr == nil {
			scope.bin = freshBin
		}
		unlock()
	}
	view := BinInvitesView{
		Invitations: []siloclient.Invitation{},
		InviteCodes: []siloclient.InviteCode{},
		Requests:    []BinRequestView{},
		InviteMeta:  scope.bin.InviteMeta,
	}
	if canInvites {
		if invs, err := cl.ListInvitations(ctx); err == nil {
			for _, inv := range invs {
				if _, ok := scope.groupByID[inv.NumericGroupID()]; ok {
					view.Invitations = append(view.Invitations, inv)
				}
			}
		}
		if codes, err := cl.ListInviteCodes(ctx); err == nil {
			owned := make(map[string]bool, len(scope.bin.InviteCodeIDs))
			for _, id := range scope.bin.InviteCodeIDs {
				owned[id] = true
			}
			for _, c := range codes {
				if owned[c.ID] {
					view.InviteCodes = append(view.InviteCodes, c)
				}
			}
		}
	}
	if canRequests {
		if reqs, err := cl.ListRequests(ctx); err == nil {
			receiptByReqID := make(map[string]store.DecisionReceipt, len(scope.bin.ApprovalReceipts))
			for _, rcpt := range scope.bin.ApprovalReceipts {
				if rcpt.ItemKind == store.ReceiptItemKindMediaRequest && rcpt.ItemID != "" {
					receiptByReqID[rcpt.ItemID] = rcpt
				}
			}
			for _, r := range reqs {
				if m, ok := scope.memberByID[r.NumericUserID()]; ok {
					var rcptPtr *store.DecisionReceipt
					if rcpt, ok := receiptByReqID[r.ID]; ok {
						cp := rcpt
						rcptPtr = &cp
					}
					prog, followers := formatBinRequestProgressForManager(scope.bin, r, rcptPtr, s.currentTerms())
					view.Requests = append(view.Requests, BinRequestView{
						MediaRequest:      r,
						RequesterUsername: m.Username,
						Progress:          &prog,
						FollowerCount:     followers,
					})
				}
			}
		}
	}
	return view, nil
}

type BinInviteCreateInput struct {
	Email         string `json:"email"`
	Delivery      string `json:"delivery"` // "link" | "email"
	AccessGroupID int64  `json:"access_group_id"`
	Note          string `json:"note"`
	IntendedRole  string `json:"intended_role,omitempty"` // "" | "member" | "helper" (NEVER "manager" or "admin")
}

// binCommittedAccountSeats returns the total committed seats for a Bin across
// active members, pending invitations, and remaining uses on enabled invite codes.
// Fails closed if listing invitations or invite codes fails.
func (s *Service) binCommittedAccountSeats(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	excludeCodeID string,
) (members, pendingInvites, enabledCodeUses int, codes []siloclient.InviteCode, err error) {
	snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, excludeCodeID)
	if err != nil {
		return 0, 0, 0, nil, err
	}
	return snap.members, snap.pendingInvites, snap.enabledCodeUses, snap.allCodes, nil
}

func (s *Service) CreateBinInvite(ctx context.Context, binID string, viewer Viewer, in BinInviteCreateInput) (siloclient.InvitationDelivery, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.InvitationDelivery{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invitations"); err != nil {
		return siloclient.InvitationDelivery{}, err
	}
	defer s.invalidateReadCache()
	targetGroupID := in.AccessGroupID
	if targetGroupID <= 0 {
		targetGroupID = scope.parent.NumericID()
	}
	grp, err := scope.assertGroupInBin(targetGroupID)
	if err != nil {
		return siloclient.InvitationDelivery{}, err
	}
	intendedRole := strings.ToLower(strings.TrimSpace(in.IntendedRole))
	switch intendedRole {
	case "", "member":
	case store.ManagerRoleHelper:
		if strings.TrimSpace(in.Email) == "" {
			return siloclient.InvitationDelivery{}, errBadRequest("A specific email address is required when inviting a Bin Helper.")
		}
		if targetGroupID != scope.parent.NumericID() {
			return siloclient.InvitationDelivery{}, errBadRequest("Bin Helper invitations must target the main Bin group, not a restricted Sub-Bin.")
		}
	case store.ManagerRoleFull, "admin", "owner":
		return siloclient.InvitationDelivery{}, errForbidden("Invitations cannot grant Full Manager or Server Admin authority; only the server owner can assign managers.")
	default:
		return siloclient.InvitationDelivery{}, errBadRequest("intended_role must be member or helper.")
	}
	if scope.bin.MaxAccounts > 0 || scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
		if err != nil {
			return siloclient.InvitationDelivery{}, err
		}
		if scope.bin.MaxAccounts > 0 && snap.members+snap.pendingInvites+snap.enabledCodeUses >= scope.bin.MaxAccounts {
			return siloclient.InvitationDelivery{}, errBadRequest(fmt.Sprintf("Bin account quota reached (%d members + %d pending invites + %d invite code uses >= %d max).", snap.members, snap.pendingInvites, snap.enabledCodeUses, scope.bin.MaxAccounts))
		}
		if err := s.checkStrictSeatsForReservedSeats(scope, &snap, grp, 1); err != nil {
			return siloclient.InvitationDelivery{}, err
		}
	}
	delivery := strings.TrimSpace(in.Delivery)
	if delivery == "" {
		delivery = "link"
	}
	note := strings.TrimSpace(in.Note)
	body := map[string]any{
		"delivery":        delivery,
		"role":            "user",
		"access_group_id": strconv.FormatInt(targetGroupID, 10),
	}
	if delivery == "email" {
		if strings.TrimSpace(in.Email) == "" {
			return siloclient.InvitationDelivery{}, errBadRequest("Email address is required for email invitations.")
		}
		body["email"] = strings.TrimSpace(in.Email)
	} else if note == "" && strings.TrimSpace(in.Email) != "" {
		note = "For " + strings.TrimSpace(in.Email)
	}
	if note != "" {
		body["note"] = note
	}
	out, err := cl.CreateInvitation(ctx, body, viewer.UserID)
	if err != nil {
		return siloclient.InvitationDelivery{}, err
	}
	if out.Invitation.ID != "" && (intendedRole == store.ManagerRoleHelper || strings.TrimSpace(in.Email) != "") {
		now := s.now().UTC()
		var expPtr *time.Time
		if ts, pErr := parseRFC3339Time(out.Invitation.ExpiresAt); pErr == nil {
			u := ts.UTC()
			expPtr = &u
		}
		metaRole := intendedRole
		if metaRole == "" {
			metaRole = "member"
		}
		_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
			if p.InviteMeta == nil {
				p.InviteMeta = make(map[string]store.BinInviteMeta)
			}
			p.InviteMeta[out.Invitation.ID] = store.BinInviteMeta{
				InviteID:        out.Invitation.ID,
				BinID:           binID,
				TargetEmail:     strings.TrimSpace(in.Email),
				IntendedRole:    metaRole,
				AccessGroupID:   targetGroupID,
				CreatedByUserID: viewer.UserID,
				CreatedAt:       now,
				ExpiresAt:       expPtr,
			}
			return nil
		})
	}
	inviteTarget := strings.TrimSpace(in.Email)
	if inviteTarget == "" {
		inviteTarget = strings.TrimSpace(in.Note)
	}
	if inviteTarget == "" {
		inviteTarget = grp.Name + " link invite"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite.create",
		Target:        inviteTarget,
		Detail:        fmt.Sprintf("Group=%q (%s)", grp.Name, delivery),
	})
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventMemberJoined, "invite:"+out.Invitation.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Bin Invitation Sent: %s", inviteTarget),
		Description: fmt.Sprintf("%s created a %s invitation for %s in %s.", viewer.UserName, delivery, inviteTarget, grp.Name),
		Color:       0x3b82f6,
		Fields: []webhookField{
			{Name: "Recipient", Value: inviteTarget, Inline: true},
			{Name: "Group", Value: grp.Name, Inline: true},
			{Name: "Delivery", Value: delivery, Inline: true},
			{Name: "Invited By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: s.now().UTC(),
	})
	return out, nil
}

func (s *Service) RevokeBinInvite(ctx context.Context, binID, inviteID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invitations"); err != nil {
		return err
	}
	defer s.invalidateReadCache()
	invs, err := cl.ListInvitations(ctx)
	if err != nil {
		return err
	}
	var matched siloclient.Invitation
	found := false
	for _, inv := range invs {
		if inv.ID == inviteID {
			if _, ok := scope.groupByID[inv.NumericGroupID()]; !ok {
				return errForbidden("Invitation belongs to another Access Group outside this Bin.")
			}
			matched = inv
			found = true
			break
		}
	}
	if !found {
		return errNotFound("Invitation not found in this Bin.")
	}
	if err := cl.RevokeInvitation(ctx, inviteID, viewer.UserID); err != nil {
		return err
	}
	now := s.now().UTC()
	_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
		if meta, exists := p.InviteMeta[inviteID]; exists {
			ts := now
			meta.RevokedAt = &ts
			p.InviteMeta[inviteID] = meta
			return nil
		}
		return store.ErrNoChange
	})
	revokeTarget := strings.TrimSpace(matched.Email)
	if revokeTarget == "" {
		revokeTarget = strings.TrimSpace(matched.Note)
	}
	if revokeTarget == "" {
		if g, ok := scope.groupByID[matched.NumericGroupID()]; ok && g.Name != "" {
			revokeTarget = g.Name + " link invite"
		} else {
			revokeTarget = "Link invite"
		}
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite.revoke",
		Target:        revokeTarget,
		Detail:        "Revoked Bin invitation",
	})
	return nil
}

type BinInviteCodeCreateInput struct {
	Code          string `json:"code"`
	Label         string `json:"label"`
	Note          string `json:"note,omitempty"`
	AccessGroupID int64  `json:"access_group_id,omitempty"`
	MaxUses       int    `json:"max_uses"`
}

func (s *Service) CreateBinInviteCode(ctx context.Context, binID string, viewer Viewer, in BinInviteCodeCreateInput) (siloclient.InviteCode, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invite codes"); err != nil {
		return siloclient.InviteCode{}, err
	}
	defer s.invalidateReadCache()
	in.Code = strings.TrimSpace(in.Code)
	if in.Code == "" {
		return siloclient.InviteCode{}, errBadRequest("Invite code is required.")
	}
	if in.MaxUses <= 0 {
		in.MaxUses = 1
	}
	targetGroupID := in.AccessGroupID
	if targetGroupID == 0 {
		targetGroupID = scope.parent.NumericID()
	}
	grp, err := scope.assertGroupInBin(targetGroupID)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	if scope.bin.MaxAccounts > 0 || scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
		if err != nil {
			return siloclient.InviteCode{}, err
		}
		if scope.bin.MaxAccounts > 0 {
			remaining := scope.bin.MaxAccounts - (snap.members + snap.pendingInvites + snap.enabledCodeUses)
			if remaining <= 0 || in.MaxUses > remaining {
				return siloclient.InviteCode{}, errBadRequest(fmt.Sprintf("Invite code uses (%d) exceed remaining Bin account seats (%d).", in.MaxUses, max(remaining, 0)))
			}
		}
		if err := s.checkStrictSeatsForReservedSeats(scope, &snap, grp, in.MaxUses); err != nil {
			return siloclient.InviteCode{}, err
		}
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = scope.bin.Name
	}
	body := map[string]any{
		"code":            in.Code,
		"label":           label,
		"max_uses":        in.MaxUses,
		"access_group_id": strconv.FormatInt(grp.NumericID(), 10),
		"note":            strings.TrimSpace(in.Note),
	}
	code, err := cl.CreateInviteCode(ctx, body, viewer.UserID)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if !slices.Contains(p.InviteCodeIDs, code.ID) {
			p.InviteCodeIDs = append(p.InviteCodeIDs, code.ID)
		}
		return nil
	}); err != nil {
		return siloclient.InviteCode{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite_code.create",
		Target:        code.Code,
		Detail:        fmt.Sprintf("Group=%q, max uses=%d", grp.Name, code.MaxUses),
	})
	return code, nil
}

func (s *Service) TopUpBinInviteCode(ctx context.Context, binID, codeID string, additionalUses int, viewer Viewer) (siloclient.InviteCode, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invite codes"); err != nil {
		return siloclient.InviteCode{}, err
	}
	if !slices.Contains(scope.bin.InviteCodeIDs, codeID) {
		return siloclient.InviteCode{}, errForbidden("Invite code does not belong to this Bin.")
	}
	if additionalUses <= 0 {
		return siloclient.InviteCode{}, errBadRequest("additional_uses must be positive.")
	}
	if scope.bin.MaxAccounts > 0 || scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		snap, err := s.getBinCommittedSeatSnapshot(ctx, cl, scope, codeID)
		if err != nil {
			return siloclient.InviteCode{}, err
		}
		var current *siloclient.InviteCode
		for i := range snap.allCodes {
			if snap.allCodes[i].ID == codeID {
				current = &snap.allCodes[i]
				break
			}
		}
		if current == nil {
			return siloclient.InviteCode{}, errNotFound("Invite code not found.")
		}
		nextRemaining := max((current.MaxUses+additionalUses)-current.UseCount, 0)
		if scope.bin.MaxAccounts > 0 && snap.members+snap.pendingInvites+snap.enabledCodeUses+nextRemaining > scope.bin.MaxAccounts {
			avail := max(scope.bin.MaxAccounts-(snap.members+snap.pendingInvites+snap.enabledCodeUses), 0)
			return siloclient.InviteCode{}, errBadRequest(fmt.Sprintf("Invite code uses (%d remaining) exceed remaining Bin account seats (%d).", nextRemaining, avail))
		}
		if current.Enabled {
			targetGID := current.NumericGroupID()
			if targetGID <= 0 {
				targetGID = scope.parent.NumericID()
			}
			targetGrp, ok := scope.groupByID[targetGID]
			if !ok {
				targetGrp = scope.parent
			}
			if err := s.checkStrictSeatsForReservedSeats(scope, &snap, targetGrp, nextRemaining); err != nil {
				return siloclient.InviteCode{}, err
			}
		}
	}
	code, err := cl.TopUpInviteCode(ctx, codeID, additionalUses, viewer.UserID)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite_code.top_up",
		Target:        code.Code,
		Detail:        fmt.Sprintf("Added +%d uses (now %d/%d)", additionalUses, code.UseCount, code.MaxUses),
	})
	return code, nil
}

type BinInviteCodeUpdateInput struct {
	Label         *string `json:"label,omitempty"`
	Note          *string `json:"note,omitempty"`
	AccessGroupID *int64  `json:"access_group_id,omitempty"`
	MaxUses       *int    `json:"max_uses,omitempty"`
	Enabled       *bool   `json:"enabled,omitempty"`
}

func (s *Service) UpdateBinInviteCode(ctx context.Context, binID, codeID string, in BinInviteCodeUpdateInput, viewer Viewer) (siloclient.InviteCode, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return siloclient.InviteCode{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invite codes"); err != nil {
		return siloclient.InviteCode{}, err
	}
	defer s.invalidateReadCache()
	if !slices.Contains(scope.bin.InviteCodeIDs, codeID) {
		return siloclient.InviteCode{}, errForbidden("Invite code does not belong to this Bin.")
	}
	var codes []siloclient.InviteCode
	var seatSnap *committedSeatSnapshot
	if scope.bin.MaxAccounts > 0 || scope.bin.BudgetMode == store.BudgetModeStrictSeats {
		snap, sErr := s.getBinCommittedSeatSnapshot(ctx, cl, scope, codeID)
		if sErr != nil {
			return siloclient.InviteCode{}, sErr
		}
		seatSnap = &snap
		codes = snap.allCodes
	} else {
		codes, err = cl.ListInviteCodes(ctx)
		if err != nil {
			return siloclient.InviteCode{}, err
		}
	}
	var current siloclient.InviteCode
	found := false
	for _, c := range codes {
		if c.ID == codeID {
			current = c
			found = true
			break
		}
	}
	if !found {
		return siloclient.InviteCode{}, errNotFound("Invite code not found.")
	}

	payload := map[string]any{}
	changes := make([]string, 0, 5)
	var updatedGroupIDStr *string

	if in.Label != nil {
		lbl := strings.TrimSpace(*in.Label)
		payload["label"] = lbl
		if lbl != current.Label {
			changes = append(changes, fmt.Sprintf("label %q", lbl))
		}
	}
	if in.Note != nil {
		note := strings.TrimSpace(*in.Note)
		payload["note"] = note
		if note != current.Note {
			changes = append(changes, "note updated")
		}
	}
	if in.AccessGroupID != nil {
		if *in.AccessGroupID <= 0 {
			return siloclient.InviteCode{}, errBadRequest("access_group_id must be a positive group ID.")
		}
		grp, err := scope.assertGroupInBin(*in.AccessGroupID)
		if err != nil {
			return siloclient.InviteCode{}, err
		}
		gidStr := strconv.FormatInt(grp.NumericID(), 10)
		updatedGroupIDStr = &gidStr
		payload["access_group_id"] = gidStr
		if current.NumericGroupID() != grp.NumericID() {
			changes = append(changes, fmt.Sprintf("group %q", grp.Name))
		}
	}
	nextMax := current.MaxUses
	if in.MaxUses != nil {
		nextMax = *in.MaxUses
		if nextMax < 1 {
			return siloclient.InviteCode{}, errBadRequest("Max uses must be at least 1.")
		}
		if nextMax < current.UseCount {
			return siloclient.InviteCode{}, errBadRequest(fmt.Sprintf("Max uses cannot be lower than current uses (%d).", current.UseCount))
		}
		payload["max_uses"] = nextMax
		if nextMax != current.MaxUses {
			changes = append(changes, fmt.Sprintf("max uses %d -> %d", current.MaxUses, nextMax))
		}
	}
	nextEnabled := current.Enabled
	if in.Enabled != nil {
		nextEnabled = *in.Enabled
		payload["enabled"] = *in.Enabled
		if *in.Enabled != current.Enabled {
			if *in.Enabled {
				changes = append(changes, "enabled")
			} else {
				changes = append(changes, "disabled")
			}
		}
	}
	// Enforce MaxAccounts and Strict Seats when increasing max_uses while enabled,
	// re-enabling a code, or changing the code's target Access Group.
	targetGroupChanged := in.AccessGroupID != nil && *in.AccessGroupID != current.NumericGroupID()
	remainingUses := max(nextMax-current.UseCount, 0)
	if scope.bin.MaxAccounts > 0 && seatSnap != nil && nextEnabled && (nextMax > current.MaxUses || !current.Enabled) {
		if seatSnap.members+seatSnap.pendingInvites+seatSnap.enabledCodeUses+remainingUses > scope.bin.MaxAccounts {
			avail := max(scope.bin.MaxAccounts-(seatSnap.members+seatSnap.pendingInvites+seatSnap.enabledCodeUses), 0)
			return siloclient.InviteCode{}, errBadRequest(fmt.Sprintf("Invite code uses (%d remaining) exceed remaining Bin account seats (%d).", remainingUses, avail))
		}
	}
	if scope.bin.BudgetMode == store.BudgetModeStrictSeats && seatSnap != nil && nextEnabled && (nextMax > current.MaxUses || !current.Enabled || targetGroupChanged) {
		nextGID := current.NumericGroupID()
		if in.AccessGroupID != nil && *in.AccessGroupID > 0 {
			nextGID = *in.AccessGroupID
		}
		if nextGID <= 0 {
			nextGID = scope.parent.NumericID()
		}
		nextGrp, ok := scope.groupByID[nextGID]
		if !ok {
			nextGrp = scope.parent
		}
		if err := s.checkStrictSeatsForReservedSeats(scope, seatSnap, nextGrp, remainingUses); err != nil {
			return siloclient.InviteCode{}, err
		}
	}
	if len(payload) == 0 {
		return siloclient.InviteCode{}, errBadRequest("At least one invite code field (label, note, access_group_id, max_uses, or enabled) must be provided.")
	}

	if err := cl.UpdateInviteCode(ctx, codeID, payload, viewer.UserID); err != nil {
		return siloclient.InviteCode{}, err
	}

	updated := current
	if in.Label != nil {
		updated.Label = strings.TrimSpace(*in.Label)
	}
	if in.Note != nil {
		updated.Note = strings.TrimSpace(*in.Note)
	}
	if updatedGroupIDStr != nil {
		updated.AccessGroupID = updatedGroupIDStr
	}
	if in.MaxUses != nil {
		updated.MaxUses = *in.MaxUses
	}
	if in.Enabled != nil {
		updated.Enabled = *in.Enabled
	}
	if refreshed, err := cl.ListInviteCodes(ctx); err == nil {
		for _, c := range refreshed {
			if c.ID == codeID {
				updated = c
				break
			}
		}
	}

	detail := "Updated invite code"
	if len(changes) > 0 {
		detail = strings.Join(changes, ", ")
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite_code.update",
		Target:        current.Code,
		Detail:        detail,
	})
	return updated, nil
}

func (s *Service) DeleteBinInviteCode(ctx context.Context, binID, codeID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Invite codes"); err != nil {
		return err
	}
	defer s.invalidateReadCache()
	if !slices.Contains(scope.bin.InviteCodeIDs, codeID) {
		return errForbidden("Invite code does not belong to this Bin.")
	}

	targetCode := "Invite code"
	codeLabel := ""
	if codes, err := cl.ListInviteCodes(ctx); err == nil {
		for _, c := range codes {
			if c.ID == codeID {
				if strings.TrimSpace(c.Code) != "" {
					targetCode = c.Code
				}
				codeLabel = strings.TrimSpace(c.Label)
				break
			}
		}
	}

	if err := cl.DeleteInviteCode(ctx, codeID, viewer.UserID); err != nil {
		return err
	}

	_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
		kept := make([]string, 0, len(p.InviteCodeIDs))
		for _, id := range p.InviteCodeIDs {
			if id != codeID {
				kept = append(kept, id)
			}
		}
		p.InviteCodeIDs = kept
		return nil
	})

	detail := "Deleted invite code"
	if codeLabel != "" {
		detail = codeLabel
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "invite_code.delete",
		Target:        targetCode,
		Detail:        detail,
	})
	return nil
}

func (s *Service) ModerateBinRequest(ctx context.Context, binID, requestID, decision, reason string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	locked := true
	release := func() {
		if locked {
			locked = false
			unlock()
		}
	}
	defer release()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return errForbidden("Request moderation is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Media request moderation"); err != nil {
		return err
	}
	defer s.invalidateReadCache()
	reqs, err := cl.ListRequests(ctx)
	if err != nil {
		return err
	}
	var target *siloclient.MediaRequest
	for i := range reqs {
		if reqs[i].ID == requestID {
			target = &reqs[i]
			break
		}
	}
	if target == nil {
		return errNotFound("Media request not found.")
	}
	member, err := scope.assertMemberInBin(target.NumericUserID())
	if err != nil {
		return err
	}

	// HH-04: Simultaneous/stale decision check -> return 409 Conflict with committed DecisionReceipt!
	if existingRcpt, ok := findApprovalReceipt(scope.bin, store.ReceiptItemKindMediaRequest, requestID); ok {
		return errAlreadyDecidedConflict(existingRcpt)
	}
	if !isPendingMediaRequest(*target) {
		synthDecision := mediaRequestInboxStatus(*target, nil)
		effRes := "Already decided"
		if synthDecision == store.ReceiptDecisionApproved {
			effRes = "Approved"
		} else if synthDecision == store.ReceiptDecisionPreapproved {
			effRes = "Pre-approved for server admin review"
		} else if synthDecision == store.ReceiptDecisionDeclined {
			effRes = "Declined"
		}
		return errAlreadyDecidedConflict(store.DecisionReceipt{
			ID:                "rcpt_" + requestID,
			ItemKind:          store.ReceiptItemKindMediaRequest,
			ItemID:            requestID,
			Subject:           strings.TrimSpace(target.Title),
			TargetUserID:      member.NumericID(),
			TargetUsername:    member.Username,
			TargetProfileID:   strings.TrimSpace(target.RequestedByProfileID),
			Decision:          synthDecision,
			DecidedByUsername: "Bin Manager",
			DecidedAt:         s.now().UTC(),
			ReplyNote:         strings.TrimSpace(target.OutcomeReason),
			EffectiveResult:   effRes,
			StillEffective:    synthDecision != store.ReceiptDecisionDeclined,
		})
	}

	cleanReason := strings.TrimSpace(reason)
	var receiptDecision, effectiveResult string
	switch decision {
	case "approve":
		if err := cl.ApproveRequest(ctx, requestID, viewer.UserID); err != nil {
			return err
		}
		if scope.bin.EffectiveRequestModerationMode() == store.RequestModerationModeTwoStage && !viewer.Admin {
			receiptDecision = store.ReceiptDecisionPreapproved
			effectiveResult = "Pre-approved for server admin review"
		} else {
			receiptDecision = store.ReceiptDecisionApproved
			effectiveResult = "Approved"
		}
	case "decline":
		if err := cl.DeclineRequest(ctx, requestID, cleanReason, viewer.UserID); err != nil {
			return err
		}
		receiptDecision = store.ReceiptDecisionDeclined
		effectiveResult = "Declined"
		if cleanReason != "" {
			effectiveResult = "Declined: " + cleanReason
		}
	default:
		return errBadRequest("Decision must be approve or decline.")
	}

	now := s.now().UTC()
	receipt := store.DecisionReceipt{
		ID:                store.NewDecisionReceiptID(),
		OperationID:       store.NewOperationID(),
		ItemKind:          store.ReceiptItemKindMediaRequest,
		ItemID:            requestID,
		Subject:           strings.TrimSpace(target.Title),
		TargetUserID:      member.NumericID(),
		TargetUsername:    member.Username,
		TargetProfileID:   strings.TrimSpace(target.RequestedByProfileID),
		Decision:          receiptDecision,
		DecidedByUserID:   viewer.UserID,
		DecidedByUsername: viewer.UserName,
		DecidedAt:         now,
		ReplyNote:         cleanReason,
		EffectiveResult:   effectiveResult,
		StillEffective:    receiptDecision != store.ReceiptDecisionDeclined,
	}
	updatedBin, _ := st.UpdateBin(binID, func(p *store.Bin) error {
		store.AppendApprovalReceipt(p, receipt)
		if p.SetupChecklist.FirstApprovalTestedAt == nil {
			ts := now
			p.SetupChecklist.FirstApprovalTestedAt = &ts
			p.SetupChecklist.UpdatedAt = now
		}
		return nil
	})
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   receipt.OperationID,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "request." + decision,
		Target:        target.Title,
		Detail:        fmt.Sprintf("Requester=%s result=%s reason=%q", member.Username, receiptDecision, cleanReason),
	})

	binSnapshot := scope.bin
	if updatedBin.ID != "" {
		binSnapshot = updatedBin
	}
	release()

	// Post-commit best-effort in-app notification for the requesting member.
	s.enqueueBinNotificationsPostCommit(binSnapshot.ID, []store.InAppNotification{
		buildOutcomeNotificationForReceipt(binSnapshot, receipt, now, s.currentTerms()),
	})
	return nil
}

// --- Bin Member Hub ---

type NewArrivalItem struct {
	ContentID     string `json:"content_id"`
	Title         string `json:"title"`
	DisplayTitle  string `json:"display_title"`
	SeriesTitle   string `json:"series_title,omitempty"`
	SeasonNumber  *int   `json:"season_number,omitempty"`
	EpisodeNumber *int   `json:"episode_number,omitempty"`
	Type          string `json:"type"`
	Year          int    `json:"year,omitempty"`
	ContentRating string `json:"content_rating,omitempty"`
	PosterURL     string `json:"poster_url,omitempty"`
	AddedAt       string `json:"added_at"`
}

func formatArrivalDisplayTitle(it siloclient.CatalogItem) string {
	title := strings.TrimSpace(it.Title)
	series := strings.TrimSpace(it.SeriesTitle)
	if strings.EqualFold(strings.TrimSpace(it.Type), "episode") || series != "" {
		var epCode string
		if it.SeasonNumber != nil && it.EpisodeNumber != nil && *it.SeasonNumber >= 0 && *it.EpisodeNumber > 0 {
			epCode = fmt.Sprintf("S%dE%d", *it.SeasonNumber, *it.EpisodeNumber)
		} else if it.EpisodeNumber != nil && *it.EpisodeNumber > 0 {
			epCode = fmt.Sprintf("E%d", *it.EpisodeNumber)
		}
		switch {
		case series != "" && epCode != "" && title != "":
			return fmt.Sprintf("%s — %s %s", series, epCode, title)
		case series != "" && epCode != "":
			return fmt.Sprintf("%s — %s", series, epCode)
		case series != "" && title != "":
			return fmt.Sprintf("%s — %s", series, title)
		case epCode != "" && title != "":
			return fmt.Sprintf("%s %s", epCode, title)
		case series != "":
			return series
		}
	}
	return title
}

func fetchNewInBinThisWeek(
	ctx context.Context,
	cl *siloclient.Client,
	userID int,
	profileID string,
	now time.Time,
	limit int,
) []NewArrivalItem {
	if cl == nil || userID <= 0 || strings.TrimSpace(profileID) == "" {
		return []NewArrivalItem{}
	}
	if limit <= 0 {
		limit = 16
	}
	cutoff := now.UTC().Add(-7 * 24 * time.Hour)

	type datedArrival struct {
		item    NewArrivalItem
		addedAt time.Time
	}
	byID := make(map[string]datedArrival)
	ingest := func(items []siloclient.CatalogItem) {
		for _, it := range items {
			cid := strings.TrimSpace(it.ContentID)
			if cid == "" || it.AddedAt == nil {
				continue
			}
			parsed, err := parseRFC3339Time(*it.AddedAt)
			if err != nil {
				continue
			}
			u := parsed.UTC()
			if u.Before(cutoff) {
				continue
			}
			if prev, exists := byID[cid]; exists && !u.After(prev.addedAt) {
				continue
			}
			var sNum, eNum *int
			if it.SeasonNumber != nil {
				v := *it.SeasonNumber
				sNum = &v
			}
			if it.EpisodeNumber != nil {
				v := *it.EpisodeNumber
				eNum = &v
			}
			title := strings.TrimSpace(it.Title)
			display := formatArrivalDisplayTitle(it)
			if display == "" {
				display = title
			}
			byID[cid] = datedArrival{
				addedAt: u,
				item: NewArrivalItem{
					ContentID:     cid,
					Title:         title,
					DisplayTitle:  display,
					SeriesTitle:   strings.TrimSpace(it.SeriesTitle),
					SeasonNumber:  sNum,
					EpisodeNumber: eNum,
					Type:          strings.TrimSpace(it.Type),
					Year:          it.Year,
					ContentRating: strings.TrimSpace(it.ContentRating),
					PosterURL:     strings.TrimSpace(it.PosterURL),
					AddedAt:       u.Format(time.RFC3339),
				},
			}
		}
	}

	if recent, err := cl.ListProfileRecentlyAdded(ctx, userID, profileID, "", 20); err == nil {
		ingest(recent)
	}
	if episodes, err := cl.ListProfileRecentlyAdded(ctx, userID, profileID, "episode", 20); err == nil {
		ingest(episodes)
	}

	if len(byID) == 0 {
		return []NewArrivalItem{}
	}
	all := make([]datedArrival, 0, len(byID))
	for _, da := range byID {
		all = append(all, da)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].addedAt.Equal(all[j].addedAt) {
			return all[i].addedAt.After(all[j].addedAt)
		}
		di := strings.ToLower(all[i].item.DisplayTitle)
		dj := strings.ToLower(all[j].item.DisplayTitle)
		if di != dj {
			return di < dj
		}
		return all[i].item.ContentID < all[j].item.ContentID
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]NewArrivalItem, 0, len(all))
	for _, da := range all {
		out = append(out, da.item)
	}
	return out
}

type MemberHubView struct {
	Bin                 BinSummary              `json:"bin"`
	ManagerNames        []string                `json:"manager_names"`
	HelperNames         []string                `json:"helper_names,omitempty"`
	Member              siloclient.AdminUser    `json:"member"`
	SubGroupName        string                  `json:"sub_group_name"`
	PoolActiveStreams   int                     `json:"pool_active_streams"`
	PoolMaxStreams      int                     `json:"pool_max_streams"`
	PoolActiveTranscode int                     `json:"pool_active_transcodes"`
	PoolMaxTranscodes   int                     `json:"pool_max_transcodes"`
	Collections         []MemberHubCollection   `json:"collections"`
	NewThisWeek         []NewArrivalItem        `json:"new_this_week"`
	HomeLayoutAvailable bool                    `json:"home_layout_available"`
	HomeLayoutAppliedAt string                  `json:"home_layout_applied_at,omitempty"`
	HomeLayoutSource    string                  `json:"home_layout_source,omitempty"`
	HomeLayoutApplyMode string                  `json:"home_layout_apply_mode,omitempty"`
	TimeStatuses        []MemberTimeStatus      `json:"time_statuses"`
	EffectivePolicy     *EffectivePolicyStatus  `json:"effective_policy,omitempty"`
	TimeBank            *MemberHubTimeBankView  `json:"time_bank,omitempty"`
	MyAsks              []store.MemberAsk       `json:"my_asks"`
	LatestReceipt       *store.DecisionReceipt  `json:"latest_receipt,omitempty"`
	MyReceipts          []store.DecisionReceipt `json:"my_receipts,omitempty"`
	ActivePasses        []TimedPassView         `json:"active_passes"`
	TranscodeTip        *TranscodeCoachTip      `json:"transcode_tip,omitempty"`
	Rewind              *MemberRewind           `json:"rewind,omitempty"`
	Onboarding          *MemberOnboardingView   `json:"onboarding,omitempty"`
}

type MemberHubCollection struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	SyncedItems int    `json:"synced_items"`
	TotalItems  int    `json:"total_items"`
}

// resolveMemberHubActingProfile resolves the viewer's verified acting profile
// consistently for Member Hub display and self-service actions (Time Bank, asks).
func resolveMemberHubActingProfile(ctx context.Context, cl *siloclient.Client, viewer Viewer) (actingProf siloclient.UserProfile, isPrimaryProfile bool, scopedProfileID string) {
	rawProfileID := strings.TrimSpace(viewer.ProfileID)
	foundProf := false
	if profs, pErr := cl.ListUserProfiles(ctx, viewer.UserID); pErr == nil && len(profs) > 0 {
		if rawProfileID != "" {
			for _, p := range profs {
				if p.ID == rawProfileID {
					actingProf = p
					foundProf = true
					break
				}
			}
		}
		if !foundProf {
			if viewer.ProfilePrimary || rawProfileID == "" {
				actingProf = primaryProfile(profs)
			} else {
				actingProf = siloclient.UserProfile{
					ID:        rawProfileID,
					Name:      strings.TrimSpace(viewer.ProfileName),
					IsPrimary: false,
				}
			}
		}
	} else {
		actingProf = siloclient.UserProfile{
			ID:        rawProfileID,
			Name:      strings.TrimSpace(viewer.ProfileName),
			IsPrimary: viewer.ProfilePrimary || rawProfileID == "",
		}
	}
	isSecondaryProfile := rawProfileID != "" && (!viewer.ProfilePrimary || (foundProf && !actingProf.IsPrimary))
	isPrimaryProfile = !isSecondaryProfile
	if isSecondaryProfile {
		scopedProfileID = strings.TrimSpace(actingProf.ID)
		if scopedProfileID == "" {
			scopedProfileID = rawProfileID
		}
	}
	return actingProf, isPrimaryProfile, scopedProfileID
}

func (s *Service) resolveMemberHubActingProfile(ctx context.Context, cl *siloclient.Client, viewer Viewer) (actingProf siloclient.UserProfile, isPrimaryProfile bool, scopedProfileID string) {
	if !s.hasScope(ctx, siloclient.ScopeAdminUsersProfiles) {
		rawProfileID := strings.TrimSpace(viewer.ProfileID)
		isPrimary := viewer.ProfilePrimary || rawProfileID == ""
		actingProf = siloclient.UserProfile{
			ID:        rawProfileID,
			Name:      strings.TrimSpace(viewer.ProfileName),
			IsPrimary: isPrimary,
		}
		if !isPrimary {
			scopedProfileID = rawProfileID
		}
		return actingProf, isPrimary, scopedProfileID
	}
	return resolveMemberHubActingProfile(ctx, cl, viewer)
}

func (s *Service) GetMemberHub(ctx context.Context, viewer Viewer) (MemberHubView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberHubView{}, err
	}
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return MemberHubView{}, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return MemberHubView{}, err
	}

	var me siloclient.AdminUser
	foundMe := false
	allUsersByID := make(map[int]string, len(users))
	for _, u := range users {
		uid := u.NumericID()
		allUsersByID[uid] = u.Username
		if uid == viewer.UserID {
			me = u
			foundMe = true
		}
	}
	if !foundMe {
		me, _, err = cl.GetUser(ctx, viewer.UserID)
		if err != nil {
			return MemberHubView{}, err
		}
	}

	// Always derive group & parent group from Silo (never trust client headers).
	gid := me.NumericGroupID()
	var parentID int64
	if gid > 0 {
		for _, g := range groups {
			if g.NumericID() == gid {
				parentID = g.NumericParentID()
				break
			}
		}
	}
	bin, ok := st.FindBinByGroup(gid, parentID)
	if !ok {
		return MemberHubView{}, errNotFound("Your account is not assigned to a Bin.")
	}
	scope, err := buildBinScopeFromSnapshot(bin, groups, users)
	if err != nil {
		return MemberHubView{}, err
	}

	// Aggregate anonymous pool counts only (never expose other members' viewing titles!).
	var sessions []siloclient.PlaybackSession
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, _, sessErr = s.listSessionsByScope(ctx, cl)
	} else {
		sessErr = errors.New("sessions summary scope not granted")
	}
	activeStreams, activeTranscodes := 0, 0
	for _, sess := range sessions {
		if scope.memberIDSet[sess.NumericUserID()] {
			activeStreams++
			if sess.IsTranscoding() {
				activeTranscodes++
			}
		}
	}

	managerNames := make([]string, 0, len(bin.ManagerUserIDs))
	helperNames := make([]string, 0, len(bin.ManagerUserIDs))
	for _, mid := range bin.ManagerUserIDs {
		name := ""
		if n, ok := allUsersByID[mid]; ok {
			name = n
		} else if m, ok := scope.memberByID[mid]; ok {
			name = m.Username
		}
		if strings.TrimSpace(name) == "" {
			continue
		}
		if bin.IsHelper(mid) {
			helperNames = append(helperNames, name)
		} else {
			managerNames = append(managerNames, name)
		}
	}

	// Resolve the acting profile authoritatively from Silo (shared with Time Bank redemption).
	actingProf, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)

	canCollections := s.hasScope(ctx, siloclient.ScopeAdminUsersCollections)
	cols := make([]MemberHubCollection, 0)
	if canCollections {
		for _, col := range st.ListCollections(bin.ID) {
			isSourceProf := col.SourceCollectionID != "" && col.SourceUserID == viewer.UserID &&
				((col.SourceProfileID != "" && actingProf.ID == col.SourceProfileID) || (col.SourceProfileID == "" && actingProf.IsPrimary))
			if !isSourceProf && !collectionTargetsProfile(col, me, actingProf) {
				continue
			}
			synced := 0
			if isSourceProf {
				synced = len(col.ItemIDs)
			} else {
				if actingProf.ID != "" {
					if ms, ok := col.Mirrors[fmt.Sprintf("%d:%s", viewer.UserID, actingProf.ID)]; ok {
						synced = ms.SyncedItems
					}
				} else {
					for _, ms := range col.Mirrors {
						if ms.UserID == viewer.UserID {
							synced = ms.SyncedItems
							break
						}
					}
				}
			}
			cols = append(cols, MemberHubCollection{
				ID:          col.ID,
				Title:       col.Title,
				Description: col.Description,
				SyncedItems: synced,
				TotalItems:  len(col.ItemIDs),
			})
		}
	}

	grp := scope.groupByID[gid]
	actingViewer := viewer
	if strings.TrimSpace(actingProf.ID) != "" {
		actingViewer.ProfileID = strings.TrimSpace(actingProf.ID)
	}
	timeStatuses, appliedRuleEvals := s.buildMemberTimeStatuses(ctx, st, cl, scope, actingViewer, gid, sessions, sessErr == nil)

	now := s.now().UTC()
	var subGroupPtr *siloclient.AccessGroup
	if gid > 0 && gid != scope.parent.NumericID() {
		cp := grp
		subGroupPtr = &cp
	}
	subGroupActiveStreams := 0
	memberActiveStreams := 0
	personActiveSessions := 0
	if sessErr == nil {
		for _, sess := range sessions {
			suid := sess.NumericUserID()
			sm, ok := scope.memberByID[suid]
			if !ok {
				continue
			}
			if subGroupPtr != nil && sm.NumericGroupID() == subGroupPtr.NumericID() {
				subGroupActiveStreams++
			}
			if suid == me.NumericID() {
				memberActiveStreams++
				if actingViewer.ProfileID == "" || strings.TrimSpace(sess.ProfileID) == actingViewer.ProfileID {
					personActiveSessions++
				}
			}
		}
	}
	policyFreshness := PolicyFreshnessLive
	if sessErr != nil {
		policyFreshness = PolicyFreshnessDegraded
	}
	terms := s.currentTerms()
	effPolicy := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin:                   bin,
		ParentGroup:           scope.parent,
		SubGroup:              subGroupPtr,
		Member:                me,
		ProfileID:             actingViewer.ProfileID,
		ApplicableRules:       appliedRuleEvals,
		FallbackTimezone:      householdDefaultTimezone(st.ListTimeRules(bin.ID)),
		PoolActiveStreams:     activeStreams,
		SubGroupActiveStreams: subGroupActiveStreams,
		MemberActiveStreams:   memberActiveStreams,
		PersonActiveSessions:  personActiveSessions,
		SessionsAvailable:     sessErr == nil,
		Freshness:             policyFreshness,
		Now:                   now,
		Terms:                 &terms,
	})
	activePasses := make([]TimedPassView, 0)
	for _, tp := range st.ListTimedPasses(bin.ID) {
		if tp.Detached || tp.UserID != viewer.UserID || !store.IsLiveTimedPassStatus(tp.Status) || !now.Before(tp.ExpiresAt) {
			continue
		}
		if !isPrimaryProfile {
			tpProfID := strings.TrimSpace(tp.ProfileID)
			if tp.Kind == "title_unlock" || tpProfID != "" {
				if scopedProfileID == "" || tpProfID != scopedProfileID {
					continue
				}
			}
		}
		activePasses = append(activePasses, toTimedPassView(tp, now))
	}
	sort.Slice(activePasses, func(i, j int) bool {
		return activePasses[i].ExpiresAt.Before(activePasses[j].ExpiresAt)
	})

	// Single 30d playback history fetch shared between 7d transcode coach tip & 30d rewind,
	// scoped strictly to the acting profile when on a secondary profile.
	var history30d []siloclient.PlaybackHistoryEntry
	var histErr error
	var memberSessions []siloclient.PlaybackSession
	memberSessionsOK := sessErr == nil
	if !s.hasScope(ctx, siloclient.ScopeAdminMonitorRead) {
		histErr = errors.New("monitor read scope not granted")
	} else if isPrimaryProfile {
		history30d, histErr = cl.ListPlaybackHistory(ctx, viewer.UserID, "", now.Add(-30*24*time.Hour))
		memberSessions = sessions
	} else if scopedProfileID != "" {
		history30d, histErr = cl.ListPlaybackHistory(ctx, viewer.UserID, scopedProfileID, now.Add(-30*24*time.Hour))
		if memberSessionsOK {
			memberSessions = make([]siloclient.PlaybackSession, 0)
			for _, sess := range sessions {
				if sess.NumericUserID() == viewer.UserID && strings.TrimSpace(sess.ProfileID) == scopedProfileID {
					memberSessions = append(memberSessions, sess)
				}
			}
		}
	} else {
		histErr = errors.New("secondary profile ID unavailable")
		memberSessionsOK = false
	}

	transcodeTip := s.buildMemberTranscodeTipFromHistory(scope, viewer.UserID, scopedProfileID, history30d, histErr == nil, memberSessions, memberSessionsOK, now)
	memberRewind := s.buildMemberRewindFromHistory(viewer.UserID, scopedProfileID, history30d, histErr == nil, memberSessions, memberSessionsOK, now)
	memberOnboarding := buildMemberOnboardingView(bin, viewer.UserID, gid, grp.Name)
	var newThisWeek []NewArrivalItem
	if s.hasScope(ctx, siloclient.ScopeAdminUsersCatalogRead) {
		newThisWeek = fetchNewInBinThisWeek(ctx, cl, viewer.UserID, actingProf.ID, now, 16)
	}
	timeBank := s.buildMemberHubTimeBank(st, bin, me, gid, strings.TrimSpace(actingProf.ID), isPrimaryProfile)
	myAsks := listMemberAsksForViewer(bin, viewer.UserID, isPrimaryProfile, scopedProfileID)
	myReceipts := listMemberReceiptsForViewer(bin, viewer.UserID, isPrimaryProfile, scopedProfileID)
	var latestReceipt *store.DecisionReceipt
	if len(myReceipts) > 0 {
		cp := myReceipts[0]
		latestReceipt = &cp
	}
	canHomeSections := s.hasScope(ctx, siloclient.ScopeAdminUsersSections)
	effHome, hasHome := resolveEffectiveHomeLayoutForProfile(scope, viewer.UserID, gid, actingProf)
	homeLayoutSource := ""
	homeLayoutApplyMode := ""
	homeLayoutAppliedAt := ""
	if canHomeSections && bin.AllowHomeLayout && hasHome {
		homeLayoutSource = effHome.SourceLabel
		homeLayoutApplyMode = effHome.ApplyMode
		homeLayoutAppliedAt = effHome.AppliedAt
	}

	return MemberHubView{
		Bin: BinSummary{
			ID:                     bin.ID,
			Name:                   bin.Name,
			Description:            bin.Description,
			AccessGroupID:          bin.AccessGroupID,
			AccessGroupName:        scope.parent.Name,
			GroupMaxStreams:        scope.parent.GroupMaxStreams,
			GroupMaxTranscodes:     scope.parent.GroupMaxTranscodes,
			StreamPriority:         scope.parent.StreamPriority,
			GroupEvictionPolicy:    scope.parent.GroupEvictionPolicy,
			GroupEvictPausedFirst:  scope.parent.GroupEvictPausedFirst,
			AllowInsights:          bin.AllowInsights,
			DormantAutoDisableDays: bin.DormantAutoDisableDays,
		},
		ManagerNames:        managerNames,
		HelperNames:         helperNames,
		Member:              me,
		SubGroupName:        grp.Name,
		PoolActiveStreams:   activeStreams,
		PoolMaxStreams:      scope.parent.GroupMaxStreams,
		PoolActiveTranscode: activeTranscodes,
		PoolMaxTranscodes:   scope.parent.GroupMaxTranscodes,
		Collections:         cols,
		NewThisWeek:         newThisWeek,
		HomeLayoutAvailable: canHomeSections && bin.AllowHomeLayout && hasHome && len(effHome.Rows) > 0,
		HomeLayoutAppliedAt: homeLayoutAppliedAt,
		HomeLayoutSource:    homeLayoutSource,
		HomeLayoutApplyMode: homeLayoutApplyMode,
		TimeStatuses:        timeStatuses,
		EffectivePolicy:     &effPolicy,
		TimeBank:            timeBank,
		MyAsks:              myAsks,
		LatestReceipt:       latestReceipt,
		MyReceipts:          myReceipts,
		ActivePasses:        activePasses,
		TranscodeTip:        transcodeTip,
		Rewind:              memberRewind,
		Onboarding:          &memberOnboarding,
	}, nil
}

func (s *Service) ApplyMemberHomeLayout(ctx context.Context, viewer Viewer) (HomeLayoutPushResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return HomeLayoutPushResult{}, err
	}
	me, _, err := cl.GetUser(ctx, viewer.UserID)
	if err != nil {
		return HomeLayoutPushResult{}, err
	}
	gid := me.NumericGroupID()
	var parentID int64
	if gid > 0 {
		if g, _, err := cl.GetAccessGroup(ctx, gid); err == nil {
			parentID = g.NumericParentID()
		}
	}
	bin, ok := st.FindBinByGroup(gid, parentID)
	if !ok {
		return HomeLayoutPushResult{}, errNotFound("Your account is not assigned to a Bin.")
	}
	if !bin.AllowHomeLayout {
		return HomeLayoutPushResult{}, errForbidden("Default Home layout is not enabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout application"); err != nil {
		return HomeLayoutPushResult{}, err
	}
	unlock := s.lockBin(bin.ID)
	defer unlock()
	freshBin, bErr := st.GetBin(bin.ID)
	if errors.Is(bErr, store.ErrBinNotFound) {
		return HomeLayoutPushResult{}, errNotFound("Bin not found.")
	}
	if bErr != nil {
		return HomeLayoutPushResult{}, bErr
	}
	if !freshBin.AllowHomeLayout {
		return HomeLayoutPushResult{}, errForbidden("Default Home layout is not enabled for this Bin.")
	}
	scope, err := loadBinScope(ctx, cl, freshBin)
	if err != nil {
		return HomeLayoutPushResult{}, err
	}

	profs, err := cl.ListUserProfiles(ctx, viewer.UserID)
	if err != nil || len(profs) == 0 {
		return HomeLayoutPushResult{}, errNotFound("No profile found for your account.")
	}

	var actingProf siloclient.UserProfile
	matchedProfile := false
	if pid := strings.TrimSpace(viewer.ProfileID); pid != "" {
		for _, p := range profs {
			if p.ID == pid {
				actingProf = p
				matchedProfile = true
				break
			}
		}
	}
	if !matchedProfile {
		if !viewer.ProfilePrimary {
			return HomeLayoutPushResult{}, errForbidden("Switch to your primary profile to apply the Bin Home layout.")
		}
		actingProf = primaryProfile(profs)
	}
	// Never permit a non-primary profile session to mutate the primary profile!
	if actingProf.IsPrimary && !viewer.ProfilePrimary {
		return HomeLayoutPushResult{}, errForbidden("Switch to your primary profile to apply the Bin Home layout.")
	}

	eff, matched := resolveEffectiveHomeLayoutForProfile(scope, viewer.UserID, gid, actingProf)
	if !matched || len(eff.Rows) == 0 {
		if !viewer.ProfilePrimary {
			return HomeLayoutPushResult{}, errForbidden("Switch to your primary profile to apply the Bin Home layout.")
		}
		return HomeLayoutPushResult{}, errBadRequest("No Bin Home layout applies to this profile.")
	}

	cols := st.ListCollections(scope.bin.ID)
	colByID := make(map[string]store.SharedCollection, len(cols))
	for _, c := range cols {
		colByID[c.ID] = c
	}

	ts, err := s.applyHomeRowsToProfile(ctx, st, cl, scope, me, actingProf, eff.Rows, colByID, viewer.UserID)
	if err != nil {
		return HomeLayoutPushResult{Failed: 1, Errors: []string{err.Error()}}, err
	}

	profKey := fmt.Sprintf("%d:%s", viewer.UserID, actingProf.ID)
	appliedProfiles := map[string]string{profKey: ts}
	appliedUsers := map[int]string{viewer.UserID: ts}
	appliedScopedProfiles := map[string]map[string]string{}
	appliedScopedUsers := map[string]map[int]string{}
	if eff.ScopedLayoutID != "" {
		appliedScopedProfiles[eff.ScopedLayoutID] = map[string]string{profKey: ts}
		appliedScopedUsers[eff.ScopedLayoutID] = map[int]string{viewer.UserID: ts}
	}
	if err := recordAppliedHomeLayouts(st, scope, appliedProfiles, appliedUsers, appliedScopedProfiles, appliedScopedUsers); err != nil {
		s.recordMaintenancePersistenceError("record member applied home layout", err)
		return HomeLayoutPushResult{Applied: 1, Errors: []string{err.Error()}}, &Error{
			Status:  http.StatusInternalServerError,
			Message: fmt.Sprintf("Home layout was applied in Silo, but saving local applied-layout tracking failed: %v", err),
		}
	}

	s.recordAudit(st, store.AuditEntry{
		BinID:         scope.bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.push",
		Target:        fmt.Sprintf("%s / %s", me.Username, actingProf.Name),
		Detail:        fmt.Sprintf("Member applied %s Home layout to profile %s", eff.SourceLabel, actingProf.Name),
	})
	return HomeLayoutPushResult{Applied: 1}, nil
}

// --- Scheduled Reconciliation Task ---

type ReconcileSummary struct {
	BinsProcessed                 int      `json:"bins_processed"`
	CollectionsSynced             int      `json:"collections_synced"`
	HomeLayoutsApplied            int      `json:"home_layouts_applied"`
	HomeSchedulesSynced           int      `json:"home_schedules_synced"`
	MirrorCleanupsDone            int      `json:"mirror_cleanups_done"`
	RequestsAutoApproved          int      `json:"requests_auto_approved"`
	RequestsAutoDeclined          int      `json:"requests_auto_declined"`
	TimeWarningsSent              int      `json:"time_warnings_sent"`
	TimeSessionsStopped           int      `json:"time_sessions_stopped"`
	LifecycleExpiredSwept         int      `json:"lifecycle_expired_swept"`
	LifecycleDormantSwept         int      `json:"lifecycle_dormant_swept"`
	TimedPassesReverted           int      `json:"timed_passes_reverted"`
	RequestReadyNotificationsSent int      `json:"request_ready_notifications_sent"`
	SkippedBins                   []string `json:"skipped_bins,omitempty"`
	DeadlineExceeded              bool     `json:"deadline_exceeded,omitempty"`
}

func (s *Service) ReconcileAll(ctx context.Context) (ReconcileSummary, error) {
	st, cl, err := s.deps()
	if err != nil {
		return ReconcileSummary{}, err
	}
	// F22: Independent single-flight guard so bulk reconciliation NEVER causes
	// the safety-critical watchdog (timed-pass expiry & time-control enforcement) to skip.
	if !s.reconcileRunning.CompareAndSwap(false, true) {
		return ReconcileSummary{}, nil
	}
	defer s.reconcileRunning.Store(false)

	canSessions := s.hasSessionsSummaryScope(ctx)
	canSessionsControl := s.hasScope(ctx, siloclient.ScopeAdminSessionsControl)
	canCollections := s.hasScope(ctx, siloclient.ScopeAdminUsersCollections)
	canHomeSections := s.hasScope(ctx, siloclient.ScopeAdminUsersSections)
	canRequests := s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate)
	canMonitor := s.hasScope(ctx, siloclient.ScopeAdminMonitorRead)
	canInvites := s.hasScope(ctx, siloclient.ScopeAdminInvitations)

	snap, snapErr := s.fetchSiloSnapshot(ctx, cl, canSessions, canRequests)
	if snapErr != nil {
		snap = nil
	}

	var snapSessions []siloclient.PlaybackSession
	snapSessionsOK := false
	if canSessions {
		if snap != nil && snap.sessionsOK {
			snapSessions = snap.sessions
			snapSessionsOK = true
		} else if ls, _, lsErr := s.listSessionsByScope(ctx, cl); lsErr == nil {
			snapSessions = ls
			snapSessionsOK = true
		}
	}

	out := ReconcileSummary{}

	// F22: Run safety-critical expiry & enforcement BEFORE bulk collection/home sync.
	out.TimedPassesReverted = s.sweepExpiredTimedPassesWithSnapshot(ctx, st, cl, snap)
	if canSessions && canSessionsControl {
		if enforceRes, err := s.enforceTimeControlsWithSnapshot(ctx, st, cl, snap); err == nil {
			out.TimeWarningsSent = enforceRes.WarningsSent
			out.TimeSessionsStopped = enforceRes.SessionsStopped
		}
	}

	if canHomeSections {
		out.HomeSchedulesSynced = s.syncScheduledHomeLayoutsWithSnapshot(ctx, st, cl, snap)
	}
	if canCollections {
		out.MirrorCleanupsDone = s.sweepPendingMirrorCleanupsWithSnapshot(ctx, st, cl)
	}

	// F23: Shared per-tick history cache across all Bins for initial device baselines.
	tickHistoryCache := newReconcileCache()
	bins := st.ListBins()
	for _, bin := range bins {
		if ctx.Err() != nil {
			out.DeadlineExceeded = true
			out.SkippedBins = append(out.SkippedBins, bin.ID)
			continue
		}

		// F21: Test hook right between ListBins() and acquiring the Bin lock.
		s.invokeBeforeBackgroundBinLockHook("reconcile", bin.ID)

		// Serialize per-Bin bulk reconciliation independently of binLocks so
		// slow collection/home HTTP I/O does NOT hold binLocks and block
		// safety-critical expiry or quota enforcement on the same Bin (F22).
		unlockBulk := s.lockBinBulk(bin.ID)

		// F21: Acquire Bin lock to verify existence and reload FRESH Bin state!
		unlockBin := s.lockBin(bin.ID)
		freshBin, bErr := st.GetBin(bin.ID)
		if bErr != nil {
			unlockBin()
			unlockBulk()
			continue
		}
		var scope *binScope
		if snap != nil {
			scope, err = buildBinScopeFromSnapshot(freshBin, snap.groups, snap.users)
		} else {
			scope, err = loadBinScope(ctx, cl, freshBin)
		}
		if err != nil {
			unlockBin()
			unlockBulk()
			continue
		}

		// Run fast local/device/bank work and snapshot collection IDs under Bin lock.
		batch := newReconcileBinBatch()
		out.BinsProcessed++
		if snapSessionsOK && canMonitor {
			s.observeBinDevicesWithCacheLocked(ctx, st, cl, scope, snapSessions, tickHistoryCache, batch)
		}
		if canInvites {
			s.reconcilePendingHelperInvitesLocked(ctx, st, cl, scope)
		}
		if canMonitor {
			s.processScreenTimeBankRolloversLocked(ctx, st, cl, scope, snapSessions, snapSessionsOK)
		}

		allowCols := freshBin.AllowSharedCollections && canCollections
		allowHome := freshBin.AllowHomeLayout && canHomeSections
		var colsSnapshot []store.SharedCollection
		if allowCols || allowHome {
			colsSnapshot = st.ListCollections(freshBin.ID)
		}
		// Release binLocks BEFORE slow upstream collection & home layout HTTP calls (F22)!
		unlockBin()

		// F23: Invocation-scoped profile cache shared across ALL collections + home layout for this Bin.
		binProfileCache := newReconcileCache()
		colByID := make(map[string]store.SharedCollection, len(colsSnapshot))
		for _, c := range colsSnapshot {
			colByID[c.ID] = c
		}

		var failedSyncWebhooks []store.SharedCollection
		if allowCols {
			for _, col := range colsSnapshot {
				if ctx.Err() != nil {
					out.DeadlineExceeded = true
					break
				}
				synced, syncErr := s.syncCollectionMembersWithOptions(ctx, st, cl, scope, col.ID, scope.members, 0, collectionSyncOptions{
					force: false,
					cache: binProfileCache,
					batch: batch,
				})
				if syncErr == nil {
					out.CollectionsSynced++
					colByID[col.ID] = synced
					if synced.LastSyncSummary != nil && synced.LastSyncSummary.PartialFailure {
						failedSyncWebhooks = append(failedSyncWebhooks, synced)
					}
				}
			}
		}

		if allowHome && ctx.Err() == nil {
			for _, m := range scope.members {
				if ctx.Err() != nil {
					out.DeadlineExceeded = true
					break
				}
				uid := m.NumericID()
				profs, pErr := binProfileCache.listUserProfiles(ctx, cl, uid)
				if pErr != nil || len(profs) == 0 {
					continue
				}
				for _, prof := range profs {
					effHome, matched := resolveEffectiveHomeLayoutForProfile(scope, uid, m.NumericGroupID(), prof)
					if !matched || len(effHome.Rows) == 0 {
						continue
					}
					shouldPush := effHome.ApplyMode == store.HomeApplyModeAlways || (effHome.AutoApply && !effHome.AlreadyApplied)
					if !shouldPush {
						continue
					}
					if ts, err := s.applyHomeRowsToProfile(ctx, st, cl, scope, m, prof, effHome.Rows, colByID, 0); err == nil {
						out.HomeLayoutsApplied++
						profKey := fmt.Sprintf("%d:%s", uid, prof.ID)
						batch.appliedProfiles[profKey] = ts
						batch.appliedUsers[uid] = ts
						if effHome.ScopedLayoutID != "" {
							if batch.appliedScopedProfiles[effHome.ScopedLayoutID] == nil {
								batch.appliedScopedProfiles[effHome.ScopedLayoutID] = map[string]string{}
							}
							if batch.appliedScopedUsers[effHome.ScopedLayoutID] == nil {
								batch.appliedScopedUsers[effHome.ScopedLayoutID] = map[int]string{}
							}
							batch.appliedScopedProfiles[effHome.ScopedLayoutID][profKey] = ts
							batch.appliedScopedUsers[effHome.ScopedLayoutID][uid] = ts
						}
					}
				}
			}
		}

		// F26: Commit ALL device updates, collection mirrors, pending cleanups, and
		// home layout tracking for this Bin in ONE single transactional BatchUpdate!
		if !batch.isEmpty() {
			unlockCommit := s.lockBin(freshBin.ID)
			if err := batch.flush(st, freshBin.ID, s.now().UTC()); err != nil {
				s.recordMaintenancePersistenceError("commit bin reconciliation batch", err)
			}
			unlockCommit()
		}
		unlockBulk()

		// Dispatch any collection sync error webhooks asynchronously after releasing locks.
		for _, failedCol := range failedSyncWebhooks {
			s.notifyCollectionSyncWebhook(ctx, freshBin.ID, failedCol, "reconciler", 6*time.Hour)
		}
	}

	var moderatedIDs map[string]bool
	if canRequests {
		out.RequestsAutoApproved, out.RequestsAutoDeclined, moderatedIDs = s.evaluateAllBinRequestAutoRulesWithSnapshot(ctx, st, cl, snap)
		out.RequestReadyNotificationsSent = s.reconcileRequestReadinessWithSnapshot(ctx, st, cl, snap)
	}
	if canSessions {
		s.recordPoolContentionAndAlertsWithSnapshot(ctx, st, cl, snap)
	}
	s.checkNewRequestsAndWeeklyDigestsWithSnapshot(ctx, st, cl, snap, moderatedIDs)
	if sweepRes, err := s.sweepAllLifecyclesWithSnapshot(ctx, st, cl, snap); err == nil {
		out.LifecycleExpiredSwept = sweepRes.ExpiredDisabled + sweepRes.ExpiredDeleted
		out.LifecycleDormantSwept = sweepRes.DormantDisabled
	}
	return out, nil
}

// --- Helpers ---

func primaryProfile(profs []siloclient.UserProfile) siloclient.UserProfile {
	for _, p := range profs {
		if p.IsPrimary {
			return p
		}
	}
	return profs[0]
}

func primaryProfileID(profs []siloclient.UserProfile) string {
	return primaryProfile(profs).ID
}

func clampPositive(val, capVal int) int {
	if val < 0 {
		val = 0
	}
	if capVal <= 0 {
		return val
	}
	if val == 0 || val > capVal {
		return capVal
	}
	return val
}

func clampStreamPriority(v int) int {
	if v < 0 {
		return 0
	}
	if v > 1000 {
		return 1000
	}
	return v
}

func minPositive(a, b int) int {
	if a <= 0 {
		return max(b, 0)
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

var qualityRank = map[string]int{
	"sd":       1,
	"480p":     1,
	"720p":     2,
	"1080p":    3,
	"1440p":    4,
	"4k":       5,
	"2160p":    5,
	"original": 100,
}

func validatePlaybackQuality(raw string) (string, error) {
	q := strings.ToLower(strings.TrimSpace(raw))
	if q == "" {
		return "", nil
	}
	if _, ok := qualityRank[q]; !ok {
		return "", errBadRequest(fmt.Sprintf("Invalid max_playback_quality %q.", raw))
	}
	return q, nil
}

func stricterQuality(candidate, ceiling string) string {
	c := strings.ToLower(strings.TrimSpace(candidate))
	p := strings.ToLower(strings.TrimSpace(ceiling))
	if p == "" {
		return c
	}
	if c == "" {
		return p
	}
	cr, cok := qualityRank[c]
	pr, pok := qualityRank[p]
	if !cok {
		return p
	}
	if pok && cr > pr {
		return p
	}
	return c
}

func validateAndClampLibraryIDs(requested, parentAllowed []string) ([]string, error) {
	req := uniqueNonEmptyStrings(requested)
	parentClean := uniqueNonEmptyStrings(parentAllowed)
	if len(req) == 0 {
		if len(parentClean) > 0 {
			return parentClean, nil
		}
		return nil, nil
	}
	if len(parentClean) == 0 {
		// Parent has unrestricted library access in Silo; allow tightening to a subset.
		return req, nil
	}
	allowed := make(map[string]bool, len(parentClean))
	for _, id := range parentClean {
		allowed[id] = true
	}
	for _, id := range req {
		if !allowed[id] {
			return nil, errForbidden("Requested library is outside this Bin's allowed libraries.")
		}
	}
	return req, nil
}

func uniquePositiveInts(in []int) []int {
	seen := make(map[int]bool, len(in))
	out := make([]int, 0, len(in))
	for _, v := range in {
		if v > 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func uniquePositiveInt64s(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[int64]bool, len(in))
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if v > 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func uniqueNonEmptyStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
