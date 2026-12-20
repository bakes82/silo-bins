import {
  BellRing,
  Globe,
  Home,
  Loader2,
  Monitor,
  MonitorSmartphone,
  Pencil,
  RefreshCw,
  Search,
  ShieldCheck,
  Smartphone,
  Trash2,
  Tv,
  X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { ConfirmActionDialog, EmptyPanel, ErrorBanner } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { BinDeviceRecord, BinDevicesView } from "@/types";

export interface DeviceCategoryMeta {
  icon: typeof Monitor;
  label: string;
  fullLabel: string;
}

export function deviceCategoryMeta(category: string | undefined | null): DeviceCategoryMeta | null {
  switch ((category || "").toLowerCase()) {
    case "mobile_tablet":
      return { icon: Smartphone, label: "Phone/Tablet", fullLabel: "Phone / Tablet" };
    case "tv_living_room":
      return { icon: Tv, label: "TV", fullLabel: "TV / Streaming Box" };
    case "web":
      return { icon: Globe, label: "Web", fullLabel: "Web Browser" };
    case "desktop":
      return { icon: Monitor, label: "Desktop", fullLabel: "Desktop" };
    default:
      return null;
  }
}

export function deviceCategoryIcon(category: string | undefined | null) {
  return deviceCategoryMeta(category)?.icon ?? Monitor;
}

function formatDeviceRawLabel(device: BinDeviceRecord): string {
  const base = device.raw_name?.trim() || device.client_name?.trim() || "Unknown Device";
  const platform = device.platform?.trim();
  if (platform && !base.toLowerCase().includes(platform.toLowerCase())) {
    return `${base} · ${platform}`;
  }
  return base;
}

interface BinDevicesPanelProps {
  binId: string;
  isHelper: boolean;
  readOnly: boolean;
  onDevicesChanged?: () => void;
}

export function BinDevicesPanel({
  binId,
  isHelper,
  readOnly,
  onDevicesChanged,
}: BinDevicesPanelProps) {
  const canEditAlerts = !isHelper && !readOnly;
  const canRename = !readOnly;
  const canForget = !isHelper && !readOnly;

  const [data, setData] = useState<BinDevicesView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [savingAlerts, setSavingAlerts] = useState(false);

  const [memberFilter, setMemberFilter] = useState("all");
  const [search, setSearch] = useState("");

  // Rename / Trust dialog state
  const [editingDevice, setEditingDevice] = useState<BinDeviceRecord | null>(null);
  const [draftNickname, setDraftNickname] = useState("");
  const [draftTrusted, setDraftTrusted] = useState(false);
  const [savingDevice, setSavingDevice] = useState(false);

  // Forget device confirm state
  const [forgettingDevice, setForgettingDevice] = useState<BinDeviceRecord | null>(null);
  const [forgettingBusy, setForgettingBusy] = useState(false);

  const requestIdRef = useRef(0);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const res = await api.listBinDevices(binId);
        if (reqId !== requestIdRef.current) return;
        setData(res);
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load Bin devices."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [binId],
  );

  useEffect(() => {
    setData(null);
    setError(null);
    setMemberFilter("all");
    setSearch("");
    setEditingDevice(null);
    setForgettingDevice(null);
    void load(false);
    return () => {
      requestIdRef.current += 1;
    };
  }, [load]);

  const devices = useMemo(() => {
    const list = data?.items ?? [];
    return [...list].sort((a, b) => {
      const ta = new Date(a.last_seen_at || 0).getTime();
      const tb = new Date(b.last_seen_at || 0).getTime();
      return tb - ta;
    });
  }, [data?.items]);

  const memberOptions = useMemo(() => {
    const names = new Set<string>();
    for (const d of devices) {
      if (d.username?.trim()) names.add(d.username.trim());
    }
    return Array.from(names).sort((a, b) => a.localeCompare(b));
  }, [devices]);

  useEffect(() => {
    if (memberFilter !== "all" && !memberOptions.includes(memberFilter)) {
      setMemberFilter("all");
    }
  }, [memberFilter, memberOptions]);

  const filteredDevices = useMemo(() => {
    const q = search.trim().toLowerCase();
    return devices.filter((d) => {
      if (memberFilter !== "all" && d.username !== memberFilter) return false;
      if (!q) return true;
      const cat = deviceCategoryMeta(d.category);
      return (
        (d.nickname ?? "").toLowerCase().includes(q) ||
        (d.raw_name ?? "").toLowerCase().includes(q) ||
        (d.client_name ?? "").toLowerCase().includes(q) ||
        (d.platform ?? "").toLowerCase().includes(q) ||
        (d.username ?? "").toLowerCase().includes(q) ||
        (d.last_ip ?? "").toLowerCase().includes(q) ||
        (d.last_location ?? "").toLowerCase().includes(q) ||
        (cat?.fullLabel.toLowerCase().includes(q) ?? false)
      );
    });
  }, [devices, memberFilter, search]);

  const nicknamedCount = useMemo(
    () => devices.filter((d) => Boolean(d.nickname?.trim())).length,
    [devices],
  );

  const alertsEnabled = Boolean(data?.new_device_alerts_enabled);
  const alertOnNewIp = Boolean(data?.alert_on_new_ip);

  async function handleToggleAlertSettings(nextNewDevice: boolean, nextNewIp: boolean) {
    if (!canEditAlerts) return;
    setSavingAlerts(true);
    try {
      const updated = await api.updateBinDeviceAlertSettings(binId, {
        new_device_alerts_enabled: nextNewDevice,
        alert_on_new_ip: nextNewIp,
      });
      setData(updated);
      toast.success("Updated new-device alert settings.");
      onDevicesChanged?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update new-device alert settings."));
    } finally {
      setSavingAlerts(false);
    }
  }

  function openRenameModal(device: BinDeviceRecord) {
    setEditingDevice(device);
    setDraftNickname(device.nickname ?? "");
    setDraftTrusted(Boolean(device.trusted));
  }

  async function handleSaveDevice(e: React.FormEvent) {
    e.preventDefault();
    if (!editingDevice) return;
    setSavingDevice(true);
    try {
      const cleanName = draftNickname.trim();
      await api.updateBinDevice(binId, editingDevice.key, {
        nickname: cleanName,
        trusted: draftTrusted,
      });
      toast.success(
        cleanName
          ? `Named device "${cleanName}".`
          : `Updated "${formatDeviceRawLabel(editingDevice)}".`,
      );
      setEditingDevice(null);
      await load(true);
      onDevicesChanged?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update device."));
    } finally {
      setSavingDevice(false);
    }
  }

  async function handleConfirmForget() {
    if (!forgettingDevice) return;
    setForgettingBusy(true);
    try {
      const label = forgettingDevice.nickname?.trim() || formatDeviceRawLabel(forgettingDevice);
      await api.deleteBinDevice(binId, forgettingDevice.key);
      toast.success(`Forgot device "${label}".`);
      setForgettingDevice(null);
      await load(true);
      onDevicesChanged?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to forget device."));
    } finally {
      setForgettingBusy(false);
    }
  }

  const hasFilters = memberFilter !== "all" || search.trim() !== "";

  return (
    <Card id="bin-devices">
      <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="space-y-1">
          <CardTitle className="flex flex-wrap items-center gap-2">
            <MonitorSmartphone className="text-muted-foreground h-4 w-4" />
            Bin Devices &amp; New-Device Alerts
            <Badge variant="secondary" className="tabular-nums">
              {devices.length} device{devices.length === 1 ? "" : "s"}
            </Badge>
            {nicknamedCount > 0 && (
              <Badge variant="outline" className="tabular-nums">
                {nicknamedCount} named
              </Badge>
            )}
          </CardTitle>
          <CardDescription>
            Assign friendly nicknames like &ldquo;Alex&apos;s iPad&rdquo; or &ldquo;Office Apple
            TV&rdquo; that appear across live streams, Schedules &amp; Limits, and Insights, and get
            alerted when an unrecognized device plays on a member account.
          </CardDescription>
        </div>

        <Button
          size="sm"
          variant="outline"
          disabled={loading || refreshing}
          onClick={() => void load(true)}
          className="shrink-0"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
          Refresh
        </Button>
      </CardHeader>

      <CardContent className="space-y-5">
        {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

        {/* New Device Login Alerts Settings Box */}
        <div className="border-border bg-surface/50 space-y-3 rounded-xl border p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <BellRing className="text-primary h-4 w-4 shrink-0" />
              <span className="text-sm font-semibold">New Device Login Alerts</span>
              {alertsEnabled && (
                <Badge variant="success" className="text-[0.68rem]">
                  Active
                </Badge>
              )}
            </div>
            {isHelper && !readOnly && (
              <Badge variant="outline" className="text-[0.68rem]">
                Alert toggles managed by Full Managers
              </Badge>
            )}
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div className="flex items-start gap-2.5">
              <Switch
                id="bin-new-device-alerts"
                checked={alertsEnabled}
                disabled={!canEditAlerts || savingAlerts || loading}
                onCheckedChange={(checked) => void handleToggleAlertSettings(checked, alertOnNewIp)}
                className="mt-0.5 shrink-0"
              />
              <div className="min-w-0">
                <Label
                  htmlFor="bin-new-device-alerts"
                  className={cn(
                    "text-xs font-semibold",
                    canEditAlerts ? "cursor-pointer" : "cursor-default",
                  )}
                >
                  Alert on unrecognized new devices
                </Label>
                <p className="text-muted-foreground mt-0.5 text-[0.72rem] leading-snug">
                  Notify managers the first time a brand-new player or device streams on a Bin
                  member&apos;s account.
                </p>
              </div>
            </div>

            <div className={cn("flex items-start gap-2.5", !alertsEnabled && "opacity-70")}>
              <Switch
                id="bin-new-ip-alerts"
                checked={alertOnNewIp}
                disabled={!canEditAlerts || savingAlerts || loading}
                onCheckedChange={(checked) =>
                  void handleToggleAlertSettings(alertsEnabled, checked)
                }
                className="mt-0.5 shrink-0"
              />
              <div className="min-w-0">
                <Label
                  htmlFor="bin-new-ip-alerts"
                  className={cn(
                    "text-xs font-semibold",
                    canEditAlerts ? "cursor-pointer" : "cursor-default",
                  )}
                >
                  Also alert on new IP addresses
                </Label>
                <p className="text-muted-foreground mt-0.5 text-[0.72rem] leading-snug">
                  Send an alert even for known devices when playback starts from a previously unseen
                  IP address.
                </p>
              </div>
            </div>
          </div>

          <p className="text-muted-foreground border-border/60 border-t pt-2.5 text-xs italic">
            Fires your Discord / HMAC webhooks subscribed to &lsquo;New Device or Unrecognized IP
            Playback&rsquo;.
          </p>
        </div>

        {/* Filter Bar */}
        {devices.length > 0 && (
          <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
              <div className="flex flex-col gap-1.5 sm:w-48">
                <Label htmlFor="dev-member-filter" className="text-xs">
                  Member
                </Label>
                <Select value={memberFilter} onValueChange={setMemberFilter}>
                  <SelectTrigger id="dev-member-filter">
                    <SelectValue placeholder="All Members" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">All Members ({devices.length})</SelectItem>
                    {memberOptions.map((username) => (
                      <SelectItem key={username} value={username}>
                        {username}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5 sm:w-72">
                <Label htmlFor="dev-search" className="text-xs">
                  Search Devices
                </Label>
                <div className="relative">
                  <Search className="text-muted-foreground pointer-events-none absolute start-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2" />
                  <Input
                    id="dev-search"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                    placeholder="Nickname, device, platform, IP..."
                    className="ps-8"
                  />
                </div>
              </div>
            </div>

            {hasFilters && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setMemberFilter("all");
                  setSearch("");
                }}
              >
                <X className="h-3.5 w-3.5" />
                Clear Filters
              </Button>
            )}
          </div>
        )}

        {/* Devices Table */}
        {loading && !data ? (
          <div className="text-muted-foreground flex items-center justify-center gap-2 py-10 text-sm">
            <Loader2 className="h-4 w-4 animate-spin" />
            Loading Bin devices...
          </div>
        ) : filteredDevices.length === 0 ? (
          <EmptyPanel
            icon={MonitorSmartphone}
            title={
              devices.length === 0
                ? "No devices seen in this Bin yet"
                : "No devices match your filters"
            }
            description={
              devices.length === 0
                ? "Devices appear automatically once Bin members stream media. You can then assign friendly nicknames and mark trusted devices."
                : "Try clearing the member filter or search box above."
            }
          />
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Device</TableHead>
                <TableHead>Member</TableHead>
                <TableHead>Trust</TableHead>
                <TableHead>Last IP &amp; Network</TableHead>
                <TableHead>Last Seen</TableHead>
                {(canRename || canForget) && <TableHead className="text-end">Actions</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredDevices.map((dev) => {
                const catMeta = deviceCategoryMeta(dev.category);
                const Icon = catMeta?.icon ?? Monitor;
                const rawLabel = formatDeviceRawLabel(dev);
                const hasNickname = Boolean(dev.nickname?.trim());
                const loc = (dev.last_location || "").toLowerCase();
                const knownIpCount = dev.known_ips?.length ?? 0;

                return (
                  <TableRow key={dev.key}>
                    <TableCell>
                      <div className="flex items-start gap-2.5">
                        <div className="border-border bg-secondary/70 text-muted-foreground mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border">
                          <Icon className="h-4 w-4" />
                        </div>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span
                              className={cn(
                                "truncate text-sm",
                                hasNickname ? "font-semibold" : "font-medium",
                              )}
                            >
                              {hasNickname ? dev.nickname : rawLabel}
                            </span>
                            {catMeta && (
                              <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                                {catMeta.label}
                              </Badge>
                            )}
                          </div>
                          {hasNickname && (
                            <div className="text-muted-foreground truncate text-xs">
                              {rawLabel}
                            </div>
                          )}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell>
                      <Badge variant="secondary">
                        {dev.username || `User #${dev.user_id}`}
                      </Badge>
                    </TableCell>

                    <TableCell>
                      {dev.trusted ? (
                        <Badge variant="success">
                          <ShieldCheck className="h-3 w-3" />
                          Trusted
                        </Badge>
                      ) : (
                        <Badge variant="outline" className="text-muted-foreground">
                          Standard
                        </Badge>
                      )}
                    </TableCell>

                    <TableCell>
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
                        {dev.last_ip ? (
                          <code className="text-muted-foreground font-mono text-xs">
                            {dev.last_ip}
                          </code>
                        ) : (
                          <span className="text-muted-foreground text-xs">—</span>
                        )}
                      </div>
                      {knownIpCount > 1 && (
                        <div className="text-muted-foreground mt-0.5 text-[0.68rem] tabular-nums">
                          {knownIpCount} known IPs
                        </div>
                      )}
                    </TableCell>

                    <TableCell
                      className="text-muted-foreground whitespace-nowrap text-xs tabular-nums"
                      title={
                        dev.first_seen_at
                          ? `Last seen: ${formatDateTime(dev.last_seen_at)}\nFirst seen: ${formatDateTime(dev.first_seen_at)}`
                          : formatDateTime(dev.last_seen_at)
                      }
                    >
                      {formatRelativeTime(dev.last_seen_at)}
                    </TableCell>

                    {(canRename || canForget) && (
                      <TableCell className="text-end whitespace-nowrap">
                        <div className="flex items-center justify-end gap-1.5">
                          {canRename && (
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() => openRenameModal(dev)}
                            >
                              <Pencil className="h-3.5 w-3.5" />
                              Rename
                            </Button>
                          )}
                          {canForget && (
                            <Button
                              size="sm"
                              variant="outline"
                              className="text-destructive hover:text-destructive"
                              onClick={() => setForgettingDevice(dev)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              Forget
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    )}
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </CardContent>

      {/* Rename / Trust Device Dialog */}
      <Dialog
        open={editingDevice !== null}
        onOpenChange={(open) => {
          if (!open && !savingDevice) setEditingDevice(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Pencil className="text-primary h-4 w-4 shrink-0" />
              Rename Device
            </DialogTitle>
            <DialogDescription>
              Set a friendly nickname for{" "}
              <strong>{editingDevice ? formatDeviceRawLabel(editingDevice) : "this device"}</strong>{" "}
              ({editingDevice?.username}). Leave blank to revert to the raw device name.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSaveDevice} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="device-nickname-input">Friendly Nickname</Label>
              <div className="flex items-center gap-2">
                <Input
                  id="device-nickname-input"
                  value={draftNickname}
                  maxLength={64}
                  onChange={(e) => setDraftNickname(e.target.value)}
                  placeholder="e.g. Alex's iPad or Office Apple TV"
                  autoFocus
                />
                {draftNickname && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setDraftNickname("")}
                  >
                    Clear
                  </Button>
                )}
              </div>
              <p className="text-muted-foreground text-xs">
                Shown in Live Sessions, Time Controls logs, and Insights activity.
              </p>
            </div>

            <div className="border-border bg-surface/50 flex items-start gap-2.5 rounded-xl border p-3.5">
              <Switch
                id="device-trusted-toggle"
                checked={draftTrusted}
                onCheckedChange={setDraftTrusted}
                className="mt-0.5 shrink-0"
              />
              <div>
                <Label
                  htmlFor="device-trusted-toggle"
                  className="cursor-pointer text-xs font-semibold"
                >
                  Mark as trusted device
                </Label>
                <p className="text-muted-foreground mt-0.5 text-[0.72rem] leading-snug">
                  Identify this as a recognized Bin device belonging to{" "}
                  {editingDevice?.username || "this member"}.
                </p>
              </div>
            </div>

            <DialogFooter className="flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={savingDevice}
                onClick={() => setEditingDevice(null)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={savingDevice}>
                {savingDevice ? "Saving..." : "Save Device"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Forget Device Confirm Dialog */}
      <ConfirmActionDialog
        open={forgettingDevice !== null}
        onOpenChange={(open) => {
          if (!open && !forgettingBusy) setForgettingDevice(null);
        }}
        title={`Forget "${forgettingDevice?.nickname?.trim() || (forgettingDevice ? formatDeviceRawLabel(forgettingDevice) : "device")}"?`}
        description="This clears the saved nickname, trusted status, and known IP history for this device. If it plays media again later while new-device alerts are enabled, it will be treated as an unrecognized new device."
        confirmLabel="Forget Device"
        busy={forgettingBusy}
        onConfirm={handleConfirmForget}
      />
    </Card>
  );
}
