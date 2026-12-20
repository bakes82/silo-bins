package service

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

// --- HH-06: Member-Safe My Devices & Active-Playback Self-Service ---

const (
	defaultMemberDevicesLimit = 25
	maxMemberDevicesLimit     = 100
	selfRevokeRememberTTL     = 10 * time.Minute
	maxSelfRevokeEntries      = 500
)

type MemberActivePlaybackItem struct {
	SessionID      string `json:"session_id"`
	Title          string `json:"title"`
	MediaType      string `json:"media_type,omitempty"`
	ProfileID      string `json:"profile_id,omitempty"`
	ProfileName    string `json:"profile_name,omitempty"`
	DeviceKey      string `json:"device_key"`
	DeviceName     string `json:"device_name"`
	ClientName     string `json:"client_name,omitempty"`
	DeviceCategory string `json:"device_category"`
	State          string `json:"state"` // "playing" | "paused"
	StartedAt      string `json:"started_at,omitempty"`
	CanStop        bool   `json:"can_stop"`
}

// MemberLoginSessionItem intentionally omits raw tokens, refresh hashes, and
// IP addresses so self-service views remain privacy-safe.
type MemberLoginSessionItem struct {
	ID             string `json:"id"`
	DeviceName     string `json:"device_name"`
	DevicePlatform string `json:"device_platform,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
	LastSeenAt     string `json:"last_seen_at,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	IsCurrent      bool   `json:"is_current"`
	CanSignOut     bool   `json:"can_sign_out"`
}

// MemberKnownDeviceItem intentionally omits IP history and clearly separates
// saved display names from authenticated login sessions.
type MemberKnownDeviceItem struct {
	DeviceKey         string `json:"device_key"`
	DisplayName       string `json:"display_name"`
	RawName           string `json:"raw_name"`
	Nickname          string `json:"nickname,omitempty"`
	Category          string `json:"category"`
	CategoryLabel     string `json:"category_label"`
	LastSeenAt        string `json:"last_seen_at,omitempty"`
	CanForgetNickname bool   `json:"can_forget_nickname"`
	CanRename         bool   `json:"can_rename"`
}

type MemberDevicesCapabilities struct {
	CanStopOwnPlayback       bool   `json:"can_stop_own_playback"`
	CanSignOutDevices        bool   `json:"can_sign_out_devices"`
	SignOutUnavailableReason string `json:"sign_out_unavailable_reason,omitempty"`
	CanManageDeviceNames     bool   `json:"can_manage_device_names"`
	IsPrimaryProfile         bool   `json:"is_primary_profile"`
}

type MemberDevicesPageInfo struct {
	Limit   int  `json:"limit"`
	Offset  int  `json:"offset"`
	Total   int  `json:"total"`
	HasMore bool `json:"has_more"`
}

type MemberDevicesView struct {
	BinID            string                     `json:"bin_id"`
	ProfileID        string                     `json:"profile_id,omitempty"`
	ProfileName      string                     `json:"profile_name,omitempty"`
	IsPrimaryProfile bool                       `json:"is_primary_profile"`
	Capabilities     MemberDevicesCapabilities  `json:"capabilities"`
	ActivePlayback   []MemberActivePlaybackItem `json:"active_playback"`
	LoginSessions    []MemberLoginSessionItem   `json:"login_sessions"`
	KnownDevices     []MemberKnownDeviceItem    `json:"known_devices"`
	LoginPage        MemberDevicesPageInfo      `json:"login_page"`
	DevicesPage      MemberDevicesPageInfo      `json:"devices_page"`
}

type MemberStopPlaybackResult struct {
	SessionID    string `json:"session_id"`
	Stopped      bool   `json:"stopped"`
	AlreadyEnded bool   `json:"already_ended,omitempty"`
	Message      string `json:"message"`
}

type MemberSignOutInput struct {
	LoginSessionID  string `json:"login_session_id,omitempty"`
	AllOtherDevices bool   `json:"all_other_devices,omitempty"`
}

type MemberSignOutSelfResult struct {
	RevokedCount     int    `json:"revoked_count"`
	SignedOutCurrent bool   `json:"signed_out_current,omitempty"`
	AlreadySignedOut bool   `json:"already_signed_out,omitempty"`
	Message          string `json:"message"`
}

type MemberDeviceNicknameResult struct {
	DeviceKey       string `json:"device_key"`
	DisplayName     string `json:"display_name"`
	Nickname        string `json:"nickname,omitempty"`
	NicknameCleared bool   `json:"nickname_cleared,omitempty"`
	AuthRevoked     bool   `json:"auth_revoked"`
	Message         string `json:"message"`
}

func normalizeDevicesPagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultMemberDevicesLimit
	}
	if limit > maxMemberDevicesLimit {
		limit = maxMemberDevicesLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func paginateSlice[T any](items []T, limit, offset int) ([]T, MemberDevicesPageInfo) {
	total := len(items)
	if offset >= total {
		return []T{}, MemberDevicesPageInfo{
			Limit:   limit,
			Offset:  offset,
			Total:   total,
			HasMore: false,
		}
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return items[offset:end], MemberDevicesPageInfo{
		Limit:   limit,
		Offset:  offset,
		Total:   total,
		HasMore: end < total,
	}
}

func (s *Service) recordSelfRevokedLogin(userID int, sessionID string) {
	key := fmt.Sprintf("%d:%s", userID, strings.TrimSpace(sessionID))
	now := s.now().UTC()
	s.selfRevokeMu.Lock()
	defer s.selfRevokeMu.Unlock()
	if s.recentSelfRevokedLogins == nil {
		s.recentSelfRevokedLogins = make(map[string]time.Time)
	}
	cutoff := now.Add(-selfRevokeRememberTTL)
	if len(s.recentSelfRevokedLogins) >= maxSelfRevokeEntries {
		for k, ts := range s.recentSelfRevokedLogins {
			if ts.Before(cutoff) {
				delete(s.recentSelfRevokedLogins, k)
			}
		}
		if len(s.recentSelfRevokedLogins) >= maxSelfRevokeEntries {
			s.recentSelfRevokedLogins = make(map[string]time.Time)
		}
	}
	s.recentSelfRevokedLogins[key] = now
}

func (s *Service) wasRecentlySelfRevokedLogin(userID int, sessionID string) bool {
	key := fmt.Sprintf("%d:%s", userID, strings.TrimSpace(sessionID))
	now := s.now().UTC()
	s.selfRevokeMu.Lock()
	defer s.selfRevokeMu.Unlock()
	if s.recentSelfRevokedLogins == nil {
		return false
	}
	ts, ok := s.recentSelfRevokedLogins[key]
	if !ok {
		return false
	}
	if now.Sub(ts) > selfRevokeRememberTTL {
		delete(s.recentSelfRevokedLogins, key)
		return false
	}
	return true
}

// GetMyBinDevices returns a privacy-safe, paginated view of the authenticated
// member's own active playback sessions, signed-in devices (primary profile
// only), and saved local device display names.
func (s *Service) GetMyBinDevices(ctx context.Context, viewer Viewer, limit, offset int) (MemberDevicesView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberDevicesView{}, err
	}
	limit, offset = normalizeDevicesPagination(limit, offset)

	bin, _, me, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MemberDevicesView{}, err
	}
	actingProf, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)
	canStopPlayback := s.hasScope(ctx, siloclient.ScopeAdminSessionsControl)

	// 1. Active Playback strictly scoped to viewer.UserID (+ viewer.ProfileID if secondary).
	activePlayback := make([]MemberActivePlaybackItem, 0)
	if s.hasSessionsSummaryScope(ctx) {
		if sessions, _, sessErr := s.listSessionsByScope(ctx, cl); sessErr == nil {
			for _, sess := range sessions {
				if sess.NumericUserID() != viewer.UserID {
					continue
				}
				if !isPrimaryProfile {
					if scopedProfileID == "" || strings.TrimSpace(sess.ProfileID) != scopedProfileID {
						continue
					}
				}
				devKey, nick, cat := resolveDeviceDisplayInfo(bin, viewer.UserID, sess.DeviceID, sess.ClientName, sess.DevicePlatform)
				devName := nick
				if devName == "" {
					devName = formatRawDeviceName(sess.DeviceID, sess.ClientName, sess.DevicePlatform)
				}
				state := "playing"
				if sess.IsPaused {
					state = "paused"
				}
				title := strings.TrimSpace(sess.DisplayTitle())
				if title == "" {
					title = "Active playback"
				}
				activePlayback = append(activePlayback, MemberActivePlaybackItem{
					SessionID:      strings.TrimSpace(sess.SessionID),
					Title:          title,
					MediaType:      strings.TrimSpace(sess.MediaType),
					ProfileID:      strings.TrimSpace(sess.ProfileID),
					ProfileName:    strings.TrimSpace(sess.ProfileName),
					DeviceKey:      devKey,
					DeviceName:     devName,
					ClientName:     strings.TrimSpace(sess.ClientName),
					DeviceCategory: cat,
					State:          state,
					StartedAt:      strings.TrimSpace(sess.StartedAt),
					CanStop:        canStopPlayback && strings.TrimSpace(sess.SessionID) != "",
				})
			}
		}
	}
	sort.Slice(activePlayback, func(i, j int) bool {
		if activePlayback[i].StartedAt != activePlayback[j].StartedAt {
			return activePlayback[i].StartedAt > activePlayback[j].StartedAt
		}
		return activePlayback[i].SessionID < activePlayback[j].SessionID
	})

	caps := MemberDevicesCapabilities{
		CanStopOwnPlayback:   canStopPlayback,
		IsPrimaryProfile:     isPrimaryProfile,
		CanManageDeviceNames: isPrimaryProfile,
	}

	// 2. Signed-In Login Sessions — PRIMARY PROFILE ONLY!
	allLogins := make([]MemberLoginSessionItem, 0)
	if !isPrimaryProfile {
		caps.CanSignOutDevices = false
		caps.SignOutUnavailableReason = "Only the primary account profile can view or sign out signed-in devices."
	} else {
		rawLogins, loginErr := cl.ListUserLoginSessions(ctx, viewer.UserID)
		if loginErr != nil {
			if siloclient.IsStatus(loginErr, http.StatusNotFound) ||
				siloclient.IsStatus(loginErr, http.StatusMethodNotAllowed) ||
				siloclient.IsStatus(loginErr, http.StatusNotImplemented) {
				caps.CanSignOutDevices = false
				caps.SignOutUnavailableReason = "Signing out devices isn't supported by this Silo server version."
			} else {
				caps.CanSignOutDevices = false
				caps.SignOutUnavailableReason = "Could not load signed-in devices right now."
			}
		} else {
			caps.CanSignOutDevices = true
			for _, ls := range rawLogins {
				devName := strings.TrimSpace(ls.DeviceName)
				if devName == "" {
					if plat := strings.TrimSpace(ls.DevicePlatform); plat != "" {
						devName = plat
					} else {
						devName = "Signed-in device"
					}
				}
				lastSeen := strings.TrimSpace(ls.CreatedAt)
				if ls.LastSeenAt != nil && strings.TrimSpace(*ls.LastSeenAt) != "" {
					lastSeen = strings.TrimSpace(*ls.LastSeenAt)
				}
				allLogins = append(allLogins, MemberLoginSessionItem{
					ID:             strings.TrimSpace(ls.ID),
					DeviceName:     devName,
					DevicePlatform: strings.TrimSpace(ls.DevicePlatform),
					CreatedAt:      strings.TrimSpace(ls.CreatedAt),
					LastSeenAt:     lastSeen,
					ExpiresAt:      strings.TrimSpace(ls.ExpiresAt),
					IsCurrent:      ls.Current,
					CanSignOut:     strings.TrimSpace(ls.ID) != "",
				})
			}
			sort.Slice(allLogins, func(i, j int) bool {
				if allLogins[i].IsCurrent != allLogins[j].IsCurrent {
					return allLogins[i].IsCurrent
				}
				if allLogins[i].LastSeenAt != allLogins[j].LastSeenAt {
					return allLogins[i].LastSeenAt > allLogins[j].LastSeenAt
				}
				return allLogins[i].ID < allLogins[j].ID
			})
		}
	}

	// 3. Known Saved Device Names — PRIMARY PROFILE ONLY (zero IP addresses!).
	allKnown := make([]MemberKnownDeviceItem, 0)
	if isPrimaryProfile && len(bin.KnownDevices) > 0 {
		for _, rec := range bin.KnownDevices {
			if rec.UserID != viewer.UserID {
				continue
			}
			lastSeen := ""
			if !rec.LastSeenAt.IsZero() {
				lastSeen = rec.LastSeenAt.UTC().Format(time.RFC3339)
			}
			allKnown = append(allKnown, MemberKnownDeviceItem{
				DeviceKey:         rec.Key,
				DisplayName:       deviceDisplayName(rec),
				RawName:           strings.TrimSpace(rec.RawName),
				Nickname:          strings.TrimSpace(rec.Nickname),
				Category:          rec.Category,
				CategoryLabel:     deviceCategoryLabel(rec.Category),
				LastSeenAt:        lastSeen,
				CanForgetNickname: strings.TrimSpace(rec.Nickname) != "",
				CanRename:         true,
			})
		}
		sort.Slice(allKnown, func(i, j int) bool {
			if allKnown[i].LastSeenAt != allKnown[j].LastSeenAt {
				return allKnown[i].LastSeenAt > allKnown[j].LastSeenAt
			}
			return allKnown[i].DeviceKey < allKnown[j].DeviceKey
		})
	}

	pagedLogins, loginPage := paginateSlice(allLogins, limit, offset)
	pagedKnown, devicesPage := paginateSlice(allKnown, limit, offset)

	profName := strings.TrimSpace(actingProf.Name)
	if profName == "" {
		profName = me.Username
	}

	return MemberDevicesView{
		BinID:            bin.ID,
		ProfileID:        strings.TrimSpace(actingProf.ID),
		ProfileName:      profName,
		IsPrimaryProfile: isPrimaryProfile,
		Capabilities:     caps,
		ActivePlayback:   activePlayback,
		LoginSessions:    pagedLogins,
		KnownDevices:     pagedKnown,
		LoginPage:        loginPage,
		DevicesPage:      devicesPage,
	}, nil
}

// StopMyPlaybackSession stops one of the authenticated viewer's own active
// playback sessions. Secondary profiles can ONLY stop sessions matching their
// own profile ID; attempts to target another user or sibling profile fail with 403.
func (s *Service) StopMyPlaybackSession(ctx context.Context, viewer Viewer, sessionID string) (MemberStopPlaybackResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberStopPlaybackResult{}, err
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return MemberStopPlaybackResult{}, errBadRequest("session_id is required.")
	}
	bin, _, me, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MemberStopPlaybackResult{}, err
	}
	if err := s.requireScope(ctx, siloclient.ScopeAdminSessionsControl, "Stopping playback"); err != nil {
		return MemberStopPlaybackResult{}, err
	}
	_, isPrimaryProfile, scopedProfileID := s.resolveMemberHubActingProfile(ctx, cl, viewer)

	sessions, _, err := s.listSessionsByScope(ctx, cl)
	if err != nil {
		return MemberStopPlaybackResult{}, err
	}

	var matched *siloclient.PlaybackSession
	for i := range sessions {
		if strings.TrimSpace(sessions[i].SessionID) == sid {
			cp := sessions[i]
			matched = &cp
			break
		}
	}

	if matched == nil {
		// Already ended — handle idempotently!
		return MemberStopPlaybackResult{
			SessionID:    sid,
			Stopped:      false,
			AlreadyEnded: true,
			Message:      "That video has already stopped.",
		}, nil
	}

	if matched.NumericUserID() != viewer.UserID {
		return MemberStopPlaybackResult{}, errForbidden("You can only stop your own active playback.")
	}
	if !isPrimaryProfile {
		if scopedProfileID == "" || strings.TrimSpace(matched.ProfileID) != scopedProfileID {
			return MemberStopPlaybackResult{}, errForbidden("You can only stop playback on your current profile.")
		}
	}

	if err := cl.TerminateSession(ctx, sid, "Stopped by member from My Devices.", viewer.UserID); err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) {
			return MemberStopPlaybackResult{
				SessionID:    sid,
				Stopped:      false,
				AlreadyEnded: true,
				Message:      "That video has already stopped.",
			}, nil
		}
		return MemberStopPlaybackResult{}, err
	}
	s.invalidateReadCache()

	title := strings.TrimSpace(matched.DisplayTitle())
	if title == "" {
		title = "active stream"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: me.Username,
		Action:        "member.self_stop_session",
		Target:        me.Username,
		Detail:        fmt.Sprintf("Stopped own playback of %q", title),
	})

	return MemberStopPlaybackResult{
		SessionID: sid,
		Stopped:   true,
		Message:   fmt.Sprintf("Stopped playback of %q.", title),
	}, nil
}

// SignOutMyDevice revokes one login session (or all other login sessions)
// strictly for the authenticated primary account holder. Secondary/child
// profiles are always rejected with 403 Forbidden.
func (s *Service) SignOutMyDevice(ctx context.Context, viewer Viewer, in MemberSignOutInput) (MemberSignOutSelfResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberSignOutSelfResult{}, err
	}
	bin, _, me, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MemberSignOutSelfResult{}, err
	}
	_, isPrimaryProfile, _ := resolveMemberHubActingProfile(ctx, cl, viewer)
	if !isPrimaryProfile {
		return MemberSignOutSelfResult{}, errForbidden("Only the primary account profile can sign out devices.")
	}

	sid := strings.TrimSpace(in.LoginSessionID)
	if !in.AllOtherDevices && sid == "" {
		return MemberSignOutSelfResult{}, errBadRequest("Specify login_session_id or set all_other_devices to true.")
	}

	sessions, err := cl.ListUserLoginSessions(ctx, viewer.UserID)
	if err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) ||
			siloclient.IsStatus(err, http.StatusMethodNotAllowed) ||
			siloclient.IsStatus(err, http.StatusNotImplemented) {
			return MemberSignOutSelfResult{}, errBadRequest("Signing out devices isn't supported by this Silo server version.")
		}
		return MemberSignOutSelfResult{}, err
	}

	if in.AllOtherDevices {
		revoked := 0
		for _, ls := range sessions {
			if ls.Current || strings.TrimSpace(ls.ID) == "" {
				continue
			}
			if rErr := cl.RevokeUserLoginSession(ctx, viewer.UserID, ls.ID, viewer.UserID); rErr != nil {
				if siloclient.IsStatus(rErr, http.StatusNotFound) {
					s.recordSelfRevokedLogin(viewer.UserID, ls.ID)
					continue
				}
				return MemberSignOutSelfResult{}, rErr
			}
			s.recordSelfRevokedLogin(viewer.UserID, ls.ID)
			revoked++
		}
		if revoked > 0 {
			_ = s.recordAudit(st, store.AuditEntry{
				BinID:         bin.ID,
				ActorUserID:   viewer.UserID,
				ActorUsername: me.Username,
				Action:        "member.self_sign_out_others",
				Target:        me.Username,
				Detail:        fmt.Sprintf("Signed out %d other device(s)", revoked),
			})
		}
		msg := "All other devices were already signed out."
		if revoked > 0 {
			msg = fmt.Sprintf("Signed out %d other device(s).", revoked)
		}
		return MemberSignOutSelfResult{
			RevokedCount:     revoked,
			SignedOutCurrent: false,
			AlreadySignedOut: revoked == 0,
			Message:          msg,
		}, nil
	}

	var matched *siloclient.LoginSession
	for i := range sessions {
		if strings.TrimSpace(sessions[i].ID) == sid {
			cp := sessions[i]
			matched = &cp
			break
		}
	}

	if matched == nil {
		if s.wasRecentlySelfRevokedLogin(viewer.UserID, sid) {
			return MemberSignOutSelfResult{
				RevokedCount:     0,
				AlreadySignedOut: true,
				Message:          "That device was already signed out.",
			}, nil
		}
		return MemberSignOutSelfResult{}, errForbidden("That login session does not belong to your account.")
	}

	if err := cl.RevokeUserLoginSession(ctx, viewer.UserID, sid, viewer.UserID); err != nil {
		if siloclient.IsStatus(err, http.StatusNotFound) {
			s.recordSelfRevokedLogin(viewer.UserID, sid)
			return MemberSignOutSelfResult{
				RevokedCount:     0,
				SignedOutCurrent: matched.Current,
				AlreadySignedOut: true,
				Message:          "That device was already signed out.",
			}, nil
		}
		return MemberSignOutSelfResult{}, err
	}
	s.recordSelfRevokedLogin(viewer.UserID, sid)

	devLabel := strings.TrimSpace(matched.DeviceName)
	if devLabel == "" {
		devLabel = "device"
	}
	_ = s.recordAudit(st, store.AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   viewer.UserID,
		ActorUsername: me.Username,
		Action:        "member.self_session_revoke",
		Target:        me.Username,
		Detail:        fmt.Sprintf("Signed out %s", devLabel),
	})

	msg := fmt.Sprintf("Signed out %s.", devLabel)
	if matched.Current {
		msg = fmt.Sprintf("Signed out %s (this device). You will need to sign in again.", devLabel)
	}
	return MemberSignOutSelfResult{
		RevokedCount:     1,
		SignedOutCurrent: matched.Current,
		Message:          msg,
	}, nil
}

// ForgetMyDeviceNickname clears the saved local display name on one of the
// authenticated primary user's known devices without claiming to revoke login auth.
func (s *Service) ForgetMyDeviceNickname(ctx context.Context, viewer Viewer, deviceKey string) (MemberDeviceNicknameResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberDeviceNicknameResult{}, err
	}
	key := strings.TrimSpace(deviceKey)
	if key == "" {
		return MemberDeviceNicknameResult{}, errBadRequest("device_key is required.")
	}
	bin, _, _, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MemberDeviceNicknameResult{}, err
	}
	_, isPrimaryProfile, _ := resolveMemberHubActingProfile(ctx, cl, viewer)
	if !isPrimaryProfile {
		return MemberDeviceNicknameResult{}, errForbidden("Only the primary account profile can manage saved device names.")
	}
	expectedPrefix := fmt.Sprintf("%d:", viewer.UserID)
	if !strings.HasPrefix(key, expectedPrefix) {
		return MemberDeviceNicknameResult{}, errForbidden("You can only manage display names for your own devices.")
	}

	unlock := s.lockBin(bin.ID)
	defer unlock()

	var updatedRec store.BinDeviceRecord
	_, err = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		rec, ok := p.KnownDevices[key]
		if !ok {
			return store.ErrDeviceNotFound
		}
		if rec.UserID != viewer.UserID {
			return errForbidden("You can only manage display names for your own devices.")
		}
		rec.Nickname = ""
		p.KnownDevices[key] = rec
		updatedRec = rec
		return nil
	})
	if err != nil {
		if err == store.ErrDeviceNotFound {
			return MemberDeviceNicknameResult{}, errNotFound("Saved device not found.")
		}
		return MemberDeviceNicknameResult{}, err
	}

	return MemberDeviceNicknameResult{
		DeviceKey:       updatedRec.Key,
		DisplayName:     deviceDisplayName(updatedRec),
		Nickname:        "",
		NicknameCleared: true,
		AuthRevoked:     false,
		Message:         "Display name forgotten. This does not sign the device out of Silo.",
	}, nil
}

// RenameMyDeviceNickname updates the friendly local display name on one of the
// authenticated primary user's known devices.
func (s *Service) RenameMyDeviceNickname(ctx context.Context, viewer Viewer, deviceKey, nickname string) (MemberDeviceNicknameResult, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberDeviceNicknameResult{}, err
	}
	key := strings.TrimSpace(deviceKey)
	if key == "" {
		return MemberDeviceNicknameResult{}, errBadRequest("device_key is required.")
	}
	nick := strings.TrimSpace(nickname)
	if len([]rune(nick)) > maxBinDeviceNicknameLen {
		return MemberDeviceNicknameResult{}, errBadRequest(fmt.Sprintf("Nickname must be %d characters or fewer.", maxBinDeviceNicknameLen))
	}
	bin, _, _, _, _, err := resolveMemberBinContext(ctx, st, cl, viewer)
	if err != nil {
		return MemberDeviceNicknameResult{}, err
	}
	_, isPrimaryProfile, _ := resolveMemberHubActingProfile(ctx, cl, viewer)
	if !isPrimaryProfile {
		return MemberDeviceNicknameResult{}, errForbidden("Only the primary account profile can manage saved device names.")
	}
	expectedPrefix := fmt.Sprintf("%d:", viewer.UserID)
	if !strings.HasPrefix(key, expectedPrefix) {
		return MemberDeviceNicknameResult{}, errForbidden("You can only manage display names for your own devices.")
	}

	unlock := s.lockBin(bin.ID)
	defer unlock()

	var updatedRec store.BinDeviceRecord
	_, err = st.UpdateBin(bin.ID, func(p *store.Bin) error {
		rec, ok := p.KnownDevices[key]
		if !ok {
			return store.ErrDeviceNotFound
		}
		if rec.UserID != viewer.UserID {
			return errForbidden("You can only manage display names for your own devices.")
		}
		rec.Nickname = nick
		p.KnownDevices[key] = rec
		updatedRec = rec
		return nil
	})
	if err != nil {
		if err == store.ErrDeviceNotFound {
			return MemberDeviceNicknameResult{}, errNotFound("Saved device not found.")
		}
		return MemberDeviceNicknameResult{}, err
	}

	msg := "Saved display name."
	if nick == "" {
		msg = "Display name forgotten. This does not sign the device out of Silo."
	}
	return MemberDeviceNicknameResult{
		DeviceKey:       updatedRec.Key,
		DisplayName:     deviceDisplayName(updatedRec),
		Nickname:        updatedRec.Nickname,
		NicknameCleared: nick == "",
		AuthRevoked:     false,
		Message:         msg,
	}, nil
}
