package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// ============================================================================
// #7 Interactive New-Member Onboarding Wizard
// ============================================================================

type MemberOnboardingView struct {
	Config            store.BinOnboardingConfig `json:"config"`
	SourceLabel       string                    `json:"source_label,omitempty"`
	Completed         bool                      `json:"completed"`
	CompletedAt       string                    `json:"completed_at,omitempty"`
	HomeLayoutApplied bool                      `json:"home_layout_applied"`
}

type BinOnboardingView struct {
	store.BinOnboardingConfig
	SubBinOverrides map[int64]store.BinOnboardingConfig `json:"sub_bin_overrides,omitempty"`
}

func isBinOnboardingUnconfigured(cfg store.BinOnboardingConfig) bool {
	return cfg.UpdatedAt == nil &&
		!cfg.Enabled &&
		strings.TrimSpace(cfg.Headline) == "" &&
		strings.TrimSpace(cfg.WelcomeMessage) == "" &&
		len(cfg.HouseRules) == 0 &&
		len(cfg.CustomAppLinks) == 0
}

func defaultBinOnboardingConfig(binName string) store.BinOnboardingConfig {
	name := strings.TrimSpace(binName)
	if name == "" {
		name = "My Bin"
	}
	return store.BinOnboardingConfig{
		Enabled:        true,
		Headline:       "Welcome to " + name,
		WelcomeMessage: "Follow these quick steps to get the best streaming experience in our Bin.",
		HouseRules: []string{
			"Keep quality on Original / Direct Play when possible to save shared transcode slots.",
			"Use the Requests page to ask for new movies or shows.",
			"Please sign out of hotel or shared TVs when you leave.",
		},
		ShowDirectPlayTips: true,
		ShowApplyHomeStep:  true,
		CustomAppLinks:     []store.OnboardingLink{},
	}
}

func normalizeStoredOnboarding(cfg store.BinOnboardingConfig) store.BinOnboardingConfig {
	if cfg.HouseRules == nil {
		cfg.HouseRules = []string{}
	}
	if cfg.CustomAppLinks == nil {
		cfg.CustomAppLinks = []store.OnboardingLink{}
	}
	return cfg
}

func effectiveBinOnboarding(bin store.Bin) store.BinOnboardingConfig {
	if isBinOnboardingUnconfigured(bin.Onboarding) {
		return defaultBinOnboardingConfig(bin.Name)
	}
	return normalizeStoredOnboarding(bin.Onboarding)
}

func effectiveMemberOnboarding(bin store.Bin, memberGroupID int64, subGroupName string) (store.BinOnboardingConfig, string) {
	if memberGroupID > 0 && memberGroupID != bin.AccessGroupID && len(bin.SubBinOnboardings) > 0 {
		if override, ok := bin.SubBinOnboardings[memberGroupID]; ok {
			label := strings.TrimSpace(subGroupName)
			if label == "" {
				label = "Sub-Bin"
			}
			return normalizeStoredOnboarding(override), label
		}
	}
	return effectiveBinOnboarding(bin), "Bin Default"
}

func buildMemberOnboardingView(bin store.Bin, userID int, memberGroupID int64, subGroupName string) MemberOnboardingView {
	completedAt := strings.TrimSpace(bin.OnboardingCompleted[userID])
	homeApplied := strings.TrimSpace(bin.AppliedHomeUsers[userID]) != ""
	cfg, sourceLabel := effectiveMemberOnboarding(bin, memberGroupID, subGroupName)
	return MemberOnboardingView{
		Config:            cfg,
		SourceLabel:       sourceLabel,
		Completed:         completedAt != "",
		CompletedAt:       completedAt,
		HomeLayoutApplied: homeApplied,
	}
}

func buildBinOnboardingView(bin store.Bin) BinOnboardingView {
	var overrides map[int64]store.BinOnboardingConfig
	if len(bin.SubBinOnboardings) > 0 {
		overrides = make(map[int64]store.BinOnboardingConfig, len(bin.SubBinOnboardings))
		for gid, cfg := range bin.SubBinOnboardings {
			overrides[gid] = normalizeStoredOnboarding(cfg)
		}
	}
	return BinOnboardingView{
		BinOnboardingConfig: effectiveBinOnboarding(bin),
		SubBinOverrides:     overrides,
	}
}

func (s *Service) GetBinOnboarding(ctx context.Context, binID string, viewer Viewer) (BinOnboardingView, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinOnboardingView{}, err
	}
	return buildBinOnboardingView(scope.bin), nil
}

func validateBinOnboardingInput(binName string, in store.BinOnboardingConfig, now time.Time) (store.BinOnboardingConfig, error) {
	headline := strings.TrimSpace(in.Headline)
	if headline == "" && in.Enabled {
		headline = "Welcome to " + strings.TrimSpace(binName)
	}
	if len(headline) > 120 {
		return store.BinOnboardingConfig{}, errBadRequest("Onboarding headline must be 120 characters or fewer.")
	}
	msg := strings.TrimSpace(in.WelcomeMessage)
	if len(msg) > 1000 {
		return store.BinOnboardingConfig{}, errBadRequest("Welcome message must be 1000 characters or fewer.")
	}

	rules := make([]string, 0, len(in.HouseRules))
	for _, r := range in.HouseRules {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if len(r) > 240 {
			return store.BinOnboardingConfig{}, errBadRequest("Each Bin guideline must be 240 characters or fewer.")
		}
		rules = append(rules, r)
	}
	if len(rules) > 15 {
		return store.BinOnboardingConfig{}, errBadRequest("At most 15 Bin guidelines are allowed.")
	}

	links := make([]store.OnboardingLink, 0, len(in.CustomAppLinks))
	for i, l := range in.CustomAppLinks {
		lbl := strings.TrimSpace(l.Label)
		rawURL := strings.TrimSpace(l.URL)
		plat := strings.TrimSpace(l.Platform)
		if lbl == "" && rawURL == "" {
			continue
		}
		if lbl == "" {
			return store.BinOnboardingConfig{}, errBadRequest(fmt.Sprintf("Custom app link #%d requires a label.", i+1))
		}
		if len(lbl) > 60 {
			return store.BinOnboardingConfig{}, errBadRequest(fmt.Sprintf("Custom app link #%d label must be 60 characters or fewer.", i+1))
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
			return store.BinOnboardingConfig{}, errBadRequest(fmt.Sprintf("Custom app link %q must use a valid http:// or https:// URL.", lbl))
		}
		if len(plat) > 40 {
			plat = plat[:40]
		}
		links = append(links, store.OnboardingLink{
			Label:    lbl,
			URL:      rawURL,
			Platform: plat,
		})
	}
	if len(links) > 10 {
		return store.BinOnboardingConfig{}, errBadRequest("At most 10 custom app links are allowed.")
	}

	stamp := now.UTC()
	return store.BinOnboardingConfig{
		Enabled:            in.Enabled,
		Headline:           headline,
		WelcomeMessage:     msg,
		HouseRules:         rules,
		ShowDirectPlayTips: in.ShowDirectPlayTips,
		ShowApplyHomeStep:  in.ShowApplyHomeStep,
		CustomAppLinks:     links,
		UpdatedAt:          &stamp,
	}, nil
}

func (s *Service) UpdateBinOnboarding(ctx context.Context, binID string, viewer Viewer, in store.BinOnboardingConfig) (BinOnboardingView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinOnboardingView{}, err
	}
	now := s.now().UTC()
	cfg, err := validateBinOnboardingInput(scope.bin.Name, in, now)
	if err != nil {
		return BinOnboardingView{}, err
	}
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.Onboarding = cfg
		return nil
	})
	if err != nil {
		return BinOnboardingView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "onboarding.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Enabled=%v, %d guideline(s), %d custom link(s)", cfg.Enabled, len(cfg.HouseRules), len(cfg.CustomAppLinks)),
	})
	return buildBinOnboardingView(updated), nil
}

func (s *Service) UpdateSubBinOnboarding(ctx context.Context, binID string, subGroupID int64, viewer Viewer, in store.BinOnboardingConfig) (BinOnboardingView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinOnboardingView{}, err
	}
	if subGroupID <= 0 || subGroupID == scope.bin.AccessGroupID {
		return BinOnboardingView{}, errBadRequest("Specify a nested Sub-Bin group ID for a Sub-Bin onboarding override.")
	}
	grp, err := scope.assertGroupInBin(subGroupID)
	if err != nil {
		return BinOnboardingView{}, err
	}
	now := s.now().UTC()
	cfg, err := validateBinOnboardingInput(grp.Name, in, now)
	if err != nil {
		return BinOnboardingView{}, err
	}
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if p.SubBinOnboardings == nil {
			p.SubBinOnboardings = make(map[int64]store.BinOnboardingConfig)
		}
		p.SubBinOnboardings[subGroupID] = cfg
		return nil
	})
	if err != nil {
		return BinOnboardingView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "onboarding.subbin.update",
		Target:        grp.Name,
		Detail:        fmt.Sprintf("Sub-Bin override: enabled=%v, %d guideline(s), %d custom link(s)", cfg.Enabled, len(cfg.HouseRules), len(cfg.CustomAppLinks)),
	})
	return buildBinOnboardingView(updated), nil
}

func (s *Service) DeleteSubBinOnboarding(ctx context.Context, binID string, subGroupID int64, viewer Viewer) (BinOnboardingView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinOnboardingView{}, err
	}
	if subGroupID <= 0 || subGroupID == scope.bin.AccessGroupID {
		return BinOnboardingView{}, errBadRequest("Specify a nested Sub-Bin group ID to reset.")
	}
	grp, err := scope.assertGroupInBin(subGroupID)
	if err != nil {
		return BinOnboardingView{}, err
	}
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		delete(p.SubBinOnboardings, subGroupID)
		return nil
	})
	if err != nil {
		return BinOnboardingView{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "onboarding.subbin.reset",
		Target:        grp.Name,
		Detail:        "Reset Sub-Bin onboarding guide to inherit Bin Default",
	})
	return buildBinOnboardingView(updated), nil
}

func (s *Service) CompleteMemberOnboarding(ctx context.Context, viewer Viewer, completed bool) (MemberOnboardingView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberOnboardingView{}, err
	}
	me, _, err := cl.GetUser(ctx, viewer.UserID)
	if err != nil {
		return MemberOnboardingView{}, err
	}
	gid := me.NumericGroupID()
	var parentID int64
	subGroupName := ""
	if gid > 0 {
		if g, _, err := cl.GetAccessGroup(ctx, gid); err == nil {
			parentID = g.NumericParentID()
			subGroupName = g.Name
		}
	}
	bin, ok := st.FindBinByGroup(gid, parentID)
	if !ok {
		return MemberOnboardingView{}, errNotFound("Your account is not assigned to a Bin.")
	}

	now := s.now().UTC()
	updated, err := st.UpdateBin(bin.ID, func(p *store.Bin) error {
		if p.OnboardingCompleted == nil {
			p.OnboardingCompleted = make(map[int]string)
		}
		if completed {
			p.OnboardingCompleted[viewer.UserID] = now.Format(time.RFC3339)
		} else {
			delete(p.OnboardingCompleted, viewer.UserID)
		}
		return nil
	})
	if err != nil {
		return MemberOnboardingView{}, err
	}
	return buildMemberOnboardingView(updated, viewer.UserID, gid, subGroupName), nil
}

// ============================================================================
// #8 Scheduled Seasonal Home Screens
// ============================================================================

type ScheduledHomeLayoutInput struct {
	Name      string                `json:"name"`
	Enabled   bool                  `json:"enabled"`
	StartDate string                `json:"start_date"` // "YYYY-MM-DD"
	EndDate   string                `json:"end_date"`   // "YYYY-MM-DD"
	Timezone  string                `json:"timezone"`
	Rows      []store.HomeRowConfig `json:"rows"`
	AutoPush  bool                  `json:"auto_push"`
}

func validateISODate(field, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	parsed, err := time.Parse("2006-01-02", s)
	if err != nil || parsed.Format("2006-01-02") != s {
		return "", errBadRequest(fmt.Sprintf("%s must be in YYYY-MM-DD format.", field))
	}
	return s, nil
}

func validateScheduledHomeLayoutInput(in ScheduledHomeLayoutInput) (store.ScheduledHomeLayout, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.ScheduledHomeLayout{}, errBadRequest("Schedule name is required.")
	}
	if len(name) > 100 {
		return store.ScheduledHomeLayout{}, errBadRequest("Schedule name must be 100 characters or fewer.")
	}
	startDate, err := validateISODate("start_date", in.StartDate)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	endDate, err := validateISODate("end_date", in.EndDate)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	if startDate > endDate {
		return store.ScheduledHomeLayout{}, errBadRequest("start_date must be on or before end_date.")
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return store.ScheduledHomeLayout{}, errBadRequest(fmt.Sprintf("Invalid timezone %q.", tz))
	}
	rows := dedupeHomeRows(in.Rows)
	if len(rows) == 0 {
		return store.ScheduledHomeLayout{}, errBadRequest("At least one Home row is required for a scheduled layout.")
	}
	return store.ScheduledHomeLayout{
		Name:      name,
		Enabled:   in.Enabled,
		StartDate: startDate,
		EndDate:   endDate,
		Timezone:  tz,
		Rows:      rows,
		AutoPush:  in.AutoPush,
	}, nil
}

func sortedHomeSchedules(in []store.ScheduledHomeLayout) []store.ScheduledHomeLayout {
	out := make([]store.ScheduledHomeLayout, len(in))
	copy(out, in)
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartDate != out[j].StartDate {
			return out[i].StartDate < out[j].StartDate
		}
		if out[i].EndDate != out[j].EndDate {
			return out[i].EndDate < out[j].EndDate
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (s *Service) buildHomeLayoutView(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope) HomeLayoutView {
	serverSections := []siloclient.ProfileSectionSetting{}
	for _, m := range scope.members {
		profs, err := cl.ListUserProfiles(ctx, m.NumericID())
		if err != nil || len(profs) == 0 {
			continue
		}
		if secs, err := cl.GetProfileSectionSettings(ctx, m.NumericID(), primaryProfileID(profs)); err == nil {
			serverSections = secs
			break
		}
	}
	applied := 0
	for _, m := range scope.members {
		if scope.bin.AppliedHomeUsers[m.NumericID()] != "" {
			applied++
		}
	}
	return HomeLayoutView{
		Rows:             dedupeHomeRows(scope.bin.HomeLayout),
		AutoApply:        scope.bin.AutoApplyHomeLayout,
		ApplyMode:        normalizeHomeApplyMode(scope.bin.HomeApplyMode),
		ProfileScope:     normalizeHomeProfileScope(scope.bin.HomeProfileScope),
		AppliedCount:     applied,
		TotalMembers:     len(scope.members),
		ServerSections:   serverSections,
		BinCollections:   st.ListCollections(scope.bin.ID),
		Schedules:        sortedHomeSchedules(scope.bin.ScheduledHomeLayouts),
		ActiveScheduleID: scope.bin.ActiveHomeScheduleID,
		ScopedLayouts:    buildScopedHomeLayoutViews(scope),
	}
}

func (s *Service) CreateScheduledHomeLayout(ctx context.Context, binID string, viewer Viewer, in ScheduledHomeLayoutInput) (store.ScheduledHomeLayout, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return store.ScheduledHomeLayout{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Scheduled Home layouts"); err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	sched, err := validateScheduledHomeLayoutInput(in)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	now := s.now().UTC()
	sched.ID = store.NewHomeScheduleID()
	sched.CreatedAt = now
	sched.UpdatedAt = now

	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		p.ScheduledHomeLayouts = append(p.ScheduledHomeLayouts, sched)
		return nil
	})
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.schedule_create",
		Target:        sched.Name,
		Detail:        fmt.Sprintf("%s to %s (%d rows, auto_push=%v)", sched.StartDate, sched.EndDate, len(sched.Rows), sched.AutoPush),
	})
	return sched, nil
}

func (s *Service) UpdateScheduledHomeLayout(ctx context.Context, binID, scheduleID string, viewer Viewer, in ScheduledHomeLayoutInput) (store.ScheduledHomeLayout, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return store.ScheduledHomeLayout{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Scheduled Home layouts"); err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	normalized, err := validateScheduledHomeLayoutInput(in)
	if err != nil {
		return store.ScheduledHomeLayout{}, err
	}
	now := s.now().UTC()
	var updatedSched store.ScheduledHomeLayout
	found := false

	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.ScheduledHomeLayouts {
			if p.ScheduledHomeLayouts[i].ID != scheduleID {
				continue
			}
			cur := p.ScheduledHomeLayouts[i]
			cur.Name = normalized.Name
			cur.Enabled = normalized.Enabled
			cur.StartDate = normalized.StartDate
			cur.EndDate = normalized.EndDate
			cur.Timezone = normalized.Timezone
			cur.Rows = normalized.Rows
			cur.AutoPush = normalized.AutoPush
			cur.UpdatedAt = now
			p.ScheduledHomeLayouts[i] = cur
			if p.ActiveHomeScheduleID == cur.ID {
				p.HomeLayout = dedupeHomeRows(cur.Rows)
			}
			updatedSched = cur
			found = true
			return nil
		}
		return store.ErrHomeScheduleNotFound
	})
	if err != nil {
		if err == store.ErrHomeScheduleNotFound {
			return store.ScheduledHomeLayout{}, errNotFound("Scheduled Home layout not found.")
		}
		return store.ScheduledHomeLayout{}, err
	}
	if !found {
		return store.ScheduledHomeLayout{}, errNotFound("Scheduled Home layout not found.")
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.schedule_update",
		Target:        updatedSched.Name,
		Detail:        fmt.Sprintf("%s to %s (enabled=%v, %d rows, auto_push=%v)", updatedSched.StartDate, updatedSched.EndDate, updatedSched.Enabled, len(updatedSched.Rows), updatedSched.AutoPush),
	})
	return updatedSched, nil
}

func (s *Service) DeleteScheduledHomeLayout(ctx context.Context, binID, scheduleID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Scheduled Home layouts"); err != nil {
		return err
	}

	var target store.ScheduledHomeLayout
	found := false
	for _, sc := range scope.bin.ScheduledHomeLayouts {
		if sc.ID == scheduleID {
			target = sc
			found = true
			break
		}
	}
	if !found {
		return errNotFound("Scheduled Home layout not found.")
	}

	wasActive := scope.bin.ActiveHomeScheduleID == scheduleID
	if wasActive {
		if _, err := s.restoreDefaultHomeLayoutWithScope(ctx, st, cl, scope, viewer.UserID, viewer.UserName); err != nil {
			return err
		}
	}

	now := s.now().UTC()
	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		kept := make([]store.ScheduledHomeLayout, 0, len(p.ScheduledHomeLayouts))
		for _, sc := range p.ScheduledHomeLayouts {
			if sc.ID != scheduleID {
				kept = append(kept, sc)
			}
		}
		p.ScheduledHomeLayouts = kept
		return nil
	})
	if err != nil {
		return err
	}

	detail := "Deleted scheduled Home layout"
	if wasActive {
		detail = "Restored default Home layout and deleted active schedule"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "home_layout.schedule_delete",
		Target:        target.Name,
		Detail:        detail,
	})
	return nil
}

func (s *Service) ActivateScheduledHomeLayout(ctx context.Context, binID, scheduleID string, viewer Viewer) (HomeLayoutView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutView{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Scheduled Home layouts"); err != nil {
		return HomeLayoutView{}, err
	}
	return s.activateScheduledHomeLayoutWithScope(ctx, st, cl, scope, scheduleID, viewer.UserID, viewer.UserName)
}

func (s *Service) activateScheduledHomeLayoutWithScope(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	scheduleID string,
	actorUserID int,
	actorName string,
) (HomeLayoutView, error) {
	now := s.now().UTC()
	var activated store.ScheduledHomeLayout
	updatedBin, err := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
		idx := -1
		for i := range p.ScheduledHomeLayouts {
			if p.ScheduledHomeLayouts[i].ID == scheduleID {
				idx = i
				break
			}
		}
		if idx == -1 {
			return store.ErrHomeScheduleNotFound
		}
		if p.ActiveHomeScheduleID == "" {
			p.SavedDefaultHomeLayout = slices.Clone(p.HomeLayout)
		}
		stamp := now
		p.ScheduledHomeLayouts[idx].LastActivatedAt = &stamp
		p.ScheduledHomeLayouts[idx].UpdatedAt = now
		activated = p.ScheduledHomeLayouts[idx]
		p.HomeLayout = dedupeHomeRows(activated.Rows)
		p.ActiveHomeScheduleID = activated.ID
		return nil
	})
	if err != nil {
		if err == store.ErrHomeScheduleNotFound {
			return HomeLayoutView{}, errNotFound("Scheduled Home layout not found.")
		}
		return HomeLayoutView{}, err
	}
	scope.bin = updatedBin

	pushedCount := 0
	if activated.AutoPush {
		if res, pushErr := s.pushHomeLayoutWithScope(ctx, st, cl, scope, 0, actorUserID, actorName); pushErr == nil {
			pushedCount = res.Applied
		}
		if refreshed, err := st.GetBin(scope.bin.ID); err == nil {
			scope.bin = refreshed
		}
	}

	if strings.TrimSpace(actorName) == "" {
		actorName = "scheduler"
	}
	detail := fmt.Sprintf("Activated scheduled Home layout (%s to %s)", activated.StartDate, activated.EndDate)
	if activated.AutoPush {
		detail += fmt.Sprintf(" · pushed to %d member(s)", pushedCount)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         scope.bin.ID,
		ActorUserID:   actorUserID,
		ActorUsername: actorName,
		Action:        "home_layout.schedule_activate",
		Target:        activated.Name,
		Detail:        detail,
	})
	fields := []webhookField{
		{Name: "Schedule", Value: activated.Name, Inline: true},
		{Name: "Window", Value: fmt.Sprintf("%s to %s", activated.StartDate, activated.EndDate), Inline: true},
		{Name: "Triggered By", Value: actorName, Inline: true},
	}
	if activated.AutoPush {
		fields = append(fields, webhookField{Name: "Auto-Pushed", Value: fmt.Sprintf("%d member(s)", pushedCount), Inline: true})
	}
	s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventHomeSchedule, "activate:"+activated.ID, 0, webhookMessage{
		Title:       fmt.Sprintf("Scheduled Home Screen Activated: %s", activated.Name),
		Description: detail,
		Color:       0x8b5cf6,
		Fields:      fields,
		Timestamp:   now,
	})
	return s.buildHomeLayoutView(ctx, st, cl, scope), nil
}

func (s *Service) RestoreDefaultHomeLayout(ctx context.Context, binID string, viewer Viewer) (HomeLayoutView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return HomeLayoutView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowHomeLayout {
		return HomeLayoutView{}, errForbidden("Default Home layout management is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminUsersSections, "Home Screen layout management"); err != nil {
		return HomeLayoutView{}, err
	}
	return s.restoreDefaultHomeLayoutWithScope(ctx, st, cl, scope, viewer.UserID, viewer.UserName)
}

func (s *Service) restoreDefaultHomeLayoutWithScope(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	actorUserID int,
	actorName string,
) (HomeLayoutView, error) {
	now := s.now().UTC()
	var prevName string
	var prevAutoPush bool

	updatedBin, err := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
		if p.ActiveHomeScheduleID != "" {
			for i := range p.ScheduledHomeLayouts {
				if p.ScheduledHomeLayouts[i].ID == p.ActiveHomeScheduleID {
					prevName = p.ScheduledHomeLayouts[i].Name
					prevAutoPush = p.ScheduledHomeLayouts[i].AutoPush
					stamp := now
					p.ScheduledHomeLayouts[i].LastRestoredAt = &stamp
					p.ScheduledHomeLayouts[i].UpdatedAt = now
					break
				}
			}
		}
		if len(p.SavedDefaultHomeLayout) > 0 {
			p.HomeLayout = dedupeHomeRows(p.SavedDefaultHomeLayout)
		}
		p.ActiveHomeScheduleID = ""
		p.SavedDefaultHomeLayout = nil
		return nil
	})
	if err != nil {
		return HomeLayoutView{}, err
	}
	scope.bin = updatedBin

	pushedCount := 0
	shouldPush := prevAutoPush || updatedBin.AutoApplyHomeLayout
	if shouldPush {
		if res, pushErr := s.pushHomeLayoutWithScope(ctx, st, cl, scope, 0, actorUserID, actorName); pushErr == nil {
			pushedCount = res.Applied
		}
		if refreshed, err := st.GetBin(scope.bin.ID); err == nil {
			scope.bin = refreshed
		}
	}

	if strings.TrimSpace(actorName) == "" {
		actorName = "scheduler"
	}
	target := updatedBin.Name
	detail := fmt.Sprintf("Restored default Home layout for %s", updatedBin.Name)
	if prevName != "" {
		target = prevName
		detail = fmt.Sprintf("Ended %q and restored default Home layout", prevName)
	}
	if shouldPush {
		detail += fmt.Sprintf(" · pushed to %d member(s)", pushedCount)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         scope.bin.ID,
		ActorUserID:   actorUserID,
		ActorUsername: actorName,
		Action:        "home_layout.schedule_restore",
		Target:        target,
		Detail:        detail,
	})
	fields := []webhookField{
		{Name: "Action", Value: "Restored Default Home Screen", Inline: true},
		{Name: "Triggered By", Value: actorName, Inline: true},
	}
	if prevName != "" {
		fields = append(fields, webhookField{Name: "Ended Schedule", Value: prevName, Inline: true})
	}
	if shouldPush {
		fields = append(fields, webhookField{Name: "Auto-Pushed", Value: fmt.Sprintf("%d member(s)", pushedCount), Inline: true})
	}
	s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventHomeSchedule, "restore:"+target, 0, webhookMessage{
		Title:       fmt.Sprintf("Default Home Screen Restored: %s", updatedBin.Name),
		Description: detail,
		Color:       0x64748b,
		Fields:      fields,
		Timestamp:   now,
	})
	return s.buildHomeLayoutView(ctx, st, cl, scope), nil
}

func scheduleTodayStr(tz string, now time.Time) string {
	loc := loadRuleLocation(tz)
	return now.In(loc).Format("2006-01-02")
}

func scheduleMatchesDate(sc store.ScheduledHomeLayout, now time.Time) bool {
	if !sc.Enabled {
		return false
	}
	today := scheduleTodayStr(sc.Timezone, now)
	return today >= sc.StartDate && today <= sc.EndDate
}

func pickMatchingHomeSchedule(schedules []store.ScheduledHomeLayout, now time.Time) (store.ScheduledHomeLayout, bool) {
	var best store.ScheduledHomeLayout
	found := false
	for _, sc := range schedules {
		if !scheduleMatchesDate(sc, now) {
			continue
		}
		if !found || sc.StartDate > best.StartDate || (sc.StartDate == best.StartDate && sc.EndDate < best.EndDate) {
			best = sc
			found = true
		}
	}
	return best, found
}

// syncScheduledHomeLayouts activates seasonal Home screens when their date window
// begins and restores the saved default when the window ends.
func (s *Service) syncScheduledHomeLayouts(ctx context.Context) int {
	st, cl, err := s.deps()
	if err != nil {
		return 0
	}
	return s.syncScheduledHomeLayoutsWithSnapshot(ctx, st, cl, nil)
}

func (s *Service) syncScheduledHomeLayoutsWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) int {
	if !s.hasScope(ctx, siloclient.ScopeAdminUsersSections) {
		return 0
	}
	now := s.now().UTC()
	transitions := 0

	getScope := func(bin store.Bin) (*binScope, error) {
		if snap != nil {
			return buildBinScopeFromSnapshot(bin, snap.groups, snap.users)
		}
		return loadBinScope(ctx, cl, bin)
	}

	for _, staleBin := range st.ListBins() {
		if ctx.Err() != nil {
			break
		}
		if !staleBin.AllowHomeLayout {
			continue
		}
		if len(staleBin.ScheduledHomeLayouts) == 0 && staleBin.ActiveHomeScheduleID == "" {
			continue
		}

		// Quick pre-check before taking lock so idle Bins with an active non-expired schedule do zero lock traffic.
		needsAction := false
		if staleBin.ActiveHomeScheduleID != "" {
			var active *store.ScheduledHomeLayout
			for i := range staleBin.ScheduledHomeLayouts {
				if staleBin.ScheduledHomeLayouts[i].ID == staleBin.ActiveHomeScheduleID {
					active = &staleBin.ScheduledHomeLayouts[i]
					break
				}
			}
			if active == nil || !active.Enabled || scheduleTodayStr(active.Timezone, now) > active.EndDate {
				needsAction = true
			}
		} else if _, ok := pickMatchingHomeSchedule(staleBin.ScheduledHomeLayouts, now); ok {
			needsAction = true
		}
		if !needsAction {
			continue
		}

		// F21: Acquire Bin lock, then reload FRESH Bin state and re-evaluate schedules before mutating!
		s.invokeBeforeBackgroundBinLockHook("home_schedule", staleBin.ID)
		unlock := s.lockBin(staleBin.ID)
		bin, bErr := st.GetBin(staleBin.ID)
		if bErr != nil || !bin.AllowHomeLayout || (len(bin.ScheduledHomeLayouts) == 0 && bin.ActiveHomeScheduleID == "") {
			unlock()
			continue
		}

		if bin.ActiveHomeScheduleID != "" {
			var active *store.ScheduledHomeLayout
			for i := range bin.ScheduledHomeLayouts {
				if bin.ScheduledHomeLayouts[i].ID == bin.ActiveHomeScheduleID {
					active = &bin.ScheduledHomeLayouts[i]
					break
				}
			}
			if active != nil && active.Enabled {
				today := scheduleTodayStr(active.Timezone, now)
				if today <= active.EndDate {
					unlock()
					continue
				}
			}
			scope, err := getScope(bin)
			if err != nil {
				unlock()
				continue
			}
			if next, ok := pickMatchingHomeSchedule(bin.ScheduledHomeLayouts, now); ok && next.ID != bin.ActiveHomeScheduleID {
				if _, err := s.activateScheduledHomeLayoutWithScope(ctx, st, cl, scope, next.ID, 0, "scheduler"); err == nil {
					transitions++
				}
				unlock()
				continue
			}
			if _, err := s.restoreDefaultHomeLayoutWithScope(ctx, st, cl, scope, 0, "scheduler"); err == nil {
				transitions++
			}
			unlock()
			continue
		}

		if match, ok := pickMatchingHomeSchedule(bin.ScheduledHomeLayouts, now); ok {
			scope, err := getScope(bin)
			if err != nil {
				unlock()
				continue
			}
			if _, err := s.activateScheduledHomeLayoutWithScope(ctx, st, cl, scope, match.ID, 0, "scheduler"); err == nil {
				transitions++
			}
		}
		unlock()
	}
	return transitions
}

// ============================================================================
// #9 Smart Request Auto-Moderation Rules
// ============================================================================

const (
	requestMediaDetailCacheTTL    = 15 * time.Minute
	requestMediaDetailNegativeTTL = 60 * time.Second
	requestMediaDetailMaxEntries  = 500
)

var errMediaDetailUnavailable = errors.New("request media detail unavailable")

type RequestAutoRuleInput struct {
	Name                  string   `json:"name"`
	Enabled               bool     `json:"enabled"`
	Priority              int      `json:"priority"`
	Action                string   `json:"action"`     // "approve" | "decline"
	ScopeKind             string   `json:"scope_kind"` // "bin" | "sub_group" | "user" | "profile"
	TargetGroupID         int64    `json:"target_group_id,omitempty"`
	TargetUserID          int      `json:"target_user_id,omitempty"`
	TargetUserIDs         []int    `json:"target_user_ids,omitempty"`
	TargetProfileKeys     []string `json:"target_profile_keys,omitempty"`
	MediaType             string   `json:"media_type"` // "any" | "movie" | "series"
	MaxPerWeek            int      `json:"max_per_week"`
	DeclineReason         string   `json:"decline_reason,omitempty"`
	MinYear               int      `json:"min_year,omitempty"`
	MaxYear               int      `json:"max_year,omitempty"`
	MinRating             float64  `json:"min_rating,omitempty"`
	MaxRating             float64  `json:"max_rating,omitempty"`
	MinVoteCount          int      `json:"min_vote_count,omitempty"`
	MinRuntimeMinutes     int      `json:"min_runtime_minutes,omitempty"`
	MaxRuntimeMinutes     int      `json:"max_runtime_minutes,omitempty"`
	MinSeasons            int      `json:"min_seasons,omitempty"`
	MaxSeasons            int      `json:"max_seasons,omitempty"`
	AnimeFilter           string   `json:"anime_filter,omitempty"` // "" | "any" | "only_anime" | "exclude_anime"
	IncludeGenres         []string `json:"include_genres,omitempty"`
	ExcludeGenres         []string `json:"exclude_genres,omitempty"`
	IncludeCertifications []string `json:"include_certifications,omitempty"`
	ExcludeCertifications []string `json:"exclude_certifications,omitempty"`
	IncludeActors         []string `json:"include_actors,omitempty"`
	IncludeDirectors      []string `json:"include_directors,omitempty"`
	IncludeStudios        []string `json:"include_studios,omitempty"`
	IncludeKeywords       []string `json:"include_keywords,omitempty"`
	ExcludeKeywords       []string `json:"exclude_keywords,omitempty"`
	ReleaseStatuses       []string `json:"release_statuses,omitempty"`
}

type RequestAutoEvalResult struct {
	Checked      int `json:"checked"`
	Approved     int `json:"approved"`
	Declined     int `json:"declined"`
	Skipped      int `json:"skipped"`
	Deferred     int `json:"deferred,omitempty"`
	ActionErrors int `json:"action_errors,omitempty"`
}

type RequestAutoPreviewMatch struct {
	RequestID          string   `json:"request_id"`
	Title              string   `json:"title"`
	Year               *int     `json:"year,omitempty"`
	MediaType          string   `json:"media_type"`
	RequesterUsername  string   `json:"requester_username"`
	MatchedRuleID      string   `json:"matched_rule_id,omitempty"`
	MatchedRuleName    string   `json:"matched_rule_name,omitempty"`
	MatchedRuleEnabled bool     `json:"matched_rule_enabled"`
	Action             string   `json:"action"` // "approve" | "decline" | "manual"
	MatchedReasons     []string `json:"matched_reasons"`
	MetadataSummary    string   `json:"metadata_summary,omitempty"`
	BlockedByRuleID    string   `json:"blocked_by_rule_id,omitempty"`
	BlockedByRuleName  string   `json:"blocked_by_rule_name,omitempty"`
	DeferredReason     string   `json:"deferred_reason,omitempty"`
}

type RequestAutoPreviewResult struct {
	Items []RequestAutoPreviewMatch `json:"items"`
}

func normalizeRuleStringList(in []string, maxItems, maxLen int, field string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if len(v) > maxLen {
			return nil, errBadRequest(fmt.Sprintf("%s entries must be %d characters or fewer.", field, maxLen))
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
		if len(out) > maxItems {
			return nil, errBadRequest(fmt.Sprintf("%s may contain at most %d entries.", field, maxItems))
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func effectiveRulePriority(p int) int {
	if p <= 0 {
		return 100
	}
	return p
}

func sortedRequestAutoRules(in []store.RequestAutoRule) []store.RequestAutoRule {
	out := make([]store.RequestAutoRule, len(in))
	copy(out, in)
	sort.Slice(out, func(i, j int) bool {
		pi, pj := effectiveRulePriority(out[i].Priority), effectiveRulePriority(out[j].Priority)
		if pi != pj {
			return pi < pj
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func validateRequestAutoRuleInput(ctx context.Context, cl *siloclient.Client, scope *binScope, in RequestAutoRuleInput) (store.RequestAutoRule, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return store.RequestAutoRule{}, errBadRequest("Rule name is required.")
	}
	if len(name) > 100 {
		return store.RequestAutoRule{}, errBadRequest("Rule name must be 100 characters or fewer.")
	}

	if in.Priority < 0 || in.Priority > 10000 {
		return store.RequestAutoRule{}, errBadRequest("priority must be between 0 and 10000.")
	}
	priority := in.Priority
	if priority == 0 {
		priority = 100
	}

	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "approve" && action != "decline" {
		return store.RequestAutoRule{}, errBadRequest("action must be approve or decline.")
	}

	mediaType := strings.ToLower(strings.TrimSpace(in.MediaType))
	if mediaType == "" {
		mediaType = "any"
	}
	if mediaType != "any" && mediaType != "movie" && mediaType != "series" {
		return store.RequestAutoRule{}, errBadRequest("media_type must be any, movie, or series.")
	}

	if in.MaxPerWeek < 0 || in.MaxPerWeek > 500 {
		return store.RequestAutoRule{}, errBadRequest("max_per_week must be between 0 (unlimited) and 500.")
	}

	declineReason := strings.TrimSpace(in.DeclineReason)
	if len(declineReason) > 240 {
		return store.RequestAutoRule{}, errBadRequest("decline_reason must be 240 characters or fewer.")
	}

	if in.MinYear != 0 && (in.MinYear < 1870 || in.MinYear > 2150) {
		return store.RequestAutoRule{}, errBadRequest("min_year must be between 1870 and 2150.")
	}
	if in.MaxYear != 0 && (in.MaxYear < 1870 || in.MaxYear > 2150) {
		return store.RequestAutoRule{}, errBadRequest("max_year must be between 1870 and 2150.")
	}
	if in.MinYear > 0 && in.MaxYear > 0 && in.MinYear > in.MaxYear {
		return store.RequestAutoRule{}, errBadRequest("min_year must be less than or equal to max_year.")
	}

	if in.MinRating < 0 || in.MinRating > 10 {
		return store.RequestAutoRule{}, errBadRequest("min_rating must be between 0 and 10.")
	}
	if in.MaxRating < 0 || in.MaxRating > 10 {
		return store.RequestAutoRule{}, errBadRequest("max_rating must be between 0 and 10.")
	}
	if in.MinRating > 0 && in.MaxRating > 0 && in.MinRating > in.MaxRating {
		return store.RequestAutoRule{}, errBadRequest("min_rating must be less than or equal to max_rating.")
	}

	if in.MinVoteCount < 0 || in.MinVoteCount > 10000000 {
		return store.RequestAutoRule{}, errBadRequest("min_vote_count must be between 0 and 10000000.")
	}

	if in.MinRuntimeMinutes < 0 || in.MinRuntimeMinutes > 2000 {
		return store.RequestAutoRule{}, errBadRequest("min_runtime_minutes must be between 0 and 2000.")
	}
	if in.MaxRuntimeMinutes < 0 || in.MaxRuntimeMinutes > 2000 {
		return store.RequestAutoRule{}, errBadRequest("max_runtime_minutes must be between 0 and 2000.")
	}
	if in.MinRuntimeMinutes > 0 && in.MaxRuntimeMinutes > 0 && in.MinRuntimeMinutes > in.MaxRuntimeMinutes {
		return store.RequestAutoRule{}, errBadRequest("min_runtime_minutes must be less than or equal to max_runtime_minutes.")
	}

	if in.MinSeasons < 0 || in.MinSeasons > 200 {
		return store.RequestAutoRule{}, errBadRequest("min_seasons must be between 0 and 200.")
	}
	if in.MaxSeasons < 0 || in.MaxSeasons > 200 {
		return store.RequestAutoRule{}, errBadRequest("max_seasons must be between 0 and 200.")
	}
	if in.MinSeasons > 0 && in.MaxSeasons > 0 && in.MinSeasons > in.MaxSeasons {
		return store.RequestAutoRule{}, errBadRequest("min_seasons must be less than or equal to max_seasons.")
	}

	animeFilter := strings.ToLower(strings.TrimSpace(in.AnimeFilter))
	if animeFilter == "" {
		animeFilter = "any"
	}
	if animeFilter != "any" && animeFilter != "only_anime" && animeFilter != "exclude_anime" {
		return store.RequestAutoRule{}, errBadRequest("anime_filter must be any, only_anime, or exclude_anime.")
	}

	includeGenres, err := normalizeRuleStringList(in.IncludeGenres, 30, 60, "include_genres")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	excludeGenres, err := normalizeRuleStringList(in.ExcludeGenres, 30, 60, "exclude_genres")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	includeCerts, err := normalizeRuleStringList(in.IncludeCertifications, 20, 30, "include_certifications")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	excludeCerts, err := normalizeRuleStringList(in.ExcludeCertifications, 20, 30, "exclude_certifications")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	includeActors, err := normalizeRuleStringList(in.IncludeActors, 30, 100, "include_actors")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	includeDirectors, err := normalizeRuleStringList(in.IncludeDirectors, 30, 100, "include_directors")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	includeStudios, err := normalizeRuleStringList(in.IncludeStudios, 30, 100, "include_studios")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	includeKeywords, err := normalizeRuleStringList(in.IncludeKeywords, 30, 80, "include_keywords")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	excludeKeywords, err := normalizeRuleStringList(in.ExcludeKeywords, 30, 80, "exclude_keywords")
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	releaseStatuses, err := normalizeRuleStringList(in.ReleaseStatuses, 15, 60, "release_statuses")
	if err != nil {
		return store.RequestAutoRule{}, err
	}

	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	if scopeKind == "" {
		scopeKind = "bin"
	}

	var targetGroupID int64
	var targetUserID int
	var targetUserIDs []int
	var targetProfileKeys []string
	var targetLabel string

	switch scopeKind {
	case "bin":
		targetLabel = scope.bin.Name
	case "sub_group":
		if in.TargetGroupID <= 0 {
			return store.RequestAutoRule{}, errBadRequest("A Sub-Bin must be selected for sub_group scope.")
		}
		grp, err := scope.assertGroupInBin(in.TargetGroupID)
		if err != nil {
			return store.RequestAutoRule{}, err
		}
		targetGroupID = grp.NumericID()
		targetLabel = grp.Name
	case "user":
		seenUIDs := make(map[int]bool, len(in.TargetUserIDs)+1)
		orderedUIDs := make([]int, 0, len(in.TargetUserIDs)+1)
		for _, uid := range in.TargetUserIDs {
			if uid <= 0 {
				return store.RequestAutoRule{}, errBadRequest("All target_user_ids must be positive user IDs.")
			}
			if !seenUIDs[uid] {
				seenUIDs[uid] = true
				orderedUIDs = append(orderedUIDs, uid)
			}
		}
		if in.TargetUserID > 0 && !seenUIDs[in.TargetUserID] {
			seenUIDs[in.TargetUserID] = true
			orderedUIDs = append(orderedUIDs, in.TargetUserID)
		}
		if len(orderedUIDs) == 0 {
			return store.RequestAutoRule{}, errBadRequest("At least one Bin member must be selected for user scope.")
		}
		names := make([]string, 0, len(orderedUIDs))
		for _, uid := range orderedUIDs {
			member, ok := scope.memberByID[uid]
			if !ok || member.Role == "admin" || member.IsOwner {
				return store.RequestAutoRule{}, errBadRequest("Selected member is not a non-admin member of this Bin.")
			}
			names = append(names, member.Username)
		}
		targetUserIDs = orderedUIDs
		if len(orderedUIDs) == 1 {
			targetUserID = orderedUIDs[0]
		}
		switch {
		case len(names) == 1:
			targetLabel = names[0]
		case len(names) <= 3:
			targetLabel = strings.Join(names, ", ")
		default:
			targetLabel = fmt.Sprintf("%s, %s +%d more", names[0], names[1], len(names)-2)
		}
	case "profile":
		if len(in.TargetProfileKeys) == 0 {
			return store.RequestAutoRule{}, errBadRequest("At least one Bin member profile must be selected for profile scope.")
		}
		seenKeys := make(map[string]bool, len(in.TargetProfileKeys))
		profsCache := make(map[int][]siloclient.UserProfile)
		names := make([]string, 0, len(in.TargetProfileKeys))
		for _, rawKey := range in.TargetProfileKeys {
			uidStr, pid, ok := strings.Cut(strings.TrimSpace(rawKey), ":")
			uid, convErr := strconv.Atoi(strings.TrimSpace(uidStr))
			pid = strings.TrimSpace(pid)
			if !ok || convErr != nil || uid <= 0 || pid == "" {
				return store.RequestAutoRule{}, errBadRequest("All target_profile_keys must use \"<user_id>:<profile_id>\" format.")
			}
			normKey := fmt.Sprintf("%d:%s", uid, pid)
			if seenKeys[normKey] {
				continue
			}
			member, exists := scope.memberByID[uid]
			if !exists || member.Role == "admin" || member.IsOwner {
				return store.RequestAutoRule{}, errBadRequest("Selected profile does not belong to a non-admin member of this Bin.")
			}
			profs, cached := profsCache[uid]
			if !cached {
				var listErr error
				profs, listErr = cl.ListUserProfiles(ctx, uid)
				if listErr != nil {
					return store.RequestAutoRule{}, errBadRequest(fmt.Sprintf("Could not verify profiles for %s.", member.Username))
				}
				profsCache[uid] = profs
			}
			var matchedProf *siloclient.UserProfile
			for i := range profs {
				if profs[i].ID == pid {
					matchedProf = &profs[i]
					break
				}
			}
			if matchedProf == nil {
				return store.RequestAutoRule{}, errBadRequest(fmt.Sprintf("Selected profile was not found on %s's account.", member.Username))
			}
			seenKeys[normKey] = true
			targetProfileKeys = append(targetProfileKeys, normKey)
			profName := strings.TrimSpace(matchedProf.Name)
			if profName == "" {
				profName = "Profile"
			}
			names = append(names, fmt.Sprintf("%s / %s", member.Username, profName))
		}
		if len(targetProfileKeys) == 0 {
			return store.RequestAutoRule{}, errBadRequest("At least one Bin member profile must be selected for profile scope.")
		}
		switch {
		case len(names) == 1:
			targetLabel = names[0]
		case len(names) <= 3:
			targetLabel = strings.Join(names, ", ")
		default:
			targetLabel = fmt.Sprintf("%s, %s +%d more", names[0], names[1], len(names)-2)
		}
	default:
		return store.RequestAutoRule{}, errBadRequest("scope_kind must be bin, sub_group, user, or profile.")
	}

	return store.RequestAutoRule{
		Name:                  name,
		Enabled:               in.Enabled,
		Priority:              priority,
		Action:                action,
		ScopeKind:             scopeKind,
		TargetGroupID:         targetGroupID,
		TargetUserID:          targetUserID,
		TargetUserIDs:         targetUserIDs,
		TargetProfileKeys:     targetProfileKeys,
		TargetLabel:           targetLabel,
		MediaType:             mediaType,
		MaxPerWeek:            in.MaxPerWeek,
		DeclineReason:         declineReason,
		MinYear:               in.MinYear,
		MaxYear:               in.MaxYear,
		MinRating:             in.MinRating,
		MaxRating:             in.MaxRating,
		MinVoteCount:          in.MinVoteCount,
		MinRuntimeMinutes:     in.MinRuntimeMinutes,
		MaxRuntimeMinutes:     in.MaxRuntimeMinutes,
		MinSeasons:            in.MinSeasons,
		MaxSeasons:            in.MaxSeasons,
		AnimeFilter:           animeFilter,
		IncludeGenres:         includeGenres,
		ExcludeGenres:         excludeGenres,
		IncludeCertifications: includeCerts,
		ExcludeCertifications: excludeCerts,
		IncludeActors:         includeActors,
		IncludeDirectors:      includeDirectors,
		IncludeStudios:        includeStudios,
		IncludeKeywords:       includeKeywords,
		ExcludeKeywords:       excludeKeywords,
		ReleaseStatuses:       releaseStatuses,
	}, nil
}

func (s *Service) ListRequestAutoRules(ctx context.Context, binID string, viewer Viewer) ([]store.RequestAutoRule, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return nil, err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return nil, errForbidden("Request moderation is disabled for this Bin.")
	}
	return sortedRequestAutoRules(scope.bin.RequestAutoRules), nil
}

func (s *Service) CreateRequestAutoRule(ctx context.Context, binID string, viewer Viewer, in RequestAutoRuleInput) (store.RequestAutoRule, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return store.RequestAutoRule{}, errForbidden("Request moderation is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Request auto-moderation rules"); err != nil {
		return store.RequestAutoRule{}, err
	}
	rule, err := validateRequestAutoRuleInput(ctx, cl, scope, in)
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	now := s.now().UTC()
	rule.ID = store.NewRequestRuleID()
	rule.CreatedAt = now
	rule.UpdatedAt = now

	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		p.RequestAutoRules = append(p.RequestAutoRules, rule)
		return nil
	})
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "request_rule.create",
		Target:        rule.Name,
		Detail:        fmt.Sprintf("Priority=%d, action=%s, scope=%s (%s), media=%s, max_per_week=%d", rule.Priority, rule.Action, rule.ScopeKind, rule.TargetLabel, rule.MediaType, rule.MaxPerWeek),
	})
	return rule, nil
}

func (s *Service) UpdateRequestAutoRule(ctx context.Context, binID, ruleID string, viewer Viewer, in RequestAutoRuleInput) (store.RequestAutoRule, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return store.RequestAutoRule{}, err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return store.RequestAutoRule{}, errForbidden("Request moderation is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Request auto-moderation rules"); err != nil {
		return store.RequestAutoRule{}, err
	}
	normalized, err := validateRequestAutoRuleInput(ctx, cl, scope, in)
	if err != nil {
		return store.RequestAutoRule{}, err
	}

	now := s.now().UTC()
	var updated store.RequestAutoRule
	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.RequestAutoRules {
			if p.RequestAutoRules[i].ID != ruleID {
				continue
			}
			cur := p.RequestAutoRules[i]
			cur.Name = normalized.Name
			cur.Enabled = normalized.Enabled
			cur.Priority = normalized.Priority
			cur.Action = normalized.Action
			cur.ScopeKind = normalized.ScopeKind
			cur.TargetGroupID = normalized.TargetGroupID
			cur.TargetUserID = normalized.TargetUserID
			cur.TargetUserIDs = normalized.TargetUserIDs
			cur.TargetProfileKeys = normalized.TargetProfileKeys
			cur.TargetLabel = normalized.TargetLabel
			cur.MediaType = normalized.MediaType
			cur.MaxPerWeek = normalized.MaxPerWeek
			cur.DeclineReason = normalized.DeclineReason
			cur.MinYear = normalized.MinYear
			cur.MaxYear = normalized.MaxYear
			cur.MinRating = normalized.MinRating
			cur.MaxRating = normalized.MaxRating
			cur.MinVoteCount = normalized.MinVoteCount
			cur.MinRuntimeMinutes = normalized.MinRuntimeMinutes
			cur.MaxRuntimeMinutes = normalized.MaxRuntimeMinutes
			cur.MinSeasons = normalized.MinSeasons
			cur.MaxSeasons = normalized.MaxSeasons
			cur.AnimeFilter = normalized.AnimeFilter
			cur.IncludeGenres = normalized.IncludeGenres
			cur.ExcludeGenres = normalized.ExcludeGenres
			cur.IncludeCertifications = normalized.IncludeCertifications
			cur.ExcludeCertifications = normalized.ExcludeCertifications
			cur.IncludeActors = normalized.IncludeActors
			cur.IncludeDirectors = normalized.IncludeDirectors
			cur.IncludeStudios = normalized.IncludeStudios
			cur.IncludeKeywords = normalized.IncludeKeywords
			cur.ExcludeKeywords = normalized.ExcludeKeywords
			cur.ReleaseStatuses = normalized.ReleaseStatuses
			cur.UpdatedAt = now
			p.RequestAutoRules[i] = cur
			updated = cur
			return nil
		}
		return store.ErrRequestRuleNotFound
	})
	if err != nil {
		if err == store.ErrRequestRuleNotFound {
			return store.RequestAutoRule{}, errNotFound("Request auto-moderation rule not found.")
		}
		return store.RequestAutoRule{}, err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "request_rule.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Enabled=%v, priority=%d, action=%s, scope=%s (%s), media=%s, max_per_week=%d", updated.Enabled, updated.Priority, updated.Action, updated.ScopeKind, updated.TargetLabel, updated.MediaType, updated.MaxPerWeek),
	})
	return updated, nil
}

func (s *Service) DeleteRequestAutoRule(ctx context.Context, binID, ruleID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return errForbidden("Request moderation is disabled for this Bin.")
	}

	now := s.now().UTC()
	var removed store.RequestAutoRule
	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		kept := make([]store.RequestAutoRule, 0, len(p.RequestAutoRules))
		found := false
		for _, rr := range p.RequestAutoRules {
			if rr.ID == ruleID {
				removed = rr
				found = true
				continue
			}
			kept = append(kept, rr)
		}
		if !found {
			return store.ErrRequestRuleNotFound
		}
		p.RequestAutoRules = kept
		return nil
	})
	if err != nil {
		if err == store.ErrRequestRuleNotFound {
			return errNotFound("Request auto-moderation rule not found.")
		}
		return err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "request_rule.delete",
		Target:        removed.Name,
		Detail:        fmt.Sprintf("Deleted request rule for %s", removed.TargetLabel),
	})
	return nil
}

func requestCountsTowardWeeklyQuota(r siloclient.MediaRequest, cutoff time.Time) bool {
	if o := strings.ToLower(strings.TrimSpace(r.Outcome)); o == "declined" || o == "cancelled" || o == "failed" {
		return false
	}
	qualifying := false
	if state := strings.ToLower(strings.TrimSpace(r.State)); state != "" {
		switch state {
		case "approved", "processing", "partially_available", "available", "completed", "downloading", "queued":
			qualifying = true
		}
	} else {
		switch strings.ToLower(strings.TrimSpace(r.Status)) {
		case "approved", "queued", "downloading", "completed", "available", "processing":
			qualifying = true
		}
	}
	if !qualifying {
		return false
	}
	if strings.TrimSpace(r.CreatedAt) == "" {
		return true
	}
	createdAt, err := parseRFC3339Time(r.CreatedAt)
	if err != nil {
		return true
	}
	return !createdAt.Before(cutoff)
}

func normalizeDetailMediaType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "movie":
		return "movie"
	case "series", "tv", "show":
		return "series"
	default:
		return ""
	}
}

func (s *Service) getCachedRequestMediaDetail(ctx context.Context, cl *siloclient.Client, mediaType string, tmdbID int) (*siloclient.RequestMediaDetail, error) {
	if tmdbID <= 0 {
		return nil, errMediaDetailUnavailable
	}
	mt := normalizeDetailMediaType(mediaType)
	if mt == "" {
		return nil, errMediaDetailUnavailable
	}
	key := mt + ":" + strconv.Itoa(tmdbID)
	now := s.now().UTC()

	s.reqMetaMu.Lock()
	if s.reqMetaCache != nil {
		if entry, ok := s.reqMetaCache[key]; ok {
			ttl := requestMediaDetailCacheTTL
			if entry.failed {
				ttl = requestMediaDetailNegativeTTL
			}
			if now.Sub(entry.fetchedAt) < ttl {
				if entry.failed {
					s.reqMetaMu.Unlock()
					return nil, errMediaDetailUnavailable
				}
				d := entry.detail
				s.reqMetaMu.Unlock()
				return &d, nil
			}
			delete(s.reqMetaCache, key)
		}
	}
	s.reqMetaMu.Unlock()

	detail, err := cl.GetRequestMediaDetail(ctx, mt, tmdbID)

	s.reqMetaMu.Lock()
	if s.reqMetaCache == nil {
		s.reqMetaCache = make(map[string]cachedMediaDetail)
	}
	if len(s.reqMetaCache) >= requestMediaDetailMaxEntries {
		for k, v := range s.reqMetaCache {
			ttl := requestMediaDetailCacheTTL
			if v.failed {
				ttl = requestMediaDetailNegativeTTL
			}
			if now.Sub(v.fetchedAt) >= ttl {
				delete(s.reqMetaCache, k)
			}
		}
	}
	// Hard cap: if still at/over limit, evict oldest entries until under limit.
	for len(s.reqMetaCache) >= requestMediaDetailMaxEntries {
		var oldestKey string
		var oldestAt time.Time
		first := true
		for k, v := range s.reqMetaCache {
			if first || v.fetchedAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.fetchedAt
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.reqMetaCache, oldestKey)
	}
	if err != nil {
		s.reqMetaCache[key] = cachedMediaDetail{failed: true, fetchedAt: now}
		s.reqMetaMu.Unlock()
		return nil, err
	}
	s.reqMetaCache[key] = cachedMediaDetail{detail: detail, fetchedAt: now}
	s.reqMetaMu.Unlock()
	return &detail, nil
}

func ruleScopeAndMediaMatches(rule store.RequestAutoRule, member siloclient.AdminUser, req siloclient.MediaRequest) bool {
	switch rule.ScopeKind {
	case "bin":
	case "sub_group":
		if rule.TargetGroupID <= 0 || member.NumericGroupID() != rule.TargetGroupID {
			return false
		}
	case "user":
		if len(rule.TargetUserIDs) > 0 {
			if !slices.Contains(rule.TargetUserIDs, member.NumericID()) {
				return false
			}
		} else if rule.TargetUserID <= 0 || member.NumericID() != rule.TargetUserID {
			return false
		}
	case "profile":
		reqProfID := strings.TrimSpace(req.RequestedByProfileID)
		reqUserID := req.NumericUserID()
		if reqUserID <= 0 || reqProfID == "" || len(rule.TargetProfileKeys) == 0 {
			return false
		}
		if !slices.Contains(rule.TargetProfileKeys, fmt.Sprintf("%d:%s", reqUserID, reqProfID)) {
			return false
		}
	default:
		return false
	}

	reqType := strings.ToLower(strings.TrimSpace(req.MediaType))
	switch strings.ToLower(strings.TrimSpace(rule.MediaType)) {
	case "", "any":
		return true
	case "movie":
		return reqType == "movie"
	case "series":
		return reqType == "series" || reqType == "tv" || reqType == "show"
	default:
		return false
	}
}

func ruleNeedsMediaDetail(rule store.RequestAutoRule, req siloclient.MediaRequest) bool {
	if rule.MinRating > 0 || rule.MaxRating > 0 || rule.MinVoteCount > 0 ||
		rule.MinRuntimeMinutes > 0 || rule.MaxRuntimeMinutes > 0 ||
		rule.MinSeasons > 0 || rule.MaxSeasons > 0 ||
		len(rule.IncludeGenres) > 0 || len(rule.ExcludeGenres) > 0 ||
		len(rule.IncludeCertifications) > 0 || len(rule.ExcludeCertifications) > 0 ||
		len(rule.IncludeActors) > 0 || len(rule.IncludeDirectors) > 0 || len(rule.IncludeStudios) > 0 ||
		len(rule.IncludeKeywords) > 0 || len(rule.ExcludeKeywords) > 0 ||
		len(rule.ReleaseStatuses) > 0 {
		return true
	}
	if (rule.MinYear > 0 || rule.MaxYear > 0) && (req.Year == nil || *req.Year <= 0) {
		return true
	}
	af := strings.ToLower(strings.TrimSpace(rule.AnimeFilter))
	if (af == "only_anime" || af == "exclude_anime") && !req.IsAnime {
		return true
	}
	return false
}

func resolveRequestYear(req siloclient.MediaRequest, detail *siloclient.RequestMediaDetail) int {
	if req.Year != nil && *req.Year > 0 {
		return *req.Year
	}
	if detail != nil {
		if detail.Year > 0 {
			return detail.Year
		}
		if len(detail.ReleaseDate) >= 4 {
			if y, err := strconv.Atoi(detail.ReleaseDate[:4]); err == nil && y > 0 {
				return y
			}
		}
	}
	return 0
}

func containsJapaneseKana(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return true
		}
	}
	return false
}

func detailLooksAnime(detail *siloclient.RequestMediaDetail) bool {
	if detail == nil {
		return false
	}
	hasAnimation := false
	for _, g := range detail.Genres {
		lg := strings.ToLower(strings.TrimSpace(g))
		if lg == "anime" {
			return true
		}
		if lg == "animation" {
			hasAnimation = true
		}
	}
	if !hasAnimation {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(detail.OriginalLanguage), "ja") {
		return true
	}
	for _, cc := range detail.OriginCountries {
		if strings.EqualFold(strings.TrimSpace(cc), "jp") {
			return true
		}
	}
	return containsJapaneseKana(detail.OriginalTitle)
}

func matchAnyExactCI(candidates, targets []string) []string {
	if len(candidates) == 0 || len(targets) == 0 {
		return nil
	}
	targetSet := make(map[string]bool, len(targets))
	for _, t := range targets {
		if nt := strings.ToLower(strings.TrimSpace(t)); nt != "" {
			targetSet[nt] = true
		}
	}
	var matched []string
	seen := make(map[string]bool)
	for _, c := range candidates {
		ct := strings.TrimSpace(c)
		lc := strings.ToLower(ct)
		if lc != "" && targetSet[lc] && !seen[lc] {
			seen[lc] = true
			matched = append(matched, ct)
		}
	}
	return matched
}

func matchAnyContainsCI(candidates, needles []string) (string, bool) {
	if len(candidates) == 0 || len(needles) == 0 {
		return "", false
	}
	for _, c := range candidates {
		ct := strings.TrimSpace(c)
		if ct == "" {
			continue
		}
		lc := strings.ToLower(ct)
		for _, n := range needles {
			ln := strings.ToLower(strings.TrimSpace(n))
			if ln != "" && strings.Contains(lc, ln) {
				return ct, true
			}
		}
	}
	return "", false
}

func matchRequestAgainstRule(req siloclient.MediaRequest, detail *siloclient.RequestMediaDetail, rule store.RequestAutoRule, scope *binScope) (bool, []string) {
	if scope == nil {
		return false, nil
	}
	member, ok := scope.memberByID[req.NumericUserID()]
	if !ok {
		return false, nil
	}
	if !ruleScopeAndMediaMatches(rule, member, req) {
		return false, nil
	}

	reasons := make([]string, 0, 4)

	// Year range.
	if rule.MinYear > 0 || rule.MaxYear > 0 {
		year := resolveRequestYear(req, detail)
		if year <= 0 {
			return false, nil
		}
		if rule.MinYear > 0 {
			if year < rule.MinYear {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Year %d >= %d", year, rule.MinYear))
		}
		if rule.MaxYear > 0 {
			if year > rule.MaxYear {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Year %d <= %d", year, rule.MaxYear))
		}
	}

	// Anime filter.
	switch strings.ToLower(strings.TrimSpace(rule.AnimeFilter)) {
	case "only_anime":
		if !req.IsAnime && !detailLooksAnime(detail) {
			return false, nil
		}
		reasons = append(reasons, "Anime")
	case "exclude_anime":
		if req.IsAnime {
			return false, nil
		}
		if detail == nil {
			return false, nil
		}
		if detailLooksAnime(detail) {
			return false, nil
		}
		reasons = append(reasons, "Non-anime")
	}

	// TMDB rating & vote count.
	if rule.MinRating > 0 || rule.MaxRating > 0 {
		if detail == nil || detail.VoteAverage <= 0 {
			return false, nil
		}
		if rule.MinRating > 0 {
			if detail.VoteAverage < rule.MinRating {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Rating %.1f >= %.1f", detail.VoteAverage, rule.MinRating))
		}
		if rule.MaxRating > 0 {
			if detail.VoteAverage > rule.MaxRating {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Rating %.1f <= %.1f", detail.VoteAverage, rule.MaxRating))
		}
	}
	if rule.MinVoteCount > 0 {
		if detail == nil || detail.VoteCount < rule.MinVoteCount {
			return false, nil
		}
		reasons = append(reasons, fmt.Sprintf("%d votes >= %d", detail.VoteCount, rule.MinVoteCount))
	}

	// Runtime.
	if rule.MinRuntimeMinutes > 0 || rule.MaxRuntimeMinutes > 0 {
		if detail == nil || detail.Runtime <= 0 {
			return false, nil
		}
		if rule.MinRuntimeMinutes > 0 {
			if detail.Runtime < rule.MinRuntimeMinutes {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Runtime %dm >= %dm", detail.Runtime, rule.MinRuntimeMinutes))
		}
		if rule.MaxRuntimeMinutes > 0 {
			if detail.Runtime > rule.MaxRuntimeMinutes {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Runtime %dm <= %dm", detail.Runtime, rule.MaxRuntimeMinutes))
		}
	}

	// Season count.
	if rule.MinSeasons > 0 || rule.MaxSeasons > 0 {
		seasons := 0
		if detail != nil && detail.NumberOfSeasons > 0 {
			seasons = detail.NumberOfSeasons
		} else if len(req.Seasons) > 0 {
			seasons = len(req.Seasons)
		}
		if seasons <= 0 {
			return false, nil
		}
		if rule.MinSeasons > 0 {
			if seasons < rule.MinSeasons {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("%d seasons >= %d", seasons, rule.MinSeasons))
		}
		if rule.MaxSeasons > 0 {
			if seasons > rule.MaxSeasons {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("%d seasons <= %d", seasons, rule.MaxSeasons))
		}
	}

	// Genres (include / exclude).
	if len(rule.IncludeGenres) > 0 {
		if detail == nil || len(detail.Genres) == 0 {
			return false, nil
		}
		matched := matchAnyExactCI(detail.Genres, rule.IncludeGenres)
		if len(matched) == 0 {
			return false, nil
		}
		reasons = append(reasons, "Genre: "+strings.Join(matched, ", "))
	}
	if len(rule.ExcludeGenres) > 0 {
		if detail == nil || len(detail.Genres) == 0 {
			return false, nil
		}
		if len(matchAnyExactCI(detail.Genres, rule.ExcludeGenres)) > 0 {
			return false, nil
		}
		reasons = append(reasons, "Excludes genre: "+strings.Join(rule.ExcludeGenres, ", "))
	}

	// Content ratings / certifications (include / exclude).
	certRatedAdded := false
	if len(rule.IncludeCertifications) > 0 {
		if detail == nil || strings.TrimSpace(detail.ContentRating) == "" {
			return false, nil
		}
		rating := strings.TrimSpace(detail.ContentRating)
		if len(matchAnyExactCI([]string{rating}, rule.IncludeCertifications)) == 0 {
			return false, nil
		}
		reasons = append(reasons, "Rated "+rating)
		certRatedAdded = true
	}
	if len(rule.ExcludeCertifications) > 0 {
		if detail == nil || strings.TrimSpace(detail.ContentRating) == "" {
			return false, nil
		}
		rating := strings.TrimSpace(detail.ContentRating)
		if len(matchAnyExactCI([]string{rating}, rule.ExcludeCertifications)) > 0 {
			return false, nil
		}
		if !certRatedAdded {
			reasons = append(reasons, "Rated "+rating)
		}
	}

	// Actors / cast.
	if len(rule.IncludeActors) > 0 {
		if detail == nil || len(detail.Cast) == 0 {
			return false, nil
		}
		castNames := make([]string, 0, len(detail.Cast))
		for _, c := range detail.Cast {
			if strings.TrimSpace(c.Name) != "" {
				castNames = append(castNames, c.Name)
			}
		}
		matchedActor, ok := matchAnyContainsCI(castNames, rule.IncludeActors)
		if !ok {
			return false, nil
		}
		reasons = append(reasons, "Cast: "+matchedActor)
	}

	// Directors / creators.
	if len(rule.IncludeDirectors) > 0 {
		if detail == nil {
			return false, nil
		}
		candidates := make([]string, 0, 1+len(detail.Creators))
		if strings.TrimSpace(detail.Director) != "" {
			candidates = append(candidates, detail.Director)
		}
		candidates = append(candidates, detail.Creators...)
		matchedDir, ok := matchAnyContainsCI(candidates, rule.IncludeDirectors)
		if !ok {
			return false, nil
		}
		reasons = append(reasons, "Director/Creator: "+matchedDir)
	}

	// Studios / networks.
	if len(rule.IncludeStudios) > 0 {
		if detail == nil {
			return false, nil
		}
		candidates := make([]string, 0, len(detail.ProductionCompanies)+len(detail.Networks))
		candidates = append(candidates, detail.ProductionCompanies...)
		candidates = append(candidates, detail.Networks...)
		matchedStudio, ok := matchAnyContainsCI(candidates, rule.IncludeStudios)
		if !ok {
			return false, nil
		}
		reasons = append(reasons, "Studio/Network: "+matchedStudio)
	}

	// Title / overview / tagline keywords.
	if len(rule.IncludeKeywords) > 0 || len(rule.ExcludeKeywords) > 0 {
		var sb strings.Builder
		sb.WriteString(req.Title)
		sb.WriteByte(' ')
		sb.WriteString(req.Overview)
		if detail != nil {
			sb.WriteByte(' ')
			sb.WriteString(detail.Title)
			sb.WriteByte(' ')
			sb.WriteString(detail.OriginalTitle)
			sb.WriteByte(' ')
			sb.WriteString(detail.Overview)
			sb.WriteByte(' ')
			sb.WriteString(detail.Tagline)
		}
		haystack := strings.ToLower(sb.String())

		if len(rule.IncludeKeywords) > 0 {
			foundKW := ""
			for _, kw := range rule.IncludeKeywords {
				lkw := strings.ToLower(strings.TrimSpace(kw))
				if lkw != "" && strings.Contains(haystack, lkw) {
					foundKW = kw
					break
				}
			}
			if foundKW == "" {
				return false, nil
			}
			reasons = append(reasons, fmt.Sprintf("Keyword: %q", foundKW))
		}
		if len(rule.ExcludeKeywords) > 0 {
			if detail == nil {
				return false, nil
			}
			for _, kw := range rule.ExcludeKeywords {
				lkw := strings.ToLower(strings.TrimSpace(kw))
				if lkw != "" && strings.Contains(haystack, lkw) {
					return false, nil
				}
			}
		}
	}

	// Release status.
	if len(rule.ReleaseStatuses) > 0 {
		if detail == nil || strings.TrimSpace(detail.Status) == "" {
			return false, nil
		}
		status := strings.TrimSpace(detail.Status)
		if len(matchAnyExactCI([]string{status}, rule.ReleaseStatuses)) == 0 {
			return false, nil
		}
		reasons = append(reasons, "Status: "+status)
	}

	if len(reasons) == 0 {
		mediaLbl := "Any media"
		switch strings.ToLower(strings.TrimSpace(rule.MediaType)) {
		case "movie":
			mediaLbl = "Movies"
		case "series":
			mediaLbl = "Series"
		}
		if strings.TrimSpace(rule.TargetLabel) != "" {
			reasons = append(reasons, fmt.Sprintf("%s in %s", mediaLbl, rule.TargetLabel))
		} else {
			reasons = append(reasons, mediaLbl)
		}
	}

	return true, reasons
}

func formatRequestMetadataSummary(req siloclient.MediaRequest, detail *siloclient.RequestMediaDetail) string {
	parts := make([]string, 0, 5)
	if detail != nil {
		if cr := strings.TrimSpace(detail.ContentRating); cr != "" {
			parts = append(parts, cr)
		}
		if detail.VoteAverage > 0 {
			parts = append(parts, fmt.Sprintf("%.1f★", detail.VoteAverage))
		}
		if len(detail.Genres) > 0 {
			genres := detail.Genres
			if len(genres) > 2 {
				genres = genres[:2]
			}
			parts = append(parts, strings.Join(genres, ", "))
		}
		studio := ""
		if len(detail.ProductionCompanies) > 0 {
			studio = strings.TrimSpace(detail.ProductionCompanies[0])
		} else if len(detail.Networks) > 0 {
			studio = strings.TrimSpace(detail.Networks[0])
		}
		if studio != "" {
			parts = append(parts, studio)
		}
		credit := ""
		if len(detail.Cast) > 0 && strings.TrimSpace(detail.Cast[0].Name) != "" {
			credit = strings.TrimSpace(detail.Cast[0].Name)
		} else if strings.TrimSpace(detail.Director) != "" {
			credit = strings.TrimSpace(detail.Director)
		} else if len(detail.Creators) > 0 && strings.TrimSpace(detail.Creators[0]) != "" {
			credit = strings.TrimSpace(detail.Creators[0])
		}
		if credit != "" {
			parts = append(parts, credit)
		}
	}
	if len(parts) == 0 {
		if req.IsAnime {
			parts = append(parts, "Anime")
		}
		if len(req.Seasons) > 0 {
			parts = append(parts, fmt.Sprintf("%d season(s)", len(req.Seasons)))
		}
	}
	return strings.Join(parts, " · ")
}

type userWeeklyQuotaCounts struct {
	total  int
	movie  int
	series int
}

func addUserWeeklyQuota(m map[int]*userWeeklyQuotaCounts, uid int, mediaType string) {
	q := m[uid]
	if q == nil {
		q = &userWeeklyQuotaCounts{}
		m[uid] = q
	}
	q.total++
	switch normalizeDetailMediaType(mediaType) {
	case "movie":
		q.movie++
	case "series":
		q.series++
	}
}

func userWeeklyQuotaCountFor(m map[int]*userWeeklyQuotaCounts, uid int, ruleMediaType string) int {
	q := m[uid]
	if q == nil {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(ruleMediaType)) {
	case "movie":
		return q.movie
	case "series":
		return q.series
	default:
		return q.total
	}
}

func sortPendingRequestsFIFO(reqs []siloclient.MediaRequest) {
	sort.SliceStable(reqs, func(i, j int) bool {
		ti, errI := parseRFC3339Time(reqs[i].CreatedAt)
		tj, errJ := parseRFC3339Time(reqs[j].CreatedAt)
		if errI == nil && errJ == nil && !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if errI == nil && errJ != nil {
			return true
		}
		if errI != nil && errJ == nil {
			return false
		}
		return reqs[i].ID < reqs[j].ID
	})
}

type ruleEvalOutcome int

const (
	ruleEvalNotMatched ruleEvalOutcome = iota
	ruleEvalMatched
	ruleEvalIndeterminate
)

// evaluateRequestRule classifies an applicable rule into a 3-state outcome:
// matched, not_matched, or indeterminate (when required metadata is unavailable).
// Callers must fail closed on indeterminate outcomes so lower-priority catch-all
// rules can never override an unevaluable higher-priority rule.
func evaluateRequestRule(
	req siloclient.MediaRequest,
	member siloclient.AdminUser,
	rule store.RequestAutoRule,
	scope *binScope,
	ensureDetail func() (*siloclient.RequestMediaDetail, error),
) (ruleEvalOutcome, []string) {
	if scope == nil || !ruleScopeAndMediaMatches(rule, member, req) {
		return ruleEvalNotMatched, nil
	}
	if req.Year != nil && *req.Year > 0 {
		if rule.MinYear > 0 && *req.Year < rule.MinYear {
			return ruleEvalNotMatched, nil
		}
		if rule.MaxYear > 0 && *req.Year > rule.MaxYear {
			return ruleEvalNotMatched, nil
		}
	}
	if strings.EqualFold(strings.TrimSpace(rule.AnimeFilter), "exclude_anime") && req.IsAnime {
		return ruleEvalNotMatched, nil
	}

	var detail *siloclient.RequestMediaDetail
	if ruleNeedsMediaDetail(rule, req) {
		d, err := ensureDetail()
		if err != nil || d == nil {
			return ruleEvalIndeterminate, nil
		}
		detail = d
	}
	matched, reasons := matchRequestAgainstRule(req, detail, rule, scope)
	if !matched {
		return ruleEvalNotMatched, nil
	}
	return ruleEvalMatched, reasons
}

func (s *Service) PreviewRequestAutoRules(ctx context.Context, binID string, viewer Viewer, includeDisabled bool) (RequestAutoPreviewResult, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return RequestAutoPreviewResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return RequestAutoPreviewResult{}, errForbidden("Request moderation is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Request auto-moderation rules"); err != nil {
		return RequestAutoPreviewResult{}, err
	}
	allRequests, err := cl.ListRequests(ctx)
	if err != nil {
		return RequestAutoPreviewResult{}, err
	}

	now := s.now().UTC()
	cutoff := now.Add(-7 * 24 * time.Hour)
	simRecentCounts := make(map[int]*userWeeklyQuotaCounts)
	pending := make([]siloclient.MediaRequest, 0)
	for _, req := range allRequests {
		uid := req.NumericUserID()
		if !scope.memberIDSet[uid] {
			continue
		}
		if isPendingMediaRequest(req) {
			pending = append(pending, req)
		} else if requestCountsTowardWeeklyQuota(req, cutoff) {
			addUserWeeklyQuota(simRecentCounts, uid, req.MediaType)
		}
	}
	sortPendingRequestsFIFO(pending)

	// Fetch unique TMDB details concurrently using a bounded worker pool (5 goroutines).
	type detailJob struct {
		key       string
		mediaType string
		tmdbID    int
	}
	type detailRes struct {
		detail *siloclient.RequestMediaDetail
		err    error
	}
	jobSet := make(map[string]detailJob)
	for _, req := range pending {
		if req.TMDBID <= 0 {
			continue
		}
		mt := normalizeDetailMediaType(req.MediaType)
		if mt == "" {
			continue
		}
		k := mt + ":" + strconv.Itoa(req.TMDBID)
		if _, exists := jobSet[k]; !exists {
			jobSet[k] = detailJob{key: k, mediaType: mt, tmdbID: req.TMDBID}
		}
	}
	fetchedDetails := make(map[string]detailRes, len(jobSet))
	if len(jobSet) > 0 {
		jobs := make(chan detailJob, len(jobSet))
		for _, j := range jobSet {
			jobs <- j
		}
		close(jobs)

		workers := min(5, len(jobSet))
		var resMu sync.Mutex
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for job := range jobs {
					d, dErr := s.getCachedRequestMediaDetail(ctx, cl, job.mediaType, job.tmdbID)
					resMu.Lock()
					fetchedDetails[job.key] = detailRes{detail: d, err: dErr}
					resMu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	rules := sortedRequestAutoRules(scope.bin.RequestAutoRules)
	items := make([]RequestAutoPreviewMatch, 0, len(pending))

	for _, req := range pending {
		uid := req.NumericUserID()
		member, ok := scope.memberByID[uid]
		if !ok {
			continue
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Media Request"
		}

		var detail *siloclient.RequestMediaDetail
		var detailErr error
		if req.TMDBID > 0 {
			mt := normalizeDetailMediaType(req.MediaType)
			if mt != "" {
				r := fetchedDetails[mt+":"+strconv.Itoa(req.TMDBID)]
				detail, detailErr = r.detail, r.err
			} else {
				detailErr = errMediaDetailUnavailable
			}
		} else {
			detailErr = errMediaDetailUnavailable
		}

		var yearPtr *int
		if y := resolveRequestYear(req, detail); y > 0 {
			yearPtr = &y
		}

		match := RequestAutoPreviewMatch{
			RequestID:         req.ID,
			Title:             title,
			Year:              yearPtr,
			MediaType:         req.MediaType,
			RequesterUsername: member.Username,
			Action:            "manual",
			MatchedReasons:    []string{},
			MetadataSummary:   formatRequestMetadataSummary(req, detail),
		}

		ensurePreviewDetail := func() (*siloclient.RequestMediaDetail, error) {
			return detail, detailErr
		}

		for _, rule := range rules {
			if !includeDisabled && !rule.Enabled {
				continue
			}
			outcome, reasons := evaluateRequestRule(req, member, rule, scope, ensurePreviewDetail)
			if outcome == ruleEvalIndeterminate {
				// Fail closed on enabled rules: stop evaluating lower-priority rules
				// so a catch-all rule cannot approve a request when a higher-priority
				// rule could not be evaluated due to missing/failed metadata.
				if rule.Enabled {
					match.Action = "manual"
					match.MatchedRuleID = ""
					match.MatchedRuleName = ""
					match.BlockedByRuleID = rule.ID
					match.BlockedByRuleName = rule.Name
					match.DeferredReason = fmt.Sprintf("Metadata unavailable while evaluating rule %q; deferred to manual review.", rule.Name)
					break
				}
				continue
			}
			if outcome != ruleEvalMatched {
				continue
			}
			if rule.Action == "approve" && rule.MaxPerWeek > 0 && userWeeklyQuotaCountFor(simRecentCounts, uid, rule.MediaType) >= rule.MaxPerWeek {
				continue
			}
			match.MatchedRuleID = rule.ID
			match.MatchedRuleName = rule.Name
			match.MatchedRuleEnabled = rule.Enabled
			match.Action = rule.Action
			match.MatchedReasons = reasons
			// Disabled draft rules must not exhaust quota for subsequent enabled rules.
			if rule.Action == "approve" && rule.Enabled {
				addUserWeeklyQuota(simRecentCounts, uid, req.MediaType)
			}
			break
		}

		items = append(items, match)
	}

	return RequestAutoPreviewResult{Items: items}, nil
}

func (s *Service) RunRequestAutoRulesNow(ctx context.Context, binID string, viewer Viewer) (RequestAutoEvalResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return RequestAutoEvalResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowRequestModeration {
		return RequestAutoEvalResult{}, errForbidden("Request moderation is disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminRequestsModerate, "Request auto-moderation rules"); err != nil {
		return RequestAutoEvalResult{}, err
	}
	allRequests, err := cl.ListRequests(ctx)
	if err != nil {
		return RequestAutoEvalResult{}, err
	}
	res, _ := s.evaluateBinRequestAutoRulesWithScope(ctx, st, cl, scope, allRequests, viewer.UserID, viewer.UserName)
	return res, nil
}

func (s *Service) evaluateBinRequestAutoRulesWithScope(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	allRequests []siloclient.MediaRequest,
	actorUserID int,
	actorUsername string,
) (RequestAutoEvalResult, []string) {
	if len(scope.bin.RequestAutoRules) == 0 {
		return RequestAutoEvalResult{}, nil
	}
	rules := sortedRequestAutoRules(scope.bin.RequestAutoRules)
	enabledRules := make([]store.RequestAutoRule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled {
			enabledRules = append(enabledRules, r)
		}
	}
	if len(enabledRules) == 0 {
		return RequestAutoEvalResult{}, nil
	}

	now := s.now().UTC()
	cutoff := now.Add(-7 * 24 * time.Hour)
	if strings.TrimSpace(actorUsername) == "" {
		actorUsername = "request-rules"
	}

	recentCounts := make(map[int]*userWeeklyQuotaCounts)
	pending := make([]siloclient.MediaRequest, 0)
	for _, req := range allRequests {
		uid := req.NumericUserID()
		if !scope.memberIDSet[uid] {
			continue
		}
		if isPendingMediaRequest(req) {
			pending = append(pending, req)
		} else if requestCountsTowardWeeklyQuota(req, cutoff) {
			addUserWeeklyQuota(recentCounts, uid, req.MediaType)
		}
	}
	sortPendingRequestsFIFO(pending)

	var res RequestAutoEvalResult
	matchDeltas := make(map[string]int)
	var moderatedIDs []string

	for _, req := range pending {
		uid := req.NumericUserID()
		member, ok := scope.memberByID[uid]
		if !ok {
			continue
		}
		res.Checked++
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "Media Request"
		}

		// Lazily fetch TMDB metadata detail only when at least one applicable enabled rule needs it.
		// Track errors explicitly so rules requiring metadata FAIL CLOSED on lookup failures.
		var detail *siloclient.RequestMediaDetail
		var detailErr error
		detailFetched := false
		ensureDetail := func() (*siloclient.RequestMediaDetail, error) {
			if detailFetched {
				return detail, detailErr
			}
			detailFetched = true
			if req.TMDBID <= 0 {
				detailErr = errMediaDetailUnavailable
				return nil, detailErr
			}
			detail, detailErr = s.getCachedRequestMediaDetail(ctx, cl, req.MediaType, req.TMDBID)
			return detail, detailErr
		}

		handled := false
		for _, rule := range enabledRules {
			outcome, reasons := evaluateRequestRule(req, member, rule, scope, ensureDetail)
			if outcome == ruleEvalIndeterminate {
				// Fail closed: stop evaluating lower-priority rules for this request
				// and defer to manual review / next retry.
				res.Deferred++
				break
			}
			if outcome != ruleEvalMatched {
				continue
			}
			reasonSuffix := strings.Join(reasons, ", ")
			switch rule.Action {
			case "approve":
				if rule.MaxPerWeek > 0 && userWeeklyQuotaCountFor(recentCounts, uid, rule.MediaType) >= rule.MaxPerWeek {
					continue
				}
				if err := cl.ApproveRequest(ctx, req.ID, actorUserID); err != nil {
					// Once a rule matches, NEVER fall through to lower-priority rules on action failure.
					res.ActionErrors++
					res.Deferred++
					break
				}
				res.Approved++
				addUserWeeklyQuota(recentCounts, uid, req.MediaType)
				matchDeltas[rule.ID]++
				moderatedIDs = append(moderatedIDs, req.ID)
				detailMsg := fmt.Sprintf("Rule %q auto-approved for %s", rule.Name, member.Username)
				if reasonSuffix != "" {
					detailMsg += fmt.Sprintf(" (%s)", reasonSuffix)
				}
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now,
					BinID:         scope.bin.ID,
					ActorUserID:   actorUserID,
					ActorUsername: actorUsername,
					Action:        "request.auto_approve",
					Target:        title,
					Detail:        detailMsg,
				})
				fields := []webhookField{
					{Name: "Decision", Value: "Auto-Approved", Inline: true},
					{Name: "Rule", Value: rule.Name, Inline: true},
					{Name: "Requested By", Value: member.Username, Inline: true},
					{Name: "Title", Value: title, Inline: true},
				}
				if reasonSuffix != "" {
					fields = append(fields, webhookField{Name: "Matched", Value: reasonSuffix, Inline: false})
				}
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventRequestAutoMod, req.ID, 0, webhookMessage{
					Title:       fmt.Sprintf("Request Auto-Approved: %s", title),
					Description: detailMsg,
					Color:       0x10b981,
					Fields:      fields,
					Timestamp:   now,
				})
				handled = true
			case "decline":
				reason := strings.TrimSpace(rule.DeclineReason)
				if reason == "" {
					reason = fmt.Sprintf("Declined automatically by rule %q.", rule.Name)
				}
				if err := cl.DeclineRequest(ctx, req.ID, reason, actorUserID); err != nil {
					// Once a rule matches, NEVER fall through to lower-priority rules on action failure.
					res.ActionErrors++
					res.Deferred++
					break
				}
				res.Declined++
				matchDeltas[rule.ID]++
				moderatedIDs = append(moderatedIDs, req.ID)
				detailMsg := fmt.Sprintf("Rule %q auto-declined for %s", rule.Name, member.Username)
				if reasonSuffix != "" {
					detailMsg += fmt.Sprintf(" (%s)", reasonSuffix)
				}
				_ = s.recordAudit(st, store.AuditEntry{
					Timestamp:     now,
					BinID:         scope.bin.ID,
					ActorUserID:   actorUserID,
					ActorUsername: actorUsername,
					Action:        "request.auto_decline",
					Target:        title,
					Detail:        detailMsg,
				})
				fields := []webhookField{
					{Name: "Decision", Value: "Auto-Declined", Inline: true},
					{Name: "Rule", Value: rule.Name, Inline: true},
					{Name: "Requested By", Value: member.Username, Inline: true},
					{Name: "Title", Value: title, Inline: true},
					{Name: "Reason", Value: reason, Inline: false},
				}
				if reasonSuffix != "" {
					fields = append(fields, webhookField{Name: "Matched", Value: reasonSuffix, Inline: false})
				}
				s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventRequestAutoMod, req.ID, 0, webhookMessage{
					Title:       fmt.Sprintf("Request Auto-Declined: %s", title),
					Description: detailMsg,
					Color:       0xef4444,
					Fields:      fields,
					Timestamp:   now,
				})
				handled = true
			}
			// Always stop evaluating subsequent rules once a rule matched (even if action failed).
			break
		}
		if !handled {
			res.Skipped++
		}
	}

	if len(matchDeltas) > 0 {
		if _, err := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
			for i := range p.RequestAutoRules {
				if delta := matchDeltas[p.RequestAutoRules[i].ID]; delta > 0 {
					stamp := now
					p.RequestAutoRules[i].MatchCount += delta
					p.RequestAutoRules[i].LastMatchedAt = &stamp
					p.RequestAutoRules[i].UpdatedAt = now
				}
			}
			return nil
		}); err != nil {
			s.recordMaintenancePersistenceError("update request auto-rule match counts", err)
		}
	}

	return res, moderatedIDs
}

func (s *Service) evaluateAllBinRequestAutoRules(ctx context.Context) (approved, declined int) {
	st, cl, err := s.deps()
	if err != nil {
		return 0, 0
	}
	a, d, _ := s.evaluateAllBinRequestAutoRulesWithSnapshot(ctx, st, cl, nil)
	return a, d
}

func (s *Service) evaluateAllBinRequestAutoRulesWithSnapshot(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
) (approved, declined int, moderatedIDs map[string]bool) {
	if !s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		return 0, 0, nil
	}
	bins := st.ListBins()
	eligible := make([]store.Bin, 0, len(bins))
	for _, bin := range bins {
		if !bin.AllowRequestModeration || len(bin.RequestAutoRules) == 0 {
			continue
		}
		for _, r := range bin.RequestAutoRules {
			if r.Enabled {
				eligible = append(eligible, bin)
				break
			}
		}
	}
	if len(eligible) == 0 {
		return 0, 0, nil
	}
	var allRequests []siloclient.MediaRequest
	if snap != nil && snap.requestsOK {
		allRequests = snap.requests
	} else {
		var err error
		allRequests, err = cl.ListRequests(ctx)
		if err != nil {
			return 0, 0, nil
		}
	}
	moderatedIDs = make(map[string]bool)
	for _, staleBin := range eligible {
		if ctx.Err() != nil {
			break
		}
		// F21: Test hook right between ListBins() and acquiring the Bin lock.
		s.invokeBeforeBackgroundBinLockHook("request_auto", staleBin.ID)

		unlock := s.lockBin(staleBin.ID)
		// F21: Reload FRESH Bin state & verify enabled automation rules AFTER acquiring lock!
		freshBin, bErr := st.GetBin(staleBin.ID)
		if bErr != nil || !freshBin.AllowRequestModeration || len(freshBin.RequestAutoRules) == 0 {
			unlock()
			continue
		}
		hasEnabled := false
		for _, r := range freshBin.RequestAutoRules {
			if r.Enabled {
				hasEnabled = true
				break
			}
		}
		if !hasEnabled {
			unlock()
			continue
		}

		var scope *binScope
		var err error
		if snap != nil {
			scope, err = buildBinScopeFromSnapshot(freshBin, snap.groups, snap.users)
		} else {
			scope, err = loadBinScope(ctx, cl, freshBin)
		}
		if err != nil {
			unlock()
			continue
		}
		res, ids := s.evaluateBinRequestAutoRulesWithScope(ctx, st, cl, scope, allRequests, 0, "request-rules")
		unlock()
		approved += res.Approved
		declined += res.Declined
		for _, id := range ids {
			moderatedIDs[id] = true
		}
	}
	if approved > 0 || declined > 0 {
		s.invalidateReadCache()
	}
	return approved, declined, moderatedIDs
}
