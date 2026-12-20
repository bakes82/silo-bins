import {
  AlertTriangle,
  Clock,
  Globe,
  History,
  MinusCircle,
  Monitor,
  Play,
  PlusCircle,
  RefreshCw,
  RotateCcw,
  ScrollText,
  Smartphone,
  Tv,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { api, getErrorMessage } from "@/api";
import { EmptyPanel, ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatMinutes, formatRelativeTime } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { TimeRuleLogView, TimeRuleStatus } from "@/types";

interface TimeRuleLogDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  rule: TimeRuleStatus | null;
  readOnly: boolean;
  onRequestAdjust?: (rule: TimeRuleStatus) => void;
}

function formatTimeOfDay(iso: string | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
}

function formatDeltaMinutes(minutes: number, reset?: boolean): string {
  if (reset) return "Reset";
  if (minutes > 0) return `+${formatMinutes(minutes)}`;
  if (minutes < 0) return `-${formatMinutes(Math.abs(minutes))}`;
  return "0m";
}

function playMethodBadgeVariant(method: string) {
  switch (method.toLowerCase()) {
    case "direct":
      return "success" as const;
    case "transcode":
      return "warning" as const;
    default:
      return "secondary" as const;
  }
}

function deviceCategoryMeta(category: string | undefined) {
  switch ((category ?? "").trim().toLowerCase()) {
    case "mobile_tablet":
      return { icon: Smartphone, label: "Phone/Tablet" };
    case "tv_living_room":
      return { icon: Tv, label: "TV" };
    case "web":
      return { icon: Globe, label: "Web" };
    case "desktop":
      return { icon: Monitor, label: "Desktop" };
    default:
      return null;
  }
}

export function TimeRuleLogDialog({
  open,
  onOpenChange,
  binId,
  rule,
  readOnly,
  onRequestAdjust,
}: TimeRuleLogDialogProps) {
  const [data, setData] = useState<TimeRuleLogView | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [activeTab, setActiveTab] = useState<"watch" | "adjustments">("watch");
  const [watchWindow, setWatchWindow] = useState<"today" | "week">("today");
  const requestIdRef = useRef(0);
  const ruleId = rule?.id ?? null;

  const load = useCallback(async () => {
    if (!ruleId) return;
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setError(null);
    try {
      const res = await api.getTimeRuleLog(binId, ruleId);
      if (reqId !== requestIdRef.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, "Failed to load watch log and adjustment history."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [binId, ruleId]);

  useEffect(() => {
    if (open && ruleId) {
      setData(null);
      setError(null);
      setActiveTab("watch");
      setWatchWindow("today");
      void load();
    } else {
      requestIdRef.current += 1;
      setData(null);
      setError(null);
    }
    return () => {
      requestIdRef.current += 1;
    };
  }, [open, ruleId, load]);

  const watchRows = useMemo(() => {
    const all = data?.watch_log ?? [];
    if (watchWindow === "today") {
      return all.filter((w) => w.is_today);
    }
    return all;
  }, [data?.watch_log, watchWindow]);

  const breakdown = data?.member_breakdown ?? [];
  const adjustments = data?.adjustments ?? [];
  const ruleData = data?.rule ?? rule;

  const baseLimit = ruleData?.base_today_limit_minutes ?? 0;
  const effLimit = ruleData?.effective_today_limit_minutes ?? 0;
  const hasDailyCap = Boolean(
    ruleData &&
      (ruleData.daily_limit_minutes > 0 ||
        ruleData.weekend_limit_minutes > 0 ||
        baseLimit > 0 ||
        effLimit > 0),
  );
  const netAdj =
    ruleData && ruleData.bonus_date === data?.local_date ? (ruleData.bonus_minutes ?? 0) : 0;
  const overLimitSessionsCount = data?.over_limit_sessions_count ?? 0;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[88vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle className="flex flex-wrap items-center gap-2">
            <ScrollText className="text-primary h-5 w-5 shrink-0" />
            <span>Watch Log &amp; Adjustments — {rule?.name}</span>
          </DialogTitle>
          <DialogDescription>
            {ruleData?.scope_kind === "sub_group" || ruleData?.scope_kind === "bin"
              ? "Pooled watch time sums every matching member's playback under this rule. Inspect individual sessions and manual time adjustments below."
              : "Inspect every watched session counted toward this rule's daily and weekly budget, plus manual time adjustments."}
          </DialogDescription>
        </DialogHeader>

        {ruleData && (
          <div className="border-border/80 bg-surface/60 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="outline" className="tabular-nums">
                Today: {formatMinutes(ruleData.used_today_minutes)}
                {hasDailyCap ? ` / ${formatMinutes(effLimit)}` : ""}
              </Badge>
              {baseLimit > 0 && netAdj !== 0 && (
                <Badge variant={netAdj > 0 ? "info" : "warning"} className="tabular-nums">
                  Base {formatMinutes(baseLimit)} {netAdj > 0 ? `+ ${formatMinutes(netAdj)}` : `- ${formatMinutes(Math.abs(netAdj))}`}
                </Badge>
              )}
              {hasDailyCap && ruleData.used_today_minutes > effLimit && (
                <Badge variant="dangerSoft" className="tabular-nums">
                  Over by {formatMinutes(ruleData.used_today_minutes - effLimit)}
                </Badge>
              )}
              <Badge variant="secondary" className="tabular-nums">
                This week: {formatMinutes(ruleData.used_week_minutes)}
                {ruleData.weekly_limit_minutes > 0
                  ? ` / ${formatMinutes(ruleData.weekly_limit_minutes)}`
                  : ""}
              </Badge>
            </div>
            <div className="flex items-center gap-1.5">
              {!readOnly && onRequestAdjust && ruleData && (
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => {
                    onOpenChange(false);
                    onRequestAdjust(ruleData);
                  }}
                >
                  <PlusCircle className="h-3.5 w-3.5" />
                  Adjust Time
                </Button>
              )}
              <Button size="xs" variant="ghost" onClick={() => void load()} disabled={loading}>
                <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
                Refresh
              </Button>
            </div>
          </div>
        )}

        {error && <ErrorBanner message={error} onRetry={() => void load()} />}

        {loading && !data ? (
          <LoadingView label="Loading watch log..." />
        ) : (
          <div className="space-y-4">
            {/* Per-member breakdown */}
            {breakdown.length > 0 && (
              <div className="space-y-2">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.7rem] font-semibold tracking-wide uppercase">
                  <Users className="h-3.5 w-3.5" />
                  Per-Member Breakdown ({breakdown.length} member{breakdown.length === 1 ? "" : "s"})
                </div>
                <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                  {breakdown.map((m) => (
                    <div
                      key={m.user_id}
                      className="border-border/70 bg-card/50 flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs"
                    >
                      <div className="min-w-0">
                        <div className="truncate font-semibold">{m.username}</div>
                        <div className="text-muted-foreground text-[0.6875rem] tabular-nums">
                          {m.plays_today} play{m.plays_today === 1 ? "" : "s"} today ·{" "}
                          {formatMinutes(m.minutes_week)} this week
                        </div>
                      </div>
                      <Badge
                        variant={m.minutes_today > 0 ? "secondary" : "outline"}
                        className="shrink-0 tabular-nums"
                      >
                        {formatMinutes(m.minutes_today)}
                      </Badge>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Tab bar */}
            <div className="border-border flex flex-wrap items-center justify-between gap-2 border-b pb-2.5">
              <div className="flex items-center gap-1.5">
                <Button
                  size="sm"
                  variant={activeTab === "watch" ? "default" : "outline"}
                  onClick={() => setActiveTab("watch")}
                >
                  <Clock className="h-3.5 w-3.5" />
                  Watched Sessions ({data?.watch_log?.length ?? 0})
                </Button>
                <Button
                  size="sm"
                  variant={activeTab === "adjustments" ? "default" : "outline"}
                  onClick={() => setActiveTab("adjustments")}
                >
                  <History className="h-3.5 w-3.5" />
                  Time Adjustments ({adjustments.length})
                </Button>
              </div>

              {activeTab === "watch" && (
                <div className="border-border bg-secondary/40 inline-flex items-center rounded-md border p-0.5">
                  <Button
                    size="xs"
                    variant={watchWindow === "today" ? "default" : "ghost"}
                    className="h-6 px-2.5"
                    onClick={() => setWatchWindow("today")}
                  >
                    Today ({(data?.watch_log ?? []).filter((w) => w.is_today).length})
                  </Button>
                  <Button
                    size="xs"
                    variant={watchWindow === "week" ? "default" : "ghost"}
                    className="h-6 px-2.5"
                    onClick={() => setWatchWindow("week")}
                  >
                    This Week ({(data?.watch_log ?? []).length})
                  </Button>
                </div>
              )}
            </div>

            {activeTab === "watch" ? (
              watchRows.length === 0 ? (
                <EmptyPanel
                  icon={Clock}
                  title={watchWindow === "today" ? "No playback watched today" : "No playback this week"}
                  description={
                    watchWindow === "today"
                      ? "Switch to This Week above to inspect earlier sessions counted toward this rule."
                      : "Sessions watched by members matched by this rule will appear here."
                  }
                />
              ) : (
                <div className="space-y-3">
                  {watchWindow === "today" && overLimitSessionsCount > 0 && (
                    <div className="border-destructive/30 bg-destructive/10 text-destructive-label flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-xs">
                      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                      <span>
                        <strong className="tabular-nums">
                          {overLimitSessionsCount} session
                          {overLimitSessionsCount === 1 ? "" : "s"}
                        </strong>{" "}
                        went past today&apos;s limit — flagged below with the exact overage.
                      </span>
                    </div>
                  )}

                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Member</TableHead>
                        <TableHead>Title</TableHead>
                        <TableHead>When</TableHead>
                        <TableHead>Duration</TableHead>
                        <TableHead>Device / Method</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {watchRows.map((row) => (
                        <TableRow
                          key={`${row.session_id}-${row.started_at}`}
                          className={cn(row.went_over_limit && "bg-destructive/8 hover:bg-destructive/12")}
                        >
                          <TableCell>
                            <div className="font-medium text-xs">{row.username}</div>
                            {row.profile_name &&
                              row.profile_name.toLowerCase() !== row.username.toLowerCase() && (
                                <div className="text-muted-foreground text-[0.6875rem]">
                                  {row.profile_name}
                                </div>
                              )}
                          </TableCell>
                          <TableCell className="max-w-[260px]">
                            <div className="flex flex-col gap-1">
                              <div className="flex items-center gap-1.5">
                                {row.is_live && (
                                  <Badge
                                    variant="success"
                                    className="gap-1 px-1.5 py-0 text-[0.625rem]"
                                  >
                                    <Play className="h-2.5 w-2.5 fill-current" />
                                    Live
                                  </Badge>
                                )}
                                <span className="truncate text-xs font-medium" title={row.title}>
                                  {row.title || "Untitled"}
                                </span>
                              </div>
                              {row.went_over_limit && (() => {
                                const overMins = Math.round(row.over_limit_by_minutes ?? 0);
                                const overLabel = row.crossed_limit
                                  ? overMins > 0
                                    ? `Crossed limit (+${formatMinutes(overMins)} over)`
                                    : "Crossed limit"
                                  : overMins > 0
                                    ? `Over limit (+${formatMinutes(overMins)})`
                                    : "Over limit";
                                return (
                                  <Badge
                                    variant="dangerSoft"
                                    className="px-1.5 py-0 text-[0.65rem] tabular-nums"
                                  >
                                    <AlertTriangle className="h-2.5 w-2.5" />
                                    {overLabel}
                                  </Badge>
                                );
                              })()}
                            </div>
                          </TableCell>
                          <TableCell
                            className="text-muted-foreground text-xs whitespace-nowrap tabular-nums"
                            title={formatDateTime(row.started_at)}
                          >
                            {row.is_today
                              ? `${formatTimeOfDay(row.started_at)}${row.ended_at ? ` – ${formatTimeOfDay(row.ended_at)}` : " (now)"}`
                              : formatDateTime(row.started_at)}
                          </TableCell>
                          <TableCell className="text-xs font-semibold whitespace-nowrap tabular-nums">
                            <div
                              className={cn(row.went_over_limit && "text-destructive-label")}
                            >
                              {formatMinutes(row.watched_minutes)}
                            </div>
                            {row.is_today &&
                              row.cumulative_today_minutes != null &&
                              hasDailyCap && (
                                <div
                                  className={cn(
                                    "mt-0.5 text-[0.6875rem] font-normal tabular-nums",
                                    row.went_over_limit
                                      ? "text-destructive-label/90"
                                      : "text-muted-foreground",
                                  )}
                                >
                                  Total: {formatMinutes(row.cumulative_today_minutes)} /{" "}
                                  {formatMinutes(effLimit)}
                                </div>
                              )}
                          </TableCell>
                          <TableCell>
                            {(() => {
                              const nickname = row.device_nickname?.trim();
                              const rawClient = row.client_name?.trim();
                              const isRenamed =
                                Boolean(nickname) &&
                                Boolean(rawClient) &&
                                nickname!.toLowerCase() !== rawClient!.toLowerCase();
                              const catMeta = deviceCategoryMeta(row.device_category);
                              const CatIcon = catMeta?.icon;
                              return (
                                <div className="flex flex-col gap-1">
                                  <div>
                                    <div
                                      className={cn(
                                        "text-xs",
                                        nickname
                                          ? "font-medium text-foreground"
                                          : "text-muted-foreground",
                                      )}
                                    >
                                      {nickname || rawClient || "Unknown device"}
                                    </div>
                                    {isRenamed && (
                                      <div className="text-muted-foreground text-[0.6875rem]">
                                        {rawClient}
                                      </div>
                                    )}
                                  </div>
                                  <div className="flex flex-wrap items-center gap-1">
                                    {catMeta && CatIcon && (
                                      <Badge
                                        variant="outline"
                                        className="text-muted-foreground gap-1 px-1.5 py-0 text-[0.625rem] font-normal"
                                      >
                                        <CatIcon className="h-2.5 w-2.5 shrink-0" />
                                        {catMeta.label}
                                      </Badge>
                                    )}
                                    <Badge
                                      variant={playMethodBadgeVariant(row.play_method)}
                                      className="capitalize text-[0.625rem]"
                                    >
                                      {row.play_method || "direct"}
                                    </Badge>
                                  </div>
                                </div>
                              );
                            })()}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )
            ) : adjustments.length === 0 ? (
              <EmptyPanel
                icon={History}
                title="No time adjustments logged yet"
                description='Use "+5m / +15m / +30m", "-5m / -15m / -30m", or "Adjust / Note" on any rule to add bonus time or deduct time with an optional reason.'
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Change</TableHead>
                    <TableHead>Note / Reason</TableHead>
                    <TableHead>Net Bonus</TableHead>
                    <TableHead>By</TableHead>
                    <TableHead>When</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {adjustments.map((adj) => (
                    <TableRow key={adj.id}>
                      <TableCell className="whitespace-nowrap">
                        <Badge
                          variant={
                            adj.reset
                              ? "secondary"
                              : adj.minutes > 0
                                ? "success"
                                : "dangerSoft"
                          }
                          className="gap-1 tabular-nums"
                        >
                          {adj.reset ? (
                            <RotateCcw className="h-3 w-3" />
                          ) : adj.minutes > 0 ? (
                            <PlusCircle className="h-3 w-3" />
                          ) : (
                            <MinusCircle className="h-3 w-3" />
                          )}
                          {formatDeltaMinutes(adj.minutes, adj.reset)}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-xs">
                        {adj.note ? (
                          <span className="font-medium text-foreground">{adj.note}</span>
                        ) : (
                          <span className="text-muted-foreground italic">No note</span>
                        )}
                      </TableCell>
                      <TableCell className="text-muted-foreground text-xs tabular-nums whitespace-nowrap">
                        {adj.result_bonus > 0
                          ? `+${formatMinutes(adj.result_bonus)}`
                          : adj.result_bonus < 0
                            ? `-${formatMinutes(Math.abs(adj.result_bonus))}`
                            : "0m"}
                      </TableCell>
                      <TableCell className="text-xs font-medium">
                        {adj.actor_username || "Manager"}
                      </TableCell>
                      <TableCell
                        className="text-muted-foreground text-xs whitespace-nowrap tabular-nums"
                        title={formatDateTime(adj.timestamp)}
                      >
                        {formatRelativeTime(adj.timestamp)}
                        <div className="text-[0.6875rem]">{adj.date}</div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </div>
        )}

        <DialogFooter className="flex-wrap">
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
