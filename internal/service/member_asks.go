package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const (
	maxPendingAsksPerMember = 5
	maxStoredMemberAsks     = 200
)

type MemberAskCreateInput struct {
	Kind              string `json:"kind"` // "extra_time" | "title_pass" | "reward_request"
	RequestedMinutes  int    `json:"requested_minutes,omitempty"`
	TargetRuleID      string `json:"target_rule_id,omitempty"`
	MediaItemID       string `json:"media_item_id,omitempty"`
	MediaTitle        string `json:"media_title,omitempty"`
	MediaType         string `json:"media_type,omitempty"`
	MediaYear         int    `json:"media_year,omitempty"`
	ContentRating     string `json:"content_rating,omitempty"`
	DurationHours     int    `json:"duration_hours,omitempty"`
	RewardPresetLabel string `json:"reward_preset_label,omitempty"`
	RequestedNote     string `json:"requested_note,omitempty"`
	Note              string `json:"note,omitempty"`
}

type MemberAskResolveInput struct {
	ManagerNote           string `json:"manager_note,omitempty"`
	OverrideMinutes       int    `json:"override_minutes,omitempty"`
	RewardMinutes         int    `json:"reward_minutes,omitempty"`
	OverrideDurationHours int    `json:"override_duration_hours,omitempty"`
}

func resolveViewerMemberScope(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	viewer Viewer,
) (store.Bin, *binScope, siloclient.AdminUser, int64, error) {
	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, err
	}

	var me siloclient.AdminUser
	foundMe := false
	for _, u := range users {
		if u.NumericID() == viewer.UserID {
			me = u
			foundMe = true
			break
		}
	}
	if !foundMe {
		me, _, err = cl.GetUser(ctx, viewer.UserID)
		if err != nil {
			return store.Bin{}, nil, siloclient.AdminUser{}, 0, err
		}
	}

	gid := me.NumericGroupID()
	var parentID int64
	if gid > 0 {
		for _, g := range groups {
			if g.NumericID() == gid {
				parentID = g.NumericParentID()
				break
			}
		}
	}
	bin, ok := st.FindBinByGroup(gid, parentID)
	if !ok {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, errNotFound("Your account is not assigned to a Bin.")
	}
	scope, err := buildBinScopeFromSnapshot(bin, groups, users)
	if err != nil {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, err
	}
	if !scope.memberIDSet[viewer.UserID] {
		return store.Bin{}, nil, siloclient.AdminUser{}, 0, errForbidden("Only Bin members can use My Bin self-service requests.")
	}
	return bin, scope, me, gid, nil
}

func resolveActingProfileForViewer(
	ctx context.Context,
	cl *siloclient.Client,
	viewer Viewer,
	fallbackName string,
) siloclient.UserProfile {
	if profs, err := cl.ListUserProfiles(ctx, viewer.UserID); err == nil && len(profs) > 0 {
		if pid := strings.TrimSpace(viewer.ProfileID); pid != "" {
			for _, p := range profs {
				if p.ID == pid {
					return p
				}
			}
		}
		return primaryProfile(profs)
	}
	name := strings.TrimSpace(viewer.ProfileName)
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}
	return siloclient.UserProfile{
		ID:        strings.TrimSpace(viewer.ProfileID),
		Name:      name,
		IsPrimary: viewer.ProfilePrimary || strings.TrimSpace(viewer.ProfileID) == "",
	}
}

func sortMemberAsks(asks []store.MemberAsk) {
	sort.Slice(asks, func(i, j int) bool {
		pi := asks[i].Status == store.MemberAskStatusPending
		pj := asks[j].Status == store.MemberAskStatusPending
		if pi != pj {
			return pi
		}
		ti := asks[i].CreatedAt
		tj := asks[j].CreatedAt
		if !pi {
			if asks[i].ResolvedAt != nil && !asks[i].ResolvedAt.IsZero() {
				ti = *asks[i].ResolvedAt
			}
			if asks[j].ResolvedAt != nil && !asks[j].ResolvedAt.IsZero() {
				tj = *asks[j].ResolvedAt
			}
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return asks[i].ID < asks[j].ID
	})
}

func cloneMemberAsk(a store.MemberAsk) store.MemberAsk {
	if a.ResolvedAt != nil {
		t := *a.ResolvedAt
		a.ResolvedAt = &t
	}
	return a
}

func listMemberAsksForUser(bin store.Bin, userID int) []store.MemberAsk {
	return listMemberAsksForViewer(bin, userID, true, "")
}

func listMemberAsksForViewer(bin store.Bin, userID int, isPrimaryProfile bool, scopedProfileID string) []store.MemberAsk {
	profID := strings.TrimSpace(scopedProfileID)
	out := make([]store.MemberAsk, 0)
	for _, a := range bin.MemberAsks {
		if a.UserID != userID {
			continue
		}
		if !isPrimaryProfile {
			if profID == "" || strings.TrimSpace(a.ProfileID) != profID {
				continue
			}
		}
		out = append(out, cloneMemberAsk(a))
	}
	sortMemberAsks(out)
	return out
}

func memberAskRuleSpecificity(scopeKind string) int {
	switch scopeKind {
	case "profile":
		return 0
	case "user":
		return 1
	case "sub_group":
		return 2
	case "bin":
		return 3
	default:
		return 4
	}
}

func resolveMemberAskTimeRule(
	st *store.Store,
	binID string,
	userID int,
	groupID int64,
	profileID string,
	requestedRuleID string,
	requireMatchIfRequested bool,
) (store.TimeRule, bool, error) {
	rules := st.ListTimeRules(binID)
	reqID := strings.TrimSpace(requestedRuleID)
	if reqID != "" {
		for _, r := range rules {
			if r.ID == reqID {
				if !ruleMatchesMemberViewer(r, userID, groupID, profileID) {
					if requireMatchIfRequested {
						return store.TimeRule{}, false, errBadRequest("Selected Time Control rule does not cover this member.")
					}
					break
				}
				return r, true, nil
			}
		}
		if requireMatchIfRequested {
			return store.TimeRule{}, false, errBadRequest("Selected Time Control rule was not found in this Bin.")
		}
	}

	var best *store.TimeRule
	bestRank := 99
	for i := range rules {
		r := rules[i]
		if !r.Enabled {
			continue
		}
		if !ruleMatchesMemberViewer(r, userID, groupID, profileID) {
			continue
		}
		rank := memberAskRuleSpecificity(r.ScopeKind)
		if best == nil || rank < bestRank {
			cp := r
			best = &cp
			bestRank = rank
		}
	}
	if best != nil {
		return *best, true, nil
	}
	return store.TimeRule{}, false, nil
}

func resolveBinCatalogProfile(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	fallbackUserID int,
	fallbackProfileID string,
) (int, string) {
	var searchUID int
	var searchPID string
	tryUserPrimary := func(uid int) bool {
		if uid <= 0 {
			return false
		}
		profs, pErr := cl.ListUserProfiles(ctx, uid)
		if pErr != nil || len(profs) == 0 {
			return false
		}
		pid := primaryProfileID(profs)
		if strings.TrimSpace(pid) == "" {
			return false
		}
		searchUID = uid
		searchPID = pid
		return true
	}

	// 1. Prefer a Bin manager who is a member directly in the parent Bin group.
	parentID := scope.parent.NumericID()
	for _, mid := range scope.bin.ManagerUserIDs {
		if m, ok := scope.memberByID[mid]; ok && m.NumericGroupID() == parentID {
			if tryUserPrimary(mid) {
				break
			}
		}
	}
	// 2. Otherwise any Bin manager who is a member of the Bin.
	if searchPID == "" {
		for _, mid := range scope.bin.ManagerUserIDs {
			if scope.memberIDSet[mid] && tryUserPrimary(mid) {
				break
			}
		}
	}
	// 3. Otherwise any member directly in the parent Bin group (for admin-only Bins).
	if searchPID == "" {
		for _, m := range scope.members {
			if m.NumericGroupID() == parentID && tryUserPrimary(m.NumericID()) {
				break
			}
		}
	}
	// 4. Fallback to the provided member's primary profile (or acting profile).
	if searchPID == "" && fallbackUserID > 0 {
		if !tryUserPrimary(fallbackUserID) {
			searchUID = fallbackUserID
			searchPID = strings.TrimSpace(fallbackProfileID)
		}
	}
	return searchUID, searchPID
}

func formatAuthoritativeCatalogTitle(item siloclient.CatalogItem) string {
	title := strings.TrimSpace(item.Title)
	series := strings.TrimSpace(item.SeriesTitle)
	if strings.EqualFold(strings.TrimSpace(item.Type), "episode") && series != "" {
		if item.SeasonNumber != nil && item.EpisodeNumber != nil && *item.SeasonNumber > 0 && *item.EpisodeNumber > 0 {
			if title != "" {
				return fmt.Sprintf("%s — S%dE%d %s", series, *item.SeasonNumber, *item.EpisodeNumber, title)
			}
			return fmt.Sprintf("%s — S%dE%d", series, *item.SeasonNumber, *item.EpisodeNumber)
		}
		if title != "" {
			return series + " — " + title
		}
		return series
	}
	if title != "" {
		return title
	}
	if series != "" {
		return series
	}
	return strings.TrimSpace(item.ContentID)
}

func (s *Service) resolveAuthoritativeBinTitle(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	fallbackUserID int,
	fallbackProfileID string,
	mediaItemID string,
	titleHint string,
) (siloclient.CatalogItem, error) {
	mediaID := strings.TrimSpace(mediaItemID)
	if mediaID == "" {
		return siloclient.CatalogItem{}, errBadRequest("media_item_id is required for a title_pass ask.")
	}
	searchUID, searchPID := resolveBinCatalogProfile(ctx, cl, scope, fallbackUserID, fallbackProfileID)
	if searchUID <= 0 || searchPID == "" {
		return siloclient.CatalogItem{}, errNotFound("Unable to verify title against this Bin's catalog.")
	}
	item, found, err := cl.LookupProfileCatalogItem(ctx, searchUID, searchPID, mediaID, titleHint)
	if err != nil {
		return siloclient.CatalogItem{}, err
	}
	if !found {
		return siloclient.CatalogItem{}, errNotFound("Requested title was not found in this Bin's allowed libraries.")
	}
	return item, nil
}

// SearchMyBinCatalogForPass searches the Bin's allowed libraries using a
// representative primary adult profile (preferring a Bin Manager in the Bin) so
// members on maturity-capped kid profiles can find titles to request a 24h pass.
func (s *Service) SearchMyBinCatalogForPass(ctx context.Context, viewer Viewer, query string, limit int) ([]siloclient.CatalogItem, error) {
	st, cl, err := s.deps()
	if err != nil {
		return nil, err
	}
	_, scope, _, _, err := resolveViewerMemberScope(ctx, st, cl, viewer)
	if err != nil {
		return nil, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCatalogRead, "Catalog search"); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 40 {
		limit = 16
	}

	searchUID, searchPID := resolveBinCatalogProfile(ctx, cl, scope, viewer.UserID, viewer.ProfileID)
	if searchUID <= 0 || searchPID == "" {
		return []siloclient.CatalogItem{}, nil
	}

	items, err := cl.SearchProfileCatalog(ctx, searchUID, searchPID, strings.TrimSpace(query), limit)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []siloclient.CatalogItem{}
	}
	return items, nil
}

func formatMemberAskSummary(ask store.MemberAsk) string {
	switch ask.Kind {
	case store.MemberAskKindExtraTime:
		base := fmt.Sprintf("+%dm extra screen time", ask.RequestedMinutes)
		if strings.TrimSpace(ask.TargetRuleName) != "" {
			base += fmt.Sprintf(" (%s)", ask.TargetRuleName)
		}
		return base
	case store.MemberAskKindTitlePass:
		hours := ask.DurationHours
		if hours <= 0 {
			hours = 24
		}
		label := fmt.Sprintf("%dh title pass for %q", hours, ask.MediaTitle)
		if strings.TrimSpace(ask.ContentRating) != "" {
			label += fmt.Sprintf(" (%s)", strings.TrimSpace(ask.ContentRating))
		}
		return label
	case store.MemberAskKindRewardRequest:
		label := strings.TrimSpace(ask.RewardPresetLabel)
		if label == "" {
			label = strings.TrimSpace(ask.RequestedNote)
		}
		if label == "" {
			label = strings.TrimSpace(ask.Note)
		}
		if label != "" {
			return fmt.Sprintf("Reward request: %s", label)
		}
		return "Reward request"
	default:
		return ask.Kind
	}
}

func (s *Service) CreateMyBinAsk(ctx context.Context, viewer Viewer, in MemberAskCreateInput) (store.MemberAsk, error) {
	st, cl, err := s.deps()
	if err != nil {
		return store.MemberAsk{}, err
	}
	bin, scope, me, gid, err := resolveViewerMemberScope(ctx, st, cl, viewer)
	if err != nil {
		return store.MemberAsk{}, err
	}

	note := strings.TrimSpace(in.Note)
	if len(note) > 240 {
		return store.MemberAsk{}, errBadRequest("Note must be 240 characters or fewer.")
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != store.MemberAskKindExtraTime && kind != store.MemberAskKindTitlePass && kind != store.MemberAskKindRewardRequest {
		return store.MemberAsk{}, errBadRequest("Ask kind must be extra_time, title_pass, or reward_request.")
	}

	actingProf := resolveActingProfileForViewer(ctx, cl, viewer, me.Username)
	profileName := strings.TrimSpace(actingProf.Name)
	if profileName == "" {
		profileName = me.Username
	}

	// For title_pass asks, resolve authoritative catalog metadata from Silo
	// BEFORE acquiring the Bin lock; ignore all caller-supplied title/rating/year/type.
	var authCatalogItem *siloclient.CatalogItem
	var titlePassHours int
	if kind == store.MemberAskKindTitlePass {
		if err := s.requireScope(ctx, siloclient.ScopeAdminUsersCatalogRead, "Title pass requests"); err != nil {
			return store.MemberAsk{}, err
		}
		if err := s.requireScope(ctx, siloclient.ScopeAdminUsersProfiles, "Title pass requests"); err != nil {
			return store.MemberAsk{}, err
		}
		mediaID := strings.TrimSpace(in.MediaItemID)
		if mediaID == "" {
			return store.MemberAsk{}, errBadRequest("media_item_id is required for a title_pass ask.")
		}
		if len(mediaID) > 160 {
			return store.MemberAsk{}, errBadRequest("media_item_id must be 160 characters or fewer.")
		}
		hours := in.DurationHours
		if hours == 0 {
			hours = 24
		}
		if hours < 1 || hours > 72 {
			return store.MemberAsk{}, errBadRequest("duration_hours must be between 1 and 72 hours.")
		}
		resolved, rErr := s.resolveAuthoritativeBinTitle(ctx, cl, scope, viewer.UserID, actingProf.ID, mediaID, strings.TrimSpace(in.MediaTitle))
		if rErr != nil {
			return store.MemberAsk{}, rErr
		}
		authCatalogItem = &resolved
		titlePassHours = hours
	}

	unlock := s.lockBin(bin.ID)
	locked := true
	release := func() {
		if locked {
			locked = false
			unlock()
		}
	}
	defer release()

	freshBin, err := st.GetBin(bin.ID)
	if err != nil {
		return store.MemberAsk{}, errNotFound("Bin not found.")
	}

	pendingCount := 0
	for _, existing := range freshBin.MemberAsks {
		if existing.UserID == viewer.UserID && existing.Status == store.MemberAskStatusPending {
			pendingCount++
		}
	}
	if pendingCount >= maxPendingAsksPerMember {
		return store.MemberAsk{}, &Error{
			Status:  http.StatusTooManyRequests,
			Message: "You already have 5 pending asks. Wait for your Bin Manager or cancel an older ask.",
		}
	}

	now := s.now().UTC()
	ask := store.MemberAsk{
		ID:               store.NewMemberAskID(),
		BinID:            freshBin.ID,
		UserID:           viewer.UserID,
		Username:         me.Username,
		ProfileID:        actingProf.ID,
		ProfileName:      profileName,
		IsPrimaryProfile: actingProf.IsPrimary,
		Kind:             kind,
		Status:           store.MemberAskStatusPending,
		Note:             note,
		CreatedAt:        now,
	}

	switch kind {
	case store.MemberAskKindExtraTime:
		mins := in.RequestedMinutes
		if mins == 0 {
			mins = 30
		}
		if mins < 5 || mins > 180 {
			return store.MemberAsk{}, errBadRequest("Requested extra time must be between 5 and 180 minutes.")
		}
		ask.RequestedMinutes = mins

		rule, foundRule, rErr := resolveMemberAskTimeRule(st, freshBin.ID, viewer.UserID, gid, actingProf.ID, in.TargetRuleID, strings.TrimSpace(in.TargetRuleID) != "")
		if rErr != nil {
			return store.MemberAsk{}, rErr
		}
		if foundRule {
			ask.TargetRuleID = rule.ID
			ask.TargetRuleName = rule.Name
		}

		// HH-14: Evaluate EffectivePolicyStatus (HH-07) so the member and adult
		// immediately know if bedtime or a pause still prevents playback.
		localScope := *scope
		localScope.bin = freshBin
		actingViewer := viewer
		actingViewer.ProfileID = actingProf.ID
		sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
		_, appliedEvals := s.buildMemberTimeStatuses(ctx, st, cl, &localScope, actingViewer, gid, sessions, sessErr == nil)
		var subGroupPtr *siloclient.AccessGroup
		if gid > 0 && gid != localScope.parent.NumericID() {
			if g, ok := localScope.groupByID[gid]; ok {
				cp := g
				subGroupPtr = &cp
			}
		}
		terms := s.currentTerms()
		eff := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
			Bin:               freshBin,
			ParentGroup:       localScope.parent,
			SubGroup:          subGroupPtr,
			Member:            me,
			ProfileID:         actingProf.ID,
			ApplicableRules:   appliedEvals,
			FallbackTimezone:  householdDefaultTimezone(st.ListTimeRules(freshBin.ID)),
			SessionsAvailable: sessErr == nil,
			Freshness:         PolicyFreshnessLive,
			Now:               now,
			Terms:             &terms,
		})
		if eff.Status == PolicyStatusBlocked && !eff.ExtraTimeHelps && strings.TrimSpace(eff.ExtraTimeCaveat) != "" {
			ask.Caveat = strings.TrimSpace(eff.ExtraTimeCaveat)
		}

	case store.MemberAskKindTitlePass:
		ask.MediaItemID = strings.TrimSpace(authCatalogItem.ContentID)
		ask.MediaTitle = formatAuthoritativeCatalogTitle(*authCatalogItem)
		ask.MediaType = strings.TrimSpace(authCatalogItem.Type)
		ask.MediaYear = authCatalogItem.Year
		ask.ContentRating = strings.TrimSpace(authCatalogItem.ContentRating)
		ask.DurationHours = titlePassHours

	case store.MemberAskKindRewardRequest:
		terms := s.currentTerms()
		if !freshBin.TimeBankConfig.Enabled {
			return store.MemberAsk{}, errForbidden(fmt.Sprintf("%s %ss are not enabled for this %s.", terms.TimeBank, strings.ToLower(terms.Reward), terms.GroupSingular))
		}
		presetLabel := strings.TrimSpace(in.RewardPresetLabel)
		if len([]rune(presetLabel)) > store.MaxRewardNotePresetLength {
			presetLabel = strings.TrimSpace(string([]rune(presetLabel)[:store.MaxRewardNotePresetLength]))
		}
		reqNote := strings.TrimSpace(in.RequestedNote)
		if reqNote == "" {
			reqNote = note
		}
		if len([]rune(reqNote)) > 240 {
			return store.MemberAsk{}, errBadRequest("Reward request note must be 240 characters or fewer.")
		}
		if presetLabel == "" && reqNote == "" {
			return store.MemberAsk{}, errBadRequest("Describe what you completed or select a reward preset.")
		}
		// SECURITY INVARIANT (HH-21): Member-supplied minute values are ALWAYS IGNORED!
		// Only the approving adult chooses the authoritative reward minutes.
		ask.RequestedMinutes = 0
		ask.RewardPresetLabel = presetLabel
		ask.RequestedNote = reqNote
		if ask.Note == "" {
			if reqNote != "" {
				ask.Note = reqNote
			} else {
				ask.Note = presetLabel
			}
		}
	}

	updatedBin, err := st.UpdateBin(freshBin.ID, func(p *store.Bin) error {
		p.MemberAsks = append([]store.MemberAsk{ask}, p.MemberAsks...)
		if len(p.MemberAsks) > maxStoredMemberAsks {
			p.MemberAsks = p.MemberAsks[:maxStoredMemberAsks]
		}
		return nil
	})
	if err != nil {
		return store.MemberAsk{}, err
	}

	summary := formatMemberAskSummary(ask)
	detail := fmt.Sprintf("Profile %s asked for %s", profileName, summary)
	if note != "" {
		detail += " — " + note
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         freshBin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: me.Username,
		Action:        "member_ask.create",
		Target:        me.Username,
		Detail:        detail,
	})

	release()

	// HH-04: Enqueue deduplicated in-app notifications for household adults ONLY
	// AFTER durable state has committed (best-effort, never blocking).
	s.enqueueBinNotificationsPostCommit(updatedBin.ID, buildAskPendingNotifications(updatedBin, ask, now, s.currentTerms()))

	fields := []webhookField{
		{Name: "Member", Value: me.Username, Inline: true},
		{Name: "Profile", Value: profileName, Inline: true},
		{Name: "Request", Value: summary, Inline: false},
	}
	if note != "" {
		fields = append(fields, webhookField{Name: "Note", Value: note, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, freshBin.ID, WebhookEventMemberAsk, "create:"+ask.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Member Ask: %s (%s)", me.Username, summary),
		Description: fmt.Sprintf("%s (profile %s) asked for %s in %s.", me.Username, profileName, summary, freshBin.Name),
		Color:       0x3b82f6,
		Fields:      fields,
		Timestamp:   now,
	})

	return cloneMemberAsk(ask), nil
}

func (s *Service) CancelMyBinAsk(ctx context.Context, viewer Viewer, askID string) error {
	st, cl, err := s.deps()
	if err != nil {
		return err
	}
	bin, _, me, _, err := resolveViewerMemberScope(ctx, st, cl, viewer)
	if err != nil {
		return err
	}
	askID = strings.TrimSpace(askID)
	if askID == "" {
		return errBadRequest("Ask ID is required.")
	}

	unlock := s.lockBin(bin.ID)
	defer unlock()

	var removed store.MemberAsk
	if _, err := st.UpdateBin(bin.ID, func(p *store.Bin) error {
		idx := -1
		for i, a := range p.MemberAsks {
			if a.ID == askID {
				idx = i
				break
			}
		}
		if idx == -1 {
			return store.ErrMemberAskNotFound
		}
		target := p.MemberAsks[idx]
		if target.UserID != viewer.UserID {
			return errForbidden("You can only cancel your own asks.")
		}
		if !viewer.ProfilePrimary {
			viewerProfID := strings.TrimSpace(viewer.ProfileID)
			if viewerProfID == "" || strings.TrimSpace(target.ProfileID) != viewerProfID {
				return errForbidden("You can only cancel asks submitted by your active profile.")
			}
		}
		if target.Status != store.MemberAskStatusPending {
			if rcpt, ok := findApprovalReceipt(*p, askReceiptKind(target.Kind), target.ID); ok {
				return errAlreadyDecidedConflict(rcpt)
			}
			return errAlreadyDecidedConflict(synthesizeReceiptFromAsk(target))
		}
		removed = target
		p.MemberAsks = append(p.MemberAsks[:idx], p.MemberAsks[idx+1:]...)
		store.AppendApprovalReceipt(p, store.DecisionReceipt{
			ID:                store.NewDecisionReceiptID(),
			ItemKind:          askReceiptKind(target.Kind),
			ItemID:            target.ID,
			Subject:           formatMemberAskSummary(target),
			TargetUserID:      target.UserID,
			TargetUsername:    target.Username,
			TargetProfileID:   target.ProfileID,
			TargetProfileName: target.ProfileName,
			Decision:          store.ReceiptDecisionCancelled,
			DecidedByUserID:   viewer.UserID,
			DecidedByUsername: me.Username,
			DecidedAt:         s.now().UTC(),
			EffectiveResult:   "Cancelled by requester",
			StillEffective:    false,
		})
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrMemberAskNotFound) {
			return errNotFound("Member ask not found.")
		}
		return err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: me.Username,
		Action:        "member_ask.cancel",
		Target:        me.Username,
		Detail:        fmt.Sprintf("Cancelled pending ask for %s", formatMemberAskSummary(removed)),
	})
	return nil
}

func (s *Service) ListBinMemberAsks(ctx context.Context, binID string, viewer Viewer) ([]store.MemberAsk, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	out := make([]store.MemberAsk, 0, len(scope.bin.MemberAsks))
	for _, a := range scope.bin.MemberAsks {
		out = append(out, cloneMemberAsk(a))
	}
	sortMemberAsks(out)
	return out, nil
}

func (s *Service) ApproveBinMemberAsk(ctx context.Context, binID, askID string, viewer Viewer, in MemberAskResolveInput) (store.MemberAsk, error) {
	askID = strings.TrimSpace(askID)
	if askID == "" {
		return store.MemberAsk{}, errBadRequest("Ask ID is required.")
	}
	managerNote := strings.TrimSpace(in.ManagerNote)
	if len(managerNote) > 240 {
		return store.MemberAsk{}, errBadRequest("Manager note must be 240 characters or fewer.")
	}

	unlock := s.lockBin(binID)
	locked := true
	release := func() {
		if locked {
			locked = false
			unlock()
		}
	}
	defer release()

	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.MemberAsk{}, err
	}

	var ask store.MemberAsk
	found := false
	for _, a := range scope.bin.MemberAsks {
		if a.ID == askID {
			ask = cloneMemberAsk(a)
			found = true
			break
		}
	}
	if !found {
		if rcpt, ok := findApprovalReceipt(scope.bin, "", askID); ok && rcpt.Decision == store.ReceiptDecisionCancelled {
			return store.MemberAsk{}, errAlreadyDecidedConflict(rcpt)
		}
		return store.MemberAsk{}, errNotFound("Member ask not found.")
	}
	if ask.Status != store.MemberAskStatusPending {
		if rcpt, ok := findApprovalReceipt(scope.bin, askReceiptKind(ask.Kind), ask.ID); ok {
			return store.MemberAsk{}, errAlreadyDecidedConflict(rcpt)
		}
		return store.MemberAsk{}, errAlreadyDecidedConflict(synthesizeReceiptFromAsk(ask))
	}

	member, err := scope.assertMemberInBin(ask.UserID)
	if err != nil {
		return store.MemberAsk{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, member.NumericID()) {
		// Allow authorized household adults (e.g. a spouse Helper) to approve asks
		// submitted by verified non-primary child profiles living on a protected
		// manager's shared adult login, while still blocking mutations on the
		// manager's own account or adult/primary profiles.
		allowedChildProfile := false
		if pid := strings.TrimSpace(ask.ProfileID); pid != "" {
			if profs, pErr := cl.ListUserProfiles(ctx, member.NumericID()); pErr == nil {
				for i := range profs {
					if profs[i].ID == pid {
						cp := profs[i]
						allowedChildProfile = canQuickActOnTarget(viewer, scope.bin, member.NumericID(), &cp)
						break
					}
				}
			}
		}
		if !allowedChildProfile {
			return store.MemberAsk{}, errForbidden("Only a server administrator can approve asks for another Bin Manager.")
		}
	}

	now := s.now().UTC()
	var grantSummary string
	var savedAsk store.MemberAsk
	var committedReceipt store.DecisionReceipt

	switch ask.Kind {
	case store.MemberAskKindExtraTime:
		mins := ask.RequestedMinutes
		if in.OverrideMinutes > 0 {
			mins = in.OverrideMinutes
			if mins < 5 {
				mins = 5
			} else if mins > 180 {
				mins = 180
			}
		}
		if mins <= 0 {
			mins = 30
		}

		rule, foundRule, rErr := resolveMemberAskTimeRule(st, scope.bin.ID, member.NumericID(), member.NumericGroupID(), ask.ProfileID, ask.TargetRuleID, false)
		if rErr != nil {
			return store.MemberAsk{}, rErr
		}
		if !foundRule {
			return store.MemberAsk{}, errBadRequest("No active Time Control rule found for this member.")
		}

		bonusNote := "Approved member ask"
		if managerNote != "" {
			bonusNote = "Approved ask: " + managerNote
		} else if ask.Note != "" {
			bonusNote = "Approved ask: " + ask.Note
		}

		targetDisplay := strings.TrimSpace(ask.ProfileName)
		if targetDisplay == "" {
			targetDisplay = member.Username
		}

		// F06: Commit the bonus adjustment, ask resolution, and DecisionReceipt
		// atomically in ONE Store transaction so a failed save never leaves a
		// granted bonus with a retryable pending ask.
		extraTerms := s.currentTerms()
		updatedRule, committedAsk, appliedDelta, err := st.ApproveExtraTimeAskAtomic(
			scope.bin.ID,
			ask.ID,
			rule.ID,
			func(r *store.TimeRule) (int, error) {
				return mutateTimeRuleBonus(r, mins, false, bonusNote, viewer.UserID, viewer.UserName, now)
			},
			func(b *store.Bin, a *store.MemberAsk, updated store.TimeRule, applied int) error {
				if a.Status != store.MemberAskStatusPending {
					if rcpt, ok := findApprovalReceipt(*b, askReceiptKind(a.Kind), a.ID); ok {
						return errAlreadyDecidedConflict(rcpt)
					}
					return errAlreadyDecidedConflict(synthesizeReceiptFromAsk(*a))
				}
				resolvedAt := now
				a.RequestedMinutes = applied
				if a.RequestedMinutes <= 0 {
					a.RequestedMinutes = mins
				}
				effResult, caveat := memberAskEffectiveResultWithBedtime(scope, updated, targetDisplay, a.RequestedMinutes, now, extraTerms)
				a.TargetRuleID = updated.ID
				a.TargetRuleName = updated.Name
				a.Status = store.MemberAskStatusApproved
				a.ResolvedAt = &resolvedAt
				a.ResolvedByUserID = viewer.UserID
				a.ResolvedByUsername = viewer.UserName
				a.ManagerNote = managerNote
				if caveat != "" {
					a.Caveat = caveat
				}
				committedReceipt = store.AppendApprovalReceipt(b, store.DecisionReceipt{
					ID:                store.NewDecisionReceiptID(),
					OperationID:       "ask:" + a.ID,
					ItemKind:          store.ReceiptItemKindExtraTimeAsk,
					ItemID:            a.ID,
					Subject:           formatMemberAskSummary(*a),
					TargetUserID:      a.UserID,
					TargetUsername:    member.Username,
					TargetProfileID:   a.ProfileID,
					TargetProfileName: targetDisplay,
					Decision:          store.ReceiptDecisionApproved,
					DecidedByUserID:   viewer.UserID,
					DecidedByUsername: viewer.UserName,
					DecidedAt:         now,
					ReplyNote:         managerNote,
					EffectiveResult:   effResult,
					Caveat:            caveat,
					StillEffective:    true,
				})
				if b.SetupChecklist.FirstApprovalTestedAt == nil {
					ts := now
					b.SetupChecklist.FirstApprovalTestedAt = &ts
					b.SetupChecklist.UpdatedAt = now
				}
				return nil
			},
		)
		if err != nil {
			if errors.Is(err, store.ErrMemberAskNotFound) {
				return store.MemberAsk{}, errNotFound("Member ask not found.")
			}
			if errors.Is(err, store.ErrTimeRuleNotFound) {
				return store.MemberAsk{}, errNotFound("Time rule not found.")
			}
			return store.MemberAsk{}, err
		}
		s.clearRuleWarnings(updatedRule.ID)
		savedAsk = committedAsk
		grantSummary = fmt.Sprintf("+%dm extra time on %q", appliedDelta, updatedRule.Name)

	case store.MemberAskKindTitlePass:
		hours := ask.DurationHours
		if in.OverrideDurationHours > 0 {
			hours = in.OverrideDurationHours
			if hours < 1 {
				hours = 1
			} else if hours > 72 {
				hours = 72
			}
		}
		if hours <= 0 {
			hours = 24
		}

		profileID := strings.TrimSpace(ask.ProfileID)
		if profileID == "" {
			if profs, pErr := cl.ListUserProfiles(ctx, member.NumericID()); pErr == nil && len(profs) > 0 {
				profileID = primaryProfileID(profs)
			}
		}
		if profileID == "" {
			return store.MemberAsk{}, errBadRequest("Could not resolve a target profile for this title pass.")
		}

		// Re-validate the requested media_item_id against Silo's authoritative
		// Bin-scoped catalog before granting the title pass.
		authItem, authErr := s.resolveAuthoritativeBinTitle(ctx, cl, scope, member.NumericID(), profileID, ask.MediaItemID, ask.MediaTitle)
		if authErr != nil {
			return store.MemberAsk{}, authErr
		}
		ask.MediaItemID = strings.TrimSpace(authItem.ContentID)
		ask.MediaTitle = formatAuthoritativeCatalogTitle(authItem)
		ask.MediaType = strings.TrimSpace(authItem.Type)
		ask.MediaYear = authItem.Year
		ask.ContentRating = strings.TrimSpace(authItem.ContentRating)

		passReason := managerNote
		if passReason == "" {
			passReason = ask.Note
		}
		if passReason == "" {
			passReason = "Approved member ask"
		}

		// F06: Persist write-ahead pass with AskID/OperationID before mutating Silo,
		// then commit active pass + approved ask + DecisionReceipt atomically in one
		// Store transaction. Retrying after a failed commit reconciles idempotently
		// without double-granting.
		passTerms := s.currentTerms()
		passView, err := s.createBinTimedPassWithOptionsLocked(ctx, st, cl, scope, viewer, TimedPassCreateInput{
			UserID:        member.NumericID(),
			ProfileID:     profileID,
			Kind:          "title_unlock",
			DurationHours: float64(hours),
			TitleID:       ask.MediaItemID,
			TitleName:     ask.MediaTitle,
			TitleRating:   ask.ContentRating,
			Reason:        passReason,
		}, timedPassCreateOptions{
			AskID:       ask.ID,
			OperationID: "ask:" + ask.ID,
			CommitFn: func(activePass store.TimedPass) (store.TimedPass, error) {
				committedPass, committedAsk, cErr := st.CompleteTitlePassAskAtomic(
					scope.bin.ID,
					ask.ID,
					activePass,
					func(b *store.Bin, a *store.MemberAsk, p store.TimedPass) error {
						if a.Status != store.MemberAskStatusPending {
							if rcpt, ok := findApprovalReceipt(*b, askReceiptKind(a.Kind), a.ID); ok {
								return errAlreadyDecidedConflict(rcpt)
							}
							return errAlreadyDecidedConflict(synthesizeReceiptFromAsk(*a))
						}
						resolvedAt := now
						a.MediaItemID = ask.MediaItemID
						a.MediaTitle = ask.MediaTitle
						a.MediaType = ask.MediaType
						a.MediaYear = ask.MediaYear
						a.ContentRating = ask.ContentRating
						a.DurationHours = hours
						a.ProfileID = p.ProfileID
						if p.ProfileName != "" {
							a.ProfileName = p.ProfileName
						}
						a.GrantedPassID = p.ID
						a.Status = store.MemberAskStatusApproved
						a.ResolvedAt = &resolvedAt
						a.ResolvedByUserID = viewer.UserID
						a.ResolvedByUsername = viewer.UserName
						a.ManagerNote = managerNote

						profDisplay := strings.TrimSpace(a.ProfileName)
						if profDisplay == "" {
							profDisplay = member.Username
						}
						committedReceipt = store.AppendApprovalReceipt(b, store.DecisionReceipt{
							ID:                store.NewDecisionReceiptID(),
							OperationID:       "ask:" + a.ID,
							ItemKind:          store.ReceiptItemKindTitlePassAsk,
							ItemID:            a.ID,
							Subject:           formatMemberAskSummary(*a),
							TargetUserID:      a.UserID,
							TargetUsername:    member.Username,
							TargetProfileID:   a.ProfileID,
							TargetProfileName: profDisplay,
							Decision:          store.ReceiptDecisionApproved,
							DecidedByUserID:   viewer.UserID,
							DecidedByUsername: viewer.UserName,
							DecidedAt:         now,
							ReplyNote:         managerNote,
							EffectiveResult:   fmt.Sprintf("%dh %s granted for %q on %s", hours, passTerms.PassSingular, a.MediaTitle, profDisplay),
							StillEffective:    true,
						})
						if b.SetupChecklist.FirstApprovalTestedAt == nil {
							ts := now
							b.SetupChecklist.FirstApprovalTestedAt = &ts
							b.SetupChecklist.UpdatedAt = now
						}
						return nil
					},
				)
				if cErr != nil {
					if errors.Is(cErr, store.ErrMemberAskNotFound) {
						return store.TimedPass{}, errNotFound("Member ask not found.")
					}
					return store.TimedPass{}, cErr
				}
				savedAsk = committedAsk
				return committedPass, nil
			},
		})
		if err != nil {
			return store.MemberAsk{}, err
		}
		profName := savedAsk.ProfileName
		if profName == "" {
			profName = passView.ProfileName
		}
		grantSummary = fmt.Sprintf("%dh title pass for %q on %s", hours, savedAsk.MediaTitle, profName)

	case store.MemberAskKindRewardRequest:
		// Authoritative adult-chosen reward minutes (NEVER taken from member submission!).
		adultMins := in.RewardMinutes
		if adultMins <= 0 {
			adultMins = in.OverrideMinutes
		}
		if adultMins <= 0 {
			adultMins = 15
		}
		if adultMins < 5 || adultMins > 360 {
			return store.MemberAsk{}, errBadRequest("Reward minutes must be between 5 and 360 minutes.")
		}

		// Verify authoritative profile ownership & primary vs secondary status so
		// secondary/child profiles ALWAYS credit their own isolated profile balance.
		targetProfileID := strings.TrimSpace(ask.ProfileID)
		targetIsPrimary := ask.IsPrimaryProfile || targetProfileID == ""
		if targetProfileID != "" {
			if profs, pErr := cl.ListUserProfiles(ctx, member.NumericID()); pErr == nil {
				for _, pr := range profs {
					if pr.ID == targetProfileID {
						targetIsPrimary = pr.IsPrimary
						break
					}
				}
			}
		}
		targetDisplay := strings.TrimSpace(ask.ProfileName)
		if targetDisplay == "" {
			targetDisplay = member.Username
		}

		// Check whether bedtime still applies so member & receipt state this clearly.
		terms := s.currentTerms()
		bedtimeCaveat := ""
		if rule, foundRule, rErr := resolveMemberAskTimeRule(st, scope.bin.ID, member.NumericID(), member.NumericGroupID(), targetProfileID, "", false); rErr == nil && foundRule && len(rule.AllowedWindows) > 0 {
			sched := evaluateSchedule(rule.AllowedWindows, rule.Timezone, now)
			loc := loadRuleLocation(rule.Timezone)
			if !sched.InAllowedWindow {
				if sched.NextChangeAt != nil {
					bedtimeCaveat = fmt.Sprintf("Earned minutes do not override %s (viewing opens at %s).", terms.Schedules, formatShortClockForHeadline(*sched.NextChangeAt, now, loc))
				} else {
					bedtimeCaveat = fmt.Sprintf("Earned minutes do not override %s.", terms.Schedules)
				}
			} else if sched.NextChangeAt != nil {
				bedtimeCaveat = fmt.Sprintf("Earned minutes can be redeemed today, but %s still starts at %s.", terms.ScheduleClosed, formatShortClockForHeadline(*sched.NextChangeAt, now, loc))
			}
		}

		txNote := strings.TrimSpace(ask.RewardPresetLabel)
		if txNote == "" {
			txNote = strings.TrimSpace(ask.RequestedNote)
		}
		if txNote == "" {
			txNote = strings.TrimSpace(ask.Note)
		}
		if managerNote != "" {
			if txNote != "" {
				txNote = txNote + " — " + managerNote
			} else {
				txNote = managerNote
			}
		}
		if txNote == "" {
			txNote = "Approved reward request"
		}

		var credited int
		var nextBal int
		// HH-21 ATOMIC SINGLE STORE COMMIT: updates ask.Status = "approved",
		// credits profile-scoped bank balance (clamped to max_bank_balance_minutes),
		// appends bank tx, and appends DecisionReceipt in ONE atomic saveLocked()!
		_, err := st.UpdateBin(scope.bin.ID, func(b *store.Bin) error {
			if !b.TimeBankConfig.Enabled {
				return errForbidden(fmt.Sprintf("%s %ss are currently disabled for this %s.", terms.TimeBank, strings.ToLower(terms.Reward), terms.GroupSingular))
			}
			askIdx := -1
			for i := range b.MemberAsks {
				if b.MemberAsks[i].ID == ask.ID {
					askIdx = i
					break
				}
			}
			if askIdx == -1 {
				return store.ErrMemberAskNotFound
			}
			a := &b.MemberAsks[askIdx]
			if a.Status != store.MemberAskStatusPending {
				if rcpt, ok := findApprovalReceipt(*b, askReceiptKind(a.Kind), a.ID); ok {
					return errAlreadyDecidedConflict(rcpt)
				}
				return errAlreadyDecidedConflict(synthesizeReceiptFromAsk(*a))
			}

			if b.TimeBanks == nil {
				b.TimeBanks = make(map[int]store.MemberScreenTimeBank)
			}
			bank := b.TimeBanks[member.NumericID()]
			bank.UserID = member.NumericID()
			bank.Username = member.Username
			maxBal := b.TimeBankConfig.MaxBankBalanceMins
			if maxBal <= 0 {
				maxBal = 180
			}
			prevBal := getProfileScopedBankBalance(bank, targetProfileID, targetIsPrimary)
			nextBal = prevBal + adultMins
			if nextBal > maxBal {
				nextBal = maxBal
			}
			if nextBal < prevBal {
				nextBal = prevBal
			}
			credited = nextBal - prevBal

			setMemberBankBalance(&bank, targetProfileID, targetIsPrimary, nextBal)
			tx := store.ScreenTimeBankTx{
				ID:            store.NewTimeBankTxID(),
				Timestamp:     now,
				Kind:          store.TimeBankTxDeposit,
				Minutes:       credited,
				BalanceAfter:  nextBal,
				ProfileID:     targetProfileID,
				ProfileName:   targetDisplay,
				Note:          txNote,
				ActorUserID:   viewer.UserID,
				ActorUsername: viewer.UserName,
			}
			bank.Transactions = append([]store.ScreenTimeBankTx{tx}, bank.Transactions...)
			if len(bank.Transactions) > maxTimeBankTxsPerMember {
				bank.Transactions = bank.Transactions[:maxTimeBankTxsPerMember]
			}
			b.TimeBanks[member.NumericID()] = bank

			resolvedAt := now
			a.Status = store.MemberAskStatusApproved
			a.ApprovedMinutes = adultMins
			a.CreditedMinutes = credited
			a.ResolvedAt = &resolvedAt
			a.ResolvedByUserID = viewer.UserID
			a.ResolvedByUsername = viewer.UserName
			a.ManagerNote = managerNote
			if bedtimeCaveat != "" {
				a.Caveat = bedtimeCaveat
			}
			savedAsk = cloneMemberAsk(*a)

			effResult := fmt.Sprintf("+%dm credited to %s's %s (balance: %dm)", credited, targetDisplay, terms.TimeBank, nextBal)
			if credited < adultMins {
				effResult = fmt.Sprintf("+%dm credited to %s's %s (clamped from +%dm by %dm balance cap; balance: %dm)", credited, targetDisplay, terms.TimeBank, adultMins, maxBal, nextBal)
			}

			committedReceipt = store.AppendApprovalReceipt(b, store.DecisionReceipt{
				ID:                store.NewDecisionReceiptID(),
				OperationID:       "ask:" + a.ID,
				ItemKind:          store.ReceiptItemKindRewardRequestAsk,
				ItemID:            a.ID,
				Subject:           formatMemberAskSummary(*a),
				TargetUserID:      a.UserID,
				TargetUsername:    member.Username,
				TargetProfileID:   a.ProfileID,
				TargetProfileName: targetDisplay,
				Decision:          store.ReceiptDecisionApproved,
				DecidedByUserID:   viewer.UserID,
				DecidedByUsername: viewer.UserName,
				DecidedAt:         now,
				ReplyNote:         managerNote,
				EffectiveResult:   effResult,
				Caveat:            bedtimeCaveat,
				StillEffective:    true,
			})
			if b.SetupChecklist.FirstApprovalTestedAt == nil {
				ts := now
				b.SetupChecklist.FirstApprovalTestedAt = &ts
				b.SetupChecklist.UpdatedAt = now
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, store.ErrMemberAskNotFound) {
				return store.MemberAsk{}, errNotFound("Member ask not found.")
			}
			return store.MemberAsk{}, err
		}
		grantSummary = fmt.Sprintf("+%dm reward credit for %s (balance: %dm)", credited, targetDisplay, nextBal)

	default:
		return store.MemberAsk{}, errBadRequest("Unsupported member ask kind.")
	}

	detail := fmt.Sprintf("Approved %s", grantSummary)
	if managerNote != "" {
		detail += " — " + managerNote
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   committedReceipt.OperationID,
		Timestamp:     now,
		BinID:         scope.bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member_ask.approve",
		Target:        member.Username,
		Detail:        detail,
	})

	binSnapshot := scope.bin
	binIDCopy := scope.bin.ID
	binNameCopy := scope.bin.Name
	release()

	// HH-04: Enqueue privacy-safe member outcome notification ONLY AFTER durable commit.
	if committedReceipt.ID != "" {
		s.enqueueBinNotificationsPostCommit(binIDCopy, []store.InAppNotification{
			buildOutcomeNotificationForReceipt(binSnapshot, committedReceipt, now, s.currentTerms()),
		})
	}

	fields := []webhookField{
		{Name: "Member", Value: member.Username, Inline: true},
		{Name: "Approved By", Value: viewer.UserName, Inline: true},
		{Name: "Granted", Value: grantSummary, Inline: false},
	}
	if managerNote != "" {
		fields = append(fields, webhookField{Name: "Manager Note", Value: managerNote, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, binIDCopy, WebhookEventMemberAsk, "approve:"+savedAsk.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Member Ask Approved: %s", member.Username),
		Description: fmt.Sprintf("%s approved %s's ask (%s) in %s.", viewer.UserName, member.Username, grantSummary, binNameCopy),
		Color:       0x10b981,
		Fields:      fields,
		Timestamp:   now,
	})

	return savedAsk, nil
}

func (s *Service) DeclineBinMemberAsk(ctx context.Context, binID, askID string, viewer Viewer, in MemberAskResolveInput) (store.MemberAsk, error) {
	askID = strings.TrimSpace(askID)
	if askID == "" {
		return store.MemberAsk{}, errBadRequest("Ask ID is required.")
	}
	managerNote := strings.TrimSpace(in.ManagerNote)
	if len(managerNote) > 240 {
		return store.MemberAsk{}, errBadRequest("Manager note must be 240 characters or fewer.")
	}

	unlock := s.lockBin(binID)
	locked := true
	release := func() {
		if locked {
			locked = false
			unlock()
		}
	}
	defer release()

	st, _, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.MemberAsk{}, err
	}

	now := s.now().UTC()
	var savedAsk store.MemberAsk
	var committedReceipt store.DecisionReceipt
	updatedBin, err := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
		for i := range p.MemberAsks {
			if p.MemberAsks[i].ID != askID {
				continue
			}
			if p.MemberAsks[i].Status != store.MemberAskStatusPending {
				if rcpt, ok := findApprovalReceipt(*p, askReceiptKind(p.MemberAsks[i].Kind), p.MemberAsks[i].ID); ok {
					return errAlreadyDecidedConflict(rcpt)
				}
				return errAlreadyDecidedConflict(synthesizeReceiptFromAsk(p.MemberAsks[i]))
			}
			resolvedAt := now
			p.MemberAsks[i].Status = store.MemberAskStatusDeclined
			p.MemberAsks[i].ResolvedAt = &resolvedAt
			p.MemberAsks[i].ResolvedByUserID = viewer.UserID
			p.MemberAsks[i].ResolvedByUsername = viewer.UserName
			p.MemberAsks[i].ManagerNote = managerNote
			savedAsk = cloneMemberAsk(p.MemberAsks[i])

			profDisplay := strings.TrimSpace(savedAsk.ProfileName)
			if profDisplay == "" {
				profDisplay = savedAsk.Username
			}
			eff := "Declined"
			if managerNote != "" {
				eff = "Declined: " + managerNote
			}
			committedReceipt = store.AppendApprovalReceipt(p, store.DecisionReceipt{
				ID:                store.NewDecisionReceiptID(),
				OperationID:       "ask:" + savedAsk.ID,
				ItemKind:          askReceiptKind(savedAsk.Kind),
				ItemID:            savedAsk.ID,
				Subject:           formatMemberAskSummary(savedAsk),
				TargetUserID:      savedAsk.UserID,
				TargetUsername:    savedAsk.Username,
				TargetProfileID:   savedAsk.ProfileID,
				TargetProfileName: profDisplay,
				Decision:          store.ReceiptDecisionDeclined,
				DecidedByUserID:   viewer.UserID,
				DecidedByUsername: viewer.UserName,
				DecidedAt:         now,
				ReplyNote:         managerNote,
				EffectiveResult:   eff,
				StillEffective:    false,
			})
			if p.SetupChecklist.FirstApprovalTestedAt == nil {
				ts := now
				p.SetupChecklist.FirstApprovalTestedAt = &ts
				p.SetupChecklist.UpdatedAt = now
			}
			return nil
		}
		if rcpt, ok := findApprovalReceipt(*p, "", askID); ok && rcpt.Decision == store.ReceiptDecisionCancelled {
			return errAlreadyDecidedConflict(rcpt)
		}
		return store.ErrMemberAskNotFound
	})
	if err != nil {
		if errors.Is(err, store.ErrMemberAskNotFound) {
			return store.MemberAsk{}, errNotFound("Member ask not found.")
		}
		return store.MemberAsk{}, err
	}

	targetName := savedAsk.Username
	if m, ok := scope.memberByID[savedAsk.UserID]; ok && strings.TrimSpace(m.Username) != "" {
		targetName = m.Username
	}
	detail := fmt.Sprintf("Declined ask for %s", formatMemberAskSummary(savedAsk))
	if managerNote != "" {
		detail += " — " + managerNote
	}
	_ = s.recordAudit(st, store.AuditEntry{
		OperationID:   committedReceipt.OperationID,
		Timestamp:     now,
		BinID:         scope.bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member_ask.decline",
		Target:        targetName,
		Detail:        detail,
	})

	binIDCopy := scope.bin.ID
	release()

	if committedReceipt.ID != "" {
		s.enqueueBinNotificationsPostCommit(binIDCopy, []store.InAppNotification{
			buildOutcomeNotificationForReceipt(updatedBin, committedReceipt, now, s.currentTerms()),
		})
	}

	return savedAsk, nil
}
