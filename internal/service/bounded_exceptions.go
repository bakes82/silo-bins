package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-03: Finish Current Item Exception & HH-09: Bounded Movie Night Events ---

const (
	maxFinishItemDuration = 4 * time.Hour
	maxMovieNightDuration = 6 * time.Hour
)

type FinishCurrentItemCreateInput struct {
	UserID            int    `json:"user_id"`
	ProfileID         string `json:"profile_id,omitempty"`
	MediaItemID       string `json:"media_item_id,omitempty"`
	MediaTitle        string `json:"media_title,omitempty"`
	SessionID         string `json:"session_id,omitempty"`
	DeviceID          string `json:"device_id,omitempty"`
	PlaybackLineageID string `json:"playback_lineage_id,omitempty"`
	MaxEndAt          string `json:"max_end_at,omitempty"`       // RFC3339 hard wall-clock ceiling
	DurationMinutes   int    `json:"duration_minutes,omitempty"` // fallback bounded minutes (1..240)
	IsLive            bool   `json:"is_live,omitempty"`
	OperationID       string `json:"operation_id,omitempty"`
}

type MovieNightPreviewInput struct {
	MediaItemID     string                     `json:"media_item_id"`
	TitleHint       string                     `json:"title_hint,omitempty"`
	Targets         []FamilyRoutineTargetInput `json:"targets"`
	EndsAt          string                     `json:"ends_at,omitempty"`
	DurationMinutes int                        `json:"duration_minutes,omitempty"`
	UnlockTitle     bool                       `json:"unlock_title"`
}

type MovieNightRecipientPreview struct {
	UserID            int    `json:"user_id"`
	Username          string `json:"username"`
	ProfileID         string `json:"profile_id,omitempty"`
	ProfileName       string `json:"profile_name,omitempty"`
	DisplayName       string `json:"display_name"`
	IsChild           bool   `json:"is_child"`
	Included          bool   `json:"included"`
	IneligibleReason  string `json:"ineligible_reason,omitempty"`
	TimeRestriction   string `json:"time_restriction"`
	NeedsTitleUnlock  bool   `json:"needs_title_unlock"`
	AlreadyPermitted  bool   `json:"already_permitted"`
	TitleAccessEffect string `json:"title_access_effect"`
}

type MovieNightPreviewResult struct {
	MediaItemID     string                       `json:"media_item_id"`
	MediaTitle      string                       `json:"media_title"`
	MediaType       string                       `json:"media_type,omitempty"`
	ContentRating   string                       `json:"content_rating,omitempty"`
	EndsAt          time.Time                    `json:"ends_at"`
	EndsAtLabel     string                       `json:"ends_at_label"`
	Timezone        string                       `json:"timezone"`
	UnlockTitle     bool                         `json:"unlock_title"`
	Summary         string                       `json:"summary"`
	DistinctionNote string                       `json:"distinction_note"`
	Recipients      []MovieNightRecipientPreview `json:"recipients"`
}

type MovieNightCreateInput struct {
	Title           string                     `json:"title,omitempty"`
	MediaItemID     string                     `json:"media_item_id"`
	TitleHint       string                     `json:"title_hint,omitempty"`
	Targets         []FamilyRoutineTargetInput `json:"targets"`
	EndsAt          string                     `json:"ends_at,omitempty"`
	DurationMinutes int                        `json:"duration_minutes,omitempty"`
	UnlockTitle     bool                       `json:"unlock_title"`
	IdempotencyKey  string                     `json:"idempotency_key,omitempty"`
	OperationID     string                     `json:"operation_id,omitempty"`
}

// ratingRank maps common US movie/TV ratings onto a conservative maturity rank
// so Movie Night preview can indicate whether a child profile's rating cap
// restricts the selected title.
func ratingRank(raw string) (int, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "TV-Y", "G", "TV-G":
		return 1, true
	case "TV-Y7", "TV-Y7-FV":
		return 2, true
	case "PG", "TV-PG":
		return 3, true
	case "PG-13", "TV-14":
		return 4, true
	case "R", "TV-MA", "NC-17":
		return 5, true
	default:
		return 0, false
	}
}

func profileNeedsTitleUnlock(prof *siloclient.UserProfile, titleRating string) bool {
	if prof == nil || prof.MaxContentRating == nil || strings.TrimSpace(*prof.MaxContentRating) == "" {
		return false
	}
	titleRank, okTitle := ratingRank(titleRating)
	capRank, okCap := ratingRank(*prof.MaxContentRating)
	if !okTitle || !okCap {
		return false
	}
	return titleRank > capRank
}

// finishExceptionMatchesPlayer binds both admission and completion to the same
// profile, item, and player. A missing device can be recovered from a verified
// lineage/session match. A lineage-only grant must never match absent lineage.
func finishExceptionMatchesPlayer(ex store.FinishCurrentItemException, userID int, profileID, mediaItemID, deviceID, sessionID, lineageID string) bool {
	if ex.UserID != userID || strings.TrimSpace(ex.MediaItemID) != strings.TrimSpace(mediaItemID) {
		return false
	}
	if ex.ProfileID != "" && ex.ProfileID != strings.TrimSpace(profileID) {
		return false
	}
	deviceID, sessionID, lineageID = strings.TrimSpace(deviceID), strings.TrimSpace(sessionID), strings.TrimSpace(lineageID)
	if ex.DeviceID != "" && deviceID != "" && ex.DeviceID != deviceID {
		return false
	}
	if ex.PlaybackLineageID != "" && lineageID != "" && ex.PlaybackLineageID != lineageID {
		return false
	}
	// A known session is enough for watchdog telemetry that lacks lineage.
	if ex.PlaybackLineageID != "" {
		return lineageID == ex.PlaybackLineageID || (lineageID == "" && ex.SessionID != "" && sessionID == ex.SessionID)
	}
	if ex.DeviceID != "" {
		return deviceID == ex.DeviceID || (deviceID == "" && ex.SessionID != "" && sessionID == ex.SessionID)
	}
	return ex.SessionID != "" && sessionID == ex.SessionID
}

// matchFinishExceptionForPlayback checks whether an active, unconsumed, non-expired
// FinishCurrentItemException matches the exact playback request.
// Autoplay (isAutoplay == true) NEVER matches so next-episode autoplay is blocked!
func matchFinishExceptionForPlayback(
	bin store.Bin,
	userID int,
	profileID, mediaItemID, deviceID, sessionID, lineageID string,
	isAutoplay bool,
	now time.Time,
) (*store.FinishCurrentItemException, bool) {
	if isAutoplay || len(bin.FinishExceptions) == 0 {
		return nil, false
	}
	wantMedia := strings.TrimSpace(mediaItemID)
	if wantMedia == "" {
		return nil, false
	}

	for i := range bin.FinishExceptions {
		ex := bin.FinishExceptions[i]
		if ex.Status != store.FinishExceptionStatusActive {
			continue
		}
		if !now.Before(ex.MaxEndAt) {
			continue
		}
		if !finishExceptionMatchesPlayer(ex, userID, profileID, wantMedia, deviceID, sessionID, lineageID) {
			continue
		}
		cp := ex
		return &cp, true
	}
	return nil, false
}

// matchMovieNightForPlayback checks whether an active, non-expired MovieNightEvent
// covers the selected profile and exact movie. Next-item autoplay and unselected
// siblings NEVER match!
func matchMovieNightForPlayback(
	bin store.Bin,
	userID int,
	profileID, mediaItemID string,
	isAutoplay bool,
	now time.Time,
) (*store.MovieNightEvent, bool) {
	if isAutoplay || len(bin.MovieNights) == 0 {
		return nil, false
	}
	wantMedia := strings.TrimSpace(mediaItemID)
	if wantMedia == "" {
		return nil, false
	}
	wantProf := strings.TrimSpace(profileID)

	for i := range bin.MovieNights {
		ev := bin.MovieNights[i]
		if ev.Status != store.MovieNightStatusActive {
			continue
		}
		if now.Before(ev.StartsAt) || !now.Before(ev.EndsAt) {
			continue
		}
		if strings.TrimSpace(ev.MediaItemID) != wantMedia {
			continue
		}
		for _, r := range ev.Recipients {
			if r.Status != "active" || !r.TimeRelaxed || r.UserID != userID {
				continue
			}
			if r.ProfileID != "" && wantProf != r.ProfileID {
				continue
			}
			cp := ev
			return &cp, true
		}
	}
	return nil, false
}

func hasActiveFinishExceptionForSession(bin store.Bin, sess siloclient.PlaybackSession, now time.Time) bool {
	if _, ok := matchFinishExceptionForPlayback(
		bin,
		sess.NumericUserID(),
		sess.ProfileID,
		sess.MediaItemID,
		sess.DeviceID,
		sess.SessionID,
		"",
		false,
		now,
	); ok {
		return true
	}
	return false
}

func hasActiveMovieNightForSession(bin store.Bin, sess siloclient.PlaybackSession, now time.Time) bool {
	if _, ok := matchMovieNightForPlayback(
		bin,
		sess.NumericUserID(),
		sess.ProfileID,
		sess.MediaItemID,
		false,
		now,
	); ok {
		return true
	}
	return false
}

func activeFinishExceptionsForBin(bin store.Bin, now time.Time) []store.FinishCurrentItemException {
	out := make([]store.FinishCurrentItemException, 0)
	for _, ex := range bin.FinishExceptions {
		if ex.Status == store.FinishExceptionStatusActive && now.Before(ex.MaxEndAt) {
			out = append(out, ex)
		}
	}
	return out
}

func activeMovieNightsForBin(bin store.Bin, now time.Time) []store.MovieNightEvent {
	out := make([]store.MovieNightEvent, 0)
	for _, ev := range bin.MovieNights {
		if ev.Status == store.MovieNightStatusActive && now.Before(ev.EndsAt) {
			out = append(out, ev)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].EndsAt.Before(out[j].EndsAt)
	})
	return out
}

// sweepExpiredBoundedExceptionsLocked transitions expired FinishCurrentItemExceptions
// and MovieNightEvents to terminal status durably. Caller must hold lockBin(binID).
func (s *Service) sweepExpiredBoundedExceptionsLocked(st *store.Store, binID string, now time.Time) {
	nowUTC := now.UTC()
	b, err := st.GetBin(binID)
	if err != nil {
		return
	}
	dirty := false
	for _, ex := range b.FinishExceptions {
		if ex.Status == store.FinishExceptionStatusActive && !nowUTC.Before(ex.MaxEndAt) {
			dirty = true
			break
		}
	}
	if !dirty {
		for _, ev := range b.MovieNights {
			if ev.Status == store.MovieNightStatusActive && !nowUTC.Before(ev.EndsAt) {
				dirty = true
				break
			}
		}
	}
	if !dirty {
		return
	}
	_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
		changed := false
		for i := range p.FinishExceptions {
			if p.FinishExceptions[i].Status == store.FinishExceptionStatusActive && !nowUTC.Before(p.FinishExceptions[i].MaxEndAt) {
				p.FinishExceptions[i].Status = store.FinishExceptionStatusExpired
				changed = true
			}
		}
		for i := range p.MovieNights {
			if p.MovieNights[i].Status == store.MovieNightStatusActive && !nowUTC.Before(p.MovieNights[i].EndsAt) {
				p.MovieNights[i].Status = store.MovieNightStatusEnded
				ended := p.MovieNights[i].EndsAt.UTC()
				p.MovieNights[i].EndedAt = &ended
				for ri := range p.MovieNights[i].Recipients {
					if p.MovieNights[i].Recipients[ri].Status == "active" {
						p.MovieNights[i].Recipients[ri].Status = "expired"
					}
				}
				changed = true
			}
		}
		if !changed {
			return store.ErrNoChange
		}
		return nil
	})
}

// --- HH-03: Create & Revoke FinishCurrentItemException ---

func (s *Service) CreateFinishCurrentItemException(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in FinishCurrentItemCreateInput,
) (store.FinishCurrentItemException, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.FinishCurrentItemException{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return store.FinishCurrentItemException{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Finish current item exceptions"); err != nil {
		return store.FinishCurrentItemException{}, err
	}
	defer s.invalidateReadCache()

	if in.IsLive {
		return store.FinishCurrentItemException{}, errBadRequest("Finish Current Episode is unavailable for live streams with no fixed end time.")
	}
	if in.UserID <= 0 {
		return store.FinishCurrentItemException{}, errBadRequest("user_id is required.")
	}
	member, err := scope.assertMemberInBin(in.UserID)
	if err != nil {
		return store.FinishCurrentItemException{}, err
	}

	profs, _ := cl.ListUserProfiles(ctx, member.NumericID())
	pid := strings.TrimSpace(in.ProfileID)
	var matchedProf *siloclient.UserProfile
	if pid != "" {
		for i := range profs {
			if profs[i].ID == pid {
				cp := profs[i]
				matchedProf = &cp
				break
			}
		}
		if matchedProf == nil {
			return store.FinishCurrentItemException{}, errBadRequest("Selected profile does not belong to that Bin member.")
		}
	}
	if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), matchedProf) {
		return store.FinishCurrentItemException{}, errForbidden("You cannot grant exceptions on a protected Bin Manager.")
	}

	now := s.now().UTC()
	opID := strings.TrimSpace(in.OperationID)
	if opID == "" {
		opID = store.NewOperationID()
	}
	// Idempotent replay by operation_id
	for _, existing := range scope.bin.FinishExceptions {
		if existing.OperationID != "" && existing.OperationID == opID {
			return existing, nil
		}
	}

	mediaItemID := strings.TrimSpace(in.MediaItemID)
	mediaTitle := strings.TrimSpace(in.MediaTitle)
	sessionID := strings.TrimSpace(in.SessionID)
	deviceID := strings.TrimSpace(in.DeviceID)
	lineageID := strings.TrimSpace(in.PlaybackLineageID)

	// If session_id matches an active live Silo session, validate authoritative runtime/live status.
	var matchedSession *siloclient.PlaybackSession
	if sessionID != "" {
		if sessions, _, sErr := s.listSessionsByScope(ctx, cl); sErr == nil {
			for i := range sessions {
				if sessions[i].SessionID == sessionID {
					cp := sessions[i]
					matchedSession = &cp
					break
				}
			}
		}
	}
	if matchedSession != nil {
		if matchedSession.NumericUserID() != member.NumericID() {
			return store.FinishCurrentItemException{}, errBadRequest("Selected playback session does not belong to that member.")
		}
		if (pid != "" && pid != strings.TrimSpace(matchedSession.ProfileID)) ||
			(mediaItemID != "" && mediaItemID != strings.TrimSpace(matchedSession.MediaItemID)) ||
			(deviceID != "" && deviceID != strings.TrimSpace(matchedSession.DeviceID)) {
			return store.FinishCurrentItemException{}, errBadRequest("The selected profile, title, or device no longer matches the active playback session. Refresh and try again.")
		}
		mt := strings.ToLower(strings.TrimSpace(matchedSession.MediaType))
		if mt == "live" || mt == "channel" || matchedSession.FileDuration <= 0 {
			return store.FinishCurrentItemException{}, errBadRequest("Finish Current Episode is unavailable for live TV or items with unknown runtime.")
		}
		if mediaItemID == "" {
			mediaItemID = strings.TrimSpace(matchedSession.MediaItemID)
		}
		if mediaTitle == "" {
			mediaTitle = strings.TrimSpace(matchedSession.DisplayTitle())
		}
		if deviceID == "" {
			deviceID = strings.TrimSpace(matchedSession.DeviceID)
		}
		if pid == "" && strings.TrimSpace(matchedSession.ProfileID) != "" {
			pid = strings.TrimSpace(matchedSession.ProfileID)
		}
	}

	if mediaItemID == "" {
		return store.FinishCurrentItemException{}, errBadRequest("Authoritative media_item_id is required for a Finish Current Item exception.")
	}
	if deviceID == "" && sessionID == "" && lineageID == "" {
		return store.FinishCurrentItemException{}, errBadRequest("device_id, session_id, or playback_lineage_id is required to bind this exception to one player.")
	}

	var maxEndAt time.Time
	if rawEnd := strings.TrimSpace(in.MaxEndAt); rawEnd != "" {
		parsed, pErr := parseRFC3339Time(rawEnd)
		if pErr != nil {
			return store.FinishCurrentItemException{}, errBadRequest("max_end_at must be a valid RFC3339 timestamp.")
		}
		maxEndAt = parsed.UTC()
	} else if in.DurationMinutes > 0 {
		maxEndAt = now.Add(time.Duration(in.DurationMinutes) * time.Minute)
	} else if matchedSession != nil {
		remSec := sessionRemainingFileSeconds(*matchedSession)
		if remSec <= 0 {
			return store.FinishCurrentItemException{}, errBadRequest("Finish Current Episode is unavailable because remaining runtime could not be determined.")
		}
		dur := time.Duration(math.Ceil(remSec))*time.Second + 10*time.Minute
		if dur < 5*time.Minute {
			dur = 5 * time.Minute
		}
		if dur > maxFinishItemDuration {
			dur = maxFinishItemDuration
		}
		maxEndAt = now.Add(dur)
	} else {
		return store.FinishCurrentItemException{}, errBadRequest("Finish Current Episode requires a known runtime or finite max_end_at.")
	}

	if !maxEndAt.After(now) {
		return store.FinishCurrentItemException{}, errBadRequest("max_end_at must be in the future.")
	}
	if maxEndAt.Sub(now) > maxFinishItemDuration {
		return store.FinishCurrentItemException{}, errBadRequest("Finish Current Episode ceiling cannot exceed 4 hours.")
	}

	profName := ""
	if matchedProf != nil {
		profName = strings.TrimSpace(matchedProf.Name)
	}
	if profName == "" {
		profName = member.Username
	}
	actor := strings.TrimSpace(viewer.UserName)
	if actor == "" {
		actor = "Bin Manager"
	}

	exc := store.FinishCurrentItemException{
		ID:                store.NewFinishExceptionID(),
		OperationID:       opID,
		BinID:             binID,
		UserID:            member.NumericID(),
		Username:          member.Username,
		ProfileID:         pid,
		ProfileName:       profName,
		MediaItemID:       mediaItemID,
		MediaTitle:        mediaTitle,
		SessionID:         sessionID,
		DeviceID:          deviceID,
		PlaybackLineageID: lineageID,
		Status:            store.FinishExceptionStatusActive,
		GrantedByUserID:   viewer.UserID,
		GrantedByUsername: actor,
		GrantedAt:         now,
		MaxEndAt:          maxEndAt,
	}

	// Persist durably BEFORE returning 200!
	if _, err := st.UpdateBin(binID, func(b *store.Bin) error {
		b.FinishExceptions = append([]store.FinishCurrentItemException{exc}, b.FinishExceptions...)
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrBinNotFound) {
			return store.FinishCurrentItemException{}, errNotFound("Bin not found.")
		}
		return store.FinishCurrentItemException{}, err
	}

	titleLabel := mediaTitle
	if titleLabel == "" {
		titleLabel = mediaItemID
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   opID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: actor,
		Action:        "finish_exception.create",
		Target:        profName,
		Detail:        fmt.Sprintf("Allowed %s to finish %q (hard ceiling %s)", profName, titleLabel, maxEndAt.UTC().Format(time.RFC3339)),
	})

	return exc, nil
}

func (s *Service) RevokeFinishCurrentItemException(ctx context.Context, binID, excID string, viewer Viewer) (store.FinishCurrentItemException, error) {
	excID = strings.TrimSpace(excID)
	if excID == "" {
		return store.FinishCurrentItemException{}, errBadRequest("Exception ID is required.")
	}
	unlock := s.lockBin(binID)
	defer unlock()

	st, _, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.FinishCurrentItemException{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return store.FinishCurrentItemException{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Finish current item exceptions"); err != nil {
		return store.FinishCurrentItemException{}, err
	}
	defer s.invalidateReadCache()

	now := s.now().UTC()
	var revoked store.FinishCurrentItemException
	_, err = st.UpdateBin(binID, func(b *store.Bin) error {
		for i := range b.FinishExceptions {
			if b.FinishExceptions[i].ID != excID {
				continue
			}
			if b.FinishExceptions[i].Status == store.FinishExceptionStatusActive {
				ts := now
				b.FinishExceptions[i].Status = store.FinishExceptionStatusRevoked
				b.FinishExceptions[i].RevokedAt = &ts
				b.FinishExceptions[i].RevokedByUsername = viewer.UserName
			}
			revoked = b.FinishExceptions[i]
			return nil
		}
		return store.ErrFinishExceptionNotFound
	})
	if err != nil {
		if errors.Is(err, store.ErrFinishExceptionNotFound) {
			return store.FinishCurrentItemException{}, errNotFound("Finish-item exception not found.")
		}
		return store.FinishCurrentItemException{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   revoked.OperationID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "finish_exception.revoke",
		Target:        revoked.ProfileName,
		Detail:        fmt.Sprintf("Revoked finish-current-item exception for %s", revoked.ProfileName),
	})
	return revoked, nil
}

// --- HH-09: Movie Night Preview, Create & Compensating Cancel ---

func resolveMovieNightEndTime(now time.Time, endsAtRaw string, durationMinutes int, terms ...store.TerminologyTerms) (time.Time, error) {
	t := resolveTermsOrDefault(terms...)
	if strings.TrimSpace(endsAtRaw) != "" {
		parsed, err := parseRFC3339Time(endsAtRaw)
		if err != nil {
			return time.Time{}, errBadRequest("ends_at must be a valid RFC3339 timestamp.")
		}
		endsAt := parsed.UTC()
		if !endsAt.After(now) {
			return time.Time{}, errBadRequest("ends_at must be in the future.")
		}
		if endsAt.Sub(now) > maxMovieNightDuration {
			return time.Time{}, errBadRequest(fmt.Sprintf("%s cannot exceed 6 hours.", t.GroupWatchPass))
		}
		return endsAt, nil
	}
	mins := durationMinutes
	if mins == 0 {
		mins = 150
	}
	if mins < 15 || mins > int(maxMovieNightDuration.Minutes()) {
		return time.Time{}, errBadRequest("duration_minutes must be between 15 and 360 minutes.")
	}
	return now.Add(time.Duration(mins) * time.Minute), nil
}

func (s *Service) PreviewMovieNight(ctx context.Context, binID string, viewer Viewer, in MovieNightPreviewInput) (MovieNightPreviewResult, error) {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, false)
	if err != nil {
		return MovieNightPreviewResult{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCatalogRead, "Group watch pass preview"); err != nil {
		return MovieNightPreviewResult{}, err
	}
	terms := s.currentTerms()

	if len(in.Targets) == 0 {
		return MovieNightPreviewResult{}, errBadRequest(fmt.Sprintf("Select at least one %s member or profile for the %s.", terms.GroupSingular, terms.GroupWatchPass))
	}

	now := s.now().UTC()
	endsAt, err := resolveMovieNightEndTime(now, in.EndsAt, in.DurationMinutes, terms)
	if err != nil {
		return MovieNightPreviewResult{}, err
	}

	// Validate authoritative title via Silo catalog (Wave 1 F04 — never trust forged client metadata!).
	authItem, err := s.resolveAuthoritativeBinTitle(ctx, cl, scope, viewer.UserID, viewer.ProfileID, in.MediaItemID, in.TitleHint)
	if err != nil {
		return MovieNightPreviewResult{}, err
	}
	authTitle := formatAuthoritativeCatalogTitle(authItem)
	authRating := strings.TrimSpace(authItem.ContentRating)

	rules := st.ListTimeRules(scope.bin.ID)
	tz := householdDefaultTimezone(rules)
	loc := loadRuleLocation(tz)
	endsLabel := formatTransitionLabel(endsAt, now, loc)

	var sessions []siloclient.PlaybackSession
	var sessErr error
	if s.hasSessionsSummaryScope(ctx) {
		sessions, _, sessErr = s.listSessionsByScope(ctx, cl)
	} else {
		sessErr = errors.New("sessions summary scope not granted")
	}
	sessionsOK := sessErr == nil
	liveSec := s.snapshotLiveSessions()
	loader := s.newHistoryLoader(ctx, cl)
	baseRuleEvals := make([]ruleEval, 0, len(rules))
	for _, r := range rules {
		if r.Enabled {
			baseRuleEvals = append(baseRuleEvals, s.evaluateRuleWithOptions(ctx, r, scope, sessions, liveSec, loader, now, false))
		}
	}
	sessStats := computeHouseholdSessionStats(scope, sessions)

	profilesByUser := make(map[int][]siloclient.UserProfile)
	seen := make(map[string]bool, len(in.Targets))
	recPreviews := make([]MovieNightRecipientPreview, 0, len(in.Targets))
	includedNames := make([]string, 0, len(in.Targets))

	for _, t := range in.Targets {
		pid := strings.TrimSpace(t.ProfileID)
		key := store.PersonTargetKey(t.UserID, pid)
		if seen[key] {
			continue
		}
		seen[key] = true

		member, mErr := scope.assertMemberInBin(t.UserID)
		if mErr != nil {
			recPreviews = append(recPreviews, MovieNightRecipientPreview{
				UserID:           t.UserID,
				ProfileID:        pid,
				DisplayName:      fmt.Sprintf("Member #%d", t.UserID),
				Included:         false,
				IneligibleReason: "This account does not belong to this Bin.",
			})
			continue
		}

		profs, loaded := profilesByUser[t.UserID]
		if !loaded {
			if pList, pErr := cl.ListUserProfiles(ctx, t.UserID); pErr == nil {
				profs = pList
			}
			profilesByUser[t.UserID] = profs
		}

		var matchedProf *siloclient.UserProfile
		if pid != "" {
			for i := range profs {
				if profs[i].ID == pid {
					cp := profs[i]
					matchedProf = &cp
					break
				}
			}
			if matchedProf == nil {
				recPreviews = append(recPreviews, MovieNightRecipientPreview{
					UserID:           t.UserID,
					Username:         member.Username,
					ProfileID:        pid,
					DisplayName:      member.Username,
					Included:         false,
					IneligibleReason: "Selected profile does not belong to this member.",
				})
				continue
			}
		} else if len(profs) == 1 {
			cp := profs[0]
			matchedProf = &cp
		}

		displayName := member.Username
		profName := ""
		isChild := false
		if matchedProf != nil {
			profName = matchedProf.Name
			if profName != "" {
				displayName = profName
			}
			isChild = matchedProf.IsChild
		}

		if !member.Enabled {
			recPreviews = append(recPreviews, MovieNightRecipientPreview{
				UserID:           t.UserID,
				Username:         member.Username,
				ProfileID:        pid,
				ProfileName:      profName,
				DisplayName:      displayName,
				IsChild:          isChild,
				Included:         false,
				IneligibleReason: fmt.Sprintf("Account is disabled and cannot be included in a %s.", terms.GroupWatchPass),
			})
			continue
		}
		if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), matchedProf) {
			recPreviews = append(recPreviews, MovieNightRecipientPreview{
				UserID:           t.UserID,
				Username:         member.Username,
				ProfileID:        pid,
				ProfileName:      profName,
				DisplayName:      displayName,
				IsChild:          isChild,
				Included:         false,
				IneligibleReason: fmt.Sprintf("Protected %s profiles cannot be modified by another manager.", terms.ManagerRole),
			})
			continue
		}
		if _, frozen := activePersonFreeze(scope.bin, member.NumericID(), pid, now); frozen {
			recPreviews = append(recPreviews, MovieNightRecipientPreview{
				UserID:           t.UserID,
				Username:         member.Username,
				ProfileID:        pid,
				ProfileName:      profName,
				DisplayName:      displayName,
				IsChild:          isChild,
				Included:         false,
				IneligibleReason: "Playback is explicitly paused right now; end the pause first.",
			})
			continue
		}

		// Evaluate time restriction being relaxed
		applicable := make([]ruleEval, 0, len(baseRuleEvals))
		for _, ev := range baseRuleEvals {
			if !ruleMatchesTarget(ev.rule, scope, member.NumericID(), pid) {
				continue
			}
			withExc := applyRoutineExceptionsToRuleEval(ev, scope.bin, member.NumericID(), pid, now)
			applicable = append(applicable, applyPersonBonusToRuleEval(withExc, scope.bin, member.NumericID(), pid))
		}
		eff := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
			Bin:                 scope.bin,
			ParentGroup:         scope.parent,
			Member:              member,
			ProfileID:           pid,
			ApplicableRules:     applicable,
			FallbackTimezone:    tz,
			PoolActiveStreams:   sessStats.poolActiveStreams,
			MemberActiveStreams: sessStats.memberActiveStreams[member.NumericID()],
			SessionsAvailable:   sessionsOK,
			Freshness:           PolicyFreshnessLive,
			Now:                 now,
			Terms:               &terms,
		})

		timeEffect := fmt.Sprintf("Allows %q past %s and daily limits until %s", authTitle, terms.Schedules, endsLabel)
		if len(applicable) == 0 {
			timeEffect = "No time rules apply to this person"
		} else if eff.ReasonCode == PolicyReasonBedtime {
			timeEffect = fmt.Sprintf("Relaxes %s for %q only until %s", terms.Schedules, authTitle, endsLabel)
		} else if eff.ReasonCode == PolicyReasonDailyLimit || eff.ReasonCode == PolicyReasonWeekendLimit || eff.ReasonCode == PolicyReasonWeeklyLimit {
			timeEffect = fmt.Sprintf("Relaxes watch-time limit for %q only until %s", authTitle, endsLabel)
		}

		// Evaluate title rating & existing allowlist independently of time relaxation!
		needsUnlock := profileNeedsTitleUnlock(matchedProf, authRating)
		alreadyPermitted := !needsUnlock
		checkProfID := pid
		if checkProfID == "" && matchedProf != nil {
			checkProfID = strings.TrimSpace(matchedProf.ID)
		}
		if needsUnlock && checkProfID != "" && s.hasScope(ctx, siloclient.ScopeAdminUsersProfiles) {
			if allowedSet, supported, lErr := cl.ListProfileAllowedTitles(ctx, member.NumericID(), checkProfID); lErr == nil && supported && allowedSet[authItem.ContentID] {
				alreadyPermitted = true
				needsUnlock = false
			}
		}

		titleEffect := "Already within profile content rating"
		if alreadyPermitted && profileNeedsTitleUnlock(matchedProf, authRating) {
			titleEffect = fmt.Sprintf("Already permanently permitted on this profile (unchanged when the %s ends)", terms.GroupWatchPass)
		} else if needsUnlock {
			if in.UnlockTitle {
				titleEffect = fmt.Sprintf("Will temporarily unlock %q (%s) until %s", authTitle, authRating, endsLabel)
			} else {
				titleEffect = fmt.Sprintf("Rating %s exceeds profile cap; enable 'Also unlock title' to grant temporary title access", authRating)
			}
		}

		includedNames = append(includedNames, displayName)
		recPreviews = append(recPreviews, MovieNightRecipientPreview{
			UserID:            member.NumericID(),
			Username:          member.Username,
			ProfileID:         pid,
			ProfileName:       profName,
			DisplayName:       displayName,
			IsChild:           isChild,
			Included:          true,
			TimeRestriction:   timeEffect,
			NeedsTitleUnlock:  needsUnlock,
			AlreadyPermitted:  alreadyPermitted,
			TitleAccessEffect: titleEffect,
		})
	}

	summary := fmt.Sprintf("Allow %q for %s until %s", authTitle, formatPeopleList(includedNames), endsLabel)
	distinction := "Applies ONLY to this title and the selected members until the end time. Next-item autoplay, unselected profiles, and permanent schedules remain untouched."
	if !in.UnlockTitle {
		distinction += " Content ratings are NOT changed unless you also enable title unlock."
	}

	return MovieNightPreviewResult{
		MediaItemID:     authItem.ContentID,
		MediaTitle:      authTitle,
		MediaType:       strings.TrimSpace(authItem.Type),
		ContentRating:   authRating,
		EndsAt:          endsAt,
		EndsAtLabel:     endsLabel,
		Timezone:        tz,
		UnlockTitle:     in.UnlockTitle,
		Summary:         summary,
		DistinctionNote: distinction,
		Recipients:      recPreviews,
	}, nil
}

func (s *Service) CreateMovieNight(ctx context.Context, binID string, viewer Viewer, in MovieNightCreateInput) (store.MovieNightEvent, error) {
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.MovieNightEvent{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return store.MovieNightEvent{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCatalogRead, "Group watch pass"); err != nil {
		return store.MovieNightEvent{}, err
	}
	if in.UnlockTitle {
		if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Title unlock passes"); err != nil {
			return store.MovieNightEvent{}, err
		}
	}
	defer s.invalidateReadCache()
	terms := s.currentTerms()

	if len(in.Targets) == 0 {
		return store.MovieNightEvent{}, errBadRequest(fmt.Sprintf("Select at least one %s member or profile for the %s.", terms.GroupSingular, terms.GroupWatchPass))
	}

	now := s.now().UTC()
	opID := strings.TrimSpace(in.OperationID)
	if opID == "" {
		opID = strings.TrimSpace(in.IdempotencyKey)
	}
	if opID == "" {
		opID = store.NewOperationID()
	}

	// Idempotency check: duplicate submissions with the same operation/idempotency key return existing event.
	for _, existing := range scope.bin.MovieNights {
		if existing.OperationID != "" && existing.OperationID == opID {
			return existing, nil
		}
	}

	endsAt, err := resolveMovieNightEndTime(now, in.EndsAt, in.DurationMinutes, terms)
	if err != nil {
		return store.MovieNightEvent{}, err
	}

	// Authoritative title verification via Silo catalog (Wave 1 F04).
	authItem, err := s.resolveAuthoritativeBinTitle(ctx, cl, scope, viewer.UserID, viewer.ProfileID, in.MediaItemID, in.TitleHint)
	if err != nil {
		return store.MovieNightEvent{}, err
	}
	authTitle := formatAuthoritativeCatalogTitle(authItem)
	authRating := strings.TrimSpace(authItem.ContentRating)
	eventTitle := strings.TrimSpace(in.Title)
	if eventTitle == "" {
		eventTitle = fmt.Sprintf("%s: %s", terms.GroupWatchPass, authTitle)
	}
	if len([]rune(eventTitle)) > 120 {
		eventTitle = string([]rune(eventTitle)[:120])
	}

	eventID := store.NewMovieNightID()
	tz := householdDefaultTimezone(st.ListTimeRules(scope.bin.ID))
	actor := strings.TrimSpace(viewer.UserName)
	if actor == "" {
		actor = terms.ManagerRole
	}

	type resolvedMovieNightTarget struct {
		key         string
		member      siloclient.AdminUser
		pid         string
		matchedProf *siloclient.UserProfile
		profName    string
		displayName string
	}

	profilesByUser := make(map[int][]siloclient.UserProfile)
	seen := make(map[string]bool, len(in.Targets))
	resolvedTargets := make([]resolvedMovieNightTarget, 0, len(in.Targets))
	ratingBlocked := make([]string, 0)
	canCheckAllowedTitles := s.hasScope(ctx, siloclient.ScopeAdminUsersProfiles)

	// Pass 1: Validate every selected participant BEFORE mutating Silo or granting passes.
	for _, t := range in.Targets {
		pid := strings.TrimSpace(t.ProfileID)
		key := store.PersonTargetKey(t.UserID, pid)
		if seen[key] {
			continue
		}
		seen[key] = true

		member, mErr := scope.assertMemberInBin(t.UserID)
		if mErr != nil {
			return store.MovieNightEvent{}, mErr
		}
		if !member.Enabled {
			return store.MovieNightEvent{}, errBadRequest(fmt.Sprintf("%s's account is disabled and cannot be included in a %s.", member.Username, terms.GroupWatchPass))
		}

		profs, loaded := profilesByUser[t.UserID]
		if !loaded {
			if pList, pErr := cl.ListUserProfiles(ctx, t.UserID); pErr == nil {
				profs = pList
			}
			profilesByUser[t.UserID] = profs
		}

		var matchedProf *siloclient.UserProfile
		if pid != "" {
			for i := range profs {
				if profs[i].ID == pid {
					cp := profs[i]
					matchedProf = &cp
					break
				}
			}
			if matchedProf == nil {
				return store.MovieNightEvent{}, errBadRequest(fmt.Sprintf("Profile %q does not belong to %s.", pid, member.Username))
			}
		} else if len(profs) == 1 {
			cp := profs[0]
			matchedProf = &cp
		}

		if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), matchedProf) {
			return store.MovieNightEvent{}, errForbidden(fmt.Sprintf("You cannot include a protected %s's primary profile in a %s.", terms.ManagerRole, terms.GroupWatchPass))
		}

		profName := ""
		displayName := member.Username
		if matchedProf != nil {
			profName = strings.TrimSpace(matchedProf.Name)
			if profName != "" {
				displayName = profName
			}
		}

		// Block starting if any selected participant is restricted by content rating
		// unless they already have permanent title permission or unlock_title is enabled.
		if !in.UnlockTitle && profileNeedsTitleUnlock(matchedProf, authRating) {
			needsUnlock := true
			checkProfID := pid
			if checkProfID == "" && matchedProf != nil {
				checkProfID = strings.TrimSpace(matchedProf.ID)
			}
			if checkProfID != "" && canCheckAllowedTitles {
				if allowedSet, supported, lErr := cl.ListProfileAllowedTitles(ctx, member.NumericID(), checkProfID); lErr == nil && supported && allowedSet[authItem.ContentID] {
					needsUnlock = false
				}
			}
			if needsUnlock {
				capLabel := ""
				if matchedProf != nil && matchedProf.MaxContentRating != nil {
					capLabel = strings.TrimSpace(*matchedProf.MaxContentRating)
				}
				if capLabel != "" {
					ratingBlocked = append(ratingBlocked, fmt.Sprintf("%s (cap %s)", displayName, capLabel))
				} else {
					ratingBlocked = append(ratingBlocked, displayName)
				}
			}
		}

		resolvedTargets = append(resolvedTargets, resolvedMovieNightTarget{
			key:         key,
			member:      member,
			pid:         pid,
			matchedProf: matchedProf,
			profName:    profName,
			displayName: displayName,
		})
	}

	if len(ratingBlocked) > 0 {
		return store.MovieNightEvent{}, errBadRequest(fmt.Sprintf(
			"%s cannot watch %q (%s) due to profile content rating caps. Remove them or enable temporary title unlock.",
			formatPeopleList(ratingBlocked), authTitle, authRating,
		))
	}

	// Pass 2: Build recipient entries and grant temporary title passes only when opted in.
	recipients := make([]store.MovieNightRecipient, 0, len(resolvedTargets))
	for _, rt := range resolvedTargets {
		rec := store.MovieNightRecipient{
			UserID:        rt.member.NumericID(),
			Username:      rt.member.Username,
			ProfileID:     rt.pid,
			ProfileName:   rt.profName,
			DisplayName:   rt.displayName,
			TimeRelaxed:   true,
			TitleUnlocked: false,
			Status:        "active",
		}

		// Explicit opt-in ONLY: grant separate title_unlock TimedPass when unlock_title == true.
		// Reuses createBinTimedPassWithOptionsLocked which preserves PreExistingAllowed (F09)!
		if in.UnlockTitle {
			passProfID := rt.pid
			if passProfID == "" && rt.matchedProf != nil {
				passProfID = strings.TrimSpace(rt.matchedProf.ID)
			}
			if passProfID != "" {
				passView, pErr := s.createBinTimedPassWithOptionsLocked(ctx, st, cl, scope, viewer, TimedPassCreateInput{
					UserID:      rt.member.NumericID(),
					ProfileID:   passProfID,
					Kind:        "title_unlock",
					Label:       fmt.Sprintf("%s: %s", terms.GroupWatchPass, authTitle),
					Reason:      fmt.Sprintf("%s (%s)", terms.GroupWatchPass, eventTitle),
					ExpiresAt:   endsAt.UTC().Format(time.RFC3339),
					TitleID:     authItem.ContentID,
					TitleName:   authTitle,
					TitleRating: authRating,
				}, timedPassCreateOptions{
					OperationID: fmt.Sprintf("mvn:%s:%s", eventID, rt.key),
				})
				if pErr != nil {
					rec.Error = pErr.Error()
				} else {
					rec.TitleUnlocked = true
					rec.TimedPassID = passView.ID
				}
			}
		}

		recipients = append(recipients, rec)
	}

	event := store.MovieNightEvent{
		ID:                eventID,
		OperationID:       opID,
		BinID:             binID,
		Title:             eventTitle,
		MediaItemID:       authItem.ContentID,
		MediaTitle:        authTitle,
		MediaType:         strings.TrimSpace(authItem.Type),
		ContentRating:     authRating,
		UnlockTitle:       in.UnlockTitle,
		Timezone:          tz,
		StartsAt:          now,
		EndsAt:            endsAt,
		Status:            store.MovieNightStatusActive,
		Recipients:        recipients,
		CreatedByUserID:   viewer.UserID,
		CreatedByUsername: actor,
		CreatedAt:         now,
	}

	if _, err := st.UpdateBin(binID, func(b *store.Bin) error {
		b.MovieNights = append([]store.MovieNightEvent{event}, b.MovieNights...)
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrBinNotFound) {
			return store.MovieNightEvent{}, errNotFound("Bin not found.")
		}
		return store.MovieNightEvent{}, err
	}

	names := make([]string, 0, len(recipients))
	for _, r := range recipients {
		names = append(names, r.DisplayName)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   opID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: actor,
		Action:        "movie_night.start",
		Target:        authTitle,
		Detail:        fmt.Sprintf("Started %s %q for %s until %s (unlock_title=%v)", terms.GroupWatchPass, authTitle, formatPeopleList(names), endsAt.UTC().Format(time.RFC3339), in.UnlockTitle),
	})

	return event, nil
}

func (s *Service) CancelMovieNight(ctx context.Context, binID, eventID string, viewer Viewer) (store.MovieNightEvent, error) {
	terms := s.currentTerms()
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return store.MovieNightEvent{}, errBadRequest(fmt.Sprintf("%s ID is required.", terms.GroupWatchPass))
	}
	unlock := s.lockBin(binID)
	defer unlock()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.MovieNightEvent{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return store.MovieNightEvent{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	defer s.invalidateReadCache()

	var targetEvent *store.MovieNightEvent
	for i := range scope.bin.MovieNights {
		if scope.bin.MovieNights[i].ID == eventID {
			cp := scope.bin.MovieNights[i]
			targetEvent = &cp
			break
		}
	}
	if targetEvent == nil {
		return store.MovieNightEvent{}, errNotFound("Watch Pass not found.")
	}
	if targetEvent.Status != store.MovieNightStatusActive {
		return *targetEvent, nil
	}

	// Compensating cancel: revoke ONLY the TimedPasses explicitly created by THIS
	// Movie Night event! revertTimedPass automatically respects PreExistingAllowed
	// so pre-existing permanent title grants are NEVER removed!
	binGroups := make([]siloclient.AccessGroup, 0, 1+len(scope.subGroups))
	binGroups = append(binGroups, scope.parent)
	binGroups = append(binGroups, scope.subGroups...)

	passRevertErrs := make(map[string]string)
	for _, rec := range targetEvent.Recipients {
		if strings.TrimSpace(rec.TimedPassID) == "" {
			continue
		}
		pass, pErr := st.GetTimedPass(rec.TimedPassID)
		if pErr != nil || pass.BinID != binID || !store.IsLiveTimedPassStatus(pass.Status) {
			continue
		}
		if _, rErr := s.revertTimedPass(ctx, st, cl, pass, "revoked", viewer.UserID, viewer.UserName, binGroups); rErr != nil {
			passRevertErrs[rec.TimedPassID] = rErr.Error()
		}
	}

	now := s.now().UTC()
	var saved store.MovieNightEvent
	_, err = st.UpdateBin(binID, func(b *store.Bin) error {
		for i := range b.MovieNights {
			if b.MovieNights[i].ID != eventID {
				continue
			}
			ts := now
			b.MovieNights[i].Status = store.MovieNightStatusCancelled
			b.MovieNights[i].EndedAt = &ts
			b.MovieNights[i].EndedByUsername = viewer.UserName
			for ri := range b.MovieNights[i].Recipients {
				r := &b.MovieNights[i].Recipients[ri]
				if rErr, failed := passRevertErrs[r.TimedPassID]; failed {
					r.Error = rErr
				} else {
					r.Status = "revoked"
				}
			}
			saved = b.MovieNights[i]
			return nil
		}
		return store.ErrMovieNightNotFound
	})
	if err != nil {
		if errors.Is(err, store.ErrMovieNightNotFound) {
			return store.MovieNightEvent{}, errNotFound("Watch Pass not found.")
		}
		return store.MovieNightEvent{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   saved.OperationID,
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "movie_night.cancel",
		Target:        saved.MediaTitle,
		Detail:        fmt.Sprintf("Ended %s %q early and reverted its temporary exceptions", terms.GroupWatchPass, saved.MediaTitle),
	})

	return saved, nil
}

func (s *Service) ListMovieNights(ctx context.Context, binID string, viewer Viewer) ([]store.MovieNightEvent, error) {
	_, _, scope, err := s.authorizeHelper(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(scope.bin.MovieNights)
	if out == nil {
		out = []store.MovieNightEvent{}
	}
	return out, nil
}
