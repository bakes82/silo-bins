package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const EffectivePolicyVersion = 1

const (
	PolicyStatusAllowed  = "allowed"
	PolicyStatusBlocked  = "blocked"
	PolicyStatusDegraded = "degraded"
)

const (
	PolicyReasonAllowed         = "allowed"
	PolicyReasonAccountDisabled = "account_disabled"
	PolicyReasonFrozen          = "frozen"
	PolicyReasonBedtime         = "bedtime"
	PolicyReasonDailyLimit      = "daily_limit"
	PolicyReasonWeekendLimit    = "weekend_limit"
	PolicyReasonWeeklyLimit     = "weekly_limit"
	PolicyReasonPoolFull        = "pool_full"
	PolicyReasonHistoryDegraded = "history_degraded"
	PolicyReasonUnknown         = "unknown"
)

const (
	PolicyFreshnessLive     = "live"
	PolicyFreshnessCached   = "cached"
	PolicyFreshnessDegraded = "degraded"
)

const (
	PolicyNextActionNone          = "none"
	PolicyNextActionAskExtraTime  = "ask_extra_time"
	PolicyNextActionViewMyDevices = "view_my_devices"
	PolicyNextActionEndPause      = "end_pause"
	PolicyNextActionRetry         = "retry"
)

// EffectivePolicyStatus is the versioned shared explanation contract (HH-07)
// returned identically across the Household Dashboard, My Bin, and quick-action
// confirmations so a child, helper, and manager always see the same answer for
// the same permitted target and instant.
type EffectivePolicyStatus struct {
	Version                     int        `json:"version"`
	Status                      string     `json:"status"`      // "allowed" | "blocked" | "degraded"
	ReasonCode                  string     `json:"reason_code"` // canonical stable enum
	Headline                    string     `json:"headline"`    // calm plain-English summary
	Detail                      string     `json:"detail"`      // secondary explanation incl. timezone & caveats
	EvaluatedAt                 time.Time  `json:"evaluated_at"`
	Timezone                    string     `json:"timezone"`
	Freshness                   string     `json:"freshness"`                       // "live" | "cached" | "degraded"
	RemainingMinutes            *int       `json:"remaining_minutes"`               // nil when unlimited or unknown; NEVER 0 when history is degraded
	NextTransitionAt            *time.Time `json:"next_transition_at,omitempty"`    // omitted for unpredictable capacity
	NextTransitionLabel         string     `json:"next_transition_label,omitempty"` // e.g. "7:00 AM EDT"
	ExtraTimeHelps              bool       `json:"extra_time_helps"`
	ExtraTimeCaveat             string     `json:"extra_time_caveat,omitempty"`
	NextAction                  string     `json:"next_action"` // "none" | "ask_extra_time" | "view_my_devices" | "end_pause" | "retry"
	NextActionLabel             string     `json:"next_action_label,omitempty"`
	ApplicableRuleCount         int        `json:"applicable_rule_count"`
	BlockingRuleID              string     `json:"blocking_rule_id,omitempty"`
	ActiveRoutineExceptionName  string     `json:"active_routine_exception_name,omitempty"`
	ActiveRoutineExceptionUntil string     `json:"active_routine_exception_until,omitempty"`
	CorrelationID               string     `json:"correlation_id"`
}

// EffectivePolicyInput contains all authoritative inputs needed to compute an
// EffectivePolicyStatus for a single person (user + optional profile) at an instant.
type EffectivePolicyInput struct {
	Bin                   store.Bin
	ParentGroup           siloclient.AccessGroup
	SubGroup              *siloclient.AccessGroup
	Member                siloclient.AdminUser
	ProfileID             string
	ApplicableRules       []ruleEval // already adjusted with person-scoped bonuses for this (user, profile)
	IsTranscoding         bool       // enforce transcode-only rules when evaluating an actual transcoding request
	FallbackTimezone      string     // household fallback timezone when no rules apply
	PoolActiveStreams     int
	SubGroupActiveStreams int
	MemberActiveStreams   int
	PersonActiveSessions  int
	SessionsAvailable     bool
	Freshness             string // "live" | "cached" | "degraded"
	Now                   time.Time
	Terms                 *store.TerminologyTerms
}

func householdDefaultTimezone(rules []store.TimeRule) string {
	for _, r := range rules {
		if r.Enabled && strings.TrimSpace(r.Timezone) != "" {
			return strings.TrimSpace(r.Timezone)
		}
	}
	for _, r := range rules {
		if strings.TrimSpace(r.Timezone) != "" {
			return strings.TrimSpace(r.Timezone)
		}
	}
	return "UTC"
}

func resolveEffectiveTimezone(applicable []ruleEval, fallback string) string {
	bestRank := 99
	bestTZ := ""
	for _, ev := range applicable {
		tz := strings.TrimSpace(ev.rule.Timezone)
		if tz == "" {
			continue
		}
		rank := memberAskRuleSpecificity(ev.rule.ScopeKind)
		if bestTZ == "" || rank < bestRank {
			bestTZ = tz
			bestRank = rank
		}
	}
	if bestTZ != "" {
		return bestTZ
	}
	if tz := strings.TrimSpace(fallback); tz != "" {
		return tz
	}
	return "UTC"
}

func formatTransitionLabel(target time.Time, now time.Time, loc *time.Location) string {
	localTarget := target.In(loc)
	localNow := now.In(loc)
	sameDay := localTarget.Year() == localNow.Year() && localTarget.YearDay() == localNow.YearDay()
	if sameDay || localTarget.Sub(localNow) < 24*time.Hour {
		return localTarget.Format("3:04 PM MST")
	}
	return localTarget.Format("Mon 3:04 PM MST")
}

func formatShortClockForHeadline(target time.Time, now time.Time, loc *time.Location) string {
	localTarget := target.In(loc)
	localNow := now.In(loc)
	sameDay := localTarget.Year() == localNow.Year() && localTarget.YearDay() == localNow.YearDay()
	if sameDay || localTarget.Sub(localNow) < 24*time.Hour {
		return localTarget.Format("3:04 PM")
	}
	return localTarget.Format("Mon 3:04 PM")
}

func makePolicyCorrelationID(binID, targetKey, reasonCode string, evaluatedAt time.Time) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf(
		"v1|%s|%s|%s|%d",
		strings.TrimSpace(binID),
		strings.TrimSpace(targetKey),
		strings.TrimSpace(reasonCode),
		evaluatedAt.UTC().Unix(),
	)))
	return "pol_" + hex.EncodeToString(sum[:5])
}

func policyIntPtr(v int) *int {
	return &v
}

func timePtrUTC(t time.Time) *time.Time {
	u := t.UTC()
	return &u
}

func normalizeFreshness(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case PolicyFreshnessCached:
		return PolicyFreshnessCached
	case PolicyFreshnessDegraded:
		return PolicyFreshnessDegraded
	default:
		return PolicyFreshnessLive
	}
}

func minutesFromRemainingSeconds(remSec float64) int {
	if remSec <= 0 {
		return 0
	}
	m := int(math.Round(remSec / 60.0))
	if m < 1 {
		return 1
	}
	return m
}

// EvaluateEffectivePolicyForPerson computes the single authoritative,
// deterministic EffectivePolicyStatus for a person across account state,
// profile/rule freezes, viewing schedules, daily/weekend/weekly budgets,
// history telemetry health, and household capacity ceilings.
func EvaluateEffectivePolicyForPerson(in EffectivePolicyInput) EffectivePolicyStatus {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowUTC := now.UTC()
	freshness := normalizeFreshness(in.Freshness)
	tz := resolveEffectiveTimezone(in.ApplicableRules, in.FallbackTimezone)
	loc := loadRuleLocation(tz)
	uid := in.Member.NumericID()
	targetKey := store.PersonTargetKey(uid, in.ProfileID)
	terms := resolveTermsPtr(in.Terms)

	res := EffectivePolicyStatus{
		Version:             EffectivePolicyVersion,
		EvaluatedAt:         nowUTC,
		Timezone:            tz,
		Freshness:           freshness,
		NextAction:          PolicyNextActionNone,
		ApplicableRuleCount: len(in.ApplicableRules),
	}
	if exc, ok := activeRoutineExceptionForPerson(in.Bin, uid, in.ProfileID, nowUTC); ok {
		res.ActiveRoutineExceptionName = exc.Name
		res.ActiveRoutineExceptionUntil = exc.EndDate
	}

	finalize := func(status, reasonCode, headline, detail string) EffectivePolicyStatus {
		res.Status = status
		res.ReasonCode = reasonCode
		res.Headline = headline
		res.Detail = detail
		res.CorrelationID = makePolicyCorrelationID(in.Bin.ID, targetKey, reasonCode, nowUTC)
		return res
	}

	// Guard against missing/invalid target identity.
	if uid <= 0 {
		res.Freshness = PolicyFreshnessDegraded
		res.RemainingMinutes = nil
		res.NextAction = PolicyNextActionRetry
		res.NextActionLabel = "Refresh status"
		return finalize(
			PolicyStatusDegraded,
			PolicyReasonUnknown,
			"We couldn't verify this account",
			"Account identity could not be confirmed right now. Refresh to try again.",
		)
	}

	// Pre-scan applicable stop_all rules for shared calculations.
	// Note: transcode_only rules do not block Direct Play playback.
	fullRules := make([]ruleEval, 0, len(in.ApplicableRules))
	for _, ev := range in.ApplicableRules {
		if !in.IsTranscoding && strings.EqualFold(strings.TrimSpace(ev.rule.EnforcementMode), "transcode_only") {
			continue
		}
		fullRules = append(fullRules, ev)
	}

	// Compute known minimum remaining budget across all non-degraded budget rules.
	anyBudgetHistoryDegraded := false
	firstDegradedRuleID := ""
	hasBudgetRule := false
	minRemSec := -1.0
	minRemKind := "" // "daily" | "weekend" | "weekly"
	for _, ev := range fullRules {
		if !ev.hasDailyCap && !ev.hasWeeklyCap {
			continue
		}
		hasBudgetRule = true
		if ev.historyDegraded {
			anyBudgetHistoryDegraded = true
			if firstDegradedRuleID == "" {
				firstDegradedRuleID = ev.rule.ID
			}
		}
		if ev.hasDailyCap {
			rem := math.Max(0, ev.dailyRemainingSec)
			if minRemSec < 0 || rem < minRemSec {
				minRemSec = rem
				if ev.isWeekend && ev.rule.WeekendLimitMinutes > 0 {
					minRemKind = "weekend"
				} else {
					minRemKind = "daily"
				}
			}
		}
		if ev.hasWeeklyCap {
			rem := math.Max(0, ev.weeklyRemainingSec)
			if minRemSec < 0 || rem < minRemSec {
				minRemSec = rem
				minRemKind = "weekly"
			}
		}
	}

	knownRemainingPtr := func() *int {
		if !hasBudgetRule || anyBudgetHistoryDegraded || minRemSec < 0 {
			return nil
		}
		return policyIntPtr(minutesFromRemainingSeconds(minRemSec))
	}

	// Evaluate capacity ceilings (parent Bin pool, Sub-Bin pool, account stream cap).
	parentPoolFull := in.SessionsAvailable &&
		in.ParentGroup.GroupMaxStreams > 0 &&
		in.PoolActiveStreams >= in.ParentGroup.GroupMaxStreams &&
		in.PersonActiveSessions == 0
	subGroupPoolFull := in.SessionsAvailable &&
		in.SubGroup != nil &&
		in.SubGroup.GroupMaxStreams > 0 &&
		in.SubGroupActiveStreams >= in.SubGroup.GroupMaxStreams &&
		in.PersonActiveSessions == 0
	accountCapFull := in.SessionsAvailable &&
		in.Member.EffectivePolicy.MaxStreams > 0 &&
		in.MemberActiveStreams >= in.Member.EffectivePolicy.MaxStreams &&
		in.PersonActiveSessions == 0
	poolFull := parentPoolFull || subGroupPoolFull || accountCapFull

	// --- Precedence 1: Account Disabled ---
	if !in.Member.Enabled {
		res.RemainingMinutes = nil
		res.ExtraTimeHelps = false
		res.ExtraTimeCaveat = "Extra time won't help while this account is disabled"
		res.NextAction = PolicyNextActionNone
		return finalize(
			PolicyStatusBlocked,
			PolicyReasonAccountDisabled,
			"Account is disabled",
			fmt.Sprintf("This account is currently disabled. Ask a %s to re-enable access.", terms.ManagerRole),
		)
	}

	// --- Precedence 2: Active Freeze (profile-scoped OR rule-level) ---
	var freezeUntil time.Time
	freezeFound := false
	freezeReason := ""
	freezeRuleID := ""
	if pf, ok := activePersonFreeze(in.Bin, uid, in.ProfileID, nowUTC); ok {
		freezeFound = true
		freezeUntil = pf.Until.UTC()
		freezeReason = strings.TrimSpace(pf.Reason)
	}
	for _, ev := range fullRules {
		if !ev.isFrozen || ev.rule.FrozenUntil == nil {
			continue
		}
		u := ev.rule.FrozenUntil.UTC()
		if !freezeFound || u.After(freezeUntil) {
			freezeFound = true
			freezeUntil = u
			if strings.TrimSpace(ev.rule.FreezeReason) != "" {
				freezeReason = strings.TrimSpace(ev.rule.FreezeReason)
			}
			freezeRuleID = ev.rule.ID
		}
	}
	if freezeFound {
		res.RemainingMinutes = knownRemainingPtr()
		res.BlockingRuleID = freezeRuleID
		res.ExtraTimeHelps = false
		res.NextAction = PolicyNextActionEndPause
		res.NextActionLabel = "End pause"
		if freezeUntil.Year() >= 2100 {
			res.ExtraTimeCaveat = "Extra time won't resume playback while paused"
			detail := fmt.Sprintf("Playback is paused until a %s resumes it.", terms.ManagerRole)
			if freezeReason != "" {
				detail = fmt.Sprintf("Paused (%s) until a %s resumes playback.", freezeReason, terms.ManagerRole)
			}
			return finalize(PolicyStatusBlocked, PolicyReasonFrozen, "Playback is paused", detail)
		}
		res.NextTransitionAt = timePtrUTC(freezeUntil)
		res.NextTransitionLabel = formatTransitionLabel(freezeUntil, nowUTC, loc)
		shortUntil := formatShortClockForHeadline(freezeUntil, nowUTC, loc)
		res.ExtraTimeCaveat = fmt.Sprintf("Extra time won't override the pause until %s", shortUntil)
		headline := fmt.Sprintf("Paused until %s", shortUntil)
		detail := fmt.Sprintf("Playback is paused until %s (%s).", res.NextTransitionLabel, tz)
		if freezeReason != "" {
			detail = fmt.Sprintf("Paused (%s) until %s (%s).", freezeReason, res.NextTransitionLabel, tz)
		}
		return finalize(PolicyStatusBlocked, PolicyReasonFrozen, headline, detail)
	}

	// --- Precedence 3: Outside Allowed Viewing Hours (Bedtime) ---
	var latestBedtimeEnd *time.Time
	bedtimeBlocked := false
	bedtimeRuleID := ""
	bedtimeNoWindow := false
	bedtimeLoc := loc
	bedtimeTZ := tz
	for _, ev := range fullRules {
		if ev.sched.InAllowedWindow {
			continue
		}
		bedtimeBlocked = true
		if bedtimeRuleID == "" {
			bedtimeRuleID = ev.rule.ID
			if strings.TrimSpace(ev.rule.Timezone) != "" {
				bedtimeTZ = strings.TrimSpace(ev.rule.Timezone)
				bedtimeLoc = loadRuleLocation(bedtimeTZ)
			}
		}
		if ev.sched.NextChangeAt == nil {
			bedtimeNoWindow = true
			continue
		}
		cand := ev.sched.NextChangeAt.UTC()
		if latestBedtimeEnd == nil || cand.After(*latestBedtimeEnd) {
			cp := cand
			latestBedtimeEnd = &cp
			if strings.TrimSpace(ev.rule.Timezone) != "" {
				bedtimeTZ = strings.TrimSpace(ev.rule.Timezone)
				bedtimeLoc = loadRuleLocation(bedtimeTZ)
			}
		}
	}
	if bedtimeBlocked {
		res.Timezone = bedtimeTZ
		res.RemainingMinutes = knownRemainingPtr()
		res.BlockingRuleID = bedtimeRuleID
		res.ExtraTimeHelps = false
		res.NextAction = PolicyNextActionNone
		if latestBedtimeEnd != nil && !bedtimeNoWindow {
			res.NextTransitionAt = timePtrUTC(*latestBedtimeEnd)
			res.NextTransitionLabel = formatTransitionLabel(*latestBedtimeEnd, nowUTC, bedtimeLoc)
			shortOpen := formatShortClockForHeadline(*latestBedtimeEnd, nowUTC, bedtimeLoc)
			res.ExtraTimeCaveat = fmt.Sprintf("Extra time won't override %s until %s", terms.Schedules, shortOpen)
			headline := fmt.Sprintf("%s until %s", terms.ScheduleClosed, shortOpen)
			detail := fmt.Sprintf("Outside %s. Viewing opens at %s (%s).", terms.Schedules, res.NextTransitionLabel, bedtimeTZ)
			return finalize(PolicyStatusBlocked, PolicyReasonBedtime, headline, detail)
		}
		res.ExtraTimeCaveat = fmt.Sprintf("Extra time won't override %s", terms.Schedules)
		return finalize(
			PolicyStatusBlocked,
			PolicyReasonBedtime,
			terms.ScheduleClosed,
			fmt.Sprintf("No %s are currently open (%s).", terms.Schedules, bedtimeTZ),
		)
	}

	// --- Precedence 4: Exhausted Budget (daily / weekend / weekly) ---
	// Note: check rawDailyExceeded / rawWeeklyExceeded so fail_closed due to
	// missing history is reported honestly as history_degraded (Precedence 5),
	// never falsely claiming "You used your allowance".
	var dailyExhaustedRule *ruleEval
	var weeklyExhaustedRule *ruleEval
	for i := range fullRules {
		ev := &fullRules[i]
		if ev.hasDailyCap && ev.rawDailyExceeded {
			if dailyExhaustedRule == nil {
				dailyExhaustedRule = ev
			}
		}
		if ev.hasWeeklyCap && ev.rawWeeklyExceeded {
			if weeklyExhaustedRule == nil {
				weeklyExhaustedRule = ev
			}
		}
	}
	if dailyExhaustedRule != nil || weeklyExhaustedRule != nil {
		res.RemainingMinutes = policyIntPtr(0)
		var blocking *ruleEval
		var reasonCode, headline, detail string
		var resetAt time.Time

		if dailyExhaustedRule != nil {
			blocking = dailyExhaustedRule
			rLoc := loadRuleLocation(blocking.rule.Timezone)
			rTZ := blocking.rule.Timezone
			if strings.TrimSpace(rTZ) == "" {
				rTZ = tz
			}
			res.Timezone = rTZ
			resetAt = blocking.todayStart.AddDate(0, 0, 1)
			res.NextTransitionAt = timePtrUTC(resetAt)
			res.NextTransitionLabel = formatTransitionLabel(resetAt, nowUTC, rLoc)
			if blocking.isWeekend && blocking.rule.WeekendLimitMinutes > 0 {
				reasonCode = PolicyReasonWeekendLimit
				headline = "Weekend allowance used"
				detail = fmt.Sprintf("Weekend limit (%s) reached. Resets at %s (%s).", formatDurationHM(blocking.effectiveDailyLimit), res.NextTransitionLabel, rTZ)
			} else {
				reasonCode = PolicyReasonDailyLimit
				headline = "Daily allowance used"
				detail = fmt.Sprintf("Daily limit (%s) reached. Resets at %s (%s).", formatDurationHM(blocking.effectiveDailyLimit), res.NextTransitionLabel, rTZ)
			}
		} else {
			blocking = weeklyExhaustedRule
			rLoc := loadRuleLocation(blocking.rule.Timezone)
			rTZ := blocking.rule.Timezone
			if strings.TrimSpace(rTZ) == "" {
				rTZ = tz
			}
			res.Timezone = rTZ
			resetAt = blocking.weekStart.AddDate(0, 0, 7)
			res.NextTransitionAt = timePtrUTC(resetAt)
			res.NextTransitionLabel = formatTransitionLabel(resetAt, nowUTC, rLoc)
			reasonCode = PolicyReasonWeeklyLimit
			headline = "Weekly allowance used"
			detail = fmt.Sprintf("Weekly limit (%s) reached. Resets %s (%s).", formatDurationHM(blocking.effectiveWeeklyLimit), res.NextTransitionLabel, rTZ)
		}

		res.BlockingRuleID = blocking.rule.ID
		if poolFull {
			res.ExtraTimeHelps = false
			res.ExtraTimeCaveat = fmt.Sprintf("All %s streams are currently in use", terms.GroupSingular)
			res.NextAction = PolicyNextActionViewMyDevices
			res.NextActionLabel = "View my devices"
			detail += fmt.Sprintf(" All %s streams are also currently in use.", terms.GroupSingular)
		} else {
			res.ExtraTimeHelps = true
			res.NextAction = PolicyNextActionAskExtraTime
			res.NextActionLabel = "Ask for extra time"
		}
		return finalize(PolicyStatusBlocked, reasonCode, headline, detail)
	}

	// --- Precedence 5: Degraded / Truncated History on any budget rule ---
	// NEVER report 0m remaining or unlimited time when watch history is unavailable.
	if anyBudgetHistoryDegraded {
		res.Freshness = PolicyFreshnessDegraded
		res.RemainingMinutes = nil
		res.BlockingRuleID = firstDegradedRuleID
		res.ExtraTimeHelps = false
		res.ExtraTimeCaveat = "Allowance status could not be confirmed while watch history is unavailable"
		res.NextAction = PolicyNextActionRetry
		res.NextActionLabel = "Refresh status"
		detail := "Watch-time history is temporarily unavailable or incomplete, so remaining allowance cannot be confirmed right now."
		if in.Bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
			detail = "Watch-time history is temporarily unavailable, and playback is paused safely until allowance can be verified."
		}
		return finalize(
			PolicyStatusDegraded,
			PolicyReasonHistoryDegraded,
			"We couldn't check your allowance",
			detail,
		)
	}

	// --- Precedence 6: Household / Sub-Bin / Account Stream Pool Full ---
	// Omit NextTransitionAt because stream release timing is unpredictable.
	if poolFull {
		res.RemainingMinutes = knownRemainingPtr()
		res.NextTransitionAt = nil
		res.NextTransitionLabel = ""
		res.ExtraTimeHelps = false
		res.ExtraTimeCaveat = fmt.Sprintf("All %s streams are currently in use", terms.GroupSingular)
		res.NextAction = PolicyNextActionViewMyDevices
		res.NextActionLabel = "View my devices"
		var detail string
		switch {
		case accountCapFull && !parentPoolFull && !subGroupPoolFull:
			detail = fmt.Sprintf("All %d concurrent stream(s) on your account are currently in use. Check your devices or stop an unused stream.", in.Member.EffectivePolicy.MaxStreams)
			return finalize(PolicyStatusBlocked, PolicyReasonPoolFull, "All streams on your account are currently in use", detail)
		case subGroupPoolFull && !parentPoolFull && in.SubGroup != nil:
			detail = fmt.Sprintf("All %d shared streams in %s are currently in use. Check your devices or wait for a stream to finish.", in.SubGroup.GroupMaxStreams, in.SubGroup.Name)
			return finalize(PolicyStatusBlocked, PolicyReasonPoolFull, fmt.Sprintf("All %s streams are currently in use", terms.GroupSingular), detail)
		default:
			detail = fmt.Sprintf("All %d shared %s streams are currently in use. Check your devices or wait for a stream to finish.", in.ParentGroup.GroupMaxStreams, terms.GroupSingular)
			return finalize(PolicyStatusBlocked, PolicyReasonPoolFull, fmt.Sprintf("All %s streams are currently in use", terms.GroupSingular), detail)
		}
	}

	// If sessions telemetry itself failed while a stream ceiling exists and no
	// higher-priority rule blocked playback, report unknown capacity degraded cleanly.
	if !in.SessionsAvailable && (in.ParentGroup.GroupMaxStreams > 0 || (in.SubGroup != nil && in.SubGroup.GroupMaxStreams > 0) || in.Member.EffectivePolicy.MaxStreams > 0) {
		res.Freshness = PolicyFreshnessDegraded
		res.RemainingMinutes = knownRemainingPtr()
		res.ExtraTimeHelps = false
		res.NextAction = PolicyNextActionRetry
		res.NextActionLabel = "Refresh status"
		return finalize(
			PolicyStatusDegraded,
			PolicyReasonUnknown,
			"We couldn't check screen availability",
			fmt.Sprintf("Live playback status is temporarily unavailable, so %s %s cannot be confirmed right now.", terms.GroupSingular, strings.ToLower(terms.Capacity)),
		)
	}

	// --- Precedence 7: Allowed ---
	var earliestClose *time.Time
	closeLoc := loc
	closeTZ := tz
	for _, ev := range fullRules {
		if ev.sched.InAllowedWindow && ev.sched.NextChangeAt != nil {
			cand := ev.sched.NextChangeAt.UTC()
			if earliestClose == nil || cand.Before(*earliestClose) {
				cp := cand
				earliestClose = &cp
				if strings.TrimSpace(ev.rule.Timezone) != "" {
					closeTZ = strings.TrimSpace(ev.rule.Timezone)
					closeLoc = loadRuleLocation(closeTZ)
				}
			}
		}
	}

	if earliestClose != nil {
		res.NextTransitionAt = timePtrUTC(*earliestClose)
		res.NextTransitionLabel = formatTransitionLabel(*earliestClose, nowUTC, closeLoc)
	}

	if hasBudgetRule && minRemSec >= 0 {
		remMin := minutesFromRemainingSeconds(minRemSec)
		res.RemainingMinutes = policyIntPtr(remMin)
		var headline string
		if minRemKind == "weekly" {
			headline = fmt.Sprintf("%s left this week", formatDurationHM(remMin))
		} else {
			headline = fmt.Sprintf("%s left today", formatDurationHM(remMin))
		}
		var detail string
		if earliestClose != nil {
			detail = fmt.Sprintf("%s end at %s (%s).", terms.Schedules, res.NextTransitionLabel, closeTZ)
		} else {
			detail = fmt.Sprintf("Watch-time allowance is active (%s).", tz)
		}
		return finalize(PolicyStatusAllowed, PolicyReasonAllowed, headline, detail)
	}

	if earliestClose != nil {
		res.RemainingMinutes = nil
		shortClose := formatShortClockForHeadline(*earliestClose, nowUTC, closeLoc)
		headline := fmt.Sprintf("Allowed until %s", shortClose)
		detail := fmt.Sprintf("No daily watch-time cap. %s end at %s (%s).", terms.Schedules, res.NextTransitionLabel, closeTZ)
		return finalize(PolicyStatusAllowed, PolicyReasonAllowed, headline, detail)
	}

	res.RemainingMinutes = nil
	detail := fmt.Sprintf("No %s or daily watch-time limits apply right now.", terms.Schedules)
	if len(in.ApplicableRules) > 0 && len(fullRules) == 0 {
		detail = "Direct Play has no time limit (transcode-only time rules apply)."
	}
	return finalize(PolicyStatusAllowed, PolicyReasonAllowed, "No time limits", detail)
}
