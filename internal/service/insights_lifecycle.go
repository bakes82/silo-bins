package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- Feature 1: Bin Activity & Watch-Time Insights ---

type BinInsightsSummary struct {
	TotalWatchMinutes     float64 `json:"total_watch_minutes"`
	TotalSessions         int     `json:"total_sessions"`
	CompletedSessions     int     `json:"completed_sessions"`
	ActiveViewers         int     `json:"active_viewers"`
	DirectPlaySessions    int     `json:"direct_play_sessions"`
	RemuxSessions         int     `json:"remux_sessions"`
	TranscodeSessions     int     `json:"transcode_sessions"`
	DirectPlayPercent     float64 `json:"direct_play_percent"`
	PeakConcurrentStreams int     `json:"peak_concurrent_streams"`
}

type MemberInsightRow struct {
	UserID            int     `json:"user_id"`
	Username          string  `json:"username"`
	SubGroupName      string  `json:"sub_group_name"`
	WatchMinutes      float64 `json:"watch_minutes"`
	Sessions          int     `json:"sessions"`
	CompletedSessions int     `json:"completed_sessions"`
	DirectSessions    int     `json:"direct_sessions"`
	TranscodeSessions int     `json:"transcode_sessions"`
	TranscodePercent  float64 `json:"transcode_percent"`
	LastWatchedAt     string  `json:"last_watched_at,omitempty"`
	LastTitle         string  `json:"last_title,omitempty"`
}

type TitleInsightRow struct {
	MediaItemID   string  `json:"media_item_id"`
	Title         string  `json:"title"`
	MediaType     string  `json:"media_type"`
	Plays         int     `json:"plays"`
	WatchMinutes  float64 `json:"watch_minutes"`
	UniqueViewers int     `json:"unique_viewers"`
}

type HourlyInsightBucket struct {
	Hour         int     `json:"hour"`
	Sessions     int     `json:"sessions"`
	WatchMinutes float64 `json:"watch_minutes"`
}

type ClientInsightRow struct {
	ClientName        string `json:"client_name"`
	Sessions          int    `json:"sessions"`
	TranscodeSessions int    `json:"transcode_sessions"`
}

type TranscodeCoachTip struct {
	UserID            int     `json:"user_id"`
	Username          string  `json:"username"`
	SubGroupName      string  `json:"sub_group_name"`
	ClientName        string  `json:"client_name"`
	TranscodeSessions int     `json:"transcode_sessions"`
	TotalSessions     int     `json:"total_sessions"`
	TranscodePercent  float64 `json:"transcode_percent"`
	PrimaryReason     string  `json:"primary_reason"`
	ReasonLabel       string  `json:"reason_label"`
	Recommendation    string  `json:"recommendation"`
	SampleTitle       string  `json:"sample_title,omitempty"`
}

type SharingAlert struct {
	UserID          int      `json:"user_id"`
	Username        string   `json:"username"`
	SubGroupName    string   `json:"sub_group_name"`
	Kind            string   `json:"kind"`     // "simultaneous_multi_ip" | "ip_sprawl" | "device_sprawl"
	Severity        string   `json:"severity"` // "high" | "medium"
	Title           string   `json:"title"`
	Detail          string   `json:"detail"`
	DistinctIPs     int      `json:"distinct_ips"`
	DistinctDevices int      `json:"distinct_devices"`
	SampleIPs       []string `json:"sample_ips"`
	SampleDevices   []string `json:"sample_devices"`
	DetectedAt      string   `json:"detected_at"`
}

type BinUpgradeRadarRow struct {
	BinID                     string  `json:"bin_id"`
	BinName                   string  `json:"bin_name"`
	AccessGroupName           string  `json:"access_group_name"`
	MemberCount               int     `json:"member_count"`
	MaxAccounts               int     `json:"max_accounts"`
	GroupMaxStreams           int     `json:"group_max_streams"`
	GroupMaxTranscodes        int     `json:"group_max_transcodes"`
	ActiveStreams             int     `json:"active_streams"`
	ActiveTranscodes          int     `json:"active_transcodes"`
	PeakStreams7d             int     `json:"peak_streams_7d"`
	PeakTranscodes7d          int     `json:"peak_transcodes_7d"`
	StreamSaturationHits7d    int     `json:"stream_saturation_hits_7d"`
	TranscodeSaturationHits7d int     `json:"transcode_saturation_hits_7d"`
	PeakStreamPct             float64 `json:"peak_stream_pct"`
	PeakTranscodePct          float64 `json:"peak_transcode_pct"`
	SeatUtilizationPct        float64 `json:"seat_utilization_pct"`
	Status                    string  `json:"status"` // "hot" | "warm" | "healthy"
	Recommendation            string  `json:"recommendation"`
	LastSaturatedAt           string  `json:"last_saturated_at,omitempty"`
}

type DropOffTitleRow struct {
	MediaItemID      string   `json:"media_item_id"`
	Title            string   `json:"title"`
	MediaType        string   `json:"media_type"`
	EarlyStops       int      `json:"early_stops"`
	TotalPlays       int      `json:"total_plays"`
	AvgCompletionPct float64  `json:"avg_completion_pct"`
	AvgPausedMinutes float64  `json:"avg_paused_minutes"`
	BufferingPlays   int      `json:"buffering_plays"`
	SampleClients    []string `json:"sample_clients"`
}

type RewatchTitleRow struct {
	MediaItemID       string  `json:"media_item_id"`
	Title             string  `json:"title"`
	MediaType         string  `json:"media_type"`
	TotalPlays        int     `json:"total_plays"`
	UniqueViewers     int     `json:"unique_viewers"`
	TopRewatcher      string  `json:"top_rewatcher"`
	TopRewatcherPlays int     `json:"top_rewatcher_plays"`
	TotalWatchMinutes float64 `json:"total_watch_minutes"`
}

type BufferingFrictionRow struct {
	UserID             int     `json:"user_id"`
	Username           string  `json:"username"`
	ClientName         string  `json:"client_name"`
	BufferingSessions  int     `json:"buffering_sessions"`
	HeavyPauseSessions int     `json:"heavy_pause_sessions"`
	TotalPausedMinutes float64 `json:"total_paused_minutes"`
	SampleTitle        string  `json:"sample_title"`
}

type DropOffAnalytics struct {
	EarlyDropOffCount    int                    `json:"early_drop_off_count"`
	EarlyDropOffRate     float64                `json:"early_drop_off_rate"`
	BufferingEventsCount int                    `json:"buffering_events_count"`
	TotalPausedMinutes   float64                `json:"total_paused_minutes"`
	EarlyDropOffs        []DropOffTitleRow      `json:"early_drop_offs"`
	TopRewatched         []RewatchTitleRow      `json:"top_rewatched"`
	BufferingHotspots    []BufferingFrictionRow `json:"buffering_hotspots"`
}

type MemberBandwidthRow struct {
	UserID         int     `json:"user_id"`
	Username       string  `json:"username"`
	SubGroupName   string  `json:"sub_group_name"`
	LocalSessions  int     `json:"local_sessions"`
	RemoteSessions int     `json:"remote_sessions"`
	LocalGB        float64 `json:"local_gb"`
	RemoteGB       float64 `json:"remote_gb"`
	TotalGB        float64 `json:"total_gb"`
	AvgRemoteMbps  float64 `json:"avg_remote_mbps"`
}

type BandwidthBreakdown struct {
	LocalSessions           int                  `json:"local_sessions"`
	RemoteSessions          int                  `json:"remote_sessions"`
	UnknownLocationSessions int                  `json:"unknown_location_sessions"`
	RemotePercent           float64              `json:"remote_percent"`
	EstimatedLocalGB        float64              `json:"estimated_local_gb"`
	EstimatedRemoteGB       float64              `json:"estimated_remote_gb"`
	EstimatedTotalGB        float64              `json:"estimated_total_gb"`
	PeakRemoteMbps          float64              `json:"peak_remote_mbps"`
	Members                 []MemberBandwidthRow `json:"members"`
}

type KilledStreamEntry struct {
	ID             string  `json:"id"`
	Timestamp      string  `json:"timestamp"`
	SessionID      string  `json:"session_id,omitempty"`
	UserID         int     `json:"user_id,omitempty"`
	Username       string  `json:"username"`
	ProfileName    string  `json:"profile_name,omitempty"`
	Title          string  `json:"title,omitempty"`
	ClientName     string  `json:"client_name,omitempty"`
	Source         string  `json:"source"` // "manual_stop" | "time_freeze" | "time_schedule" | "time_quota" | "sign_out_all" | "core_terminated"
	Reason         string  `json:"reason"`
	ActorUsername  string  `json:"actor_username"`
	WatchedMinutes float64 `json:"watched_minutes"`
}

type BinRewindSuperlative struct {
	Badge      string `json:"badge"`
	Username   string `json:"username"`
	ValueLabel string `json:"value_label"`
	Detail     string `json:"detail"`
}

type BinRewindSummary struct {
	RangeLabel           string                 `json:"range_label"`
	TotalHours           float64                `json:"total_hours"`
	TotalPlays           int                    `json:"total_plays"`
	CompletedTitles      int                    `json:"completed_titles"`
	DirectPlayPercent    float64                `json:"direct_play_percent"`
	BusiestDayOfWeek     string                 `json:"busiest_day_of_week"`
	BusiestHourLabel     string                 `json:"busiest_hour_label"`
	LongestBinStreakDays int                    `json:"longest_bin_streak_days"`
	TopTitle             string                 `json:"top_title"`
	TopTitlePlays        int                    `json:"top_title_plays"`
	Superlatives         []BinRewindSuperlative `json:"superlatives"`
}

type MemberRewind struct {
	RangeLabel        string  `json:"range_label"`
	Persona           string  `json:"persona"`
	PersonaDetail     string  `json:"persona_detail"`
	TotalHours        float64 `json:"total_hours"`
	TotalPlays        int     `json:"total_plays"`
	CompletedCount    int     `json:"completed_count"`
	DirectPlayPercent float64 `json:"direct_play_percent"`
	LongestStreakDays int     `json:"longest_streak_days"`
	FavoriteDay       string  `json:"favorite_day"`
	FavoriteHourLabel string  `json:"favorite_hour_label"`
	TopTitle          string  `json:"top_title"`
	TopTitlePlays     int     `json:"top_title_plays"`
	FavoriteClient    string  `json:"favorite_client"`
}

type BinActivityQuery struct {
	Range       string
	UserID      int
	ProfileName string
	Method      string
	Location    string
	Outcome     string
	Query       string
	Limit       int
}

type BinActivityEntry struct {
	SessionID         string   `json:"session_id"`
	UserID            int      `json:"user_id"`
	Username          string   `json:"username"`
	ProfileName       string   `json:"profile_name"`
	SubGroupName      string   `json:"sub_group_name"`
	MediaItemID       string   `json:"media_item_id"`
	Title             string   `json:"title"`
	MediaType         string   `json:"media_type"`
	LibraryName       string   `json:"library_name,omitempty"`
	StartedAt         string   `json:"started_at"`
	EndedAt           string   `json:"ended_at,omitempty"`
	WatchedMinutes    float64  `json:"watched_minutes"`
	DurationMinutes   float64  `json:"duration_minutes"`
	CompletionPercent float64  `json:"completion_percent"`
	PausedMinutes     float64  `json:"paused_minutes"`
	Completed         bool     `json:"completed"`
	IsLive            bool     `json:"is_live"`
	PlayMethod        string   `json:"play_method"`
	EndReason         string   `json:"end_reason,omitempty"`
	KillReason        string   `json:"kill_reason,omitempty"`
	AdaptationReasons []string `json:"adaptation_reasons"`
	ClientName        string   `json:"client_name"`
	DevicePlatform    string   `json:"device_platform,omitempty"`
	DeviceNickname    string   `json:"device_nickname,omitempty"`
	DeviceCategory    string   `json:"device_category,omitempty"`
	ClientIP          string   `json:"client_ip,omitempty"`
	StreamLocation    string   `json:"stream_location,omitempty"`
	SourceVideoCodec  string   `json:"source_video_codec,omitempty"`
	SourceResolution  string   `json:"source_resolution,omitempty"`
	TargetResolution  string   `json:"target_resolution,omitempty"`
	EstimatedMB       float64  `json:"estimated_mb"`
}

type BinActivityView struct {
	Range            string             `json:"range"`
	TotalMatched     int                `json:"total_matched"`
	Items            []BinActivityEntry `json:"items"`
	Incomplete       bool               `json:"incomplete,omitempty"`
	IncompleteReason string             `json:"incomplete_reason,omitempty"`
}

type BingeSessionRecord struct {
	UserID            int      `json:"user_id"`
	Username          string   `json:"username"`
	SeriesTitle       string   `json:"series_title"`
	EpisodesInARow    int      `json:"episodes_in_a_row"`
	TotalWatchMinutes float64  `json:"total_watch_minutes"`
	StartedAt         string   `json:"started_at"`
	EndedAt           string   `json:"ended_at"`
	EpisodeTitles     []string `json:"episode_titles"`
}

type PopularMediaRecord struct {
	MediaItemID   string  `json:"media_item_id"`
	Title         string  `json:"title"`
	SeriesTitle   string  `json:"series_title,omitempty"`
	MediaType     string  `json:"media_type"` // "series" | "movie" | "episode"
	Plays         int     `json:"plays"`
	UniqueViewers int     `json:"unique_viewers"`
	WatchMinutes  float64 `json:"watch_minutes"`
}

type MemberRecordHighlight struct {
	UserID            int     `json:"user_id"`
	Username          string  `json:"username"`
	SubGroupName      string  `json:"sub_group_name"`
	Streams           int     `json:"streams"`
	WatchMinutes      float64 `json:"watch_minutes"`
	DirectPlayPercent float64 `json:"direct_play_percent"`
}

type MarathonDayRecord struct {
	UserID       int     `json:"user_id"`
	Username     string  `json:"username"`
	Date         string  `json:"date"`
	WatchMinutes float64 `json:"watch_minutes"`
	Plays        int     `json:"plays"`
}

type PeakConcurrencyRecord struct {
	ConcurrentStreams int      `json:"concurrent_streams"`
	At                string   `json:"at"`
	ActiveUsernames   []string `json:"active_usernames"`
}

type BinInsightRecords struct {
	LongestBinges            []BingeSessionRecord   `json:"longest_binges"`
	MostPopularSeries        []PopularMediaRecord   `json:"most_popular_series"`
	MostPopularMovies        []PopularMediaRecord   `json:"most_popular_movies"`
	MostPopularEpisodes      []PopularMediaRecord   `json:"most_popular_episodes"`
	MostStreamsMember        *MemberRecordHighlight `json:"most_streams_member,omitempty"`
	MostWatchTimeMember      *MemberRecordHighlight `json:"most_watch_time_member,omitempty"`
	LongestSingleDay         *MarathonDayRecord     `json:"longest_single_day,omitempty"`
	PeakConcurrency          *PeakConcurrencyRecord `json:"peak_concurrency,omitempty"`
	MostPopularPlatform      string                 `json:"most_popular_platform,omitempty"`
	MostPopularPlatformPlays int                    `json:"most_popular_platform_plays,omitempty"`
	AvgSessionMinutes        float64                `json:"avg_session_minutes"`
	AvgDailyStreams          float64                `json:"avg_daily_streams"`
	LateNightSessions        int                    `json:"late_night_sessions"`
}

type BinInsightsView struct {
	Range            string                `json:"range"`
	GeneratedAt      string                `json:"generated_at"`
	Incomplete       bool                  `json:"incomplete,omitempty"`
	IncompleteReason string                `json:"incomplete_reason,omitempty"`
	Summary          BinInsightsSummary    `json:"summary"`
	Members        []MemberInsightRow    `json:"members"`
	TopTitles      []TitleInsightRow     `json:"top_titles"`
	HourlyActivity []HourlyInsightBucket `json:"hourly_activity"`
	Clients        []ClientInsightRow    `json:"clients"`
	TranscodeCoach []TranscodeCoachTip   `json:"transcode_coach"`
	SharingAlerts  []SharingAlert        `json:"sharing_alerts"`
	DropOffs       DropOffAnalytics      `json:"drop_off_analytics"`
	Bandwidth      BandwidthBreakdown    `json:"bandwidth"`
	KilledStreams  []KilledStreamEntry   `json:"killed_streams"`
	Rewind         BinRewindSummary      `json:"rewind"`
	Records        BinInsightRecords     `json:"records"`
}

type insightEvent struct {
	sessionID         string
	userID            int
	username          string
	profileName       string
	mediaItemID       string
	title             string
	seriesTitle       string
	episodeLabel      string
	mediaType         string
	libraryName       string
	playMethod        string // "direct" | "remux" | "transcode"
	completed         bool
	endReason         string
	clientName        string
	clientIP          string
	deviceID          string
	devicePlatform    string
	streamLocation    string // "local" | "remote" | ""
	adaptationReasons []string
	videoDecision     string
	audioDecision     string
	sourceVideoCodec  string
	sourceResolution  string
	targetResolution  string
	sourceBitrateKbps int
	targetBitrateKbps int
	isLive            bool
	startedAt         time.Time
	endedAt           time.Time
	watchedSec        float64
	durationSec       float64
	pausedSec         float64
}

func derefTrim(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func normalizeStreamLocation(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "local":
		return "local"
	case "remote":
		return "remote"
	default:
		return ""
	}
}

func parseInsightsRange(rangeParam string, now time.Time) (normalized, label string, since time.Time) {
	switch strings.ToLower(strings.TrimSpace(rangeParam)) {
	case "today":
		return "today", "Today", time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	case "30d":
		return "30d", "Last 30 Days", now.Add(-30 * 24 * time.Hour)
	case "90d":
		return "90d", "Last 90 Days", now.Add(-90 * 24 * time.Hour)
	default:
		return "7d", "Last 7 Days", now.Add(-7 * 24 * time.Hour)
	}
}

func bitrateFromResolution(res string) (int, bool) {
	r := strings.ToLower(strings.TrimSpace(res))
	switch {
	case strings.Contains(r, "2160") || strings.Contains(r, "4k"):
		return 22000, true
	case strings.Contains(r, "1440"):
		return 12000, true
	case strings.Contains(r, "1080"):
		return 7500, true
	case strings.Contains(r, "720"):
		return 3800, true
	case strings.Contains(r, "480") || r == "sd":
		return 1800, true
	default:
		return 0, false
	}
}

func estimateBitrateKbpsFromFields(playMethod string, targetBitrateKbps, sourceBitrateKbps int, targetRes, sourceRes string) int {
	if playMethod == "transcode" {
		if targetBitrateKbps > 0 {
			return targetBitrateKbps
		}
		if kbps, ok := bitrateFromResolution(targetRes); ok {
			return kbps
		}
	}
	if sourceBitrateKbps > 0 {
		return sourceBitrateKbps
	}
	if kbps, ok := bitrateFromResolution(sourceRes); ok {
		return kbps
	}
	if kbps, ok := bitrateFromResolution(targetRes); ok {
		return kbps
	}
	return 6000
}

func estimateBitrateKbps(h siloclient.PlaybackHistoryEntry) int {
	return estimateBitrateKbpsFromFields(
		h.NormalizedPlayMethod(),
		derefInt(h.TargetBitrateKbps),
		derefInt(h.SourceBitrateKbps),
		derefTrim(h.TargetResolution),
		derefTrim(h.SourceResolution),
	)
}

func estimateEventBitrateKbps(ev insightEvent) int {
	return estimateBitrateKbpsFromFields(
		ev.playMethod,
		ev.targetBitrateKbps,
		ev.sourceBitrateKbps,
		ev.targetResolution,
		ev.sourceResolution,
	)
}

func estimatedBytesForEvent(ev insightEvent) float64 {
	if ev.watchedSec <= 0 {
		return 0
	}
	kbps := estimateEventBitrateKbps(ev)
	return float64(kbps) * 1000.0 / 8.0 * ev.watchedSec
}

func roundGB(bytes float64) float64 {
	if bytes <= 0 {
		return 0
	}
	return math.Round((bytes/1e9)*100) / 100
}

func roundMB(bytes float64) float64 {
	if bytes <= 0 {
		return 0
	}
	return math.Round((bytes/1e6)*10) / 10
}

func roundOneDecimal(v float64) float64 {
	if v <= 0 {
		return 0
	}
	return math.Round(v*10) / 10
}

func isEarlyDropOff(ev insightEvent) bool {
	if ev.isLive || ev.completed {
		return false
	}
	if ev.durationSec < 300 || ev.watchedSec < 30 {
		return false
	}
	return (ev.watchedSec / ev.durationSec) < 0.20
}

func hasBufferingReason(reasons []string) bool {
	for _, r := range reasons {
		if strings.Contains(strings.ToLower(strings.TrimSpace(r)), "buffering") {
			return true
		}
	}
	return false
}

func formatHourLabel(hour int) string {
	h := hour % 24
	if h < 0 {
		h += 24
	}
	switch {
	case h == 0:
		return "12:00 AM"
	case h < 12:
		return fmt.Sprintf("%d:00 AM", h)
	case h == 12:
		return "12:00 PM"
	default:
		return fmt.Sprintf("%d:00 PM", h-12)
	}
}

func isNightOwlTime(t time.Time) bool {
	h := t.UTC().Hour()
	return h >= 22 || h <= 4
}

func computeLongestStreakDays(events []insightEvent) int {
	if len(events) == 0 {
		return 0
	}
	daySet := make(map[time.Time]bool)
	for _, ev := range events {
		ref := ev.startedAt
		if ref.IsZero() {
			ref = ev.endedAt
		}
		if ref.IsZero() {
			continue
		}
		u := ref.UTC()
		day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
		daySet[day] = true
	}
	if len(daySet) == 0 {
		return 0
	}
	days := make([]time.Time, 0, len(daySet))
	for d := range daySet {
		days = append(days, d)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	best, cur := 1, 1
	for i := 1; i < len(days); i++ {
		if days[i].Sub(days[i-1]) == 24*time.Hour {
			cur++
			if cur > best {
				best = cur
			}
		} else {
			cur = 1
		}
	}
	return best
}

type sweepPoint struct {
	at    time.Time
	delta int
}

func roundPercent(part, total int) float64 {
	if total <= 0 || part <= 0 {
		return 0
	}
	return math.Round((float64(part)/float64(total))*1000) / 10
}

func normalizeLivePlayMethod(sess siloclient.PlaybackSession) string {
	if strings.EqualFold(strings.TrimSpace(sess.VideoDecision), "transcode") {
		return "transcode"
	}
	m := strings.ToLower(strings.TrimSpace(sess.EffectivePlayMethod))
	if m == "" {
		m = strings.ToLower(strings.TrimSpace(sess.PlayMethod))
	}
	switch m {
	case "transcode":
		return "transcode"
	case "remux", "direct_stream":
		return "remux"
	default:
		return "direct"
	}
}

func historyClientLabel(h siloclient.PlaybackHistoryEntry) string {
	if h.ClientName != nil && strings.TrimSpace(*h.ClientName) != "" {
		return strings.TrimSpace(*h.ClientName)
	}
	if h.DevicePlatform != nil && strings.TrimSpace(*h.DevicePlatform) != "" {
		return strings.TrimSpace(*h.DevicePlatform)
	}
	return "Unknown Client"
}

func computePeakConcurrent(events []insightEvent, since time.Time) int {
	points := make([]sweepPoint, 0, len(events)*2)
	for _, ev := range events {
		start := ev.startedAt
		end := ev.endedAt
		durSec := ev.watchedSec
		if durSec < 1 {
			durSec = 1
		}
		if start.IsZero() && !end.IsZero() {
			start = end.Add(-time.Duration(durSec) * time.Second)
		}
		if end.IsZero() && !start.IsZero() {
			end = start.Add(time.Duration(durSec) * time.Second)
		}
		if start.IsZero() && end.IsZero() {
			continue
		}
		if !since.IsZero() && start.Before(since) {
			start = since
		}
		if !end.After(start) {
			end = start.Add(time.Second)
		}
		points = append(points,
			sweepPoint{at: start, delta: 1},
			sweepPoint{at: end, delta: -1},
		)
	}
	if len(points) == 0 {
		if len(events) > 0 {
			return 1
		}
		return 0
	}
	sort.Slice(points, func(i, j int) bool {
		if points[i].at.Equal(points[j].at) {
			// Process stream ends (-1) before new starts (+1) at the same timestamp.
			return points[i].delta < points[j].delta
		}
		return points[i].at.Before(points[j].at)
	})
	cur, peak := 0, 0
	for _, pt := range points {
		cur += pt.delta
		if cur > peak {
			peak = cur
		}
	}
	if peak == 0 && len(events) > 0 {
		return 1
	}
	return peak
}

func (s *Service) GetBinInsights(ctx context.Context, binID, rangeParam string, viewer Viewer) (BinInsightsView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinInsightsView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowInsights {
		return BinInsightsView{}, errForbidden("Activity & Insights is disabled for this Bin.")
	}
	return s.buildBinInsightsWithScope(ctx, st, cl, scope, rangeParam)
}

func liveSessionWatchedSeconds(sess siloclient.PlaybackSession, startedAt time.Time, startErr error, since, now time.Time) float64 {
	var watchedSec float64
	if startErr == nil {
		if startedAt.Before(now) {
			watchedSec = now.Sub(startedAt).Seconds()
			if !since.IsZero() {
				if maxRangeSec := now.Sub(since).Seconds(); maxRangeSec > 0 && watchedSec > maxRangeSec {
					watchedSec = maxRangeSec
				}
			}
			if watchedSec > 16*3600 {
				watchedSec = 16 * 3600
			}
		}
	} else if sess.PositionSeconds > 0 {
		watchedSec = sess.PositionSeconds
	}
	if sess.IsPaused && sess.PositionSeconds > 0 && watchedSec > sess.PositionSeconds {
		watchedSec = sess.PositionSeconds
	}
	if sess.FileDuration > 0 && watchedSec > sess.FileDuration {
		watchedSec = sess.FileDuration
	}
	if watchedSec < 0 {
		watchedSec = 0
	}
	return watchedSec
}

func formatEpisodeLabel(seasonNum, episodeNum *int, mediaTitle string) string {
	mt := strings.TrimSpace(mediaTitle)
	if seasonNum != nil && episodeNum != nil && *seasonNum >= 0 && *episodeNum > 0 {
		code := fmt.Sprintf("S%02dE%02d", *seasonNum, *episodeNum)
		if mt != "" {
			return code + " — " + mt
		}
		return code
	}
	return mt
}

func (s *Service) collectBinInsightEvents(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	filterUserID int,
	since, now time.Time,
) ([]insightEvent, bool, string, error) {
	var history []siloclient.PlaybackHistoryEntry
	incomplete := false
	incompleteReason := ""

	// F14: Scope playback-history queries per Bin member instead of a global
	// server-wide unfiltered scan so unrelated server traffic cannot crowd out
	// this Bin's history records.
	if filterUserID > 0 {
		h, err := cl.ListPlaybackHistory(ctx, filterUserID, "", since)
		if err != nil {
			if siloclient.IsPaginationIncomplete(err) {
				incomplete = true
				incompleteReason = err.Error()
			} else {
				return nil, false, "", err
			}
		}
		for _, entry := range h {
			if entry.NumericUserID() == filterUserID {
				history = append(history, entry)
			}
		}
	} else {
		seenSession := make(map[string]bool)
		for _, m := range scope.members {
			uid := m.NumericID()
			h, err := cl.ListPlaybackHistory(ctx, uid, "", since)
			if err != nil {
				if siloclient.IsPaginationIncomplete(err) {
					incomplete = true
					if incompleteReason == "" {
						incompleteReason = err.Error()
					}
				} else {
					return nil, false, "", err
				}
			}
			for _, entry := range h {
				if entry.NumericUserID() != uid {
					continue
				}
				if entry.SessionID != "" {
					if seenSession[entry.SessionID] {
						continue
					}
					seenSession[entry.SessionID] = true
				}
				history = append(history, entry)
			}
		}
	}

	liveSessions, _, sessErr := s.listSessionsByScope(ctx, cl)
	if sessErr != nil && siloclient.IsPaginationIncomplete(sessErr) {
		incomplete = true
		if incompleteReason == "" {
			incompleteReason = sessErr.Error()
		}
	}

	events := make([]insightEvent, 0, len(history))
	historySessionIDs := make(map[string]bool, len(history))

	for _, h := range history {
		uid := h.NumericUserID()
		if !scope.memberIDSet[uid] {
			continue
		}
		if filterUserID > 0 && uid != filterUserID {
			continue
		}
		startedAt, startErr := parseRFC3339Time(h.StartedAt)
		endedAt, endErr := parseRFC3339Time(h.EndedAt)
		if endErr == nil && endedAt.Before(since) {
			continue
		}
		if endErr != nil && startErr == nil && startedAt.Before(since) {
			continue
		}
		watchedSec := h.WatchedSeconds()
		if startErr == nil && endErr == nil && startedAt.Before(since) && endedAt.After(since) {
			if span := endedAt.Sub(since).Seconds(); span < watchedSec {
				watchedSec = math.Max(0, span)
			}
		}
		if h.SessionID != "" {
			historySessionIDs[h.SessionID] = true
		}
		username := strings.TrimSpace(h.Username)
		if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
			username = m.Username
		}
		profileName := strings.TrimSpace(h.ProfileName)
		if profileName == "" {
			profileName = username
		}
		events = append(events, insightEvent{
			sessionID:         strings.TrimSpace(h.SessionID),
			userID:            uid,
			username:          username,
			profileName:       profileName,
			mediaItemID:       strings.TrimSpace(h.MediaItemID),
			title:             h.DisplayTitle(),
			seriesTitle:       strings.TrimSpace(h.SeriesTitle),
			episodeLabel:      formatEpisodeLabel(h.SeasonNumber, h.EpisodeNumber, h.MediaTitle),
			mediaType:         strings.TrimSpace(h.MediaType),
			libraryName:       derefTrim(h.LibraryName),
			playMethod:        h.NormalizedPlayMethod(),
			completed:         h.Completed,
			endReason:         derefTrim(h.EndReason),
			clientName:        historyClientLabel(h),
			clientIP:          derefTrim(h.ClientIP),
			deviceID:          derefTrim(h.DeviceID),
			devicePlatform:    derefTrim(h.DevicePlatform),
			streamLocation:    normalizeStreamLocation(derefTrim(h.StreamLocation)),
			adaptationReasons: h.AdaptationReasons,
			videoDecision:     derefTrim(h.VideoDecision),
			audioDecision:     derefTrim(h.AudioDecision),
			sourceVideoCodec:  derefTrim(h.SourceVideoCodec),
			sourceResolution:  derefTrim(h.SourceResolution),
			targetResolution:  derefTrim(h.TargetResolution),
			sourceBitrateKbps: derefInt(h.SourceBitrateKbps),
			targetBitrateKbps: derefInt(h.TargetBitrateKbps),
			isLive:            false,
			startedAt:         startedAt.UTC(),
			endedAt:           endedAt.UTC(),
			watchedSec:        watchedSec,
			durationSec:       math.Max(0, derefFloat(h.DurationSeconds)),
			pausedSec:         math.Max(0, derefFloat(h.PausedSeconds)),
		})
	}

	if sessErr == nil || siloclient.IsPaginationIncomplete(sessErr) {
		for _, sess := range liveSessions {
			uid := sess.NumericUserID()
			if !scope.memberIDSet[uid] {
				continue
			}
			if filterUserID > 0 && uid != filterUserID {
				continue
			}
			if sess.SessionID != "" && historySessionIDs[sess.SessionID] {
				continue
			}
			startedAt, startErr := parseRFC3339Time(sess.StartedAt)
			if startErr == nil {
				startedAt = startedAt.UTC()
			} else {
				startedAt = now
			}
			watchedSec := liveSessionWatchedSeconds(sess, startedAt, startErr, since, now)
			clientName := strings.TrimSpace(sess.ClientName)
			if clientName == "" {
				clientName = "Unknown Client"
			}
			username := strings.TrimSpace(sess.Username)
			if m, ok := scope.memberByID[uid]; ok && strings.TrimSpace(m.Username) != "" {
				username = m.Username
			}
			profileName := strings.TrimSpace(sess.ProfileName)
			if profileName == "" {
				profileName = username
			}
			events = append(events, insightEvent{
				sessionID:         strings.TrimSpace(sess.SessionID),
				userID:            uid,
				username:          username,
				profileName:       profileName,
				mediaItemID:       strings.TrimSpace(sess.MediaItemID),
				title:             sess.DisplayTitle(),
				seriesTitle:       strings.TrimSpace(sess.SeriesTitle),
				episodeLabel:      formatEpisodeLabel(sess.SeasonNumber, sess.EpisodeNumber, sess.MediaTitle),
				mediaType:         strings.TrimSpace(sess.MediaType),
				playMethod:        normalizeLivePlayMethod(sess),
				completed:         false,
				clientName:        clientName,
				clientIP:          strings.TrimSpace(sess.ClientIP),
				deviceID:          strings.TrimSpace(sess.DeviceID),
				devicePlatform:    strings.TrimSpace(sess.DevicePlatform),
				streamLocation:    normalizeStreamLocation(sess.StreamLocation),
				adaptationReasons: sess.AdaptationReasons,
				videoDecision:     strings.TrimSpace(sess.VideoDecision),
				audioDecision:     strings.TrimSpace(sess.AudioDecision),
				sourceVideoCodec:  strings.TrimSpace(sess.SourceVideoCodec),
				sourceResolution:  strings.TrimSpace(sess.SourceVideoResolution),
				targetResolution:  strings.TrimSpace(sess.TargetResolution),
				sourceBitrateKbps: derefInt(sess.SourceBitrateKbps),
				targetBitrateKbps: derefInt(sess.TargetBitrateKbps),
				isLive:            true,
				startedAt:         startedAt,
				endedAt:           now,
				watchedSec:        watchedSec,
				durationSec:       math.Max(0, sess.FileDuration),
			})
		}
	}

	return events, incomplete, incompleteReason, nil
}

func (s *Service) buildBinInsightsWithScope(ctx context.Context, st *store.Store, cl *siloclient.Client, scope *binScope, rangeParam string) (BinInsightsView, error) {
	now := s.now().UTC()
	normalizedRange, rangeLabel, since := parseInsightsRange(rangeParam, now)

	events, incomplete, incompleteReason, err := s.collectBinInsightEvents(ctx, cl, scope, 0, since, now)
	if err != nil {
		return BinInsightsView{}, err
	}

	type memberAccum struct {
		row      MemberInsightRow
		watchSec float64
		lastAt   time.Time
	}
	memberMap := make(map[int]*memberAccum, len(scope.members))
	for _, m := range scope.members {
		uid := m.NumericID()
		grp := scope.groupByID[m.NumericGroupID()]
		memberMap[uid] = &memberAccum{
			row: MemberInsightRow{
				UserID:       uid,
				Username:     m.Username,
				SubGroupName: grp.Name,
			},
		}
	}

	type titleAccum struct {
		mediaItemID string
		title       string
		mediaType   string
		plays       int
		watchSec    float64
		viewers     map[int]bool
	}
	titleMap := make(map[string]*titleAccum)

	type clientAccum struct {
		name              string
		sessions          int
		transcodeSessions int
	}
	clientMap := make(map[string]*clientAccum)

	hourSessions := make([]int, 24)
	hourSec := make([]float64, 24)

	var totalWatchSec float64
	activeViewerSet := make(map[int]bool)
	summary := BinInsightsSummary{}

	for _, ev := range events {
		summary.TotalSessions++
		totalWatchSec += ev.watchedSec
		if ev.completed {
			summary.CompletedSessions++
		}
		activeViewerSet[ev.userID] = true

		switch ev.playMethod {
		case "transcode":
			summary.TranscodeSessions++
		case "remux":
			summary.RemuxSessions++
		default:
			summary.DirectPlaySessions++
		}

		// Per-member aggregation.
		if ma, ok := memberMap[ev.userID]; ok {
			ma.watchSec += ev.watchedSec
			ma.row.Sessions++
			if ev.completed {
				ma.row.CompletedSessions++
			}
			switch ev.playMethod {
			case "transcode":
				ma.row.TranscodeSessions++
			case "direct":
				ma.row.DirectSessions++
			}
			refAt := ev.endedAt
			if refAt.IsZero() {
				refAt = ev.startedAt
			}
			if !refAt.IsZero() && (ma.lastAt.IsZero() || refAt.After(ma.lastAt)) {
				ma.lastAt = refAt
				ma.row.LastWatchedAt = refAt.UTC().Format(time.RFC3339)
				ma.row.LastTitle = ev.title
			}
		}

		// Top titles aggregation.
		if ev.title != "" || ev.mediaItemID != "" {
			tKey := ev.mediaItemID
			if tKey == "" {
				tKey = strings.ToLower(ev.title) + "|" + strings.ToLower(ev.mediaType)
			}
			ta, ok := titleMap[tKey]
			if !ok {
				display := ev.title
				if display == "" {
					display = ev.mediaItemID
				}
				ta = &titleAccum{
					mediaItemID: ev.mediaItemID,
					title:       display,
					mediaType:   ev.mediaType,
					viewers:     make(map[int]bool),
				}
				titleMap[tKey] = ta
			}
			ta.plays++
			ta.watchSec += ev.watchedSec
			ta.viewers[ev.userID] = true
		}

		// Hourly bucket (0..23 UTC).
		bucketAt := ev.startedAt
		if bucketAt.IsZero() {
			bucketAt = ev.endedAt
		}
		if bucketAt.IsZero() {
			bucketAt = now
		}
		h := bucketAt.UTC().Hour()
		hourSessions[h]++
		hourSec[h] += ev.watchedSec

		// Client breakdown.
		cName := ev.clientName
		if cName == "" {
			cName = "Unknown Client"
		}
		ca, ok := clientMap[cName]
		if !ok {
			ca = &clientAccum{name: cName}
			clientMap[cName] = ca
		}
		ca.sessions++
		if ev.playMethod == "transcode" {
			ca.transcodeSessions++
		}
	}

	summary.TotalWatchMinutes = roundMinutes(totalWatchSec)
	summary.ActiveViewers = len(activeViewerSet)
	summary.DirectPlayPercent = roundPercent(summary.DirectPlaySessions, summary.TotalSessions)
	summary.PeakConcurrentStreams = computePeakConcurrent(events, since)

	// Build sorted members list (all Bin members included).
	members := make([]MemberInsightRow, 0, len(memberMap))
	for _, ma := range memberMap {
		ma.row.WatchMinutes = roundMinutes(ma.watchSec)
		ma.row.TranscodePercent = roundPercent(ma.row.TranscodeSessions, ma.row.Sessions)
		members = append(members, ma.row)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].WatchMinutes != members[j].WatchMinutes {
			return members[i].WatchMinutes > members[j].WatchMinutes
		}
		if members[i].Sessions != members[j].Sessions {
			return members[i].Sessions > members[j].Sessions
		}
		return strings.ToLower(members[i].Username) < strings.ToLower(members[j].Username)
	})

	// Build top 12 titles.
	topTitles := make([]TitleInsightRow, 0, len(titleMap))
	for _, ta := range titleMap {
		topTitles = append(topTitles, TitleInsightRow{
			MediaItemID:   ta.mediaItemID,
			Title:         ta.title,
			MediaType:     ta.mediaType,
			Plays:         ta.plays,
			WatchMinutes:  roundMinutes(ta.watchSec),
			UniqueViewers: len(ta.viewers),
		})
	}
	sort.Slice(topTitles, func(i, j int) bool {
		if topTitles[i].Plays != topTitles[j].Plays {
			return topTitles[i].Plays > topTitles[j].Plays
		}
		if topTitles[i].WatchMinutes != topTitles[j].WatchMinutes {
			return topTitles[i].WatchMinutes > topTitles[j].WatchMinutes
		}
		return strings.ToLower(topTitles[i].Title) < strings.ToLower(topTitles[j].Title)
	})
	if len(topTitles) > 12 {
		topTitles = topTitles[:12]
	}

	// Always 24 hourly buckets (0..23).
	hourly := make([]HourlyInsightBucket, 24)
	for h := 0; h < 24; h++ {
		hourly[h] = HourlyInsightBucket{
			Hour:         h,
			Sessions:     hourSessions[h],
			WatchMinutes: roundMinutes(hourSec[h]),
		}
	}

	// Build top 10 clients.
	clients := make([]ClientInsightRow, 0, len(clientMap))
	for _, ca := range clientMap {
		clients = append(clients, ClientInsightRow{
			ClientName:        ca.name,
			Sessions:          ca.sessions,
			TranscodeSessions: ca.transcodeSessions,
		})
	}
	sort.Slice(clients, func(i, j int) bool {
		if clients[i].Sessions != clients[j].Sessions {
			return clients[i].Sessions > clients[j].Sessions
		}
		return strings.ToLower(clients[i].ClientName) < strings.ToLower(clients[j].ClientName)
	})
	if len(clients) > 10 {
		clients = clients[:10]
	}

	transcodeCoach := buildTranscodeCoachTips(events, scope)
	sharingAlerts := buildSharingAlerts(events, scope, now)
	dropOffs := buildDropOffAnalytics(events, scope)
	bandwidth := buildBandwidthBreakdown(events, scope, since)
	killedStreams, _ := buildKilledStreams(st, scope, events, since, now)
	rewind := buildBinRewindSummary(rangeLabel, events, summary, topTitles, bandwidth, scope)
	records := buildBinInsightRecords(events, members, scope, normalizedRange, since, now)

	return BinInsightsView{
		Range:            normalizedRange,
		GeneratedAt:      now.Format(time.RFC3339),
		Incomplete:       incomplete,
		IncompleteReason: incompleteReason,
		Summary:          summary,
		Members:        members,
		TopTitles:      topTitles,
		HourlyActivity: hourly,
		Clients:        clients,
		TranscodeCoach: transcodeCoach,
		SharingAlerts:  sharingAlerts,
		DropOffs:       dropOffs,
		Bandwidth:      bandwidth,
		KilledStreams:  killedStreams,
		Rewind:         rewind,
		Records:        records,
	}, nil
}

// --- Deep Insights: Records & Leaderboards ---

func insightsRangeDays(normalizedRange string) int {
	switch normalizedRange {
	case "today":
		return 1
	case "30d":
		return 30
	case "90d":
		return 90
	default:
		return 7
	}
}

func buildBinInsightRecords(
	events []insightEvent,
	members []MemberInsightRow,
	scope *binScope,
	normalizedRange string,
	since, now time.Time,
) BinInsightRecords {
	rec := BinInsightRecords{
		LongestBinges:       []BingeSessionRecord{},
		MostPopularSeries:   []PopularMediaRecord{},
		MostPopularMovies:   []PopularMediaRecord{},
		MostPopularEpisodes: []PopularMediaRecord{},
	}

	// Member highlights (Most Streams & Most Watch Time).
	var topStreams *MemberInsightRow
	var topWatch *MemberInsightRow
	for i := range members {
		m := &members[i]
		if m.Sessions > 0 {
			if topStreams == nil ||
				m.Sessions > topStreams.Sessions ||
				(m.Sessions == topStreams.Sessions && m.WatchMinutes > topStreams.WatchMinutes) ||
				(m.Sessions == topStreams.Sessions && m.WatchMinutes == topStreams.WatchMinutes && strings.ToLower(m.Username) < strings.ToLower(topStreams.Username)) {
				topStreams = m
			}
		}
		if m.WatchMinutes > 0 {
			if topWatch == nil ||
				m.WatchMinutes > topWatch.WatchMinutes ||
				(m.WatchMinutes == topWatch.WatchMinutes && m.Sessions > topWatch.Sessions) ||
				(m.WatchMinutes == topWatch.WatchMinutes && m.Sessions == topWatch.Sessions && strings.ToLower(m.Username) < strings.ToLower(topWatch.Username)) {
				topWatch = m
			}
		}
	}
	if topStreams != nil {
		rec.MostStreamsMember = &MemberRecordHighlight{
			UserID:            topStreams.UserID,
			Username:          topStreams.Username,
			SubGroupName:      topStreams.SubGroupName,
			Streams:           topStreams.Sessions,
			WatchMinutes:      topStreams.WatchMinutes,
			DirectPlayPercent: roundPercent(topStreams.DirectSessions, topStreams.Sessions),
		}
	}
	if topWatch != nil {
		rec.MostWatchTimeMember = &MemberRecordHighlight{
			UserID:            topWatch.UserID,
			Username:          topWatch.Username,
			SubGroupName:      topWatch.SubGroupName,
			Streams:           topWatch.Sessions,
			WatchMinutes:      topWatch.WatchMinutes,
			DirectPlayPercent: roundPercent(topWatch.DirectSessions, topWatch.Sessions),
		}
	}

	if len(events) == 0 {
		return rec
	}

	resolveUsername := func(ev insightEvent) string {
		if scope != nil {
			if m, ok := scope.memberByID[ev.userID]; ok && strings.TrimSpace(m.Username) != "" {
				return m.Username
			}
		}
		if strings.TrimSpace(ev.username) != "" {
			return strings.TrimSpace(ev.username)
		}
		return fmt.Sprintf("User #%d", ev.userID)
	}

	type bingeGroupKey struct {
		userID         int
		profileName    string
		normSeriesName string
	}
	type bingeEpisodeItem struct {
		ev    insightEvent
		start time.Time
		end   time.Time
		label string
	}
	bingeGroups := make(map[bingeGroupKey][]bingeEpisodeItem)

	type mediaAccum struct {
		mediaItemID string
		title       string
		seriesTitle string
		mediaType   string
		plays       int
		viewers     map[int]bool
		watchSec    float64
	}
	seriesMap := make(map[string]*mediaAccum)
	movieMap := make(map[string]*mediaAccum)
	episodeMap := make(map[string]*mediaAccum)

	type dayKey struct {
		userID int
		date   string
	}
	type dayAccum struct {
		userID   int
		username string
		date     string
		watchSec float64
		plays    int
	}
	dayMap := make(map[dayKey]*dayAccum)

	type platformAccum struct {
		label string
		plays int
	}
	platformMap := make(map[string]*platformAccum)

	type concSweepPoint struct {
		at       time.Time
		delta    int
		username string
	}
	concPoints := make([]concSweepPoint, 0, len(events)*2)

	var totalWatchSec float64
	for _, ev := range events {
		totalWatchSec += ev.watchedSec
		uname := resolveUsername(ev)

		// Late-night sessions: 00:00–04:59 UTC.
		refAt := ev.startedAt
		if refAt.IsZero() {
			refAt = ev.endedAt
		}
		if !refAt.IsZero() {
			u := refAt.UTC()
			if h := u.Hour(); h >= 0 && h <= 4 {
				rec.LateNightSessions++
			}
			dateStr := u.Format("2006-01-02")
			dk := dayKey{userID: ev.userID, date: dateStr}
			da, ok := dayMap[dk]
			if !ok {
				da = &dayAccum{userID: ev.userID, username: uname, date: dateStr}
				dayMap[dk] = da
			}
			da.watchSec += ev.watchedSec
			da.plays++
		}

		// Platform popularity (prefer devicePlatform, fallback to clientName).
		plat := strings.TrimSpace(ev.devicePlatform)
		if plat == "" {
			plat = strings.TrimSpace(ev.clientName)
		}
		if plat != "" {
			pKey := strings.ToLower(plat)
			pa, ok := platformMap[pKey]
			if !ok {
				pa = &platformAccum{label: plat}
				platformMap[pKey] = pa
			}
			pa.plays++
		}

		// Concurrency sweep points.
		if start, end, ok := eventInterval(ev); ok {
			if !since.IsZero() && start.Before(since) {
				start = since
			}
			if !end.After(start) {
				end = start.Add(time.Second)
			}
			concPoints = append(concPoints,
				concSweepPoint{at: start, delta: 1, username: uname},
				concSweepPoint{at: end, delta: -1, username: uname},
			)
		}

		mt := strings.ToLower(strings.TrimSpace(ev.mediaType))
		switch mt {
		case "episode":
			stTitle := strings.TrimSpace(ev.seriesTitle)
			if stTitle != "" {
				normSeries := strings.ToLower(stTitle)
				sa, ok := seriesMap[normSeries]
				if !ok {
					sa = &mediaAccum{
						title:     stTitle,
						mediaType: "series",
						viewers:   make(map[int]bool),
					}
					seriesMap[normSeries] = sa
				}
				sa.plays++
				sa.viewers[ev.userID] = true
				sa.watchSec += ev.watchedSec

				if ev.watchedSec >= 180 {
					if start, end, ok := eventInterval(ev); ok {
						epLabel := strings.TrimSpace(ev.episodeLabel)
						if epLabel == "" {
							epLabel = strings.TrimSpace(ev.title)
						}
						gk := bingeGroupKey{
							userID:         ev.userID,
							profileName:    strings.ToLower(strings.TrimSpace(ev.profileName)),
							normSeriesName: normSeries,
						}
						bingeGroups[gk] = append(bingeGroups[gk], bingeEpisodeItem{
							ev:    ev,
							start: start,
							end:   end,
							label: epLabel,
						})
					}
				}
			}

			epTitle := strings.TrimSpace(ev.episodeLabel)
			if epTitle == "" {
				epTitle = strings.TrimSpace(ev.title)
			}
			if epTitle != "" || ev.mediaItemID != "" {
				eKey := ev.mediaItemID
				if eKey == "" {
					eKey = strings.ToLower(stTitle + "|" + epTitle)
				}
				ea, ok := episodeMap[eKey]
				if !ok {
					display := epTitle
					if display == "" {
						display = ev.mediaItemID
					}
					ea = &mediaAccum{
						mediaItemID: ev.mediaItemID,
						title:       display,
						seriesTitle: stTitle,
						mediaType:   "episode",
						viewers:     make(map[int]bool),
					}
					episodeMap[eKey] = ea
				}
				ea.plays++
				ea.viewers[ev.userID] = true
				ea.watchSec += ev.watchedSec
			}

		case "movie":
			if ev.title != "" || ev.mediaItemID != "" {
				mKey := ev.mediaItemID
				if mKey == "" {
					mKey = strings.ToLower(strings.TrimSpace(ev.title))
				}
				ma, ok := movieMap[mKey]
				if !ok {
					display := strings.TrimSpace(ev.title)
					if display == "" {
						display = ev.mediaItemID
					}
					ma = &mediaAccum{
						mediaItemID: ev.mediaItemID,
						title:       display,
						mediaType:   "movie",
						viewers:     make(map[int]bool),
					}
					movieMap[mKey] = ma
				}
				ma.plays++
				ma.viewers[ev.userID] = true
				ma.watchSec += ev.watchedSec
			}
		}
	}

	// Longest Binges: merge back-to-back episodes with gap in [-10m, +35m],
	// deduplicating contiguous replays/resumes of the same mediaItemID.
	const maxBingeGap = 35 * time.Minute
	const minBingeGap = -10 * time.Minute
	binges := make([]BingeSessionRecord, 0)
	for _, rawItems := range bingeGroups {
		if len(rawItems) < 2 {
			continue
		}
		sort.Slice(rawItems, func(i, j int) bool {
			if !rawItems[i].start.Equal(rawItems[j].start) {
				return rawItems[i].start.Before(rawItems[j].start)
			}
			return rawItems[i].end.Before(rawItems[j].end)
		})

		// Deduplicate contiguous plays of the exact same mediaItemID within binge gap.
		items := make([]bingeEpisodeItem, 0, len(rawItems))
		for _, cur := range rawItems {
			if len(items) > 0 {
				prev := &items[len(items)-1]
				gap := cur.start.Sub(prev.end)
				if cur.ev.mediaItemID != "" && cur.ev.mediaItemID == prev.ev.mediaItemID && gap <= maxBingeGap && gap >= minBingeGap {
					if cur.end.After(prev.end) {
						prev.end = cur.end
					}
					prev.ev.watchedSec += cur.ev.watchedSec
					continue
				}
			}
			items = append(items, cur)
		}
		if len(items) < 2 {
			continue
		}

		flushStreak := func(startIdx, endIdx int) {
			count := endIdx - startIdx + 1
			if count < 2 {
				return
			}
			first := items[startIdx]
			streakStart := first.start
			streakEnd := first.end
			var watchSec float64
			epTitles := make([]string, 0, count)
			for k := startIdx; k <= endIdx; k++ {
				if items[k].end.After(streakEnd) {
					streakEnd = items[k].end
				}
				watchSec += items[k].ev.watchedSec
				if items[k].label != "" {
					epTitles = append(epTitles, items[k].label)
				}
			}
			binges = append(binges, BingeSessionRecord{
				UserID:            first.ev.userID,
				Username:          resolveUsername(first.ev),
				SeriesTitle:       strings.TrimSpace(first.ev.seriesTitle),
				EpisodesInARow:    count,
				TotalWatchMinutes: roundMinutes(watchSec),
				StartedAt:         streakStart.UTC().Format(time.RFC3339),
				EndedAt:           streakEnd.UTC().Format(time.RFC3339),
				EpisodeTitles:     epTitles,
			})
		}

		streakStartIdx := 0
		prevEnd := items[0].end
		for i := 1; i < len(items); i++ {
			gap := items[i].start.Sub(prevEnd)
			if gap <= maxBingeGap && gap >= minBingeGap {
				if items[i].end.After(prevEnd) {
					prevEnd = items[i].end
				}
			} else {
				flushStreak(streakStartIdx, i-1)
				streakStartIdx = i
				prevEnd = items[i].end
			}
		}
		flushStreak(streakStartIdx, len(items)-1)
	}
	sort.Slice(binges, func(i, j int) bool {
		if binges[i].EpisodesInARow != binges[j].EpisodesInARow {
			return binges[i].EpisodesInARow > binges[j].EpisodesInARow
		}
		if binges[i].TotalWatchMinutes != binges[j].TotalWatchMinutes {
			return binges[i].TotalWatchMinutes > binges[j].TotalWatchMinutes
		}
		if binges[i].StartedAt != binges[j].StartedAt {
			return binges[i].StartedAt > binges[j].StartedAt
		}
		return strings.ToLower(binges[i].SeriesTitle) < strings.ToLower(binges[j].SeriesTitle)
	})
	if len(binges) > 6 {
		binges = binges[:6]
	}
	rec.LongestBinges = binges

	toPopularTop6 := func(m map[string]*mediaAccum) []PopularMediaRecord {
		out := make([]PopularMediaRecord, 0, len(m))
		for _, a := range m {
			out = append(out, PopularMediaRecord{
				MediaItemID:   a.mediaItemID,
				Title:         a.title,
				SeriesTitle:   a.seriesTitle,
				MediaType:     a.mediaType,
				Plays:         a.plays,
				UniqueViewers: len(a.viewers),
				WatchMinutes:  roundMinutes(a.watchSec),
			})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Plays != out[j].Plays {
				return out[i].Plays > out[j].Plays
			}
			if out[i].UniqueViewers != out[j].UniqueViewers {
				return out[i].UniqueViewers > out[j].UniqueViewers
			}
			if out[i].WatchMinutes != out[j].WatchMinutes {
				return out[i].WatchMinutes > out[j].WatchMinutes
			}
			return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
		})
		if len(out) > 6 {
			out = out[:6]
		}
		return out
	}
	rec.MostPopularSeries = toPopularTop6(seriesMap)
	rec.MostPopularMovies = toPopularTop6(movieMap)
	rec.MostPopularEpisodes = toPopularTop6(episodeMap)

	// Longest Single Day (max watched minutes by one user on one UTC calendar day).
	var bestDay *dayAccum
	for _, da := range dayMap {
		if da.watchSec <= 0 {
			continue
		}
		if bestDay == nil ||
			da.watchSec > bestDay.watchSec ||
			(da.watchSec == bestDay.watchSec && da.plays > bestDay.plays) ||
			(da.watchSec == bestDay.watchSec && da.plays == bestDay.plays && da.date > bestDay.date) ||
			(da.watchSec == bestDay.watchSec && da.plays == bestDay.plays && da.date == bestDay.date && strings.ToLower(da.username) < strings.ToLower(bestDay.username)) {
			bestDay = da
		}
	}
	if bestDay != nil {
		rec.LongestSingleDay = &MarathonDayRecord{
			UserID:       bestDay.userID,
			Username:     bestDay.username,
			Date:         bestDay.date,
			WatchMinutes: roundMinutes(bestDay.watchSec),
			Plays:        bestDay.plays,
		}
	}

	// Peak Concurrency sweep-line capturing timestamp & active usernames.
	if len(concPoints) > 0 {
		sort.Slice(concPoints, func(i, j int) bool {
			if concPoints[i].at.Equal(concPoints[j].at) {
				// Ends (-1) before starts (+1) at identical timestamps.
				return concPoints[i].delta < concPoints[j].delta
			}
			return concPoints[i].at.Before(concPoints[j].at)
		})
		activeCounts := make(map[string]int)
		cur, bestPeak := 0, 0
		var bestAt time.Time
		var bestUsers []string
		for _, pt := range concPoints {
			cur += pt.delta
			if pt.delta > 0 {
				activeCounts[pt.username]++
			} else {
				activeCounts[pt.username]--
				if activeCounts[pt.username] <= 0 {
					delete(activeCounts, pt.username)
				}
			}
			if cur > bestPeak {
				bestPeak = cur
				bestAt = pt.at
				names := make([]string, 0, len(activeCounts))
				for u := range activeCounts {
					names = append(names, u)
				}
				sort.Strings(names)
				bestUsers = names
			}
		}
		if bestPeak > 0 {
			rec.PeakConcurrency = &PeakConcurrencyRecord{
				ConcurrentStreams: bestPeak,
				At:                bestAt.UTC().Format(time.RFC3339),
				ActiveUsernames:   bestUsers,
			}
		}
	}

	// Most Popular Platform.
	var bestPlat *platformAccum
	for _, pa := range platformMap {
		if bestPlat == nil ||
			pa.plays > bestPlat.plays ||
			(pa.plays == bestPlat.plays && strings.ToLower(pa.label) < strings.ToLower(bestPlat.label)) {
			bestPlat = pa
		}
	}
	if bestPlat != nil {
		rec.MostPopularPlatform = bestPlat.label
		rec.MostPopularPlatformPlays = bestPlat.plays
	}

	rec.AvgSessionMinutes = roundMinutes(totalWatchSec / float64(len(events)))
	rec.AvgDailyStreams = roundOneDecimal(float64(len(events)) / float64(insightsRangeDays(normalizedRange)))
	return rec
}

// --- Deep Insights #1: Drop-Off, Buffering & Rewatch Analytics ---

func buildDropOffAnalytics(events []insightEvent, scope *binScope) DropOffAnalytics {
	type titleDropAccum struct {
		mediaItemID    string
		title          string
		mediaType      string
		earlyStops     int
		totalPlays     int
		completionSum  float64
		completionCnt  int
		pausedSecSum   float64
		bufferingPlays int
		clients        map[string]bool
		watchSecSum    float64
		playsByUser    map[int]int
	}
	type hotspotKey struct {
		userID     int
		clientName string
	}
	type hotspotAccum struct {
		userID             int
		username           string
		clientName         string
		bufferingSessions  int
		heavyPauseSessions int
		totalPausedSec     float64
		sampleTitle        string
		sampleAt           time.Time
	}

	titles := make(map[string]*titleDropAccum)
	hotspots := make(map[hotspotKey]*hotspotAccum)

	var earlyDropOffCount int
	var finalizedCount int
	var bufferingEventsCount int
	var totalPausedSec float64

	for _, ev := range events {
		if !ev.isLive {
			finalizedCount++
		}
		dropped := isEarlyDropOff(ev)
		if dropped {
			earlyDropOffCount++
		}
		buffering := hasBufferingReason(ev.adaptationReasons)
		if buffering {
			bufferingEventsCount++
		}
		totalPausedSec += ev.pausedSec

		if ev.title != "" || ev.mediaItemID != "" {
			tKey := ev.mediaItemID
			if tKey == "" {
				tKey = strings.ToLower(ev.title) + "|" + strings.ToLower(ev.mediaType)
			}
			ta, ok := titles[tKey]
			if !ok {
				display := ev.title
				if display == "" {
					display = ev.mediaItemID
				}
				ta = &titleDropAccum{
					mediaItemID: ev.mediaItemID,
					title:       display,
					mediaType:   ev.mediaType,
					clients:     make(map[string]bool),
					playsByUser: make(map[int]int),
				}
				titles[tKey] = ta
			}
			ta.totalPlays++
			ta.watchSecSum += ev.watchedSec
			ta.pausedSecSum += ev.pausedSec
			ta.playsByUser[ev.userID]++
			if dropped {
				ta.earlyStops++
				if ev.clientName != "" {
					ta.clients[ev.clientName] = true
				}
			}
			if buffering {
				ta.bufferingPlays++
				if ev.clientName != "" {
					ta.clients[ev.clientName] = true
				}
			}
			if ev.completed {
				ta.completionSum += 100.0
				ta.completionCnt++
			} else if ev.durationSec > 0 {
				pct := math.Min(100.0, (ev.watchedSec/ev.durationSec)*100.0)
				ta.completionSum += pct
				ta.completionCnt++
			}
		}

		heavyPause := ev.pausedSec >= 300
		if buffering || heavyPause || ev.pausedSec > 0 {
			cName := ev.clientName
			if cName == "" {
				cName = "Unknown Client"
			}
			hk := hotspotKey{userID: ev.userID, clientName: cName}
			ha, ok := hotspots[hk]
			if !ok {
				uname := ev.username
				if m, ok := scope.memberByID[ev.userID]; ok && m.Username != "" {
					uname = m.Username
				}
				ha = &hotspotAccum{
					userID:     ev.userID,
					username:   uname,
					clientName: cName,
				}
				hotspots[hk] = ha
			}
			ha.totalPausedSec += ev.pausedSec
			if buffering {
				ha.bufferingSessions++
			}
			if heavyPause {
				ha.heavyPauseSessions++
			}
			if buffering || heavyPause {
				refAt := ev.endedAt
				if refAt.IsZero() {
					refAt = ev.startedAt
				}
				if ev.title != "" && (ha.sampleTitle == "" || refAt.After(ha.sampleAt)) {
					ha.sampleTitle = ev.title
					ha.sampleAt = refAt
				}
			}
		}
	}

	dropRows := make([]DropOffTitleRow, 0)
	rewatchRows := make([]RewatchTitleRow, 0)
	for _, ta := range titles {
		if ta.earlyStops > 0 {
			clients := make([]string, 0, len(ta.clients))
			for c := range ta.clients {
				clients = append(clients, c)
			}
			sort.Strings(clients)
			if len(clients) > 4 {
				clients = clients[:4]
			}
			avgComp := 0.0
			if ta.completionCnt > 0 {
				avgComp = roundOneDecimal(ta.completionSum / float64(ta.completionCnt))
			}
			dropRows = append(dropRows, DropOffTitleRow{
				MediaItemID:      ta.mediaItemID,
				Title:            ta.title,
				MediaType:        ta.mediaType,
				EarlyStops:       ta.earlyStops,
				TotalPlays:       ta.totalPlays,
				AvgCompletionPct: avgComp,
				AvgPausedMinutes: roundMinutes(ta.pausedSecSum / float64(ta.totalPlays)),
				BufferingPlays:   ta.bufferingPlays,
				SampleClients:    clients,
			})
		}
		if ta.totalPlays >= 2 {
			topName := ""
			topPlays := 0
			for uid, cnt := range ta.playsByUser {
				uname := fmt.Sprintf("User #%d", uid)
				if m, ok := scope.memberByID[uid]; ok && m.Username != "" {
					uname = m.Username
				}
				if cnt > topPlays || (cnt == topPlays && strings.ToLower(uname) < strings.ToLower(topName)) {
					topPlays = cnt
					topName = uname
				}
			}
			rewatchRows = append(rewatchRows, RewatchTitleRow{
				MediaItemID:       ta.mediaItemID,
				Title:             ta.title,
				MediaType:         ta.mediaType,
				TotalPlays:        ta.totalPlays,
				UniqueViewers:     len(ta.playsByUser),
				TopRewatcher:      topName,
				TopRewatcherPlays: topPlays,
				TotalWatchMinutes: roundMinutes(ta.watchSecSum),
			})
		}
	}

	sort.Slice(dropRows, func(i, j int) bool {
		if dropRows[i].EarlyStops != dropRows[j].EarlyStops {
			return dropRows[i].EarlyStops > dropRows[j].EarlyStops
		}
		if dropRows[i].BufferingPlays != dropRows[j].BufferingPlays {
			return dropRows[i].BufferingPlays > dropRows[j].BufferingPlays
		}
		if dropRows[i].TotalPlays != dropRows[j].TotalPlays {
			return dropRows[i].TotalPlays > dropRows[j].TotalPlays
		}
		return strings.ToLower(dropRows[i].Title) < strings.ToLower(dropRows[j].Title)
	})
	if len(dropRows) > 8 {
		dropRows = dropRows[:8]
	}

	sort.Slice(rewatchRows, func(i, j int) bool {
		if rewatchRows[i].TopRewatcherPlays != rewatchRows[j].TopRewatcherPlays {
			return rewatchRows[i].TopRewatcherPlays > rewatchRows[j].TopRewatcherPlays
		}
		if rewatchRows[i].TotalPlays != rewatchRows[j].TotalPlays {
			return rewatchRows[i].TotalPlays > rewatchRows[j].TotalPlays
		}
		if rewatchRows[i].TotalWatchMinutes != rewatchRows[j].TotalWatchMinutes {
			return rewatchRows[i].TotalWatchMinutes > rewatchRows[j].TotalWatchMinutes
		}
		return strings.ToLower(rewatchRows[i].Title) < strings.ToLower(rewatchRows[j].Title)
	})
	if len(rewatchRows) > 8 {
		rewatchRows = rewatchRows[:8]
	}

	hotspotRows := make([]BufferingFrictionRow, 0)
	for _, ha := range hotspots {
		if ha.bufferingSessions+ha.heavyPauseSessions == 0 {
			continue
		}
		hotspotRows = append(hotspotRows, BufferingFrictionRow{
			UserID:             ha.userID,
			Username:           ha.username,
			ClientName:         ha.clientName,
			BufferingSessions:  ha.bufferingSessions,
			HeavyPauseSessions: ha.heavyPauseSessions,
			TotalPausedMinutes: roundMinutes(ha.totalPausedSec),
			SampleTitle:        ha.sampleTitle,
		})
	}
	sort.Slice(hotspotRows, func(i, j int) bool {
		si := hotspotRows[i].BufferingSessions + hotspotRows[i].HeavyPauseSessions
		sj := hotspotRows[j].BufferingSessions + hotspotRows[j].HeavyPauseSessions
		if si != sj {
			return si > sj
		}
		if hotspotRows[i].BufferingSessions != hotspotRows[j].BufferingSessions {
			return hotspotRows[i].BufferingSessions > hotspotRows[j].BufferingSessions
		}
		if hotspotRows[i].TotalPausedMinutes != hotspotRows[j].TotalPausedMinutes {
			return hotspotRows[i].TotalPausedMinutes > hotspotRows[j].TotalPausedMinutes
		}
		return strings.ToLower(hotspotRows[i].Username) < strings.ToLower(hotspotRows[j].Username)
	})
	if len(hotspotRows) > 8 {
		hotspotRows = hotspotRows[:8]
	}

	denom := finalizedCount
	if denom == 0 {
		denom = len(events)
	}
	return DropOffAnalytics{
		EarlyDropOffCount:    earlyDropOffCount,
		EarlyDropOffRate:     roundPercent(earlyDropOffCount, denom),
		BufferingEventsCount: bufferingEventsCount,
		TotalPausedMinutes:   roundMinutes(totalPausedSec),
		EarlyDropOffs:        dropRows,
		TopRewatched:         rewatchRows,
		BufferingHotspots:    hotspotRows,
	}
}

// --- Deep Insights #2: Local vs Remote Bandwidth Breakdown ---

type bandwidthSweepPoint struct {
	at        time.Time
	deltaMbps float64
}

func computePeakRemoteMbps(events []insightEvent, since time.Time) float64 {
	points := make([]bandwidthSweepPoint, 0)
	for _, ev := range events {
		if ev.streamLocation != "remote" {
			continue
		}
		start, end, ok := eventInterval(ev)
		if !ok {
			continue
		}
		if !since.IsZero() && start.Before(since) {
			start = since
		}
		if !end.After(start) {
			end = start.Add(time.Second)
		}
		mbps := float64(estimateEventBitrateKbps(ev)) / 1000.0
		if mbps <= 0 {
			continue
		}
		points = append(points,
			bandwidthSweepPoint{at: start, deltaMbps: mbps},
			bandwidthSweepPoint{at: end, deltaMbps: -mbps},
		)
	}
	if len(points) == 0 {
		return 0
	}
	sort.Slice(points, func(i, j int) bool {
		if points[i].at.Equal(points[j].at) {
			// Ends (-mbps) before starts (+mbps) at identical timestamps.
			return points[i].deltaMbps < points[j].deltaMbps
		}
		return points[i].at.Before(points[j].at)
	})
	cur, peak := 0.0, 0.0
	for _, pt := range points {
		cur += pt.deltaMbps
		if cur < 0 {
			cur = 0
		}
		if cur > peak {
			peak = cur
		}
	}
	return roundOneDecimal(peak)
}

func buildBandwidthBreakdown(events []insightEvent, scope *binScope, since time.Time) BandwidthBreakdown {
	type memberBWAccum struct {
		userID          int
		username        string
		subGroupName    string
		totalSessions   int
		localSessions   int
		remoteSessions  int
		localBytes      float64
		remoteBytes     float64
		totalBytes      float64
		remoteWatchSec  float64
		remoteMbpsSum   float64
	}
	byUser := make(map[int]*memberBWAccum)

	var localSessions, remoteSessions, unknownSessions int
	var localBytes, remoteBytes, totalBytes float64

	for _, ev := range events {
		bytes := estimatedBytesForEvent(ev)
		kbps := estimateEventBitrateKbps(ev)
		totalBytes += bytes

		var acc *memberBWAccum
		if m, ok := scope.memberByID[ev.userID]; ok {
			acc = byUser[ev.userID]
			if acc == nil {
				grp := scope.groupByID[m.NumericGroupID()]
				acc = &memberBWAccum{
					userID:       ev.userID,
					username:     m.Username,
					subGroupName: grp.Name,
				}
				byUser[ev.userID] = acc
			}
			acc.totalSessions++
			acc.totalBytes += bytes
		}

		switch ev.streamLocation {
		case "local":
			localSessions++
			localBytes += bytes
			if acc != nil {
				acc.localSessions++
				acc.localBytes += bytes
			}
		case "remote":
			remoteSessions++
			remoteBytes += bytes
			if acc != nil {
				acc.remoteSessions++
				acc.remoteBytes += bytes
				acc.remoteWatchSec += ev.watchedSec
				acc.remoteMbpsSum += float64(kbps) / 1000.0
			}
		default:
			unknownSessions++
		}
	}

	members := make([]MemberBandwidthRow, 0, len(byUser))
	for _, acc := range byUser {
		avgRemoteMbps := 0.0
		if acc.remoteWatchSec > 0 {
			avgRemoteMbps = roundOneDecimal((acc.remoteBytes * 8.0 / acc.remoteWatchSec) / 1e6)
		} else if acc.remoteSessions > 0 {
			avgRemoteMbps = roundOneDecimal(acc.remoteMbpsSum / float64(acc.remoteSessions))
		}
		members = append(members, MemberBandwidthRow{
			UserID:         acc.userID,
			Username:       acc.username,
			SubGroupName:   acc.subGroupName,
			LocalSessions:  acc.localSessions,
			RemoteSessions: acc.remoteSessions,
			LocalGB:        roundGB(acc.localBytes),
			RemoteGB:       roundGB(acc.remoteBytes),
			TotalGB:        roundGB(acc.totalBytes),
			AvgRemoteMbps:  avgRemoteMbps,
		})
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].RemoteGB != members[j].RemoteGB {
			return members[i].RemoteGB > members[j].RemoteGB
		}
		if members[i].TotalGB != members[j].TotalGB {
			return members[i].TotalGB > members[j].TotalGB
		}
		return strings.ToLower(members[i].Username) < strings.ToLower(members[j].Username)
	})

	known := localSessions + remoteSessions
	return BandwidthBreakdown{
		LocalSessions:           localSessions,
		RemoteSessions:          remoteSessions,
		UnknownLocationSessions: unknownSessions,
		RemotePercent:           roundPercent(remoteSessions, known),
		EstimatedLocalGB:        roundGB(localBytes),
		EstimatedRemoteGB:       roundGB(remoteBytes),
		EstimatedTotalGB:        roundGB(totalBytes),
		PeakRemoteMbps:          computePeakRemoteMbps(events, since),
		Members:                 members,
	}
}

// --- Killed Streams Log ---

func killSourceForAuditAction(action string) string {
	switch action {
	case "session.stop":
		return "manual_stop"
	case "time_control.freeze_stop":
		return "time_freeze"
	case "time_control.schedule_stop":
		return "time_schedule"
	case "time_control.quota_stop":
		return "time_quota"
	case "member.sign_out_all":
		return "sign_out_all"
	default:
		return ""
	}
}

func extractQuotedSegment(s string) string {
	start := strings.IndexByte(s, '"')
	if start < 0 {
		return ""
	}
	rest := s[start+1:]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func parseKillAuditDetail(action, detail string) (title, reason string) {
	detail = strings.TrimSpace(detail)
	switch action {
	case "session.stop":
		title = extractQuotedSegment(detail)
		if idx := strings.Index(detail, "(reason:"); idx >= 0 {
			r := strings.TrimSpace(detail[idx+len("(reason:"):])
			r = strings.TrimSuffix(r, ")")
			reason = strings.TrimSpace(r)
		}
		if reason == "" {
			reason = "Stopped by Bin Manager"
		}
	case "time_control.freeze_stop", "time_control.schedule_stop", "time_control.quota_stop":
		if idx := strings.Index(detail, "stopped "); idx >= 0 {
			title = extractQuotedSegment(detail[idx+len("stopped "):])
		}
		reason = detail
	case "member.sign_out_all":
		reason = detail
		if reason == "" {
			reason = "Signed out from all devices"
		}
	default:
		reason = detail
	}
	return title, reason
}

func buildKilledStreams(
	st *store.Store,
	scope *binScope,
	events []insightEvent,
	since, now time.Time,
) ([]KilledStreamEntry, map[string]string) {
	type trackedKill struct {
		entry   KilledStreamEntry
		ts      time.Time
		matched bool
	}

	userIDByName := make(map[string]int, len(scope.members))
	for _, m := range scope.members {
		userIDByName[strings.ToLower(strings.TrimSpace(m.Username))] = m.NumericID()
	}

	rows := make([]*trackedKill, 0)
	if st != nil {
		for _, a := range st.ListAudit(scope.bin.ID, 500) {
			src := killSourceForAuditAction(a.Action)
			if src == "" {
				continue
			}
			ts := a.Timestamp.UTC()
			if ts.Before(since) || ts.After(now.Add(2*time.Minute)) {
				continue
			}
			username := strings.TrimSpace(a.Target)
			uid := userIDByName[strings.ToLower(username)]
			title, reason := parseKillAuditDetail(a.Action, a.Detail)
			rows = append(rows, &trackedKill{
				ts: ts,
				entry: KilledStreamEntry{
					ID:            a.ID,
					Timestamp:     ts.Format(time.RFC3339),
					UserID:        uid,
					Username:      username,
					Title:         title,
					Source:        src,
					Reason:        reason,
					ActorUsername: strings.TrimSpace(a.ActorUsername),
				},
			})
		}
	}

	killReasonBySession := make(map[string]string)
	unmatchedIdx := 0
	for _, ev := range events {
		if ev.isLive || !strings.EqualFold(ev.endReason, "terminated") {
			continue
		}
		endAt := ev.endedAt
		if endAt.IsZero() {
			endAt = ev.startedAt
		}
		if endAt.IsZero() {
			endAt = now
		}

		// Find closest audit stop for the same username within ±2 minutes.
		// Prefer exact title matches over non-title matches, and allow
		// member.sign_out_all to correlate with multiple stopped streams.
		var best *trackedKill
		bestTitleMatch := false
		bestDiff := 121.0
		for _, tk := range rows {
			if tk.matched && tk.entry.Source != "sign_out_all" {
				continue
			}
			if !strings.EqualFold(tk.entry.Username, ev.username) {
				continue
			}
			diff := math.Abs(endAt.Sub(tk.ts).Seconds())
			if diff > 120.0 {
				continue
			}
			titleMatch := tk.entry.Title != "" && ev.title != "" && strings.EqualFold(tk.entry.Title, ev.title)
			if best == nil || (titleMatch && !bestTitleMatch) || (titleMatch == bestTitleMatch && diff < bestDiff) {
				best = tk
				bestTitleMatch = titleMatch
				bestDiff = diff
			}
		}

		if best != nil {
			target := best
			if best.matched && best.entry.Source == "sign_out_all" {
				clonedEntry := best.entry
				if ev.sessionID != "" {
					clonedEntry.ID = best.entry.ID + "_" + ev.sessionID
				} else {
					unmatchedIdx++
					clonedEntry.ID = fmt.Sprintf("%s_%d", best.entry.ID, unmatchedIdx)
				}
				target = &trackedKill{
					ts:      best.ts,
					entry:   clonedEntry,
					matched: true,
				}
				rows = append(rows, target)
			} else {
				best.matched = true
			}
			if ev.sessionID != "" {
				target.entry.SessionID = ev.sessionID
			}
			if ev.userID > 0 {
				target.entry.UserID = ev.userID
			}
			if ev.profileName != "" {
				target.entry.ProfileName = ev.profileName
			}
			if ev.title != "" {
				target.entry.Title = ev.title
			}
			if ev.clientName != "" {
				target.entry.ClientName = ev.clientName
			}
			target.entry.WatchedMinutes = roundMinutes(ev.watchedSec)
			if ev.sessionID != "" {
				killReasonBySession[ev.sessionID] = target.entry.Reason
			}
			continue
		}

		unmatchedIdx++
		id := "term_" + ev.sessionID
		if ev.sessionID == "" {
			id = fmt.Sprintf("term_%d_%d", ev.userID, unmatchedIdx)
		}
		const coreReason = "Terminated by Silo (e.g., VIP pool preemption or server stop)"
		rows = append(rows, &trackedKill{
			ts: endAt.UTC(),
			entry: KilledStreamEntry{
				ID:             id,
				Timestamp:      endAt.UTC().Format(time.RFC3339),
				SessionID:      ev.sessionID,
				UserID:         ev.userID,
				Username:       ev.username,
				ProfileName:    ev.profileName,
				Title:          ev.title,
				ClientName:     ev.clientName,
				Source:         "core_terminated",
				Reason:         coreReason,
				ActorUsername:  "silo-core",
				WatchedMinutes: roundMinutes(ev.watchedSec),
			},
		})
		if ev.sessionID != "" {
			killReasonBySession[ev.sessionID] = coreReason
		}
	}

	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].ts.Equal(rows[j].ts) {
			return rows[i].ts.After(rows[j].ts)
		}
		return rows[i].entry.ID < rows[j].entry.ID
	})

	out := make([]KilledStreamEntry, 0, len(rows))
	for _, tk := range rows {
		out = append(out, tk.entry)
	}
	return out, killReasonBySession
}

// --- Deep Insights #4: Bin Rewind & Personal Member Rewind ---

func formatHoursOrMinutes(sec float64) string {
	hrs := sec / 3600.0
	if hrs >= 1.0 {
		return fmt.Sprintf("%.1f hrs", roundOneDecimal(hrs))
	}
	return fmt.Sprintf("%.0f min", math.Round(sec/60.0))
}

func buildBinRewindSummary(
	rangeLabel string,
	events []insightEvent,
	summary BinInsightsSummary,
	topTitles []TitleInsightRow,
	bandwidth BandwidthBreakdown,
	scope *binScope,
) BinRewindSummary {
	rew := BinRewindSummary{
		RangeLabel:           rangeLabel,
		TotalHours:           roundOneDecimal(summary.TotalWatchMinutes / 60.0),
		TotalPlays:           summary.TotalSessions,
		CompletedTitles:      summary.CompletedSessions,
		DirectPlayPercent:    summary.DirectPlayPercent,
		LongestBinStreakDays: computeLongestStreakDays(events),
		Superlatives:         []BinRewindSuperlative{},
	}
	if len(topTitles) > 0 {
		rew.TopTitle = topTitles[0].Title
		rew.TopTitlePlays = topTitles[0].Plays
	}
	if len(events) == 0 {
		return rew
	}

	dayPlays := make([]int, 7)
	daySec := make([]float64, 7)
	hourPlays := make([]int, 24)
	hourSec := make([]float64, 24)

	type userRewindAccum struct {
		username      string
		watchSec      float64
		totalPlays    int
		directPlays   int
		nightOwlPlays int
		titlePlays    map[string]int
		titleNames    map[string]string
	}
	byUser := make(map[int]*userRewindAccum)

	for _, ev := range events {
		ref := ev.startedAt
		if ref.IsZero() {
			ref = ev.endedAt
		}
		if !ref.IsZero() {
			u := ref.UTC()
			wd := int(u.Weekday())
			dayPlays[wd]++
			daySec[wd] += ev.watchedSec
			h := u.Hour()
			hourPlays[h]++
			hourSec[h] += ev.watchedSec
		}

		acc := byUser[ev.userID]
		if acc == nil {
			uname := ev.username
			if m, ok := scope.memberByID[ev.userID]; ok && m.Username != "" {
				uname = m.Username
			}
			acc = &userRewindAccum{
				username:   uname,
				titlePlays: make(map[string]int),
				titleNames: make(map[string]string),
			}
			byUser[ev.userID] = acc
		}
		acc.watchSec += ev.watchedSec
		acc.totalPlays++
		if ev.playMethod == "direct" {
			acc.directPlays++
		}
		if !ref.IsZero() && isNightOwlTime(ref) {
			acc.nightOwlPlays++
		}
		if ev.title != "" || ev.mediaItemID != "" {
			tKey := ev.mediaItemID
			if tKey == "" {
				tKey = strings.ToLower(ev.title) + "|" + strings.ToLower(ev.mediaType)
			}
			acc.titlePlays[tKey]++
			if acc.titleNames[tKey] == "" {
				if ev.title != "" {
					acc.titleNames[tKey] = ev.title
				} else {
					acc.titleNames[tKey] = ev.mediaItemID
				}
			}
		}
	}

	bestDay, bestDayPlays, bestDaySec := 0, -1, -1.0
	for d := 0; d < 7; d++ {
		if dayPlays[d] > bestDayPlays || (dayPlays[d] == bestDayPlays && daySec[d] > bestDaySec) {
			bestDay = d
			bestDayPlays = dayPlays[d]
			bestDaySec = daySec[d]
		}
	}
	if bestDayPlays > 0 {
		rew.BusiestDayOfWeek = time.Weekday(bestDay).String()
	}

	bestHour, bestHourPlays, bestHourSec := 0, -1, -1.0
	for h := 0; h < 24; h++ {
		if hourPlays[h] > bestHourPlays || (hourPlays[h] == bestHourPlays && hourSec[h] > bestHourSec) {
			bestHour = h
			bestHourPlays = hourPlays[h]
			bestHourSec = hourSec[h]
		}
	}
	if bestHourPlays > 0 {
		rew.BusiestHourLabel = formatHourLabel(bestHour)
	}

	// 1. Biggest Binger
	var topBinger *userRewindAccum
	for _, acc := range byUser {
		if acc.watchSec <= 0 {
			continue
		}
		if topBinger == nil || acc.watchSec > topBinger.watchSec || (acc.watchSec == topBinger.watchSec && strings.ToLower(acc.username) < strings.ToLower(topBinger.username)) {
			topBinger = acc
		}
	}
	if topBinger != nil {
		rew.Superlatives = append(rew.Superlatives, BinRewindSuperlative{
			Badge:      "Biggest Binger",
			Username:   topBinger.username,
			ValueLabel: formatHoursOrMinutes(topBinger.watchSec),
			Detail:     fmt.Sprintf("Watched %d session(s) across the Bin", topBinger.totalPlays),
		})
	}

	// 2. Direct Play Champion (min 3 plays)
	var dpChamp *userRewindAccum
	dpPct := -1.0
	for _, acc := range byUser {
		if acc.totalPlays < 3 {
			continue
		}
		pct := roundPercent(acc.directPlays, acc.totalPlays)
		if dpChamp == nil || pct > dpPct || (pct == dpPct && acc.directPlays > dpChamp.directPlays) || (pct == dpPct && acc.directPlays == dpChamp.directPlays && strings.ToLower(acc.username) < strings.ToLower(dpChamp.username)) {
			dpChamp = acc
			dpPct = pct
		}
	}
	if dpChamp != nil && dpChamp.directPlays > 0 {
		rew.Superlatives = append(rew.Superlatives, BinRewindSuperlative{
			Badge:      "Direct Play Champion",
			Username:   dpChamp.username,
			ValueLabel: fmt.Sprintf("%.0f%% Direct Play", dpPct),
			Detail:     fmt.Sprintf("%d of %d plays streamed without transcoding", dpChamp.directPlays, dpChamp.totalPlays),
		})
	}

	// 3. Night Owl (22:00-04:00 plays)
	var nightOwl *userRewindAccum
	for _, acc := range byUser {
		if acc.nightOwlPlays <= 0 {
			continue
		}
		if nightOwl == nil || acc.nightOwlPlays > nightOwl.nightOwlPlays || (acc.nightOwlPlays == nightOwl.nightOwlPlays && strings.ToLower(acc.username) < strings.ToLower(nightOwl.username)) {
			nightOwl = acc
		}
	}
	if nightOwl != nil {
		rew.Superlatives = append(rew.Superlatives, BinRewindSuperlative{
			Badge:      "Night Owl",
			Username:   nightOwl.username,
			ValueLabel: fmt.Sprintf("%d late-night plays", nightOwl.nightOwlPlays),
			Detail:     "Most streams between 10:00 PM and 4:00 AM",
		})
	}

	// 4. Rewatch Royalty
	var rwUser, rwTitle string
	rwCount := 1
	for _, acc := range byUser {
		for tKey, cnt := range acc.titlePlays {
			if cnt < 2 {
				continue
			}
			tName := acc.titleNames[tKey]
			if cnt > rwCount || (cnt == rwCount && strings.ToLower(acc.username) < strings.ToLower(rwUser)) {
				rwCount = cnt
				rwUser = acc.username
				rwTitle = tName
			}
		}
	}
	if rwUser != "" && rwCount >= 2 {
		rew.Superlatives = append(rew.Superlatives, BinRewindSuperlative{
			Badge:      "Rewatch Royalty",
			Username:   rwUser,
			ValueLabel: fmt.Sprintf("%dx %s", rwCount, rwTitle),
			Detail:     fmt.Sprintf("Rewatched %q %d times", rwTitle, rwCount),
		})
	}

	// 5. Remote Road Warrior
	if len(bandwidth.Members) > 0 && bandwidth.Members[0].RemoteGB > 0 {
		rw := bandwidth.Members[0]
		rew.Superlatives = append(rew.Superlatives, BinRewindSuperlative{
			Badge:      "Remote Road Warrior",
			Username:   rw.Username,
			ValueLabel: fmt.Sprintf("%.2f GB remote", rw.RemoteGB),
			Detail:     fmt.Sprintf("%d remote session(s) streamed away from home", rw.RemoteSessions),
		})
	}

	return rew
}

func (s *Service) buildMemberRewind(
	ctx context.Context,
	cl *siloclient.Client,
	userID int,
	profileID string,
	liveSessions []siloclient.PlaybackSession,
	sessionsOK bool,
) *MemberRewind {
	now := s.now().UTC()
	since := now.Add(-30 * 24 * time.Hour)
	history, err := cl.ListPlaybackHistory(ctx, userID, profileID, since)
	return s.buildMemberRewindFromHistory(userID, profileID, history, err == nil, liveSessions, sessionsOK, now)
}

func (s *Service) buildMemberRewindFromHistory(
	userID int,
	profileID string,
	history []siloclient.PlaybackHistoryEntry,
	historyOK bool,
	liveSessions []siloclient.PlaybackSession,
	sessionsOK bool,
	now time.Time,
) *MemberRewind {
	since := now.Add(-30 * 24 * time.Hour)
	scopedProfID := strings.TrimSpace(profileID)

	events := make([]insightEvent, 0, len(history))
	seenSess := make(map[string]bool)
	if historyOK {
		for _, h := range history {
			if h.NumericUserID() != userID {
				continue
			}
			if scopedProfID != "" && strings.TrimSpace(h.ProfileID) != scopedProfID {
				continue
			}
			startedAt, startErr := parseRFC3339Time(h.StartedAt)
			endedAt, endErr := parseRFC3339Time(h.EndedAt)
			if endErr == nil && endedAt.Before(since) {
				continue
			}
			if endErr != nil && startErr == nil && startedAt.Before(since) {
				continue
			}
			if h.SessionID != "" {
				seenSess[h.SessionID] = true
			}
			events = append(events, insightEvent{
				sessionID:      h.SessionID,
				userID:         userID,
				mediaItemID:    strings.TrimSpace(h.MediaItemID),
				title:          h.DisplayTitle(),
				mediaType:      strings.TrimSpace(h.MediaType),
				playMethod:     h.NormalizedPlayMethod(),
				completed:      h.Completed,
				clientName:     historyClientLabel(h),
				streamLocation: normalizeStreamLocation(derefTrim(h.StreamLocation)),
				startedAt:      startedAt.UTC(),
				endedAt:        endedAt.UTC(),
				watchedSec:     h.WatchedSeconds(),
			})
		}
	}
	if sessionsOK {
		for _, sess := range liveSessions {
			if sess.NumericUserID() != userID {
				continue
			}
			if scopedProfID != "" && strings.TrimSpace(sess.ProfileID) != scopedProfID {
				continue
			}
			if sess.SessionID != "" && seenSess[sess.SessionID] {
				continue
			}
			startedAt, err := parseRFC3339Time(sess.StartedAt)
			if err == nil {
				startedAt = startedAt.UTC()
			} else {
				startedAt = now
			}
			watchedSec := liveSessionWatchedSeconds(sess, startedAt, err, since, now)
			cName := strings.TrimSpace(sess.ClientName)
			if cName == "" {
				cName = "Unknown Client"
			}
			events = append(events, insightEvent{
				sessionID:      sess.SessionID,
				userID:         userID,
				mediaItemID:    strings.TrimSpace(sess.MediaItemID),
				title:          sess.DisplayTitle(),
				mediaType:      strings.TrimSpace(sess.MediaType),
				playMethod:     normalizeLivePlayMethod(sess),
				clientName:     cName,
				streamLocation: normalizeStreamLocation(sess.StreamLocation),
				isLive:         true,
				startedAt:      startedAt,
				endedAt:        now,
				watchedSec:     watchedSec,
			})
		}
	}

	if len(events) == 0 {
		return nil
	}

	var totalSec float64
	var completedCount, directCount, nightOwlCount, remoteCount int
	dayPlays := make([]int, 7)
	hourPlays := make([]int, 24)
	titlePlays := make(map[string]int)
	titleNames := make(map[string]string)
	clientPlays := make(map[string]int)

	for _, ev := range events {
		totalSec += ev.watchedSec
		if ev.completed {
			completedCount++
		}
		if ev.playMethod == "direct" {
			directCount++
		}
		if ev.streamLocation == "remote" {
			remoteCount++
		}
		ref := ev.startedAt
		if ref.IsZero() {
			ref = ev.endedAt
		}
		if !ref.IsZero() {
			u := ref.UTC()
			dayPlays[int(u.Weekday())]++
			hourPlays[u.Hour()]++
			if isNightOwlTime(u) {
				nightOwlCount++
			}
		}
		if ev.title != "" || ev.mediaItemID != "" {
			tKey := ev.mediaItemID
			if tKey == "" {
				tKey = strings.ToLower(ev.title) + "|" + strings.ToLower(ev.mediaType)
			}
			titlePlays[tKey]++
			if titleNames[tKey] == "" {
				if ev.title != "" {
					titleNames[tKey] = ev.title
				} else {
					titleNames[tKey] = ev.mediaItemID
				}
			}
		}
		cName := ev.clientName
		if cName == "" {
			cName = "Unknown Client"
		}
		clientPlays[cName]++
	}

	bestDay, bestDayCnt := 0, -1
	for d, cnt := range dayPlays {
		if cnt > bestDayCnt {
			bestDay, bestDayCnt = d, cnt
		}
	}
	bestHour, bestHourCnt := 0, -1
	for h, cnt := range hourPlays {
		if cnt > bestHourCnt {
			bestHour, bestHourCnt = h, cnt
		}
	}

	topTitle, topTitlePlays := "", 0
	for tKey, cnt := range titlePlays {
		name := titleNames[tKey]
		if cnt > topTitlePlays || (cnt == topTitlePlays && strings.ToLower(name) < strings.ToLower(topTitle)) {
			topTitle, topTitlePlays = name, cnt
		}
	}

	favClient, favClientCnt := "", 0
	for cName, cnt := range clientPlays {
		if cnt > favClientCnt || (cnt == favClientCnt && strings.ToLower(cName) < strings.ToLower(favClient)) {
			favClient, favClientCnt = cName, cnt
		}
	}

	totalPlays := len(events)
	dpPct := roundPercent(directCount, totalPlays)
	streak := computeLongestStreakDays(events)

	persona := "Bin Explorer"
	personaDetail := "Steady viewing across your Bin libraries over the last 30 days."
	switch {
	case nightOwlCount > 0 && float64(nightOwlCount)/float64(totalPlays) >= 0.4:
		persona = "Night Owl"
		personaDetail = "You love catching up on movies and shows late at night."
	case topTitlePlays >= 3:
		persona = "Comfort Rewatcher"
		personaDetail = fmt.Sprintf("You keep coming back to favorites like %q.", topTitle)
	case remoteCount > 0 && float64(remoteCount)/float64(totalPlays) >= 0.5:
		persona = "Remote Road Warrior"
		personaDetail = "Most of your streaming happens on the go."
	case dpPct >= 90 && totalPlays >= 3:
		persona = "Direct Play Purist"
		personaDetail = "Your setup streams cleanly in original quality with minimal transcoding."
	case streak >= 5:
		persona = "Daily Streamer"
		personaDetail = fmt.Sprintf("You built a %d-day watching streak over the last month.", streak)
	case completedCount > 0 && float64(completedCount)/float64(totalPlays) >= 0.7:
		persona = "Completionist"
		personaDetail = "When you start a title, you see it all the way through."
	}

	favDay := ""
	if bestDayCnt > 0 {
		favDay = time.Weekday(bestDay).String()
	}
	favHour := ""
	if bestHourCnt > 0 {
		favHour = formatHourLabel(bestHour)
	}

	return &MemberRewind{
		RangeLabel:        "Last 30 Days",
		Persona:           persona,
		PersonaDetail:     personaDetail,
		TotalHours:        roundOneDecimal(totalSec / 3600.0),
		TotalPlays:        totalPlays,
		CompletedCount:    completedCount,
		DirectPlayPercent: dpPct,
		LongestStreakDays: streak,
		FavoriteDay:       favDay,
		FavoriteHourLabel: favHour,
		TopTitle:          topTitle,
		TopTitlePlays:     topTitlePlays,
		FavoriteClient:    favClient,
	}
}

// --- Full Member Activity Endpoint ---

func (s *Service) GetBinActivity(ctx context.Context, binID string, q BinActivityQuery, viewer Viewer) (BinActivityView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinActivityView{}, err
	}
	if !viewer.Admin && !scope.bin.AllowInsights {
		return BinActivityView{}, errForbidden("Activity & Insights is disabled for this Bin.")
	}

	now := s.now().UTC()
	normalizedRange, _, since := parseInsightsRange(q.Range, now)
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 250 {
		limit = 250
	}

	if q.UserID > 0 && !scope.memberIDSet[q.UserID] {
		return BinActivityView{
			Range:        normalizedRange,
			TotalMatched: 0,
			Items:        []BinActivityEntry{},
		}, nil
	}

	events, incomplete, incompleteReason, err := s.collectBinInsightEvents(ctx, cl, scope, q.UserID, since, now)
	if err != nil {
		return BinActivityView{}, err
	}

	_, killReasonBySession := buildKilledStreams(st, scope, events, since, now)

	profileNameFilter := strings.TrimSpace(q.ProfileName)
	methodFilter := strings.ToLower(strings.TrimSpace(q.Method))
	locFilter := strings.ToLower(strings.TrimSpace(q.Location))
	outcomeFilter := strings.ToLower(strings.TrimSpace(q.Outcome))
	searchNeedle := strings.ToLower(strings.TrimSpace(q.Query))

	type sortableActivity struct {
		entry BinActivityEntry
		ts    time.Time
	}
	matched := make([]sortableActivity, 0, len(events))

	for _, ev := range events {
		if profileNameFilter != "" && !strings.EqualFold(strings.TrimSpace(ev.profileName), profileNameFilter) {
			continue
		}
		if methodFilter != "" && methodFilter != "all" && ev.playMethod != methodFilter {
			continue
		}
		if locFilter != "" && locFilter != "all" && ev.streamLocation != locFilter {
			continue
		}

		killReason := ""
		if ev.sessionID != "" {
			killReason = killReasonBySession[ev.sessionID]
		}
		if killReason == "" && strings.EqualFold(ev.endReason, "terminated") {
			killReason = "Terminated by Silo (e.g., VIP pool preemption or server stop)"
		}

		switch outcomeFilter {
		case "completed":
			if !ev.completed {
				continue
			}
		case "dropped":
			if !isEarlyDropOff(ev) || strings.EqualFold(ev.endReason, "terminated") || killReason != "" {
				continue
			}
		case "terminated":
			if !strings.EqualFold(ev.endReason, "terminated") && killReason == "" {
				continue
			}
		}

		subGroupName := ""
		if m, ok := scope.memberByID[ev.userID]; ok {
			subGroupName = scope.groupByID[m.NumericGroupID()].Name
		}
		_, devNick, devCat := resolveDeviceDisplayInfo(scope.bin, ev.userID, ev.deviceID, ev.clientName, ev.devicePlatform)

		if searchNeedle != "" {
			haystack := strings.ToLower(strings.Join([]string{
				ev.title,
				ev.username,
				ev.profileName,
				ev.clientName,
				devNick,
				ev.clientIP,
				ev.libraryName,
				subGroupName,
			}, " "))
			if !strings.Contains(haystack, searchNeedle) {
				continue
			}
		}

		compPct := 0.0
		if ev.completed {
			compPct = 100.0
		} else if ev.durationSec > 0 {
			compPct = roundOneDecimal(math.Min(100.0, (ev.watchedSec/ev.durationSec)*100.0))
		}

		reasons := ev.adaptationReasons
		if reasons == nil {
			reasons = []string{}
		}

		startedStr := ""
		if !ev.startedAt.IsZero() {
			startedStr = ev.startedAt.UTC().Format(time.RFC3339)
		}
		endedStr := ""
		if !ev.isLive && !ev.endedAt.IsZero() {
			endedStr = ev.endedAt.UTC().Format(time.RFC3339)
		}

		refTS := ev.endedAt
		if refTS.IsZero() {
			refTS = ev.startedAt
		}

		matched = append(matched, sortableActivity{
			ts: refTS,
			entry: BinActivityEntry{
				SessionID:         ev.sessionID,
				UserID:            ev.userID,
				Username:          ev.username,
				ProfileName:       ev.profileName,
				SubGroupName:      subGroupName,
				MediaItemID:       ev.mediaItemID,
				Title:             ev.title,
				MediaType:         ev.mediaType,
				LibraryName:       ev.libraryName,
				StartedAt:         startedStr,
				EndedAt:           endedStr,
				WatchedMinutes:    roundMinutes(ev.watchedSec),
				DurationMinutes:   roundMinutes(ev.durationSec),
				CompletionPercent: compPct,
				PausedMinutes:     roundMinutes(ev.pausedSec),
				Completed:         ev.completed,
				IsLive:            ev.isLive,
				PlayMethod:        ev.playMethod,
				EndReason:         ev.endReason,
				KillReason:        killReason,
				AdaptationReasons: reasons,
				ClientName:        ev.clientName,
				DevicePlatform:    ev.devicePlatform,
				DeviceNickname:    devNick,
				DeviceCategory:    devCat,
				ClientIP:          ev.clientIP,
				StreamLocation:    ev.streamLocation,
				SourceVideoCodec:  ev.sourceVideoCodec,
				SourceResolution:  ev.sourceResolution,
				TargetResolution:  ev.targetResolution,
				EstimatedMB:       roundMB(estimatedBytesForEvent(ev)),
			},
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].entry.IsLive != matched[j].entry.IsLive {
			return matched[i].entry.IsLive
		}
		if !matched[i].ts.Equal(matched[j].ts) {
			return matched[i].ts.After(matched[j].ts)
		}
		return matched[i].entry.SessionID < matched[j].entry.SessionID
	})

	totalMatched := len(matched)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	items := make([]BinActivityEntry, 0, len(matched))
	for _, m := range matched {
		items = append(items, m.entry)
	}

	return BinActivityView{
		Range:            normalizedRange,
		TotalMatched:     totalMatched,
		Items:            items,
		Incomplete:       incomplete,
		IncompleteReason: incompleteReason,
	}, nil
}

// --- Multi-Family #7: Transcode Coach ---

func isEventTranscoding(ev insightEvent) bool {
	return ev.playMethod == "transcode" ||
		strings.EqualFold(ev.videoDecision, "transcode") ||
		strings.EqualFold(ev.audioDecision, "transcode")
}

func classifyTranscodeReason(ev insightEvent) (reasonKey, reasonLabel, recommendation string) {
	joined := strings.ToLower(strings.Join(ev.adaptationReasons, " "))
	codec := strings.ToUpper(strings.TrimSpace(ev.sourceVideoCodec))

	switch {
	case strings.Contains(joined, "subtitle") || strings.Contains(joined, "burn") || strings.Contains(joined, "pgs") || strings.Contains(joined, "ass") || strings.Contains(joined, "vobsub"):
		return "subtitle_burn_in",
			"Subtitle burn-in",
			"Switch to SRT/WebVTT text subtitles instead of image-based (PGS/ASS) tracks, or disable subtitle burn-in in player settings for Direct Play."

	case strings.Contains(joined, "bitrate") || strings.Contains(joined, "bandwidth") || strings.Contains(joined, "quality") || strings.Contains(joined, "resolution") || strings.Contains(joined, "max_playback"):
		return "bitrate_limit",
			"Bitrate / quality limit",
			"Raise streaming quality to Original (Maximum) in your Silo player settings so your connection can Direct Play without re-encoding."

	case strings.Contains(joined, "hdr") || strings.Contains(joined, "tonemap") || strings.Contains(joined, "dolby_vision") || strings.Contains(joined, "dovi"):
		return "hdr_tonemap",
			"HDR tone mapping",
			"This client does not support native HDR/Dolby Vision Direct Play. Watch on an HDR-capable TV/app or pick an SDR version when available."

	case strings.Contains(joined, "video_codec") || strings.Contains(joined, "codec") || strings.Contains(joined, "hevc") || strings.Contains(joined, "h265") || strings.Contains(joined, "av1") || strings.Contains(joined, "vp9") || strings.Contains(joined, "mpeg") || strings.Contains(joined, "vc1"):
		lbl := "Unsupported video codec"
		if codec != "" {
			lbl = fmt.Sprintf("Unsupported video codec (%s)", codec)
		}
		return "video_codec",
			lbl,
			"This player cannot Direct Play the source video codec. Switch from a web browser to a native Silo app (Apple TV, Android TV, Shield, or desktop) for hardware Direct Play."

	case strings.Contains(joined, "audio") || strings.Contains(joined, "channel") || strings.Contains(joined, "dts") || strings.Contains(joined, "truehd") || strings.Contains(joined, "ac3") || strings.Contains(joined, "eac3"):
		return "audio_transcode",
			"Audio track incompatibility",
			"Select a stereo or AAC/AC3 audio track instead of TrueHD/DTS surround when watching on TV speakers, mobile devices, or browsers."

	case strings.Contains(joined, "container") || strings.Contains(joined, "remux") || strings.Contains(joined, "mkv"):
		return "container_remux",
			"Container incompatibility",
			"Use a native Silo TV or desktop app with full MKV Direct Play support instead of a web browser."
	}

	// Fallback classification from video/audio decisions and client name.
	if strings.EqualFold(ev.audioDecision, "transcode") && !strings.EqualFold(ev.videoDecision, "transcode") {
		return "audio_transcode",
			"Audio track incompatibility",
			"Select a stereo or AAC/AC3 audio track instead of surround/lossless audio to avoid server transcoding."
	}
	if codec != "" {
		return "video_codec",
			fmt.Sprintf("Unsupported video codec (%s)", codec),
			"This client cannot Direct Play the source video codec. Use a native Silo app (Apple TV, Android TV, desktop) instead of a web browser."
	}
	lowerClient := strings.ToLower(ev.clientName)
	if strings.Contains(lowerClient, "web") || strings.Contains(lowerClient, "chrome") || strings.Contains(lowerClient, "safari") || strings.Contains(lowerClient, "firefox") || strings.Contains(lowerClient, "edge") {
		return "browser_transcode",
			"Web browser transcoding",
			"Web browsers have limited codec support. Use a native Silo app and set streaming quality to Original for Direct Play."
	}
	return "general_transcode",
		"Server video transcoding",
		"Set streaming quality to Original in your player settings and use a native Silo app for Direct Play."
}

func buildTranscodeCoachTips(events []insightEvent, scope *binScope) []TranscodeCoachTip {
	type reasonStat struct {
		count          int
		label          string
		recommendation string
	}
	type memberCoachAccum struct {
		userID            int
		username          string
		subGroupName      string
		totalSessions     int
		transcodeSessions int
		reasons           map[string]*reasonStat
		clients           map[string]int
		sampleTitle       string
		sampleTitleAt     time.Time
	}

	byUser := make(map[int]*memberCoachAccum)
	for _, ev := range events {
		m, ok := scope.memberByID[ev.userID]
		if !ok {
			continue
		}
		acc, exists := byUser[ev.userID]
		if !exists {
			grp := scope.groupByID[m.NumericGroupID()]
			acc = &memberCoachAccum{
				userID:       ev.userID,
				username:     m.Username,
				subGroupName: grp.Name,
				reasons:      make(map[string]*reasonStat),
				clients:      make(map[string]int),
			}
			byUser[ev.userID] = acc
		}
		acc.totalSessions++
		if !isEventTranscoding(ev) {
			continue
		}
		acc.transcodeSessions++
		rKey, rLabel, rec := classifyTranscodeReason(ev)
		rs, ok := acc.reasons[rKey]
		if !ok {
			rs = &reasonStat{label: rLabel, recommendation: rec}
			acc.reasons[rKey] = rs
		}
		rs.count++
		if rLabel != "" && len(rLabel) > len(rs.label) {
			rs.label = rLabel
		}
		cName := strings.TrimSpace(ev.clientName)
		if cName == "" {
			cName = "Unknown Client"
		}
		acc.clients[cName]++
		refAt := ev.endedAt
		if refAt.IsZero() {
			refAt = ev.startedAt
		}
		if ev.title != "" && (acc.sampleTitle == "" || refAt.After(acc.sampleTitleAt)) {
			acc.sampleTitle = ev.title
			acc.sampleTitleAt = refAt
		}
	}

	tips := make([]TranscodeCoachTip, 0, len(byUser))
	for _, acc := range byUser {
		if acc.transcodeSessions == 0 {
			continue
		}
		bestReasonKey := ""
		var bestReason *reasonStat
		for k, rs := range acc.reasons {
			if bestReason == nil || rs.count > bestReason.count || (rs.count == bestReason.count && k < bestReasonKey) {
				bestReasonKey = k
				bestReason = rs
			}
		}
		bestClient := "Unknown Client"
		bestClientCount := -1
		for c, cnt := range acc.clients {
			if cnt > bestClientCount || (cnt == bestClientCount && c < bestClient) {
				bestClient = c
				bestClientCount = cnt
			}
		}
		tips = append(tips, TranscodeCoachTip{
			UserID:            acc.userID,
			Username:          acc.username,
			SubGroupName:      acc.subGroupName,
			ClientName:        bestClient,
			TranscodeSessions: acc.transcodeSessions,
			TotalSessions:     acc.totalSessions,
			TranscodePercent:  roundPercent(acc.transcodeSessions, acc.totalSessions),
			PrimaryReason:     bestReasonKey,
			ReasonLabel:       bestReason.label,
			Recommendation:    bestReason.recommendation,
			SampleTitle:       acc.sampleTitle,
		})
	}

	sort.Slice(tips, func(i, j int) bool {
		if tips[i].TranscodeSessions != tips[j].TranscodeSessions {
			return tips[i].TranscodeSessions > tips[j].TranscodeSessions
		}
		if tips[i].TranscodePercent != tips[j].TranscodePercent {
			return tips[i].TranscodePercent > tips[j].TranscodePercent
		}
		return strings.ToLower(tips[i].Username) < strings.ToLower(tips[j].Username)
	})
	if len(tips) > 8 {
		tips = tips[:8]
	}
	return tips
}

func (s *Service) buildMemberTranscodeTip(
	ctx context.Context,
	cl *siloclient.Client,
	scope *binScope,
	userID int,
	profileID string,
	liveSessions []siloclient.PlaybackSession,
	sessionsOK bool,
) *TranscodeCoachTip {
	now := s.now().UTC()
	since := now.Add(-7 * 24 * time.Hour)
	history, err := cl.ListPlaybackHistory(ctx, userID, profileID, since)
	return s.buildMemberTranscodeTipFromHistory(scope, userID, profileID, history, err == nil, liveSessions, sessionsOK, now)
}

func (s *Service) buildMemberTranscodeTipFromHistory(
	scope *binScope,
	userID int,
	profileID string,
	history []siloclient.PlaybackHistoryEntry,
	historyOK bool,
	liveSessions []siloclient.PlaybackSession,
	sessionsOK bool,
	now time.Time,
) *TranscodeCoachTip {
	since := now.Add(-7 * 24 * time.Hour)
	scopedProfID := strings.TrimSpace(profileID)

	events := make([]insightEvent, 0, len(history))
	seenSess := make(map[string]bool)
	if historyOK {
		for _, h := range history {
			if h.NumericUserID() != userID {
				continue
			}
			if scopedProfID != "" && strings.TrimSpace(h.ProfileID) != scopedProfID {
				continue
			}
			startedAt, _ := parseRFC3339Time(h.StartedAt)
			endedAt, endErr := parseRFC3339Time(h.EndedAt)
			if endErr == nil && endedAt.Before(since) {
				continue
			}
			if endErr != nil && !startedAt.IsZero() && startedAt.Before(since) {
				continue
			}
			if h.SessionID != "" {
				seenSess[h.SessionID] = true
			}
			events = append(events, insightEvent{
				userID:            userID,
				mediaItemID:       strings.TrimSpace(h.MediaItemID),
				title:             h.DisplayTitle(),
				mediaType:         strings.TrimSpace(h.MediaType),
				playMethod:        h.NormalizedPlayMethod(),
				clientName:        historyClientLabel(h),
				adaptationReasons: h.AdaptationReasons,
				videoDecision:     derefTrim(h.VideoDecision),
				audioDecision:     derefTrim(h.AudioDecision),
				sourceVideoCodec:  derefTrim(h.SourceVideoCodec),
				startedAt:         startedAt.UTC(),
				endedAt:           endedAt.UTC(),
				watchedSec:        h.WatchedSeconds(),
			})
		}
	}
	if sessionsOK {
		for _, sess := range liveSessions {
			if sess.NumericUserID() != userID {
				continue
			}
			if scopedProfID != "" && strings.TrimSpace(sess.ProfileID) != scopedProfID {
				continue
			}
			if sess.SessionID != "" && seenSess[sess.SessionID] {
				continue
			}
			cName := strings.TrimSpace(sess.ClientName)
			if cName == "" {
				cName = "Unknown Client"
			}
			events = append(events, insightEvent{
				userID:            userID,
				title:             sess.DisplayTitle(),
				mediaType:         strings.TrimSpace(sess.MediaType),
				playMethod:        normalizeLivePlayMethod(sess),
				clientName:        cName,
				adaptationReasons: sess.AdaptationReasons,
				videoDecision:     strings.TrimSpace(sess.VideoDecision),
				audioDecision:     strings.TrimSpace(sess.AudioDecision),
				sourceVideoCodec:  strings.TrimSpace(sess.SourceVideoCodec),
				isLive:            true,
				startedAt:         now,
				endedAt:           now,
			})
		}
	}

	tips := buildTranscodeCoachTips(events, scope)
	if len(tips) == 0 {
		return nil
	}
	tip := tips[0]
	return &tip
}

// --- Multi-Family #8: Password-Sharing & Device-Sprawl Detector ---

func eventDeviceFingerprintAndLabel(ev insightEvent) (fingerprint, label string) {
	cName := strings.TrimSpace(ev.clientName)
	plat := strings.TrimSpace(ev.devicePlatform)
	devID := strings.TrimSpace(ev.deviceID)

	if devID != "" {
		fingerprint = devID
	} else if cName != "" && cName != "Unknown Client" {
		if plat != "" {
			fingerprint = cName + "/" + plat
		} else {
			fingerprint = cName
		}
	} else if plat != "" {
		fingerprint = plat
	}

	switch {
	case cName != "" && cName != "Unknown Client":
		if plat != "" && !strings.Contains(strings.ToLower(cName), strings.ToLower(plat)) {
			label = fmt.Sprintf("%s (%s)", cName, plat)
		} else {
			label = cName
		}
	case plat != "":
		label = plat
	case devID != "":
		label = devID
	default:
		label = "Unknown Device"
	}
	return fingerprint, label
}

func eventInterval(ev insightEvent) (start, end time.Time, ok bool) {
	start = ev.startedAt
	end = ev.endedAt
	durSec := ev.watchedSec
	if durSec < 1 {
		durSec = 1
	}
	if start.IsZero() && !end.IsZero() {
		start = end.Add(-time.Duration(durSec) * time.Second)
	}
	if end.IsZero() && !start.IsZero() {
		end = start.Add(time.Duration(durSec) * time.Second)
	}
	if start.IsZero() || end.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	if !end.After(start) {
		end = start.Add(time.Second)
	}
	return start, end, true
}

func buildSharingAlerts(events []insightEvent, scope *binScope, now time.Time) []SharingAlert {
	type ipSpan struct {
		ip    string
		start time.Time
		end   time.Time
	}
	type memberSharingAccum struct {
		userID       int
		username     string
		subGroupName string
		ipSet        map[string]bool
		liveIPs      map[string]bool
		devFPSet     map[string]bool
		devLabels    map[string]bool
		spans        []ipSpan
		latestAt     time.Time
	}

	byUser := make(map[int]*memberSharingAccum)
	for _, ev := range events {
		m, ok := scope.memberByID[ev.userID]
		if !ok {
			continue
		}
		acc, exists := byUser[ev.userID]
		if !exists {
			grp := scope.groupByID[m.NumericGroupID()]
			acc = &memberSharingAccum{
				userID:       ev.userID,
				username:     m.Username,
				subGroupName: grp.Name,
				ipSet:        make(map[string]bool),
				liveIPs:      make(map[string]bool),
				devFPSet:     make(map[string]bool),
				devLabels:    make(map[string]bool),
			}
			byUser[ev.userID] = acc
		}

		refAt := ev.endedAt
		if refAt.IsZero() {
			refAt = ev.startedAt
		}
		if refAt.After(acc.latestAt) {
			acc.latestAt = refAt
		}

		if ev.clientIP != "" {
			acc.ipSet[ev.clientIP] = true
			if ev.isLive {
				acc.liveIPs[ev.clientIP] = true
			}
			if st, en, ok := eventInterval(ev); ok {
				acc.spans = append(acc.spans, ipSpan{ip: ev.clientIP, start: st, end: en})
			}
		}

		fp, lbl := eventDeviceFingerprintAndLabel(ev)
		if fp != "" {
			acc.devFPSet[fp] = true
			acc.devLabels[lbl] = true
		}
	}

	alerts := make([]SharingAlert, 0)
	for _, acc := range byUser {
		ips := make([]string, 0, len(acc.ipSet))
		for ip := range acc.ipSet {
			ips = append(ips, ip)
		}
		sort.Strings(ips)
		sampleIPs := ips
		if len(sampleIPs) > 6 {
			sampleIPs = sampleIPs[:6]
		}

		devs := make([]string, 0, len(acc.devLabels))
		for lbl := range acc.devLabels {
			devs = append(devs, lbl)
		}
		sort.Strings(devs)
		sampleDevs := devs
		if len(sampleDevs) > 6 {
			sampleDevs = sampleDevs[:6]
		}

		detectedAt := acc.latestAt
		if detectedAt.IsZero() {
			detectedAt = now
		}

		// 1. Simultaneous playback from multiple distinct IPs (live or >=30s overlap in history).
		var simDetected bool
		var simIPA, simIPB string
		var simAt time.Time
		if len(acc.liveIPs) >= 2 {
			liveList := make([]string, 0, len(acc.liveIPs))
			for ip := range acc.liveIPs {
				liveList = append(liveList, ip)
			}
			sort.Strings(liveList)
			simDetected = true
			simIPA, simIPB = liveList[0], liveList[1]
			simAt = now
		} else if len(acc.spans) >= 2 {
			for i := 0; i < len(acc.spans); i++ {
				for j := i + 1; j < len(acc.spans); j++ {
					a, b := acc.spans[i], acc.spans[j]
					if a.ip == b.ip {
						continue
					}
					ovStart := a.start
					if b.start.After(ovStart) {
						ovStart = b.start
					}
					ovEnd := a.end
					if b.end.Before(ovEnd) {
						ovEnd = b.end
					}
					if ovEnd.Sub(ovStart) >= 30*time.Second {
						if !simDetected || ovStart.After(simAt) {
							simDetected = true
							simAt = ovStart
							if a.ip < b.ip {
								simIPA, simIPB = a.ip, b.ip
							} else {
								simIPA, simIPB = b.ip, a.ip
							}
						}
					}
				}
			}
		}

		if simDetected {
			alerts = append(alerts, SharingAlert{
				UserID:          acc.userID,
				Username:        acc.username,
				SubGroupName:    acc.subGroupName,
				Kind:            "simultaneous_multi_ip",
				Severity:        "high",
				Title:           "Simultaneous multi-IP playback",
				Detail:          fmt.Sprintf("%s streamed simultaneously from %s and %s.", acc.username, simIPA, simIPB),
				DistinctIPs:     len(ips),
				DistinctDevices: len(acc.devFPSet),
				SampleIPs:       sampleIPs,
				SampleDevices:   sampleDevs,
				DetectedAt:      simAt.UTC().Format(time.RFC3339),
			})
		}

		// 2. IP sprawl (>=4 medium, >=6 high).
		if len(ips) >= 4 {
			sev := "medium"
			if len(ips) >= 6 {
				sev = "high"
			}
			alerts = append(alerts, SharingAlert{
				UserID:          acc.userID,
				Username:        acc.username,
				SubGroupName:    acc.subGroupName,
				Kind:            "ip_sprawl",
				Severity:        sev,
				Title:           fmt.Sprintf("IP sprawl (%d locations)", len(ips)),
				Detail:          fmt.Sprintf("%s streamed from %d distinct IP addresses in this window.", acc.username, len(ips)),
				DistinctIPs:     len(ips),
				DistinctDevices: len(acc.devFPSet),
				SampleIPs:       sampleIPs,
				SampleDevices:   sampleDevs,
				DetectedAt:      detectedAt.UTC().Format(time.RFC3339),
			})
		}

		// 3. Device sprawl (>=5 distinct devices).
		if len(acc.devFPSet) >= 5 {
			alerts = append(alerts, SharingAlert{
				UserID:          acc.userID,
				Username:        acc.username,
				SubGroupName:    acc.subGroupName,
				Kind:            "device_sprawl",
				Severity:        "medium",
				Title:           fmt.Sprintf("Device sprawl (%d devices)", len(acc.devFPSet)),
				Detail:          fmt.Sprintf("%s played on %d distinct devices in this window.", acc.username, len(acc.devFPSet)),
				DistinctIPs:     len(ips),
				DistinctDevices: len(acc.devFPSet),
				SampleIPs:       sampleIPs,
				SampleDevices:   sampleDevs,
				DetectedAt:      detectedAt.UTC().Format(time.RFC3339),
			})
		}
	}

	kindOrder := map[string]int{
		"simultaneous_multi_ip": 0,
		"ip_sprawl":             1,
		"device_sprawl":         2,
	}
	sort.Slice(alerts, func(i, j int) bool {
		si := 1
		if alerts[i].Severity == "high" {
			si = 0
		}
		sj := 1
		if alerts[j].Severity == "high" {
			sj = 0
		}
		if si != sj {
			return si < sj
		}
		if kindOrder[alerts[i].Kind] != kindOrder[alerts[j].Kind] {
			return kindOrder[alerts[i].Kind] < kindOrder[alerts[j].Kind]
		}
		if alerts[i].DistinctIPs != alerts[j].DistinctIPs {
			return alerts[i].DistinctIPs > alerts[j].DistinctIPs
		}
		return strings.ToLower(alerts[i].Username) < strings.ToLower(alerts[j].Username)
	})
	return alerts
}

// --- Multi-Family #9: Owner Pool Contention & Upgrade Radar ---

func (s *Service) recordPoolContentionAndAlerts(ctx context.Context) {
	st, cl, err := s.deps()
	if err != nil {
		return
	}
	s.recordPoolContentionAndAlertsWithSnapshot(ctx, st, cl, nil)
}

func (s *Service) recordPoolContentionAndAlertsWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) {
	bins := st.ListBins()
	if len(bins) == 0 {
		return
	}
	var groups []siloclient.AccessGroup
	var users []siloclient.AdminUser
	var sessions []siloclient.PlaybackSession
	if snap != nil && snap.sessionsOK {
		groups = snap.groups
		users = snap.users
		sessions = snap.sessions
	} else {
		var err error
		groups, err = cl.ListAccessGroups(ctx)
		if err != nil {
			return
		}
		users, err = cl.ListUsers(ctx)
		if err != nil {
			return
		}
		sessions, _, err = s.listSessionsByScope(ctx, cl)
		if err != nil {
			return
		}
	}

	groupByID := make(map[int64]siloclient.AccessGroup, len(groups))
	childrenByParent := make(map[int64][]siloclient.AccessGroup)
	for _, g := range groups {
		id := g.NumericID()
		groupByID[id] = g
		if pid := g.NumericParentID(); pid > 0 {
			childrenByParent[pid] = append(childrenByParent[pid], g)
		}
	}

	now := s.now().UTC()
	for _, staleBin := range bins {
		if ctx.Err() != nil {
			break
		}
		// F21: Reload fresh Bin state so deleted or reconfigured Bins are never mutated.
		bin, bErr := st.GetBin(staleBin.ID)
		if bErr != nil {
			continue
		}
		parent, ok := groupByID[bin.AccessGroupID]
		if !ok {
			continue
		}
		groupSet := map[int64]bool{bin.AccessGroupID: true}
		for _, ch := range childrenByParent[bin.AccessGroupID] {
			groupSet[ch.NumericID()] = true
		}
		memberByID := make(map[int]siloclient.AdminUser)
		for _, u := range users {
			if u.Role != "admin" && !u.IsOwner && groupSet[u.NumericGroupID()] {
				memberByID[u.NumericID()] = u
			}
		}

		activeStreams, activeTranscodes := 0, 0
		liveIPsByUser := make(map[int]map[string]bool)
		for _, sess := range sessions {
			uid := sess.NumericUserID()
			if _, ok := memberByID[uid]; !ok {
				continue
			}
			activeStreams++
			if sess.IsTranscoding() {
				activeTranscodes++
			}
			if ip := strings.TrimSpace(sess.ClientIP); ip != "" {
				if liveIPsByUser[uid] == nil {
					liveIPsByUser[uid] = make(map[string]bool)
				}
				liveIPsByUser[uid][ip] = true
			}
		}

		if err := st.RecordBinContentionSample(bin.ID, now, activeStreams, activeTranscodes, parent.GroupMaxStreams, parent.GroupMaxTranscodes); err != nil {
			s.recordMaintenancePersistenceError("record bin contention sample", err)
		}

		// Webhook: pool_saturated (30m cooldown per Bin & destination).
		streamFull := parent.GroupMaxStreams > 0 && activeStreams >= parent.GroupMaxStreams
		transcodeFull := parent.GroupMaxTranscodes > 0 && activeTranscodes >= parent.GroupMaxTranscodes
		if (streamFull || transcodeFull) && binHasEnabledWebhookEvent(bin, WebhookEventPoolSaturated) {
			desc := fmt.Sprintf("%s reached its pool ceiling (%d/%d streams, %d/%d transcodes).",
				bin.Name, activeStreams, parent.GroupMaxStreams, activeTranscodes, parent.GroupMaxTranscodes)
			s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventPoolSaturated, "pool", 30*time.Minute, webhookMessage{
				Title:       fmt.Sprintf("Bin Pool Saturated: %s", bin.Name),
				Description: desc,
				Color:       0xef4444,
				Fields: []webhookField{
					{Name: "Active Streams", Value: fmt.Sprintf("%d / %d", activeStreams, parent.GroupMaxStreams), Inline: true},
					{Name: "Active Transcodes", Value: fmt.Sprintf("%d / %d", activeTranscodes, parent.GroupMaxTranscodes), Inline: true},
				},
				Timestamp: now,
			})
		}

		// Webhook: sharing_alert (6h cooldown per user & destination when live sessions span >=2 IPs).
		if binHasEnabledWebhookEvent(bin, WebhookEventSharingAlert) {
			for uid, ipSet := range liveIPsByUser {
				if len(ipSet) < 2 {
					continue
				}
				ips := make([]string, 0, len(ipSet))
				for ip := range ipSet {
					ips = append(ips, ip)
				}
				sort.Strings(ips)
				username := memberByID[uid].Username
				s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventSharingAlert, fmt.Sprintf("simultaneous_multi_ip:%d", uid), 6*time.Hour, webhookMessage{
					Title:       fmt.Sprintf("Simultaneous Multi-IP Playback: %s", username),
					Description: fmt.Sprintf("%s is currently streaming simultaneously from %d different IP addresses (%s).", username, len(ips), strings.Join(ips, ", ")),
					Color:       0xf97316,
					Fields: []webhookField{
						{Name: "Member", Value: username, Inline: true},
						{Name: "IP Addresses", Value: strings.Join(ips, ", "), Inline: true},
					},
					Timestamp: now,
				})
			}
		}
	}
}

func buildOwnerUpgradeRadar(
	bins []store.Bin,
	groupByID map[int64]siloclient.AccessGroup,
	childrenByParent map[int64][]siloclient.AccessGroup,
	nonAdminMembers []siloclient.AdminUser,
	sessions []siloclient.PlaybackSession,
	now time.Time,
) []BinUpgradeRadarRow {
	cutoff := now.Add(-7 * 24 * time.Hour)
	rows := make([]BinUpgradeRadarRow, 0, len(bins))

	for _, p := range bins {
		parent := groupByID[p.AccessGroupID]
		groupSet := map[int64]bool{p.AccessGroupID: true}
		for _, ch := range childrenByParent[p.AccessGroupID] {
			groupSet[ch.NumericID()] = true
		}
		memberIDs := make(map[int]bool)
		for _, u := range nonAdminMembers {
			if groupSet[u.NumericGroupID()] {
				memberIDs[u.NumericID()] = true
			}
		}

		activeStreams, activeTranscodes := 0, 0
		for _, sess := range sessions {
			if !memberIDs[sess.NumericUserID()] {
				continue
			}
			activeStreams++
			if sess.IsTranscoding() {
				activeTranscodes++
			}
		}

		streamHits7d, transcodeHits7d := 0, 0
		samplePeakStreams, samplePeakTranscodes := 0, 0
		for _, sm := range p.Contention.Samples {
			if sm.At.Before(cutoff) {
				continue
			}
			if sm.ActiveStreams > samplePeakStreams {
				samplePeakStreams = sm.ActiveStreams
			}
			if sm.ActiveTranscodes > samplePeakTranscodes {
				samplePeakTranscodes = sm.ActiveTranscodes
			}
			if sm.StreamFull {
				streamHits7d++
			}
			if sm.TranscodeFull {
				transcodeHits7d++
			}
		}

		storedPeakStreams := samplePeakStreams
		storedPeakTranscodes := samplePeakTranscodes
		if len(p.Contention.Samples) == 0 {
			storedPeakStreams = p.Contention.PeakStreams7d
			storedPeakTranscodes = p.Contention.PeakTranscodes7d
		}
		peakStreams := max(storedPeakStreams, activeStreams)
		peakTranscodes := max(storedPeakTranscodes, activeTranscodes)
		peakStreamPct := roundPercent(peakStreams, parent.GroupMaxStreams)
		peakTranscodePct := roundPercent(peakTranscodes, parent.GroupMaxTranscodes)
		seatUtilPct := roundPercent(len(memberIDs), p.MaxAccounts)

		streamSatNow := parent.GroupMaxStreams > 0 && activeStreams >= parent.GroupMaxStreams
		transcodeSatNow := parent.GroupMaxTranscodes > 0 && activeTranscodes >= parent.GroupMaxTranscodes
		seatsFull := p.MaxAccounts > 0 && len(memberIDs) >= p.MaxAccounts

		status := "healthy"
		switch {
		case streamHits7d >= 2 || transcodeHits7d >= 2 || streamSatNow || transcodeSatNow || peakStreamPct >= 100 || peakTranscodePct >= 100 || seatsFull:
			status = "hot"
		case streamHits7d >= 1 || transcodeHits7d >= 1 || peakStreamPct >= 75 || peakTranscodePct >= 75 || seatUtilPct >= 80:
			status = "warm"
		}

		var recParts []string
		if streamSatNow || streamHits7d >= 2 || peakStreamPct >= 100 {
			recParts = append(recParts, fmt.Sprintf("Stream pool hit %d/%d — consider raising Group Max Streams to %d.", peakStreams, parent.GroupMaxStreams, parent.GroupMaxStreams+2))
		} else if peakStreamPct >= 75 || streamHits7d >= 1 {
			recParts = append(recParts, fmt.Sprintf("Stream usage peaked at %.0f%% (%d/%d) — monitor for contention.", peakStreamPct, peakStreams, parent.GroupMaxStreams))
		}
		if transcodeSatNow || transcodeHits7d >= 2 || peakTranscodePct >= 100 {
			recParts = append(recParts, fmt.Sprintf("Transcode pool hit %d/%d — raise Group Max Transcodes or coach members toward Direct Play.", peakTranscodes, parent.GroupMaxTranscodes))
		} else if peakTranscodePct >= 75 || transcodeHits7d >= 1 {
			recParts = append(recParts, fmt.Sprintf("Transcodes peaked at %.0f%% (%d/%d).", peakTranscodePct, peakTranscodes, parent.GroupMaxTranscodes))
		}
		if seatsFull {
			recParts = append(recParts, fmt.Sprintf("Account seats full (%d/%d) — raise Max Accounts or prune dormant members.", len(memberIDs), p.MaxAccounts))
		} else if seatUtilPct >= 80 {
			recParts = append(recParts, fmt.Sprintf("Account seats at %.0f%% (%d/%d).", seatUtilPct, len(memberIDs), p.MaxAccounts))
		}
		recommendation := "Plenty of headroom across streams, transcodes, and account seats."
		if len(recParts) > 0 {
			recommendation = strings.Join(recParts, " ")
		}

		lastSat := ""
		if p.Contention.LastSaturatedAt != nil {
			lastSat = p.Contention.LastSaturatedAt.UTC().Format(time.RFC3339)
		} else if streamSatNow || transcodeSatNow {
			lastSat = now.UTC().Format(time.RFC3339)
		}

		rows = append(rows, BinUpgradeRadarRow{
			BinID:                     p.ID,
			BinName:                   p.Name,
			AccessGroupName:           parent.Name,
			MemberCount:               len(memberIDs),
			MaxAccounts:               p.MaxAccounts,
			GroupMaxStreams:           parent.GroupMaxStreams,
			GroupMaxTranscodes:        parent.GroupMaxTranscodes,
			ActiveStreams:             activeStreams,
			ActiveTranscodes:          activeTranscodes,
			PeakStreams7d:             peakStreams,
			PeakTranscodes7d:          peakTranscodes,
			StreamSaturationHits7d:    streamHits7d,
			TranscodeSaturationHits7d: transcodeHits7d,
			PeakStreamPct:             peakStreamPct,
			PeakTranscodePct:          peakTranscodePct,
			SeatUtilizationPct:        seatUtilPct,
			Status:                    status,
			Recommendation:            recommendation,
			LastSaturatedAt:           lastSat,
		})
	}

	statusRank := map[string]int{"hot": 0, "warm": 1, "healthy": 2}
	sort.Slice(rows, func(i, j int) bool {
		if statusRank[rows[i].Status] != statusRank[rows[j].Status] {
			return statusRank[rows[i].Status] < statusRank[rows[j].Status]
		}
		hitsI := rows[i].StreamSaturationHits7d + rows[i].TranscodeSaturationHits7d
		hitsJ := rows[j].StreamSaturationHits7d + rows[j].TranscodeSaturationHits7d
		if hitsI != hitsJ {
			return hitsI > hitsJ
		}
		maxPctI := math.Max(rows[i].PeakStreamPct, math.Max(rows[i].PeakTranscodePct, rows[i].SeatUtilizationPct))
		maxPctJ := math.Max(rows[j].PeakStreamPct, math.Max(rows[j].PeakTranscodePct, rows[j].SeatUtilizationPct))
		if maxPctI != maxPctJ {
			return maxPctI > maxPctJ
		}
		return strings.ToLower(rows[i].BinName) < strings.ToLower(rows[j].BinName)
	})
	return rows
}

// --- Feature 4: Dormant & Guest Account Auto-Expiry + Per-Member Notes ---

type BinLifecyclePolicyInput struct {
	DormantAutoDisableDays int  `json:"dormant_auto_disable_days"`
	SweepNow               bool `json:"sweep_now"`
}

type BinLifecyclePolicyResult struct {
	DormantAutoDisableDays int `json:"dormant_auto_disable_days"`
	SweptExpired           int `json:"swept_expired"`
	SweptDormant           int `json:"swept_dormant"`
}

type MemberLifecycleInput struct {
	ExpiresAt    *string `json:"expires_at,omitempty"`
	ClearExpiry  bool    `json:"clear_expiry,omitempty"`
	ExtendDays   int     `json:"extend_days,omitempty"`
	ExpiryAction string  `json:"expiry_action,omitempty"`
	Note         *string `json:"note,omitempty"`
}

type LifecycleSweepResult struct {
	BinsChecked            int      `json:"bins_checked"`
	DormantAutoDisableDays int      `json:"dormant_auto_disable_days,omitempty"`
	SweptExpired           int      `json:"swept_expired"`
	SweptDormant           int      `json:"swept_dormant"`
	ExpiredDisabled        int      `json:"expired_disabled"`
	ExpiredDeleted         int      `json:"expired_deleted"`
	DormantDisabled        int      `json:"dormant_disabled"`
	AffectedUsers          []string `json:"affected_users"`
}

func validateDormantDays(days int) error {
	if days != 0 && (days < 7 || days > 365) {
		return errBadRequest("Dormant auto-disable threshold must be 0 (disabled) or between 7 and 365 days.")
	}
	return nil
}

func validateExpiryAction(raw string, defaultDisable bool) (string, error) {
	act := strings.ToLower(strings.TrimSpace(raw))
	if act == "" {
		if defaultDisable {
			return "disable", nil
		}
		return "", nil
	}
	if act != "disable" && act != "delete" {
		return "", errBadRequest("expiry_action must be disable or delete.")
	}
	return act, nil
}

func parseLifecycleExpiry(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errBadRequest("expires_at cannot be empty.")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.UTC), nil
	}
	return time.Time{}, errBadRequest(fmt.Sprintf("Invalid expires_at %q (expected RFC3339 or YYYY-MM-DD).", raw))
}

func isMemberLifecycleEmpty(lc store.MemberLifecycle) bool {
	return lc.ExpiresAt == nil && strings.TrimSpace(lc.Note) == "" && lc.ExpiredAt == nil && lc.DormantAt == nil && lc.ReenabledAt == nil
}

func memberLastActivityTime(m siloclient.AdminUser, lc store.MemberLifecycle) (time.Time, bool) {
	var best time.Time
	has := false
	if m.LastActiveAt != nil && strings.TrimSpace(*m.LastActiveAt) != "" {
		if t, err := parseRFC3339Time(*m.LastActiveAt); err == nil {
			best = t.UTC()
			has = true
		}
	}
	if !has && strings.TrimSpace(m.CreatedAt) != "" {
		if t, err := parseRFC3339Time(m.CreatedAt); err == nil {
			best = t.UTC()
			has = true
		}
	}
	if lc.ReenabledAt != nil {
		rt := lc.ReenabledAt.UTC()
		if !has || rt.After(best) {
			best = rt
			has = true
		}
	}
	return best, has
}

func buildBinMemberView(m siloclient.AdminUser, scope *binScope, now time.Time) BinMemberView {
	uid := m.NumericID()
	grp := scope.groupByID[m.NumericGroupID()]
	isManager := slices.Contains(scope.bin.ManagerUserIDs, uid)
	lc := scope.bin.MemberLifecycles[uid]

	view := BinMemberView{
		AdminUser:    m,
		SubGroupName: grp.Name,
		IsSubGroup:   grp.NumericParentID() > 0,
		IsManager:    isManager,
		ManagerRole:  scope.bin.RoleForUser(uid),
		MemberNote:   lc.Note,
	}

	if lc.ExpiresAt != nil {
		formatted := lc.ExpiresAt.UTC().Format(time.RFC3339)
		view.ExpiresAt = &formatted
		if lc.ExpiryAction != "" {
			view.ExpiryAction = lc.ExpiryAction
		} else {
			view.ExpiryAction = "disable"
		}
		if !now.Before(*lc.ExpiresAt) {
			view.IsExpired = true
		}
	}

	if ref, ok := memberLastActivityTime(m, lc); ok && now.After(ref) {
		view.InactiveDays = int(now.Sub(ref) / (24 * time.Hour))
		if !isManager && scope.bin.DormantAutoDisableDays > 0 && view.InactiveDays >= scope.bin.DormantAutoDisableDays {
			view.IsDormant = true
		}
	}

	return view
}

func resolveMemberUpdateLifecycle(scope *binScope, member siloclient.AdminUser, in MemberUpdateInput, now time.Time) (store.MemberLifecycle, bool, error) {
	userID := member.NumericID()
	lc := scope.bin.MemberLifecycles[userID]
	changed := false
	isManager := slices.Contains(scope.bin.ManagerUserIDs, userID)

	expiresProvided := in.hasField("expires_at") || (in.providedFields == nil && in.ExpiresAt != nil)
	if expiresProvided {
		changed = true
		if in.ExpiresAt == nil || strings.TrimSpace(*in.ExpiresAt) == "" {
			lc.ExpiresAt = nil
			lc.ExpiredAt = nil
			lc.ExpiryAction = ""
		} else {
			if isManager {
				return store.MemberLifecycle{}, false, errBadRequest("Cannot set automatic expiry on a Bin Manager.")
			}
			exp, err := parseLifecycleExpiry(*in.ExpiresAt)
			if err != nil {
				return store.MemberLifecycle{}, false, err
			}
			lc.ExpiresAt = &exp
			lc.ExpiredAt = nil
			if strings.TrimSpace(in.ExpiryAction) != "" {
				act, err := validateExpiryAction(in.ExpiryAction, true)
				if err != nil {
					return store.MemberLifecycle{}, false, err
				}
				lc.ExpiryAction = act
			} else if lc.ExpiryAction == "" {
				lc.ExpiryAction = "disable"
			}
		}
	} else if in.hasField("expiry_action") || (in.providedFields == nil && strings.TrimSpace(in.ExpiryAction) != "") {
		if strings.TrimSpace(in.ExpiryAction) != "" {
			act, err := validateExpiryAction(in.ExpiryAction, true)
			if err != nil {
				return store.MemberLifecycle{}, false, err
			}
			if lc.ExpiresAt != nil {
				lc.ExpiryAction = act
				changed = true
			}
		}
	}

	noteProvided := in.hasField("member_note") || (in.providedFields == nil && strings.TrimSpace(in.MemberNote) != "")
	if noteProvided {
		note := strings.TrimSpace(in.MemberNote)
		if len(note) > 500 {
			return store.MemberLifecycle{}, false, errBadRequest("Member note must be 500 characters or fewer.")
		}
		lc.Note = note
		changed = true
	}

	if in.Enabled != nil && *in.Enabled && (!member.Enabled || lc.DormantAt != nil) {
		lc.DormantAt = nil
		stamp := now.UTC()
		lc.ReenabledAt = &stamp
		changed = true
	}

	return lc, changed, nil
}

func (s *Service) UpdateBinLifecyclePolicy(ctx context.Context, binID string, viewer Viewer, in BinLifecyclePolicyInput) (BinLifecyclePolicyResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinLifecyclePolicyResult{}, err
	}
	if err := validateDormantDays(in.DormantAutoDisableDays); err != nil {
		return BinLifecyclePolicyResult{}, err
	}
	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.DormantAutoDisableDays = in.DormantAutoDisableDays
		return nil
	})
	if err != nil {
		return BinLifecyclePolicyResult{}, err
	}
	scope.bin = updated

	detail := "Disabled dormant account auto-disable"
	if updated.DormantAutoDisableDays > 0 {
		detail = fmt.Sprintf("Auto-disable dormant accounts after %d days of inactivity", updated.DormantAutoDisableDays)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "lifecycle.policy_update",
		Target:        updated.Name,
		Detail:        detail,
	})

	res := BinLifecyclePolicyResult{
		DormantAutoDisableDays: updated.DormantAutoDisableDays,
	}
	if in.SweepNow {
		sweep := s.sweepBinWithScope(ctx, st, cl, scope, viewer.UserID, viewer.UserName, nil)
		res.SweptExpired = sweep.ExpiredDisabled + sweep.ExpiredDeleted
		res.SweptDormant = sweep.DormantDisabled
	}
	return res, nil
}

func (s *Service) UpdateMemberLifecycle(ctx context.Context, binID string, userID int, viewer Viewer, in MemberLifecycleInput) (BinMemberView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinMemberView{}, err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return BinMemberView{}, err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return BinMemberView{}, errForbidden("Only a server administrator can modify another Bin Manager's lifecycle.")
	}
	if in.ExtendDays < 0 || in.ExtendDays > 3650 {
		return BinMemberView{}, errBadRequest("extend_days must be between 0 and 3650.")
	}
	action, err := validateExpiryAction(in.ExpiryAction, false)
	if err != nil {
		return BinMemberView{}, err
	}

	isManager := isProtectedBinManager(scope.bin, userID)
	settingExpiry := in.ExtendDays > 0 || (in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "")
	if settingExpiry && isManager {
		return BinMemberView{}, errBadRequest("Cannot set automatic expiry on a Bin Manager.")
	}

	var parsedExpiry *time.Time
	if in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) != "" && in.ExtendDays == 0 && !in.ClearExpiry {
		t, err := parseLifecycleExpiry(*in.ExpiresAt)
		if err != nil {
			return BinMemberView{}, err
		}
		parsedExpiry = &t
	}

	if in.Note != nil && len(strings.TrimSpace(*in.Note)) > 500 {
		return BinMemberView{}, errBadRequest("Member note must be 500 characters or fewer.")
	}

	now := s.now().UTC()
	lc := scope.bin.MemberLifecycles[userID]
	reenabled := false
	auditParts := make([]string, 0, 3)

	switch {
	case in.ExtendDays > 0:
		base := now
		if lc.ExpiresAt != nil && lc.ExpiresAt.After(base) {
			base = *lc.ExpiresAt
		}
		nextExp := base.Add(time.Duration(in.ExtendDays) * 24 * time.Hour)
		lc.ExpiresAt = &nextExp
		lc.ExpiredAt = nil
		if action != "" {
			lc.ExpiryAction = action
		} else if lc.ExpiryAction == "" {
			lc.ExpiryAction = "disable"
		}
		if !member.Enabled {
			freshUser, etag, err := cl.GetUser(ctx, userID)
			if err != nil {
				return BinMemberView{}, err
			}
			if _, err := validateFreshUserInBin(ctx, cl, scope.bin, userID, freshUser); err != nil {
				return BinMemberView{}, err
			}
			if !canMutateCoManager(viewer, scope.bin, userID) {
				return BinMemberView{}, errForbidden("Only a server administrator can modify another Bin Manager's lifecycle.")
			}
			body := map[string]any{
				"role":            freshUser.Role,
				"access_group_id": strconv.FormatInt(freshUser.NumericGroupID(), 10),
				"enabled":         true,
			}
			if err := cl.UpdateUser(ctx, userID, etag, body, viewer.UserID); err != nil {
				return BinMemberView{}, err
			}
			if refreshed, _, err := cl.GetUser(ctx, userID); err == nil {
				member = refreshed
			} else {
				member = freshUser
				member.Enabled = true
			}
			lc.DormantAt = nil
			stamp := now
			lc.ReenabledAt = &stamp
			reenabled = true
		}
		part := fmt.Sprintf("Extended expiry by +%dd (expires %s)", in.ExtendDays, nextExp.Format("2006-01-02"))
		if reenabled {
			part += "; re-enabled account"
		}
		auditParts = append(auditParts, part)

	case in.ClearExpiry || (in.ExpiresAt != nil && strings.TrimSpace(*in.ExpiresAt) == ""):
		lc.ExpiresAt = nil
		lc.ExpiredAt = nil
		lc.ExpiryAction = ""
		auditParts = append(auditParts, "Cleared automatic expiry")

	case parsedExpiry != nil:
		lc.ExpiresAt = parsedExpiry
		lc.ExpiredAt = nil
		if action != "" {
			lc.ExpiryAction = action
		} else if lc.ExpiryAction == "" {
			lc.ExpiryAction = "disable"
		}
		auditParts = append(auditParts, fmt.Sprintf("Set expiry to %s (%s)", parsedExpiry.Format("2006-01-02"), lc.ExpiryAction))

	case action != "" && lc.ExpiresAt != nil:
		lc.ExpiryAction = action
		auditParts = append(auditParts, fmt.Sprintf("Set expiry action to %s", action))
	}

	if in.Note != nil {
		lc.Note = strings.TrimSpace(*in.Note)
		if lc.Note == "" {
			auditParts = append(auditParts, "Cleared member note")
		} else {
			auditParts = append(auditParts, "Updated member note")
		}
	}

	updatedBin, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if p.MemberLifecycles == nil {
			p.MemberLifecycles = make(map[int]store.MemberLifecycle)
		}
		if isMemberLifecycleEmpty(lc) {
			delete(p.MemberLifecycles, userID)
		} else {
			p.MemberLifecycles[userID] = lc
		}
		return nil
	})
	if err != nil {
		return BinMemberView{}, err
	}
	scope.bin = updatedBin
	scope.memberByID[userID] = member

	detail := "Updated member lifecycle"
	if len(auditParts) > 0 {
		detail = strings.Join(auditParts, " · ")
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.lifecycle",
		Target:        member.Username,
		Detail:        detail,
	})

	return buildBinMemberView(member, scope, now), nil
}

func binHasLifecycleRules(p store.Bin) bool {
	if p.DormantAutoDisableDays > 0 {
		return true
	}
	for _, lc := range p.MemberLifecycles {
		if lc.ExpiresAt != nil {
			return true
		}
	}
	return false
}

func (s *Service) SweepAllLifecycles(ctx context.Context) (LifecycleSweepResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return LifecycleSweepResult{}, err
	}
	return s.sweepAllLifecyclesWithSnapshot(ctx, st, cl, nil)
}

func (s *Service) reconcilePendingGuestsWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) {
	pending := st.ListPendingGuests()
	if len(pending) == 0 {
		return
	}
	var users []siloclient.AdminUser
	var groups []siloclient.AccessGroup
	if snap != nil {
		users = snap.users
		groups = snap.groups
	} else {
		var err error
		users, err = cl.ListUsers(ctx)
		if err != nil {
			return
		}
		groups, err = cl.ListAccessGroups(ctx)
		if err != nil {
			return
		}
	}
	parentByGroup := make(map[int64]int64, len(groups))
	for _, g := range groups {
		parentByGroup[g.NumericID()] = g.NumericParentID()
	}
	inGroupHierarchy := func(userGID, rootGID int64) bool {
		if rootGID <= 0 {
			return true
		}
		return userGID == rootGID || (userGID > 0 && parentByGroup[userGID] == rootGID)
	}
	now := s.now().UTC()
	for _, intent := range pending {
		var matched *siloclient.AdminUser
		for i := range users {
			u := &users[i]
			if u.Role != "user" || u.IsOwner {
				continue
			}
			if intent.UserID > 0 && u.NumericID() == intent.UserID {
				matched = u
				break
			}
			if strings.EqualFold(strings.TrimSpace(u.Username), strings.TrimSpace(intent.Username)) {
				if intent.Email == "" || strings.EqualFold(strings.TrimSpace(u.Email), strings.TrimSpace(intent.Email)) {
					matched = u
					break
				}
			}
		}
		if matched == nil {
			// Only drop an unmatched pending intent once past expiry and full user list succeeded.
			if !now.Before(intent.ExpiresAt) {
				_ = st.DeletePendingGuest(intent.ID)
			}
			continue
		}
		uid := matched.NumericID()
		exp := intent.ExpiresAt.UTC()
		action := intent.ExpiryAction
		if action == "" {
			action = "delete"
		}
		lc := store.MemberLifecycle{
			ExpiresAt:    &exp,
			ExpiryAction: action,
			Note:         intent.Note,
		}
		attached := false
		if intent.BinID != "" {
			unlock := s.lockBin(intent.BinID)
			bin, bErr := st.GetBin(intent.BinID)
			if bErr == nil && inGroupHierarchy(matched.NumericGroupID(), bin.AccessGroupID) {
				if _, fErr := st.FinalizePendingGuest(bin.ID, intent.ID, uid, lc); fErr == nil {
					attached = true
				}
			}
			unlock()
		}
		if !attached {
			if _, dErr := st.DetachPendingGuest(intent.ID, uid, matched.Username, "pending_reconcile"); dErr != nil {
				s.recordMaintenancePersistenceError("detach reconciled pending guest", dErr)
			}
		}
	}
}

func (s *Service) sweepDetachedLifecyclesWithSnapshot(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	cachedSessions []siloclient.PlaybackSession,
) LifecycleSweepResult {
	res := LifecycleSweepResult{
		AffectedUsers: []string{},
	}
	now := s.now().UTC()
	sessionsFetched := cachedSessions != nil
	liveSessions := cachedSessions
	teardownMemberSessions := func(uid int, reason string) {
		_, _ = cl.RevokeAllUserLoginSessions(ctx, uid, 0)
		if !s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) || !s.hasSessionsSummaryScope(ctx) {
			return
		}
		if !sessionsFetched {
			sessionsFetched = true
			if ls, _, err := s.listSessionsByScope(ctx, cl); err == nil {
				liveSessions = ls
			}
		}
		for _, sess := range liveSessions {
			if sess.NumericUserID() == uid && strings.TrimSpace(sess.SessionID) != "" {
				_ = cl.TerminateSession(ctx, sess.SessionID, reason, 0)
			}
		}
	}

	for _, dl := range st.ListDetachedLifecycles() {
		if dl.Status != store.DetachedLifecyclePending || now.Before(dl.ExpiresAt) {
			continue
		}
		unlock := s.lockBin("detached-lc:" + dl.ID)
		freshUser, etag, err := cl.GetUser(ctx, dl.UserID)
		if err != nil {
			if siloclient.IsStatus(err, http.StatusNotFound) {
				stamp := now
				dl.Status = store.DetachedLifecycleCompleted
				dl.CompletedAt = &stamp
				dl.LastError = ""
				_, _ = st.UpsertDetachedLifecycle(dl)
				unlock()
				continue
			}
			dl.LastError = err.Error()
			_, _ = st.UpsertDetachedLifecycle(dl)
			unlock()
			continue
		}
		if freshUser.NumericID() != dl.UserID || freshUser.Role != "user" || freshUser.IsOwner {
			stamp := now
			dl.Status = store.DetachedLifecycleCompleted
			dl.CompletedAt = &stamp
			dl.LastError = ""
			_, _ = st.UpsertDetachedLifecycle(dl)
			unlock()
			continue
		}
		if dl.OriginalGroupID > 0 {
			if _, grpErr := validateFreshGroupInBin(ctx, cl, store.Bin{AccessGroupID: dl.OriginalGroupID}, freshUser.NumericGroupID()); grpErr != nil {
				var svcErr *Error
				if (errors.As(grpErr, &svcErr) && svcErr.Status == http.StatusForbidden) || siloclient.IsStatus(grpErr, http.StatusNotFound) {
					stamp := now
					dl.Status = store.DetachedLifecycleCompleted
					dl.CompletedAt = &stamp
					dl.LastError = ""
					_, _ = st.UpsertDetachedLifecycle(dl)
					unlock()
					continue
				}
				dl.LastError = grpErr.Error()
				_, _ = st.UpsertDetachedLifecycle(dl)
				unlock()
				continue
			}
		}

		action := dl.ExpiryAction
		if action == "" {
			action = "disable"
		}
		expDate := dl.ExpiresAt.UTC().Format("2006-01-02")
		if action == "delete" {
			if delErr := cl.DeleteUser(ctx, dl.UserID, etag, 0); delErr != nil && !siloclient.IsStatus(delErr, http.StatusNotFound) {
				dl.LastError = delErr.Error()
				_, _ = st.UpsertDetachedLifecycle(dl)
				unlock()
				continue
			}
			teardownMemberSessions(dl.UserID, "Guest pass expired.")
			stamp := now
			dl.Status = store.DetachedLifecycleCompleted
			dl.CompletedAt = &stamp
			dl.LastError = ""
			dl.Username = freshUser.Username
			_, _ = st.UpsertDetachedLifecycle(dl)
			res.ExpiredDeleted++
			res.SweptExpired++
			res.AffectedUsers = append(res.AffectedUsers, freshUser.Username)
			_ = s.recordAudit(st, store.AuditEntry{
				BinID:         dl.OriginBinID,
				BinName:       dl.OriginBinName,
				ActorUsername: "lifecycle",
				Action:        "member.auto_delete",
				Target:        freshUser.Username,
				Detail:        fmt.Sprintf("Detached guest pass expired on %s (%s) — account deleted automatically", expDate, dl.Reason),
			})
		} else {
			if freshUser.Enabled {
				body := map[string]any{
					"role":            freshUser.Role,
					"access_group_id": strconv.FormatInt(freshUser.NumericGroupID(), 10),
					"enabled":         false,
				}
				if updErr := cl.UpdateUser(ctx, dl.UserID, etag, body, 0); updErr != nil && !siloclient.IsStatus(updErr, http.StatusNotFound) {
					dl.LastError = updErr.Error()
					_, _ = st.UpsertDetachedLifecycle(dl)
					unlock()
					continue
				}
				teardownMemberSessions(dl.UserID, "Guest pass expired — account disabled.")
				res.ExpiredDisabled++
				res.SweptExpired++
				res.AffectedUsers = append(res.AffectedUsers, freshUser.Username)
				_ = s.recordAudit(st, store.AuditEntry{
					BinID:         dl.OriginBinID,
					BinName:       dl.OriginBinName,
					ActorUsername: "lifecycle",
					Action:        "member.auto_expire",
					Target:        freshUser.Username,
					Detail:        fmt.Sprintf("Detached guest pass expired on %s (%s) — account disabled automatically", expDate, dl.Reason),
				})
			}
			stamp := now
			dl.Status = store.DetachedLifecycleCompleted
			dl.CompletedAt = &stamp
			dl.LastError = ""
			dl.Username = freshUser.Username
			_, _ = st.UpsertDetachedLifecycle(dl)
		}
		unlock()
	}
	st.PruneOldDetachedLifecycles(now.Add(-30 * 24 * time.Hour))
	return res
}

func (s *Service) sweepAllLifecyclesWithSnapshot(ctx context.Context, st *store.Store, cl *siloclient.Client, snap *siloSnapshot) (LifecycleSweepResult, error) {
	total := LifecycleSweepResult{
		AffectedUsers: []string{},
	}
	var liveSessions []siloclient.PlaybackSession
	if snap != nil && snap.sessionsOK {
		liveSessions = snap.sessions
	}

	// F06: Reconcile any write-ahead PendingGuestIntents first so orphan guests
	// created before a crash or persistence failure are attached and swept.
	s.reconcilePendingGuestsWithSnapshot(ctx, st, cl, snap)

	for _, bin := range st.ListBins() {
		if ctx.Err() != nil {
			break
		}
		if !binHasLifecycleRules(bin) {
			continue
		}
		// F21: Test hook right between ListBins() and acquiring the Bin lock.
		s.invokeBeforeBackgroundBinLockHook("lifecycle", bin.ID)

		unlock := s.lockBin(bin.ID)
		freshBin, bErr := st.GetBin(bin.ID)
		if bErr != nil || !binHasLifecycleRules(freshBin) {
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
		binRes := s.sweepBinWithScope(ctx, st, cl, scope, 0, "lifecycle", liveSessions)
		unlock()
		if binRes.ExpiredDisabled+binRes.ExpiredDeleted+binRes.DormantDisabled > 0 {
			s.invalidateReadCache()
		}
		total.BinsChecked += binRes.BinsChecked
		total.ExpiredDisabled += binRes.ExpiredDisabled
		total.ExpiredDeleted += binRes.ExpiredDeleted
		total.DormantDisabled += binRes.DormantDisabled
		total.SweptExpired += binRes.SweptExpired
		total.SweptDormant += binRes.SweptDormant
		total.AffectedUsers = append(total.AffectedUsers, binRes.AffectedUsers...)
	}

	// F07: Always sweep independent detached guest lifecycle tombstones left
	// behind by deleted or rebound Bins.
	detRes := s.sweepDetachedLifecyclesWithSnapshot(ctx, st, cl, liveSessions)
	total.ExpiredDisabled += detRes.ExpiredDisabled
	total.ExpiredDeleted += detRes.ExpiredDeleted
	total.SweptExpired += detRes.SweptExpired
	total.AffectedUsers = append(total.AffectedUsers, detRes.AffectedUsers...)

	return total, nil
}

func (s *Service) SweepBinLifecycle(ctx context.Context, binID string, viewer Viewer) (LifecycleSweepResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return LifecycleSweepResult{}, err
	}
	// Reconcile any write-ahead PendingGuestIntents belonging to this Bin while
	// holding its lock so manual "Sweep Now" immediately catches orphan guests.
	for _, intent := range st.ListPendingGuests() {
		if intent.BinID != scope.bin.ID {
			continue
		}
		for _, m := range scope.members {
			if m.Role != "user" || m.IsOwner {
				continue
			}
			matched := (intent.UserID > 0 && m.NumericID() == intent.UserID) ||
				(strings.EqualFold(strings.TrimSpace(m.Username), strings.TrimSpace(intent.Username)) &&
					(intent.Email == "" || strings.EqualFold(strings.TrimSpace(m.Email), strings.TrimSpace(intent.Email))))
			if !matched {
				continue
			}
			exp := intent.ExpiresAt.UTC()
			action := intent.ExpiryAction
			if action == "" {
				action = "delete"
			}
			if updatedBin, fErr := st.FinalizePendingGuest(scope.bin.ID, intent.ID, m.NumericID(), store.MemberLifecycle{
				ExpiresAt:    &exp,
				ExpiryAction: action,
				Note:         intent.Note,
			}); fErr == nil {
				scope.bin = updatedBin
			}
			break
		}
	}
	return s.sweepBinWithScope(ctx, st, cl, scope, viewer.UserID, viewer.UserName, nil), nil
}

func (s *Service) sweepBinWithScope(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	actorUserID int,
	actorUsername string,
	cachedSessions []siloclient.PlaybackSession,
) LifecycleSweepResult {
	now := s.now().UTC()
	res := LifecycleSweepResult{
		BinsChecked:            1,
		DormantAutoDisableDays: scope.bin.DormantAutoDisableDays,
		AffectedUsers:          []string{},
	}
	if strings.TrimSpace(actorUsername) == "" {
		actorUsername = "lifecycle"
	}

	sessionsFetched := cachedSessions != nil
	liveSessions := cachedSessions
	teardownMemberSessions := func(uid int, reason string) {
		_, _ = cl.RevokeAllUserLoginSessions(ctx, uid, actorUserID)
		if !s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) || !s.hasSessionsSummaryScope(ctx) {
			return
		}
		if !sessionsFetched {
			sessionsFetched = true
			if ls, _, err := s.listSessionsByScope(ctx, cl); err == nil {
				liveSessions = ls
			}
		}
		for _, sess := range liveSessions {
			if sess.NumericUserID() == uid && strings.TrimSpace(sess.SessionID) != "" {
				_ = cl.TerminateSession(ctx, sess.SessionID, reason, actorUserID)
			}
		}
	}

	for _, m := range scope.members {
		uid := m.NumericID()
		if m.Role == "admin" || m.IsOwner || isProtectedBinManager(scope.bin, uid) {
			continue
		}

		// 1. Check guest / temporary account expiry.
		if lc, ok := scope.bin.MemberLifecycles[uid]; ok && lc.ExpiresAt != nil && !now.Before(*lc.ExpiresAt) {
			action := lc.ExpiryAction
			if action == "" {
				action = "disable"
			}
			expDate := lc.ExpiresAt.UTC().Format("2006-01-02")
			if action == "delete" {
				freshUser, etag, err := cl.GetUser(ctx, uid)
				if err == nil {
					if _, vErr := validateFreshUserInBin(ctx, cl, scope.bin, uid, freshUser); vErr != nil {
						continue
					}
					if err := cl.DeleteUser(ctx, uid, etag, actorUserID); err == nil {
						teardownMemberSessions(uid, "Guest pass expired.")
						if cErr := st.CleanupMemberState(scope.bin.ID, uid); cErr != nil {
							s.recordMaintenancePersistenceError("lifecycle delete cleanup member state", cErr)
						}
						res.ExpiredDeleted++
						res.AffectedUsers = append(res.AffectedUsers, freshUser.Username)
						_ = s.recordAudit(st, store.AuditEntry{
							BinID:         scope.bin.ID,
							ActorUserID:   actorUserID,
							ActorUsername: actorUsername,
							Action:        "member.auto_delete",
							Target:        freshUser.Username,
							Detail:        fmt.Sprintf("Guest pass expired on %s — account deleted automatically", expDate),
						})
						s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventMemberLifecycle, fmt.Sprintf("guest_delete:%d", uid), 0, webhookMessage{
							Title:       fmt.Sprintf("Guest Pass Expired: %s", freshUser.Username),
							Description: fmt.Sprintf("Guest account %s expired on %s and was deleted automatically.", freshUser.Username, expDate),
							Color:       0x64748b,
							Fields: []webhookField{
								{Name: "Guest Account", Value: freshUser.Username, Inline: true},
								{Name: "Action", Value: "Deleted", Inline: true},
							},
							Timestamp: now,
						})
						continue
					}
				}
			} else if m.Enabled {
				freshUser, etag, err := cl.GetUser(ctx, uid)
				if err == nil {
					if _, vErr := validateFreshUserInBin(ctx, cl, scope.bin, uid, freshUser); vErr != nil || !freshUser.Enabled {
						continue
					}
					body := map[string]any{
						"role":            freshUser.Role,
						"access_group_id": strconv.FormatInt(freshUser.NumericGroupID(), 10),
						"enabled":         false,
					}
					if err := cl.UpdateUser(ctx, uid, etag, body, actorUserID); err == nil {
						teardownMemberSessions(uid, "Guest pass expired — account disabled.")
						stamp := now
						if _, uErr := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
							if p.MemberLifecycles == nil {
								p.MemberLifecycles = make(map[int]store.MemberLifecycle)
							}
							cur := p.MemberLifecycles[uid]
							cur.ExpiredAt = &stamp
							p.MemberLifecycles[uid] = cur
							return nil
						}); uErr != nil {
							s.recordMaintenancePersistenceError("lifecycle expire mark expired_at", uErr)
						}
						res.ExpiredDisabled++
						res.AffectedUsers = append(res.AffectedUsers, freshUser.Username)
						_ = s.recordAudit(st, store.AuditEntry{
							BinID:         scope.bin.ID,
							ActorUserID:   actorUserID,
							ActorUsername: actorUsername,
							Action:        "member.auto_expire",
							Target:        freshUser.Username,
							Detail:        fmt.Sprintf("Guest pass expired on %s — account disabled automatically", expDate),
						})
						s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventMemberLifecycle, fmt.Sprintf("guest_disable:%d", uid), 0, webhookMessage{
							Title:       fmt.Sprintf("Guest Pass Expired: %s", freshUser.Username),
							Description: fmt.Sprintf("Guest account %s expired on %s and was disabled automatically.", freshUser.Username, expDate),
							Color:       0x64748b,
							Fields: []webhookField{
								{Name: "Guest Account", Value: freshUser.Username, Inline: true},
								{Name: "Action", Value: "Disabled", Inline: true},
							},
							Timestamp: now,
						})
						continue
					}
				}
			}
		}

		// 2. Check dormant auto-disable threshold.
		if scope.bin.DormantAutoDisableDays > 0 && m.Enabled {
			lc := scope.bin.MemberLifecycles[uid]
			ref, ok := memberLastActivityTime(m, lc)
			if !ok {
				continue
			}
			threshold := time.Duration(scope.bin.DormantAutoDisableDays) * 24 * time.Hour
			if now.Sub(ref) >= threshold {
				freshUser, etag, err := cl.GetUser(ctx, uid)
				if err == nil {
					if _, vErr := validateFreshUserInBin(ctx, cl, scope.bin, uid, freshUser); vErr != nil || !freshUser.Enabled {
						continue
					}
					if freshRef, freshOK := memberLastActivityTime(freshUser, lc); !freshOK || now.Sub(freshRef) < threshold {
						continue
					} else {
						ref = freshRef
					}
					body := map[string]any{
						"role":            freshUser.Role,
						"access_group_id": strconv.FormatInt(freshUser.NumericGroupID(), 10),
						"enabled":         false,
					}
					if err := cl.UpdateUser(ctx, uid, etag, body, actorUserID); err == nil {
						teardownMemberSessions(uid, "Account disabled due to inactivity.")
						stamp := now
						if _, uErr := st.UpdateBin(scope.bin.ID, func(p *store.Bin) error {
							if p.MemberLifecycles == nil {
								p.MemberLifecycles = make(map[int]store.MemberLifecycle)
							}
							cur := p.MemberLifecycles[uid]
							cur.DormantAt = &stamp
							p.MemberLifecycles[uid] = cur
							return nil
						}); uErr != nil {
							s.recordMaintenancePersistenceError("lifecycle dormant mark dormant_at", uErr)
						}
						res.DormantDisabled++
						res.AffectedUsers = append(res.AffectedUsers, freshUser.Username)
						inactiveDays := int(now.Sub(ref) / (24 * time.Hour))
						_ = s.recordAudit(st, store.AuditEntry{
							BinID:         scope.bin.ID,
							ActorUserID:   actorUserID,
							ActorUsername: actorUsername,
							Action:        "member.dormant_disable",
							Target:        freshUser.Username,
							Detail:        fmt.Sprintf("Inactive for %d days (threshold %dd) — account disabled automatically", inactiveDays, scope.bin.DormantAutoDisableDays),
						})
						s.dispatchBinWebhookEvent(ctx, scope.bin.ID, WebhookEventMemberLifecycle, fmt.Sprintf("dormant:%d", uid), 0, webhookMessage{
							Title:       fmt.Sprintf("Dormant Member Auto-Disabled: %s", freshUser.Username),
							Description: fmt.Sprintf("%s was inactive for %d days (threshold %dd) and was disabled automatically.", freshUser.Username, inactiveDays, scope.bin.DormantAutoDisableDays),
							Color:       0x64748b,
							Fields: []webhookField{
								{Name: "Member", Value: m.Username, Inline: true},
								{Name: "Inactive Days", Value: strconv.Itoa(inactiveDays), Inline: true},
								{Name: "Action", Value: "Disabled", Inline: true},
							},
							Timestamp: now,
						})
					}
				}
			}
		}
	}

	res.SweptExpired = res.ExpiredDisabled + res.ExpiredDeleted
	res.SweptDormant = res.DormantDisabled
	return res
}

// --- Feature 5: Quick Broadcast Message to Bin ---

type BinBroadcastInput struct {
	Message       string `json:"message"`
	TargetGroupID int64  `json:"target_group_id"`
}

type BinBroadcastResult struct {
	Sent       int      `json:"sent"`
	Skipped    int      `json:"skipped"`
	Recipients []string `json:"recipients"`
}

func (s *Service) BroadcastBinMessage(ctx context.Context, binID string, viewer Viewer, in BinBroadcastInput) (BinBroadcastResult, error) {
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return BinBroadcastResult{}, err
	}
	if !viewer.Admin && !scope.bin.AllowStopStreams {
		return BinBroadcastResult{}, errForbidden("Live Stream Controls are disabled for this Bin.")
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Broadcasting messages to live streams"); err != nil {
		return BinBroadcastResult{}, err
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		return BinBroadcastResult{}, errBadRequest("Broadcast message is required.")
	}
	if len(msg) > 300 {
		return BinBroadcastResult{}, errBadRequest("Broadcast message must be 300 characters or fewer.")
	}
	if in.TargetGroupID < 0 {
		return BinBroadcastResult{}, errBadRequest("Invalid target group ID.")
	}

	targetLabel := scope.bin.Name
	if in.TargetGroupID > 0 {
		grp, err := scope.assertGroupInBin(in.TargetGroupID)
		if err != nil {
			return BinBroadcastResult{}, err
		}
		targetLabel = grp.Name
	}

	sessions, _, err := s.listSessionsByScope(ctx, cl)
	if err != nil {
		return BinBroadcastResult{}, err
	}

	terms := s.currentTerms()
	res := BinBroadcastResult{
		Recipients: []string{},
	}
	seenRecipients := make(map[string]bool)

	for _, sess := range sessions {
		member, ok := scope.memberByID[sess.NumericUserID()]
		if !ok {
			continue
		}
		if in.TargetGroupID > 0 && member.NumericGroupID() != in.TargetGroupID {
			continue
		}
		if strings.TrimSpace(sess.SessionID) == "" {
			res.Skipped++
			continue
		}
		if err := cl.MessageSessionTitled(ctx, sess.SessionID, terms.ManagerRole, msg, viewer.UserID); err != nil {
			res.Skipped++
			continue
		}
		res.Sent++
		username := member.Username
		if username == "" {
			username = sess.Username
		}
		if username != "" && !seenRecipients[username] {
			seenRecipients[username] = true
			res.Recipients = append(res.Recipients, username)
		}
	}
	sort.Strings(res.Recipients)

	detail := fmt.Sprintf("Sent to 0 active streams: %s", msg)
	if len(res.Recipients) > 0 {
		detail = fmt.Sprintf("Sent to %s: %s", strings.Join(res.Recipients, ", "), msg)
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "session.broadcast",
		Target:        targetLabel,
		Detail:        detail,
	})

	return res, nil
}

// --- Member Login Sessions & Sign Out All Devices (Upstream #2568) ---

type MemberLoginSessionsView struct {
	UserID        int                       `json:"user_id"`
	Username      string                    `json:"username"`
	ActiveStreams int                       `json:"active_streams"`
	Sessions      []siloclient.LoginSession `json:"sessions"`
}

type MemberSignOutResult struct {
	LoginSessionsRevoked int `json:"login_sessions_revoked"`
	StreamsStopped       int `json:"streams_stopped"`
}

func (s *Service) ListMemberLoginSessions(ctx context.Context, binID string, userID int, viewer Viewer) (MemberLoginSessionsView, error) {
	_, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return MemberLoginSessionsView{}, err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return MemberLoginSessionsView{}, err
	}
	sessions, err := cl.ListUserLoginSessions(ctx, userID)
	if err != nil {
		return MemberLoginSessionsView{}, err
	}
	if sessions == nil {
		sessions = []siloclient.LoginSession{}
	}
	activeStreams := 0
	if live, _, err := s.listSessionsByScope(ctx, cl); err == nil {
		for _, sess := range live {
			if sess.NumericUserID() == userID {
				activeStreams++
			}
		}
	}
	return MemberLoginSessionsView{
		UserID:        userID,
		Username:      member.Username,
		ActiveStreams: activeStreams,
		Sessions:      sessions,
	}, nil
}

func (s *Service) RevokeMemberLoginSession(ctx context.Context, binID string, userID int, sessionID string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return err
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return errForbidden("Only a server administrator can revoke another Bin Manager's login sessions.")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errBadRequest("Session ID is required.")
	}
	deviceLabel := "device session"
	if sessions, err := cl.ListUserLoginSessions(ctx, userID); err == nil {
		for _, ls := range sessions {
			if ls.ID == sessionID {
				if name := strings.TrimSpace(ls.DeviceName); name != "" {
					deviceLabel = name
				} else if plat := strings.TrimSpace(ls.DevicePlatform); plat != "" {
					deviceLabel = plat + " session"
				}
				break
			}
		}
	}
	if err := cl.RevokeUserLoginSession(ctx, userID, sessionID, viewer.UserID); err != nil {
		return err
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.session_revoke",
		Target:        member.Username,
		Detail:        fmt.Sprintf("Signed out %s", deviceLabel),
	})
	return nil
}

func (s *Service) SignOutMemberAllDevices(ctx context.Context, binID string, userID int, viewer Viewer) (MemberSignOutResult, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return MemberSignOutResult{}, err
	}
	defer s.invalidateReadCache()
	member, err := scope.assertMemberInBin(userID)
	if err != nil {
		return MemberSignOutResult{}, err
	}
	if userID == viewer.UserID {
		return MemberSignOutResult{}, errBadRequest("You cannot sign out all devices on your own active account from here.")
	}
	if !canMutateCoManager(viewer, scope.bin, userID) {
		return MemberSignOutResult{}, errForbidden("Only a server administrator can sign out another Bin Manager's devices.")
	}
	revoked, err := cl.RevokeAllUserLoginSessions(ctx, userID, viewer.UserID)
	if err != nil {
		return MemberSignOutResult{}, err
	}
	stopped := 0
	if (viewer.Admin || scope.bin.AllowStopStreams) && s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) && s.hasSessionsSummaryScope(ctx) {
		if live, _, err := s.listSessionsByScope(ctx, cl); err == nil {
			for _, sess := range live {
				if sess.NumericUserID() == userID && strings.TrimSpace(sess.SessionID) != "" {
					if err := cl.TerminateSession(ctx, sess.SessionID, "Signed out from all devices by Bin Manager.", viewer.UserID); err == nil {
						stopped++
					}
				}
			}
		}
	}
	now := s.now().UTC()
	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "member.sign_out_all",
		Target:        member.Username,
		Detail:        fmt.Sprintf("Signed out all devices (%d login session(s) revoked, %d stream(s) stopped)", revoked, stopped),
	})
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventStreamStopped, fmt.Sprintf("signout:%d", userID), 0, webhookMessage{
		Title:       fmt.Sprintf("Member Signed Out of All Devices: %s", member.Username),
		Description: fmt.Sprintf("%s signed %s out of all devices (%d login session(s) revoked, %d stream(s) stopped).", viewer.UserName, member.Username, revoked, stopped),
		Color:       0xef4444,
		Fields: []webhookField{
			{Name: "Member", Value: member.Username, Inline: true},
			{Name: "Login Sessions Revoked", Value: strconv.Itoa(revoked), Inline: true},
			{Name: "Streams Stopped", Value: strconv.Itoa(stopped), Inline: true},
			{Name: "Triggered By", Value: viewer.UserName, Inline: true},
		},
		Timestamp: now,
	})
	return MemberSignOutResult{
		LoginSessionsRevoked: revoked,
		StreamsStopped:       stopped,
	}, nil
}
