package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-01: Household Summary & Profile-Scoped Quick Actions ---

type HouseholdCapabilities struct {
	CanOperateDaily        bool `json:"can_operate_daily"`
	CanManageStructure     bool `json:"can_manage_structure"`
	CanStopStreams         bool `json:"can_stop_streams"`
	FinishEpisodeSupported bool `json:"finish_episode_supported"`
}

type HouseholdActiveSession struct {
	SessionID      string  `json:"session_id"`
	MediaItemID    string  `json:"media_item_id,omitempty"`
	Title          string  `json:"title"`
	MediaType      string  `json:"media_type,omitempty"`
	DeviceID       string  `json:"device_id,omitempty"`
	DeviceName     string  `json:"device_name"`
	DeviceCategory string  `json:"device_category,omitempty"`
	State          string  `json:"state"` // "playing" | "paused"
	IsTranscoding  bool    `json:"is_transcoding"`
	Controllable   bool    `json:"controllable"`
	RemainingSec   float64 `json:"remaining_seconds,omitempty"`
}

type PersonFreezeView struct {
	Until         time.Time `json:"until"`
	Indefinite    bool      `json:"indefinite,omitempty"`
	UntilLabel    string    `json:"until_label"`
	Reason        string    `json:"reason,omitempty"`
	ActorUsername string    `json:"actor_username,omitempty"`
	Scope         string    `json:"scope"` // "person" | "rule"
}

type HouseholdPersonCard struct {
	TargetKey         string                   `json:"target_key"`
	UserID            int                      `json:"user_id"`
	Username          string                   `json:"username"`
	ProfileID         string                   `json:"profile_id,omitempty"`
	ProfileName       string                   `json:"profile_name,omitempty"`
	DisplayName       string                   `json:"display_name"`
	IsChild           bool                     `json:"is_child"`
	IsPrimaryProfile  bool                     `json:"is_primary_profile"`
	AccountRole       string                   `json:"account_role"` // "manager" | "helper" | "member"
	AccountEnabled    bool                     `json:"account_enabled"`
	SubBinID          int64                    `json:"sub_bin_id,omitempty"`
	SubBinName        string                   `json:"sub_bin_name,omitempty"`
	SharedAccount     bool                     `json:"shared_account"`
	Watching          []HouseholdActiveSession `json:"watching"`
	EffectivePolicy   *EffectivePolicyStatus   `json:"effective_policy,omitempty"`
	HasTimeRules      bool                     `json:"has_time_rules"`
	ActiveFreeze      *PersonFreezeView        `json:"active_freeze,omitempty"`
	TodayBonusMinutes int                      `json:"today_bonus_minutes"`
	CanQuickGrantTime bool                     `json:"can_quick_grant_time"`
	CanQuickPause     bool                     `json:"can_quick_pause"`
	CanStopLive       bool                     `json:"can_stop_live"`
}

type HouseholdPendingMediaRequest struct {
	ID        string `json:"id"`
	UserID    int    `json:"user_id"`
	Username  string `json:"username"`
	Title     string `json:"title"`
	MediaType string `json:"media_type,omitempty"`
	Year      int    `json:"year,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type HouseholdPendingApprovals struct {
	PendingCount  int                            `json:"pending_count"`
	Asks          []store.MemberAsk              `json:"asks"`
	MediaRequests []HouseholdPendingMediaRequest `json:"media_requests"`
}

type HouseholdAlert struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`     // "failed_pass" | "mirror_cleanup" | "history_degraded" | "persistence_warning"
	Severity string `json:"severity"` // "warning" | "error"
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Action   string `json:"action,omitempty"`
}

type HouseholdCapacitySummary struct {
	ActiveStreams       int    `json:"active_streams"`
	MaxStreams          int    `json:"max_streams"`
	ActiveTranscodes    int    `json:"active_transcodes"`
	MaxTranscodes       int    `json:"max_transcodes"`
	PausedStreams       int    `json:"paused_streams"`
	AllocatedStreams    int    `json:"allocated_streams"`
	AllocatedTranscodes int    `json:"allocated_transcodes"`
	MemberCount         int    `json:"member_count"`
	MaxAccounts         int    `json:"max_accounts"`
	StreamPriority      int    `json:"stream_priority"`
	EvictionPolicy      string `json:"eviction_policy"`
}

type HouseholdSummary struct {
	BinID            string                             `json:"bin_id"`
	BinName          string                             `json:"bin_name"`
	BinRevision      int64                              `json:"bin_revision"`
	ObservedAt       time.Time                          `json:"observed_at"`
	Freshness        string                             `json:"freshness"` // "live" | "cached" | "degraded"
	ViewerRole       string                             `json:"viewer_role"`
	ReadOnly         bool                               `json:"read_only"`
	Capabilities     HouseholdCapabilities              `json:"capabilities"`
	ServiceStatus    *HouseholdServiceStatus            `json:"service_status,omitempty"`
	MovieNights      []store.MovieNightEvent            `json:"movie_nights,omitempty"`
	FinishExceptions []store.FinishCurrentItemException `json:"finish_exceptions,omitempty"`
	People           []HouseholdPersonCard              `json:"people"`
	PendingApprovals HouseholdPendingApprovals          `json:"pending_approvals"`
	NeedsAttention   []HouseholdAlert                   `json:"needs_attention"`
	Capacity         HouseholdCapacitySummary           `json:"capacity"`
}

type HouseholdQuickActionInput struct {
	UserID      int    `json:"user_id"`
	ProfileID   string `json:"profile_id,omitempty"`
	Action      string `json:"action"` // "add_time" | "pause" | "unpause"
	Minutes     int    `json:"minutes,omitempty"`
	Note        string `json:"note,omitempty"`
	OperationID string `json:"operation_id,omitempty"`
}

type HouseholdQuickActionResult struct {
	Person             HouseholdPersonCard `json:"person"`
	AffectedScopeLabel string              `json:"affected_scope_label"`
	Message            string              `json:"message"`
	Caveat             string              `json:"caveat,omitempty"`
	OperationID        string              `json:"operation_id"`
	Deduplicated       bool                `json:"deduplicated,omitempty"`
}

// canQuickActOnTarget enforces co-manager protection while allowing authorized
// adults (including Helpers) to apply profile-scoped daily actions to child
// profiles even when a child profile lives on a manager's shared login.
func canQuickActOnTarget(viewer Viewer, bin store.Bin, targetUserID int, targetProf *siloclient.UserProfile) bool {
	if viewer.Admin || targetUserID == viewer.UserID {
		return true
	}
	if !isProtectedBinManager(bin, targetUserID) {
		return true
	}
	// Protected co-managers' accounts and adult/primary profiles cannot be mutated
	// by another manager or helper; ONLY explicit non-primary child profiles may
	// receive profile-scoped daily time/pause actions.
	return targetProf != nil && !targetProf.IsPrimary && targetProf.IsChild
}

func accountRoleForMember(bin store.Bin, userID int) string {
	if bin.IsFullManager(userID) {
		return store.ManagerRoleFull
	}
	if bin.IsHelper(userID) {
		return store.ManagerRoleHelper
	}
	return "member"
}

type householdSessionStats struct {
	poolActiveStreams     int
	poolActiveTranscodes  int
	poolPausedStreams     int
	subGroupActiveStreams map[int64]int
	memberActiveStreams   map[int]int
	sessionsByMember      map[int][]siloclient.PlaybackSession
}

func computeHouseholdSessionStats(scope *binScope, sessions []siloclient.PlaybackSession) householdSessionStats {
	stats := householdSessionStats{
		subGroupActiveStreams: make(map[int64]int),
		memberActiveStreams:   make(map[int]int),
		sessionsByMember:      make(map[int][]siloclient.PlaybackSession),
	}
	for _, sess := range sessions {
		uid := sess.NumericUserID()
		m, ok := scope.memberByID[uid]
		if !ok {
			continue
		}
		stats.poolActiveStreams++
		if sess.IsTranscoding() {
			stats.poolActiveTranscodes++
		}
		if sess.IsPaused {
			stats.poolPausedStreams++
		}
		gid := m.NumericGroupID()
		if gid != scope.parent.NumericID() {
			stats.subGroupActiveStreams[gid]++
		}
		stats.memberActiveStreams[uid]++
		stats.sessionsByMember[uid] = append(stats.sessionsByMember[uid], sess)
	}
	return stats
}

func buildHouseholdPersonCard(
	scope *binScope,
	viewer Viewer,
	canOperateDaily bool,
	canStopStreams bool,
	member siloclient.AdminUser,
	prof *siloclient.UserProfile,
	sharedAccount bool,
	baseRuleEvals []ruleEval,
	fallbackTZ string,
	sessStats householdSessionStats,
	sessionsOK bool,
	freshness string,
	now time.Time,
	terms store.TerminologyTerms,
) HouseholdPersonCard {
	uid := member.NumericID()
	gid := member.NumericGroupID()
	var subBinID int64
	var subBinName string
	var subGroupPtr *siloclient.AccessGroup
	if gid > 0 && gid != scope.parent.NumericID() {
		subBinID = gid
		if g, ok := scope.groupByID[gid]; ok {
			subBinName = g.Name
			cp := g
			subGroupPtr = &cp
		}
	}

	profileID := ""
	profileName := ""
	isChild := false
	isPrimary := true
	displayName := strings.TrimSpace(member.Username)
	if prof != nil {
		profileID = strings.TrimSpace(prof.ID)
		profileName = strings.TrimSpace(prof.Name)
		isChild = prof.IsChild
		isPrimary = prof.IsPrimary
		if profileName != "" {
			displayName = profileName
		}
	}
	if displayName == "" {
		displayName = fmt.Sprintf("Member #%d", uid)
	}
	targetKey := store.PersonTargetKey(uid, profileID)

	// Match active sessions strictly to this person/profile.
	watching := make([]HouseholdActiveSession, 0)
	if sessionsOK {
		for _, sess := range sessStats.sessionsByMember[uid] {
			sessPID := strings.TrimSpace(sess.ProfileID)
			if profileID != "" {
				if sessPID != "" && sessPID != profileID {
					continue
				}
				if sessPID == "" && !isPrimary {
					continue
				}
			}
			_, devNick, devCat := resolveDeviceDisplayInfo(scope.bin, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform)
			devName := strings.TrimSpace(devNick)
			if devName == "" {
				devName = strings.TrimSpace(sess.ClientName)
			}
			if devName == "" {
				devName = "Unknown device"
			}
			state := "playing"
			if sess.IsPaused {
				state = "paused"
			}
			watching = append(watching, HouseholdActiveSession{
				SessionID:      sess.SessionID,
				MediaItemID:    strings.TrimSpace(sess.MediaItemID),
				Title:          sess.DisplayTitle(),
				MediaType:      strings.TrimSpace(sess.MediaType),
				DeviceID:       strings.TrimSpace(sess.DeviceID),
				DeviceName:     devName,
				DeviceCategory: devCat,
				State:          state,
				IsTranscoding:  sess.IsTranscoding(),
				Controllable:   sess.Controllable,
				RemainingSec:   sessionRemainingFileSeconds(sess),
			})
		}
	}

	// Collect all applicable enabled rules and overlay holiday routine exceptions & person-scoped bonuses.
	applicable := make([]ruleEval, 0, len(baseRuleEvals))
	for _, ev := range baseRuleEvals {
		if !ruleMatchesTarget(ev.rule, scope, uid, profileID) {
			continue
		}
		withExc := applyRoutineExceptionsToRuleEval(ev, scope.bin, uid, profileID, now)
		applicable = append(applicable, applyPersonBonusToRuleEval(withExc, scope.bin, uid, profileID))
	}

	policy := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin:                   scope.bin,
		ParentGroup:           scope.parent,
		SubGroup:              subGroupPtr,
		Member:                member,
		ProfileID:             profileID,
		ApplicableRules:       applicable,
		FallbackTimezone:      fallbackTZ,
		PoolActiveStreams:     sessStats.poolActiveStreams,
		SubGroupActiveStreams: sessStats.subGroupActiveStreams[subBinID],
		MemberActiveStreams:   sessStats.memberActiveStreams[uid],
		PersonActiveSessions:  len(watching),
		SessionsAvailable:     sessionsOK,
		Freshness:             freshness,
		Now:                   now,
		Terms:                 &terms,
	})

	loc := loadRuleLocation(policy.Timezone)
	todayStr := now.In(loc).Format("2006-01-02")
	todayBonus := personBonusMinutesForDay(scope.bin, uid, profileID, todayStr)

	var activeFreeze *PersonFreezeView
	if pf, frozen := activePersonFreeze(scope.bin, uid, profileID, now); frozen {
		indef := pf.Until.Year() >= 2100
		label := "Until resumed"
		if !indef {
			label = formatTransitionLabel(pf.Until, now, loc)
		}
		activeFreeze = &PersonFreezeView{
			Until:         pf.Until.UTC(),
			Indefinite:    indef,
			UntilLabel:    label,
			Reason:        pf.Reason,
			ActorUsername: pf.ActorUsername,
			Scope:         "person",
		}
	} else {
		for _, ev := range applicable {
			if ev.isFrozen && ev.rule.FrozenUntil != nil {
				u := ev.rule.FrozenUntil.UTC()
				if activeFreeze == nil || u.After(activeFreeze.Until) {
					indef := u.Year() >= 2100
					label := "Until resumed"
					if !indef {
						label = formatTransitionLabel(u, now, loc)
					}
					activeFreeze = &PersonFreezeView{
						Until:      u,
						Indefinite: indef,
						UntilLabel: label,
						Reason:     ev.rule.FreezeReason,
						Scope:      "rule",
					}
				}
			}
		}
	}

	targetAllowed := canQuickActOnTarget(viewer, scope.bin, uid, prof)
	hasTimeRules := len(applicable) > 0

	return HouseholdPersonCard{
		TargetKey:         targetKey,
		UserID:            uid,
		Username:          member.Username,
		ProfileID:         profileID,
		ProfileName:       profileName,
		DisplayName:       displayName,
		IsChild:           isChild,
		IsPrimaryProfile:  isPrimary,
		AccountRole:       accountRoleForMember(scope.bin, uid),
		AccountEnabled:    member.Enabled,
		SubBinID:          subBinID,
		SubBinName:        subBinName,
		SharedAccount:     sharedAccount,
		Watching:          watching,
		EffectivePolicy:   &policy,
		HasTimeRules:      hasTimeRules,
		ActiveFreeze:      activeFreeze,
		TodayBonusMinutes: todayBonus,
		CanQuickGrantTime: canOperateDaily && targetAllowed && (hasTimeRules || isChild),
		CanQuickPause:     canOperateDaily && targetAllowed && canStopStreams,
		CanStopLive:       canOperateDaily && targetAllowed && canStopStreams && len(watching) > 0,
	}
}

// GetHouseholdSummary returns the batched, people-first household dashboard
// snapshot (HH-01 + HH-07) using short-TTL singleflight caches and zero disk
// writes on read.
func (s *Service) GetHouseholdSummary(ctx context.Context, binID string, viewer Viewer) (HouseholdSummary, error) {
	st, cl, scope, err := s.authorizeManagerCached(ctx, binID, viewer)
	if err != nil {
		return HouseholdSummary{}, err
	}

	now := s.now().UTC()
	viewerRole := viewerBinRole(scope.bin, viewer)
	readOnly := !viewer.Admin && !viewer.ProfilePrimary
	canOperateDaily := !readOnly && (viewerRole == "admin" || viewerRole == store.ManagerRoleFull || viewerRole == store.ManagerRoleHelper)
	canManageStructure := !readOnly && (viewerRole == "admin" || viewerRole == store.ManagerRoleFull)
	canStopStreams := !readOnly && (viewer.Admin || scope.bin.AllowStopStreams) && s.hasScope(ctx, siloclient.ScopeAdminSessionsControl)

	var sessions []siloclient.PlaybackSession
	var sessCacheHit bool
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, _, sessCacheHit, sessErr = s.cachedListSessionsWithHit(ctx, cl)
	} else {
		sessErr = errors.New("sessions summary scope not granted")
	}
	sessionsOK := sessErr == nil
	var liveSec map[string]float64
	if sessionsOK {
		liveSec = s.observeLiveSessions(sessions, now)
	} else {
		liveSec = s.snapshotLiveSessions()
	}

	freshness := PolicyFreshnessLive
	if sessErr != nil {
		freshness = PolicyFreshnessDegraded
	} else if sessCacheHit {
		freshness = PolicyFreshnessCached
	}

	// Fetch profiles concurrently ONCE per Bin member user (never per profile card).
	profilesByUID := make(map[int][]siloclient.UserProfile, len(scope.members))
	if len(scope.members) > 0 && s.hasScope(ctx, siloclient.ScopeAdminUsersProfiles) {
		jobs := make(chan siloclient.AdminUser, len(scope.members))
		for _, m := range scope.members {
			jobs <- m
		}
		close(jobs)

		workers := min(8, len(scope.members))
		var profMu sync.Mutex
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for m := range jobs {
					uid := m.NumericID()
					profs, pErr := s.cachedListUserProfiles(ctx, cl, uid)
					if pErr != nil {
						continue
					}
					profMu.Lock()
					profilesByUID[uid] = profs
					profMu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	// Evaluate all enabled Time Rules ONCE for the whole Bin using one shared
	// historyLoader so N cards never trigger N+1 upstream history requests.
	rules := st.ListTimeRules(scope.bin.ID)
	fallbackTZ := householdDefaultTimezone(rules)
	loader := s.newHistoryLoader(ctx, cl)
	baseRuleEvals := make([]ruleEval, 0, len(rules))
	anyHistoryDegraded := false
	firstHistoryErr := ""
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		ev := s.evaluateRuleWithOptions(ctx, r, scope, sessions, liveSec, loader, now, false)
		if ev.historyDegraded {
			anyHistoryDegraded = true
			if firstHistoryErr == "" {
				firstHistoryErr = ev.historyError
			}
		}
		baseRuleEvals = append(baseRuleEvals, ev)
	}

	sessStats := computeHouseholdSessionStats(scope, sessions)
	people := make([]HouseholdPersonCard, 0, len(scope.members))
	allocStreams, allocTranscodes := 0, 0
	terms := s.currentTerms()
	for _, m := range scope.members {
		allocStreams += m.EffectivePolicy.MaxStreams
		allocTranscodes += m.EffectivePolicy.MaxTranscodes

		profs := profilesByUID[m.NumericID()]
		if len(profs) == 0 {
			card := buildHouseholdPersonCard(
				scope, viewer, canOperateDaily, canStopStreams,
				m, nil, false, baseRuleEvals, fallbackTZ,
				sessStats, sessionsOK, freshness, now, terms,
			)
			people = append(people, card)
			continue
		}
		shared := len(profs) > 1
		for i := range profs {
			p := profs[i]
			card := buildHouseholdPersonCard(
				scope, viewer, canOperateDaily, canStopStreams,
				m, &p, shared, baseRuleEvals, fallbackTZ,
				sessStats, sessionsOK, freshness, now, terms,
			)
			people = append(people, card)
		}
	}

	// Order people for calm phone-first scanning:
	// 1. Active viewers first
	// 2. Paused / blocked / kids / members with active time routines
	// 3. Other household adults
	personSortBucket := func(c HouseholdPersonCard) int {
		if len(c.Watching) > 0 {
			return 0
		}
		if c.ActiveFreeze != nil || (c.EffectivePolicy != nil && c.EffectivePolicy.Status != PolicyStatusAllowed) {
			return 1
		}
		if c.IsChild || c.HasTimeRules {
			return 2
		}
		return 3
	}
	sort.Slice(people, func(i, j int) bool {
		bi, bj := personSortBucket(people[i]), personSortBucket(people[j])
		if bi != bj {
			return bi < bj
		}
		di, dj := strings.ToLower(people[i].DisplayName), strings.ToLower(people[j].DisplayName)
		if di != dj {
			return di < dj
		}
		return people[i].TargetKey < people[j].TargetKey
	})

	// Compact pending approvals (Member Asks + Media Requests).
	pendingAsks := make([]store.MemberAsk, 0)
	for _, a := range scope.bin.MemberAsks {
		if a.Status == store.MemberAskStatusPending {
			pendingAsks = append(pendingAsks, cloneMemberAsk(a))
		}
	}
	sortMemberAsks(pendingAsks)

	pendingMediaReqs := make([]HouseholdPendingMediaRequest, 0)
	if s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		if reqs, rErr := s.cachedListRequests(ctx, cl); rErr == nil {
			for _, r := range reqs {
				uid := r.NumericUserID()
				if !scope.memberIDSet[uid] || !isPendingMediaRequest(r) {
					continue
				}
				uname := fmt.Sprintf("User #%d", uid)
				if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
					uname = m.Username
				}
				yr := 0
				if r.Year != nil {
					yr = *r.Year
				}
				pendingMediaReqs = append(pendingMediaReqs, HouseholdPendingMediaRequest{
					ID:        r.ID,
					UserID:    uid,
					Username:  uname,
					Title:     strings.TrimSpace(r.Title),
					MediaType: strings.TrimSpace(r.MediaType),
					Year:      yr,
					CreatedAt: r.CreatedAt,
				})
			}
		}
	}

	// Needs Attention operational alerts.
	alerts := make([]HouseholdAlert, 0)
	failedPasses := 0
	for _, tp := range st.ListTimedPasses(scope.bin.ID) {
		if tp.Status == store.TimedPassStatusFailed || strings.TrimSpace(tp.RevertError) != "" {
			failedPasses++
		}
	}
	if failedPasses > 0 {
		alerts = append(alerts, HouseholdAlert{
			ID:       "failed-passes",
			Kind:     "failed_pass",
			Severity: "error",
			Title:    fmt.Sprintf("%d temporary access pass%s need attention", failedPasses, pluralSuffix(failedPasses, "", "es")),
			Detail:   "An expired temporary pass could not be reverted automatically. Check Temporary Access under Members.",
			Action:   "open_passes",
		})
	}
	pendingCleanups := st.ListPendingMirrorCleanups(scope.bin.ID)
	if len(pendingCleanups) > 0 {
		alerts = append(alerts, HouseholdAlert{
			ID:       "mirror-cleanups",
			Kind:     "mirror_cleanup",
			Severity: "warning",
			Title:    fmt.Sprintf("%d shared collection cleanup%s pending", len(pendingCleanups), pluralSuffix(len(pendingCleanups), "", "s")),
			Detail:   "Old mirrored shelves are queued for automatic cleanup on the next sync.",
			Action:   "open_collections",
		})
	}
	if anyHistoryDegraded {
		detail := "Watch-time history from Silo could not be loaded completely, so some remaining allowances are marked unknown."
		if firstHistoryErr != "" {
			detail = fmt.Sprintf("Watch-time history is incomplete (%s), so some remaining allowances cannot be confirmed.", firstHistoryErr)
		}
		alerts = append(alerts, HouseholdAlert{
			ID:       "history-degraded",
			Kind:     "history_degraded",
			Severity: "warning",
			Title:    "Allowance telemetry is temporarily degraded",
			Detail:   detail,
			Action:   "open_time_controls",
		})
	}
	if viewerRole == "admin" || viewerRole == store.ManagerRoleFull {
		ph := s.PersistenceHealth()
		if ph.AuditWriteFailures > 0 || ph.MaintenanceWriteFailures > 0 {
			alerts = append(alerts, HouseholdAlert{
				ID:       "persistence-warning",
				Kind:     "persistence_warning",
				Severity: "warning",
				Title:    "Storage durability warning",
				Detail:   "Recent background state or audit writes encountered an error. Check server storage health.",
			})
		}
	}

	svcStatus := s.buildHouseholdServiceStatus(st, scope.bin.ID, now)
	return HouseholdSummary{
		BinID:       scope.bin.ID,
		BinName:     scope.bin.Name,
		BinRevision: scope.bin.Revision,
		ObservedAt:  now,
		Freshness:   freshness,
		ViewerRole:  viewerRole,
		ReadOnly:    readOnly,
		Capabilities: HouseholdCapabilities{
			CanOperateDaily:        canOperateDaily,
			CanManageStructure:     canManageStructure,
			CanStopStreams:         canStopStreams,
			FinishEpisodeSupported: s.PlaybackAdmissionSupported(),
		},
		ServiceStatus:    &svcStatus,
		MovieNights:      activeMovieNightsForBin(scope.bin, now),
		FinishExceptions: activeFinishExceptionsForBin(scope.bin, now),
		People:           people,
		PendingApprovals: HouseholdPendingApprovals{
			PendingCount:  len(pendingAsks) + len(pendingMediaReqs),
			Asks:          pendingAsks,
			MediaRequests: pendingMediaReqs,
		},
		NeedsAttention: alerts,
		Capacity: HouseholdCapacitySummary{
			ActiveStreams:       sessStats.poolActiveStreams,
			MaxStreams:          scope.parent.GroupMaxStreams,
			ActiveTranscodes:    sessStats.poolActiveTranscodes,
			MaxTranscodes:       scope.parent.GroupMaxTranscodes,
			PausedStreams:       sessStats.poolPausedStreams,
			AllocatedStreams:    allocStreams,
			AllocatedTranscodes: allocTranscodes,
			MemberCount:         len(scope.members),
			MaxAccounts:         scope.bin.MaxAccounts,
			StreamPriority:      scope.parent.StreamPriority,
			EvictionPolicy:      scope.parent.GroupEvictionPolicy,
		},
	}, nil
}

func pluralSuffix(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// ExecuteHouseholdQuickAction applies an idempotent, profile-scoped daily
// action ("add_time", "pause", or "unpause") strictly to one person/profile
// without mutating shared rules or affecting siblings on the same account.
func (s *Service) ExecuteHouseholdQuickAction(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in HouseholdQuickActionInput,
) (HouseholdQuickActionResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return HouseholdQuickActionResult{}, err
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "add_time", "pause", "unpause":
	default:
		return HouseholdQuickActionResult{}, errBadRequest("action must be one of add_time, pause, or unpause.")
	}

	if action == "pause" || action == "unpause" {
		if !viewer.Admin && !scope.bin.AllowStopStreams {
			return HouseholdQuickActionResult{}, errForbidden("Live Stream Controls are disabled for this Bin.")
		}
		if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Pausing or unpausing playback"); err != nil {
			return HouseholdQuickActionResult{}, err
		}
	}

	if in.UserID <= 0 {
		return HouseholdQuickActionResult{}, errBadRequest("user_id is required.")
	}
	member, err := scope.assertMemberInBin(in.UserID)
	if err != nil {
		return HouseholdQuickActionResult{}, err
	}

	// Validate profile ownership freshly against Silo.
	profs, profErr := cl.ListUserProfiles(ctx, member.NumericID())
	pid := strings.TrimSpace(in.ProfileID)
	var matchedProf *siloclient.UserProfile
	if pid != "" {
		if profErr != nil {
			return HouseholdQuickActionResult{}, errBadRequest("Unable to verify selected profile for this member.")
		}
		for i := range profs {
			if profs[i].ID == pid {
				cp := profs[i]
				matchedProf = &cp
				break
			}
		}
		if matchedProf == nil {
			return HouseholdQuickActionResult{}, errBadRequest("Selected profile does not belong to that Bin member.")
		}
	} else if len(profs) == 1 {
		// Single-profile account: keep target user-scoped when profile_id omitted,
		// while preserving display metadata.
		cp := profs[0]
		matchedProf = &cp
	}

	// Enforce protected co-manager guard (blocks mutating co-managers' accounts
	// or adult/primary profiles; allows profile-scoped actions on child profiles).
	targetProfForAuth := matchedProf
	if pid == "" {
		targetProfForAuth = nil
	}
	if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), targetProfForAuth) {
		return HouseholdQuickActionResult{}, errForbidden("You cannot perform quick actions on a protected Bin Manager.")
	}

	now := s.now().UTC()
	targetKey := store.PersonTargetKey(member.NumericID(), pid)
	sharedAccount := len(profs) > 1
	displayName := strings.TrimSpace(member.Username)
	if matchedProf != nil && strings.TrimSpace(matchedProf.Name) != "" {
		displayName = strings.TrimSpace(matchedProf.Name)
	}
	if displayName == "" {
		displayName = fmt.Sprintf("Member #%d", member.NumericID())
	}

	opID := strings.TrimSpace(in.OperationID)
	if len(opID) > 120 {
		opID = opID[:120]
	}
	if opID == "" {
		opID = store.NewOperationID()
	}

	// Helper to build a fresh authoritative HouseholdPersonCard after any state view.
	buildCard := func(binSnapshot store.Bin, sessions []siloclient.PlaybackSession, sessionsOK bool) HouseholdPersonCard {
		localScope := *scope
		localScope.bin = binSnapshot
		rules := st.ListTimeRules(binSnapshot.ID)
		fallbackTZ := householdDefaultTimezone(rules)
		var liveSec map[string]float64
		if sessionsOK {
			liveSec = s.observeLiveSessions(sessions, now)
		} else {
			liveSec = s.snapshotLiveSessions()
		}
		loader := s.newHistoryLoader(ctx, cl)
		baseEvals := make([]ruleEval, 0, len(rules))
		for _, r := range rules {
			if !r.Enabled {
				continue
			}
			if !ruleMatchesTarget(r, &localScope, member.NumericID(), pid) {
				continue
			}
			baseEvals = append(baseEvals, s.evaluateRuleWithOptions(ctx, r, &localScope, sessions, liveSec, loader, now, false))
		}
		sessStats := computeHouseholdSessionStats(&localScope, sessions)
		canStop := viewer.Admin || binSnapshot.AllowStopStreams
		freshness := PolicyFreshnessLive
		if !sessionsOK {
			freshness = PolicyFreshnessDegraded
		}
		var cardProf *siloclient.UserProfile
		if pid != "" {
			cardProf = matchedProf
		} else if matchedProf != nil && len(profs) == 1 {
			cardProf = matchedProf
		}
		return buildHouseholdPersonCard(
			&localScope, viewer, true, canStop,
			member, cardProf, sharedAccount, baseEvals, fallbackTZ,
			sessStats, sessionsOK, freshness, now, s.currentTerms(),
		)
	}

	// Idempotency check: duplicate taps with the same operation_id return the
	// already-committed result without double-granting or re-mutating state.
	opCutoff := now.Add(-24 * time.Hour)
	for i := len(scope.bin.RecentQuickOps) - 1; i >= 0; i-- {
		rec := scope.bin.RecentQuickOps[i]
		if rec.OperationID == opID && !rec.CreatedAt.Before(opCutoff) {
			sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
			card := buildCard(scope.bin, sessions, sessErr == nil)
			return HouseholdQuickActionResult{
				Person:             card,
				AffectedScopeLabel: rec.AffectedScopeLabel,
				Message:            rec.Message,
				Caveat:             rec.Caveat,
				OperationID:        opID,
				Deduplicated:       true,
			}, nil
		}
	}

	// Validate action parameters.
	minutes := in.Minutes
	note := strings.TrimSpace(in.Note)
	if len(note) > 200 {
		note = strings.TrimSpace(note[:200])
	}
	switch action {
	case "add_time":
		if minutes == 0 {
			minutes = 15
		}
		if minutes < -1440 || minutes > 1440 {
			return HouseholdQuickActionResult{}, errBadRequest("minutes must be between -1440 and +1440.")
		}
	case "pause":
		if minutes == 0 {
			minutes = 30
		}
		if minutes < -1 || minutes > 10080 {
			return HouseholdQuickActionResult{}, errBadRequest("pause minutes must be -1 (until resumed) or between 1 and 10080.")
		}
	}

	// Resolve effective household timezone for this person.
	rules := st.ListTimeRules(scope.bin.ID)
	fallbackTZ := householdDefaultTimezone(rules)
	personRules := make([]ruleEval, 0)
	for _, r := range rules {
		if r.Enabled && ruleMatchesTarget(r, scope, member.NumericID(), pid) {
			personRules = append(personRules, ruleEval{rule: r})
		}
	}
	personTZ := resolveEffectiveTimezone(personRules, fallbackTZ)
	loc := loadRuleLocation(personTZ)
	todayStr := now.In(loc).Format("2006-01-02")

	var pauseUntil time.Time
	if action == "pause" {
		if minutes < 0 {
			pauseUntil = now.AddDate(100, 0, 0)
		} else {
			pauseUntil = now.Add(time.Duration(minutes) * time.Minute)
		}
	}

	var affectedScopeLabel string
	if pid != "" {
		affectedScopeLabel = fmt.Sprintf("%s only (other Bin members unchanged)", displayName)
	} else {
		affectedScopeLabel = fmt.Sprintf("%s's account only (other Bin members unchanged)", displayName)
	}

	var message string
	switch action {
	case "add_time":
		if minutes > 0 {
			message = fmt.Sprintf("Added %s for %s only (other Bin members unchanged).", formatDurationHM(minutes), displayName)
		} else {
			message = fmt.Sprintf("Removed %s for %s only (other Bin members unchanged).", formatDurationHM(-minutes), displayName)
		}
	case "pause":
		if minutes < 0 {
			message = fmt.Sprintf("Paused %s until resumed (other Bin members unchanged).", displayName)
		} else {
			message = fmt.Sprintf("Paused %s until %s (other Bin members unchanged).", displayName, formatTransitionLabel(pauseUntil, now, loc))
		}
	case "unpause":
		message = fmt.Sprintf("Resumed playback for %s.", displayName)
	}

	applyToBin := func(b *store.Bin) {
		store.PruneBinPersonOverrides(b, now)
		switch action {
		case "add_time":
			if b.PersonBonuses == nil {
				b.PersonBonuses = make(map[string]map[string]int)
			}
			if b.PersonBonuses[targetKey] == nil {
				b.PersonBonuses[targetKey] = make(map[string]int)
			}
			next := b.PersonBonuses[targetKey][todayStr] + minutes
			if next < -1440 {
				next = -1440
			} else if next > 1440 {
				next = 1440
			}
			if next == 0 {
				delete(b.PersonBonuses[targetKey], todayStr)
				if len(b.PersonBonuses[targetKey]) == 0 {
					delete(b.PersonBonuses, targetKey)
				}
			} else {
				b.PersonBonuses[targetKey][todayStr] = next
			}
		case "pause":
			if b.PersonFreezes == nil {
				b.PersonFreezes = make(map[string]store.PersonFreeze)
			}
			b.PersonFreezes[targetKey] = store.PersonFreeze{
				UserID:        member.NumericID(),
				Until:         pauseUntil.UTC(),
				Reason:        note,
				ActorUsername: viewer.UserName,
				CreatedAt:     now,
				OperationID:   opID,
			}
		case "unpause":
			if b.PersonFreezes != nil {
				delete(b.PersonFreezes, targetKey)
				if len(b.PersonFreezes) == 0 {
					b.PersonFreezes = nil
				}
			}
		}
	}

	// Fetch live sessions once to evaluate post-action policy caveat and apply
	// any live stream termination/toast cleanly.
	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	sessionsOK := sessErr == nil

	// Preview post-mutation card in memory so Caveat is accurate and stored in
	// RecentQuickOps inside the single atomic Bin write.
	previewBin := scope.bin
	if scope.bin.PersonBonuses != nil {
		cp := make(map[string]map[string]int, len(scope.bin.PersonBonuses))
		for k, inner := range scope.bin.PersonBonuses {
			m2 := make(map[string]int, len(inner))
			for d, v := range inner {
				m2[d] = v
			}
			cp[k] = m2
		}
		previewBin.PersonBonuses = cp
	}
	if scope.bin.PersonFreezes != nil {
		cp := make(map[string]store.PersonFreeze, len(scope.bin.PersonFreezes))
		for k, v := range scope.bin.PersonFreezes {
			cp[k] = v
		}
		previewBin.PersonFreezes = cp
	}
	applyToBin(&previewBin)

	// On pause, compute active sessions excluding sessions we are about to stop.
	sessionsAfter := sessions
	if action == "pause" && sessionsOK && (viewer.Admin || scope.bin.AllowStopStreams) {
		sessionsAfter = make([]siloclient.PlaybackSession, 0, len(sessions))
		for _, sess := range sessions {
			if sess.NumericUserID() == member.NumericID() && (pid == "" || strings.TrimSpace(sess.ProfileID) == pid) {
				continue
			}
			sessionsAfter = append(sessionsAfter, sess)
		}
	}

	previewCard := buildCard(previewBin, sessionsAfter, sessionsOK)
	caveat := ""
	if action == "add_time" && previewCard.EffectivePolicy != nil {
		switch previewCard.EffectivePolicy.ReasonCode {
		case PolicyReasonBedtime, PolicyReasonFrozen, PolicyReasonAccountDisabled, PolicyReasonPoolFull:
			caveat = previewCard.EffectivePolicy.ExtraTimeCaveat
		}
	} else if action == "unpause" && previewCard.EffectivePolicy != nil && previewCard.EffectivePolicy.ReasonCode == PolicyReasonFrozen {
		terms := s.currentTerms()
		caveat = fmt.Sprintf("A shared time rule pause is still active. Unpause that rule under Members → %s if needed.", terms.Schedules)
	}

	// Commit mutation + idempotency record atomically (bumps Bin.Revision).
	updatedBin, err := st.UpdateBin(binID, func(b *store.Bin) error {
		applyToBin(b)
		b.RecentQuickOps = append(b.RecentQuickOps, store.QuickActionOpRecord{
			OperationID:        opID,
			TargetKey:          targetKey,
			Action:             action,
			Minutes:            minutes,
			AffectedScopeLabel: affectedScopeLabel,
			Message:            message,
			Caveat:             caveat,
			CreatedAt:          now,
		})
		if len(b.RecentQuickOps) > 100 {
			b.RecentQuickOps = b.RecentQuickOps[len(b.RecentQuickOps)-100:]
		}
		return nil
	})
	if err != nil {
		return HouseholdQuickActionResult{}, err
	}

	// Apply live session side effects strictly for matching sessions of this person.
	if sessionsOK && (viewer.Admin || updatedBin.AllowStopStreams) {
		switch action {
		case "pause":
			if s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) {
				reason := fmt.Sprintf("Playback paused for %s", displayName)
				if minutes > 0 {
					reason = fmt.Sprintf("Playback paused for %s until %s", displayName, formatTransitionLabel(pauseUntil, now, loc))
				}
				if note != "" {
					reason += " (" + note + ")"
				}
				for _, sess := range sessions {
					if sess.SessionID == "" || sess.NumericUserID() != member.NumericID() {
						continue
					}
					if pid != "" && strings.TrimSpace(sess.ProfileID) != pid {
						continue
					}
					_ = cl.TerminateSession(ctx, sess.SessionID, reason, viewer.UserID)
				}
			}
		case "add_time":
			s.clearPersonSessionWarnings(member.NumericID(), pid, sessions)
			if s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) {
				var toastMsg string
				if minutes > 0 {
					toastMsg = fmt.Sprintf("+%s added for %s!", formatDurationHM(minutes), displayName)
				} else {
					toastMsg = fmt.Sprintf("Watch time adjusted by %s for %s.", formatDurationHM(-minutes), displayName)
				}
				if note != "" {
					toastMsg += " (" + note + ")"
				}
				for _, sess := range sessions {
					if sess.SessionID == "" || sess.NumericUserID() != member.NumericID() {
						continue
					}
					if pid != "" && strings.TrimSpace(sess.ProfileID) != pid {
						continue
					}
					_ = cl.MessageSessionTitled(ctx, sess.SessionID, s.currentTerms().ManagerRole, toastMsg, viewer.UserID)
				}
			}
		}
	}

	s.invalidateReadCache()

	detail := fmt.Sprintf("%s [op:%s]", message, opID)
	if note != "" {
		detail = fmt.Sprintf("%s Note: %s [op:%s]", message, note, opID)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   opID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "household.quick_" + action,
		Target:        displayName,
		Detail:        detail,
	})

	finalCard := buildCard(updatedBin, sessionsAfter, sessionsOK)
	return HouseholdQuickActionResult{
		Person:             finalCard,
		AffectedScopeLabel: affectedScopeLabel,
		Message:            message,
		Caveat:             caveat,
		OperationID:        opID,
		Deduplicated:       false,
	}, nil
}
