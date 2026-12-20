import {
  Activity,
  Award,
  Calendar,
  CheckCircle2,
  Clapperboard,
  Clock,
  Crown,
  Film,
  Flame,
  Globe,
  MonitorSmartphone,
  Moon,
  Play,
  Repeat,
  Sparkles,
  Trophy,
  Tv,
  Users,
  Zap,
} from "lucide-react";

import { EmptyPanel } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatHours, formatMinutes } from "@/lib/format";
import { cn } from "@/lib/utils";
import type {
  BinInsightRecords,
  BinRewindSummary,
  BinRewindSuperlative,
  PopularMediaRecord,
} from "@/types";

interface BinInsightsRewindPanelProps {
  rewind?: BinRewindSummary;
  records?: BinInsightRecords;
  binName: string;
  rangeLabel: string;
}

function superlativeStyle(sup: BinRewindSuperlative) {
  const key = (sup.badge || "").toLowerCase();
  if (key.includes("binger") || key.includes("watch") || key.includes("hours")) {
    return {
      icon: Crown,
      border: "border-chart-3/40 bg-chart-3/8",
      iconWrap: "bg-chart-3/20 text-warning-label border-chart-3/30",
      badge: "warning" as const,
    };
  }
  if (key.includes("direct")) {
    return {
      icon: Zap,
      border: "border-success/35 bg-success/8",
      iconWrap: "bg-success/15 text-success-label border-success/30",
      badge: "success" as const,
    };
  }
  if (key.includes("night") || key.includes("owl") || key.includes("late")) {
    return {
      icon: Moon,
      border: "border-chart-1/40 bg-chart-1/10",
      iconWrap: "bg-chart-1/20 text-info-label border-chart-1/35",
      badge: "info" as const,
    };
  }
  if (key.includes("rewatch") || key.includes("royalty") || key.includes("repeat")) {
    return {
      icon: Repeat,
      border: "border-chart-4/40 bg-chart-4/10",
      iconWrap: "bg-chart-4/20 text-pink-300 border-chart-4/35",
      badge: "secondary" as const,
    };
  }
  if (key.includes("remote") || key.includes("road") || key.includes("warrior")) {
    return {
      icon: Globe,
      border: "border-chart-5/40 bg-chart-5/10",
      iconWrap: "bg-chart-5/20 text-info-label border-chart-5/35",
      badge: "info" as const,
    };
  }
  return {
    icon: Trophy,
    border: "border-primary/25 bg-surface/70",
    iconWrap: "bg-primary/12 text-primary border-primary/25",
    badge: "default" as const,
  };
}

function formatDailyRate(val: number | undefined): string {
  if (val == null || !Number.isFinite(val) || val <= 0) return "0";
  if (val >= 10) return String(Math.round(val));
  return val.toFixed(1).replace(/\.0$/, "");
}

function formatBingeDate(iso: string | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}

interface PopularMediaChartCardProps {
  title: string;
  description: string;
  icon: typeof Tv;
  iconClassName: string;
  barClassName: string;
  items: PopularMediaRecord[];
  emptyTitle: string;
  emptyDescription: string;
  showSeriesSubtitle?: boolean;
}

function PopularMediaChartCard({
  title,
  description,
  icon: Icon,
  iconClassName,
  barClassName,
  items,
  emptyTitle,
  emptyDescription,
  showSeriesSubtitle = false,
}: PopularMediaChartCardProps) {
  const maxMetric = items.reduce((max, item) => Math.max(max, item.watch_minutes || item.plays), 0);

  return (
    <Card className="flex flex-col">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <Icon className={cn("h-4 w-4 shrink-0", iconClassName)} />
          <span>{title}</span>
          {items.length > 0 && (
            <Badge variant="outline" className="ms-auto tabular-nums">
              {items.length}
            </Badge>
          )}
        </CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="flex-1">
        {items.length === 0 ? (
          <EmptyPanel icon={Icon} title={emptyTitle} description={emptyDescription} />
        ) : (
          <div className="space-y-2.5">
            {items.map((item, idx) => {
              const metric = item.watch_minutes || item.plays;
              const barPct =
                maxMetric > 0 ? Math.max(8, Math.round((metric / maxMetric) * 100)) : 0;
              return (
                <div
                  key={item.media_item_id || `${item.title}-${item.series_title ?? ""}-${idx}`}
                  className="border-border/70 bg-surface/60 space-y-2 rounded-xl border px-3 py-2.5"
                >
                  <div className="flex items-start justify-between gap-2.5">
                    <div className="flex min-w-0 items-start gap-2">
                      <span
                        className={cn(
                          "mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-[0.6875rem] font-bold tabular-nums",
                          idx === 0
                            ? "bg-warning/20 text-warning-label border border-warning/35"
                            : "bg-secondary text-muted-foreground",
                        )}
                      >
                        {idx + 1}
                      </span>
                      <div className="min-w-0">
                        <div className="truncate text-xs font-semibold" title={item.title}>
                          {item.title || "Untitled"}
                        </div>
                        {showSeriesSubtitle && item.series_title && (
                          <div
                            className="text-muted-foreground truncate text-[0.6875rem] font-medium"
                            title={item.series_title}
                          >
                            {item.series_title}
                          </div>
                        )}
                        <div className="text-muted-foreground mt-0.5 flex flex-wrap items-center gap-1.5 text-[0.6875rem] tabular-nums">
                          <span>
                            {item.plays} play{item.plays === 1 ? "" : "s"}
                          </span>
                          <span>·</span>
                          <span>
                            {item.unique_viewers} viewer{item.unique_viewers === 1 ? "" : "s"}
                          </span>
                        </div>
                      </div>
                    </div>
                    <span className="shrink-0 text-xs font-semibold tabular-nums">
                      {formatMinutes(item.watch_minutes)}
                    </span>
                  </div>
                  <Progress value={barPct} indicatorClassName={barClassName} />
                </div>
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

export function BinInsightsRewindPanel({
  rewind,
  records,
  binName,
  rangeLabel,
}: BinInsightsRewindPanelProps) {
  const longestBinges = records?.longest_binges ?? [];
  const popularSeries = records?.most_popular_series ?? [];
  const popularMovies = records?.most_popular_movies ?? [];
  const popularEpisodes = records?.most_popular_episodes ?? [];

  const hasRecords = Boolean(
    records &&
      (longestBinges.length > 0 ||
        popularSeries.length > 0 ||
        popularMovies.length > 0 ||
        popularEpisodes.length > 0 ||
        records.most_streams_member ||
        records.most_watch_time_member ||
        records.longest_single_day ||
        (records.peak_concurrency && records.peak_concurrency.concurrent_streams > 0) ||
        records.most_popular_platform),
  );

  if ((!rewind || rewind.total_plays === 0) && !hasRecords) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Sparkles className="text-primary h-4 w-4" />
            Bin Rewind &amp; Records
          </CardTitle>
          <CardDescription>
            Highlights, viewing milestones, member superlatives, and Bin records across{" "}
            <strong>{binName}</strong>.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <EmptyPanel
            icon={Sparkles}
            title="Not enough playback history for Rewind & Records yet"
            description="Try selecting Last 30 Days or Last 90 Days once Bin members have watched a few titles."
          />
        </CardContent>
      </Card>
    );
  }

  const superlatives = rewind?.superlatives ?? [];
  const directPct = Math.min(100, Math.max(0, Math.round(rewind?.direct_play_percent || 0)));
  const topBinge = longestBinges[0] ?? null;
  const mostStreams = records?.most_streams_member ?? null;
  const mostWatchTime = records?.most_watch_time_member ?? null;
  const longestSingleDay = records?.longest_single_day ?? null;
  const peakConcurrency = records?.peak_concurrency ?? null;

  return (
    <div className="space-y-6">
      {/* Hero Showcase Card */}
      {rewind && rewind.total_plays > 0 && (
        <>
          <Card className="border-chart-1/35 relative overflow-hidden bg-gradient-to-br from-chart-1/12 via-card to-chart-2/10">
            <div className="pointer-events-none absolute -top-24 -right-24 h-64 w-64 rounded-full bg-chart-1/15 blur-3xl" />
            <div className="pointer-events-none absolute -bottom-24 -left-24 h-64 w-64 rounded-full bg-chart-2/12 blur-3xl" />
            <CardHeader className="relative z-10 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="default">
                    <Sparkles className="h-3 w-3" />
                    Bin Rewind
                  </Badge>
                  <Badge variant="outline">{rewind.range_label || rangeLabel}</Badge>
                </div>
                <CardTitle className="text-2xl tracking-tight">
                  {binName} Viewing Highlights
                </CardTitle>
                <CardDescription className="max-w-2xl text-sm">
                  Your Bin watched{" "}
                  <strong className="text-foreground">{formatHours(rewind.total_hours)}</strong>{" "}
                  across <strong className="text-foreground">{rewind.total_plays}</strong> playback
                  session{rewind.total_plays === 1 ? "" : "s"}
                  {rewind.top_title ? (
                    <>
                      , led by{" "}
                      <strong className="text-foreground">&ldquo;{rewind.top_title}&rdquo;</strong>
                    </>
                  ) : null}
                  .
                </CardDescription>
              </div>
              {rewind.longest_bin_streak_days > 0 && (
                <div className="border-warning/35 bg-warning/10 flex shrink-0 items-center gap-2.5 rounded-xl border px-3.5 py-2.5">
                  <Flame className="text-warning-label h-5 w-5 shrink-0" />
                  <div>
                    <div className="text-warning-label text-lg leading-none font-bold tabular-nums">
                      {rewind.longest_bin_streak_days} day
                      {rewind.longest_bin_streak_days === 1 ? "" : "s"}
                    </div>
                    <div className="text-muted-foreground mt-0.5 text-[0.68rem]">
                      Longest Bin Streak
                    </div>
                  </div>
                </div>
              )}
            </CardHeader>

            <CardContent className="relative z-10 space-y-4">
              {/* Primary Stat Grid */}
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <div className="border-border/70 bg-background/60 rounded-xl border p-4 backdrop-blur-xs">
                  <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase">
                    <Clock className="h-3.5 w-3.5" />
                    Total Watch Time
                  </div>
                  <div className="mt-1.5 text-2xl font-bold tracking-tight tabular-nums">
                    {formatHours(rewind.total_hours)}
                  </div>
                  <div className="text-muted-foreground mt-0.5 text-xs tabular-nums">
                    {rewind.total_plays} total play{rewind.total_plays === 1 ? "" : "s"}
                  </div>
                </div>

                <div className="border-border/70 bg-background/60 rounded-xl border p-4 backdrop-blur-xs">
                  <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase">
                    <CheckCircle2 className="h-3.5 w-3.5" />
                    Completed Titles
                  </div>
                  <div className="mt-1.5 text-2xl font-bold tracking-tight tabular-nums">
                    {rewind.completed_titles}
                  </div>
                  <div className="text-muted-foreground mt-0.5 text-xs">
                    Finished episodes &amp; movies
                  </div>
                </div>

                <div className="border-border/70 bg-background/60 rounded-xl border p-4 backdrop-blur-xs">
                  <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase">
                    <Zap className="h-3.5 w-3.5" />
                    Direct Play Rate
                  </div>
                  <div className="mt-1.5 text-2xl font-bold tracking-tight tabular-nums">
                    {directPct}%
                  </div>
                  <div className="text-muted-foreground mt-0.5 text-xs">
                    {directPct >= 80
                      ? "Crisp native playback!"
                      : directPct >= 50
                        ? "Balanced direct & transcode"
                        : "Room to boost Direct Play"}
                  </div>
                </div>

                <div className="border-border/70 bg-background/60 rounded-xl border p-4 backdrop-blur-xs">
                  <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-medium uppercase">
                    <Calendar className="h-3.5 w-3.5" />
                    Prime Viewing Time
                  </div>
                  <div className="mt-1.5 text-lg font-bold tracking-tight">
                    {rewind.busiest_day_of_week || "—"}
                  </div>
                  <div className="text-muted-foreground mt-0.5 text-xs">
                    Peak hour: {rewind.busiest_hour_label || "—"}
                  </div>
                </div>
              </div>

              {/* Top Title Banner */}
              {rewind.top_title && (
                <div className="border-border/70 bg-background/70 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3">
                  <div className="flex min-w-0 items-center gap-3">
                    <div className="bg-chart-2/18 text-success-label border-chart-2/30 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border">
                      <Film className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="text-muted-foreground text-[0.68rem] font-semibold tracking-wider uppercase">
                        Most-Watched Title
                      </div>
                      <div className="truncate text-sm font-bold">{rewind.top_title}</div>
                    </div>
                  </div>
                  {rewind.top_title_plays ? (
                    <Badge variant="success" className="tabular-nums">
                      <Play className="h-3 w-3" />
                      {rewind.top_title_plays} play{rewind.top_title_plays === 1 ? "" : "s"}
                    </Badge>
                  ) : null}
                </div>
              )}
            </CardContent>
          </Card>

          {/* Bin Superlatives Grid */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Award className="text-warning-label h-4 w-4" />
                Bin Superlatives
              </CardTitle>
              <CardDescription>
                Fun member awards earned across {binName} during{" "}
                {rewind.range_label || rangeLabel.toLowerCase()}.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {superlatives.length === 0 ? (
                <EmptyPanel
                  icon={Trophy}
                  title="No superlatives awarded yet"
                  description="Once multiple sessions are logged in this window, member awards will appear here automatically."
                />
              ) : (
                <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                  {superlatives.map((sup, idx) => {
                    const style = superlativeStyle(sup);
                    const Icon = style.icon;
                    return (
                      <div
                        key={`${sup.badge}-${sup.username}-${idx}`}
                        className={cn(
                          "flex flex-col justify-between gap-3 rounded-xl border p-4 transition-colors",
                          style.border,
                        )}
                      >
                        <div className="flex items-start justify-between gap-3">
                          <div
                            className={cn(
                              "flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border",
                              style.iconWrap,
                            )}
                          >
                            <Icon className="h-5 w-5" />
                          </div>
                          <Badge variant={style.badge} className="tabular-nums">
                            {sup.value_label}
                          </Badge>
                        </div>
                        <div className="space-y-1">
                          <div className="text-muted-foreground text-[0.7rem] font-semibold tracking-wider uppercase">
                            {sup.badge}
                          </div>
                          <div className="text-lg font-bold tracking-tight">{sup.username}</div>
                          {sup.detail && (
                            <p className="text-muted-foreground text-xs leading-relaxed">
                              {sup.detail}
                            </p>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </>
      )}

      {/* Bin Records & Leaderboards Suite */}
      {records && (
        <div className="space-y-6">
          {/* 1. Headline Records Grid (6 compact KPI/record cards) */}
          <Card>
            <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Trophy className="text-warning-label h-4 w-4" />
                  Bin Records &amp; Leaderboards
                </CardTitle>
                <CardDescription>
                  All-time highlights for {binName} during{" "}
                  {(rewind?.range_label || rangeLabel).toLowerCase()} — longest back-to-back
                  binges, top streamers, marathons, and peak moments.
                </CardDescription>
              </div>
              <Badge variant="outline">{rewind?.range_label || rangeLabel}</Badge>
            </CardHeader>
            <CardContent>
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
                {/* Record 1: Longest Binge (Back-to-Back) */}
                <div className="border-warning/30 bg-warning/6 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <Flame className="text-warning-label h-3.5 w-3.5" />
                      Longest Binge (Back-to-Back)
                    </span>
                    {topBinge && (
                      <Badge variant="warning" className="tabular-nums">
                        {formatMinutes(topBinge.total_watch_minutes)}
                      </Badge>
                    )}
                  </div>
                  {topBinge ? (
                    <div className="space-y-1">
                      <div className="text-xl font-bold tracking-tight tabular-nums">
                        {topBinge.episodes_in_a_row} eps in a row
                      </div>
                      <div
                        className="text-muted-foreground truncate text-xs"
                        title={`${topBinge.username} — ${topBinge.series_title}`}
                      >
                        <span className="text-foreground font-semibold">{topBinge.username}</span>{" "}
                        — {topBinge.series_title}
                      </div>
                    </div>
                  ) : (
                    <div className="space-y-1">
                      <div className="text-muted-foreground text-base font-semibold">
                        No binges yet
                      </div>
                      <div className="text-muted-foreground text-xs">
                        Watch 2+ consecutive episodes of a series to set a binge record.
                      </div>
                    </div>
                  )}
                </div>

                {/* Record 2: Most Streams */}
                <div className="border-chart-1/30 bg-chart-1/6 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <Play className="text-info-label h-3.5 w-3.5" />
                      Most Streams
                    </span>
                    {mostStreams && (
                      <Badge variant="info" className="tabular-nums">
                        {mostStreams.streams} play{mostStreams.streams === 1 ? "" : "s"}
                      </Badge>
                    )}
                  </div>
                  {mostStreams ? (
                    <div className="space-y-1">
                      <div className="truncate text-xl font-bold tracking-tight">
                        {mostStreams.username}
                      </div>
                      <div className="text-muted-foreground text-xs tabular-nums">
                        {mostStreams.streams} play{mostStreams.streams === 1 ? "" : "s"}
                        {mostStreams.watch_minutes > 0
                          ? ` · ${formatHours(mostStreams.watch_minutes / 60)} watched`
                          : ""}
                      </div>
                    </div>
                  ) : (
                    <div className="text-muted-foreground text-sm">No playback data yet</div>
                  )}
                </div>

                {/* Record 3: Most Stream Time */}
                <div className="border-success/30 bg-success/6 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <Clock className="text-success-label h-3.5 w-3.5" />
                      Most Stream Time
                    </span>
                    {mostWatchTime && (
                      <Badge variant="success" className="tabular-nums">
                        {formatHours(mostWatchTime.watch_minutes / 60)}
                      </Badge>
                    )}
                  </div>
                  {mostWatchTime ? (
                    <div className="space-y-1">
                      <div className="truncate text-xl font-bold tracking-tight">
                        {mostWatchTime.username}
                      </div>
                      <div className="text-muted-foreground text-xs tabular-nums">
                        {formatHours(mostWatchTime.watch_minutes / 60)} total (
                        {formatMinutes(mostWatchTime.watch_minutes)})
                        {mostWatchTime.streams > 0
                          ? ` · ${mostWatchTime.streams} play${mostWatchTime.streams === 1 ? "" : "s"}`
                          : ""}
                      </div>
                    </div>
                  ) : (
                    <div className="text-muted-foreground text-sm">No playback data yet</div>
                  )}
                </div>

                {/* Record 4: Biggest Single-Day Marathon */}
                <div className="border-chart-4/35 bg-chart-4/8 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <Crown className="text-pink-300 h-3.5 w-3.5" />
                      Biggest Single-Day Marathon
                    </span>
                    {longestSingleDay && (
                      <Badge variant="secondary" className="tabular-nums">
                        {formatMinutes(longestSingleDay.watch_minutes)}
                      </Badge>
                    )}
                  </div>
                  {longestSingleDay ? (
                    <div className="space-y-1">
                      <div className="truncate text-xl font-bold tracking-tight">
                        {longestSingleDay.username}
                      </div>
                      <div className="text-muted-foreground text-xs tabular-nums">
                        {formatMinutes(longestSingleDay.watch_minutes)} ({longestSingleDay.plays}{" "}
                        play{longestSingleDay.plays === 1 ? "" : "s"} on {longestSingleDay.date})
                      </div>
                    </div>
                  ) : (
                    <div className="text-muted-foreground text-sm">No single-day marathon yet</div>
                  )}
                </div>

                {/* Record 5: Peak Concurrent Streams */}
                <div className="border-chart-5/35 bg-chart-5/8 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <Activity className="text-info-label h-3.5 w-3.5" />
                      Peak Concurrent Streams
                    </span>
                    {peakConcurrency?.at && (
                      <span
                        className="text-muted-foreground text-[0.6875rem] tabular-nums"
                        title={formatDateTime(peakConcurrency.at)}
                      >
                        {formatDateTime(peakConcurrency.at)}
                      </span>
                    )}
                  </div>
                  {peakConcurrency && peakConcurrency.concurrent_streams > 0 ? (
                    <div className="space-y-1.5">
                      <div className="text-xl font-bold tracking-tight tabular-nums">
                        {peakConcurrency.concurrent_streams} simultaneous
                      </div>
                      {(peakConcurrency.active_usernames ?? []).length > 0 ? (
                        <div className="flex flex-wrap items-center gap-1">
                          <Users className="text-muted-foreground h-3 w-3 shrink-0" />
                          {(peakConcurrency.active_usernames ?? []).map((u, i) => (
                            <Badge
                              key={`${u}-${i}`}
                              variant="outline"
                              className="px-1.5 py-0 text-[0.65rem]"
                            >
                              {u}
                            </Badge>
                          ))}
                        </div>
                      ) : (
                        <div className="text-muted-foreground text-xs">
                          Highest overlapping stream count in this window
                        </div>
                      )}
                    </div>
                  ) : (
                    <div className="text-muted-foreground text-sm">No overlapping streams yet</div>
                  )}
                </div>

                {/* Record 6: Top Platform / Rhythm */}
                <div className="border-primary/25 bg-surface/70 flex flex-col justify-between gap-2.5 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                      <MonitorSmartphone className="text-primary h-3.5 w-3.5" />
                      Top Platform &amp; Rhythm
                    </span>
                    {records.most_popular_platform && records.most_popular_platform_plays ? (
                      <Badge variant="outline" className="tabular-nums">
                        {records.most_popular_platform_plays} play
                        {records.most_popular_platform_plays === 1 ? "" : "s"}
                      </Badge>
                    ) : null}
                  </div>
                  <div className="space-y-1">
                    <div
                      className="truncate text-xl font-bold tracking-tight"
                      title={records.most_popular_platform || "—"}
                    >
                      {records.most_popular_platform || "—"}
                    </div>
                    <div className="text-muted-foreground text-xs leading-relaxed tabular-nums">
                      Avg {formatMinutes(records.avg_session_minutes)}/play ·{" "}
                      {formatDailyRate(records.avg_daily_streams)}/day ·{" "}
                      {records.late_night_sessions ?? 0} late-night
                    </div>
                  </div>
                </div>
              </div>
            </CardContent>
          </Card>

          {/* 2. Top Back-to-Back Episode Binges Table */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Flame className="text-warning-label h-4 w-4" />
                Top Back-to-Back Episode Binges
                {longestBinges.length > 0 && (
                  <Badge variant="warning" className="tabular-nums">
                    {longestBinges.length}
                  </Badge>
                )}
              </CardTitle>
              <CardDescription>
                Longest consecutive runs of episodes from the same series watched in a single
                sitting.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {longestBinges.length === 0 ? (
                <EmptyPanel
                  icon={Flame}
                  title="No back-to-back episode binges recorded yet"
                  description="When Bin members watch consecutive episodes of a TV series back-to-back, their longest runs will be ranked here."
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Member</TableHead>
                      <TableHead>Series</TableHead>
                      <TableHead>Back-to-Back</TableHead>
                      <TableHead>Total Duration</TableHead>
                      <TableHead>Date</TableHead>
                      <TableHead>Episodes</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {longestBinges.map((binge, idx) => {
                      const eps = binge.episode_titles ?? [];
                      const previewEps = eps.slice(0, 3);
                      const remainingCount = Math.max(0, eps.length - previewEps.length);
                      return (
                        <TableRow key={`${binge.username}-${binge.series_title}-${binge.started_at}-${idx}`}>
                          <TableCell className="font-semibold whitespace-nowrap">
                            <div className="flex items-center gap-2">
                              <span
                                className={cn(
                                  "flex h-5 w-5 shrink-0 items-center justify-center rounded-md text-[0.6875rem] font-bold tabular-nums",
                                  idx === 0
                                    ? "bg-warning/20 text-warning-label border border-warning/35"
                                    : "bg-secondary text-muted-foreground",
                                )}
                              >
                                {idx + 1}
                              </span>
                              <span>{binge.username}</span>
                            </div>
                          </TableCell>
                          <TableCell className="max-w-[200px]">
                            <div className="truncate font-medium" title={binge.series_title}>
                              {binge.series_title}
                            </div>
                          </TableCell>
                          <TableCell className="whitespace-nowrap">
                            <Badge
                              variant={binge.episodes_in_a_row >= 5 ? "warning" : "info"}
                              className="tabular-nums"
                            >
                              <Flame className="h-3 w-3" />
                              {binge.episodes_in_a_row} eps
                            </Badge>
                          </TableCell>
                          <TableCell className="text-xs font-semibold whitespace-nowrap tabular-nums">
                            {formatMinutes(binge.total_watch_minutes)}
                          </TableCell>
                          <TableCell
                            className="text-muted-foreground text-xs whitespace-nowrap tabular-nums"
                            title={formatDateTime(binge.started_at)}
                          >
                            {formatBingeDate(binge.started_at)}
                          </TableCell>
                          <TableCell className="max-w-[280px]">
                            {previewEps.length > 0 ? (
                              <div
                                className="flex flex-wrap items-center gap-1"
                                title={eps.join(" → ")}
                              >
                                <span className="text-muted-foreground truncate text-xs">
                                  {previewEps.join(" · ")}
                                </span>
                                {remainingCount > 0 && (
                                  <Badge
                                    variant="outline"
                                    className="px-1.5 py-0 text-[0.625rem] tabular-nums"
                                  >
                                    +{remainingCount} more
                                  </Badge>
                                )}
                              </div>
                            ) : (
                              <span className="text-muted-foreground text-xs">—</span>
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

          {/* 3. Top Charts (3-column responsive grid) */}
          <div className="grid gap-6 lg:grid-cols-3">
            <PopularMediaChartCard
              title="Most Popular Series"
              description="Top TV shows ranked by Bin plays & watch time."
              icon={Tv}
              iconClassName="text-info-label"
              barClassName="bg-chart-1"
              items={popularSeries}
              emptyTitle="No series watched yet"
              emptyDescription="Most popular TV series across this Bin will rank here."
            />

            <PopularMediaChartCard
              title="Most Popular Movies"
              description="Most-watched films across your Bin."
              icon={Film}
              iconClassName="text-success-label"
              barClassName="bg-chart-2"
              items={popularMovies}
              emptyTitle="No movies watched yet"
              emptyDescription="Most popular movies across this Bin will rank here."
            />

            <PopularMediaChartCard
              title="Most Popular Episodes"
              description="Individual episodes with the highest replay & viewing totals."
              icon={Clapperboard}
              iconClassName="text-pink-300"
              barClassName="bg-chart-4"
              items={popularEpisodes}
              emptyTitle="No episodes watched yet"
              emptyDescription="Standout episodes across this Bin will rank here."
              showSeriesSubtitle
            />
          </div>
        </div>
      )}
    </div>
  );
}
