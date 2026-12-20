package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- Bin Libraries ---

type BinLibrary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func (s *Service) ListBinLibraries(ctx context.Context, binID string, viewer Viewer) ([]BinLibrary, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	return s.listBinLibrariesWithScope(ctx, cl, scope, viewer), nil
}

func (s *Service) listBinLibrariesWithScope(ctx context.Context, cl *siloclient.Client, scope *binScope, viewer Viewer) []BinLibrary {
	parentAllowed := make(map[string]bool, len(scope.parent.LibraryIDs))
	for _, id := range scope.parent.LibraryIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			parentAllowed[trimmed] = true
		}
	}

	libsByID := make(map[string]BinLibrary)
	haveAllParent := func() bool {
		if len(parentAllowed) == 0 {
			return len(libsByID) > 0
		}
		for id := range parentAllowed {
			if _, ok := libsByID[id]; !ok {
				return false
			}
		}
		return true
	}

	addFromProfile := func(uid int, pid string) {
		if uid <= 0 || strings.TrimSpace(pid) == "" {
			return
		}
		pls, err := cl.ListProfileLibraries(ctx, uid, pid, true)
		if err != nil {
			return
		}
		for _, pl := range pls {
			id := strings.TrimSpace(pl.ID)
			if id == "" {
				continue
			}
			if len(parentAllowed) > 0 && !parentAllowed[id] {
				continue
			}
			if _, exists := libsByID[id]; !exists {
				name := strings.TrimSpace(pl.Name)
				if name == "" {
					name = "Library " + id
				}
				typ := strings.TrimSpace(pl.Type)
				if typ == "" {
					typ = "library"
				}
				libsByID[id] = BinLibrary{ID: id, Name: name, Type: typ}
			}
		}
	}

	triedUsers := make(map[int]bool)
	tryUser := func(uid int, hintProfileID string) {
		if uid <= 0 || triedUsers[uid] {
			return
		}
		triedUsers[uid] = true
		pid := strings.TrimSpace(hintProfileID)
		if pid == "" {
			profs, err := cl.ListUserProfiles(ctx, uid)
			if err != nil || len(profs) == 0 {
				return
			}
			pid = primaryProfileID(profs)
		}
		addFromProfile(uid, pid)
	}

	// 1. Prefer members directly in the parent Bin group with no explicit library override.
	parentID := scope.parent.NumericID()
	for _, m := range scope.members {
		if haveAllParent() {
			break
		}
		if m.NumericGroupID() == parentID && len(m.LibraryIDs) == 0 {
			tryUser(m.NumericID(), "")
		}
	}
	// 2. Try the viewer (Bin Manager or Server Admin).
	if !haveAllParent() && viewer.UserID > 0 && (viewer.Admin || scope.memberIDSet[viewer.UserID]) {
		tryUser(viewer.UserID, viewer.ProfileID)
	}
	// 3. Try any remaining Bin members.
	for _, m := range scope.members {
		if haveAllParent() {
			break
		}
		tryUser(m.NumericID(), "")
	}

	// Ensure every explicit parent Bin library ID is present even if lookup failed.
	for _, rawID := range scope.parent.LibraryIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, ok := libsByID[id]; !ok {
			libsByID[id] = BinLibrary{ID: id, Name: "Library " + id, Type: "library"}
		}
	}

	out := make([]BinLibrary, 0, len(libsByID))
	for _, lib := range libsByID {
		out = append(out, lib)
	}
	sort.Slice(out, func(i, j int) bool {
		li := strings.ToLower(out[i].Name)
		lj := strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// --- Timed Passes (Title Unlocks & Temporary Policy/Library Boosts) ---

type TimedPassCreateInput struct {
	UserID        int                         `json:"user_id"`
	ProfileID     string                      `json:"profile_id,omitempty"`
	Kind          string                      `json:"kind"` // "title_unlock" | "policy_boost"
	Label         string                      `json:"label,omitempty"`
	Reason        string                      `json:"reason,omitempty"`
	DurationHours float64                     `json:"duration_hours,omitempty"` // default 24; supports 0.25..720
	ExpiresAt     string                      `json:"expires_at,omitempty"`     // optional RFC3339 override
	TitleID       string                      `json:"title_id,omitempty"`
	TitleName     string                      `json:"title_name,omitempty"`
	TitleRating   string                      `json:"title_rating,omitempty"`
	Overrides     store.TimedPassOverrideSpec `json:"overrides,omitempty"`
}

const (
	TimedPassEffectiveStateApplying     = "applying"
	TimedPassEffectiveStateActive       = "active"
	TimedPassEffectiveStateExpired      = "expired"
	TimedPassEffectiveStateRevoked      = "revoked"
	TimedPassEffectiveStateRevertFailed = "revert_failed"
	TimedPassEffectiveStateDetached     = "detached"
	TimedPassEffectiveStateFailed       = "failed"
)

type TimedPassView struct {
	store.TimedPass
	PreviousSnapshot   *struct{} `json:"previous_snapshot,omitempty"`
	RemainingSeconds   int       `json:"remaining_seconds"`
	IsActive           bool      `json:"is_active"`
	EffectiveState     string    `json:"effective_state"` // "applying" | "active" | "expired" | "revoked" | "revert_failed" | "detached" | "failed"
	StateLabel         string    `json:"state_label"`
	ActorUsername      string    `json:"actor_username"`
	TargetDisplayName  string    `json:"target_display_name"`
	TargetScopeKind    string    `json:"target_scope_kind"`  // "profile" | "account"
	TargetScopeLabel   string    `json:"target_scope_label"` // e.g. "Emma's profile only" | "Alex's whole account"
	CanRetryRevert     bool      `json:"can_retry_revert"`
	HasSupersededEdits bool      `json:"has_superseded_edits"`
	SupersededSummary  string    `json:"superseded_summary,omitempty"`
}

type TimedPassPreview struct {
	Kind               string   `json:"kind"`
	TargetUserID       int      `json:"target_user_id"`
	TargetUsername     string   `json:"target_username"`
	TargetProfileID    string   `json:"target_profile_id,omitempty"`
	TargetProfileName  string   `json:"target_profile_name,omitempty"`
	TargetDisplayName  string   `json:"target_display_name"`
	TargetScopeKind    string   `json:"target_scope_kind"`  // "profile" | "account"
	TargetScopeLabel   string   `json:"target_scope_label"` // e.g. "Emma's profile only" | "Alex's whole account"
	ExpiresAt          string   `json:"expires_at"`
	ExpiresAtLabel     string   `json:"expires_at_label"`
	Timezone           string   `json:"timezone"`
	SummaryLine        string   `json:"summary_line"`
	BeforeSummary      string   `json:"before_summary"`
	AfterSummary       string   `json:"after_summary"`
	DistinctionNote    string   `json:"distinction_note"`
	Warnings           []string `json:"warnings,omitempty"`
	WillClampToCeiling bool     `json:"will_clamp_to_ceiling,omitempty"`
	AlreadyPermitted   bool     `json:"already_permitted,omitempty"`
}

func humanizePolicyFieldName(field string) string {
	switch strings.ToLower(strings.TrimSpace(field)) {
	case "library_ids":
		return "library access"
	case "transcode_allowed":
		return "transcoding"
	case "download_allowed":
		return "offline downloads"
	case "requests_allowed":
		return "media requests"
	case "max_streams":
		return "stream limit"
	case "max_transcodes":
		return "transcode limit"
	case "stream_priority":
		return "stream priority"
	case "max_playback_quality":
		return "playback quality"
	case "access_group_id":
		return "Sub-Bin assignment"
	default:
		return strings.ReplaceAll(strings.TrimSpace(field), "_", " ")
	}
}

func summarizeSupersededFields(p store.TimedPass) (bool, string) {
	seen := make(map[string]bool)
	names := make([]string, 0)
	for _, f := range append(slices.Clone(p.RevertConflicts), p.SupersededFields...) {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		names = append(names, humanizePolicyFieldName(f))
	}
	if len(names) == 0 {
		return false, ""
	}
	return true, "Permanent edits preserved for " + strings.Join(names, ", ")
}

func toTimedPassView(p store.TimedPass, now time.Time) TimedPassView {
	hasRevertErr := strings.TrimSpace(p.RevertError) != ""
	liveStatus := store.IsLiveTimedPassStatus(p.Status)
	isActive := liveStatus && now.Before(p.ExpiresAt) && !hasRevertErr && !p.Detached
	rem := 0
	if isActive {
		rem = int(math.Ceil(p.ExpiresAt.Sub(now).Seconds()))
		if rem < 0 {
			rem = 0
		}
	}

	hasSuperseded, supersededSummary := summarizeSupersededFields(p)

	effectiveState := p.Status
	stateLabel := ""
	canRetryRevert := false

	switch {
	case p.Detached:
		effectiveState = TimedPassEffectiveStateDetached
		if hasRevertErr {
			stateLabel = "Detached · Rollback pending"
		} else {
			stateLabel = "Detached"
		}
	case hasRevertErr && (liveStatus || p.RevertedAt == nil):
		effectiveState = TimedPassEffectiveStateRevertFailed
		stateLabel = "Needs attention · Rollback pending"
		canRetryRevert = true
	case p.Status == store.TimedPassStatusApplying:
		effectiveState = TimedPassEffectiveStateApplying
		if !now.Before(p.ExpiresAt) {
			effectiveState = TimedPassEffectiveStateRevertFailed
			stateLabel = "Needs attention · Rollback pending"
			canRetryRevert = true
		} else {
			stateLabel = "Applying"
		}
	case p.Status == store.TimedPassStatusActive && now.Before(p.ExpiresAt):
		effectiveState = TimedPassEffectiveStateActive
		stateLabel = "Active"
	case p.Status == store.TimedPassStatusActive && !now.Before(p.ExpiresAt):
		effectiveState = TimedPassEffectiveStateRevertFailed
		stateLabel = "Needs attention · Rollback pending"
		canRetryRevert = true
	case p.Status == store.TimedPassStatusExpired:
		effectiveState = TimedPassEffectiveStateExpired
		if hasSuperseded {
			stateLabel = "Expired (some fields kept permanent edits)"
		} else {
			stateLabel = "Expired & reverted"
		}
	case p.Status == store.TimedPassStatusRevoked:
		effectiveState = TimedPassEffectiveStateRevoked
		if hasSuperseded {
			stateLabel = "Revoked (some fields kept permanent edits)"
		} else {
			stateLabel = "Revoked & reverted"
		}
	case p.Status == store.TimedPassStatusFailed:
		effectiveState = TimedPassEffectiveStateFailed
		stateLabel = "Failed"
	default:
		stateLabel = strings.TrimSpace(p.Status)
		if stateLabel == "" {
			stateLabel = "Unknown"
		}
	}

	targetDisplay := strings.TrimSpace(p.Username)
	targetScopeKind := "account"
	targetScopeLabel := fmt.Sprintf("%s's whole account", targetDisplay)
	if p.Kind == "title_unlock" || strings.TrimSpace(p.ProfileID) != "" {
		targetScopeKind = "profile"
		profLabel := strings.TrimSpace(p.ProfileName)
		if profLabel == "" {
			profLabel = targetDisplay
		}
		targetDisplay = profLabel
		targetScopeLabel = fmt.Sprintf("%s's profile only", profLabel)
	}
	actor := strings.TrimSpace(p.CreatedByName)
	if actor == "" {
		actor = "Bin Manager"
	}

	p.PreviousSnapshot = store.TimedPassSnapshot{}
	return TimedPassView{
		TimedPass:          p,
		RemainingSeconds:   rem,
		IsActive:           isActive,
		EffectiveState:     effectiveState,
		StateLabel:         stateLabel,
		ActorUsername:      actor,
		TargetDisplayName:  targetDisplay,
		TargetScopeKind:    targetScopeKind,
		TargetScopeLabel:   targetScopeLabel,
		CanRetryRevert:     canRetryRevert,
		HasSupersededEdits: hasSuperseded,
		SupersededSummary:  supersededSummary,
	}
}

func formatPassDuration(d time.Duration) string {
	totalMin := int(math.Round(d.Minutes()))
	if totalMin < 1 {
		totalMin = 1
	}
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	if totalMin%(24*60) == 0 && totalMin >= 48*60 {
		return fmt.Sprintf("%dd", totalMin/(24*60))
	}
	h := totalMin / 60
	m := totalMin % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func cloneBoolP(v *bool) *bool {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneIntP(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneStrP(v *string) *string {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func (s *Service) ListBinTimedPasses(ctx context.Context, binID string, viewer Viewer) ([]TimedPassView, error) {
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	cutoff := now.Add(-14 * 24 * time.Hour)

	all := st.ListTimedPasses(scope.bin.ID)
	active := make([]store.TimedPass, 0)
	past := make([]store.TimedPass, 0)
	for _, p := range all {
		hasRevertErr := strings.TrimSpace(p.RevertError) != ""
		if p.Detached {
			ref := p.ExpiresAt
			if p.RevertedAt != nil {
				ref = *p.RevertedAt
			}
			if ref.IsZero() {
				ref = p.CreatedAt
			}
			if hasRevertErr || !ref.Before(cutoff) {
				past = append(past, p)
			}
			continue
		}
		if store.IsLiveTimedPassStatus(p.Status) || hasRevertErr {
			active = append(active, p)
			continue
		}
		ref := p.ExpiresAt
		if p.RevertedAt != nil {
			ref = *p.RevertedAt
		}
		if ref.IsZero() {
			ref = p.CreatedAt
		}
		if !ref.Before(cutoff) {
			past = append(past, p)
		}
	}

	sort.Slice(active, func(i, j int) bool {
		if active[i].ExpiresAt.Equal(active[j].ExpiresAt) {
			return active[i].CreatedAt.Before(active[j].CreatedAt)
		}
		return active[i].ExpiresAt.Before(active[j].ExpiresAt)
	})
	sort.Slice(past, func(i, j int) bool {
		ti := past[i].ExpiresAt
		if past[i].RevertedAt != nil {
			ti = *past[i].RevertedAt
		}
		tj := past[j].ExpiresAt
		if past[j].RevertedAt != nil {
			tj = *past[j].RevertedAt
		}
		if ti.Equal(tj) {
			return past[i].CreatedAt.After(past[j].CreatedAt)
		}
		return ti.After(tj)
	})

	out := make([]TimedPassView, 0, len(active)+len(past))
	for _, p := range active {
		out = append(out, toTimedPassView(p, now))
	}
	for _, p := range past {
		out = append(out, toTimedPassView(p, now))
	}
	return out, nil
}

func (s *Service) CreateBinTimedPass(ctx context.Context, binID string, viewer Viewer, in TimedPassCreateInput) (TimedPassView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return TimedPassView{}, err
	}
	defer s.invalidateReadCache()
	return s.createBinTimedPassLocked(ctx, st, cl, scope, viewer, in)
}

type timedPassCreateOptions struct {
	AskID       string
	OperationID string
	CommitFn    func(activePass store.TimedPass) (store.TimedPass, error)
}

func isDeterministicClientRejection(err error) bool {
	var apiErr *siloclient.APIError
	return errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500
}

func (s *Service) createBinTimedPassLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	viewer Viewer,
	in TimedPassCreateInput,
) (TimedPassView, error) {
	return s.createBinTimedPassWithOptionsLocked(ctx, st, cl, scope, viewer, in, timedPassCreateOptions{})
}

func (s *Service) createBinTimedPassWithOptionsLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	viewer Viewer,
	in TimedPassCreateInput,
	opts timedPassCreateOptions,
) (TimedPassView, error) {
	now := s.now().UTC()

	// Idempotent reconciliation when invoked with an AskID or OperationID (e.g., ask retry).
	var existingPass *store.TimedPass
	if opts.AskID != "" {
		if ep, ok := st.FindTimedPassByAskID(opts.AskID); ok {
			existingPass = &ep
		}
	}
	if existingPass == nil && opts.OperationID != "" {
		if ep, ok := st.FindTimedPassByOperationID(opts.OperationID); ok {
			existingPass = &ep
		}
	}
	if existingPass != nil {
		ep := *existingPass
		if ep.Status == store.TimedPassStatusApplying && ep.Kind == "title_unlock" {
			alreadyAllowed := ep.PreExistingAllowed
			if !alreadyAllowed {
				if allowedSet, supported, listErr := cl.ListProfileAllowedTitles(ctx, ep.UserID, ep.ProfileID); listErr == nil && supported && allowedSet[ep.TitleID] {
					alreadyAllowed = true
				}
			}
			if !alreadyAllowed {
				if err := cl.AllowProfileTitle(ctx, ep.UserID, ep.ProfileID, ep.TitleID, viewer.UserID); err != nil {
					return TimedPassView{}, err
				}
			}
			ep.Status = store.TimedPassStatusActive
		}
		var saved store.TimedPass
		var err error
		if opts.CommitFn != nil {
			saved, err = opts.CommitFn(ep)
		} else if ep.Status != existingPass.Status {
			saved, err = st.UpsertTimedPass(ep)
		} else {
			saved = ep
		}
		if err != nil {
			return TimedPassView{}, err
		}
		return toTimedPassView(saved, now), nil
	}

	member, err := scope.assertMemberInBin(in.UserID)
	if err != nil {
		return TimedPassView{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "title_unlock" {
		if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Title unlock passes"); err != nil {
			return TimedPassView{}, err
		}
	}
	if kind != "title_unlock" && !canMutateCoManager(viewer, scope.bin, member.NumericID()) {
		return TimedPassView{}, errForbidden("Only a server administrator can grant timed passes for another Bin Manager.")
	}

	var expiresAt time.Time
	if rawExp := strings.TrimSpace(in.ExpiresAt); rawExp != "" {
		parsed, err := parseRFC3339Time(rawExp)
		if err != nil {
			return TimedPassView{}, errBadRequest(fmt.Sprintf("Invalid expires_at %q (expected RFC3339).", rawExp))
		}
		parsed = parsed.UTC()
		if !parsed.After(now) {
			return TimedPassView{}, errBadRequest("expires_at must be in the future.")
		}
		if parsed.Sub(now) > 30*24*time.Hour {
			return TimedPassView{}, errBadRequest("Timed pass duration cannot exceed 30 days.")
		}
		expiresAt = parsed
	} else {
		hours := in.DurationHours
		if hours == 0 {
			hours = 24
		}
		if hours < 0.25 || hours > 720 {
			return TimedPassView{}, errBadRequest("duration_hours must be between 0.25 and 720 hours.")
		}
		expiresAt = now.Add(time.Duration(math.Round(hours * float64(time.Hour))))
	}

	reason := strings.TrimSpace(in.Reason)
	if len(reason) > 300 {
		return TimedPassView{}, errBadRequest("Reason must be 300 characters or fewer.")
	}
	label := strings.TrimSpace(in.Label)
	opID := strings.TrimSpace(opts.OperationID)
	if opID == "" {
		opID = store.NewOperationID()
	}

	pass := store.TimedPass{
		ID:              store.NewTimedPassID(),
		OperationID:     opID,
		AskID:           strings.TrimSpace(opts.AskID),
		BinID:           scope.bin.ID,
		OriginalGroupID: scope.bin.AccessGroupID,
		UserID:          member.NumericID(),
		Username:        member.Username,
		Kind:            kind,
		Reason:          reason,
		Status:          store.TimedPassStatusApplying,
		CreatedByUserID: viewer.UserID,
		CreatedByName:   viewer.UserName,
		CreatedAt:       now,
		ExpiresAt:       expiresAt,
	}

	var saved store.TimedPass
	switch kind {
	case "title_unlock":
		profileID := strings.TrimSpace(in.ProfileID)
		titleID := strings.TrimSpace(in.TitleID)
		if profileID == "" || titleID == "" {
			return TimedPassView{}, errBadRequest("profile_id and title_id are required for title_unlock passes.")
		}
		profs, err := cl.ListUserProfiles(ctx, member.NumericID())
		if err != nil {
			return TimedPassView{}, err
		}
		var matchedProf *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == profileID {
				matchedProf = &profs[i]
				break
			}
		}
		if matchedProf == nil {
			return TimedPassView{}, errBadRequest("Selected profile does not belong to that Bin member.")
		}
		if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), matchedProf) {
			return TimedPassView{}, errForbidden("Only a server administrator can grant timed passes for another Bin Manager.")
		}

		// F09: Detect whether this title was already permanently allowed before
		// granting a temporary pass. If another live plugin pass already holds
		// this profile+title, inherit its PreExistingAllowed ownership flag so
		// overlapping plugin passes do not misclassify a temporary grant as permanent.
		preExisting := false
		inheritedFromPlugin := false
		for _, other := range st.ListAllTimedPasses() {
			if other.UserID == member.NumericID() &&
				other.Kind == "title_unlock" &&
				other.ProfileID == matchedProf.ID &&
				other.TitleID == titleID &&
				store.IsLiveTimedPassStatus(other.Status) {
				preExisting = other.PreExistingAllowed
				inheritedFromPlugin = true
				break
			}
		}
		if !inheritedFromPlugin {
			allowedSet, supported, listErr := cl.ListProfileAllowedTitles(ctx, member.NumericID(), matchedProf.ID)
			if listErr != nil {
				return TimedPassView{}, fmt.Errorf("check existing allowed titles: %w", listErr)
			}
			if supported && allowedSet[titleID] {
				preExisting = true
			}
		}

		titleName := strings.TrimSpace(in.TitleName)
		if titleName == "" {
			titleName = "Selected title"
		}
		pass.ProfileID = matchedProf.ID
		pass.ProfileName = matchedProf.Name
		pass.TitleID = titleID
		pass.TitleName = titleName
		pass.TitleRating = strings.TrimSpace(in.TitleRating)
		pass.PreExistingAllowed = preExisting
		pass.Summary = fmt.Sprintf("Unlock %q on %s", titleName, matchedProf.Name)
		if label == "" {
			label = fmt.Sprintf("Unlock %s", titleName)
		}
		pass.Label = label

		// F06: Persist durable write-ahead record BEFORE mutating Silo.
		saved, err = st.UpsertTimedPass(pass)
		if err != nil {
			return TimedPassView{}, err
		}

		if !preExisting {
			if err := cl.AllowProfileTitle(ctx, member.NumericID(), matchedProf.ID, titleID, viewer.UserID); err != nil {
				if isDeterministicClientRejection(err) {
					_ = st.DeleteTimedPass(saved.ID)
				}
				return TimedPassView{}, err
			}
		}

	case "policy_boost":
		ov := in.Overrides
		addLibIDs := uniqueNonEmptyStrings(ov.AddLibraryIDs)
		hasQuality := ov.MaxPlaybackQuality != nil && strings.TrimSpace(*ov.MaxPlaybackQuality) != ""
		hasGroup := ov.AccessGroupID != nil && *ov.AccessGroupID > 0
		hasAny := len(addLibIDs) > 0 ||
			ov.TranscodeAllowed != nil ||
			ov.DownloadAllowed != nil ||
			ov.RequestsAllowed != nil ||
			ov.MaxStreams != nil ||
			ov.MaxTranscodes != nil ||
			ov.StreamPriority != nil ||
			hasQuality ||
			hasGroup
		if !hasAny {
			return TimedPassView{}, errBadRequest("At least one temporary policy or library override is required.")
		}

		freshUser, etag, err := cl.GetUser(ctx, member.NumericID())
		if err != nil {
			return TimedPassView{}, err
		}
		if _, err := validateFreshUserInBin(ctx, cl, scope.bin, member.NumericID(), freshUser); err != nil {
			return TimedPassView{}, err
		}
		if !canMutateCoManager(viewer, scope.bin, member.NumericID()) {
			return TimedPassView{}, errForbidden("Only a server administrator can grant timed passes for another Bin Manager.")
		}

		var snap store.TimedPassSnapshot
		var applied store.TimedPassOverrideSpec
		var appliedLibraryIDs []string
		payload := map[string]any{
			"role": freshUser.Role,
		}
		targetGroupID := freshUser.NumericGroupID()
		summaryParts := make([]string, 0, 6)

		// 1. Access Group override (must be parent Bin or a Sub-Bin in this Bin).
		if hasGroup {
			if _, err := scope.assertGroupInBin(*ov.AccessGroupID); err != nil {
				return TimedPassView{}, err
			}
			grp, err := validateFreshGroupInBin(ctx, cl, scope.bin, *ov.AccessGroupID)
			if err != nil {
				return TimedPassView{}, err
			}
			snap.ChangedFields = append(snap.ChangedFields, "access_group_id")
			if prevGID := freshUser.NumericGroupID(); prevGID > 0 {
				gCopy := prevGID
				snap.AccessGroupID = &gCopy
			}
			targetGroupID = grp.NumericID()
			appliedGID := grp.NumericID()
			applied.AccessGroupID = &appliedGID
			applied.AccessGroupName = grp.Name
			summaryParts = append(summaryParts, "Sub-Bin: "+grp.Name)
		}
		if targetGroupID > 0 {
			payload["access_group_id"] = strconv.FormatInt(targetGroupID, 10)
		}

		// 2. Temporary Library Unlock (strictly within parent Bin's allowed libraries).
		if len(addLibIDs) > 0 {
			if len(freshUser.EffectivePolicy.LibraryIDs) == 0 && len(freshUser.LibraryIDs) == 0 {
				return TimedPassView{}, errBadRequest("This member already has access to all Bin libraries.")
			}
			if len(scope.parent.LibraryIDs) > 0 {
				parentSet := make(map[string]bool, len(scope.parent.LibraryIDs))
				for _, id := range scope.parent.LibraryIDs {
					parentSet[strings.TrimSpace(id)] = true
				}
				for _, reqLib := range addLibIDs {
					if !parentSet[reqLib] {
						return TimedPassView{}, errForbidden("Requested library is outside this Bin's allowed libraries.")
					}
				}
			}

			binLibs := s.listBinLibrariesWithScope(ctx, cl, scope, viewer)
			libNameByID := make(map[string]string, len(binLibs))
			for _, pl := range binLibs {
				libNameByID[pl.ID] = pl.Name
			}

			snap.ChangedFields = append(snap.ChangedFields, "library_ids")
			if len(freshUser.LibraryIDs) > 0 {
				snap.HadExplicitLibraryIDs = true
				snap.LibraryIDs = slices.Clone(freshUser.LibraryIDs)
			}

			baseLibs := freshUser.EffectivePolicy.LibraryIDs
			if len(freshUser.LibraryIDs) > 0 {
				baseLibs = freshUser.LibraryIDs
			}
			merged := make([]string, 0, len(baseLibs)+len(addLibIDs))
			seen := make(map[string]bool, len(baseLibs)+len(addLibIDs))
			for _, id := range baseLibs {
				id = strings.TrimSpace(id)
				if id != "" && !seen[id] {
					seen[id] = true
					merged = append(merged, id)
				}
			}
			for _, id := range addLibIDs {
				if !seen[id] {
					seen[id] = true
					merged = append(merged, id)
				}
			}
			payload["library_ids"] = merged
			appliedLibraryIDs = slices.Clone(merged)
			applied.AddLibraryIDs = addLibIDs

			addNames := make([]string, 0, len(addLibIDs))
			for _, id := range addLibIDs {
				if name, ok := libNameByID[id]; ok && name != "" {
					addNames = append(addNames, name)
				} else {
					addNames = append(addNames, "Library "+id)
				}
			}
			applied.AddLibraryNames = addNames
			summaryParts = append(summaryParts, "+Library: "+strings.Join(addNames, ", "))
		}

		// 3. Boolean capabilities clamped to parent Bin ceiling.
		if ov.TranscodeAllowed != nil {
			v := *ov.TranscodeAllowed && scope.parent.TranscodeAllowed
			snap.ChangedFields = append(snap.ChangedFields, "transcode_allowed")
			snap.TranscodeAllowed = cloneBoolP(freshUser.TranscodeAllowed)
			payload["transcode_allowed"] = v
			applied.TranscodeAllowed = &v
			if v {
				summaryParts = append(summaryParts, "Allow Transcoding")
			} else {
				summaryParts = append(summaryParts, "Disable Transcoding")
			}
		}
		if ov.DownloadAllowed != nil {
			v := *ov.DownloadAllowed && scope.parent.DownloadAllowed
			snap.ChangedFields = append(snap.ChangedFields, "download_allowed")
			snap.DownloadAllowed = cloneBoolP(freshUser.DownloadAllowed)
			payload["download_allowed"] = v
			applied.DownloadAllowed = &v
			if v {
				summaryParts = append(summaryParts, "Allow Downloads")
			} else {
				summaryParts = append(summaryParts, "Disable Downloads")
			}
		}
		if ov.RequestsAllowed != nil {
			v := *ov.RequestsAllowed && scope.parent.RequestsAllowed
			snap.ChangedFields = append(snap.ChangedFields, "requests_allowed")
			snap.RequestsAllowed = cloneBoolP(freshUser.RequestsAllowed)
			payload["requests_allowed"] = v
			applied.RequestsAllowed = &v
			if v {
				summaryParts = append(summaryParts, "Allow Requests")
			} else {
				summaryParts = append(summaryParts, "Disable Requests")
			}
		}

		// 4. Numeric & quality ceilings clamped to parent Bin ceiling.
		if ov.MaxStreams != nil {
			if *ov.MaxStreams < 1 {
				return TimedPassView{}, errBadRequest("max_streams must be at least 1.")
			}
			capStreams := minPositive(scope.parent.MaxStreams, scope.parent.GroupMaxStreams)
			v := clampPositive(*ov.MaxStreams, capStreams)
			snap.ChangedFields = append(snap.ChangedFields, "max_streams")
			snap.MaxStreams = cloneIntP(freshUser.MaxStreams)
			payload["max_streams"] = v
			applied.MaxStreams = &v
			summaryParts = append(summaryParts, fmt.Sprintf("Max Streams: %d", v))
		}
		if ov.MaxTranscodes != nil {
			if *ov.MaxTranscodes < 0 {
				return TimedPassView{}, errBadRequest("max_transcodes must be zero or greater.")
			}
			capTr := minPositive(scope.parent.MaxTranscodes, scope.parent.GroupMaxTranscodes)
			v := clampPositive(*ov.MaxTranscodes, capTr)
			snap.ChangedFields = append(snap.ChangedFields, "max_transcodes")
			snap.MaxTranscodes = cloneIntP(freshUser.MaxTranscodes)
			payload["max_transcodes"] = v
			applied.MaxTranscodes = &v
			summaryParts = append(summaryParts, fmt.Sprintf("Max Transcodes: %d", v))
		}
		if ov.StreamPriority != nil {
			v := clampStreamPriority(*ov.StreamPriority)
			snap.ChangedFields = append(snap.ChangedFields, "stream_priority")
			snap.StreamPriority = cloneIntP(freshUser.StreamPriority)
			payload["stream_priority"] = v
			applied.StreamPriority = &v
			summaryParts = append(summaryParts, fmt.Sprintf("Priority: %d", v))
		}
		if hasQuality {
			cleanQ, qErr := validatePlaybackQuality(*ov.MaxPlaybackQuality)
			if qErr != nil {
				return TimedPassView{}, qErr
			}
			v := stricterQuality(cleanQ, scope.parent.MaxPlaybackQuality)
			snap.ChangedFields = append(snap.ChangedFields, "max_playback_quality")
			snap.MaxPlaybackQuality = cloneStrP(freshUser.MaxPlaybackQuality)
			payload["max_playback_quality"] = v
			applied.MaxPlaybackQuality = &v
			summaryParts = append(summaryParts, "Quality: "+strings.ToUpper(v))
		}

		targetGroup := scope.groupByID[targetGroupID]
		strictStreams := applied.MaxStreams
		if strictStreams == nil {
			if freshUser.MaxStreams != nil {
				v := *freshUser.MaxStreams
				strictStreams = &v
			} else if !hasGroup && freshUser.EffectivePolicy.MaxStreams > 0 {
				v := freshUser.EffectivePolicy.MaxStreams
				strictStreams = &v
			}
		}
		strictTranscodes := applied.MaxTranscodes
		if strictTranscodes == nil {
			if freshUser.MaxTranscodes != nil {
				v := *freshUser.MaxTranscodes
				strictTranscodes = &v
			} else if !hasGroup && freshUser.EffectivePolicy.MaxTranscodes > 0 {
				v := freshUser.EffectivePolicy.MaxTranscodes
				strictTranscodes = &v
			}
		}
		strictTranscodeAllowed := applied.TranscodeAllowed
		if strictTranscodeAllowed == nil {
			if freshUser.TranscodeAllowed != nil {
				v := *freshUser.TranscodeAllowed
				strictTranscodeAllowed = &v
			} else if !hasGroup {
				v := freshUser.EffectivePolicy.TranscodeAllowed
				strictTranscodeAllowed = &v
			}
		}
		if err := s.checkStrictSeatsWithCtx(ctx, cl, scope, member.NumericID(), targetGroup, strictStreams, strictTranscodes, strictTranscodeAllowed); err != nil {
			return TimedPassView{}, err
		}

		pass.Overrides = applied
		pass.AppliedLibraryIDs = appliedLibraryIDs
		pass.PreviousSnapshot = snap
		pass.Summary = strings.Join(summaryParts, ", ")
		if label == "" {
			label = pass.Summary
		}
		pass.Label = label

		// F06: Persist durable write-ahead record BEFORE mutating Silo.
		saved, err = st.UpsertTimedPass(pass)
		if err != nil {
			return TimedPassView{}, err
		}

		if err := cl.UpdateUser(ctx, member.NumericID(), etag, payload, viewer.UserID); err != nil {
			if isDeterministicClientRejection(err) {
				_ = st.DeleteTimedPass(saved.ID)
			}
			return TimedPassView{}, err
		}

	default:
		return TimedPassView{}, errBadRequest("Timed pass kind must be title_unlock or policy_boost.")
	}

	// Transition write-ahead "applying" record to "active" (or commit atomically with ask).
	saved.Status = store.TimedPassStatusActive
	if opts.CommitFn != nil {
		saved, err = opts.CommitFn(saved)
	} else {
		saved, err = st.UpsertTimedPass(saved)
	}
	if err != nil {
		s.recordMaintenancePersistenceError("activate timed pass after Silo grant", err)
		return TimedPassView{}, err
	}

	durLabel := formatPassDuration(expiresAt.Sub(now))
	detail := fmt.Sprintf("%s (%s)", saved.Summary, durLabel)
	if saved.Reason != "" {
		detail += " — " + saved.Reason
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   saved.OperationID,
		BinID:         scope.bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "pass.create",
		Target:        member.Username,
		Detail:        detail,
	})

	grantFields := []webhookField{
		{Name: "Member", Value: member.Username, Inline: true},
		{Name: "Pass", Value: saved.Summary, Inline: true},
		{Name: "Duration", Value: durLabel, Inline: true},
		{Name: "Granted By", Value: viewer.UserName, Inline: true},
	}
	if saved.Reason != "" {
		grantFields = append(grantFields, webhookField{Name: "Reason", Value: saved.Reason, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimedPass, "grant:"+saved.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Timed Pass Granted: %s", member.Username),
		Description: fmt.Sprintf("%s granted a %s timed pass to %s (%s).", viewer.UserName, durLabel, member.Username, saved.Summary),
		Color:       0x6366f1,
		Fields:      grantFields,
		Timestamp:   now,
	})

	return toTimedPassView(saved, now), nil
}

func (s *Service) RevokeBinTimedPass(ctx context.Context, binID, passID string, viewer Viewer) (TimedPassView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return TimedPassView{}, err
	}
	defer s.invalidateReadCache()
	pass, err := st.GetTimedPass(passID)
	if errors.Is(err, store.ErrTimedPassNotFound) || pass.BinID != scope.bin.ID {
		return TimedPassView{}, errNotFound("Timed pass not found.")
	}
	if err != nil {
		return TimedPassView{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, pass.UserID) {
		return TimedPassView{}, errForbidden("Only a server administrator can revoke timed passes for another Bin Manager.")
	}
	if !store.IsLiveTimedPassStatus(pass.Status) {
		return toTimedPassView(pass, s.now().UTC()), nil
	}
	binGroups := make([]siloclient.AccessGroup, 0, 1+len(scope.subGroups))
	binGroups = append(binGroups, scope.parent)
	binGroups = append(binGroups, scope.subGroups...)
	reverted, err := s.revertTimedPass(ctx, st, cl, pass, "revoked", viewer.UserID, viewer.UserName, binGroups)
	if err != nil {
		return TimedPassView{}, err
	}
	now := s.now().UTC()
	s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventTimedPass, "revoke:"+reverted.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Timed Pass Revoked: %s", reverted.Username),
		Description: fmt.Sprintf("%s revoked %s's timed pass (%s).", viewer.UserName, reverted.Username, reverted.Summary),
		Color:       0xf59e0b,
		Fields: []webhookField{
			{Name: "Member", Value: reverted.Username, Inline: true},
			{Name: "Pass", Value: reverted.Summary, Inline: true},
			{Name: "Revoked By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: now,
	})
	return toTimedPassView(reverted, now), nil
}

// RetryTimedPassRevert safely retries rollback on a pass that is in revert_failed
// or overdue-expiration state without duplicating passes or losing permanent edits.
func (s *Service) RetryTimedPassRevert(ctx context.Context, binID, passID string, viewer Viewer) (TimedPassView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return TimedPassView{}, err
	}
	defer s.invalidateReadCache()

	pass, err := st.GetTimedPass(passID)
	if errors.Is(err, store.ErrTimedPassNotFound) || pass.BinID != scope.bin.ID {
		return TimedPassView{}, errNotFound("Timed pass not found.")
	}
	if err != nil {
		return TimedPassView{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, pass.UserID) {
		return TimedPassView{}, errForbidden("Only a server administrator can retry rollback for another Bin Manager.")
	}

	now := s.now().UTC()
	hasRevertErr := strings.TrimSpace(pass.RevertError) != ""
	overdueLive := store.IsLiveTimedPassStatus(pass.Status) && !now.Before(pass.ExpiresAt)
	if !hasRevertErr && !overdueLive {
		// Already cleanly reverted (or still legitimately active before expiry): idempotent return.
		if !store.IsLiveTimedPassStatus(pass.Status) {
			return toTimedPassView(pass, now), nil
		}
		return TimedPassView{}, errConflict("This pass is still active and has no failed rollback to retry.")
	}

	targetStatus := store.TimedPassStatusRevoked
	if !now.Before(pass.ExpiresAt) {
		targetStatus = store.TimedPassStatusExpired
	}
	binGroups := make([]siloclient.AccessGroup, 0, 1+len(scope.subGroups))
	binGroups = append(binGroups, scope.parent)
	binGroups = append(binGroups, scope.subGroups...)
	reverted, err := s.revertTimedPass(ctx, st, cl, pass, targetStatus, viewer.UserID, viewer.UserName, binGroups)
	if err != nil {
		return TimedPassView{}, err
	}
	return toTimedPassView(reverted, now), nil
}

// PreviewTimedPass builds a calm, plain-English before/after preview for a
// temporary access pass without mutating Silo or store state, explicitly
// distinguishing profile vs account scope and title permission vs extra time.
func (s *Service) PreviewTimedPass(ctx context.Context, binID string, viewer Viewer, in TimedPassCreateInput) (TimedPassPreview, error) {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, false)
	if err != nil {
		return TimedPassPreview{}, err
	}
	member, err := scope.assertMemberInBin(in.UserID)
	if err != nil {
		return TimedPassPreview{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, member.NumericID()) {
		return TimedPassPreview{}, errForbidden("Only a server administrator can grant timed passes for another Bin Manager.")
	}

	now := s.now().UTC()
	var expiresAt time.Time
	if rawExp := strings.TrimSpace(in.ExpiresAt); rawExp != "" {
		parsed, pErr := parseRFC3339Time(rawExp)
		if pErr != nil {
			return TimedPassPreview{}, errBadRequest(fmt.Sprintf("Invalid expires_at %q (expected RFC3339).", rawExp))
		}
		parsed = parsed.UTC()
		if !parsed.After(now) {
			return TimedPassPreview{}, errBadRequest("expires_at must be in the future.")
		}
		if parsed.Sub(now) > 30*24*time.Hour {
			return TimedPassPreview{}, errBadRequest("Timed pass duration cannot exceed 30 days.")
		}
		expiresAt = parsed
	} else {
		hours := in.DurationHours
		if hours == 0 {
			hours = 24
		}
		if hours < 0.25 || hours > 720 {
			return TimedPassPreview{}, errBadRequest("duration_hours must be between 0.25 and 720 hours.")
		}
		expiresAt = now.Add(time.Duration(math.Round(hours * float64(time.Hour))))
	}

	tz := householdDefaultTimezone(st.ListTimeRules(scope.bin.ID))
	loc := loadRuleLocation(tz)
	expiresLabel := formatTransitionLabel(expiresAt, now, loc)
	kind := strings.ToLower(strings.TrimSpace(in.Kind))

	profs, _ := cl.ListUserProfiles(ctx, member.NumericID())

	switch kind {
	case "title_unlock":
		profileID := strings.TrimSpace(in.ProfileID)
		titleID := strings.TrimSpace(in.TitleID)
		if profileID == "" || titleID == "" {
			return TimedPassPreview{}, errBadRequest("profile_id and title_id are required for title_unlock preview.")
		}
		var matchedProf *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == profileID {
				cp := profs[i]
				matchedProf = &cp
				break
			}
		}
		if matchedProf == nil {
			return TimedPassPreview{}, errBadRequest("Selected profile does not belong to that Bin member.")
		}

		titleName := strings.TrimSpace(in.TitleName)
		if titleName == "" {
			titleName = "Selected title"
		}
		titleRating := strings.TrimSpace(in.TitleRating)
		titleLabel := titleName
		if titleRating != "" {
			titleLabel = fmt.Sprintf("%s (%s)", titleName, titleRating)
		}

		alreadyPermitted := false
		if allowedSet, supported, listErr := cl.ListProfileAllowedTitles(ctx, member.NumericID(), matchedProf.ID); listErr == nil && supported && allowedSet[titleID] {
			alreadyPermitted = true
		}

		profName := strings.TrimSpace(matchedProf.Name)
		if profName == "" {
			profName = member.Username
		}
		terms := s.currentTerms()
		scopeLabel := fmt.Sprintf("%s's profile only", profName)
		distinctionNote := fmt.Sprintf("%s permission only · Does not extend %s or daily watch time", terms.PassSingular, terms.Schedules)

		before := fmt.Sprintf("%s follows normal profile restrictions", profName)
		if capLbl := profileRatingCapLabel(*matchedProf); capLbl != "" {
			before = fmt.Sprintf("%s is normally capped at %s", profName, capLbl)
		}
		if alreadyPermitted {
			before = fmt.Sprintf("%s already has permanent access to %s", profName, titleLabel)
		}
		after := fmt.Sprintf("%s can watch %s until %s, then access automatically reverts", profName, titleLabel, expiresLabel)
		if alreadyPermitted {
			after = fmt.Sprintf("%s will keep permanent access to %s (pass expiry will preserve existing allowance)", profName, titleLabel)
		}

		var warnings []string
		if alreadyPermitted {
			warnings = append(warnings, "This title is already permanently allowed on this profile; expiring the pass will keep that permanent allowance intact.")
		}

		summaryLine := fmt.Sprintf("Unlocks %s for %s until %s · Does not extend %s or daily watch time", titleLabel, scopeLabel, expiresLabel, terms.Schedules)

		return TimedPassPreview{
			Kind:              kind,
			TargetUserID:      member.NumericID(),
			TargetUsername:    member.Username,
			TargetProfileID:   matchedProf.ID,
			TargetProfileName: profName,
			TargetDisplayName: profName,
			TargetScopeKind:   "profile",
			TargetScopeLabel:  scopeLabel,
			ExpiresAt:         expiresAt.Format(time.RFC3339),
			ExpiresAtLabel:    expiresLabel,
			Timezone:          tz,
			SummaryLine:       summaryLine,
			BeforeSummary:     before,
			AfterSummary:      after,
			DistinctionNote:   distinctionNote,
			Warnings:          warnings,
			AlreadyPermitted:  alreadyPermitted,
		}, nil

	case "policy_boost":
		ov := in.Overrides
		addLibIDs := uniqueNonEmptyStrings(ov.AddLibraryIDs)
		hasQuality := ov.MaxPlaybackQuality != nil && strings.TrimSpace(*ov.MaxPlaybackQuality) != ""
		hasGroup := ov.AccessGroupID != nil && *ov.AccessGroupID > 0
		if len(addLibIDs) == 0 &&
			ov.TranscodeAllowed == nil &&
			ov.DownloadAllowed == nil &&
			ov.RequestsAllowed == nil &&
			ov.MaxStreams == nil &&
			ov.MaxTranscodes == nil &&
			ov.StreamPriority == nil &&
			!hasQuality &&
			!hasGroup {
			return TimedPassPreview{}, errBadRequest("At least one temporary policy or library override is required.")
		}

		changes := make([]string, 0, 6)
		beforeParts := make([]string, 0, 6)
		warnings := make([]string, 0, 3)
		willClamp := false

		if len(profs) > 1 {
			warnings = append(warnings, fmt.Sprintf("Applies to %s's whole account (%d profiles), not just a single profile.", member.Username, len(profs)))
		}
		if ov.DownloadAllowed != nil {
			v := *ov.DownloadAllowed && scope.parent.DownloadAllowed
			if *ov.DownloadAllowed && !scope.parent.DownloadAllowed {
				willClamp = true
				warnings = append(warnings, "Offline downloads are disabled by this Bin's ceiling.")
			}
			beforeParts = append(beforeParts, fmt.Sprintf("Downloads: %s", boolWord(member.EffectivePolicy.DownloadAllowed)))
			if v {
				changes = append(changes, "Allow offline downloads")
			} else {
				changes = append(changes, "Disable offline downloads")
			}
		}
		if ov.TranscodeAllowed != nil {
			v := *ov.TranscodeAllowed && scope.parent.TranscodeAllowed
			if *ov.TranscodeAllowed && !scope.parent.TranscodeAllowed {
				willClamp = true
				warnings = append(warnings, "Transcoding is disabled by this Bin's ceiling.")
			}
			beforeParts = append(beforeParts, fmt.Sprintf("Transcoding: %s", boolWord(member.EffectivePolicy.TranscodeAllowed)))
			if v {
				changes = append(changes, "Allow transcoding")
			} else {
				changes = append(changes, "Disable transcoding")
			}
		}
		if ov.RequestsAllowed != nil {
			v := *ov.RequestsAllowed && scope.parent.RequestsAllowed
			if *ov.RequestsAllowed && !scope.parent.RequestsAllowed {
				willClamp = true
			}
			beforeParts = append(beforeParts, fmt.Sprintf("Requests: %s", boolWord(member.EffectivePolicy.RequestsAllowed)))
			if v {
				changes = append(changes, "Allow media requests")
			} else {
				changes = append(changes, "Disable media requests")
			}
		}
		if ov.MaxStreams != nil {
			capStreams := minPositive(scope.parent.MaxStreams, scope.parent.GroupMaxStreams)
			v := clampPositive(*ov.MaxStreams, capStreams)
			if v != *ov.MaxStreams {
				willClamp = true
				warnings = append(warnings, fmt.Sprintf("Stream limit clamped to Bin ceiling (%d).", v))
			}
			beforeParts = append(beforeParts, fmt.Sprintf("Max streams: %d", member.EffectivePolicy.MaxStreams))
			changes = append(changes, fmt.Sprintf("Max streams: %d", v))
		}
		if ov.MaxTranscodes != nil {
			capTr := minPositive(scope.parent.MaxTranscodes, scope.parent.GroupMaxTranscodes)
			v := clampPositive(*ov.MaxTranscodes, capTr)
			if v != *ov.MaxTranscodes {
				willClamp = true
			}
			beforeParts = append(beforeParts, fmt.Sprintf("Max transcodes: %d", member.EffectivePolicy.MaxTranscodes))
			changes = append(changes, fmt.Sprintf("Max transcodes: %d", v))
		}
		if hasQuality {
			cleanQ, qErr := validatePlaybackQuality(*ov.MaxPlaybackQuality)
			if qErr != nil {
				return TimedPassPreview{}, qErr
			}
			v := stricterQuality(cleanQ, scope.parent.MaxPlaybackQuality)
			if v != cleanQ {
				willClamp = true
				warnings = append(warnings, fmt.Sprintf("Playback quality clamped to Bin ceiling (%s).", strings.ToUpper(v)))
			}
			beforeQ := member.EffectivePolicy.MaxPlaybackQuality
			if beforeQ == "" {
				beforeQ = "original"
			}
			beforeParts = append(beforeParts, "Quality: "+strings.ToUpper(beforeQ))
			changes = append(changes, "Quality: "+strings.ToUpper(v))
		}
		if len(addLibIDs) > 0 {
			changes = append(changes, fmt.Sprintf("Add %d temporary librar%s", len(addLibIDs), pluralSuffix(len(addLibIDs), "y", "ies")))
			beforeParts = append(beforeParts, fmt.Sprintf("%d library(ies)", len(member.EffectivePolicy.LibraryIDs)))
		}
		terms := s.currentTerms()
		if hasGroup {
			grp, gErr := scope.assertGroupInBin(*ov.AccessGroupID)
			if gErr != nil {
				return TimedPassPreview{}, gErr
			}
			changes = append(changes, terms.SubgroupSingular+": "+grp.Name)
			if curGrp, ok := scope.groupByID[member.NumericGroupID()]; ok {
				beforeParts = append(beforeParts, "Group: "+curGrp.Name)
			}
		}

		scopeLabel := fmt.Sprintf("%s's whole account", member.Username)
		distinctionNote := fmt.Sprintf("Account capability override · Does not change %s or daily watch-time limits", terms.Schedules)
		changeDesc := strings.Join(changes, ", ")
		before := "Current account settings"
		if len(beforeParts) > 0 {
			before = strings.Join(beforeParts, " · ")
		}
		after := fmt.Sprintf("%s until %s, then automatically reverts unless superseded by a permanent edit", changeDesc, expiresLabel)
		summaryLine := fmt.Sprintf("%s for %s until %s · Does not change %s or daily watch time", changeDesc, scopeLabel, expiresLabel, terms.Schedules)

		return TimedPassPreview{
			Kind:               kind,
			TargetUserID:       member.NumericID(),
			TargetUsername:     member.Username,
			TargetDisplayName:  member.Username,
			TargetScopeKind:    "account",
			TargetScopeLabel:   scopeLabel,
			ExpiresAt:          expiresAt.Format(time.RFC3339),
			ExpiresAtLabel:     expiresLabel,
			Timezone:           tz,
			SummaryLine:        summaryLine,
			BeforeSummary:      before,
			AfterSummary:       after,
			DistinctionNote:    distinctionNote,
			Warnings:           warnings,
			WillClampToCeiling: willClamp,
		}, nil

	default:
		return TimedPassPreview{}, errBadRequest("Timed pass kind must be title_unlock or policy_boost.")
	}
}

func boolWord(v bool) string {
	if v {
		return "Allowed"
	}
	return "Off"
}

func copySnapshotField(dst *store.TimedPassSnapshot, src store.TimedPassSnapshot, field string) {
	switch field {
	case "library_ids":
		dst.HadExplicitLibraryIDs = src.HadExplicitLibraryIDs
		dst.LibraryIDs = slices.Clone(src.LibraryIDs)
	case "transcode_allowed":
		dst.TranscodeAllowed = cloneBoolP(src.TranscodeAllowed)
	case "download_allowed":
		dst.DownloadAllowed = cloneBoolP(src.DownloadAllowed)
	case "requests_allowed":
		dst.RequestsAllowed = cloneBoolP(src.RequestsAllowed)
	case "max_streams":
		dst.MaxStreams = cloneIntP(src.MaxStreams)
	case "max_transcodes":
		dst.MaxTranscodes = cloneIntP(src.MaxTranscodes)
	case "stream_priority":
		dst.StreamPriority = cloneIntP(src.StreamPriority)
	case "max_playback_quality":
		dst.MaxPlaybackQuality = cloneStrP(src.MaxPlaybackQuality)
	case "access_group_id":
		if src.AccessGroupID != nil {
			v := *src.AccessGroupID
			dst.AccessGroupID = &v
		} else {
			dst.AccessGroupID = nil
		}
	}
}

func sortedUniqueStrings(in []string) []string {
	u := uniqueNonEmptyStrings(in)
	sort.Strings(u)
	return u
}

func policyFieldMatchesAnyPass(field string, cur siloclient.AdminUser, passes []*store.TimedPass) bool {
	for _, p := range passes {
		if p == nil {
			continue
		}
		switch field {
		case "access_group_id":
			if p.Overrides.AccessGroupID != nil && cur.NumericGroupID() == *p.Overrides.AccessGroupID {
				return true
			}
		case "download_allowed":
			if p.Overrides.DownloadAllowed != nil && cur.DownloadAllowed != nil && *cur.DownloadAllowed == *p.Overrides.DownloadAllowed {
				return true
			}
		case "transcode_allowed":
			if p.Overrides.TranscodeAllowed != nil && cur.TranscodeAllowed != nil && *cur.TranscodeAllowed == *p.Overrides.TranscodeAllowed {
				return true
			}
		case "requests_allowed":
			if p.Overrides.RequestsAllowed != nil && cur.RequestsAllowed != nil && *cur.RequestsAllowed == *p.Overrides.RequestsAllowed {
				return true
			}
		case "max_streams":
			if p.Overrides.MaxStreams != nil && cur.MaxStreams != nil && *cur.MaxStreams == *p.Overrides.MaxStreams {
				return true
			}
		case "max_transcodes":
			if p.Overrides.MaxTranscodes != nil && cur.MaxTranscodes != nil && *cur.MaxTranscodes == *p.Overrides.MaxTranscodes {
				return true
			}
		case "stream_priority":
			if p.Overrides.StreamPriority != nil && cur.StreamPriority != nil && *cur.StreamPriority == *p.Overrides.StreamPriority {
				return true
			}
		case "max_playback_quality":
			if p.Overrides.MaxPlaybackQuality != nil && cur.MaxPlaybackQuality != nil &&
				strings.EqualFold(strings.TrimSpace(*cur.MaxPlaybackQuality), strings.TrimSpace(*p.Overrides.MaxPlaybackQuality)) {
				return true
			}
		case "library_ids":
			if len(p.AppliedLibraryIDs) > 0 {
				if slices.Equal(sortedUniqueStrings(cur.LibraryIDs), sortedUniqueStrings(p.AppliedLibraryIDs)) {
					return true
				}
			} else if len(p.Overrides.AddLibraryIDs) > 0 && len(cur.LibraryIDs) > 0 {
				// Legacy pass created before AppliedLibraryIDs existed.
				curSet := make(map[string]bool, len(cur.LibraryIDs))
				for _, id := range cur.LibraryIDs {
					curSet[strings.TrimSpace(id)] = true
				}
				allPresent := true
				for _, id := range p.Overrides.AddLibraryIDs {
					if !curSet[strings.TrimSpace(id)] {
						allPresent = false
						break
					}
				}
				if allPresent {
					return true
				}
			}
		}
	}
	return false
}

func isFieldSuperseded(field string, pass store.TimedPass, holders []*store.TimedPass) bool {
	if slices.Contains(pass.SupersededFields, field) {
		return true
	}
	for _, h := range holders {
		if h != nil && slices.Contains(h.SupersededFields, field) {
			return true
		}
	}
	return false
}

func (s *Service) revertTimedPass(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	pass store.TimedPass,
	targetStatus string,
	actorUserID int,
	actorName string,
	cachedGroups []siloclient.AccessGroup,
) (store.TimedPass, error) {
	now := s.now().UTC()
	finish := func(p store.TimedPass, skipReason string) (store.TimedPass, error) {
		p.Status = targetStatus
		p.RevertedAt = &now
		p.RevertError = ""
		saved, err := st.UpsertTimedPass(p)
		if err != nil {
			return p, err
		}
		action := "pass.expire"
		if targetStatus == "revoked" {
			action = "pass.revoke"
		}
		if strings.TrimSpace(actorName) == "" {
			actorName = "timed-passes"
		}
		detail := saved.Summary
		if skipReason != "" {
			detail = fmt.Sprintf("%s — %s", saved.Summary, skipReason)
		} else if len(saved.RevertConflicts) > 0 {
			detail = fmt.Sprintf("%s — preserved newer permanent changes (%s)", saved.Summary, strings.Join(saved.RevertConflicts, ", "))
		}
		_ = s.recordAudit(st, store.AuditEntry{
			OperationID:   saved.OperationID,
			Timestamp:     now,
			BinID:         saved.BinID,
			ActorUserID:   actorUserID,
			ActorUsername: actorName,
			Action:        action,
			Target:        saved.Username,
			Detail:        detail,
		})
		return saved, nil
	}

	// Verify the user still exists and is a standard non-owner user before mutating Silo.
	curUser, etag, err := cl.GetUser(ctx, pass.UserID)
	if err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) {
			return finish(pass, "Silo untouched (account no longer exists in Silo)")
		}
		pass.RevertError = err.Error()
		_, _ = st.UpsertTimedPass(pass)
		return pass, err
	}
	if curUser.NumericID() != pass.UserID {
		return finish(pass, "Silo untouched (target account identity mismatch)")
	}
	if curUser.Role != "user" || curUser.IsOwner {
		return finish(pass, "Silo untouched (account is now a server admin/owner)")
	}

	// F07: Resolve scope root Access Group ID cleanly even when the Bin was
	// deleted or rebound to a different Access Group.
	bin, binErr := st.GetBin(pass.BinID)
	var scopeRootGroupID int64
	if pass.Detached || errors.Is(binErr, store.ErrBinNotFound) {
		scopeRootGroupID = pass.OriginalGroupID
		if scopeRootGroupID <= 0 && binErr == nil {
			scopeRootGroupID = bin.AccessGroupID
		}
	} else if binErr != nil {
		pass.RevertError = binErr.Error()
		_, _ = st.UpsertTimedPass(pass)
		return pass, binErr
	} else {
		scopeRootGroupID = bin.AccessGroupID
		if pass.OriginalGroupID > 0 && pass.OriginalGroupID != bin.AccessGroupID {
			// Bin was rebound after this pass was created.
			scopeRootGroupID = pass.OriginalGroupID
		}
	}

	if scopeRootGroupID > 0 {
		scopeBin := store.Bin{AccessGroupID: scopeRootGroupID}
		if _, grpCheckErr := validateFreshGroupInBin(ctx, cl, scopeBin, curUser.NumericGroupID()); grpCheckErr != nil {
			var svcErr *Error
			if errors.As(grpCheckErr, &svcErr) && svcErr.Status == http.StatusForbidden {
				return finish(pass, "Silo untouched (account is no longer a member of this Bin)")
			}
			if siloclient.IsStatus(grpCheckErr, http.StatusNotFound) {
				return finish(pass, "Silo untouched (account access group no longer exists in Silo)")
			}
			pass.RevertError = grpCheckErr.Error()
			_, _ = st.UpsertTimedPass(pass)
			return pass, grpCheckErr
		}
	}

	groups := cachedGroups
	buildBinGroupMap := func(gs []siloclient.AccessGroup) map[int64]siloclient.AccessGroup {
		m := make(map[int64]siloclient.AccessGroup)
		for _, g := range gs {
			id := g.NumericID()
			if scopeRootGroupID <= 0 || id == scopeRootGroupID || g.NumericParentID() == scopeRootGroupID {
				m[id] = g
			}
		}
		return m
	}
	var binGroupMap map[int64]siloclient.AccessGroup
	if groups != nil {
		binGroupMap = buildBinGroupMap(groups)
	}
	if binGroupMap == nil || (curUser.NumericGroupID() > 0 && binGroupMap[curUser.NumericGroupID()].NumericID() == 0) {
		freshGroups, grpErr := cl.ListAccessGroups(ctx)
		if grpErr != nil {
			pass.RevertError = grpErr.Error()
			_, _ = st.UpsertTimedPass(pass)
			return pass, grpErr
		}
		binGroupMap = buildBinGroupMap(freshGroups)
	}
	if scopeRootGroupID > 0 {
		if _, inBin := binGroupMap[curUser.NumericGroupID()]; !inBin {
			return finish(pass, "Silo untouched (account is no longer a member of this Bin)")
		}
	}

	allPasses := st.ListAllTimedPasses()
	otherActive := make([]store.TimedPass, 0)
	for _, other := range allPasses {
		if other.ID != pass.ID && store.IsLiveTimedPassStatus(other.Status) && other.UserID == pass.UserID {
			otherActive = append(otherActive, other)
		}
	}

	switch pass.Kind {
	case "title_unlock":
		// F09: Never remove a pre-existing permanent title allowance.
		if pass.PreExistingAllowed {
			return finish(pass, "pre-existing permanent title allowance preserved")
		}
		stillHeld := false
		for _, other := range otherActive {
			if other.Kind == "title_unlock" && other.ProfileID == pass.ProfileID && other.TitleID == pass.TitleID {
				stillHeld = true
				break
			}
		}
		if !stillHeld && pass.ProfileID != "" && pass.TitleID != "" {
			if err := cl.DisallowProfileTitle(ctx, pass.UserID, pass.ProfileID, pass.TitleID, actorUserID); err != nil && !siloclient.IsStatus(err, http.StatusNotFound) {
				pass.RevertError = err.Error()
				_, _ = st.UpsertTimedPass(pass)
				return pass, err
			}
		}

	case "policy_boost":
		remainingByID := make(map[string]*store.TimedPass)
		heldBy := make(map[string][]*store.TimedPass)
		for i := range otherActive {
			if otherActive[i].Kind != "policy_boost" {
				continue
			}
			cp := otherActive[i]
			ptr := &cp
			remainingByID[ptr.ID] = ptr
			for _, f := range ptr.PreviousSnapshot.ChangedFields {
				heldBy[f] = append(heldBy[f], ptr)
			}
		}
		for f := range heldBy {
			sort.Slice(heldBy[f], func(i, j int) bool {
				if !heldBy[f][i].CreatedAt.Equal(heldBy[f][j].CreatedAt) {
					return heldBy[f][i].CreatedAt.Before(heldBy[f][j].CreatedAt)
				}
				return heldBy[f][i].ID < heldBy[f][j].ID
			})
		}

		// Preserve the true original pre-pass baseline if an earlier pass expires
		// while a newer overlapping pass still holds the same field.
		modifiedPasses := make(map[string]bool)
		for _, f := range pass.PreviousSnapshot.ChangedFields {
			holders := heldBy[f]
			if len(holders) == 0 {
				continue
			}
			earliest := holders[0]
			if pass.CreatedAt.Before(earliest.CreatedAt) {
				copySnapshotField(&earliest.PreviousSnapshot, pass.PreviousSnapshot, f)
				modifiedPasses[earliest.ID] = true
			}
		}
		for id := range modifiedPasses {
			if _, err := st.UpsertTimedPass(*remainingByID[id]); err != nil {
				pass.RevertError = err.Error()
				_, _ = st.UpsertTimedPass(pass)
				return pass, err
			}
		}

		if len(pass.PreviousSnapshot.ChangedFields) > 0 {
			payload := map[string]any{
				"role": curUser.Role,
			}
			var revertConflicts []string
			mutatedAny := false
			parentGrp := binGroupMap[scopeRootGroupID]

			// Determine effective access group first so library recomputation and
			// ceiling revalidation can inspect the member's effective group.
			effectiveGroupID := curUser.NumericGroupID()
			accessGroupHandled := false
			if slices.Contains(pass.PreviousSnapshot.ChangedFields, "access_group_id") {
				holders := heldBy["access_group_id"]
				candidates := make([]*store.TimedPass, 0, 1+len(holders))
				candidates = append(candidates, &pass)
				candidates = append(candidates, holders...)
				if isFieldSuperseded("access_group_id", pass, holders) || !policyFieldMatchesAnyPass("access_group_id", curUser, candidates) {
					revertConflicts = append(revertConflicts, "access_group_id")
				} else {
					accessGroupHandled = true
					mutatedAny = true
					if len(holders) == 0 {
						if pass.PreviousSnapshot.AccessGroupID != nil && *pass.PreviousSnapshot.AccessGroupID > 0 {
							prevGID := *pass.PreviousSnapshot.AccessGroupID
							if _, ok := binGroupMap[prevGID]; ok {
								effectiveGroupID = prevGID
								payload["access_group_id"] = strconv.FormatInt(prevGID, 10)
							} else if scopeRootGroupID > 0 {
								effectiveGroupID = scopeRootGroupID
								payload["access_group_id"] = strconv.FormatInt(scopeRootGroupID, 10)
							}
						} else if scopeRootGroupID > 0 {
							effectiveGroupID = scopeRootGroupID
							payload["access_group_id"] = strconv.FormatInt(scopeRootGroupID, 10)
						}
					} else {
						latest := holders[len(holders)-1]
						if latest.Overrides.AccessGroupID != nil && *latest.Overrides.AccessGroupID > 0 {
							gid := *latest.Overrides.AccessGroupID
							if _, ok := binGroupMap[gid]; ok {
								effectiveGroupID = gid
							}
						}
						payload["access_group_id"] = strconv.FormatInt(effectiveGroupID, 10)
					}
				}
			}

			effGrp := binGroupMap[effectiveGroupID]

			for _, field := range pass.PreviousSnapshot.ChangedFields {
				if field == "access_group_id" {
					continue
				}
				holders := heldBy[field]
				candidates := make([]*store.TimedPass, 0, 1+len(holders))
				candidates = append(candidates, &pass)
				candidates = append(candidates, holders...)

				// F08: Never overwrite newer permanent policy changes (either made
				// through UpdateMember or edited directly in Silo outside the pass).
				if isFieldSuperseded(field, pass, holders) || !policyFieldMatchesAnyPass(field, curUser, candidates) {
					revertConflicts = append(revertConflicts, field)
					continue
				}

				if len(holders) == 0 {
					// No other active pass holds this field: restore pre-pass snapshot,
					// revalidated against current Access Group / parent Bin ceilings.
					mutatedAny = true
					switch field {
					case "library_ids":
						if !pass.PreviousSnapshot.HadExplicitLibraryIDs {
							payload["library_ids"] = nil
						} else {
							restored := slices.Clone(pass.PreviousSnapshot.LibraryIDs)
							if len(parentGrp.LibraryIDs) > 0 {
								allowedParent := make(map[string]bool, len(parentGrp.LibraryIDs))
								for _, id := range parentGrp.LibraryIDs {
									allowedParent[strings.TrimSpace(id)] = true
								}
								clamped := make([]string, 0, len(restored))
								for _, id := range restored {
									if allowedParent[strings.TrimSpace(id)] {
										clamped = append(clamped, id)
									}
								}
								restored = clamped
							}
							payload["library_ids"] = restored
						}
					case "transcode_allowed":
						if pass.PreviousSnapshot.TranscodeAllowed == nil {
							payload["transcode_allowed"] = nil
						} else {
							v := *pass.PreviousSnapshot.TranscodeAllowed
							if parentGrp.NumericID() > 0 {
								v = v && parentGrp.TranscodeAllowed
							}
							if effGrp.NumericID() > 0 {
								v = v && effGrp.TranscodeAllowed
							}
							payload["transcode_allowed"] = v
						}
					case "download_allowed":
						if pass.PreviousSnapshot.DownloadAllowed == nil {
							payload["download_allowed"] = nil
						} else {
							v := *pass.PreviousSnapshot.DownloadAllowed
							if parentGrp.NumericID() > 0 {
								v = v && parentGrp.DownloadAllowed
							}
							if effGrp.NumericID() > 0 {
								v = v && effGrp.DownloadAllowed
							}
							payload["download_allowed"] = v
						}
					case "requests_allowed":
						if pass.PreviousSnapshot.RequestsAllowed == nil {
							payload["requests_allowed"] = nil
						} else {
							v := *pass.PreviousSnapshot.RequestsAllowed
							if parentGrp.NumericID() > 0 {
								v = v && parentGrp.RequestsAllowed
							}
							if effGrp.NumericID() > 0 {
								v = v && effGrp.RequestsAllowed
							}
							payload["requests_allowed"] = v
						}
					case "max_streams":
						if pass.PreviousSnapshot.MaxStreams == nil {
							payload["max_streams"] = nil
						} else {
							v := *pass.PreviousSnapshot.MaxStreams
							capVal := minPositive(effGrp.MaxStreams, minPositive(effGrp.GroupMaxStreams, parentGrp.GroupMaxStreams))
							if capVal > 0 {
								v = clampPositive(v, capVal)
							}
							payload["max_streams"] = v
						}
					case "max_transcodes":
						if pass.PreviousSnapshot.MaxTranscodes == nil {
							payload["max_transcodes"] = nil
						} else {
							v := *pass.PreviousSnapshot.MaxTranscodes
							capVal := minPositive(effGrp.MaxTranscodes, minPositive(effGrp.GroupMaxTranscodes, parentGrp.GroupMaxTranscodes))
							if capVal > 0 {
								v = clampPositive(v, capVal)
							}
							payload["max_transcodes"] = v
						}
					case "stream_priority":
						if pass.PreviousSnapshot.StreamPriority == nil {
							payload["stream_priority"] = nil
						} else {
							payload["stream_priority"] = clampStreamPriority(*pass.PreviousSnapshot.StreamPriority)
						}
					case "max_playback_quality":
						if pass.PreviousSnapshot.MaxPlaybackQuality == nil {
							payload["max_playback_quality"] = nil
						} else {
							v := *pass.PreviousSnapshot.MaxPlaybackQuality
							ceiling := stricterQuality(effGrp.MaxPlaybackQuality, parentGrp.MaxPlaybackQuality)
							if ceiling != "" {
								v = stricterQuality(v, ceiling)
							}
							payload["max_playback_quality"] = v
						}
					}
					continue
				}

				// Other active passes still hold this field: recompute effective state
				// from the true pre-pass baseline + remaining active passes so any
				// higher-privilege override from this expired pass steps back down immediately.
				mutatedAny = true
				switch field {
				case "library_ids":
					earliest := holders[0]
					var baseLibs []string
					if earliest.PreviousSnapshot.HadExplicitLibraryIDs {
						baseLibs = earliest.PreviousSnapshot.LibraryIDs
					} else if grp, ok := binGroupMap[effectiveGroupID]; ok {
						baseLibs = grp.LibraryIDs
					}
					merged := make([]string, 0, len(baseLibs)+4)
					seen := make(map[string]bool)
					for _, id := range baseLibs {
						id = strings.TrimSpace(id)
						if id != "" && !seen[id] {
							seen[id] = true
							merged = append(merged, id)
						}
					}
					for _, h := range holders {
						for _, id := range h.Overrides.AddLibraryIDs {
							id = strings.TrimSpace(id)
							if id != "" && !seen[id] {
								seen[id] = true
								merged = append(merged, id)
							}
						}
					}
					payload["library_ids"] = merged
				case "transcode_allowed":
					val := false
					for _, h := range holders {
						if h.Overrides.TranscodeAllowed != nil && *h.Overrides.TranscodeAllowed {
							val = true
						}
					}
					payload["transcode_allowed"] = val
				case "download_allowed":
					val := false
					for _, h := range holders {
						if h.Overrides.DownloadAllowed != nil && *h.Overrides.DownloadAllowed {
							val = true
						}
					}
					payload["download_allowed"] = val
				case "requests_allowed":
					val := false
					for _, h := range holders {
						if h.Overrides.RequestsAllowed != nil && *h.Overrides.RequestsAllowed {
							val = true
						}
					}
					payload["requests_allowed"] = val
				case "max_streams":
					best := 0
					hasVal := false
					for _, h := range holders {
						if h.Overrides.MaxStreams != nil {
							if !hasVal || *h.Overrides.MaxStreams > best {
								best = *h.Overrides.MaxStreams
								hasVal = true
							}
						}
					}
					if hasVal {
						payload["max_streams"] = best
					}
				case "max_transcodes":
					best := 0
					hasVal := false
					for _, h := range holders {
						if h.Overrides.MaxTranscodes != nil {
							if !hasVal || *h.Overrides.MaxTranscodes > best {
								best = *h.Overrides.MaxTranscodes
								hasVal = true
							}
						}
					}
					if hasVal {
						payload["max_transcodes"] = best
					}
				case "stream_priority":
					best := 0
					hasVal := false
					for _, h := range holders {
						if h.Overrides.StreamPriority != nil {
							if !hasVal || *h.Overrides.StreamPriority > best {
								best = *h.Overrides.StreamPriority
								hasVal = true
							}
						}
					}
					if hasVal {
						payload["stream_priority"] = best
					}
				case "max_playback_quality":
					bestQ := ""
					bestRank := -1
					for _, h := range holders {
						if h.Overrides.MaxPlaybackQuality != nil {
							q := strings.ToLower(strings.TrimSpace(*h.Overrides.MaxPlaybackQuality))
							if r, ok := qualityRank[q]; ok && r > bestRank {
								bestRank = r
								bestQ = q
							}
						}
					}
					if bestQ != "" {
						payload["max_playback_quality"] = bestQ
					}
				}
			}

			pass.RevertConflicts = revertConflicts
			if mutatedAny {
				if !accessGroupHandled && effectiveGroupID > 0 {
					payload["access_group_id"] = strconv.FormatInt(effectiveGroupID, 10)
				}
				if err := cl.UpdateUser(ctx, pass.UserID, etag, payload, actorUserID); err != nil && !siloclient.IsStatus(err, http.StatusNotFound) {
					pass.RevertError = err.Error()
					_, _ = st.UpsertTimedPass(pass)
					return pass, err
				}
			}
		}
	}

	return finish(pass, "")
}

func (s *Service) SweepExpiredTimedPasses(ctx context.Context) int {
	return s.sweepExpiredTimedPasses(ctx)
}

func (s *Service) sweepExpiredTimedPasses(ctx context.Context) int {
	st, cl, err := s.deps()
	if err != nil {
		return 0
	}
	return s.sweepExpiredTimedPassesWithSnapshot(ctx, st, cl, nil)
}

func (s *Service) sweepExpiredTimedPassesWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) int {
	reverted, _, _ := s.sweepExpiredTimedPassesWithBudget(ctx, st, cl, snap)
	return reverted
}

// sweepExpiredTimedPassesWithBudget reverts expired timed passes with two-pass
// fair scheduling (TryLock first so uncontended Bins expire immediately, then
// LockContext with bounded per-pass context for any contended Bins) and reports
// skipped/deadline-exceeded Bins explicitly (F22).
func (s *Service) sweepExpiredTimedPassesWithBudget(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
) (reverted int, skipped []string, deadlineHit bool) {
	now := s.now().UTC()
	var groups []siloclient.AccessGroup
	if snap != nil {
		groups = snap.groups
	}

	due := make([]store.TimedPass, 0)
	for _, p := range st.ListAllTimedPasses() {
		if store.IsLiveTimedPassStatus(p.Status) && !now.Before(p.ExpiresAt) {
			due = append(due, p)
		}
	}

	revertOne := func(passCtx context.Context, p store.TimedPass, unlock func()) {
		freshPass, getErr := st.GetTimedPass(p.ID)
		if getErr != nil || !store.IsLiveTimedPassStatus(freshPass.Status) || now.Before(freshPass.ExpiresAt) {
			unlock()
			return
		}
		rev, err := s.revertTimedPass(passCtx, st, cl, freshPass, store.TimedPassStatusExpired, 0, "timed-passes", groups)
		unlock()
		if err != nil {
			if passCtx.Err() != nil && p.BinID != "" {
				skipped = appendUniqueBinIDs(skipped, p.BinID)
				if ctx.Err() != nil {
					deadlineHit = true
				}
			}
			return
		}
		reverted++
		s.invalidateReadCache()
		if !rev.Detached {
			s.dispatchBinWebhookEvent(ctx, rev.BinID, WebhookEventTimedPass, "expire:"+rev.ID, 0, webhookMessage{
				Title:       fmt.Sprintf("Timed Pass Expired: %s", rev.Username),
				Description: fmt.Sprintf("Temporary pass for %s expired and was reverted automatically.", rev.Username),
				Color:       0x6366f1,
				Fields: []webhookField{
					{Name: "Member", Value: rev.Username, Inline: true},
					{Name: "Pass", Value: rev.Summary, Inline: true},
					{Name: "Status", Value: "Expired & Reverted", Inline: true},
				},
				Timestamp: now,
			})
		}
	}

	deferred := make([]store.TimedPass, 0)
	for i, p := range due {
		if ctx.Err() != nil {
			deadlineHit = true
			for _, rem := range due[i:] {
				if rem.BinID != "" {
					skipped = appendUniqueBinIDs(skipped, rem.BinID)
				}
			}
			break
		}
		lockKey := p.BinID
		if lockKey == "" {
			lockKey = "detached:" + p.ID
		}
		unlock, ok := s.tryLockBin(lockKey)
		if !ok {
			deferred = append(deferred, p)
			continue
		}
		passCtx, cancel := perBinSubContext(ctx, len(due)-i, 200*time.Millisecond, 4*time.Second)
		revertOne(passCtx, p, unlock)
		cancel()
	}

	for i, p := range deferred {
		if ctx.Err() != nil {
			deadlineHit = true
			for _, rem := range deferred[i:] {
				if rem.BinID != "" {
					skipped = appendUniqueBinIDs(skipped, rem.BinID)
				}
			}
			break
		}
		lockKey := p.BinID
		if lockKey == "" {
			lockKey = "detached:" + p.ID
		}
		passCtx, cancel := perBinSubContext(ctx, len(deferred)-i, 200*time.Millisecond, 3*time.Second)
		unlock, ok := s.lockBinContext(passCtx, lockKey)
		if !ok {
			cancel()
			if p.BinID != "" {
				skipped = appendUniqueBinIDs(skipped, p.BinID)
			}
			if ctx.Err() != nil {
				deadlineHit = true
			}
			continue
		}
		revertOne(passCtx, p, unlock)
		cancel()
	}

	st.PruneOldTimedPasses(now.Add(-30 * 24 * time.Hour))
	return reverted, skipped, deadlineHit
}

// --- Instant QR-Code Guest Passes ---

type GuestPassCreateInput struct {
	Label            string `json:"label"`
	Username         string `json:"username,omitempty"`
	AccessGroupID    int64  `json:"access_group_id"`
	DurationHours    int    `json:"duration_hours"` // default 48, 1..720
	ExpiryAction     string `json:"expiry_action"`  // "delete" | "disable" (default "delete")
	MaxStreams       *int   `json:"max_streams,omitempty"`
	TranscodeAllowed *bool  `json:"transcode_allowed,omitempty"`
	Note             string `json:"note,omitempty"`
}

type GuestPassResult struct {
	Member       BinMemberView `json:"member"`
	Username     string        `json:"username"`
	Password     string        `json:"password"`
	ExpiresAt    string        `json:"expires_at"`
	ExpiryAction string        `json:"expiry_action"`
	SubGroupName string        `json:"sub_group_name"`
	Label        string        `json:"label"`
}

const (
	guestCodeAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	passUpperAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	passLowerAlphabet = "abcdefghjkmnpqrstuvwxyz"
	passDigitAlphabet = "23456789"
	passAllAlphabet   = passUpperAlphabet + passLowerAlphabet + passDigitAlphabet
)

func randomFromAlphabet(alphabet string, n int) string {
	var b strings.Builder
	b.Grow(n)
	maxIdx := big.NewInt(int64(len(alphabet)))
	for i := 0; i < n; i++ {
		num, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			b.WriteByte(alphabet[i%len(alphabet)])
			continue
		}
		b.WriteByte(alphabet[num.Int64()])
	}
	return b.String()
}

func generateGuestUsername(existing []siloclient.AdminUser) string {
	used := make(map[string]bool, len(existing))
	for _, u := range existing {
		used[strings.ToLower(strings.TrimSpace(u.Username))] = true
	}
	for attempt := 0; attempt < 20; attempt++ {
		candidate := "guest-" + randomFromAlphabet(guestCodeAlphabet, 4)
		if !used[candidate] {
			return candidate
		}
	}
	return "guest-" + randomFromAlphabet(guestCodeAlphabet, 6)
}

func generateGuestPassword() string {
	// Guarantee at least one uppercase, one lowercase, and one digit in a 12-char strong password.
	chars := []byte{
		randomFromAlphabet(passUpperAlphabet, 1)[0],
		randomFromAlphabet(passLowerAlphabet, 1)[0],
		randomFromAlphabet(passDigitAlphabet, 1)[0],
	}
	rest := randomFromAlphabet(passAllAlphabet, 9)
	chars = append(chars, []byte(rest)...)
	// Fisher-Yates shuffle with crypto/rand.
	for i := len(chars) - 1; i > 0; i-- {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err == nil {
			j := int(num.Int64())
			chars[i], chars[j] = chars[j], chars[i]
		}
	}
	return string(chars)
}

func validateGuestUsername(username string) error {
	if len(username) < 2 || len(username) > 64 {
		return errBadRequest("Guest username must be between 2 and 64 characters.")
	}
	for i := 0; i < len(username); i++ {
		ch := username[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		isAllowedPunct := ch == '.' || ch == '_' || ch == '-'
		if i == 0 && !isAlphaNum {
			return errBadRequest("Guest username must start with a letter or number.")
		}
		if !isAlphaNum && !isAllowedPunct {
			return errBadRequest("Guest username may only contain letters, numbers, dots, underscores, and hyphens.")
		}
	}
	return nil
}

func (s *Service) CreateGuestPass(ctx context.Context, binID string, viewer Viewer, in GuestPassCreateInput) (GuestPassResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return GuestPassResult{}, err
	}
	defer s.invalidateReadCache()

	durHours := in.DurationHours
	if durHours == 0 {
		durHours = 48
	}
	if durHours < 1 || durHours > 720 {
		return GuestPassResult{}, errBadRequest("duration_hours must be between 1 and 720.")
	}

	action := strings.ToLower(strings.TrimSpace(in.ExpiryAction))
	if action == "" {
		action = "delete"
	}
	if action != "delete" && action != "disable" {
		return GuestPassResult{}, errBadRequest("expiry_action must be delete or disable.")
	}

	targetGroupID := in.AccessGroupID
	if targetGroupID <= 0 {
		targetGroupID = scope.parent.NumericID()
	}
	grp, err := scope.assertGroupInBin(targetGroupID)
	if err != nil {
		return GuestPassResult{}, err
	}

	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = "Guest"
	}

	username := strings.TrimSpace(in.Username)
	if username == "" {
		username = generateGuestUsername(scope.members)
	} else if err := validateGuestUsername(username); err != nil {
		return GuestPassResult{}, err
	}
	password := generateGuestPassword()

	now := s.now().UTC()
	expiresAtStr := now.Add(time.Duration(durHours) * time.Hour).Format(time.RFC3339)

	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = fmt.Sprintf("Guest pass: %s", label)
	}

	created, err := s.createMemberWithScope(ctx, st, cl, scope, viewer, MemberCreateInput{
		Username:              username,
		Email:                 username + "@guest.bins.local",
		Password:              password,
		RequirePasswordChange: false,
		DefaultProfileName:    label,
		AccessGroupID:         targetGroupID,
		MaxStreams:            in.MaxStreams,
		TranscodeAllowed:      in.TranscodeAllowed,
		ExpiresAt:             &expiresAtStr,
		ExpiryAction:          action,
		MemberNote:            note,
	})
	if err != nil {
		return GuestPassResult{}, err
	}

	if updatedBin, binErr := st.GetBin(binID); binErr == nil {
		scope.bin = updatedBin
	}
	memberView := buildBinMemberView(created, scope, now)

	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "guest_pass.create",
		Target:        created.Username,
		Detail:        fmt.Sprintf("%dh guest pass in %s (auto-%s)", durHours, grp.Name, action),
	})

	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventMemberJoined, fmt.Sprintf("guest:%d", created.NumericID()), 0, webhookMessage{
		Title:       fmt.Sprintf("QR Guest Pass Issued: %s", created.Username),
		Description: fmt.Sprintf("%s issued a %dh QR guest pass %q (%s) in %s.", viewer.UserName, durHours, label, created.Username, grp.Name),
		Color:       0x10b981,
		Fields: []webhookField{
			{Name: "Guest Account", Value: created.Username, Inline: true},
			{Name: "Label", Value: label, Inline: true},
			{Name: "Group", Value: grp.Name, Inline: true},
			{Name: "Duration", Value: fmt.Sprintf("%dh (auto-%s)", durHours, action), Inline: true},
			{Name: "Issued By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: now,
	})

	return GuestPassResult{
		Member:       memberView,
		Username:     created.Username,
		Password:     password,
		ExpiresAt:    expiresAtStr,
		ExpiryAction: action,
		SubGroupName: grp.Name,
		Label:        label,
	}, nil
}
