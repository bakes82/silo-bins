package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/httproute"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/bakes82/silo-bins/internal/service"
	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
	"github.com/bakes82/silo-bins/internal/ui"
)

const (
	HeaderAccessGroupID       = "X-Silo-Access-Group-Id"
	HeaderParentAccessGroupID = "X-Silo-Parent-Access-Group-Id"
)

// ParseConfig extracts Bins connection settings from Runtime.Configure or
// ConfigurationChecks.TestConfiguration entries.
func ParseConfig(entries []*pluginv1.ConfigEntry) service.Config {
	cfg := service.Config{
		SiloBaseURL: "http://127.0.0.1:8080",
		DataDir:     "/var/lib/silo/silo-bins",
	}
	for _, entry := range entries {
		if entry == nil || entry.GetValue() == nil {
			continue
		}
		m := entry.GetValue().AsMap()
		if entry.GetKey() == "connection" {
			if v, ok := m["silo_base_url"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.SiloBaseURL = strings.TrimSpace(v)
			}
			if v, ok := m["api_key"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.APIKey = strings.TrimSpace(v)
			}
			if v, ok := m["data_dir"].(string); ok && strings.TrimSpace(v) != "" {
				cfg.DataDir = strings.TrimSpace(v)
			}
		}
	}
	cfg.CredentialProvider = hostCredentialProvider(cfg.SiloBaseURL, cfg.APIKey)
	return cfg
}

// Server implements Silo's HttpRoutes, ScheduledTask, and ConfigurationChecks
// gRPC services backed by *service.Service.
type Server struct {
	pluginv1.UnimplementedHttpRoutesServer
	pluginv1.UnimplementedScheduledTaskServer
	pluginv1.UnimplementedConfigurationChecksServer

	svc  *service.Service
	uiFS fs.FS
}

func New(svc *service.Service) *Server {
	return &Server{
		svc:  svc,
		uiFS: ui.DistFS(),
	}
}

func (s *Server) TestConfiguration(ctx context.Context, req *pluginv1.TestConfigurationRequest) (*pluginv1.TestConfigurationResponse, error) {
	cfg := ParseConfig(req.GetConfig())
	var ok bool
	var msg string
	if s.svc != nil {
		ok, msg = s.svc.CheckConfiguration(ctx, cfg)
	} else {
		ok, msg = service.TestConfiguration(ctx, cfg)
	}
	return &pluginv1.TestConfigurationResponse{
		Ok:      ok,
		Message: msg,
	}, nil
}

func (s *Server) Run(ctx context.Context, _ *pluginv1.RunScheduledTaskRequest) (*pluginv1.RunScheduledTaskResponse, error) {
	summary, err := s.svc.ReconcileAll(ctx)
	if err != nil {
		return nil, err
	}
	outMap := map[string]any{
		"bins_processed":                   summary.BinsProcessed,
		"collections_synced":               summary.CollectionsSynced,
		"home_layouts_applied":             summary.HomeLayoutsApplied,
		"home_schedules_synced":            summary.HomeSchedulesSynced,
		"mirror_cleanups_done":             summary.MirrorCleanupsDone,
		"requests_auto_approved":           summary.RequestsAutoApproved,
		"requests_auto_declined":           summary.RequestsAutoDeclined,
		"time_warnings_sent":               summary.TimeWarningsSent,
		"time_sessions_stopped":            summary.TimeSessionsStopped,
		"lifecycle_expired_swept":          summary.LifecycleExpiredSwept,
		"lifecycle_dormant_swept":          summary.LifecycleDormantSwept,
		"timed_passes_reverted":            summary.TimedPassesReverted,
		"request_ready_notifications_sent": summary.RequestReadyNotificationsSent,
		"deadline_exceeded":                summary.DeadlineExceeded,
	}
	if len(summary.SkippedBins) > 0 {
		skippedAny := make([]any, len(summary.SkippedBins))
		for i, id := range summary.SkippedBins {
			skippedAny[i] = id
		}
		outMap["skipped_bins"] = skippedAny
	}
	out, _ := structpb.NewStruct(outMap)
	return &pluginv1.RunScheduledTaskResponse{Output: out}, nil
}

func (s *Server) Handle(ctx context.Context, req *pluginv1.HandleHTTPRequest) (*pluginv1.HandleHTTPResponse, error) {
	method := strings.ToUpper(strings.TrimSpace(req.GetMethod()))
	path := normalizePath(req.GetPath())

	// Serve embedded Vite-built SPA and static assets for non-API GET routes.
	if method == http.MethodGet && !strings.HasPrefix(path, "/api/") && path != "/api" {
		return s.serveUI(path), nil
	}

	viewer, ok := viewerFromRequest(req)
	if !ok {
		return jsonError(http.StatusUnauthorized, "Authentication required."), nil
	}

	return s.dispatchAPI(ctx, method, path, req, viewer), nil
}

func (s *Server) dispatchAPI(ctx context.Context, method, path string, req *pluginv1.HandleHTTPRequest, viewer service.Viewer) *pluginv1.HandleHTTPResponse {
	segs := splitPath(path)
	if len(segs) < 2 || segs[0] != "api" {
		return jsonError(http.StatusNotFound, "API route not found.")
	}

	// GET /api/keepalive (lightweight session keepalive with zero upstream Silo scans)
	if len(segs) == 2 && segs[1] == "keepalive" && method == http.MethodGet {
		return respond(http.StatusOK, map[string]any{"ok": true}, nil)
	}

	// GET /api/bootstrap
	if len(segs) == 2 && segs[1] == "bootstrap" && method == http.MethodGet {
		out, err := s.svc.Bootstrap(ctx, viewer)
		return respond(http.StatusOK, out, err)
	}

	// --- Owner Setup (/api/owner/...) ---
	if segs[1] == "owner" {
		switch {
		case len(segs) == 3 && segs[2] == "title-unlock-recovery" && method == http.MethodGet:
			out, err := s.svc.GetOwnerTitleUnlockRecovery(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 5 && segs[2] == "title-unlock-recovery" && segs[4] == "retry" && method == http.MethodPost:
			out, err := s.svc.RetryOwnerTitleUnlockRecovery(ctx, segs[3], viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "overview" && method == http.MethodGet:
			out, err := s.svc.GetOwnerOverview(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "bins" && method == http.MethodPost:
			var in service.BinInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateBin(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		case len(segs) == 4 && segs[2] == "bins" && method == http.MethodPut:
			var in service.BinInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBin(ctx, viewer, segs[3], in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "bins" && method == http.MethodDelete:
			err := s.svc.DeleteBin(ctx, viewer, segs[3])
			return respondNoContent(err)
		case len(segs) == 3 && segs[2] == "templates" && method == http.MethodGet:
			out, err := s.svc.ListBinTemplates(ctx, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)
		case len(segs) == 3 && segs[2] == "templates" && method == http.MethodPost:
			var in service.BinTemplateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateBinTemplate(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		case len(segs) == 4 && segs[2] == "templates" && method == http.MethodPut:
			var in service.BinTemplateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinTemplate(ctx, viewer, segs[3], in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "templates" && method == http.MethodDelete:
			err := s.svc.DeleteBinTemplate(ctx, viewer, segs[3])
			return respondNoContent(err)
		case len(segs) == 4 && segs[2] == "demand-radar" && segs[3] == "approve" && method == http.MethodPost:
			var body struct {
				RequestIDs []string `json:"request_ids"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.ApproveCrossBinDemand(ctx, viewer, body.RequestIDs)
			return respond(http.StatusOK, out, err)
		// HH-18: Owner Service Health & Scheduled Maintenance Notices
		case len(segs) == 3 && segs[2] == "health" && method == http.MethodGet:
			out, err := s.svc.GetOwnerServiceHealth(ctx, viewer)
			return respond(http.StatusOK, out, err)
		// Issue #1: Silo API Key Scopes Detection & On-Demand Refresh
		case len(segs) == 3 && segs[2] == "scopes" && method == http.MethodGet:
			out, err := s.svc.GetOwnerServerCapabilities(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "scopes" && segs[3] == "refresh" && method == http.MethodPost:
			out, err := s.svc.RefreshServerCapabilities(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "maintenance-notices" && method == http.MethodGet:
			out, err := s.svc.ListOwnerMaintenanceNotices(ctx, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)
		case len(segs) == 3 && segs[2] == "maintenance-notices" && method == http.MethodPost:
			var in service.MaintenanceNoticeInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateMaintenanceNotice(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		case len(segs) == 4 && segs[2] == "maintenance-notices" && method == http.MethodPut:
			var in service.MaintenanceNoticeInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateMaintenanceNotice(ctx, viewer, segs[3], in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "maintenance-notices" && method == http.MethodDelete:
			out, err := s.svc.CancelMaintenanceNotice(ctx, viewer, segs[3])
			return respond(http.StatusOK, out, err)
		// HH-20: Owner Support Reports
		case len(segs) == 3 && segs[2] == "support-reports" && method == http.MethodGet:
			out, err := s.svc.ListOwnerSupportReports(ctx, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)
		// Server-Wide Variable Terminology Engine
		case len(segs) == 3 && segs[2] == "terminology" && method == http.MethodGet:
			out, err := s.svc.GetTerminology(viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "terminology" && method == http.MethodPut:
			var in service.TerminologyUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateTerminology(ctx, in, viewer)
			return respond(http.StatusOK, out, err)
		}
		return jsonError(http.StatusNotFound, "Owner route not found.")
	}

	// --- Internal Silo Pre-Play Admission & Completion Hooks (/api/internal/playback/...) (HH-08 / HH-03 / HH-09) ---
	if segs[1] == "internal" {
		switch {
		case len(segs) == 4 && segs[2] == "playback" && segs[3] == "evaluate" && method == http.MethodPost:
			var in service.PlaybackAdmissionRequest
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.EvaluatePlaybackAdmission(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "playback" && segs[3] == "complete" && method == http.MethodPost:
			var in service.PlaybackCompleteRequest
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CompletePlaybackAdmission(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		}
		return jsonError(http.StatusNotFound, "Internal route not found.")
	}

	// --- My Bin Member Self-Service (/api/my-bin/...) ---
	if segs[1] == "my-bin" {
		switch {
		case len(segs) == 2 && method == http.MethodGet:
			out, err := s.svc.GetMemberHub(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "status" && method == http.MethodGet:
			out, err := s.svc.GetMyBinStatus(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "library" && method == http.MethodGet:
			out, err := s.svc.GetMyBinLibrary(ctx, viewer)
			return respond(http.StatusOK, out, err)
		// HH-05: Member Media Request Progress & Follow Subscriptions
		case len(segs) == 3 && segs[2] == "requests" && method == http.MethodGet:
			out, err := s.svc.GetMyBinRequests(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "requests" && segs[3] == "follow" && method == http.MethodPost:
			var in service.FollowRequestInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.FollowMyBinRequest(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		case len(segs) == 5 && segs[2] == "requests" && segs[3] == "follow" && method == http.MethodDelete:
			return respondNoContent(s.svc.UnfollowMyBinRequest(ctx, viewer, segs[4]))
		// HH-06: Member-Safe My Devices & Active-Playback Self-Service
		case len(segs) == 3 && segs[2] == "devices" && method == http.MethodGet:
			limit := 25
			if rawLim := strings.TrimSpace(queryParam(req, "limit")); rawLim != "" {
				lim, err := strconv.Atoi(rawLim)
				if err != nil || lim < 0 {
					return jsonError(http.StatusBadRequest, "Invalid limit query parameter.")
				}
				limit = lim
			}
			offset := 0
			if rawOff := strings.TrimSpace(queryParam(req, "offset")); rawOff != "" {
				off, err := strconv.Atoi(rawOff)
				if err != nil || off < 0 {
					return jsonError(http.StatusBadRequest, "Invalid offset query parameter.")
				}
				offset = off
			}
			out, err := s.svc.GetMyBinDevices(ctx, viewer, limit, offset)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "devices" && segs[3] == "stop-playback" && method == http.MethodPost:
			var body struct {
				SessionID string `json:"session_id"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.StopMyPlaybackSession(ctx, viewer, body.SessionID)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "devices" && segs[3] == "sign-out" && method == http.MethodPost:
			var in service.MemberSignOutInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.SignOutMyDevice(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 5 && segs[2] == "devices" && segs[4] == "nickname" && method == http.MethodDelete:
			deviceKey, err := url.PathUnescape(segs[3])
			if err != nil || strings.TrimSpace(deviceKey) == "" {
				return jsonError(http.StatusBadRequest, "Invalid device key.")
			}
			out, err := s.svc.ForgetMyDeviceNickname(ctx, viewer, deviceKey)
			return respond(http.StatusOK, out, err)
		case len(segs) == 5 && segs[2] == "devices" && segs[4] == "nickname" && method == http.MethodPut:
			deviceKey, err := url.PathUnescape(segs[3])
			if err != nil || strings.TrimSpace(deviceKey) == "" {
				return jsonError(http.StatusBadRequest, "Invalid device key.")
			}
			var body struct {
				Nickname string `json:"nickname"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.RenameMyDeviceNickname(ctx, viewer, deviceKey, body.Nickname)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "catalog" && method == http.MethodGet:
			limit := 16
			if rawLim := strings.TrimSpace(queryParam(req, "limit")); rawLim != "" {
				lim, err := strconv.Atoi(rawLim)
				if err != nil || lim < 0 {
					return jsonError(http.StatusBadRequest, "Invalid limit query parameter.")
				}
				limit = lim
			}
			out, err := s.svc.SearchMyBinCatalogForPass(ctx, viewer, queryParam(req, "q"), limit)
			return respond(http.StatusOK, map[string]any{"items": out}, err)
		case len(segs) == 3 && segs[2] == "asks" && method == http.MethodPost:
			var in service.MemberAskCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateMyBinAsk(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		case len(segs) == 4 && segs[2] == "asks" && method == http.MethodDelete:
			return respondNoContent(s.svc.CancelMyBinAsk(ctx, viewer, segs[3]))
		case len(segs) == 4 && segs[2] == "time-bank" && segs[3] == "redeem" && method == http.MethodPost:
			var in service.TimeBankRedeemInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.RedeemMyBinTimeBank(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		// HH-20: Playback Help Flow & Redacted Diagnostic Summary
		case len(segs) == 4 && segs[2] == "help" && segs[3] == "diagnose" && method == http.MethodPost:
			var in service.PlaybackHelpDiagnoseInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.DiagnoseMyBinPlaybackHelp(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "help" && segs[3] == "report" && method == http.MethodPost:
			var in service.SupportReportSubmitInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.SubmitMyBinSupportReport(ctx, viewer, in)
			return respond(http.StatusCreated, out, err)
		}
		return jsonError(http.StatusNotFound, "My Bin route not found.")
	}

	// --- Bin Member Hub (/api/member/...) ---
	if segs[1] == "member" {
		switch {
		case len(segs) == 3 && segs[2] == "hub" && method == http.MethodGet:
			out, err := s.svc.GetMemberHub(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "apply-home" && method == http.MethodPost:
			out, err := s.svc.ApplyMemberHomeLayout(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 4 && segs[2] == "onboarding" && segs[3] == "complete" && method == http.MethodPost:
			var body struct {
				Completed bool `json:"completed"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CompleteMemberOnboarding(ctx, viewer, body.Completed)
			return respond(http.StatusOK, out, err)
		}
		return jsonError(http.StatusNotFound, "Member hub route not found.")
	}

	// --- In-App Notifications & Preferences (/api/notifications/...) (HH-04) ---
	if segs[1] == "notifications" {
		switch {
		case len(segs) == 2 && method == http.MethodGet:
			binFilter := queryParam(req, "bin_id")
			unreadOnly := strings.EqualFold(strings.TrimSpace(queryParam(req, "unread_only")), "true")
			out, err := s.svc.ListMyNotifications(ctx, viewer, binFilter, unreadOnly)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "read-all" && method == http.MethodPost:
			var body struct {
				BinID string `json:"bin_id"`
			}
			_ = decodeJSON(req.GetBody(), &body)
			marked, err := s.svc.MarkAllNotificationsRead(ctx, viewer, body.BinID)
			return respond(http.StatusOK, map[string]any{"marked_read": marked}, err)
		case len(segs) == 4 && segs[3] == "read" && method == http.MethodPost:
			return respondNoContent(s.svc.MarkNotificationRead(ctx, viewer, segs[2]))
		case len(segs) == 3 && segs[2] == "preferences" && method == http.MethodGet:
			out, err := s.svc.GetNotificationPreferences(ctx, viewer)
			return respond(http.StatusOK, out, err)
		case len(segs) == 3 && segs[2] == "preferences" && method == http.MethodPut:
			var in store.NotificationPreferences
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateNotificationPreferences(ctx, viewer, in)
			return respond(http.StatusOK, out, err)
		}
		return jsonError(http.StatusNotFound, "Notifications route not found.")
	}

	// --- Bin Manager Console (/api/bins/{binId}/...) ---
	if segs[1] == "bins" && len(segs) >= 4 {
		binID := segs[2]
		sub := segs[3:]

		switch {
		// GET /api/bins/{binId}/overview
		case len(sub) == 1 && sub[0] == "overview" && method == http.MethodGet:
			out, err := s.svc.GetBinOverview(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		// GET /api/bins/{binId}/live-status
		case len(sub) == 1 && sub[0] == "live-status" && method == http.MethodGet:
			out, err := s.svc.GetBinLiveStatus(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		// GET /api/bins/{binId}/household-summary (HH-01 + HH-07)
		case len(sub) == 1 && sub[0] == "household-summary" && method == http.MethodGet:
			out, err := s.svc.GetHouseholdSummary(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		// POST /api/bins/{binId}/people/quick-action (HH-01 profile-scoped +time / pause / unpause)
		case len(sub) == 2 && sub[0] == "people" && sub[1] == "quick-action" && method == http.MethodPost:
			var in service.HouseholdQuickActionInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.ExecuteHouseholdQuickAction(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		// HH-02: Simple Family Routines over Time Controls
		case len(sub) == 1 && sub[0] == "routines" && method == http.MethodGet:
			out, err := s.svc.ListFamilyRoutines(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "routines" && method == http.MethodPost:
			var in service.FamilyRoutineInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateFamilyRoutine(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "routines" && sub[1] == "preview" && method == http.MethodPost:
			var in service.FamilyRoutinePreviewInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.PreviewFamilyRoutine(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "routines" && method == http.MethodPut:
			var in service.FamilyRoutineInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateFamilyRoutine(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "routines" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteFamilyRoutine(ctx, binID, sub[1], viewer))

		// HH-18: Household Service Status & Safe Maintenance Notices
		case len(sub) == 1 && sub[0] == "service-status" && method == http.MethodGet:
			out, err := s.svc.GetBinServiceStatus(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		// HH-19: Holiday & One-Day Routine Exceptions
		case len(sub) == 1 && sub[0] == "routine-exceptions" && method == http.MethodGet:
			out, err := s.svc.ListRoutineExceptions(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "routine-exceptions" && method == http.MethodPost:
			var in service.RoutineExceptionInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateRoutineException(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "routine-exceptions" && method == http.MethodDelete:
			return respondNoContent(s.svc.CancelRoutineException(ctx, binID, sub[1], viewer))

		// HH-20: Bin-Scoped Support Reports (Bin Managers & Admins only)
		case len(sub) == 1 && sub[0] == "support-reports" && method == http.MethodGet:
			out, err := s.svc.ListBinSupportReports(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		// HH-03: Finish Current Item Exceptions
		case len(sub) == 2 && sub[0] == "exceptions" && sub[1] == "finish-item" && method == http.MethodPost:
			var in service.FinishCurrentItemCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateFinishCurrentItemException(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "exceptions" && method == http.MethodDelete:
			out, err := s.svc.RevokeFinishCurrentItemException(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		// HH-09: Bounded Movie Night Events
		case len(sub) == 1 && sub[0] == "movie-nights" && method == http.MethodGet:
			out, err := s.svc.ListMovieNights(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 2 && sub[0] == "movie-nights" && sub[1] == "preview" && method == http.MethodPost:
			var in service.MovieNightPreviewInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.PreviewMovieNight(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "movie-nights" && method == http.MethodPost:
			var in service.MovieNightCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateMovieNight(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "movie-nights" && method == http.MethodDelete:
			out, err := s.svc.CancelMovieNight(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		// HH-04: Unified Household Approval Inbox
		case len(sub) == 1 && sub[0] == "inbox" && method == http.MethodGet:
			out, err := s.svc.GetBinInbox(ctx, binID, queryParam(req, "type"), queryParam(req, "status"), viewer)
			return respond(http.StatusOK, out, err)

		// HH-13: Resumable Family Setup Checklist
		case len(sub) == 1 && sub[0] == "setup-checklist" && method == http.MethodGet:
			out, err := s.svc.GetBinSetupChecklist(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "setup-checklist" && method == http.MethodPut:
			var in service.BinSetupChecklistUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinSetupChecklist(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		// HH-17: Operational Household Activity Feed & Safe Compensating Actions
		case len(sub) == 1 && sub[0] == "activity-feed" && method == http.MethodGet:
			limit := 25
			if rawLim := strings.TrimSpace(queryParam(req, "limit")); rawLim != "" {
				lim, err := strconv.Atoi(rawLim)
				if err != nil || lim < 0 {
					return jsonError(http.StatusBadRequest, "Invalid limit query parameter.")
				}
				limit = lim
			}
			out, err := s.svc.GetHouseholdActivityFeed(ctx, binID, limit, queryParam(req, "cursor"), viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "activity-feed" && sub[2] == "undo" && method == http.MethodPost:
			eventID, err := url.PathUnescape(sub[1])
			if err != nil || strings.TrimSpace(eventID) == "" {
				return jsonError(http.StatusBadRequest, "Invalid activity event ID.")
			}
			var in service.HouseholdActivityUndoInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UndoHouseholdActivityEvent(ctx, binID, eventID, in, viewer)
			return respond(http.StatusOK, out, err)

		// HH-16: Connected Family Shelves & Permission-Filtered Home Screen Preview
		case len(sub) == 2 && sub[0] == "shelves" && sub[1] == "preview" && method == http.MethodPost:
			var in service.FamilyShelfPreviewInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.PreviewFamilyShelf(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "shelves" && sub[1] == "share" && method == http.MethodPost:
			var in service.FamilyShelfShareInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.ShareFamilyShelf(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		// GET /api/bins/{binId}/insights?range=today|7d|30d|90d
		case len(sub) == 1 && sub[0] == "insights" && method == http.MethodGet:
			out, err := s.svc.GetBinInsights(ctx, binID, queryParam(req, "range"), viewer)
			return respond(http.StatusOK, out, err)

		// GET /api/bins/{binId}/activity?range=...&user_id=...&method=...&location=...&outcome=...&q=...&limit=...
		case len(sub) == 1 && sub[0] == "activity" && method == http.MethodGet:
			var filterUID int
			if rawUID := strings.TrimSpace(queryParam(req, "user_id")); rawUID != "" {
				uid, err := strconv.Atoi(rawUID)
				if err != nil || uid < 0 {
					return jsonError(http.StatusBadRequest, "Invalid user_id query parameter.")
				}
				filterUID = uid
			}
			var limit int
			if rawLim := strings.TrimSpace(queryParam(req, "limit")); rawLim != "" {
				lim, err := strconv.Atoi(rawLim)
				if err != nil || lim < 0 {
					return jsonError(http.StatusBadRequest, "Invalid limit query parameter.")
				}
				limit = lim
			}
			out, err := s.svc.GetBinActivity(ctx, binID, service.BinActivityQuery{
				Range:       queryParam(req, "range"),
				UserID:      filterUID,
				ProfileName: queryParam(req, "profile_name"),
				Method:      queryParam(req, "method"),
				Location:    queryParam(req, "location"),
				Outcome:     queryParam(req, "outcome"),
				Query:       queryParam(req, "q"),
				Limit:       limit,
			}, viewer)
			return respond(http.StatusOK, out, err)

		// GET / PUT /api/bins/{binId}/onboarding (+ Sub-Bin overrides)
		case len(sub) == 1 && sub[0] == "onboarding" && method == http.MethodGet:
			out, err := s.svc.GetBinOnboarding(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "onboarding" && method == http.MethodPut:
			var in store.BinOnboardingConfig
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinOnboarding(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "onboarding" && sub[1] == "subbins" && method == http.MethodPut:
			gid, err := strconv.ParseInt(sub[2], 10, 64)
			if err != nil || gid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid Sub-Bin group ID.")
			}
			var in store.BinOnboardingConfig
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateSubBinOnboarding(ctx, binID, gid, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "onboarding" && sub[1] == "subbins" && method == http.MethodDelete:
			gid, err := strconv.ParseInt(sub[2], 10, 64)
			if err != nil || gid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid Sub-Bin group ID.")
			}
			out, err := s.svc.DeleteSubBinOnboarding(ctx, binID, gid, viewer)
			return respond(http.StatusOK, out, err)

		// POST /api/bins/{binId}/broadcast
		case len(sub) == 1 && sub[0] == "broadcast" && method == http.MethodPost:
			var in service.BinBroadcastInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.BroadcastBinMessage(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		// Lifecycle Policy & Manual Sweep
		case len(sub) == 1 && sub[0] == "lifecycle" && method == http.MethodPut:
			var in service.BinLifecyclePolicyInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinLifecyclePolicy(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "lifecycle" && sub[1] == "sweep" && method == http.MethodPost:
			out, err := s.svc.SweepBinLifecycle(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		// POST /api/bins/{binId}/sessions/{sessionId}/stop | message
		case len(sub) == 3 && sub[0] == "sessions" && sub[2] == "stop" && method == http.MethodPost:
			var body struct {
				Reason string `json:"reason"`
			}
			_ = decodeJSON(req.GetBody(), &body)
			return respondNoContent(s.svc.StopBinSession(ctx, binID, sub[1], body.Reason, viewer))

		case len(sub) == 3 && sub[0] == "sessions" && sub[2] == "message" && method == http.MethodPost:
			var body struct {
				Message string `json:"message"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			return respondNoContent(s.svc.MessageBinSession(ctx, binID, sub[1], body.Message, viewer))

		// Sub-Bins: POST /api/bins/{binId}/subbins, PUT/DELETE /api/bins/{binId}/subbins/{groupId}
		case len(sub) == 1 && sub[0] == "subbins" && method == http.MethodPost:
			var in service.SubBinInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateSubBin(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "subbins" && method == http.MethodPut:
			gid, err := strconv.ParseInt(sub[1], 10, 64)
			if err != nil || gid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid sub-bin group ID.")
			}
			var in service.SubBinInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateSubBin(ctx, binID, gid, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "subbins" && method == http.MethodDelete:
			gid, err := strconv.ParseInt(sub[1], 10, 64)
			if err != nil || gid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid sub-bin group ID.")
			}
			return respondNoContent(s.svc.DeleteSubBin(ctx, binID, gid, viewer))

		// GET /api/bins/{binId}/profiles
		case len(sub) == 1 && sub[0] == "profiles" && method == http.MethodGet:
			out, err := s.svc.ListBinMemberProfiles(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		// Members & Profiles
		case len(sub) == 1 && sub[0] == "members" && method == http.MethodPost:
			var in service.MemberCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateMember(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "members" && method == http.MethodPut:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			var in service.MemberUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateMember(ctx, binID, uid, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "members" && method == http.MethodDelete:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			return respondNoContent(s.svc.DeleteMember(ctx, binID, uid, viewer))

		case len(sub) == 3 && sub[0] == "members" && sub[2] == "lifecycle" && method == http.MethodPut:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			var in service.MemberLifecycleInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateMemberLifecycle(ctx, binID, uid, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "members" && sub[2] == "sessions" && method == http.MethodGet:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			out, err := s.svc.ListMemberLoginSessions(ctx, binID, uid, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 4 && sub[0] == "members" && sub[2] == "sessions" && method == http.MethodDelete:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			return respondNoContent(s.svc.RevokeMemberLoginSession(ctx, binID, uid, sub[3], viewer))

		case len(sub) == 3 && sub[0] == "members" && sub[2] == "sign-out-all" && method == http.MethodPost:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			out, err := s.svc.SignOutMemberAllDevices(ctx, binID, uid, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "members" && sub[2] == "profiles" && method == http.MethodGet:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			out, err := s.svc.ListMemberProfiles(ctx, binID, uid, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 3 && sub[0] == "members" && sub[2] == "profiles" && method == http.MethodPost:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			var in service.ProfileCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateMemberProfile(ctx, binID, uid, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 4 && sub[0] == "members" && sub[2] == "profiles" && method == http.MethodPatch:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			var in service.ProfileUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateMemberProfile(ctx, binID, uid, sub[3], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 4 && sub[0] == "members" && sub[2] == "profiles" && method == http.MethodDelete:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid member user ID.")
			}
			return respondNoContent(s.svc.DeleteMemberProfile(ctx, binID, uid, sub[3], viewer))

		// Shared Collections, Native Source Sharing & Catalog Search
		case len(sub) == 1 && sub[0] == "source-collections" && method == http.MethodGet:
			out, err := s.svc.ListSourceCollections(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 2 && sub[0] == "source-collections" && sub[1] == "share" && method == http.MethodPut:
			var in service.ShareSourceCollectionInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.ToggleSourceCollectionShare(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "catalog" && method == http.MethodGet:
			q := queryParam(req, "q")
			out, err := s.svc.SearchBinCatalog(ctx, binID, q, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "collections" && method == http.MethodPost:
			var in service.SharedCollectionInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateCollection(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "collections" && method == http.MethodPut:
			var in service.SharedCollectionInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateCollection(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "collections" && method == http.MethodDelete:
			cleanup := queryParam(req, "cleanup_mirrors") != "false"
			out, err := s.svc.DeleteCollectionWithResult(ctx, binID, sub[1], cleanup, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "collections" && sub[2] == "sync" && method == http.MethodPost:
			out, err := s.svc.SyncCollection(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		// Default Home Layout
		case len(sub) == 1 && sub[0] == "home-layout" && method == http.MethodGet:
			out, err := s.svc.GetHomeLayout(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "home-layout" && method == http.MethodPut:
			var in service.HomeLayoutSaveInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.SaveHomeLayout(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "home-layout" && sub[1] == "push" && method == http.MethodPost:
			var body struct {
				UserID int `json:"user_id"`
			}
			_ = decodeJSON(req.GetBody(), &body)
			out, err := s.svc.PushHomeLayout(ctx, binID, body.UserID, viewer)
			return respond(http.StatusOK, out, err)

		// Scoped Default Home Screens (Sub-Bin / Member overrides)
		case len(sub) == 2 && sub[0] == "home-layout" && sub[1] == "scopes" && method == http.MethodPut:
			var in service.ScopedHomeLayoutUpsertInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpsertScopedHomeLayout(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "home-layout" && sub[1] == "scopes" && method == http.MethodDelete:
			out, err := s.svc.DeleteScopedHomeLayout(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 4 && sub[0] == "home-layout" && sub[1] == "scopes" && sub[3] == "push" && method == http.MethodPost:
			out, err := s.svc.PushScopedHomeLayout(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		// Scheduled Seasonal Home Screens
		case len(sub) == 2 && sub[0] == "home-layout" && sub[1] == "schedules" && method == http.MethodPost:
			var in service.ScheduledHomeLayoutInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateScheduledHomeLayout(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 3 && sub[0] == "home-layout" && sub[1] == "schedules" && sub[2] == "restore-default" && method == http.MethodPost:
			out, err := s.svc.RestoreDefaultHomeLayout(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "home-layout" && sub[1] == "schedules" && method == http.MethodPut:
			var in service.ScheduledHomeLayoutInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateScheduledHomeLayout(ctx, binID, sub[2], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "home-layout" && sub[1] == "schedules" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteScheduledHomeLayout(ctx, binID, sub[2], viewer))

		case len(sub) == 4 && sub[0] == "home-layout" && sub[1] == "schedules" && sub[3] == "activate" && method == http.MethodPost:
			out, err := s.svc.ActivateScheduledHomeLayout(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		// Invites, Invite Codes & Requests
		case len(sub) == 1 && sub[0] == "invites-and-requests" && method == http.MethodGet:
			out, err := s.svc.GetBinInvitesAndRequests(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "invites" && method == http.MethodPost:
			var in service.BinInviteCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateBinInvite(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "invites" && method == http.MethodDelete:
			return respondNoContent(s.svc.RevokeBinInvite(ctx, binID, sub[1], viewer))

		case len(sub) == 3 && sub[0] == "invites" && sub[2] == "complete-helper" && method == http.MethodPost:
			var in service.CompleteHelperInviteInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CompleteHelperInvite(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "invite-codes" && method == http.MethodPost:
			var in service.BinInviteCodeCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateBinInviteCode(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 3 && sub[0] == "invite-codes" && sub[2] == "top-up" && method == http.MethodPost:
			var body struct {
				AdditionalUses int `json:"additional_uses"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.TopUpBinInviteCode(ctx, binID, sub[1], body.AdditionalUses, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "invite-codes" && method == http.MethodPut:
			var in service.BinInviteCodeUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinInviteCode(ctx, binID, sub[1], in, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "invite-codes" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteBinInviteCode(ctx, binID, sub[1], viewer))

		// Libraries & Timed Passes
		case len(sub) == 1 && sub[0] == "libraries" && method == http.MethodGet:
			out, err := s.svc.ListBinLibraries(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "passes" && method == http.MethodGet:
			out, err := s.svc.ListBinTimedPasses(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "passes" && method == http.MethodPost:
			var in service.TimedPassCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateBinTimedPass(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && (sub[0] == "timed-passes" || sub[0] == "passes") && sub[1] == "preview" && method == http.MethodPost:
			var in service.TimedPassCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.PreviewTimedPass(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && (sub[0] == "timed-passes" || sub[0] == "passes") && sub[2] == "retry-revert" && method == http.MethodPost:
			out, err := s.svc.RetryTimedPassRevert(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "passes" && method == http.MethodDelete:
			out, err := s.svc.RevokeBinTimedPass(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		// Instant QR-Code Guest Pass
		case len(sub) == 1 && sub[0] == "guest-pass" && method == http.MethodPost:
			var in service.GuestPassCreateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateGuestPass(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		// Per-Bin Multi-Destination Webhooks & Weekly Digest
		case len(sub) == 1 && sub[0] == "webhooks" && method == http.MethodGet:
			out, err := s.svc.GetBinWebhooks(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "webhooks" && method == http.MethodPut:
			var in service.BinWebhookInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinWebhooks(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "webhooks" && sub[1] == "test" && method == http.MethodPost:
			out, err := s.svc.TestBinWebhook(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "webhooks" && sub[1] == "digest-now" && method == http.MethodPost:
			out, err := s.svc.SendBinWeeklyDigestNow(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "webhooks" && sub[1] == "digest" && sub[2] == "send" && method == http.MethodPost:
			out, err := s.svc.SendBinWeeklyDigestNow(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "webhooks" && sub[1] == "destinations" && method == http.MethodPost:
			var in service.WebhookDestinationInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateWebhookDestination(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 3 && sub[0] == "webhooks" && sub[1] == "destinations" && method == http.MethodPut:
			var in service.WebhookDestinationInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateWebhookDestination(ctx, binID, sub[2], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "webhooks" && sub[1] == "destinations" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteWebhookDestination(ctx, binID, sub[2], viewer))

		case len(sub) == 4 && sub[0] == "webhooks" && sub[1] == "destinations" && sub[3] == "test" && method == http.MethodPost:
			out, err := s.svc.TestWebhookDestination(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 4 && sub[0] == "webhooks" && sub[1] == "destinations" && sub[3] == "rotate-secret" && method == http.MethodPost:
			out, err := s.svc.RotateWebhookDestinationSecret(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 5 && sub[0] == "webhooks" && sub[1] == "destinations" && sub[3] == "digest" && sub[4] == "send" && method == http.MethodPost:
			out, err := s.svc.SendWebhookDestinationDigestNow(ctx, binID, sub[2], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "requests" && (sub[2] == "approve" || sub[2] == "decline") && method == http.MethodPost:
			var body struct {
				Reason string `json:"reason"`
			}
			_ = decodeJSON(req.GetBody(), &body)
			return respondNoContent(s.svc.ModerateBinRequest(ctx, binID, sub[1], sub[2], body.Reason, viewer))

		// Smart Request Auto-Moderation Rules
		case len(sub) == 1 && sub[0] == "request-rules" && method == http.MethodGet:
			out, err := s.svc.ListRequestAutoRules(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 1 && sub[0] == "request-rules" && method == http.MethodPost:
			var in service.RequestAutoRuleInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateRequestAutoRule(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "request-rules" && sub[1] == "run-now" && method == http.MethodPost:
			out, err := s.svc.RunRequestAutoRulesNow(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "request-rules" && sub[1] == "preview" && method == http.MethodPost:
			var body struct {
				IncludeDisabled *bool `json:"include_disabled"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			includeDisabled := true
			if body.IncludeDisabled != nil {
				includeDisabled = *body.IncludeDisabled
			}
			out, err := s.svc.PreviewRequestAutoRules(ctx, binID, viewer, includeDisabled)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "request-rules" && method == http.MethodPut:
			var in service.RequestAutoRuleInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateRequestAutoRule(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "request-rules" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteRequestAutoRule(ctx, binID, sub[1], viewer))

		// Time Controls
		case len(sub) == 1 && sub[0] == "time-controls" && method == http.MethodGet:
			out, err := s.svc.GetBinTimeControls(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 1 && sub[0] == "time-controls" && method == http.MethodPost:
			var in service.TimeRuleInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.CreateTimeRule(ctx, binID, viewer, in)
			return respond(http.StatusCreated, out, err)

		case len(sub) == 2 && sub[0] == "time-controls" && sub[1] == "enforce-now" && method == http.MethodPost:
			out, err := s.svc.EnforceBinTimeControls(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "time-controls" && method == http.MethodPut:
			var in service.TimeRuleInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateTimeRule(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "time-controls" && method == http.MethodDelete:
			return respondNoContent(s.svc.DeleteTimeRule(ctx, binID, sub[1], viewer))

		case len(sub) == 3 && sub[0] == "time-controls" && sub[2] == "log" && method == http.MethodGet:
			out, err := s.svc.GetTimeRuleLog(ctx, binID, sub[1], viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "time-controls" && sub[2] == "bonus" && method == http.MethodPost:
			var body struct {
				Minutes int    `json:"minutes"`
				Reset   bool   `json:"reset"`
				Note    string `json:"note"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.AdjustTimeRuleBudgetWithNote(ctx, binID, sub[1], body.Minutes, body.Reset, body.Note, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "time-controls" && sub[2] == "freeze" && method == http.MethodPost:
			var body struct {
				DurationMinutes int    `json:"duration_minutes"`
				Reason          string `json:"reason"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.SetTimeRuleFreeze(ctx, binID, sub[1], body.DurationMinutes, body.Reason, viewer)
			return respond(http.StatusOK, out, err)

		// Co-Manager Scoped Permissions (Manager vs. Helper)
		case len(sub) == 1 && sub[0] == "managers" && method == http.MethodPost:
			var body struct {
				UserID int    `json:"user_id"`
				Role   string `json:"role"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.AddBinManager(ctx, binID, body.UserID, body.Role, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "managers" && method == http.MethodDelete:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid manager user ID.")
			}
			out, err := s.svc.RemoveBinManager(ctx, binID, uid, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "managers" && sub[2] == "role" && method == http.MethodPut:
			uid, err := strconv.Atoi(sub[1])
			if err != nil || uid <= 0 {
				return jsonError(http.StatusBadRequest, "Invalid manager user ID.")
			}
			var body struct {
				Role string `json:"role"`
			}
			if err := decodeJSON(req.GetBody(), &body); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinManagerRole(ctx, binID, uid, body.Role, viewer)
			return respond(http.StatusOK, out, err)

		// Friendly Device Nicknames & New-Device Alerts
		case len(sub) == 1 && sub[0] == "devices" && method == http.MethodGet:
			out, err := s.svc.ListBinDevices(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "devices" && sub[1] == "settings" && method == http.MethodPut:
			var in service.BinDeviceAlertSettingsInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinDeviceAlertSettings(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "devices" && method == http.MethodPut:
			deviceKey, err := url.PathUnescape(sub[1])
			if err != nil || strings.TrimSpace(deviceKey) == "" {
				return jsonError(http.StatusBadRequest, "Invalid device key.")
			}
			var in service.BinDeviceUpdateInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinDevice(ctx, binID, deviceKey, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "devices" && method == http.MethodDelete:
			deviceKey, err := url.PathUnescape(sub[1])
			if err != nil || strings.TrimSpace(deviceKey) == "" {
				return jsonError(http.StatusBadRequest, "Invalid device key.")
			}
			return respondNoContent(s.svc.DeleteBinDevice(ctx, binID, deviceKey, viewer))

		// Screen-Time Bank & Rewards
		case len(sub) == 1 && sub[0] == "time-bank" && method == http.MethodGet:
			out, err := s.svc.GetBinTimeBank(ctx, binID, viewer)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "time-bank" && sub[1] == "config" && method == http.MethodPut:
			var in store.ScreenTimeBankConfig
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.UpdateBinTimeBankConfig(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 2 && sub[0] == "time-bank" && sub[1] == "adjust" && method == http.MethodPost:
			var in service.TimeBankAdjustInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.AdjustBinTimeBank(ctx, binID, viewer, in)
			return respond(http.StatusOK, out, err)

		// "Ask Manager" Self-Service Requests Inbox
		case len(sub) == 1 && sub[0] == "asks" && method == http.MethodGet:
			out, err := s.svc.ListBinMemberAsks(ctx, binID, viewer)
			return respond(http.StatusOK, map[string]any{"items": out}, err)

		case len(sub) == 3 && sub[0] == "asks" && sub[2] == "approve" && method == http.MethodPost:
			var in service.MemberAskResolveInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.ApproveBinMemberAsk(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)

		case len(sub) == 3 && sub[0] == "asks" && sub[2] == "decline" && method == http.MethodPost:
			var in service.MemberAskResolveInput
			if err := decodeJSON(req.GetBody(), &in); err != nil {
				return jsonError(http.StatusBadRequest, err.Error())
			}
			out, err := s.svc.DeclineBinMemberAsk(ctx, binID, sub[1], viewer, in)
			return respond(http.StatusOK, out, err)
		}
	}

	return jsonError(http.StatusNotFound, "API endpoint not found.")
}

func (s *Server) serveUI(reqPath string) *pluginv1.HandleHTTPResponse {
	fsys := s.uiFS
	if fsys == nil {
		fsys = ui.DistFS()
	}

	trimmed := strings.TrimPrefix(reqPath, "/")
	if trimmed != "" && !strings.Contains(trimmed, "..") && fs.ValidPath(trimmed) {
		if info, err := fs.Stat(fsys, trimmed); err == nil && !info.IsDir() {
			if data, err := fs.ReadFile(fsys, trimmed); err == nil {
				ct := contentTypeForPath(trimmed)
				return &pluginv1.HandleHTTPResponse{
					StatusCode: http.StatusOK,
					Headers: map[string]string{
						"Content-Type":  ct,
						"Cache-Control": cacheControlForPath(trimmed, ct),
					},
					Body: data,
				}
			}
		}
	}

	indexHTML, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return &pluginv1.HandleHTTPResponse{
			StatusCode: http.StatusNotFound,
			Headers: map[string]string{
				"Content-Type":  "text/plain; charset=utf-8",
				"Cache-Control": "no-store",
			},
			Body: []byte("UI bundle not found."),
		}
	}
	return &pluginv1.HandleHTTPResponse{
		StatusCode: http.StatusOK,
		Headers: map[string]string{
			"Content-Type":  "text/html; charset=utf-8",
			"Cache-Control": "no-store",
		},
		Body: indexHTML,
	}
}

func contentTypeForPath(name string) string {
	ext := strings.ToLower(pathpkg.Ext(name))
	switch ext {
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".ico":
		return "image/x-icon"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func cacheControlForPath(trimmed, contentType string) string {
	ext := strings.ToLower(pathpkg.Ext(trimmed))
	if ext == ".html" || ext == ".htm" || strings.HasPrefix(contentType, "text/html") {
		return "no-store"
	}
	if strings.HasPrefix(trimmed, "assets/") {
		return "public, max-age=31536000, immutable"
	}
	return "public, max-age=3600"
}

func viewerFromRequest(req *pluginv1.HandleHTTPRequest) (service.Viewer, bool) {
	v, ok := httproute.ViewerOf(req)
	if !ok {
		return service.Viewer{}, false
	}
	gid, _ := strconv.ParseInt(httproute.Header(req, HeaderAccessGroupID), 10, 64)
	pgid, _ := strconv.ParseInt(httproute.Header(req, HeaderParentAccessGroupID), 10, 64)
	return service.Viewer{
		UserID:              v.UserID,
		Admin:               v.Admin,
		UserName:            v.UserName,
		ProfileID:           v.ProfileID,
		ProfileName:         v.ProfileName,
		ProfilePrimary:      v.ProfilePrimary,
		Theme:               v.Theme,
		AccessGroupID:       gid,
		ParentAccessGroupID: pgid,
	}, true
}

func normalizePath(raw string) string {
	p := strings.TrimSpace(raw)
	if idx := strings.IndexByte(p, '?'); idx >= 0 {
		p = p[:idx]
	}
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func splitPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func queryParam(req *pluginv1.HandleHTTPRequest, name string) string {
	if req.GetQuery() != nil {
		fields := req.GetQuery().GetFields()
		if val, ok := fields[name]; ok && val != nil {
			if s := val.GetStringValue(); s != "" {
				return s
			}
			if _, isNum := val.GetKind().(*structpb.Value_NumberValue); isNum {
				return strconv.FormatFloat(val.GetNumberValue(), 'f', -1, 64)
			}
			if list := val.GetListValue(); list != nil && len(list.GetValues()) > 0 {
				return list.GetValues()[0].GetStringValue()
			}
		}
	}
	if rawPath := req.GetPath(); rawPath != "" {
		if idx := strings.IndexByte(rawPath, '?'); idx >= 0 {
			if vals, err := url.ParseQuery(rawPath[idx+1:]); err == nil {
				return vals.Get(name)
			}
		}
	}
	return ""
}

func decodeJSON(body []byte, dst any) error {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	return json.Unmarshal(body, dst)
}

func respond(status int, payload any, err error) *pluginv1.HandleHTTPResponse {
	if err != nil {
		return errorResponse(err)
	}
	raw, _ := json.Marshal(payload)
	return &pluginv1.HandleHTTPResponse{
		StatusCode: int32(status),
		Headers: map[string]string{
			"Content-Type":  "application/json; charset=utf-8",
			"Cache-Control": "no-store",
		},
		Body: raw,
	}
}

func respondNoContent(err error) *pluginv1.HandleHTTPResponse {
	if err != nil {
		return errorResponse(err)
	}
	return &pluginv1.HandleHTTPResponse{
		StatusCode: http.StatusNoContent,
		Headers:    map[string]string{"Cache-Control": "no-store"},
	}
}

func errorResponse(err error) *pluginv1.HandleHTTPResponse {
	var svcErr *service.Error
	if errors.As(err, &svcErr) {
		if svcErr.Status == http.StatusInternalServerError {
			log.Printf("silo-bins internal service error: %v", err)
			return jsonError(http.StatusInternalServerError, "Internal server error.")
		}
		if len(svcErr.Payload) > 0 {
			body := make(map[string]any, len(svcErr.Payload)+1)
			for k, v := range svcErr.Payload {
				body[k] = v
			}
			body["error"] = svcErr.Message
			raw, _ := json.Marshal(body)
			return &pluginv1.HandleHTTPResponse{
				StatusCode: int32(svcErr.Status),
				Headers: map[string]string{
					"Content-Type":  "application/json; charset=utf-8",
					"Cache-Control": "no-store",
				},
				Body: raw,
			}
		}
		return jsonError(svcErr.Status, svcErr.Message)
	}
	var apiErr *siloclient.APIError
	if errors.As(err, &apiErr) {
		if apiErr.Status >= http.StatusInternalServerError {
			log.Printf("silo-bins upstream error (%d): %v", apiErr.Status, err)
			return jsonError(apiErr.Status, "Internal server error.")
		}
		return jsonError(apiErr.Status, apiErr.Error())
	}
	log.Printf("silo-bins unhandled internal error: %v", err)
	return jsonError(http.StatusInternalServerError, "Internal server error.")
}

func jsonError(status int, message string) *pluginv1.HandleHTTPResponse {
	raw, _ := json.Marshal(map[string]any{"error": message})
	return &pluginv1.HandleHTTPResponse{
		StatusCode: int32(status),
		Headers: map[string]string{
			"Content-Type":  "application/json; charset=utf-8",
			"Cache-Control": "no-store",
		},
		Body: raw,
	}
}
