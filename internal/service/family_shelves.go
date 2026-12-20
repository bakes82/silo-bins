package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-16: Connected Family Shelves & Permission-Filtered Home Screen Preview ---

type FamilyShelfPreviewInput struct {
	SourceCollectionID string   `json:"source_collection_id"`
	SourceUserID       int      `json:"source_user_id,omitempty"`
	SourceProfileID    string   `json:"source_profile_id,omitempty"`
	TargetScopeKind    string   `json:"target_scope_kind"` // "bin" | "sub_group" | "user" | "profile" | "profiles"
	TargetGroupID      int64    `json:"target_group_id,omitempty"`
	TargetUserID       int      `json:"target_user_id,omitempty"`
	TargetProfileID    string   `json:"target_profile_id,omitempty"`
	TargetProfileMode  string   `json:"target_profile_mode,omitempty"` // "primary" | "all" | "child" | "specific"
	TargetProfileKeys  []string `json:"target_profile_keys,omitempty"` // "<userID>:<profileID>"
	PinToHome          bool     `json:"pin_to_home"`
}

type FamilyShelfShareInput struct {
	FamilyShelfPreviewInput
	ExpectedPreviewVersion string `json:"expected_preview_version,omitempty"`
}

type FamilyShelfRecipientPreview struct {
	UserID              int      `json:"user_id"`
	Username            string   `json:"username"`
	ProfileID           string   `json:"profile_id"`
	ProfileName         string   `json:"profile_name"`
	DisplayName         string   `json:"display_name"`
	IsChild             bool     `json:"is_child"`
	MaxContentRating    string   `json:"max_content_rating,omitempty"`
	IncludedCount       int      `json:"included_count"`
	SkippedCount        int      `json:"skipped_count"`
	UnverifiedCount     int      `json:"unverified_count"`
	SkippedReasons      []string `json:"skipped_reasons,omitempty"`
	SkippedTitles       []string `json:"skipped_titles,omitempty"`
	HasCustomHomeLayout bool     `json:"has_custom_home_layout"`
	HomeLayoutSource    string   `json:"home_layout_source,omitempty"`
	HomeLayoutNote      string   `json:"home_layout_note,omitempty"`
	HomeRowsBefore      []string `json:"home_rows_before"`
	HomeRowsAfter       []string `json:"home_rows_after"`
}

type FamilyShelfPreview struct {
	BinID                string                        `json:"bin_id"`
	SourceCollectionID   string                        `json:"source_collection_id"`
	CollectionTitle      string                        `json:"collection_title"`
	TotalItems           int                           `json:"total_items"`
	PinToHome            bool                          `json:"pin_to_home"`
	ActiveScheduleName   string                        `json:"active_schedule_name,omitempty"`
	PreviewVersion       string                        `json:"preview_version"`
	AffectedPeople       []FamilyShelfRecipientPreview `json:"affected_people"`
	TotalRecipients      int                           `json:"total_recipients"`
	TotalIncludedItems   int                           `json:"total_included_items"`
	TotalSkippedItems    int                           `json:"total_skipped_items"`
	TotalUnverifiedItems int                           `json:"total_unverified_items"`
	CustomLayoutAffected int                           `json:"custom_layout_affected"`
}

type FamilyShelfRecipientOutcome struct {
	UserID         int      `json:"user_id"`
	Username       string   `json:"username"`
	ProfileID      string   `json:"profile_id"`
	ProfileName    string   `json:"profile_name"`
	DisplayName    string   `json:"display_name"`
	SyncedItems    int      `json:"synced_items"`
	SkippedItems   int      `json:"skipped_items"`
	SkippedReasons []string `json:"skipped_reasons,omitempty"`
	MirrorOK       bool     `json:"mirror_ok"`
	MirrorError    string   `json:"mirror_error,omitempty"`
	HomePinned     bool     `json:"home_pinned"`
	HomeError      string   `json:"home_error,omitempty"`
}

type FamilyShelfShareResult struct {
	BinCollectionID   string                        `json:"bin_collection_id"`
	CollectionTitle   string                        `json:"collection_title"`
	TotalItems        int                           `json:"total_items"`
	PinToHome         bool                          `json:"pin_to_home"`
	HomeScopeLabel    string                        `json:"home_scope_label,omitempty"`
	PartialFailure    bool                          `json:"partial_failure"`
	SyncedCount       int                           `json:"synced_count"`
	FailedCount       int                           `json:"failed_count"`
	HomeAppliedCount  int                           `json:"home_applied_count"`
	HomeFailedCount   int                           `json:"home_failed_count"`
	RetryCollectionID string                        `json:"retry_collection_id,omitempty"`
	Recipients        []FamilyShelfRecipientOutcome `json:"recipients"`
}

type resolvedShelfTargets struct {
	scopeKind         string
	targetSubGroupIDs []int64
	targetProfileMode string
	targetProfileKeys []string
	scopeLabel        string
	recipients        []shelfRecipientTarget
}

type shelfRecipientTarget struct {
	member siloclient.AdminUser
	prof   siloclient.UserProfile
}

func resolveShelfTargetPlan(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	cache *reconcileCache,
	sourceUserID int,
	sourceProfileID string,
	in FamilyShelfPreviewInput,
) (resolvedShelfTargets, error) {
	scopeKind := strings.ToLower(strings.TrimSpace(in.TargetScopeKind))
	if scopeKind == "" {
		scopeKind = "bin"
	}

	var plan resolvedShelfTargets
	plan.scopeKind = scopeKind

	defaultMode := strings.ToLower(strings.TrimSpace(in.TargetProfileMode))
	if defaultMode == "" {
		defaultMode = store.CollectionProfileModeAll
	}

	switch scopeKind {
	case "bin":
		plan.targetProfileMode = normalizeCollectionProfileMode(defaultMode)
		plan.scopeLabel = "Entire Bin"
		if plan.targetProfileMode == store.CollectionProfileModeSpecific {
			mode, keys, err := validateCollectionProfileTargeting(ctx, cl, scope, plan.targetProfileMode, in.TargetProfileKeys)
			if err != nil {
				return resolvedShelfTargets{}, err
			}
			plan.targetProfileMode = mode
			plan.targetProfileKeys = keys
		}

	case "sub_group":
		if in.TargetGroupID <= 0 {
			return resolvedShelfTargets{}, errBadRequest("target_group_id is required when target_scope_kind is sub_group.")
		}
		grp, err := scope.assertGroupInBin(in.TargetGroupID)
		if err != nil {
			return resolvedShelfTargets{}, err
		}
		plan.targetSubGroupIDs = []int64{in.TargetGroupID}
		plan.targetProfileMode = normalizeCollectionProfileMode(defaultMode)
		plan.scopeLabel = "Sub-Bin: " + grp.Name

	case "user":
		if in.TargetUserID <= 0 {
			return resolvedShelfTargets{}, errBadRequest("target_user_id is required when target_scope_kind is user.")
		}
		member, err := scope.assertMemberInBin(in.TargetUserID)
		if err != nil {
			return resolvedShelfTargets{}, err
		}
		profs, err := cache.listUserProfiles(ctx, cl, member.NumericID())
		if err != nil {
			return resolvedShelfTargets{}, err
		}
		keys := make([]string, 0, len(profs))
		mode := normalizeCollectionProfileMode(defaultMode)
		for _, p := range profs {
			switch mode {
			case store.CollectionProfileModePrimary:
				if !p.IsPrimary {
					continue
				}
			case store.CollectionProfileModeChild:
				if !profileMatchesScope(p, store.HomeProfileScopeChild) {
					continue
				}
			}
			keys = append(keys, fmt.Sprintf("%d:%s", member.NumericID(), p.ID))
		}
		if len(keys) == 0 && len(profs) > 0 {
			keys = append(keys, fmt.Sprintf("%d:%s", member.NumericID(), primaryProfile(profs).ID))
		}
		plan.targetProfileMode = store.CollectionProfileModeSpecific
		plan.targetProfileKeys = keys
		plan.scopeLabel = "Member: " + member.Username

	case "profile", "profiles":
		rawKeys := slices.Clone(in.TargetProfileKeys)
		if len(rawKeys) == 0 && in.TargetUserID > 0 && strings.TrimSpace(in.TargetProfileID) != "" {
			rawKeys = []string{fmt.Sprintf("%d:%s", in.TargetUserID, strings.TrimSpace(in.TargetProfileID))}
		}
		if len(rawKeys) == 0 {
			return resolvedShelfTargets{}, errBadRequest("Select at least one target profile.")
		}
		mode, keys, err := validateCollectionProfileTargeting(ctx, cl, scope, store.CollectionProfileModeSpecific, rawKeys)
		if err != nil {
			return resolvedShelfTargets{}, err
		}
		plan.targetProfileMode = mode
		plan.targetProfileKeys = keys
		if len(keys) == 1 {
			plan.scopeLabel = "Selected Profile"
		} else {
			plan.scopeLabel = fmt.Sprintf("%d Selected Profiles", len(keys))
		}

	default:
		return resolvedShelfTargets{}, errBadRequest("target_scope_kind must be bin, sub_group, user, or profile.")
	}

	// Resolve concrete target recipient profiles using the EXACT same filtering
	// rules as syncCollectionMembersWithOptions!
	specificSet := make(map[string]bool, len(plan.targetProfileKeys))
	for _, k := range plan.targetProfileKeys {
		specificSet[k] = true
	}

	for _, member := range scope.members {
		uid := member.NumericID()
		if plan.targetProfileMode != store.CollectionProfileModeSpecific && len(plan.targetSubGroupIDs) > 0 {
			if !slices.Contains(plan.targetSubGroupIDs, member.NumericGroupID()) {
				continue
			}
		}
		if plan.scopeKind == "user" && uid != in.TargetUserID {
			continue
		}
		if plan.targetProfileMode == store.CollectionProfileModeSpecific {
			hasAny := false
			prefix := fmt.Sprintf("%d:", uid)
			for k := range specificSet {
				if strings.HasPrefix(k, prefix) {
					hasAny = true
					break
				}
			}
			if !hasAny {
				continue
			}
		}

		profs, err := cache.listUserProfiles(ctx, cl, uid)
		if err != nil || len(profs) == 0 {
			continue
		}

		var matched []siloclient.UserProfile
		switch plan.targetProfileMode {
		case store.CollectionProfileModeAll:
			matched = profs
		case store.CollectionProfileModeChild:
			for _, p := range profs {
				if profileMatchesScope(p, store.HomeProfileScopeChild) {
					matched = append(matched, p)
				}
			}
		case store.CollectionProfileModeSpecific:
			for _, p := range profs {
				if specificSet[fmt.Sprintf("%d:%s", uid, p.ID)] {
					matched = append(matched, p)
				}
			}
		default:
			matched = []siloclient.UserProfile{primaryProfile(profs)}
		}

		for _, prof := range matched {
			// Skip ONLY the exact source profile (identical to syncCollectionMembersWithOptions).
			if uid == sourceUserID {
				if sourceProfileID != "" && prof.ID == sourceProfileID {
					continue
				}
				if sourceProfileID == "" && prof.IsPrimary {
					continue
				}
			}
			plan.recipients = append(plan.recipients, shelfRecipientTarget{
				member: member,
				prof:   prof,
			})
		}
	}

	sort.Slice(plan.recipients, func(i, j int) bool {
		ui := strings.ToLower(plan.recipients[i].member.Username)
		uj := strings.ToLower(plan.recipients[j].member.Username)
		if ui != uj {
			return ui < uj
		}
		return strings.ToLower(plan.recipients[i].prof.Name) < strings.ToLower(plan.recipients[j].prof.Name)
	})

	return plan, nil
}

func formatShelfDisplayName(member siloclient.AdminUser, prof siloclient.UserProfile) string {
	pn := strings.TrimSpace(prof.Name)
	un := strings.TrimSpace(member.Username)
	if pn == "" {
		return un
	}
	if strings.EqualFold(pn, un) {
		return pn
	}
	return fmt.Sprintf("%s (%s)", pn, un)
}

func visibleHomeRowTitles(rows []store.HomeRowConfig) []string {
	out := make([]string, 0, len(rows))
	for _, r := range dedupeHomeRows(rows) {
		if !r.Visible {
			continue
		}
		t := strings.TrimSpace(r.Title)
		if t == "" {
			t = strings.TrimSpace(r.SectionID)
		}
		if t == "" {
			t = strings.TrimSpace(r.ID)
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func computeShelfPreviewVersion(binRev int64, sourceColID string, itemIDs []string, scopeKind string, pinToHome bool, input FamilyShelfPreviewInput, people []FamilyShelfRecipientPreview) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strconv.FormatInt(binRev, 10)))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(sourceColID))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(scopeKind))
	_, _ = h.Write([]byte("|"))
	if pinToHome {
		_, _ = h.Write([]byte("pin"))
	} else {
		_, _ = h.Write([]byte("nopin"))
	}
	for _, id := range itemIDs {
		_, _ = h.Write([]byte("|"))
		_, _ = h.Write([]byte(id))
	}
	input.TargetProfileKeys = slices.Clone(input.TargetProfileKeys)
	sort.Strings(input.TargetProfileKeys)
	people = slices.Clone(people)
	sort.Slice(people, func(i, j int) bool {
		if people[i].UserID != people[j].UserID {
			return people[i].UserID < people[j].UserID
		}
		return people[i].ProfileID < people[j].ProfileID
	})
	payload, _ := json.Marshal(struct {
		Input  FamilyShelfPreviewInput
		People []FamilyShelfRecipientPreview
	}{input, people})
	_, _ = h.Write(payload)
	return "spv_" + hex.EncodeToString(h.Sum(nil)[:6])
}

func summarizeShelfSkippedReasons(reasons []string) []string {
	if len(reasons) == 0 {
		return nil
	}
	counts := make(map[string]int, len(reasons))
	order := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if counts[r] == 0 {
			order = append(order, r)
		}
		counts[r]++
	}
	out := make([]string, 0, len(order))
	for _, r := range order {
		c := counts[r]
		out = append(out, fmt.Sprintf("%d %s %s", c, pluralSuffix(c, "title", "titles"), r))
	}
	return out
}

func resolveSourceCollectionForShelf(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	viewer Viewer,
	cache *reconcileCache,
	in FamilyShelfPreviewInput,
) (srcUserID int, srcProfileID string, srcCol siloclient.PersonalCollection, items []siloclient.ProfileCollectionItem, err error) {
	srcColID := strings.TrimSpace(in.SourceCollectionID)
	if srcColID == "" {
		return 0, "", siloclient.PersonalCollection{}, nil, errBadRequest("source_collection_id is required.")
	}
	srcUserID = in.SourceUserID
	if srcUserID == 0 {
		srcUserID = viewer.UserID
	}
	if srcUserID < 0 {
		return 0, "", siloclient.PersonalCollection{}, nil, errBadRequest("source_user_id must be positive.")
	}

	// Non-admins may preview collections owned by their own account OR already linked in this Bin.
	srcProfileID = strings.TrimSpace(in.SourceProfileID)
	if !viewer.Admin && srcUserID != viewer.UserID {
		linkedAllowed := false
		for _, c := range st.ListCollections(scope.bin.ID) {
			if c.SourceCollectionID == srcColID && c.SourceUserID == srcUserID {
				linkedAllowed = true
				if srcProfileID == "" {
					srcProfileID = c.SourceProfileID
				}
				break
			}
		}
		if !linkedAllowed {
			return 0, "", siloclient.PersonalCollection{}, nil, errForbidden("You can only share collections owned by your own account.")
		}
	}

	if srcProfileID == "" {
		profs, pErr := cache.listUserProfiles(ctx, cl, srcUserID)
		if pErr != nil {
			return 0, "", siloclient.PersonalCollection{}, nil, pErr
		}
		if len(profs) == 0 {
			return 0, "", siloclient.PersonalCollection{}, nil, errNotFound("No profile found for source collection owner.")
		}
		srcProfileID = primaryProfile(profs).ID
	}

	srcCol, _, gErr := cl.GetProfileCollection(ctx, srcUserID, srcProfileID, srcColID)
	if gErr != nil {
		list, lErr := cl.ListProfileCollections(ctx, srcUserID, srcProfileID)
		if lErr != nil {
			return 0, "", siloclient.PersonalCollection{}, nil, gErr
		}
		found := false
		for _, pc := range list {
			if pc.ID == srcColID {
				srcCol = pc
				found = true
				break
			}
		}
		if !found {
			return 0, "", siloclient.PersonalCollection{}, nil, errNotFound("Source collection not found.")
		}
	}

	items, err = cl.ListProfileCollectionItemsWithTitles(ctx, srcUserID, srcProfileID, srcColID)
	if err != nil {
		return 0, "", siloclient.PersonalCollection{}, nil, err
	}
	return srcUserID, srcProfileID, srcCol, items, nil
}

// PreviewFamilyShelf computes a permission-filtered, per-recipient preview of
// sharing a Silo collection (and optionally pinning it to Home) using the exact
// same profile targeting, maturity/library filters, and Home layout resolver as
// actual application, with batched/cached upstream reads.
func (s *Service) PreviewFamilyShelf(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in FamilyShelfPreviewInput,
) (FamilyShelfPreview, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return FamilyShelfPreview{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return FamilyShelfPreview{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Shared shelf preview"); err != nil {
		return FamilyShelfPreview{}, err
	}

	cache := newReconcileCache()
	srcUserID, srcProfileID, srcCol, rawItems, err := resolveSourceCollectionForShelf(ctx, st, cl, scope, viewer, cache, in)
	if err != nil {
		return FamilyShelfPreview{}, err
	}

	plan, err := resolveShelfTargetPlan(ctx, cl, scope, cache, srcUserID, srcProfileID, in)
	if err != nil {
		return FamilyShelfPreview{}, err
	}

	// Deduplicate source items & fetch source catalog ratings in ONE batched call!
	seenIDs := make(map[string]bool, len(rawItems))
	itemIDs := make([]string, 0, len(rawItems))
	titleByID := make(map[string]string, len(rawItems))
	for _, it := range rawItems {
		id := strings.TrimSpace(it.ID)
		if id == "" || seenIDs[id] {
			continue
		}
		seenIDs[id] = true
		itemIDs = append(itemIDs, id)
		if strings.TrimSpace(it.Title) != "" {
			titleByID[id] = strings.TrimSpace(it.Title)
		}
	}

	ratingByID := make(map[string]string, len(itemIDs))
	if len(itemIDs) > 0 && s.hasScope(ctx, siloclient.ScopeAdminUsersCatalogRead) {
		if srcCatalog, cErr := cl.SearchProfileCatalog(ctx, srcUserID, srcProfileID, "", 40); cErr == nil {
			for _, ci := range srcCatalog {
				cid := strings.TrimSpace(ci.ContentID)
				if cid == "" {
					continue
				}
				if strings.TrimSpace(ci.ContentRating) != "" {
					ratingByID[cid] = strings.TrimSpace(ci.ContentRating)
				}
				if titleByID[cid] == "" && strings.TrimSpace(ci.Title) != "" {
					titleByID[cid] = strings.TrimSpace(ci.Title)
				}
			}
		}
	}

	colTitle := strings.TrimSpace(srcCol.Name)
	if colTitle == "" {
		colTitle = srcCol.ID
	}

	activeScheduleName := ""
	if scope.bin.ActiveHomeScheduleID != "" {
		for _, sc := range scope.bin.ScheduledHomeLayouts {
			if sc.ID == scope.bin.ActiveHomeScheduleID {
				activeScheduleName = strings.TrimSpace(sc.Name)
				if activeScheduleName == "" {
					activeScheduleName = "Seasonal schedule"
				}
				break
			}
		}
	}

	// Batched per-recipient evaluation (at most 1 catalog call + 1 optional allowed-titles call per recipient profile)
	affected := make([]FamilyShelfRecipientPreview, 0, len(plan.recipients))
	totalIncluded := 0
	totalSkipped := 0
	totalUnverified := 0
	customLayoutAffected := 0

	for _, rec := range plan.recipients {
		uid := rec.member.NumericID()
		prof := rec.prof

		// Fetch recipient profile catalog ONCE (O(recipients), never O(recipients * items)!)
		var recipientCatalogSet map[string]bool
		if len(itemIDs) > 0 {
			if rCat, cErr := cl.SearchProfileCatalog(ctx, uid, prof.ID, "", 40); cErr == nil && len(rCat) > 0 {
				recipientCatalogSet = make(map[string]bool, len(rCat))
				for _, ci := range rCat {
					cid := strings.TrimSpace(ci.ContentID)
					if cid != "" {
						recipientCatalogSet[cid] = true
						if ratingByID[cid] == "" && strings.TrimSpace(ci.ContentRating) != "" {
							ratingByID[cid] = strings.TrimSpace(ci.ContentRating)
						}
						if titleByID[cid] == "" && strings.TrimSpace(ci.Title) != "" {
							titleByID[cid] = strings.TrimSpace(ci.Title)
						}
					}
				}
			}
		}

		isRestrictedProf := prof.IsChild || (prof.MaxContentRating != nil && strings.TrimSpace(*prof.MaxContentRating) != "") || (prof.MaxAdvisoryAge != nil && *prof.MaxAdvisoryAge > 0)
		var allowedTitles map[string]bool
		if isRestrictedProf && len(itemIDs) > 0 {
			if set, supported, aErr := cl.ListProfileAllowedTitles(ctx, uid, prof.ID); aErr == nil && supported {
				allowedTitles = set
			}
		}

		included := 0
		skipped := 0
		unverified := 0
		skippedReasonTokens := make([]string, 0)
		skippedTitles := make([]string, 0)
		capLabel := profileRatingCapLabel(prof)

		for _, itemID := range itemIDs {
			rating := ratingByID[itemID]
			explicitAllow := allowedTitles != nil && allowedTitles[itemID]
			ratingOK := explicitAllow || profileCanAccessRating(prof, rating)

			// Catalog search is a bounded sample, not a complete access list.
			// Absence (including an empty/failed response) proves neither access
			// nor denial. A title-rating grant alone does not grant library access.
			if ratingOK && recipientCatalogSet[itemID] {
				included++
				continue
			}
			if ratingOK {
				unverified++
				continue
			}

			skipped++
			if t := titleByID[itemID]; t != "" {
				skippedTitles = append(skippedTitles, t)
			} else {
				skippedTitles = append(skippedTitles, itemID)
			}

			if !ratingOK && capLabel != "" {
				if capLabel == "child" {
					skippedReasonTokens = append(skippedReasonTokens, "above restricted profile rating")
				} else {
					skippedReasonTokens = append(skippedReasonTokens, fmt.Sprintf("above %s ceiling", capLabel))
				}
			} else if len(rec.member.LibraryIDs) > 0 || len(rec.member.EffectivePolicy.LibraryIDs) > 0 {
				skippedReasonTokens = append(skippedReasonTokens, "outside allowed libraries")
			} else if capLabel != "" {
				skippedReasonTokens = append(skippedReasonTokens, fmt.Sprintf("filtered by %s rating or library access", capLabel))
			} else {
				skippedReasonTokens = append(skippedReasonTokens, "not accessible on this profile")
			}
		}

		// Exact Home Layout preview via resolveEffectiveHomeLayoutForProfile!
		effHome, hasHome := resolveEffectiveHomeLayoutForProfile(scope, uid, rec.member.NumericGroupID(), prof)
		rowsBefore := []string{}
		if hasHome {
			rowsBefore = visibleHomeRowTitles(effHome.Rows)
		}
		rowsAfter := slices.Clone(rowsBefore)
		if in.PinToHome {
			alreadyPinned := false
			for _, rTitle := range rowsAfter {
				if strings.EqualFold(strings.TrimSpace(rTitle), colTitle) {
					alreadyPinned = true
					break
				}
			}
			if !alreadyPinned {
				rowsAfter = append(rowsAfter, colTitle)
			}
		}

		hasCustom := hasHome && (effHome.SourceKind == "profile" ||
			effHome.SourceKind == "user" ||
			effHome.SourceKind == "sub_group" ||
			(effHome.AlreadyApplied && effHome.ApplyMode == store.HomeApplyModeOnce))

		homeNote := "Personal collections and custom rows stay untouched."
		if in.PinToHome {
			if effHome.SourceKind == "schedule" && activeScheduleName != "" {
				homeNote = fmt.Sprintf("Scheduled layout %q is active; shelf will also be pinned to the target layout.", activeScheduleName)
			} else if hasCustom {
				homeNote = fmt.Sprintf("Has an existing %s layout; pinning appends %q without deleting personal rows.", effHome.SourceLabel, colTitle)
				customLayoutAffected++
			} else {
				homeNote = fmt.Sprintf("Pins %q onto their Home screen while preserving personal rows.", colTitle)
			}
		} else {
			homeNote = "Shared in Collections only; Home screen row order will not change."
		}

		maxRating := ""
		if prof.MaxContentRating != nil {
			maxRating = strings.TrimSpace(*prof.MaxContentRating)
		}
		profName := strings.TrimSpace(prof.Name)
		if profName == "" {
			profName = rec.member.Username
		}

		totalIncluded += included
		totalSkipped += skipped
		totalUnverified += unverified

		affected = append(affected, FamilyShelfRecipientPreview{
			UserID:              uid,
			Username:            rec.member.Username,
			ProfileID:           prof.ID,
			ProfileName:         profName,
			DisplayName:         formatShelfDisplayName(rec.member, prof),
			IsChild:             prof.IsChild,
			MaxContentRating:    maxRating,
			IncludedCount:       included,
			SkippedCount:        skipped,
			UnverifiedCount:     unverified,
			SkippedReasons:      summarizeShelfSkippedReasons(skippedReasonTokens),
			SkippedTitles:       skippedTitles,
			HasCustomHomeLayout: hasCustom,
			HomeLayoutSource:    effHome.SourceLabel,
			HomeLayoutNote:      homeNote,
			HomeRowsBefore:      rowsBefore,
			HomeRowsAfter:       rowsAfter,
		})
	}

	return FamilyShelfPreview{
		BinID:                scope.bin.ID,
		SourceCollectionID:   srcCol.ID,
		CollectionTitle:      colTitle,
		TotalItems:           len(itemIDs),
		PinToHome:            in.PinToHome,
		ActiveScheduleName:   activeScheduleName,
		PreviewVersion:       computeShelfPreviewVersion(scope.bin.Revision, srcCol.ID, itemIDs, plan.scopeKind, in.PinToHome, in, affected),
		AffectedPeople:       affected,
		TotalRecipients:      len(affected),
		TotalIncludedItems:   totalIncluded,
		TotalSkippedItems:    totalSkipped,
		TotalUnverifiedItems: totalUnverified,
		CustomLayoutAffected: customLayoutAffected,
	}, nil
}

func appendPinnedShelfRow(existing []store.HomeRowConfig, col store.SharedCollection) []store.HomeRowConfig {
	rows := dedupeHomeRows(existing)
	rowID := "bincol:" + col.ID
	for i := range rows {
		if rows[i].Kind == "bin_collection" && rows[i].BinCollectionID == col.ID {
			rows[i].Title = col.Title
			rows[i].Visible = true
			return dedupeHomeRows(rows)
		}
	}
	rows = append(rows, store.HomeRowConfig{
		ID:              rowID,
		Title:           col.Title,
		Kind:            "bin_collection",
		BinCollectionID: col.ID,
		Visible:         true,
		Position:        len(rows),
	})
	return dedupeHomeRows(rows)
}

// ShareFamilyShelf performs the guided 1-call workflow: shares/updates the Silo
// collection using stable ownership-tagged mirroring, optionally pins it onto
// the matching Home Layout scope and applies it to recipients, and returns
// honest per-recipient sync and home-pin outcomes (including partial failures).
// Strictly Manager/Admin only — Helpers receive 403 Forbidden.
func (s *Service) ShareFamilyShelf(
	ctx context.Context,
	binID string,
	viewer Viewer,
	in FamilyShelfShareInput,
) (FamilyShelfShareResult, error) {
	// Pre-authorize write strictly as Full Manager / Server Admin (blocks helpers 403!).
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return FamilyShelfShareResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowSharedCollections {
		return FamilyShelfShareResult{}, errForbidden("Shared Collections are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCollections, "Sharing shelves"); err != nil {
		return FamilyShelfShareResult{}, err
	}
	if in.PinToHome {
		if !viewer.Admin && !scope.bin.AllowHomeLayout {
			return FamilyShelfShareResult{}, errForbidden("Home Screen layout management is disabled for this Bin.")
		}
		if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Pinning shared shelves to Home Screen"); err != nil {
			return FamilyShelfShareResult{}, err
		}
	}

	if expected := strings.TrimSpace(in.ExpectedPreviewVersion); expected != "" {
		preview, pErr := s.PreviewFamilyShelf(ctx, binID, viewer, in.FamilyShelfPreviewInput)
		if pErr != nil {
			return FamilyShelfShareResult{}, pErr
		}
		if expected != preview.PreviewVersion {
			return FamilyShelfShareResult{}, errConflict("The shelf or its recipients changed. Refresh the preview before sharing.")
		}
	}

	cache := newReconcileCache()
	srcUserID, srcProfileID, _, _, err := resolveSourceCollectionForShelf(ctx, st, cl, scope, viewer, cache, in.FamilyShelfPreviewInput)
	if err != nil {
		return FamilyShelfShareResult{}, err
	}
	plan, err := resolveShelfTargetPlan(ctx, cl, scope, cache, srcUserID, srcProfileID, in.FamilyShelfPreviewInput)
	if err != nil {
		return FamilyShelfShareResult{}, err
	}

	// Step 1: Share / update the collection via existing ownership-tagged mirror sync.
	sharedItem, err := s.ToggleSourceCollectionShare(ctx, binID, viewer, ShareSourceCollectionInput{
		SourceUserID:       srcUserID,
		SourceProfileID:    srcProfileID,
		SourceCollectionID: strings.TrimSpace(in.SourceCollectionID),
		Enabled:            true,
		TargetSubGroupIDs:  plan.targetSubGroupIDs,
		TargetProfileMode:  plan.targetProfileMode,
		TargetProfileKeys:  plan.targetProfileKeys,
		PinToHome:          in.PinToHome,
	})
	if err != nil {
		return FamilyShelfShareResult{}, err
	}

	col, err := st.GetCollection(binID, sharedItem.BinCollectionID)
	if err != nil {
		return FamilyShelfShareResult{}, err
	}

	// Step 2: Optionally pin onto target scope's Home Layout and apply to recipients.
	homeErrors := make(map[string]string)
	homePinnedKeys := make(map[string]bool)
	homeAppliedCount := 0
	homeFailedCount := 0

	if in.PinToHome {
		unlock := s.lockBin(binID)
		freshBin, bErr := st.GetBin(binID)
		if bErr != nil {
			unlock()
			return FamilyShelfShareResult{}, bErr
		}
		now := s.now().UTC()

		var updatedBin store.Bin
		updatedBin, err = st.UpdateBin(binID, func(p *store.Bin) error {
			switch plan.scopeKind {
			case "bin":
				p.HomeLayout = appendPinnedShelfRow(p.HomeLayout, col)
				if p.ActiveHomeScheduleID != "" {
					p.SavedDefaultHomeLayout = appendPinnedShelfRow(p.SavedDefaultHomeLayout, col)
				}
			case "sub_group":
				found := false
				for i := range p.ScopedHomeLayouts {
					if p.ScopedHomeLayouts[i].ScopeKind == "sub_group" && p.ScopedHomeLayouts[i].TargetGroupID == in.TargetGroupID {
						p.ScopedHomeLayouts[i].Rows = appendPinnedShelfRow(p.ScopedHomeLayouts[i].Rows, col)
						p.ScopedHomeLayouts[i].UpdatedAt = now
						found = true
						break
					}
				}
				if !found {
					p.ScopedHomeLayouts = append(p.ScopedHomeLayouts, store.ScopedHomeLayout{
						ID:              store.NewScopedHomeLayoutID(),
						ScopeKind:       "sub_group",
						TargetGroupID:   in.TargetGroupID,
						ProfileScope:    store.HomeProfileScopeAll,
						TargetLabel:     plan.scopeLabel,
						Rows:            appendPinnedShelfRow(p.HomeLayout, col),
						ApplyMode:       store.HomeApplyModeOnce,
						AppliedUsers:    map[int]string{},
						AppliedProfiles: map[string]string{},
						UpdatedAt:       now,
					})
				}
			case "user":
				found := false
				for i := range p.ScopedHomeLayouts {
					if p.ScopedHomeLayouts[i].ScopeKind == "user" && p.ScopedHomeLayouts[i].TargetUserID == in.TargetUserID {
						p.ScopedHomeLayouts[i].Rows = appendPinnedShelfRow(p.ScopedHomeLayouts[i].Rows, col)
						p.ScopedHomeLayouts[i].UpdatedAt = now
						found = true
						break
					}
				}
				if !found {
					p.ScopedHomeLayouts = append(p.ScopedHomeLayouts, store.ScopedHomeLayout{
						ID:              store.NewScopedHomeLayoutID(),
						ScopeKind:       "user",
						TargetUserID:    in.TargetUserID,
						ProfileScope:    store.HomeProfileScopeAll,
						TargetLabel:     plan.scopeLabel,
						Rows:            appendPinnedShelfRow(p.HomeLayout, col),
						ApplyMode:       store.HomeApplyModeOnce,
						AppliedUsers:    map[int]string{},
						AppliedProfiles: map[string]string{},
						UpdatedAt:       now,
					})
				}
			case "profile", "profiles":
				for _, rec := range plan.recipients {
					uid := rec.member.NumericID()
					pid := rec.prof.ID
					found := false
					for i := range p.ScopedHomeLayouts {
						if p.ScopedHomeLayouts[i].ScopeKind == "profile" &&
							p.ScopedHomeLayouts[i].TargetUserID == uid &&
							p.ScopedHomeLayouts[i].TargetProfileID == pid {
							p.ScopedHomeLayouts[i].Rows = appendPinnedShelfRow(p.ScopedHomeLayouts[i].Rows, col)
							p.ScopedHomeLayouts[i].UpdatedAt = now
							found = true
							break
						}
					}
					if !found {
						p.ScopedHomeLayouts = append(p.ScopedHomeLayouts, store.ScopedHomeLayout{
							ID:              store.NewScopedHomeLayoutID(),
							ScopeKind:       "profile",
							TargetUserID:    uid,
							TargetProfileID: pid,
							TargetLabel:     fmt.Sprintf("%s / %s", rec.member.Username, rec.prof.Name),
							Rows:            appendPinnedShelfRow(p.HomeLayout, col),
							ApplyMode:       store.HomeApplyModeOnce,
							AppliedUsers:    map[int]string{},
							AppliedProfiles: map[string]string{},
							UpdatedAt:       now,
						})
					}
				}
			}
			return nil
		})
		if err != nil {
			unlock()
			return FamilyShelfShareResult{}, err
		}
		freshBin = updatedBin
		localScope := *scope
		localScope.bin = freshBin

		colsByID := make(map[string]store.SharedCollection)
		for _, c := range st.ListCollections(binID) {
			colsByID[c.ID] = c
		}
		colsByID[col.ID] = col

		appliedProfiles := make(map[string]string)
		appliedUsers := make(map[int]string)
		appliedScopedProfiles := make(map[string]map[string]string)
		appliedScopedUsers := make(map[string]map[int]string)

		for _, rec := range plan.recipients {
			uid := rec.member.NumericID()
			key := fmt.Sprintf("%d:%s", uid, rec.prof.ID)
			// Only push to Home for recipients whose mirror succeeded!
			if ms, ok := col.Mirrors[key]; ok && strings.TrimSpace(ms.LastError) != "" {
				homeErrors[key] = "Skipped Home pin because collection mirror sync failed."
				homeFailedCount++
				continue
			}
			effHome, matched := resolveEffectiveHomeLayoutForProfile(&localScope, uid, rec.member.NumericGroupID(), rec.prof)
			rows := appendPinnedShelfRow(effHome.Rows, col)
			if !matched {
				rows = appendPinnedShelfRow(freshBin.HomeLayout, col)
			}
			if pushErr := s.applyHomeRowsToProfile(ctx, st, cl, &localScope, rec.member, rec.prof, rows, colsByID, viewer.UserID); pushErr != nil {
				homeErrors[key] = pushErr.Error()
				homeFailedCount++
			} else {
				homePinnedKeys[key] = true
				homeAppliedCount++
				ts := now.Format(time.RFC3339)
				appliedProfiles[key] = ts
				appliedUsers[uid] = ts
				if effHome.ScopedLayoutID != "" {
					if appliedScopedProfiles[effHome.ScopedLayoutID] == nil {
						appliedScopedProfiles[effHome.ScopedLayoutID] = map[string]string{}
					}
					if appliedScopedUsers[effHome.ScopedLayoutID] == nil {
						appliedScopedUsers[effHome.ScopedLayoutID] = map[int]string{}
					}
					appliedScopedProfiles[effHome.ScopedLayoutID][key] = ts
					appliedScopedUsers[effHome.ScopedLayoutID][uid] = ts
				}
			}
		}
		_ = recordAppliedHomeLayouts(st, &localScope, appliedProfiles, appliedUsers, appliedScopedProfiles, appliedScopedUsers)
		unlock()
	}

	// Build truthful per-recipient outcome list
	outcomes := make([]FamilyShelfRecipientOutcome, 0, len(plan.recipients))
	syncedCount := 0
	failedCount := 0

	for _, rec := range plan.recipients {
		uid := rec.member.NumericID()
		key := fmt.Sprintf("%d:%s", uid, rec.prof.ID)
		ms, hasMirror := col.Mirrors[key]
		mirrorOK := hasMirror && strings.TrimSpace(ms.LastError) == ""
		mirrorErr := strings.TrimSpace(ms.LastError)
		if !hasMirror {
			mirrorErr = "Mirror was not synced for this profile."
		}
		if mirrorOK {
			syncedCount++
		} else {
			failedCount++
		}

		skipReasons := make([]string, 0, len(ms.SkippedItems))
		for _, si := range ms.SkippedItems {
			if strings.TrimSpace(si.Reason) != "" {
				skipReasons = append(skipReasons, fmt.Sprintf("%s: %s", si.Title, si.Reason))
			}
		}

		profName := strings.TrimSpace(rec.prof.Name)
		if profName == "" {
			profName = rec.member.Username
		}
		outcomes = append(outcomes, FamilyShelfRecipientOutcome{
			UserID:         uid,
			Username:       rec.member.Username,
			ProfileID:      rec.prof.ID,
			ProfileName:    profName,
			DisplayName:    formatShelfDisplayName(rec.member, rec.prof),
			SyncedItems:    ms.SyncedItems,
			SkippedItems:   max(ms.FilteredItems, len(ms.SkippedItems)),
			SkippedReasons: skipReasons,
			MirrorOK:       mirrorOK,
			MirrorError:    mirrorErr,
			HomePinned:     homePinnedKeys[key],
			HomeError:      homeErrors[key],
		})
	}

	partialFailure := failedCount > 0 || homeFailedCount > 0
	if col.LastSyncSummary != nil && col.LastSyncSummary.PartialFailure {
		partialFailure = true
	}

	detail := fmt.Sprintf("Shared shelf %q (%d synced, %d failed)", col.Title, syncedCount, failedCount)
	if in.PinToHome {
		detail += fmt.Sprintf(" · Pinned to Home (%d applied, %d failed)", homeAppliedCount, homeFailedCount)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "shelf.share",
		Target:        col.Title,
		Detail:        detail,
	})

	return FamilyShelfShareResult{
		BinCollectionID:   col.ID,
		CollectionTitle:   col.Title,
		TotalItems:        len(col.ItemIDs),
		PinToHome:         in.PinToHome,
		HomeScopeLabel:    plan.scopeLabel,
		PartialFailure:    partialFailure,
		SyncedCount:       syncedCount,
		FailedCount:       failedCount,
		HomeAppliedCount:  homeAppliedCount,
		HomeFailedCount:   homeFailedCount,
		RetryCollectionID: col.ID,
		Recipients:        outcomes,
	}, nil
}
