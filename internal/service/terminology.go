package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/bakes82/silo-bins/internal/store"
)

// OwnerTerminologyResponse is returned by GET/PUT /api/owner/terminology for
// server administrators to inspect and edit the server-wide vocabulary.
type OwnerTerminologyResponse struct {
	Config   store.TerminologyConfig           `json:"config"`
	Resolved store.ResolvedTerminology         `json:"resolved"`
	Presets  map[string]store.TerminologyTerms `json:"presets"`
}

// TerminologyUpdateInput is the request payload for PUT /api/owner/terminology.
type TerminologyUpdateInput struct {
	Preset     string                 `json:"preset"`
	BasePreset string                 `json:"base_preset,omitempty"`
	Custom     store.TerminologyTerms `json:"custom,omitempty"`
}

func (s *Service) currentResolvedTerminology() store.ResolvedTerminology {
	if s == nil {
		return store.ResolveTerminology(store.TerminologyConfig{})
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return store.ResolveTerminology(store.TerminologyConfig{})
	}
	return store.ResolveTerminology(st.GetTerminology())
}

func (s *Service) currentTerms() store.TerminologyTerms {
	return s.currentResolvedTerminology().Terms
}

func resolveTermsOrDefault(terms ...store.TerminologyTerms) store.TerminologyTerms {
	if len(terms) == 0 {
		return store.SiloFarmTerms()
	}
	return store.ResolveTerminology(store.TerminologyConfig{
		Preset:     store.TerminologyPresetCustom,
		BasePreset: store.TerminologyPresetSiloFarm,
		Custom:     terms[0],
	}).Terms
}

func resolveTermsPtr(t *store.TerminologyTerms) store.TerminologyTerms {
	if t == nil {
		return store.SiloFarmTerms()
	}
	return resolveTermsOrDefault(*t)
}

func terminologyPresetsMap() map[string]store.TerminologyTerms {
	return map[string]store.TerminologyTerms{
		store.TerminologyPresetSiloFarm: store.SiloFarmTerms(),
		store.TerminologyPresetGeneric:  store.GenericTerms(),
	}
}

func countCustomTermOverrides(custom store.TerminologyTerms) int {
	vals := []string{
		custom.GroupSingular,
		custom.GroupPlural,
		custom.SubgroupSingular,
		custom.SubgroupPlural,
		custom.ManagerRole,
		custom.HelperRole,
		custom.Schedules,
		custom.ScheduleClosed,
		custom.DateException,
		custom.PassSingular,
		custom.PassPlural,
		custom.GroupWatchPass,
		custom.GuestPass,
		custom.TimeBank,
		custom.Reward,
		custom.CollectionSingular,
		custom.CollectionPlural,
		custom.NewArrivals,
		custom.Insights,
		custom.ActivityFeed,
		custom.Broadcast,
		custom.Capacity,
		custom.ApprovalInbox,
	}
	count := 0
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			count++
		}
	}
	return count
}

func (s *Service) GetTerminology(viewer Viewer) (OwnerTerminologyResponse, error) {
	if !viewer.Admin {
		return OwnerTerminologyResponse{}, errForbidden("Only server administrators can view server-wide terminology settings.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		cfg := store.NormalizeTerminologyConfig(store.TerminologyConfig{})
		return OwnerTerminologyResponse{
			Config:   cfg,
			Resolved: store.ResolveTerminology(cfg),
			Presets:  terminologyPresetsMap(),
		}, nil
	}
	cfg := st.GetTerminology()
	return OwnerTerminologyResponse{
		Config:   cfg,
		Resolved: store.ResolveTerminology(cfg),
		Presets:  terminologyPresetsMap(),
	}, nil
}

func (s *Service) UpdateTerminology(_ context.Context, in TerminologyUpdateInput, viewer Viewer) (OwnerTerminologyResponse, error) {
	if !viewer.Admin {
		return OwnerTerminologyResponse{}, errForbidden("Only server administrators can update server-wide terminology.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return OwnerTerminologyResponse{}, errBadRequest("Bins store is not initialized.")
	}

	preset := strings.ToLower(strings.TrimSpace(in.Preset))
	switch preset {
	case store.TerminologyPresetSiloFarm, store.TerminologyPresetGeneric, store.TerminologyPresetCustom:
	default:
		return OwnerTerminologyResponse{}, errBadRequest("Terminology preset must be \"silo_farm\", \"generic\", or \"custom\".")
	}

	basePreset := strings.ToLower(strings.TrimSpace(in.BasePreset))
	switch basePreset {
	case "":
		if preset == store.TerminologyPresetGeneric {
			basePreset = store.TerminologyPresetGeneric
		} else {
			basePreset = store.TerminologyPresetSiloFarm
		}
	case store.TerminologyPresetSiloFarm, store.TerminologyPresetGeneric:
	default:
		return OwnerTerminologyResponse{}, errBadRequest("Terminology base_preset must be \"silo_farm\" or \"generic\".")
	}
	if preset == store.TerminologyPresetSiloFarm || preset == store.TerminologyPresetGeneric {
		basePreset = preset
	}

	now := s.now().UTC()
	actor := strings.TrimSpace(viewer.UserName)
	if actor == "" {
		actor = "Admin"
	}

	cfg := store.TerminologyConfig{
		Preset:     preset,
		BasePreset: basePreset,
		Custom:     store.NormalizeTerminologyTerms(in.Custom),
		UpdatedAt:  &now,
		UpdatedBy:  actor,
	}

	saved, err := st.UpdateTerminology(cfg)
	if err != nil {
		return OwnerTerminologyResponse{}, err
	}
	s.invalidateReadCache()

	resolved := store.ResolveTerminology(saved)
	var detail string
	switch saved.Preset {
	case store.TerminologyPresetSiloFarm:
		detail = "Switched server vocabulary to Silo Farm preset (Bin / Bay / Gate Hours / Almanac / Town Crier)"
	case store.TerminologyPresetGeneric:
		detail = "Switched server vocabulary to Generic preset (Bin / Sub-Bin / Schedules & Limits / Insights / Broadcast)"
	default:
		nCustom := countCustomTermOverrides(saved.Custom)
		detail = fmt.Sprintf("Updated Custom server vocabulary (%d custom term override(s), base=%s, group=%q, subgroup=%q)",
			nCustom, saved.BasePreset, resolved.Terms.GroupSingular, resolved.Terms.SubgroupSingular)
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         "owner",
		ActorUserID:   viewer.UserID,
		ActorUsername: actor,
		Action:        "terminology.update",
		Target:        saved.Preset,
		Detail:        detail,
	})

	return OwnerTerminologyResponse{
		Config:   saved,
		Resolved: resolved,
		Presets:  terminologyPresetsMap(),
	}, nil
}
