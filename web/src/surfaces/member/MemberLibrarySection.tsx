import {
  Activity,
  Cpu,
  Flame,
  FolderHeart,
  LayoutTemplate,
  Lightbulb,
  Loader2,
  MonitorPlay,
  Sparkles,
} from "lucide-react";

import { EmptyPanel, ErrorBanner } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress } from "@/components/ui/progress";
import {
  formatHours,
  formatLimit,
  formatQuality,
  formatRelativeTime,
  pct,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import type { MyBinLibraryView } from "@/types";

interface MemberLibrarySectionProps {
  library: MyBinLibraryView | null;
  loading: boolean;
  error: string | null;
  applyingHome: boolean;
  onRetry: () => void;
  onApplyHome: () => void;
}

export function MemberLibrarySection({
  library,
  loading,
  error,
  applyingHome,
  onRetry,
  onApplyHome,
}: MemberLibrarySectionProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canCollections = hasCap("collections");
  const canHomeSections = hasCap("home_sections");
  const canMonitorRead = hasCap("monitor_read");
  const canSessionsSummary = canMonitorRead || hasCap("sessions_summary");

  if (loading && !library) {
    return (
      <div className="text-muted-foreground flex items-center justify-center gap-2 py-12 text-sm">
        <Loader2 className="h-4 w-4 animate-spin" />
        Loading {terms.collection_plural} &amp; {terms.insights}...
      </div>
    );
  }

  if (error && !library) {
    return <ErrorBanner message={error} onRetry={onRetry} />;
  }

  if (!library) {
    return null;
  }

  const cols = library.collections ?? [];
  const policy = library.member.effective_policy;
  const rewind = library.rewind;
  const tip = library.transcode_tip;

  return (
    <div className="space-y-6">
      {/* Curated collections / crates */}
      {canCollections && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <FolderHeart className="text-primary h-4 w-4" />
              {terms.collection_plural}
              <Badge variant="secondary" className="tabular-nums">
                {cols.length}
              </Badge>
            </CardTitle>
            <CardDescription>
              Curated {terms.collection_plural.toLowerCase()} shared across {library.bin.name} and
              filtered to your profile.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {cols.length === 0 ? (
              <EmptyPanel
                icon={FolderHeart}
                title={`No ${terms.collection_plural} yet`}
                description={`${terms.collection_plural} shared with your ${terms.group_singular} will show up here automatically.`}
              />
            ) : (
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                {cols.map((col) => (
                  <div
                    key={col.id}
                    className="border-border bg-surface/50 flex flex-col justify-between gap-2 rounded-xl border p-3.5"
                  >
                    <div>
                      <div className="font-semibold text-sm">{col.title}</div>
                      {col.description && (
                        <p className="text-muted-foreground mt-0.5 line-clamp-2 text-xs">
                          {col.description}
                        </p>
                      )}
                    </div>
                    <div className="text-muted-foreground text-xs tabular-nums">
                      {col.synced_items} of {col.total_items} titles available on your profile
                    </div>
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* Recommended Home Screen */}
      {canHomeSections && library.home_layout_available && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle className="flex items-center gap-2 text-base">
                <LayoutTemplate className="text-primary h-4 w-4" />
                Recommended Home Screen
              </CardTitle>
              <CardDescription>
                {library.home_layout_applied_at
                  ? `Last applied ${formatRelativeTime(library.home_layout_applied_at)}.`
                  : `Apply your ${terms.group_singular}'s recommended home shelves with one click.`}
              </CardDescription>
            </div>
            <Button type="button" size="sm" disabled={applyingHome} onClick={onApplyHome}>
              <LayoutTemplate className="h-3.5 w-3.5" />
              {applyingHome ? "Applying..." : "Apply Home Layout"}
            </Button>
          </CardHeader>
        </Card>
      )}

      {/* Direct Play / Transcode Coach Tip */}
      {canMonitorRead && tip && (
        <Card className="border-info/30 bg-info/6">
          <CardContent className="flex items-start gap-3 p-4 text-xs">
            <Lightbulb className="text-info-label mt-0.5 h-4 w-4 shrink-0" />
            <div className="space-y-1">
              <div className="font-semibold text-foreground">
                Playback Tip ({tip.transcode_percent}% transcoded on {tip.client_name})
              </div>
              <p className="text-muted-foreground leading-relaxed">{tip.recommendation}</p>
            </div>
          </CardContent>
        </Card>
      )}

      {/* Capacity & Your Quotas (technical details moved out of default Home!) */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <Activity className="text-muted-foreground h-4 w-4" />
            {terms.capacity} &amp; Your Quotas
          </CardTitle>
          <CardDescription>
            Current {terms.group_singular} stream capacity and playback ceilings for{" "}
            {library.sub_group_name || library.bin.name}.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 sm:grid-cols-2">
          {canSessionsSummary && (
            <div className="border-border bg-surface/50 space-y-2 rounded-xl border p-3.5 text-xs">
              <div className="flex items-center justify-between font-medium">
                <span className="flex items-center gap-1.5">
                  <MonitorPlay className="h-3.5 w-3.5 text-muted-foreground" />
                  {terms.group_singular} Streams
                </span>
                <span className="tabular-nums">
                  {library.pool_active_streams} / {formatLimit(library.pool_max_streams)}
                </span>
              </div>
              {library.pool_max_streams > 0 && (
                <Progress value={pct(library.pool_active_streams, library.pool_max_streams)} />
              )}

              <div className="flex items-center justify-between pt-2 font-medium">
                <span className="flex items-center gap-1.5">
                  <Cpu className="h-3.5 w-3.5 text-muted-foreground" />
                  {terms.group_singular} Transcodes
                </span>
                <span className="tabular-nums">
                  {library.pool_active_transcodes} / {formatLimit(library.pool_max_transcodes)}
                </span>
              </div>
              {library.pool_max_transcodes > 0 && (
                <Progress value={pct(library.pool_active_transcodes, library.pool_max_transcodes)} />
              )}
            </div>
          )}

          <div className="border-border bg-surface/50 grid grid-cols-2 gap-2.5 rounded-xl border p-3.5 text-xs">
            <div>
              <div className="text-muted-foreground">Max Quality</div>
              <div className="font-semibold">{formatQuality(policy.max_playback_quality)}</div>
            </div>
            <div>
              <div className="text-muted-foreground">Your Streams</div>
              <div className="font-semibold tabular-nums">{formatLimit(policy.max_streams)}</div>
            </div>
            <div>
              <div className="text-muted-foreground">Downloads</div>
              <div className="font-semibold">{policy.download_allowed ? "Allowed" : "Off"}</div>
            </div>
            <div>
              <div className="text-muted-foreground">Requests</div>
              <div className="font-semibold">{policy.requests_allowed ? "Allowed" : "Off"}</div>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Optional 30-Day Insights / Rewind (lazy-loaded only when opened!) */}
      {canMonitorRead && rewind && rewind.total_plays > 0 && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <Sparkles className="text-primary h-4 w-4" />
              Your 30-Day {terms.insights}
            </CardTitle>
            <CardDescription>
              Personal viewing highlights for your profile over the last 30 days.
            </CardDescription>
          </CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div className="border-border bg-surface/50 rounded-xl border p-3">
              <div className="text-muted-foreground text-xs">Watch Time</div>
              <div className="text-lg font-bold tabular-nums">{formatHours(rewind.total_hours)}</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border p-3">
              <div className="text-muted-foreground text-xs">Plays</div>
              <div className="text-lg font-bold tabular-nums">{rewind.total_plays}</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border p-3">
              <div className="text-muted-foreground text-xs">Direct Play</div>
              <div className="text-lg font-bold tabular-nums">{rewind.direct_play_percent}%</div>
            </div>
            <div className="border-border bg-surface/50 rounded-xl border p-3">
              <div className="text-muted-foreground flex items-center gap-1 text-xs">
                <Flame className="h-3 w-3 text-warning-label" />
                Best Streak
              </div>
              <div className="text-lg font-bold tabular-nums">
                {rewind.longest_streak_days}d
              </div>
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
