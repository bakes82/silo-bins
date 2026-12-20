package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const (
	maxBinDeviceNicknameLen = 80
	maxKnownDeviceIPs       = 25
	maxKnownBinDevices      = 250
)

type BinDevicesView struct {
	Items                  []store.BinDeviceRecord `json:"items"`
	NewDeviceAlertsEnabled bool                    `json:"new_device_alerts_enabled"`
	AlertOnNewIP           bool                    `json:"alert_on_new_ip"`
}

type BinDeviceUpdateInput struct {
	Nickname *string `json:"nickname,omitempty"`
	Trusted  *bool   `json:"trusted,omitempty"`
}

type BinDeviceAlertSettingsInput struct {
	NewDeviceAlertsEnabled bool `json:"new_device_alerts_enabled"`
	AlertOnNewIP           bool `json:"alert_on_new_ip"`
}

var (
	tvDeviceKeywords = []string{
		"apple tv", "appletv", "tvos",
		"android tv", "androidtv", "google tv", "googletv",
		"fire tv", "firetv",
		"roku", "tizen", "webos",
		"samsung tv", "lg tv", "smart tv",
		"shield", "chromecast",
		"xbox", "playstation", "ps4", "ps5",
		"kodi", "htpc",
	}
	mobileTabletDeviceKeywords = []string{
		"iphone", "ipad", "ipod", "ios",
		"android", "mobile", "tablet",
		"kindle", "phone", "pixel", "galaxy",
	}
	desktopDeviceKeywords = []string{
		"macos", "windows", "linux", "desktop",
		"electron", "mpv", "infuse mac",
	}
	webDeviceKeywords = []string{
		"chrome", "safari", "firefox", "edge",
		"opera", "brave", "browser", "web",
	}
)

// ClassifyDeviceCategory classifies a playback device into one of the canonical
// store.DeviceCategory* values. TVs and consoles are checked first so devices
// like "Android TV" or "Fire TV" always classify as tv_living_room rather than mobile.
func ClassifyDeviceCategory(deviceID, clientName, platform string) string {
	combined := strings.ToLower(
		strings.TrimSpace(deviceID) + " " +
			strings.TrimSpace(clientName) + " " +
			strings.TrimSpace(platform),
	)
	for _, kw := range tvDeviceKeywords {
		if strings.Contains(combined, kw) {
			return store.DeviceCategoryTV
		}
	}
	for _, kw := range mobileTabletDeviceKeywords {
		if strings.Contains(combined, kw) {
			return store.DeviceCategoryMobileTablet
		}
	}
	for _, kw := range desktopDeviceKeywords {
		if strings.Contains(combined, kw) {
			return store.DeviceCategoryDesktop
		}
	}
	for _, kw := range webDeviceKeywords {
		if strings.Contains(combined, kw) {
			return store.DeviceCategoryWeb
		}
	}
	return store.DeviceCategoryWeb
}

func sanitizeDeviceFingerprint(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), 120))
	count := 0
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case ' ', '\t', '\n', '\r', '/', '\\', '?', '#':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
		count++
		if count >= 120 {
			break
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" || out == "|" {
		return ""
	}
	return out
}

// BuildDeviceKey builds a stable, URL-safe key "<userID>:<normalizedFingerprint>"
// identifying a member's device across playback sessions and history.
func BuildDeviceKey(userID int, deviceID, clientName, platform string) string {
	fp := sanitizeDeviceFingerprint(deviceID)
	if fp == "" {
		cn := strings.ToLower(strings.TrimSpace(clientName))
		pl := strings.ToLower(strings.TrimSpace(platform))
		if cn != "" || pl != "" {
			fp = sanitizeDeviceFingerprint(cn + "|" + pl)
		}
	}
	if fp == "" {
		fp = "unknown"
	}
	return fmt.Sprintf("%d:%s", userID, fp)
}

func resolveDeviceDisplayInfo(bin store.Bin, userID int, deviceID, clientName, platform string) (deviceKey, nickname, category string) {
	deviceKey = BuildDeviceKey(userID, deviceID, clientName, platform)
	category = ClassifyDeviceCategory(deviceID, clientName, platform)
	if bin.KnownDevices != nil {
		if rec, ok := bin.KnownDevices[deviceKey]; ok {
			nickname = strings.TrimSpace(rec.Nickname)
			if cat := strings.TrimSpace(rec.Category); cat != "" {
				category = cat
			}
		}
	}
	return deviceKey, nickname, category
}

func formatRawDeviceName(deviceID, clientName, platform string) string {
	cn := strings.TrimSpace(clientName)
	pl := strings.TrimSpace(platform)
	did := strings.TrimSpace(deviceID)

	if cn != "" && pl != "" {
		if strings.EqualFold(cn, pl) || strings.Contains(strings.ToLower(cn), strings.ToLower(pl)) {
			return cn
		}
		return fmt.Sprintf("%s (%s)", cn, pl)
	}
	if cn != "" {
		return cn
	}
	if pl != "" {
		return pl
	}
	if did != "" {
		runes := []rune(did)
		if len(runes) > 64 {
			return string(runes[:64])
		}
		return did
	}
	return "Unknown Device"
}

func deviceCategoryLabel(cat string) string {
	switch cat {
	case store.DeviceCategoryTV:
		return "TV / Streaming Box"
	case store.DeviceCategoryMobileTablet:
		return "Mobile / Tablet"
	case store.DeviceCategoryDesktop:
		return "Desktop"
	case store.DeviceCategoryWeb:
		return "Web Browser"
	default:
		return "Web Browser"
	}
}

func deviceDisplayName(rec store.BinDeviceRecord) string {
	if nick := strings.TrimSpace(rec.Nickname); nick != "" {
		return nick
	}
	if raw := strings.TrimSpace(rec.RawName); raw != "" {
		return raw
	}
	return formatRawDeviceName(rec.DeviceID, rec.ClientName, rec.Platform)
}

func pruneKnownDevicesMap(known map[string]store.BinDeviceRecord, keepKeys map[string]bool) {
	if len(known) <= maxKnownBinDevices {
		return
	}
	type candidate struct {
		key        string
		nicknamed  bool
		keep       bool
		lastSeenAt time.Time
	}
	list := make([]candidate, 0, len(known))
	for k, rec := range known {
		list = append(list, candidate{
			key:        k,
			nicknamed:  strings.TrimSpace(rec.Nickname) != "",
			keep:       keepKeys[k],
			lastSeenAt: rec.LastSeenAt,
		})
	}
	// Evict non-nicknamed, non-active oldest devices first.
	sort.Slice(list, func(i, j int) bool {
		if list[i].keep != list[j].keep {
			return !list[i].keep
		}
		if list[i].nicknamed != list[j].nicknamed {
			return !list[i].nicknamed
		}
		if !list[i].lastSeenAt.Equal(list[j].lastSeenAt) {
			return list[i].lastSeenAt.Before(list[j].lastSeenAt)
		}
		return list[i].key < list[j].key
	})
	excess := len(known) - maxKnownBinDevices
	for i := 0; i < excess && i < len(list); i++ {
		delete(known, list[i].key)
	}
}

func appendKnownDeviceIP(ips []string, ip string) ([]string, bool) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ips, false
	}
	if slices.Contains(ips, ip) {
		return ips, false
	}
	ips = append(ips, ip)
	if len(ips) > maxKnownDeviceIPs {
		ips = ips[len(ips)-maxKnownDeviceIPs:]
	}
	return ips, true
}

func upsertBaselineDevice(
	known map[string]store.BinDeviceRecord,
	uid int,
	username string,
	deviceID, clientName, platform, ip, location string,
	seenAt time.Time,
) string {
	did := strings.TrimSpace(deviceID)
	cn := strings.TrimSpace(clientName)
	pl := strings.TrimSpace(platform)
	ip = strings.TrimSpace(ip)
	loc := strings.TrimSpace(location)
	key := BuildDeviceKey(uid, did, cn, pl)
	cat := ClassifyDeviceCategory(did, cn, pl)
	rawName := formatRawDeviceName(did, cn, pl)

	rec, exists := known[key]
	if !exists {
		var knownIPs []string
		if ip != "" {
			knownIPs = []string{ip}
		}
		known[key] = store.BinDeviceRecord{
			Key:          key,
			UserID:       uid,
			Username:     username,
			DeviceID:     did,
			RawName:      rawName,
			ClientName:   cn,
			Platform:     pl,
			Category:     cat,
			Trusted:      true,
			KnownIPs:     knownIPs,
			LastIP:       ip,
			LastLocation: loc,
			FirstSeenAt:  seenAt,
			LastSeenAt:   seenAt,
		}
		return key
	}

	if username != "" {
		rec.Username = username
	}
	if did != "" && rec.DeviceID == "" {
		rec.DeviceID = did
	}
	if cn != "" {
		rec.ClientName = cn
	}
	if pl != "" {
		rec.Platform = pl
	}
	rec.RawName = formatRawDeviceName(rec.DeviceID, rec.ClientName, rec.Platform)
	if cat != "" {
		rec.Category = cat
	}
	if ip != "" {
		rec.KnownIPs, _ = appendKnownDeviceIP(rec.KnownIPs, ip)
		if !seenAt.Before(rec.LastSeenAt) || rec.LastIP == "" {
			rec.LastIP = ip
		}
	}
	if loc != "" && (!seenAt.Before(rec.LastSeenAt) || rec.LastLocation == "") {
		rec.LastLocation = loc
	}
	if !seenAt.IsZero() {
		if rec.FirstSeenAt.IsZero() || seenAt.Before(rec.FirstSeenAt) {
			rec.FirstSeenAt = seenAt
		}
		if seenAt.After(rec.LastSeenAt) {
			rec.LastSeenAt = seenAt
		}
	}
	known[key] = rec
	return key
}

// observeBinDevicesLocked tracks Bin member devices from active playback sessions,
// quietly baselining recent playback history & live devices on first run, and
// emitting audit + device_new_login webhook alerts for subsequent new devices (or new IPs).
// Caller must hold s.lockBin(scope.bin.ID).
func (s *Service) observeBinDevicesLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	sessions []siloclient.PlaybackSession,
) {
	s.observeBinDevicesWithCacheLocked(ctx, st, cl, scope, sessions, nil, nil)
}

func (s *Service) observeBinDevicesWithCacheLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	sessions []siloclient.PlaybackSession,
	histCache *reconcileCache,
	batch *reconcileBinBatch,
) {
	if st == nil || scope == nil {
		return
	}
	bin, err := st.GetBin(scope.bin.ID)
	if err != nil {
		return
	}
	now := s.now().UTC()

	// Initial quiet baseline: seed known devices from recent playback history & current
	// sessions as trusted without emitting alerts, and enable new-device alerts by default.
	if !bin.DevicesBaselineReady {
		known := make(map[string]store.BinDeviceRecord, len(bin.KnownDevices))
		for k, v := range bin.KnownDevices {
			v.KnownIPs = slices.Clone(v.KnownIPs)
			known[k] = v
		}
		keepKeys := make(map[string]bool)

		historyIncomplete := false
		if cl != nil && s.hasScope(ctx, siloclient.ScopeAdminMonitorRead) {
			since30d := now.Add(-30 * 24 * time.Hour)
			for _, member := range scope.members {
				uid := member.NumericID()
				// F23: Share per-member 30d history cache across Bins in a tick (never global scan).
				history, hErr := histCache.listUserHistory30d(ctx, cl, uid, since30d)
				if hErr != nil {
					if siloclient.IsPaginationIncomplete(hErr) {
						historyIncomplete = true
					} else {
						continue
					}
				}
				for _, h := range history {
					if h.NumericUserID() != uid {
						continue
					}
					did := derefTrim(h.DeviceID)
					cn := derefTrim(h.ClientName)
					pl := derefTrim(h.DevicePlatform)
					if did == "" && cn == "" && pl == "" {
						continue
					}
					seenAt := now
					if t, tErr := parseRFC3339Time(h.EndedAt); tErr == nil {
						seenAt = t.UTC()
					} else if t, tErr := parseRFC3339Time(h.StartedAt); tErr == nil {
						seenAt = t.UTC()
					}
					upsertBaselineDevice(
						known,
						uid,
						member.Username,
						did, cn, pl,
						derefTrim(h.ClientIP),
						derefTrim(h.StreamLocation),
						seenAt,
					)
				}
			}
		}

		for _, sess := range sessions {
			uid := sess.NumericUserID()
			member, ok := scope.memberByID[uid]
			if !ok {
				continue
			}
			k := upsertBaselineDevice(
				known,
				uid,
				member.Username,
				sess.DeviceID,
				sess.ClientName,
				sess.DevicePlatform,
				sess.ClientIP,
				sess.StreamLocation,
				now,
			)
			keepKeys[k] = true
		}

		pruneKnownDevicesMap(known, keepKeys)
		if batch != nil {
			batch.hasDeviceUpdate = true
			batch.knownDevices = known
			if !historyIncomplete {
				batch.setBaselineReady = true
				batch.setNewDeviceAlerts = true
			}
			scope.bin.KnownDevices = known
			if !historyIncomplete {
				scope.bin.DevicesBaselineReady = true
				scope.bin.NewDeviceAlertsEnabled = true
			}
			return
		}
		updated, uErr := st.UpdateBin(bin.ID, func(p *store.Bin) error {
			p.KnownDevices = known
			if !historyIncomplete {
				p.DevicesBaselineReady = true
				p.NewDeviceAlertsEnabled = true
			}
			return nil
		})
		if uErr == nil {
			scope.bin = updated
		}
		return
	}

	type pendingDeviceAlert struct {
		record   store.BinDeviceRecord
		reason   string
		isNewDev bool
		newIP    string
	}

	known := make(map[string]store.BinDeviceRecord, len(bin.KnownDevices))
	for k, v := range bin.KnownDevices {
		v.KnownIPs = slices.Clone(v.KnownIPs)
		known[k] = v
	}

	dirty := false
	keepKeys := make(map[string]bool)
	alerts := make([]pendingDeviceAlert, 0)

	for _, sess := range sessions {
		uid := sess.NumericUserID()
		member, ok := scope.memberByID[uid]
		if !ok {
			continue
		}
		did := strings.TrimSpace(sess.DeviceID)
		cn := strings.TrimSpace(sess.ClientName)
		pl := strings.TrimSpace(sess.DevicePlatform)
		ip := strings.TrimSpace(sess.ClientIP)
		loc := strings.TrimSpace(sess.StreamLocation)

		key := BuildDeviceKey(uid, did, cn, pl)
		cat := ClassifyDeviceCategory(did, cn, pl)
		rawName := formatRawDeviceName(did, cn, pl)
		keepKeys[key] = true

		rec, exists := known[key]
		if !exists {
			var knownIPs []string
			if ip != "" {
				knownIPs = []string{ip}
			}
			rec = store.BinDeviceRecord{
				Key:          key,
				UserID:       uid,
				Username:     member.Username,
				DeviceID:     did,
				RawName:      rawName,
				ClientName:   cn,
				Platform:     pl,
				Category:     cat,
				Trusted:      false,
				KnownIPs:     knownIPs,
				LastIP:       ip,
				LastLocation: loc,
				FirstSeenAt:  now,
				LastSeenAt:   now,
			}
			known[key] = rec
			dirty = true
			if bin.NewDeviceAlertsEnabled {
				alerts = append(alerts, pendingDeviceAlert{
					record:   rec,
					reason:   "New device",
					isNewDev: true,
					newIP:    ip,
				})
			}
			continue
		}

		recDirty := false
		if member.Username != "" && rec.Username != member.Username {
			rec.Username = member.Username
			recDirty = true
		}
		if did != "" && rec.DeviceID != did {
			rec.DeviceID = did
			recDirty = true
		}
		if cn != "" && rec.ClientName != cn {
			rec.ClientName = cn
			recDirty = true
		}
		if pl != "" && rec.Platform != pl {
			rec.Platform = pl
			recDirty = true
		}
		newRaw := formatRawDeviceName(rec.DeviceID, rec.ClientName, rec.Platform)
		if newRaw != "" && rec.RawName != newRaw {
			rec.RawName = newRaw
			recDirty = true
		}
		if cat != "" && rec.Category != cat {
			rec.Category = cat
			recDirty = true
		}
		if loc != "" && rec.LastLocation != loc {
			rec.LastLocation = loc
			recDirty = true
		}
		if ip != "" {
			if rec.LastIP != ip {
				rec.LastIP = ip
				recDirty = true
			}
			nextIPs, addedIP := appendKnownDeviceIP(rec.KnownIPs, ip)
			if addedIP {
				rec.KnownIPs = nextIPs
				recDirty = true
				if bin.NewDeviceAlertsEnabled && bin.AlertOnNewIP {
					alerts = append(alerts, pendingDeviceAlert{
						record:   rec,
						reason:   "New IP address",
						isNewDev: false,
						newIP:    ip,
					})
				}
			}
		}
		if now.After(rec.LastSeenAt) && (recDirty || now.Sub(rec.LastSeenAt) >= time.Minute) {
			rec.LastSeenAt = now
			recDirty = true
		}
		if recDirty {
			known[key] = rec
			dirty = true
		}
	}

	type preparedDeviceAlert struct {
		al    pendingDeviceAlert
		title string
		desc  string
		ipVal string
		loc   string
		dev   string
		cat   string
		audit store.AuditEntry
	}

	prepared := make([]preparedDeviceAlert, 0, len(alerts))
	for _, al := range alerts {
		devName := deviceDisplayName(al.record)
		catLabel := deviceCategoryLabel(al.record.Category)
		ipVal := strings.TrimSpace(al.record.LastIP)
		if ipVal == "" {
			ipVal = "Unknown"
		}
		locVal := strings.TrimSpace(al.record.LastLocation)
		if locVal == "" {
			locVal = "Unknown"
		}

		var detail, title, desc string
		if al.isNewDev {
			detail = fmt.Sprintf("New device %q (%s)", devName, catLabel)
			if strings.TrimSpace(al.record.LastIP) != "" {
				detail += fmt.Sprintf(" from %s", al.record.LastIP)
			}
			if strings.TrimSpace(al.record.LastLocation) != "" {
				detail += fmt.Sprintf(" (%s)", al.record.LastLocation)
			}
			title = fmt.Sprintf("New Device Login: %s", al.record.Username)
			desc = fmt.Sprintf("%s started playing on an unrecognized device: %s (%s).", al.record.Username, devName, catLabel)
		} else {
			detail = fmt.Sprintf("New IP %s on %q (%s)", al.newIP, devName, catLabel)
			if strings.TrimSpace(al.record.LastLocation) != "" {
				detail += fmt.Sprintf(" (%s)", al.record.LastLocation)
			}
			title = fmt.Sprintf("New IP Login: %s", al.record.Username)
			desc = fmt.Sprintf("%s started playing from a new IP address (%s) on %s.", al.record.Username, al.newIP, devName)
		}

		prepared = append(prepared, preparedDeviceAlert{
			al:    al,
			title: title,
			desc:  desc,
			ipVal: ipVal,
			loc:   locVal,
			dev:   devName,
			cat:   catLabel,
			audit: store.AuditEntry{
				Timestamp:     now,
				BinID:         bin.ID,
				ActorUsername: "device-monitor",
				Action:        "device.new_login",
				Target:        al.record.Username,
				Detail:        detail,
			},
		})
	}

	// F26: Coalesce KnownDevices update AND all new-device audit entries into ONE BatchUpdate commit!
	if dirty || len(prepared) > 0 {
		if dirty {
			pruneKnownDevicesMap(known, keepKeys)
		}
		if batch != nil {
			if dirty {
				batch.hasDeviceUpdate = true
				batch.knownDevices = known
				scope.bin.KnownDevices = known
			}
			for _, p := range prepared {
				batch.auditEntries = append(batch.auditEntries, p.audit)
			}
		} else {
			var savedBin store.Bin
			bErr := st.BatchUpdate(func(state *store.State) error {
				changed := false
				if dirty {
					for i := range state.Bins {
						if state.Bins[i].ID == bin.ID {
							state.Bins[i].KnownDevices = known
							state.Bins[i].UpdatedAt = now
							state.Bins[i].Revision++
							savedBin = state.Bins[i]
							changed = true
							break
						}
					}
				}
				for _, p := range prepared {
					state.AppendAudit(p.audit)
					changed = true
				}
				if !changed {
					return store.ErrNoChange
				}
				return nil
			})
			if bErr == nil && dirty && savedBin.ID != "" {
				scope.bin = savedBin
			} else if bErr != nil {
				s.recordMaintenancePersistenceError("commit device observations", bErr)
			}
		}
	}

	// F22: Async non-blocking webhook enqueue (zero network I/O under Bin lock!).
	for _, p := range prepared {
		s.dispatchBinWebhookEvent(ctx, bin.ID, WebhookEventNewDeviceLogin, p.al.record.Key+":"+p.al.newIP, 0, webhookMessage{
			Title:       p.title,
			Description: p.desc,
			Color:       0xf59e0b,
			Fields: []webhookField{
				{Name: "Member", Value: p.al.record.Username, Inline: true},
				{Name: "Device", Value: p.dev, Inline: true},
				{Name: "Category", Value: p.cat, Inline: true},
				{Name: "IP Address", Value: p.ipVal, Inline: true},
				{Name: "Location", Value: p.loc, Inline: true},
				{Name: "Reason", Value: p.al.reason, Inline: true},
			},
			Timestamp: now,
		})
	}
}

func buildBinDevicesView(bin store.Bin, scope *binScope) BinDevicesView {
	items := make([]store.BinDeviceRecord, 0, len(bin.KnownDevices))
	for _, rec := range bin.KnownDevices {
		if scope != nil {
			if m, ok := scope.memberByID[rec.UserID]; ok && strings.TrimSpace(m.Username) != "" {
				rec.Username = m.Username
			}
		}
		rec.KnownIPs = slices.Clone(rec.KnownIPs)
		items = append(items, rec)
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].LastSeenAt.Equal(items[j].LastSeenAt) {
			return items[i].LastSeenAt.After(items[j].LastSeenAt)
		}
		ui := strings.ToLower(items[i].Username)
		uj := strings.ToLower(items[j].Username)
		if ui != uj {
			return ui < uj
		}
		ri := strings.ToLower(items[i].RawName)
		rj := strings.ToLower(items[j].RawName)
		if ri != rj {
			return ri < rj
		}
		return items[i].Key < items[j].Key
	})
	return BinDevicesView{
		Items:                  items,
		NewDeviceAlertsEnabled: bin.NewDeviceAlertsEnabled,
		AlertOnNewIP:           bin.AlertOnNewIP,
	}
}

func (s *Service) ListBinDevices(ctx context.Context, binID string, viewer Viewer) (BinDevicesView, error) {
	st, cl, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinDevicesView{}, err
	}
	if sessions, _, sErr := s.listSessionsByScope(ctx, cl); sErr == nil {
		unlock := s.lockBin(binID)
		s.observeBinDevicesLocked(ctx, st, cl, scope, sessions)
		unlock()
	}
	bin, err := st.GetBin(binID)
	if errors.Is(err, store.ErrBinNotFound) {
		return BinDevicesView{}, errNotFound("Bin not found.")
	}
	if err != nil {
		return BinDevicesView{}, err
	}
	return buildBinDevicesView(bin, scope), nil
}

func (s *Service) UpdateBinDeviceAlertSettings(ctx context.Context, binID string, viewer Viewer, in BinDeviceAlertSettingsInput) (BinDevicesView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinDevicesView{}, err
	}

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.NewDeviceAlertsEnabled = in.NewDeviceAlertsEnabled
		p.AlertOnNewIP = in.AlertOnNewIP
		p.DevicesBaselineReady = true
		return nil
	})
	if errors.Is(err, store.ErrBinNotFound) {
		return BinDevicesView{}, errNotFound("Bin not found.")
	}
	if err != nil {
		return BinDevicesView{}, err
	}
	scope.bin = updated

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "device.alert_settings",
		Target:        updated.Name,
		Detail:        fmt.Sprintf("New device alerts=%v, alert on new IP=%v", updated.NewDeviceAlertsEnabled, updated.AlertOnNewIP),
	})

	return buildBinDevicesView(updated, scope), nil
}

func (s *Service) UpdateBinDevice(ctx context.Context, binID, deviceKey string, viewer Viewer, in BinDeviceUpdateInput) (store.BinDeviceRecord, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return store.BinDeviceRecord{}, err
	}

	key := strings.TrimSpace(deviceKey)
	if key == "" {
		return store.BinDeviceRecord{}, errBadRequest("Device key is required.")
	}
	var trimmedNick string
	if in.Nickname != nil {
		trimmedNick = strings.TrimSpace(*in.Nickname)
		if len([]rune(trimmedNick)) > maxBinDeviceNicknameLen {
			return store.BinDeviceRecord{}, errBadRequest(fmt.Sprintf("Device nickname must be %d characters or fewer.", maxBinDeviceNicknameLen))
		}
	}

	var oldLabel string
	var saved store.BinDeviceRecord
	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		if p.KnownDevices == nil {
			return store.ErrDeviceNotFound
		}
		rec, ok := p.KnownDevices[key]
		if !ok {
			return store.ErrDeviceNotFound
		}
		if m, ok := scope.memberByID[rec.UserID]; ok && strings.TrimSpace(m.Username) != "" {
			rec.Username = m.Username
		}
		oldLabel = deviceDisplayName(rec)
		if in.Nickname != nil {
			rec.Nickname = trimmedNick
		}
		if in.Trusted != nil {
			rec.Trusted = *in.Trusted
		}
		p.KnownDevices[key] = rec
		saved = rec
		return nil
	})
	if errors.Is(err, store.ErrDeviceNotFound) {
		return store.BinDeviceRecord{}, errNotFound("Device not found.")
	}
	if errors.Is(err, store.ErrBinNotFound) {
		return store.BinDeviceRecord{}, errNotFound("Bin not found.")
	}
	if err != nil {
		return store.BinDeviceRecord{}, err
	}

	newLabel := deviceDisplayName(saved)
	var parts []string
	if in.Nickname != nil {
		if trimmedNick != "" {
			parts = append(parts, fmt.Sprintf("Renamed %q to %q", oldLabel, newLabel))
		} else {
			parts = append(parts, fmt.Sprintf("Cleared nickname on %q", saved.RawName))
		}
	}
	if in.Trusted != nil {
		if *in.Trusted {
			parts = append(parts, fmt.Sprintf("marked %q trusted", newLabel))
		} else {
			parts = append(parts, fmt.Sprintf("marked %q untrusted", newLabel))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("Updated device %q", newLabel))
	}
	target := strings.TrimSpace(saved.Username)
	if target == "" {
		target = newLabel
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "device.rename",
		Target:        target,
		Detail:        strings.Join(parts, "; "),
	})

	saved.KnownIPs = slices.Clone(saved.KnownIPs)
	return saved, nil
}

func (s *Service) DeleteBinDevice(ctx context.Context, binID, deviceKey string, viewer Viewer) error {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return err
	}

	key := strings.TrimSpace(deviceKey)
	if key == "" {
		return errBadRequest("Device key is required.")
	}

	var removed store.BinDeviceRecord
	_, err = st.UpdateBin(binID, func(p *store.Bin) error {
		if p.KnownDevices == nil {
			return store.ErrDeviceNotFound
		}
		rec, ok := p.KnownDevices[key]
		if !ok {
			return store.ErrDeviceNotFound
		}
		removed = rec
		delete(p.KnownDevices, key)
		return nil
	})
	if errors.Is(err, store.ErrDeviceNotFound) {
		return errNotFound("Device not found.")
	}
	if errors.Is(err, store.ErrBinNotFound) {
		return errNotFound("Bin not found.")
	}
	if err != nil {
		return err
	}

	target := strings.TrimSpace(removed.Username)
	if m, ok := scope.memberByID[removed.UserID]; ok && strings.TrimSpace(m.Username) != "" {
		target = m.Username
	}
	if target == "" {
		target = deviceDisplayName(removed)
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "device.forget",
		Target:        target,
		Detail:        fmt.Sprintf("Forgot device %q (%s)", deviceDisplayName(removed), deviceCategoryLabel(removed.Category)),
	})
	return nil
}
