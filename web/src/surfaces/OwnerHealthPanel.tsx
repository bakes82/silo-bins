import {
  Activity,
  AlertTriangle,
  CalendarClock,
  CheckCircle2,
  Database,
  HelpCircle,
  KeyRound,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Server,
  ShieldCheck,
  Wrench,
  XCircle,
} from "lucide-react";
import { useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { EmptyPanel } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import type {
  BinSummary,
  MaintenanceNoticeView,
  ServiceHealthSummary,
  SupportReport,
} from "@/types";

const NOTICE_TIMEZONES = [
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "Europe/London",
  "Europe/Paris",
  "UTC",
] as const;

function toLocalDatetimeInput(iso?: string): string {
  const d = iso ? new Date(iso) : new Date(Date.now() + 60 * 60_000);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function healthBadgeVariant(status: string) {
  switch (status) {
    case "healthy":
      return "success" as const;
    case "stale":
    case "idle":
      return "warning" as const;
    case "degraded":
    case "unconfigured":
      return "dangerSoft" as const;
    default:
      return "secondary" as const;
  }
}

function noticeBadgeVariant(state: string) {
  switch (state) {
    case "active":
      return "warning" as const;
    case "scheduled":
      return "info" as const;
    case "cancelled":
      return "secondary" as const;
    case "expired":
    default:
      return "outline" as const;
  }
}

interface OwnerHealthPanelProps {
  health: ServiceHealthSummary | null;
  notices: MaintenanceNoticeView[];
  supportReports: SupportReport[];
  bins: BinSummary[];
  onRefresh: () => Promise<void> | void;
}

export function OwnerHealthPanel({
  health,
  notices,
  supportReports,
  bins,
  onRefresh,
}: OwnerHealthPanelProps) {
  const { terms } = useTerms();
  const { capabilities, setCapabilities } = useServerCapabilities();
  const [modalOpen, setModalOpen] = useState(false);
  const [recheckingScopes, setRecheckingScopes] = useState(false);
  const [editing, setEditing] = useState<MaintenanceNoticeView | null>(null);
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [startsLocal, setStartsLocal] = useState("");
  const [endsLocal, setEndsLocal] = useState("");
  const [timezone, setTimezone] = useState("UTC");
  const [audienceBinIds, setAudienceBinIds] = useState<string[]>([]);
  const [saving, setSaving] = useState(false);
  const [cancellingId, setCancellingId] = useState<string | null>(null);

  const tzOptions = useMemo(() => {
    const set = new Set<string>(NOTICE_TIMEZONES);
    const localTz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (localTz) set.add(localTz);
    if (timezone) set.add(timezone);
    return Array.from(set);
  }, [timezone]);

  const binNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const b of bins) m.set(b.id, b.name);
    return m;
  }, [bins]);

  function openCreate() {
    setEditing(null);
    setTitle("");
    setMessage("");
    setStartsLocal(toLocalDatetimeInput(new Date(Date.now() + 30 * 60_000).toISOString()));
    setEndsLocal(toLocalDatetimeInput(new Date(Date.now() + 90 * 60_000).toISOString()));
    setTimezone(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
    setAudienceBinIds([]);
    setModalOpen(true);
  }

  function openEdit(n: MaintenanceNoticeView) {
    setEditing(n);
    setTitle(n.title);
    setMessage(n.message);
    setStartsLocal(toLocalDatetimeInput(n.starts_at));
    setEndsLocal(toLocalDatetimeInput(n.ends_at));
    setTimezone(n.timezone || "UTC");
    setAudienceBinIds([...(n.audience_bin_ids ?? [])]);
    setModalOpen(true);
  }

  function toggleAudienceBin(binId: string, checked: boolean) {
    setAudienceBinIds((prev) =>
      checked ? (prev.includes(binId) ? prev : [...prev, binId]) : prev.filter((id) => id !== binId),
    );
  }

  async function handleSaveNotice(e: React.FormEvent) {
    e.preventDefault();
    if (!title.trim() || !message.trim()) {
      toast.error("Title and message are required.");
      return;
    }
    const startDt = new Date(startsLocal);
    const endDt = new Date(endsLocal);
    if (Number.isNaN(startDt.getTime()) || Number.isNaN(endDt.getTime()) || endDt <= startDt) {
      toast.error("Choose a valid start time and an end time after the start.");
      return;
    }
    setSaving(true);
    try {
      const payload = {
        title: title.trim(),
        message: message.trim(),
        starts_at: startDt.toISOString(),
        ends_at: endDt.toISOString(),
        timezone,
        audience_bin_ids: audienceBinIds,
      };
      if (editing) {
        await api.updateMaintenanceNotice(editing.id, payload);
        toast.success(`Updated maintenance notice "${payload.title}".`);
      } else {
        await api.createMaintenanceNotice(payload);
        toast.success(`Scheduled maintenance notice "${payload.title}".`);
      }
      setModalOpen(false);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save maintenance notice."));
    } finally {
      setSaving(false);
    }
  }

  async function handleCancelNotice(notice: MaintenanceNoticeView) {
    setCancellingId(notice.id);
    try {
      await api.cancelMaintenanceNotice(notice.id);
      toast.success(`Cancelled maintenance notice "${notice.title}".`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to cancel maintenance notice."));
    } finally {
      setCancellingId(null);
    }
  }

  async function handleRecheckScopes() {
    setRecheckingScopes(true);
    try {
      const updated = await api.refreshOwnerScopes();
      setCapabilities(updated);
      const items = updated.scope_items ?? [];
      const grantedCount = items.filter((i) => i.granted).length;
      toast.success(
        items.length > 0
          ? `Scopes re-checked: ${grantedCount}/${items.length} granted.`
          : "Silo permissions refreshed.",
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to re-check Silo permissions."));
    } finally {
      setRecheckingScopes(false);
    }
  }

  const effectiveCaps = health?.server_capabilities?.checked
    ? health.server_capabilities
    : capabilities;
  const scopeItems = effectiveCaps.scope_items ?? [];
  const grantedScopeCount = scopeItems.filter((item) => item.granted).length;

  return (
    <div className="space-y-6">
      {/* 1. Service Component Health Diagnostics (Owner Only) */}
      <Card>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2">
              <Activity className="text-primary h-4 w-4" />
              Service Health &amp; Enforcement Diagnostics
              {health && (
                <Badge variant={healthBadgeVariant(health.overall_status)} className="capitalize">
                  {health.overall_status}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Real-time plugin enforcement freshness, rollback reconciliation, storage durability,
              and Silo playback-admission mode. Technical details stay owner-only.
            </CardDescription>
          </div>
          {health?.observed_at && (
            <span className="text-muted-foreground text-xs tabular-nums">
              v{health.plugin_version} · Checked {formatRelativeTime(health.observed_at)}
            </span>
          )}
        </CardHeader>
        <CardContent>
          {!health ? (
            <p className="text-muted-foreground text-xs">Loading component health...</p>
          ) : (
            <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
              {/* Watchdog */}
              <div className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-sm font-semibold">
                    <ShieldCheck className="text-primary h-4 w-4" />
                    Enforcement Watchdog
                  </span>
                  <Badge variant={healthBadgeVariant(health.watchdog.status)} className="capitalize">
                    {health.watchdog.status}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs">
                  {health.watchdog.last_tick_at
                    ? `Last tick ${formatRelativeTime(health.watchdog.last_tick_at)} (stale > ${Math.round(health.watchdog.stale_threshold_seconds / 60)}m)`
                    : `No tick recorded yet (interval ${health.watchdog.interval_seconds}s)`}
                </p>
                {health.watchdog.last_error && (
                  <p className="text-destructive-label text-xs">{health.watchdog.last_error}</p>
                )}
              </div>

              {/* Expiry Reconciliation */}
              <div className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-sm font-semibold">
                    <CalendarClock className="text-primary h-4 w-4" />
                    Expiry Reconciliation
                  </span>
                  <Badge
                    variant={healthBadgeVariant(health.expiry_reconciliation.status)}
                    className="capitalize"
                  >
                    {health.expiry_reconciliation.status}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs tabular-nums">
                  {health.expiry_reconciliation.revert_failed_passes} failed reverts ·{" "}
                  {health.expiry_reconciliation.overdue_applying_passes} overdue applying ·{" "}
                  {health.expiry_reconciliation.pending_mirror_cleanups} mirror cleanups
                </p>
              </div>

              {/* Storage */}
              <div className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-sm font-semibold">
                    <Database className="text-primary h-4 w-4" />
                    Storage Durability
                  </span>
                  <Badge variant={healthBadgeVariant(health.storage.status)} className="capitalize">
                    {health.storage.status}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs tabular-nums">
                  {health.storage.audit_write_failures} audit failures ·{" "}
                  {health.storage.maintenance_write_failures} maintenance write failures
                </p>
                {health.storage.last_persistence_error && (
                  <p className="text-destructive-label line-clamp-2 text-xs">
                    {health.storage.last_persistence_error}
                  </p>
                )}
              </div>

              {/* Upstream Silo */}
              <div className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-sm font-semibold">
                    <Server className="text-primary h-4 w-4" />
                    Upstream Silo API
                  </span>
                  <Badge
                    variant={healthBadgeVariant(health.upstream_silo.status)}
                    className="capitalize"
                  >
                    {health.upstream_silo.status}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs">
                  {health.upstream_silo.last_success_at
                    ? `Last healthy check ${formatRelativeTime(health.upstream_silo.last_success_at)}`
                    : health.upstream_silo.configured
                      ? "Configured and ready"
                      : "Silo API connection not configured"}
                </p>
                {health.upstream_silo.last_error && (
                  <p className="text-destructive-label line-clamp-2 text-xs">
                    {health.upstream_silo.last_error}
                  </p>
                )}
              </div>

              {/* Playback Admission */}
              <div className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5 md:col-span-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="flex items-center gap-1.5 text-sm font-semibold">
                    <CheckCircle2 className="text-primary h-4 w-4" />
                    Playback Admission Mode
                  </span>
                  <Badge variant={health.playback_admission.supported ? "success" : "secondary"}>
                    {health.playback_admission.supported ? "Pre-Play Hook Active" : "Watchdog Only"}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs">{health.playback_admission.note}</p>
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      {/* 1.5 Silo Permissions Checklist (Issue #1) */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex flex-wrap items-center gap-2">
              <KeyRound className="text-primary h-4 w-4" />
              Silo Permissions
              {scopeItems.length > 0 && (
                <Badge
                  variant={grantedScopeCount === scopeItems.length ? "success" : "warning"}
                  className="tabular-nums"
                >
                  {grantedScopeCount} / {scopeItems.length} granted
                </Badge>
              )}
              {effectiveCaps.source && (
                <Badge variant="outline" className="text-[0.65rem]">
                  {effectiveCaps.source === "host_grants"
                    ? "Approved plugin grants"
                    : effectiveCaps.source === "introspection"
                      ? "Native introspection"
                      : effectiveCaps.source === "unauthorized"
                        ? "Access not authorized"
                        : "Endpoint probe"}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Silo Bins automatically hides navigation tabs, controls, and background sync jobs for
              any permission not granted to this plugin.
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {effectiveCaps.checked_at && (
              <span className="text-muted-foreground text-xs tabular-nums">
                Checked {formatRelativeTime(effectiveCaps.checked_at)}
              </span>
            )}
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={recheckingScopes}
              onClick={() => void handleRecheckScopes()}
            >
              <RefreshCw className={`h-3.5 w-3.5 ${recheckingScopes ? "animate-spin" : ""}`} />
              {recheckingScopes ? "Re-checking..." : "Re-check Scopes"}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {scopeItems.length === 0 ? (
            <p className="text-muted-foreground text-xs">
              Click <strong>Re-check Scopes</strong> to inspect the plugin&apos;s
              granted scopes.
            </p>
          ) : (
            <div className="grid gap-2.5 md:grid-cols-2">
              {scopeItems.map((item) => (
                <div
                  key={item.scope}
                  className="border-border bg-surface/50 flex flex-col gap-1.5 rounded-xl border p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <code className="text-foreground text-xs font-semibold">{item.scope}</code>
                    <div className="flex items-center gap-1.5">
                      <Badge variant="outline" className="px-1.5 py-0 text-[0.625rem]">
                        {item.required ? "Required" : "Optional"}
                      </Badge>
                      <Badge
                        variant={item.granted ? "success" : "warning"}
                        className="px-1.5 py-0 text-[0.625rem]"
                      >
                        {item.granted ? "Granted" : "Missing"}
                      </Badge>
                    </div>
                  </div>
                  <p className="text-muted-foreground text-xs leading-snug">{item.summary}</p>
                  {item.affected_features && item.affected_features.length > 0 && (
                    <div className="flex flex-wrap gap-1 pt-0.5">
                      {item.affected_features.map((feat) => (
                        <span
                          key={feat}
                          className="bg-secondary/70 text-secondary-foreground rounded-md px-1.5 py-0.5 text-[0.65rem]"
                        >
                          {feat}
                        </span>
                      ))}
                    </div>
                  )}
                  {item.note && (
                    <p className="text-warning-label text-[0.7rem] leading-snug">{item.note}</p>
                  )}
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {/* 2. Scheduled & Active Maintenance Notices */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2">
              <Wrench className="text-primary h-4 w-4" />
              Scheduled Maintenance Notices
              <Badge variant="secondary" className="tabular-nums">
                {notices.filter((n) => n.effective_state === "active" || n.effective_state === "scheduled").length}
              </Badge>
            </CardTitle>
            <CardDescription>
              Informational banners displayed calmly to {terms.group_plural} and members before or during
              maintenance. Notices never stop streams or alter viewing policies.
            </CardDescription>
          </div>
          <Button size="sm" onClick={openCreate}>
            <Plus className="h-4 w-4" />
            Schedule Maintenance Notice
          </Button>
        </CardHeader>
        <CardContent>
          {notices.length === 0 ? (
            <EmptyPanel
              icon={Wrench}
              title="No maintenance notices scheduled"
              description="Schedule an informational notice to give Bin members a calm heads-up before server restarts or upgrades."
              action={
                <Button size="sm" variant="outline" onClick={openCreate}>
                  <Plus className="h-4 w-4" />
                  Schedule Maintenance Notice
                </Button>
              }
            />
          ) : (
            <div className="space-y-2.5">
              {notices.map((n) => {
                const isLive = n.effective_state === "active" || n.effective_state === "scheduled";
                const audienceLabel =
                  !n.audience_bin_ids || n.audience_bin_ids.length === 0
                    ? `All ${terms.group_plural}`
                    : n.audience_bin_ids.map((id) => binNameById.get(id) ?? id).join(", ");
                return (
                  <div
                    key={n.id}
                    className="border-border bg-surface/50 flex flex-col gap-2.5 rounded-xl border p-3.5 sm:flex-row sm:items-start sm:justify-between"
                  >
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold">{n.title}</span>
                        <Badge variant={noticeBadgeVariant(n.effective_state)} className="capitalize">
                          {n.effective_state}
                        </Badge>
                        <Badge variant="outline" className="text-[0.65rem]">
                          Informational
                        </Badge>
                        <span className="text-muted-foreground text-[0.7rem]">rev {n.revision}</span>
                      </div>
                      <p className="text-foreground/90 text-xs">{n.message}</p>
                      <div className="text-muted-foreground flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[0.72rem]">
                        <span>{n.window_label}</span>
                        <span>· Audience: {audienceLabel}</span>
                      </div>
                    </div>
                    {isLive && (
                      <div className="flex shrink-0 items-center gap-1.5">
                        <Button size="xs" variant="outline" onClick={() => openEdit(n)}>
                          <Pencil className="h-3 w-3" />
                          Edit
                        </Button>
                        <Button
                          size="xs"
                          variant="outline"
                          className="text-destructive hover:text-destructive"
                          disabled={cancellingId === n.id}
                          onClick={() => void handleCancelNotice(n)}
                        >
                          {cancellingId === n.id ? (
                            <Loader2 className="h-3 w-3 animate-spin" />
                          ) : (
                            <XCircle className="h-3 w-3" />
                          )}
                          Cancel
                        </Button>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* 3. Recent Redacted Support Reports (HH-20) */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <HelpCircle className="text-primary h-4 w-4" />
            Recent Redacted Playback Help Reports
            <Badge variant="secondary" className="tabular-nums">
              {supportReports.length}
            </Badge>
          </CardTitle>
          <CardDescription>
            User-reviewed diagnostic summaries submitted from My Bin — scrubbed of tokens, IPs, and
            unrelated Bin identities.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {supportReports.length === 0 ? (
            <EmptyPanel
              icon={HelpCircle}
              title="No playback help reports submitted"
              description="When a Bin member submits a redacted diagnostic summary from My Bin, it appears here with its correlation ID."
            />
          ) : (
            <div className="space-y-2.5">
              {supportReports.slice(0, 15).map((rep) => (
                <div
                  key={rep.id}
                  className="border-border bg-surface/50 space-y-1.5 rounded-xl border p-3.5 text-xs"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold">
                        {rep.reporter_profile_name || rep.reporter_username}
                      </span>
                      <Badge variant="outline" className="text-[0.65rem]">
                        {rep.bin_name}
                      </Badge>
                      <Badge variant="secondary" className="font-mono text-[0.65rem]">
                        {rep.diagnostic.correlation_id}
                      </Badge>
                      <Badge variant="info" className="text-[0.65rem]">
                        {rep.diagnostic.policy_reason_code}
                      </Badge>
                    </div>
                    <span
                      className="text-muted-foreground tabular-nums"
                      title={formatDateTime(rep.created_at)}
                    >
                      {formatRelativeTime(rep.created_at)}
                    </span>
                  </div>
                  {rep.description && <p className="text-foreground/90">{rep.description}</p>}
                  <div className="text-muted-foreground flex flex-wrap gap-x-3 gap-y-0.5 text-[0.7rem]">
                    <span>Health: {rep.diagnostic.service_health_status}</span>
                    <span>Freshness: {rep.diagnostic.freshness}</span>
                    {rep.diagnostic.optional_device_label && (
                      <span>Device: {rep.diagnostic.optional_device_label}</span>
                    )}
                    {rep.diagnostic.optional_title_label && (
                      <span>Title: {rep.diagnostic.optional_title_label}</span>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Schedule / Edit Maintenance Notice Dialog */}
      <Dialog open={modalOpen} onOpenChange={setModalOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Wrench className="text-primary h-5 w-5" />
              {editing ? "Edit Maintenance Notice" : "Schedule Maintenance Notice"}
            </DialogTitle>
            <DialogDescription>
              Informational notice only — never stops active playback or alters Bin time rules.
              Automatically hides after the end time.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={(e) => void handleSaveNotice(e)} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="mnt-title">Headline</Label>
              <Input
                id="mnt-title"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="e.g. Server maintenance Saturday 2–3 AM"
                maxLength={120}
                required
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="mnt-message">Message for Bins</Label>
              <Textarea
                id="mnt-message"
                value={message}
                onChange={(e) => setMessage(e.target.value)}
                placeholder="Playback may briefly pause while updates install. Normal viewing resumes right after."
                maxLength={600}
                rows={3}
                required
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="mnt-start">Starts at</Label>
                <Input
                  id="mnt-start"
                  type="datetime-local"
                  value={startsLocal}
                  onChange={(e) => setStartsLocal(e.target.value)}
                  required
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="mnt-end">Ends at (auto-hides after)</Label>
                <Input
                  id="mnt-end"
                  type="datetime-local"
                  value={endsLocal}
                  onChange={(e) => setEndsLocal(e.target.value)}
                  required
                />
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="mnt-tz">Display timezone</Label>
              <Select value={timezone} onValueChange={setTimezone}>
                <SelectTrigger id="mnt-tz">
                  <SelectValue placeholder="Select timezone" />
                </SelectTrigger>
                <SelectContent>
                  {tzOptions.map((tz) => (
                    <SelectItem key={tz} value={tz}>
                      {tz}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            {bins.length > 0 && (
              <div className="flex flex-col gap-1.5">
                <Label>Audience (leave all unchecked to notify every Bin)</Label>
                <div className="border-border bg-surface/50 max-h-32 space-y-2 overflow-y-auto rounded-xl border p-3">
                  {bins.map((b) => (
                    <div key={b.id} className="flex items-center gap-2.5">
                      <Checkbox
                        id={`mnt-bin-${b.id}`}
                        checked={audienceBinIds.includes(b.id)}
                        onCheckedChange={(v) => toggleAudienceBin(b.id, v === true)}
                      />
                      <Label
                        htmlFor={`mnt-bin-${b.id}`}
                        className="cursor-pointer text-sm font-normal"
                      >
                        {b.name}
                      </Label>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="border-info/30 bg-info/8 text-info-label flex items-start gap-2 rounded-xl border px-3 py-2 text-xs">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                This notice is strictly informational and does not stop active streams.
              </span>
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setModalOpen(false)}
                disabled={saving}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={saving}>
                {saving && <Loader2 className="h-4 w-4 animate-spin" />}
                {editing ? "Save Changes" : "Schedule Notice"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
