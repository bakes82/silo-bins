package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const defaultWatchdogInterval = 30 * time.Second

type liveWatchSample struct {
	SessionID      string
	UserID         int
	ProfileID      string
	LastObservedAt time.Time
	LastPaused     bool
	AccumulatedSec float64
}

type quotaUsageSnapshot struct {
	dayKey        string
	weekKey       string
	histTodaySec  float64
	histWeekSec   float64
	totalTodaySec float64
	totalWeekSec  float64
	updatedAt     time.Time
}

// --- API Input & Response Types ---

type TimeRuleInput struct {
	Name                  string                 `json:"name"`
	Enabled               bool                   `json:"enabled"`
	Timezone              string                 `json:"timezone"`
	ScopeKind             string                 `json:"scope_kind"` // "bin" | "sub_group" | "user" | "profile"
	TargetGroupID         int64                  `json:"target_group_id,omitempty"`
	TargetUserID          int                    `json:"target_user_id,omitempty"`
	TargetProfileID       string                 `json:"target_profile_id,omitempty"`
	TargetLabel           string                 `json:"target_label,omitempty"`
	EnforcementMode       string                 `json:"enforcement_mode"` // "stop_all" | "transcode_only"
	DeviceFilterMode      string                 `json:"device_filter_mode,omitempty"`
	DeviceCategories      []string               `json:"device_categories,omitempty"`
	DevicePatterns        []string               `json:"device_patterns,omitempty"`
	AllowedWindows        []store.ScheduleWindow `json:"allowed_windows"`
	DailyLimitMinutes     int                    `json:"daily_limit_minutes"`
	WeekendLimitMinutes   int                    `json:"weekend_limit_minutes"`
	WeeklyLimitMinutes    int                    `json:"weekly_limit_minutes"`
	WarnMilestonesMinutes []int                  `json:"warn_milestones_minutes"`
	FinishEpisodeGraceMin int                    `json:"finish_episode_grace_minutes"`
}

type TimeRuleMemberUsage struct {
	UserID       int     `json:"user_id"`
	Username     string  `json:"username"`
	MinutesToday float64 `json:"minutes_today"`
	MinutesWeek  float64 `json:"minutes_week"`
	PlaysToday   int     `json:"plays_today"`
	PlaysWeek    int     `json:"plays_week"`
}

type TimeRuleWatchLogEntry struct {
	SessionID              string  `json:"session_id"`
	UserID                 int     `json:"user_id"`
	Username               string  `json:"username"`
	ProfileName            string  `json:"profile_name"`
	Title                  string  `json:"title"`
	MediaType              string  `json:"media_type"`
	PlayMethod             string  `json:"play_method"`
	ClientName             string  `json:"client_name"`
	DeviceNickname         string  `json:"device_nickname,omitempty"`
	DeviceCategory         string  `json:"device_category,omitempty"`
	StartedAt              string  `json:"started_at"`
	EndedAt                string  `json:"ended_at,omitempty"`
	WatchedMinutes         float64 `json:"watched_minutes"`
	IsToday                bool    `json:"is_today"`
	IsLive                 bool    `json:"is_live"`
	CumulativeTodayMinutes float64 `json:"cumulative_today_minutes,omitempty"`
	WentOverLimit          bool    `json:"went_over_limit,omitempty"`
	CrossedLimit           bool    `json:"crossed_limit,omitempty"`
	OverLimitByMinutes     float64 `json:"over_limit_by_minutes,omitempty"`
}

type TimeRuleLogView struct {
	Rule                   TimeRuleStatus              `json:"rule"`
	LocalDate              string                      `json:"local_date"`
	MemberBreakdown        []TimeRuleMemberUsage       `json:"member_breakdown"`
	WatchLog               []TimeRuleWatchLogEntry     `json:"watch_log"`
	Adjustments            []store.TimeAdjustmentEntry `json:"adjustments"`
	OverLimitSessionsCount int                         `json:"over_limit_sessions_count,omitempty"`
}

type TimeRuleStatus struct {
	store.TimeRule
	EnforcementSuspended       bool                        `json:"enforcement_suspended"`
	MissingPermissions         []string                    `json:"missing_permissions,omitempty"`
	UsedTodayMinutes           float64                     `json:"used_today_minutes"`
	BaseTodayLimitMinutes      int                         `json:"base_today_limit_minutes"`
	EffectiveTodayLimitMinutes int                         `json:"effective_today_limit_minutes"`
	RemainingTodayMinutes      *float64                    `json:"remaining_today_minutes"`
	UsedWeekMinutes            float64                     `json:"used_week_minutes"`
	RemainingWeekMinutes       *float64                    `json:"remaining_week_minutes"`
	InAllowedWindow            bool                        `json:"in_allowed_window"`
	NextWindowChange           string                      `json:"next_window_change"`
	IsFrozen                   bool                        `json:"is_frozen"`
	Status                     string                      `json:"status"` // "ok" | "warning" | "blocked_schedule" | "blocked_quota" | "frozen"
	HistoryDegraded            bool                        `json:"history_degraded,omitempty"`
	HistoryError               string                      `json:"history_error,omitempty"`
	MemberUsageToday           []TimeRuleMemberUsage       `json:"member_usage_today,omitempty"`
	TodayAdjustments           []store.TimeAdjustmentEntry `json:"today_adjustments,omitempty"`
}

type BinTimeControlsSummary struct {
	EnforcementSuspended       bool     `json:"enforcement_suspended"`
	MissingPermissions         []string `json:"missing_permissions,omitempty"`
	ActiveRules                int      `json:"active_rules"`
	FrozenCount                int      `json:"frozen_count"`
	EnforcementIntervalSeconds int      `json:"enforcement_interval_seconds"`
	LastEnforcedAt             string   `json:"last_enforced_at,omitempty"`
	WarningsSentToday          int      `json:"warnings_sent_today"`
	StopsToday                 int      `json:"stops_today"`
	HistoryDegraded            bool     `json:"history_degraded,omitempty"`
	HistoryError               string   `json:"history_error,omitempty"`
}

type BinTimeControlsView struct {
	Rules   []TimeRuleStatus       `json:"rules"`
	Summary BinTimeControlsSummary `json:"summary"`
}

type MemberTimeStatus struct {
	RuleID                     string   `json:"rule_id,omitempty"`
	RuleName                   string   `json:"rule_name"`
	ScopeKind                  string   `json:"scope_kind"`
	EnforcementMode            string   `json:"enforcement_mode"`
	DeviceFilterMode           string   `json:"device_filter_mode,omitempty"`
	DeviceCategories           []string `json:"device_categories,omitempty"`
	DevicePatterns             []string `json:"device_patterns,omitempty"`
	UsedTodayMinutes           float64  `json:"used_today_minutes"`
	EffectiveTodayLimitMinutes int      `json:"effective_today_limit_minutes"`
	RemainingTodayMinutes      *float64 `json:"remaining_today_minutes"`
	UsedWeekMinutes            float64  `json:"used_week_minutes"`
	WeeklyLimitMinutes         int      `json:"weekly_limit_minutes"`
	RemainingWeekMinutes       *float64 `json:"remaining_week_minutes"`
	InAllowedWindow            bool     `json:"in_allowed_window"`
	NextWindowChange           string   `json:"next_window_change"`
	IsFrozen                   bool     `json:"is_frozen"`
	FreezeReason               string   `json:"freeze_reason,omitempty"`
	Status                     string   `json:"status"`
	HistoryDegraded            bool     `json:"history_degraded,omitempty"`
	HistoryError               string   `json:"history_error,omitempty"`
}

type EnforcementResult struct {
	CheckedSessions int `json:"checked_sessions"`
	WarningsSent    int `json:"warnings_sent"`
	SessionsStopped int `json:"sessions_stopped"`
}

// --- Clock & In-Memory State Helpers ---

func (s *Service) now() time.Time {
	s.tcMu.Lock()
	fn := s.nowFn
	s.tcMu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (s *Service) setClock(fn func() time.Time) {
	s.tcMu.Lock()
	s.nowFn = fn
	s.tcMu.Unlock()
}

func (s *Service) initTimeControlStateLocked() {
	if s.sentWarnings == nil {
		s.sentWarnings = make(map[string]bool)
	}
	if s.greetedSessions == nil {
		s.greetedSessions = make(map[string]bool)
	}
	if s.liveTracked == nil {
		s.liveTracked = make(map[string]liveWatchSample)
	}
	if s.lastKnownRuleUsage == nil {
		s.lastKnownRuleUsage = make(map[string]quotaUsageSnapshot)
	}
}

func (s *Service) recordKnownRuleUsage(ruleID, dayKey, weekKey string, histTodaySec, histWeekSec, totalTodaySec, totalWeekSec float64, now time.Time) {
	if ruleID == "" {
		return
	}
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.initTimeControlStateLocked()
	prev := s.lastKnownRuleUsage[ruleID]
	next := quotaUsageSnapshot{
		dayKey:        dayKey,
		weekKey:       weekKey,
		histTodaySec:  histTodaySec,
		histWeekSec:   histWeekSec,
		totalTodaySec: totalTodaySec,
		totalWeekSec:  totalWeekSec,
		updatedAt:     now.UTC(),
	}
	if prev.dayKey == dayKey {
		next.histTodaySec = math.Max(prev.histTodaySec, histTodaySec)
		next.totalTodaySec = math.Max(prev.totalTodaySec, totalTodaySec)
	}
	if prev.weekKey == weekKey {
		next.histWeekSec = math.Max(prev.histWeekSec, histWeekSec)
		next.totalWeekSec = math.Max(prev.totalWeekSec, totalWeekSec)
	}
	s.lastKnownRuleUsage[ruleID] = next
}

func (s *Service) loadKnownRuleUsage(ruleID string) (quotaUsageSnapshot, bool) {
	if ruleID == "" {
		return quotaUsageSnapshot{}, false
	}
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	snap, ok := s.lastKnownRuleUsage[ruleID]
	return snap, ok
}

func (s *Service) rollStatsDayLocked(now time.Time) {
	day := now.UTC().Format("2006-01-02")
	if s.statsDay != day {
		s.statsDay = day
		s.warningsSentToday = 0
		s.stopsToday = 0
	}
}

func (s *Service) recordWatchdogStats(now time.Time, warnings, stops int) {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.rollStatsDayLocked(now)
	s.lastEnforcedAt = now.UTC()
	s.warningsSentToday += warnings
	s.stopsToday += stops
}

func (s *Service) clearRuleWarnings(ruleID string) {
	if ruleID == "" {
		return
	}
	needle := "|" + ruleID + "|"
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	for k := range s.sentWarnings {
		if strings.Contains(k, needle) {
			delete(s.sentWarnings, k)
		}
	}
}

func (s *Service) clearRuleState(ruleID string) {
	if ruleID == "" {
		return
	}
	needle := "|" + ruleID + "|"
	suffix := "|" + ruleID
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	for k := range s.sentWarnings {
		if strings.Contains(k, needle) {
			delete(s.sentWarnings, k)
		}
	}
	for k := range s.greetedSessions {
		if strings.HasSuffix(k, suffix) {
			delete(s.greetedSessions, k)
		}
	}
	delete(s.lastKnownRuleUsage, ruleID)
}

func sessionTrackKey(sess siloclient.PlaybackSession) string {
	if sess.SessionID != "" {
		return sess.SessionID
	}
	return fmt.Sprintf("anon:%s:%s:%s", sess.UserID, sess.ProfileID, sess.StartedAt)
}

func warningKey(sessionID, ruleID, reasonKind string, milestoneMin int) string {
	return fmt.Sprintf("%s|%s|%s|%d", sessionID, ruleID, reasonKind, milestoneMin)
}

func greetKey(sessionID, ruleID string) string {
	return sessionID + "|" + ruleID
}

// observeLiveSessions updates unpaused elapsed seconds for all active sessions
// and prunes state belonging to stopped sessions.
func (s *Service) observeLiveSessions(sessions []siloclient.PlaybackSession, now time.Time) map[string]float64 {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.initTimeControlStateLocked()

	activeKeys := make(map[string]bool, len(sessions))
	snapshot := make(map[string]float64, len(sessions))

	for _, sess := range sessions {
		key := sessionTrackKey(sess)
		activeKeys[key] = true

		sample, exists := s.liveTracked[key]
		if !exists {
			var initialSec float64
			if !sess.IsPaused {
				if startedAt, err := parseRFC3339Time(sess.StartedAt); err == nil && startedAt.Before(now) {
					initialSec = now.Sub(startedAt).Seconds()
					if initialSec > 16*3600 {
						initialSec = 16 * 3600
					}
				}
			}
			sample = liveWatchSample{
				SessionID:      key,
				UserID:         sess.NumericUserID(),
				ProfileID:      sess.ProfileID,
				LastObservedAt: now,
				LastPaused:     sess.IsPaused,
				AccumulatedSec: initialSec,
			}
		} else {
			if !sess.IsPaused && !sample.LastPaused {
				if delta := now.Sub(sample.LastObservedAt).Seconds(); delta > 0 {
					sample.AccumulatedSec += delta
				}
			}
			sample.LastObservedAt = now
			sample.LastPaused = sess.IsPaused
		}

		s.liveTracked[key] = sample
		snapshot[key] = sample.AccumulatedSec
	}

	for k := range s.liveTracked {
		if !activeKeys[k] {
			delete(s.liveTracked, k)
		}
	}
	for k := range s.sentWarnings {
		sessID, _, _ := strings.Cut(k, "|")
		if !activeKeys[sessID] {
			delete(s.sentWarnings, k)
		}
	}
	for k := range s.greetedSessions {
		sessID, _, _ := strings.Cut(k, "|")
		if !activeKeys[sessID] {
			delete(s.greetedSessions, k)
		}
	}

	return snapshot
}

func (s *Service) snapshotLiveSessions() map[string]float64 {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	out := make(map[string]float64, len(s.liveTracked))
	for k, v := range s.liveTracked {
		out[k] = v.AccumulatedSec
	}
	return out
}

// --- Schedule & Quota Evaluation ---

type scheduleEval struct {
	InAllowedWindow   bool
	MinutesUntilClose float64 // -1 if always allowed / no upcoming close
	NextWindowChange  string
	ClosesAtLabel     string
	NextChangeAt      *time.Time
}

type timeInterval struct {
	start time.Time
	end   time.Time
}

func loadRuleLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

func parseHHMM(raw string) (hour, min, totalMin int, err error) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) != 2 {
		return 0, 0, 0, fmt.Errorf("invalid time %q (expected HH:MM)", raw)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, 0, fmt.Errorf("invalid time %q (expected HH:MM)", raw)
	}
	if h == 24 && m == 0 {
		return 24, 0, 1440, nil
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, 0, fmt.Errorf("invalid time %q (out of range)", raw)
	}
	return h, m, h*60 + m, nil
}

func formatClock12h(t time.Time) string {
	return t.Format("3:04 PM")
}

func formatWindowChange(verb string, target, localNow time.Time) string {
	sameDay := target.Year() == localNow.Year() && target.YearDay() == localNow.YearDay()
	if sameDay || target.Sub(localNow) < 24*time.Hour {
		return fmt.Sprintf("%s at %s", verb, formatClock12h(target))
	}
	return fmt.Sprintf("%s %s", verb, target.Format("Mon 3:04 PM"))
}

func evaluateSchedule(windows []store.ScheduleWindow, tz string, now time.Time) scheduleEval {
	if len(windows) == 0 {
		return scheduleEval{
			InAllowedWindow:   true,
			MinutesUntilClose: -1,
			NextWindowChange:  "Always allowed",
		}
	}

	loc := loadRuleLocation(tz)
	local := now.In(loc)
	todayMidnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)

	intervals := make([]timeInterval, 0, len(windows)*9)
	for dayOffset := -1; dayOffset <= 7; dayOffset++ {
		dayDate := todayMidnight.AddDate(0, 0, dayOffset)
		wd := int(dayDate.Weekday())
		for _, w := range windows {
			if !slices.Contains(w.Days, wd) {
				continue
			}
			sh, sm, sMin, err1 := parseHHMM(w.StartTime)
			eh, em, eMin, err2 := parseHHMM(w.EndTime)
			if err1 != nil || err2 != nil {
				continue
			}
			var start time.Time
			if sMin == 1440 {
				start = dayDate.AddDate(0, 0, 1)
			} else {
				start = time.Date(dayDate.Year(), dayDate.Month(), dayDate.Day(), sh, sm, 0, 0, loc)
			}
			var end time.Time
			switch {
			case sMin < eMin:
				if eMin == 1440 {
					end = dayDate.AddDate(0, 0, 1)
				} else {
					end = time.Date(dayDate.Year(), dayDate.Month(), dayDate.Day(), eh, em, 0, 0, loc)
				}
			case sMin > eMin:
				// Overnight window wrapping past midnight onto next day.
				nextDay := dayDate.AddDate(0, 0, 1)
				end = time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), eh, em, 0, 0, loc)
			default:
				// Full 24h window when start == end.
				end = start.AddDate(0, 0, 1)
			}
			if end.After(start) {
				intervals = append(intervals, timeInterval{start: start, end: end})
			}
		}
	}

	if len(intervals) == 0 {
		return scheduleEval{
			InAllowedWindow:   false,
			MinutesUntilClose: 0,
			NextWindowChange:  "No scheduled windows",
		}
	}

	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].start.Equal(intervals[j].start) {
			return intervals[i].end.Before(intervals[j].end)
		}
		return intervals[i].start.Before(intervals[j].start)
	})

	merged := make([]timeInterval, 0, len(intervals))
	for _, iv := range intervals {
		if len(merged) == 0 {
			merged = append(merged, iv)
			continue
		}
		last := &merged[len(merged)-1]
		if !iv.start.After(last.end) {
			if iv.end.After(last.end) {
				last.end = iv.end
			}
		} else {
			merged = append(merged, iv)
		}
	}

	for _, iv := range merged {
		if !local.Before(iv.start) && local.Before(iv.end) {
			if iv.end.After(local.AddDate(0, 0, 7)) {
				return scheduleEval{
					InAllowedWindow:   true,
					MinutesUntilClose: -1,
					NextWindowChange:  "Always allowed",
				}
			}
			endAt := iv.end
			return scheduleEval{
				InAllowedWindow:   true,
				MinutesUntilClose: iv.end.Sub(local).Minutes(),
				NextWindowChange:  formatWindowChange("Closes", iv.end, local),
				ClosesAtLabel:     formatClock12h(iv.end),
				NextChangeAt:      &endAt,
			}
		}
	}

	for _, iv := range merged {
		if iv.start.After(local) {
			startAt := iv.start
			return scheduleEval{
				InAllowedWindow:   false,
				MinutesUntilClose: 0,
				NextWindowChange:  formatWindowChange("Opens", iv.start, local),
				NextChangeAt:      &startAt,
			}
		}
	}

	return scheduleEval{
		InAllowedWindow:   false,
		MinutesUntilClose: 0,
		NextWindowChange:  "No scheduled windows",
	}
}

func parseRFC3339Time(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func ruleMatchesTarget(rule store.TimeRule, scope *binScope, userID int, profileID string) bool {
	member, ok := scope.memberByID[userID]
	if !ok {
		return false
	}
	switch rule.ScopeKind {
	case "bin":
		return true
	case "sub_group":
		return rule.TargetGroupID > 0 && member.NumericGroupID() == rule.TargetGroupID
	case "user":
		return rule.TargetUserID > 0 && userID == rule.TargetUserID
	case "profile":
		return rule.TargetUserID > 0 && userID == rule.TargetUserID &&
			rule.TargetProfileID != "" && profileID == rule.TargetProfileID
	default:
		return false
	}
}

func ruleMatchesMemberViewer(rule store.TimeRule, userID int, groupID int64, profileID string) bool {
	switch rule.ScopeKind {
	case "bin":
		return true
	case "sub_group":
		return rule.TargetGroupID > 0 && groupID == rule.TargetGroupID
	case "user":
		return rule.TargetUserID > 0 && userID == rule.TargetUserID
	case "profile":
		if rule.TargetUserID <= 0 || userID != rule.TargetUserID {
			return false
		}
		if profileID == "" {
			return true
		}
		return rule.TargetProfileID != "" && profileID == rule.TargetProfileID
	default:
		return false
	}
}

func timeRuleMatchesDevice(bin store.Bin, rule store.TimeRule, userID int, deviceID, clientName, platform string) bool {
	mode := strings.ToLower(strings.TrimSpace(rule.DeviceFilterMode))
	if mode == "" || mode == store.DeviceFilterAny {
		return true
	}
	if len(rule.DeviceCategories) == 0 && len(rule.DevicePatterns) == 0 {
		return true
	}
	_, nickname, category := resolveDeviceDisplayInfo(bin, userID, deviceID, clientName, platform)
	matched := slices.Contains(rule.DeviceCategories, category)
	if !matched && len(rule.DevicePatterns) > 0 {
		haystacks := []string{
			strings.ToLower(strings.TrimSpace(nickname)),
			strings.ToLower(strings.TrimSpace(clientName)),
			strings.ToLower(strings.TrimSpace(platform)),
			strings.ToLower(strings.TrimSpace(deviceID)),
		}
		for _, pat := range rule.DevicePatterns {
			p := strings.ToLower(strings.TrimSpace(pat))
			if p == "" {
				continue
			}
			for _, h := range haystacks {
				if h != "" && strings.Contains(h, p) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
	}
	if mode == store.DeviceFilterExclude {
		return !matched
	}
	return matched
}

type historyQueryKey struct {
	userID    int
	profileID string
	afterUnix int64
}

type historyFetchResult struct {
	entries  []siloclient.PlaybackHistoryEntry
	degraded bool
	err      error
}

type historyLoader struct {
	cl       *siloclient.Client
	cache    map[historyQueryKey]historyFetchResult
	disabled bool
}

func newHistoryLoader(cl *siloclient.Client) *historyLoader {
	return &historyLoader{
		cl:    cl,
		cache: make(map[historyQueryKey]historyFetchResult),
	}
}

func (s *Service) newHistoryLoader(ctx context.Context, cl *siloclient.Client) *historyLoader {
	return &historyLoader{
		cl:       cl,
		cache:    make(map[historyQueryKey]historyFetchResult),
		disabled: !s.hasScope(ctx, siloclient.ScopeAdminMonitorRead),
	}
}

func (hl *historyLoader) fetchSingle(ctx context.Context, uid int, pid string, weekStart time.Time) historyFetchResult {
	if hl.disabled {
		return historyFetchResult{
			degraded: true,
			err:      errForbidden("Playback history requires the Silo API key scope admin:monitor:read."),
		}
	}
	key := historyQueryKey{
		userID:    uid,
		profileID: pid,
		afterUnix: weekStart.UTC().Unix(),
	}
	if cached, ok := hl.cache[key]; ok {
		return cached
	}
	// If a healthy user-wide fetch for this (uid, weekStart) is already cached,
	// derive profile-scoped entries in memory without making another upstream call.
	if pid != "" {
		userWideKey := historyQueryKey{
			userID:    uid,
			profileID: "",
			afterUnix: weekStart.UTC().Unix(),
		}
		if userCached, ok := hl.cache[userWideKey]; ok && !userCached.degraded {
			filtered := make([]siloclient.PlaybackHistoryEntry, 0, len(userCached.entries))
			for _, h := range userCached.entries {
				if h.NumericUserID() == uid && strings.TrimSpace(h.ProfileID) == pid {
					filtered = append(filtered, h)
				}
			}
			res := historyFetchResult{entries: filtered}
			hl.cache[key] = res
			return res
		}
	}
	entries, err := hl.cl.ListPlaybackHistory(ctx, uid, pid, weekStart)
	if err != nil {
		// F13/F14: Never turn history errors or pagination truncation into a
		// healthy empty cache entry; preserve partial entries (if any) and mark degraded.
		res := historyFetchResult{
			entries:  entries,
			degraded: true,
			err:      err,
		}
		hl.cache[key] = res
		return res
	}
	res := historyFetchResult{entries: entries}
	hl.cache[key] = res
	return res
}

func (hl *historyLoader) fetch(ctx context.Context, rule store.TimeRule, scope *binScope, weekStart time.Time) historyFetchResult {
	if hl.disabled {
		return historyFetchResult{
			degraded: true,
			err:      errForbidden("Playback history requires the Silo API key scope admin:monitor:read."),
		}
	}
	switch rule.ScopeKind {
	case "user":
		return hl.fetchSingle(ctx, rule.TargetUserID, "", weekStart)
	case "profile":
		return hl.fetchSingle(ctx, rule.TargetUserID, rule.TargetProfileID, weekStart)
	}
	// F14: Scope bin/sub_group history queries per matching Bin member so
	// unrelated server-wide history cannot push this Bin past pagination limits.
	var merged []siloclient.PlaybackHistoryEntry
	seenSession := make(map[string]bool)
	degraded := false
	var firstErr error
	for _, m := range scope.members {
		uid := m.NumericID()
		if rule.ScopeKind == "sub_group" && m.NumericGroupID() != rule.TargetGroupID {
			continue
		}
		res := hl.fetchSingle(ctx, uid, "", weekStart)
		if res.degraded {
			degraded = true
			if firstErr == nil {
				firstErr = res.err
			}
		}
		for _, h := range res.entries {
			if h.NumericUserID() != uid {
				continue
			}
			if h.SessionID != "" {
				if seenSession[h.SessionID] {
					continue
				}
				seenSession[h.SessionID] = true
			}
			merged = append(merged, h)
		}
	}
	return historyFetchResult{
		entries:  merged,
		degraded: degraded,
		err:      firstErr,
	}
}

type ruleEval struct {
	rule                 store.TimeRule
	todayStr             string
	todayStart           time.Time
	weekStart            time.Time
	isWeekend            bool
	sched                scheduleEval
	isFrozen             bool
	hasDailyCap          bool
	hasWeeklyCap         bool
	usedTodaySec         float64
	usedWeekSec          float64
	baseDailyLimit       int
	effectiveDailyLimit  int
	effectiveWeeklyLimit int
	dailyRemainingSec    float64 // -1 if unlimited
	weeklyRemainingSec   float64 // -1 if unlimited
	rawDailyExceeded     bool    // true if observed/preserved usage exceeded daily cap before fail_closed forcing
	rawWeeklyExceeded    bool    // true if observed/preserved usage exceeded weekly cap before fail_closed forcing
	dailyExceeded        bool
	weeklyExceeded       bool
	historyDegraded      bool
	historyError         string
	status               string
	memberUsageToday     []TimeRuleMemberUsage
}

func (s *Service) evaluateRule(
	ctx context.Context,
	rule store.TimeRule,
	scope *binScope,
	sessions []siloclient.PlaybackSession,
	liveSec map[string]float64,
	loader *historyLoader,
	now time.Time,
) ruleEval {
	return s.evaluateRuleWithOptions(ctx, rule, scope, sessions, liveSec, loader, now, true)
}

func (s *Service) evaluateRuleWithOptions(
	ctx context.Context,
	rule store.TimeRule,
	scope *binScope,
	sessions []siloclient.PlaybackSession,
	liveSec map[string]float64,
	loader *historyLoader,
	now time.Time,
	fetchHistoryIfUncapped bool,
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

	var histRes historyFetchResult
	if fetchHistoryIfUncapped || hasDailyCap || hasWeeklyCap {
		histRes = loader.fetch(ctx, rule, scope, weekStart)
	}
	historyEntries := histRes.entries
	historySessionIDs := make(map[string]bool, len(historyEntries))

	var histDailySec, histWeeklySec float64
	var liveDailySec, liveWeeklySec float64
	type memberAcc struct {
		uid        int
		username   string
		todaySec   float64
		weekSec    float64
		playsToday int
		playsWeek  int
	}
	byMember := make(map[int]*memberAcc)
	getMemberAcc := func(uid int) *memberAcc {
		if a, ok := byMember[uid]; ok {
			return a
		}
		uname := fmt.Sprintf("User #%d", uid)
		if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
			uname = m.Username
		}
		a := &memberAcc{uid: uid, username: uname}
		byMember[uid] = a
		return a
	}

	for _, h := range historyEntries {
		uid := h.NumericUserID()
		if !ruleMatchesTarget(rule, scope, uid, h.ProfileID) {
			continue
		}
		if rule.EnforcementMode == "transcode_only" && h.NormalizedPlayMethod() != "transcode" {
			continue
		}
		if !timeRuleMatchesDevice(scope.bin, rule, uid, derefTrim(h.DeviceID), derefTrim(h.ClientName), derefTrim(h.DevicePlatform)) {
			continue
		}
		endedAt, err := parseRFC3339Time(h.EndedAt)
		if err != nil {
			continue
		}
		watched := h.WatchedSeconds()
		if watched <= 0 {
			continue
		}
		startedAt, startErr := parseRFC3339Time(h.StartedAt)

		if !endedAt.Before(weekStart) {
			part := watched
			if startErr == nil && startedAt.Before(weekStart) {
				if span := endedAt.Sub(weekStart).Seconds(); span < part {
					part = math.Max(0, span)
				}
			}
			histWeeklySec += part
			acc := getMemberAcc(uid)
			acc.weekSec += part
			acc.playsWeek++
			if h.SessionID != "" {
				historySessionIDs[h.SessionID] = true
			}
		}
		if !endedAt.Before(todayStart) {
			part := watched
			if startErr == nil && startedAt.Before(todayStart) {
				if span := endedAt.Sub(todayStart).Seconds(); span < part {
					part = math.Max(0, span)
				}
			}
			histDailySec += part
			acc := getMemberAcc(uid)
			acc.todaySec += part
			acc.playsToday++
			if h.SessionID != "" {
				historySessionIDs[h.SessionID] = true
			}
		}
	}

	maxTodaySec := math.Max(0, now.Sub(todayStart).Seconds())
	maxWeekSec := math.Max(0, now.Sub(weekStart).Seconds())
	for _, sess := range sessions {
		if sess.SessionID != "" && historySessionIDs[sess.SessionID] {
			continue
		}
		uid := sess.NumericUserID()
		if !ruleMatchesTarget(rule, scope, uid, sess.ProfileID) {
			continue
		}
		if rule.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
			continue
		}
		if !timeRuleMatchesDevice(scope.bin, rule, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
			continue
		}
		elapsed := liveSec[sessionTrackKey(sess)]
		if elapsed <= 0 {
			continue
		}
		todayPart := elapsed
		if todayPart > maxTodaySec {
			todayPart = maxTodaySec
		}
		weekPart := elapsed
		if weekPart > maxWeekSec {
			weekPart = maxWeekSec
		}
		liveDailySec += todayPart
		liveWeeklySec += weekPart
		acc := getMemberAcc(uid)
		acc.todaySec += todayPart
		acc.weekSec += weekPart
		acc.playsToday++
		acc.playsWeek++
	}

	dailySec := histDailySec + liveDailySec
	weeklySec := histWeeklySec + liveWeeklySec

	historyDegraded := histRes.degraded
	historyErr := ""
	if historyDegraded {
		if histRes.err != nil {
			historyErr = histRes.err.Error()
		} else {
			historyErr = "playback history unavailable"
		}
		// F13: Preserve last-known watch-time accounting for the current day/week
		// so a history outage never resets an already-exhausted user back to 0m.
		if known, ok := s.loadKnownRuleUsage(rule.ID); ok {
			if known.dayKey == todayStr {
				preserved := math.Max(known.histTodaySec+liveDailySec, known.totalTodaySec)
				if preserved > dailySec {
					dailySec = preserved
				}
			}
			if known.weekKey == weekKey {
				preserved := math.Max(known.histWeekSec+liveWeeklySec, known.totalWeekSec)
				if preserved > weeklySec {
					weeklySec = preserved
				}
			}
		}
	} else {
		s.recordKnownRuleUsage(rule.ID, todayStr, weekKey, histDailySec, histWeeklySec, dailySec, weeklySec, now)
	}

	memberUsage := make([]TimeRuleMemberUsage, 0, len(byMember))
	for _, acc := range byMember {
		if acc.todaySec <= 0 && acc.playsToday == 0 {
			continue
		}
		memberUsage = append(memberUsage, TimeRuleMemberUsage{
			UserID:       acc.uid,
			Username:     acc.username,
			MinutesToday: roundMinutes(acc.todaySec),
			MinutesWeek:  roundMinutes(acc.weekSec),
			PlaysToday:   acc.playsToday,
			PlaysWeek:    acc.playsWeek,
		})
	}
	sort.Slice(memberUsage, func(i, j int) bool {
		if memberUsage[i].MinutesToday != memberUsage[j].MinutesToday {
			return memberUsage[i].MinutesToday > memberUsage[j].MinutesToday
		}
		return memberUsage[i].Username < memberUsage[j].Username
	})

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
		raw := float64(effectiveDaily)*60.0 - dailySec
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
		raw := float64(effectiveWeekly)*60.0 - weeklySec
		if effectiveWeekly == 0 || raw <= 0 {
			rawWeeklyExceeded = true
			weeklyRemSec = 0
		} else {
			weeklyRemSec = raw
		}
	}

	dailyExceeded := rawDailyExceeded
	weeklyExceeded := rawWeeklyExceeded

	// F13: Under explicit fail_closed policy, block quota-limited rules whenever
	// playback history is unavailable or truncated.
	if historyDegraded && scope.bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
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
		usedTodaySec:         dailySec,
		usedWeekSec:          weeklySec,
		baseDailyLimit:       baseDaily,
		effectiveDailyLimit:  effectiveDaily,
		effectiveWeeklyLimit: effectiveWeekly,
		dailyRemainingSec:    dailyRemSec,
		weeklyRemainingSec:   weeklyRemSec,
		rawDailyExceeded:     rawDailyExceeded,
		rawWeeklyExceeded:    rawWeeklyExceeded,
		dailyExceeded:        dailyExceeded,
		weeklyExceeded:       weeklyExceeded,
		historyDegraded:      historyDegraded,
		historyError:         historyErr,
		memberUsageToday:     memberUsage,
	}
	ev.status = computeRuleHealthStatus(ev)
	return ev
}

// --- Profile-Scoped Bonus & Freeze Helpers (HH-01) ---

func activePersonFreeze(bin store.Bin, userID int, profileID string, now time.Time) (*store.PersonFreeze, bool) {
	if len(bin.PersonFreezes) == 0 {
		return nil, false
	}
	var best *store.PersonFreeze
	checkKey := func(k string) {
		if fr, ok := bin.PersonFreezes[k]; ok && !fr.Until.IsZero() && now.Before(fr.Until) {
			cp := fr
			if best == nil || cp.Until.After(best.Until) {
				best = &cp
			}
		}
	}
	if pid := strings.TrimSpace(profileID); pid != "" {
		checkKey(store.PersonTargetKey(userID, pid))
	}
	checkKey(store.PersonTargetKey(userID, ""))
	if best == nil {
		return nil, false
	}
	return best, true
}

func hasAnyActivePersonFreeze(bin store.Bin, now time.Time) bool {
	for _, fr := range bin.PersonFreezes {
		if !fr.Until.IsZero() && now.Before(fr.Until) {
			return true
		}
	}
	return false
}

func personBonusMinutesForDay(bin store.Bin, userID int, profileID, dayKey string) int {
	if len(bin.PersonBonuses) == 0 || strings.TrimSpace(dayKey) == "" {
		return 0
	}
	total := 0
	if pid := strings.TrimSpace(profileID); pid != "" {
		if byDay := bin.PersonBonuses[store.PersonTargetKey(userID, pid)]; byDay != nil {
			total += byDay[dayKey]
		}
	}
	if byDay := bin.PersonBonuses[store.PersonTargetKey(userID, "")]; byDay != nil {
		total += byDay[dayKey]
	}
	if total < -1440 {
		return -1440
	}
	if total > 1440 {
		return 1440
	}
	return total
}

// applyPersonBonusToRuleEval overlays a person-scoped daily bonus (from
// Bin.PersonBonuses) onto a ruleEval strictly for the given (userID, profileID)
// without modifying the shared TimeRule or affecting sibling profiles.
func applyPersonBonusToRuleEval(ev ruleEval, bin store.Bin, userID int, profileID string) ruleEval {
	extra := personBonusMinutesForDay(bin, userID, profileID, ev.todayStr)
	if extra == 0 {
		return ev
	}
	out := ev
	if out.hasDailyCap {
		out.effectiveDailyLimit = max(out.effectiveDailyLimit+extra, 0)
		raw := float64(out.effectiveDailyLimit)*60.0 - out.usedTodaySec
		if out.effectiveDailyLimit == 0 || raw <= 0 {
			out.rawDailyExceeded = true
			out.dailyRemainingSec = 0
		} else {
			out.rawDailyExceeded = false
			out.dailyRemainingSec = raw
		}
		out.dailyExceeded = out.rawDailyExceeded
	}
	if out.hasWeeklyCap {
		out.effectiveWeeklyLimit = max(out.effectiveWeeklyLimit+extra, 0)
		raw := float64(out.effectiveWeeklyLimit)*60.0 - out.usedWeekSec
		if out.effectiveWeeklyLimit == 0 || raw <= 0 {
			out.rawWeeklyExceeded = true
			out.weeklyRemainingSec = 0
		} else {
			out.rawWeeklyExceeded = false
			out.weeklyRemainingSec = raw
		}
		out.weeklyExceeded = out.rawWeeklyExceeded
	}
	if out.historyDegraded && bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
		if out.hasDailyCap {
			out.dailyExceeded = true
			out.dailyRemainingSec = 0
		}
		if out.hasWeeklyCap {
			out.weeklyExceeded = true
			out.weeklyRemainingSec = 0
		}
	}
	out.status = computeRuleHealthStatus(out)
	return out
}

func (s *Service) clearPersonSessionWarnings(userID int, profileID string, sessions []siloclient.PlaybackSession) {
	pid := strings.TrimSpace(profileID)
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	for _, sess := range sessions {
		if sess.SessionID == "" || sess.NumericUserID() != userID {
			continue
		}
		if pid != "" && strings.TrimSpace(sess.ProfileID) != pid {
			continue
		}
		prefix := sess.SessionID + "|"
		for k := range s.sentWarnings {
			if strings.HasPrefix(k, prefix) {
				delete(s.sentWarnings, k)
			}
		}
	}
}

func computeRuleHealthStatus(ev ruleEval) string {
	if ev.isFrozen {
		return "frozen"
	}
	if !ev.sched.InAllowedWindow {
		return "blocked_schedule"
	}
	if ev.dailyExceeded || ev.weeklyExceeded {
		return "blocked_quota"
	}
	tightSec, _ := ev.tightestCutoffSeconds()
	if tightSec > 0 {
		warnThresholdMin := 15.0
		if len(ev.rule.WarnMilestonesMinutes) > 0 {
			maxM := 0
			for _, m := range ev.rule.WarnMilestonesMinutes {
				if m > maxM {
					maxM = m
				}
			}
			if maxM > 0 {
				warnThresholdMin = float64(maxM)
			}
		}
		if tightSec/60.0 <= warnThresholdMin {
			return "warning"
		}
	}
	return "ok"
}

func (ev ruleEval) tightestCutoffSeconds() (float64, string) {
	tightest := -1.0
	reason := ""
	if ev.sched.InAllowedWindow && ev.sched.MinutesUntilClose > 0 {
		tightest = ev.sched.MinutesUntilClose * 60.0
		reason = "schedule"
	}
	if ev.effectiveDailyLimit > 0 && ev.dailyRemainingSec > 0 {
		if tightest < 0 || ev.dailyRemainingSec < tightest {
			tightest = ev.dailyRemainingSec
			reason = "daily"
		}
	}
	if ev.effectiveWeeklyLimit > 0 && ev.weeklyRemainingSec > 0 {
		if tightest < 0 || ev.weeklyRemainingSec < tightest {
			tightest = ev.weeklyRemainingSec
			reason = "weekly"
		}
	}
	return tightest, reason
}

func roundMinutes(sec float64) float64 {
	if sec <= 0 {
		return 0
	}
	return math.Round((sec/60.0)*10) / 10
}

func (ev ruleEval) toStatus() TimeRuleStatus {
	var remToday *float64
	if ev.hasDailyCap {
		v := roundMinutes(ev.dailyRemainingSec)
		remToday = &v
	}
	var remWeek *float64
	if ev.hasWeeklyCap {
		v := roundMinutes(ev.weeklyRemainingSec)
		remWeek = &v
	}
	todayAdj := make([]store.TimeAdjustmentEntry, 0)
	for i := len(ev.rule.Adjustments) - 1; i >= 0; i-- {
		if ev.rule.Adjustments[i].Date == ev.todayStr {
			todayAdj = append(todayAdj, ev.rule.Adjustments[i])
		}
	}
	return TimeRuleStatus{
		TimeRule:                   ev.rule,
		UsedTodayMinutes:           roundMinutes(ev.usedTodaySec),
		BaseTodayLimitMinutes:      ev.baseDailyLimit,
		EffectiveTodayLimitMinutes: ev.effectiveDailyLimit,
		RemainingTodayMinutes:      remToday,
		UsedWeekMinutes:            roundMinutes(ev.usedWeekSec),
		RemainingWeekMinutes:       remWeek,
		InAllowedWindow:            ev.sched.InAllowedWindow,
		NextWindowChange:           ev.sched.NextWindowChange,
		IsFrozen:                   ev.isFrozen,
		Status:                     ev.status,
		HistoryDegraded:            ev.historyDegraded,
		HistoryError:               ev.historyError,
		MemberUsageToday:           ev.memberUsageToday,
		TodayAdjustments:           todayAdj,
	}
}

func (ev ruleEval) toMemberStatus() MemberTimeStatus {
	var remToday *float64
	if ev.hasDailyCap {
		v := roundMinutes(ev.dailyRemainingSec)
		remToday = &v
	}
	var remWeek *float64
	if ev.hasWeeklyCap {
		v := roundMinutes(ev.weeklyRemainingSec)
		remWeek = &v
	}
	freezeReason := ""
	if ev.isFrozen {
		freezeReason = ev.rule.FreezeReason
	}
	mode := strings.TrimSpace(ev.rule.EnforcementMode)
	if mode == "" {
		mode = "stop_all"
	}
	return MemberTimeStatus{
		RuleID:                     ev.rule.ID,
		RuleName:                   ev.rule.Name,
		ScopeKind:                  ev.rule.ScopeKind,
		EnforcementMode:            mode,
		DeviceFilterMode:           ev.rule.DeviceFilterMode,
		DeviceCategories:           slices.Clone(ev.rule.DeviceCategories),
		DevicePatterns:             slices.Clone(ev.rule.DevicePatterns),
		UsedTodayMinutes:           roundMinutes(ev.usedTodaySec),
		EffectiveTodayLimitMinutes: ev.effectiveDailyLimit,
		RemainingTodayMinutes:      remToday,
		UsedWeekMinutes:            roundMinutes(ev.usedWeekSec),
		WeeklyLimitMinutes:         ev.effectiveWeeklyLimit,
		RemainingWeekMinutes:       remWeek,
		InAllowedWindow:            ev.sched.InAllowedWindow,
		NextWindowChange:           ev.sched.NextWindowChange,
		IsFrozen:                   ev.isFrozen,
		FreezeReason:               freezeReason,
		Status:                     ev.status,
		HistoryDegraded:            ev.historyDegraded,
		HistoryError:               ev.historyError,
	}
}

// --- Formatting Helpers ---

func formatExactRemaining(sec float64) string {
	if sec <= 0 {
		return "0s"
	}
	totalSec := int(math.Round(sec))
	if totalSec < 1 {
		totalSec = 1
	}
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	if totalSec < 600 {
		m := totalSec / 60
		s := totalSec % 60
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm %ds", m, s)
	}
	totalMin := int(math.Round(sec / 60.0))
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	h := totalMin / 60
	m := totalMin % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func formatDurationHM(minutes int) string {
	if minutes <= 0 {
		return "0m"
	}
	h := minutes / 60
	m := minutes % 60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

func sessionRemainingFileSeconds(sess siloclient.PlaybackSession) float64 {
	if sess.FileDuration <= 0 || sess.PositionSeconds < 0 {
		return 0
	}
	rem := sess.FileDuration - sess.PositionSeconds
	if rem <= 0 {
		return 0
	}
	return rem
}

func sortedPositiveMilestonesAsc(in []int) []int {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(in))
	out := make([]int, 0, len(in))
	for _, m := range in {
		if m > 0 && !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	sort.Ints(out)
	return out
}

// --- Watchdog & Enforcement Engine ---

// WatchdogTickResult reports explicit safety-critical progress and any skipped
// or deadline-exhausted Bins instead of silently dropping work (F22).
type WatchdogTickResult struct {
	SkippedBecauseRunning bool     `json:"skipped_because_running,omitempty"`
	TimedPassesReverted   int      `json:"timed_passes_reverted"`
	DetachedSwept         int      `json:"detached_swept"`
	TimeWarningsSent      int      `json:"time_warnings_sent"`
	TimeSessionsStopped   int      `json:"time_sessions_stopped"`
	DevicesProcessed      int      `json:"devices_processed"`
	MirrorCleanupsDone    int      `json:"mirror_cleanups_done"`
	SkippedBins           []string `json:"skipped_bins,omitempty"`
	DeadlineExceeded      bool     `json:"deadline_exceeded,omitempty"`
}

func appendUniqueBinIDs(dst []string, ids ...string) []string {
	for _, id := range ids {
		if id == "" || slices.Contains(dst, id) {
			continue
		}
		dst = append(dst, id)
	}
	return dst
}

// RunWatchdogTick executes a single resident watchdog cycle, delegating to
// RunWatchdogTickWithResult so safety-critical expiry and enforcement run
// independently of bulk reconciliation and always precede non-critical work.
func (s *Service) RunWatchdogTick(ctx context.Context) {
	_ = s.RunWatchdogTickWithResult(ctx)
}

func (s *Service) RunWatchdogTickWithResult(ctx context.Context) WatchdogTickResult {
	var res WatchdogTickResult
	if !s.Configured() {
		return res
	}
	// F22: Independent guard from reconcileRunning so slow collection/home
	// reconciliation NEVER causes the safety-critical watchdog to skip!
	if !s.watchdogTickRunning.CompareAndSwap(false, true) {
		res.SkippedBecauseRunning = true
		return res
	}
	defer s.watchdogTickRunning.Store(false)

	st, cl, err := s.deps()
	if err != nil {
		return res
	}

	cursor := s.watchdogBinCursor.Add(1) - 1

	canSessions := s.hasSessionsSummaryScope(ctx)
	canSessionsControl := s.hasScope(ctx, siloclient.ScopeAdminSessionsControl)
	canMonitor := s.hasScope(ctx, siloclient.ScopeAdminMonitorRead)
	canCollections := s.hasScope(ctx, siloclient.ScopeAdminUsersCollections)
	canHomeSections := s.hasScope(ctx, siloclient.ScopeAdminUsersSections)
	canRequests := s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate)

	// Fetch ONLY core groups/users/sessions up front with a bounded budget;
	// defer ListRequests to Stage 3 (non-critical) so slow request endpoints
	// cannot delay timed-pass expiry or time-control enforcement.
	snapCtx, snapCancel := splitStageBudget(ctx, 0.25, 5*time.Second)
	snap, snapErr := s.fetchSiloSnapshot(snapCtx, cl, canSessions, false)
	snapCancel()
	s.recordUpstreamHealth(s.now(), snapErr)
	if snapErr != nil {
		snap = nil
	}

	// STAGE 1 (SAFETY-CRITICAL): Timed-pass expiry & detached cleanup tombstones.
	stage1Ctx, stage1Cancel := splitStageBudget(ctx, 0.40, 8*time.Second)
	reverted, s1Skipped, s1Deadline := s.sweepExpiredTimedPassesWithBudget(stage1Ctx, st, cl, snap)
	res.TimedPassesReverted = reverted
	res.SkippedBins = appendUniqueBinIDs(res.SkippedBins, s1Skipped...)
	if s1Deadline {
		res.DeadlineExceeded = true
	}
	if stage1Ctx.Err() == nil && (len(st.ListPendingGuests()) > 0 || len(st.ListDetachedLifecycles()) > 0) {
		s.reconcilePendingGuestsWithSnapshot(stage1Ctx, st, cl, snap)
		var ls []siloclient.PlaybackSession
		if snap != nil && snap.sessionsOK {
			ls = snap.sessions
		}
		detRes := s.sweepDetachedLifecyclesWithSnapshot(stage1Ctx, st, cl, ls)
		res.DetachedSwept = detRes.SweptExpired
	}
	stage1Cancel()

	// STAGE 2 (SAFETY-CRITICAL): Time-Control Enforcement with fair round-robin
	// scheduling and per-Bin budgets (skipped cleanly when sessions control or
	// session visibility scopes are intentionally withheld).
	if canSessions && canSessionsControl {
		stage2Ctx, stage2Cancel := splitStageBudget(ctx, 0.50, 8*time.Second)
		enforceRes, s2Skipped, s2Deadline, s2Err := s.enforceTimeControlsWithOptions(stage2Ctx, st, cl, snap, cursor)
		stage2Cancel()
		if s2Err != nil {
			s.recordWatchdogTickHealth(s.now(), s2Err)
		} else if s2Deadline {
			s.recordWatchdogTickHealth(s.now(), errors.New("watchdog enforcement stage exceeded deadline"))
		} else {
			s.recordWatchdogTickHealth(s.now(), nil)
		}
		res.TimeWarningsSent = enforceRes.WarningsSent
		res.TimeSessionsStopped = enforceRes.SessionsStopped
		res.SkippedBins = appendUniqueBinIDs(res.SkippedBins, s2Skipped...)
		if s2Deadline {
			res.DeadlineExceeded = true
		}
		if enforceRes.SessionsStopped > 0 {
			s.invalidateReadCache()
		}
	} else if hasEnabledTimeControls(st, s.now()) {
		s.recordWatchdogTickHealth(s.now(), errors.New("Gate Hours enforcement is suspended: grant admin:sessions:control and either admin:sessions:summary:read or admin:monitor:read"))
	} else {
		s.recordWatchdogTickHealth(s.now(), nil)
	}

	// STAGE 3 (NON-CRITICAL): Only run while overall tick context still has budget.
	if ctx.Err() != nil {
		res.DeadlineExceeded = true
		for _, b := range st.ListBins() {
			res.SkippedBins = appendUniqueBinIDs(res.SkippedBins, b.ID)
		}
		log.Printf("silo-bins: WARNING: watchdog tick deadline exceeded before non-critical stage (skipped_bins=%v)", res.SkippedBins)
		return res
	}

	if canMonitor {
		devProcessed, devSkipped, devDeadline := s.observeBinDevicesAndBankRolloversWithSnapshot(ctx, st, cl, snap, cursor)
		res.DevicesProcessed = devProcessed
		res.SkippedBins = appendUniqueBinIDs(res.SkippedBins, devSkipped...)
		if devDeadline {
			res.DeadlineExceeded = true
		}
	}

	if ctx.Err() == nil && canCollections {
		res.MirrorCleanupsDone = s.sweepPendingMirrorCleanupsWithSnapshot(ctx, st, cl)
	}
	if ctx.Err() == nil && canHomeSections {
		s.syncScheduledHomeLayoutsWithSnapshot(ctx, st, cl, snap)
	}

	// Lazily load media requests ONLY for Stage 3 automation & webhook checks.
	if ctx.Err() == nil && canRequests {
		bins := st.ListBins()
		needRequests := false
		for _, p := range bins {
			if binHasEnabledWebhookEvent(p, WebhookEventNewRequest) {
				needRequests = true
				break
			}
			if p.AllowRequestModeration {
				for _, rr := range p.RequestAutoRules {
					if rr.Enabled {
						needRequests = true
						break
					}
				}
			}
			if needRequests {
				break
			}
		}
		if needRequests {
			if reqs, rErr := cl.ListRequests(ctx); rErr == nil {
				if snap != nil {
					snap.requests = reqs
					snap.requestsOK = true
				}
			}
		}
	}

	var moderatedIDs map[string]bool
	if ctx.Err() == nil && canRequests {
		_, _, moderatedIDs = s.evaluateAllBinRequestAutoRulesWithSnapshot(ctx, st, cl, snap)
	}
	if ctx.Err() == nil && canSessions {
		s.recordPoolContentionAndAlertsWithSnapshot(ctx, st, cl, snap)
	}
	if ctx.Err() == nil {
		s.checkNewRequestsAndWeeklyDigestsWithSnapshot(ctx, st, cl, snap, moderatedIDs)
	}

	if ctx.Err() != nil {
		res.DeadlineExceeded = true
	}
	if res.DeadlineExceeded || len(res.SkippedBins) > 0 {
		log.Printf("silo-bins: WARNING: watchdog tick completed with deadline_exceeded=%v skipped_bins=%v", res.DeadlineExceeded, res.SkippedBins)
	}
	return res
}

func (s *Service) observeBinDevicesAndBankRolloversWithSnapshot(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
	cursor uint64,
) (processed int, skipped []string, deadlineHit bool) {
	bins := rotateBins(st.ListBins(), cursor)
	if len(bins) == 0 {
		return 0, nil, false
	}
	var groups []siloclient.AccessGroup
	var users []siloclient.AdminUser
	var sessions []siloclient.PlaybackSession
	var sessionsOK bool
	if snap != nil {
		groups = snap.groups
		users = snap.users
		sessions = snap.sessions
		sessionsOK = snap.sessionsOK
	} else {
		var err error
		groups, err = cl.ListAccessGroups(ctx)
		if err != nil {
			return 0, nil, ctx.Err() != nil
		}
		users, err = cl.ListUsers(ctx)
		if err != nil {
			return 0, nil, ctx.Err() != nil
		}
		if sess, _, sErr := s.listSessionsByScope(ctx, cl); sErr == nil {
			sessions = sess
			sessionsOK = true
		}
	}

	// F23: Shared per-tick 30d history cache across all Bins in this tick.
	tickHistCache := newReconcileCache()
	for i, staleBin := range bins {
		if ctx.Err() != nil {
			deadlineHit = true
			for _, rem := range bins[i:] {
				skipped = appendUniqueBinIDs(skipped, rem.ID)
			}
			break
		}
		binCtx, cancel := perBinSubContext(ctx, len(bins)-i, 200*time.Millisecond, 4*time.Second)
		unlock, acquired := s.lockBinContext(binCtx, staleBin.ID)
		if !acquired {
			cancel()
			skipped = appendUniqueBinIDs(skipped, staleBin.ID)
			if ctx.Err() != nil {
				deadlineHit = true
			}
			continue
		}
		// F21: Reload fresh Bin state AFTER acquiring the Bin lock!
		freshBin, bErr := st.GetBin(staleBin.ID)
		if bErr != nil {
			unlock()
			cancel()
			continue
		}
		scope, err := buildBinScopeFromSnapshot(freshBin, groups, users)
		if err != nil {
			unlock()
			cancel()
			continue
		}
		if sessionsOK {
			s.observeBinDevicesWithCacheLocked(binCtx, st, cl, scope, sessions, tickHistCache, nil)
		}
		s.processScreenTimeBankRolloversLocked(binCtx, st, cl, scope, sessions, sessionsOK)
		processed++
		unlock()
		cancel()
	}
	return processed, skipped, deadlineHit
}

// StartWatchdog launches the continuous Bins watchdog loop until ctx cancels.
func (s *Service) StartWatchdog(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultWatchdogInterval
	}
	s.tcMu.Lock()
	if s.watchdogRunning {
		s.tcMu.Unlock()
		return
	}
	s.watchdogRunning = true
	s.watchdogIntervalSec = int(interval.Seconds())
	s.tcMu.Unlock()

	go func() {
		defer func() {
			s.tcMu.Lock()
			s.watchdogRunning = false
			s.tcMu.Unlock()
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		tickCount := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.Configured() {
					continue
				}
				tickCount++
				runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				s.RunWatchdogTick(runCtx)
				cancel()
				if tickCount%10 == 0 && ctx.Err() == nil {
					lcCtx, lcCancel := context.WithTimeout(ctx, 25*time.Second)
					_, _ = s.SweepAllLifecycles(lcCtx)
					lcCancel()
				}
			}
		}
	}()
}

// EnforceTimeControls evaluates all enabled Time Rules across all Bins and
// sends on-screen warnings or terminates sessions when limits/schedules expire.
func (s *Service) EnforceTimeControls(ctx context.Context) (EnforcementResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return EnforcementResult{}, err
	}
	return s.enforceTimeControlsWithSnapshot(ctx, st, cl, nil)
}

func (s *Service) enforceTimeControlsWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) (EnforcementResult, error) {
	res, _, _, err := s.enforceTimeControlsWithOptions(ctx, st, cl, snap, 0)
	return res, err
}

func (s *Service) enforceTimeControlsWithOptions(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
	cursor uint64,
) (total EnforcementResult, skipped []string, deadlineHit bool, retErr error) {
	if !s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) || !s.hasSessionsSummaryScope(ctx) {
		return EnforcementResult{}, nil, false, nil
	}
	now := s.now()
	var sessions []siloclient.PlaybackSession
	if snap != nil && snap.sessionsOK {
		sessions = snap.sessions
	} else {
		var err error
		sessions, _, err = s.listSessionsByScope(ctx, cl)
		if err != nil {
			return EnforcementResult{}, nil, ctx.Err() != nil, err
		}
	}
	liveSec := s.observeLiveSessions(sessions, now)
	loader := s.newHistoryLoader(ctx, cl)

	bins := rotateBins(st.ListBins(), cursor)
	var groups []siloclient.AccessGroup
	var users []siloclient.AdminUser
	if snap != nil {
		groups = snap.groups
		users = snap.users
	}

	enforceOne := func(binCtx context.Context, binID string, unlock func()) error {
		defer unlock()
		// F21: Reload fresh Bin AND fresh TimeRules AFTER acquiring the Bin lock!
		freshBin, bErr := st.GetBin(binID)
		if bErr != nil || !freshBin.AllowStopStreams {
			return nil
		}
		// Sweep expired FinishCurrentItemExceptions (HH-03) and MovieNightEvents (HH-09).
		s.sweepExpiredBoundedExceptionsLocked(st, freshBin.ID, now)
		if reloaded, rErr := st.GetBin(freshBin.ID); rErr == nil {
			freshBin = reloaded
		}
		// Prune expired person freezes / >7d person bonuses opportunistically only if changed.
		if len(freshBin.PersonFreezes) > 0 || len(freshBin.PersonBonuses) > 0 {
			probe := freshBin
			if store.PruneBinPersonOverrides(&probe, now) {
				if upd, uErr := st.UpdateBin(freshBin.ID, func(b *store.Bin) error {
					if !store.PruneBinPersonOverrides(b, now) {
						return store.ErrNoChange
					}
					return nil
				}); uErr == nil {
					freshBin = upd
				}
			}
		}
		rules := st.ListTimeRules(freshBin.ID)
		hasEnabled := false
		for _, r := range rules {
			if r.Enabled {
				hasEnabled = true
				break
			}
		}
		if !hasEnabled && !hasAnyActivePersonFreeze(freshBin, now) {
			return nil
		}
		if groups == nil || users == nil {
			var err error
			if groups, err = cl.ListAccessGroups(binCtx); err != nil {
				return err
			}
			if users, err = cl.ListUsers(binCtx); err != nil {
				return err
			}
		}
		scope, err := buildBinScopeFromSnapshot(freshBin, groups, users)
		if err != nil {
			return nil
		}
		binRes := s.enforceBinWithData(binCtx, st, cl, scope, rules, sessions, liveSec, loader, now)
		total.CheckedSessions += binRes.CheckedSessions
		total.WarningsSent += binRes.WarningsSent
		total.SessionsStopped += binRes.SessionsStopped
		return nil
	}

	// Two-pass fair scheduling (F22):
	// Pass 1 processes every immediately uncontended Bin via TryLock so a busy
	// Bin NEVER delays quota enforcement on other Bins.
	// Pass 2 waits with a bounded per-Bin context for any deferred Bins.
	deferred := make([]store.Bin, 0)
	for i, bin := range bins {
		if ctx.Err() != nil {
			deadlineHit = true
			for _, rem := range bins[i:] {
				skipped = appendUniqueBinIDs(skipped, rem.ID)
			}
			break
		}
		s.invokeBeforeBackgroundBinLockHook("time_controls", bin.ID)
		unlock, ok := s.tryLockBin(bin.ID)
		if !ok {
			deferred = append(deferred, bin)
			continue
		}
		binCtx, cancel := perBinSubContext(ctx, len(bins)-i, 200*time.Millisecond, 4*time.Second)
		err := enforceOne(binCtx, bin.ID, unlock)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				deadlineHit = true
				skipped = appendUniqueBinIDs(skipped, bin.ID)
			} else {
				retErr = err
				break
			}
		}
	}

	for i, bin := range deferred {
		if ctx.Err() != nil {
			deadlineHit = true
			for _, rem := range deferred[i:] {
				skipped = appendUniqueBinIDs(skipped, rem.ID)
			}
			break
		}
		binCtx, cancel := perBinSubContext(ctx, len(deferred)-i, 200*time.Millisecond, 3*time.Second)
		unlock, ok := s.lockBinContext(binCtx, bin.ID)
		if !ok {
			cancel()
			skipped = appendUniqueBinIDs(skipped, bin.ID)
			if ctx.Err() != nil {
				deadlineHit = true
			}
			continue
		}
		err := enforceOne(binCtx, bin.ID, unlock)
		cancel()
		if err != nil && ctx.Err() != nil {
			deadlineHit = true
			skipped = appendUniqueBinIDs(skipped, bin.ID)
		}
	}

	s.recordWatchdogStats(now, total.WarningsSent, total.SessionsStopped)
	return total, skipped, deadlineHit, retErr
}

func (s *Service) enforceBinScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope) (EnforcementResult, error) {
	if !s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) || !s.hasSessionsSummaryScope(ctx) {
		return EnforcementResult{}, nil
	}
	now := s.now()
	sessions, _, err := s.listSessionsByScope(ctx, cl)
	if err != nil {
		return EnforcementResult{}, err
	}
	liveSec := s.observeLiveSessions(sessions, now)
	loader := s.newHistoryLoader(ctx, cl)
	rules := st.ListTimeRules(scope.bin.ID)
	res := s.enforceBinWithData(ctx, st, cl, scope, rules, sessions, liveSec, loader, now)
	s.recordWatchdogStats(now, res.WarningsSent, res.SessionsStopped)
	return res, nil
}

func (s *Service) enforceBinWithData(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	rules []store.TimeRule,
	sessions []siloclient.PlaybackSession,
	liveSec map[string]float64,
	loader *historyLoader,
	now time.Time,
) EnforcementResult {
	var res EnforcementResult
	if !scope.bin.AllowStopStreams {
		return res
	}

	evals := make([]ruleEval, 0, len(rules))
	anyHistoryDegraded := false
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		ev := s.evaluateRuleWithOptions(ctx, r, scope, sessions, liveSec, loader, now, false)
		if ev.historyDegraded {
			anyHistoryDegraded = true
		}
		evals = append(evals, ev)
	}
	s.recordHistoryDegradedHealth(anyHistoryDegraded)
	hasPersonFreeze := hasAnyActivePersonFreeze(scope.bin, now)
	if len(evals) == 0 && !hasPersonFreeze {
		return res
	}

	for _, sess := range sessions {
		if sess.SessionID == "" {
			continue
		}
		member, ok := scope.memberByID[sess.NumericUserID()]
		if !ok {
			continue
		}

		// Priority 0: Profile/Person-scoped pause (HH-01) — stops ONLY this
		// exact profile/user without affecting siblings or other household members.
		terms := s.currentTerms()
		if pf, frozen := activePersonFreeze(scope.bin, sess.NumericUserID(), sess.ProfileID, now); frozen {
			res.CheckedSessions++
			freezeText := strings.TrimSpace(pf.Reason)
			if freezeText == "" {
				freezeText = "Playback temporarily paused."
			}
			reason := fmt.Sprintf("Playback paused by %s: %s", terms.ManagerRole, freezeText)
			if err := cl.TerminateSession(ctx, sess.SessionID, reason, 0); err == nil {
				res.SessionsStopped++
				targetLabel := member.Username
				if strings.TrimSpace(sess.ProfileName) != "" {
					targetLabel = fmt.Sprintf("%s (%s)", sess.ProfileName, member.Username)
				}
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now.UTC(),
					BinID:         scope.bin.ID,
					ActorUsername: "time-controls",
					Action:        "time_control.person_freeze_stop",
					Target:        targetLabel,
					Detail:        fmt.Sprintf("Person pause stopped %q (%s)", sess.DisplayTitle(), reason),
				})
			}
			continue
		}

		matching := make([]ruleEval, 0, len(evals))
		for _, ev := range evals {
			if !ruleMatchesTarget(ev.rule, scope, sess.NumericUserID(), sess.ProfileID) {
				continue
			}
			if ev.rule.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
				continue
			}
			if !timeRuleMatchesDevice(scope.bin, ev.rule, sess.NumericUserID(), sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
				continue
			}
			withExc := applyRoutineExceptionsToRuleEval(ev, scope.bin, sess.NumericUserID(), sess.ProfileID, now)
			matching = append(matching, applyPersonBonusToRuleEval(withExc, scope.bin, sess.NumericUserID(), sess.ProfileID))
		}
		if len(matching) == 0 {
			continue
		}
		res.CheckedSessions++

		// Priority 1: Frozen rule — immediately terminate even if paused.
		stopped := false
		for _, ev := range matching {
			if !ev.isFrozen {
				continue
			}
			var reason string
			if ev.rule.EnforcementMode == "transcode_only" {
				reason = fmt.Sprintf("Transcoding paused by %s", terms.ManagerRole)
				if freezeText := strings.TrimSpace(ev.rule.FreezeReason); freezeText != "" {
					reason = fmt.Sprintf("Transcoding paused by %s: %s", terms.ManagerRole, freezeText)
				}
			} else {
				freezeText := strings.TrimSpace(ev.rule.FreezeReason)
				if freezeText == "" {
					freezeText = "Playback temporarily paused."
				}
				reason = fmt.Sprintf("Playback paused by %s: %s", terms.ManagerRole, freezeText)
			}
			if err := cl.TerminateSession(ctx, sess.SessionID, reason, 0); err == nil {
				res.SessionsStopped++
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now.UTC(),
					BinID:         scope.bin.ID,
					ActorUsername: "time-controls",
					Action:        "time_control.freeze_stop",
					Target:        member.Username,
					Detail:        fmt.Sprintf("Rule %q stopped %q (%s)", ev.rule.Name, sess.DisplayTitle(), reason),
				})
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeStop, sess.SessionID+":"+ev.rule.ID+":freeze", 5*time.Minute, webhookMessage{
					Title:       fmt.Sprintf("Time Controls Stopped Playback: %s", member.Username),
					Description: fmt.Sprintf("Rule %q stopped %s watching %q (%s).", ev.rule.Name, member.Username, sess.DisplayTitle(), reason),
					Color:       0xef4444,
					Fields: []webhookField{
						{Name: "Member", Value: member.Username, Inline: true},
						{Name: "Rule", Value: ev.rule.Name, Inline: true},
						{Name: "Trigger", Value: "Freeze", Inline: true},
						{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
						{Name: "Reason", Value: reason, Inline: false},
					},
					Timestamp: now.UTC(),
				})
				stopped = true
			}
			break
		}
		if stopped {
			continue
		}

		// HH-03 / HH-09: Honor active, unconsumed FinishCurrentItemException or
		// active MovieNightEvent for THIS exact live session/item AFTER explicit
		// freezes (Priority 0 & 1 always override exceptions!).
		if hasActiveFinishExceptionForSession(scope.bin, sess, now) || hasActiveMovieNightForSession(scope.bin, sess, now) {
			continue
		}

		remFileSec := sessionRemainingFileSeconds(sess)
		remFileMin := remFileSec / 60.0

		// Priority 2: Outside allowed schedule window.
		inGrace := false
		for _, ev := range matching {
			if ev.sched.InAllowedWindow {
				continue
			}
			graceApplies := ev.rule.FinishEpisodeGraceMin > 0 &&
				!sess.IsPaused &&
				remFileMin > 0 &&
				remFileMin <= float64(ev.rule.FinishEpisodeGraceMin)
			if graceApplies {
				inGrace = true
				gKey := warningKey(sess.SessionID, ev.rule.ID, "schedule_grace", 0)
				if !s.hasWarning(gKey) {
					msg := "Viewing window closed — letting this title finish."
					if ev.rule.EnforcementMode == "transcode_only" {
						msg = "Peak hours active (Direct Play only) — letting this transcoding title finish."
					}
					if err := cl.MessageSessionTitled(ctx, sess.SessionID, terms.ManagerRole, msg, 0); err == nil {
						s.markWarning(gKey)
						res.WarningsSent++
						s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeWarning, gKey, time.Minute, webhookMessage{
							Title:       fmt.Sprintf("Time Controls Grace Warning: %s", member.Username),
							Description: fmt.Sprintf("Rule %q sent a finish-episode grace warning to %s watching %q.", ev.rule.Name, member.Username, sess.DisplayTitle()),
							Color:       0xf59e0b,
							Fields: []webhookField{
								{Name: "Member", Value: member.Username, Inline: true},
								{Name: "Rule", Value: ev.rule.Name, Inline: true},
								{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
								{Name: "Message", Value: msg, Inline: false},
							},
							Timestamp: now.UTC(),
						})
					}
				}
				continue
			}
			reason := fmt.Sprintf("Viewing hours ended (%s).", ev.sched.NextWindowChange)
			if ev.rule.EnforcementMode == "transcode_only" {
				reason = "Peak hours active (Direct Play only) — transcoding paused. Lower quality or switch to a Direct Play device to keep watching."
			}
			if err := cl.TerminateSession(ctx, sess.SessionID, reason, 0); err == nil {
				res.SessionsStopped++
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now.UTC(),
					BinID:         scope.bin.ID,
					ActorUsername: "time-controls",
					Action:        "time_control.schedule_stop",
					Target:        member.Username,
					Detail:        fmt.Sprintf("Rule %q stopped %q (%s)", ev.rule.Name, sess.DisplayTitle(), reason),
				})
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeStop, sess.SessionID+":"+ev.rule.ID+":schedule", 5*time.Minute, webhookMessage{
					Title:       fmt.Sprintf("Time Controls Stopped Playback: %s", member.Username),
					Description: fmt.Sprintf("Rule %q stopped %s watching %q (%s).", ev.rule.Name, member.Username, sess.DisplayTitle(), reason),
					Color:       0xef4444,
					Fields: []webhookField{
						{Name: "Member", Value: member.Username, Inline: true},
						{Name: "Rule", Value: ev.rule.Name, Inline: true},
						{Name: "Trigger", Value: "Schedule", Inline: true},
						{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
						{Name: "Reason", Value: reason, Inline: false},
					},
					Timestamp: now.UTC(),
				})
				stopped = true
			}
			break
		}
		if stopped {
			continue
		}

		// Priority 3: Daily or weekly watch-time quota reached.
		for _, ev := range matching {
			if !ev.dailyExceeded && !ev.weeklyExceeded {
				continue
			}
			graceApplies := ev.rule.FinishEpisodeGraceMin > 0 &&
				!sess.IsPaused &&
				remFileMin > 0 &&
				remFileMin <= float64(ev.rule.FinishEpisodeGraceMin)
			if graceApplies {
				inGrace = true
				gKey := warningKey(sess.SessionID, ev.rule.ID, "quota_grace", 0)
				if !s.hasWarning(gKey) {
					msg := "Watch limit reached — letting this title finish."
					if ev.rule.EnforcementMode == "transcode_only" {
						msg = "Transcode watch limit reached — letting this title finish (Direct Play is still allowed)."
					}
					if err := cl.MessageSessionTitled(ctx, sess.SessionID, terms.ManagerRole, msg, 0); err == nil {
						s.markWarning(gKey)
						res.WarningsSent++
						s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeWarning, gKey, time.Minute, webhookMessage{
							Title:       fmt.Sprintf("Time Controls Grace Warning: %s", member.Username),
							Description: fmt.Sprintf("Rule %q sent a finish-episode grace warning to %s watching %q.", ev.rule.Name, member.Username, sess.DisplayTitle()),
							Color:       0xf59e0b,
							Fields: []webhookField{
								{Name: "Member", Value: member.Username, Inline: true},
								{Name: "Rule", Value: ev.rule.Name, Inline: true},
								{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
								{Name: "Message", Value: msg, Inline: false},
							},
							Timestamp: now.UTC(),
						})
					}
				}
				continue
			}
			var reason string
			if ev.historyDegraded && scope.bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed {
				reason = "Playback history is temporarily unavailable — quota enforcement is set to fail closed."
			} else if ev.rule.EnforcementMode == "transcode_only" {
				reason = "Transcode watch limit reached — Direct Play is still allowed."
			} else if ev.dailyExceeded {
				reason = fmt.Sprintf("Daily watch limit reached (%s) — resets at midnight.", formatDurationHM(ev.effectiveDailyLimit))
			} else {
				reason = "Weekly watch limit reached."
			}
			if err := cl.TerminateSession(ctx, sess.SessionID, reason, 0); err == nil {
				res.SessionsStopped++
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now.UTC(),
					BinID:         scope.bin.ID,
					ActorUsername: "time-controls",
					Action:        "time_control.quota_stop",
					Target:        member.Username,
					Detail:        fmt.Sprintf("Rule %q stopped %q (%s)", ev.rule.Name, sess.DisplayTitle(), reason),
				})
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeStop, sess.SessionID+":"+ev.rule.ID+":quota", 5*time.Minute, webhookMessage{
					Title:       fmt.Sprintf("Time Controls Stopped Playback: %s", member.Username),
					Description: fmt.Sprintf("Rule %q stopped %s watching %q (%s).", ev.rule.Name, member.Username, sess.DisplayTitle(), reason),
					Color:       0xef4444,
					Fields: []webhookField{
						{Name: "Member", Value: member.Username, Inline: true},
						{Name: "Rule", Value: ev.rule.Name, Inline: true},
						{Name: "Trigger", Value: "Quota", Inline: true},
						{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
						{Name: "Reason", Value: reason, Inline: false},
					},
					Timestamp: now.UTC(),
				})
				stopped = true
			}
			break
		}
		if stopped || sess.IsPaused || inGrace {
			continue
		}

		// Priority 4: Upcoming cutoff heads-up (first active sight) & milestone countdown warnings.
		// Never nag paused sessions!
		for _, ev := range matching {
			if sent, warnMsg := s.evaluateSessionWarnings(ctx, cl, sess, ev, remFileSec); sent {
				res.WarningsSent++
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimeWarning, sess.SessionID+":"+ev.rule.ID+":"+warnMsg, time.Minute, webhookMessage{
					Title:       fmt.Sprintf("Time Controls Warning: %s", member.Username),
					Description: fmt.Sprintf("Rule %q sent a countdown warning to %s watching %q.", ev.rule.Name, member.Username, sess.DisplayTitle()),
					Color:       0xf59e0b,
					Fields: []webhookField{
						{Name: "Member", Value: member.Username, Inline: true},
						{Name: "Rule", Value: ev.rule.Name, Inline: true},
						{Name: "Title", Value: sess.DisplayTitle(), Inline: true},
						{Name: "Message", Value: warnMsg, Inline: false},
					},
					Timestamp: now.UTC(),
				})
			}
		}
	}

	return res
}

func (s *Service) hasWarning(key string) bool {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	return s.sentWarnings[key]
}

func (s *Service) markWarning(key string) {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.initTimeControlStateLocked()
	s.sentWarnings[key] = true
}

func (s *Service) isGreeted(key string) bool {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	return s.greetedSessions[key]
}

func (s *Service) markGreeted(key string) {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.initTimeControlStateLocked()
	s.greetedSessions[key] = true
}

func (s *Service) markMilestonesFrom(sessionID, ruleID, reasonKind string, milestones []int, startIdx int) {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()
	s.initTimeControlStateLocked()
	for i := startIdx; i < len(milestones); i++ {
		s.sentWarnings[warningKey(sessionID, ruleID, reasonKind, milestones[i])] = true
	}
}

func (s *Service) evaluateSessionWarnings(
	ctx context.Context,
	cl *siloclient.Client,
	sess siloclient.PlaybackSession,
	ev ruleEval,
	remFileSec float64,
) (bool, string) {
	milestones := sortedPositiveMilestonesAsc(ev.rule.WarnMilestonesMinutes)
	if len(milestones) == 0 {
		// Silent mode (explicitly empty WarnMilestonesMinutes).
		return false, ""
	}

	tightestRemSec, reasonKind := ev.tightestCutoffSeconds()
	gKey := greetKey(sess.SessionID, ev.rule.ID)
	if tightestRemSec <= 0 || reasonKind == "" {
		s.markGreeted(gKey)
		return false, ""
	}
	tightestRemMin := tightestRemSec / 60.0

	transcodeOnly := ev.rule.EnforcementMode == "transcode_only"

	// Branch A: First time observing this active (non-paused) session for this rule.
	if !s.isGreeted(gKey) {
		maxThresholdMin := float64(milestones[len(milestones)-1])
		lateStart := tightestRemMin <= maxThresholdMin
		titleLonger := remFileSec > 0 && remFileSec > tightestRemSec

		if lateStart || titleLonger {
			msg := formatStartHeadsUpMessage(tightestRemSec, reasonKind, ev.sched.ClosesAtLabel, remFileSec, titleLonger, transcodeOnly)
			if err := cl.MessageSessionTitled(ctx, sess.SessionID, s.currentTerms().ManagerRole, msg, 0); err != nil {
				return false, ""
			}
			s.markGreeted(gKey)
			// Suppress all milestones >= remaining so looser thresholds don't fire on the next tick,
			// while keeping strictly smaller milestones active as time counts down.
			for i, m := range milestones {
				if float64(m) >= tightestRemMin {
					s.markMilestonesFrom(sess.SessionID, ev.rule.ID, reasonKind, milestones, i)
					break
				}
			}
			return true, msg
		}

		// Plenty of budget and title fits cleanly; mark greeted and wait for normal milestones.
		s.markGreeted(gKey)
		return false, ""
	}

	// Branch B: Subsequent ticks — pick the single tightest crossed milestone.
	tightestIdx := -1
	for i, m := range milestones {
		if tightestRemMin <= float64(m) {
			tightestIdx = i
			break
		}
	}
	if tightestIdx == -1 {
		return false, ""
	}

	m := milestones[tightestIdx]
	key := warningKey(sess.SessionID, ev.rule.ID, reasonKind, m)
	if s.hasWarning(key) {
		return false, ""
	}

	msg := formatMilestoneWarningMessage(tightestRemSec, reasonKind, ev.sched.ClosesAtLabel, transcodeOnly)
	if err := cl.MessageSessionTitled(ctx, sess.SessionID, s.currentTerms().ManagerRole, msg, 0); err != nil {
		return false, ""
	}
	s.markMilestonesFrom(sess.SessionID, ev.rule.ID, reasonKind, milestones, tightestIdx)
	return true, msg
}

func formatStartHeadsUpMessage(remSec float64, reasonKind, closesAtLabel string, mediaRemSec float64, titleLonger, transcodeOnly bool) string {
	remLabel := formatExactRemaining(remSec)
	var base string
	switch reasonKind {
	case "daily":
		base = fmt.Sprintf("Heads up: you have %s left on your daily limit today", remLabel)
	case "weekly":
		base = fmt.Sprintf("Heads up: you have %s left on your weekly limit", remLabel)
	case "schedule":
		if closesAtLabel != "" {
			base = fmt.Sprintf("Heads up: viewing hours end in %s (at %s)", remLabel, closesAtLabel)
		} else {
			base = fmt.Sprintf("Heads up: viewing hours end in %s", remLabel)
		}
	default:
		base = fmt.Sprintf("Heads up: you have %s of viewing time left", remLabel)
	}
	suffix := ""
	if transcodeOnly {
		suffix = " (Direct Play only — transcoding will pause)"
	}
	if titleLonger && mediaRemSec > 0 {
		return fmt.Sprintf("%s (%s left in this title)%s.", base, formatExactRemaining(mediaRemSec), suffix)
	}
	return base + suffix + "."
}

func formatMilestoneWarningMessage(remSec float64, reasonKind, closesAtLabel string, transcodeOnly bool) string {
	remLabel := formatExactRemaining(remSec)
	suffix := ""
	if transcodeOnly {
		suffix = " (Direct Play only — transcoding will pause)"
	}
	switch reasonKind {
	case "schedule":
		if closesAtLabel != "" {
			return fmt.Sprintf("%s left before viewing hours close (%s)%s.", remLabel, closesAtLabel, suffix)
		}
		return fmt.Sprintf("%s left before viewing hours close%s.", remLabel, suffix)
	case "daily":
		return fmt.Sprintf("%s left in your daily watch limit%s.", remLabel, suffix)
	case "weekly":
		return fmt.Sprintf("%s left in your weekly watch limit%s.", remLabel, suffix)
	default:
		return fmt.Sprintf("%s of viewing time left%s.", remLabel, suffix)
	}
}

// --- Validation & Target Resolution ---

func validateAndNormalizeTimeRuleInput(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	in TimeRuleInput,
) (store.TimeRule, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.TimeRule{}, errBadRequest("Rule name is required.")
	}

	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return store.TimeRule{}, errBadRequest(fmt.Sprintf("Invalid timezone %q.", tz))
	}

	enforcementMode := strings.TrimSpace(in.EnforcementMode)
	if enforcementMode == "" {
		enforcementMode = "stop_all"
	}
	if enforcementMode != "stop_all" && enforcementMode != "transcode_only" {
		return store.TimeRule{}, errBadRequest("enforcement_mode must be stop_all or transcode_only.")
	}

	deviceFilterMode := strings.ToLower(strings.TrimSpace(in.DeviceFilterMode))
	if deviceFilterMode == "" {
		deviceFilterMode = store.DeviceFilterAny
	}
	if deviceFilterMode != store.DeviceFilterAny && deviceFilterMode != store.DeviceFilterInclude && deviceFilterMode != store.DeviceFilterExclude {
		return store.TimeRule{}, errBadRequest("device_filter_mode must be any, include, or exclude.")
	}

	seenCats := make(map[string]bool, len(in.DeviceCategories))
	deviceCategories := make([]string, 0, len(in.DeviceCategories))
	for _, rawCat := range in.DeviceCategories {
		cat := strings.ToLower(strings.TrimSpace(rawCat))
		if cat == "" {
			continue
		}
		switch cat {
		case store.DeviceCategoryMobileTablet, store.DeviceCategoryTV, store.DeviceCategoryWeb, store.DeviceCategoryDesktop:
		default:
			return store.TimeRule{}, errBadRequest(fmt.Sprintf("Invalid device category %q.", rawCat))
		}
		if !seenCats[cat] {
			seenCats[cat] = true
			deviceCategories = append(deviceCategories, cat)
		}
	}

	seenPats := make(map[string]bool, len(in.DevicePatterns))
	devicePatterns := make([]string, 0, len(in.DevicePatterns))
	for _, rawPat := range in.DevicePatterns {
		pat := strings.TrimSpace(rawPat)
		if pat == "" {
			continue
		}
		if len([]rune(pat)) > 60 {
			return store.TimeRule{}, errBadRequest("Device patterns must be 60 characters or fewer.")
		}
		low := strings.ToLower(pat)
		if !seenPats[low] {
			seenPats[low] = true
			devicePatterns = append(devicePatterns, pat)
		}
	}
	if len(devicePatterns) > 20 {
		return store.TimeRule{}, errBadRequest("A rule can have at most 20 device patterns.")
	}
	if (deviceFilterMode == store.DeviceFilterInclude || deviceFilterMode == store.DeviceFilterExclude) &&
		len(deviceCategories) == 0 && len(devicePatterns) == 0 {
		return store.TimeRule{}, errBadRequest("Select at least one device type or add a device pattern when filtering by device.")
	}
	if deviceFilterMode == store.DeviceFilterAny {
		deviceCategories = nil
		devicePatterns = nil
	}

	if in.DailyLimitMinutes < 0 || in.DailyLimitMinutes > 1440 {
		return store.TimeRule{}, errBadRequest("Daily limit must be between 0 and 1440 minutes.")
	}
	if in.WeekendLimitMinutes < 0 || in.WeekendLimitMinutes > 1440 {
		return store.TimeRule{}, errBadRequest("Weekend limit must be between 0 and 1440 minutes.")
	}
	if in.WeeklyLimitMinutes < 0 || in.WeeklyLimitMinutes > 10080 {
		return store.TimeRule{}, errBadRequest("Weekly limit must be between 0 and 10080 minutes.")
	}
	if in.FinishEpisodeGraceMin < 0 || in.FinishEpisodeGraceMin > 180 {
		return store.TimeRule{}, errBadRequest("Finish-title grace period must be between 0 and 180 minutes.")
	}

	windows := make([]store.ScheduleWindow, 0, len(in.AllowedWindows))
	for i, w := range in.AllowedWindows {
		if _, _, _, err := parseHHMM(w.StartTime); err != nil {
			return store.TimeRule{}, errBadRequest(fmt.Sprintf("Schedule window %d: %v", i+1, err))
		}
		if _, _, _, err := parseHHMM(w.EndTime); err != nil {
			return store.TimeRule{}, errBadRequest(fmt.Sprintf("Schedule window %d: %v", i+1, err))
		}
		seenDays := make(map[int]bool, len(w.Days))
		days := make([]int, 0, len(w.Days))
		for _, d := range w.Days {
			if d < 0 || d > 6 {
				return store.TimeRule{}, errBadRequest(fmt.Sprintf("Schedule window %d: day must be 0..6.", i+1))
			}
			if !seenDays[d] {
				seenDays[d] = true
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return store.TimeRule{}, errBadRequest(fmt.Sprintf("Schedule window %d must select at least one day.", i+1))
		}
		sort.Ints(days)
		windows = append(windows, store.ScheduleWindow{
			Days:      days,
			StartTime: strings.TrimSpace(w.StartTime),
			EndTime:   strings.TrimSpace(w.EndTime),
		})
	}

	var milestones []int
	if in.WarnMilestonesMinutes == nil {
		milestones = []int{15, 5, 1}
	} else {
		seen := make(map[int]bool, len(in.WarnMilestonesMinutes))
		milestones = make([]int, 0, len(in.WarnMilestonesMinutes))
		for _, m := range in.WarnMilestonesMinutes {
			if m <= 0 || m > 1440 {
				return store.TimeRule{}, errBadRequest("Warning milestones must be between 1 and 1440 minutes.")
			}
			if !seen[m] {
				seen[m] = true
				milestones = append(milestones, m)
			}
		}
		sort.Slice(milestones, func(i, j int) bool { return milestones[i] > milestones[j] })
	}

	scopeKind := strings.TrimSpace(in.ScopeKind)
	if scopeKind == "" {
		scopeKind = "bin"
	}

	var targetGroupID int64
	var targetUserID int
	var targetProfileID string
	var targetLabel string

	switch scopeKind {
	case "bin":
		targetLabel = scope.bin.Name
	case "sub_group":
		if in.TargetGroupID <= 0 {
			return store.TimeRule{}, errBadRequest("A Sub-Bin must be selected for sub_group scope.")
		}
		grp, err := scope.assertGroupInBin(in.TargetGroupID)
		if err != nil {
			return store.TimeRule{}, err
		}
		targetGroupID = grp.NumericID()
		targetLabel = grp.Name
	case "user":
		if in.TargetUserID <= 0 {
			return store.TimeRule{}, errBadRequest("A Bin member must be selected for user scope.")
		}
		member, err := scope.assertMemberInBin(in.TargetUserID)
		if err != nil {
			return store.TimeRule{}, err
		}
		targetUserID = member.NumericID()
		targetLabel = member.Username
	case "profile":
		if in.TargetUserID <= 0 || strings.TrimSpace(in.TargetProfileID) == "" {
			return store.TimeRule{}, errBadRequest("A Bin member and profile must be selected for profile scope.")
		}
		member, err := scope.assertMemberInBin(in.TargetUserID)
		if err != nil {
			return store.TimeRule{}, err
		}
		profs, err := cl.ListUserProfiles(ctx, member.NumericID())
		if err != nil {
			return store.TimeRule{}, err
		}
		pid := strings.TrimSpace(in.TargetProfileID)
		var matched *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == pid {
				matched = &profs[i]
				break
			}
		}
		if matched == nil {
			return store.TimeRule{}, errBadRequest("Selected profile does not belong to that Bin member.")
		}
		targetUserID = member.NumericID()
		targetProfileID = matched.ID
		targetLabel = fmt.Sprintf("%s (%s)", matched.Name, member.Username)
	default:
		return store.TimeRule{}, errBadRequest("scope_kind must be one of bin, sub_group, user, or profile.")
	}

	return store.TimeRule{
		BinID:                 scope.bin.ID,
		Name:                  name,
		Enabled:               in.Enabled,
		Timezone:              tz,
		ScopeKind:             scopeKind,
		TargetGroupID:         targetGroupID,
		TargetUserID:          targetUserID,
		TargetProfileID:       targetProfileID,
		TargetLabel:           targetLabel,
		EnforcementMode:       enforcementMode,
		DeviceFilterMode:      deviceFilterMode,
		DeviceCategories:      deviceCategories,
		DevicePatterns:        devicePatterns,
		AllowedWindows:        windows,
		DailyLimitMinutes:     in.DailyLimitMinutes,
		WeekendLimitMinutes:   in.WeekendLimitMinutes,
		WeeklyLimitMinutes:    in.WeeklyLimitMinutes,
		WarnMilestonesMinutes: milestones,
		FinishEpisodeGraceMin: in.FinishEpisodeGraceMin,
	}, nil
}

// --- Bin Manager Time Controls API Methods ---

func (s *Service) GetBinTimeControls(ctx context.Context, binID string, viewer Viewer) (BinTimeControlsView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinTimeControlsView{}, err
	}
	missing := timeControlMissingPermissions(s.ensureServerCapabilities(ctx))

	now := s.now()
	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	var liveSec map[string]float64
	if sessErr == nil {
		liveSec = s.observeLiveSessions(sessions, now)
	} else {
		liveSec = s.snapshotLiveSessions()
	}
	loader := s.newHistoryLoader(ctx, cl)

	rules := st.ListTimeRules(scope.bin.ID)
	statuses := make([]TimeRuleStatus, 0, len(rules))
	activeRules := 0
	frozenCount := 0
	anyHistoryDegraded := false
	firstHistoryErr := ""
	for _, r := range rules {
		ev := s.evaluateRule(ctx, r, scope, sessions, liveSec, loader, now)
		if r.Enabled {
			activeRules++
		}
		if ev.isFrozen {
			frozenCount++
		}
		if ev.historyDegraded {
			anyHistoryDegraded = true
			if firstHistoryErr == "" {
				firstHistoryErr = ev.historyError
			}
		}
		status := ev.toStatus()
		status.EnforcementSuspended = r.Enabled && len(missing) > 0
		status.MissingPermissions = missing
		statuses = append(statuses, status)
	}

	s.tcMu.Lock()
	s.rollStatsDayLocked(now)
	intervalSec := s.watchdogIntervalSec
	if intervalSec <= 0 {
		intervalSec = int(defaultWatchdogInterval.Seconds())
	}
	var lastEnforced string
	if !s.lastEnforcedAt.IsZero() {
		lastEnforced = s.lastEnforcedAt.UTC().Format(time.RFC3339)
	}
	warningsToday := s.warningsSentToday
	stopsToday := s.stopsToday
	s.tcMu.Unlock()

	return BinTimeControlsView{
		Rules: statuses,
		Summary: BinTimeControlsSummary{
			EnforcementSuspended:       (activeRules > 0 || hasAnyActivePersonFreeze(scope.bin, now)) && len(missing) > 0,
			MissingPermissions:         missing,
			ActiveRules:                activeRules,
			FrozenCount:                frozenCount,
			EnforcementIntervalSeconds: intervalSec,
			LastEnforcedAt:             lastEnforced,
			WarningsSentToday:          warningsToday,
			StopsToday:                 stopsToday,
			HistoryDegraded:            anyHistoryDegraded,
			HistoryError:               firstHistoryErr,
		},
	}, nil
}

func (s *Service) buildSingleRuleStatus(ctx context.Context, cl *siloclient.Client, scope *binScope, rule store.TimeRule) TimeRuleStatus {
	now := s.now()
	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	var liveSec map[string]float64
	if sessErr == nil {
		liveSec = s.observeLiveSessions(sessions, now)
	} else {
		liveSec = s.snapshotLiveSessions()
	}
	loader := s.newHistoryLoader(ctx, cl)
	status := s.evaluateRule(ctx, rule, scope, sessions, liveSec, loader, now).toStatus()
	status.MissingPermissions = timeControlMissingPermissions(s.ensureServerCapabilities(ctx))
	status.EnforcementSuspended = rule.Enabled && len(status.MissingPermissions) > 0
	return status
}

func hasEnabledTimeControls(st *store.Store, now time.Time) bool {
	if st == nil {
		return false
	}
	for _, bin := range st.ListBins() {
		if !bin.AllowStopStreams {
			continue
		}
		if hasAnyActivePersonFreeze(bin, now) {
			return true
		}
		for _, rule := range st.ListTimeRules(bin.ID) {
			if rule.Enabled {
				return true
			}
		}
	}
	return false
}

func (s *Service) CreateTimeRule(ctx context.Context, binID string, viewer Viewer, in TimeRuleInput) (TimeRuleStatus, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return TimeRuleStatus{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireTimeControlScopes(ctx, "Time controls"); err != nil {
		return TimeRuleStatus{}, err
	}
	rule, err := validateAndNormalizeTimeRuleInput(ctx, cl, scope, in)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	created, err := st.CreateTimeRule(rule)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	detail := fmt.Sprintf("Scope=%s (%s), daily=%dm, weekly=%dm, windows=%d", created.ScopeKind, created.TargetLabel, created.DailyLimitMinutes, created.WeeklyLimitMinutes, len(created.AllowedWindows))
	if created.EnforcementMode == "transcode_only" {
		detail += ", mode=Direct Play only"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "time_control.create",
		Target:        created.Name,
		Detail:        detail,
	})
	return s.buildSingleRuleStatus(ctx, cl, scope, created), nil
}

func (s *Service) UpdateTimeRule(ctx context.Context, binID, ruleID string, viewer Viewer, in TimeRuleInput) (TimeRuleStatus, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return TimeRuleStatus{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireTimeControlScopes(ctx, "Time controls"); err != nil {
		return TimeRuleStatus{}, err
	}
	if _, err := st.GetTimeRule(binID, ruleID); errors.Is(err, store.ErrTimeRuleNotFound) {
		return TimeRuleStatus{}, errNotFound("Time rule not found.")
	} else if err != nil {
		return TimeRuleStatus{}, err
	}
	normalized, err := validateAndNormalizeTimeRuleInput(ctx, cl, scope, in)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	updated, err := st.UpdateTimeRule(binID, ruleID, func(r *store.TimeRule) error {
		r.Name = normalized.Name
		r.Enabled = normalized.Enabled
		r.Timezone = normalized.Timezone
		r.ScopeKind = normalized.ScopeKind
		r.TargetGroupID = normalized.TargetGroupID
		r.TargetUserID = normalized.TargetUserID
		r.TargetProfileID = normalized.TargetProfileID
		r.TargetLabel = normalized.TargetLabel
		r.EnforcementMode = normalized.EnforcementMode
		r.DeviceFilterMode = normalized.DeviceFilterMode
		r.DeviceCategories = normalized.DeviceCategories
		r.DevicePatterns = normalized.DevicePatterns
		r.AllowedWindows = normalized.AllowedWindows
		r.DailyLimitMinutes = normalized.DailyLimitMinutes
		r.WeekendLimitMinutes = normalized.WeekendLimitMinutes
		r.WeeklyLimitMinutes = normalized.WeeklyLimitMinutes
		r.WarnMilestonesMinutes = normalized.WarnMilestonesMinutes
		r.FinishEpisodeGraceMin = normalized.FinishEpisodeGraceMin
		return nil
	})
	if errors.Is(err, store.ErrTimeRuleNotFound) {
		return TimeRuleStatus{}, errNotFound("Time rule not found.")
	}
	if err != nil {
		return TimeRuleStatus{}, err
	}
	s.clearRuleState(ruleID)
	updateDetail := fmt.Sprintf("Enabled=%v, scope=%s (%s), daily=%dm, weekly=%dm", updated.Enabled, updated.ScopeKind, updated.TargetLabel, updated.DailyLimitMinutes, updated.WeeklyLimitMinutes)
	if updated.EnforcementMode == "transcode_only" {
		updateDetail += ", mode=Direct Play only"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "time_control.update",
		Target:        updated.Name,
		Detail:        updateDetail,
	})
	return s.buildSingleRuleStatus(ctx, cl, scope, updated), nil
}

func (s *Service) DeleteTimeRule(ctx context.Context, binID, ruleID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, _, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	existing, err := st.GetTimeRule(binID, ruleID)
	if errors.Is(err, store.ErrTimeRuleNotFound) {
		return errNotFound("Time rule not found.")
	}
	if err != nil {
		return err
	}
	if err := st.DeleteTimeRule(binID, ruleID); err != nil {
		return err
	}
	s.clearRuleState(ruleID)
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "time_control.delete",
		Target:        existing.Name,
		Detail:        fmt.Sprintf("Deleted time rule %q (%s)", existing.Name, existing.TargetLabel),
	})
	return nil
}

func (s *Service) GrantTimeRuleBonus(ctx context.Context, binID, ruleID string, minutes int, viewer Viewer) (TimeRuleStatus, error) {
	return s.AdjustTimeRuleBudget(ctx, binID, ruleID, minutes, false, viewer)
}

func (s *Service) AdjustTimeRuleBudget(ctx context.Context, binID, ruleID string, minutes int, reset bool, viewer Viewer) (TimeRuleStatus, error) {
	return s.AdjustTimeRuleBudgetWithNote(ctx, binID, ruleID, minutes, reset, "", viewer)
}

// applyTimeRuleBonusLocked adjusts a Time Control rule's daily bonus minutes
// and records a TimeAdjustmentEntry. Caller must hold s.lockBin(binID).
func (s *Service) applyTimeRuleBonusLocked(
	st *store.Store,
	binID, ruleID string,
	deltaMinutes int,
	note string,
	actorUserID int,
	actorUsername string,
	now time.Time,
) (store.TimeRule, error) {
	updated, _, err := s.applyTimeRuleBudgetChangeLocked(st, binID, ruleID, deltaMinutes, false, note, actorUserID, actorUsername, now)
	return updated, err
}

func mutateTimeRuleBonus(
	r *store.TimeRule,
	deltaMinutes int,
	reset bool,
	note string,
	actorUserID int,
	actorUsername string,
	now time.Time,
) (int, error) {
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		note = strings.TrimSpace(note[:200])
	}
	if !reset && (deltaMinutes < -1440 || deltaMinutes > 1440) {
		return 0, errBadRequest("Time adjustment must be between -1440 and +1440 minutes.")
	}

	loc := loadRuleLocation(r.Timezone)
	localNow := now.In(loc)
	todayStr := localNow.Format("2006-01-02")
	isWeekend := localNow.Weekday() == time.Saturday || localNow.Weekday() == time.Sunday
	baseDaily := r.DailyLimitMinutes
	if isWeekend && r.WeekendLimitMinutes > 0 {
		baseDaily = r.WeekendLimitMinutes
	}
	maxCap := max(baseDaily, r.WeeklyLimitMinutes)
	if !reset && maxCap <= 0 {
		return 0, errBadRequest("This rule has no daily or weekly time limit to adjust.")
	}

	prevBonus := 0
	if r.BonusDate == todayStr {
		prevBonus = r.BonusMinutes
	}

	var appliedDelta int
	if reset {
		appliedDelta = -prevBonus
		r.BonusDate = ""
		r.BonusMinutes = 0
	} else {
		nextBonus := prevBonus + deltaMinutes
		// Never dock further below 0m remaining on today's/weekly cap.
		if nextBonus < -maxCap {
			nextBonus = -maxCap
		}
		if nextBonus > 1440 {
			nextBonus = 1440
		}
		appliedDelta = nextBonus - prevBonus
		if nextBonus == 0 {
			r.BonusDate = ""
			r.BonusMinutes = 0
		} else {
			r.BonusDate = todayStr
			r.BonusMinutes = nextBonus
		}
	}

	entry := store.TimeAdjustmentEntry{
		ID:            store.NewAdjustmentID(),
		Timestamp:     now.UTC(),
		Date:          todayStr,
		Minutes:       appliedDelta,
		ResultBonus:   r.BonusMinutes,
		Reset:         reset,
		Note:          note,
		ActorUserID:   actorUserID,
		ActorUsername: actorUsername,
	}
	r.Adjustments = append(r.Adjustments, entry)
	if len(r.Adjustments) > 50 {
		r.Adjustments = r.Adjustments[len(r.Adjustments)-50:]
	}
	return appliedDelta, nil
}

func (s *Service) applyTimeRuleBudgetChangeLocked(
	st *store.Store,
	binID, ruleID string,
	deltaMinutes int,
	reset bool,
	note string,
	actorUserID int,
	actorUsername string,
	now time.Time,
) (store.TimeRule, int, error) {
	if now.IsZero() {
		now = s.now()
	}

	var appliedDelta int
	updated, err := st.UpdateTimeRule(binID, ruleID, func(r *store.TimeRule) error {
		delta, err := mutateTimeRuleBonus(r, deltaMinutes, reset, note, actorUserID, actorUsername, now)
		if err != nil {
			return err
		}
		appliedDelta = delta
		return nil
	})
	if errors.Is(err, store.ErrTimeRuleNotFound) {
		return store.TimeRule{}, 0, errNotFound("Time rule not found.")
	}
	if err != nil {
		return store.TimeRule{}, 0, err
	}

	// Clear sent warning milestones so thresholds evaluate cleanly against the adjusted budget.
	s.clearRuleWarnings(ruleID)
	return updated, appliedDelta, nil
}

func (s *Service) AdjustTimeRuleBudgetWithNote(ctx context.Context, binID, ruleID string, minutes int, reset bool, note string, viewer Viewer) (TimeRuleStatus, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		note = strings.TrimSpace(note[:200])
	}
	if !reset {
		if minutes == 0 {
			minutes = 30
		}
		if minutes < -1440 || minutes > 1440 {
			return TimeRuleStatus{}, errBadRequest("Time adjustment must be between -1440 and +1440 minutes.")
		}
	}

	now := s.now()
	updated, appliedDelta, err := s.applyTimeRuleBudgetChangeLocked(st, binID, ruleID, minutes, reset, note, viewer.UserID, viewer.UserName, now)
	if err != nil {
		return TimeRuleStatus{}, err
	}

	// Notify any active matching sessions immediately using the actual applied delta
	// only when Live Stream Controls are enabled for this Bin and sessions:control is granted.
	if scope.bin.AllowStopStreams && s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) && (reset || appliedDelta != 0) {
		if sessions, _, err := s.listSessionsByScope(ctx, cl); err == nil {
			terms := s.currentTerms()
			var msg string
			switch {
			case reset:
				msg = fmt.Sprintf("%s reset today's watch-time adjustment.", terms.ManagerRole)
			case appliedDelta > 0:
				msg = fmt.Sprintf("%s added +%s of watch time!", terms.ManagerRole, formatDurationHM(appliedDelta))
			default:
				msg = fmt.Sprintf("%s reduced today's watch time by %s.", terms.ManagerRole, formatDurationHM(-appliedDelta))
			}
			if note != "" {
				msg = fmt.Sprintf("%s (%s)", msg, note)
			}
			for _, sess := range sessions {
				if sess.SessionID == "" {
					continue
				}
				if updated.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
					continue
				}
				if ruleMatchesTarget(updated, scope, sess.NumericUserID(), sess.ProfileID) &&
					timeRuleMatchesDevice(scope.bin, updated, sess.NumericUserID(), sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
					_ = cl.MessageSessionTitled(ctx, sess.SessionID, terms.ManagerRole, msg, viewer.UserID)
				}
			}
		}
	}

	// If time was removed or reset, re-enforce immediately in case a viewer is now over budget.
	if scope.bin.AllowStopStreams && s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) && (reset || appliedDelta < 0) {
		_, _ = s.enforceBinScope(ctx, st, cl, scope)
	}

	action := "time_control.bonus"
	detail := fmt.Sprintf("Added +%s (today's net %+dm)", formatDurationHM(appliedDelta), updated.BonusMinutes)
	if reset {
		action = "time_control.adjust"
		detail = "Reset today's watch-time adjustment to 0m"
	} else if appliedDelta < 0 {
		action = "time_control.adjust"
		detail = fmt.Sprintf("Removed %s (today's net %+dm)", formatDurationHM(-appliedDelta), updated.BonusMinutes)
	} else if appliedDelta == 0 {
		action = "time_control.adjust"
		detail = fmt.Sprintf("No change (today's net %+dm)", updated.BonusMinutes)
	}
	if note != "" {
		detail += " — " + note
	}

	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        action,
		Target:        updated.Name,
		Detail:        detail,
	})
	if reset || appliedDelta != 0 {
		fields := []webhookField{
			{Name: "Rule", Value: updated.Name, Inline: true},
			{Name: "Net Today", Value: fmt.Sprintf("%+dm", updated.BonusMinutes), Inline: true},
			{Name: "Adjusted By", Value: viewer.UserName, Inline: true},
		}
		if strings.TrimSpace(updated.TargetLabel) != "" {
			fields = append(fields, webhookField{Name: "Target", Value: updated.TargetLabel, Inline: true})
		}
		if note != "" {
			fields = append(fields, webhookField{Name: "Note", Value: note, Inline: false})
		}
		color := 0x10b981
		if appliedDelta < 0 || reset {
			color = 0xf59e0b
		}
		s.dispatchBinWebhookEvent(ctx, binID, WebhookEventTimeAdjusted, updated.ID, 0, webhookMessage{
			Title:       fmt.Sprintf("Watch Time Adjusted: %s", updated.Name),
			Description: fmt.Sprintf("%s updated %q: %s.", viewer.UserName, updated.Name, detail),
			Color:       color,
			Fields:      fields,
			Timestamp:   now.UTC(),
		})
	}
	return s.buildSingleRuleStatus(ctx, cl, scope, updated), nil
}

func (s *Service) SetTimeRuleFreeze(ctx context.Context, binID, ruleID string, durationMinutes int, reason string, viewer Viewer) (TimeRuleStatus, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return TimeRuleStatus{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return TimeRuleStatus{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireTimeControlScopes(ctx, "Live playback freeze"); err != nil {
		return TimeRuleStatus{}, err
	}
	if durationMinutes > 525600 {
		return TimeRuleStatus{}, errBadRequest("Freeze duration cannot exceed 525600 minutes (1 year). Use -1 for an indefinite freeze.")
	}

	now := s.now().UTC()
	reason = strings.TrimSpace(reason)

	updated, err := st.UpdateTimeRule(binID, ruleID, func(r *store.TimeRule) error {
		switch {
		case durationMinutes == 0:
			r.FrozenUntil = nil
			r.FreezeReason = ""
		case durationMinutes < 0:
			// Indefinite freeze (far future, >= year 2100 so UI shows "Until manually unpaused").
			until := now.AddDate(100, 0, 0)
			r.FrozenUntil = &until
			r.FreezeReason = reason
		default:
			until := now.Add(time.Duration(durationMinutes) * time.Minute)
			r.FrozenUntil = &until
			r.FreezeReason = reason
		}
		return nil
	})
	if errors.Is(err, store.ErrTimeRuleNotFound) {
		return TimeRuleStatus{}, errNotFound("Time rule not found.")
	}
	if err != nil {
		return TimeRuleStatus{}, err
	}

	if durationMinutes != 0 {
		_, _ = s.enforceBinScope(ctx, st, cl, scope)
		detail := fmt.Sprintf("Frozen for %dm", durationMinutes)
		if durationMinutes < 0 {
			detail = "Frozen indefinitely"
		}
		if reason != "" {
			detail += fmt.Sprintf(" (%s)", reason)
		}
		_ = s.recordAudit(st, store.AuditEntry{
			BinID:         binID,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        "time_control.freeze",
			Target:        updated.Name,
			Detail:        detail,
		})
		fields := []webhookField{
			{Name: "Rule", Value: updated.Name, Inline: true},
			{Name: "State", Value: detail, Inline: true},
			{Name: "Changed By", Value: viewer.UserName, Inline: true},
		}
		if strings.TrimSpace(updated.TargetLabel) != "" {
			fields = append(fields, webhookField{Name: "Target", Value: updated.TargetLabel, Inline: true})
		}
		s.dispatchBinWebhookEvent(ctx, binID, WebhookEventTimeAdjusted, updated.ID+":freeze", 0, webhookMessage{
			Title:       fmt.Sprintf("Playback Frozen: %s", updated.Name),
			Description: fmt.Sprintf("%s froze rule %q (%s).", viewer.UserName, updated.Name, detail),
			Color:       0xef4444,
			Fields:      fields,
			Timestamp:   now,
		})
	} else {
		_ = s.recordAudit(st, store.AuditEntry{
			BinID:         binID,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        "time_control.unfreeze",
			Target:        updated.Name,
			Detail:        "Unfroze playback rule",
		})
		fields := []webhookField{
			{Name: "Rule", Value: updated.Name, Inline: true},
			{Name: "State", Value: "Unfrozen", Inline: true},
			{Name: "Changed By", Value: viewer.UserName, Inline: true},
		}
		if strings.TrimSpace(updated.TargetLabel) != "" {
			fields = append(fields, webhookField{Name: "Target", Value: updated.TargetLabel, Inline: true})
		}
		s.dispatchBinWebhookEvent(ctx, binID, WebhookEventTimeAdjusted, updated.ID+":unfreeze", 0, webhookMessage{
			Title:       fmt.Sprintf("Playback Unfrozen: %s", updated.Name),
			Description: fmt.Sprintf("%s unfroze rule %q.", viewer.UserName, updated.Name),
			Color:       0x10b981,
			Fields:      fields,
			Timestamp:   now,
		})
	}

	return s.buildSingleRuleStatus(ctx, cl, scope, updated), nil
}

func (s *Service) EnforceBinTimeControls(ctx context.Context, binID string, viewer Viewer) (EnforcementResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return EnforcementResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return EnforcementResult{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireTimeControlScopes(ctx, "Time controls enforcement"); err != nil {
		return EnforcementResult{}, err
	}
	return s.enforceBinScope(ctx, st, cl, scope)
}

// GetTimeRuleLog returns the per-member watch breakdown, individual watched sessions
// (today + this week), and full time-adjustment history with notes for one time rule.
func (s *Service) GetTimeRuleLog(ctx context.Context, binID, ruleID string, viewer Viewer) (TimeRuleLogView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return TimeRuleLogView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowInsights {
		return TimeRuleLogView{}, errForbidden("Activity & Insights is disabled for this Bin.")
	}
	rule, err := st.GetTimeRule(binID, ruleID)
	if errors.Is(err, store.ErrTimeRuleNotFound) {
		return TimeRuleLogView{}, errNotFound("Time rule not found.")
	}
	if err != nil {
		return TimeRuleLogView{}, err
	}

	now := s.now()
	loc := loadRuleLocation(rule.Timezone)
	localNow := now.In(loc)
	todayStr := localNow.Format("2006-01-02")
	todayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	daysSinceMonday := (int(localNow.Weekday()) + 6) % 7
	weekStart := todayStart.AddDate(0, 0, -daysSinceMonday)

	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	var liveSec map[string]float64
	if sessErr == nil {
		liveSec = s.observeLiveSessions(sessions, now)
	} else {
		liveSec = s.snapshotLiveSessions()
	}
	loader := s.newHistoryLoader(ctx, cl)
	ev := s.evaluateRule(ctx, rule, scope, sessions, liveSec, loader, now)
	histRes := loader.fetch(ctx, rule, scope, weekStart)
	historyEntries := histRes.entries

	type memberAcc struct {
		uid        int
		username   string
		todaySec   float64
		weekSec    float64
		playsToday int
		playsWeek  int
	}
	byMember := make(map[int]*memberAcc)
	getMember := func(uid int) *memberAcc {
		if a, ok := byMember[uid]; ok {
			return a
		}
		uname := fmt.Sprintf("User #%d", uid)
		if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
			uname = m.Username
		}
		a := &memberAcc{uid: uid, username: uname}
		byMember[uid] = a
		return a
	}

	historyIDs := make(map[string]bool, len(historyEntries))
	watchLog := make([]TimeRuleWatchLogEntry, 0, len(historyEntries)+len(sessions))
	todayContribSec := make([]float64, 0, len(historyEntries)+len(sessions))

	for _, h := range historyEntries {
		uid := h.NumericUserID()
		if !ruleMatchesTarget(rule, scope, uid, h.ProfileID) {
			continue
		}
		if rule.EnforcementMode == "transcode_only" && h.NormalizedPlayMethod() != "transcode" {
			continue
		}
		hDevID := derefTrim(h.DeviceID)
		hClient := derefTrim(h.ClientName)
		hPlatform := derefTrim(h.DevicePlatform)
		if !timeRuleMatchesDevice(scope.bin, rule, uid, hDevID, hClient, hPlatform) {
			continue
		}
		endedAt, err := parseRFC3339Time(h.EndedAt)
		if err != nil || endedAt.Before(weekStart) {
			continue
		}
		watched := h.WatchedSeconds()
		if watched <= 0 {
			continue
		}
		startedAt, startErr := parseRFC3339Time(h.StartedAt)
		weekPart := watched
		if startErr == nil && startedAt.Before(weekStart) {
			if span := endedAt.Sub(weekStart).Seconds(); span < weekPart {
				weekPart = math.Max(0, span)
			}
		}
		isToday := !endedAt.Before(todayStart)
		todayPart := 0.0
		if isToday {
			todayPart = watched
			if startErr == nil && startedAt.Before(todayStart) {
				if span := endedAt.Sub(todayStart).Seconds(); span < todayPart {
					todayPart = math.Max(0, span)
				}
			}
		}

		acc := getMember(uid)
		acc.weekSec += weekPart
		acc.playsWeek++
		if isToday {
			acc.todaySec += todayPart
			acc.playsToday++
		}
		if h.SessionID != "" {
			historyIDs[h.SessionID] = true
		}

		profileName := strings.TrimSpace(h.ProfileName)
		if profileName == "" {
			profileName = acc.username
		}
		_, devNick, devCat := resolveDeviceDisplayInfo(scope.bin, uid, hDevID, hClient, hPlatform)
		watchLog = append(watchLog, TimeRuleWatchLogEntry{
			SessionID:      h.SessionID,
			UserID:         uid,
			Username:       acc.username,
			ProfileName:    profileName,
			Title:          h.DisplayTitle(),
			MediaType:      strings.TrimSpace(h.MediaType),
			PlayMethod:     h.NormalizedPlayMethod(),
			ClientName:     historyClientLabel(h),
			DeviceNickname: devNick,
			DeviceCategory: devCat,
			StartedAt:      h.StartedAt,
			EndedAt:        h.EndedAt,
			WatchedMinutes: roundMinutes(watched),
			IsToday:        isToday,
			IsLive:         false,
		})
		todayContribSec = append(todayContribSec, todayPart)
	}

	maxTodaySec := math.Max(0, now.Sub(todayStart).Seconds())
	maxWeekSec := math.Max(0, now.Sub(weekStart).Seconds())
	if sessErr == nil {
		for _, sess := range sessions {
			if sess.SessionID != "" && historyIDs[sess.SessionID] {
				continue
			}
			uid := sess.NumericUserID()
			if !ruleMatchesTarget(rule, scope, uid, sess.ProfileID) {
				continue
			}
			if rule.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
				continue
			}
			if !timeRuleMatchesDevice(scope.bin, rule, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
				continue
			}
			elapsed := liveSec[sessionTrackKey(sess)]
			if elapsed < 0 {
				elapsed = 0
			}
			todayPart := math.Min(elapsed, maxTodaySec)
			weekPart := math.Min(elapsed, maxWeekSec)
			acc := getMember(uid)
			acc.todaySec += todayPart
			acc.weekSec += weekPart
			acc.playsToday++
			acc.playsWeek++

			profileName := strings.TrimSpace(sess.ProfileName)
			if profileName == "" {
				profileName = acc.username
			}
			clientName := strings.TrimSpace(sess.ClientName)
			if clientName == "" {
				clientName = "Unknown Client"
			}
			_, devNick, devCat := resolveDeviceDisplayInfo(scope.bin, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform)
			watchLog = append(watchLog, TimeRuleWatchLogEntry{
				SessionID:      sess.SessionID,
				UserID:         uid,
				Username:       acc.username,
				ProfileName:    profileName,
				Title:          sess.DisplayTitle(),
				MediaType:      strings.TrimSpace(sess.MediaType),
				PlayMethod:     normalizeLivePlayMethod(sess),
				ClientName:     clientName,
				DeviceNickname: devNick,
				DeviceCategory: devCat,
				StartedAt:      sess.StartedAt,
				WatchedMinutes: roundMinutes(elapsed),
				IsToday:        true,
				IsLive:         true,
			})
			todayContribSec = append(todayContribSec, todayPart)
		}
	}

	overLimitSessionsCount := 0
	if ev.hasDailyCap && ev.effectiveDailyLimit >= 0 {
		todayIndices := make([]int, 0, len(watchLog))
		for i := range watchLog {
			if watchLog[i].IsToday {
				todayIndices = append(todayIndices, i)
			}
		}
		sort.Slice(todayIndices, func(a, b int) bool {
			ia, ib := todayIndices[a], todayIndices[b]
			ea, eb := watchLog[ia], watchLog[ib]
			if cmp := compareWatchLogTime(ea.StartedAt, eb.StartedAt); cmp != 0 {
				return cmp < 0
			}
			if ea.IsLive != eb.IsLive {
				return !ea.IsLive
			}
			if cmp := compareWatchLogTime(ea.EndedAt, eb.EndedAt); cmp != 0 {
				return cmp < 0
			}
			return ia < ib
		})

		limit := float64(ev.effectiveDailyLimit)
		cumMin := 0.0
		for _, idx := range todayIndices {
			contribMin := todayContribSec[idx] / 60.0
			if contribMin <= 0 {
				watchLog[idx].CumulativeTodayMinutes = roundMinutes(cumMin * 60)
				continue
			}
			prev := cumMin
			cumMin += contribMin
			watchLog[idx].CumulativeTodayMinutes = roundMinutes(cumMin * 60)
			if cumMin > limit+0.05 {
				watchLog[idx].WentOverLimit = true
				overLimitSessionsCount++
				if prev <= limit+0.05 {
					watchLog[idx].CrossedLimit = true
					watchLog[idx].OverLimitByMinutes = math.Round((cumMin-limit)*10) / 10
				} else {
					watchLog[idx].OverLimitByMinutes = math.Round(contribMin*10) / 10
				}
			}
		}
	}

	// Sort watch log: live sessions first, then newest started/ended first.
	sort.Slice(watchLog, func(i, j int) bool {
		if watchLog[i].IsLive != watchLog[j].IsLive {
			return watchLog[i].IsLive
		}
		ti := watchLog[i].EndedAt
		if ti == "" {
			ti = watchLog[i].StartedAt
		}
		tj := watchLog[j].EndedAt
		if tj == "" {
			tj = watchLog[j].StartedAt
		}
		return ti > tj
	})

	breakdown := make([]TimeRuleMemberUsage, 0, len(byMember))
	for _, acc := range byMember {
		breakdown = append(breakdown, TimeRuleMemberUsage{
			UserID:       acc.uid,
			Username:     acc.username,
			MinutesToday: roundMinutes(acc.todaySec),
			MinutesWeek:  roundMinutes(acc.weekSec),
			PlaysToday:   acc.playsToday,
			PlaysWeek:    acc.playsWeek,
		})
	}
	sort.Slice(breakdown, func(i, j int) bool {
		if breakdown[i].MinutesToday != breakdown[j].MinutesToday {
			return breakdown[i].MinutesToday > breakdown[j].MinutesToday
		}
		if breakdown[i].MinutesWeek != breakdown[j].MinutesWeek {
			return breakdown[i].MinutesWeek > breakdown[j].MinutesWeek
		}
		return breakdown[i].Username < breakdown[j].Username
	})

	// Reverse-chronological adjustments list.
	adjustments := make([]store.TimeAdjustmentEntry, 0, len(rule.Adjustments))
	for i := len(rule.Adjustments) - 1; i >= 0; i-- {
		adjustments = append(adjustments, rule.Adjustments[i])
	}

	status := ev.toStatus()
	status.MissingPermissions = timeControlMissingPermissions(s.ensureServerCapabilities(ctx))
	status.EnforcementSuspended = rule.Enabled && len(status.MissingPermissions) > 0
	return TimeRuleLogView{
		Rule:                   status,
		LocalDate:              todayStr,
		MemberBreakdown:        breakdown,
		WatchLog:               watchLog,
		Adjustments:            adjustments,
		OverLimitSessionsCount: overLimitSessionsCount,
	}, nil
}

func compareWatchLogTime(a, b string) int {
	if a == b {
		return 0
	}
	ta, errA := parseRFC3339Time(a)
	tb, errB := parseRFC3339Time(b)
	if errA == nil && errB == nil {
		if ta.Before(tb) {
			return -1
		}
		if ta.After(tb) {
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

// buildMemberTimeStatuses evaluates all enabled rules applying to the member viewer.
func (s *Service) buildMemberTimeStatuses(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	viewer Viewer,
	groupID int64,
	sessions []siloclient.PlaybackSession,
	sessionsOK bool,
) ([]MemberTimeStatus, []ruleEval) {
	out := []MemberTimeStatus{}
	evals := []ruleEval{}
	rules := st.ListTimeRules(scope.bin.ID)
	if len(rules) == 0 {
		return out, evals
	}
	now := s.now()
	var liveSec map[string]float64
	if sessionsOK {
		liveSec = s.observeLiveSessions(sessions, now)
	} else {
		liveSec = s.snapshotLiveSessions()
	}
	loader := s.newHistoryLoader(ctx, cl)
	pf, personFrozen := activePersonFreeze(scope.bin, viewer.UserID, viewer.ProfileID, now)

	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if !ruleMatchesMemberViewer(r, viewer.UserID, groupID, viewer.ProfileID) {
			continue
		}
		ev := s.evaluateRuleWithOptions(ctx, r, scope, sessions, liveSec, loader, now, false)
		ev = applyRoutineExceptionsToRuleEval(ev, scope.bin, viewer.UserID, viewer.ProfileID, now)
		ev = applyPersonBonusToRuleEval(ev, scope.bin, viewer.UserID, viewer.ProfileID)
		evals = append(evals, ev)
		ms := ev.toMemberStatus()
		if personFrozen && !ms.IsFrozen {
			ms.IsFrozen = true
			ms.Status = "frozen"
			if strings.TrimSpace(pf.Reason) != "" {
				ms.FreezeReason = pf.Reason
			}
		}
		out = append(out, ms)
	}
	return out, evals
}
