import {
  Activity,
  AlertTriangle,
  BarChart3,
  CheckCircle2,
  Clock,
  Film,
  Globe,
  History,
  Lightbulb,
  ListFilter,
  MonitorSmartphone,
  Play,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Square,
  Users,
  Wifi,
  Zap,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import { EmptyPanel, ErrorBanner, KpiCard, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  formatDateTime,
  formatMinutes,
  formatRelativeTime,
  pct,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { MemberSessionsDialog } from "@/surfaces/bin/MemberSessionsDialog";
import { BinInsightsActivityPanel } from "@/surfaces/bin/BinInsightsActivityPanel";
import { BinInsightsHealthPanel } from "@/surfaces/bin/BinInsightsHealthPanel";
import { BinInsightsRewindPanel } from "@/surfaces/bin/BinInsightsRewindPanel";
import { HouseholdActivityCard } from "@/surfaces/bin/HouseholdActivityCard";
import type {
  HourlyInsightBucket,
  InsightsRange,
  KilledStreamEntry,
  BinInsightsView,
  BinMemberView,
  BinOverview,
  SharingAlert,
} from "@/types";

export type InsightsSubTab =
  | "household"
  | "overview"
  | "activity"
  | "killed"
  | "health"
  | "rewind";

interface BinInsightsTabProps {
  overview: BinOverview;
  isAdmin: boolean;
  viewerUserId: number;
  initialSubTab?: InsightsSubTab;
  onConsumeInitialSubTab?: () => void;
  onRefresh?: () => Promise<void> | void;
}

const RANGE_OPTIONS: ReadonlyArray<{
  value: InsightsRange;
  label: string;
  shortLabel: string;
}> = [
  { value: "today", label: "Today", shortLabel: "Today" },
  { value: "7d", label: "Last 7 Days", shortLabel: "7d" },
  { value: "30d", label: "Last 30 Days", shortLabel: "30d" },
  { value: "90d", label: "Last 90 Days", shortLabel: "90d" },
];

function formatHourTick(hour: number): string {
  return `${String(hour).padStart(2, "0")}h`;
}

function formatHourRange(hour: number): string {
  const h = String(hour).padStart(2, "0");
  return `${h}:00–${h}:59`;
}

function formatMediaType(raw: string | undefined): string {
  if (!raw) return "Media";
  const lower = raw.toLowerCase();
  if (lower === "movie") return "Movie";
  if (lower === "episode" || lower === "tv" || lower === "series") return "Episode";
  if (lower === "track" || lower === "audio" || lower === "music") return "Audio";
  if (lower === "audiobook") return "Audiobook";
  return raw.charAt(0).toUpperCase() + raw.slice(1);
}

function formatSharingAlertKind(kind: SharingAlert["kind"]): string {
  switch (kind) {
    case "simultaneous_multi_ip":
      return "Simultaneous Multi-IP";
    case "ip_sprawl":
      return "IP Sprawl";
    case "device_sprawl":
      return "Device Sprawl";
    default:
      return String(kind).replaceAll("_", " ");
  }
}

function killedSourceBadge(entry: KilledStreamEntry) {
  switch ((entry.source || "").toLowerCase()) {
    case "manual_stop":
      return { label: "Manual Stop", variant: "dangerSoft" as const };
    case "time_freeze":
      return { label: "Manual Pause", variant: "info" as const };
    case "time_schedule":
      return { label: "Schedule Curfew", variant: "warning" as const };
    case "time_quota":
      return { label: "Watch Limit", variant: "warning" as const };
    case "sign_out_all":
      return { label: "Sign Out All", variant: "dangerSoft" as const };
    case "core_terminated":
      return { label: "Silo Core / VIP Preemption", variant: "secondary" as const };
    default: {
      const fallback = entry.source
        ? entry.source.replaceAll("_", " ").replace(/\b\w/g, (c) => c.toUpperCase())
        : "Terminated";
      return { label: fallback, variant: "dangerSoft" as const };
    }
  }
}

export function BinInsightsTab({
  overview,
  isAdmin,
  viewerUserId,
  initialSubTab,
  onConsumeInitialSubTab,
  onRefresh,
}: BinInsightsTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canMonitorRead = hasCap("monitor_read");
  const { bin } = overview;
  const readOnly = overview.read_only_profile;
  const insightsAllowed = canMonitorRead && (isAdmin || bin.allow_insights !== false);

  const [subTab, setSubTab] = useState<InsightsSubTab>(
    canMonitorRead ? initialSubTab ?? "household" : "household",
  );
  const [activityMemberId, setActivityMemberId] = useState<number>(0);

  const [range, setRange] = useState<InsightsRange>("7d");
  const [insights, setInsights] = useState<BinInsightsView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [hoveredHour, setHoveredHour] = useState<number | null>(null);
  const [inspectMember, setInspectMember] = useState<BinMemberView | null>(null);
  const requestIdRef = useRef(0);
  const prevBinIdRef = useRef(bin.id);
  const insightsRef = useRef<BinInsightsView | null>(null);
  insightsRef.current = insights;

  useEffect(() => {
    if (initialSubTab) {
      setSubTab(canMonitorRead ? initialSubTab : "household");
      onConsumeInitialSubTab?.();
    }
  }, [initialSubTab, canMonitorRead, onConsumeInitialSubTab]);

  useEffect(() => {
    if (!canMonitorRead && subTab !== "household") {
      setSubTab("household");
    }
  }, [canMonitorRead, subTab]);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (!insightsAllowed) {
        setLoading(false);
        setRefreshing(false);
        return;
      }
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const data = await api.getBinInsights(bin.id, range);
        if (reqId !== requestIdRef.current) return;
        setInsights(data);
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load Bin insights."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [bin.id, range, insightsAllowed],
  );

  useEffect(() => {
    const binChanged = prevBinIdRef.current !== bin.id;
    prevBinIdRef.current = bin.id;
    if (binChanged) {
      setInsights(null);
      setError(null);
      setActivityMemberId(0);
      setInspectMember(null);
      setHoveredHour(null);
    }
    void load(!binChanged && insightsRef.current !== null);
    return () => {
      requestIdRef.current += 1;
    };
  }, [bin.id, range, insightsAllowed, load]);

  const hourlyBuckets = useMemo<HourlyInsightBucket[]>(() => {
    const byHour = new Map<number, HourlyInsightBucket>();
    for (const b of insights?.hourly_activity ?? []) {
      if (b.hour >= 0 && b.hour <= 23) {
        byHour.set(b.hour, b);
      }
    }
    return Array.from({ length: 24 }, (_, hour) => ({
      hour,
      sessions: byHour.get(hour)?.sessions ?? 0,
      watch_minutes: byHour.get(hour)?.watch_minutes ?? 0,
    }));
  }, [insights?.hourly_activity]);

  const hourlyStats = useMemo(() => {
    let maxWatch = 0;
    let maxSessions = 0;
    let totalSessions = 0;
    let totalWatch = 0;
    let peak: HourlyInsightBucket | null = null;

    for (const b of hourlyBuckets) {
      totalSessions += b.sessions;
      totalWatch += b.watch_minutes;
      if (b.watch_minutes > maxWatch) maxWatch = b.watch_minutes;
      if (b.sessions > maxSessions) maxSessions = b.sessions;
      if (
        (b.watch_minutes > 0 || b.sessions > 0) &&
        (!peak ||
          b.watch_minutes > peak.watch_minutes ||
          (b.watch_minutes === peak.watch_minutes && b.sessions > peak.sessions))
      ) {
        peak = b;
      }
    }

    return {
      maxWatch,
      maxSessions,
      hasData: totalSessions > 0 || totalWatch > 0,
      peak,
    };
  }, [hourlyBuckets]);

  const memberRows = useMemo(() => {
    return [...(insights?.members ?? [])].sort((a, b) => {
      if (b.watch_minutes !== a.watch_minutes) return b.watch_minutes - a.watch_minutes;
      return b.sessions - a.sessions;
    });
  }, [insights?.members]);

  const memberNoteById = useMemo(() => {
    const map = new Map<number, string>();
    for (const m of overview.members ?? []) {
      if (m.member_note) map.set(Number(m.id), m.member_note);
    }
    return map;
  }, [overview.members]);

  const memberById = useMemo(() => {
    const map = new Map<number, BinMemberView>();
    for (const m of overview.members ?? []) {
      map.set(Number(m.id), m);
    }
    return map;
  }, [overview.members]);

  const transcodeCoach = useMemo(
    () => insights?.transcode_coach ?? [],
    [insights?.transcode_coach],
  );

  const sharingAlerts = useMemo(
    () => insights?.sharing_alerts ?? [],
    [insights?.sharing_alerts],
  );

  const killedStreams = useMemo(
    () => insights?.killed_streams ?? [],
    [insights?.killed_streams],
  );

  const maxMemberMinutes = useMemo(
    () => memberRows.reduce((max, row) => Math.max(max, row.watch_minutes), 0),
    [memberRows],
  );

  const topTitles = useMemo(() => insights?.top_titles ?? [], [insights?.top_titles]);
  const maxTitleMinutes = useMemo(
    () => topTitles.reduce((max, t) => Math.max(max, t.watch_minutes || t.plays), 0),
    [topTitles],
  );

  const clients = useMemo(() => insights?.clients ?? [], [insights?.clients]);
  const totalClientSessions = useMemo(
    () => clients.reduce((sum, c) => sum + c.sessions, 0),
    [clients],
  );

  const currentRangeLabel =
    RANGE_OPTIONS.find((r) => r.value === range)?.label ?? "Last 7 Days";

  function jumpToMemberActivity(userId: number) {
    setActivityMemberId(userId);
    setSubTab("activity");
  }

  if (!insightsAllowed) {
    return (
      <div className="space-y-6">
        <PageHeader
          eyebrow={<Badge variant="secondary">{bin.name}</Badge>}
          title={`${terms.activity_feed} & ${terms.insights}`}
          subtitle={`Operational timeline of ${terms.group_singular} approvals, extra time, pauses, and ${terms.pass_plural.toLowerCase()}.`}
        />
        <HouseholdActivityCard binId={bin.id} onActionUndone={onRefresh} />
        <EmptyPanel
          icon={BarChart3}
          title={`Detailed viewing analytics are disabled for this ${terms.group_singular}`}
          description={`Your server administrator has disabled ${terms.insights} and Rewind for this ${terms.group_singular}. Operational ${terms.activity_feed} above remains available.`}
        />
      </div>
    );
  }

  const summary = insights?.summary;
  const directPct =
    summary && summary.total_sessions > 0
      ? Math.min(100, Math.max(0, Math.round(summary.direct_play_percent)))
      : 0;
  const inspectedBucket =
    hoveredHour !== null ? hourlyBuckets[hoveredHour] : hourlyStats.peak;

  const subTabs: SegmentedTabItem<InsightsSubTab>[] = [
    { value: "household", label: terms.activity_feed, icon: Activity },
  ];
  if (canMonitorRead) {
    subTabs.push(
      { value: "overview", label: "Viewing Overview", icon: BarChart3 },
      { value: "activity", label: "Full Activity", icon: ListFilter },
      {
        value: "killed",
        label: "Killed Streams",
        icon: Square,
        badge: killedStreams.length,
        badgeVariant: "warning",
      },
      { value: "health", label: "Health & Bandwidth", icon: Wifi },
      { value: "rewind", label: "Rewind & Records", icon: Sparkles },
    );
  }

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            {insights?.incomplete && (
              <Badge
                variant="warning"
                title={
                  insights.incomplete_reason ||
                  "Some playback history could not be loaded for this range."
                }
              >
                <AlertTriangle className="h-3 w-3" />
                Partial Data
              </Badge>
            )}
            {insights?.generated_at && (
              <span
                className="text-muted-foreground text-xs"
                title={formatDateTime(insights.generated_at)}
              >
                Updated {formatRelativeTime(insights.generated_at)}
              </span>
            )}
          </div>
        }
        title={`${terms.insights} & ${terms.activity_feed}`}
        subtitle="Review watch time, full member playback history, terminated streams, upload bandwidth, drop-off health, and Rewind & Records highlights."
        actions={
          <Button
            variant="outline"
            onClick={() => void load(true)}
            disabled={refreshing || loading}
          >
            <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        }
      />

      {/* Unified Sub-Tab Navigation & Time Range Toolbar */}
      <div className="flex flex-col gap-3">
        <SegmentedTabs
          items={subTabs}
          value={subTab}
          onValueChange={setSubTab}
          ariaLabel="Insights views"
        />

        {subTab !== "household" && (
          <div className="flex items-center justify-end">
            <div
              role="group"
              aria-label="Insights period"
              className="border-border bg-card/85 inline-flex max-w-full flex-wrap items-center gap-1 rounded-xl border p-1 shadow-2xs"
            >
              {RANGE_OPTIONS.map((opt) => {
                const active = range === opt.value;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    aria-pressed={active}
                    title={opt.label}
                    onClick={() => setRange(opt.value)}
                    className={cn(
                      "focus-visible:ring-ring inline-flex items-center rounded-lg px-3 py-1.5 text-xs font-medium transition-all outline-none focus-visible:ring-2",
                      active
                        ? "bg-primary text-primary-foreground font-semibold shadow-xs"
                        : "text-foreground/75 hover:bg-accent hover:text-foreground",
                    )}
                  >
                    {opt.shortLabel}
                  </button>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {/* DEFAULT SUB-TAB: OPERATIONAL HOUSEHOLD ACTIVITY FEED (HH-17) */}
      {subTab === "household" && (
        <HouseholdActivityCard binId={bin.id} onActionUndone={onRefresh} />
      )}

      {subTab !== "household" && error && (
        <ErrorBanner message={error} onRetry={() => void load(false)} />
      )}

      {subTab !== "household" && subTab !== "activity" && insights?.incomplete && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-2.5 text-xs"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 leading-relaxed">
            <span className="font-semibold">Incomplete history for this period:</span>{" "}
            {insights.incomplete_reason ||
              "Some playback history was unavailable or truncated; totals and rankings may be partial."}
          </div>
        </div>
      )}

      {/* SUB-TAB 2: FULL ACTIVITY */}
      {subTab === "activity" && (
        <BinInsightsActivityPanel
          binId={bin.id}
          range={range}
          members={overview.members ?? []}
          selectedUserId={activityMemberId}
          onSelectUserId={setActivityMemberId}
        />
      )}

      {/* SUB-TAB 1, 3, 4, 5 require insights payload */}
      {subTab !== "household" && subTab !== "activity" && (
        <>
          {loading && !insights ? (
            <LoadingView label="Loading Bin insights..." />
          ) : !summary ? null : (
            <>
              {/* SUB-TAB 1: OVERVIEW */}
              {subTab === "overview" && (
                <>
                  {/* 4 KPI Cards */}
                  <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                    <KpiCard
                      label="Total Watch Time"
                      value={formatMinutes(summary.total_watch_minutes)}
                      icon={Clock}
                      subtext={
                        summary.active_viewers > 0
                          ? `${summary.active_viewers} active viewer${summary.active_viewers === 1 ? "" : "s"}`
                          : "No viewing activity in this period"
                      }
                    />

                    <KpiCard
                      label="Playback Sessions"
                      value={summary.total_sessions}
                      icon={Play}
                      subtext={
                        summary.total_sessions > 0
                          ? `${summary.completed_sessions} completed (${pct(summary.completed_sessions, summary.total_sessions)}%)`
                          : "0 completed sessions"
                      }
                    />

                    <KpiCard
                      label="Direct Play Ratio"
                      value={summary.total_sessions > 0 ? `${directPct}%` : "—"}
                      icon={Zap}
                      progress={summary.total_sessions > 0 ? directPct : 0}
                      indicatorClassName={
                        summary.total_sessions === 0
                          ? undefined
                          : directPct >= 75
                            ? "bg-success"
                            : directPct >= 45
                              ? "bg-warning"
                              : "bg-destructive"
                      }
                      subtext={
                        summary.total_sessions > 0
                          ? `${summary.direct_play_sessions} direct${summary.remux_sessions > 0 ? ` · ${summary.remux_sessions} remux` : ""} · ${summary.transcode_sessions} transcode`
                          : "No playback sessions yet"
                      }
                    />

                    <KpiCard
                      label="Peak Concurrency"
                      value={`${summary.peak_concurrent_streams} stream${summary.peak_concurrent_streams === 1 ? "" : "s"}`}
                      icon={Activity}
                      subtext={`${summary.active_viewers} active viewer${summary.active_viewers === 1 ? "" : "s"}`}
                    />
                  </div>

                  {/* Hourly Activity 24-bar Chart */}
                  <Card>
                    <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                      <div>
                        <CardTitle className="flex items-center gap-2">
                          <BarChart3 className="text-muted-foreground h-4 w-4" />
                          Hourly Activity (00h–23h)
                        </CardTitle>
                        <CardDescription>
                          Spot peak viewing hours across the day to tune schedules or Peak-Hour
                          Direct Play rules.
                        </CardDescription>
                      </div>
                      {inspectedBucket && hourlyStats.hasData && (
                        <div className="border-border bg-secondary/50 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-1.5 text-xs tabular-nums">
                          <span className="text-muted-foreground font-medium">
                            {hoveredHour !== null ? "Hour" : "Peak"}:
                          </span>
                          <span className="font-semibold">
                            {formatHourRange(inspectedBucket.hour)}
                          </span>
                          <span className="text-muted-foreground">·</span>
                          <span>
                            {inspectedBucket.sessions} session
                            {inspectedBucket.sessions === 1 ? "" : "s"}
                          </span>
                          <span className="text-muted-foreground">·</span>
                          <span>{formatMinutes(inspectedBucket.watch_minutes)}</span>
                        </div>
                      )}
                    </CardHeader>
                    <CardContent>
                      {!hourlyStats.hasData ? (
                        <EmptyPanel
                          icon={BarChart3}
                          title="No hourly activity in this period"
                          description="Once Bin members stream content, hourly playback distribution will appear here."
                        />
                      ) : (
                        <div className="space-y-2">
                          <div
                            className="border-border/60 bg-surface/50 relative flex h-48 items-end gap-1 rounded-xl border px-3 pt-10 pb-3 sm:gap-1.5 sm:px-4"
                            onMouseLeave={() => setHoveredHour(null)}
                          >
                            {hourlyBuckets.map((bucket) => {
                              const ratio =
                                hourlyStats.maxWatch > 0
                                  ? bucket.watch_minutes / hourlyStats.maxWatch
                                  : hourlyStats.maxSessions > 0
                                    ? bucket.sessions / hourlyStats.maxSessions
                                    : 0;
                              const active = bucket.sessions > 0 || bucket.watch_minutes > 0;
                              const heightPct = active ? Math.max(8, Math.round(ratio * 100)) : 3;
                              const isPeak = hourlyStats.peak?.hour === bucket.hour && active;
                              const isHovered = hoveredHour === bucket.hour;

                              return (
                                <div
                                  key={bucket.hour}
                                  tabIndex={0}
                                  role="img"
                                  aria-label={`${formatHourRange(bucket.hour)}: ${bucket.sessions} sessions, ${formatMinutes(bucket.watch_minutes)}`}
                                  onMouseEnter={() => setHoveredHour(bucket.hour)}
                                  onFocus={() => setHoveredHour(bucket.hour)}
                                  onBlur={() => setHoveredHour(null)}
                                  className="group relative flex h-full flex-1 cursor-pointer flex-col items-center justify-end outline-none"
                                >
                                  {isHovered && (
                                    <div className="border-border bg-popover text-popover-foreground pointer-events-none absolute -top-9 left-1/2 z-20 -translate-x-1/2 rounded-md border px-2 py-1 text-[0.6875rem] whitespace-nowrap shadow-md tabular-nums">
                                      <span className="font-semibold">
                                        {formatHourTick(bucket.hour)}
                                      </span>
                                      {" · "}
                                      {bucket.sessions}s · {formatMinutes(bucket.watch_minutes)}
                                    </div>
                                  )}

                                  <div
                                    style={{ height: `${heightPct}%` }}
                                    className={cn(
                                      "w-full rounded-t-sm transition-all duration-150",
                                      !active
                                        ? "bg-border/60"
                                        : isHovered
                                          ? "bg-primary shadow-sm"
                                          : isPeak
                                            ? "bg-chart-1"
                                            : "bg-chart-1/65 group-hover:bg-primary",
                                    )}
                                  />
                                </div>
                              );
                            })}
                          </div>

                          <div className="flex gap-1 px-3 sm:gap-1.5 sm:px-4">
                            {hourlyBuckets.map((bucket) => {
                              const showLabel = bucket.hour % 3 === 0 || bucket.hour === 23;
                              return (
                                <div
                                  key={bucket.hour}
                                  className={cn(
                                    "flex-1 text-center text-[0.625rem] tabular-nums",
                                    hoveredHour === bucket.hour
                                      ? "text-foreground font-semibold"
                                      : "text-muted-foreground",
                                  )}
                                >
                                  {showLabel ? formatHourTick(bucket.hour) : ""}
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      )}
                    </CardContent>
                  </Card>

                  {/* Member Watch Breakdown Table — with "View Activity" button per row! */}
                  <Card>
                    <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                      <div>
                        <CardTitle className="flex items-center gap-2">
                          <Users className="text-muted-foreground h-4 w-4" />
                          Member Watch Breakdown
                        </CardTitle>
                        <CardDescription>
                          Per-member watch time, session count, Direct Play vs transcode mix, and
                          quick jump to their full activity log.
                        </CardDescription>
                      </div>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          setActivityMemberId(0);
                          setSubTab("activity");
                        }}
                      >
                        <History className="h-3.5 w-3.5" />
                        Open Full Activity
                      </Button>
                    </CardHeader>
                    <CardContent>
                      {memberRows.length === 0 ? (
                        <EmptyPanel
                          icon={Users}
                          title="No member viewing history in this period"
                          description="Watch-time breakdown for each Bin member will populate automatically as playback is recorded."
                        />
                      ) : (
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>Member</TableHead>
                              <TableHead>{terms.subgroup_singular}</TableHead>
                              <TableHead className="min-w-[160px]">Watch Time</TableHead>
                              <TableHead>Sessions</TableHead>
                              <TableHead>Direct vs Transcode</TableHead>
                              <TableHead>Last Watched</TableHead>
                              <TableHead className="text-end">Activity</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {memberRows.map((row) => {
                              const sharePct =
                                maxMemberMinutes > 0
                                  ? Math.max(
                                      row.watch_minutes > 0 ? 4 : 0,
                                      Math.round((row.watch_minutes / maxMemberMinutes) * 100),
                                    )
                                  : 0;
                              const txPct = Math.round(row.transcode_percent);
                              return (
                                <TableRow key={row.user_id}>
                                  <TableCell>
                                    <div className="font-semibold">{row.username}</div>
                                    {memberNoteById.get(row.user_id) && (
                                      <div className="text-muted-foreground max-w-[200px] truncate text-[0.7rem] italic">
                                        {memberNoteById.get(row.user_id)}
                                      </div>
                                    )}
                                  </TableCell>
                                  <TableCell>
                                    <Badge variant="outline">
                                      {row.sub_group_name || bin.name}
                                    </Badge>
                                  </TableCell>
                                  <TableCell>
                                    <div className="space-y-1.5">
                                      <div className="text-xs font-semibold tabular-nums">
                                        {formatMinutes(row.watch_minutes)}
                                      </div>
                                      <div className="bg-secondary h-1.5 w-full overflow-hidden rounded-full">
                                        <div
                                          className="bg-chart-1 h-full rounded-full transition-all"
                                          style={{ width: `${sharePct}%` }}
                                        />
                                      </div>
                                    </div>
                                  </TableCell>
                                  <TableCell className="whitespace-nowrap tabular-nums">
                                    <div className="text-xs font-medium">{row.sessions}</div>
                                    <div className="text-muted-foreground text-[0.7rem]">
                                      {row.completed_sessions} completed
                                    </div>
                                  </TableCell>
                                  <TableCell className="whitespace-nowrap">
                                    {row.sessions === 0 ? (
                                      <span className="text-muted-foreground text-xs">—</span>
                                    ) : row.transcode_sessions === 0 ? (
                                      <Badge variant="success">100% Direct</Badge>
                                    ) : (
                                      <div className="flex flex-wrap items-center gap-1.5">
                                        <Badge variant={txPct >= 50 ? "warning" : "info"}>
                                          {txPct}% Transcode
                                        </Badge>
                                        <span className="text-muted-foreground text-[0.7rem] tabular-nums">
                                          {row.direct_sessions}d / {row.transcode_sessions}t
                                        </span>
                                      </div>
                                    )}
                                  </TableCell>
                                  <TableCell className="max-w-[200px]">
                                    {row.last_title ? (
                                      <>
                                        <div
                                          className="truncate text-xs font-medium"
                                          title={row.last_title}
                                        >
                                          {row.last_title}
                                        </div>
                                        {row.last_watched_at && (
                                          <div
                                            className="text-muted-foreground text-[0.7rem] tabular-nums"
                                            title={formatDateTime(row.last_watched_at)}
                                          >
                                            {formatRelativeTime(row.last_watched_at)}
                                          </div>
                                        )}
                                      </>
                                    ) : (
                                      <span className="text-muted-foreground text-xs">—</span>
                                    )}
                                  </TableCell>
                                  <TableCell className="text-end whitespace-nowrap">
                                    <Button
                                      size="sm"
                                      variant="outline"
                                      onClick={() => jumpToMemberActivity(row.user_id)}
                                    >
                                      <History className="h-3.5 w-3.5" />
                                      View Activity
                                    </Button>
                                  </TableCell>
                                </TableRow>
                              );
                            })}
                          </TableBody>
                        </Table>
                      )}
                    </CardContent>
                  </Card>

                  {/* Top Watched Titles + Clients & Devices */}
                  <div className="grid gap-6 lg:grid-cols-2">
                    <Card>
                      <CardHeader>
                        <CardTitle className="flex items-center gap-2">
                          <Film className="text-muted-foreground h-4 w-4" />
                          Top Watched Titles
                        </CardTitle>
                        <CardDescription>
                          Most played movies, episodes, and titles across your Bin.
                        </CardDescription>
                      </CardHeader>
                      <CardContent>
                        {topTitles.length === 0 ? (
                          <EmptyPanel
                            icon={Film}
                            title="No titles played yet"
                            description="Top watched titles for this time range will appear here."
                          />
                        ) : (
                          <div className="space-y-3">
                            {topTitles.map((item, idx) => {
                              const metric = item.watch_minutes || item.plays;
                              const barPct =
                                maxTitleMinutes > 0
                                  ? Math.max(6, Math.round((metric / maxTitleMinutes) * 100))
                                  : 0;
                              return (
                                <div
                                  key={item.media_item_id || `${item.title}-${idx}`}
                                  className="border-border/70 bg-surface/60 space-y-2 rounded-xl border px-3.5 py-3"
                                >
                                  <div className="flex items-start justify-between gap-3">
                                    <div className="flex min-w-0 items-start gap-2.5">
                                      <span className="bg-secondary text-muted-foreground mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-[0.6875rem] font-semibold tabular-nums">
                                        {idx + 1}
                                      </span>
                                      <div className="min-w-0">
                                        <div
                                          className="truncate text-sm font-semibold"
                                          title={item.title}
                                        >
                                          {item.title || "Untitled"}
                                        </div>
                                        <div className="text-muted-foreground mt-0.5 flex flex-wrap items-center gap-1.5 text-xs tabular-nums">
                                          <Badge
                                            variant="outline"
                                            className="px-1.5 py-0 text-[0.65rem]"
                                          >
                                            {formatMediaType(item.media_type)}
                                          </Badge>
                                          <span>
                                            {item.plays} play{item.plays === 1 ? "" : "s"}
                                          </span>
                                          <span>·</span>
                                          <span>
                                            {item.unique_viewers} viewer
                                            {item.unique_viewers === 1 ? "" : "s"}
                                          </span>
                                        </div>
                                      </div>
                                    </div>
                                    <span className="shrink-0 text-xs font-semibold tabular-nums">
                                      {formatMinutes(item.watch_minutes)}
                                    </span>
                                  </div>
                                  <Progress value={barPct} indicatorClassName="bg-chart-2" />
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </CardContent>
                    </Card>

                    <Card>
                      <CardHeader>
                        <CardTitle className="flex items-center gap-2">
                          <MonitorSmartphone className="text-muted-foreground h-4 w-4" />
                          Clients &amp; Devices
                        </CardTitle>
                        <CardDescription>
                          Player apps used by Bin members and how often each triggers transcoding.
                        </CardDescription>
                      </CardHeader>
                      <CardContent>
                        {clients.length === 0 ? (
                          <EmptyPanel
                            icon={MonitorSmartphone}
                            title="No client telemetry yet"
                            description="Client and device breakdown will appear once playback sessions are recorded."
                          />
                        ) : (
                          <div className="space-y-3">
                            {clients.map((client) => {
                              const sharePct = pct(client.sessions, totalClientSessions);
                              const txPct = pct(client.transcode_sessions, client.sessions);
                              return (
                                <div
                                  key={client.client_name || "unknown"}
                                  className="border-border/70 bg-surface/60 space-y-2 rounded-xl border px-3.5 py-3"
                                >
                                  <div className="flex flex-wrap items-center justify-between gap-2">
                                    <div className="min-w-0">
                                      <div className="truncate text-sm font-semibold">
                                        {client.client_name || "Unknown Client"}
                                      </div>
                                      <div className="text-muted-foreground text-xs tabular-nums">
                                        {client.sessions} session{client.sessions === 1 ? "" : "s"}{" "}
                                        ({sharePct}%)
                                      </div>
                                    </div>
                                    {client.transcode_sessions === 0 ? (
                                      <Badge variant="success">Direct Play</Badge>
                                    ) : (
                                      <Badge
                                        variant={txPct >= 50 ? "warning" : "info"}
                                        className="tabular-nums"
                                      >
                                        {client.transcode_sessions} transcode ({txPct}%)
                                      </Badge>
                                    )}
                                  </div>
                                  <Progress
                                    value={sharePct}
                                    indicatorClassName={
                                      client.transcode_sessions > 0 && txPct >= 50
                                        ? "bg-warning"
                                        : "bg-chart-5"
                                    }
                                  />
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </CardContent>
                    </Card>
                  </div>

                  {/* Transcode Coach & Password-Sharing / Device-Sprawl Alerts */}
                  <div className="grid gap-6 xl:grid-cols-2">
                    <Card>
                      <CardHeader>
                        <CardTitle className="flex items-center gap-2">
                          <Lightbulb className="text-warning-label h-4 w-4" />
                          Transcode Coach
                          {transcodeCoach.length > 0 && (
                            <Badge variant="warning" className="tabular-nums">
                              {transcodeCoach.length} tip{transcodeCoach.length === 1 ? "" : "s"}
                            </Badge>
                          )}
                        </CardTitle>
                        <CardDescription>
                          Actionable Direct Play recommendations for members or clients frequently
                          consuming Bin transcode slots.
                        </CardDescription>
                      </CardHeader>
                      <CardContent>
                        {transcodeCoach.length === 0 ? (
                          <div className="border-success/25 bg-success/8 flex flex-col items-center justify-center gap-2.5 rounded-xl border px-6 py-10 text-center">
                            <div className="bg-success/15 text-success-label flex h-10 w-10 items-center justify-center rounded-xl">
                              <CheckCircle2 className="h-5 w-5" />
                            </div>
                            <div className="max-w-sm space-y-1">
                              <p className="text-sm font-semibold">
                                All streams looking clean — no repeat transcoders in this period
                              </p>
                              <p className="text-muted-foreground text-xs">
                                Members are playing directly without heavy repeated transcoding.
                              </p>
                            </div>
                          </div>
                        ) : (
                          <div className="space-y-3">
                            {transcodeCoach.map((tip, idx) => {
                              const txPct = Math.round(tip.transcode_percent);
                              return (
                                <div
                                  key={`${tip.user_id}-${tip.client_name}-${idx}`}
                                  className="border-border bg-surface/60 space-y-2.5 rounded-xl border p-4"
                                >
                                  <div className="flex flex-wrap items-center justify-between gap-2">
                                    <div className="flex flex-wrap items-center gap-1.5">
                                      <span className="text-sm font-semibold">{tip.username}</span>
                                      {tip.sub_group_name && (
                                        <Badge variant="outline" className="text-[0.68rem]">
                                          {tip.sub_group_name}
                                        </Badge>
                                      )}
                                      {tip.client_name && (
                                        <Badge variant="secondary" className="text-[0.68rem]">
                                          {tip.client_name}
                                        </Badge>
                                      )}
                                    </div>
                                    <Badge
                                      variant={txPct >= 75 ? "dangerSoft" : "warning"}
                                      className="tabular-nums"
                                    >
                                      {txPct}% transcode ({tip.transcode_sessions}/
                                      {tip.total_sessions})
                                    </Badge>
                                  </div>

                                  <div className="flex flex-wrap items-center gap-2 text-xs">
                                    <Badge variant="info">
                                      {tip.reason_label || tip.primary_reason}
                                    </Badge>
                                    {tip.sample_title && (
                                      <span className="text-muted-foreground truncate">
                                        e.g.{" "}
                                        <span className="text-foreground/90">
                                          {tip.sample_title}
                                        </span>
                                      </span>
                                    )}
                                  </div>

                                  <div className="border-border/70 bg-background/60 flex items-start gap-2 rounded-lg border px-3 py-2 text-xs leading-relaxed">
                                    <Zap className="text-primary mt-0.5 h-3.5 w-3.5 shrink-0" />
                                    <span>{tip.recommendation}</span>
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </CardContent>
                    </Card>

                    <Card>
                      <CardHeader>
                        <CardTitle className="flex items-center gap-2">
                          <ShieldAlert className="text-destructive-label h-4 w-4" />
                          Password-Sharing &amp; Device-Sprawl Alerts
                          {sharingAlerts.length > 0 && (
                            <Badge variant="dangerSoft" className="tabular-nums">
                              {sharingAlerts.length} alert{sharingAlerts.length === 1 ? "" : "s"}
                            </Badge>
                          )}
                        </CardTitle>
                        <CardDescription>
                          Flags simultaneous multi-IP playback or unusual IP/device sprawl across
                          Bin accounts so you can inspect devices in one click.
                        </CardDescription>
                      </CardHeader>
                      <CardContent>
                        {sharingAlerts.length === 0 ? (
                          <div className="border-success/25 bg-success/8 flex flex-col items-center justify-center gap-2.5 rounded-xl border px-6 py-10 text-center">
                            <div className="bg-success/15 text-success-label flex h-10 w-10 items-center justify-center rounded-xl">
                              <ShieldCheck className="h-5 w-5" />
                            </div>
                            <div className="max-w-sm space-y-1">
                              <p className="text-sm font-semibold">
                                No sharing or device-sprawl alerts detected
                              </p>
                              <p className="text-muted-foreground text-xs">
                                All Bin member sessions look consistent across IPs and devices in
                                this window.
                              </p>
                            </div>
                          </div>
                        ) : (
                          <div className="space-y-3">
                            {sharingAlerts.map((alert, idx) => {
                              const targetMember = memberById.get(alert.user_id) ?? null;
                              const sampleIps = alert.sample_ips ?? [];
                              const sampleDevices = alert.sample_devices ?? [];
                              return (
                                <div
                                  key={`${alert.user_id}-${alert.kind}-${idx}`}
                                  className={cn(
                                    "space-y-2.5 rounded-xl border p-4",
                                    alert.severity === "high"
                                      ? "border-destructive/35 bg-destructive/5"
                                      : "border-warning/35 bg-warning/5",
                                  )}
                                >
                                  <div className="flex flex-wrap items-start justify-between gap-2">
                                    <div className="space-y-1">
                                      <div className="flex flex-wrap items-center gap-1.5">
                                        <Badge
                                          variant={
                                            alert.severity === "high" ? "dangerSoft" : "warning"
                                          }
                                          className="capitalize"
                                        >
                                          <AlertTriangle className="h-3 w-3" />
                                          {alert.severity}
                                        </Badge>
                                        <Badge variant="outline">
                                          {formatSharingAlertKind(alert.kind)}
                                        </Badge>
                                        <span className="text-sm font-semibold">
                                          {alert.username}
                                        </span>
                                        {alert.sub_group_name && (
                                          <Badge variant="secondary" className="text-[0.68rem]">
                                            {alert.sub_group_name}
                                          </Badge>
                                        )}
                                      </div>
                                      <div className="text-xs font-medium">{alert.title}</div>
                                    </div>

                                    {targetMember && (
                                      <Button
                                        size="sm"
                                        variant="outline"
                                        className="shrink-0"
                                        onClick={() => setInspectMember(targetMember)}
                                      >
                                        <MonitorSmartphone className="h-3.5 w-3.5" />
                                        Inspect Devices
                                      </Button>
                                    )}
                                  </div>

                                  <p className="text-muted-foreground text-xs leading-relaxed">
                                    {alert.detail}
                                  </p>

                                  <div className="flex flex-wrap items-center gap-1.5 text-[0.7rem]">
                                    <Badge variant="outline" className="tabular-nums">
                                      <Globe className="h-3 w-3" />
                                      {alert.distinct_ips} IP{alert.distinct_ips === 1 ? "" : "s"}
                                    </Badge>
                                    <Badge variant="outline" className="tabular-nums">
                                      <MonitorSmartphone className="h-3 w-3" />
                                      {alert.distinct_devices} device
                                      {alert.distinct_devices === 1 ? "" : "s"}
                                    </Badge>
                                    {alert.detected_at && (
                                      <span
                                        className="text-muted-foreground ms-auto tabular-nums"
                                        title={formatDateTime(alert.detected_at)}
                                      >
                                        {formatRelativeTime(alert.detected_at)}
                                      </span>
                                    )}
                                  </div>

                                  {(sampleIps.length > 0 || sampleDevices.length > 0) && (
                                    <div className="border-border/60 bg-background/50 flex flex-wrap gap-1.5 rounded-lg border px-2.5 py-2">
                                      {sampleIps.map((ip) => (
                                        <code
                                          key={ip}
                                          className="bg-secondary text-foreground rounded px-1.5 py-0.5 font-mono text-[0.68rem]"
                                        >
                                          {ip}
                                        </code>
                                      ))}
                                      {sampleDevices.map((dev) => (
                                        <Badge
                                          key={dev}
                                          variant="secondary"
                                          className="px-1.5 py-0 text-[0.68rem]"
                                        >
                                          {dev}
                                        </Badge>
                                      ))}
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </CardContent>
                    </Card>
                  </div>
                </>
              )}

              {/* SUB-TAB 3: KILLED / TERMINATED STREAMS LOG */}
              {subTab === "killed" && (
                <Card>
                  <CardHeader>
                    <CardTitle className="flex items-center gap-2">
                      <Square className="text-destructive-label h-4 w-4" />
                      Killed &amp; Terminated Streams Log
                      {killedStreams.length > 0 && (
                        <Badge variant="dangerSoft" className="tabular-nums">
                          {killedStreams.length}
                        </Badge>
                      )}
                    </CardTitle>
                    <CardDescription>
                      Complete audit trail of manually stopped streams, schedule curfews, manual
                      pauses, watch-limit stops, sign-out-all actions, and Silo Core VIP
                      preemptions.
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {killedStreams.length === 0 ? (
                      <div className="border-success/25 bg-success/8 flex flex-col items-center justify-center gap-2.5 rounded-xl border px-6 py-10 text-center">
                        <div className="bg-success/15 text-success-label flex h-10 w-10 items-center justify-center rounded-xl">
                          <CheckCircle2 className="h-5 w-5" />
                        </div>
                        <div className="max-w-md space-y-1">
                          <p className="text-sm font-semibold">
                            No terminated streams in this period
                          </p>
                          <p className="text-muted-foreground text-xs">
                            Whenever a stream is manually stopped, frozen, curfewed, or preempted in{" "}
                            <strong>{bin.name}</strong>, full details will appear here.
                          </p>
                        </div>
                      </div>
                    ) : (
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead>When</TableHead>
                            <TableHead>Member</TableHead>
                            <TableHead>Title</TableHead>
                            <TableHead>Source</TableHead>
                            <TableHead>Reason</TableHead>
                            <TableHead>Triggered By</TableHead>
                            <TableHead>Client / Watched</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {killedStreams.map((entry, idx) => {
                            const src = killedSourceBadge(entry);
                            return (
                              <TableRow key={entry.id || `${entry.timestamp}-${idx}`}>
                                <TableCell className="whitespace-nowrap">
                                  <div
                                    className="text-xs font-medium tabular-nums"
                                    title={formatDateTime(entry.timestamp)}
                                  >
                                    {formatRelativeTime(entry.timestamp)}
                                  </div>
                                  <div className="text-muted-foreground text-[0.68rem] tabular-nums">
                                    {formatDateTime(entry.timestamp)}
                                  </div>
                                </TableCell>
                                <TableCell>
                                  <div className="font-semibold">
                                    {entry.username || "Unknown"}
                                  </div>
                                  {entry.profile_name && (
                                    <div className="text-muted-foreground text-xs">
                                      {entry.profile_name}
                                    </div>
                                  )}
                                </TableCell>
                                <TableCell className="max-w-[220px]">
                                  <div
                                    className="truncate font-medium"
                                    title={entry.title}
                                  >
                                    {entry.title || "Active Stream"}
                                  </div>
                                </TableCell>
                                <TableCell className="whitespace-nowrap">
                                  <Badge variant={src.variant}>{src.label}</Badge>
                                </TableCell>
                                <TableCell className="max-w-xs text-xs leading-snug">
                                  {entry.reason || "—"}
                                </TableCell>
                                <TableCell className="text-xs font-medium whitespace-nowrap">
                                  {entry.actor_username || "system"}
                                </TableCell>
                                <TableCell className="text-xs whitespace-nowrap">
                                  <div>{entry.client_name || "—"}</div>
                                  {entry.watched_minutes != null && entry.watched_minutes > 0 && (
                                    <div className="text-muted-foreground text-[0.68rem] tabular-nums">
                                      {formatMinutes(entry.watched_minutes)} watched
                                    </div>
                                  )}
                                </TableCell>
                              </TableRow>
                            );
                          })}
                        </TableBody>
                      </Table>
                    )}
                  </CardContent>
                </Card>
              )}

              {/* SUB-TAB 4: HEALTH & BANDWIDTH (#1 + #2) */}
              {subTab === "health" && (
                <BinInsightsHealthPanel
                  bandwidth={insights?.bandwidth}
                  dropOff={insights?.drop_off_analytics}
                  binName={bin.name}
                />
              )}

              {/* SUB-TAB 5: BIN REWIND & RECORDS (#4) */}
              {subTab === "rewind" && (
                <BinInsightsRewindPanel
                  rewind={insights?.rewind}
                  records={insights?.records}
                  binName={bin.name}
                  rangeLabel={currentRangeLabel}
                />
              )}
            </>
          )}
        </>
      )}

      <MemberSessionsDialog
        open={inspectMember !== null}
        onOpenChange={(open) => !open && setInspectMember(null)}
        binId={bin.id}
        member={inspectMember}
        readOnly={readOnly}
        canSignOutAll={
          inspectMember !== null &&
          Number(inspectMember.id) !== viewerUserId &&
          (isAdmin || !inspectMember.is_manager)
        }
        onChanged={async () => {
          await Promise.all([load(true), onRefresh?.()]);
        }}
      />
    </div>
  );
}
