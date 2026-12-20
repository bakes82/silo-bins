package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-17: Operational Household Activity Feed & Safe Compensating Actions ---

const (
	defaultActivityFeedLimit = 25
	maxActivityFeedLimit     = 100
	activityUndoRememberTTL  = 10 * time.Minute
	maxActivityUndoEntries   = 500
)

type HouseholdActivityEvent struct {
	ID                string `json:"id"`
	OperationID       string `json:"operation_id,omitempty"`
	Category          string `json:"category"` // "time" | "pause" | "approval" | "pass" | "shelf" | "member" | "household"
	ActorUserID       int    `json:"actor_user_id,omitempty"`
	ActorUsername     string `json:"actor_username"`
	TargetUserID      int    `json:"target_user_id,omitempty"`
	TargetProfileID   string `json:"target_profile_id,omitempty"`
	TargetDisplayName string `json:"target_display_name"`
	Summary           string `json:"summary"`
	Detail            string `json:"detail,omitempty"`
	Timestamp         string `json:"timestamp"`
	Status            string `json:"status"` // "active" | "completed" | "expired" | "revoked" | "declined" | "failed" | "needs_attention"
	StatusLabel       string `json:"status_label"`
	ExpiresAt         string `json:"expires_at,omitempty"`
	CanUndo           bool   `json:"can_undo"`
	UndoAction        string `json:"undo_action,omitempty"` // "end_freeze" | "revoke_pass"
	UndoLabel         string `json:"undo_label,omitempty"`  // "End pause" | "Revoke pass"
}

type HouseholdOperationalSummary struct {
	ApprovalsCount      int `json:"approvals_count"`
	ExtraTimeCount      int `json:"extra_time_count"`
	PausesCount         int `json:"pauses_count"`
	PassesGrantedCount  int `json:"passes_granted_count"`
	NeedsAttentionCount int `json:"needs_attention_count"`
}

type HouseholdActivityFeedView struct {
	BinID         string                      `json:"bin_id"`
	Events        []HouseholdActivityEvent    `json:"events"`
	NextCursor    string                      `json:"next_cursor,omitempty"`
	HasMore       bool                        `json:"has_more"`
	WeeklySummary HouseholdOperationalSummary `json:"weekly_summary"`
}

type HouseholdActivityUndoInput struct {
	ExpectedOperationID string `json:"expected_operation_id,omitempty"`
}

type HouseholdActivityUndoResult struct {
	EventID       string `json:"event_id"`
	UndoAction    string `json:"undo_action"`
	Undone        bool   `json:"undone"`
	AlreadyUndone bool   `json:"already_undone,omitempty"`
	Message       string `json:"message"`
}

type projectedActivityItem struct {
	event HouseholdActivityEvent
	ts    time.Time
}

func encodeActivityCursor(ts time.Time, id string) string {
	raw := ts.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeActivityCursor(cursor string) (time.Time, string, error) {
	rawBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return time.Time{}, "", errBadRequest("Invalid activity feed cursor.")
	}
	tsStr, id, ok := strings.Cut(string(rawBytes), "|")
	if !ok || strings.TrimSpace(id) == "" {
		return time.Time{}, "", errBadRequest("Invalid activity feed cursor.")
	}
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		return time.Time{}, "", errBadRequest("Invalid activity feed cursor.")
	}
	return ts.UTC(), id, nil
}

func extractOpIDFromDetail(detail string) string {
	idx := strings.LastIndex(detail, "[op:")
	if idx < 0 {
		return ""
	}
	rest := detail[idx+4:]
	end := strings.IndexByte(rest, ']')
	if end <= 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func stripOpTagFromDetail(detail string) string {
	idx := strings.LastIndex(detail, "[op:")
	if idx < 0 {
		return strings.TrimSpace(detail)
	}
	return strings.TrimSpace(detail[:idx])
}

func safeActorLabel(name string) string {
	n := strings.TrimSpace(name)
	if n == "" {
		return "Bin Manager"
	}
	switch strings.ToLower(n) {
	case "timed-passes":
		return "Automatic pass timer"
	case "time-controls":
		return "Screen-time rules"
	case "request-rules":
		return "Auto-approval rules"
	case "lifecycle":
		return "Account lifecycle"
	case "reconciler":
		return "Automatic sync"
	default:
		return n
	}
}

func (s *Service) recordRecentActivityUndo(binID, eventID, expectedOpID string) {
	key := binID + "|" + eventID + "|" + strings.TrimSpace(expectedOpID)
	now := s.now().UTC()
	s.activityUndoMu.Lock()
	defer s.activityUndoMu.Unlock()
	if s.recentActivityUndos == nil {
		s.recentActivityUndos = make(map[string]time.Time)
	}
	cutoff := now.Add(-activityUndoRememberTTL)
	if len(s.recentActivityUndos) >= maxActivityUndoEntries {
		for k, ts := range s.recentActivityUndos {
			if ts.Before(cutoff) {
				delete(s.recentActivityUndos, k)
			}
		}
		if len(s.recentActivityUndos) >= maxActivityUndoEntries {
			s.recentActivityUndos = make(map[string]time.Time)
		}
	}
	s.recentActivityUndos[key] = now
	// Also record without expectedOpID so duplicate click without opID is idempotent.
	s.recentActivityUndos[binID+"|"+eventID+"|"] = now
}

func (s *Service) wasRecentlyUndoneActivity(binID, eventID, expectedOpID string) bool {
	now := s.now().UTC()
	s.activityUndoMu.Lock()
	defer s.activityUndoMu.Unlock()
	if s.recentActivityUndos == nil {
		return false
	}
	for _, k := range []string{
		binID + "|" + eventID + "|" + strings.TrimSpace(expectedOpID),
		binID + "|" + eventID + "|",
	} {
		if ts, ok := s.recentActivityUndos[k]; ok {
			if now.Sub(ts) <= activityUndoRememberTTL {
				return true
			}
			delete(s.recentActivityUndos, k)
		}
	}
	return false
}

func parsePersonFreezeKey(targetKey string) (isProfile bool, profileID string, userID int) {
	if strings.HasPrefix(targetKey, "profile:") {
		return true, strings.TrimPrefix(targetKey, "profile:"), 0
	}
	if strings.HasPrefix(targetKey, "user:") {
		uid, _ := strconv.Atoi(strings.TrimPrefix(targetKey, "user:"))
		return false, "", uid
	}
	return false, "", 0
}

func translateAuditEntryToActivity(entry store.AuditEntry, terms ...store.TerminologyTerms) (category, summary, detail, status, statusLabel string, include bool) {
	t := resolveTermsOrDefault(terms...)
	action := strings.ToLower(strings.TrimSpace(entry.Action))
	actor := safeActorLabel(entry.ActorUsername)
	target := strings.TrimSpace(entry.Target)
	cleanDetail := stripOpTagFromDetail(entry.Detail)

	// Exclude pure viewing/device telemetry or raw IP alerts so operational
	// household activity stays strictly separated from viewing history / Insights.
	switch action {
	case "device.new_login", "session.watched", "playback.history":
		return "", "", "", "", "", false
	}

	status = "completed"
	statusLabel = "Completed"

	switch action {
	case "household.quick_add_time":
		category = "time"
		if cleanDetail != "" {
			summary = fmt.Sprintf("%s: %s", actor, cleanDetail)
		} else {
			summary = fmt.Sprintf("%s adjusted screen time for %s", actor, target)
		}
		return category, summary, "", status, statusLabel, true

	case "household.quick_pause":
		category = "pause"
		summary = fmt.Sprintf("%s paused playback for %s", actor, target)
		return category, summary, cleanDetail, "expired", "Ended", true

	case "household.quick_unpause":
		category = "pause"
		summary = fmt.Sprintf("%s resumed playback for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "activity.undo_pause":
		category = "pause"
		summary = fmt.Sprintf("%s ended a playback pause for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "time_rule.bonus":
		category = "time"
		summary = fmt.Sprintf("%s updated today's watch time on %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "time_rule.freeze":
		category = "pause"
		if strings.Contains(strings.ToLower(cleanDetail), "unfroze") || strings.Contains(strings.ToLower(cleanDetail), "cleared") {
			summary = fmt.Sprintf("%s ended a pause on %s", actor, target)
		} else {
			summary = fmt.Sprintf("%s paused %s", actor, target)
		}
		return category, summary, cleanDetail, status, statusLabel, true

	case "time_rule.create", "time_rule.update", "time_rule.delete":
		category = "time"
		verb := "updated"
		if strings.HasSuffix(action, ".create") {
			verb = "created"
		} else if strings.HasSuffix(action, ".delete") {
			verb = "removed"
		}
		summary = fmt.Sprintf("%s %s watch-time rule %q", actor, verb, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "routine.create", "routine.update", "routine.delete", "family_routine.create", "family_routine.update", "family_routine.delete":
		category = "time"
		verb := "updated"
		if strings.HasSuffix(action, ".create") {
			verb = "created"
		} else if strings.HasSuffix(action, ".delete") {
			verb = "removed"
		}
		summary = fmt.Sprintf("%s %s %s %q", actor, verb, t.Schedules, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "routine_exception.create":
		category = "time"
		summary = fmt.Sprintf("%s scheduled %s %q", actor, t.DateException, target)
		return category, summary, cleanDetail, status, "Scheduled", true

	case "routine_exception.cancel":
		category = "time"
		summary = fmt.Sprintf("%s ended %s %q", actor, t.DateException, target)
		return category, summary, cleanDetail, "revoked", "Ended", true

	case "finish_exception.create":
		category = "time"
		summary = fmt.Sprintf("%s allowed %s to finish current episode", actor, target)
		return category, summary, cleanDetail, status, "Active", true

	case "finish_exception.revoke":
		category = "time"
		summary = fmt.Sprintf("%s revoked finish-current-item exception for %s", actor, target)
		return category, summary, cleanDetail, "revoked", "Revoked", true

	case "finish_exception.consumed":
		category = "time"
		summary = fmt.Sprintf("Finish-current-item exception completed for %s", target)
		return category, summary, cleanDetail, "completed", "Completed", true

	case "movie_night.start":
		category = "pass"
		summary = fmt.Sprintf("%s started %s for %q", actor, t.GroupWatchPass, target)
		return category, summary, cleanDetail, status, "Started", true

	case "movie_night.cancel":
		category = "pass"
		summary = fmt.Sprintf("%s ended %s for %q", actor, t.GroupWatchPass, target)
		return category, summary, cleanDetail, "revoked", "Ended", true

	case "support_report.submit":
		category = "household"
		summary = fmt.Sprintf("%s submitted a redacted playback help report", target)
		return category, summary, cleanDetail, status, "Submitted", true

	case "member_ask.create":
		category = "approval"
		summary = fmt.Sprintf("%s sent a %s request", target, t.GroupSingular)
		return category, summary, cleanDetail, status, "Requested", true

	case "member_ask.cancel":
		category = "approval"
		summary = fmt.Sprintf("%s cancelled a pending request", actor)
		return category, summary, cleanDetail, "completed", "Cancelled", true

	case "member_ask.approve":
		category = "approval"
		summary = fmt.Sprintf("%s approved a request for %s", actor, target)
		return category, summary, cleanDetail, status, "Approved", true

	case "member_ask.decline":
		category = "approval"
		summary = fmt.Sprintf("%s declined a request for %s", actor, target)
		return category, summary, cleanDetail, "declined", "Declined", true

	case "request.approve", "request.auto_approve":
		category = "approval"
		summary = fmt.Sprintf("%s approved media request %q", actor, target)
		return category, summary, cleanDetail, status, "Approved", true

	case "request.decline", "request.auto_decline":
		category = "approval"
		summary = fmt.Sprintf("%s declined media request %q", actor, target)
		return category, summary, cleanDetail, "declined", "Declined", true

	case "pass.create":
		category = "pass"
		summary = fmt.Sprintf("%s granted %s for %s", actor, t.PassSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "pass.revoke":
		category = "pass"
		summary = fmt.Sprintf("%s revoked %s for %s", actor, t.PassSingular, target)
		return category, summary, cleanDetail, "revoked", "Revoked", true

	case "pass.expire":
		category = "pass"
		summary = fmt.Sprintf("%s expired for %s", t.PassSingular, target)
		return category, summary, cleanDetail, "expired", "Expired", true

	case "shelf.share", "collection.share", "collection.create", "collection.update":
		category = "shelf"
		summary = fmt.Sprintf("%s shared %s %q", actor, t.CollectionSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "collection.unshare", "collection.delete":
		category = "shelf"
		summary = fmt.Sprintf("%s removed %s %q", actor, t.CollectionSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "home_layout.save", "home_layout.push", "home_layout.scope_save", "home_layout.scope_delete":
		category = "shelf"
		summary = fmt.Sprintf("%s updated the Home screen layout for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.create":
		category = "member"
		summary = fmt.Sprintf("%s added %s member %s", actor, t.GroupSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.update":
		category = "member"
		summary = fmt.Sprintf("%s updated account settings for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.delete":
		category = "member"
		summary = fmt.Sprintf("%s removed %s member %s", actor, t.GroupSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.lifecycle":
		category = "member"
		summary = fmt.Sprintf("%s updated %s expiry for %s", actor, t.GuestPass, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.session_revoke", "member.sign_out_all":
		category = "member"
		summary = fmt.Sprintf("%s signed out devices for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.self_stop_session":
		category = "member"
		summary = fmt.Sprintf("%s stopped their own playback", actor)
		return category, summary, cleanDetail, status, statusLabel, true

	case "member.self_session_revoke", "member.self_sign_out_others":
		category = "member"
		summary = fmt.Sprintf("%s signed out their own device", actor)
		return category, summary, cleanDetail, status, statusLabel, true

	case "invite.create", "invite.revoke", "invite_code.create", "invite_code.delete":
		category = "member"
		summary = fmt.Sprintf("%s updated %s invitations for %s", actor, t.GroupSingular, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "manager.add", "manager.remove", "manager.role_update":
		category = "household"
		summary = fmt.Sprintf("%s updated %s roles for %s", actor, t.ManagerRole, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "session.stop":
		category = "pause"
		summary = fmt.Sprintf("%s stopped an active stream for %s", actor, target)
		return category, summary, cleanDetail, status, statusLabel, true

	case "session.message", "broadcast.send":
		category = "household"
		summary = fmt.Sprintf("%s sent %s message to %s", actor, t.Broadcast, target)
		return category, summary, cleanDetail, status, statusLabel, true

	default:
		// Humanize any other action cleanly — NEVER leak raw dot-separated audit codes!
		prettyAction := strings.ReplaceAll(strings.ReplaceAll(action, ".", " "), "_", " ")
		if prettyAction == "" {
			prettyAction = fmt.Sprintf("updated %s settings", t.GroupSingular)
		}
		category = "household"
		if target != "" {
			summary = fmt.Sprintf("%s %s (%s)", actor, prettyAction, target)
		} else {
			summary = fmt.Sprintf("%s %s", actor, prettyAction)
		}
		return category, summary, cleanDetail, status, statusLabel, true
	}
}

// GetHouseholdActivityFeed projects a correlated, cursor-paginated operational
// activity feed for a Bin strictly separated from Owner Delegated Audit and
// from viewing history / Insights analytics.
func (s *Service) GetHouseholdActivityFeed(
	ctx context.Context,
	binID string,
	limit int,
	cursor string,
	viewer Viewer,
) (HouseholdActivityFeedView, error) {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, false)
	if err != nil {
		return HouseholdActivityFeedView{}, err
	}
	terms := s.currentTerms()

	if limit <= 0 {
		limit = defaultActivityFeedLimit
	}
	if limit > maxActivityFeedLimit {
		limit = maxActivityFeedLimit
	}

	var cursorTS time.Time
	var cursorID string
	hasCursor := false
	if strings.TrimSpace(cursor) != "" {
		var cErr error
		cursorTS, cursorID, cErr = decodeActivityCursor(cursor)
		if cErr != nil {
			return HouseholdActivityFeedView{}, cErr
		}
		hasCursor = true
	}

	now := s.now().UTC()
	readOnly := !viewer.Admin && !viewer.ProfilePrimary
	canStop := viewer.Admin || scope.bin.AllowStopStreams
	tz := householdDefaultTimezone(st.ListTimeRules(scope.bin.ID))
	loc := loadRuleLocation(tz)

	// Build lightweight profile display name lookup ONLY when needed for active person freezes.
	profileByID := make(map[string]siloclient.UserProfile)
	if len(scope.bin.PersonFreezes) > 0 {
		userIDsNeeded := make(map[int]bool)
		for key, fr := range scope.bin.PersonFreezes {
			isProf, _, _ := parsePersonFreezeKey(key)
			if isProf && fr.UserID > 0 {
				userIDsNeeded[fr.UserID] = true
			}
		}
		for uid := range userIDsNeeded {
			if profs, pErr := s.cachedListUserProfiles(ctx, cl, uid); pErr == nil {
				for _, p := range profs {
					profileByID[p.ID] = p
				}
			}
		}
	}

	items := make([]projectedActivityItem, 0, 64)
	seenOpIDs := make(map[string]bool)
	seenAskIDs := make(map[string]bool)
	seenPassIDs := make(map[string]bool)
	activeRuleFreezeIDs := make(map[string]bool)

	// 1. Active Person Freezes (reversible via safe compensating "end_freeze")
	for targetKey, fr := range scope.bin.PersonFreezes {
		if fr.Until.IsZero() || !now.Before(fr.Until) {
			continue
		}
		isProf, pid, uidFromKey := parsePersonFreezeKey(targetKey)
		uid := fr.UserID
		if uid <= 0 {
			uid = uidFromKey
		}
		targetDisplay := ""
		var targetProfPtr *siloclient.UserProfile
		if isProf {
			if p, ok := profileByID[pid]; ok {
				cp := p
				targetProfPtr = &cp
				targetDisplay = strings.TrimSpace(p.Name)
			}
		}
		if targetDisplay == "" {
			if m, ok := scope.memberByID[uid]; ok {
				targetDisplay = m.Username
			} else {
				targetDisplay = "Bin member"
			}
		}
		actor := safeActorLabel(fr.ActorUsername)
		untilLabel := "until resumed"
		if fr.Until.Year() < 2100 {
			untilLabel = "until " + formatTransitionLabel(fr.Until, now, loc)
		}
		summary := fmt.Sprintf("%s paused %s (%s)", actor, targetDisplay, untilLabel)
		detail := strings.TrimSpace(fr.Reason)

		canUndo := !readOnly && canStop && (uid <= 0 || canQuickActOnTarget(viewer, scope.bin, uid, targetProfPtr))
		ts := fr.CreatedAt.UTC()
		if ts.IsZero() {
			ts = now
		}
		if fr.OperationID != "" {
			seenOpIDs[fr.OperationID] = true
		}
		ev := HouseholdActivityEvent{
			ID:                "pfreeze:" + targetKey,
			OperationID:       fr.OperationID,
			Category:          "pause",
			ActorUsername:     actor,
			TargetUserID:      uid,
			TargetProfileID:   pid,
			TargetDisplayName: targetDisplay,
			Summary:           summary,
			Detail:            detail,
			Timestamp:         ts.Format(time.RFC3339),
			Status:            "active",
			StatusLabel:       "Still active",
			ExpiresAt:         fr.Until.UTC().Format(time.RFC3339),
			CanUndo:           canUndo,
		}
		if canUndo {
			ev.UndoAction = "end_freeze"
			ev.UndoLabel = "End pause"
		}
		items = append(items, projectedActivityItem{event: ev, ts: ts})
	}

	// 2. Active Time-Rule Freezes (reversible via safe compensating "end_freeze")
	rules := st.ListTimeRules(scope.bin.ID)
	for _, r := range rules {
		if r.FrozenUntil == nil || !now.Before(*r.FrozenUntil) {
			continue
		}
		activeRuleFreezeIDs[r.ID] = true
		untilLabel := "until resumed"
		if r.FrozenUntil.Year() < 2100 {
			untilLabel = "until " + formatTransitionLabel(*r.FrozenUntil, now, loc)
		}
		targetName := strings.TrimSpace(r.TargetLabel)
		if targetName == "" {
			targetName = strings.TrimSpace(r.Name)
		}
		ts := r.UpdatedAt.UTC()
		if ts.IsZero() {
			ts = now
		}
		canUndo := !readOnly && canStop
		ev := HouseholdActivityEvent{
			ID:                "rfreeze:" + r.ID,
			Category:          "pause",
			ActorUsername:     "Bin Manager",
			TargetUserID:      r.TargetUserID,
			TargetProfileID:   r.TargetProfileID,
			TargetDisplayName: targetName,
			Summary:           fmt.Sprintf("Paused %s (%s)", targetName, untilLabel),
			Detail:            strings.TrimSpace(r.FreezeReason),
			Timestamp:         ts.Format(time.RFC3339),
			Status:            "active",
			StatusLabel:       "Still active",
			ExpiresAt:         r.FrozenUntil.UTC().Format(time.RFC3339),
			CanUndo:           canUndo,
		}
		if canUndo {
			ev.UndoAction = "end_freeze"
			ev.UndoLabel = "End pause"
		}
		items = append(items, projectedActivityItem{event: ev, ts: ts})
	}

	// 3. Timed Passes (correlated with OperationID & AskID; active passes reversible via "revoke_pass")
	for _, tp := range st.ListTimedPasses(scope.bin.ID) {
		if tp.Detached && strings.TrimSpace(tp.RevertError) == "" {
			continue
		}
		view := toTimedPassView(tp, now)
		seenPassIDs[tp.ID] = true
		if tp.OperationID != "" {
			seenOpIDs[tp.OperationID] = true
		}
		if tp.AskID != "" {
			seenAskIDs[tp.AskID] = true
		}

		actor := safeActorLabel(tp.CreatedByName)
		summary := fmt.Sprintf("%s granted %s for %s", actor, tp.Label, view.TargetScopeLabel)
		if tp.Kind == "title_unlock" && strings.TrimSpace(tp.TitleName) != "" {
			summary = fmt.Sprintf("%s unlocked %q for %s", actor, tp.TitleName, view.TargetScopeLabel)
		}
		detail := strings.TrimSpace(tp.Reason)
		if view.HasSupersededEdits {
			if detail != "" {
				detail += " · "
			}
			detail += view.SupersededSummary
		}

		status := "completed"
		statusLabel := view.StateLabel
		canUndo := false
		switch view.EffectiveState {
		case TimedPassEffectiveStateActive, TimedPassEffectiveStateApplying:
			status = "active"
			statusLabel = "Still active"
			canUndo = !readOnly && canMutateCoManager(viewer, scope.bin, tp.UserID)
		case TimedPassEffectiveStateRevertFailed:
			status = "needs_attention"
			statusLabel = "Rollback pending"
			if strings.TrimSpace(tp.RevertError) != "" {
				detail = "Rollback error: " + strings.TrimSpace(tp.RevertError)
			}
		case TimedPassEffectiveStateExpired:
			status = "expired"
		case TimedPassEffectiveStateRevoked:
			status = "revoked"
		case TimedPassEffectiveStateFailed:
			status = "failed"
		}

		ts := tp.CreatedAt.UTC()
		ev := HouseholdActivityEvent{
			ID:                "pass:" + tp.ID,
			OperationID:       tp.OperationID,
			Category:          "pass",
			ActorUserID:       tp.CreatedByUserID,
			ActorUsername:     actor,
			TargetUserID:      tp.UserID,
			TargetProfileID:   tp.ProfileID,
			TargetDisplayName: view.TargetDisplayName,
			Summary:           summary,
			Detail:            detail,
			Timestamp:         ts.Format(time.RFC3339),
			Status:            status,
			StatusLabel:       statusLabel,
			ExpiresAt:         tp.ExpiresAt.UTC().Format(time.RFC3339),
			CanUndo:           canUndo,
		}
		if canUndo {
			ev.UndoAction = "revoke_pass"
			ev.UndoLabel = "Revoke pass"
		}
		items = append(items, projectedActivityItem{event: ev, ts: ts})
	}

	// 4. Decision Receipts (deduplicated against TimedPasses by OperationID / AskID)
	for _, r := range scope.bin.ApprovalReceipts {
		if r.OperationID != "" && seenOpIDs[r.OperationID] {
			continue
		}
		if r.ItemKind == store.ReceiptItemKindTitlePassAsk && seenAskIDs[r.ItemID] {
			continue
		}
		if r.OperationID != "" {
			seenOpIDs[r.OperationID] = true
		}

		actor := safeActorLabel(r.DecidedByUsername)
		target := strings.TrimSpace(r.TargetProfileName)
		if target == "" {
			target = strings.TrimSpace(r.TargetUsername)
		}
		if target == "" {
			target = "member"
		}

		cat := "approval"
		if r.ItemKind == store.ReceiptItemKindExtraTimeAsk && r.Decision == store.ReceiptDecisionApproved {
			cat = "time"
		}

		var summary string
		switch r.Decision {
		case store.ReceiptDecisionApproved:
			if strings.TrimSpace(r.EffectiveResult) != "" {
				summary = fmt.Sprintf("%s approved: %s", actor, r.EffectiveResult)
			} else {
				summary = fmt.Sprintf("%s approved %s for %s", actor, r.Subject, target)
			}
		case store.ReceiptDecisionPreapproved:
			summary = fmt.Sprintf("%s pre-approved %q for server admin review", actor, r.Subject)
		case store.ReceiptDecisionDeclined:
			summary = fmt.Sprintf("%s declined %s for %s", actor, r.Subject, target)
		default:
			summary = fmt.Sprintf("%s %s %s for %s", actor, r.Decision, r.Subject, target)
		}

		detail := strings.TrimSpace(r.ReplyNote)
		if strings.TrimSpace(r.Caveat) != "" {
			if detail != "" {
				detail += " · "
			}
			detail += strings.TrimSpace(r.Caveat)
		}

		status := "completed"
		statusLabel := "Completed"
		switch r.Decision {
		case store.ReceiptDecisionApproved:
			if r.StillEffective {
				status = "active"
				statusLabel = "Still active"
			} else {
				statusLabel = "Approved"
			}
		case store.ReceiptDecisionPreapproved:
			status = "active"
			statusLabel = "Waiting for server admin"
		case store.ReceiptDecisionDeclined:
			status = "declined"
			statusLabel = "Declined"
		case store.ReceiptDecisionCancelled:
			status = "completed"
			statusLabel = "Cancelled"
		}

		ts := r.DecidedAt.UTC()
		items = append(items, projectedActivityItem{
			event: HouseholdActivityEvent{
				ID:                "rcpt:" + r.ID,
				OperationID:       r.OperationID,
				Category:          cat,
				ActorUserID:       r.DecidedByUserID,
				ActorUsername:     actor,
				TargetUserID:      r.TargetUserID,
				TargetProfileID:   r.TargetProfileID,
				TargetDisplayName: target,
				Summary:           summary,
				Detail:            detail,
				Timestamp:         ts.Format(time.RFC3339),
				Status:            status,
				StatusLabel:       statusLabel,
				CanUndo:           false,
			},
			ts: ts,
		})
	}

	// 5. Screen-Time Bank Transactions (rewards, adjustments, member redemptions)
	for uid, bank := range scope.bin.TimeBanks {
		memberName := strings.TrimSpace(bank.Username)
		if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
			memberName = m.Username
		}
		if memberName == "" {
			memberName = fmt.Sprintf("Member #%d", uid)
		}
		for _, tx := range bank.Transactions {
			if tx.Kind == store.TimeBankTxRollover {
				continue
			}
			actor := safeActorLabel(tx.ActorUsername)
			var summary string
			switch tx.Kind {
			case store.TimeBankTxDeposit:
				summary = fmt.Sprintf("%s added %s (%s) to %s's %s", actor, formatDurationHM(tx.Minutes), terms.Reward, memberName, terms.TimeBank)
			case store.TimeBankTxDeduct:
				mins := tx.Minutes
				if mins < 0 {
					mins = -mins
				}
				summary = fmt.Sprintf("%s deducted %s from %s's %s", actor, formatDurationHM(mins), memberName, terms.TimeBank)
			case store.TimeBankTxRedeem:
				mins := tx.Minutes
				if mins < 0 {
					mins = -mins
				}
				actor = memberName
				summary = fmt.Sprintf("%s redeemed %s from %s", memberName, formatDurationHM(mins), terms.TimeBank)
			default:
				continue
			}
			ts := tx.Timestamp.UTC()
			items = append(items, projectedActivityItem{
				event: HouseholdActivityEvent{
					ID:                fmt.Sprintf("tbtx:%d:%s", uid, tx.ID),
					Category:          "time",
					ActorUserID:       tx.ActorUserID,
					ActorUsername:     actor,
					TargetUserID:      uid,
					TargetDisplayName: memberName,
					Summary:           summary,
					Detail:            strings.TrimSpace(tx.Note),
					Timestamp:         ts.Format(time.RFC3339),
					Status:            "completed",
					StatusLabel:       "Completed",
					CanUndo:           false,
				},
				ts: ts,
			})
		}
	}

	// 6. Correlated Bin Audit Entries (strictly BinID == scope.bin.ID; zero Owner Audit!)
	for _, entry := range st.ListAudit(scope.bin.ID, 500) {
		if entry.BinID != scope.bin.ID {
			continue
		}
		opID := strings.TrimSpace(entry.OperationID)
		if opID == "" {
			opID = extractOpIDFromDetail(entry.Detail)
		}
		if opID != "" && seenOpIDs[opID] {
			continue
		}

		// Avoid duplicate cards for actions already represented natively by Passes / Receipts / TimeBank.
		actLower := strings.ToLower(strings.TrimSpace(entry.Action))
		if actLower == "pass.create" || actLower == "pass.revoke" || actLower == "pass.expire" {
			if len(seenPassIDs) > 0 && opID != "" {
				continue
			}
		}
		if actLower == "time_bank.deposit" || actLower == "time_bank.deduct" || actLower == "time_bank.redeem" {
			continue
		}
		if actLower == "time_rule.freeze" && len(activeRuleFreezeIDs) > 0 {
			// Still keep unfreeze / historical rule freezes if not matching active op.
		}

		cat, summary, detail, status, statusLabel, include := translateAuditEntryToActivity(entry, terms)
		if !include {
			continue
		}
		if opID != "" {
			seenOpIDs[opID] = true
		}

		ts := entry.Timestamp.UTC()
		items = append(items, projectedActivityItem{
			event: HouseholdActivityEvent{
				ID:                "aud:" + entry.ID,
				OperationID:       opID,
				Category:          cat,
				ActorUserID:       entry.ActorUserID,
				ActorUsername:     safeActorLabel(entry.ActorUsername),
				TargetDisplayName: strings.TrimSpace(entry.Target),
				Summary:           summary,
				Detail:            detail,
				Timestamp:         ts.Format(time.RFC3339),
				Status:            status,
				StatusLabel:       statusLabel,
				CanUndo:           false,
			},
			ts: ts,
		})
	}

	// Sort newest-first deterministically by (timestamp DESC, id ASC).
	sort.Slice(items, func(i, j int) bool {
		if !items[i].ts.Equal(items[j].ts) {
			return items[i].ts.After(items[j].ts)
		}
		return items[i].event.ID < items[j].event.ID
	})

	// Compute simple 7-day operational weekly summary (zero viewing analytics!).
	weekCutoff := now.Add(-7 * 24 * time.Hour)
	weekly := HouseholdOperationalSummary{}
	for _, it := range items {
		if it.event.Status == "needs_attention" {
			weekly.NeedsAttentionCount++
		}
		if it.ts.Before(weekCutoff) {
			continue
		}
		switch it.event.Category {
		case "approval":
			weekly.ApprovalsCount++
		case "time":
			weekly.ExtraTimeCount++
		case "pause":
			weekly.PausesCount++
		case "pass":
			weekly.PassesGrantedCount++
		}
	}

	// Apply cursor pagination
	filtered := make([]projectedActivityItem, 0, len(items))
	for _, it := range items {
		if hasCursor {
			if it.ts.After(cursorTS) {
				continue
			}
			if it.ts.Equal(cursorTS) && it.event.ID <= cursorID {
				continue
			}
		}
		filtered = append(filtered, it)
	}

	hasMore := len(filtered) > limit
	if hasMore {
		filtered = filtered[:limit]
	}

	events := make([]HouseholdActivityEvent, len(filtered))
	for i, it := range filtered {
		events[i] = it.event
	}
	nextCursor := ""
	if hasMore && len(filtered) > 0 {
		last := filtered[len(filtered)-1]
		nextCursor = encodeActivityCursor(last.ts, last.event.ID)
	}

	return HouseholdActivityFeedView{
		BinID:         scope.bin.ID,
		Events:        events,
		NextCursor:    nextCursor,
		HasMore:       hasMore,
		WeeklySummary: weekly,
	}, nil
}

// UndoHouseholdActivityEvent executes an explicit, revalidated compensating
// action strictly for a still-effective reversible activity event ("end_freeze"
// or "revoke_pass"). Rejects expired/ended, superseded, unauthorized,
// non-reversible, and cross-Bin targets while handling duplicate undo idempotently.
func (s *Service) UndoHouseholdActivityEvent(
	ctx context.Context,
	binID string,
	eventID string,
	in HouseholdActivityUndoInput,
	viewer Viewer,
) (HouseholdActivityUndoResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return HouseholdActivityUndoResult{}, err
	}

	evID := strings.TrimSpace(eventID)
	expectedOpID := strings.TrimSpace(in.ExpectedOperationID)
	now := s.now().UTC()

	switch {
	case strings.HasPrefix(evID, "pfreeze:"):
		if !viewer.Admin && !scope.bin.AllowStopStreams {
			return HouseholdActivityUndoResult{}, errForbidden("Live Stream Controls are disabled for this Bin.")
		}
		targetKey := strings.TrimSpace(strings.TrimPrefix(evID, "pfreeze:"))
		if targetKey == "" {
			return HouseholdActivityUndoResult{}, errBadRequest("Invalid pause event ID.")
		}

		fr, exists := scope.bin.PersonFreezes[targetKey]
		if !exists || fr.Until.IsZero() || !now.Before(fr.Until) {
			if s.wasRecentlyUndoneActivity(binID, evID, expectedOpID) {
				return HouseholdActivityUndoResult{
					EventID:       evID,
					UndoAction:    "end_freeze",
					Undone:        true,
					AlreadyUndone: true,
					Message:       "That pause was already ended.",
				}, nil
			}
			return HouseholdActivityUndoResult{}, errConflict("This pause has already ended or expired.")
		}
		if expectedOpID != "" && fr.OperationID != "" && fr.OperationID != expectedOpID {
			return HouseholdActivityUndoResult{}, errConflict("This pause was superseded by a newer change from another manager.")
		}

		isProf, pid, uidFromKey := parsePersonFreezeKey(targetKey)
		uid := fr.UserID
		if uid <= 0 {
			uid = uidFromKey
		}
		var targetProf *siloclient.UserProfile
		targetDisplay := targetKey
		if uid > 0 {
			if m, ok := scope.memberByID[uid]; ok {
				targetDisplay = m.Username
			}
			if isProf {
				if profs, pErr := cl.ListUserProfiles(ctx, uid); pErr == nil {
					for i := range profs {
						if profs[i].ID == pid {
							cp := profs[i]
							targetProf = &cp
							targetDisplay = cp.Name
							break
						}
					}
				}
			}
			if !canQuickActOnTarget(viewer, scope.bin, uid, targetProf) {
				return HouseholdActivityUndoResult{}, errForbidden("You cannot modify playback controls for a protected Bin Manager.")
			}
		}

		_, err = st.UpdateBin(binID, func(p *store.Bin) error {
			if p.PersonFreezes == nil {
				return store.ErrNoChange
			}
			if _, ok := p.PersonFreezes[targetKey]; !ok {
				return store.ErrNoChange
			}
			delete(p.PersonFreezes, targetKey)
			if len(p.PersonFreezes) == 0 {
				p.PersonFreezes = nil
			}
			return nil
		})
		if err != nil && err != store.ErrNoChange {
			return HouseholdActivityUndoResult{}, err
		}

		s.recordRecentActivityUndo(binID, evID, expectedOpID)
		s.invalidateReadCache()
		_ = s.recordAudit(st, store.AuditEntry{
			OperationID:   store.NewOperationID(),
			Timestamp:     now,
			BinID:         binID,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        "activity.undo_pause",
			Target:        targetDisplay,
			Detail:        fmt.Sprintf("Ended active pause for %s", targetDisplay),
		})
		return HouseholdActivityUndoResult{
			EventID:    evID,
			UndoAction: "end_freeze",
			Undone:     true,
			Message:    fmt.Sprintf("Ended pause for %s.", targetDisplay),
		}, nil

	case strings.HasPrefix(evID, "rfreeze:"):
		if !viewer.Admin && !scope.bin.AllowStopStreams {
			return HouseholdActivityUndoResult{}, errForbidden("Live Stream Controls are disabled for this Bin.")
		}
		ruleID := strings.TrimSpace(strings.TrimPrefix(evID, "rfreeze:"))
		rule, rErr := st.GetTimeRule(binID, ruleID)
		if errors.Is(rErr, store.ErrTimeRuleNotFound) || rule.BinID != scope.bin.ID {
			return HouseholdActivityUndoResult{}, errNotFound("Time rule not found in this Bin.")
		}
		if rErr != nil {
			return HouseholdActivityUndoResult{}, rErr
		}
		if rule.FrozenUntil == nil || !now.Before(*rule.FrozenUntil) {
			if s.wasRecentlyUndoneActivity(binID, evID, expectedOpID) {
				return HouseholdActivityUndoResult{
					EventID:       evID,
					UndoAction:    "end_freeze",
					Undone:        true,
					AlreadyUndone: true,
					Message:       "That pause was already ended.",
				}, nil
			}
			return HouseholdActivityUndoResult{}, errConflict("This pause has already ended or expired.")
		}

		_, err = st.UpdateTimeRule(binID, ruleID, func(r *store.TimeRule) error {
			r.FrozenUntil = nil
			r.FreezeReason = ""
			return nil
		})
		if err != nil {
			return HouseholdActivityUndoResult{}, err
		}
		s.recordRecentActivityUndo(binID, evID, expectedOpID)
		s.invalidateReadCache()
		targetName := strings.TrimSpace(rule.TargetLabel)
		if targetName == "" {
			targetName = rule.Name
		}
		_ = s.recordAudit(st, store.AuditEntry{
			OperationID:   store.NewOperationID(),
			Timestamp:     now,
			BinID:         binID,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        "activity.undo_pause",
			Target:        targetName,
			Detail:        fmt.Sprintf("Ended rule pause on %s", targetName),
		})
		return HouseholdActivityUndoResult{
			EventID:    evID,
			UndoAction: "end_freeze",
			Undone:     true,
			Message:    fmt.Sprintf("Ended pause on %s.", targetName),
		}, nil

	case strings.HasPrefix(evID, "pass:"):
		passID := strings.TrimSpace(strings.TrimPrefix(evID, "pass:"))
		pass, pErr := st.GetTimedPass(passID)
		if errors.Is(pErr, store.ErrTimedPassNotFound) || pass.BinID != scope.bin.ID {
			return HouseholdActivityUndoResult{}, errNotFound("Timed pass not found in this Bin.")
		}
		if pErr != nil {
			return HouseholdActivityUndoResult{}, pErr
		}
		if !canMutateCoManager(viewer, scope.bin, pass.UserID) {
			return HouseholdActivityUndoResult{}, errForbidden("Only a server administrator can revoke timed passes for another Bin Manager.")
		}
		if expectedOpID != "" && pass.OperationID != "" && pass.OperationID != expectedOpID {
			return HouseholdActivityUndoResult{}, errConflict("This pass was superseded by a newer change.")
		}
		if !store.IsLiveTimedPassStatus(pass.Status) || !now.Before(pass.ExpiresAt) {
			if s.wasRecentlyUndoneActivity(binID, evID, expectedOpID) {
				return HouseholdActivityUndoResult{
					EventID:       evID,
					UndoAction:    "revoke_pass",
					Undone:        true,
					AlreadyUndone: true,
					Message:       "That temporary pass was already revoked.",
				}, nil
			}
			return HouseholdActivityUndoResult{}, errConflict("This temporary pass has already expired or been revoked.")
		}

		binGroups := make([]siloclient.AccessGroup, 0, 1+len(scope.subGroups))
		binGroups = append(binGroups, scope.parent)
		binGroups = append(binGroups, scope.subGroups...)
		reverted, revErr := s.revertTimedPass(ctx, st, cl, pass, store.TimedPassStatusRevoked, viewer.UserID, viewer.UserName, binGroups)
		if revErr != nil {
			return HouseholdActivityUndoResult{}, revErr
		}
		s.recordRecentActivityUndo(binID, evID, expectedOpID)
		s.invalidateReadCache()
		return HouseholdActivityUndoResult{
			EventID:    evID,
			UndoAction: "revoke_pass",
			Undone:     true,
			Message:    fmt.Sprintf("Revoked temporary pass %q for %s.", reverted.Label, reverted.Username),
		}, nil

	default:
		return HouseholdActivityUndoResult{}, errBadRequest("This activity item cannot be safely undone.")
	}
}
