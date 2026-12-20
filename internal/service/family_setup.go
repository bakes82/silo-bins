package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-13: Guided Family Setup, Resumable Checklist & Safe Helper Invites ---

type SetupChecklistStep struct {
	Key       string `json:"key"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Completed bool   `json:"completed"`
	Optional  bool   `json:"optional,omitempty"`
}

type SetupSeatSummary struct {
	UsedAccounts    int  `json:"used_accounts"`
	PendingInvites  int  `json:"pending_invites"`
	EnabledCodeUses int  `json:"enabled_code_uses"`
	ReservedSeats   int  `json:"reserved_seats"`
	MaxAccounts     int  `json:"max_accounts"`    // 0 = unlimited
	RemainingSeats  int  `json:"remaining_seats"` // -1 = unlimited
	Unlimited       bool `json:"unlimited"`
}

type SetupProgressSummary struct {
	CompletedSteps int  `json:"completed_steps"`
	TotalSteps     int  `json:"total_steps"`
	Ready          bool `json:"ready"`
}

type BinSetupChecklistView struct {
	BinID                 string               `json:"bin_id"`
	Dismissed             bool                 `json:"dismissed"`
	NoChildRoutinesNeeded bool                 `json:"no_child_routines_needed"`
	CompletedSteps        int                  `json:"completed_steps"`
	TotalSteps            int                  `json:"total_steps"`
	Ready                 bool                 `json:"ready"`
	Steps                 []SetupChecklistStep `json:"steps"`
	SeatSummary           SetupSeatSummary     `json:"seat_summary"`
	PendingHelperInvites  int                  `json:"pending_helper_invites"`
	AdultCount            int                  `json:"adult_count"`
	ProfileCount          int                  `json:"profile_count"`
	ChildProfileCount     int                  `json:"child_profile_count"`
	UpdatedAt             *time.Time           `json:"updated_at,omitempty"`
}

type BinSetupChecklistUpdateInput struct {
	Dismissed             *bool `json:"dismissed,omitempty"`
	NoChildRoutinesNeeded *bool `json:"no_child_routines_needed,omitempty"`
	MarkRoutineReviewed   *bool `json:"mark_routine_reviewed,omitempty"`
	MarkApprovalTested    *bool `json:"mark_approval_tested,omitempty"`
}

type CompleteHelperInviteInput struct {
	UserID int `json:"user_id,omitempty"`
}

type CompleteHelperInviteResult struct {
	InviteID string `json:"invite_id"`
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Status   string `json:"status"` // "activated" | "already_activated"
}

func isRedeemedInvitationStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "accepted", "claimed", "redeemed", "completed", "used":
		return true
	default:
		return false
	}
}

// computeBinSetupProgress returns the compact 4-step readiness summary used by
// OwnerSetup without making extra per-profile Silo calls.
func computeBinSetupProgress(
	st *store.Store,
	bin store.Bin,
	members []siloclient.AdminUser,
	allUsersByID map[int]siloclient.AdminUser,
) SetupProgressSummary {
	adultsSignedIn := false
	for _, mid := range bin.ManagerUserIDs {
		if u, ok := allUsersByID[mid]; ok && u.Enabled && u.LastActiveAt != nil && strings.TrimSpace(*u.LastActiveAt) != "" {
			adultsSignedIn = true
			break
		}
	}
	// If no LastActiveAt telemetry exists yet, count an enabled non-empty manager list with active members.
	if !adultsSignedIn && len(bin.ManagerUserIDs) > 0 {
		for _, mid := range bin.ManagerUserIDs {
			for _, m := range members {
				if m.NumericID() == mid && m.Enabled && m.LastActiveAt != nil && strings.TrimSpace(*m.LastActiveAt) != "" {
					adultsSignedIn = true
					break
				}
			}
			if adultsSignedIn {
				break
			}
		}
	}

	peopleAdded := len(members) >= 2
	routineReviewed := len(bin.FamilyRoutines) > 0 ||
		len(st.ListTimeRules(bin.ID)) > 0 ||
		bin.SetupChecklist.RoutineReviewedAt != nil ||
		bin.SetupChecklist.NoChildRoutinesNeeded

	approvalTested := len(bin.ApprovalReceipts) > 0 || bin.SetupChecklist.FirstApprovalTestedAt != nil
	if !approvalTested {
		for _, a := range bin.MemberAsks {
			if a.Status != store.MemberAskStatusPending {
				approvalTested = true
				break
			}
		}
	}

	completed := 0
	if adultsSignedIn {
		completed++
	}
	if peopleAdded {
		completed++
	}
	if routineReviewed {
		completed++
	}
	if approvalTested {
		completed++
	}
	return SetupProgressSummary{
		CompletedSteps: completed,
		TotalSteps:     4,
		Ready:          completed == 4,
	}
}

func (s *Service) buildBinSetupChecklistView(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	viewer Viewer,
) BinSetupChecklistView {
	bin := scope.bin
	terms := s.currentTerms()

	// 1. Adults signed in
	managerCount := len(bin.ManagerUserIDs)
	signedInAdults := 0
	for _, mid := range bin.ManagerUserIDs {
		if mid == viewer.UserID && !viewer.Admin {
			signedInAdults++
			continue
		}
		if m, ok := scope.memberByID[mid]; ok && m.Enabled && m.LastActiveAt != nil && strings.TrimSpace(*m.LastActiveAt) != "" {
			signedInAdults++
		}
	}
	pendingHelperInvites := 0
	for _, meta := range bin.InviteMeta {
		if meta.IntendedRole == store.ManagerRoleHelper && meta.RevokedAt == nil && meta.ClaimedAt == nil {
			pendingHelperInvites++
		}
	}
	adultsDone := signedInAdults > 0 || (managerCount > 0 && viewer.Admin)
	adultsDetail := fmt.Sprintf("Assign at least one %s and have them sign in.", terms.ManagerRole)
	if adultsDone {
		if pendingHelperInvites > 0 {
			adultsDetail = fmt.Sprintf("%d manager(s) active · %d %s invite(s) pending.", max(signedInAdults, managerCount), pendingHelperInvites, terms.HelperRole)
		} else if managerCount >= 2 {
			adultsDetail = fmt.Sprintf("%d managers overseeing this %s.", managerCount, terms.GroupSingular)
		} else {
			adultsDetail = fmt.Sprintf("Primary %s signed in. You can also invite a co-manager or %s.", terms.ManagerRole, terms.HelperRole)
		}
	}

	// 2. Members & profiles added (accounts + profiles across shared logins)
	totalProfiles := 0
	childProfiles := 0
	for _, m := range scope.members {
		if profs, pErr := s.cachedListUserProfiles(ctx, cl, m.NumericID()); pErr == nil && len(profs) > 0 {
			totalProfiles += len(profs)
			for _, p := range profs {
				if p.IsChild {
					childProfiles++
				}
			}
		} else {
			totalProfiles++
		}
	}
	peopleDone := len(scope.members) >= 2 || totalProfiles >= 2
	peopleDetail := "Add shared profiles on an existing account (0 extra seats) or invite separate logins."
	if peopleDone {
		if childProfiles > 0 {
			peopleDetail = fmt.Sprintf("%d account(s) and %d total profile(s) (%d restricted).", len(scope.members), totalProfiles, childProfiles)
		} else {
			peopleDetail = fmt.Sprintf("%d account(s) and %d total profile(s).", len(scope.members), totalProfiles)
		}
	}

	// 3. Optional schedules reviewed
	routinesCount := len(bin.FamilyRoutines)
	rulesCount := len(st.ListTimeRules(bin.ID))
	routineDone := routinesCount > 0 || rulesCount > 0 || bin.SetupChecklist.RoutineReviewedAt != nil || bin.SetupChecklist.NoChildRoutinesNeeded
	routineDetail := fmt.Sprintf("Set optional %s or daily limits for selected profiles, or mark that no schedules are needed.", terms.Schedules)
	if routinesCount > 0 {
		routineDetail = fmt.Sprintf("%d %s schedule%s configured.", routinesCount, terms.Schedules, pluralSuffix(routinesCount, "", "s"))
	} else if rulesCount > 0 {
		routineDetail = fmt.Sprintf("%d %s rule%s active.", rulesCount, terms.Schedules, pluralSuffix(rulesCount, "", "s"))
	} else if bin.SetupChecklist.NoChildRoutinesNeeded {
		routineDetail = fmt.Sprintf("Marked as no %s needed for this %s.", terms.Schedules, terms.GroupSingular)
	} else if bin.SetupChecklist.RoutineReviewedAt != nil {
		routineDetail = fmt.Sprintf("%s reviewed.", terms.Schedules)
	}

	// 4. Approval workflow ready
	approvalDone := len(bin.ApprovalReceipts) > 0 || bin.SetupChecklist.FirstApprovalTestedAt != nil
	if !approvalDone {
		for _, a := range bin.MemberAsks {
			if a.Status != store.MemberAskStatusPending {
				approvalDone = true
				break
			}
		}
	}
	approvalDetail := fmt.Sprintf("Approve or decline one extra-time ask or media request so managers know how %s works.", terms.ApprovalInbox)
	if approvalDone {
		if len(bin.ApprovalReceipts) > 0 {
			approvalDetail = fmt.Sprintf("%d approval decision%s recorded with receipts.", len(bin.ApprovalReceipts), pluralSuffix(len(bin.ApprovalReceipts), "", "s"))
		} else {
			approvalDetail = fmt.Sprintf("%s workflow reviewed and ready.", terms.ApprovalInbox)
		}
	}

	steps := []SetupChecklistStep{
		{
			Key:       "adults_signed_in",
			Title:     fmt.Sprintf("%s signed in", terms.ManagerRole),
			Detail:    adultsDetail,
			Completed: adultsDone,
		},
		{
			Key:       "people_added",
			Title:     "Members & profiles added",
			Detail:    peopleDetail,
			Completed: peopleDone,
		},
		{
			Key:       "routine_reviewed",
			Title:     fmt.Sprintf("Optional %s reviewed", terms.Schedules),
			Detail:    routineDetail,
			Completed: routineDone,
			Optional:  true,
		},
		{
			Key:       "first_approval_tested",
			Title:     fmt.Sprintf("%s ready", terms.ApprovalInbox),
			Detail:    approvalDetail,
			Completed: approvalDone,
		},
	}

	completed := 0
	for _, stp := range steps {
		if stp.Completed {
			completed++
		}
	}

	// Honest live seat summary
	seatSnap, seatErr := s.getBinCommittedSeatSnapshot(ctx, cl, scope, "")
	usedAccounts := len(scope.members)
	pendingInvites := 0
	enabledCodeUses := 0
	if seatErr == nil {
		usedAccounts = seatSnap.members
		pendingInvites = seatSnap.pendingInvites
		enabledCodeUses = seatSnap.enabledCodeUses
	}
	reserved := pendingInvites + enabledCodeUses
	unlimited := bin.MaxAccounts <= 0
	remaining := -1
	if !unlimited {
		remaining = max(bin.MaxAccounts-(usedAccounts+reserved), 0)
	}

	var updatedAt *time.Time
	if !bin.SetupChecklist.UpdatedAt.IsZero() {
		t := bin.SetupChecklist.UpdatedAt.UTC()
		updatedAt = &t
	}

	return BinSetupChecklistView{
		BinID:                 bin.ID,
		Dismissed:             bin.SetupChecklist.Dismissed,
		NoChildRoutinesNeeded: bin.SetupChecklist.NoChildRoutinesNeeded,
		CompletedSteps:        completed,
		TotalSteps:            len(steps),
		Ready:                 completed == len(steps),
		Steps:                 steps,
		SeatSummary: SetupSeatSummary{
			UsedAccounts:    usedAccounts,
			PendingInvites:  pendingInvites,
			EnabledCodeUses: enabledCodeUses,
			ReservedSeats:   reserved,
			MaxAccounts:     bin.MaxAccounts,
			RemainingSeats:  remaining,
			Unlimited:       unlimited,
		},
		PendingHelperInvites: pendingHelperInvites,
		AdultCount:           managerCount,
		ProfileCount:         totalProfiles,
		ChildProfileCount:    childProfiles,
		UpdatedAt:            updatedAt,
	}
}

func (s *Service) GetBinSetupChecklist(ctx context.Context, binID string, viewer Viewer) (BinSetupChecklistView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinSetupChecklistView{}, err
	}
	return s.buildBinSetupChecklistView(ctx, st, cl, scope, viewer), nil
}

func (s *Service) UpdateBinSetupChecklist(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in BinSetupChecklistUpdateInput,
) (BinSetupChecklistView, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	// Full Manager or Server Admin ONLY.
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinSetupChecklistView{}, err
	}
	defer s.invalidateReadCache()

	now := s.now().UTC()
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if in.Dismissed != nil {
			p.SetupChecklist.Dismissed = *in.Dismissed
		}
		if in.NoChildRoutinesNeeded != nil {
			p.SetupChecklist.NoChildRoutinesNeeded = *in.NoChildRoutinesNeeded
			if *in.NoChildRoutinesNeeded {
				ts := now
				p.SetupChecklist.RoutineReviewedAt = &ts
			}
		}
		if in.MarkRoutineReviewed != nil {
			if *in.MarkRoutineReviewed {
				ts := now
				p.SetupChecklist.RoutineReviewedAt = &ts
			} else {
				p.SetupChecklist.RoutineReviewedAt = nil
			}
		}
		if in.MarkApprovalTested != nil {
			if *in.MarkApprovalTested {
				ts := now
				p.SetupChecklist.FirstApprovalTestedAt = &ts
			} else {
				p.SetupChecklist.FirstApprovalTestedAt = nil
			}
		}
		p.SetupChecklist.UpdatedAt = now
		return nil
	})
	if err != nil {
		return BinSetupChecklistView{}, err
	}
	scope.bin = updated

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "setup_checklist.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("dismissed=%v no_child_routines=%v", updated.SetupChecklist.Dismissed, updated.SetupChecklist.NoChildRoutinesNeeded),
	})

	return s.buildBinSetupChecklistView(ctx, st, cl, scope, viewer), nil
}

// verifyAndCompleteHelperInviteLocked enforces EVERY durable role-binding
// invariant before granting ManagerRoleHelper from a redeemed single-recipient
// invitation. A generic signup code, revoked/expired invite, wrong email,
// cross-Bin user, or child profile can NEVER become a Helper.
func (s *Service) verifyAndCompleteHelperInviteLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	inviteID string,
	candidateUserID int,
	viewer *Viewer,
	invs []siloclient.Invitation,
) (CompleteHelperInviteResult, error) {
	inviteID = strings.TrimSpace(inviteID)
	if inviteID == "" {
		return CompleteHelperInviteResult{}, errBadRequest("Invitation ID is required.")
	}

	bin := scope.bin
	terms := s.currentTerms()
	meta, ok := bin.InviteMeta[inviteID]
	if !ok || meta.BinID != bin.ID || meta.IntendedRole != store.ManagerRoleHelper {
		return CompleteHelperInviteResult{}, errForbidden(fmt.Sprintf("This invitation is not authorized to assign a %s role in this %s.", terms.HelperRole, terms.GroupSingular))
	}
	if meta.RevokedAt != nil {
		return CompleteHelperInviteResult{}, errForbidden("This helper invitation was revoked and cannot be claimed.")
	}
	if strings.TrimSpace(meta.TargetEmail) == "" {
		return CompleteHelperInviteResult{}, errForbidden("Helper invitation is missing a bound recipient email address.")
	}

	// Validate candidate identity & non-child adult eligibility BEFORE checking
	// redemption status so unauthorized callers (wrong email, child accounts,
	// Sub-Bin members) always receive 403 without an invitation-state oracle.
	if candidateUserID > 0 {
		cand, exists := scope.memberByID[candidateUserID]
		if !exists {
			return CompleteHelperInviteResult{}, errForbidden("Target user is not a member of this Bin.")
		}
		if !cand.Enabled {
			return CompleteHelperInviteResult{}, errForbidden("Disabled accounts cannot receive Helper authority.")
		}
		if strings.EqualFold(strings.TrimSpace(cand.Role), "admin") || cand.IsOwner {
			return CompleteHelperInviteResult{}, errForbidden("Server administrators cannot be bound via Bin Helper invitations.")
		}
		if cand.NumericGroupID() != scope.parent.NumericID() {
			return CompleteHelperInviteResult{}, errForbidden(fmt.Sprintf("%s must belong to the main %s group, not a restricted %s.", terms.HelperRole, terms.GroupSingular, terms.SubgroupSingular))
		}
		if !strings.EqualFold(strings.TrimSpace(cand.Email), strings.TrimSpace(meta.TargetEmail)) {
			return CompleteHelperInviteResult{}, errForbidden("User email does not match the intended helper invitation recipient.")
		}
		if viewer != nil && viewer.UserID == candidateUserID && !viewer.Admin && !viewer.ProfilePrimary {
			return CompleteHelperInviteResult{}, errForbidden("Only the primary profile on this account can complete a Helper handoff.")
		}
		if profs, pErr := cl.ListUserProfiles(ctx, candidateUserID); pErr == nil && len(profs) > 0 {
			if primaryProfile(profs).IsChild {
				return CompleteHelperInviteResult{}, errForbidden("Restricted profiles cannot receive Bin Helper authority.")
			}
		}
	}

	// Verify fresh invitation record from Silo.
	var matchedInv *siloclient.Invitation
	for i := range invs {
		if invs[i].ID == inviteID {
			cp := invs[i]
			matchedInv = &cp
			break
		}
	}
	if matchedInv == nil {
		return CompleteHelperInviteResult{}, errForbidden("Invitation record could not be verified on Silo.")
	}
	if matchedInv.NumericGroupID() != meta.AccessGroupID || matchedInv.NumericGroupID() != scope.parent.NumericID() {
		return CompleteHelperInviteResult{}, errForbidden("Invitation does not target this Bin's main access group.")
	}
	invStatus := strings.ToLower(strings.TrimSpace(matchedInv.Status))
	if invStatus == "revoked" || invStatus == "expired" {
		return CompleteHelperInviteResult{}, errForbidden(fmt.Sprintf("Invitation is %s and cannot grant Helper access.", invStatus))
	}
	if !isRedeemedInvitationStatus(invStatus) {
		return CompleteHelperInviteResult{}, errConflict("Invitation has not been redeemed yet.")
	}

	// Identify the candidate member strictly inside THIS Bin!
	var candidate siloclient.AdminUser
	foundCandidate := false
	if candidateUserID > 0 {
		m, exists := scope.memberByID[candidateUserID]
		if !exists {
			return CompleteHelperInviteResult{}, errForbidden("Target user is not a member of this Bin.")
		}
		candidate = m
		foundCandidate = true
	} else {
		for _, m := range scope.members {
			if strings.EqualFold(strings.TrimSpace(m.Email), strings.TrimSpace(meta.TargetEmail)) {
				candidate = m
				foundCandidate = true
				break
			}
		}
	}
	if !foundCandidate {
		return CompleteHelperInviteResult{}, errForbidden("No verified member in this Bin matches the invited recipient.")
	}

	uid := candidate.NumericID()
	if meta.ClaimedAt != nil {
		if meta.ClaimedByUserID == uid {
			return CompleteHelperInviteResult{
				InviteID: inviteID,
				UserID:   uid,
				Username: candidate.Username,
				Role:     store.ManagerRoleHelper,
				Status:   "already_activated",
			}, nil
		}
		return CompleteHelperInviteResult{}, errForbidden("This helper invitation was already claimed by another user.")
	}

	if !candidate.Enabled {
		return CompleteHelperInviteResult{}, errForbidden("Disabled accounts cannot receive Helper authority.")
	}
	if strings.EqualFold(strings.TrimSpace(candidate.Role), "admin") || candidate.IsOwner {
		return CompleteHelperInviteResult{}, errForbidden("Server administrators cannot be bound via Bin Helper invitations.")
	}
	if !strings.EqualFold(strings.TrimSpace(candidate.Email), strings.TrimSpace(meta.TargetEmail)) {
		return CompleteHelperInviteResult{}, errForbidden("User email does not match the intended helper invitation recipient.")
	}
	if candidate.NumericGroupID() != scope.parent.NumericID() {
		return CompleteHelperInviteResult{}, errForbidden(fmt.Sprintf("%s must belong to the main %s group, not a restricted %s.", terms.HelperRole, terms.GroupSingular, terms.SubgroupSingular))
	}

	// Verify candidate is NOT a restricted profile / restricted-only account!
	if viewer != nil && viewer.UserID == uid && !viewer.Admin {
		if !viewer.ProfilePrimary {
			return CompleteHelperInviteResult{}, errForbidden("Only the primary profile on this account can complete a Helper handoff.")
		}
	}
	profs, pErr := cl.ListUserProfiles(ctx, uid)
	if pErr == nil && len(profs) > 0 {
		prim := primaryProfile(profs)
		if prim.IsChild {
			return CompleteHelperInviteResult{}, errForbidden("Restricted profiles cannot receive Bin Helper authority.")
		}
		if viewer != nil && viewer.UserID == uid && strings.TrimSpace(viewer.ProfileID) != "" {
			for _, p := range profs {
				if p.ID == strings.TrimSpace(viewer.ProfileID) && p.IsChild {
					return CompleteHelperInviteResult{}, errForbidden("Restricted profiles cannot claim Bin Helper authority.")
				}
			}
		}
	}

	now := s.now().UTC()
	actorUID := uid
	actorName := candidate.Username
	if viewer != nil && viewer.UserID > 0 {
		actorUID = viewer.UserID
		if strings.TrimSpace(viewer.UserName) != "" {
			actorName = viewer.UserName
		}
	}

	updated, err := st.UpdateBin(bin.ID, func(p *store.Bin) error {
		curMeta, ok := p.InviteMeta[inviteID]
		if !ok || curMeta.RevokedAt != nil || curMeta.IntendedRole != store.ManagerRoleHelper {
			return errForbidden("Helper invitation is no longer valid.")
		}
		if curMeta.ClaimedAt != nil && curMeta.ClaimedByUserID != uid {
			return errForbidden("Helper invitation was already claimed.")
		}
		if !slices.Contains(p.ManagerUserIDs, uid) {
			p.ManagerUserIDs = append(p.ManagerUserIDs, uid)
			if p.ManagerRoles == nil {
				p.ManagerRoles = make(map[int]string)
			}
			// NEVER elevate to "manager" or "admin" from an invitation!
			p.ManagerRoles[uid] = store.ManagerRoleHelper
		} else if p.ManagerRoles != nil && !p.IsFullManager(uid) {
			p.ManagerRoles[uid] = store.ManagerRoleHelper
		}
		ts := now
		curMeta.ClaimedAt = &ts
		curMeta.ClaimedByUserID = uid
		p.InviteMeta[inviteID] = curMeta
		return nil
	})
	if err != nil {
		return CompleteHelperInviteResult{}, err
	}
	scope.bin = updated

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         bin.ID,
		ActorUserID:   actorUID,
		ActorUsername: actorName,
		Action:        "invite.complete_helper",
		Target:        candidate.Username,
		Detail:        fmt.Sprintf("Verified redeemed invitation %s and assigned %s role", inviteID, terms.HelperRole),
	})

	return CompleteHelperInviteResult{
		InviteID: inviteID,
		UserID:   uid,
		Username: candidate.Username,
		Role:     store.ManagerRoleHelper,
		Status:   "activated",
	}, nil
}

// CompleteHelperInvite explicitly finalizes a redeemed role-bound Adult Helper
// invitation. Callable by a Full Manager / Server Admin for the Bin OR by the
// redeemed adult recipient themselves (primary non-child profile only).
func (s *Service) CompleteHelperInvite(
	ctx context.Context,
	binID, inviteID string,
	viewer Viewer,
	in CompleteHelperInviteInput,
) (CompleteHelperInviteResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, err := s.deps()
	if err != nil {
		return CompleteHelperInviteResult{}, err
	}
	bin, err := st.GetBin(binID)
	if err != nil {
		return CompleteHelperInviteResult{}, errNotFound("Bin not found.")
	}
	scope, err := loadBinScope(ctx, cl, bin)
	if err != nil {
		return CompleteHelperInviteResult{}, err
	}

	// Determine authorization mode: Full Manager / Admin OR the redeemed self-claimant.
	isFullMgrOrAdmin := viewer.Admin || (bin.IsFullManager(viewer.UserID) && viewer.ProfilePrimary)
	targetUID := in.UserID
	if !isFullMgrOrAdmin {
		// Non-manager caller may ONLY attempt to claim for themselves (and must be in this Bin!).
		if targetUID != 0 && targetUID != viewer.UserID {
			return CompleteHelperInviteResult{}, errForbidden("You are not authorized to complete another person's helper invitation.")
		}
		if _, inBin := scope.memberByID[viewer.UserID]; !inBin {
			return CompleteHelperInviteResult{}, errForbidden("You are not a member of this Bin.")
		}
		targetUID = viewer.UserID
	}

	if err := s.requireScope(ctx, siloclient.ScopeAdminInvitations, "Helper invitations"); err != nil {
		return CompleteHelperInviteResult{}, err
	}
	invs, err := cl.ListInvitations(ctx)
	if err != nil {
		return CompleteHelperInviteResult{}, err
	}

	defer s.invalidateReadCache()
	return s.verifyAndCompleteHelperInviteLocked(ctx, st, cl, scope, inviteID, targetUID, &viewer, invs)
}

// reconcilePendingHelperInvitesLocked checks for any unclaimed helper-bound
// invitations on scope.bin that have been redeemed in Silo and safely promotes
// the verified adult recipient to Helper. Caller must hold s.lockBin(scope.bin.ID).
func (s *Service) reconcilePendingHelperInvitesLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
) int {
	if st == nil || cl == nil || scope == nil || len(scope.bin.InviteMeta) == 0 {
		return 0
	}
	if !s.hasScope(ctx, siloclient.ScopeAdminInvitations) {
		return 0
	}
	pendingIDs := make([]string, 0)
	for id, meta := range scope.bin.InviteMeta {
		if meta.IntendedRole == store.ManagerRoleHelper && meta.RevokedAt == nil && meta.ClaimedAt == nil {
			pendingIDs = append(pendingIDs, id)
		}
	}
	if len(pendingIDs) == 0 {
		return 0
	}
	invs, err := cl.ListInvitations(ctx)
	if err != nil {
		return 0
	}
	activated := 0
	for _, id := range pendingIDs {
		res, vErr := s.verifyAndCompleteHelperInviteLocked(ctx, st, cl, scope, id, 0, nil, invs)
		if vErr == nil && res.Status == "activated" {
			activated++
		}
	}
	return activated
}
