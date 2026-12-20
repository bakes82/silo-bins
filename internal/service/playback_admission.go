package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-08: Bounded-Latency Pre-Play Admission Evaluator & Completion Hook ---

const (
	AdmissionDecisionAllow       = "allow"
	AdmissionDecisionDeny        = "deny"
	AdmissionDecisionUnavailable = "unavailable"
	maxAdmissionUsageAge         = 2 * time.Minute
	admissionLookupTimeout       = 500 * time.Millisecond
)

type PlaybackAdmissionRequest struct {
	UserID            int    `json:"user_id"`
	ProfileID         string `json:"profile_id,omitempty"`
	MediaItemID       string `json:"media_item_id"`
	DeviceID          string `json:"device_id,omitempty"`
	ClientName        string `json:"client_name,omitempty"`
	DevicePlatform    string `json:"device_platform,omitempty"`
	SessionID         string `json:"session_id,omitempty"`
	PlaybackLineageID string `json:"playback_lineage_id,omitempty"`
	IsAutoplay        bool   `json:"is_autoplay,omitempty"`
	IsTranscoding     bool   `json:"is_transcoding,omitempty"`
}

type PlaybackAdmissionDecision struct {
	Decision         string                 `json:"decision"` // "allow" | "deny" | "unavailable"
	ReasonCode       string                 `json:"reason_code"`
	Headline         string                 `json:"headline"`
	Detail           string                 `json:"detail"`
	PolicyRevision   int64                  `json:"policy_revision"`
	EvaluatedAt      time.Time              `json:"evaluated_at"`
	MatchedException string                 `json:"matched_exception,omitempty"` // "" | "finish_current_item" | "movie_night"
	ExceptionID      string                 `json:"exception_id,omitempty"`
	EffectivePolicy  *EffectivePolicyStatus `json:"effective_policy,omitempty"`
}

type PlaybackCompleteRequest struct {
	UserID            int    `json:"user_id"`
	ProfileID         string `json:"profile_id,omitempty"`
	MediaItemID       string `json:"media_item_id"`
	DeviceID          string `json:"device_id,omitempty"`
	SessionID         string `json:"session_id,omitempty"`
	PlaybackLineageID string `json:"playback_lineage_id,omitempty"`
}

type PlaybackCompleteResult struct {
	ConsumedCount int      `json:"consumed_count"`
	ExceptionIDs  []string `json:"exception_ids,omitempty"`
}

// evaluateRuleFromCachedSnapshot evaluates a single TimeRule in bounded time
// using the aggregate usage already computed by the watchdog or status evaluator.
// Missing, stale, or previous-period totals are unavailable, not unused allowance.
func (s *Service) evaluateRuleFromCachedSnapshot(
	rule store.TimeRule,
	bin store.Bin,
	userID int,
	profileID string,
	now time.Time,
) ruleEval {
	loc := loadRuleLocation(rule.Timezone)
	localNow := now.In(loc)
	todayStr := localNow.Format("2006-01-02")
	todayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	daysSinceMonday := (int(localNow.Weekday()) + 6) % 7
	weekStart := todayStart.AddDate(0, 0, -daysSinceMonday)
	weekKey := weekStart.Format("2006-01-02")

	sched := evaluateSchedule(rule.AllowedWindows, rule.Timezone, now)
	isFrozen := rule.FrozenUntil != nil && now.Before(*rule.FrozenUntil)

	isWeekend := localNow.Weekday() == time.Saturday || localNow.Weekday() == time.Sunday
	baseDaily := rule.DailyLimitMinutes
	if isWeekend && rule.WeekendLimitMinutes > 0 {
		baseDaily = rule.WeekendLimitMinutes
	}
	hasDailyCap := baseDaily > 0
	hasWeeklyCap := rule.WeeklyLimitMinutes > 0

	var usedTodaySec, usedWeekSec float64
	known, haveSnapshot := s.loadKnownRuleUsage(rule.ID)
	if haveSnapshot {
		if known.dayKey == todayStr {
			usedTodaySec = known.totalTodaySec
		}
		if known.weekKey == weekKey {
			usedWeekSec = known.totalWeekSec
		}
	}

	// Raw live samples lack device and enforcement-mode metadata. Mixing them
	// into these totals can charge excluded sessions and double-count history.
	// Use the scoped aggregate until the next watchdog refresh instead.
	snapshotFresh := haveSnapshot && !known.updatedAt.After(now) &&
		now.Sub(known.updatedAt) <= maxAdmissionUsageAge &&
		!rule.UpdatedAt.After(known.updatedAt)
	histDegraded := (hasDailyCap && (!snapshotFresh || known.dayKey != todayStr)) ||
		(hasWeeklyCap && (!snapshotFresh || known.weekKey != weekKey))

	bonusActive := 0
	if rule.BonusDate == todayStr && rule.BonusMinutes != 0 {
		bonusActive = rule.BonusMinutes
	}
	effectiveDaily := 0
	if hasDailyCap {
		effectiveDaily = max(baseDaily+bonusActive, 0)
	}
	effectiveWeekly := 0
	if hasWeeklyCap {
		effectiveWeekly = max(rule.WeeklyLimitMinutes+bonusActive, 0)
	}

	dailyRemSec := -1.0
	rawDailyExceeded := false
	if hasDailyCap {
		raw := float64(effectiveDaily)*60.0 - usedTodaySec
		if effectiveDaily == 0 || raw <= 0 {
			rawDailyExceeded = true
			dailyRemSec = 0
		} else {
			dailyRemSec = raw
		}
	}
	weeklyRemSec := -1.0
	rawWeeklyExceeded := false
	if hasWeeklyCap {
		raw := float64(effectiveWeekly)*60.0 - usedWeekSec
		if effectiveWeekly == 0 || raw <= 0 {
			rawWeeklyExceeded = true
			weeklyRemSec = 0
		} else {
			weeklyRemSec = raw
		}
	}

	dailyExceeded := rawDailyExceeded
	weeklyExceeded := rawWeeklyExceeded
	if histDegraded && bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
		if hasDailyCap {
			dailyExceeded = true
			dailyRemSec = 0
		}
		if hasWeeklyCap {
			weeklyExceeded = true
			weeklyRemSec = 0
		}
	}

	ev := ruleEval{
		rule:                 rule,
		todayStr:             todayStr,
		todayStart:           todayStart,
		weekStart:            weekStart,
		isWeekend:            isWeekend,
		sched:                sched,
		isFrozen:             isFrozen,
		hasDailyCap:          hasDailyCap,
		hasWeeklyCap:         hasWeeklyCap,
		usedTodaySec:         usedTodaySec,
		usedWeekSec:          usedWeekSec,
		baseDailyLimit:       baseDaily,
		effectiveDailyLimit:  effectiveDaily,
		effectiveWeeklyLimit: effectiveWeekly,
		dailyRemainingSec:    dailyRemSec,
		weeklyRemainingSec:   weeklyRemSec,
		rawDailyExceeded:     rawDailyExceeded,
		rawWeeklyExceeded:    rawWeeklyExceeded,
		dailyExceeded:        dailyExceeded,
		weeklyExceeded:       weeklyExceeded,
		historyDegraded:      histDegraded,
	}
	ev.status = computeRuleHealthStatus(ev)

	// Compose HH-19 holiday routine overlays & HH-01 person-scoped bonuses dynamically!
	ev = applyRoutineExceptionsToRuleEval(ev, bin, userID, profileID, now)
	ev = applyPersonBonusToRuleEval(ev, bin, userID, profileID)
	// An overlay can introduce a budget on a schedule-only rule (or remove one).
	// Check freshness against the final caps rather than only the base rule.
	ev.historyDegraded = (ev.hasDailyCap && (!snapshotFresh || known.dayKey != todayStr)) ||
		(ev.hasWeeklyCap && (!snapshotFresh || known.weekKey != weekKey))
	if ev.historyDegraded && bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
		if ev.hasDailyCap {
			ev.dailyExceeded = true
			ev.dailyRemainingSec = 0
		}
		if ev.hasWeeklyCap {
			ev.weeklyExceeded = true
			ev.weeklyRemainingSec = 0
		}
	}
	ev.status = computeRuleHealthStatus(ev)
	return ev
}

// admissionIdentitySnapshot uses the coalesced read cache but bounds the caller's
// wait even when the cache leader is refreshing with its own longer deadline.
func (s *Service) admissionIdentitySnapshot(ctx context.Context, cl *siloclient.Client) ([]siloclient.AccessGroup, []siloclient.AdminUser, error) {
	ctx, cancel := context.WithTimeout(ctx, admissionLookupTimeout)
	defer cancel()
	var groups []siloclient.AccessGroup
	var users []siloclient.AdminUser
	done := make(chan error, 2)
	go func() {
		var err error
		groups, err = s.cachedListAccessGroups(ctx, cl)
		done <- err
	}()
	go func() {
		var err error
		users, err = s.cachedListUsers(ctx, cl)
		done <- err
	}()
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				return nil, nil, err
			}
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	return groups, users, nil
}

// EvaluatePlaybackAdmission uses cached quota totals and bounded identity
// lookups. It never fetches playback history or calls webhooks in the hot path.
func (s *Service) EvaluatePlaybackAdmission(
	ctx context.Context,
	viewer Viewer,
	req PlaybackAdmissionRequest,
) (PlaybackAdmissionDecision, error) {
	if !viewer.Admin {
		return PlaybackAdmissionDecision{}, errForbidden("Only the Silo server / administrator may invoke internal playback admission.")
	}
	if req.UserID <= 0 {
		return PlaybackAdmissionDecision{}, errBadRequest("user_id is required.")
	}

	now := s.now().UTC()
	st, cl, err := s.deps()
	if err != nil {
		return PlaybackAdmissionDecision{
			Decision:    AdmissionDecisionUnavailable,
			ReasonCode:  "plugin_unavailable",
			Headline:    "Viewing policy service is temporarily unavailable",
			Detail:      "Bin viewing controls are not ready right now.",
			EvaluatedAt: now,
		}, nil
	}

	groups, users, snapshotErr := s.admissionIdentitySnapshot(ctx, cl)
	if snapshotErr != nil {
		return PlaybackAdmissionDecision{
			Decision:    AdmissionDecisionUnavailable,
			ReasonCode:  "upstream_unavailable",
			Headline:    "Could not verify Bin viewing policy",
			Detail:      "Account and group policy data could not be loaded right now.",
			EvaluatedAt: now,
		}, nil
	}

	var member siloclient.AdminUser
	foundMember := false
	for _, u := range users {
		if u.NumericID() == req.UserID {
			member = u
			foundMember = true
			break
		}
	}
	if !foundMember {
		return PlaybackAdmissionDecision{
			Decision:    AdmissionDecisionDeny,
			ReasonCode:  PolicyReasonUnknown,
			Headline:    "Account could not be verified",
			Detail:      "Playback cannot start because the requested account was not found.",
			EvaluatedAt: now,
		}, nil
	}

	// Admin accounts or users outside any managed Bin are never slowed down or blocked.
	if member.Role == "admin" || member.IsOwner {
		if !member.Enabled {
			return PlaybackAdmissionDecision{
				Decision:    AdmissionDecisionDeny,
				ReasonCode:  PolicyReasonAccountDisabled,
				Headline:    "Account is disabled",
				Detail:      "This account is currently disabled.",
				EvaluatedAt: now,
			}, nil
		}
		return PlaybackAdmissionDecision{
			Decision:    AdmissionDecisionAllow,
			ReasonCode:  "unmanaged",
			Headline:    "Allowed",
			Detail:      "No Bin viewing limits apply to this account.",
			EvaluatedAt: now,
		}, nil
	}

	gid := member.NumericGroupID()
	var parentID int64
	var subGroupPtr *siloclient.AccessGroup
	for _, g := range groups {
		if g.NumericID() == gid {
			parentID = g.NumericParentID()
			if parentID > 0 {
				cp := g
				subGroupPtr = &cp
			}
			break
		}
	}

	bin, inBin := st.FindBinByGroup(gid, parentID)
	if !inBin {
		if !member.Enabled {
			return PlaybackAdmissionDecision{
				Decision:    AdmissionDecisionDeny,
				ReasonCode:  PolicyReasonAccountDisabled,
				Headline:    "Account is disabled",
				Detail:      "This account is currently disabled.",
				EvaluatedAt: now,
			}, nil
		}
		return PlaybackAdmissionDecision{
			Decision:    AdmissionDecisionAllow,
			ReasonCode:  "unmanaged",
			Headline:    "Allowed",
			Detail:      "Account is not assigned to a managed Bin.",
			EvaluatedAt: now,
		}, nil
	}

	scope, sErr := buildBinScopeFromSnapshot(bin, groups, users)
	if sErr != nil {
		return PlaybackAdmissionDecision{
			Decision:       AdmissionDecisionUnavailable,
			ReasonCode:     "scope_unavailable",
			Headline:       "Bin policy could not be verified",
			Detail:         "Bin group configuration could not be resolved right now.",
			PolicyRevision: bin.Revision,
			EvaluatedAt:    now,
		}, nil
	}

	// Build matching device-applicable rule evaluations using ONLY cached/in-memory state!
	pid := strings.TrimSpace(req.ProfileID)
	rules := st.ListTimeRules(bin.ID)
	fallbackTZ := householdDefaultTimezone(rules)
	applicable := make([]ruleEval, 0, len(rules))
	anyRuleFrozen := false
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if !ruleMatchesTarget(r, scope, member.NumericID(), pid) {
			continue
		}
		if r.EnforcementMode == "transcode_only" && !req.IsTranscoding {
			continue
		}
		if !timeRuleMatchesDevice(bin, r, member.NumericID(), req.DeviceID, req.ClientName, req.DevicePlatform) {
			continue
		}
		ev := s.evaluateRuleFromCachedSnapshot(r, bin, member.NumericID(), pid, now)
		if ev.isFrozen {
			anyRuleFrozen = true
		}
		applicable = append(applicable, ev)
	}

	terms := s.currentTerms()

	// --- Precedence 1: Account Disabled (NEVER bypassed by any exception!) ---
	if !member.Enabled {
		eff := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
			Bin:              bin,
			ParentGroup:      scope.parent,
			SubGroup:         subGroupPtr,
			Member:           member,
			ProfileID:        pid,
			ApplicableRules:  applicable,
			IsTranscoding:    req.IsTranscoding,
			FallbackTimezone: fallbackTZ,
			Freshness:        PolicyFreshnessCached,
			Now:              now,
			Terms:            &terms,
		})
		return PlaybackAdmissionDecision{
			Decision:        AdmissionDecisionDeny,
			ReasonCode:      eff.ReasonCode,
			Headline:        eff.Headline,
			Detail:          eff.Detail,
			PolicyRevision:  bin.Revision,
			EvaluatedAt:     now,
			EffectivePolicy: &eff,
		}, nil
	}

	// --- Precedence 2: Active Explicit Freeze (NEVER bypassed by Finish Episode or Movie Night!) ---
	_, personFrozen := activePersonFreeze(bin, member.NumericID(), pid, now)
	if personFrozen || anyRuleFrozen {
		eff := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
			Bin:              bin,
			ParentGroup:      scope.parent,
			SubGroup:         subGroupPtr,
			Member:           member,
			ProfileID:        pid,
			ApplicableRules:  applicable,
			IsTranscoding:    req.IsTranscoding,
			FallbackTimezone: fallbackTZ,
			Freshness:        PolicyFreshnessCached,
			Now:              now,
			Terms:            &terms,
		})
		return PlaybackAdmissionDecision{
			Decision:        AdmissionDecisionDeny,
			ReasonCode:      PolicyReasonFrozen,
			Headline:        eff.Headline,
			Detail:          eff.Detail,
			PolicyRevision:  bin.Revision,
			EvaluatedAt:     now,
			EffectivePolicy: &eff,
		}, nil
	}

	// --- Precedence 3: Active FinishCurrentItemException (HH-03) ---
	// Relaxes ONLY time cutoffs for THAT exact item/device before hard MaxEndAt & unconsumed.
	// Autoplay to a different item, content substitution, different device, or post-consumption replay are DENIED!
	if fex, matched := matchFinishExceptionForPlayback(
		bin,
		member.NumericID(),
		pid,
		req.MediaItemID,
		req.DeviceID,
		req.SessionID,
		req.PlaybackLineageID,
		req.IsAutoplay,
		now,
	); matched {
		return PlaybackAdmissionDecision{
			Decision:         AdmissionDecisionAllow,
			ReasonCode:       "allowed_finish_current_item",
			Headline:         "Allowed to finish current item",
			Detail:           fmt.Sprintf("Finish-current-item exception granted by %s (ends by %s).", fex.GrantedByUsername, fex.MaxEndAt.UTC().Format(time.RFC3339)),
			PolicyRevision:   bin.Revision,
			EvaluatedAt:      now,
			MatchedException: "finish_current_item",
			ExceptionID:      fex.ID,
		}, nil
	}

	// --- Precedence 4: Active MovieNightEvent (HH-09) ---
	// Relaxes ONLY time cutoffs for THAT exact movie for selected profiles until hard EndsAt!
	// Unselected siblings & next-item autoplay stay under normal rules!
	if mvn, matched := matchMovieNightForPlayback(
		bin,
		member.NumericID(),
		pid,
		req.MediaItemID,
		req.IsAutoplay,
		now,
	); matched {
		return PlaybackAdmissionDecision{
			Decision:         AdmissionDecisionAllow,
			ReasonCode:       "allowed_movie_night",
			Headline:         fmt.Sprintf("Allowed for %s", terms.GroupWatchPass),
			Detail:           fmt.Sprintf("%s for %q granted by %s (ends %s).", terms.GroupWatchPass, mvn.MediaTitle, mvn.CreatedByUsername, mvn.EndsAt.UTC().Format(time.RFC3339)),
			PolicyRevision:   bin.Revision,
			EvaluatedAt:      now,
			MatchedException: "movie_night",
			ExceptionID:      mvn.ID,
		}, nil
	}

	// --- Precedence 5: Active Holiday Routine Overlays (HH-19) + Base Rules via HH-07 ---
	eff := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin:               bin,
		ParentGroup:       scope.parent,
		SubGroup:          subGroupPtr,
		Member:            member,
		ProfileID:         pid,
		ApplicableRules:   applicable,
		IsTranscoding:     req.IsTranscoding,
		FallbackTimezone:  fallbackTZ,
		SessionsAvailable: true, // capacity checked by Silo host at allocation; admission focuses on household time rules
		Freshness:         PolicyFreshnessCached,
		Now:               now,
		Terms:             &terms,
	})

	switch eff.Status {
	case PolicyStatusAllowed:
		return PlaybackAdmissionDecision{
			Decision:        AdmissionDecisionAllow,
			ReasonCode:      eff.ReasonCode,
			Headline:        eff.Headline,
			Detail:          eff.Detail,
			PolicyRevision:  bin.Revision,
			EvaluatedAt:     now,
			EffectivePolicy: &eff,
		}, nil
	case PolicyStatusBlocked:
		return PlaybackAdmissionDecision{
			Decision:        AdmissionDecisionDeny,
			ReasonCode:      eff.ReasonCode,
			Headline:        eff.Headline,
			Detail:          eff.Detail,
			PolicyRevision:  bin.Revision,
			EvaluatedAt:     now,
			EffectivePolicy: &eff,
		}, nil
	default:
		decision := AdmissionDecisionUnavailable
		if bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
			decision = AdmissionDecisionDeny
		}
		return PlaybackAdmissionDecision{
			Decision:        decision,
			ReasonCode:      eff.ReasonCode,
			Headline:        eff.Headline,
			Detail:          eff.Detail,
			PolicyRevision:  bin.Revision,
			EvaluatedAt:     now,
			EffectivePolicy: &eff,
		}, nil
	}
}

// CompletePlaybackAdmission marks matching active FinishCurrentItemExceptions
// as "consumed" durably when playback finishes so replay or next-episode
// autoplay is immediately blocked.
func (s *Service) CompletePlaybackAdmission(
	ctx context.Context,
	viewer Viewer,
	req PlaybackCompleteRequest,
) (PlaybackCompleteResult, error) {
	if !viewer.Admin {
		return PlaybackCompleteResult{}, errForbidden("Only the Silo server / administrator may invoke internal playback completion.")
	}
	if req.UserID <= 0 || strings.TrimSpace(req.MediaItemID) == "" {
		return PlaybackCompleteResult{}, errBadRequest("user_id and media_item_id are required.")
	}

	st, _, err := s.deps()
	if err != nil {
		return PlaybackCompleteResult{}, err
	}

	now := s.now().UTC()
	wantProf := strings.TrimSpace(req.ProfileID)
	wantMedia := strings.TrimSpace(req.MediaItemID)
	wantDev := strings.TrimSpace(req.DeviceID)
	wantSess := strings.TrimSpace(req.SessionID)
	wantLineage := strings.TrimSpace(req.PlaybackLineageID)

	var consumedIDs []string
	for _, b := range st.ListBins() {
		hasCandidate := false
		for _, ex := range b.FinishExceptions {
			if ex.Status == store.FinishExceptionStatusActive && ex.UserID == req.UserID && strings.TrimSpace(ex.MediaItemID) == wantMedia {
				hasCandidate = true
				break
			}
		}
		if !hasCandidate {
			continue
		}

		consumedBefore := len(consumedIDs)
		unlock := s.lockBin(b.ID)
		_, uErr := st.UpdateBin(b.ID, func(bin *store.Bin) error {
			changed := false
			for i := range bin.FinishExceptions {
				ex := &bin.FinishExceptions[i]
				if ex.Status != store.FinishExceptionStatusActive {
					continue
				}
				if ex.UserID != req.UserID || strings.TrimSpace(ex.MediaItemID) != wantMedia {
					continue
				}
				if !finishExceptionMatchesPlayer(*ex, req.UserID, wantProf, wantMedia, wantDev, wantSess, wantLineage) {
					continue
				}
				ts := now
				ex.Status = store.FinishExceptionStatusConsumed
				ex.ConsumedAt = &ts
				consumedIDs = append(consumedIDs, ex.ID)
				changed = true
			}
			if !changed {
				return store.ErrNoChange
			}
			return nil
		})
		unlock()
		if uErr != nil && uErr != store.ErrNoChange {
			return PlaybackCompleteResult{}, uErr
		}
		if len(consumedIDs) > consumedBefore {
			_ = s.recordAudit(st, store.AuditEntry{
				Timestamp:     now,
				BinID:         b.ID,
				ActorUsername: "playback-admission",
				Action:        "finish_exception.consumed",
				Target:        fmt.Sprintf("user:%d", req.UserID),
				Detail:        fmt.Sprintf("Consumed %d finish-current-item exception(s) on playback completion of %s", len(consumedIDs)-consumedBefore, wantMedia),
			})
		}
	}

	return PlaybackCompleteResult{
		ConsumedCount: len(consumedIDs),
		ExceptionIDs:  consumedIDs,
	}, nil
}
