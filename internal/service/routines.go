package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-02: Simple Family-Routine Setup Over Existing Time Controls ---

type FamilyRoutineTargetInput struct {
	UserID    int    `json:"user_id"`
	ProfileID string `json:"profile_id,omitempty"`
}

type FamilyRoutineInput struct {
	Name                string                     `json:"name"`
	Enabled             *bool                      `json:"enabled,omitempty"`
	Timezone            string                     `json:"timezone"`
	Targets             []FamilyRoutineTargetInput `json:"targets"`
	SchoolNights        []int                      `json:"school_nights,omitempty"`
	WakeTime            string                     `json:"wake_time,omitempty"`
	SchoolBedtime       string                     `json:"school_bedtime,omitempty"`
	WeekendBedtime      string                     `json:"weekend_bedtime,omitempty"`
	DailyLimitMinutes   int                        `json:"daily_limit_minutes"`
	WeekendLimitMinutes int                        `json:"weekend_limit_minutes"`
	GraceMinutes        *int                       `json:"grace_minutes,omitempty"`
}

type FamilyRoutineView struct {
	store.FamilyRoutine
	PlainSummary string `json:"plain_summary"`
}

type RoutineConflictWarning struct {
	RuleID     string `json:"rule_id"`
	RuleName   string `json:"rule_name"`
	TargetName string `json:"target_name"`
	Severity   string `json:"severity"` // "warning" | "info"
	Message    string `json:"message"`
}

type RoutineAffectedPerson struct {
	TargetKey       string                `json:"target_key"`
	UserID          int                   `json:"user_id"`
	Username        string                `json:"username"`
	ProfileID       string                `json:"profile_id,omitempty"`
	ProfileName     string                `json:"profile_name,omitempty"`
	DisplayName     string                `json:"display_name"`
	IsChild         bool                  `json:"is_child"`
	SharedAccount   bool                  `json:"shared_account"`
	EffectivePolicy EffectivePolicyStatus `json:"effective_policy"`
	SchoolNightNote string                `json:"school_night_note,omitempty"`
	WeekendNote     string                `json:"weekend_note,omitempty"`
}

type FamilyRoutinePreviewInput struct {
	Routine   FamilyRoutineInput `json:"routine"`
	RoutineID string             `json:"routine_id,omitempty"`
	UserID    int                `json:"user_id,omitempty"`
	ProfileID string             `json:"profile_id,omitempty"`
	Date      string             `json:"date,omitempty"`     // "YYYY-MM-DD" or RFC3339
	Time      string             `json:"time,omitempty"`     // optional "HH:MM" local clock on Date
	Timezone  string             `json:"timezone,omitempty"` // optional override; falls back to routine.Timezone
}

type FamilyRoutinePreviewResult struct {
	PlainSummary         string                   `json:"plain_summary"`
	Timezone             string                   `json:"timezone"`
	EvaluatedAt          time.Time                `json:"evaluated_at"`
	AffectedPeople       []RoutineAffectedPerson  `json:"affected_people"`
	FocusedPerson        *RoutineAffectedPerson   `json:"focused_person,omitempty"`
	Conflicts            []RoutineConflictWarning `json:"conflicts"`
	BonusInteractionNote string                   `json:"bonus_interaction_note"`
}

var defaultSchoolNights = []int{0, 1, 2, 3, 4} // Sun-Thu

func formatHHMM12h(hhmm string) string {
	h, m, total, err := parseHHMM(hhmm)
	if err != nil {
		return hhmm
	}
	if total == 1440 {
		return "12:00 AM"
	}
	t := time.Date(2026, 1, 1, h, m, 0, 0, time.UTC)
	return t.Format("3:04 PM")
}

func formatDaySetShort(days []int) string {
	if len(days) == 0 {
		return ""
	}
	sorted := slices.Clone(days)
	sort.Ints(sorted)
	if len(sorted) == 7 {
		return "every night"
	}
	if slices.Equal(sorted, []int{0, 1, 2, 3, 4}) {
		return "Sun–Thu"
	}
	if slices.Equal(sorted, []int{1, 2, 3, 4, 5}) {
		return "Mon–Fri"
	}
	if slices.Equal(sorted, []int{5, 6}) {
		return "Fri–Sat"
	}
	if slices.Equal(sorted, []int{0, 6}) {
		return "Sat–Sun"
	}
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	out := make([]string, 0, len(sorted))
	for _, d := range sorted {
		if d >= 0 && d <= 6 {
			out = append(out, names[d])
		}
	}
	return strings.Join(out, ", ")
}

func formatPeopleList(names []string) string {
	clean := make([]string, 0, len(names))
	for _, n := range names {
		if t := strings.TrimSpace(n); t != "" {
			clean = append(clean, t)
		}
	}
	switch len(clean) {
	case 0:
		return "Selected people"
	case 1:
		return clean[0]
	case 2:
		return clean[0] + " and " + clean[1]
	default:
		return strings.Join(clean[:len(clean)-1], ", ") + ", and " + clean[len(clean)-1]
	}
}

func complementWeekDays(days []int) []int {
	set := make(map[int]bool, len(days))
	for _, d := range days {
		set[d] = true
	}
	out := make([]int, 0, 7-len(set))
	for d := 0; d <= 6; d++ {
		if !set[d] {
			out = append(out, d)
		}
	}
	return out
}

func buildFamilyRoutinePlainSummary(r store.FamilyRoutine, terms ...store.TerminologyTerms) string {
	t := resolveTermsOrDefault(terms...)
	names := make([]string, 0, len(r.Targets))
	for _, tgt := range r.Targets {
		if strings.TrimSpace(tgt.DisplayName) != "" {
			names = append(names, strings.TrimSpace(tgt.DisplayName))
		}
	}
	who := formatPeopleList(names)

	parts := make([]string, 0, 3)
	if r.DailyLimitMinutes > 0 && r.WeekendLimitMinutes > 0 && r.WeekendLimitMinutes != r.DailyLimitMinutes {
		parts = append(parts, fmt.Sprintf("%s on weekdays, %s on weekends", formatDurationHM(r.DailyLimitMinutes), formatDurationHM(r.WeekendLimitMinutes)))
	} else if r.DailyLimitMinutes > 0 {
		parts = append(parts, fmt.Sprintf("%s per day", formatDurationHM(r.DailyLimitMinutes)))
	} else if r.WeekendLimitMinutes > 0 {
		parts = append(parts, fmt.Sprintf("%s on weekends", formatDurationHM(r.WeekendLimitMinutes)))
	}

	schoolBed := strings.TrimSpace(r.SchoolBedtime)
	weekendBed := strings.TrimSpace(r.WeekendBedtime)
	if schoolBed != "" || weekendBed != "" {
		effSchool := schoolBed
		if effSchool == "" {
			effSchool = weekendBed
		}
		effWeekend := weekendBed
		if effWeekend == "" {
			effWeekend = schoolBed
		}
		schoolNights := r.SchoolNights
		if len(schoolNights) == 0 {
			schoolNights = defaultSchoolNights
		}
		weekendNights := complementWeekDays(schoolNights)
		if len(weekendNights) == 0 || effSchool == effWeekend {
			parts = append(parts, fmt.Sprintf("cutoff at %s", formatHHMM12h(effSchool)))
		} else {
			parts = append(parts, fmt.Sprintf(
				"cutoff at %s %s, %s %s",
				formatHHMM12h(effSchool),
				formatDaySetShort(schoolNights),
				formatHHMM12h(effWeekend),
				formatDaySetShort(weekendNights),
			))
		}
	}

	if len(parts) == 0 {
		return fmt.Sprintf("%s: no time limits or %s active", who, t.Schedules)
	}
	return fmt.Sprintf("%s: %s", who, strings.Join(parts, "; "))
}

func compileRoutineWindows(r store.FamilyRoutine) []store.ScheduleWindow {
	schoolBed := strings.TrimSpace(r.SchoolBedtime)
	weekendBed := strings.TrimSpace(r.WeekendBedtime)
	if schoolBed == "" && weekendBed == "" {
		return []store.ScheduleWindow{}
	}
	wake := strings.TrimSpace(r.WakeTime)
	if wake == "" {
		wake = "07:00"
	}
	effSchool := schoolBed
	if effSchool == "" {
		effSchool = weekendBed
	}
	effWeekend := weekendBed
	if effWeekend == "" {
		effWeekend = schoolBed
	}

	schoolNights := r.SchoolNights
	if len(schoolNights) == 0 {
		schoolNights = defaultSchoolNights
	}
	weekendNights := complementWeekDays(schoolNights)
	if len(weekendNights) == 0 || effSchool == effWeekend {
		return []store.ScheduleWindow{
			{
				Days:      []int{0, 1, 2, 3, 4, 5, 6},
				StartTime: wake,
				EndTime:   effSchool,
			},
		}
	}

	windows := make([]store.ScheduleWindow, 0, 2)
	if len(schoolNights) > 0 {
		windows = append(windows, store.ScheduleWindow{
			Days:      slices.Clone(schoolNights),
			StartTime: wake,
			EndTime:   effSchool,
		})
	}
	if len(weekendNights) > 0 {
		windows = append(windows, store.ScheduleWindow{
			Days:      weekendNights,
			StartTime: wake,
			EndTime:   effWeekend,
		})
	}
	return windows
}

func compileRoutineRuleForTarget(binID string, r store.FamilyRoutine, target store.RoutineTarget) store.TimeRule {
	scopeKind := "user"
	if strings.TrimSpace(target.ProfileID) != "" {
		scopeKind = "profile"
	}
	targetLabel := strings.TrimSpace(target.DisplayName)
	ruleName := r.Name
	if targetLabel != "" {
		ruleName = fmt.Sprintf("%s — %s", r.Name, targetLabel)
	}
	return store.TimeRule{
		BinID:                 binID,
		Name:                  ruleName,
		ManagedByRoutineID:    r.ID,
		ManagedRoutineVersion: r.Version,
		Enabled:               r.Enabled,
		Timezone:              r.Timezone,
		ScopeKind:             scopeKind,
		TargetUserID:          target.UserID,
		TargetProfileID:       strings.TrimSpace(target.ProfileID),
		TargetLabel:           targetLabel,
		EnforcementMode:       "stop_all",
		DeviceFilterMode:      store.DeviceFilterAny,
		AllowedWindows:        compileRoutineWindows(r),
		DailyLimitMinutes:     r.DailyLimitMinutes,
		WeekendLimitMinutes:   r.WeekendLimitMinutes,
		WeeklyLimitMinutes:    0,
		WarnMilestonesMinutes: []int{15, 5, 1},
		FinishEpisodeGraceMin: r.GraceMinutes,
	}
}

func normalizeAndValidateRoutineInput(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	in FamilyRoutineInput,
) (store.FamilyRoutine, map[string]siloclient.UserProfile, map[int]int, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("Schedule name is required.")
	}
	if len([]rune(name)) > 80 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("Schedule name must be 80 characters or fewer.")
	}

	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return store.FamilyRoutine{}, nil, nil, errBadRequest(fmt.Sprintf("Invalid IANA timezone %q.", tz))
	}

	if len(in.Targets) == 0 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("Select at least one member or profile for this schedule.")
	}

	wake := strings.TrimSpace(in.WakeTime)
	if wake == "" {
		wake = "07:00"
	}
	if _, _, _, err := parseHHMM(wake); err != nil {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("Invalid wake_time (expected HH:MM).")
	}

	schoolBed := strings.TrimSpace(in.SchoolBedtime)
	if schoolBed != "" {
		if _, _, _, err := parseHHMM(schoolBed); err != nil {
			return store.FamilyRoutine{}, nil, nil, errBadRequest("Invalid school_bedtime (expected HH:MM).")
		}
	}
	weekendBed := strings.TrimSpace(in.WeekendBedtime)
	if weekendBed != "" {
		if _, _, _, err := parseHHMM(weekendBed); err != nil {
			return store.FamilyRoutine{}, nil, nil, errBadRequest("Invalid weekend_bedtime (expected HH:MM).")
		}
	}

	if in.DailyLimitMinutes < 0 || in.DailyLimitMinutes > 1440 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("daily_limit_minutes must be between 0 and 1440.")
	}
	if in.WeekendLimitMinutes < 0 || in.WeekendLimitMinutes > 1440 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("weekend_limit_minutes must be between 0 and 1440.")
	}
	if schoolBed == "" && weekendBed == "" && in.DailyLimitMinutes == 0 && in.WeekendLimitMinutes == 0 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("Set a cutoff time or a daily/weekend watch-time limit.")
	}

	grace := 15
	if in.GraceMinutes != nil {
		grace = *in.GraceMinutes
	}
	if grace < 0 || grace > 60 {
		return store.FamilyRoutine{}, nil, nil, errBadRequest("grace_minutes must be between 0 and 60.")
	}

	schoolNights := make([]int, 0, 7)
	seenDay := make(map[int]bool, 7)
	rawDays := in.SchoolNights
	if len(rawDays) == 0 {
		rawDays = defaultSchoolNights
	}
	for _, d := range rawDays {
		if d < 0 || d > 6 {
			return store.FamilyRoutine{}, nil, nil, errBadRequest("school_nights must contain weekdays 0 (Sun) through 6 (Sat).")
		}
		if !seenDay[d] {
			seenDay[d] = true
			schoolNights = append(schoolNights, d)
		}
	}
	sort.Ints(schoolNights)

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	// Validate each selected target against Bin membership & Silo profiles.
	// Adults are NEVER auto-added; only explicitly selected targets are included.
	profilesByUser := make(map[int][]siloclient.UserProfile)
	profileCountByUser := make(map[int]int)
	matchedProfs := make(map[string]siloclient.UserProfile)
	seenTargets := make(map[string]bool, len(in.Targets))
	targets := make([]store.RoutineTarget, 0, len(in.Targets))

	for _, t := range in.Targets {
		if t.UserID <= 0 {
			return store.FamilyRoutine{}, nil, nil, errBadRequest("Each selected person must have a valid user_id.")
		}
		member, err := scope.assertMemberInBin(t.UserID)
		if err != nil {
			return store.FamilyRoutine{}, nil, nil, err
		}
		pid := strings.TrimSpace(t.ProfileID)
		key := store.PersonTargetKey(t.UserID, pid)
		if seenTargets[key] {
			continue
		}
		seenTargets[key] = true

		profs, loaded := profilesByUser[t.UserID]
		if !loaded {
			if pList, pErr := cl.ListUserProfiles(ctx, t.UserID); pErr == nil {
				profs = pList
			}
			profilesByUser[t.UserID] = profs
			profileCountByUser[t.UserID] = len(profs)
		}

		displayName := strings.TrimSpace(member.Username)
		if pid != "" {
			var foundProf *siloclient.UserProfile
			for i := range profs {
				if profs[i].ID == pid {
					cp := profs[i]
					foundProf = &cp
					break
				}
			}
			if foundProf == nil {
				return store.FamilyRoutine{}, nil, nil, errBadRequest(fmt.Sprintf("Profile %q does not belong to member %s.", pid, member.Username))
			}
			matchedProfs[key] = *foundProf
			if strings.TrimSpace(foundProf.Name) != "" {
				displayName = strings.TrimSpace(foundProf.Name)
			}
		} else if len(profs) == 1 && strings.TrimSpace(profs[0].Name) != "" {
			matchedProfs[key] = profs[0]
		}

		targets = append(targets, store.RoutineTarget{
			UserID:      t.UserID,
			ProfileID:   pid,
			DisplayName: displayName,
		})
	}

	routine := store.FamilyRoutine{
		Name:                name,
		Enabled:             enabled,
		Timezone:            tz,
		Targets:             targets,
		SchoolNights:        schoolNights,
		WakeTime:            wake,
		SchoolBedtime:       schoolBed,
		WeekendBedtime:      weekendBed,
		DailyLimitMinutes:   in.DailyLimitMinutes,
		WeekendLimitMinutes: in.WeekendLimitMinutes,
		GraceMinutes:        grace,
	}
	return routine, matchedProfs, profileCountByUser, nil
}

func (s *Service) ListFamilyRoutines(ctx context.Context, binID string, viewer Viewer) ([]FamilyRoutineView, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	terms := s.currentTerms()
	out := make([]FamilyRoutineView, 0, len(scope.bin.FamilyRoutines))
	for _, r := range scope.bin.FamilyRoutines {
		out = append(out, FamilyRoutineView{
			FamilyRoutine: r,
			PlainSummary:  buildFamilyRoutinePlainSummary(r, terms),
		})
	}
	return out, nil
}

func (s *Service) CreateFamilyRoutine(ctx context.Context, binID string, viewer Viewer, in FamilyRoutineInput) (FamilyRoutineView, error) {
	return s.upsertFamilyRoutine(ctx, binID, "", viewer, in)
}

func (s *Service) UpdateFamilyRoutine(ctx context.Context, binID, routineID string, viewer Viewer, in FamilyRoutineInput) (FamilyRoutineView, error) {
	routineID = strings.TrimSpace(routineID)
	if routineID == "" {
		return FamilyRoutineView{}, errBadRequest("Schedule ID is required.")
	}
	return s.upsertFamilyRoutine(ctx, binID, routineID, viewer, in)
}

func (s *Service) upsertFamilyRoutine(
	ctx context.Context,
	binID, routineID string,
	viewer Viewer,
	in FamilyRoutineInput,
) (FamilyRoutineView, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	// Full Manager or Admin ONLY — Helpers are strictly blocked (403).
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return FamilyRoutineView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return FamilyRoutineView{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Viewing schedules"); err != nil {
		return FamilyRoutineView{}, err
	}
	defer s.invalidateReadCache()

	draft, _, _, err := normalizeAndValidateRoutineInput(ctx, cl, scope, in)
	if err != nil {
		return FamilyRoutineView{}, err
	}

	now := s.now().UTC()
	terms := s.currentTerms()
	var saved store.FamilyRoutine
	var removedRuleIDs []string
	var touchedRuleIDs []string

	err = st.BatchUpdate(func(state *store.State) error {
		binIdx := -1
		for i := range state.Bins {
			if state.Bins[i].ID == binID {
				binIdx = i
				break
			}
		}
		if binIdx == -1 {
			return store.ErrBinNotFound
		}
		bin := &state.Bins[binIdx]

		existingIdx := -1
		if routineID != "" {
			for i := range bin.FamilyRoutines {
				if bin.FamilyRoutines[i].ID == routineID {
					existingIdx = i
					break
				}
			}
			if existingIdx == -1 {
				return store.ErrFamilyRoutineNotFound
			}
		}

		next := draft
		if existingIdx >= 0 {
			prev := bin.FamilyRoutines[existingIdx]
			next.ID = prev.ID
			next.Version = prev.Version + 1
			next.CreatedAt = prev.CreatedAt
			if next.CreatedAt.IsZero() {
				next.CreatedAt = now
			}
			next.UpdatedAt = now
		} else {
			next.ID = store.NewFamilyRoutineID()
			next.Version = 1
			next.CreatedAt = now
			next.UpdatedAt = now
		}

		// Index ONLY rules owned by THIS routine (ManagedByRoutineID == next.ID).
		// Manually created rules, custom device rules, and other routines' rules
		// are NEVER modified or deleted.
		existingManagedByKey := make(map[string]int)
		for i := range state.TimeRules {
			r := state.TimeRules[i]
			if r.BinID == binID && r.ManagedByRoutineID == next.ID {
				k := store.PersonTargetKey(r.TargetUserID, r.TargetProfileID)
				existingManagedByKey[k] = i
			}
		}

		keptManagedIDs := make(map[string]bool, len(next.Targets))
		ruleIDs := make([]string, 0, len(next.Targets))

		for _, target := range next.Targets {
			k := store.PersonTargetKey(target.UserID, target.ProfileID)
			compiled := compileRoutineRuleForTarget(binID, next, target)

			if idx, ok := existingManagedByKey[k]; ok {
				// Update existing managed rule in place — preserving ID, bonus,
				// adjustments, freeze state, and CreatedAt!
				cur := &state.TimeRules[idx]
				cur.Name = compiled.Name
				cur.ManagedByRoutineID = next.ID
				cur.ManagedRoutineVersion = next.Version
				cur.Enabled = compiled.Enabled
				cur.Timezone = compiled.Timezone
				cur.ScopeKind = compiled.ScopeKind
				cur.TargetGroupID = 0
				cur.TargetUserID = compiled.TargetUserID
				cur.TargetProfileID = compiled.TargetProfileID
				cur.TargetLabel = compiled.TargetLabel
				cur.EnforcementMode = compiled.EnforcementMode
				cur.DeviceFilterMode = compiled.DeviceFilterMode
				cur.DeviceCategories = nil
				cur.DevicePatterns = nil
				cur.AllowedWindows = compiled.AllowedWindows
				cur.DailyLimitMinutes = compiled.DailyLimitMinutes
				cur.WeekendLimitMinutes = compiled.WeekendLimitMinutes
				cur.WeeklyLimitMinutes = compiled.WeeklyLimitMinutes
				cur.WarnMilestonesMinutes = compiled.WarnMilestonesMinutes
				cur.FinishEpisodeGraceMin = compiled.FinishEpisodeGraceMin
				cur.UpdatedAt = now

				keptManagedIDs[cur.ID] = true
				ruleIDs = append(ruleIDs, cur.ID)
				touchedRuleIDs = append(touchedRuleIDs, cur.ID)
			} else {
				compiled.ID = "tr_" + strings.TrimPrefix(store.NewOperationID(), "op_")
				compiled.CreatedAt = now
				compiled.UpdatedAt = now
				state.TimeRules = append(state.TimeRules, compiled)
				keptManagedIDs[compiled.ID] = true
				ruleIDs = append(ruleIDs, compiled.ID)
				touchedRuleIDs = append(touchedRuleIDs, compiled.ID)
			}
		}

		// Prune stale managed rules owned by THIS routine whose targets were removed.
		filteredRules := make([]store.TimeRule, 0, len(state.TimeRules))
		for _, r := range state.TimeRules {
			if r.BinID == binID && r.ManagedByRoutineID == next.ID && !keptManagedIDs[r.ID] {
				removedRuleIDs = append(removedRuleIDs, r.ID)
				continue
			}
			filteredRules = append(filteredRules, r)
		}
		state.TimeRules = filteredRules

		next.RuleIDs = ruleIDs
		if existingIdx >= 0 {
			bin.FamilyRoutines[existingIdx] = next
		} else {
			bin.FamilyRoutines = append(bin.FamilyRoutines, next)
		}

		reviewedAt := now
		bin.SetupChecklist.RoutineReviewedAt = &reviewedAt
		bin.SetupChecklist.UpdatedAt = now
		bin.UpdatedAt = now
		bin.Revision++

		action := "family_routine.create"
		if existingIdx >= 0 {
			action = "family_routine.update"
		}
		state.AppendAudit(store.AuditEntry{
			Timestamp:     now,
			BinID:         binID,
			BinName:       bin.Name,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        action,
			Target:        next.Name,
			Detail:        buildFamilyRoutinePlainSummary(next, terms),
		})
		saved = next
		return nil
	})
	if err != nil {
		if err == store.ErrBinNotFound {
			return FamilyRoutineView{}, errNotFound("Bin not found.")
		}
		if err == store.ErrFamilyRoutineNotFound {
			return FamilyRoutineView{}, errNotFound("Schedule not found.")
		}
		return FamilyRoutineView{}, err
	}

	for _, id := range removedRuleIDs {
		s.clearRuleState(id)
	}
	for _, id := range touchedRuleIDs {
		s.clearRuleWarnings(id)
	}

	return FamilyRoutineView{
		FamilyRoutine: saved,
		PlainSummary:  buildFamilyRoutinePlainSummary(saved, terms),
	}, nil
}

func (s *Service) DeleteFamilyRoutine(ctx context.Context, binID, routineID string, viewer Viewer) error {
	routineID = strings.TrimSpace(routineID)
	if routineID == "" {
		return errBadRequest("Schedule ID is required.")
	}

	unlock := s.lockBin(binID)
	defer unlock()

	// Full Manager or Admin ONLY — Helpers are strictly blocked (403).
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	defer s.invalidateReadCache()

	now := s.now().UTC()
	var removedRuleIDs []string

	err = st.BatchUpdate(func(state *store.State) error {
		binIdx := -1
		for i := range state.Bins {
			if state.Bins[i].ID == binID {
				binIdx = i
				break
			}
		}
		if binIdx == -1 {
			return store.ErrBinNotFound
		}
		bin := &state.Bins[binIdx]

		routineIdx := -1
		for i := range bin.FamilyRoutines {
			if bin.FamilyRoutines[i].ID == routineID {
				routineIdx = i
				break
			}
		}
		if routineIdx == -1 {
			return store.ErrFamilyRoutineNotFound
		}
		removedRoutine := bin.FamilyRoutines[routineIdx]
		bin.FamilyRoutines = append(bin.FamilyRoutines[:routineIdx], bin.FamilyRoutines[routineIdx+1:]...)

		// Remove ONLY TimeRules owned by this routine; leave all manual / custom
		// device / other routine rules completely untouched.
		keptRules := make([]store.TimeRule, 0, len(state.TimeRules))
		for _, r := range state.TimeRules {
			if r.BinID == binID && r.ManagedByRoutineID == routineID {
				removedRuleIDs = append(removedRuleIDs, r.ID)
				continue
			}
			keptRules = append(keptRules, r)
		}
		state.TimeRules = keptRules
		bin.UpdatedAt = now
		bin.Revision++

		state.AppendAudit(store.AuditEntry{
			Timestamp:     now,
			BinID:         binID,
			BinName:       bin.Name,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
			Action:        "family_routine.delete",
			Target:        removedRoutine.Name,
			Detail:        fmt.Sprintf("Deleted schedule %q (%d managed rule(s) removed)", removedRoutine.Name, len(removedRuleIDs)),
		})
		return nil
	})
	if err != nil {
		if err == store.ErrBinNotFound {
			return errNotFound("Bin not found.")
		}
		if err == store.ErrFamilyRoutineNotFound {
			return errNotFound("Schedule not found.")
		}
		return err
	}

	for _, id := range removedRuleIDs {
		s.clearRuleState(id)
	}
	return nil
}

func parseRoutinePreviewTime(dateStr, timeStr, tz string, fallback time.Time) (time.Time, error) {
	loc := loadRuleLocation(tz)
	dateStr = strings.TrimSpace(dateStr)
	timeStr = strings.TrimSpace(timeStr)
	if dateStr == "" {
		if timeStr == "" {
			return fallback.UTC(), nil
		}
		h, m, _, err := parseHHMM(timeStr)
		if err != nil {
			return time.Time{}, errBadRequest("Invalid preview time (expected HH:MM).")
		}
		local := fallback.In(loc)
		return time.Date(local.Year(), local.Month(), local.Day(), h, m, 0, 0, loc).UTC(), nil
	}
	if ts, err := parseRFC3339Time(dateStr); err == nil {
		return ts.UTC(), nil
	}
	parsedDate, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return time.Time{}, errBadRequest("date must be YYYY-MM-DD or RFC3339 timestamp.")
	}
	hour, minute := 20, 0
	if timeStr != "" {
		h, m, _, pErr := parseHHMM(timeStr)
		if pErr != nil {
			return time.Time{}, errBadRequest("Invalid preview time (expected HH:MM).")
		}
		hour, minute = h, m
	} else {
		localNow := fallback.In(loc)
		hour, minute = localNow.Hour(), localNow.Minute()
	}
	return time.Date(parsedDate.Year(), parsedDate.Month(), parsedDate.Day(), hour, minute, 0, 0, loc).UTC(), nil
}

func detectRoutineConflicts(
	routine store.FamilyRoutine,
	target store.RoutineTarget,
	scope *binScope,
	existingRules []store.TimeRule,
	evalTime time.Time,
) []RoutineConflictWarning {
	out := make([]RoutineConflictWarning, 0)
	targetName := target.DisplayName
	if targetName == "" {
		targetName = fmt.Sprintf("Member #%d", target.UserID)
	}
	routineWindows := compileRoutineWindows(routine)
	routineSched := evaluateSchedule(routineWindows, routine.Timezone, evalTime)

	for _, ex := range existingRules {
		if !ex.Enabled {
			continue
		}
		if !ruleMatchesTarget(ex, scope, target.UserID, target.ProfileID) {
			continue
		}

		// Custom device-filtered rule note
		if ex.DeviceFilterMode != "" && ex.DeviceFilterMode != store.DeviceFilterAny {
			out = append(out, RoutineConflictWarning{
				RuleID:     ex.ID,
				RuleName:   ex.Name,
				TargetName: targetName,
				Severity:   "info",
				Message:    fmt.Sprintf("Custom device rule %q also applies to %s and will stay untouched.", ex.Name, targetName),
			})
			continue
		}

		// Stricter daily allowance check
		if ex.DailyLimitMinutes > 0 && (routine.DailyLimitMinutes == 0 || ex.DailyLimitMinutes < routine.DailyLimitMinutes) {
			msg := fmt.Sprintf("Existing rule %q has a stricter daily limit (%s) that overrides this schedule for %s.", ex.Name, formatDurationHM(ex.DailyLimitMinutes), targetName)
			out = append(out, RoutineConflictWarning{
				RuleID:     ex.ID,
				RuleName:   ex.Name,
				TargetName: targetName,
				Severity:   "warning",
				Message:    msg,
			})
		}

		// Stricter weekend allowance check
		effRoutineWeekend := routine.WeekendLimitMinutes
		if effRoutineWeekend == 0 {
			effRoutineWeekend = routine.DailyLimitMinutes
		}
		if ex.WeekendLimitMinutes > 0 && (effRoutineWeekend == 0 || ex.WeekendLimitMinutes < effRoutineWeekend) {
			msg := fmt.Sprintf("Existing rule %q has a stricter weekend limit (%s) that overrides this schedule for %s.", ex.Name, formatDurationHM(ex.WeekendLimitMinutes), targetName)
			out = append(out, RoutineConflictWarning{
				RuleID:     ex.ID,
				RuleName:   ex.Name,
				TargetName: targetName,
				Severity:   "warning",
				Message:    msg,
			})
		}

		// Weekly limit interaction check
		if ex.WeeklyLimitMinutes > 0 {
			out = append(out, RoutineConflictWarning{
				RuleID:     ex.ID,
				RuleName:   ex.Name,
				TargetName: targetName,
				Severity:   "warning",
				Message:    fmt.Sprintf("Existing rule %q enforces a %s weekly limit for %s — whichever limit is reached first stops playback.", ex.Name, formatDurationHM(ex.WeeklyLimitMinutes), targetName),
			})
		}

		// Stricter schedule / earlier bedtime check at the evaluated moment
		if len(ex.AllowedWindows) > 0 {
			exSched := evaluateSchedule(ex.AllowedWindows, ex.Timezone, evalTime)
			if !exSched.InAllowedWindow && routineSched.InAllowedWindow {
				out = append(out, RoutineConflictWarning{
					RuleID:     ex.ID,
					RuleName:   ex.Name,
					TargetName: targetName,
					Severity:   "warning",
					Message:    fmt.Sprintf("Existing rule %q blocks viewing hours for %s right now (%s), overriding this schedule.", ex.Name, targetName, exSched.NextWindowChange),
				})
			} else if exSched.InAllowedWindow && routineSched.InAllowedWindow &&
				exSched.NextChangeAt != nil &&
				(routineSched.NextChangeAt == nil || exSched.NextChangeAt.Before(*routineSched.NextChangeAt)) {
				loc := loadRuleLocation(ex.Timezone)
				out = append(out, RoutineConflictWarning{
					RuleID:     ex.ID,
					RuleName:   ex.Name,
					TargetName: targetName,
					Severity:   "warning",
					Message:    fmt.Sprintf("Existing rule %q ends viewing earlier (%s) than this schedule for %s.", ex.Name, formatClock12h(exSched.NextChangeAt.In(loc)), targetName),
				})
			}
		}
	}
	return out
}

func buildBonusInteractionNote(routine store.FamilyRoutine, hasWeeklyConflict bool, terms ...store.TerminologyTerms) string {
	t := resolveTermsOrDefault(terms...)
	hasBedtime := strings.TrimSpace(routine.SchoolBedtime) != "" || strings.TrimSpace(routine.WeekendBedtime) != ""
	hasBudget := routine.DailyLimitMinutes > 0 || routine.WeekendLimitMinutes > 0

	switch {
	case hasBedtime && hasBudget && hasWeeklyConflict:
		return fmt.Sprintf("Extra-time grants (+15m/+30m) and %s redemptions add to today's watch allowance, but never override %s or a pause. Because an existing weekly limit also applies, whichever allowance runs out first will stop playback.", t.TimeBank, t.Schedules)
	case hasBedtime && hasBudget:
		return fmt.Sprintf("Extra-time grants (+15m/+30m) and %s redemptions add to today's watch allowance, but never override %s or a pause. Daily allowance resets at midnight in the schedule's timezone, while %s follow weeknight vs. weekend schedules.", t.TimeBank, t.Schedules, t.Schedules)
	case hasBedtime && !hasBudget:
		return fmt.Sprintf("This schedule sets %s (%s) without a daily watch-time budget. Extra-time bonuses never override %s — to allow late viewing for a special occasion, temporarily pause or adjust the schedule.", t.Schedules, t.ScheduleClosed, t.Schedules)
	case !hasBedtime && hasBudget && hasWeeklyConflict:
		return "Extra-time grants (+15m/+30m) add to today's watch allowance. Because an existing weekly limit also applies, whichever allowance runs out first will stop playback."
	default:
		return fmt.Sprintf("Extra-time grants (+15m/+30m) and %s redemptions add to today's watch allowance and reset at midnight in the schedule's timezone.", t.TimeBank)
	}
}

func (s *Service) PreviewFamilyRoutine(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in FamilyRoutinePreviewInput,
) (FamilyRoutinePreviewResult, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return FamilyRoutinePreviewResult{}, err
	}

	routine, matchedProfs, profileCountByUser, err := normalizeAndValidateRoutineInput(ctx, cl, scope, in.Routine)
	if err != nil {
		return FamilyRoutinePreviewResult{}, err
	}
	if strings.TrimSpace(in.RoutineID) != "" {
		routine.ID = strings.TrimSpace(in.RoutineID)
	} else {
		routine.ID = "fr_preview"
	}
	routine.Version = 1

	evalTZ := strings.TrimSpace(in.Timezone)
	if evalTZ == "" {
		evalTZ = routine.Timezone
	}
	if _, err := time.LoadLocation(evalTZ); err != nil {
		return FamilyRoutinePreviewResult{}, errBadRequest(fmt.Sprintf("Invalid timezone %q.", evalTZ))
	}

	evalTime, err := parseRoutinePreviewTime(in.Date, in.Time, evalTZ, s.now().UTC())
	if err != nil {
		return FamilyRoutinePreviewResult{}, err
	}

	// Collect existing Bin rules EXCLUDING rules owned by the routine being edited.
	allExisting := st.ListTimeRules(binID)
	otherExisting := make([]store.TimeRule, 0, len(allExisting))
	for _, r := range allExisting {
		if strings.TrimSpace(in.RoutineID) != "" && r.ManagedByRoutineID == strings.TrimSpace(in.RoutineID) {
			continue
		}
		otherExisting = append(otherExisting, r)
	}

	// Compile candidate simulated rules for the draft routine.
	simRules := make([]store.TimeRule, 0, len(otherExisting)+len(routine.Targets))
	simRules = append(simRules, otherExisting...)
	for i, target := range routine.Targets {
		cr := compileRoutineRuleForTarget(binID, routine, target)
		cr.ID = fmt.Sprintf("preview_tr_%d", i+1)
		simRules = append(simRules, cr)
	}

	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	sessionsOK := sessErr == nil
	var liveSec map[string]float64
	if sessionsOK {
		liveSec = s.observeLiveSessions(sessions, evalTime)
	} else {
		liveSec = s.snapshotLiveSessions()
	}
	sessStats := computeHouseholdSessionStats(scope, sessions)
	loader := s.newHistoryLoader(ctx, cl)

	baseEvals := make([]ruleEval, 0, len(simRules))
	for _, r := range simRules {
		if !r.Enabled {
			continue
		}
		baseEvals = append(baseEvals, s.evaluateRuleWithOptions(ctx, r, scope, sessions, liveSec, loader, evalTime, false))
	}

	affected := make([]RoutineAffectedPerson, 0, len(routine.Targets))
	conflicts := make([]RoutineConflictWarning, 0)
	hasWeeklyConflict := false

	focusKey := ""
	if in.UserID > 0 {
		focusKey = store.PersonTargetKey(in.UserID, in.ProfileID)
	}
	terms := s.currentTerms()
	var focused *RoutineAffectedPerson

	for _, target := range routine.Targets {
		member, ok := scope.memberByID[target.UserID]
		if !ok {
			continue
		}
		targetKey := store.PersonTargetKey(target.UserID, target.ProfileID)
		applicable := make([]ruleEval, 0, len(baseEvals))
		for _, ev := range baseEvals {
			if !ruleMatchesTarget(ev.rule, scope, target.UserID, target.ProfileID) {
				continue
			}
			withExc := applyRoutineExceptionsToRuleEval(ev, scope.bin, target.UserID, target.ProfileID, evalTime)
			applicable = append(applicable, applyPersonBonusToRuleEval(withExc, scope.bin, target.UserID, target.ProfileID))
		}

		var subGroupPtr *siloclient.AccessGroup
		gid := member.NumericGroupID()
		if gid > 0 && gid != scope.parent.NumericID() {
			if g, ok := scope.groupByID[gid]; ok {
				cp := g
				subGroupPtr = &cp
			}
		}

		policy := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
			Bin:                   scope.bin,
			ParentGroup:           scope.parent,
			SubGroup:              subGroupPtr,
			Member:                member,
			ProfileID:             target.ProfileID,
			ApplicableRules:       applicable,
			FallbackTimezone:      evalTZ,
			PoolActiveStreams:     sessStats.poolActiveStreams,
			SubGroupActiveStreams: sessStats.subGroupActiveStreams[gid],
			MemberActiveStreams:   sessStats.memberActiveStreams[target.UserID],
			PersonActiveSessions:  0,
			SessionsAvailable:     sessionsOK,
			Freshness:             PolicyFreshnessLive,
			Now:                   evalTime,
			Terms:                 &terms,
		})

		prof, hasProf := matchedProfs[targetKey]
		isChild := hasProf && prof.IsChild
		profName := ""
		if hasProf {
			profName = prof.Name
		}

		schoolNote := ""
		weekendNote := ""
		if strings.TrimSpace(routine.SchoolBedtime) != "" {
			schoolNote = fmt.Sprintf("Cutoff %s (%s)", formatHHMM12h(routine.SchoolBedtime), formatDaySetShort(routine.SchoolNights))
		}
		if routine.DailyLimitMinutes > 0 {
			if schoolNote != "" {
				schoolNote += " · "
			}
			schoolNote += formatDurationHM(routine.DailyLimitMinutes) + " allowance"
		}
		effWeekendBed := strings.TrimSpace(routine.WeekendBedtime)
		if effWeekendBed == "" {
			effWeekendBed = strings.TrimSpace(routine.SchoolBedtime)
		}
		weekendDays := complementWeekDays(routine.SchoolNights)
		if effWeekendBed != "" && len(weekendDays) > 0 {
			weekendNote = fmt.Sprintf("Cutoff %s (%s)", formatHHMM12h(effWeekendBed), formatDaySetShort(weekendDays))
		}
		effWeekendLimit := routine.WeekendLimitMinutes
		if effWeekendLimit == 0 {
			effWeekendLimit = routine.DailyLimitMinutes
		}
		if effWeekendLimit > 0 {
			if weekendNote != "" {
				weekendNote += " · "
			}
			weekendNote += formatDurationHM(effWeekendLimit) + " allowance"
		}

		person := RoutineAffectedPerson{
			TargetKey:       targetKey,
			UserID:          target.UserID,
			Username:        member.Username,
			ProfileID:       target.ProfileID,
			ProfileName:     profName,
			DisplayName:     target.DisplayName,
			IsChild:         isChild,
			SharedAccount:   profileCountByUser[target.UserID] > 1,
			EffectivePolicy: policy,
			SchoolNightNote: schoolNote,
			WeekendNote:     weekendNote,
		}
		affected = append(affected, person)
		if focusKey != "" && targetKey == focusKey {
			cp := person
			focused = &cp
		}

		targetConflicts := detectRoutineConflicts(routine, target, scope, otherExisting, evalTime)
		for _, c := range targetConflicts {
			if strings.Contains(strings.ToLower(c.Message), "weekly limit") {
				hasWeeklyConflict = true
			}
		}
		conflicts = append(conflicts, targetConflicts...)
	}

	if focused == nil && len(affected) > 0 {
		cp := affected[0]
		focused = &cp
	}

	return FamilyRoutinePreviewResult{
		PlainSummary:         buildFamilyRoutinePlainSummary(routine, terms),
		Timezone:             evalTZ,
		EvaluatedAt:          evalTime,
		AffectedPeople:       affected,
		FocusedPerson:        focused,
		Conflicts:            conflicts,
		BonusInteractionNote: buildBonusInteractionNote(routine, hasWeeklyConflict, terms),
	}, nil
}
