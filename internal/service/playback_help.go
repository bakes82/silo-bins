package service

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-20: Simple Playback-Help Flow & Redacted Diagnostic Summary ---

const maxSupportReportDescriptionRunes = 500

type PlaybackHelpDiagnoseInput struct {
	DeviceLabel string `json:"device_label,omitempty"`
	TitleLabel  string `json:"title_label,omitempty"`
}

type PlaybackHelpDiagnosis struct {
	KnownCause         string                   `json:"known_cause"` // "none" | "bedtime" | "daily_limit" | "weekend_limit" | "weekly_limit" | "frozen" | "pool_full" | "account_disabled" | "maintenance" | "history_degraded" | "unknown"
	KnownCauseHeadline string                   `json:"known_cause_headline"`
	KnownCauseDetail   string                   `json:"known_cause_detail"`
	NextAction         string                   `json:"next_action"`
	NextActionLabel    string                   `json:"next_action_label,omitempty"`
	ActiveMaintenance  *PublicMaintenanceNotice `json:"active_maintenance,omitempty"`
	EffectivePolicy    EffectivePolicyStatus    `json:"effective_policy"`
	Diagnostic         store.DiagnosticSummary  `json:"diagnostic"`
}

type SupportReportSubmitInput struct {
	CorrelationID      string `json:"correlation_id,omitempty"`
	Description        string `json:"description,omitempty"`
	IncludeDeviceLabel bool   `json:"include_device_label"`
	IncludeTitleLabel  bool   `json:"include_title_label"`
	DeviceLabel        string `json:"device_label,omitempty"`
	TitleLabel         string `json:"title_label,omitempty"`
	IdempotencyKey     string `json:"idempotency_key,omitempty"`
}

type SupportReportSubmitResult struct {
	Report       store.SupportReport `json:"report"`
	Deduplicated bool                `json:"deduplicated,omitempty"`
}

var (
	reBearerToken = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-~+/=]+`)
	reAuthHeader  = regexp.MustCompile(`(?im)\b(?:authorization|proxy-authorization|cookie|set-cookie)\s*[:=][^\r\n]*`)
	reJWT         = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}\b`)
	reQuerySecret = regexp.MustCompile(`(?i)([?&](?:api_?key|token|access_token|refresh_token|auth|secret|password|passwd|session|sid|cookie|sig|signature|key)=)[^&\s#]+`)
	reKVSecret    = regexp.MustCompile(`(?i)(["']?\b(?:api[_-]?key|x-api-key|access[_-]?token|refresh[_-]?token|secret|token|password|passwd|authorization|proxy-authorization|set-cookie|cookie)["']?\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;'"&]+)`)
	rePrefixedKey = regexp.MustCompile(`\b(?:silo_sk_|sk_live_|sk_test_|sk_|pk_live_|ghp_|xoxb-)[A-Za-z0-9._-]{8,}\b`)
	reRawURL      = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)
	reIPv4        = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	reIPv6Cand    = regexp.MustCompile(`(?i)\[?(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:\.[0-9]{1,3}){0,3}(?:%[a-z0-9._-]+)?\]?`)
)

// redactDiagnosticText removes recognized credentials, sensitive URL components,
// IP addresses, and unrelated names. Free-form text still requires user review;
// pattern-based redaction cannot identify every possible secret.
func redactDiagnosticText(input string, forbiddenNames []string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	// Strip ASCII control characters (preserve spaces & standard newlines)
	var clean strings.Builder
	clean.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			clean.WriteRune(r)
		}
	}
	s = clean.String()

	// Remove whole header values, including every cookie and Basic credentials.
	s = reAuthHeader.ReplaceAllString(s, "[redacted-header]")
	// Quoted JSON/form values may contain spaces or escaped quotes.
	s = reKVSecret.ReplaceAllString(s, "${1}[redacted]")
	s = reBearerToken.ReplaceAllString(s, "[redacted]")
	s = reJWT.ReplaceAllString(s, "[redacted]")

	// Scrub URLs: strip credentials/userinfo, query strings, and fragments so tokens/keys
	// embedded in raw links never survive.
	s = reRawURL.ReplaceAllStringFunc(s, func(raw string) string {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "[redacted-url]"
		}
		parsed.User = nil
		if parsed.RawQuery != "" || parsed.Fragment != "" {
			parsed.RawQuery = ""
			parsed.Fragment = ""
			parsed.RawFragment = ""
			return parsed.String() + "?[redacted]"
		}
		return parsed.String()
	})

	s = reQuerySecret.ReplaceAllString(s, "${1}[redacted]")
	s = rePrefixedKey.ReplaceAllString(s, "[redacted]")
	s = reIPv4.ReplaceAllString(s, "[redacted-ip]")
	s = reIPv6Cand.ReplaceAllStringFunc(s, func(cand string) string {
		trimmed := strings.TrimPrefix(strings.TrimSuffix(cand, "]"), "[")
		if addr, err := netip.ParseAddr(trimmed); err == nil && addr.Is6() {
			return "[redacted-ip]"
		}
		return cand
	})

	// Redact unrelated household/Bin names and unrelated member/sibling names
	// (longest first so multi-word household names match cleanly).
	if len(forbiddenNames) > 0 {
		dedup := make([]string, 0, len(forbiddenNames))
		seen := make(map[string]bool, len(forbiddenNames))
		for _, rawName := range forbiddenNames {
			n := strings.TrimSpace(rawName)
			if len([]rune(n)) < 3 {
				continue
			}
			low := strings.ToLower(n)
			if seen[low] {
				continue
			}
			seen[low] = true
			dedup = append(dedup, n)
		}
		sort.Slice(dedup, func(i, j int) bool {
			return len(dedup[i]) > len(dedup[j])
		})
		for _, name := range dedup {
			pat, err := regexp.Compile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
			if err != nil {
				continue
			}
			s = pat.ReplaceAllString(s, "[redacted]")
		}
	}

	return strings.TrimSpace(s)
}

func (s *Service) collectForbiddenDiagnosticNames(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	ownBin store.Bin,
	ownUserID int,
	ownUsername string,
	ownProfileID string,
	ownProfileName string,
) []string {
	forbidden := make([]string, 0, 16)
	ownLow := map[string]bool{
		strings.ToLower(strings.TrimSpace(ownUsername)):    true,
		strings.ToLower(strings.TrimSpace(ownProfileName)): true,
	}

	// Unrelated Bins' names
	for _, b := range st.ListBins() {
		if b.ID == ownBin.ID {
			continue
		}
		if name := strings.TrimSpace(b.Name); name != "" && !ownLow[strings.ToLower(name)] {
			forbidden = append(forbidden, name)
		}
	}

	// Sibling profiles on own account
	if profs, err := s.cachedListUserProfiles(ctx, cl, ownUserID); err == nil {
		for _, p := range profs {
			if strings.TrimSpace(p.ID) == strings.TrimSpace(ownProfileID) {
				continue
			}
			if name := strings.TrimSpace(p.Name); name != "" && !ownLow[strings.ToLower(name)] {
				forbidden = append(forbidden, name)
			}
		}
	}

	// Other Silo users (both in other Bins and siblings on separate accounts)
	if users, err := s.cachedListUsers(ctx, cl); err == nil {
		for _, u := range users {
			if u.NumericID() == ownUserID {
				continue
			}
			if name := strings.TrimSpace(u.Username); name != "" && !ownLow[strings.ToLower(name)] {
				forbidden = append(forbidden, name)
			}
		}
	}

	return forbidden
}

func (s *Service) evaluatePlaybackHelpForViewer(
	ctx context.Context,
	viewer Viewer,
	deviceLabelOverride string,
	titleLabelOverride string,
) (store.Bin, siloclient.AdminUser, siloclient.UserProfile, PlaybackHelpDiagnosis, []string, error) {
	st, cl, err := s.deps()
	if err != nil {
		return store.Bin{}, siloclient.AdminUser{}, siloclient.UserProfile{}, PlaybackHelpDiagnosis{}, nil, err
	}
	bin, scope, me, gid, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return store.Bin{}, siloclient.AdminUser{}, siloclient.UserProfile{}, PlaybackHelpDiagnosis{}, nil, err
	}

	actingProf, isPrimaryProfile, scopedProfileID := resolveMemberHubActingProfile(ctx, cl, viewer)
	actingViewer := viewer
	if strings.TrimSpace(actingProf.ID) != "" {
		actingViewer.ProfileID = strings.TrimSpace(actingProf.ID)
	}

	now := s.now().UTC()
	sessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	sessionsOK := sessErr == nil

	activeStreams := 0
	subGroupActiveStreams := 0
	memberActiveStreams := 0
	personActiveSessions := 0
	var ownDeviceLabel, ownTitleLabel string

	var subGroupPtr *siloclient.AccessGroup
	if gid > 0 && gid != scope.parent.NumericID() {
		if g, ok := scope.groupByID[gid]; ok {
			cp := g
			subGroupPtr = &cp
		}
	}

	if sessionsOK {
		for _, sess := range sessions {
			suid := sess.NumericUserID()
			sm, ok := scope.memberByID[suid]
			if !ok {
				continue
			}
			activeStreams++
			if subGroupPtr != nil && sm.NumericGroupID() == subGroupPtr.NumericID() {
				subGroupActiveStreams++
			}
			if suid == me.NumericID() {
				memberActiveStreams++
				sessPID := strings.TrimSpace(sess.ProfileID)
				matchesSelf := isPrimaryProfile || (scopedProfileID != "" && sessPID == scopedProfileID)
				if actingViewer.ProfileID == "" || sessPID == actingViewer.ProfileID {
					personActiveSessions++
				}
				if matchesSelf && ownDeviceLabel == "" {
					_, nick, _ := resolveDeviceDisplayInfo(bin, me.NumericID(), sess.DeviceID, sess.ClientName, sess.DevicePlatform)
					if strings.TrimSpace(nick) != "" {
						ownDeviceLabel = strings.TrimSpace(nick)
					} else if strings.TrimSpace(sess.ClientName) != "" {
						ownDeviceLabel = strings.TrimSpace(sess.ClientName)
					}
					if strings.TrimSpace(sess.DisplayTitle()) != "" {
						ownTitleLabel = strings.TrimSpace(sess.DisplayTitle())
					}
				}
			}
		}
	}

	_, appliedRuleEvals := s.buildMemberTimeStatuses(ctx, st, cl, scope, actingViewer, gid, sessions, sessionsOK)
	freshness := PolicyFreshnessLive
	if !sessionsOK {
		freshness = PolicyFreshnessDegraded
	}
	terms := s.currentTerms()
	effPolicy := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin:                   bin,
		ParentGroup:           scope.parent,
		SubGroup:              subGroupPtr,
		Member:                me,
		ProfileID:             actingViewer.ProfileID,
		ApplicableRules:       appliedRuleEvals,
		FallbackTimezone:      householdDefaultTimezone(st.ListTimeRules(bin.ID)),
		PoolActiveStreams:     activeStreams,
		SubGroupActiveStreams: subGroupActiveStreams,
		MemberActiveStreams:   memberActiveStreams,
		PersonActiveSessions:  personActiveSessions,
		SessionsAvailable:     sessionsOK,
		Freshness:             freshness,
		Now:                   now,
		Terms:                 &terms,
	})

	svcStatus := s.buildHouseholdServiceStatus(st, bin.ID, now)
	var activeMaint *PublicMaintenanceNotice
	for i := range svcStatus.Notices {
		if svcStatus.Notices[i].EffectiveState == "active" {
			cp := svcStatus.Notices[i]
			activeMaint = &cp
			break
		}
	}

	knownCause := "none"
	headline := fmt.Sprintf("Your %s rules allow playback right now", terms.GroupSingular)
	detail := fmt.Sprintf("No %s, watch-time limit, pause, or %s cap is blocking playback. If a video still fails to start or buffers, review and submit the redacted diagnostic summary below.", terms.Schedules, strings.ToLower(terms.Capacity))
	nextAction := PolicyNextActionNone
	nextActionLabel := ""

	switch {
	case effPolicy.Status == PolicyStatusBlocked:
		knownCause = effPolicy.ReasonCode
		headline = effPolicy.Headline
		detail = effPolicy.Detail
		nextAction = effPolicy.NextAction
		nextActionLabel = effPolicy.NextActionLabel
	case activeMaint != nil:
		knownCause = "maintenance"
		headline = "Scheduled maintenance is in progress: " + activeMaint.Title
		detail = fmt.Sprintf("%s (%s).", activeMaint.Message, activeMaint.WindowLabel)
		nextAction = PolicyNextActionRetry
		nextActionLabel = "Check again later"
	case effPolicy.Status == PolicyStatusDegraded:
		knownCause = effPolicy.ReasonCode
		headline = effPolicy.Headline
		detail = effPolicy.Detail
		nextAction = effPolicy.NextAction
		nextActionLabel = effPolicy.NextActionLabel
	case svcStatus.ControlsDegraded:
		knownCause = "service_degraded"
		headline = fmt.Sprintf("%s viewing controls are temporarily degraded", terms.GroupSingular)
		detail = svcStatus.DegradedMessage
		nextAction = PolicyNextActionRetry
		nextActionLabel = "Refresh status"
	}

	forbidden := s.collectForbiddenDiagnosticNames(ctx, st, cl, bin, me.NumericID(), me.Username, actingProf.ID, actingProf.Name)

	chosenDevice := strings.TrimSpace(deviceLabelOverride)
	if chosenDevice == "" {
		chosenDevice = ownDeviceLabel
	}
	chosenTitle := strings.TrimSpace(titleLabelOverride)
	if chosenTitle == "" {
		chosenTitle = ownTitleLabel
	}
	if runes := []rune(chosenDevice); len(runes) > 80 {
		chosenDevice = string(runes[:80])
	}
	if runes := []rune(chosenTitle); len(runes) > 120 {
		chosenTitle = string(runes[:120])
	}

	maintTitle := ""
	if activeMaint != nil {
		maintTitle = redactDiagnosticText(activeMaint.Title, forbidden)
	}

	diag := store.DiagnosticSummary{
		CorrelationID:          effPolicy.CorrelationID,
		PluginVersion:          PluginVersion,
		EvaluatedAt:            now,
		PolicyStatus:           effPolicy.Status,
		PolicyReasonCode:       effPolicy.ReasonCode,
		PolicyHeadline:         redactDiagnosticText(effPolicy.Headline, forbidden),
		Freshness:              effPolicy.Freshness,
		ServiceHealthStatus:    svcStatus.OverallStatus,
		OptionalDeviceLabel:    redactDiagnosticText(chosenDevice, forbidden),
		OptionalTitleLabel:     redactDiagnosticText(chosenTitle, forbidden),
		ActiveMaintenanceTitle: maintTitle,
	}

	return bin, me, actingProf, PlaybackHelpDiagnosis{
		KnownCause:         knownCause,
		KnownCauseHeadline: headline,
		KnownCauseDetail:   detail,
		NextAction:         nextAction,
		NextActionLabel:    nextActionLabel,
		ActiveMaintenance:  activeMaint,
		EffectivePolicy:    effPolicy,
		Diagnostic:         diag,
	}, forbidden, nil
}

// DiagnoseMyBinPlaybackHelp evaluates known household causes (bedtime, daily limit,
// freeze, pool full, maintenance) and returns a reviewable redacted diagnostic summary.
func (s *Service) DiagnoseMyBinPlaybackHelp(ctx context.Context, viewer Viewer, in PlaybackHelpDiagnoseInput) (PlaybackHelpDiagnosis, error) {
	_, _, _, diag, _, err := s.evaluatePlaybackHelpForViewer(ctx, viewer, in.DeviceLabel, in.TitleLabel)
	if err != nil {
		return PlaybackHelpDiagnosis{}, err
	}
	return diag, nil
}

// SubmitMyBinSupportReport persists a member-reviewed, strictly redacted support
// report (deduplicated by idempotency_key) and notifies managers without ever
// altering access policy.
func (s *Service) SubmitMyBinSupportReport(ctx context.Context, viewer Viewer, in SupportReportSubmitInput) (SupportReportSubmitResult, error) {
	desc := strings.TrimSpace(in.Description)
	if len([]rune(desc)) > maxSupportReportDescriptionRunes {
		return SupportReportSubmitResult{}, errBadRequest(fmt.Sprintf("Description must be %d characters or fewer.", maxSupportReportDescriptionRunes))
	}

	st, _, err := s.deps()
	if err != nil {
		return SupportReportSubmitResult{}, err
	}

	bin, me, actingProf, diag, forbidden, err := s.evaluatePlaybackHelpForViewer(ctx, viewer, in.DeviceLabel, in.TitleLabel)
	if err != nil {
		return SupportReportSubmitResult{}, err
	}

	summary := diag.Diagnostic
	if cid := strings.TrimSpace(in.CorrelationID); cid != "" && len(cid) <= 64 {
		summary.CorrelationID = redactDiagnosticText(cid, forbidden)
	}
	if !in.IncludeDeviceLabel {
		summary.OptionalDeviceLabel = ""
	}
	if !in.IncludeTitleLabel {
		summary.OptionalTitleLabel = ""
	}

	cleanDesc := redactDiagnosticText(desc, forbidden)
	idem := strings.TrimSpace(in.IdempotencyKey)
	if len(idem) > 120 {
		idem = idem[:120]
	}

	profName := strings.TrimSpace(actingProf.Name)
	if profName == "" {
		profName = me.Username
	}
	now := s.now().UTC()

	rep := store.SupportReport{
		ID:                store.NewSupportReportID(),
		IdempotencyKey:    idem,
		BinID:             bin.ID,
		BinName:           bin.Name,
		ReporterUserID:    me.NumericID(),
		ReporterUsername:  me.Username,
		ReporterProfileID: strings.TrimSpace(actingProf.ID),
		ReporterProfile:   profName,
		Description:       cleanDesc,
		Diagnostic:        summary,
		Status:            "open",
		CreatedAt:         now,
	}

	saved, deduped, err := st.CreateSupportReport(rep)
	if err != nil {
		return SupportReportSubmitResult{}, err
	}

	if !deduped {
		_ = s.recordAudit(st, store.AuditEntry{
			Timestamp:     now,
			BinID:         bin.ID,
			ActorUserID:   me.NumericID(),
			ActorUsername: me.Username,
			Action:        "support_report.submit",
			Target:        profName,
			Detail:        fmt.Sprintf("Submitted redacted playback help report (%s · %s)", saved.Diagnostic.CorrelationID, saved.Diagnostic.PolicyReasonCode),
		})

		// Notify Bin managers (best-effort post-commit, privacy-safe preview)
		notifs := make([]store.InAppNotification, 0, len(bin.ManagerUserIDs))
		for _, mid := range bin.ManagerUserIDs {
			if mid <= 0 || mid == me.NumericID() || bin.IsHelper(mid) {
				continue
			}
			notifs = append(notifs, store.InAppNotification{
				BinID:             bin.ID,
				DedupeKey:         fmt.Sprintf("support:%s:%d", saved.ID, mid),
				RecipientUserID:   mid,
				RequiresRole:      store.NotificationRoleHelperOrManager,
				Category:          store.NotificationCategoryApprovalNeeded,
				Title:             fmt.Sprintf("Playback help report from %s", profName),
				Body:              fmt.Sprintf("%s shared a redacted playback diagnostic summary (%s).", profName, saved.Diagnostic.CorrelationID),
				LockScreenPreview: fmt.Sprintf("%s sent a playback help report", profName),
				ItemKind:          "support_report",
				ItemID:            saved.ID,
				CreatedAt:         now,
			})
		}
		s.enqueueBinNotificationsPostCommit(bin.ID, notifs)
	}

	return SupportReportSubmitResult{
		Report:       saved,
		Deduplicated: deduped,
	}, nil
}

// ListOwnerSupportReports returns all redacted support reports across Bins (Owner only).
func (s *Service) ListOwnerSupportReports(_ context.Context, viewer Viewer) ([]store.SupportReport, error) {
	if !viewer.Admin {
		return nil, errForbidden("Only server administrators can view server-wide support reports.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return nil, errBadRequest("Bins store is not initialized.")
	}
	return st.ListSupportReports(""), nil
}

// ListBinSupportReports returns redacted support reports strictly scoped to binID
// (Bin Managers & Admins ONLY — helpers, members, and other Bins are blocked!).
func (s *Service) ListBinSupportReports(ctx context.Context, binID string, viewer Viewer) ([]store.SupportReport, error) {
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return nil, err
	}
	return st.ListSupportReports(scope.bin.ID), nil
}
