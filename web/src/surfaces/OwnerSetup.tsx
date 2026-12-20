import {
  Activity,
  AlertTriangle,
  ArrowRight,
  BookmarkPlus,
  BookOpen,
  Boxes,
  CheckCircle2,
  EyeOff,
  FileClock,
  Film,
  Flame,
  Layers,
  LayoutTemplate,
  Loader2,
  Pencil,
  Plus,
  Radar,
  RefreshCw,
  Search,
  Shield,
  Trash2,
  TrendingUp,
  Tv,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import {
  ConfirmActionDialog,
  EmptyPanel,
  ErrorBanner,
  KpiCard,
  LoadingView,
} from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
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
  formatAuditDetail,
  formatBudgetMode,
  formatDateTime,
  formatEvictionPolicy,
  formatLimit,
  formatRelativeTime,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { BinDialog } from "@/surfaces/BinDialog";
import { BinTemplateDialog } from "@/surfaces/BinTemplateDialog";
import { OwnerHealthPanel } from "@/surfaces/OwnerHealthPanel";
import { OwnerTerminologyPanel } from "@/surfaces/OwnerTerminologyPanel";
import type {
  AuditEntry,
  CrossBinDemandItem,
  MaintenanceNoticeView,
  OwnerOverview,
  BinSummary,
  BinTemplate,
  BinUpgradeRadarRow,
  ServiceHealthSummary,
  SupportReport,
} from "@/types";

function formatDemandMediaType(raw: string | undefined): { label: string; isSeries: boolean } {
  const lower = (raw ?? "").trim().toLowerCase();
  if (lower === "series" || lower === "tv" || lower === "show") {
    return { label: "Series", isSeries: true };
  }
  if (lower === "movie" || lower === "film") {
    return { label: "Movie", isSeries: false };
  }
  return {
    label: lower ? lower.charAt(0).toUpperCase() + lower.slice(1) : "Title",
    isSeries: false,
  };
}

function radarStatusMeta(status: BinUpgradeRadarRow["status"]) {
  switch (status) {
    case "hot":
      return { variant: "dangerSoft" as const, icon: Flame, label: "Upgrade Ready" };
    case "warm":
      return { variant: "warning" as const, icon: AlertTriangle, label: "Watch Closely" };
    case "healthy":
    default:
      return { variant: "success" as const, icon: CheckCircle2, label: "Healthy" };
  }
}

type OwnerBinsTab = "bins" | "radar" | "templates" | "health" | "terminology";

interface OwnerSetupProps {
  section: "bins" | "audit";
  initialTab?: OwnerBinsTab;
  onConsumeInitialTab?: () => void;
  onManageBin: (binId: string) => void;
  onBinsMutated: () => Promise<void> | void;
}

export function OwnerSetup({
  section,
  initialTab,
  onConsumeInitialTab,
  onManageBin,
  onBinsMutated,
}: OwnerSetupProps) {
  const { terms, preset } = useTerms();
  const { hasCap, setCapabilities } = useServerCapabilities();
  const canRequestsModerate = hasCap("requests_moderate");
  const [overview, setOverview] = useState<OwnerOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingBin, setEditingBin] = useState<BinSummary | null>(null);
  const [preloadTemplate, setPreloadTemplate] = useState<BinTemplate | null>(null);
  const [deletingBin, setDeletingBin] = useState<BinSummary | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  const [templateDialogOpen, setTemplateDialogOpen] = useState(false);
  const [editingTemplate, setEditingTemplate] = useState<BinTemplate | null>(null);
  const [deletingTemplate, setDeletingTemplate] = useState<BinTemplate | null>(null);
  const [deleteTemplateBusy, setDeleteTemplateBusy] = useState(false);

  const [activeTab, setActiveTab] = useState<OwnerBinsTab>(initialTab ?? "bins");

  useEffect(() => {
    if (initialTab) {
      setActiveTab(initialTab);
      onConsumeInitialTab?.();
    }
  }, [initialTab, onConsumeInitialTab]);

  useEffect(() => {
    if (!canRequestsModerate && activeTab === "radar") {
      setActiveTab("bins");
    }
  }, [canRequestsModerate, activeTab]);
  const [health, setHealth] = useState<ServiceHealthSummary | null>(null);
  const [notices, setNotices] = useState<MaintenanceNoticeView[]>([]);
  const [supportReports, setSupportReports] = useState<SupportReport[]>([]);
  const [auditSearch, setAuditSearch] = useState("");
  const [demandFilter, setDemandFilter] = useState<"multi" | "all">("multi");
  const [approvingDemandKey, setApprovingDemandKey] = useState<string | null>(null);
  const requestIdRef = useRef(0);

  const load = useCallback(async (quiet = false) => {
    const reqId = ++requestIdRef.current;
    if (quiet) setRefreshing(true);
    else setLoading(true);
    setError(null);
    try {
      const [data, healthRes, noticesRes, reportsRes] = await Promise.all([
        api.getOwnerOverview(),
        api.getOwnerHealth().catch(() => null),
        api.listOwnerMaintenanceNotices().catch(() => [] as MaintenanceNoticeView[]),
        api.listOwnerSupportReports().catch(() => [] as SupportReport[]),
      ]);
      if (reqId !== requestIdRef.current) return;
      setOverview(data);
      setHealth(healthRes);
      if (healthRes?.server_capabilities?.checked) {
        setCapabilities(healthRes.server_capabilities);
      }
      setNotices(noticesRes);
      setSupportReports(reportsRes);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, "Failed to load Owner Setup."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, []);

  useEffect(() => {
    void load(false);
    return () => {
      requestIdRef.current += 1;
    };
  }, [load]);

  const bins = useMemo(() => overview?.bins ?? [], [overview?.bins]);
  const binTemplates = useMemo(() => overview?.bin_templates ?? [], [overview?.bin_templates]);
  const topLevelGroups = useMemo(
    () => overview?.top_level_groups ?? [],
    [overview?.top_level_groups],
  );
  const candidateUsers = useMemo(
    () => overview?.candidate_users ?? [],
    [overview?.candidate_users],
  );
  const recentAudit = useMemo(() => overview?.recent_audit ?? [], [overview?.recent_audit]);
  const upgradeRadar = useMemo(() => overview?.upgrade_radar ?? [], [overview?.upgrade_radar]);
  const demandRadar = useMemo(() => overview?.demand_radar ?? [], [overview?.demand_radar]);
  const multiBinDemand = useMemo(
    () => demandRadar.filter((item) => item.bin_count >= 2),
    [demandRadar],
  );
  const visibleDemand = demandFilter === "multi" ? multiBinDemand : demandRadar;

  const usedGroupIds = useMemo(
    () => new Set(bins.map((p) => p.access_group_id)),
    [bins],
  );

  const binNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const p of bins) map.set(p.id, p.name);
    return map;
  }, [bins]);

  const templateNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const t of binTemplates) map.set(t.id, t.name);
    return map;
  }, [binTemplates]);

  const userById = useMemo(() => {
    const map = new Map<number, string>();
    for (const u of candidateUsers) map.set(Number(u.id), u.username);
    return map;
  }, [candidateUsers]);

  const totals = useMemo(() => {
    let members = 0;
    let subBins = 0;
    for (const p of bins) {
      members += p.member_count;
      subBins += p.sub_bin_count;
    }
    return { members, subBins };
  }, [bins]);

  const resolveAuditBinLabel = useCallback(
    (entry: AuditEntry) =>
      entry.bin_name ||
      (entry.bin_id === "owner"
        ? "Owner / Templates"
        : binNameById.get(entry.bin_id) || `Deleted ${terms.group_singular}`),
    [binNameById, terms.group_singular],
  );

  const filteredAudit = useMemo(() => {
    const q = auditSearch.trim().toLowerCase();
    if (!q) return recentAudit;
    return recentAudit.filter((entry) => {
      const binName = resolveAuditBinLabel(entry);
      const formattedDetail = formatAuditDetail(entry.detail);
      return (
        entry.actor_username.toLowerCase().includes(q) ||
        entry.action.toLowerCase().includes(q) ||
        entry.target.toLowerCase().includes(q) ||
        entry.detail.toLowerCase().includes(q) ||
        formattedDetail.toLowerCase().includes(q) ||
        binName.toLowerCase().includes(q)
      );
    });
  }, [recentAudit, auditSearch, resolveAuditBinLabel]);

  function openCreateBin(tpl: BinTemplate | null = null) {
    setEditingBin(null);
    setPreloadTemplate(tpl);
    setDialogOpen(true);
  }

  async function handleConfirmDelete() {
    if (!deletingBin) return;
    setDeleteBusy(true);
    try {
      await api.deleteBin(deletingBin.id);
      toast.success(
        `Deleted ${terms.group_singular} "${deletingBin.name}". Core Access Group and accounts are untouched.`,
      );
      setDeletingBin(null);
      await Promise.all([load(true), onBinsMutated()]);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to delete ${terms.group_singular}.`));
    } finally {
      setDeleteBusy(false);
    }
  }

  async function handleConfirmDeleteTemplate() {
    if (!deletingTemplate) return;
    setDeleteTemplateBusy(true);
    try {
      await api.deleteBinTemplate(deletingTemplate.id);
      toast.success(`Deleted template "${deletingTemplate.name}".`);
      setDeletingTemplate(null);
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete template."));
    } finally {
      setDeleteTemplateBusy(false);
    }
  }

  async function handleApproveCrossBinDemand(item: CrossBinDemandItem) {
    const requestIds = (item.pending_request_ids ?? []).filter(Boolean);
    if (requestIds.length === 0) return;
    setApprovingDemandKey(item.key);
    try {
      const res = await api.approveCrossBinDemand(requestIds);
      const approved = res.approved ?? 0;
      const failed = res.failed ?? 0;
      if (failed > 0 && approved > 0) {
        toast.warning(
          `Approved ${approved} request${approved === 1 ? "" : "s"} for "${item.title}", but ${failed} failed${res.errors?.[0] ? `: ${res.errors[0]}` : "."}`,
        );
      } else if (failed > 0) {
        toast.error(res.errors?.[0] || `Failed to approve requests for "${item.title}".`);
      } else {
        toast.success(
          `Approved ${approved} pending request${approved === 1 ? "" : "s"} for "${item.title}" across ${item.bin_count} ${item.bin_count === 1 ? terms.group_singular : terms.group_plural}.`,
        );
      }
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to approve requests for "${item.title}".`));
    } finally {
      setApprovingDemandKey(null);
    }
  }

  if (loading && !overview) {
    return <LoadingView label="Loading Owner Setup..." />;
  }

  if (section === "audit") {
    return (
      <div className="space-y-6">
        <PageHeader
          title="Delegated Audit"
          subtitle={`Every administrative action taken by server owners and delegated ${terms.manager_role} accounts across all ${terms.group_plural}.`}
          actions={
            <Button variant="outline" onClick={() => void load(true)} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
          }
        />

        {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle>Recent Activity</CardTitle>
              <CardDescription>
                Showing {filteredAudit.length} of {recentAudit.length} recorded events.
              </CardDescription>
            </div>
            <div className="relative w-full sm:w-72">
              <Search className="text-muted-foreground pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2" />
              <Input
                value={auditSearch}
                onChange={(e) => setAuditSearch(e.target.value)}
                placeholder="Filter by actor, action, target..."
                className="ps-9"
              />
            </div>
          </CardHeader>
          <CardContent>
            {filteredAudit.length === 0 ? (
              <EmptyPanel
                icon={FileClock}
                title="No audit events found"
                description={
                  recentAudit.length === 0
                    ? "Delegated actions performed inside Silo Bins will appear here."
                    : "No audit entries match your search filter."
                }
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>When</TableHead>
                    <TableHead>Actor</TableHead>
                    <TableHead>Action</TableHead>
                    <TableHead>{terms.group_singular}</TableHead>
                    <TableHead>Target</TableHead>
                    <TableHead>Details</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredAudit.map((entry) => (
                    <TableRow key={entry.id}>
                      <TableCell
                        className="text-muted-foreground whitespace-nowrap text-xs tabular-nums"
                        title={formatDateTime(entry.timestamp)}
                      >
                        {formatRelativeTime(entry.timestamp)}
                      </TableCell>
                      <TableCell className="font-medium">{entry.actor_username || "system"}</TableCell>
                      <TableCell>
                        <Badge variant="secondary" className="font-mono text-[0.7rem]">
                          {entry.action}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-muted-foreground text-xs">
                        {resolveAuditBinLabel(entry)}
                      </TableCell>
                      <TableCell className="font-medium">{entry.target || "—"}</TableCell>
                      <TableCell className="text-muted-foreground max-w-md text-xs">
                        {formatAuditDetail(entry.detail)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      </div>
    );
  }

  const multiBinDemandCount = multiBinDemand.length;
  const ownerTabs: SegmentedTabItem<OwnerBinsTab>[] = [
    {
      value: "bins",
      label: `Configured ${terms.group_plural}`,
      icon: Layers,
      badge: bins.length,
    },
  ];
  if (canRequestsModerate) {
    ownerTabs.push({
      value: "radar",
      label: "Demand & Capacity Radar",
      icon: Radar,
      badge: multiBinDemandCount > 0 ? multiBinDemandCount : demandRadar.length,
      badgeVariant: multiBinDemandCount > 0 ? "primary" : "default",
    });
  }
  ownerTabs.push(
    {
      value: "templates",
      label: "Templates",
      icon: LayoutTemplate,
      badge: binTemplates.length,
    },
    {
      value: "health",
      label: "Service Health & Notices",
      icon: Activity,
      badge:
        health && health.overall_status !== "healthy"
          ? "Alert"
          : (health?.active_notice_count ?? 0) + (health?.scheduled_notice_count ?? 0) || undefined,
      badgeVariant:
        health && health.overall_status !== "healthy" ? "warning" : "default",
    },
    {
      value: "terminology",
      label: "Terminology",
      icon: BookOpen,
      badge: preset === "custom" ? "Custom" : undefined,
      badgeVariant: "primary",
    },
  );

  return (
    <div className="space-y-6">
      <PageHeader
        title={terms.group_plural}
        subtitle={`Delegate Silo Access Groups as self-contained ${terms.group_plural} with hard ${terms.capacity.toLowerCase()} limits, ${terms.subgroup_plural}, ${terms.collection_plural.toLowerCase()}, and ${terms.manager_role} roles.`}
        actions={
          <>
            <Button variant="outline" onClick={() => void load(true)} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            <Button onClick={() => openCreateBin(null)}>
              <Plus className="h-4 w-4" />
              Create {terms.group_singular}
            </Button>
          </>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

      {/* KPI Cards */}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard
          label={`Active ${terms.group_plural}`}
          value={bins.length}
          icon={Boxes}
          subtext={`Top-level Access Groups configured as delegated ${terms.group_plural}`}
        />
        <KpiCard
          label="Delegated Members"
          value={totals.members}
          icon={Users}
          subtext={`Non-admin Silo accounts inside configured ${terms.group_plural}`}
        />
        <KpiCard
          label={`Nested ${terms.subgroup_plural}`}
          value={totals.subBins}
          icon={Layers}
          subtext="Nested Access Groups managed within parent ceilings"
        />
        <KpiCard
          label="Eligible Groups"
          value={topLevelGroups.length}
          icon={Shield}
          subtext={`${Math.max(0, topLevelGroups.length - bins.length)} unassigned top-level Access Groups`}
        />
      </div>

      {/* Unified Segmented Tabs */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedTabs
          items={ownerTabs}
          value={activeTab}
          onValueChange={setActiveTab}
          ariaLabel={`Owner ${terms.group_plural} sections`}
        />
      </div>

      {/* TAB 1: CONFIGURED GROUPS */}
      {activeTab === "bins" && (
        <Card>
          <CardHeader>
            <CardTitle>Configured {terms.group_plural}</CardTitle>
            <CardDescription>
              Each {terms.group_singular} inherits its library scope, bitrate caps, and
              stream/transcode ceilings from its bound Silo Access Group.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {bins.length === 0 ? (
              <EmptyPanel
                icon={Boxes}
                title={`No ${terms.group_plural} configured yet`}
                description={`Create your first ${terms.group_singular} by binding a top-level Silo Access Group and assigning one or more ${terms.manager_role} accounts.`}
                action={
                  <Button onClick={() => openCreateBin(null)}>
                    <Plus className="h-4 w-4" />
                    Create {terms.group_singular}
                  </Button>
                }
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{terms.group_singular}</TableHead>
                    <TableHead>{terms.capacity}</TableHead>
                    <TableHead>VIP &amp; Eviction</TableHead>
                    <TableHead>Accounts</TableHead>
                    <TableHead>Budget Mode</TableHead>
                    <TableHead>Capabilities</TableHead>
                    <TableHead className="text-end">Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bins.map((bin) => {
                    const mgrNames = (bin.manager_user_ids ?? [])
                      .map((id) => userById.get(id) ?? `#${id}`)
                      .join(", ");
                    const tplName = bin.template_id
                      ? templateNameById.get(bin.template_id)
                      : undefined;
                    return (
                      <TableRow key={bin.id}>
                        <TableCell className="min-w-[200px]">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="font-semibold">{bin.name}</span>
                            {tplName && (
                              <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                                {tplName}
                              </Badge>
                            )}
                            {bin.setup_progress && (
                              <Badge
                                variant={bin.setup_progress.ready ? "success" : "info"}
                                className="px-1.5 py-0 text-[0.65rem] tabular-nums"
                              >
                                {bin.setup_progress.ready
                                  ? "Ready"
                                  : `Setup: ${bin.setup_progress.completed_steps}/${bin.setup_progress.total_steps} complete`}
                              </Badge>
                            )}
                          </div>
                          <div className="text-muted-foreground mt-0.5 text-xs">
                            Group:{" "}
                            <span className="text-foreground/90">
                              {bin.access_group_name || `#${bin.access_group_id}`}
                            </span>
                          </div>
                          {bin.description && (
                            <div className="text-muted-foreground mt-0.5 line-clamp-1 text-xs">
                              {bin.description}
                            </div>
                          )}
                          <div className="text-muted-foreground mt-1 text-[0.7rem]">
                            {terms.manager_role}: {mgrNames || "Admins only"}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <div className="text-xs font-medium tabular-nums">
                            {formatLimit(bin.group_max_streams, "streams")}
                          </div>
                          <div className="text-muted-foreground text-xs tabular-nums">
                            {formatLimit(bin.group_max_transcodes, "transcodes")}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Badge variant="outline" className="tabular-nums">
                              P{bin.stream_priority}
                            </Badge>
                            <span className="text-muted-foreground text-xs">
                              {formatEvictionPolicy(bin.group_eviction_policy)}
                            </span>
                          </div>
                          {bin.group_evict_paused_first && (
                            <div className="text-muted-foreground mt-1 text-[0.7rem]">
                              Paused evicted first
                            </div>
                          )}
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <div className="text-sm font-semibold tabular-nums">
                            {bin.member_count} / {formatLimit(bin.max_accounts)}
                          </div>
                          <div className="text-muted-foreground text-xs tabular-nums">
                            {bin.sub_bin_count}{" "}
                            {bin.sub_bin_count === 1
                              ? terms.subgroup_singular
                              : terms.subgroup_plural}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap">
                          <Badge
                            variant={bin.budget_mode === "strict_seats" ? "warning" : "info"}
                          >
                            {formatBudgetMode(bin.budget_mode)}
                          </Badge>
                        </TableCell>
                        <TableCell className="max-w-[260px]">
                          <div className="flex flex-wrap gap-1">
                            {bin.allow_sub_bins && (
                              <Badge variant="secondary">{terms.subgroup_plural}</Badge>
                            )}
                            {bin.allow_shared_collections && (
                              <Badge variant="secondary">{terms.collection_plural}</Badge>
                            )}
                            {bin.allow_home_layout && <Badge variant="secondary">Home</Badge>}
                            {bin.allow_stop_streams && <Badge variant="secondary">Streams</Badge>}
                            {bin.allow_request_moderation && (
                              <Badge variant="secondary">Requests</Badge>
                            )}
                            {bin.allow_insights !== false && (
                              <Badge variant="secondary">{terms.insights}</Badge>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="text-end whitespace-nowrap">
                          <div className="flex items-center justify-end gap-1.5">
                            <Button
                              size="sm"
                              variant="secondary"
                              onClick={() => onManageBin(bin.id)}
                            >
                              Manage
                              <ArrowRight className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              size="icon-sm"
                              variant="outline"
                              aria-label={`Edit ${bin.name}`}
                              onClick={() => {
                                setEditingBin(bin);
                                setPreloadTemplate(null);
                                setDialogOpen(true);
                              }}
                            >
                              <Pencil className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              size="icon-sm"
                              variant="outline"
                              aria-label={`Delete ${bin.name}`}
                              className="text-destructive hover:text-destructive"
                              onClick={() => setDeletingBin(bin)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </div>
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

      {/* TAB 2: DEMAND & CAPACITY RADAR */}
      {activeTab === "radar" && (
        <div className="space-y-6">
          {/* Cross-Bin Request Demand Radar (Owner-Only) */}
          <Card>
            <CardHeader className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
              <div className="space-y-1.5">
                <div className="flex flex-wrap items-center gap-2">
                  <CardTitle className="flex items-center gap-2">
                    <Radar className="text-primary h-4 w-4" />
                    Cross-{terms.group_singular} Request Demand Radar
                  </CardTitle>
                  <Badge variant="info">
                    <EyeOff className="h-3 w-3" />
                    Owner Only · {terms.group_plural} stay blind to each other
                  </Badge>
                </div>
                <CardDescription>
                  See which requested titles have overlapping demand across multiple{" "}
                  {terms.group_plural} and approve pending requests in one click — without ever
                  exposing cross-{terms.group_singular} activity to {terms.manager_role} accounts or
                  members.
                </CardDescription>
              </div>

              <div
                className="border-border/80 bg-surface/75 inline-flex shrink-0 flex-wrap items-center gap-1 rounded-xl border p-1 backdrop-blur-xs"
                role="group"
                aria-label="Filter cross-bin demand"
              >
                <button
                  type="button"
                  aria-pressed={demandFilter === "multi"}
                  onClick={() => setDemandFilter("multi")}
                  className={cn(
                    "focus-visible:ring-ring inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium transition-all outline-none focus-visible:ring-2",
                    demandFilter === "multi"
                      ? "bg-card text-foreground ring-border/70 shadow-xs ring-1"
                      : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
                  )}
                >
                  <span>Multi-{terms.group_singular} Only (2+ {terms.group_plural})</span>
                  <span
                    className={cn(
                      "rounded-full px-1.5 py-px text-[0.65rem] font-semibold tabular-nums",
                      demandFilter === "multi"
                        ? "bg-primary/15 text-primary"
                        : "bg-secondary text-secondary-foreground",
                    )}
                  >
                    {multiBinDemand.length}
                  </span>
                </button>
                <button
                  type="button"
                  aria-pressed={demandFilter === "all"}
                  onClick={() => setDemandFilter("all")}
                  className={cn(
                    "focus-visible:ring-ring inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium transition-all outline-none focus-visible:ring-2",
                    demandFilter === "all"
                      ? "bg-card text-foreground ring-border/70 shadow-xs ring-1"
                      : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
                  )}
                >
                  <span>All Requested Titles</span>
                  <span
                    className={cn(
                      "rounded-full px-1.5 py-px text-[0.65rem] font-semibold tabular-nums",
                      demandFilter === "all"
                        ? "bg-primary/15 text-primary"
                        : "bg-secondary text-secondary-foreground",
                    )}
                  >
                    {demandRadar.length}
                  </span>
                </button>
              </div>
            </CardHeader>
            <CardContent>
              {visibleDemand.length === 0 ? (
                <EmptyPanel
                  icon={Radar}
                  title={
                    demandRadar.length === 0
                      ? `No cross-${terms.group_singular} requests yet`
                      : `No multi-${terms.group_singular} overlap yet`
                  }
                  description={
                    demandRadar.length === 0
                      ? `When members across your ${terms.group_plural} submit media requests, overlapping demand will surface here for quick Owner approval.`
                      : `There ${demandRadar.length === 1 ? "is" : "are"} ${demandRadar.length} single-${terms.group_singular} requested title${demandRadar.length === 1 ? "" : "s"}, none spanning 2+ ${terms.group_plural} yet.`
                  }
                  action={
                    demandFilter === "multi" && demandRadar.length > 0 ? (
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => setDemandFilter("all")}
                      >
                        Show All Requested Titles ({demandRadar.length})
                      </Button>
                    ) : undefined
                  }
                />
              ) : (
                <div className="space-y-3">
                  {visibleDemand.map((item) => {
                    const mediaMeta = formatDemandMediaType(item.media_type);
                    const MediaIcon = mediaMeta.isSeries ? Tv : Film;
                    const pendingIds = (item.pending_request_ids ?? []).filter(Boolean);
                    const canApproveAll = item.pending_count > 0 && pendingIds.length > 0;
                    const isApproving = approvingDemandKey === item.key;
                    const binLabel = `${item.bin_count} ${item.bin_count === 1 ? terms.group_singular : terms.group_plural}`;
                    const memberLabel = `${item.member_count} ${item.member_count === 1 ? "member" : "members"}`;
                    const binRefs = item.bins ?? [];

                    return (
                      <div
                        key={item.key}
                        className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <div className="min-w-0 space-y-2">
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge variant="outline" className="gap-1 text-[0.68rem]">
                              <MediaIcon className="h-3 w-3" />
                              {mediaMeta.label}
                            </Badge>
                            <span className="text-base font-semibold leading-snug">
                              {item.title}
                            </span>
                            {item.year ? (
                              <span className="text-muted-foreground text-xs tabular-nums">
                                ({item.year})
                              </span>
                            ) : null}
                            {item.bin_count >= 2 && (
                              <Badge variant="warning" className="tabular-nums">
                                <Flame className="h-3 w-3" />
                                Multi-{terms.group_singular}
                              </Badge>
                            )}
                          </div>

                          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs">
                            <span className="text-foreground font-semibold tabular-nums">
                              Requested by {binLabel} — {memberLabel}{" "}
                              {item.pending_count > 0 ? "waiting" : "requested"}
                            </span>
                            {item.latest_at && (
                              <span
                                className="text-muted-foreground tabular-nums"
                                title={formatDateTime(item.latest_at)}
                              >
                                · Latest {formatRelativeTime(item.latest_at)}
                              </span>
                            )}
                          </div>

                          {binRefs.length > 0 && (
                            <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                              {binRefs.map((binRef) => (
                                <Badge
                                  key={binRef.bin_id}
                                  variant="secondary"
                                  className="gap-1 px-2.5 py-0.5 text-xs font-normal"
                                >
                                  <span className="font-medium">{binRef.bin_name}</span>
                                  <span className="text-muted-foreground tabular-nums">
                                    ({binRef.member_count})
                                  </span>
                                  {binRef.pending_count > 0 && (
                                    <span className="text-warning-label text-[0.68rem] font-medium tabular-nums">
                                      · {binRef.pending_count} pending
                                    </span>
                                  )}
                                </Badge>
                              ))}
                            </div>
                          )}
                        </div>

                        <div className="flex shrink-0 items-center gap-2">
                          {canApproveAll ? (
                            <Button
                              size="sm"
                              disabled={approvingDemandKey !== null}
                              onClick={() => void handleApproveCrossBinDemand(item)}
                            >
                              {isApproving ? (
                                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                              ) : (
                                <CheckCircle2 className="h-3.5 w-3.5" />
                              )}
                              {isApproving
                                ? "Approving..."
                                : `Approve All (${pendingIds.length})`}
                            </Button>
                          ) : (
                            <Badge variant="success">
                              <CheckCircle2 className="h-3 w-3" />
                              All Handled
                            </Badge>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>

          {/* Pool Contention & Upgrade Radar */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <TrendingUp className="text-primary h-4 w-4" />
                {terms.capacity} Contention &amp; Upgrade Radar
                {upgradeRadar.some((r) => r.status === "hot") && (
                  <Badge variant="dangerSoft" className="tabular-nums">
                    {upgradeRadar.filter((r) => r.status === "hot").length} upgrade ready
                  </Badge>
                )}
              </CardTitle>
              <CardDescription>
                7-day peak stream/transcode pressure, pool saturation hits, and seat utilization
                across every {terms.group_singular} so you know which {terms.group_plural} are ready
                for a higher tier.
              </CardDescription>
            </CardHeader>
            <CardContent>
              {upgradeRadar.length === 0 ? (
                <EmptyPanel
                  icon={TrendingUp}
                  title="No capacity telemetry yet"
                  description={`7-day peak stream/transcode pressure, saturation hits, and seat utilization across configured ${terms.group_plural} will populate automatically as members stream.`}
                />
              ) : (
                <div className="space-y-3">
                  {upgradeRadar.map((row) => {
                    const statusMeta = radarStatusMeta(row.status);
                    const StatusIcon = statusMeta.icon;
                    const totalSatHits =
                      row.stream_saturation_hits_7d + row.transcode_saturation_hits_7d;
                    const streamPct = Math.min(100, Math.max(0, Math.round(row.peak_stream_pct)));
                    const txPct = Math.min(100, Math.max(0, Math.round(row.peak_transcode_pct)));
                    const seatPct = Math.min(
                      100,
                      Math.max(0, Math.round(row.seat_utilization_pct)),
                    );

                    return (
                      <div
                        key={row.bin_id}
                        className="border-border bg-surface/60 space-y-3 rounded-xl border p-4"
                      >
                        <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                          <div className="min-w-0 space-y-0.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-sm font-semibold">{row.bin_name}</span>
                              <Badge variant={statusMeta.variant}>
                                <StatusIcon className="h-3 w-3" />
                                {statusMeta.label}
                              </Badge>
                              <Badge variant="outline" className="text-[0.68rem]">
                                {row.access_group_name}
                              </Badge>
                            </div>
                            {row.recommendation && (
                              <p className="text-muted-foreground text-xs">{row.recommendation}</p>
                            )}
                          </div>

                          <div className="flex shrink-0 items-center gap-2">
                            {totalSatHits > 0 && (
                              <Badge
                                variant={row.status === "hot" ? "dangerSoft" : "warning"}
                                className="tabular-nums"
                                title={
                                  row.last_saturated_at
                                    ? `Last saturated ${formatDateTime(row.last_saturated_at)}`
                                    : undefined
                                }
                              >
                                <Activity className="h-3 w-3" />
                                {totalSatHits} saturation hit{totalSatHits === 1 ? "" : "s"} (7d)
                              </Badge>
                            )}
                            <Button
                              size="sm"
                              variant="secondary"
                              onClick={() => onManageBin(row.bin_id)}
                            >
                              Open {terms.group_singular}
                              <ArrowRight className="h-3.5 w-3.5" />
                            </Button>
                          </div>
                        </div>

                        <div className="grid gap-4 sm:grid-cols-3">
                          <div className="space-y-1.5">
                            <div className="flex items-baseline justify-between gap-2 text-xs">
                              <span className="text-muted-foreground font-medium">
                                7d Peak Streams
                              </span>
                              <span className="font-semibold tabular-nums">
                                {row.peak_streams_7d} / {formatLimit(row.group_max_streams)}
                                {row.group_max_streams > 0 ? ` (${streamPct}%)` : ""}
                              </span>
                            </div>
                            <Progress
                              value={row.group_max_streams > 0 ? streamPct : 0}
                              indicatorClassName={
                                streamPct >= 90
                                  ? "bg-destructive"
                                  : streamPct >= 75
                                    ? "bg-warning"
                                    : "bg-chart-1"
                              }
                            />
                            <div className="text-muted-foreground flex justify-between text-[0.7rem] tabular-nums">
                              <span>Now: {row.active_streams} active</span>
                              <span>{row.stream_saturation_hits_7d} full hits</span>
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            <div className="flex items-baseline justify-between gap-2 text-xs">
                              <span className="text-muted-foreground font-medium">
                                7d Peak Transcodes
                              </span>
                              <span className="font-semibold tabular-nums">
                                {row.peak_transcodes_7d} / {formatLimit(row.group_max_transcodes)}
                                {row.group_max_transcodes > 0 ? ` (${txPct}%)` : ""}
                              </span>
                            </div>
                            <Progress
                              value={row.group_max_transcodes > 0 ? txPct : 0}
                              indicatorClassName={
                                txPct >= 90
                                  ? "bg-destructive"
                                  : txPct >= 75
                                    ? "bg-warning"
                                    : "bg-chart-2"
                              }
                            />
                            <div className="text-muted-foreground flex justify-between text-[0.7rem] tabular-nums">
                              <span>Now: {row.active_transcodes} active</span>
                              <span>{row.transcode_saturation_hits_7d} full hits</span>
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            <div className="flex items-baseline justify-between gap-2 text-xs">
                              <span className="text-muted-foreground font-medium">
                                Seat Utilization
                              </span>
                              <span className="font-semibold tabular-nums">
                                {row.member_count} / {formatLimit(row.max_accounts)}
                                {row.max_accounts > 0 ? ` (${seatPct}%)` : ""}
                              </span>
                            </div>
                            <Progress
                              value={row.max_accounts > 0 ? seatPct : 0}
                              indicatorClassName={
                                seatPct >= 90
                                  ? "bg-destructive"
                                  : seatPct >= 75
                                    ? "bg-warning"
                                    : "bg-chart-5"
                              }
                            />
                            <div className="text-muted-foreground flex justify-between text-[0.7rem] tabular-nums">
                              <span>
                                {row.max_accounts > 0
                                  ? `${Math.max(0, row.max_accounts - row.member_count)} free`
                                  : "Unlimited seats"}
                              </span>
                              {row.last_saturated_at && (
                                <span title={formatDateTime(row.last_saturated_at)}>
                                  Peak hit {formatRelativeTime(row.last_saturated_at)}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {/* TAB 3: TEMPLATES */}
      {activeTab === "templates" && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle>{terms.group_singular} Templates</CardTitle>
              <CardDescription>
                Reusable blueprints for account limits, budget modes, and delegated capabilities.
                Use them here to pre-load Create {terms.group_singular}, or pass{" "}
                <code className="text-foreground/90 font-mono text-xs">template_id</code> to{" "}
                <code className="text-foreground/90 font-mono text-xs">POST /api/owner/bins</code>.
              </CardDescription>
            </div>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setEditingTemplate(null);
                setTemplateDialogOpen(true);
              }}
            >
              <BookmarkPlus className="h-4 w-4" />
              New Template
            </Button>
          </CardHeader>
          <CardContent>
            {binTemplates.length === 0 ? (
              <EmptyPanel
                icon={BookmarkPlus}
                title={`No ${terms.group_singular} templates yet`}
                description={`Create a reusable template to standardize multi-${terms.group_singular} setups like Plan A (10s/5t) and Plan B (5s/2t).`}
                action={
                  <Button
                    variant="outline"
                    onClick={() => {
                      setEditingTemplate(null);
                      setTemplateDialogOpen(true);
                    }}
                  >
                    <BookmarkPlus className="h-4 w-4" />
                    Create Template
                  </Button>
                }
              />
            ) : (
              <div className="grid gap-4 md:grid-cols-2">
                {binTemplates.map((tpl) => (
                  <div
                    key={tpl.id}
                    className="border-border bg-card/40 flex flex-col justify-between gap-3 rounded-xl border p-4"
                  >
                    <div className="space-y-2">
                      <div className="flex items-start justify-between gap-2">
                        <div>
                          <div className="font-semibold">{tpl.name}</div>
                          <div className="text-muted-foreground font-mono text-[0.68rem]">
                            {tpl.id}
                          </div>
                        </div>
                        <Badge
                          variant={tpl.budget_mode === "strict_seats" ? "warning" : "info"}
                        >
                          {formatBudgetMode(tpl.budget_mode)}
                        </Badge>
                      </div>
                      {tpl.description && (
                        <p className="text-muted-foreground text-xs">{tpl.description}</p>
                      )}
                      <div className="flex flex-wrap items-center gap-1.5 text-xs">
                        <Badge variant="outline" className="tabular-nums">
                          Max {tpl.max_accounts} accounts
                        </Badge>
                        {tpl.recommended_group_max_streams ||
                        tpl.recommended_group_max_transcodes ? (
                          <Badge variant="outline" className="tabular-nums">
                            Target:{" "}
                            {tpl.recommended_group_max_streams
                              ? `${tpl.recommended_group_max_streams}s`
                              : "∞s"}{" "}
                            /{" "}
                            {tpl.recommended_group_max_transcodes
                              ? `${tpl.recommended_group_max_transcodes}t`
                              : "∞t"}
                          </Badge>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap gap-1 pt-0.5">
                        {tpl.allow_sub_bins && (
                          <Badge variant="secondary">{terms.subgroup_plural}</Badge>
                        )}
                        {tpl.allow_shared_collections && (
                          <Badge variant="secondary">{terms.collection_plural}</Badge>
                        )}
                        {tpl.allow_home_layout && <Badge variant="secondary">Home</Badge>}
                        {tpl.allow_home_layout && tpl.auto_apply_home_layout && (
                          <Badge variant="secondary">Auto-Home</Badge>
                        )}
                        {tpl.allow_stop_streams && <Badge variant="secondary">Streams</Badge>}
                        {tpl.allow_request_moderation && (
                          <Badge variant="secondary">Requests</Badge>
                        )}
                        {tpl.allow_insights !== false && (
                          <Badge variant="secondary">{terms.insights}</Badge>
                        )}
                      </div>
                    </div>
                    <div className="border-border/60 flex items-center justify-end gap-1.5 border-t pt-3">
                      <Button
                        size="sm"
                        variant="secondary"
                        onClick={() => openCreateBin(tpl)}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        Use Template
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="outline"
                        aria-label={`Edit template ${tpl.name}`}
                        onClick={() => {
                          setEditingTemplate(tpl);
                          setTemplateDialogOpen(true);
                        }}
                      >
                        <Pencil className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="outline"
                        aria-label={`Delete template ${tpl.name}`}
                        className="text-destructive hover:text-destructive"
                        onClick={() => setDeletingTemplate(tpl)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* TAB 4: SERVICE HEALTH, MAINTENANCE NOTICES & SUPPORT REPORTS (HH-18 / HH-20) */}
      {activeTab === "health" && (
        <OwnerHealthPanel
          health={health}
          notices={notices}
          supportReports={supportReports}
          bins={bins}
          onRefresh={() => load(true)}
        />
      )}

      {/* TAB 5: SERVER-WIDE VARIABLE TERMINOLOGY */}
      {activeTab === "terminology" && <OwnerTerminologyPanel />}

      <BinDialog
        open={dialogOpen}
        onOpenChange={(open) => {
          setDialogOpen(open);
          if (!open) setPreloadTemplate(null);
        }}
        editingBin={editingBin}
        templates={binTemplates}
        initialTemplate={preloadTemplate}
        topLevelGroups={topLevelGroups}
        candidateUsers={candidateUsers}
        usedGroupIds={usedGroupIds}
        onSaved={async () => {
          await Promise.all([load(true), onBinsMutated()]);
        }}
        onRequestNewTemplate={() => {
          setEditingTemplate(null);
          setTemplateDialogOpen(true);
        }}
      />

      <BinTemplateDialog
        open={templateDialogOpen}
        onOpenChange={setTemplateDialogOpen}
        editingTemplate={editingTemplate}
        onSaved={async (savedTemplate, shouldOpenCreateBin) => {
          await load(true);
          if (shouldOpenCreateBin) {
            openCreateBin(savedTemplate);
          }
        }}
      />

      <ConfirmActionDialog
        open={deletingBin !== null}
        onOpenChange={(open) => {
          if (!open) setDeletingBin(null);
        }}
        title={`Delete ${terms.group_singular} "${deletingBin?.name ?? ""}"?`}
        description={`This removes the ${terms.group_singular} configuration, ${terms.collection_plural.toLowerCase()}, and home layout templates from Silo Bins. Your core Silo Access Group, Sub-Groups, and user accounts will NOT be deleted.`}
        confirmLabel={`Delete ${terms.group_singular}`}
        busy={deleteBusy}
        onConfirm={handleConfirmDelete}
      />

      <ConfirmActionDialog
        open={deletingTemplate !== null}
        onOpenChange={(open) => {
          if (!open) setDeletingTemplate(null);
        }}
        title={`Delete template "${deletingTemplate?.name ?? ""}"?`}
        description={`Existing ${terms.group_plural} created from this template will keep all of their settings untouched.`}
        confirmLabel="Delete Template"
        busy={deleteTemplateBusy}
        onConfirm={handleConfirmDeleteTemplate}
      />
    </div>
  );
}
