package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const (
	maxWebhookDestinationsPerBin = 10
	defaultWebhookQueueCapacity  = 256
	defaultWebhookWorkerCount    = 4
	defaultWebhookSendTimeout    = 6 * time.Second

	WebhookTypeDiscord = "discord"
	WebhookTypeGeneric = "generic"

	// Canonical 18-event keys (17 real-time + weekly_digest schedule).
	WebhookEventNewRequest          = "new_request"
	WebhookEventRequestAutoMod      = "request_auto_moderated"
	WebhookEventMemberAsk           = "member_ask"
	WebhookEventTimeStop            = "time_stop"
	WebhookEventTimeWarning         = "time_warning"
	WebhookEventTimeAdjusted        = "time_adjusted"
	WebhookEventTimeBank            = "time_bank"
	WebhookEventStreamStopped       = "stream_stopped"
	WebhookEventPoolSaturated       = "pool_saturated"
	WebhookEventSharingAlert        = "sharing_alert"
	WebhookEventTranscodeCoach      = "transcode_coach"
	WebhookEventMemberJoined        = "member_joined"
	WebhookEventMemberLifecycle     = "member_lifecycle"
	WebhookEventTimedPass           = "timed_pass"
	WebhookEventNewDeviceLogin      = "device_new_login"
	WebhookEventHomeSchedule        = "home_schedule"
	WebhookEventCollectionSync      = "collection_sync"
	WebhookEventWeeklyDigest        = "weekly_digest"
)

var (
	errWebhookBlocked      = errors.New("webhook target blocked")
	webhookPrefixCGNAT     = netip.MustParsePrefix("100.64.0.0/10")
	webhookPrefixThisNet   = netip.MustParsePrefix("0.0.0.0/8")
	webhookPrefixBroadcast = netip.MustParsePrefix("255.255.255.255/32")
	webhookPrefixNAT64     = netip.MustParsePrefix("64:ff9b::/96")
)

// --- Per-Bin Multi-Destination Webhooks & Weekly "Bin Wrapped" Digest ---

type WebhookEventDescriptor struct {
	ID               string `json:"id"`
	Group            string `json:"group"` // "requests" | "time_controls" | "pool_insights" | "members_passes" | "home_collections"
	GroupLabel       string `json:"group_label"`
	Label            string `json:"label"`
	Description      string `json:"description"`
	RequiresInsights bool   `json:"requires_insights,omitempty"`
}

var webhookEventCatalogList = []WebhookEventDescriptor{
	// Requests & Moderation
	{
		ID:          WebhookEventNewRequest,
		Group:       "requests",
		GroupLabel:  "Requests & Moderation",
		Label:       "New Media Request",
		Description: "Alert when a Bin member submits a new pending media request.",
	},
	{
		ID:          WebhookEventRequestAutoMod,
		Group:       "requests",
		GroupLabel:  "Requests & Moderation",
		Label:       "Request Auto-Moderated",
		Description: "Alert when an auto-moderation rule approves or declines a media request.",
	},
	// Time Controls & Playback
	{
		ID:          WebhookEventTimeStop,
		Group:       "time_controls",
		GroupLabel:  "Time Controls & Playback",
		Label:       "Time Controls Stopped Playback",
		Description: "Alert when Time Controls stops a stream due to quota, viewing schedule, or freeze.",
	},
	{
		ID:          WebhookEventTimeWarning,
		Group:       "time_controls",
		GroupLabel:  "Time Controls & Playback",
		Label:       "Time Controls Countdown Warning Sent",
		Description: "Alert when Time Controls sends a countdown warning or finish-episode grace message.",
	},
	{
		ID:          WebhookEventTimeAdjusted,
		Group:       "time_controls",
		GroupLabel:  "Time Controls & Playback",
		Label:       "Watch Time Adjusted or Freeze Changed",
		Description: "Alert when a manager adds or removes watch time, resets a bonus, or toggles a freeze.",
	},
	{
		ID:          WebhookEventStreamStopped,
		Group:       "time_controls",
		GroupLabel:  "Time Controls & Playback",
		Label:       "Stream Stopped or Member Signed Out",
		Description: "Alert when a manager manually stops a live stream or signs a member out of all devices.",
	},
	// Pool Health & Insights
	{
		ID:          WebhookEventPoolSaturated,
		Group:       "pool_insights",
		GroupLabel:  "Pool Health & Insights",
		Label:       "Stream or Transcode Pool Saturated (100%)",
		Description: "Alert when the Bin hits 100% of its concurrent stream or transcode ceiling.",
	},
	{
		ID:               WebhookEventSharingAlert,
		Group:            "pool_insights",
		GroupLabel:       "Pool Health & Insights",
		Label:            "Account Sharing or Device Sprawl Detected",
		Description:      "Alert when simultaneous multi-IP streaming or IP/device sprawl is detected.",
		RequiresInsights: true,
	},
	{
		ID:               WebhookEventTranscodeCoach,
		Group:            "pool_insights",
		GroupLabel:       "Pool Health & Insights",
		Label:            "Repeat Heavy Transcoder Flagged",
		Description:      "Alert when a member repeatedly triggers heavy transcoding and needs Direct Play tips.",
		RequiresInsights: true,
	},
	// Members, Invites & Passes
	{
		ID:          WebhookEventMemberJoined,
		Group:       "members_passes",
		GroupLabel:  "Members, Invites & Passes",
		Label:       "Member Added, Invited, or QR Guest Pass Issued",
		Description: "Alert when a new Bin member is added, invited, or issued an instant QR guest pass.",
	},
	{
		ID:          WebhookEventMemberLifecycle,
		Group:       "members_passes",
		GroupLabel:  "Members, Invites & Passes",
		Label:       "Guest Expired or Dormant Member Auto-Disabled",
		Description: "Alert when a temporary guest expires or an inactive member is auto-disabled.",
	},
	{
		ID:          WebhookEventTimedPass,
		Group:       "members_passes",
		GroupLabel:  "Members, Invites & Passes",
		Label:       "Timed Pass Granted, Revoked, or Auto-Expired",
		Description: "Alert when a title unlock or temporary policy boost pass is granted, revoked, or expires.",
	},
	{
		ID:          WebhookEventMemberAsk,
		Group:       "requests",
		GroupLabel:  "Requests & Moderation",
		Label:       "Member Self-Service Ask (+Time or Title Pass)",
		Description: "Alert when a Bin member asks for extra screen time or a 24h title pass inside My Bin.",
	},
	{
		ID:          WebhookEventTimeBank,
		Group:       "time_controls",
		GroupLabel:  "Time Controls & Streams",
		Label:       "Screen-Time Bank Deposit or Member Redemption",
		Description: "Alert when reward minutes are deposited or a member redeems banked screen time.",
	},
	{
		ID:          WebhookEventNewDeviceLogin,
		Group:       "members_passes",
		GroupLabel:  "Members, Invites & Passes",
		Label:       "New Device or Unrecognized IP Playback",
		Description: "Alert the first time an unrecognized device (or new IP, when enabled) plays on a member account.",
	},
	// Home Screen & Collections
	{
		ID:          WebhookEventHomeSchedule,
		Group:       "home_collections",
		GroupLabel:  "Home Screen & Collections",
		Label:       "Scheduled Home Screen Activated or Restored",
		Description: "Alert when a scheduled Home screen activates or restores the default layout.",
	},
	{
		ID:          WebhookEventCollectionSync,
		Group:       "home_collections",
		GroupLabel:  "Home Screen & Collections",
		Label:       "Shared Collection Synced or Sync Failed",
		Description: "Alert when a shared Bin collection finishes syncing or encounters mirror errors.",
	},
}

// WebhookEventCatalog returns the canonical list of 17 real-time webhook events.
func WebhookEventCatalog() []WebhookEventDescriptor {
	out := make([]WebhookEventDescriptor, len(webhookEventCatalogList))
	copy(out, webhookEventCatalogList)
	return out
}

func webhookEventRequiresInsights(event string) bool {
	switch event {
	case WebhookEventSharingAlert, WebhookEventTranscodeCoach, WebhookEventWeeklyDigest:
		return true
	default:
		return false
	}
}

func canonicalWebhookEvent(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case WebhookEventNewRequest:
		return WebhookEventNewRequest, true
	case WebhookEventRequestAutoMod:
		return WebhookEventRequestAutoMod, true
	case WebhookEventMemberAsk:
		return WebhookEventMemberAsk, true
	case WebhookEventTimeStop:
		return WebhookEventTimeStop, true
	case WebhookEventTimeWarning:
		return WebhookEventTimeWarning, true
	case WebhookEventTimeAdjusted:
		return WebhookEventTimeAdjusted, true
	case WebhookEventTimeBank:
		return WebhookEventTimeBank, true
	case WebhookEventStreamStopped:
		return WebhookEventStreamStopped, true
	case WebhookEventPoolSaturated, "pool_full":
		return WebhookEventPoolSaturated, true
	case WebhookEventSharingAlert:
		return WebhookEventSharingAlert, true
	case WebhookEventTranscodeCoach:
		return WebhookEventTranscodeCoach, true
	case WebhookEventMemberJoined:
		return WebhookEventMemberJoined, true
	case WebhookEventMemberLifecycle, "guest_expired":
		return WebhookEventMemberLifecycle, true
	case WebhookEventTimedPass, "pass_expired":
		return WebhookEventTimedPass, true
	case WebhookEventNewDeviceLogin:
		return WebhookEventNewDeviceLogin, true
	case WebhookEventHomeSchedule:
		return WebhookEventHomeSchedule, true
	case WebhookEventCollectionSync:
		return WebhookEventCollectionSync, true
	default:
		return "", false
	}
}

func normalizeWebhookEvents(raw []string) ([]string, error) {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, ev := range raw {
		trimmed := strings.TrimSpace(ev)
		if trimmed == "" {
			continue
		}
		canon, ok := canonicalWebhookEvent(trimmed)
		if !ok {
			return nil, errBadRequest(fmt.Sprintf("Unknown webhook event %q.", ev))
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	return out, nil
}

type WeeklyDigestPreview struct {
	BinName            string   `json:"bin_name"`
	RangeLabel         string   `json:"range_label"`
	TotalWatchMinutes  float64  `json:"total_watch_minutes"`
	TotalSessions      int      `json:"total_sessions"`
	ActiveViewers      int      `json:"active_viewers"`
	DirectPlayPercent  float64  `json:"direct_play_percent"`
	PeakConcurrent     int      `json:"peak_concurrent"`
	TopViewerName      string   `json:"top_viewer_name,omitempty"`
	TopViewerMinutes   float64  `json:"top_viewer_minutes,omitempty"`
	TopBingeSummary    string   `json:"top_binge_summary,omitempty"`
	TopTitles          []string `json:"top_titles"`
	ActivePassesCount  int      `json:"active_passes_count"`
	TranscodeTipsCount int      `json:"transcode_tips_count"`
	SharingAlertsCount int      `json:"sharing_alerts_count"`
	KilledStreamsCount int      `json:"killed_streams_count"`
	NewThisWeekCount   int      `json:"new_this_week_count"`
	NewThisWeekTitles  []string `json:"new_this_week_titles,omitempty"`
	SummaryText        string   `json:"summary_text"`
}

type BinWeeklyDigest = WeeklyDigestPreview

type WebhookDestinationView struct {
	ID                   string     `json:"id"`
	Name                 string     `json:"name"`
	Type                 string     `json:"type"` // "discord" | "generic"
	URLHost              string     `json:"url_host"`
	HasURL               bool       `json:"has_url"`
	HasSigningSecret     bool       `json:"has_signing_secret"`
	Enabled              bool       `json:"enabled"`
	Events               []string   `json:"events"`
	WeeklyDigestEnabled  bool       `json:"weekly_digest_enabled"`
	WeeklyDigestDay      int        `json:"weekly_digest_day"`
	WeeklyDigestHour     int        `json:"weekly_digest_hour"`
	WeeklyDigestTimezone string     `json:"weekly_digest_timezone"`
	ConsecutiveFailures  int        `json:"consecutive_failures"`
	LastSentAt           *time.Time `json:"last_sent_at,omitempty"`
	LastStatus           string     `json:"last_status,omitempty"`
	LastError            string     `json:"last_error,omitempty"`
	LastDigestSentAt     *time.Time `json:"last_digest_sent_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

type WebhookDestinationInput struct {
	Name                  string   `json:"name"`
	Type                  string   `json:"type"` // "discord" | "generic" | "auto"
	URL                   string   `json:"url"`  // required on create; blank on update preserves stored URL
	Enabled               bool     `json:"enabled"`
	Events                []string `json:"events"`
	GenerateSigningSecret *bool    `json:"generate_signing_secret,omitempty"`
	WeeklyDigestEnabled   bool     `json:"weekly_digest_enabled"`
	WeeklyDigestDay       int      `json:"weekly_digest_day"`
	WeeklyDigestHour      int      `json:"weekly_digest_hour"`
	WeeklyDigestTimezone  string   `json:"weekly_digest_timezone"`
}

type WebhookDestinationMutationResult struct {
	Destination   WebhookDestinationView `json:"destination"`
	SigningSecret string                 `json:"signing_secret,omitempty"`
}

type BinWebhooksView struct {
	Destinations        []WebhookDestinationView `json:"destinations"`
	EventCatalog        []WebhookEventDescriptor `json:"event_catalog"`
	AllowInsights       bool                     `json:"allow_insights"`
	WeeklyDigestPreview *WeeklyDigestPreview     `json:"weekly_digest_preview,omitempty"`
	// Backwards-compat fields for existing callers/tests (URL always redacted).
	Config         store.BinWebhookConfig `json:"config"`
	DetectedFormat string                 `json:"detected_format"`
	DigestPreview  WeeklyDigestPreview    `json:"digest_preview"`
}

type BinWebhookView = BinWebhooksView

type BinWebhookInput struct {
	Enabled             bool   `json:"enabled"`
	URL                 string `json:"url"`
	Format              string `json:"format"`
	NotifyPoolFull      bool   `json:"notify_pool_full"`
	NotifyNewRequest    bool   `json:"notify_new_request"`
	NotifyPassExpired   bool   `json:"notify_pass_expired"`
	NotifyGuestExpired  bool   `json:"notify_guest_expired"`
	NotifySharingAlert  bool   `json:"notify_sharing_alert"`
	WeeklyDigestEnabled bool   `json:"weekly_digest_enabled"`
	DigestDay           int    `json:"digest_day"`
	DigestHour          int    `json:"digest_hour"`
	DigestTimezone      string `json:"digest_timezone"`
}

type WebhookSendResult struct {
	OK          bool                    `json:"ok"`
	Status      string                  `json:"status"`
	HTTPStatus  int                     `json:"http_status,omitempty"`
	DurationMs  int64                   `json:"duration_ms,omitempty"`
	FormatUsed  string                  `json:"format_used"`
	Type        string                  `json:"type,omitempty"`
	Message     string                  `json:"message"`
	Error       string                  `json:"error,omitempty"`
	Destination *WebhookDestinationView `json:"destination,omitempty"`
	Digest      *WeeklyDigestPreview    `json:"digest,omitempty"`
}

type WebhookTestResult = WebhookSendResult
type WeeklyDigestSendResult = WebhookSendResult

type webhookField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type webhookMessage struct {
	Event       string
	BinID       string
	BinName     string
	Title       string
	Description string
	Color       int
	Fields      []webhookField
	Extra       map[string]any
	Timestamp   time.Time
}

// redactBinForOverview strips stored webhook URLs, HMAC signing secrets, and
// per-user in-app notifications before returning a Bin struct in overview or
// mutation responses.
func redactBinForOverview(p store.Bin) store.Bin {
	p.Webhook.URL = ""
	p.InAppNotifications = nil
	if len(p.WebhookDestinations) > 0 {
		redacted := make([]store.BinWebhookDestination, len(p.WebhookDestinations))
		copy(redacted, p.WebhookDestinations)
		for i := range redacted {
			redacted[i].URL = ""
			redacted[i].SigningSecret = ""
		}
		p.WebhookDestinations = redacted
	}
	return p
}

func disableWebhookRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func isDisallowedWebhookIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.Is6() && webhookPrefixNAT64.Contains(ip) {
		b := ip.As16()
		embedded := netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
		if isDisallowedWebhookIP(embedded) {
			return true
		}
	}
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return true
	}
	if ip.Is4() && (webhookPrefixCGNAT.Contains(ip) || webhookPrefixThisNet.Contains(ip) || webhookPrefixBroadcast.Contains(ip)) {
		return true
	}
	return false
}

func isDisallowedWebhookHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || strings.Contains(h, "%") {
		return true
	}
	if h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isDisallowedWebhookIP(addr)
	}
	if ip := net.ParseIP(h); ip != nil {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			return isDisallowedWebhookIP(addr)
		}
		return true
	}
	// Block numeric integer/hex/octal shorthand IP literals (e.g. 2130706433, 0x7f000001).
	if _, err := strconv.ParseUint(h, 0, 64); err == nil {
		return true
	}
	return false
}

func newSafeWebhookHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, errWebhookBlocked
			}
			if isDisallowedWebhookHost(host) {
				return nil, errWebhookBlocked
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("no IP addresses resolved")
			}
			for _, ip := range ips {
				if isDisallowedWebhookIP(ip) {
					return nil, errWebhookBlocked
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 6 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Timeout:       6 * time.Second,
		Transport:     transport,
		CheckRedirect: disableWebhookRedirects,
	}
}

func (s *Service) SetWebhookHTTPClient(client *http.Client) {
	s.whMu.Lock()
	s.webhookHTTP = client
	s.whMu.Unlock()
}

func (s *Service) setAllowPrivateWebhooksForTest(allow bool) {
	s.whMu.Lock()
	s.allowPrivateWebhooksForTest = allow
	if allow {
		s.webhookHTTP = &http.Client{
			Timeout:       6 * time.Second,
			CheckRedirect: disableWebhookRedirects,
		}
	} else {
		s.webhookHTTP = newSafeWebhookHTTPClient()
	}
	s.whMu.Unlock()
}

func (s *Service) getWebhookHTTPClient() (*http.Client, bool) {
	s.whMu.Lock()
	allowPrivate := s.allowPrivateWebhooksForTest
	c := s.webhookHTTP
	if c == nil {
		if allowPrivate {
			c = &http.Client{
				Timeout:       6 * time.Second,
				CheckRedirect: disableWebhookRedirects,
			}
		} else {
			c = newSafeWebhookHTTPClient()
		}
		s.webhookHTTP = c
	}
	s.whMu.Unlock()
	return c, allowPrivate
}

func (s *Service) cleanupBinWebhookState(binID string) {
	s.whMu.Lock()
	defer s.whMu.Unlock()
	delete(s.seenPendingReqs, binID)
	prefix := binID + ":"
	needle := ":" + binID
	for k := range s.whCooldowns {
		if strings.HasPrefix(k, prefix) || strings.HasSuffix(k, needle) || strings.Contains(k, needle+":") {
			delete(s.whCooldowns, k)
		}
	}
}

func (s *Service) cleanupWebhookDestinationCooldowns(binID, destID string) {
	s.whMu.Lock()
	defer s.whMu.Unlock()
	prefix := binID + ":" + destID + ":"
	for k := range s.whCooldowns {
		if strings.HasPrefix(k, prefix) {
			delete(s.whCooldowns, k)
		}
	}
}

func normalizeWebhookConfig(cfg store.BinWebhookConfig) store.BinWebhookConfig {
	cfg.URL = strings.TrimSpace(cfg.URL)
	f := strings.ToLower(strings.TrimSpace(cfg.Format))
	if f != WebhookTypeDiscord && f != WebhookTypeGeneric && f != "auto" {
		f = "auto"
	}
	cfg.Format = f
	if strings.TrimSpace(cfg.DigestTimezone) == "" {
		cfg.DigestTimezone = "UTC"
	} else {
		cfg.DigestTimezone = strings.TrimSpace(cfg.DigestTimezone)
	}
	return cfg
}

func parseWebhookHost(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(parsed.Hostname()))
}

func isDiscordWebhookEndpoint(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Hostname())) {
	case "discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com":
		return strings.HasPrefix(strings.ToLower(parsed.Path), "/api/webhooks/")
	default:
		return false
	}
}

// detectWebhookFormat resolves ONLY Silo Core's built-in webhook providers:
// "discord" or "generic".
func detectWebhookFormat(format, rawURL string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case WebhookTypeDiscord:
		return WebhookTypeDiscord
	case WebhookTypeGeneric:
		return WebhookTypeGeneric
	}
	if isDiscordWebhookEndpoint(rawURL) {
		return WebhookTypeDiscord
	}
	return WebhookTypeGeneric
}

func validateWebhookTypeInput(raw string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(raw))
	if t == "" || t == "auto" {
		return "auto", nil
	}
	if t == WebhookTypeDiscord || t == WebhookTypeGeneric {
		return t, nil
	}
	return "", errBadRequest("Webhook type must be discord, generic, or auto.")
}

func generateWebhookSigningSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "whsec_" + hex.EncodeToString(b[:]), nil
}

func generateWebhookDeliveryID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "del_" + hex.EncodeToString(b[:])
}

// signGenericWebhookBody computes X-Silo-Signature ("sha256=<hex>") over
// literal JSON body bytes using HMAC-SHA256.
func signGenericWebhookBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) validateWebhookURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", nil
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", errBadRequest("Webhook URL must be a valid http:// or https:// URL.")
	}
	if parsed.User != nil {
		return "", errBadRequest("Webhook URL must not include embedded credentials.")
	}
	s.whMu.Lock()
	allowPrivate := s.allowPrivateWebhooksForTest
	s.whMu.Unlock()
	if !allowPrivate && isDisallowedWebhookHost(parsed.Hostname()) {
		return "", errBadRequest("Webhook URL cannot target localhost, private, or internal network addresses.")
	}
	return u, nil
}

func (s *Service) checkWebhookCooldown(key string, cooldown time.Duration, now time.Time) bool {
	if cooldown <= 0 {
		return true
	}
	s.whMu.Lock()
	defer s.whMu.Unlock()
	if s.whCooldowns == nil {
		s.whCooldowns = make(map[string]time.Time)
	}
	for k, ts := range s.whCooldowns {
		if now.Sub(ts) >= 48*time.Hour {
			delete(s.whCooldowns, k)
		}
	}
	if last, ok := s.whCooldowns[key]; ok && now.Sub(last) < cooldown {
		return false
	}
	s.whCooldowns[key] = now
	return true
}

func toWebhookDestinationView(d store.BinWebhookDestination) WebhookDestinationView {
	events := make([]string, len(d.Events))
	copy(events, d.Events)
	host := strings.TrimSpace(d.URLHost)
	if host == "" && strings.TrimSpace(d.URL) != "" {
		host = parseWebhookHost(d.URL)
	}
	tz := strings.TrimSpace(d.WeeklyDigestTimezone)
	if tz == "" {
		tz = "UTC"
	}
	dtype := WebhookTypeGeneric
	if strings.EqualFold(strings.TrimSpace(d.Type), WebhookTypeDiscord) {
		dtype = WebhookTypeDiscord
	}
	var lastSent, lastDigest *time.Time
	if d.LastSentAt != nil {
		v := *d.LastSentAt
		lastSent = &v
	}
	if d.LastDigestSentAt != nil {
		v := *d.LastDigestSentAt
		lastDigest = &v
	}
	return WebhookDestinationView{
		ID:                   d.ID,
		Name:                 d.Name,
		Type:                 dtype,
		URLHost:              host,
		HasURL:               strings.TrimSpace(d.URL) != "",
		HasSigningSecret:     strings.TrimSpace(d.SigningSecret) != "",
		Enabled:              d.Enabled,
		Events:               events,
		WeeklyDigestEnabled:  d.WeeklyDigestEnabled,
		WeeklyDigestDay:      d.WeeklyDigestDay,
		WeeklyDigestHour:     d.WeeklyDigestHour,
		WeeklyDigestTimezone: tz,
		ConsecutiveFailures:  d.ConsecutiveFailures,
		LastSentAt:           lastSent,
		LastStatus:           d.LastStatus,
		LastError:            d.LastError,
		LastDigestSentAt:     lastDigest,
		CreatedAt:            d.CreatedAt,
		UpdatedAt:            d.UpdatedAt,
	}
}

func syncLegacyWebhookFromDestinations(p *store.Bin) {
	if len(p.WebhookDestinations) == 0 {
		p.Webhook = store.BinWebhookConfig{}
		return
	}
	d := p.WebhookDestinations[0]
	var lastSent, lastDigest *time.Time
	if d.LastSentAt != nil {
		v := *d.LastSentAt
		lastSent = &v
	}
	if d.LastDigestSentAt != nil {
		v := *d.LastDigestSentAt
		lastDigest = &v
	}
	tz := strings.TrimSpace(d.WeeklyDigestTimezone)
	if tz == "" {
		tz = "UTC"
	}
	p.Webhook = store.BinWebhookConfig{
		Enabled:             d.Enabled,
		URL:                 d.URL,
		Format:              d.Type,
		NotifyPoolFull:      slices.Contains(d.Events, WebhookEventPoolSaturated),
		NotifyNewRequest:    slices.Contains(d.Events, WebhookEventNewRequest),
		NotifyPassExpired:   slices.Contains(d.Events, WebhookEventTimedPass),
		NotifyGuestExpired:  slices.Contains(d.Events, WebhookEventMemberLifecycle),
		NotifySharingAlert:  slices.Contains(d.Events, WebhookEventSharingAlert),
		WeeklyDigestEnabled: d.WeeklyDigestEnabled,
		DigestDay:           d.WeeklyDigestDay,
		DigestHour:          d.WeeklyDigestHour,
		DigestTimezone:      tz,
		LastSentAt:          lastSent,
		LastStatus:          d.LastStatus,
		LastDigestSentAt:    lastDigest,
	}
}

func binHasEnabledWebhookEvent(bin store.Bin, event string) bool {
	if webhookEventRequiresInsights(event) && !bin.AllowInsights {
		return false
	}
	for _, d := range bin.WebhookDestinations {
		if !d.Enabled || strings.TrimSpace(d.URL) == "" {
			continue
		}
		if event == WebhookEventWeeklyDigest {
			if d.WeeklyDigestEnabled {
				return true
			}
			continue
		}
		if slices.Contains(d.Events, event) {
			return true
		}
	}
	return false
}

func fetchBinNewThisWeekForDigest(ctx context.Context, cl *siloclient.Client, scope *binScope, now time.Time) []NewArrivalItem {
	if cl == nil || scope == nil {
		return nil
	}
	var repUID int
	var repPID string
	tryMember := func(uid int) bool {
		if uid <= 0 {
			return false
		}
		profs, err := cl.ListUserProfiles(ctx, uid)
		if err != nil || len(profs) == 0 {
			return false
		}
		pid := primaryProfileID(profs)
		if strings.TrimSpace(pid) == "" {
			return false
		}
		repUID = uid
		repPID = pid
		return true
	}

	parentID := scope.parent.NumericID()
	// 1. Prefer a Bin manager who is a member directly in the parent Bin group.
	for _, mid := range scope.bin.ManagerUserIDs {
		if m, ok := scope.memberByID[mid]; ok && m.NumericGroupID() == parentID {
			if tryMember(mid) {
				break
			}
		}
	}
	// 2. Otherwise any Bin manager who is a member of the Bin.
	if repPID == "" {
		for _, mid := range scope.bin.ManagerUserIDs {
			if scope.memberIDSet[mid] && tryMember(mid) {
				break
			}
		}
	}
	// 3. Otherwise first Bin member directly in the parent group.
	if repPID == "" {
		for _, m := range scope.members {
			if m.NumericGroupID() == parentID && tryMember(m.NumericID()) {
				break
			}
		}
	}
	// 4. Otherwise first Bin member in any sub-group.
	if repPID == "" {
		for _, m := range scope.members {
			if tryMember(m.NumericID()) {
				break
			}
		}
	}
	if repUID <= 0 || repPID == "" {
		return nil
	}
	return fetchNewInBinThisWeek(ctx, cl, repUID, repPID, now, 8)
}

func applyNewThisWeekToDigest(digest *WeeklyDigestPreview, arrivals []NewArrivalItem) {
	if digest == nil || len(arrivals) == 0 {
		return
	}
	digest.NewThisWeekCount = len(arrivals)
	limit := min(len(arrivals), 6)
	titles := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		a := arrivals[i]
		label := strings.TrimSpace(a.DisplayTitle)
		if label == "" {
			label = strings.TrimSpace(a.Title)
		}
		if label == "" {
			continue
		}
		if cr := strings.TrimSpace(a.ContentRating); cr != "" && !strings.EqualFold(strings.TrimSpace(a.Type), "episode") {
			label = fmt.Sprintf("%s (%s)", label, cr)
		}
		titles = append(titles, label)
	}
	digest.NewThisWeekTitles = titles
}

func (s *Service) buildBinWeeklyDigest(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope) WeeklyDigestPreview {
	ins, err := s.buildBinInsightsWithScope(ctx, st, cl, scope, "7d")
	var insPtr *BinInsightsView
	if err == nil {
		insPtr = &ins
	}
	digest := s.buildBinWeeklyDigestFromInsights(st, scope, insPtr)
	applyNewThisWeekToDigest(&digest, fetchBinNewThisWeekForDigest(ctx, cl, scope, s.now().UTC()))
	return digest
}

func (s *Service) buildBinWeeklyDigestFromInsights(st *store.Store, scope *binScope, ins *BinInsightsView) WeeklyDigestPreview {
	now := s.now().UTC()
	digest := WeeklyDigestPreview{
		BinName:    scope.bin.Name,
		RangeLabel: "Last 7 Days",
		TopTitles:  []string{},
	}

	activePasses := 0
	for _, p := range st.ListTimedPasses(scope.bin.ID) {
		if !p.Detached && store.IsLiveTimedPassStatus(p.Status) && now.Before(p.ExpiresAt) {
			activePasses++
		}
	}
	digest.ActivePassesCount = activePasses

	if ins != nil {
		digest.TotalWatchMinutes = ins.Summary.TotalWatchMinutes
		digest.TotalSessions = ins.Summary.TotalSessions
		digest.ActiveViewers = ins.Summary.ActiveViewers
		digest.DirectPlayPercent = ins.Summary.DirectPlayPercent
		digest.PeakConcurrent = ins.Summary.PeakConcurrentStreams
		digest.TranscodeTipsCount = len(ins.TranscodeCoach)
		digest.SharingAlertsCount = len(ins.SharingAlerts)
		digest.KilledStreamsCount = len(ins.KilledStreams)

		if len(ins.Members) > 0 && ins.Members[0].WatchMinutes > 0 {
			digest.TopViewerName = ins.Members[0].Username
			digest.TopViewerMinutes = ins.Members[0].WatchMinutes
		}
		if len(ins.Records.LongestBinges) > 0 {
			b := ins.Records.LongestBinges[0]
			digest.TopBingeSummary = fmt.Sprintf("%s watched %d episodes of %s in a row (%.0f min)",
				b.Username, b.EpisodesInARow, b.SeriesTitle, b.TotalWatchMinutes)
		}
		limit := min(len(ins.TopTitles), 5)
		for i := 0; i < limit; i++ {
			if t := strings.TrimSpace(ins.TopTitles[i].Title); t != "" {
				digest.TopTitles = append(digest.TopTitles, t)
			}
		}
	}

	if digest.TotalSessions == 0 {
		digest.SummaryText = fmt.Sprintf("%s had no recorded playback sessions in the last 7 days (%d active timed pass(es)).", digest.BinName, digest.ActivePassesCount)
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "%s watched %.1f min across %d session(s) (%d active viewer(s), %.1f%% Direct Play, peak %d concurrent).",
			digest.BinName, digest.TotalWatchMinutes, digest.TotalSessions, digest.ActiveViewers, digest.DirectPlayPercent, digest.PeakConcurrent)
		if digest.TopViewerName != "" {
			fmt.Fprintf(&b, " Top viewer: %s (%.1f min).", digest.TopViewerName, digest.TopViewerMinutes)
		}
		if digest.TopBingeSummary != "" {
			fmt.Fprintf(&b, " Top binge: %s.", digest.TopBingeSummary)
		}
		if len(digest.TopTitles) > 0 {
			fmt.Fprintf(&b, " Top titles: %s.", strings.Join(digest.TopTitles, ", "))
		}
		digest.SummaryText = b.String()
	}

	return digest
}

func digestWebhookMessage(bin store.Bin, digest WeeklyDigestPreview, now time.Time) webhookMessage {
	fields := []webhookField{
		{Name: "Watch Time", Value: fmt.Sprintf("%.1f min (%d sessions)", digest.TotalWatchMinutes, digest.TotalSessions), Inline: true},
		{Name: "Active Viewers", Value: fmt.Sprintf("%d", digest.ActiveViewers), Inline: true},
		{Name: "Direct Play", Value: fmt.Sprintf("%.1f%%", digest.DirectPlayPercent), Inline: true},
		{Name: "Peak Concurrent", Value: fmt.Sprintf("%d", digest.PeakConcurrent), Inline: true},
	}
	if digest.TopViewerName != "" {
		fields = append(fields, webhookField{
			Name:   "Top Viewer",
			Value:  fmt.Sprintf("%s (%.1f min)", digest.TopViewerName, digest.TopViewerMinutes),
			Inline: true,
		})
	}
	if digest.TopBingeSummary != "" {
		fields = append(fields, webhookField{
			Name:   "Top Binge",
			Value:  digest.TopBingeSummary,
			Inline: false,
		})
	}
	if len(digest.TopTitles) > 0 {
		fields = append(fields, webhookField{
			Name:   "Top Titles",
			Value:  strings.Join(digest.TopTitles, ", "),
			Inline: false,
		})
	}
	if len(digest.NewThisWeekTitles) > 0 {
		val := strings.Join(digest.NewThisWeekTitles, " · ")
		if digest.NewThisWeekCount > len(digest.NewThisWeekTitles) {
			val += fmt.Sprintf(" (+%d more)", digest.NewThisWeekCount-len(digest.NewThisWeekTitles))
		}
		fields = append(fields, webhookField{
			Name:   "New in Your Bin This Week",
			Value:  val,
			Inline: false,
		})
	}
	if digest.ActivePassesCount > 0 || digest.TranscodeTipsCount > 0 || digest.SharingAlertsCount > 0 || digest.KilledStreamsCount > 0 {
		health := fmt.Sprintf("%d active passes · %d transcode tips · %d sharing alerts",
			digest.ActivePassesCount, digest.TranscodeTipsCount, digest.SharingAlertsCount)
		if digest.KilledStreamsCount > 0 {
			health += fmt.Sprintf(" · %d stopped streams", digest.KilledStreamsCount)
		}
		fields = append(fields, webhookField{
			Name:   "Bin Health",
			Value:  health,
			Inline: false,
		})
	}
	var extra map[string]any
	if digest.NewThisWeekCount > 0 || len(digest.NewThisWeekTitles) > 0 {
		extra = map[string]any{
			"new_this_week_count":  digest.NewThisWeekCount,
			"new_this_week_titles": digest.NewThisWeekTitles,
		}
	}
	return webhookMessage{
		Event:       WebhookEventWeeklyDigest,
		BinID:       bin.ID,
		BinName:     bin.Name,
		Title:       fmt.Sprintf("Bin Wrapped: %s (%s)", bin.Name, digest.RangeLabel),
		Description: digest.SummaryText,
		Color:       0x10b981,
		Fields:      fields,
		Extra:       extra,
		Timestamp:   now,
	}
}

func clipWebhookText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func (s *Service) sendWebhookHTTP(ctx context.Context, rawURL, format string, msg webhookMessage) (string, WebhookSendResult) {
	return s.sendWebhookDestinationHTTP(ctx, "", rawURL, format, "", msg)
}

func (s *Service) sendWebhookDestinationHTTP(ctx context.Context, destID, rawURL, format, signingSecret string, msg webhookMessage) (string, WebhookSendResult) {
	start := time.Now()
	formatUsed := detectWebhookFormat(format, rawURL)
	if msg.Timestamp.IsZero() {
		msg.Timestamp = s.now().UTC()
	}
	tsStr := msg.Timestamp.UTC().Format(time.RFC3339)
	deliveryID := generateWebhookDeliveryID()

	var bodyBytes []byte
	extraHeaders := map[string]string{}

	switch formatUsed {
	case WebhookTypeDiscord:
		color := msg.Color
		if color == 0 {
			color = 0x5865f2
		}
		maxFields := min(len(msg.Fields), 25)
		discordFields := make([]map[string]any, 0, maxFields)
		for i := 0; i < maxFields; i++ {
			f := msg.Fields[i]
			name := clipWebhookText(strings.TrimSpace(f.Name), 256)
			val := clipWebhookText(strings.TrimSpace(f.Value), 1024)
			if name == "" || val == "" {
				continue
			}
			discordFields = append(discordFields, map[string]any{
				"name":   name,
				"value":  val,
				"inline": f.Inline,
			})
		}
		footerText := "Silo Bins"
		if msg.Event == "test" {
			footerText = "Silo Bins • Test notification"
		}
		embed := map[string]any{
			"title":       clipWebhookText(msg.Title, 256),
			"description": clipWebhookText(msg.Description, 4096),
			"color":       color,
			"timestamp":   tsStr,
			"footer":      map[string]any{"text": footerText},
		}
		if len(discordFields) > 0 {
			embed["fields"] = discordFields
		}
		payload := map[string]any{
			"username":         "Silo Bins",
			"allowed_mentions": map[string]any{"parse": []string{}},
			"embeds":           []map[string]any{embed},
		}
		bodyBytes, _ = json.Marshal(payload)

	default: // WebhookTypeGeneric
		genericFields := make([]map[string]any, 0, len(msg.Fields))
		for _, f := range msg.Fields {
			genericFields = append(genericFields, map[string]any{
				"name":  f.Name,
				"value": f.Value,
			})
		}
		payload := map[string]any{
			"event":       msg.Event,
			"delivery_id": deliveryID,
			"bin_id":      msg.BinID,
			"bin_name":    msg.BinName,
			"title":       msg.Title,
			"message":     msg.Description,
			"timestamp":   tsStr,
			"test":        msg.Event == "test",
			"fields":      genericFields,
		}
		if destID != "" {
			payload["webhook_id"] = destID
		}
		for k, v := range msg.Extra {
			payload[k] = v
		}
		bodyBytes, _ = json.Marshal(payload)
		extraHeaders["X-Silo-Event"] = msg.Event
		extraHeaders["X-Silo-Delivery-Id"] = deliveryID
		extraHeaders["X-Silo-Timestamp"] = strconv.FormatInt(msg.Timestamp.UTC().Unix(), 10)
		if destID != "" {
			extraHeaders["X-Silo-Webhook-Id"] = destID
		}
		if strings.TrimSpace(signingSecret) != "" {
			extraHeaders["X-Silo-Signature"] = signGenericWebhookBody(signingSecret, bodyBytes)
		}
	}

	failResult := func(status string, httpStatus int) (string, WebhookSendResult) {
		return status, WebhookSendResult{
			OK:         false,
			Status:     status,
			HTTPStatus: httpStatus,
			DurationMs: time.Since(start).Milliseconds(),
			FormatUsed: formatUsed,
			Type:       formatUsed,
			Message:    status,
			Error:      status,
		}
	}

	client, allowPrivate := s.getWebhookHTTPClient()
	parsed, parseErr := url.Parse(rawURL)
	if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return failResult("Delivery failed (invalid URL)", 0)
	}
	if !allowPrivate && isDisallowedWebhookHost(parsed.Hostname()) {
		return failResult("Delivery blocked (private/disallowed host)", 0)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return failResult("Delivery failed (invalid URL)", 0)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Silo-Bins/1.0")
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		status := "Delivery failed (network error)"
		if errors.Is(err, errWebhookBlocked) {
			status = "Delivery blocked (private/disallowed host)"
		}
		return failResult(status, 0)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		status := fmt.Sprintf("HTTP %d OK", resp.StatusCode)
		return status, WebhookSendResult{
			OK:         true,
			Status:     status,
			HTTPStatus: resp.StatusCode,
			DurationMs: time.Since(start).Milliseconds(),
			FormatUsed: formatUsed,
			Type:       formatUsed,
			Message:    fmt.Sprintf("Delivered via %s webhook (%s).", formatUsed, status),
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return failResult("Delivery blocked (redirect not allowed)", resp.StatusCode)
	}
	if resp.StatusCode >= 500 {
		return failResult("Webhook returned HTTP 5xx", resp.StatusCode)
	}
	return failResult("Webhook returned HTTP 4xx", resp.StatusCode)
}

func (s *Service) buildBinWebhooksView(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, viewer Viewer) BinWebhooksView {
	dests := make([]WebhookDestinationView, 0, len(scope.bin.WebhookDestinations))
	for _, d := range scope.bin.WebhookDestinations {
		dests = append(dests, toWebhookDestinationView(d))
	}

	emptyDigest := WeeklyDigestPreview{
		BinName:    scope.bin.Name,
		RangeLabel: "Last 7 Days",
		TopTitles:  []string{},
	}
	var previewPtr *WeeklyDigestPreview
	digestVal := emptyDigest
	if viewer.Admin || scope.bin.AllowInsights {
		computed := s.buildBinWeeklyDigest(ctx, st, cl, scope)
		previewPtr = &computed
		digestVal = computed
	}

	cfg := normalizeWebhookConfig(scope.bin.Webhook)
	cfg.URL = "" // Never expose full stored webhook URL in GET responses.
	detected := WebhookTypeGeneric
	if len(dests) > 0 {
		detected = dests[0].Type
	} else {
		detected = detectWebhookFormat(cfg.Format, "")
	}

	return BinWebhooksView{
		Destinations:        dests,
		EventCatalog:        WebhookEventCatalog(),
		AllowInsights:       scope.bin.AllowInsights,
		WeeklyDigestPreview: previewPtr,
		Config:              cfg,
		DetectedFormat:      detected,
		DigestPreview:       digestVal,
	}
}

func (s *Service) GetBinWebhooks(ctx context.Context, binID string, viewer Viewer) (BinWebhooksView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinWebhooksView{}, err
	}
	return s.buildBinWebhooksView(ctx, st, cl, scope, viewer), nil
}

func validateDigestSchedule(day, hour int, rawTZ string) (string, error) {
	if day < 0 || day > 6 {
		return "", errBadRequest("weekly_digest_day must be between 0 (Sunday) and 6 (Saturday).")
	}
	if hour < 0 || hour > 23 {
		return "", errBadRequest("weekly_digest_hour must be between 0 and 23.")
	}
	tz := strings.TrimSpace(rawTZ)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "", errBadRequest(fmt.Sprintf("Invalid digest timezone %q.", tz))
	}
	return tz, nil
}

func (s *Service) CreateWebhookDestination(ctx context.Context, binID string, viewer Viewer, in WebhookDestinationInput) (WebhookDestinationMutationResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}
	if len(scope.bin.WebhookDestinations) >= maxWebhookDestinationsPerBin {
		return WebhookDestinationMutationResult{}, errBadRequest(fmt.Sprintf("A Bin can have at most %d webhook destinations.", maxWebhookDestinationsPerBin))
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook destination name is required.")
	}
	if len(name) > 80 {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook destination name must be 80 characters or fewer.")
	}

	cleanURL, err := s.validateWebhookURL(in.URL)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}
	if cleanURL == "" {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook URL is required.")
	}

	reqType, err := validateWebhookTypeInput(in.Type)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}
	destType := detectWebhookFormat(reqType, cleanURL)

	events, err := normalizeWebhookEvents(in.Events)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	tz, err := validateDigestSchedule(in.WeeklyDigestDay, in.WeeklyDigestHour, in.WeeklyDigestTimezone)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	var oneTimeSecret string
	if destType == WebhookTypeGeneric && in.GenerateSigningSecret != nil && *in.GenerateSigningSecret {
		secret, genErr := generateWebhookSigningSecret()
		if genErr != nil {
			return WebhookDestinationMutationResult{}, fmt.Errorf("generate webhook signing secret: %w", genErr)
		}
		oneTimeSecret = secret
	}

	now := s.now().UTC()
	dest := store.BinWebhookDestination{
		ID:                   store.NewWebhookDestinationID(),
		Name:                 name,
		Type:                 destType,
		URL:                  cleanURL,
		URLHost:              parseWebhookHost(cleanURL),
		SigningSecret:        oneTimeSecret,
		Enabled:              in.Enabled,
		Events:               events,
		WeeklyDigestEnabled:  in.WeeklyDigestEnabled,
		WeeklyDigestDay:      in.WeeklyDigestDay,
		WeeklyDigestHour:     in.WeeklyDigestHour,
		WeeklyDigestTimezone: tz,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if len(p.WebhookDestinations) >= maxWebhookDestinationsPerBin {
			return errBadRequest(fmt.Sprintf("A Bin can have at most %d webhook destinations.", maxWebhookDestinationsPerBin))
		}
		p.WebhookDestinations = append(p.WebhookDestinations, dest)
		syncLegacyWebhookFromDestinations(p)
		return nil
	}); err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.destination_create",
		Target:        dest.Name,
		Detail:        fmt.Sprintf("Type=%s, host=%s, events=%d, weekly_digest=%v", dest.Type, dest.URLHost, len(dest.Events), dest.WeeklyDigestEnabled),
	})

	return WebhookDestinationMutationResult{
		Destination:   toWebhookDestinationView(dest),
		SigningSecret: oneTimeSecret,
	}, nil
}

func (s *Service) UpdateWebhookDestination(ctx context.Context, binID, destID string, viewer Viewer, in WebhookDestinationInput) (WebhookDestinationMutationResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook destination name is required.")
	}
	if len(name) > 80 {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook destination name must be 80 characters or fewer.")
	}

	var existing *store.BinWebhookDestination
	for i := range scope.bin.WebhookDestinations {
		if scope.bin.WebhookDestinations[i].ID == destID {
			cp := scope.bin.WebhookDestinations[i]
			existing = &cp
			break
		}
	}
	if existing == nil {
		return WebhookDestinationMutationResult{}, errNotFound("Webhook destination not found.")
	}

	effectiveURL := existing.URL
	urlChanged := false
	if strings.TrimSpace(in.URL) != "" {
		cleanURL, err := s.validateWebhookURL(in.URL)
		if err != nil {
			return WebhookDestinationMutationResult{}, err
		}
		if cleanURL != effectiveURL {
			effectiveURL = cleanURL
			urlChanged = true
		}
	}
	if strings.TrimSpace(effectiveURL) == "" {
		return WebhookDestinationMutationResult{}, errBadRequest("Webhook URL is required.")
	}

	reqType, err := validateWebhookTypeInput(in.Type)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}
	destType := detectWebhookFormat(reqType, effectiveURL)

	events, err := normalizeWebhookEvents(in.Events)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	tz, err := validateDigestSchedule(in.WeeklyDigestDay, in.WeeklyDigestHour, in.WeeklyDigestTimezone)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	signingSecret := existing.SigningSecret
	var oneTimeSecret string
	if destType == WebhookTypeDiscord {
		signingSecret = ""
	} else if in.GenerateSigningSecret != nil && *in.GenerateSigningSecret && signingSecret == "" {
		secret, genErr := generateWebhookSigningSecret()
		if genErr != nil {
			return WebhookDestinationMutationResult{}, fmt.Errorf("generate webhook signing secret: %w", genErr)
		}
		signingSecret = secret
		oneTimeSecret = secret
	}

	now := s.now().UTC()
	var savedDest store.BinWebhookDestination
	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.WebhookDestinations {
			if p.WebhookDestinations[i].ID != destID {
				continue
			}
			cur := p.WebhookDestinations[i]
			cur.Name = name
			cur.Type = destType
			cur.URL = effectiveURL
			cur.URLHost = parseWebhookHost(effectiveURL)
			cur.SigningSecret = signingSecret
			cur.Enabled = in.Enabled
			cur.Events = events
			cur.WeeklyDigestEnabled = in.WeeklyDigestEnabled
			cur.WeeklyDigestDay = in.WeeklyDigestDay
			cur.WeeklyDigestHour = in.WeeklyDigestHour
			cur.WeeklyDigestTimezone = tz
			if urlChanged {
				cur.ConsecutiveFailures = 0
				cur.LastError = ""
			}
			cur.UpdatedAt = now
			p.WebhookDestinations[i] = cur
			savedDest = cur
			syncLegacyWebhookFromDestinations(p)
			return nil
		}
		return store.ErrWebhookDestinationNotFound
	}); err != nil {
		if errors.Is(err, store.ErrWebhookDestinationNotFound) {
			return WebhookDestinationMutationResult{}, errNotFound("Webhook destination not found.")
		}
		return WebhookDestinationMutationResult{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.destination_update",
		Target:        savedDest.Name,
		Detail:        fmt.Sprintf("Enabled=%v, type=%s, host=%s, events=%d, weekly_digest=%v", savedDest.Enabled, savedDest.Type, savedDest.URLHost, len(savedDest.Events), savedDest.WeeklyDigestEnabled),
	})

	return WebhookDestinationMutationResult{
		Destination:   toWebhookDestinationView(savedDest),
		SigningSecret: oneTimeSecret,
	}, nil
}

func (s *Service) DeleteWebhookDestination(ctx context.Context, binID, destID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, _, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}

	var removedName string
	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		idx := -1
		for i := range p.WebhookDestinations {
			if p.WebhookDestinations[i].ID == destID {
				idx = i
				removedName = p.WebhookDestinations[i].Name
				break
			}
		}
		if idx == -1 {
			return store.ErrWebhookDestinationNotFound
		}
		p.WebhookDestinations = append(p.WebhookDestinations[:idx], p.WebhookDestinations[idx+1:]...)
		syncLegacyWebhookFromDestinations(p)
		return nil
	}); err != nil {
		if errors.Is(err, store.ErrWebhookDestinationNotFound) {
			return errNotFound("Webhook destination not found.")
		}
		return err
	}

	s.cleanupWebhookDestinationCooldowns(binID, destID)
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.destination_delete",
		Target:        removedName,
		Detail:        "Deleted webhook destination",
	})
	return nil
}

func (s *Service) RotateWebhookDestinationSecret(ctx context.Context, binID, destID string, viewer Viewer) (WebhookDestinationMutationResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WebhookDestinationMutationResult{}, err
	}

	var target *store.BinWebhookDestination
	for i := range scope.bin.WebhookDestinations {
		if scope.bin.WebhookDestinations[i].ID == destID {
			cp := scope.bin.WebhookDestinations[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return WebhookDestinationMutationResult{}, errNotFound("Webhook destination not found.")
	}
	if target.Type != WebhookTypeGeneric {
		return WebhookDestinationMutationResult{}, errBadRequest("HMAC signing secrets are only supported for Generic JSON webhook destinations.")
	}

	newSecret, err := generateWebhookSigningSecret()
	if err != nil {
		return WebhookDestinationMutationResult{}, fmt.Errorf("generate webhook signing secret: %w", err)
	}

	now := s.now().UTC()
	var savedDest store.BinWebhookDestination
	if _, err := st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.WebhookDestinations {
			if p.WebhookDestinations[i].ID != destID {
				continue
			}
			p.WebhookDestinations[i].SigningSecret = newSecret
			p.WebhookDestinations[i].UpdatedAt = now
			savedDest = p.WebhookDestinations[i]
			return nil
		}
		return store.ErrWebhookDestinationNotFound
	}); err != nil {
		if errors.Is(err, store.ErrWebhookDestinationNotFound) {
			return WebhookDestinationMutationResult{}, errNotFound("Webhook destination not found.")
		}
		return WebhookDestinationMutationResult{}, err
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.destination_rotate_secret",
		Target:        savedDest.Name,
		Detail:        "Rotated HMAC-SHA256 signing secret",
	})

	return WebhookDestinationMutationResult{
		Destination:   toWebhookDestinationView(savedDest),
		SigningSecret: newSecret,
	}, nil
}

func (s *Service) recordDestinationDeliveryOutcome(st *store.Store, binID, destID string, now time.Time, status string, ok bool, isDigest bool) *WebhookDestinationView {
	var updatedView *WebhookDestinationView
	_, _ = st.UpdateBin(binID, func(p *store.Bin) error {
		for i := range p.WebhookDestinations {
			if p.WebhookDestinations[i].ID != destID {
				continue
			}
			stamp := now
			p.WebhookDestinations[i].LastSentAt = &stamp
			p.WebhookDestinations[i].LastStatus = status
			if ok {
				p.WebhookDestinations[i].ConsecutiveFailures = 0
				p.WebhookDestinations[i].LastError = ""
				if isDigest {
					dStamp := now
					p.WebhookDestinations[i].LastDigestSentAt = &dStamp
				}
			} else {
				p.WebhookDestinations[i].ConsecutiveFailures++
				p.WebhookDestinations[i].LastError = status
			}
			v := toWebhookDestinationView(p.WebhookDestinations[i])
			updatedView = &v
			syncLegacyWebhookFromDestinations(p)
			return nil
		}
		return nil
	})
	return updatedView
}

func (s *Service) TestWebhookDestination(ctx context.Context, binID, destID string, viewer Viewer) (WebhookTestResult, error) {
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WebhookTestResult{}, err
	}
	var dest *store.BinWebhookDestination
	for i := range scope.bin.WebhookDestinations {
		if scope.bin.WebhookDestinations[i].ID == destID {
			cp := scope.bin.WebhookDestinations[i]
			dest = &cp
			break
		}
	}
	if dest == nil {
		return WebhookTestResult{}, errNotFound("Webhook destination not found.")
	}
	if strings.TrimSpace(dest.URL) == "" {
		return WebhookTestResult{}, errBadRequest("Configure a webhook URL before sending a test notification.")
	}

	now := s.now().UTC()
	status, res := s.sendWebhookDestinationHTTP(ctx, dest.ID, dest.URL, dest.Type, dest.SigningSecret, webhookMessage{
		Event:       "test",
		BinID:       scope.bin.ID,
		BinName:     scope.bin.Name,
		Title:       fmt.Sprintf("Silo Bins Test: %s", scope.bin.Name),
		Description: fmt.Sprintf("Test notification sent by %s from Silo Bins to %q.", viewer.UserName, dest.Name),
		Color:       0x3b82f6,
		Fields: []webhookField{
			{Name: "Bin", Value: scope.bin.Name, Inline: true},
			{Name: "Destination", Value: dest.Name, Inline: true},
			{Name: "Triggered By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: now,
	})

	res.Destination = s.recordDestinationDeliveryOutcome(st, binID, dest.ID, now, status, res.OK, false)
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.test",
		Target:        dest.Name,
		Detail:        fmt.Sprintf("Test webhook (%s): %s", res.FormatUsed, status),
	})
	return res, nil
}

func (s *Service) SendWebhookDestinationDigestNow(ctx context.Context, binID, destID string, viewer Viewer) (WeeklyDigestSendResult, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WeeklyDigestSendResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowInsights {
		return WeeklyDigestSendResult{}, errForbidden("Activity & Insights is disabled for this Bin.")
	}
	var dest *store.BinWebhookDestination
	for i := range scope.bin.WebhookDestinations {
		if scope.bin.WebhookDestinations[i].ID == destID {
			cp := scope.bin.WebhookDestinations[i]
			dest = &cp
			break
		}
	}
	if dest == nil {
		return WeeklyDigestSendResult{}, errNotFound("Webhook destination not found.")
	}
	if strings.TrimSpace(dest.URL) == "" {
		return WeeklyDigestSendResult{}, errBadRequest("Configure a webhook URL before sending the weekly digest.")
	}

	now := s.now().UTC()
	digest := s.buildBinWeeklyDigest(ctx, st, cl, scope)
	status, res := s.sendWebhookDestinationHTTP(ctx, dest.ID, dest.URL, dest.Type, dest.SigningSecret, digestWebhookMessage(scope.bin, digest, now))
	res.Digest = &digest
	res.Destination = s.recordDestinationDeliveryOutcome(st, binID, dest.ID, now, status, res.OK, true)

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.digest",
		Target:        dest.Name,
		Detail:        fmt.Sprintf("Sent Bin Wrapped digest (%s): %s", res.FormatUsed, status),
	})
	return res, nil
}

// --- Legacy Single-Webhook Endpoints (synced cleanly with destinations[0]) ---

func (s *Service) UpdateBinWebhooks(ctx context.Context, binID string, viewer Viewer, in BinWebhookInput) (BinWebhooksView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinWebhooksView{}, err
	}

	cleanURL, err := s.validateWebhookURL(in.URL)
	if err != nil {
		return BinWebhooksView{}, err
	}
	if cleanURL == "" && len(scope.bin.WebhookDestinations) > 0 && in.Enabled {
		cleanURL = scope.bin.WebhookDestinations[0].URL
	}
	if in.Enabled && cleanURL == "" {
		return BinWebhooksView{}, errBadRequest("Webhook URL is required when webhooks are enabled.")
	}

	reqType, err := validateWebhookTypeInput(in.Format)
	if err != nil {
		return BinWebhooksView{}, err
	}

	tz, err := validateDigestSchedule(in.DigestDay, in.DigestHour, in.DigestTimezone)
	if err != nil {
		return BinWebhooksView{}, err
	}

	events := make([]string, 0, 5)
	if in.NotifyNewRequest {
		events = append(events, WebhookEventNewRequest)
	}
	if in.NotifyPoolFull {
		events = append(events, WebhookEventPoolSaturated)
	}
	if in.NotifySharingAlert {
		events = append(events, WebhookEventSharingAlert)
	}
	if in.NotifyGuestExpired {
		events = append(events, WebhookEventMemberLifecycle)
	}
	if in.NotifyPassExpired {
		events = append(events, WebhookEventTimedPass)
	}

	now := s.now().UTC()
	destType := detectWebhookFormat(reqType, cleanURL)

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if cleanURL == "" {
			if len(p.WebhookDestinations) <= 1 {
				p.WebhookDestinations = nil
			} else {
				p.WebhookDestinations[0].Enabled = false
			}
			syncLegacyWebhookFromDestinations(p)
			return nil
		}
		if len(p.WebhookDestinations) == 0 {
			name := "Primary Webhook"
			if destType == WebhookTypeDiscord {
				name = "Discord Webhook"
			}
			p.WebhookDestinations = []store.BinWebhookDestination{
				{
					ID:                   store.NewWebhookDestinationID(),
					Name:                 name,
					Type:                 destType,
					URL:                  cleanURL,
					URLHost:              parseWebhookHost(cleanURL),
					Enabled:              in.Enabled,
					Events:               events,
					WeeklyDigestEnabled:  in.WeeklyDigestEnabled,
					WeeklyDigestDay:      in.DigestDay,
					WeeklyDigestHour:     in.DigestHour,
					WeeklyDigestTimezone: tz,
					LastSentAt:           p.Webhook.LastSentAt,
					LastStatus:           p.Webhook.LastStatus,
					LastDigestSentAt:     p.Webhook.LastDigestSentAt,
					CreatedAt:            now,
					UpdatedAt:            now,
				},
			}
		} else {
			cur := p.WebhookDestinations[0]
			if cur.URL != cleanURL {
				cur.ConsecutiveFailures = 0
				cur.LastError = ""
			}
			cur.Type = destType
			if destType == WebhookTypeDiscord {
				cur.SigningSecret = ""
			}
			cur.URL = cleanURL
			cur.URLHost = parseWebhookHost(cleanURL)
			cur.Enabled = in.Enabled
			cur.Events = events
			cur.WeeklyDigestEnabled = in.WeeklyDigestEnabled
			cur.WeeklyDigestDay = in.DigestDay
			cur.WeeklyDigestHour = in.DigestHour
			cur.WeeklyDigestTimezone = tz
			cur.UpdatedAt = now
			p.WebhookDestinations[0] = cur
		}
		syncLegacyWebhookFromDestinations(p)
		return nil
	})
	if err != nil {
		return BinWebhooksView{}, err
	}
	scope.bin = updated

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "webhook.update",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("Enabled=%v, format=%s, weekly_digest=%v", in.Enabled, destType, in.WeeklyDigestEnabled),
	})
	return s.buildBinWebhooksView(ctx, st, cl, scope, viewer), nil
}

func (s *Service) TestBinWebhook(ctx context.Context, binID string, viewer Viewer) (WebhookTestResult, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WebhookTestResult{}, err
	}
	if len(scope.bin.WebhookDestinations) == 0 || strings.TrimSpace(scope.bin.WebhookDestinations[0].URL) == "" {
		return WebhookTestResult{}, errBadRequest("Configure a webhook URL before sending a test notification.")
	}
	return s.TestWebhookDestination(ctx, binID, scope.bin.WebhookDestinations[0].ID, viewer)
}

func (s *Service) SendBinWeeklyDigestNow(ctx context.Context, binID string, viewer Viewer) (WeeklyDigestSendResult, error) {
	_, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return WeeklyDigestSendResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowInsights {
		return WeeklyDigestSendResult{}, errForbidden("Activity & Insights is disabled for this Bin.")
	}
	if len(scope.bin.WebhookDestinations) == 0 || strings.TrimSpace(scope.bin.WebhookDestinations[0].URL) == "" {
		return WeeklyDigestSendResult{}, errBadRequest("Configure a webhook URL before sending the weekly digest.")
	}
	return s.SendWebhookDestinationDigestNow(ctx, binID, scope.bin.WebhookDestinations[0].ID, viewer)
}

// --- Async Bounded Non-Blocking Webhook Delivery Queue (F22 & F26) ---

type webhookDeliveryJob struct {
	binID      string
	dest       store.BinWebhookDestination
	msg        webhookMessage
	isDigest   bool
	enqueuedAt time.Time
}

type webhookDeliveryOutcome struct {
	binID    string
	destID   string
	now      time.Time
	status   string
	ok       bool
	isDigest bool
}

type WebhookQueueStats struct {
	Queued    int   `json:"queued"`
	Pending   int64 `json:"pending"`
	Enqueued  int64 `json:"enqueued"`
	Delivered int64 `json:"delivered"`
	Failed    int64 `json:"failed"`
	Dropped   int64 `json:"dropped"`
}

func (s *Service) WebhookQueueStats() WebhookQueueStats {
	s.whQueueMu.Lock()
	queued := len(s.whQueue)
	s.whQueueMu.Unlock()
	return WebhookQueueStats{
		Queued:    queued,
		Pending:   s.whPending.Load(),
		Enqueued:  s.whEnqueued.Load(),
		Delivered: s.whDelivered.Load(),
		Failed:    s.whFailed.Load(),
		Dropped:   s.whDropped.Load(),
	}
}

func (s *Service) setWebhookQueueCapacityForTest(cap int) {
	s.whQueueMu.Lock()
	defer s.whQueueMu.Unlock()
	if !s.whWorkersStarted && cap > 0 {
		s.whQueueCap = cap
	}
}

func (s *Service) ensureWebhookWorkersLocked() {
	if s.whWorkersStarted || s.whClosed {
		return
	}
	cap := s.whQueueCap
	if cap <= 0 {
		cap = defaultWebhookQueueCapacity
	}
	if s.whFlushCond == nil {
		s.whFlushCond = sync.NewCond(&s.whFlushMu)
	}
	s.whQueue = make(chan webhookDeliveryJob, cap)
	s.whWorkerCtx, s.whWorkerCancel = context.WithCancel(context.Background())
	s.whWorkersStarted = true
	for range defaultWebhookWorkerCount {
		s.whWG.Add(1)
		go s.webhookWorkerLoop(s.whWorkerCtx, s.whQueue)
	}
}

func (s *Service) finishPendingWebhookJob() {
	if s.whPending.Add(-1) == 0 {
		s.whFlushMu.Lock()
		if s.whFlushCond != nil {
			s.whFlushCond.Broadcast()
		}
		s.whFlushMu.Unlock()
	}
}

func (s *Service) enqueueWebhookJob(job webhookDeliveryJob) bool {
	s.whQueueMu.Lock()
	if s.whClosed {
		s.whQueueMu.Unlock()
		s.whDropped.Add(1)
		return false
	}
	s.ensureWebhookWorkersLocked()
	q := s.whQueue
	s.whPending.Add(1)
	select {
	case q <- job:
		s.whEnqueued.Add(1)
		s.whQueueMu.Unlock()
		return true
	default:
		s.whQueueMu.Unlock()
		s.finishPendingWebhookJob()
		dropped := s.whDropped.Add(1)
		log.Printf("silo-bins: WARNING: webhook delivery queue full (dropped=%d), dropping event=%q bin=%q dest=%q", dropped, job.msg.Event, job.binID, job.dest.ID)
		return false
	}
}

func (s *Service) webhookWorkerLoop(workerCtx context.Context, q <-chan webhookDeliveryJob) {
	defer s.whWG.Done()
	for job := range q {
		if workerCtx.Err() != nil {
			s.finishPendingWebhookJob()
			continue
		}
		sendCtx, cancel := context.WithTimeout(workerCtx, defaultWebhookSendTimeout)
		status, res := s.sendWebhookDestinationHTTP(sendCtx, job.dest.ID, job.dest.URL, job.dest.Type, job.dest.SigningSecret, job.msg)
		cancel()

		if res.OK {
			s.whDelivered.Add(1)
		} else {
			s.whFailed.Add(1)
		}

		s.recordAndFlushWebhookOutcome(webhookDeliveryOutcome{
			binID:    job.binID,
			destID:   job.dest.ID,
			now:      s.now().UTC(),
			status:   status,
			ok:       res.OK,
			isDigest: job.isDigest,
		})
		s.finishPendingWebhookJob()
	}
}

// recordAndFlushWebhookOutcome stages the delivery outcome and flushes all
// currently pending outcomes across destinations/Bins in ONE BatchUpdate commit (F26).
func (s *Service) recordAndFlushWebhookOutcome(out webhookDeliveryOutcome) {
	s.whOutcomeMu.Lock()
	s.whPendingOutcomes = append(s.whPendingOutcomes, out)
	s.whOutcomeMu.Unlock()

	s.whCommitMu.Lock()
	defer s.whCommitMu.Unlock()

	s.whOutcomeMu.Lock()
	if len(s.whPendingOutcomes) == 0 {
		s.whOutcomeMu.Unlock()
		return
	}
	batch := s.whPendingOutcomes
	s.whPendingOutcomes = nil
	s.whOutcomeMu.Unlock()

	st, _, err := s.deps()
	if err != nil || st == nil {
		return
	}

	if err := st.BatchUpdate(func(state *store.State) error {
		byBin := make(map[string][]webhookDeliveryOutcome)
		for _, o := range batch {
			byBin[o.binID] = append(byBin[o.binID], o)
		}
		changed := false
		for i := range state.Bins {
			outs, hit := byBin[state.Bins[i].ID]
			if !hit {
				continue
			}
			binModified := false
			for _, o := range outs {
				for di := range state.Bins[i].WebhookDestinations {
					if state.Bins[i].WebhookDestinations[di].ID != o.destID {
						continue
					}
					stamp := o.now
					state.Bins[i].WebhookDestinations[di].LastSentAt = &stamp
					state.Bins[i].WebhookDestinations[di].LastStatus = o.status
					if o.ok {
						state.Bins[i].WebhookDestinations[di].ConsecutiveFailures = 0
						state.Bins[i].WebhookDestinations[di].LastError = ""
						if o.isDigest {
							dStamp := o.now
							state.Bins[i].WebhookDestinations[di].LastDigestSentAt = &dStamp
						}
					} else {
						state.Bins[i].WebhookDestinations[di].ConsecutiveFailures++
						state.Bins[i].WebhookDestinations[di].LastError = o.status
					}
					binModified = true
					break
				}
			}
			if binModified {
				syncLegacyWebhookFromDestinations(&state.Bins[i])
				changed = true
			}
		}
		if !changed {
			return store.ErrNoChange
		}
		return nil
	}); err != nil {
		s.recordMaintenancePersistenceError("commit webhook delivery telemetry", err)
	}
}

// FlushWebhooks waits until all enqueued async webhook deliveries and their
// store telemetry commits have completed, or until ctx is canceled.
func (s *Service) FlushWebhooks(ctx context.Context) error {
	if s.whPending.Load() == 0 {
		return nil
	}
	s.whFlushMu.Lock()
	if s.whFlushCond == nil {
		s.whFlushCond = sync.NewCond(&s.whFlushMu)
	}
	s.whFlushMu.Unlock()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			s.whFlushMu.Lock()
			s.whFlushCond.Broadcast()
			s.whFlushMu.Unlock()
		case <-done:
		}
	}()

	s.whFlushMu.Lock()
	for s.whPending.Load() > 0 && ctx.Err() == nil {
		s.whFlushCond.Wait()
	}
	s.whFlushMu.Unlock()
	return ctx.Err()
}

func (s *Service) closeWebhookWorkers() {
	s.whQueueMu.Lock()
	if s.whClosed {
		s.whQueueMu.Unlock()
		return
	}
	s.whClosed = true
	started := s.whWorkersStarted
	cancel := s.whWorkerCancel
	q := s.whQueue
	s.whQueueMu.Unlock()

	if !started {
		return
	}
	if cancel != nil {
		cancel()
	}
	if q != nil {
		close(q)
	}
	s.whWG.Wait()
}

// --- Multi-Destination Event Dispatch ---

// dispatchBinWebhookEvent enqueues a real-time event onto the bounded async
// webhook worker queue for every enabled destination on the Bin subscribed to
// that canonical event key, enforcing per-destination cooldowns and Bin
// AllowInsights gates. It NEVER performs blocking HTTP network I/O on the
// caller's goroutine or while holding a Bin lock (F22).
func (s *Service) dispatchBinWebhookEvent(
	_ context.Context,
	binID string,
	event string,
	dedupeKey string,
	cooldown time.Duration,
	msg webhookMessage,
) {
	st, _, err := s.deps()
	if err != nil || st == nil {
		return
	}
	bin, err := st.GetBin(binID)
	if err != nil || len(bin.WebhookDestinations) == 0 {
		return
	}
	if webhookEventRequiresInsights(event) && !bin.AllowInsights {
		return
	}

	matching := make([]store.BinWebhookDestination, 0, len(bin.WebhookDestinations))
	for _, d := range bin.WebhookDestinations {
		if !d.Enabled || strings.TrimSpace(d.URL) == "" {
			continue
		}
		if slices.Contains(d.Events, event) {
			matching = append(matching, d)
		}
	}
	if len(matching) == 0 {
		return
	}

	now := s.now().UTC()
	msg.Event = event
	msg.BinID = bin.ID
	msg.BinName = bin.Name
	if msg.Timestamp.IsZero() {
		msg.Timestamp = now
	}

	for _, d := range matching {
		if cooldown > 0 {
			cooldownKey := bin.ID + ":" + d.ID + ":" + event + ":" + dedupeKey
			if !s.checkWebhookCooldown(cooldownKey, cooldown, now) {
				continue
			}
		}
		s.enqueueWebhookJob(webhookDeliveryJob{
			binID:      bin.ID,
			dest:       d,
			msg:        msg,
			isDigest:   false,
			enqueuedAt: now,
		})
	}
}

func isPendingMediaRequest(r siloclient.MediaRequest) bool {
	if strings.TrimSpace(r.State) != "" {
		return strings.EqualFold(strings.TrimSpace(r.State), "pending")
	}
	if o := strings.TrimSpace(r.Outcome); o != "" && !strings.EqualFold(o, "active") {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Status), "pending")
}

// checkNewRequestsAndWeeklyDigests checks pending media requests, transcode
// coach & historical sharing alerts, and scheduled weekly "Bin Wrapped" digests
// across all enabled destinations on every Bin.
func (s *Service) checkNewRequestsAndWeeklyDigests(ctx context.Context) {
	st, cl, err := s.deps()
	if err != nil {
		return
	}
	s.checkNewRequestsAndWeeklyDigestsWithSnapshot(ctx, st, cl, nil, nil)
}

func (s *Service) checkNewRequestsAndWeeklyDigestsWithSnapshot(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	snap *siloSnapshot,
	skipRequestIDs map[string]bool,
) {
	bins := st.ListBins()
	if len(bins) == 0 {
		return
	}

	canRequests := s.hasScope(ctx, siloclient.ScopeAdminRequestsModerate)
	canMonitor := s.hasScope(ctx, siloclient.ScopeAdminMonitorRead)

	wantReqCheck := false
	if canRequests {
		for _, p := range bins {
			if binHasEnabledWebhookEvent(p, WebhookEventNewRequest) {
				wantReqCheck = true
				break
			}
		}
	}

	var allRequests []siloclient.MediaRequest
	var reqErr error
	if wantReqCheck {
		if snap != nil && snap.requestsOK {
			allRequests = snap.requests
		} else {
			allRequests, reqErr = cl.ListRequests(ctx)
		}
	}

	now := s.now().UTC()
	for _, staleBin := range bins {
		if ctx.Err() != nil {
			break
		}
		// F21: Reload fresh Bin state to ensure deleted or reconfigured Bins are skipped.
		bin, bErr := st.GetBin(staleBin.ID)
		if bErr != nil || len(bin.WebhookDestinations) == 0 {
			continue
		}

		wantNewReq := canRequests && binHasEnabledWebhookEvent(bin, WebhookEventNewRequest)
		wantTranscodeCoach := canMonitor && binHasEnabledWebhookEvent(bin, WebhookEventTranscodeCoach)
		wantSharing := canMonitor && binHasEnabledWebhookEvent(bin, WebhookEventSharingAlert)

		dueDigestDests := make([]store.BinWebhookDestination, 0)
		if canMonitor && bin.AllowInsights {
			for _, d := range bin.WebhookDestinations {
				if !d.Enabled || !d.WeeklyDigestEnabled || strings.TrimSpace(d.URL) == "" {
					continue
				}
				loc := loadRuleLocation(d.WeeklyDigestTimezone)
				localNow := now.In(loc)
				if int(localNow.Weekday()) == d.WeeklyDigestDay && localNow.Hour() == d.WeeklyDigestHour {
					if d.LastDigestSentAt == nil || now.Sub(*d.LastDigestSentAt) > 6*24*time.Hour {
						dueDigestDests = append(dueDigestDests, d)
					}
				}
			}
		}

		if !wantNewReq && !wantTranscodeCoach && !wantSharing && len(dueDigestDests) == 0 {
			continue
		}

		var scope *binScope
		getScope := func() (*binScope, error) {
			if scope != nil {
				return scope, nil
			}
			var err error
			if snap != nil {
				scope, err = buildBinScopeFromSnapshot(bin, snap.groups, snap.users)
			} else {
				scope, err = loadBinScope(ctx, cl, bin)
			}
			return scope, err
		}

		var ins7d *BinInsightsView
		insFetched := false
		getInsights7d := func() *BinInsightsView {
			if insFetched {
				return ins7d
			}
			insFetched = true
			sc, err := getScope()
			if err != nil {
				return nil
			}
			ins, err := s.buildBinInsightsWithScope(ctx, st, cl, sc, "7d")
			if err == nil {
				ins7d = &ins
			}
			return ins7d
		}

		// 1. New pending Bin media requests.
		if wantNewReq && reqErr == nil {
			sc, err := getScope()
			if err == nil {
				currentPending := make(map[string]siloclient.MediaRequest)
				for _, r := range allRequests {
					if skipRequestIDs[r.ID] {
						continue
					}
					if sc.memberIDSet[r.NumericUserID()] && isPendingMediaRequest(r) {
						currentPending[r.ID] = r
					}
				}
				newReqs := s.diffPendingRequests(bin.ID, currentPending)
				for _, r := range newReqs {
					requester := "Bin member"
					if m, ok := sc.memberByID[r.NumericUserID()]; ok && m.Username != "" {
						requester = m.Username
					}
					title := strings.TrimSpace(r.Title)
					if title == "" {
						title = "Media title"
					}
					s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventNewRequest, r.ID, 0, webhookMessage{
						Title:       fmt.Sprintf("New Media Request: %s", title),
						Description: fmt.Sprintf("%s requested %q in %s.", requester, title, bin.Name),
						Color:       0xf59e0b,
						Fields: []webhookField{
							{Name: "Requested By", Value: requester, Inline: true},
							{Name: "Title", Value: title, Inline: true},
						},
						Timestamp: now,
					})
				}
			}
		}

		// 2. Transcode Coach alerts (24h per-destination per-user cooldown).
		if wantTranscodeCoach && bin.AllowInsights {
			if ins := getInsights7d(); ins != nil {
				for _, tip := range ins.TranscodeCoach {
					if tip.TranscodeSessions < 2 {
						continue
					}
					fields := []webhookField{
						{Name: "Member", Value: tip.Username, Inline: true},
						{Name: "Client", Value: tip.ClientName, Inline: true},
						{Name: "Transcodes (7d)", Value: fmt.Sprintf("%d/%d (%.0f%%)", tip.TranscodeSessions, tip.TotalSessions, tip.TranscodePercent), Inline: true},
						{Name: "Primary Cause", Value: tip.ReasonLabel, Inline: false},
						{Name: "Recommendation", Value: tip.Recommendation, Inline: false},
					}
					s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventTranscodeCoach, strconv.Itoa(tip.UserID), 24*time.Hour, webhookMessage{
						Title:       fmt.Sprintf("Repeat Heavy Transcoder: %s", tip.Username),
						Description: fmt.Sprintf("%s triggered %d transcode sessions in %s (%s).", tip.Username, tip.TranscodeSessions, bin.Name, tip.ReasonLabel),
						Color:       0xf59e0b,
						Fields:      fields,
						Timestamp:   now,
					})
				}
			}
		}

		// 3. Historical IP / Device Sprawl sharing alerts (24h cooldown; live simultaneous_multi_ip uses 6h cooldown shared with recordPoolContentionAndAlerts).
		if wantSharing && bin.AllowInsights {
			if ins := getInsights7d(); ins != nil {
				for _, al := range ins.SharingAlerts {
					cd := 24 * time.Hour
					if al.Kind == "simultaneous_multi_ip" {
						cd = 6 * time.Hour
					}
					dedupeKey := fmt.Sprintf("%s:%d", al.Kind, al.UserID)
					fields := []webhookField{
						{Name: "Member", Value: al.Username, Inline: true},
						{Name: "Severity", Value: strings.ToUpper(al.Severity), Inline: true},
					}
					if al.DistinctIPs > 0 {
						fields = append(fields, webhookField{Name: "Distinct IPs", Value: strconv.Itoa(al.DistinctIPs), Inline: true})
					}
					if al.DistinctDevices > 0 {
						fields = append(fields, webhookField{Name: "Distinct Devices", Value: strconv.Itoa(al.DistinctDevices), Inline: true})
					}
					if len(al.SampleIPs) > 0 {
						fields = append(fields, webhookField{Name: "Sample IPs", Value: strings.Join(al.SampleIPs, ", "), Inline: false})
					}
					s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventSharingAlert, dedupeKey, cd, webhookMessage{
						Title:       fmt.Sprintf("%s: %s", al.Title, al.Username),
						Description: al.Detail,
						Color:       0xf97316,
						Fields:      fields,
						Timestamp:   now,
					})
				}
			}
		}

		// 4. Scheduled weekly "Bin Wrapped" digest per destination (async non-blocking, F22).
		if len(dueDigestDests) > 0 && bin.AllowInsights {
			if sc, err := getScope(); err == nil {
				digest := s.buildBinWeeklyDigestFromInsights(st, sc, getInsights7d())
				applyNewThisWeekToDigest(&digest, fetchBinNewThisWeekForDigest(ctx, cl, sc, now))
				msg := digestWebhookMessage(bin, digest, now)
				for _, d := range dueDigestDests {
					s.enqueueWebhookJob(webhookDeliveryJob{
						binID:      bin.ID,
						dest:       d,
						msg:        msg,
						isDigest:   true,
						enqueuedAt: now,
					})
				}
			}
		}
	}
}

func (s *Service) diffPendingRequests(binID string, current map[string]siloclient.MediaRequest) []siloclient.MediaRequest {
	s.whMu.Lock()
	defer s.whMu.Unlock()
	if s.seenPendingReqs == nil {
		s.seenPendingReqs = make(map[string]map[string]bool)
	}
	prev, initialized := s.seenPendingReqs[binID]
	nextSet := make(map[string]bool, len(current))
	var added []siloclient.MediaRequest
	for id, req := range current {
		nextSet[id] = true
		if initialized && !prev[id] {
			added = append(added, req)
		}
	}
	s.seenPendingReqs[binID] = nextSet
	return added
}
