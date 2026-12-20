package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// ============================================================================
// F24: Short-TTL Singleflight-Coalesced Read Snapshot Cache
// ============================================================================

const (
	readCacheGroupsUsersTTL = 4 * time.Second
	readCacheSessionsTTL    = 3 * time.Second
	readCacheRequestsTTL    = 4 * time.Second
	readCacheInvitationsTTL = 4 * time.Second
	readCacheProfilesTTL    = 10 * time.Second
	readCacheFetchTimeout   = 15 * time.Second
)

type inflightReadCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

type singleflightSlot[T any] struct {
	mu        sync.Mutex
	gen       uint64
	hasVal    bool
	val       T
	expiresAt time.Time
	inflight  *inflightReadCall[T]
}

func (sl *singleflightSlot[T]) get(
	ctx context.Context,
	now time.Time,
	ttl time.Duration,
	fetch func(context.Context) (T, error),
) (T, error) {
	val, _, err := sl.getWithHit(ctx, now, ttl, fetch)
	return val, err
}

func (sl *singleflightSlot[T]) getWithHit(
	ctx context.Context,
	now time.Time,
	ttl time.Duration,
	fetch func(context.Context) (T, error),
) (T, bool, error) {
	sl.mu.Lock()
	if sl.hasVal && now.Before(sl.expiresAt) {
		v := sl.val
		sl.mu.Unlock()
		return v, true, nil
	}
	if sl.inflight != nil {
		call := sl.inflight
		sl.mu.Unlock()
		select {
		case <-call.done:
			return call.val, false, call.err
		case <-ctx.Done():
			var zero T
			return zero, false, ctx.Err()
		}
	}
	startGen := sl.gen
	call := &inflightReadCall[T]{done: make(chan struct{})}
	sl.inflight = call
	sl.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readCacheFetchTimeout)
	val, err := fetch(fetchCtx)
	cancel()

	call.val = val
	call.err = err

	sl.mu.Lock()
	if err == nil && sl.gen == startGen {
		sl.val = val
		sl.hasVal = true
		sl.expiresAt = now.Add(ttl)
	}
	if sl.inflight == call {
		sl.inflight = nil
	}
	close(call.done)
	sl.mu.Unlock()

	return val, false, err
}

func (sl *singleflightSlot[T]) invalidate() {
	sl.mu.Lock()
	sl.gen++
	sl.hasVal = false
	sl.expiresAt = time.Time{}
	sl.mu.Unlock()
}

type cachedSessionsSnapshot struct {
	sessions      []siloclient.PlaybackSession
	fullTelemetry bool
}

type readSnapshotCache struct {
	groups      singleflightSlot[[]siloclient.AccessGroup]
	users       singleflightSlot[[]siloclient.AdminUser]
	sessions    singleflightSlot[cachedSessionsSnapshot]
	requests    singleflightSlot[[]siloclient.MediaRequest]
	invitations singleflightSlot[[]siloclient.Invitation]

	profilesMu sync.Mutex
	profiles   map[int]*singleflightSlot[[]siloclient.UserProfile]
}

func newReadSnapshotCache() *readSnapshotCache {
	return &readSnapshotCache{
		profiles: make(map[int]*singleflightSlot[[]siloclient.UserProfile]),
	}
}

func (c *readSnapshotCache) invalidateAll() {
	if c == nil {
		return
	}
	c.groups.invalidate()
	c.users.invalidate()
	c.sessions.invalidate()
	c.requests.invalidate()
	c.invitations.invalidate()
	c.profilesMu.Lock()
	for _, sl := range c.profiles {
		sl.invalidate()
	}
	c.profiles = make(map[int]*singleflightSlot[[]siloclient.UserProfile])
	c.profilesMu.Unlock()
}

func (c *readSnapshotCache) profileSlot(userID int) *singleflightSlot[[]siloclient.UserProfile] {
	c.profilesMu.Lock()
	defer c.profilesMu.Unlock()
	if c.profiles == nil {
		c.profiles = make(map[int]*singleflightSlot[[]siloclient.UserProfile])
	}
	if sl, ok := c.profiles[userID]; ok {
		return sl
	}
	// Keep map bounded if many distinct users pass through.
	if len(c.profiles) > 2000 {
		c.profiles = make(map[int]*singleflightSlot[[]siloclient.UserProfile])
	}
	sl := &singleflightSlot[[]siloclient.UserProfile]{}
	c.profiles[userID] = sl
	return sl
}

func (s *Service) getReadCache() *readSnapshotCache {
	s.mu.RLock()
	rc := s.readCache
	s.mu.RUnlock()
	if rc != nil {
		return rc
	}
	s.mu.Lock()
	if s.readCache == nil {
		s.readCache = newReadSnapshotCache()
	}
	rc = s.readCache
	s.mu.Unlock()
	return rc
}

func (s *Service) invalidateReadCache() {
	s.mu.RLock()
	rc := s.readCache
	s.mu.RUnlock()
	if rc != nil {
		rc.invalidateAll()
	}
}

func (s *Service) cachedListAccessGroups(ctx context.Context, cl *siloclient.Client) ([]siloclient.AccessGroup, error) {
	rc := s.getReadCache()
	items, err := rc.groups.get(ctx, s.now().UTC(), readCacheGroupsUsersTTL, func(fctx context.Context) ([]siloclient.AccessGroup, error) {
		return cl.ListAccessGroups(fctx)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}

func (s *Service) cachedListUsers(ctx context.Context, cl *siloclient.Client) ([]siloclient.AdminUser, error) {
	rc := s.getReadCache()
	items, err := rc.users.get(ctx, s.now().UTC(), readCacheGroupsUsersTTL, func(fctx context.Context) ([]siloclient.AdminUser, error) {
		return cl.ListUsers(fctx)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}

func (s *Service) cachedListSessions(ctx context.Context, cl *siloclient.Client) ([]siloclient.PlaybackSession, bool, error) {
	sess, full, _, err := s.cachedListSessionsWithHit(ctx, cl)
	return sess, full, err
}

func (s *Service) cachedListSessionsWithHit(ctx context.Context, cl *siloclient.Client) ([]siloclient.PlaybackSession, bool, bool, error) {
	rc := s.getReadCache()
	snap, hit, err := rc.sessions.getWithHit(ctx, s.now().UTC(), readCacheSessionsTTL, func(fctx context.Context) (cachedSessionsSnapshot, error) {
		sess, full, err := s.listSessionsByScope(fctx, cl)
		if err != nil {
			return cachedSessionsSnapshot{}, err
		}
		return cachedSessionsSnapshot{sessions: sess, fullTelemetry: full}, nil
	})
	if err != nil {
		return nil, false, false, err
	}
	return slices.Clone(snap.sessions), snap.fullTelemetry, hit, nil
}

func (s *Service) cachedListUserProfiles(ctx context.Context, cl *siloclient.Client, userID int) ([]siloclient.UserProfile, error) {
	rc := s.getReadCache()
	sl := rc.profileSlot(userID)
	items, err := sl.get(ctx, s.now().UTC(), readCacheProfilesTTL, func(fctx context.Context) ([]siloclient.UserProfile, error) {
		return cl.ListUserProfiles(fctx, userID)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}

func (s *Service) cachedListRequests(ctx context.Context, cl *siloclient.Client) ([]siloclient.MediaRequest, error) {
	rc := s.getReadCache()
	items, err := rc.requests.get(ctx, s.now().UTC(), readCacheRequestsTTL, func(fctx context.Context) ([]siloclient.MediaRequest, error) {
		return cl.ListRequests(fctx)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}

func (s *Service) cachedListInvitations(ctx context.Context, cl *siloclient.Client) ([]siloclient.Invitation, error) {
	rc := s.getReadCache()
	items, err := rc.invitations.get(ctx, s.now().UTC(), readCacheInvitationsTTL, func(fctx context.Context) ([]siloclient.Invitation, error) {
		return cl.ListInvitations(fctx)
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(items), nil
}

// ============================================================================
// F23: Invocation-Scoped Profile & History Cache
// ============================================================================

type cachedProfilesEntry struct {
	profs []siloclient.UserProfile
	err   error
}

type cachedHistoryEntry struct {
	entries []siloclient.PlaybackHistoryEntry
	err     error
}

// reconcileCache caches read-only enumeration queries (ListUserProfiles and
// 30-day per-member playback history) strictly within a single reconciliation
// or watchdog tick invocation. It is never persisted or used to cache
// write-path authorization checks.
type reconcileCache struct {
	mu            sync.Mutex
	profilesByUID map[int]cachedProfilesEntry
	historyByUID  map[int]cachedHistoryEntry
}

func newReconcileCache() *reconcileCache {
	return &reconcileCache{
		profilesByUID: make(map[int]cachedProfilesEntry),
		historyByUID:  make(map[int]cachedHistoryEntry),
	}
}

func (rc *reconcileCache) listUserProfiles(ctx context.Context, cl *siloclient.Client, userID int) ([]siloclient.UserProfile, error) {
	if rc == nil {
		return cl.ListUserProfiles(ctx, userID)
	}
	rc.mu.Lock()
	if ent, ok := rc.profilesByUID[userID]; ok {
		rc.mu.Unlock()
		return slices.Clone(ent.profs), ent.err
	}
	rc.mu.Unlock()

	profs, err := cl.ListUserProfiles(ctx, userID)
	rc.mu.Lock()
	rc.profilesByUID[userID] = cachedProfilesEntry{profs: slices.Clone(profs), err: err}
	rc.mu.Unlock()
	return slices.Clone(profs), err
}

func (rc *reconcileCache) listUserHistory30d(ctx context.Context, cl *siloclient.Client, userID int, since time.Time) ([]siloclient.PlaybackHistoryEntry, error) {
	if rc == nil {
		return cl.ListPlaybackHistory(ctx, userID, "", since)
	}
	rc.mu.Lock()
	if ent, ok := rc.historyByUID[userID]; ok {
		rc.mu.Unlock()
		return slices.Clone(ent.entries), ent.err
	}
	rc.mu.Unlock()

	entries, err := cl.ListPlaybackHistory(ctx, userID, "", since)
	rc.mu.Lock()
	rc.historyByUID[userID] = cachedHistoryEntry{entries: slices.Clone(entries), err: err}
	rc.mu.Unlock()
	return slices.Clone(entries), err
}

// ============================================================================
// F26: Per-Bin Reconciliation Batch Commit Accumulator
// ============================================================================

type reconcileBinBatch struct {
	collections           map[string]store.SharedCollection
	pendingCleanups       []store.PendingMirrorCleanup
	appliedProfiles       map[string]string
	appliedUsers          map[int]string
	appliedScopedProfiles map[string]map[string]string
	appliedScopedUsers    map[string]map[int]string
	hasDeviceUpdate       bool
	knownDevices          map[string]store.BinDeviceRecord
	setBaselineReady      bool
	setNewDeviceAlerts    bool
	auditEntries          []store.AuditEntry
}

func newReconcileBinBatch() *reconcileBinBatch {
	return &reconcileBinBatch{
		collections:           make(map[string]store.SharedCollection),
		appliedProfiles:       make(map[string]string),
		appliedUsers:          make(map[int]string),
		appliedScopedProfiles: make(map[string]map[string]string),
		appliedScopedUsers:    make(map[string]map[int]string),
	}
}

func (b *reconcileBinBatch) isEmpty() bool {
	if b == nil {
		return true
	}
	return len(b.collections) == 0 &&
		len(b.pendingCleanups) == 0 &&
		len(b.appliedProfiles) == 0 &&
		len(b.appliedUsers) == 0 &&
		!b.hasDeviceUpdate &&
		len(b.auditEntries) == 0
}

func (b *reconcileBinBatch) flush(st *store.Store, binID string, now time.Time) error {
	if b == nil || b.isEmpty() || st == nil {
		return nil
	}
	return st.BatchUpdate(func(state *store.State) error {
		binIdx := -1
		for i := range state.Bins {
			if state.Bins[i].ID == binID {
				binIdx = i
				break
			}
		}
		if binIdx == -1 {
			// Bin was deleted concurrently while reconciliation was running; do not resurrect.
			return store.ErrNoChange
		}

		changed := false
		binDirty := false
		bin := &state.Bins[binIdx]

		if b.hasDeviceUpdate {
			bin.KnownDevices = b.knownDevices
			if b.setBaselineReady {
				bin.DevicesBaselineReady = true
			}
			if b.setNewDeviceAlerts {
				bin.NewDeviceAlertsEnabled = true
			}
			binDirty = true
		}

		if len(b.appliedUsers) > 0 {
			if bin.AppliedHomeUsers == nil {
				bin.AppliedHomeUsers = make(map[int]string, len(b.appliedUsers))
			}
			for uid, ts := range b.appliedUsers {
				bin.AppliedHomeUsers[uid] = ts
			}
			binDirty = true
		}
		if len(b.appliedProfiles) > 0 {
			if bin.AppliedHomeProfiles == nil {
				bin.AppliedHomeProfiles = make(map[string]string, len(b.appliedProfiles))
			}
			for k, ts := range b.appliedProfiles {
				bin.AppliedHomeProfiles[k] = ts
			}
			binDirty = true
		}
		for i := range bin.ScopedHomeLayouts {
			id := bin.ScopedHomeLayouts[i].ID
			if byUser, ok := b.appliedScopedUsers[id]; ok {
				if bin.ScopedHomeLayouts[i].AppliedUsers == nil {
					bin.ScopedHomeLayouts[i].AppliedUsers = map[int]string{}
				}
				for uid, ts := range byUser {
					bin.ScopedHomeLayouts[i].AppliedUsers[uid] = ts
				}
				binDirty = true
			}
			if byProf, ok := b.appliedScopedProfiles[id]; ok {
				if bin.ScopedHomeLayouts[i].AppliedProfiles == nil {
					bin.ScopedHomeLayouts[i].AppliedProfiles = map[string]string{}
				}
				for key, ts := range byProf {
					bin.ScopedHomeLayouts[i].AppliedProfiles[key] = ts
				}
				binDirty = true
			}
		}

		if binDirty {
			bin.UpdatedAt = now.UTC()
			bin.Revision++
			changed = true
		}

		if len(b.collections) > 0 {
			for i := range state.Collections {
				c := &state.Collections[i]
				if c.BinID != binID {
					continue
				}
				upd, ok := b.collections[c.ID]
				if !ok {
					continue
				}
				if upd.SourceCollectionID != "" {
					c.Title = upd.Title
					c.Description = upd.Description
					c.CollectionType = upd.CollectionType
					c.ItemIDs = upd.ItemIDs
				}
				c.Mirrors = upd.Mirrors
				c.LastSyncSummary = upd.LastSyncSummary
				c.UpdatedAt = now.UTC()
				changed = true
			}
		}

		for _, cln := range b.pendingCleanups {
			state.UpsertPendingMirrorCleanup(cln)
			changed = true
		}

		for _, aud := range b.auditEntries {
			state.AppendAudit(aud)
			changed = true
		}

		if !changed {
			return store.ErrNoChange
		}
		return nil
	})
}

// ============================================================================
// F18 & F23: Mirror Ownership Markers & Deterministic Content Fingerprints
// ============================================================================

const (
	mirrorOwnershipPrefix = "[silo-bins:mirror="
	mirrorOwnershipSuffix = "]"
)

func mirrorOwnershipTag(binID, colID string) string {
	return mirrorOwnershipPrefix + strings.TrimSpace(binID) + "/" + strings.TrimSpace(colID) + mirrorOwnershipSuffix
}

func stripMirrorOwnershipTags(desc string) string {
	s := desc
	for {
		idx := strings.Index(s, mirrorOwnershipPrefix)
		if idx < 0 {
			break
		}
		end := strings.Index(s[idx:], mirrorOwnershipSuffix)
		if end < 0 {
			break
		}
		s = s[:idx] + s[idx+end+len(mirrorOwnershipSuffix):]
	}
	return strings.TrimSpace(s)
}

func formatMirrorDescription(userDesc, binID, colID string) string {
	tag := mirrorOwnershipTag(binID, colID)
	clean := stripMirrorOwnershipTags(userDesc)
	if clean == "" {
		return tag
	}
	return clean + "\n\n" + tag
}

func hasExactMirrorOwnershipTag(description, binID, colID string) bool {
	return strings.Contains(description, mirrorOwnershipTag(binID, colID))
}

func hasAnyMirrorOwnershipTag(description string) bool {
	return strings.Contains(description, mirrorOwnershipPrefix)
}

func computeMirrorContentFingerprint(
	binID, colID, title, mirrorDesc string,
	desiredItemIDs []string,
	member siloclient.AdminUser,
	prof siloclient.UserProfile,
) string {
	h := sha256.New()
	writePart := func(label, val string) {
		_, _ = h.Write([]byte(label))
		_, _ = h.Write([]byte("="))
		_, _ = h.Write([]byte(strconv.Itoa(len(val))))
		_, _ = h.Write([]byte(":"))
		_, _ = h.Write([]byte(val))
		_, _ = h.Write([]byte("\n"))
	}
	writePart("bin", binID)
	writePart("col", colID)
	writePart("title", strings.TrimSpace(title))
	writePart("desc", mirrorDesc)
	writePart("is_child", strconv.FormatBool(prof.IsChild))
	if prof.MaxContentRating != nil {
		writePart("max_rating", strings.TrimSpace(*prof.MaxContentRating))
	}
	if prof.MaxAdvisoryAge != nil {
		writePart("max_age", strconv.Itoa(*prof.MaxAdvisoryAge))
	}
	libs := slices.Clone(member.LibraryIDs)
	sort.Strings(libs)
	writePart("user_libs", strings.Join(libs, ","))
	effLibs := slices.Clone(member.EffectivePolicy.LibraryIDs)
	sort.Strings(effLibs)
	writePart("eff_libs", strings.Join(effLibs, ","))
	for _, id := range desiredItemIDs {
		writePart("item", id)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ============================================================================
// F22: Fair Round-Robin Bin Rotation Helper
// ============================================================================

func rotateBins(bins []store.Bin, cursor uint64) []store.Bin {
	n := len(bins)
	if n <= 1 {
		return slices.Clone(bins)
	}
	offset := int(cursor % uint64(n))
	out := make([]store.Bin, 0, n)
	out = append(out, bins[offset:]...)
	out = append(out, bins[:offset]...)
	return out
}

func splitStageBudget(parent context.Context, share float64, fallback time.Duration) (context.Context, context.CancelFunc) {
	budget := fallback
	if deadline, ok := parent.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return context.WithCancel(parent)
		}
		calc := time.Duration(float64(rem) * share)
		if calc < 100*time.Millisecond {
			calc = min(rem, 100*time.Millisecond)
		}
		if calc > 0 && calc < rem {
			budget = calc
		} else {
			budget = rem
		}
	}
	return context.WithTimeout(parent, budget)
}

func perBinSubContext(parent context.Context, remainingBins int, minBudget, maxBudget time.Duration) (context.Context, context.CancelFunc) {
	if remainingBins <= 0 {
		remainingBins = 1
	}
	budget := maxBudget
	if deadline, ok := parent.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return context.WithCancel(parent)
		}
		share := rem / time.Duration(remainingBins)
		if share < minBudget {
			share = min(rem, minBudget)
		}
		if share > maxBudget {
			share = maxBudget
		}
		budget = share
	}
	return context.WithTimeout(parent, budget)
}
