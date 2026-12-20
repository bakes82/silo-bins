package service

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-05: Useful Media-Request Progress, Follow Subscriptions & Playable Readiness ---

const (
	RequestStageWaitingFamilyApproval = "waiting_family_approval"
	RequestStageWaitingServerApproval = "waiting_server_approval"
	RequestStageGettingTitle          = "getting_title"
	RequestStagePartiallyAvailable    = "partially_available"
	RequestStageReady                 = "ready"
	RequestStageDeclined              = "declined"
	RequestStageFailed                = "failed"
	RequestStageCancelled             = "cancelled"
	RequestStageStatusUnavailable     = "status_unavailable"

	maxReadyCatalogLookupsPerTick = 40
)

type RequestProgressInfo struct {
	Stage       string `json:"stage"`
	StageLabel  string `json:"stage_label"`
	StageDetail string `json:"stage_detail"`
	StepIndex   int    `json:"step_index"` // 0..2 for progress steps; -1 for terminal error/unavailable
	TotalSteps  int    `json:"total_steps"`
	Playable    bool   `json:"playable"`
	PlayableURL string `json:"playable_url,omitempty"`
	ContentID   string `json:"content_id,omitempty"`
	NextAction  string `json:"next_action,omitempty"`
}

type MyBinRequestItem struct {
	RequestID         string              `json:"request_id,omitempty"`
	CanonicalMediaKey string              `json:"canonical_media_key"`
	Title             string              `json:"title"`
	MediaType         string              `json:"media_type"`
	TMDBID            int                 `json:"tmdb_id,omitempty"`
	Year              *int                `json:"year,omitempty"`
	SeasonScope       string              `json:"season_scope,omitempty"`
	ContentRating     string              `json:"content_rating,omitempty"`
	CreatedAt         string              `json:"created_at,omitempty"`
	IsOwnRequest      bool                `json:"is_own_request"`
	IsHouseholdShared bool                `json:"is_household_shared"`
	IsFollowing       bool                `json:"is_following"`
	SubscriptionID    string              `json:"subscription_id,omitempty"`
	FollowerCount     int                 `json:"follower_count"`
	Progress          RequestProgressInfo `json:"progress"`
	PlayableURL       string              `json:"playable_url,omitempty"`
}

type MyBinRequestsView struct {
	BinID            string             `json:"bin_id"`
	ModerationMode   string             `json:"moderation_mode"`
	ProfileID        string             `json:"profile_id,omitempty"`
	ProfileName      string             `json:"profile_name,omitempty"`
	IsPrimaryProfile bool               `json:"is_primary_profile"`
	IsChildProfile   bool               `json:"is_child_profile"`
	MyRequests       []MyBinRequestItem `json:"my_requests"`
	HouseholdActive  []MyBinRequestItem `json:"household_active"`
	Subscriptions    []store.RequestSubscription `json:"subscriptions"`
}

type FollowRequestInput struct {
	RequestID         string `json:"request_id,omitempty"`
	CanonicalMediaKey string `json:"canonical_media_key,omitempty"`
	Title             string `json:"title,omitempty"`
	MediaType         string `json:"media_type,omitempty"`
	SeasonScope       string `json:"season_scope,omitempty"`
}

func NormalizeRequestMediaType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "movie", "film":
		return "movie"
	case "series", "tv", "show", "tvshow", "episode":
		return "series"
	default:
		if s := strings.ToLower(strings.TrimSpace(raw)); s != "" {
			return s
		}
		return "movie"
	}
}

func BuildCanonicalMediaKey(mediaType string, tmdbID int, requestID string) string {
	mt := NormalizeRequestMediaType(mediaType)
	if tmdbID > 0 {
		return fmt.Sprintf("%s:%d", mt, tmdbID)
	}
	if rid := strings.TrimSpace(requestID); rid != "" {
		return "req:" + rid
	}
	return ""
}

func FormatSeasonScope(seasons []int, mediaType string) string {
	if NormalizeRequestMediaType(mediaType) != "series" {
		return ""
	}
	if len(seasons) == 0 {
		return "all"
	}
	uniq := make([]int, 0, len(seasons))
	seen := make(map[int]bool, len(seasons))
	for _, s := range seasons {
		if s <= 0 || seen[s] {
			continue
		}
		seen[s] = true
		uniq = append(uniq, s)
	}
	if len(uniq) == 0 {
		return "all"
	}
	sort.Ints(uniq)
	parts := make([]string, len(uniq))
	for i, s := range uniq {
		parts[i] = fmt.Sprintf("S%d", s)
	}
	return strings.Join(parts, ",")
}

func buildPlayableURL(item *siloclient.CatalogItem) string {
	if item == nil {
		return ""
	}
	cid := strings.TrimSpace(item.ContentID)
	if cid == "" {
		return ""
	}
	return "/media/" + url.PathEscape(cid)
}

// ratingRank maps standard US/common TV and movie content ratings onto an
// ordered maturity scale so profile maturity ceilings can be evaluated
// consistently across request readiness (HH-05) and family shelf previews (HH-16).
var contentRatingRank = map[string]int{
	"TV-Y":      10,
	"G":         15,
	"TV-G":      15,
	"TV-Y7":     20,
	"TV-Y7-FV":  22,
	"PG":        30,
	"TV-PG":     30,
	"PG-13":     50,
	"TV-14":     55,
	"R":         70,
	"TV-MA":     75,
	"NC-17":     85,
	"X":         90,
	"NR":        60,
	"UNRATED":   60,
	"NOT RATED": 60,
}

var contentRatingApproxAge = map[string]int{
	"TV-Y":     4,
	"G":        6,
	"TV-G":     6,
	"TV-Y7":    7,
	"TV-Y7-FV": 7,
	"PG":       10,
	"TV-PG":    10,
	"PG-13":    13,
	"TV-14":    14,
	"R":        17,
	"TV-MA":    17,
	"NC-17":    18,
	"X":        18,
}

func normalizeContentRating(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "US:")
	s = strings.TrimSpace(s)
	return s
}

func profileRatingCapLabel(prof siloclient.UserProfile) string {
	if prof.MaxContentRating != nil && strings.TrimSpace(*prof.MaxContentRating) != "" {
		return normalizeContentRating(*prof.MaxContentRating)
	}
	if prof.MaxAdvisoryAge != nil && *prof.MaxAdvisoryAge > 0 {
		return fmt.Sprintf("%d+", *prof.MaxAdvisoryAge)
	}
	if prof.IsChild {
		return "child"
	}
	return ""
}

// profileCanAccessRating checks whether a profile is allowed to see/play a title
// with the given content rating. Restricted/child profiles fail closed on ratings
// above their cap (and on explicit mature ratings when IsChild is set without a cap).
func profileCanAccessRating(prof siloclient.UserProfile, rating string) bool {
	r := normalizeContentRating(rating)
	hasRatingCap := prof.MaxContentRating != nil && strings.TrimSpace(*prof.MaxContentRating) != ""
	hasAgeCap := prof.MaxAdvisoryAge != nil && *prof.MaxAdvisoryAge > 0

	if !hasRatingCap && !hasAgeCap && !prof.IsChild {
		return true
	}
	if r == "" {
		// Unrated / missing rating is conservatively allowed unless explicitly capped
		// below PG on a child profile? Keep conservative: empty rating cannot be proven
		// above cap when Silo catalog already returned it; caller handles unknown metadata separately.
		return true
	}

	if hasRatingCap {
		capStr := normalizeContentRating(*prof.MaxContentRating)
		capRank, capOK := contentRatingRank[capStr]
		itemRank, itemOK := contentRatingRank[r]
		if capOK && itemOK {
			if itemRank > capRank {
				return false
			}
		} else if capOK && !itemOK {
			// Unknown rating string on a rating-capped profile: fail closed!
			return false
		}
	}

	if hasAgeCap {
		capAge := *prof.MaxAdvisoryAge
		if itemAge, ok := contentRatingApproxAge[r]; ok && itemAge > capAge {
			return false
		}
	}

	if prof.IsChild && !hasRatingCap && !hasAgeCap {
		if itemRank, ok := contentRatingRank[r]; ok && itemRank >= contentRatingRank["PG-13"] {
			return false
		}
	}

	return true
}

func requestNormalizedStatusTokens(req siloclient.MediaRequest) (state, status, outcome string) {
	return strings.ToLower(strings.TrimSpace(req.State)),
		strings.ToLower(strings.TrimSpace(req.Status)),
		strings.ToLower(strings.TrimSpace(req.Outcome))
}

func requestIsAvailableToken(tok string) bool {
	switch tok {
	case "available", "fulfilled", "completed", "ready", "imported":
		return true
	default:
		return false
	}
}

func requestIsPartialToken(tok string) bool {
	switch tok {
	case "partially_available", "partial", "partially_fulfilled":
		return true
	default:
		return false
	}
}

// MapRequestProgressStage maps upstream Silo MediaRequest telemetry, the Bin's
// moderation mode, any durable family DecisionReceipt, and verified profile
// catalog availability into an honest user-facing progress stage.
//
// Invariants:
//   - NEVER fabricates fake percentages or ETAs.
//   - NEVER equates "approved" with "ready".
//   - NEVER returns playable=true or a playable_url unless catalog/availability
//     confirms the title is accessible to the acting profile.
func MapRequestProgressStage(
	req siloclient.MediaRequest,
	moderationMode string,
	receipt *store.DecisionReceipt,
	catalogMatch *siloclient.CatalogItem,
	catalogChecked bool,
	profileAccessible bool,
	terms ...store.TerminologyTerms,
) RequestProgressInfo {
	t := resolveTermsOrDefault(terms...)
	st, status, outcome := requestNormalizedStatusTokens(req)
	tokens := []string{st, status, outcome}
	hasToken := func(candidates ...string) bool {
		for _, t := range tokens {
			if t == "" {
				continue
			}
			for _, c := range candidates {
				if t == c {
					return true
				}
			}
		}
		return false
	}

	// 1. Terminal negative outcomes
	if hasToken("cancelled", "canceled") || (receipt != nil && receipt.Decision == store.ReceiptDecisionCancelled) {
		return RequestProgressInfo{
			Stage:       RequestStageCancelled,
			StageLabel:  "Cancelled",
			StageDetail: "This request was cancelled before completion.",
			StepIndex:   -1,
			TotalSteps:  3,
			NextAction:  "You can submit a new request in Silo if you still want this title.",
		}
	}

	if hasToken("declined", "rejected") || (receipt != nil && receipt.Decision == store.ReceiptDecisionDeclined) {
		detail := "This request was declined."
		if reason := strings.TrimSpace(req.OutcomeReason); reason != "" {
			detail = "Declined: " + reason
		} else if receipt != nil && strings.TrimSpace(receipt.ReplyNote) != "" {
			detail = "Declined: " + strings.TrimSpace(receipt.ReplyNote)
		}
		return RequestProgressInfo{
			Stage:       RequestStageDeclined,
			StageLabel:  "Declined",
			StageDetail: detail,
			StepIndex:   -1,
			TotalSteps:  3,
			NextAction:  fmt.Sprintf("Ask a %s if you'd like to revisit this request.", t.ManagerRole),
		}
	}

	if hasToken("failed", "error", "import_failed", "unavailable_source") {
		detail := "The server ran into a problem getting this title."
		if reason := strings.TrimSpace(req.OutcomeReason); reason != "" {
			detail = reason
		}
		return RequestProgressInfo{
			Stage:       RequestStageFailed,
			StageLabel:  "Request failed",
			StageDetail: detail,
			StepIndex:   -1,
			TotalSteps:  3,
			NextAction:  fmt.Sprintf("Ask a %s to retry or submit the request again.", t.ManagerRole),
		}
	}

	// 2. Partial series availability
	if hasToken("partially_available", "partial", "partially_fulfilled") {
		if catalogChecked {
			if profileAccessible && catalogMatch != nil {
				return RequestProgressInfo{
					Stage:       RequestStagePartiallyAvailable,
					StageLabel:  "Some episodes ready",
					StageDetail: "Some requested episodes are ready to watch while the rest are still being fetched.",
					StepIndex:   2,
					TotalSteps:  3,
					Playable:    true,
					PlayableURL: buildPlayableURL(catalogMatch),
					ContentID:   strings.TrimSpace(catalogMatch.ContentID),
				}
			}
			if !profileAccessible {
				return RequestProgressInfo{
					Stage:       RequestStageStatusUnavailable,
					StageLabel:  "Not available on this profile",
					StageDetail: "Episodes exist on the server, but this title isn't playable under your current profile's viewing settings.",
					StepIndex:   -1,
					TotalSteps:  3,
				}
			}
			return RequestProgressInfo{
				Stage:       RequestStageStatusUnavailable,
				StageLabel:  "Status unavailable",
				StageDetail: "Some episodes were reported ready, but they aren't currently playable in your libraries.",
				StepIndex:   -1,
				TotalSteps:  3,
			}
		}
		return RequestProgressInfo{
			Stage:       RequestStagePartiallyAvailable,
			StageLabel:  "Some episodes ready",
			StageDetail: "Some requested episodes are available; remaining episodes are still on the way.",
			StepIndex:   2,
			TotalSteps:  3,
		}
	}

	// 3. Full availability — ONLY playable when verified accessible on the acting profile!
	if hasToken("available", "fulfilled", "completed", "ready", "imported") {
		if catalogChecked {
			if profileAccessible && catalogMatch != nil {
				return RequestProgressInfo{
					Stage:       RequestStageReady,
					StageLabel:  "Ready to watch",
					StageDetail: "Available now in your library.",
					StepIndex:   2,
					TotalSteps:  3,
					Playable:    true,
					PlayableURL: buildPlayableURL(catalogMatch),
					ContentID:   strings.TrimSpace(catalogMatch.ContentID),
				}
			}
			if !profileAccessible {
				return RequestProgressInfo{
					Stage:       RequestStageStatusUnavailable,
					StageLabel:  "Not available on this profile",
					StageDetail: fmt.Sprintf("This title isn't playable on your current profile under %s rating or library settings.", t.GroupSingular),
					StepIndex:   -1,
					TotalSteps:  3,
				}
			}
			return RequestProgressInfo{
				Stage:       RequestStageStatusUnavailable,
				StageLabel:  "Status unavailable",
				StageDetail: "This title isn't currently playable in your accessible libraries.",
				StepIndex:   -1,
				TotalSteps:  3,
			}
		}
		return RequestProgressInfo{
			Stage:       RequestStageReady,
			StageLabel:  "Ready to watch",
			StageDetail: "Marked available on the server.",
			StepIndex:   2,
			TotalSteps:  3,
		}
	}

	// 4. Approved / Processing / Downloading — NEVER equates to Ready!
	if hasToken("approved", "processing", "downloading", "queued", "importing", "grabbed", "searching", "accepted") {
		return RequestProgressInfo{
			Stage:       RequestStageGettingTitle,
			StageLabel:  "Getting the title",
			StageDetail: "Approved and being fetched by the server. We'll let you know when it's ready to watch.",
			StepIndex:   1,
			TotalSteps:  3,
		}
	}

	// 5. Two-stage pre-approval waiting for server owner
	isTwoStage := strings.EqualFold(strings.TrimSpace(moderationMode), store.RequestModerationModeTwoStage)
	if hasToken("preapproved") || (isTwoStage && receipt != nil && receipt.Decision == store.ReceiptDecisionPreapproved && hasToken("pending", "waiting", "requested", "new", "")) {
		return RequestProgressInfo{
			Stage:       RequestStageWaitingServerApproval,
			StageLabel:  "Waiting for server approval",
			StageDetail: fmt.Sprintf("Approved by your %s and waiting for the server admin.", t.GroupSingular),
			StepIndex:   0,
			TotalSteps:  3,
		}
	}

	// 6. Pending Bin approval
	if hasToken("pending", "waiting", "requested", "new") {
		return RequestProgressInfo{
			Stage:       RequestStageWaitingFamilyApproval,
			StageLabel:  fmt.Sprintf("Waiting for %s approval", t.GroupSingular),
			StageDetail: fmt.Sprintf("Waiting for a %s to review this request.", t.ManagerRole),
			StepIndex:   0,
			TotalSteps:  3,
		}
	}

	// 7. Missing or unsupported upstream telemetry — honest fallback!
	return RequestProgressInfo{
		Stage:       RequestStageStatusUnavailable,
		StageLabel:  "Status unavailable",
		StageDetail: "Progress details aren't available from the server right now.",
		StepIndex:   -1,
		TotalSteps:  3,
	}
}

func requestMatchesCatalogItem(req siloclient.MediaRequest, it siloclient.CatalogItem) bool {
	reqTitle := strings.ToLower(strings.TrimSpace(req.Title))
	if reqTitle == "" {
		return false
	}
	itemTitle := strings.ToLower(strings.TrimSpace(it.Title))
	seriesTitle := strings.ToLower(strings.TrimSpace(it.SeriesTitle))
	reqMT := NormalizeRequestMediaType(req.MediaType)
	itemMT := NormalizeRequestMediaType(it.Type)

	// Media type must agree (movie vs series/episode) when both are specified.
	if reqMT == "movie" && itemMT == "series" {
		return false
	}
	if reqMT == "series" && itemMT == "movie" {
		return false
	}

	titleMatch := itemTitle == reqTitle || (reqMT == "series" && seriesTitle != "" && seriesTitle == reqTitle)
	if !titleMatch {
		return false
	}
	if req.Year != nil && *req.Year > 0 && it.Year > 0 {
		diff := *req.Year - it.Year
		if diff < -1 || diff > 1 {
			return false
		}
	}
	return true
}

type catalogCheckResult struct {
	item       *siloclient.CatalogItem
	checked    bool
	accessible bool
}

type requestReadinessChecker struct {
	cl             *siloclient.Client
	profileCache   map[int][]siloclient.UserProfile
	catalogCache   map[string][]siloclient.CatalogItem
	catalogErrs    map[string]bool
	allowedCache   map[string]map[string]bool
	lookupCount    int
	maxLookupCount int
}

func newRequestReadinessChecker(cl *siloclient.Client, maxLookups int) *requestReadinessChecker {
	return &requestReadinessChecker{
		cl:             cl,
		profileCache:   make(map[int][]siloclient.UserProfile),
		catalogCache:   make(map[string][]siloclient.CatalogItem),
		catalogErrs:    make(map[string]bool),
		allowedCache:   make(map[string]map[string]bool),
		maxLookupCount: maxLookups,
	}
}

func (c *requestReadinessChecker) resolveProfile(ctx context.Context, userID int, profileID string) (siloclient.UserProfile, bool) {
	profs, ok := c.profileCache[userID]
	if !ok {
		fetched, err := c.cl.ListUserProfiles(ctx, userID)
		if err != nil {
			c.profileCache[userID] = nil
			return siloclient.UserProfile{}, false
		}
		profs = fetched
		c.profileCache[userID] = profs
	}
	if len(profs) == 0 {
		return siloclient.UserProfile{}, false
	}
	pid := strings.TrimSpace(profileID)
	if pid != "" {
		for _, p := range profs {
			if p.ID == pid {
				return p, true
			}
		}
		return siloclient.UserProfile{}, false
	}
	return primaryProfile(profs), true
}

func (c *requestReadinessChecker) checkPlayable(
	ctx context.Context,
	userID int,
	prof siloclient.UserProfile,
	req siloclient.MediaRequest,
) catalogCheckResult {
	if c.cl == nil || userID <= 0 || strings.TrimSpace(prof.ID) == "" {
		return catalogCheckResult{checked: false, accessible: false}
	}
	q := strings.TrimSpace(req.Title)
	if q == "" {
		return catalogCheckResult{checked: true, accessible: false}
	}
	cacheKey := fmt.Sprintf("%d:%s:%s", userID, prof.ID, strings.ToLower(q))
	items, cached := c.catalogCache[cacheKey]
	if !cached {
		if c.catalogErrs[cacheKey] {
			return catalogCheckResult{checked: false, accessible: false}
		}
		if c.maxLookupCount > 0 && c.lookupCount >= c.maxLookupCount {
			return catalogCheckResult{checked: false, accessible: false}
		}
		c.lookupCount++
		fetched, err := c.cl.SearchProfileCatalog(ctx, userID, prof.ID, q, 20)
		if err != nil {
			c.catalogErrs[cacheKey] = true
			return catalogCheckResult{checked: false, accessible: false}
		}
		items = fetched
		c.catalogCache[cacheKey] = items
	}

	var matched *siloclient.CatalogItem
	for i := range items {
		if requestMatchesCatalogItem(req, items[i]) {
			cp := items[i]
			matched = &cp
			break
		}
	}
	if matched == nil {
		// Not visible in this profile's catalog — check if profile is restricted to distinguish
		// blocked rating/library vs missing catalog item.
		if prof.IsChild || prof.MaxContentRating != nil || prof.MaxAdvisoryAge != nil {
			return catalogCheckResult{checked: true, accessible: false}
		}
		return catalogCheckResult{checked: true, accessible: true, item: nil}
	}

	// Defensive maturity check: even if upstream returned an item, verify the
	// acting profile's rating ceiling (or explicit allowed-titles override).
	if !profileCanAccessRating(prof, matched.ContentRating) {
		allowKey := fmt.Sprintf("%d:%s", userID, prof.ID)
		allowedSet, ok := c.allowedCache[allowKey]
		if !ok {
			if set, supported, err := c.cl.ListProfileAllowedTitles(ctx, userID, prof.ID); err == nil && supported {
				allowedSet = set
			}
			c.allowedCache[allowKey] = allowedSet
		}
		if allowedSet == nil || !allowedSet[strings.TrimSpace(matched.ContentID)] {
			return catalogCheckResult{checked: true, accessible: false, item: nil}
		}
	}

	return catalogCheckResult{checked: true, accessible: true, item: matched}
}

func subscriptionMatchesRequest(sub store.RequestSubscription, req siloclient.MediaRequest) bool {
	if sub.RequestID != "" && sub.RequestID == req.ID {
		return true
	}
	reqKey := BuildCanonicalMediaKey(req.MediaType, req.TMDBID, req.ID)
	if sub.CanonicalMediaKey == "" || reqKey == "" || sub.CanonicalMediaKey != reqKey {
		return false
	}
	reqScope := FormatSeasonScope(req.Seasons, req.MediaType)
	subScope := strings.TrimSpace(sub.SeasonScope)
	if subScope == "" || reqScope == "" || subScope == "all" || reqScope == "all" {
		return true
	}
	return strings.EqualFold(subScope, reqScope)
}

func countFollowersForRequest(subs []store.RequestSubscription, req siloclient.MediaRequest) int {
	seen := make(map[string]bool)
	for _, sub := range subs {
		if subscriptionMatchesRequest(sub, req) {
			seen[fmt.Sprintf("%d:%s", sub.UserID, sub.ProfileID)] = true
		}
	}
	return len(seen)
}

func findViewerSubscriptionForRequest(
	subs []store.RequestSubscription,
	req siloclient.MediaRequest,
	userID int,
	isPrimaryProfile bool,
	scopedProfileID string,
) (store.RequestSubscription, bool) {
	for _, sub := range subs {
		if sub.UserID != userID {
			continue
		}
		if !isPrimaryProfile {
			if scopedProfileID == "" || strings.TrimSpace(sub.ProfileID) != scopedProfileID {
				continue
			}
		}
		if subscriptionMatchesRequest(sub, req) {
			return sub, true
		}
	}
	return store.RequestSubscription{}, false
}

func requestIsChildSafeForDiscovery(ctx context.Context, s *Service, cl *siloclient.Client, prof siloclient.UserProfile, req siloclient.MediaRequest) (bool, string) {
	isRestricted := prof.IsChild || (prof.MaxContentRating != nil && strings.TrimSpace(*prof.MaxContentRating) != "") || (prof.MaxAdvisoryAge != nil && *prof.MaxAdvisoryAge > 0)
	if !isRestricted {
		return true, ""
	}
	if req.TMDBID > 0 && s != nil && cl != nil {
		if detail, dErr := s.getCachedRequestMediaDetail(ctx, cl, req.MediaType, req.TMDBID); dErr == nil && detail != nil {
			rating := normalizeContentRating(detail.ContentRating)
			if rating != "" {
				return profileCanAccessRating(prof, rating), rating
			}
		}
	}
	// If restricted child profile and rating is unknown for someone else's household request,
	// avoid leaking potentially adult requests from other household members.
	if prof.IsChild {
		return false, ""
	}
	return true, ""
}

// GetMyBinRequests returns the authenticated member's own media requests and
// anonymized active household requests in their Bin, with truthful progress
// timelines, verified playable URLs, and follow state.
func (s *Service) GetMyBinRequests(ctx context.Context, viewer Viewer) (MyBinRequestsView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MyBinRequestsView{}, err
	}
	bin, scope, me, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MyBinRequestsView{}, err
	}

	actingProf, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)
	modMode := bin.EffectiveRequestModerationMode()

	var reqs []siloclient.MediaRequest
	if s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		reqs, err = s.cachedListRequests(ctx, cl)
		if err != nil {
			return MyBinRequestsView{}, err
		}
	}

	receiptByReqID := make(map[string]store.DecisionReceipt, len(bin.ApprovalReceipts))
	for _, r := range bin.ApprovalReceipts {
		if r.ItemKind == store.ReceiptItemKindMediaRequest && r.ItemID != "" {
			receiptByReqID[r.ItemID] = r
		}
	}

	checker := newRequestReadinessChecker(cl, maxReadyCatalogLookupsPerTick)
	myReqs := make([]MyBinRequestItem, 0)
	householdActive := make([]MyBinRequestItem, 0)
	matchedSubIDs := make(map[string]bool)

	for _, r := range reqs {
		// Strict cross-Bin isolation: ONLY requests belonging to members of THIS Bin.
		if !scope.memberIDSet[r.NumericUserID()] {
			continue
		}

		isOwn := r.NumericUserID() == viewer.UserID
		if isOwn && !isPrimaryProfile {
			reqProf := strings.TrimSpace(r.RequestedByProfileID)
			if reqProf != "" && reqProf != scopedProfileID {
				// Another profile on the same shared account -> treat as household request, not own!
				isOwn = false
			}
		}

		sub, isFollowing := findViewerSubscriptionForRequest(bin.RequestSubscriptions, r, viewer.UserID, isPrimaryProfile, scopedProfileID)
		if isFollowing {
			matchedSubIDs[sub.ID] = true
		}

		var rcptPtr *store.DecisionReceipt
		if rcpt, ok := receiptByReqID[r.ID]; ok {
			cp := rcpt
			rcptPtr = &cp
		}

		// Only check profile catalog for availability/ready/partial requests (bounded & fast).
		stTok, statusTok, outTok := requestNormalizedStatusTokens(r)
		needsCatalog := requestIsAvailableToken(stTok) || requestIsAvailableToken(statusTok) || requestIsAvailableToken(outTok) ||
			requestIsPartialToken(stTok) || requestIsPartialToken(statusTok) || requestIsPartialToken(outTok)

		var catRes catalogCheckResult
		if needsCatalog {
			catRes = checker.checkPlayable(ctx, viewer.UserID, actingProf, r)
		}

		progress := MapRequestProgressStage(r, modMode, rcptPtr, catRes.item, catRes.checked, catRes.accessible, s.currentTerms())
		followers := countFollowersForRequest(bin.RequestSubscriptions, r)
		canonKey := BuildCanonicalMediaKey(r.MediaType, r.TMDBID, r.ID)
		seasonScope := FormatSeasonScope(r.Seasons, r.MediaType)

		item := MyBinRequestItem{
			RequestID:         r.ID,
			CanonicalMediaKey: canonKey,
			Title:             strings.TrimSpace(r.Title),
			MediaType:         NormalizeRequestMediaType(r.MediaType),
			TMDBID:            r.TMDBID,
			Year:              r.Year,
			SeasonScope:       seasonScope,
			CreatedAt:         strings.TrimSpace(r.CreatedAt),
			IsOwnRequest:      isOwn,
			IsHouseholdShared: !isOwn,
			IsFollowing:       isFollowing,
			SubscriptionID:    sub.ID,
			FollowerCount:     followers,
			Progress:          progress,
		}
		if progress.Playable && progress.PlayableURL != "" {
			item.PlayableURL = progress.PlayableURL
		}

		if isOwn || isFollowing {
			myReqs = append(myReqs, item)
			continue
		}

		// Other household members' requests: only show active/ready ones for following,
		// strictly anonymized and filtered for child-safe metadata!
		if progress.Stage == RequestStageDeclined || progress.Stage == RequestStageFailed || progress.Stage == RequestStageCancelled {
			continue
		}
		safe, rating := requestIsChildSafeForDiscovery(ctx, s, cl, actingProf, r)
		if !safe {
			continue
		}
		item.ContentRating = rating
		householdActive = append(householdActive, item)
	}

	// Include any viewer subscriptions whose upstream request is no longer in Silo's list
	// so the user can see truthful "Status unavailable" and unfollow cleanly.
	viewerSubs := make([]store.RequestSubscription, 0)
	for _, sub := range bin.RequestSubscriptions {
		if sub.UserID != viewer.UserID {
			continue
		}
		if !isPrimaryProfile && (scopedProfileID == "" || strings.TrimSpace(sub.ProfileID) != scopedProfileID) {
			continue
		}
		viewerSubs = append(viewerSubs, sub)
		if matchedSubIDs[sub.ID] {
			continue
		}
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = "Followed title"
		}
		myReqs = append(myReqs, MyBinRequestItem{
			RequestID:         sub.RequestID,
			CanonicalMediaKey: sub.CanonicalMediaKey,
			Title:             title,
			MediaType:         NormalizeRequestMediaType(sub.MediaType),
			SeasonScope:       sub.SeasonScope,
			CreatedAt:         sub.CreatedAt.UTC().Format(time.RFC3339),
			IsOwnRequest:      false,
			IsHouseholdShared: true,
			IsFollowing:       true,
			SubscriptionID:    sub.ID,
			FollowerCount:     1,
			Progress: RequestProgressInfo{
				Stage:       RequestStageStatusUnavailable,
				StageLabel:  "Status unavailable",
				StageDetail: "This request is no longer listed on the server.",
				StepIndex:   -1,
				TotalSteps:  3,
			},
		})
	}

	sort.Slice(myReqs, func(i, j int) bool {
		if myReqs[i].CreatedAt != myReqs[j].CreatedAt {
			return myReqs[i].CreatedAt > myReqs[j].CreatedAt
		}
		return myReqs[i].Title < myReqs[j].Title
	})
	sort.Slice(householdActive, func(i, j int) bool {
		if householdActive[i].CreatedAt != householdActive[j].CreatedAt {
			return householdActive[i].CreatedAt > householdActive[j].CreatedAt
		}
		return householdActive[i].Title < householdActive[j].Title
	})

	profName := strings.TrimSpace(actingProf.Name)
	if profName == "" {
		profName = me.Username
	}

	return MyBinRequestsView{
		BinID:            bin.ID,
		ModerationMode:   modMode,
		ProfileID:        strings.TrimSpace(actingProf.ID),
		ProfileName:      profName,
		IsPrimaryProfile: isPrimaryProfile,
		IsChildProfile:   actingProf.IsChild,
		MyRequests:       myReqs,
		HouseholdActive:  householdActive,
		Subscriptions:    viewerSubs,
	}, nil
}

// FollowMyBinRequest idempotently creates (or returns an existing) durable
// media-request follow subscription strictly scoped to the authenticated viewer
// and their acting profile.
func (s *Service) FollowMyBinRequest(ctx context.Context, viewer Viewer, in FollowRequestInput) (store.RequestSubscription, error) {
	st, cl, err := s.deps()
	if err != nil {
		return store.RequestSubscription{}, err
	}
	bin, scope, me, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return store.RequestSubscription{}, err
	}
	actingProf, isPrimaryProfile, scopedProfileID := resolveMemberHubActingProfile(ctx, cl, viewer)

	reqID := strings.TrimSpace(in.RequestID)
	canonKey := strings.TrimSpace(in.CanonicalMediaKey)
	title := strings.TrimSpace(in.Title)
	mediaType := strings.TrimSpace(in.MediaType)
	seasonScope := strings.TrimSpace(in.SeasonScope)

	if reqID == "" && canonKey == "" {
		return store.RequestSubscription{}, errBadRequest("request_id or canonical_media_key is required.")
	}

	var matchedReq *siloclient.MediaRequest
	if reqID != "" {
		reqs, rErr := s.cachedListRequests(ctx, cl)
		if rErr != nil {
			return store.RequestSubscription{}, rErr
		}
		for i := range reqs {
			if reqs[i].ID == reqID {
				// Cross-Bin isolation: reject following requests from other Bins!
				if !scope.memberIDSet[reqs[i].NumericUserID()] {
					return store.RequestSubscription{}, errNotFound("Media request not found in your Bin.")
				}
				cp := reqs[i]
				matchedReq = &cp
				break
			}
		}
		if matchedReq == nil {
			return store.RequestSubscription{}, errNotFound("Media request not found in your Bin.")
		}
		// Child profile guard for other household members' adult requests
		isOwn := matchedReq.NumericUserID() == viewer.UserID &&
			(isPrimaryProfile || strings.TrimSpace(matchedReq.RequestedByProfileID) == "" || strings.TrimSpace(matchedReq.RequestedByProfileID) == scopedProfileID)
		if !isOwn {
			if safe, _ := requestIsChildSafeForDiscovery(ctx, s, cl, actingProf, *matchedReq); !safe {
				return store.RequestSubscription{}, errForbidden("This request is not available for your current profile.")
			}
		}
		canonKey = BuildCanonicalMediaKey(matchedReq.MediaType, matchedReq.TMDBID, matchedReq.ID)
		if title == "" {
			title = strings.TrimSpace(matchedReq.Title)
		}
		if mediaType == "" {
			mediaType = NormalizeRequestMediaType(matchedReq.MediaType)
		}
		if seasonScope == "" {
			seasonScope = FormatSeasonScope(matchedReq.Seasons, matchedReq.MediaType)
		}
	} else {
		mediaType = NormalizeRequestMediaType(mediaType)
	}

	if len(title) > 200 {
		title = title[:200]
	}

	profID := strings.TrimSpace(actingProf.ID)
	if !isPrimaryProfile && scopedProfileID != "" {
		profID = scopedProfileID
	}
	profName := strings.TrimSpace(actingProf.Name)
	if profName == "" {
		profName = me.Username
	}

	unlock := s.lockBin(bin.ID)
	defer unlock()

	now := s.now().UTC()
	var result store.RequestSubscription
	_, err = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		// Idempotency check under Bin lock
		for _, existing := range p.RequestSubscriptions {
			if existing.UserID != viewer.UserID {
				continue
			}
			if strings.TrimSpace(existing.ProfileID) != profID {
				continue
			}
			sameReq := reqID != "" && existing.RequestID == reqID
			sameCanon := canonKey != "" && existing.CanonicalMediaKey == canonKey &&
				(seasonScope == "" || existing.SeasonScope == "" || strings.EqualFold(existing.SeasonScope, seasonScope))
			if sameReq || sameCanon {
				result = existing
				return store.ErrNoChange
			}
		}

		sub := store.RequestSubscription{
			ID:                store.NewRequestSubscriptionID(),
			RequestID:         reqID,
			CanonicalMediaKey: canonKey,
			MediaType:         NormalizeRequestMediaType(mediaType),
			Title:             title,
			SeasonScope:       seasonScope,
			UserID:            viewer.UserID,
			ProfileID:         profID,
			ProfileName:       profName,
			CreatedAt:         now,
		}
		next := make([]store.RequestSubscription, 0, len(p.RequestSubscriptions)+1)
		next = append(next, sub)
		next = append(next, p.RequestSubscriptions...)
		p.RequestSubscriptions = next
		result = sub
		return nil
	})
	if err != nil && err != store.ErrNoChange {
		return store.RequestSubscription{}, err
	}
	return result, nil
}

// UnfollowMyBinRequest removes a media-request follow subscription strictly if
// it belongs to the authenticated viewer and acting profile.
func (s *Service) UnfollowMyBinRequest(ctx context.Context, viewer Viewer, subID string) error {
	st, cl, err := s.deps()
	if err != nil {
		return err
	}
	subID = strings.TrimSpace(subID)
	if subID == "" {
		return errBadRequest("Subscription ID is required.")
	}
	bin, _, _, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return err
	}
	_, isPrimaryProfile, scopedProfileID := resolveMemberHubActingProfile(ctx, cl, viewer)

	unlock := s.lockBin(bin.ID)
	defer unlock()

	_, err = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		foundIdx := -1
		for i, sub := range p.RequestSubscriptions {
			if sub.ID == subID {
				if sub.UserID != viewer.UserID {
					return errForbidden("You can only manage your own followed requests.")
				}
				if !isPrimaryProfile && strings.TrimSpace(sub.ProfileID) != "" && strings.TrimSpace(sub.ProfileID) != scopedProfileID {
					return errForbidden("You can only manage followed requests for your current profile.")
				}
				foundIdx = i
				break
			}
		}
		if foundIdx < 0 {
			return store.ErrNoChange
		}
		p.RequestSubscriptions = slices.Delete(p.RequestSubscriptions, foundIdx, foundIdx+1)
		return nil
	})
	if err == store.ErrNoChange {
		return nil
	}
	return err
}

// reconcileRequestReadinessWithSnapshot checks pending RequestSubscriptions
// across all Bins using the shared snapshot's request list and bounded batched
// profile catalog lookups, emitting AT MOST ONE deduplicated HH-04 notification
// (DedupeKey: "req-ready:" + sub.ID) per subscription once the title is verified
// playable on the subscriber's target profile.
func (s *Service) reconcileRequestReadinessWithSnapshot(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
) int {
	if st == nil || cl == nil {
		return 0
	}
	bins := st.ListBins()
	hasAnyPending := false
	for _, b := range bins {
		for _, sub := range b.RequestSubscriptions {
			if sub.NotifiedReadyAt == nil {
				hasAnyPending = true
				break
			}
		}
		if hasAnyPending {
			break
		}
	}
	if !hasAnyPending {
		return 0
	}
	if !s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate) {
		return 0
	}

	var reqs []siloclient.MediaRequest
	if snap != nil && snap.requestsOK {
		reqs = snap.requests
	} else {
		fetched, err := cl.ListRequests(ctx)
		if err != nil {
			return 0
		}
		reqs = fetched
	}
	if len(reqs) == 0 {
		return 0
	}

	checker := newRequestReadinessChecker(cl, maxReadyCatalogLookupsPerTick)
	now := s.now().UTC()
	totalSent := 0

	for _, b := range bins {
		if ctx.Err() != nil {
			break
		}
		var scope *binScope
		var scopeErr error
		if snap != nil {
			scope, scopeErr = buildBinScopeFromSnapshot(b, snap.groups, snap.users)
		} else {
			scope, scopeErr = loadBinScope(ctx, cl, b)
		}
		if scopeErr != nil || scope == nil {
			continue
		}

		// Index Bin-scoped requests only (strict cross-Bin isolation!)
		binReqs := make([]siloclient.MediaRequest, 0)
		for _, r := range reqs {
			if scope.memberIDSet[r.NumericUserID()] {
				binReqs = append(binReqs, r)
			}
		}
		if len(binReqs) == 0 {
			continue
		}

		receiptByReqID := make(map[string]store.DecisionReceipt, len(b.ApprovalReceipts))
		for _, r := range b.ApprovalReceipts {
			if r.ItemKind == store.ReceiptItemKindMediaRequest && r.ItemID != "" {
				receiptByReqID[r.ItemID] = r
			}
		}

		type readyUpdate struct {
			subID     string
			stage     string
			notif     *store.InAppNotification
			wantNotif bool
		}
		updates := make([]readyUpdate, 0)

		for _, sub := range b.RequestSubscriptions {
			if sub.NotifiedReadyAt != nil {
				continue
			}
			// Subscriber must still be a member of this Bin!
			if !scope.memberIDSet[sub.UserID] {
				continue
			}

			var matched *siloclient.MediaRequest
			for i := range binReqs {
				if subscriptionMatchesRequest(sub, binReqs[i]) {
					cp := binReqs[i]
					matched = &cp
					break
				}
			}
			if matched == nil {
				continue
			}

			var rcptPtr *store.DecisionReceipt
			if rcpt, ok := receiptByReqID[matched.ID]; ok {
				cp := rcpt
				rcptPtr = &cp
			}

			stTok, statusTok, outTok := requestNormalizedStatusTokens(*matched)
			isAvail := requestIsAvailableToken(stTok) || requestIsAvailableToken(statusTok) || requestIsAvailableToken(outTok)
			isPartial := requestIsPartialToken(stTok) || requestIsPartialToken(statusTok) || requestIsPartialToken(outTok)

			if !isAvail && !isPartial {
				prog := MapRequestProgressStage(*matched, b.EffectiveRequestModerationMode(), rcptPtr, nil, false, false, s.currentTerms())
				if prog.Stage != sub.LastKnownStage {
					updates = append(updates, readyUpdate{subID: sub.ID, stage: prog.Stage})
				}
				continue
			}

			prof, profOK := checker.resolveProfile(ctx, sub.UserID, sub.ProfileID)
			if !profOK {
				continue
			}
			catRes := checker.checkPlayable(ctx, sub.UserID, prof, *matched)
			if !catRes.checked {
				continue
			}
			prog := MapRequestProgressStage(*matched, b.EffectiveRequestModerationMode(), rcptPtr, catRes.item, true, catRes.accessible, s.currentTerms())
			if !prog.Playable {
				if prog.Stage != sub.LastKnownStage {
					updates = append(updates, readyUpdate{subID: sub.ID, stage: prog.Stage})
				}
				continue
			}

			title := strings.TrimSpace(matched.Title)
			if title == "" {
				title = strings.TrimSpace(sub.Title)
			}
			if title == "" {
				title = "Your requested title"
			}
			notifTitle := "Ready to watch"
			notifBody := fmt.Sprintf("%q is now ready to watch in your library.", title)
			lockPreview := "A requested title is ready to watch"
			if prog.Stage == RequestStagePartiallyAvailable {
				notifTitle = "Some episodes ready"
				notifBody = fmt.Sprintf("New episodes of %q are now ready to watch.", title)
				lockPreview = "New episodes of a requested show are ready"
			}

			pref := st.GetUserNotificationPrefs(sub.UserID)
			var notif *store.InAppNotification
			if pref.RequestOutcomes {
				n := store.InAppNotification{
					BinID:              b.ID,
					DedupeKey:          "req-ready:" + sub.ID,
					RecipientUserID:    sub.UserID,
					RecipientProfileID: sub.ProfileID,
					Category:           store.NotificationCategoryRequestOutcome,
					Title:              notifTitle,
					Body:               notifBody,
					LockScreenPreview:  lockPreview,
					DeepLink:           "#/my-bin?tab=requests",
					ItemKind:           store.ReceiptItemKindMediaRequest,
					ItemID:             matched.ID,
					CreatedAt:          now,
				}
				notif = &n
			}
			updates = append(updates, readyUpdate{
				subID:     sub.ID,
				stage:     prog.Stage,
				notif:     notif,
				wantNotif: true,
			})
		}

		if len(updates) == 0 {
			continue
		}

		unlock := s.lockBin(b.ID)
		_, uErr := st.UpdateBin(b.ID, func(p *store.Bin) error {
			changed := false
			updByID := make(map[string]readyUpdate, len(updates))
			for _, u := range updates {
				updByID[u.subID] = u
			}
			for i := range p.RequestSubscriptions {
				u, ok := updByID[p.RequestSubscriptions[i].ID]
				if !ok {
					continue
				}
				if u.stage != "" && p.RequestSubscriptions[i].LastKnownStage != u.stage {
					p.RequestSubscriptions[i].LastKnownStage = u.stage
					changed = true
				}
				if u.wantNotif && p.RequestSubscriptions[i].NotifiedReadyAt == nil {
					ts := now
					p.RequestSubscriptions[i].NotifiedReadyAt = &ts
					changed = true
					if u.notif != nil {
						if store.EnqueueInAppNotification(p, *u.notif) {
							totalSent++
						}
					}
				}
			}
			if !changed {
				return store.ErrNoChange
			}
			return nil
		})
		unlock()
		if uErr != nil && uErr != store.ErrNoChange {
			s.recordMaintenancePersistenceError("commit request readiness notifications", uErr)
		}
	}

	return totalSent
}

// ReconcileRequestReadiness runs a bounded readiness check across Bins (exposed
// for explicit trigger and testing).
func (s *Service) ReconcileRequestReadiness(ctx context.Context) int {
	st, cl, err := s.deps()
	if err != nil {
		return 0
	}
	snap, _ := s.fetchSiloSnapshot(ctx, cl, false, true)
	return s.reconcileRequestReadinessWithSnapshot(ctx, st, cl, snap)
}

func formatBinRequestProgressForManager(bin store.Bin, req siloclient.MediaRequest, receipt *store.DecisionReceipt, terms ...store.TerminologyTerms) (RequestProgressInfo, int) {
	prog := MapRequestProgressStage(req, bin.EffectiveRequestModerationMode(), receipt, nil, false, false, terms...)
	followers := countFollowersForRequest(bin.RequestSubscriptions, req)
	return prog, followers
}
