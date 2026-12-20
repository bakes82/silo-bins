package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

func TestVariableTerminologyEnginePresetsCustomPersistenceAndDynamicCopy(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	svc, err := New(Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("New service: %v", err)
	}
	defer svc.Close()

	admin := Viewer{UserID: 1, Admin: true, UserName: "owner", ProfilePrimary: true}
	manager := Viewer{UserID: 2, Admin: false, UserName: "sarah", ProfilePrimary: true}
	helper := Viewer{UserID: 3, Admin: false, UserName: "bob", ProfilePrimary: true}
	member := Viewer{UserID: 4, Admin: false, UserName: "alex", ProfilePrimary: true}

	// 1. Default store resolves cleanly to silo_farm with full Silo Farm flavor.
	bootDefault, err := svc.Bootstrap(ctx, admin)
	if err != nil {
		t.Fatalf("Bootstrap default: %v", err)
	}
	if bootDefault.Terminology.Preset != store.TerminologyPresetSiloFarm {
		t.Fatalf("expected default preset silo_farm, got %q", bootDefault.Terminology.Preset)
	}
	sf := bootDefault.Terminology.Terms
	if sf.GroupSingular != "Bin" || sf.GroupPlural != "Bins" ||
		sf.SubgroupSingular != "Bay" || sf.SubgroupPlural != "Bays" ||
		sf.ManagerRole != "Bin Steward" || sf.HelperRole != "Bin Helper" ||
		sf.Schedules != "Gate Hours" || sf.ScheduleClosed != "Gate Closed" ||
		sf.DateException != "Open-Gate Exception" ||
		sf.PassSingular != "Gate Pass" || sf.PassPlural != "Gate Passes" ||
		sf.GroupWatchPass != "Group Gate Pass" || sf.GuestPass != "Guest Pass" ||
		sf.TimeBank != "Time Reserve" || sf.Reward != "Reward" ||
		sf.CollectionSingular != "Crate" || sf.CollectionPlural != "Crates" ||
		sf.NewArrivals != "Fresh Harvest" ||
		sf.Insights != "Almanac" || sf.ActivityFeed != "Bin Ledger" ||
		sf.Broadcast != "Town Crier" || sf.Capacity != "Flow Ceiling" ||
		sf.ApprovalInbox != "Dispatch Queue" {
		t.Fatalf("unexpected Silo Farm default terms: %+v", sf)
	}

	// Non-admin callers are strictly rejected (403 Forbidden) on Get/UpdateTerminology.
	for _, nonAdmin := range []Viewer{manager, helper, member} {
		if _, err := svc.GetTerminology(nonAdmin); err == nil {
			t.Fatalf("expected 403 for GetTerminology as %s", nonAdmin.UserName)
		}
		if _, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{Preset: store.TerminologyPresetGeneric}, nonAdmin); err == nil {
			t.Fatalf("expected 403 for UpdateTerminology as %s", nonAdmin.UserName)
		}
	}

	// Reject invalid preset / base_preset cleanly.
	if _, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{Preset: "invalid_mode"}, admin); err == nil {
		t.Fatalf("expected 400 on invalid preset")
	}
	if _, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{Preset: store.TerminologyPresetCustom, BasePreset: "bogus"}, admin); err == nil {
		t.Fatalf("expected 400 on invalid base_preset")
	}

	// Shared bedtime evaluation fixture at 10:00 PM UTC (opens 7:00 AM UTC next morning).
	nightNow := time.Date(2026, 6, 10, 22, 0, 0, 0, time.UTC)
	nextOpen := time.Date(2026, 6, 11, 7, 0, 0, 0, time.UTC)
	bedtimeEval := ruleEval{
		rule: store.TimeRule{
			ID:       "tr_bed",
			Name:     "Night Rule",
			Timezone: "UTC",
		},
		sched: scheduleEval{
			InAllowedWindow: false,
			NextChangeAt:    &nextOpen,
		},
	}
	makePolicyInput := func(terms store.TerminologyTerms) EffectivePolicyInput {
		return EffectivePolicyInput{
			Bin:               store.Bin{ID: "bin_1", Name: "North"},
			ParentGroup:       siloclient.AccessGroup{ID: "10", Name: "North", GroupMaxStreams: 2},
			Member:            siloclient.AdminUser{ID: "4", Username: "alex", Enabled: true},
			ProfileID:         "p-alex",
			ApplicableRules:   []ruleEval{bedtimeEval},
			SessionsAvailable: true,
			Freshness:         PolicyFreshnessLive,
			Now:               nightNow,
			Terms:             &terms,
		}
	}

	// Default Silo Farm policy headline + caveat
	polSF := EvaluateEffectivePolicyForPerson(makePolicyInput(svc.currentTerms()))
	if polSF.Headline != "Gate Closed until 7:00 AM" {
		t.Fatalf("Silo Farm bedtime headline = %q, want %q", polSF.Headline, "Gate Closed until 7:00 AM")
	}
	if !strings.Contains(polSF.ExtraTimeCaveat, "Gate Hours") {
		t.Fatalf("Silo Farm caveat should mention Gate Hours, got %q", polSF.ExtraTimeCaveat)
	}

	// 2. Switching to Generic updates /api/bootstrap, PolicyExplanation, and RequestProgressStage!
	genResp, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{
		Preset: store.TerminologyPresetGeneric,
	}, admin)
	if err != nil {
		t.Fatalf("UpdateTerminology generic: %v", err)
	}
	if genResp.Resolved.Preset != store.TerminologyPresetGeneric ||
		genResp.Resolved.Terms.SubgroupSingular != "Sub-Bin" ||
		genResp.Resolved.Terms.ManagerRole != "Bin Manager" ||
		genResp.Resolved.Terms.ScheduleClosed != "Quiet Hours" ||
		genResp.Resolved.Terms.Insights != "Insights" ||
		genResp.Resolved.Terms.Broadcast != "Broadcast" {
		t.Fatalf("unexpected generic resolved terms: %+v", genResp.Resolved)
	}

	bootGen, err := svc.Bootstrap(ctx, admin)
	if err != nil {
		t.Fatalf("Bootstrap generic: %v", err)
	}
	if bootGen.Terminology.Preset != store.TerminologyPresetGeneric || bootGen.Terminology.Terms.ScheduleClosed != "Quiet Hours" {
		t.Fatalf("Bootstrap did not reflect generic preset: %+v", bootGen.Terminology)
	}

	polGen := EvaluateEffectivePolicyForPerson(makePolicyInput(svc.currentTerms()))
	if polGen.Headline != "Quiet Hours until 7:00 AM" {
		t.Fatalf("Generic bedtime headline = %q, want %q", polGen.Headline, "Quiet Hours until 7:00 AM")
	}
	if !strings.Contains(polGen.ExtraTimeCaveat, "Schedules & Limits") {
		t.Fatalf("Generic caveat should mention Schedules & Limits, got %q", polGen.ExtraTimeCaveat)
	}
	progGen := MapRequestProgressStage(
		siloclient.MediaRequest{ID: "r1", Title: "Dune", Status: "pending"},
		store.RequestModerationModeDirect,
		nil, nil, false, false,
		svc.currentTerms(),
	)
	if progGen.StageLabel != "Waiting for Bin approval" {
		t.Fatalf("Generic pending stage label = %q, want %q", progGen.StageLabel, "Waiting for Bin approval")
	}

	// 3. Switching to Custom trims/truncates safely, falls back to base_preset for blank fields,
	//    persists across store reload, and updates PolicyExplanation + RequestProgressStage!
	longBroadcast := "   Megaphone\t\nCentral Command Broadcasting Station Extra Long Name   "
	customResp, err := svc.UpdateTerminology(ctx, TerminologyUpdateInput{
		Preset:     store.TerminologyPresetCustom,
		BasePreset: store.TerminologyPresetSiloFarm,
		Custom: store.TerminologyTerms{
			GroupSingular:    "  Squad  ",
			GroupPlural:      "Squads",
			SubgroupSingular: "Pod",
			ScheduleClosed:   "After Hours",
			Broadcast:        longBroadcast,
			// Leave other fields blank to verify fallback to Silo Farm base_preset!
		},
	}, admin)
	if err != nil {
		t.Fatalf("UpdateTerminology custom: %v", err)
	}
	ct := customResp.Resolved.Terms
	if ct.GroupSingular != "Squad" || ct.GroupPlural != "Squads" ||
		ct.SubgroupSingular != "Pod" || ct.ScheduleClosed != "After Hours" {
		t.Fatalf("unexpected custom resolved terms: %+v", ct)
	}
	if len([]rune(ct.Broadcast)) > store.MaxTerminologyTermRunes || strings.ContainsAny(ct.Broadcast, "\t\n") {
		t.Fatalf("custom Broadcast was not sanitized/capped to %d runes: %q (len=%d)", store.MaxTerminologyTermRunes, ct.Broadcast, len([]rune(ct.Broadcast)))
	}
	// Blank custom fields fall back to BasePreset (silo_farm):
	if ct.Insights != "Almanac" || ct.CollectionSingular != "Crate" || ct.TimeBank != "Time Reserve" {
		t.Fatalf("blank custom fields did not fall back to silo_farm base_preset: %+v", ct)
	}

	polCustom := EvaluateEffectivePolicyForPerson(makePolicyInput(svc.currentTerms()))
	if polCustom.Headline != "After Hours until 7:00 AM" {
		t.Fatalf("Custom bedtime headline = %q, want %q", polCustom.Headline, "After Hours until 7:00 AM")
	}
	// Verify pool_full uses custom GroupSingular ("Squad")!
	polPoolFull := EvaluateEffectivePolicyForPerson(EffectivePolicyInput{
		Bin:               store.Bin{ID: "bin_1", Name: "North"},
		ParentGroup:       siloclient.AccessGroup{ID: "10", Name: "North", GroupMaxStreams: 2},
		Member:            siloclient.AdminUser{ID: "4", Username: "alex", Enabled: true},
		ProfileID:         "p-alex",
		PoolActiveStreams: 2,
		SessionsAvailable: true,
		Freshness:         PolicyFreshnessLive,
		Now:               nightNow,
		Terms:             &ct,
	})
	if polPoolFull.Headline != "All Squad streams are currently in use" {
		t.Fatalf("Custom pool_full headline = %q, want %q", polPoolFull.Headline, "All Squad streams are currently in use")
	}

	progCustom := MapRequestProgressStage(
		siloclient.MediaRequest{ID: "r2", Title: "Arrival", Status: "pending"},
		store.RequestModerationModeDirect,
		nil, nil, false, false,
		svc.currentTerms(),
	)
	if progCustom.StageLabel != "Waiting for Squad approval" {
		t.Fatalf("Custom pending stage label = %q, want %q", progCustom.StageLabel, "Waiting for Squad approval")
	}

	// 4. Reload a brand-new Service from the same DataDir and confirm custom config persists!
	reloadedSvc, err := New(Config{DataDir: dataDir})
	if err != nil {
		t.Fatalf("reload Service: %v", err)
	}
	defer reloadedSvc.Close()

	reloadedBoot, err := reloadedSvc.Bootstrap(ctx, member)
	if err != nil {
		t.Fatalf("reloaded Bootstrap: %v", err)
	}
	if reloadedBoot.Terminology.Preset != store.TerminologyPresetCustom ||
		reloadedBoot.Terminology.Terms.GroupSingular != "Squad" ||
		reloadedBoot.Terminology.Terms.SubgroupSingular != "Pod" ||
		reloadedBoot.Terminology.Terms.ScheduleClosed != "After Hours" ||
		reloadedBoot.Terminology.Terms.Insights != "Almanac" {
		t.Fatalf("reloaded Bootstrap lost custom terminology: %+v", reloadedBoot.Terminology)
	}

	// Verify audit trail recorded the terminology updates!
	reloadedStore, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	audit := reloadedStore.ListAudit("owner", 10)
	foundTermAudit := false
	for _, a := range audit {
		if a.Action == "terminology.update" && a.Target == store.TerminologyPresetCustom {
			foundTermAudit = true
			break
		}
	}
	if !foundTermAudit {
		t.Fatalf("expected terminology.update audit entry for custom preset, got %+v", audit)
	}
}
