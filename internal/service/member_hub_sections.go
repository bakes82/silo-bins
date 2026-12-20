package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-14: Sectioned, Fast My Bin Endpoints ---

type MemberQuickCapabilities struct {
	CanAskExtraTime    bool     `json:"can_ask_extra_time"`
	ExtraTimeCaveat    string   `json:"extra_time_caveat,omitempty"`
	CanAskTitlePass    bool     `json:"can_ask_title_pass"`
	CanRedeemTimeBank  bool     `json:"can_redeem_time_bank"`
	CanRequestReward   bool     `json:"can_request_reward"`
	RewardPresets      []string `json:"reward_presets,omitempty"`
	RedeemStepMinutes  int      `json:"redeem_step_minutes,omitempty"`
	BankBalanceMinutes int      `json:"bank_balance_minutes,omitempty"`
}

type MyBinStatusView struct {
	Bin              BinSummary              `json:"bin"`
	ManagerNames     []string                `json:"manager_names"`
	HelperNames      []string                `json:"helper_names,omitempty"`
	Member           siloclient.AdminUser    `json:"member"`
	SubGroupName     string                  `json:"sub_group_name"`
	ProfileID        string                  `json:"profile_id,omitempty"`
	ProfileName      string                  `json:"profile_name,omitempty"`
	IsPrimaryProfile bool                    `json:"is_primary_profile"`
	IsChildProfile   bool                    `json:"is_child_profile"`
	ServiceStatus    *HouseholdServiceStatus `json:"service_status,omitempty"`
	EffectivePolicy  *EffectivePolicyStatus  `json:"effective_policy,omitempty"`
	TimeStatuses     []MemberTimeStatus      `json:"time_statuses"`
	TimeBank         *MemberHubTimeBankView  `json:"time_bank,omitempty"`
	QuickActions     MemberQuickCapabilities `json:"quick_actions"`
	LatestReceipt    *store.DecisionReceipt  `json:"latest_receipt,omitempty"`
	MyReceipts       []store.DecisionReceipt `json:"my_receipts"`
	MyAsks           []store.MemberAsk       `json:"my_asks"`
	ActivePasses     []TimedPassView         `json:"active_passes"`
	NewThisWeek      []NewArrivalItem        `json:"new_this_week"`
	Onboarding       *MemberOnboardingView   `json:"onboarding,omitempty"`
}

type MyBinLibraryView struct {
	Bin                 BinSummary            `json:"bin"`
	Member              siloclient.AdminUser  `json:"member"`
	SubGroupName        string                `json:"sub_group_name"`
	ProfileID           string                `json:"profile_id,omitempty"`
	ProfileName         string                `json:"profile_name,omitempty"`
	IsPrimaryProfile    bool                  `json:"is_primary_profile"`
	PoolActiveStreams   int                   `json:"pool_active_streams"`
	PoolMaxStreams      int                   `json:"pool_max_streams"`
	PoolActiveTranscode int                   `json:"pool_active_transcodes"`
	PoolMaxTranscodes   int                   `json:"pool_max_transcodes"`
	Collections         []MemberHubCollection `json:"collections"`
	HomeLayoutAvailable bool                  `json:"home_layout_available"`
	HomeLayoutAppliedAt string                `json:"home_layout_applied_at,omitempty"`
	HomeLayoutSource    string                `json:"home_layout_source,omitempty"`
	HomeLayoutApplyMode string                `json:"home_layout_apply_mode,omitempty"`
	TranscodeTip        *TranscodeCoachTip    `json:"transcode_tip,omitempty"`
	Rewind              *MemberRewind         `json:"rewind,omitempty"`
}

func resolveMemberBinContext(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	viewer Viewer,
) (store.Bin, *binScope, siloclient.AdminUser, int64, map[int]string, error) {
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, nil, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, nil, err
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
			return store.Bin{}, nil, siloclient.AdminUser{}, 0, nil, err
		}
		allUsersByID[me.NumericID()] = me.Username
	}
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
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, nil, errNotFound("Your account is not assigned to a Bin.")
	}
	scope, err := buildBinScopeFromSnapshot(bin, groups, users)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, nil, err
	}
	return bin, scope, me, gid, allUsersByID, nil
}

func buildMemberQuickCapabilities(
	effPolicy EffectivePolicyStatus,
	timeStatuses []MemberTimeStatus,
	timeBank *MemberHubTimeBankView,
) MemberQuickCapabilities {
	hasBudgetRule := false
	for _, ts := range timeStatuses {
		if ts.EffectiveTodayLimitMinutes > 0 || ts.WeeklyLimitMinutes > 0 {
			hasBudgetRule = true
			break
		}
	}
	canAskExtraTime := false
	if effPolicy.Status == PolicyStatusBlocked {
		canAskExtraTime = effPolicy.ExtraTimeHelps
	} else if hasBudgetRule {
		canAskExtraTime = true
	}

	canRedeem := false
	canRequestReward := false
	var rewardPresets []string
	step := 15
	balance := 0
	if timeBank != nil && timeBank.Enabled {
		canRequestReward = true
		rewardPresets = timeBank.RewardNotePresets
		step = timeBank.RedeemStepMins
		if step <= 0 {
			step = 15
		}
		balance = timeBank.BalanceMinutes
		canRedeem = balance >= step && len(timeBank.EligibleRules) > 0 && !(effPolicy.Status == PolicyStatusBlocked && !effPolicy.ExtraTimeHelps)
	}

	return MemberQuickCapabilities{
		CanAskExtraTime:    canAskExtraTime,
		ExtraTimeCaveat:    effPolicy.ExtraTimeCaveat,
		CanAskTitlePass:    true,
		CanRedeemTimeBank:  canRedeem,
		CanRequestReward:   canRequestReward,
		RewardPresets:      rewardPresets,
		RedeemStepMinutes:  step,
		BankBalanceMinutes: balance,
	}
}

// GetMyBinStatus returns the lightweight landing payload for simplified My Bin
// WITHOUT triggering the 30-day playback history scan used for Rewind/Transcode tips.
func (s *Service) GetMyBinStatus(ctx context.Context, viewer Viewer) (MyBinStatusView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MyBinStatusView{}, err
	}
	bin, scope, me, gid, allUsersByID, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MyBinStatusView{}, err
	}

	var sessions []siloclient.PlaybackSession
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, _, sessErr = s.listSessionsByScope(ctx, cl)
	} else {
		sessErr = errors.New("sessions summary scope not granted")
	}
	activeStreams := 0
	for _, sess := range sessions {
		if scope.memberIDSet[sess.NumericUserID()] {
			activeStreams++
		}
	}

	managerNames := make([]string, 0, len(bin.ManagerUserIDs))
	helperNames := make([]string, 0, len(bin.ManagerUserIDs))
	for _, mid := range bin.ManagerUserIDs {
		name := allUsersByID[mid]
		if name == "" {
			if m, ok := scope.memberByID[mid]; ok {
				name = m.Username
			}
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

	actingProf, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)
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

	timeBank := s.buildMemberHubTimeBank(st, bin, me, gid, strings.TrimSpace(actingProf.ID), isPrimaryProfile)
	myAsks := listMemberAsksForViewer(bin, viewer.UserID, isPrimaryProfile, scopedProfileID)
	myReceipts := listMemberReceiptsForViewer(bin, viewer.UserID, isPrimaryProfile, scopedProfileID)
	var latestReceipt *store.DecisionReceipt
	if len(myReceipts) > 0 {
		cp := myReceipts[0]
		latestReceipt = &cp
	}
	memberOnboarding := buildMemberOnboardingView(bin, viewer.UserID, gid, grp.Name)
	var newThisWeek []NewArrivalItem
	if s.hasScope(ctx, siloclient.ScopeAdminUsersCatalogRead) {
		newThisWeek = fetchNewInBinThisWeek(ctx, cl, viewer.UserID, actingProf.ID, now, 16)
	}
	quickActions := buildMemberQuickCapabilities(effPolicy, timeStatuses, timeBank)
	svcStatus := s.buildHouseholdServiceStatus(st, bin.ID, now)

	profileName := strings.TrimSpace(actingProf.Name)
	if profileName == "" {
		profileName = me.Username
	}

	return MyBinStatusView{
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
		ManagerNames:     managerNames,
		HelperNames:      helperNames,
		Member:           me,
		SubGroupName:     grp.Name,
		ProfileID:        strings.TrimSpace(actingProf.ID),
		ProfileName:      profileName,
		IsPrimaryProfile: isPrimaryProfile,
		IsChildProfile:   actingProf.IsChild,
		ServiceStatus:    &svcStatus,
		EffectivePolicy:  &effPolicy,
		TimeStatuses:     timeStatuses,
		TimeBank:         timeBank,
		QuickActions:     quickActions,
		LatestReceipt:    latestReceipt,
		MyReceipts:       myReceipts,
		MyAsks:           myAsks,
		ActivePasses:     activePasses,
		NewThisWeek:      newThisWeek,
		Onboarding:       &memberOnboarding,
	}, nil
}

// GetMyBinLibrary lazy-loads Shared Collections, Home Screen recommendation,
// pool/quota metrics, Direct Play tips, and 30-day Rewind history ONLY when
// the member opens the secondary "Library & Details" tab.
func (s *Service) GetMyBinLibrary(ctx context.Context, viewer Viewer) (MyBinLibraryView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MyBinLibraryView{}, err
	}
	bin, scope, me, gid, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MyBinLibraryView{}, err
	}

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

	actingProf, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)
	grp := scope.groupByID[gid]
	now := s.now().UTC()

	cols := make([]MemberHubCollection, 0)
	if s.hasScope(ctx, siloclient.ScopeAdminUsersCollections) {
		for _, col := range st.ListCollections(bin.ID) {
			isSourceProf := col.SourceCollectionID != "" && col.SourceUserID == viewer.UserID &&
				((col.SourceProfileID != "" && actingProf.ID == col.SourceProfileID) || (col.SourceProfileID == "" && actingProf.IsPrimary))
			if !isSourceProf && !collectionTargetsProfile(col, me, actingProf) {
				continue
			}
			synced := 0
			if isSourceProf {
				synced = len(col.ItemIDs)
			} else if actingProf.ID != "" {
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
			cols = append(cols, MemberHubCollection{
				ID:          col.ID,
				Title:       col.Title,
				Description: col.Description,
				SyncedItems: synced,
				TotalItems:  len(col.ItemIDs),
			})
		}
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

	profileName := strings.TrimSpace(actingProf.Name)
	if profileName == "" {
		profileName = me.Username
	}

	return MyBinLibraryView{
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
		Member:              me,
		SubGroupName:        grp.Name,
		ProfileID:           strings.TrimSpace(actingProf.ID),
		ProfileName:         profileName,
		IsPrimaryProfile:    isPrimaryProfile,
		PoolActiveStreams:   activeStreams,
		PoolMaxStreams:      scope.parent.GroupMaxStreams,
		PoolActiveTranscode: activeTranscodes,
		PoolMaxTranscodes:   scope.parent.GroupMaxTranscodes,
		Collections:         cols,
		HomeLayoutAvailable: canHomeSections && bin.AllowHomeLayout && hasHome && len(effHome.Rows) > 0,
		HomeLayoutAppliedAt: homeLayoutAppliedAt,
		HomeLayoutSource:    homeLayoutSource,
		HomeLayoutApplyMode: homeLayoutApplyMode,
		TranscodeTip:        transcodeTip,
		Rewind:              memberRewind,
	}, nil
}
