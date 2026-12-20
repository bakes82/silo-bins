import {
  Activity,
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Clock,
  FolderHeart,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Snowflake,
  Timer,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { EmptyPanel, ErrorBanner } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import type { HouseholdActivityEvent, HouseholdOperationalSummary } from "@/types";

interface HouseholdActivityCardProps {
  binId: string;
  compact?: boolean;
  refreshKey?: number;
  onActionUndone?: () => Promise<void> | void;
  onViewAll?: () => void;
}

function categoryIcon(category: string) {
  switch (category) {
    case "pause":
      return Snowflake;
    case "time":
      return Clock;
    case "pass":
      return Timer;
    case "approval":
      return CheckCircle2;
    case "shelf":
      return FolderHeart;
    case "member":
      return Users;
    default:
      return ShieldCheck;
  }
}

function statusBadgeVariant(
  status: string,
): "success" | "warning" | "dangerSoft" | "info" | "secondary" | "outline" {
  switch (status) {
    case "active":
      return "success";
    case "needs_attention":
    case "failed":
      return "dangerSoft";
    case "declined":
      return "warning";
    case "revoked":
    case "expired":
      return "outline";
    default:
      return "secondary";
  }
}

export function HouseholdActivityCard({
  binId,
  compact = false,
  refreshKey = 0,
  onActionUndone,
  onViewAll,
}: HouseholdActivityCardProps) {
  const { terms } = useTerms();
  const pageSize = compact ? 6 : 25;

  const [events, setEvents] = useState<HouseholdActivityEvent[]>([]);
  const [summary, setSummary] = useState<HouseholdOperationalSummary | null>(null);
  const [nextCursor, setNextCursor] = useState<string>("");
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [undoBusyId, setUndoBusyId] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const reqIdRef = useRef(0);

  const loadInitial = useCallback(
    async (quiet = false) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const reqId = ++reqIdRef.current;

      if (!quiet) setLoading(true);
      setError(null);
      try {
        const res = await api.getBinActivityFeed(
          binId,
          { limit: pageSize },
          { signal: controller.signal },
        );
        if (controller.signal.aborted || reqId !== reqIdRef.current) return;
        setEvents(res.events ?? []);
        setSummary(res.weekly_summary ?? null);
        setNextCursor(res.next_cursor ?? "");
        setHasMore(Boolean(res.has_more));
      } catch (err) {
        if (controller.signal.aborted || isAbortError(err) || reqId !== reqIdRef.current) return;
        setError(getErrorMessage(err, `Could not load ${terms.activity_feed}.`));
      } finally {
        if (reqId === reqIdRef.current) setLoading(false);
      }
    },
    [binId, pageSize, terms.activity_feed],
  );

  useEffect(() => {
    void loadInitial(false);
    return () => {
      reqIdRef.current += 1;
      abortRef.current?.abort();
    };
  }, [loadInitial, refreshKey]);

  async function handleLoadMore() {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    try {
      const res = await api.getBinActivityFeed(binId, {
        limit: pageSize,
        cursor: nextCursor,
      });
      setEvents((prev) => {
        const seen = new Set(prev.map((e) => e.id));
        const appended = (res.events ?? []).filter((e) => !seen.has(e.id));
        return [...prev, ...appended];
      });
      setNextCursor(res.next_cursor ?? "");
      setHasMore(Boolean(res.has_more));
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not load older activity."));
    } finally {
      setLoadingMore(false);
    }
  }

  async function handleUndo(ev: HouseholdActivityEvent) {
    setUndoBusyId(ev.id);
    try {
      const res = await api.undoBinActivityEvent(binId, ev.id, ev.operation_id);
      if (res.already_undone) {
        toast.info(res.message || "That action was already reversed.");
      } else {
        toast.success(res.message || "Action reversed.");
      }
      await loadInitial(true);
      await onActionUndone?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not undo this action."));
    } finally {
      setUndoBusyId(null);
    }
  }

  return (
    <Card>
      <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <CardTitle className="flex items-center gap-2 text-base">
            <Activity className="text-primary h-4 w-4" />
            {terms.activity_feed}
            {summary && summary.needs_attention_count > 0 && (
              <Badge variant="dangerSoft" className="tabular-nums">
                <AlertTriangle className="h-3 w-3" />
                {summary.needs_attention_count} needs attention
              </Badge>
            )}
          </CardTitle>
          <CardDescription>
            Operational timeline of {terms.group_singular} approvals, extra time, pauses, and{" "}
            {terms.pass_plural.toLowerCase()} — separate from viewing history.
          </CardDescription>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={loading}
            onClick={() => void loadInitial(false)}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
            Refresh
          </Button>
          {compact && onViewAll && (
            <Button type="button" size="sm" variant="ghost" onClick={onViewAll}>
              View all
              <ArrowRight className="h-3.5 w-3.5" />
            </Button>
          )}
        </div>
      </CardHeader>

      <CardContent className="space-y-4">
        {!compact && summary && (
          <div className="grid gap-2.5 sm:grid-cols-4">
            <div className="border-border bg-surface/50 rounded-xl border px-3 py-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium">
                Approvals (7d)
              </div>
              <div className="text-lg font-bold tabular-nums">{summary.approvals_count}</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border px-3 py-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium">
                Time Changes (7d)
              </div>
              <div className="text-lg font-bold tabular-nums">{summary.extra_time_count}</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border px-3 py-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium">Pauses (7d)</div>
              <div className="text-lg font-bold tabular-nums">{summary.pauses_count}</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border px-3 py-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium">
                {terms.pass_plural} (7d)
              </div>
              <div className="text-lg font-bold tabular-nums">{summary.passes_granted_count}</div>
            </div>
          </div>
        )}

        {error && <ErrorBanner message={error} onRetry={() => void loadInitial(false)} />}

        {loading && events.length === 0 ? (
          <div className="text-muted-foreground flex items-center gap-2 py-6 text-xs">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading {terms.activity_feed}...
          </div>
        ) : events.length === 0 ? (
          <EmptyPanel
            icon={Activity}
            title={`No recent ${terms.activity_feed.toLowerCase()}`}
            description={`Approvals, extra time, playback pauses, and ${terms.pass_plural.toLowerCase()} appear here so ${terms.manager_role}s and ${terms.helper_role}s stay in sync.`}
          />
        ) : (
          <div className="space-y-2.5">
            {events.map((ev) => {
              const Icon = categoryIcon(ev.category);
              return (
                <div
                  key={ev.id}
                  className="border-border bg-surface/50 flex flex-col gap-2.5 rounded-xl border p-3.5 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="flex min-w-0 items-start gap-3">
                    <div className="border-border bg-background/80 text-primary mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border">
                      <Icon className="h-4 w-4" />
                    </div>
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold">{ev.summary}</span>
                        <Badge
                          variant={statusBadgeVariant(ev.status)}
                          className="text-[0.65rem]"
                        >
                          {ev.status_label}
                        </Badge>
                      </div>
                      {ev.detail && (
                        <p className="text-muted-foreground text-xs">{ev.detail}</p>
                      )}
                      <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[0.7rem] tabular-nums">
                        <span>By {ev.actor_username}</span>
                        {ev.target_display_name && (
                          <>
                            <span>·</span>
                            <span>For {ev.target_display_name}</span>
                          </>
                        )}
                        <span>·</span>
                        <span title={formatDateTime(ev.timestamp)}>
                          {formatRelativeTime(ev.timestamp)}
                        </span>
                      </div>
                    </div>
                  </div>

                  {ev.can_undo && ev.undo_label && (
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={undoBusyId === ev.id}
                      onClick={() => void handleUndo(ev)}
                      className="shrink-0"
                    >
                      {undoBusyId === ev.id ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <RotateCcw className="h-3.5 w-3.5" />
                      )}
                      {ev.undo_label}
                    </Button>
                  )}
                </div>
              );
            })}

            {!compact && hasMore && (
              <div className="pt-2 text-center">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={loadingMore}
                  onClick={() => void handleLoadMore()}
                >
                  {loadingMore ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      Loading more...
                    </>
                  ) : (
                    "Load more activity"
                  )}
                </Button>
              </div>
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
