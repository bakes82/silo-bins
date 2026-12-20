import {
  AlertTriangle,
  ArrowUpRight,
  CheckCircle2,
  Flame,
  Gauge,
  Globe,
  HardDrive,
  Home,
  Pause,
  Repeat,
  TrendingDown,
  Wifi,
} from "lucide-react";

import { EmptyPanel, KpiCard } from "@/components/StateScreens";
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
import { formatGB, formatMbps, formatMinutes, pct } from "@/lib/format";
import type { BandwidthBreakdown, DropOffAnalytics } from "@/types";

interface BinInsightsHealthPanelProps {
  bandwidth?: BandwidthBreakdown;
  dropOff?: DropOffAnalytics;
  binName: string;
}

export function BinInsightsHealthPanel({
  bandwidth,
  dropOff,
  binName,
}: BinInsightsHealthPanelProps) {
  const bwMembers = bandwidth?.members ?? [];
  const totalClassified = (bandwidth?.local_sessions ?? 0) + (bandwidth?.remote_sessions ?? 0);
  const remotePct =
    bandwidth && totalClassified > 0
      ? Math.min(
          100,
          Math.max(
            0,
            Math.round(
              bandwidth.remote_percent || pct(bandwidth.remote_sessions, totalClassified),
            ),
          ),
        )
      : 0;
  const localPct = totalClassified > 0 ? 100 - remotePct : 0;

  const dropOffTitles = dropOff?.early_drop_offs ?? [];
  const bufferingHotspots = dropOff?.buffering_hotspots ?? [];
  const rewatchTitles = dropOff?.top_rewatched ?? [];

  return (
    <div className="space-y-6">
      {/* #2 Local vs. Remote & Upload Bandwidth */}
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="flex items-center gap-2 text-base font-semibold">
              <Wifi className="text-info-label h-4 w-4" />
              Local vs. Remote &amp; Upload Bandwidth
            </h2>
            <p className="text-muted-foreground text-xs">
              Measure how much traffic stays on your LAN versus streaming over your ISP upload link.
            </p>
          </div>
          {bandwidth && bandwidth.estimated_total_gb > 0 && (
            <Badge variant="outline" className="tabular-nums">
              <HardDrive className="h-3 w-3" />
              {formatGB(bandwidth.estimated_total_gb)} est. total transferred
            </Badge>
          )}
        </div>

        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <KpiCard
            label="Local Plays"
            value={bandwidth?.local_sessions ?? 0}
            icon={Home}
            subtext={
              totalClassified > 0
                ? `${localPct}% of network-classified plays · ${formatGB(bandwidth?.estimated_local_gb)}`
                : "No LAN sessions recorded"
            }
          />

          <KpiCard
            label="Remote Plays"
            value={
              <span>
                {bandwidth?.remote_sessions ?? 0}
                {totalClassified > 0 && (
                  <span className="text-muted-foreground ms-1.5 text-sm font-normal">
                    ({remotePct}%)
                  </span>
                )}
              </span>
            }
            icon={Globe}
            progress={totalClassified > 0 ? remotePct : 0}
            indicatorClassName={remotePct >= 75 ? "bg-info" : "bg-chart-5"}
            subtext={
              totalClassified > 0
                ? `${remotePct}% streamed over external WAN`
                : "No remote sessions recorded"
            }
          />

          <KpiCard
            label="Est. Remote Upload GB"
            value={formatGB(bandwidth?.estimated_remote_gb)}
            icon={ArrowUpRight}
            subtext={
              bandwidth?.estimated_local_gb
                ? `Plus ${formatGB(bandwidth.estimated_local_gb)} local LAN`
                : "Estimated from stream bitrates & duration"
            }
          />

          <KpiCard
            label="Peak Remote Mbps"
            value={formatMbps(bandwidth?.peak_remote_mbps)}
            icon={Gauge}
            subtext={
              bandwidth && bandwidth.unknown_location_sessions > 0
                ? `${bandwidth.unknown_location_sessions} session(s) without location tag`
                : "Peak estimated outbound bitrate"
            }
          />
        </div>

        {/* Local vs Remote Visual Split Bar + Per-Member Bandwidth Table */}
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Globe className="text-muted-foreground h-4 w-4" />
              Bandwidth Distribution by Member
            </CardTitle>
            <CardDescription>
              Local LAN vs. remote WAN session mix and estimated upload footprint for{" "}
              <strong>{binName}</strong>.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-5">
            {totalClassified > 0 && (
              <div className="border-border bg-surface/50 space-y-2.5 rounded-xl border p-4">
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <div className="flex items-center gap-2 font-medium">
                    <span className="bg-success inline-block h-2.5 w-2.5 rounded-full" />
                    <span>
                      Local LAN: {bandwidth?.local_sessions ?? 0} ({localPct}%) ·{" "}
                      {formatGB(bandwidth?.estimated_local_gb)}
                    </span>
                  </div>
                  <div className="flex items-center gap-2 font-medium">
                    <span className="bg-info inline-block h-2.5 w-2.5 rounded-full" />
                    <span>
                      Remote WAN: {bandwidth?.remote_sessions ?? 0} ({remotePct}%) ·{" "}
                      {formatGB(bandwidth?.estimated_remote_gb)}
                    </span>
                  </div>
                </div>
                <div className="bg-secondary flex h-3 w-full overflow-hidden rounded-full">
                  {localPct > 0 && (
                    <div
                      className="bg-success h-full transition-all"
                      style={{ width: `${localPct}%` }}
                      title={`Local: ${localPct}%`}
                    />
                  )}
                  {remotePct > 0 && (
                    <div
                      className="bg-info h-full transition-all"
                      style={{ width: `${remotePct}%` }}
                      title={`Remote: ${remotePct}%`}
                    />
                  )}
                </div>
              </div>
            )}

            {bwMembers.length === 0 ? (
              <EmptyPanel
                icon={Wifi}
                title="No per-member bandwidth data yet"
                description="Once Bin members complete playback sessions with stream location or bitrate telemetry, their Local vs. Remote breakdown will appear here."
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Member</TableHead>
                    <TableHead className="text-end">Local</TableHead>
                    <TableHead className="text-end">Remote</TableHead>
                    <TableHead className="text-end">Est. Local GB</TableHead>
                    <TableHead className="text-end">Est. Remote GB</TableHead>
                    <TableHead className="text-end">Avg Remote Mbps</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bwMembers.map((row) => (
                    <TableRow key={row.user_id}>
                      <TableCell>
                        <div className="font-semibold">{row.username}</div>
                        {row.sub_group_name && (
                          <div className="text-muted-foreground text-xs">{row.sub_group_name}</div>
                        )}
                      </TableCell>
                      <TableCell className="text-end tabular-nums">
                        <Badge variant={row.local_sessions > 0 ? "success" : "outline"}>
                          {row.local_sessions}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-end tabular-nums">
                        <Badge variant={row.remote_sessions > 0 ? "info" : "outline"}>
                          {row.remote_sessions}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-end text-xs font-medium tabular-nums">
                        {formatGB(row.local_gb)}
                      </TableCell>
                      <TableCell className="text-end text-xs font-semibold tabular-nums">
                        {formatGB(row.remote_gb)}
                      </TableCell>
                      <TableCell className="text-end text-xs tabular-nums">
                        {formatMbps(row.avg_remote_mbps)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      </div>

      {/* #1 Drop-Off, Buffering & Rewatch Analytics */}
      <div className="space-y-4">
        <div>
          <h2 className="flex items-center gap-2 text-base font-semibold">
            <TrendingDown className="text-warning-label h-4 w-4" />
            Drop-Off, Buffering &amp; Rewatch Analytics
          </h2>
          <p className="text-muted-foreground text-xs">
            Spot titles abandoned early, detect buffering &amp; heavy-pause friction, and see what
            your Bin loves rewatching.
          </p>
        </div>

        {/* KPI Pills */}
        <div className="grid gap-4 sm:grid-cols-3">
          <KpiCard
            label="Early Drop-Offs (<20%)"
            value={dropOff?.early_drop_off_count ?? 0}
            icon={TrendingDown}
            subtext={
              dropOff && dropOff.early_drop_off_rate > 0
                ? `${Math.round(dropOff.early_drop_off_rate)}% of playback sessions stopped under 20%`
                : "No unusual early drop-offs detected"
            }
          />

          <KpiCard
            label="Buffering Events"
            value={dropOff?.buffering_events_count ?? 0}
            icon={AlertTriangle}
            subtext={
              (dropOff?.buffering_events_count ?? 0) === 0
                ? "Smooth playback — zero buffering spikes flagged"
                : `${bufferingHotspots.length} client/member hotspot${bufferingHotspots.length === 1 ? "" : "s"} identified`
            }
          />

          <KpiCard
            label="Total Paused Time"
            value={formatMinutes(dropOff?.total_paused_minutes)}
            icon={Pause}
            subtext="Cumulative pause duration across recorded sessions"
          />
        </div>

        {/* Early Drop-Off Titles Table */}
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <TrendingDown className="text-warning-label h-4 w-4" />
              Early Drop-Off Titles
              {dropOffTitles.length > 0 && (
                <Badge variant="warning" className="tabular-nums">
                  {dropOffTitles.length}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Titles frequently abandoned before 20% completion — can signal bad encodes, subtitle
              friction, or slow remote starts.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {dropOffTitles.length === 0 ? (
              <div className="border-success/25 bg-success/8 flex flex-col items-center justify-center gap-2.5 rounded-xl border px-6 py-8 text-center">
                <div className="bg-success/15 text-success-label flex h-9 w-9 items-center justify-center rounded-xl">
                  <CheckCircle2 className="h-5 w-5" />
                </div>
                <div className="max-w-md space-y-1">
                  <p className="text-sm font-semibold">No early drop-off problem titles</p>
                  <p className="text-muted-foreground text-xs">
                    Bin members are finishing the titles they start without unusual early quits.
                  </p>
                </div>
              </div>
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Title</TableHead>
                    <TableHead className="text-end">Early Drops</TableHead>
                    <TableHead className="min-w-[160px]">Avg Completion</TableHead>
                    <TableHead className="text-end">Buffering</TableHead>
                    <TableHead>Clients</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {dropOffTitles.map((row, idx) => {
                    const compPct = Math.min(100, Math.max(0, Math.round(row.avg_completion_pct)));
                    const dropRate = pct(row.early_stops, row.total_plays);
                    const sampleClients = row.sample_clients ?? [];
                    return (
                      <TableRow key={row.media_item_id || `${row.title}-${idx}`}>
                        <TableCell>
                          <div className="font-semibold">{row.title}</div>
                          <div className="text-muted-foreground mt-0.5 flex items-center gap-1.5 text-xs">
                            <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem] capitalize">
                              {row.media_type || "media"}
                            </Badge>
                            {row.avg_paused_minutes > 0 && (
                              <span className="tabular-nums">
                                avg {formatMinutes(row.avg_paused_minutes)} paused
                              </span>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="text-end whitespace-nowrap tabular-nums">
                          <Badge variant="warning">
                            {row.early_stops} / {row.total_plays} ({dropRate}%)
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <div className="space-y-1">
                            <div className="text-xs font-medium tabular-nums">{compPct}%</div>
                            <Progress
                              value={compPct}
                              indicatorClassName={
                                compPct < 20
                                  ? "bg-destructive"
                                  : compPct < 50
                                    ? "bg-warning"
                                    : "bg-success"
                              }
                            />
                          </div>
                        </TableCell>
                        <TableCell className="text-end tabular-nums">
                          {row.buffering_plays > 0 ? (
                            <Badge variant="dangerSoft">{row.buffering_plays}</Badge>
                          ) : (
                            <span className="text-muted-foreground text-xs">0</span>
                          )}
                        </TableCell>
                        <TableCell className="text-muted-foreground text-xs">
                          {sampleClients.length > 0 ? sampleClients.slice(0, 2).join(", ") : "—"}
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>

        {/* Bottom 2-column grid: Buffering Hotspots + Most Rewatched & Binged */}
        <div className="grid gap-6 xl:grid-cols-2">
          {/* Buffering & Heavy Pause Hotspots */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Flame className="text-destructive-label h-4 w-4" />
                Buffering &amp; Heavy Pause Hotspots
              </CardTitle>
              <CardDescription>
                Member and device combinations experiencing the most buffering or long pauses.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {bufferingHotspots.length === 0 ? (
                <div className="border-success/25 bg-success/8 flex flex-col items-center justify-center gap-2 rounded-xl border px-6 py-8 text-center">
                  <CheckCircle2 className="text-success-label h-5 w-5" />
                  <p className="text-sm font-semibold">No buffering hotspots detected</p>
                  <p className="text-muted-foreground max-w-xs text-xs">
                    Clients across your Bin are streaming cleanly without repeated stalls.
                  </p>
                </div>
              ) : (
                <div className="space-y-3">
                  {bufferingHotspots.map((spot, idx) => (
                    <div
                      key={`${spot.user_id}-${spot.client_name}-${idx}`}
                      className="border-border bg-surface/60 space-y-2 rounded-xl border p-3.5"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-sm font-semibold">{spot.username}</span>
                          <Badge variant="secondary" className="text-[0.68rem]">
                            {spot.client_name || "Unknown Client"}
                          </Badge>
                        </div>
                        {spot.total_paused_minutes > 0 && (
                          <span className="text-muted-foreground text-xs tabular-nums">
                            {formatMinutes(spot.total_paused_minutes)} paused total
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-2 text-xs">
                        {spot.buffering_sessions > 0 && (
                          <Badge variant="dangerSoft" className="tabular-nums">
                            <AlertTriangle className="h-3 w-3" />
                            {spot.buffering_sessions} buffering session
                            {spot.buffering_sessions === 1 ? "" : "s"}
                          </Badge>
                        )}
                        {spot.heavy_pause_sessions > 0 && (
                          <Badge variant="warning" className="tabular-nums">
                            <Pause className="h-3 w-3" />
                            {spot.heavy_pause_sessions} heavy-pause session
                            {spot.heavy_pause_sessions === 1 ? "" : "s"}
                          </Badge>
                        )}
                        {spot.sample_title && (
                          <span className="text-muted-foreground truncate">
                            e.g. <strong className="text-foreground/90">{spot.sample_title}</strong>
                          </span>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          {/* Most Rewatched & Binged */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <Repeat className="text-primary h-4 w-4" />
                Most Rewatched &amp; Binged
              </CardTitle>
              <CardDescription>
                Repeat-play favorites across your Bin, highlighting the top rewatcher for each
                title.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {rewatchTitles.length === 0 ? (
                <EmptyPanel
                  icon={Repeat}
                  title="No rewatched titles in this window"
                  description="When members watch a title multiple times or binge episodes in this period, favorites will surface here."
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Title</TableHead>
                      <TableHead className="text-end">Plays</TableHead>
                      <TableHead>Top Rewatcher</TableHead>
                      <TableHead className="text-end">Watch Time</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {rewatchTitles.map((item, idx) => (
                      <TableRow key={item.media_item_id || `${item.title}-${idx}`}>
                        <TableCell>
                          <div className="font-semibold">{item.title}</div>
                          <div className="text-muted-foreground mt-0.5 flex items-center gap-1.5 text-xs tabular-nums">
                            <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem] capitalize">
                              {item.media_type || "media"}
                            </Badge>
                            <span>
                              {item.unique_viewers} viewer{item.unique_viewers === 1 ? "" : "s"}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="text-end whitespace-nowrap tabular-nums">
                          <Badge variant="info">
                            {item.total_plays} play{item.total_plays === 1 ? "" : "s"}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs">
                          {item.top_rewatcher ? (
                            <div className="flex flex-wrap items-center gap-1">
                              <span className="font-semibold">{item.top_rewatcher}</span>
                              {item.top_rewatcher_plays > 0 ? (
                                <span className="text-muted-foreground tabular-nums">
                                  ({item.top_rewatcher_plays}x)
                                </span>
                              ) : null}
                            </div>
                          ) : (
                            <span className="text-muted-foreground">—</span>
                          )}
                        </TableCell>
                        <TableCell className="text-end text-xs font-medium whitespace-nowrap tabular-nums">
                          {formatMinutes(item.total_watch_minutes)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}
