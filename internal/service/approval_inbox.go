package service

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-04: Shared Household Approval Inbox, Decision Receipts & In-App Notifications ---

type HouseholdInboxItem struct {
	ID                 string                 `json:"id"`
	ItemKind           string                 `json:"item_kind"` // "extra_time_ask" | "title_pass_ask" | "reward_request_ask" | "media_request"
	Status             string                 `json:"status"`    // "pending" | "approved" | "preapproved" | "declined" | "cancelled"
	Title              string                 `json:"title"`
	Subtitle           string                 `json:"subtitle,omitempty"`
	RequesterUserID    int                    `json:"requester_user_id"`
	RequesterUsername  string                 `json:"requester_username"`
	ProfileID          string                 `json:"profile_id,omitempty"`
	ProfileName        string                 `json:"profile_name,omitempty"`
	Note               string                 `json:"note,omitempty"`
	RequestedMinutes   int                    `json:"requested_minutes,omitempty"`
	DurationHours      int                    `json:"duration_hours,omitempty"`
	RewardPresetLabel  string                 `json:"reward_preset_label,omitempty"`
	ApprovedMinutes    int                    `json:"approved_minutes,omitempty"`
	CreditedMinutes    int                    `json:"credited_minutes,omitempty"`
	CurrentBankBalance int                    `json:"current_bank_balance,omitempty"`
	MaxBankBalance     int                    `json:"max_bank_balance,omitempty"`
	ContentRating      string                 `json:"content_rating,omitempty"`
	MediaType          string                 `json:"media_type,omitempty"`
	MediaYear          int                    `json:"media_year,omitempty"`
	CreatedAt          string                 `json:"created_at"`
	CanDecide          bool                   `json:"can_decide"`
	Receipt            *store.DecisionReceipt `json:"receipt,omitempty"`
	Ask                *store.MemberAsk       `json:"ask,omitempty"`
	MediaRequest       *BinRequestView        `json:"media_request,omitempty"`
}

type HouseholdInboxView struct {
	BinID          string                  `json:"bin_id"`
	ModerationMode string                  `json:"moderation_mode"` // "direct" | "two_stage_preapproval"
	PendingCount   int                     `json:"pending_count"`
	PendingAsks    int                     `json:"pending_asks"`
	PendingMedia   int                     `json:"pending_media"`
	ResolvedCount  int                     `json:"resolved_count"`
	Items          []HouseholdInboxItem    `json:"items"`
	Receipts       []store.DecisionReceipt `json:"receipts"`
}

type NotificationFeedItem struct {
	store.InAppNotification
	BinName string `json:"bin_name,omitempty"`
}

type NotificationFeedView struct {
	UnreadCount int                    `json:"unread_count"`
	Items       []NotificationFeedItem `json:"items"`
}

func askReceiptKind(askKind string) string {
	switch askKind {
	case store.MemberAskKindTitlePass:
		return store.ReceiptItemKindTitlePassAsk
	case store.MemberAskKindRewardRequest:
		return store.ReceiptItemKindRewardRequestAsk
	default:
		return store.ReceiptItemKindExtraTimeAsk
	}
}

func findApprovalReceipt(bin store.Bin, itemKind, itemID string) (store.DecisionReceipt, bool) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return store.DecisionReceipt{}, false
	}
	for _, r := range bin.ApprovalReceipts {
		if r.ItemID == itemID && (itemKind == "" || r.ItemKind == itemKind) {
			return r, true
		}
	}
	return store.DecisionReceipt{}, false
}

func synthesizeReceiptFromAsk(ask store.MemberAsk, terms ...store.TerminologyTerms) store.DecisionReceipt {
	t := resolveTermsOrDefault(terms...)
	dec := store.ReceiptDecisionDeclined
	eff := "Declined"
	stillEff := false
	if ask.Status == store.MemberAskStatusApproved {
		dec = store.ReceiptDecisionApproved
		stillEff = true
		switch ask.Kind {
		case store.MemberAskKindExtraTime:
			target := strings.TrimSpace(ask.ProfileName)
			if target == "" {
				target = ask.Username
			}
			eff = fmt.Sprintf("+%dm added for %s", ask.RequestedMinutes, target)
		case store.MemberAskKindRewardRequest:
			target := strings.TrimSpace(ask.ProfileName)
			if target == "" {
				target = ask.Username
			}
			eff = fmt.Sprintf("+%dm credited to %s's %s", ask.CreditedMinutes, target, t.TimeBank)
		default:
			eff = fmt.Sprintf("%dh %s granted for %q", max(ask.DurationHours, 24), t.PassSingular, ask.MediaTitle)
		}
	}
	decidedAt := ask.CreatedAt
	if ask.ResolvedAt != nil && !ask.ResolvedAt.IsZero() {
		decidedAt = *ask.ResolvedAt
	}
	return store.DecisionReceipt{
		ID:                "rcpt_" + ask.ID,
		ItemKind:          askReceiptKind(ask.Kind),
		ItemID:            ask.ID,
		Subject:           formatMemberAskSummary(ask),
		TargetUserID:      ask.UserID,
		TargetUsername:    ask.Username,
		TargetProfileID:   ask.ProfileID,
		TargetProfileName: ask.ProfileName,
		Decision:          dec,
		DecidedByUserID:   ask.ResolvedByUserID,
		DecidedByUsername: ask.ResolvedByUsername,
		DecidedAt:         decidedAt.UTC(),
		ReplyNote:         ask.ManagerNote,
		EffectiveResult:   eff,
		Caveat:            ask.Caveat,
		StillEffective:    stillEff,
	}
}

func formatAlreadyDecidedMessage(receipt store.DecisionReceipt) string {
	verb := "decided"
	switch receipt.Decision {
	case store.ReceiptDecisionApproved:
		verb = "approved"
	case store.ReceiptDecisionPreapproved:
		verb = "pre-approved"
	case store.ReceiptDecisionDeclined:
		verb = "declined"
	case store.ReceiptDecisionCancelled:
		verb = "cancelled"
	}
	actor := strings.TrimSpace(receipt.DecidedByUsername)
	if actor == "" {
		actor = "another Bin Manager"
	}
	if !receipt.DecidedAt.IsZero() {
		return fmt.Sprintf("Already %s by %s at %s.", verb, actor, receipt.DecidedAt.UTC().Format("3:04 PM UTC"))
	}
	return fmt.Sprintf("Already %s by %s.", verb, actor)
}

func errAlreadyDecidedConflict(receipt store.DecisionReceipt) error {
	return errConflictWithPayload(formatAlreadyDecidedMessage(receipt), map[string]any{
		"already_decided": true,
		"receipt":         receipt,
	})
}

func memberAskEffectiveResultWithBedtime(
	scope *binScope,
	rule store.TimeRule,
	targetName string,
	appliedDelta int,
	now time.Time,
	terms ...store.TerminologyTerms,
) (effectiveResult string, caveat string) {
	t := resolveTermsOrDefault(terms...)
	if strings.TrimSpace(targetName) == "" {
		targetName = "member"
	}
	base := fmt.Sprintf("+%dm added for %s", appliedDelta, targetName)
	if len(rule.AllowedWindows) == 0 {
		return base, ""
	}
	sched := evaluateSchedule(rule.AllowedWindows, rule.Timezone, now)
	loc := loadRuleLocation(rule.Timezone)
	if !sched.InAllowedWindow {
		if sched.NextChangeAt != nil {
			openLabel := formatShortClockForHeadline(*sched.NextChangeAt, now, loc)
			cav := fmt.Sprintf("%s still blocks playback until %s", t.ScheduleClosed, openLabel)
			return fmt.Sprintf("%s (%s)", base, cav), cav
		}
		cav := fmt.Sprintf("Outside %s right now", t.Schedules)
		return fmt.Sprintf("%s (outside %s right now)", base, t.Schedules), cav
	}
	if sched.NextChangeAt != nil {
		closeLabel := formatShortClockForHeadline(*sched.NextChangeAt, now, loc)
		return fmt.Sprintf("%s (%s starts at %s)", base, t.ScheduleClosed, closeLabel), ""
	}
	return base, ""
}

// enqueueBinNotificationsPostCommit persists in-app notifications ONLY AFTER
// durable state has already committed. Notification persistence errors are
// best-effort and NEVER fail or block approvals, grants, or time enforcement.
func (s *Service) enqueueBinNotificationsPostCommit(binID string, notifications []store.InAppNotification) {
	if len(notifications) == 0 {
		return
	}
	st, _, err := s.deps()
	if err != nil || st == nil {
		return
	}
	// Filter by each recipient's preferences BEFORE acquiring the store write lock
	// inside st.UpdateBin (sync.RWMutex is not re-entrant!).
	eligible := make([]store.InAppNotification, 0, len(notifications))
	for _, n := range notifications {
		pref := st.GetUserNotificationPrefs(n.RecipientUserID)
		if n.Category == store.NotificationCategoryApprovalNeeded && !pref.InAppApprovals {
			continue
		}
		if n.Category == store.NotificationCategoryRequestOutcome && !pref.RequestOutcomes {
			continue
		}
		eligible = append(eligible, n)
	}
	if len(eligible) == 0 {
		return
	}
	unlock := s.lockBin(binID)
	defer unlock()
	_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
		added := 0
		for _, n := range eligible {
			if store.EnqueueInAppNotification(p, n) {
				added++
			}
		}
		if added == 0 {
			return store.ErrNoChange
		}
		return nil
	})
}

func buildAskPendingNotifications(bin store.Bin, ask store.MemberAsk, now time.Time, terms ...store.TerminologyTerms) []store.InAppNotification {
	t := resolveTermsOrDefault(terms...)
	targetName := strings.TrimSpace(ask.ProfileName)
	if targetName == "" {
		targetName = ask.Username
	}
	var title, body, lockPreview string
	switch ask.Kind {
	case store.MemberAskKindExtraTime:
		title = fmt.Sprintf("%s asked for +%dm", targetName, ask.RequestedMinutes)
		body = fmt.Sprintf("%s requested +%dm of extra screen time in %s.", targetName, ask.RequestedMinutes, bin.Name)
		lockPreview = fmt.Sprintf("%s requested +%dm of extra screen time", targetName, ask.RequestedMinutes)
	case store.MemberAskKindRewardRequest:
		title = fmt.Sprintf("%s submitted a %s request", targetName, strings.ToLower(t.Reward))
		noteText := strings.TrimSpace(ask.RewardPresetLabel)
		if noteText == "" {
			noteText = strings.TrimSpace(ask.RequestedNote)
		}
		if noteText != "" {
			body = fmt.Sprintf("%s submitted a %s request (%q) in %s.", targetName, strings.ToLower(t.Reward), noteText, bin.Name)
		} else {
			body = fmt.Sprintf("%s submitted a %s request in %s.", targetName, strings.ToLower(t.Reward), bin.Name)
		}
		lockPreview = fmt.Sprintf("%s submitted a %s request", targetName, strings.ToLower(t.Reward))
	default:
		// Privacy-safe lock-screen preview omits private media title by default!
		title = fmt.Sprintf("%s asked for a %s", targetName, t.PassSingular)
		body = fmt.Sprintf("%s asked for a %dh %s for %q in %s.", targetName, max(ask.DurationHours, 24), t.PassSingular, ask.MediaTitle, bin.Name)
		lockPreview = fmt.Sprintf("%s requested a %s", targetName, t.PassSingular)
	}

	out := make([]store.InAppNotification, 0, len(bin.ManagerUserIDs))
	for _, mid := range bin.ManagerUserIDs {
		if mid <= 0 || mid == ask.UserID {
			continue
		}
		out = append(out, store.InAppNotification{
			BinID:             bin.ID,
			DedupeKey:         fmt.Sprintf("ask:pending:%s:%d", ask.ID, mid),
			RecipientUserID:   mid,
			RequiresRole:      store.NotificationRoleHelperOrManager,
			Category:          store.NotificationCategoryApprovalNeeded,
			Title:             title,
			Body:              body,
			LockScreenPreview: lockPreview,
			DeepLink:          fmt.Sprintf("#/bin/%s/requests?item=%s", bin.ID, ask.ID),
			ItemKind:          askReceiptKind(ask.Kind),
			ItemID:            ask.ID,
			CreatedAt:         now,
		})
	}
	return out
}

func buildOutcomeNotificationForReceipt(bin store.Bin, receipt store.DecisionReceipt, now time.Time, terms ...store.TerminologyTerms) store.InAppNotification {
	t := resolveTermsOrDefault(terms...)
	var title, lockPreview string
	switch receipt.ItemKind {
	case store.ReceiptItemKindExtraTimeAsk:
		if receipt.Decision == store.ReceiptDecisionApproved {
			title = "Extra time approved"
			lockPreview = fmt.Sprintf("Extra time approved by %s", receipt.DecidedByUsername)
		} else {
			title = "Extra time request declined"
			lockPreview = fmt.Sprintf("Extra time request declined by %s", receipt.DecidedByUsername)
		}
	case store.ReceiptItemKindTitlePassAsk:
		// Omit private title from lock-screen preview by default!
		if receipt.Decision == store.ReceiptDecisionApproved {
			title = fmt.Sprintf("%s approved", t.PassSingular)
			lockPreview = fmt.Sprintf("Your %s request was approved by %s", t.PassSingular, receipt.DecidedByUsername)
		} else {
			title = fmt.Sprintf("%s declined", t.PassSingular)
			lockPreview = fmt.Sprintf("Your %s request was declined by %s", t.PassSingular, receipt.DecidedByUsername)
		}
	case store.ReceiptItemKindRewardRequestAsk:
		if receipt.Decision == store.ReceiptDecisionApproved {
			title = fmt.Sprintf("%s request approved", t.Reward)
			lockPreview = fmt.Sprintf("Your %s request was approved by %s", strings.ToLower(t.Reward), receipt.DecidedByUsername)
		} else {
			title = fmt.Sprintf("%s request declined", t.Reward)
			lockPreview = fmt.Sprintf("Your %s request was declined by %s", strings.ToLower(t.Reward), receipt.DecidedByUsername)
		}
	default:
		// Media request: omit private title from lock-screen preview by default!
		switch receipt.Decision {
		case store.ReceiptDecisionPreapproved:
			title = "Media request pre-approved"
			lockPreview = "Your media request was pre-approved for server admin review"
		case store.ReceiptDecisionApproved:
			title = "Media request approved"
			lockPreview = fmt.Sprintf("Your media request was approved by %s", receipt.DecidedByUsername)
		default:
			title = "Media request declined"
			lockPreview = fmt.Sprintf("Your media request was declined by %s", receipt.DecidedByUsername)
		}
	}

	body := receipt.EffectiveResult
	if strings.TrimSpace(receipt.ReplyNote) != "" {
		body += " — " + strings.TrimSpace(receipt.ReplyNote)
	}
	return store.InAppNotification{
		BinID:              bin.ID,
		DedupeKey:          fmt.Sprintf("outcome:%s:%s:%s:%d", receipt.ItemKind, receipt.ItemID, receipt.Decision, receipt.TargetUserID),
		RecipientUserID:    receipt.TargetUserID,
		RecipientProfileID: receipt.TargetProfileID,
		Category:           store.NotificationCategoryRequestOutcome,
		Title:              title,
		Body:               body,
		LockScreenPreview:  lockPreview,
		DeepLink:           fmt.Sprintf("#/my-bin?receipt=%s", receipt.ID),
		ItemKind:           receipt.ItemKind,
		ItemID:             receipt.ItemID,
		CreatedAt:          now,
	}
}

func mediaRequestInboxStatus(req siloclient.MediaRequest, receipt *store.DecisionReceipt) string {
	if receipt != nil {
		return receipt.Decision
	}
	s := strings.ToLower(strings.TrimSpace(req.State))
	if s == "" {
		s = strings.ToLower(strings.TrimSpace(req.Status))
	}
	o := strings.ToLower(strings.TrimSpace(req.Outcome))
	if s == "pending" {
		return "pending"
	}
	if s == "preapproved" || o == "preapproved" {
		return store.ReceiptDecisionPreapproved
	}
	if s == "declined" || s == "rejected" || o == "declined" || o == "rejected" {
		return store.ReceiptDecisionDeclined
	}
	if s == "approved" || s == "available" || s == "fulfilled" || s == "processing" || o == "approved" || o == "fulfilled" {
		return store.ReceiptDecisionApproved
	}
	return "pending"
}

// GetBinInbox returns the unified household approval queue merging Member Asks
// (extra time & title passes) and Silo Media Requests with durable Decision
// Receipts and moderation-mode metadata.
func (s *Service) GetBinInbox(
	ctx context.Context,
	binID string,
	typeFilter string,
	statusFilter string,
	viewer Viewer,
) (HouseholdInboxView, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return HouseholdInboxView{}, err
	}
	terms := s.currentTerms()

	readOnly := !viewer.Admin && !viewer.ProfilePrimary
	canDecideAsks := !readOnly
	canRequests := s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate)
	canDecideMedia := !readOnly && (viewer.Admin || scope.bin.AllowRequestModeration) && canRequests

	receiptByKey := make(map[string]store.DecisionReceipt, len(scope.bin.ApprovalReceipts))
	for _, r := range scope.bin.ApprovalReceipts {
		receiptByKey[r.ItemKind+":"+r.ItemID] = r
	}

	typeFilter = strings.ToLower(strings.TrimSpace(typeFilter))
	if typeFilter == "" {
		typeFilter = "all"
	}
	statusFilter = strings.ToLower(strings.TrimSpace(statusFilter))
	if statusFilter == "" {
		statusFilter = "all"
	}

	allItems := make([]HouseholdInboxItem, 0, len(scope.bin.MemberAsks)+16)
	pendingAsks := 0
	pendingMedia := 0
	resolvedCount := 0

	// 1. Member Asks (extra_time + title_pass)
	for _, rawAsk := range scope.bin.MemberAsks {
		ask := cloneMemberAsk(rawAsk)
		kind := askReceiptKind(ask.Kind)
		var rcptPtr *store.DecisionReceipt
		if r, ok := receiptByKey[kind+":"+ask.ID]; ok {
			cp := r
			rcptPtr = &cp
		} else if ask.Status != store.MemberAskStatusPending {
			cp := synthesizeReceiptFromAsk(ask, terms)
			rcptPtr = &cp
		}

		stLabel := ask.Status
		if stLabel == store.MemberAskStatusPending {
			pendingAsks++
		} else {
			resolvedCount++
		}

		title := formatMemberAskSummary(ask)
		subtitle := ""
		if ask.Kind == store.MemberAskKindExtraTime && strings.TrimSpace(ask.TargetRuleName) != "" {
			subtitle = ask.TargetRuleName
		} else if ask.Kind == store.MemberAskKindTitlePass && strings.TrimSpace(ask.ContentRating) != "" {
			subtitle = "Rated " + ask.ContentRating
		}
		if ask.Caveat != "" {
			if subtitle != "" {
				subtitle += " · "
			}
			subtitle += ask.Caveat
		}

		askCopy := ask
		curBankBal := 0
		maxBankBal := 0
		if ask.Kind == store.MemberAskKindRewardRequest {
			bank := scope.bin.TimeBanks[ask.UserID]
			isPrim := ask.IsPrimaryProfile || strings.TrimSpace(ask.ProfileID) == ""
			curBankBal = getProfileScopedBankBalance(bank, ask.ProfileID, isPrim)
			maxBankBal = scope.bin.TimeBankConfig.MaxBankBalanceMins
			if maxBankBal <= 0 {
				maxBankBal = 180
			}
			if subtitle == "" {
				subtitle = fmt.Sprintf("%s: %dm / %dm cap", terms.TimeBank, curBankBal, maxBankBal)
			}
		}
		allItems = append(allItems, HouseholdInboxItem{
			ID:                 ask.ID,
			ItemKind:           kind,
			Status:             stLabel,
			Title:              title,
			Subtitle:           subtitle,
			RequesterUserID:    ask.UserID,
			RequesterUsername:  ask.Username,
			ProfileID:          ask.ProfileID,
			ProfileName:        ask.ProfileName,
			Note:               ask.Note,
			RequestedMinutes:   ask.RequestedMinutes,
			DurationHours:      ask.DurationHours,
			RewardPresetLabel:  ask.RewardPresetLabel,
			ApprovedMinutes:    ask.ApprovedMinutes,
			CreditedMinutes:    ask.CreditedMinutes,
			CurrentBankBalance: curBankBal,
			MaxBankBalance:     maxBankBal,
			ContentRating:      ask.ContentRating,
			MediaType:          ask.MediaType,
			MediaYear:          ask.MediaYear,
			CreatedAt:          ask.CreatedAt.UTC().Format(time.RFC3339),
			CanDecide:          canDecideAsks && stLabel == store.MemberAskStatusPending,
			Receipt:            rcptPtr,
			Ask:                &askCopy,
		})
	}

	// 2. Silo Media Requests for members of this Bin
	if canRequests {
		if reqs, rErr := cl.ListRequests(ctx); rErr == nil {
			for _, r := range reqs {
				m, ok := scope.memberByID[r.NumericUserID()]
				if !ok {
					continue
				}
				var rcptPtr *store.DecisionReceipt
				if rcpt, found := receiptByKey[store.ReceiptItemKindMediaRequest+":"+r.ID]; found {
					cp := rcpt
					rcptPtr = &cp
				}
				stLabel := mediaRequestInboxStatus(r, rcptPtr)
				if stLabel == "pending" {
					pendingMedia++
				} else {
					resolvedCount++
				}
				yr := 0
				if r.Year != nil {
					yr = *r.Year
				}
				prog, followers := formatBinRequestProgressForManager(scope.bin, r, rcptPtr, terms)
				reqView := BinRequestView{
					MediaRequest:      r,
					RequesterUsername: m.Username,
					Progress:          &prog,
					FollowerCount:     followers,
				}
				subtitle := strings.TrimSpace(r.MediaType)
				if yr > 0 {
					if subtitle != "" {
						subtitle += fmt.Sprintf(" (%d)", yr)
					} else {
						subtitle = fmt.Sprintf("%d", yr)
					}
				}
				allItems = append(allItems, HouseholdInboxItem{
					ID:                r.ID,
					ItemKind:          store.ReceiptItemKindMediaRequest,
					Status:            stLabel,
					Title:             strings.TrimSpace(r.Title),
					Subtitle:          subtitle,
					RequesterUserID:   m.NumericID(),
					RequesterUsername: m.Username,
					ProfileID:         strings.TrimSpace(r.RequestedByProfileID),
					Note:              strings.TrimSpace(r.OutcomeReason),
					MediaType:         strings.TrimSpace(r.MediaType),
					MediaYear:         yr,
					CreatedAt:         strings.TrimSpace(r.CreatedAt),
					CanDecide:         canDecideMedia && stLabel == "pending",
					Receipt:           rcptPtr,
					MediaRequest:      &reqView,
				})
			}
		}
	}

	// Filter items cleanly
	filtered := make([]HouseholdInboxItem, 0, len(allItems))
	for _, item := range allItems {
		switch typeFilter {
		case "asks":
			if item.ItemKind != store.ReceiptItemKindExtraTimeAsk &&
				item.ItemKind != store.ReceiptItemKindTitlePassAsk &&
				item.ItemKind != store.ReceiptItemKindRewardRequestAsk {
				continue
			}
		case "media", "media_requests":
			if item.ItemKind != store.ReceiptItemKindMediaRequest {
				continue
			}
		}
		switch statusFilter {
		case "pending":
			if item.Status != "pending" {
				continue
			}
		case "resolved":
			if item.Status == "pending" {
				continue
			}
		}
		filtered = append(filtered, item)
	}

	sort.Slice(filtered, func(i, j int) bool {
		pi := filtered[i].Status == "pending"
		pj := filtered[j].Status == "pending"
		if pi != pj {
			return pi
		}
		ti := filtered[i].CreatedAt
		tj := filtered[j].CreatedAt
		if !pi {
			if filtered[i].Receipt != nil && !filtered[i].Receipt.DecidedAt.IsZero() {
				ti = filtered[i].Receipt.DecidedAt.UTC().Format(time.RFC3339)
			}
			if filtered[j].Receipt != nil && !filtered[j].Receipt.DecidedAt.IsZero() {
				tj = filtered[j].Receipt.DecidedAt.UTC().Format(time.RFC3339)
			}
		}
		if ti != tj {
			return ti > tj
		}
		return filtered[i].ID < filtered[j].ID
	})

	receipts := slices.Clone(scope.bin.ApprovalReceipts)
	if receipts == nil {
		receipts = []store.DecisionReceipt{}
	}

	return HouseholdInboxView{
		BinID:          scope.bin.ID,
		ModerationMode: scope.bin.EffectiveRequestModerationMode(),
		PendingCount:   pendingAsks + pendingMedia,
		PendingAsks:    pendingAsks,
		PendingMedia:   pendingMedia,
		ResolvedCount:  resolvedCount,
		Items:          filtered,
		Receipts:       receipts,
	}, nil
}

// isNotificationAuthorizedForViewer revalidates recipient membership and role
// at read time so removed helpers or cross-Bin users NEVER see private Bin
// notifications, and secondary profiles NEVER see another profile's outcomes.
func isNotificationAuthorizedForViewer(
	bin store.Bin,
	n store.InAppNotification,
	viewer Viewer,
	memberBinID string,
	isPrimaryProfile bool,
	scopedProfileID string,
) bool {
	if n.RecipientUserID != viewer.UserID {
		return false
	}
	if n.RequiresRole == store.NotificationRoleHelperOrManager {
		if !viewer.Admin && !slices.Contains(bin.ManagerUserIDs, viewer.UserID) {
			return false
		}
		// Secondary profiles on a manager's account cannot see private adult inbox alerts.
		if !viewer.Admin && !isPrimaryProfile {
			return false
		}
		return true
	}
	// Member-facing outcome notification: user must still belong to this Bin (or be admin/manager).
	if !viewer.Admin && memberBinID != bin.ID && !slices.Contains(bin.ManagerUserIDs, viewer.UserID) {
		return false
	}
	if !isPrimaryProfile && strings.TrimSpace(n.RecipientProfileID) != "" {
		if scopedProfileID == "" || strings.TrimSpace(n.RecipientProfileID) != scopedProfileID {
			return false
		}
	}
	return true
}

func (s *Service) resolveViewerMembershipAndProfile(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	viewer Viewer,
) (memberBinID string, isPrimaryProfile bool, scopedProfileID string) {
	isPrimaryProfile = viewer.ProfilePrimary || strings.TrimSpace(viewer.ProfileID) == ""
	if !isPrimaryProfile {
		scopedProfileID = strings.TrimSpace(viewer.ProfileID)
	}
	if cl == nil {
		return "", isPrimaryProfile, scopedProfileID
	}
	actingProf, prim, scoped := resolveMemberHubActingProfile(ctx, cl, viewer)
	_ = actingProf
	isPrimaryProfile = prim
	scopedProfileID = scoped

	if me, _, err := cl.GetUser(ctx, viewer.UserID); err == nil {
		gid := me.NumericGroupID()
		var parentID int64
		if gid > 0 {
			if groups, gErr := cl.ListAccessGroups(ctx); gErr == nil {
				for _, g := range groups {
					if g.NumericID() == gid {
						parentID = g.NumericParentID()
						break
					}
				}
			}
			if bin, ok := st.FindBinByGroup(gid, parentID); ok {
				memberBinID = bin.ID
			}
		}
	}
	return memberBinID, isPrimaryProfile, scopedProfileID
}

func (s *Service) ListMyNotifications(ctx context.Context, viewer Viewer, binFilter string, unreadOnly bool) (NotificationFeedView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return NotificationFeedView{}, err
	}
	binFilter = strings.TrimSpace(binFilter)
	prefs := st.GetUserNotificationPrefs(viewer.UserID)
	memberBinID, isPrimaryProfile, scopedProfileID := s.resolveViewerMembershipAndProfile(ctx, st, cl, viewer)

	bins := st.ListBins()
	items := make([]NotificationFeedItem, 0)
	unread := 0

	for _, b := range bins {
		if binFilter != "" && b.ID != binFilter {
			continue
		}
		for _, n := range b.InAppNotifications {
			if !isNotificationAuthorizedForViewer(b, n, viewer, memberBinID, isPrimaryProfile, scopedProfileID) {
				continue
			}
			// Enforce privacy-safe lock-screen preview unless user opted in.
			if !prefs.ShowTitlePreview && strings.TrimSpace(n.LockScreenPreview) == "" {
				n.LockScreenPreview = "New Bin notification"
			}
			if n.ReadAt == nil {
				unread++
			}
			if unreadOnly && n.ReadAt != nil {
				continue
			}
			items = append(items, NotificationFeedItem{
				InAppNotification: n,
				BinName:           b.Name,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].ID < items[j].ID
	})
	if len(items) > 100 {
		items = items[:100]
	}

	return NotificationFeedView{
		UnreadCount: unread,
		Items:       items,
	}, nil
}

func (s *Service) MarkNotificationRead(ctx context.Context, viewer Viewer, notifID string) error {
	st, cl, err := s.deps()
	if err != nil {
		return err
	}
	notifID = strings.TrimSpace(notifID)
	if notifID == "" {
		return errBadRequest("Notification ID is required.")
	}
	memberBinID, isPrimaryProfile, scopedProfileID := s.resolveViewerMembershipAndProfile(ctx, st, cl, viewer)

	var targetBinID string
	for _, b := range st.ListBins() {
		for _, n := range b.InAppNotifications {
			if n.ID == notifID {
				if !isNotificationAuthorizedForViewer(b, n, viewer, memberBinID, isPrimaryProfile, scopedProfileID) {
					return errForbidden("You are not authorized to access this notification.")
				}
				targetBinID = b.ID
				break
			}
		}
		if targetBinID != "" {
			break
		}
	}
	if targetBinID == "" {
		return errNotFound("Notification not found.")
	}

	unlock := s.lockBin(targetBinID)
	defer unlock()

	now := s.now().UTC()
	_, err = st.UpdateBin(targetBinID, func(p *store.Bin) error {
		for i := range p.InAppNotifications {
			if p.InAppNotifications[i].ID != notifID {
				continue
			}
			if !isNotificationAuthorizedForViewer(*p, p.InAppNotifications[i], viewer, memberBinID, isPrimaryProfile, scopedProfileID) {
				return errForbidden("You are not authorized to access this notification.")
			}
			if p.InAppNotifications[i].ReadAt == nil {
				ts := now
				p.InAppNotifications[i].ReadAt = &ts
				return nil
			}
			return store.ErrNoChange
		}
		return store.ErrNotificationNotFound
	})
	if err == store.ErrNoChange {
		return nil
	}
	if err == store.ErrNotificationNotFound {
		return errNotFound("Notification not found.")
	}
	return err
}

func (s *Service) MarkAllNotificationsRead(ctx context.Context, viewer Viewer, binFilter string) (int, error) {
	st, cl, err := s.deps()
	if err != nil {
		return 0, err
	}
	binFilter = strings.TrimSpace(binFilter)
	memberBinID, isPrimaryProfile, scopedProfileID := s.resolveViewerMembershipAndProfile(ctx, st, cl, viewer)
	now := s.now().UTC()
	marked := 0

	for _, b := range st.ListBins() {
		if binFilter != "" && b.ID != binFilter {
			continue
		}
		hasUnread := false
		for _, n := range b.InAppNotifications {
			if n.ReadAt == nil && isNotificationAuthorizedForViewer(b, n, viewer, memberBinID, isPrimaryProfile, scopedProfileID) {
				hasUnread = true
				break
			}
		}
		if !hasUnread {
			continue
		}
		unlock := s.lockBin(b.ID)
		_, uErr := st.UpdateBin(b.ID, func(p *store.Bin) error {
			changed := 0
			for i := range p.InAppNotifications {
				if p.InAppNotifications[i].ReadAt == nil && isNotificationAuthorizedForViewer(*p, p.InAppNotifications[i], viewer, memberBinID, isPrimaryProfile, scopedProfileID) {
					ts := now
					p.InAppNotifications[i].ReadAt = &ts
					changed++
				}
			}
			if changed == 0 {
				return store.ErrNoChange
			}
			marked += changed
			return nil
		})
		unlock()
		if uErr != nil && uErr != store.ErrNoChange {
			return marked, uErr
		}
	}
	return marked, nil
}

func (s *Service) GetNotificationPreferences(_ context.Context, viewer Viewer) (store.NotificationPreferences, error) {
	st, _, err := s.deps()
	if err != nil {
		return store.NotificationPreferences{}, err
	}
	return st.GetUserNotificationPrefs(viewer.UserID), nil
}

func (s *Service) UpdateNotificationPreferences(_ context.Context, viewer Viewer, in store.NotificationPreferences) (store.NotificationPreferences, error) {
	st, _, err := s.deps()
	if err != nil {
		return store.NotificationPreferences{}, err
	}
	if strings.TrimSpace(in.QuietHoursStart) != "" {
		if _, _, _, err := parseHHMM(in.QuietHoursStart); err != nil {
			return store.NotificationPreferences{}, errBadRequest("Invalid quiet_hours_start (expected HH:MM).")
		}
	}
	if strings.TrimSpace(in.QuietHoursEnd) != "" {
		if _, _, _, err := parseHHMM(in.QuietHoursEnd); err != nil {
			return store.NotificationPreferences{}, errBadRequest("Invalid quiet_hours_end (expected HH:MM).")
		}
	}
	return st.SetUserNotificationPrefs(viewer.UserID, in)
}

// listMemberReceiptsForViewer returns profile-scoped decision receipts for My Bin.
func listMemberReceiptsForViewer(bin store.Bin, userID int, isPrimaryProfile bool, scopedProfileID string) []store.DecisionReceipt {
	profID := strings.TrimSpace(scopedProfileID)
	out := make([]store.DecisionReceipt, 0)
	for _, r := range bin.ApprovalReceipts {
		if r.TargetUserID != userID {
			continue
		}
		if !isPrimaryProfile && strings.TrimSpace(r.TargetProfileID) != "" {
			if profID == "" || strings.TrimSpace(r.TargetProfileID) != profID {
				continue
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DecidedAt.Equal(out[j].DecidedAt) {
			return out[i].DecidedAt.After(out[j].DecidedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// suppress unused import warning if http is not referenced directly in future refactors.
var _ = http.StatusConflict
