import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  Globe,
  HardDrive,
  Home,
  Pause,
  RefreshCw,
  Search,
  ShieldAlert,
  TrendingDown,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { api, getErrorMessage } from "@/api";
import { EmptyPanel, ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
  formatMB,
  formatMinutes,
  formatRelativeTime,
} from "@/lib/format";
import { cn } from "@/lib/utils";
import { deviceCategoryMeta } from "@/surfaces/bin/BinDevicesPanel";
import type {
  InsightsRange,
  BinActivityEntry,
  BinActivityView,
  BinMemberProfileOption,
  BinMemberView,
} from "@/types";

interface BinInsightsActivityPanelProps {
  binId: string;
  range: InsightsRange;
  members: BinMemberView[];
  selectedUserId: number;
  onSelectUserId: (userId: number) => void;
}

function methodBadgeMeta(method: string | undefined) {
  switch ((method || "").toLowerCase()) {
    case "transcode":
      return { label: "Transcode", variant: "warning" as const };
    case "remux":
    case "direct_stream":
      return { label: "Remux", variant: "info" as const };
    default:
      return { label: "Direct", variant: "success" as const };
  }
}

function formatTranscodeReason(reason: string): string {
  return reason
    .replaceAll("_", " ")
    .replace(/\b\w/g, (c) => c.toUpperCase());
}

function isEntryKilled(entry: BinActivityEntry): boolean {
  return (
    Boolean(entry.kill_reason?.trim()) ||
    (entry.end_reason || "").toLowerCase() === "terminated"
  );
}

function isEntryDroppedEarly(entry: BinActivityEntry): boolean {
  if (entry.is_live || entry.completed || isEntryKilled(entry)) return false;
  if (entry.duration_minutes > 0 && entry.completion_percent < 20) return true;
  const end = (entry.end_reason || "").toLowerCase();
  return end === "buffering" || end === "error" || end === "dropped";
}

function outcomeBadge(entry: BinActivityEntry) {
  if (entry.is_live) {
    return {
      variant: "info" as const,
      icon: Activity,
      label: "Live Now",
    };
  }
  if (isEntryKilled(entry)) {
    return {
      variant: "dangerSoft" as const,
      icon: ShieldAlert,
      label: "Killed",
    };
  }
  if (entry.completed) {
    return {
      variant: "success" as const,
      icon: CheckCircle2,
      label: "Completed",
    };
  }
  if (isEntryDroppedEarly(entry)) {
    return {
      variant: "warning" as const,
      icon: TrendingDown,
      label: "Dropped",
    };
  }
  const end = (entry.end_reason || "").trim();
  return {
    variant: "secondary" as const,
    icon: Clock,
    label: end ? formatTranscodeReason(end) : "Stopped",
  };
}

export function BinInsightsActivityPanel({
  binId,
  range,
  members,
  selectedUserId,
  onSelectUserId,
}: BinInsightsActivityPanelProps) {
  const [profileName, setProfileName] = useState("");
  const [binProfiles, setBinProfiles] = useState<BinMemberProfileOption[]>([]);
  const [profilesLoadedForBinId, setProfilesLoadedForBinId] = useState<string | null>(null);
  const [method, setMethod] = useState<"" | "direct" | "remux" | "transcode">("");
  const [location, setLocation] = useState<"" | "local" | "remote">("");
  const [outcome, setOutcome] = useState<"" | "completed" | "dropped" | "terminated">("");
  const [searchText, setSearchText] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");

  const [activity, setActivity] = useState<BinActivityView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const requestIdRef = useRef(0);
  const profilesRequestIdRef = useRef(0);
  const prevBinIdRef = useRef(binId);
  const activityRef = useRef<BinActivityView | null>(null);
  activityRef.current = activity;

  useEffect(() => {
    const reqId = ++profilesRequestIdRef.current;
    setBinProfiles([]);
    setProfilesLoadedForBinId(null);
    api
      .listBinMemberProfiles(binId)
      .then((items) => {
        if (reqId !== profilesRequestIdRef.current) return;
        setBinProfiles(items);
        setProfilesLoadedForBinId(binId);
      })
      .catch(() => {
        if (reqId !== profilesRequestIdRef.current) return;
        setBinProfiles([]);
        setProfilesLoadedForBinId(binId);
      });
    return () => {
      profilesRequestIdRef.current += 1;
    };
  }, [binId]);

  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQuery(searchText.trim()), 250);
    return () => window.clearTimeout(t);
  }, [searchText]);

  const profileFilterOptions = useMemo(() => {
    const scoped =
      selectedUserId > 0
        ? binProfiles.filter((p) => p.user_id === selectedUserId)
        : binProfiles;

    const byName = new Map<
      string,
      { name: string; usernames: Set<string>; isChild: boolean; rating?: string | null }
    >();

    for (const p of scoped) {
      const name = p.profile_name?.trim();
      if (!name) continue;
      let entry = byName.get(name);
      if (!entry) {
        entry = {
          name,
          usernames: new Set<string>(),
          isChild: p.is_child,
          rating: p.max_content_rating,
        };
        byName.set(name, entry);
      }
      if (p.username?.trim()) entry.usernames.add(p.username.trim());
      if (p.is_child) entry.isChild = true;
      if (!entry.rating && p.max_content_rating) entry.rating = p.max_content_rating;
    }

    for (const item of activity?.items ?? []) {
      if (selectedUserId > 0 && item.user_id !== selectedUserId) continue;
      const name = item.profile_name?.trim();
      if (!name || byName.has(name)) continue;
      byName.set(name, {
        name,
        usernames: new Set(item.username ? [item.username] : []),
        isChild: false,
      });
    }

    return Array.from(byName.values())
      .map((entry) => {
        const users = Array.from(entry.usernames);
        let label = entry.name;
        if (selectedUserId > 0) {
          if (entry.rating) label = `${entry.name} (${entry.rating})`;
          else if (entry.isChild) label = `${entry.name} (Restricted)`;
        } else if (users.length === 1 && users[0].toLowerCase() !== entry.name.toLowerCase()) {
          label = `${entry.name} (${users[0]})`;
        } else if (users.length > 1) {
          label = `${entry.name} (${users.length} members)`;
        }
        return { value: entry.name, label };
      })
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [binProfiles, selectedUserId, activity?.items]);

  // Clear profile filter if the newly chosen member doesn't have that profile
  useEffect(() => {
    if (!profileName || selectedUserId <= 0) return;
    if (profilesLoadedForBinId !== binId) return;
    const memberProfiles = binProfiles.filter((p) => p.user_id === selectedUserId);
    if (
      memberProfiles.length > 0 &&
      !memberProfiles.some((p) => p.profile_name?.trim() === profileName)
    ) {
      setProfileName("");
    }
  }, [selectedUserId, profileName, binProfiles, profilesLoadedForBinId, binId]);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const res = await api.getBinActivity(binId, {
          range,
          user_id: selectedUserId > 0 ? selectedUserId : undefined,
          profile_name: profileName || undefined,
          method: method || undefined,
          location: location || undefined,
          outcome: outcome || undefined,
          q: debouncedQuery || undefined,
          limit: 200,
        });
        if (reqId !== requestIdRef.current) return;
        setActivity(res);
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load Bin playback activity."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [binId, range, selectedUserId, profileName, method, location, outcome, debouncedQuery],
  );

  useEffect(() => {
    const binChanged = prevBinIdRef.current !== binId;
    prevBinIdRef.current = binId;
    if (binChanged) {
      setActivity(null);
      setError(null);
      if (profileName !== "") {
        setProfileName("");
        return;
      }
    }
    void load(!binChanged && activityRef.current !== null);
    return () => {
      requestIdRef.current += 1;
    };
  }, [binId, load, profileName]);

  const items = activity?.items ?? [];
  const totalMatched = activity?.total_matched ?? items.length;
  const hasActiveFilters =
    selectedUserId > 0 ||
    profileName !== "" ||
    method !== "" ||
    location !== "" ||
    outcome !== "" ||
    searchText.trim() !== "";

  function clearFilters() {
    onSelectUserId(0);
    setProfileName("");
    setMethod("");
    setLocation("");
    setOutcome("");
    setSearchText("");
    setDebouncedQuery("");
  }

  return (
    <Card>
      <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <CardTitle className="flex items-center gap-2">
            <Activity className="text-muted-foreground h-4 w-4" />
            Full Member Activity Log
            {activity && (
              <Badge variant="outline" className="tabular-nums">
                {items.length}
                {totalMatched > items.length ? ` of ${totalMatched}` : ""} session
                {totalMatched === 1 ? "" : "s"}
              </Badge>
            )}
            {activity?.incomplete && (
              <Badge
                variant="warning"
                title={
                  activity.incomplete_reason ||
                  "Some playback history could not be loaded for this range."
                }
              >
                <AlertTriangle className="h-3 w-3" />
                Partial Data
              </Badge>
            )}
          </CardTitle>
          <CardDescription>
            Play-by-play history across all Bin members with completion progress, codec &amp;
            transcode reasons, local/remote network usage, and kill details.
          </CardDescription>
        </div>

        <div className="flex items-center gap-2">
          {hasActiveFilters && (
            <Button size="sm" variant="ghost" onClick={clearFilters}>
              <X className="h-3.5 w-3.5" />
              Clear Filters
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={loading || refreshing}
            onClick={() => void load(true)}
          >
            <RefreshCw className={cn("h-3.5 w-3.5", refreshing && "animate-spin")} />
            Refresh
          </Button>
        </div>
      </CardHeader>

      <CardContent className="space-y-4">
        {activity?.incomplete && (
          <div
            role="status"
            className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-2.5 text-xs"
          >
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <div className="min-w-0 leading-relaxed">
              <span className="font-semibold">Incomplete activity log:</span>{" "}
              {activity.incomplete_reason ||
                "Some playback history was unavailable or truncated for this range."}
            </div>
          </div>
        )}

        {/* Filter Bar — strictly flex flex-col gap-1.5 for every Label + Select/Input */}
        <div className="border-border bg-surface/50 grid gap-3 rounded-xl border p-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-7">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="act-member" className="text-xs">
              Member
            </Label>
            <Select
              value={selectedUserId > 0 ? String(selectedUserId) : "all"}
              onValueChange={(v) => onSelectUserId(v === "all" ? 0 : Number(v))}
            >
              <SelectTrigger id="act-member">
                <SelectValue placeholder="All Members" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All Members</SelectItem>
                {members.map((m) => (
                  <SelectItem key={m.id} value={String(m.id)}>
                    {m.username}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="act-profile" className="text-xs">
              Profile
            </Label>
            <Select
              value={profileName || "__all__"}
              onValueChange={(v) => setProfileName(v === "__all__" ? "" : v)}
            >
              <SelectTrigger id="act-profile">
                <SelectValue placeholder="All Profiles" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="__all__">All Profiles</SelectItem>
                {profileName &&
                  !profileFilterOptions.some((opt) => opt.value === profileName) && (
                    <SelectItem value={profileName}>{profileName}</SelectItem>
                  )}
                {profileFilterOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="act-method" className="text-xs">
              Play Method
            </Label>
            <Select
              value={method || "all"}
              onValueChange={(v) =>
                setMethod(v === "all" ? "" : (v as "direct" | "remux" | "transcode"))
              }
            >
              <SelectTrigger id="act-method">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All Methods</SelectItem>
                <SelectItem value="direct">Direct Play</SelectItem>
                <SelectItem value="remux">Remux</SelectItem>
                <SelectItem value="transcode">Transcode</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="act-location" className="text-xs">
              Network
            </Label>
            <Select
              value={location || "all"}
              onValueChange={(v) =>
                setLocation(v === "all" ? "" : (v as "local" | "remote"))
              }
            >
              <SelectTrigger id="act-location">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All Networks</SelectItem>
                <SelectItem value="local">Local LAN</SelectItem>
                <SelectItem value="remote">Remote WAN</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="act-outcome" className="text-xs">
              Outcome
            </Label>
            <Select
              value={outcome || "all"}
              onValueChange={(v) =>
                setOutcome(v === "all" ? "" : (v as "completed" | "dropped" | "terminated"))
              }
            >
              <SelectTrigger id="act-outcome">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All Outcomes</SelectItem>
                <SelectItem value="completed">Completed</SelectItem>
                <SelectItem value="dropped">Dropped (&lt;20%)</SelectItem>
                <SelectItem value="terminated">Terminated / Killed</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1.5 xl:col-span-2">
            <Label htmlFor="act-search" className="text-xs">
              Search
            </Label>
            <div className="relative">
              <Search className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2" />
              <Input
                id="act-search"
                value={searchText}
                onChange={(e) => setSearchText(e.target.value)}
                placeholder="Title, client, IP, or library..."
                className="ps-8"
              />
            </div>
          </div>
        </div>

        {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

        {loading && !activity ? (
          <LoadingView label="Loading member playback activity..." />
        ) : items.length === 0 ? (
          <EmptyPanel
            icon={Activity}
            title={
              hasActiveFilters
                ? "No playback sessions match your filters"
                : "No playback activity in this period"
            }
            description={
              hasActiveFilters
                ? "Try widening your time range or clearing one of the filters above."
                : "Once Bin members stream content, detailed session telemetry will appear here."
            }
            action={
              hasActiveFilters ? (
                <Button size="sm" variant="outline" onClick={clearFilters}>
                  Reset Filters
                </Button>
              ) : undefined
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Member</TableHead>
                <TableHead>Title &amp; Library</TableHead>
                <TableHead>Started</TableHead>
                <TableHead className="min-w-[165px]">Progress</TableHead>
                <TableHead>Stream</TableHead>
                <TableHead>Network &amp; Client</TableHead>
                <TableHead>Status</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((entry, idx) => {
                const methodMeta = methodBadgeMeta(entry.play_method);
                const statusMeta = outcomeBadge(entry);
                const StatusIcon = statusMeta.icon;
                const killed = isEntryKilled(entry);
                const dropped = isEntryDroppedEarly(entry);
                const pctComplete = Math.min(
                  100,
                  Math.max(0, Math.round(entry.completion_percent || 0)),
                );
                const reasons = (entry.adaptation_reasons ?? []).filter(Boolean);
                const loc = (entry.stream_location || "").toLowerCase();
                const displayRes = entry.target_resolution || entry.source_resolution || "";
                const catMeta = deviceCategoryMeta(entry.device_category);
                const CatIcon = catMeta?.icon;
                const rawClient =
                  entry.client_name || entry.device_platform || "Unknown Client";
                const nickname = entry.device_nickname?.trim() || "";

                return (
                  <TableRow key={entry.session_id || `${entry.user_id}-${entry.started_at}-${idx}`}>
                    <TableCell className="align-top">
                      <div className="font-semibold">{entry.username || `User #${entry.user_id}`}</div>
                      <div className="text-muted-foreground text-xs">
                        {[entry.profile_name, entry.sub_group_name].filter(Boolean).join(" · ") || "—"}
                      </div>
                    </TableCell>

                    <TableCell className="max-w-[240px] align-top">
                      <div className="truncate font-medium" title={entry.title}>
                        {entry.title || "Untitled"}
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[0.7rem]">
                        {entry.media_type && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem] capitalize">
                            {entry.media_type}
                          </Badge>
                        )}
                        {entry.library_name && (
                          <span className="text-muted-foreground truncate">
                            {entry.library_name}
                          </span>
                        )}
                      </div>
                    </TableCell>

                    <TableCell className="align-top whitespace-nowrap">
                      <div
                        className="text-xs font-medium tabular-nums"
                        title={formatDateTime(entry.started_at)}
                      >
                        {formatRelativeTime(entry.started_at)}
                      </div>
                      <div className="text-muted-foreground text-[0.68rem] tabular-nums">
                        {formatDateTime(entry.started_at)}
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="space-y-1.5">
                        <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
                          <span className="font-medium">
                            {formatMinutes(entry.watched_minutes)}
                            {entry.duration_minutes > 0 ? (
                              <span className="text-muted-foreground font-normal">
                                {" "}
                                / {formatMinutes(entry.duration_minutes)}
                              </span>
                            ) : null}
                          </span>
                          <span className="text-muted-foreground text-[0.7rem]">
                            {pctComplete}%
                          </span>
                        </div>
                        <Progress
                          value={pctComplete}
                          indicatorClassName={
                            killed
                              ? "bg-destructive"
                              : entry.completed
                                ? "bg-success"
                                : dropped
                                  ? "bg-warning"
                                  : "bg-chart-1"
                          }
                        />
                        {entry.paused_minutes > 0 && (
                          <div className="text-muted-foreground inline-flex items-center gap-1 text-[0.68rem] tabular-nums">
                            <Pause className="h-2.5 w-2.5" />
                            {formatMinutes(entry.paused_minutes)} paused
                          </div>
                        )}
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="flex flex-wrap items-center gap-1">
                        <Badge variant={methodMeta.variant}>{methodMeta.label}</Badge>
                        {displayRes && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                            {displayRes}
                          </Badge>
                        )}
                        {entry.source_video_codec && (
                          <Badge
                            variant="secondary"
                            className="px-1.5 py-0 font-mono text-[0.65rem] uppercase"
                          >
                            {entry.source_video_codec}
                          </Badge>
                        )}
                      </div>
                      {reasons.length > 0 && (
                        <div className="mt-1 flex flex-wrap gap-1">
                          {reasons.slice(0, 2).map((r) => (
                            <Badge
                              key={r}
                              variant="outline"
                              className="border-warning/35 text-warning-label px-1.5 py-0 text-[0.625rem]"
                            >
                              {formatTranscodeReason(r)}
                            </Badge>
                          ))}
                          {reasons.length > 2 && (
                            <span className="text-muted-foreground text-[0.65rem]">
                              +{reasons.length - 2}
                            </span>
                          )}
                        </div>
                      )}
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="flex flex-wrap items-center gap-1.5">
                        {loc === "local" ? (
                          <Badge variant="success" className="px-1.5 py-0 text-[0.65rem]">
                            <Home className="h-2.5 w-2.5" />
                            Local
                          </Badge>
                        ) : loc === "remote" ? (
                          <Badge variant="info" className="px-1.5 py-0 text-[0.65rem]">
                            <Globe className="h-2.5 w-2.5" />
                            Remote
                          </Badge>
                        ) : null}
                        {catMeta && CatIcon && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                            <CatIcon className="h-2.5 w-2.5" />
                            {catMeta.label}
                          </Badge>
                        )}
                        {entry.estimated_mb > 0 && (
                          <span className="text-muted-foreground inline-flex items-center gap-0.5 text-[0.7rem] tabular-nums">
                            <HardDrive className="h-2.5 w-2.5" />
                            {formatMB(entry.estimated_mb)}
                          </span>
                        )}
                      </div>
                      {nickname ? (
                        <>
                          <div className="mt-1 text-xs font-semibold" title={rawClient}>
                            {nickname}
                          </div>
                          <div className="text-muted-foreground text-[0.68rem]">
                            {rawClient}
                          </div>
                        </>
                      ) : (
                        <div className="mt-1 text-xs font-medium">{rawClient}</div>
                      )}
                      {entry.client_ip && (
                        <code className="text-muted-foreground font-mono text-[0.68rem]">
                          {entry.client_ip}
                        </code>
                      )}
                    </TableCell>

                    <TableCell className="max-w-[200px] align-top">
                      <Badge
                        variant={statusMeta.variant}
                        title={entry.kill_reason || entry.end_reason || undefined}
                      >
                        <StatusIcon className="h-3 w-3" />
                        {statusMeta.label}
                      </Badge>
                      {entry.kill_reason && (
                        <div
                          className="text-destructive-label mt-1 line-clamp-2 text-[0.7rem] leading-snug"
                          title={entry.kill_reason}
                        >
                          {entry.kill_reason}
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
  );
}
