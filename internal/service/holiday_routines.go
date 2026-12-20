package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-19: Scheduled Holiday & One-Day Routine Exceptions ---

const maxRoutineExceptionDays = 60

type RoutineExceptionInput struct {
	Name              string                     `json:"name"`
	OperationID       string                     `json:"operation_id,omitempty"`
	Targets           []FamilyRoutineTargetInput `json:"targets"`
	Timezone          string                     `json:"timezone,omitempty"`
	StartDate         string                     `json:"start_date"` // "YYYY-MM-DD" inclusive
	EndDate           string                     `json:"end_date"`   // "YYYY-MM-DD" inclusive, finite <= 60 days
	OverrideSchedule  bool                       `json:"override_schedule"`
	WakeTime          string                     `json:"wake_time,omitempty"`
	Bedtime           string                     `json:"bedtime,omitempty"`
	OverrideBudget    bool                       `json:"override_budget"`
	DailyLimitMinutes int                        `json:"daily_limit_minutes"`
	UseWeekendRoutine bool                       `json:"use_weekend_routine"`
}

type RoutineExceptionView struct {
	store.RoutineException
	Status             string `json:"status"`                // "upcoming" | "active" | "expired" | "cancelled"
	ReturnToNormalDate string `json:"return_to_normal_date"` // "YYYY-MM-DD" (EndDate + 1 day)
	PlainSummary       string `json:"plain_summary"`
}

func routineExceptionMatchesPerson(exc store.RoutineException, userID int, profileID string) bool {
	if exc.CancelledAt != nil {
		return false
	}
	pid := strings.TrimSpace(profileID)
	for _, t := range exc.Targets {
		if t.UserID != userID {
			continue
		}
		tpid := strings.TrimSpace(t.ProfileID)
		if tpid == "" || (pid != "" && tpid == pid) {
			return true
		}
	}
	return false
}

func routineExceptionStatus(exc store.RoutineException, now time.Time) string {
	if exc.CancelledAt != nil {
		return "cancelled"
	}
	loc := loadRuleLocation(exc.Timezone)
	today := now.In(loc).Format("2006-01-02")
	if today < exc.StartDate {
		return "upcoming"
	}
	if today > exc.EndDate {
		return "expired"
	}
	return "active"
}

func computeReturnToNormalDate(endDate string) string {
	parsed, err := time.Parse("2006-01-02", strings.TrimSpace(endDate))
	if err != nil {
		return ""
	}
	return parsed.AddDate(0, 0, 1).Format("2006-01-02")
}

func buildRoutineExceptionPlainSummary(exc store.RoutineException) string {
	names := make([]string, 0, len(exc.Targets))
	for _, t := range exc.Targets {
		if strings.TrimSpace(t.DisplayName) != "" {
			names = append(names, strings.TrimSpace(t.DisplayName))
		}
	}
	who := formatPeopleList(names)

	parts := make([]string, 0, 3)
	if exc.UseWeekendRoutine {
		parts = append(parts, "weekend schedule")
	}
	if exc.OverrideSchedule && strings.TrimSpace(exc.Bedtime) != "" {
		parts = append(parts, fmt.Sprintf("cutoff at %s", formatHHMM12h(exc.Bedtime)))
	}
	if exc.OverrideBudget {
		if exc.DailyLimitMinutes <= 0 {
			parts = append(parts, "no daily watch limit")
		} else {
			parts = append(parts, fmt.Sprintf("%s/day limit", formatDurationHM(exc.DailyLimitMinutes)))
		}
	}
	effect := strings.Join(parts, ", ")
	if effect == "" {
		effect = "custom schedule"
	}
	returnDate := computeReturnToNormalDate(exc.EndDate)
	if exc.StartDate == exc.EndDate {
		return fmt.Sprintf("%s: %s on %s (returns to normal %s)", who, effect, exc.StartDate, returnDate)
	}
	return fmt.Sprintf("%s: %s from %s through %s (returns to normal %s)", who, effect, exc.StartDate, exc.EndDate, returnDate)
}

func toRoutineExceptionView(exc store.RoutineException, now time.Time) RoutineExceptionView {
	return RoutineExceptionView{
		RoutineException:   exc,
		Status:             routineExceptionStatus(exc, now),
		ReturnToNormalDate: computeReturnToNormalDate(exc.EndDate),
		PlainSummary:       buildRoutineExceptionPlainSummary(exc),
	}
}

// activeRoutineExceptionForPerson returns the winning active RoutineException
// covering (userID, profileID) at instant now, if any.
func activeRoutineExceptionForPerson(bin store.Bin, userID int, profileID string, now time.Time) (*store.RoutineException, bool) {
	if len(bin.RoutineExceptions) == 0 {
		return nil, false
	}
	var best *store.RoutineException
	for i := range bin.RoutineExceptions {
		exc := bin.RoutineExceptions[i]
		if !routineExceptionMatchesPerson(exc, userID, profileID) {
			continue
		}
		loc := loadRuleLocation(exc.Timezone)
		localDate := now.In(loc).Format("2006-01-02")
		if localDate < exc.StartDate || localDate > exc.EndDate {
			continue
		}
		cp := exc
		if best == nil || cp.CreatedAt.After(best.CreatedAt) || (cp.CreatedAt.Equal(best.CreatedAt) && cp.ID > best.ID) {
			best = &cp
		}
	}
	return best, best != nil
}

func makeWindowInterval(dayDate time.Time, startHHMM, endHHMM string, loc *time.Location) (timeInterval, bool) {
	sh, sm, sMin, err1 := parseHHMM(startHHMM)
	eh, em, eMin, err2 := parseHHMM(endHHMM)
	if err1 != nil || err2 != nil {
		return timeInterval{}, false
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
		nextDay := dayDate.AddDate(0, 0, 1)
		end = time.Date(nextDay.Year(), nextDay.Month(), nextDay.Day(), eh, em, 0, 0, loc)
	default:
		end = start.AddDate(0, 0, 1)
	}
	if !end.After(start) {
		return timeInterval{}, false
	}
	return timeInterval{start: start, end: end}, true
}

func weekendBaseWindows(baseWindows []store.ScheduleWindow) []store.ScheduleWindow {
	// Prefer Saturday (6), then Friday (5), then Sunday (0) windows to match
	// FamilyRoutine's weekend nights (Fri-Sat) as well as custom weekend rules.
	for _, wd := range []int{6, 5, 0} {
		matched := make([]store.ScheduleWindow, 0)
		for _, w := range baseWindows {
			if slices.Contains(w.Days, wd) {
				matched = append(matched, w)
			}
		}
		if len(matched) > 0 {
			return matched
		}
	}
	return nil
}

// evaluateScheduleWithRoutineExceptions dynamically composes date-bounded
// holiday/one-day RoutineExceptions over base ScheduleWindows for instant now
// WITHOUT mutating any base TimeRule, preserving DST, midnight, and overnight
// transitions accurately across exception boundaries.
func evaluateScheduleWithRoutineExceptions(
	baseWindows []store.ScheduleWindow,
	baseTZ string,
	matchingExceptions []store.RoutineException,
	now time.Time,
) scheduleEval {
	if len(matchingExceptions) == 0 {
		return evaluateSchedule(baseWindows, baseTZ, now)
	}

	// Determine whether any matching exception is relevant in the [-1..+7] day horizon.
	baseLoc := loadRuleLocation(baseTZ)
	baseLocal := now.In(baseLoc)
	todayMidnight := time.Date(baseLocal.Year(), baseLocal.Month(), baseLocal.Day(), 0, 0, 0, 0, baseLoc)

	// If no base windows exist AND no exception overrides schedule, always allowed.
	hasScheduleOverride := false
	for _, exc := range matchingExceptions {
		if exc.OverrideSchedule && strings.TrimSpace(exc.Bedtime) != "" {
			hasScheduleOverride = true
			break
		}
	}
	if len(baseWindows) == 0 && !hasScheduleOverride {
		return scheduleEval{
			InAllowedWindow:   true,
			MinutesUntilClose: -1,
			NextWindowChange:  "Always allowed",
		}
	}

	wkndWindows := weekendBaseWindows(baseWindows)
	intervals := make([]timeInterval, 0, 16)
	displayLoc := baseLoc

	for dayOffset := -1; dayOffset <= 7; dayOffset++ {
		dayDate := todayMidnight.AddDate(0, 0, dayOffset)

		// Check winning schedule exception for this calendar day in each exception's timezone.
		var winning *store.RoutineException
		for i := range matchingExceptions {
			exc := &matchingExceptions[i]
			if exc.CancelledAt != nil || (!exc.OverrideSchedule && !exc.UseWeekendRoutine) {
				continue
			}
			excLoc := loadRuleLocation(exc.Timezone)
			excDay := time.Date(dayDate.Year(), dayDate.Month(), dayDate.Day(), 12, 0, 0, 0, excLoc)
			excDayStr := excDay.Format("2006-01-02")
			if excDayStr < exc.StartDate || excDayStr > exc.EndDate {
				continue
			}
			if winning == nil || exc.CreatedAt.After(winning.CreatedAt) || (exc.CreatedAt.Equal(winning.CreatedAt) && exc.ID > winning.ID) {
				winning = exc
			}
		}

		if winning != nil {
			excLoc := loadRuleLocation(winning.Timezone)
			excMidnight := time.Date(dayDate.Year(), dayDate.Month(), dayDate.Day(), 0, 0, 0, 0, excLoc)
			if dayOffset == 0 {
				displayLoc = excLoc
			}
			if winning.OverrideSchedule && strings.TrimSpace(winning.Bedtime) != "" {
				wake := strings.TrimSpace(winning.WakeTime)
				if wake == "" {
					wake = "07:00"
				}
				if iv, ok := makeWindowInterval(excMidnight, wake, winning.Bedtime, excLoc); ok {
					intervals = append(intervals, iv)
				}
				continue
			}
			if winning.UseWeekendRoutine {
				if len(wkndWindows) > 0 {
					for _, w := range wkndWindows {
						if iv, ok := makeWindowInterval(excMidnight, w.StartTime, w.EndTime, excLoc); ok {
							intervals = append(intervals, iv)
						}
					}
				} else {
					// No weekend curfew configured -> full day allowed.
					intervals = append(intervals, timeInterval{
						start: excMidnight,
						end:   excMidnight.AddDate(0, 0, 1),
					})
				}
				continue
			}
		}

		// Outside exception window -> evaluate base rule windows untouched!
		if len(baseWindows) == 0 {
			intervals = append(intervals, timeInterval{
				start: dayDate,
				end:   dayDate.AddDate(0, 0, 1),
			})
			continue
		}
		wd := int(dayDate.Weekday())
		for _, w := range baseWindows {
			if !slices.Contains(w.Days, wd) {
				continue
			}
			if iv, ok := makeWindowInterval(dayDate, w.StartTime, w.EndTime, baseLoc); ok {
				intervals = append(intervals, iv)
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

	localNow := now.In(displayLoc)
	for _, iv := range merged {
		if !now.Before(iv.start) && now.Before(iv.end) {
			if iv.end.After(now.AddDate(0, 0, 7)) {
				return scheduleEval{
					InAllowedWindow:   true,
					MinutesUntilClose: -1,
					NextWindowChange:  "Always allowed",
				}
			}
			endLocal := iv.end.In(displayLoc)
			endAt := endLocal
			return scheduleEval{
				InAllowedWindow:   true,
				MinutesUntilClose: iv.end.Sub(now).Minutes(),
				NextWindowChange:  formatWindowChange("Closes", endLocal, localNow),
				ClosesAtLabel:     formatClock12h(endLocal),
				NextChangeAt:      &endAt,
			}
		}
	}

	for _, iv := range merged {
		if iv.start.After(now) {
			startLocal := iv.start.In(displayLoc)
			startAt := startLocal
			return scheduleEval{
				InAllowedWindow:   false,
				MinutesUntilClose: 0,
				NextWindowChange:  formatWindowChange("Opens", startLocal, localNow),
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

// applyRoutineExceptionsToRuleEval dynamically overlays active holiday/one-day
// RoutineExceptions onto a ruleEval for (userID, profileID) at instant now
// WITHOUT ever mutating the underlying TimeRule.
func applyRoutineExceptionsToRuleEval(
	ev ruleEval,
	bin store.Bin,
	userID int,
	profileID string,
	now time.Time,
) ruleEval {
	if len(bin.RoutineExceptions) == 0 {
		return ev
	}
	matching := make([]store.RoutineException, 0, len(bin.RoutineExceptions))
	for _, exc := range bin.RoutineExceptions {
		if routineExceptionMatchesPerson(exc, userID, profileID) {
			matching = append(matching, exc)
		}
	}
	if len(matching) == 0 {
		return ev
	}

	out := ev
	// 1. Dynamic Schedule Composition (handles midnight, DST, overnight windows).
	out.sched = evaluateScheduleWithRoutineExceptions(ev.rule.AllowedWindows, ev.rule.Timezone, matching, now)

	// 2. Dynamic Daily Budget Composition for today's date in the exception's timezone.
	var winningBudget *store.RoutineException
	for i := range matching {
		exc := &matching[i]
		if !exc.OverrideBudget && !exc.UseWeekendRoutine {
			continue
		}
		excLoc := loadRuleLocation(exc.Timezone)
		excToday := now.In(excLoc).Format("2006-01-02")
		if excToday < exc.StartDate || excToday > exc.EndDate {
			continue
		}
		if winningBudget == nil || exc.CreatedAt.After(winningBudget.CreatedAt) || (exc.CreatedAt.Equal(winningBudget.CreatedAt) && exc.ID > winningBudget.ID) {
			winningBudget = exc
		}
	}

	if winningBudget != nil {
		bonusActive := 0
		if out.rule.BonusDate == out.todayStr && out.rule.BonusMinutes != 0 {
			bonusActive = out.rule.BonusMinutes
		}
		switch {
		case winningBudget.OverrideBudget:
			if winningBudget.DailyLimitMinutes <= 0 {
				out.hasDailyCap = false
				out.baseDailyLimit = 0
				out.effectiveDailyLimit = 0
				out.dailyRemainingSec = -1
				out.rawDailyExceeded = false
				out.dailyExceeded = false
			} else {
				out.hasDailyCap = true
				out.baseDailyLimit = winningBudget.DailyLimitMinutes
				out.effectiveDailyLimit = max(out.baseDailyLimit+bonusActive, 0)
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
		case winningBudget.UseWeekendRoutine && out.rule.WeekendLimitMinutes > 0:
			out.isWeekend = true
			out.hasDailyCap = true
			out.baseDailyLimit = out.rule.WeekendLimitMinutes
			out.effectiveDailyLimit = max(out.baseDailyLimit+bonusActive, 0)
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
		if out.historyDegraded && bin.EffectiveHistoryFailurePolicy() == store.HistoryFailurePolicyFailClosed && out.hasDailyCap {
			out.dailyExceeded = true
			out.dailyRemainingSec = 0
		}
	}

	out.status = computeRuleHealthStatus(out)
	return out
}

func (s *Service) ListRoutineExceptions(ctx context.Context, binID string, viewer Viewer) ([]RoutineExceptionView, error) {
	// Helpers have read-only visibility; full managers & admins also see full list.
	_, _, scope, err := s.authorizeHelper(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	out := make([]RoutineExceptionView, 0, len(scope.bin.RoutineExceptions))
	for _, exc := range scope.bin.RoutineExceptions {
		out = append(out, toRoutineExceptionView(exc, now))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartDate != out[j].StartDate {
			return out[i].StartDate > out[j].StartDate
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (s *Service) CreateRoutineException(ctx context.Context, binID string, viewer Viewer, in RoutineExceptionInput) (RoutineExceptionView, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	// Full Manager or Admin ONLY — Helpers are strictly blocked (403)!
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return RoutineExceptionView{}, err
	}
	terms := s.currentTerms()
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return RoutineExceptionView{}, errForbidden(fmt.Sprintf("Live Stream Controls are disabled for this %s.", terms.GroupSingular))
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Schedule exceptions"); err != nil {
		return RoutineExceptionView{}, err
	}
	defer s.invalidateReadCache()

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return RoutineExceptionView{}, errBadRequest(fmt.Sprintf("%s name is required (e.g. \"Holiday Break\" or \"Special Event\").", terms.DateException))
	}
	if len([]rune(name)) > 80 {
		return RoutineExceptionView{}, errBadRequest("Exception name must be 80 characters or fewer.")
	}

	startStr := strings.TrimSpace(in.StartDate)
	endStr := strings.TrimSpace(in.EndDate)
	if startStr == "" || endStr == "" {
		return RoutineExceptionView{}, errBadRequest("Both start_date and a finite end_date (YYYY-MM-DD) are required.")
	}
	startParsed, err := time.Parse("2006-01-02", startStr)
	if err != nil {
		return RoutineExceptionView{}, errBadRequest("start_date must be YYYY-MM-DD.")
	}
	endParsed, err := time.Parse("2006-01-02", endStr)
	if err != nil {
		return RoutineExceptionView{}, errBadRequest("end_date must be YYYY-MM-DD.")
	}
	if endParsed.Before(startParsed) {
		return RoutineExceptionView{}, errBadRequest("end_date must be on or after start_date.")
	}
	spanDays := int(endParsed.Sub(startParsed).Hours()/24) + 1
	if spanDays > maxRoutineExceptionDays {
		return RoutineExceptionView{}, errBadRequest(fmt.Sprintf("Date exceptions cannot span more than %d days.", maxRoutineExceptionDays))
	}

	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = householdDefaultTimezone(st.ListTimeRules(binID))
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return RoutineExceptionView{}, errBadRequest(fmt.Sprintf("Invalid IANA timezone %q.", tz))
	}

	if !in.OverrideSchedule && !in.OverrideBudget && !in.UseWeekendRoutine {
		return RoutineExceptionView{}, errBadRequest("Choose at least one change: weekend schedule, custom cutoff/hours, or custom daily watch limit.")
	}

	wake := strings.TrimSpace(in.WakeTime)
	bedtime := strings.TrimSpace(in.Bedtime)
	if in.OverrideSchedule {
		if wake == "" {
			wake = "07:00"
		}
		if _, _, _, err := parseHHMM(wake); err != nil {
			return RoutineExceptionView{}, errBadRequest("Invalid wake_time (expected HH:MM).")
		}
		if bedtime == "" {
			return RoutineExceptionView{}, errBadRequest("Cutoff time is required when override_schedule is enabled.")
		}
		if _, _, _, err := parseHHMM(bedtime); err != nil {
			return RoutineExceptionView{}, errBadRequest("Invalid cutoff time (expected HH:MM).")
		}
	}
	if in.OverrideBudget {
		if in.DailyLimitMinutes < 0 || in.DailyLimitMinutes > 1440 {
			return RoutineExceptionView{}, errBadRequest("daily_limit_minutes must be between 0 and 1440.")
		}
	}
	if len(in.Targets) == 0 {
		return RoutineExceptionView{}, errBadRequest("Select at least one member or profile for this exception.")
	}

	// Verify all selected targets belong to this Bin and valid profiles.
	profilesByUser := make(map[int][]siloclient.UserProfile)
	seen := make(map[string]bool, len(in.Targets))
	targets := make([]store.RoutineTarget, 0, len(in.Targets))
	for _, t := range in.Targets {
		if t.UserID <= 0 {
			return RoutineExceptionView{}, errBadRequest("Each target must specify a valid user_id.")
		}
		member, mErr := scope.assertMemberInBin(t.UserID)
		if mErr != nil {
			return RoutineExceptionView{}, mErr
		}
		pid := strings.TrimSpace(t.ProfileID)
		key := store.PersonTargetKey(t.UserID, pid)
		if seen[key] {
			continue
		}
		seen[key] = true

		profs, loaded := profilesByUser[t.UserID]
		if !loaded {
			if pList, pErr := cl.ListUserProfiles(ctx, t.UserID); pErr == nil {
				profs = pList
			}
			profilesByUser[t.UserID] = profs
		}

		displayName := strings.TrimSpace(member.Username)
		if pid != "" {
			var found *siloclient.UserProfile
			for i := range profs {
				if profs[i].ID == pid {
					cp := profs[i]
					found = &cp
					break
				}
			}
			if found == nil {
				return RoutineExceptionView{}, errBadRequest(fmt.Sprintf("Profile %q does not belong to member %s.", pid, member.Username))
			}
			if strings.TrimSpace(found.Name) != "" {
				displayName = strings.TrimSpace(found.Name)
			}
		}

		targets = append(targets, store.RoutineTarget{
			UserID:      t.UserID,
			ProfileID:   pid,
			DisplayName: displayName,
		})
	}

	now := s.now().UTC()
	opID := strings.TrimSpace(in.OperationID)
	if opID == "" {
		opID = store.NewOperationID()
	}

	// Idempotency check by OperationID
	for _, existing := range scope.bin.RoutineExceptions {
		if existing.OperationID != "" && existing.OperationID == opID {
			return toRoutineExceptionView(existing, now), nil
		}
	}

	exc := store.RoutineException{
		ID:                store.NewRoutineExceptionID(),
		OperationID:       opID,
		Name:              name,
		Targets:           targets,
		Timezone:          tz,
		StartDate:         startStr,
		EndDate:           endStr,
		OverrideSchedule:  in.OverrideSchedule,
		WakeTime:          wake,
		Bedtime:           bedtime,
		OverrideBudget:    in.OverrideBudget,
		DailyLimitMinutes: in.DailyLimitMinutes,
		UseWeekendRoutine: in.UseWeekendRoutine,
		CreatedByUsername: strings.TrimSpace(viewer.UserName),
		CreatedAt:         now,
	}
	if exc.CreatedByUsername == "" {
		exc.CreatedByUsername = terms.ManagerRole
	}

	_, err = st.UpdateBin(binID, func(b *store.Bin) error {
		b.RoutineExceptions = append([]store.RoutineException{exc}, b.RoutineExceptions...)
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrBinNotFound) {
			return RoutineExceptionView{}, errNotFound("Bin not found.")
		}
		return RoutineExceptionView{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   opID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: exc.CreatedByUsername,
		Action:        "routine_exception.create",
		Target:        exc.Name,
		Detail:        buildRoutineExceptionPlainSummary(exc),
	})

	return toRoutineExceptionView(exc, now), nil
}

func (s *Service) CancelRoutineException(ctx context.Context, binID, excID string, viewer Viewer) error {
	excID = strings.TrimSpace(excID)
	if excID == "" {
		return errBadRequest("Date exception ID is required.")
	}

	unlock := s.lockBin(binID)
	defer unlock()

	// Full Manager or Admin ONLY — Helpers are strictly blocked (403)!
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	terms := s.currentTerms()
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return errForbidden(fmt.Sprintf("Live Stream Controls are disabled for this %s.", terms.GroupSingular))
	}
	defer s.invalidateReadCache()

	now := s.now().UTC()
	var cancelled store.RoutineException
	_, err = st.UpdateBin(binID, func(b *store.Bin) error {
		for i := range b.RoutineExceptions {
			if b.RoutineExceptions[i].ID == excID {
				if b.RoutineExceptions[i].CancelledAt == nil {
					ts := now
					b.RoutineExceptions[i].CancelledAt = &ts
				}
				cancelled = b.RoutineExceptions[i]
				return nil
			}
		}
		return store.ErrRoutineExceptionNotFound
	})
	if err != nil {
		if errors.Is(err, store.ErrRoutineExceptionNotFound) {
			return errNotFound("Date exception not found.")
		}
		if errors.Is(err, store.ErrBinNotFound) {
			return errNotFound("Bin not found.")
		}
		return err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   cancelled.OperationID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "routine_exception.cancel",
		Target:        cancelled.Name,
		Detail:        fmt.Sprintf("Ended %s %q (%s to %s) early", terms.DateException, cancelled.Name, cancelled.StartDate, cancelled.EndDate),
	})
	return nil
}
