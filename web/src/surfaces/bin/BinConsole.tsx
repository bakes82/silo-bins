import {
  BarChart3,
  Bell,
  Clock,
  FolderHeart,
  LayoutTemplate,
  MailPlus,
  ShieldAlert,
  ShieldCheck,
  Timer,
  UsersRound,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { api, getErrorMessage, isAbortError } from "@/api";
import { ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import { ScopeUnavailableCard, useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import {
  isFamilySection,
  isSettingsSection,
  type FamilySubSection,
  type ManagerSection,
  type SettingsSubSection,
} from "@/navigation";
import { BinCollectionsTab } from "@/surfaces/bin/BinCollectionsTab";
import { BinHomeLayoutTab } from "@/surfaces/bin/BinHomeLayoutTab";
import { BinInsightsTab, type InsightsSubTab } from "@/surfaces/bin/BinInsightsTab";
import { BinInvitesTab } from "@/surfaces/bin/BinInvitesTab";
import { BinMembersTab } from "@/surfaces/bin/BinMembersTab";
import { BinOverviewTab } from "@/surfaces/bin/BinOverviewTab";
import { BinPassesTab } from "@/surfaces/bin/BinPassesTab";
import { BinRequestsTab } from "@/surfaces/bin/BinRequestsTab";
import { BinTimeControlsTab } from "@/surfaces/bin/BinTimeControlsTab";
import { BinWebhooksTab } from "@/surfaces/bin/BinWebhooksTab";
import type {
  BinOverview,
  HouseholdPersonCard,
  HouseholdSummary,
  Viewer,
} from "@/types";

interface BinConsoleProps {
  binId: string;
  section: ManagerSection;
  viewer: Viewer;
  onOverviewLoaded: (overview: BinOverview | null) => void;
  onNavigateSection?: (section: ManagerSection) => void;
  onOpenOwnerHealth?: () => void;
}

export function BinConsole({
  binId,
  section,
  viewer,
  onOverviewLoaded,
  onNavigateSection,
  onOpenOwnerHealth,
}: BinConsoleProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const [overview, setOverview] = useState<BinOverview | null>(null);
  const [householdSummary, setHouseholdSummary] = useState<HouseholdSummary | null>(null);
  const [summaryLoading, setSummaryLoading] = useState(false);
  const [summaryError, setSummaryError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [pendingInsightsTab, setPendingInsightsTab] = useState<InsightsSubTab | undefined>(
    undefined,
  );
  const requestIdRef = useRef(0);
  const summaryReqIdRef = useRef(0);
  const overviewRef = useRef<BinOverview | null>(null);
  const overviewAbortRef = useRef<AbortController | null>(null);
  const summaryAbortRef = useRef<AbortController | null>(null);
  const pollInFlightRef = useRef(false);

  useEffect(() => {
    overviewRef.current = overview;
  }, [overview]);

  const publishOverview = useCallback(
    (data: BinOverview) => {
      overviewRef.current = data;
      setOverview(data);
      const combinedRequestsCount =
        (data.pending_requests_count ?? 0) + (data.pending_asks_count ?? 0);
      onOverviewLoaded({
        ...data,
        pending_requests_count: combinedRequestsCount,
        pending_asks_count: 0,
      });
    },
    [onOverviewLoaded],
  );

  const openKilledStreams = useCallback(() => {
    setPendingInsightsTab("killed");
    onNavigateSection?.("insights");
  }, [onNavigateSection]);

  const openActivityFeed = useCallback(() => {
    setPendingInsightsTab("household");
    onNavigateSection?.("insights");
  }, [onNavigateSection]);

  const openHomeLayout = useCallback(() => {
    onNavigateSection?.("home");
  }, [onNavigateSection]);

  const openRequests = useCallback(() => {
    onNavigateSection?.("requests");
  }, [onNavigateSection]);

  const openDevices = useCallback(() => {
    onNavigateSection?.("members");
  }, [onNavigateSection]);

  const openTimeControls = useCallback(() => {
    onNavigateSection?.("time-controls");
  }, [onNavigateSection]);

  const openPasses = useCallback(() => {
    onNavigateSection?.("passes");
  }, [onNavigateSection]);

  const openCollections = useCallback(() => {
    onNavigateSection?.("collections");
  }, [onNavigateSection]);

  const consumeInsightsTab = useCallback(() => {
    setPendingInsightsTab(undefined);
  }, []);

  const loadHouseholdSummary = useCallback(
    async (quiet = false, externalSignal?: AbortSignal) => {
      summaryAbortRef.current?.abort();
      const controller = new AbortController();
      summaryAbortRef.current = controller;

      const onExternalAbort = () => controller.abort();
      if (externalSignal) {
        if (externalSignal.aborted) {
          controller.abort();
          return;
        }
        externalSignal.addEventListener("abort", onExternalAbort, { once: true });
      }

      const reqId = ++summaryReqIdRef.current;
      if (!quiet) setSummaryLoading(true);
      try {
        const data = await api.getHouseholdSummary(binId, { signal: controller.signal });
        if (controller.signal.aborted || reqId !== summaryReqIdRef.current) return;
        setHouseholdSummary(data);
        setSummaryError(null);
      } catch (err) {
        if (controller.signal.aborted || isAbortError(err) || reqId !== summaryReqIdRef.current) {
          return;
        }
        setSummaryError(getErrorMessage(err, "Failed to refresh Bin status."));
      } finally {
        externalSignal?.removeEventListener("abort", onExternalAbort);
        if (summaryAbortRef.current === controller) {
          summaryAbortRef.current = null;
        }
        if (reqId === summaryReqIdRef.current) {
          setSummaryLoading(false);
        }
      }
    },
    [binId],
  );

  const loadOverview = useCallback(
    async (quiet = false, externalSignal?: AbortSignal) => {
      overviewAbortRef.current?.abort();
      const controller = new AbortController();
      overviewAbortRef.current = controller;

      const onExternalAbort = () => controller.abort();
      if (externalSignal) {
        if (externalSignal.aborted) {
          controller.abort();
          return;
        }
        externalSignal.addEventListener("abort", onExternalAbort, { once: true });
      }

      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const data = await api.getBinOverview(binId, { signal: controller.signal });
        if (controller.signal.aborted || reqId !== requestIdRef.current) return;
        publishOverview(data);
      } catch (err) {
        if (controller.signal.aborted || isAbortError(err) || reqId !== requestIdRef.current) {
          return;
        }
        setError(getErrorMessage(err, "Failed to load Bin overview."));
      } finally {
        externalSignal?.removeEventListener("abort", onExternalAbort);
        if (overviewAbortRef.current === controller) {
          overviewAbortRef.current = null;
        }
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [binId, publishOverview],
  );

  // Reset and fetch on household switch; cancel any in-flight responses for the previous household.
  useEffect(() => {
    overviewAbortRef.current?.abort();
    summaryAbortRef.current?.abort();
    overviewRef.current = null;
    setOverview(null);
    setHouseholdSummary(null);
    setError(null);
    setSummaryError(null);
    onOverviewLoaded(null);
    void loadOverview(false);
    void loadHouseholdSummary(false);
    return () => {
      requestIdRef.current += 1;
      summaryReqIdRef.current += 1;
      overviewAbortRef.current?.abort();
      summaryAbortRef.current?.abort();
      overviewAbortRef.current = null;
      summaryAbortRef.current = null;
    };
  }, [binId, loadOverview, loadHouseholdSummary, onOverviewLoaded]);

  // Refresh household summary immediately when returning to Home view.
  useEffect(() => {
    if (section === "overview" && overview?.bin.id === binId) {
      void loadHouseholdSummary(true);
    }
  }, [section, binId, overview?.bin.id, loadHouseholdSummary]);

  // Sequential post-completion polling with AbortController, error backoff,
  // and visibility pause — guarantees at most 1 in-flight poll per console (F24 / HH-01).
  useEffect(() => {
    if (section !== "overview") return;

    const BASE_POLL_MS = 15_000;
    const MAX_BACKOFF_MS = 60_000;
    let stopped = false;
    let failureStreak = 0;
    let timerId: number | null = null;
    let pollController: AbortController | null = null;

    const clearTimer = () => {
      if (timerId !== null) {
        window.clearTimeout(timerId);
        timerId = null;
      }
    };

    const nextDelayMs = () => {
      if (failureStreak <= 0) return BASE_POLL_MS;
      return Math.min(MAX_BACKOFF_MS, BASE_POLL_MS * 2 ** Math.min(failureStreak, 2));
    };

    const scheduleNext = () => {
      clearTimer();
      if (stopped || document.visibilityState !== "visible") return;
      timerId = window.setTimeout(() => {
        timerId = null;
        void runPoll();
      }, nextDelayMs());
    };

    const runPoll = async () => {
      if (stopped || document.visibilityState !== "visible") return;
      if (
        pollInFlightRef.current ||
        overviewAbortRef.current !== null ||
        summaryAbortRef.current !== null
      ) {
        scheduleNext();
        return;
      }

      pollInFlightRef.current = true;
      pollController = new AbortController();
      const signal = pollController.signal;

      try {
        const [summaryData, live] = await Promise.all([
          api.getHouseholdSummary(binId, { signal }),
          api.getBinLiveStatus(binId, { signal }),
        ]);
        if (stopped || signal.aborted) return;

        setHouseholdSummary(summaryData);
        setSummaryError(null);

        const current = overviewRef.current;
        if (!current) {
          await loadOverview(true, signal);
        } else {
          const currentRev = current.bin.revision ?? 0;
          const currentMembers = current.members?.length ?? 0;
          if (
            (live.bin_revision > 0 && currentRev > 0 && live.bin_revision !== currentRev) ||
            live.member_count !== currentMembers
          ) {
            await loadOverview(true, signal);
          } else if (current.bin.id === live.bin_id) {
            publishOverview({
              ...current,
              active_streams: live.active_streams,
              active_transcodes: live.active_transcodes,
              paused_streams: live.paused_streams,
              allocated_streams: live.allocated_streams,
              allocated_transcodes: live.allocated_transcodes,
              full_session_telemetry: live.full_session_telemetry,
              live_sessions: live.live_sessions,
              pending_requests_count: live.pending_requests_count,
              pending_asks_count: live.pending_asks_count,
              pending_invites_count: live.pending_invites_count,
              active_passes_count: live.active_passes_count,
            });
          }
        }
        failureStreak = 0;
      } catch (err) {
        if (!stopped && !signal.aborted && !isAbortError(err)) {
          failureStreak += 1;
          setSummaryError(getErrorMessage(err, "Failed to refresh Bin status."));
        }
      } finally {
        pollInFlightRef.current = false;
        pollController = null;
        if (!stopped) {
          scheduleNext();
        }
      }
    };

    const handleVisibilityChange = () => {
      if (stopped) return;
      if (document.visibilityState === "hidden") {
        clearTimer();
        pollController?.abort();
        return;
      }
      if (!pollInFlightRef.current && timerId === null) {
        void runPoll();
      }
    };

    document.addEventListener("visibilitychange", handleVisibilityChange);
    scheduleNext();

    return () => {
      stopped = true;
      clearTimer();
      pollController?.abort();
      pollController = null;
      document.removeEventListener("visibilitychange", handleVisibilityChange);
    };
  }, [binId, section, loadOverview, publishOverview]);

  const handlePersonUpdated = useCallback((updatedPerson: HouseholdPersonCard) => {
    setHouseholdSummary((prev) => {
      if (!prev) return prev;
      const people = (prev.people ?? []).map((p) =>
        p.target_key === updatedPerson.target_key ? updatedPerson : p,
      );
      return { ...prev, people };
    });
  }, []);

  const refreshHome = useCallback(async () => {
    await Promise.all([loadOverview(true), loadHouseholdSummary(true)]);
  }, [loadOverview, loadHouseholdSummary]);

  const canUsers = hasCap("users");
  const canProfiles = hasCap("profiles");
  const canCatalogRead = hasCap("catalog_read");
  const canCollections = hasCap("collections");
  const canHomeSections = hasCap("home_sections");
  const canInvitations = hasCap("invitations");
  const canMonitorRead = hasCap("monitor_read");
  const canSessionsControl = hasCap("sessions_control");
  const showTimeControlsTab = canUsers || canSessionsControl || canMonitorRead || hasCap("sessions_summary");
  const showPassesTab = canUsers || canProfiles || canCatalogRead;

  const familyTabs = useMemo<ReadonlyArray<SegmentedTabItem<FamilySubSection>>>(() => {
    const membersCount = overview?.members?.length ?? 0;
    const activePassesCount = overview?.active_passes_count ?? 0;
    const pendingInvitesCount = overview?.pending_invites_count ?? 0;
    const items: SegmentedTabItem<FamilySubSection>[] = [];
    if (canUsers) {
      items.push({ value: "members", label: "People", icon: UsersRound, badge: membersCount });
    }
    if (showTimeControlsTab) {
      items.push({ value: "time-controls", label: terms.schedules, icon: Clock });
    }
    if (showPassesTab) {
      items.push({
        value: "passes",
        label: terms.pass_plural,
        icon: Timer,
        badge: activePassesCount,
        badgeVariant: "primary",
      });
    }
    if (canInvitations) {
      items.push({
        value: "invites",
        label: "Invites & Setup",
        icon: MailPlus,
        badge: pendingInvitesCount,
      });
    }
    return items;
  }, [
    canUsers,
    showTimeControlsTab,
    showPassesTab,
    canInvitations,
    overview?.members?.length,
    overview?.active_passes_count,
    overview?.pending_invites_count,
    terms.schedules,
    terms.pass_plural,
  ]);

  const settingsTabs = useMemo<ReadonlyArray<SegmentedTabItem<SettingsSubSection>>>(() => {
    const collectionsCount = (overview?.collections ?? []).filter((c) =>
      Boolean(c.source_collection_id),
    ).length;
    const showInsights =
      viewer.admin ||
      overview?.bin.allow_insights !== false ||
      section === "insights";
    const items: SegmentedTabItem<SettingsSubSection>[] = [];
    if (canCollections) {
      items.push({
        value: "collections",
        label: terms.collection_plural,
        icon: FolderHeart,
        badge: collectionsCount,
      });
    }
    if (canHomeSections) {
      items.push({ value: "home", label: "Home Screen", icon: LayoutTemplate });
    }
    if (showInsights) {
      items.push({
        value: "insights",
        label: canMonitorRead ? terms.insights : terms.activity_feed,
        icon: BarChart3,
      });
    }
    items.push({ value: "webhooks", label: `${terms.broadcast} & Webhooks`, icon: Bell });
    return items;
  }, [
    canCollections,
    canHomeSections,
    canMonitorRead,
    overview?.collections,
    overview?.bin.allow_insights,
    viewer.admin,
    section,
    terms.collection_plural,
    terms.insights,
    terms.activity_feed,
    terms.broadcast,
  ]);

  if (loading && !overview) {
    return <LoadingView label={`Loading ${terms.group_singular}...`} />;
  }

  if (!overview) {
    return (
      <div className="space-y-4">
        <ErrorBanner
          message={error || `Could not load this ${terms.group_singular}.`}
          onRetry={() => void loadOverview(false)}
        />
      </div>
    );
  }

  const isHelper = overview.viewer_role === "helper";
  const inFamily = isFamilySection(section);
  const inSettings = isSettingsSection(section);
  const isManagerOnlySection =
    section === "collections" ||
    section === "home" ||
    section === "invites" ||
    section === "webhooks";

  return (
    <div className="space-y-6">
      {overview.read_only_profile && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-3 rounded-xl border px-4 py-3 text-sm"
        >
          <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <strong>Read-only profile:</strong> You&apos;re signed in on a secondary profile (
            {viewer.profile_name || "non-primary"}). Switch to your primary profile in Silo to make
            changes.
          </div>
        </div>
      )}

      {/* HH-12: Task-grouped prominent SegmentedTabs for Members & Settings */}
      {inFamily && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-muted-foreground text-xs font-semibold tracking-wider uppercase">
                {overview.bin.name} · Members
              </span>
              {isHelper && (
                <Badge variant="info" className="gap-1 px-1.5 py-0 text-[0.65rem]">
                  <ShieldCheck className="h-3 w-3" />
                  {terms.helper_role}
                </Badge>
              )}
            </div>
            {isHelper && isManagerOnlySection && !overview.read_only_profile && (
              <span className="text-muted-foreground text-xs">
                View only · Ask a {terms.manager_role} to edit setup
              </span>
            )}
          </div>
          {familyTabs.length > 0 && (
            <SegmentedTabs
              items={familyTabs}
              value={section}
              onValueChange={(next) => onNavigateSection?.(next)}
              ariaLabel="Members sections"
            />
          )}
        </div>
      )}

      {inSettings && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-muted-foreground text-xs font-semibold tracking-wider uppercase">
                {overview.bin.name} · Settings
              </span>
              {isHelper && (
                <Badge variant="info" className="gap-1 px-1.5 py-0 text-[0.65rem]">
                  <ShieldCheck className="h-3 w-3" />
                  {terms.helper_role}
                </Badge>
              )}
            </div>
            {isHelper && isManagerOnlySection && !overview.read_only_profile && (
              <span className="text-muted-foreground text-xs">
                View only · Ask a {terms.manager_role} to change {terms.group_singular} settings
              </span>
            )}
          </div>
          {settingsTabs.length > 0 && (
            <SegmentedTabs
              items={settingsTabs}
              value={section}
              onValueChange={(next) => onNavigateSection?.(next)}
              ariaLabel="Settings sections"
            />
          )}
        </div>
      )}

      {error && <ErrorBanner message={error} onRetry={() => void loadOverview(true)} />}

      {section === "overview" && (
        <BinOverviewTab
          overview={overview}
          summary={householdSummary}
          summaryLoading={summaryLoading}
          summaryError={summaryError}
          isAdmin={viewer.admin}
          refreshing={refreshing}
          onRefresh={refreshHome}
          onPersonUpdated={handlePersonUpdated}
          onOpenRequests={onNavigateSection ? openRequests : undefined}
          onOpenDevices={onNavigateSection ? openDevices : undefined}
          onOpenTimeControls={
            onNavigateSection && showTimeControlsTab ? openTimeControls : undefined
          }
          onOpenPasses={onNavigateSection && showPassesTab ? openPasses : undefined}
          onOpenCollections={
            onNavigateSection && canCollections ? openCollections : undefined
          }
          onOpenActivityFeed={onNavigateSection ? openActivityFeed : undefined}
          onInspectKilledStreams={
            canMonitorRead && (viewer.admin || overview.bin.allow_insights !== false)
              ? openKilledStreams
              : undefined
          }
        />
      )}

      {section === "members" && (
        canUsers ? (
          <BinMembersTab
            overview={overview}
            isAdmin={viewer.admin}
            viewerUserId={viewer.user_id}
            refreshing={refreshing}
            onRefresh={() => loadOverview(true)}
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:users"
            featureLabel="Members"
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "passes" && (
        showPassesTab ? (
          <BinPassesTab
            overview={overview}
            onRefreshOverview={() => loadOverview(true)}
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:users:profiles"
            featureLabel={terms.pass_plural}
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "time-controls" && (
        showTimeControlsTab ? (
          <BinTimeControlsTab
            overview={overview}
            onRefreshOverview={() => loadOverview(true)}
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:sessions:control"
            featureLabel={terms.schedules}
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "insights" && (
        <BinInsightsTab
          overview={overview}
          isAdmin={viewer.admin}
          viewerUserId={viewer.user_id}
          initialSubTab={pendingInsightsTab}
          onConsumeInitialSubTab={consumeInsightsTab}
          onRefresh={() => loadOverview(true)}
        />
      )}

      {section === "collections" && (
        canCollections ? (
          <BinCollectionsTab
            overview={overview}
            isAdmin={viewer.admin}
            onRefresh={() => loadOverview(true)}
            onOpenHomeLayout={
              onNavigateSection &&
              canHomeSections &&
              (viewer.admin || overview.bin.allow_home_layout)
                ? openHomeLayout
                : undefined
            }
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:users:collections"
            featureLabel={terms.collection_plural}
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "home" && (
        canHomeSections ? (
          <BinHomeLayoutTab
            overview={overview}
            isAdmin={viewer.admin}
            onRefresh={() => loadOverview(true)}
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:users:sections"
            featureLabel="Home Screen"
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "invites" && (
        canInvitations ? (
          <BinInvitesTab
            overview={overview}
            onRefresh={() => loadOverview(true)}
          />
        ) : (
          <ScopeUnavailableCard
            scope="admin:invitations"
            featureLabel="Invites & Setup"
            isAdmin={viewer.admin}
            onOpenOwnerHealth={onOpenOwnerHealth}
          />
        )
      )}

      {section === "requests" && (
        <BinRequestsTab
          overview={overview}
          isAdmin={viewer.admin}
          onRefresh={() => loadOverview(true)}
        />
      )}

      {section === "webhooks" && <BinWebhooksTab overview={overview} />}
    </div>
  );
}
